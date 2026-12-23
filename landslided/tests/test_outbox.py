import json
import sqlite3
import subprocess
import sys
import unittest
from dataclasses import replace
from pathlib import Path
from time import monotonic, sleep
from unittest.mock import Mock, patch
from uuid import uuid4

from landslided.config import DeliveryConfig, MqttConfig, StorageConfig
from landslided.delivery import DeliveryWorker
from landslided.mqtt_client import MqttPublisher
from landslided.storage import MIB, Outbox, Outgoing, StorageClock


def record(name, *, protected=False, trusted=True, timestamp=1000, size=20):
    return Outgoing(name, "motion", "x" * size, timestamp, trusted, protected)


class OutboxTests(unittest.TestCase):
    def setUp(self):
        self.folder = Path.cwd().resolve()
        self.prefix = f".outbox-test-{uuid4().hex}"
        marker = self.folder / f"{self.prefix}-synced"
        self.addCleanup(marker.unlink, missing_ok=True)
        self.config = StorageConfig(path=self.database_path("standard"), max_pending_mb=1, min_free_mb=0,
                                    clock_sync_file=str(marker), flush_interval_s=0.01)

    def database_path(self, name):
        path = self.folder / f"{self.prefix}-{name}.db"
        for suffix in ("", "-wal", "-shm", "-journal"):
            self.addCleanup(Path(str(path) + suffix).unlink, missing_ok=True)
        return str(path)

    def test_retention_priority_and_active_protection(self):
        outbox = Outbox(self.config)
        self.addCleanup(outbox.close)
        size = MIB // 2 - len("motion")
        protected = record("protected", protected=True, size=size)
        self.assertEqual(outbox.append([protected, record("normal", size=size)], {}), (2, 0, 0))
        self.assertEqual(outbox.append([record("replacement", size=size)], {}), (1, 0, 1))
        self.assertEqual(outbox.next_record({})[0], 1)
        self.assertEqual(outbox.append([record("second protected", protected=True, size=size)], {}), (1, 0, 1))
        self.assertEqual(outbox.append([record("late ordinary", size=size)], {}), (0, 1, 0))
        self.assertEqual(outbox.append([record("urgent", protected=True, size=size)], {1, 4}), (0, 1, 0))
        self.assertEqual(outbox.append([record("urgent", protected=True, size=size)], {1}), (1, 0, 1))
        self.assertEqual(outbox.count, 2)
        self.assertEqual(outbox.size, MIB)

    def test_unsynced_clock_correction_and_age(self):
        clock = StorageClock(self.config.clock_sync_file)
        marker = Path(self.config.clock_sync_file)
        outbox = Outbox(self.config)
        self.addCleanup(outbox.close)
        with patch("landslided.storage.time", return_value=1000), patch("landslided.storage.monotonic", return_value=1):
            before, trusted = clock.read()
        self.assertFalse(trusted)
        outbox.append([record("unsynced", trusted=trusted, timestamp=before), record("old synced")], {})
        marker.touch()
        with patch("landslided.storage.time", return_value=1800000000), patch("landslided.storage.monotonic", return_value=2):
            after, trusted = clock.read()
        self.assertTrue(trusted)
        self.assertEqual(outbox.expire(after, trusted, {2}), 0)
        self.assertEqual(outbox.expire(after, trusted, {}), 1)
        self.assertEqual(outbox.next_record({}, after - 86400)[0], 1)
        self.assertIsNone(outbox.report(after, trusted)["oldest_pending_age_s"])
        with patch("landslided.storage.time", return_value=1900000000), patch("landslided.storage.monotonic", return_value=3):
            self.assertFalse(clock.read()[1])
        with patch("landslided.storage.time", return_value=1800000001), patch("landslided.storage.monotonic", return_value=4):
            self.assertFalse(clock.read()[1])

    def test_no_space_and_atomic_write_rejection(self):
        outbox = Outbox(self.config)
        self.addCleanup(outbox.close)
        with patch.object(outbox, "free_bytes", return_value=0):
            self.assertEqual(outbox.append([record("no space")], {}), (0, 1, 0))
        size = MIB // 2 - len("motion")
        outbox.append([record("old", size=size), record("duplicate", protected=True, size=size)], {})
        with self.assertRaises(sqlite3.IntegrityError):
            outbox.append([record("duplicate", protected=True, size=size)], {})
        self.assertEqual(outbox.next_record({})[0], 1)
        self.assertEqual(outbox.count, 2)

    def test_process_termination_boundaries(self):
        script = """
import os, sys
from landslided.config import StorageConfig
from landslided.storage import Outbox, Outgoing
db = Outbox(StorageConfig(path=sys.argv[1], min_free_mb=0))
if sys.argv[2] == 'uncommitted':
    db.db.execute('BEGIN IMMEDIATE')
    db.db.execute('DELETE FROM outbox')
else:
    db.append([Outgoing('stable', 'motion', '{"received_at":"original","mcu_uptime_ms":481,"record_id":"stable"}', 0, False, False)], {})
    if sys.argv[2] == 'acknowledged':
        assert db.next_record({})[0] == 1
        # Simulate the broker accepting the record before deletion starts.
        db.db.execute('BEGIN IMMEDIATE')
        db.db.execute('DELETE FROM outbox')
os._exit(19)
"""
        committed_path = self.database_path("committed")
        for case in ("committed", "acknowledged", "uncommitted"):
            with self.subTest(case=case):
                config = replace(self.config, path=self.database_path(case) if case == "acknowledged" else committed_path)
                result = subprocess.run([sys.executable, "-B", "-c", script, config.path, case], timeout=5)
                self.assertEqual(result.returncode, 19)
                outbox = Outbox(config)
                try:
                    self.assertEqual(outbox.count, 1)
                    self.assertEqual(json.loads(outbox.next_record({})[2]), {
                        "record_id": "stable", "received_at": "original", "mcu_uptime_ms": 481,
                    })
                finally:
                    outbox.close()

    def test_worker_flush_restart_and_ack(self):
        payload = {"source": "gateway", "message_type": "ENV", "received_at": "original", "mcu_uptime_ms": 321, "data": {}}
        publisher = Mock(connected=False, connections=0)
        worker = DeliveryWorker(self.config, DeliveryConfig(), publisher)
        worker.start()
        self.assertTrue(worker.enqueue("full/topic", payload, 100, False))
        worker.close()
        publisher.publish_durable.assert_not_called()

        publisher.connected, publisher.connections = True, 1
        first_receipt = Mock()
        first_receipt.is_published.return_value = False
        publisher.publish_durable.return_value = first_receipt
        worker = DeliveryWorker(self.config, DeliveryConfig(), publisher)
        worker.start()
        try:
            self.wait_until(lambda: publisher.publish_durable.call_count == 1)
            topic, encoded, qos = publisher.publish_durable.call_args.args
            self.assertEqual((topic, qos), ("full/topic", 1))
            saved = json.loads(encoded)
            self.assertEqual({k: saved[k] for k in payload}, payload)
            self.assertTrue(saved["record_id"])
            publisher.connected = False
            publisher.connected, publisher.connections = True, 2
            first_receipt.is_published.return_value = True
            self.wait_until(lambda: worker.report()["delivery"]["acknowledged"] == 1)
            self.assertEqual(publisher.publish_durable.call_count, 1)
        finally:
            worker.close()
        outbox = Outbox(self.config)
        try:
            self.assertEqual(outbox.count, 0)
        finally:
            outbox.close()

    def test_bounded_ingestion_and_write_failure(self):
        config = replace(self.config, path=str(self.folder), queue_capacity=1)
        worker = DeliveryWorker(config, DeliveryConfig(), Mock(connected=False, connections=0))
        payload = {"source": "gateway", "message_type": "ENV", "data": {}}
        self.assertTrue(worker.enqueue("full/topic", payload, 100, False))
        self.assertFalse(worker.enqueue("full/topic", payload, 100, False))
        worker.start()
        try:
            self.wait_until(lambda: worker.report()["storage"]["write_rejections"] == 1)
            self.assertFalse(worker.report()["storage"]["healthy"])
            self.assertEqual(worker.report()["storage"]["queue_overflows"], 1)
        finally:
            worker.close()

    def wait_until(self, predicate):
        deadline = monotonic() + 3
        while monotonic() < deadline:
            if predicate():
                return
            sleep(0.01)
        self.fail("worker did not reach expected state")


class ReceiptTests(unittest.TestCase):
    def test_owned_no_connection_receipt_and_mid_reuse(self):
        from paho.mqtt import client as mqtt

        with patch.object(mqtt, "Client") as create:
            publisher = MqttPublisher(MqttConfig(), "node", "session")
            client = create.return_value
            client.on_connect(client, None, None, Mock(is_failure=False), None)
            first = mqtt.MQTTMessageInfo(3)
            first.rc = mqtt.MQTT_ERR_NO_CONN
            first._set_as_published()  # PUBACK arrived before caller tracking.
            second = mqtt.MQTTMessageInfo(3)
            client.publish.side_effect = [first, second]
            receipt = publisher.publish_durable("topic", "payload", 1)
            later = publisher.publish_durable("topic", "new payload", 1)
            self.assertTrue(receipt.is_published())
            self.assertFalse(later.is_published())
