"""SQLite outbox. All access belongs to the delivery worker."""

import logging
import shutil
import sqlite3
from dataclasses import dataclass
from pathlib import Path
from threading import Lock
from time import monotonic, time

from .config import StorageConfig

LOG = logging.getLogger(__name__)
MIB = 1024 * 1024
OUTBOX_VERSION = 1  # All stored packets have an explicit gateway source.


class StorageClock:
    """Trust UTC after a boot-local sync marker, until an unconfirmed clock step."""

    def __init__(self, marker: str) -> None:
        self._marker = Path(marker) if marker else None
        self._lock = Lock()
        self._previous = None
        self._rejected = None

    def read(self) -> tuple[float, bool]:
        with self._lock:
            wall, steady = time(), monotonic()
            try:
                stat = self._marker.stat() if self._marker is not None else None
            except OSError:
                stat = None
            token = (stat.st_ino, stat.st_mtime_ns) if stat is not None else None
            if self._previous is not None:
                before, previous_steady, previous_token = self._previous
                if token and token == previous_token and abs((wall - before) - (steady - previous_steady)) > 5:
                    self._rejected = token
            self._previous = wall, steady, token
            return wall, bool(token and token != self._rejected and wall >= 1735689600)


@dataclass(frozen=True, slots=True)
class Outgoing:
    record_id: str
    topic: str
    payload: str
    created_at: float
    clock_trusted: bool
    protected: bool

    @property
    def size(self) -> int:
        return len(self.topic.encode("utf-8")) + len(self.payload.encode("utf-8"))


class Outbox:
    def __init__(self, config: StorageConfig) -> None:
        self.path = Path(config.path)
        self.path.parent.mkdir(parents=True, exist_ok=True)
        self.config = config
        self.db = sqlite3.connect(self.path, timeout=0.25, isolation_level="IMMEDIATE")
        try:
            mode = self.db.execute("PRAGMA journal_mode=WAL").fetchone()[0]
            if mode.lower() != "wal":
                raise sqlite3.OperationalError(f"outbox requires WAL, got {mode}")
            self.db.execute("PRAGMA synchronous=FULL")
            sync = self.db.execute("PRAGMA synchronous").fetchone()[0]
            if sync != 2:
                raise sqlite3.OperationalError(f"outbox requires synchronous=FULL, got {sync}")
            checkpoint_threshold = self.db.execute("PRAGMA wal_autocheckpoint=256").fetchone()[0]
            self.db.execute("""CREATE TABLE IF NOT EXISTS outbox (
                id INTEGER PRIMARY KEY AUTOINCREMENT, record_id TEXT NOT NULL UNIQUE,
                topic TEXT NOT NULL, payload TEXT NOT NULL, qos INTEGER NOT NULL CHECK(qos = 1),
                created_at REAL NOT NULL, clock_trusted INTEGER NOT NULL,
                protected INTEGER NOT NULL, size INTEGER NOT NULL
            )""")
            self.db.execute("CREATE INDEX IF NOT EXISTS outbox_priority ON outbox(protected, id)")
            self.db.execute("CREATE INDEX IF NOT EXISTS outbox_age ON outbox(clock_trusted, created_at)")
            self.count, self.size = self.db.execute("SELECT count(*), coalesce(sum(size), 0) FROM outbox").fetchone()
            version = self.db.execute("PRAGMA user_version").fetchone()[0]
            if version == 0 and not self.count:
                self.db.execute(f"PRAGMA user_version={OUTBOX_VERSION}")
            elif version != OUTBOX_VERSION:
                raise sqlite3.OperationalError("outbox needs offline inspection with --check-outbox")
        except BaseException:
            self.db.close()
            raise
        LOG.info("Outbox %s using SQLite %s, journal=%s, synchronous=%d, autocheckpoint=%d pages",
                 self.path, sqlite3.sqlite_version, mode, sync, checkpoint_threshold)

    def close(self) -> None:
        self.db.close()

    def free_bytes(self) -> int:
        return shutil.disk_usage(self.path.parent).free

    @staticmethod
    def _exclude(active) -> tuple[str, tuple]:
        values = tuple(active)
        if not values:
            return "", values
        return " AND id NOT IN (" + ",".join("?" for _ in values) + ")", values

    def append(self, records: list[Outgoing], active) -> tuple[int, int, int]:
        """Return committed, capacity-rejected and evicted counts after commit."""
        budget = self.config.max_pending_mb * MIB
        if self.free_bytes() <= self.config.min_free_mb * MIB:
            return 0, len(records), 0
        used = self.size
        committed = rejected = evicted = 0
        exclusion, parameters = self._exclude(active)
        with self.db:
            # Lock before choosing victims so eviction and replacement are atomic.
            self.db.execute("BEGIN IMMEDIATE")
            for record in records:
                size = record.size
                needed = used + size - budget
                victims = []
                freed = 0
                if size <= budget and needed > 0:
                    for row in self.db.execute(
                        "SELECT id, size FROM outbox WHERE protected <= ?" + exclusion + " ORDER BY protected, id",
                        (record.protected, *parameters),
                    ):
                        victims.append(row)
                        freed += row[1]
                        if freed >= needed:
                            break
                if size > budget or freed < needed:
                    rejected += 1
                    continue
                self.db.executemany("DELETE FROM outbox WHERE id = ?", ((row[0],) for row in victims))
                self.db.execute(
                    "INSERT INTO outbox(record_id, topic, payload, qos, created_at, clock_trusted, protected, size) "
                    "VALUES (?, ?, ?, 1, ?, ?, ?, ?)",
                    (record.record_id, record.topic, record.payload, record.created_at,
                     record.clock_trusted, record.protected, size),
                )
                committed += 1
                evicted += len(victims)
                used += size - freed
        self.count += committed - evicted
        self.size = used
        return committed, rejected, evicted

    def next_record(self, active, cutoff: float | None = None) -> tuple | None:
        exclusion, parameters = self._exclude(active)
        if cutoff is not None:
            exclusion += " AND (clock_trusted = 0 OR created_at >= ?)"
            parameters += (cutoff,)
        return self.db.execute(
            "SELECT id, topic, payload, qos FROM outbox WHERE 1" + exclusion + " ORDER BY id LIMIT 1", parameters,
        ).fetchone()

    def latest_id(self) -> int:
        return self.db.execute("SELECT coalesce(max(id), 0) FROM outbox").fetchone()[0]

    def acknowledge(self, ids: list[int]) -> int:
        deleted = size = 0
        with self.db:
            for row_id in ids:
                row = self.db.execute("DELETE FROM outbox WHERE id = ? RETURNING size", (row_id,)).fetchone()
                if row is not None:
                    deleted += 1
                    size += row[0]
        self.count -= deleted
        self.size -= size
        return deleted

    def expire(self, now: float, trusted: bool, active) -> int:
        if not trusted or not self.config.max_age_days:
            return 0
        cutoff = now - self.config.max_age_days * 86400
        exclusion, parameters = self._exclude(active)
        with self.db:
            rows = self.db.execute(
                "DELETE FROM outbox WHERE id IN (SELECT id FROM outbox WHERE clock_trusted = 1 AND created_at < ?"
                + exclusion + " ORDER BY created_at LIMIT ?) RETURNING size",
                (cutoff, *parameters, self.config.batch_size),
            ).fetchall()
        self.count -= len(rows)
        self.size -= sum(row[0] for row in rows)
        return len(rows)

    def checkpoint(self) -> None:
        self.db.execute("PRAGMA wal_checkpoint(PASSIVE)").fetchone()

    def report(self, now: float, trusted: bool) -> dict:
        oldest = self.db.execute("SELECT created_at, clock_trusted FROM outbox ORDER BY id LIMIT 1").fetchone()
        wal = self.path.with_name(self.path.name + "-wal")
        return {
            "pending_records": self.count, "pending_bytes": self.size,
            "oldest_pending_age_s": (int(now - oldest[0]) if trusted and oldest and oldest[1] and now >= oldest[0] else None),
            "database_bytes": self.path.stat().st_size,
            "wal_bytes": wal.stat().st_size if wal.exists() else 0,
            "free_disk_bytes": self.free_bytes(),
        }
