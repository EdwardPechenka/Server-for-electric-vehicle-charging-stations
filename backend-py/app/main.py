import asyncio
import logging
from contextlib import asynccontextmanager

from fastapi import Depends, FastAPI
from sqlalchemy.orm import Session

from app.database import Base, engine, get_db
from app.models import MeterSample, Station, Transaction
from app.worker import redis_listener

logging.basicConfig(level=logging.INFO, format="%(asctime)s [%(levelname)s] %(name)s: %(message)s")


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