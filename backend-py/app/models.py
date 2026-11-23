from datetime import datetime, timezone
from sqlalchemy import Column, DateTime, ForeignKey, Integer, String
from app.database import Base


def utcnow():
    return datetime.now(timezone.utc)


class Station(Base):
    __tablename__ = "stations"

    id = Column(String, primary_key=True, index=True)
    vendor = Column(String, nullable=True)
    model = Column(String, nullable=True)
    status = Column(String, default="offline")  # online / offline
    last_seen = Column(DateTime(timezone=True), default=utcnow)


class Transaction(Base):
    __tablename__ = "transactions"

    id = Column(Integer, primary_key=True, index=True)  # transactionId из Redis
    station_id = Column(String, ForeignKey("stations.id"), nullable=False, index=True)
    connector_id = Column(Integer, nullable=False)
    id_tag = Column(String, nullable=False)
    meter_start = Column(Integer, nullable=False)
    meter_stop = Column(Integer, nullable=True)
    energy_wh = Column(Integer, default=0)
    status = Column(String, default="Active")  # Active / Completed
    stop_reason = Column(String, nullable=True)
    started_at = Column(DateTime(timezone=True), default=utcnow)
    stopped_at = Column(DateTime(timezone=True), nullable=True)


class MeterSample(Base):
    __tablename__ = "meter_samples"

    id = Column(Integer, primary_key=True, autoincrement=True)
    transaction_id = Column(Integer, ForeignKey("transactions.id"), nullable=True, index=True)
    station_id = Column(String, ForeignKey("stations.id"), nullable=False)
    value = Column(String, nullable=False)
    measurand = Column(String, nullable=True)
    unit = Column(String, nullable=True)
    recorded_at = Column(DateTime(timezone=True), default=utcnow)