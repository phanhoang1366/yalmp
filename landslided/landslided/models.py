"""SSP v1 messages and the MQTT telemetry envelope."""

from dataclasses import asdict, dataclass
from typing import ClassVar


@dataclass(frozen=True, slots=True)
class Message:
    sequence: int
    mcu_uptime_ms: int
    kind: ClassVar[str]
    topic: ClassVar[str]

    def payload(self) -> dict:
        fields = asdict(self)
        del fields["sequence"], fields["mcu_uptime_ms"]
        return fields


@dataclass(frozen=True, slots=True)
class Motion(Message):
    kind: ClassVar[str] = "MOT"
    topic: ClassVar[str] = "telemetry/motion"
    rms_g: float | None
    peak_g: float | None
    roll_deg: float | None
    pitch_deg: float | None
    flags: int
    vibration_events: int
    impact_events: int

    @property
    def valid(self) -> bool:
        return bool(self.flags & 0x04)

    def payload(self) -> dict:
        return {
            **Message.payload(self),
            "valid": self.valid,
            "vibration_active": bool(self.flags & 0x01),
            "impact": bool(self.flags & 0x02),
            "overrun": bool(self.flags & 0x08),
            "i2c_fault": bool(self.flags & 0x10),
        }


@dataclass(frozen=True, slots=True)
class Environment(Message):
    kind: ClassVar[str] = "ENV"
    topic: ClassVar[str] = "telemetry/environment"
    temperature_c: float | None
    humidity_percent: float | None
    rain_raw: int | None
    soil_raw: int | None
    valid_mask: int


@dataclass(frozen=True, slots=True)
class Heartbeat(Message):
    kind: ClassVar[str] = "HB"
    topic: ClassVar[str] = "diagnostics"
    free_heap_bytes: int
    flags: int

    def payload(self) -> dict:
        return {**Message.payload(self), "uart_tx_error": bool(self.flags & 0x01)}


def identity(node_id: str) -> dict:
    return {"schema_version": 1, "node_id": node_id, "source": "gateway"}


def envelope(message: Message, node_id: str, session_id: str, received_at: str) -> dict:
    return {
        **identity(node_id),
        "message_type": message.kind,
        "sequence": message.sequence,
        "mcu_uptime_ms": message.mcu_uptime_ms,
        "received_at": received_at,
        "session_id": session_id,
        "data": message.payload(),
    }
