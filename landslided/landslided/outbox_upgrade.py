"""Explicit offline upgrade for the deployed gateway's durable MQTT v1 rows."""

import json
import math
import re
import sqlite3
from contextlib import closing, contextmanager
from dataclasses import dataclass
from datetime import datetime
from pathlib import Path
from time import time

from .config import StorageConfig
from .storage import OUTBOX_VERSION


@dataclass
class Audit:
    records: int = 0
    legacy: int = 0
    final_bytes: int = 0
    past_retention: int = 0


@contextmanager
def _open(path: Path, write: bool):
    # Never create an empty database when the operator supplied the wrong path.
    uri = path.resolve().as_uri() + ("?mode=rw" if write else "?mode=ro")
    try:
        with closing(sqlite3.connect(uri, uri=True, timeout=1, isolation_level=None)) as db, db:
            yield db
    except sqlite3.Error as exc:
        raise RuntimeError(f"outbox {path}: {exc}") from exc


def _version(db: sqlite3.Connection) -> int:
    version = db.execute("PRAGMA user_version").fetchone()[0]
    if version not in (0, OUTBOX_VERSION):
        raise ValueError(f"unsupported outbox version {version}")
    return version


def require_current_outbox(storage: StorageConfig) -> None:
    """Cheap startup guard before MQTT, UART, expiry or eviction can start."""
    path = Path(storage.path)
    if not path.exists():
        return
    with _open(path, False) as db:
        if _version(db) == 0 and db.execute("SELECT 1 FROM outbox LIMIT 1").fetchone():
            raise ValueError("legacy outbox has pending rows. Stop the gateway and run --check-outbox then --migrate-outbox")


def _unique(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("duplicate JSON member")
        result[key] = value
    return result


def _finite(token):
    value = float(token)
    if not math.isfinite(value):
        raise ValueError("nonfinite JSON number")
    return value


def _uint(value, bits):
    return type(value) is int and 0 <= value < 2**bits


def _check_json(value, depth=0):
    # Apply the collector limits to extensions too. An oversized numeric
    # token or deeply nested extension would invalidate the entire packet.
    if depth > 32:
        raise ValueError("JSON nesting exceeds server limit")
    if isinstance(value, dict):
        for child in value.values():
            _check_json(child, depth + 1)
    elif isinstance(value, list):
        for child in value:
            _check_json(child, depth + 1)
    elif type(value) is int:
        _finite(value)


def _measurements(kind: str, data: dict) -> None:
    # Check the actual SSP gateway shapes before allowing broker acknowledgement.
    if kind == "MOT":
        flags = data.get("flags")
        if not _uint(flags, 8) or not all(_uint(data.get(k), 32) for k in ("vibration_events", "impact_events")):
            raise ValueError("invalid MOT flags or counters")
        for bit, field in enumerate(("vibration_active", "impact", "valid", "overrun", "i2c_fault")):
            if data.get(field) is not bool(flags & (1 << bit)):
                raise ValueError(f"inconsistent MOT {field}")
        limits = (("rms_g", 0, 8), ("peak_g", 0, 8), ("roll_deg", -180.001, 180.001),
                  ("pitch_deg", -90.001, 90.001))
        mask = 15 if data["valid"] else 0
    else:
        mask = data.get("valid_mask")
        if not _uint(mask, 8):
            raise ValueError("invalid ENV mask")
        limits = (("temperature_c", -40, 80), ("humidity_percent", 0, 100),
                  ("rain_raw", 0, 4095), ("soil_raw", 0, 4095))
        for field in ("pressure_hpa", "light_lux"):
            value = data.get(field)
            if value is not None and (type(value) not in (int, float) or value < 0 or (field == "pressure_hpa" and value == 0)):
                raise ValueError(f"invalid {field}")
        for field in ("temperature_c", "humidity_percent", "rain_raw", "soil_raw", "pressure_hpa", "light_lux"):
            if field + "_age_s" in data:
                age = data[field + "_age_s"]
                if field not in data or type(age) not in (int, float) or not 0 <= age <= 2147483647:
                    raise ValueError(f"invalid {field} age")
    for bit, (field, low, high) in enumerate(limits):
        if field not in data:
            raise ValueError(f"missing {field}")
        value = data[field]
        if not mask & (1 << bit):
            if value is not None:
                raise ValueError(f"expected null {field}")
        elif type(value) not in (int, float) or not low <= value <= high or (field.endswith("_raw") and type(value) is not int):
            raise ValueError(f"invalid {field}")


def _upgrade(node, record_id, topic, payload):
    if not isinstance(payload, str):
        raise ValueError("expected JSON text")
    m = json.loads(payload, object_pairs_hook=_unique, parse_float=_finite, parse_constant=_finite)
    _check_json(m)
    if not isinstance(m, dict) or type(m.get("schema_version")) is not int or m["schema_version"] != 1:
        raise ValueError("invalid v1 envelope")
    if "source" in m and m["source"] != "gateway":
        raise ValueError("invalid or conflicting source")
    kind = m.get("message_type")
    if kind not in ("MOT", "ENV") or not isinstance(m.get("data"), dict):
        raise ValueError("expected durable MOT or ENV")
    suffix = "motion" if kind == "MOT" else "environment"
    if m.get("node_id") != node or topic != f"slopewatch/v1/nodes/{node}/telemetry/{suffix}":
        raise ValueError("node or topic mismatch")
    if not isinstance(record_id, str) or not record_id or m.get("record_id") != record_id:
        raise ValueError("record_id mismatch")
    for key in ("session_id", "gateway_session_id"):
        if not isinstance(m.get(key), str) or not m[key]:
            raise ValueError(f"invalid {key}")
    if "deployment_mode" in m and m["deployment_mode"] not in ("stationary", "portable"):
        raise ValueError("invalid deployment_mode")
    if "site_id" in m and (not isinstance(m["site_id"], str) or not m["site_id"]):
        raise ValueError("invalid site_id")
    if not _uint(m.get("sequence"), 32) or not _uint(m.get("mcu_uptime_ms"), 32):
        raise ValueError("invalid sequence or MCU uptime")
    stamp = m.get("received_at")
    if not isinstance(stamp, str) or not re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z", stamp):
        raise ValueError("invalid received_at")
    datetime.fromisoformat(stamp)
    _measurements(kind, m["data"])
    if "source" not in m:
        # Preserve every existing token, including numeric spellings used by
        # server replay digests. The parsed top-level object is nonempty.
        start = payload.index("{") + 1
        payload = payload[:start] + '"source":"gateway",' + payload[start:]
    if len(payload.encode("utf-8")) > 32768:
        raise ValueError("payload exceeds server limit")
    return payload


def _rows(db):
    # Finish each SELECT before updating the same table. A bounded batch
    # keeps memory independent of the total backlog on the Duo S.
    select = "SELECT id,record_id,topic,payload,qos,created_at,clock_trusted,protected,size FROM outbox"
    rows = db.execute(select + " ORDER BY id LIMIT 128").fetchall()
    while rows:
        yield from rows
        rows = db.execute(select + " WHERE id>? ORDER BY id LIMIT 128", (rows[-1][0],)).fetchall()


def audit_outbox(storage: StorageConfig, node: str, *, migrate: bool = False) -> Audit:
    """Stream one consistent snapshot. Any failure rolls back the entire upgrade."""
    result = Audit()
    cutoff = time() - storage.max_age_days * 86400
    with _open(Path(storage.path), migrate) as db:
        if migrate:
            db.execute("PRAGMA synchronous=FULL")
        db.execute("BEGIN IMMEDIATE" if migrate else "BEGIN")
        version = _version(db)
        for row_id, rid, topic, payload, qos, created, trusted, protected, size in _rows(db):
            try:
                if (qos != 1 or trusted not in (0, 1) or protected not in (0, 1)
                        or type(created) not in (int, float) or not math.isfinite(created)):
                    raise ValueError("invalid delivery metadata")
                updated = _upgrade(node, rid, topic, payload)
                topic_size = len(topic.encode("utf-8"))
                if size != topic_size + len(payload.encode("utf-8")):
                    raise ValueError("inconsistent stored byte count")
            except (ValueError, RecursionError, OverflowError) as exc:
                raise ValueError(f"outbox row {row_id}: {exc}. No changes committed") from exc
            new_size = topic_size + len(updated.encode("utf-8"))
            result.records += 1
            result.final_bytes += new_size
            if storage.max_age_days and trusted and created < cutoff:
                result.past_retention += 1
            if updated != payload:
                result.legacy += 1
                if migrate:
                    change = db.execute("UPDATE outbox SET payload=?,size=? WHERE id=?", (updated, new_size, row_id))
                    if change.rowcount != 1:
                        raise ValueError(f"outbox row {row_id} was not updated. No changes committed")
        if migrate and version != OUTBOX_VERSION:
            db.execute(f"PRAGMA user_version={OUTBOX_VERSION}")
    return result
