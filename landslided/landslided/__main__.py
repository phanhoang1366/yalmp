"""Run the SlopeWatch live gateway."""

from __future__ import annotations

import argparse
import logging
import signal
from dataclasses import asdict
from datetime import datetime, timezone
from pathlib import Path
from threading import Event
from time import monotonic
from typing import TYPE_CHECKING
from uuid import uuid4

from .config import Config, load_config
from .health import Health, SequenceTracker
from .models import Heartbeat, envelope, identity
from .mqtt_client import MqttPublisher
from .serial_rx import SerialReceiver

LOG = logging.getLogger("landslided")

if TYPE_CHECKING:
    from .delivery import DeliveryWorker


def utc_now(wall: float | None = None) -> str:
    value = datetime.now(timezone.utc) if wall is None else datetime.fromtimestamp(wall, timezone.utc)
    return value.isoformat(timespec="milliseconds").replace("+00:00", "Z")


def publish_diagnostics(publisher: MqttPublisher, serial: SerialReceiver, tracker: SequenceTracker,
                        health: Health, diagnostics: dict, now: float, delivery: DeliveryWorker | None) -> None:
    last_heartbeat = health.heartbeat
    diagnostics.update(
        health=health.report(now, serial.connected, publisher.connected),
        last_heartbeat=(None if last_heartbeat is None else {
            "sequence": last_heartbeat.sequence, "mcu_uptime_ms": last_heartbeat.mcu_uptime_ms,
            **last_heartbeat.payload(),
        }),
        statistics={
            **asdict(serial.parser.stats), **asdict(tracker.stats),
            "serial_disconnects": serial.disconnects, "serial_open_failures": serial.open_failures,
            "mqtt_dropped": publisher.dropped, "mqtt_pending": publisher.pending,
        },
    )
    if delivery is not None:
        diagnostics.update(delivery.report())
    publisher.publish("diagnostics", diagnostics)


def run(config: Config, stop: Event) -> None:
    if config.storage.enabled:
        from .outbox_upgrade import require_current_outbox

        require_current_outbox(config.storage)
    node = config.gateway.node_id
    gateway_session_id = uuid4().hex
    serial = SerialReceiver(config.serial)
    publisher = MqttPublisher(config.mqtt, node, gateway_session_id, config.capabilities)
    delivery = None
    if config.storage.enabled:
        from .delivery import DeliveryWorker

        delivery = DeliveryWorker(config.storage, config.delivery, publisher)
    tracker = SequenceTracker()
    health = Health(config.health)
    next_report = monotonic()
    last_state = None

    try:
        publisher.start()
        if delivery is not None:
            delivery.start()
        while not stop.is_set():
            was_connected = serial.connected
            messages = serial.poll()
            if stop.is_set():
                break
            if was_connected and not serial.connected:
                health.reset_measurements()
            publisher.announce()
            now = monotonic()
            wall, trusted = delivery.clock.read() if delivery is not None else (None, False)
            received_at = utc_now(wall)
            heartbeat_received = False

            for message in messages:
                previous_session = tracker.session_id
                if not tracker.observe(message):
                    continue
                if tracker.session_id != previous_session:
                    health.reset_measurements()
                    LOG.warning("Suspected MCU restart at sequence %d", message.sequence)
                health.observe(message, now)
                payload = envelope(message, node, tracker.session_id, received_at)
                payload["gateway_session_id"] = gateway_session_id
                if isinstance(message, Heartbeat):
                    publish_diagnostics(publisher, serial, tracker, health, payload, now, delivery)
                    heartbeat_received = True
                elif delivery is not None:
                    delivery.enqueue(publisher.topic(message.topic), payload, wall, trusted)
                else:
                    publisher.publish(message.topic, payload)

            report = health.report(now, serial.connected, publisher.connected)
            state = tuple(report[key] for key in (
                "serial_connected", "mqtt_connected", "motion_stale", "environment_stale", "heartbeat_missing",
            ))
            if state != last_state:
                LOG.info("Health serial=%s mqtt=%s motion_stale=%s environment_stale=%s heartbeat_missing=%s", *state)
                last_state = state
                next_report = now

            if heartbeat_received:
                next_report = now + config.health.diagnostics_interval_s
            elif now >= next_report:
                diagnostics = {
                    **identity(node), "session_id": tracker.session_id,
                    "gateway_session_id": gateway_session_id,
                    "message_type": "HEALTH", "reported_at": received_at,
                }
                publish_diagnostics(publisher, serial, tracker, health, diagnostics, now, delivery)
                next_report = now + config.health.diagnostics_interval_s

            if not serial.connected:
                stop.wait(0.1)
    finally:
        serial.close()
        if delivery is not None:
            delivery.close()
        publisher.close()


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--config", type=Path, default=Path("config.toml"))
    actions = parser.add_mutually_exclusive_group()
    actions.add_argument("--check-config", action="store_true", help="validate configuration and exit")
    actions.add_argument("--check-outbox", action="store_true", help="inspect the offline outbox read-only and exit")
    actions.add_argument("--migrate-outbox", action="store_true", help="upgrade the offline outbox atomically and exit")
    args = parser.parse_args()
    logging.basicConfig(format="%(asctime)s %(levelname)s %(name)s %(message)s", level=logging.INFO)
    try:
        config = load_config(args.config)
        if args.check_outbox or args.migrate_outbox:
            from .outbox_upgrade import audit_outbox
            from .storage import MIB

            audit = audit_outbox(config.storage, config.gateway.node_id, migrate=args.migrate_outbox)
            LOG.info("Outbox %s rows=%d %s=%d final_bytes=%d past_retention=%d",
                     config.storage.path, audit.records, "migrated" if args.migrate_outbox else "needs_source",
                     audit.legacy, audit.final_bytes, audit.past_retention)
            if audit.final_bytes > config.storage.max_pending_mb * MIB or audit.past_retention:
                LOG.warning("Review capacity and age limits before startup to avoid eviction or expiry")
            return 0
        config.mqtt.get_password()
        logging.getLogger().setLevel(config.gateway.log_level.upper())
        if args.check_config:
            LOG.info("Configuration valid for %s", config.gateway.node_id)
            return 0
        stop = Event()

        def request_stop(signum, frame) -> None:
            stop.set()

        signal.signal(signal.SIGINT, request_stop)
        signal.signal(signal.SIGTERM, request_stop)
        run(config, stop)
    except (ValueError, OSError, ImportError, RuntimeError) as exc:
        LOG.error("Gateway failed: %s", exc)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
