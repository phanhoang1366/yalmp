"""Bounded ingestion and a single owner for durable MQTT delivery."""

import json
import logging
import sqlite3
from queue import Empty, Full, Queue
from threading import Event, Thread
from time import monotonic
from uuid import uuid4

from .config import DeliveryConfig, StorageConfig
from .mqtt_client import MqttPublisher
from .storage import MIB, Outbox, Outgoing, StorageClock

LOG = logging.getLogger(__name__)


class DeliveryWorker:
    def __init__(self, storage: StorageConfig, delivery: DeliveryConfig, publisher: MqttPublisher) -> None:
        self.storage, self.delivery, self.publisher = storage, delivery, publisher
        self.clock = StorageClock(storage.clock_sync_file)
        self._queue: Queue[Outgoing] = Queue(storage.queue_capacity)
        self._stop = Event()
        self._thread = Thread(target=self._run, name="sqlite-outbox", daemon=True)
        self._active = {}
        self._acked: set[int] = set()
        self._queue_overflows = 0
        self._storage_stats = dict(committed_records=0, write_rejections=0, capacity_rejections=0,
                                   expired_records=0, capacity_evictions=0, shutdown_uncommitted=0)
        self._delivery_stats = dict(publish_attempts=0, acknowledged=0, removed=0, replayed=0)
        self._status = {"healthy": False}
        self._snapshot = self._report()
        self._deadline = 0.0
        self._next_send = 0.0
        self._connections = 0
        self._backlog_id = 0
        self._write_failed = False

    def start(self) -> None:
        self._thread.start()

    def enqueue(self, topic: str, payload: dict, wall: float, trusted: bool) -> bool:
        if payload.get("source") != "gateway":
            raise ValueError("durable records require an explicit gateway source")
        record_id = uuid4().hex
        data = payload["data"]
        protected = payload["message_type"] == "MOT" and (data["impact"] or data["vibration_active"])
        serialized = json.dumps({**payload, "record_id": record_id}, separators=(",", ":"), allow_nan=False)
        try:
            self._queue.put_nowait(Outgoing(record_id, topic, serialized, wall, trusted, protected))
        except Full:
            self._queue_overflows += 1
            return False
        return True

    def close(self) -> None:
        self._deadline = monotonic() + self.storage.shutdown_timeout_s
        self._stop.set()
        if self._thread.ident is not None:
            self._thread.join(timeout=self.storage.shutdown_timeout_s)
        if self._thread.is_alive():
            LOG.warning("Outbox shutdown bound reached; some queued records may be uncommitted")

    def report(self) -> dict:
        snapshot = self._snapshot
        return {"storage": {**snapshot["storage"], "queue_overflows": self._queue_overflows},
                "delivery": snapshot["delivery"]}

    def _report(self) -> dict:
        return {"storage": {**self._status, **self._storage_stats},
                "delivery": {**self._delivery_stats, "inflight": len(self._active) - len(self._acked),
                             "acknowledged_pending_removal": len(self._acked),
                             "reconnects": max(0, self.publisher.connections - 1)}}

    def _unhealthy(self, exc: Exception) -> None:
        if self._status.get("error") != str(exc):
            LOG.error("Outbox unavailable or storage operation failed: %s", exc)
        self._status.update(healthy=False, error=str(exc))

    def _flush(self, outbox: Outbox | None, batch: list[Outgoing]) -> None:
        if not batch:
            return
        try:
            if outbox is None:
                self._storage_stats["write_rejections"] += len(batch)
                return
            inserted, rejected, evicted = outbox.append(batch, self._active)
            if inserted:
                self._write_failed = False
            self._storage_stats["committed_records"] += inserted
            self._storage_stats["capacity_rejections"] += rejected
            self._storage_stats["capacity_evictions"] += evicted
        except (sqlite3.Error, OSError) as exc:
            self._unhealthy(exc)
            self._write_failed = True
            self._storage_stats["write_rejections"] += len(batch)
        finally:
            batch.clear()

    def _acknowledge(self, outbox: Outbox) -> None:
        for row_id, receipt in self._active.items():
            if row_id not in self._acked and receipt.is_published():
                self._acked.add(row_id)
                self._delivery_stats["acknowledged"] += 1
        if self._acked:
            self._delivery_stats["removed"] += outbox.acknowledge(list(self._acked))
            for row_id in self._acked:
                del self._active[row_id]
            self._acked.clear()

    def _deliver(self, outbox: Outbox, now: float) -> None:
        if not self.publisher.connected or len(self._active) >= self.delivery.max_inflight or now < self._next_send:
            return
        if self.publisher.connections != self._connections:
            self._backlog_id = outbox.latest_id()
            self._connections = self.publisher.connections
        wall, trusted = self.clock.read()
        cutoff = wall - self.storage.max_age_days * 86400 if trusted and self.storage.max_age_days else None
        row = outbox.next_record(self._active, cutoff)
        if row is None:
            return
        row_id, topic, payload, qos = row
        self._next_send = now + 1.0 / self.delivery.replay_rate_per_sec
        self._delivery_stats["publish_attempts"] += 1
        receipt = self.publisher.publish_durable(topic, payload, qos)
        if receipt is not None:
            # The receipt is per publication, even when a numeric MQTT MID is reused.
            self._active[row_id] = receipt
            self._delivery_stats["replayed"] += int(row_id <= self._backlog_id)

    def _run(self) -> None:
        outbox = None
        batch = []
        flush_at = retry_at = report_at = checkpoint_at = 0.0
        try:
            while not self._stop.is_set():
                now = monotonic()
                if outbox is None and now >= retry_at:
                    try:
                        outbox = Outbox(self.storage)
                    except (sqlite3.Error, OSError) as exc:
                        self._unhealthy(exc)
                        retry_at = now + 1
                try:
                    record = self._queue.get(timeout=min(0.05, 1 / self.delivery.replay_rate_per_sec))
                    if not batch:
                        flush_at = monotonic() + self.storage.flush_interval_s
                    batch.append(record)
                except Empty:
                    pass

                now = monotonic()
                if len(batch) >= self.storage.batch_size or (batch and now >= flush_at):
                    self._flush(outbox, batch)
                if outbox is not None:
                    try:
                        self._acknowledge(outbox)
                        if now >= report_at:
                            report_at = now + 1
                            wall, trusted = self.clock.read()
                            self._storage_stats["expired_records"] += outbox.expire(wall, trusted, self._active)
                            if now >= checkpoint_at:
                                outbox.checkpoint()
                                checkpoint_at = now + 30
                            storage_report = outbox.report(wall, trusted)
                            healthy = not self._write_failed and storage_report["free_disk_bytes"] > self.storage.min_free_mb * MIB
                            self._status = {**storage_report, "healthy": healthy, "clock_trusted": trusted}
                        if not self._stop.is_set():
                            self._deliver(outbox, now)
                    except (sqlite3.Error, OSError, RuntimeError, ValueError) as exc:
                        self._unhealthy(exc)
                self._snapshot = self._report()
        finally:
            if batch and monotonic() < self._deadline:
                self._flush(outbox, batch)
            while monotonic() < self._deadline:
                try:
                    batch.append(self._queue.get_nowait())
                except Empty:
                    break
                if len(batch) >= self.storage.batch_size:
                    self._flush(outbox, batch)
            if batch and monotonic() < self._deadline:
                self._flush(outbox, batch)
            if batch or not self._queue.empty():
                count = len(batch) + self._queue.qsize()
                self._storage_stats["shutdown_uncommitted"] += count
                LOG.warning("Shutdown left %d uncommitted records", count)
            if outbox is not None:
                try:
                    if monotonic() < self._deadline:
                        self._acknowledge(outbox)
                except (sqlite3.Error, OSError, RuntimeError, ValueError) as exc:
                    self._unhealthy(exc)
                finally:
                    outbox.close()
            self._snapshot = self._report()
