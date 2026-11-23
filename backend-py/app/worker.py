import asyncio
import json
import logging
import os
from datetime import datetime, timezone

import redis.asyncio as aioredis
from app.database import SessionLocal
from app.models import MeterSample, Station, Transaction

logger = logging.getLogger("csms.worker")

REDIS_URL = os.getenv("REDIS_URL", "redis://localhost:6379/0")
EVENTS_CHANNEL = "ocpp:events"


def _get_or_create_station(db, station_id: str) -> Station:
    station = db.query(Station).filter(Station.id == station_id).first()
    if not station:
        station = Station(id=station_id, status="online")
        db.add(station)
    station.last_seen = datetime.now(timezone.utc)
    return station


def process_event_sync(raw_data: str):
    data = json.loads(raw_data)
    event_type = data.get("event")
    station_id = data.get("station_id")
    payload = data.get("payload") or {}

    if not station_id or not event_type:
        return

    db = SessionLocal()
    try:
        station = _get_or_create_station(db, station_id)

        if event_type == "StationConnected":
            station.status = "online"

        elif event_type == "StationDisconnected":
            station.status = "offline"

        elif event_type == "BootNotification":
            station.status = "online"
            station.vendor = payload.get("chargePointVendor")
            station.model = payload.get("chargePointModel")

        elif event_type == "Heartbeat":
            station.status = "online"

        elif event_type == "StartTransaction":
            station.status = "online"
            tx = Transaction(
                id=payload["transactionId"],
                station_id=station_id,
                connector_id=payload.get("connectorId", 1),
                id_tag=payload.get("idTag", "UNKNOWN"),
                meter_start=payload.get("meterStart", 0),
                status="Active",
            )
            db.merge(tx)

        elif event_type == "MeterValues":
            tx_id = payload.get("transactionId")
            for mv in payload.get("meterValue", []):
                for sv in mv.get("sampledValue", []):
                    sample = MeterSample(
                        transaction_id=tx_id if tx_id else None,
                        station_id=station_id,
                        value=str(sv.get("value", "")),
                        measurand=sv.get("measurand"),
                        unit=sv.get("unit"),
                    )
                    db.add(sample)

        elif event_type == "StopTransaction":
            tx_id = payload.get("transactionId")
            tx = db.query(Transaction).filter(Transaction.id == tx_id).first()
            if tx:
                meter_stop = payload.get("meterStop", tx.meter_start)
                tx.meter_stop = meter_stop
                tx.energy_wh = max(0, meter_stop - tx.meter_start)
                tx.status = "Completed"
                tx.stop_reason = payload.get("reason")
                tx.stopped_at = datetime.now(timezone.utc)

        db.commit()
        logger.info("Saved event %s for %s", event_type, station_id)
    except Exception:
        db.rollback()
        logger.exception("Failed to process event %s for %s", event_type, station_id)
    finally:
        db.close()


async def redis_listener():
    client = aioredis.from_url(REDIS_URL, decode_responses=True)
    pubsub = client.pubsub()
    await pubsub.subscribe(EVENTS_CHANNEL)
    logger.info("Subscribed to Redis channel '%s' at %s", EVENTS_CHANNEL, REDIS_URL)

    try:
        async for message in pubsub.listen():
            if message["type"] == "message":
                await asyncio.to_thread(process_event_sync, message["data"])
    except asyncio.CancelledError:
        logger.info("Redis listener shutting down")
    finally:
        await pubsub.unsubscribe(EVENTS_CHANNEL)
        await client.aclose()