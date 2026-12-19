"""TOML settings for the gateway."""

import os
import re
import tomllib
from dataclasses import dataclass, field, fields
from pathlib import Path


@dataclass(frozen=True, slots=True)
class GatewayConfig:
    node_id: str = "duo-s-01"
    log_level: str = "INFO"


@dataclass(frozen=True, slots=True)
class CapabilitiesConfig:
    accelerometer: bool = True
    gyroscope: bool = False
    device_motion: bool = False
    magnetometer: bool = False
    pressure: bool = False
    location: bool = False
    air_temperature: bool = True
    relative_humidity: bool = True
    surface_wetness: bool = True
    soil_moisture: bool = True
    battery: bool = False


@dataclass(frozen=True, slots=True)
class SerialConfig:
    device: str = "/dev/ttyS1"
    baudrate: int = 115200
    timeout_s: float = 0.25
    reconnect_s: float = 2.0


@dataclass(frozen=True, slots=True)
class MqttConfig:
    host: str = "localhost"
    port: int = 1883
    client_id: str = ""
    username: str = ""
    password: str = field(default="", repr=False)
    password_env: str = ""
    tls: bool = False
    ca_file: str = ""
    qos: int = 1
    keepalive_s: int = 30
    max_pending: int = 32

    def get_password(self) -> str:
        if self.password_env:
            password = os.environ.get(self.password_env)
            if password is None:
                raise ValueError(f"MQTT password environment variable {self.password_env!r} is unset")
            return password
        return self.password


@dataclass(frozen=True, slots=True)
class HealthConfig:
    motion_timeout_s: float = 4.0
    environment_timeout_s: float = 15.0
    heartbeat_timeout_s: float = 15.0
    diagnostics_interval_s: float = 5.0


@dataclass(frozen=True, slots=True)
class StorageConfig:
    enabled: bool = False
    path: str = "/var/lib/landslided/outbox.db"
    max_pending_mb: int = 256
    min_free_mb: int = 256
    max_age_days: int = 7
    batch_size: int = 32
    flush_interval_s: float = 1.0
    queue_capacity: int = 256
    shutdown_timeout_s: float = 3.0
    clock_sync_file: str = "/run/landslided-clock-synced"


@dataclass(frozen=True, slots=True)
class DeliveryConfig:
    max_inflight: int = 10
    replay_rate_per_sec: float = 10.0


@dataclass(frozen=True, slots=True)
class Config:
    gateway: GatewayConfig
    serial: SerialConfig
    mqtt: MqttConfig
    health: HealthConfig
    storage: StorageConfig = field(default_factory=StorageConfig)
    delivery: DeliveryConfig = field(default_factory=DeliveryConfig)
    capabilities: CapabilitiesConfig = field(default_factory=CapabilitiesConfig)


def section(document: dict, name: str, cls):
    values = document.get(name, {})
    if not isinstance(values, dict):
        raise ValueError(f"{name} must be a TOML table")
    defaults = {item.name: item.default for item in fields(cls)}
    for key, value in values.items():
        if key not in defaults:
            raise ValueError(f"unknown setting {name}.{key}")
        expected = type(defaults[key])
        if type(value) is not expected and not (expected is float and type(value) is int):
            raise ValueError(f"invalid type for {name}.{key}")
    return cls(**values)


def load_config(path: Path) -> Config:
    with path.open("rb") as handle:
        document = tomllib.load(handle)
    if document.keys() - {"gateway", "serial", "mqtt", "health", "storage", "delivery", "capabilities"}:
        raise ValueError("unknown top-level configuration section")

    config = Config(
        section(document, "gateway", GatewayConfig), section(document, "serial", SerialConfig),
        section(document, "mqtt", MqttConfig), section(document, "health", HealthConfig),
        section(document, "storage", StorageConfig), section(document, "delivery", DeliveryConfig),
        section(document, "capabilities", CapabilitiesConfig),
    )
    for item in fields(CapabilitiesConfig):
        if not item.default and getattr(config.capabilities, item.name):
            raise ValueError(f"capabilities.{item.name} has no gateway telemetry pipeline")
    gateway, serial, mqtt, health = config.gateway, config.serial, config.mqtt, config.health
    if not re.fullmatch(r"[A-Za-z0-9_.-]{1,64}", gateway.node_id):
        raise ValueError("gateway.node_id must contain 1–64 letters, digits, dots, underscores or dashes")
    if gateway.log_level.upper() not in {"DEBUG", "INFO", "WARNING", "ERROR", "CRITICAL"}:
        raise ValueError("invalid gateway.log_level")
    if not serial.device or serial.baudrate <= 0 or not 0 < serial.timeout_s <= 2:
        raise ValueError("serial requires a device, positive baud rate and read timeout at most 2 s")
    if not mqtt.host or not 1 <= mqtt.port <= 65535 or mqtt.qos not in (0, 1, 2):
        raise ValueError("invalid MQTT host, port or QoS")
    if not 1 <= mqtt.keepalive_s <= 65535 or mqtt.max_pending <= 0:
        raise ValueError("invalid MQTT keepalive or pending message limit")
    if ((mqtt.password or mqtt.password_env) and not mqtt.username) or (mqtt.password and mqtt.password_env):
        raise ValueError("MQTT password settings require a username and a single password source")
    if mqtt.ca_file and not mqtt.tls:
        raise ValueError("mqtt.ca_file requires mqtt.tls")
    storage, delivery = config.storage, config.delivery
    if (not storage.path or min(storage.max_pending_mb, storage.batch_size, storage.queue_capacity) < 1
            or min(storage.min_free_mb, storage.max_age_days) < 0):
        raise ValueError("invalid storage path or limits")
    if delivery.max_inflight < 1 or (storage.enabled and delivery.max_inflight > mqtt.max_pending):
        raise ValueError("delivery.max_inflight must be positive and fit within mqtt.max_pending when storage is enabled")
    for name, seconds in {
        "serial.reconnect_s": serial.reconnect_s,
        "health.motion_timeout_s": health.motion_timeout_s,
        "health.environment_timeout_s": health.environment_timeout_s,
        "health.heartbeat_timeout_s": health.heartbeat_timeout_s,
        "health.diagnostics_interval_s": health.diagnostics_interval_s,
        "storage.flush_interval_s": storage.flush_interval_s,
        "storage.shutdown_timeout_s": storage.shutdown_timeout_s,
        "delivery.replay_rate_per_sec": delivery.replay_rate_per_sec,
    }.items():
        if not 0 < seconds < float("inf"):
            raise ValueError(f"{name} must be positive and finite")
    return config
