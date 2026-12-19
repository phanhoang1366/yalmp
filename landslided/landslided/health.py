"""MCU session tracking and monotonic health checks."""

from dataclasses import dataclass
from uuid import uuid4

from .config import HealthConfig
from .models import Environment, Heartbeat, Message, Motion
from .protocol import UINT32_MAX

HALF_RANGE = 1 << 31


@dataclass(slots=True)
class SequenceStats:
    missing_frames: int = 0
    duplicate_frames: int = 0
    out_of_order_frames: int = 0
    suspected_mcu_restarts: int = 0


class SequenceTracker:
    def __init__(self) -> None:
        self.stats = SequenceStats()
        self.session_id = uuid4().hex
        self.last_sequence: int | None = None
        self._uptime: dict[str, int] = {}

    def observe(self, message: Message) -> bool:
        trusted_uptime = isinstance(message, Heartbeat) or (
            isinstance(message, Motion) and message.valid
        ) or (isinstance(message, Environment) and bool(message.valid_mask & 0x0F))
        previous_uptime = self._uptime.get(message.kind)
        uptime_backwards = trusted_uptime and previous_uptime is not None and (
            (message.mcu_uptime_ms - previous_uptime) & UINT32_MAX
        ) >= HALF_RANGE

        if self.last_sequence is not None:
            distance = (message.sequence - self.last_sequence) & UINT32_MAX
            # Snapshot timestamps can lag the preceding frame. Compare within a type.
            if uptime_backwards and (isinstance(message, Heartbeat) or distance >= HALF_RANGE):
                self.stats.suspected_mcu_restarts += 1
                self.session_id = uuid4().hex
                self._uptime.clear()
            elif distance == 0:
                self.stats.duplicate_frames += 1
                return False
            elif distance >= HALF_RANGE:
                self.stats.out_of_order_frames += 1
                return False
            else:
                self.stats.missing_frames += distance - 1

        self.last_sequence = message.sequence
        if trusted_uptime:
            self._uptime[message.kind] = message.mcu_uptime_ms
        return True


class Health:
    def __init__(self, config: HealthConfig) -> None:
        self.config = config
        self.last_received: dict[str, float] = {}
        self._capture_uptime: dict[str, int] = {}
        self._last_valid: dict[str, float] = {}
        self.heartbeat: Heartbeat | None = None

    def reset_measurements(self) -> None:
        self.last_received.clear()
        self._capture_uptime.clear()
        self._last_valid.clear()
        self.heartbeat = None

    def observe(self, message: Message, now: float) -> None:
        self.last_received[message.kind] = now
        if isinstance(message, Heartbeat):
            self.heartbeat = message
            return

        if isinstance(message, Motion):
            measurements = {"motion": message.valid}
        elif isinstance(message, Environment):
            measurements = {
                "temperature": message.temperature_c is not None,
                "humidity": message.humidity_percent is not None,
                "rain": message.rain_raw is not None,
                "soil": message.soil_raw is not None,
            }
        else:
            return

        for name, valid in measurements.items():
            if not valid:
                self._last_valid.pop(name, None)
                self._capture_uptime.pop(name, None)
            elif self._capture_uptime.get(name) != message.mcu_uptime_ms:
                self._capture_uptime[name] = message.mcu_uptime_ms
                self._last_valid[name] = now

    def report(self, now: float, serial_connected: bool, mqtt_connected: bool) -> dict:
        def stale(timestamps: dict[str, float], key: str, timeout: float) -> bool:
            return key not in timestamps or now - timestamps[key] >= timeout

        environment = {
            name: stale(self._last_valid, name, self.config.environment_timeout_s)
            for name in ("temperature", "humidity", "rain", "soil")
        }
        return {
            "serial_connected": serial_connected,
            "mqtt_connected": mqtt_connected,
            "motion_stale": not serial_connected or stale(self._last_valid, "motion", self.config.motion_timeout_s),
            "environment_stale": not serial_connected or all(environment.values()),
            "environment_fields_stale": {
                name: not serial_connected or expired for name, expired in environment.items()
            },
            "heartbeat_missing": not serial_connected or stale(self.last_received, "HB", self.config.heartbeat_timeout_s),
            "last_received_age_s": {
                kind: round(now - self.last_received[kind], 3) if kind in self.last_received else None
                for kind in ("MOT", "ENV", "HB")
            },
        }
