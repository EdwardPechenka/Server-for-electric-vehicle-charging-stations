import asyncio
import logging
import os
import socket
import time
from contextlib import asynccontextmanager
from pathlib import Path
from urllib.parse import urlparse

from fastapi import Depends, FastAPI, Request
from fastapi.responses import FileResponse
from sqlalchemy.orm import Session

from app.database import Base, engine, get_db
from app.models import MeterSample, Station, Transaction
from app.worker import redis_listener

logging.basicConfig(level=logging.INFO, format="%(asctime)s [%(levelname)s] %(name)s: %(message)s")

STATIC_DIR = Path(__file__).resolve().parent / "static"


@asynccontextmanager
async def lifespan(app: FastAPI):
    Base.metadata.create_all(bind=engine)
    listener_task = asyncio.create_task(redis_listener())
    yield
    listener_task.cancel()
    try:
        await listener_task
    except asyncio.CancelledError:
        pass


app = FastAPI(title="EV CSMS Backend API", version="1.0.0", lifespan=lifespan)


def parse_host_port(url_str: str, default_host: str, default_port: int) -> tuple[str, int]:
    if not url_str:
        return default_host, default_port
    try:
        parsed = urlparse(url_str if "://" in url_str else f"tcp://{url_str}")
        return parsed.hostname or default_host, parsed.port or default_port
    except Exception:
        return default_host, default_port


def probe_tcp(service: str, host: str, port: int, protocol: str) -> dict:
    resolved_ip = None
    reachable = False
    rtt_ms = None
    error = None

    t0 = time.perf_counter()
    try:
        resolved_ip = socket.gethostbyname(host)
        with socket.create_connection((resolved_ip, port), timeout=1.0):
            reachable = True
            rtt_ms = round((time.perf_counter() - t0) * 1000, 2)
    except Exception as exc:
        error = str(exc)

    return {
        "service": service,
        "dns_name": host,
        "port": port,
        "protocol": protocol,
        "resolved_ip": resolved_ip or "unresolved",
        "reachable": reachable,
        "rtt_ms": rtt_ms,
        "error": error,
    }


@app.get("/", include_in_schema=False)
def dashboard():
    return FileResponse(STATIC_DIR / "index.html")


@app.get("/healthz")
def healthz():
    return {"status": "ok"}


@app.get("/api/stations")
def list_stations(db: Session = Depends(get_db)):
    return db.query(Station).all()


@app.get("/api/transactions")
def list_transactions(db: Session = Depends(get_db)):
    return db.query(Transaction).order_by(Transaction.id.desc()).all()


@app.get("/api/transactions/{tx_id}/samples")
def list_samples(tx_id: int, db: Session = Depends(get_db)):
    return db.query(MeterSample).filter(MeterSample.transaction_id == tx_id).all()


@app.get("/api/network-diagnostics")
def network_diagnostics(request: Request):
    db_host, db_port = parse_host_port(os.getenv("DATABASE_URL", ""), "postgres", 5432)
    redis_host, redis_port = parse_host_port(os.getenv("REDIS_URL", ""), "redis", 6379)

    gw_host = os.getenv("CSMS_GATEWAY_HOST", "gateway")
    raw_gw_port = os.getenv("CSMS_GATEWAY_PORT") or os.getenv("GATEWAY_SERVICE_PORT") or "8080"
    try:
        gw_port = int(raw_gw_port)
    except ValueError:
        gw_port = 8080

    hostname = socket.gethostname()
    try:
        pod_ip = socket.gethostbyname(hostname)
    except Exception:
        pod_ip = "unknown"

    client_ip = request.headers.get("x-forwarded-for") or (
        request.client.host if request.client else "unknown"
    )

    probes = [
        probe_tcp("OCPP Gateway (Go)", gw_host, gw_port, "TCP / WebSocket (OCPP 1.6-J)"),
        probe_tcp("Redis Broker", redis_host, redis_port, "TCP / RESP (Pub/Sub)"),
        probe_tcp("PostgreSQL 16", db_host, db_port, "TCP / PostgreSQL"),
    ]

    return {
        "runtime": "Azure AKS (Kubernetes)" if os.getenv("KUBERNETES_SERVICE_HOST") else "Local Docker Compose",
        "pod_hostname": hostname,
        "pod_ip": pod_ip,
        "client_ip": client_ip,
        "entry_host": request.headers.get("host", "localhost"),
        "probes": probes,
    }