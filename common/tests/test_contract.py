"""Exercise production SSP framing, gateway publication and subscriber decoding."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import unittest
from unittest.mock import Mock, patch

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [str(ROOT / directory) for directory in ("common", "landslided", "landslided/vendor")]

from landslided.__main__ import publish_diagnostics
from landslided.config import DeliveryConfig, HealthConfig, MqttConfig, StorageConfig
from landslided.delivery import DeliveryWorker
from landslided.health import Health, SequenceTracker
from landslided.models import Heartbeat, envelope
from landslided.mqtt_client import MqttPublisher
from landslided.protocol import StreamParser
from mqtt_subscriber import FIXTURES, decode


def fixture(name):
    return json.loads((FIXTURES / name).read_bytes())


VECTORS = fixture("../ssp_v1.json")


class ContractTests(unittest.TestCase):
    def test_invalid_motion_cannot_be_quiet_motion(self):
        for name in ("gateway_motion_invalid.json", "ios_motion_invalid.json"):
            packet = fixture(name)
            topic = f"slopewatch/v1/nodes/{packet['node_id']}/telemetry/motion"
            self.assertFalse(decode(topic, json.dumps(packet))["data"]["valid"])
            packet["data"]["rms_g"] = 0
            with self.assertRaisesRegex(ValueError, "null measurements"):
                decode(topic, json.dumps(packet))

    def test_firmware_encoder(self):
        compiler = os.environ.get("CC") or shutil.which("cc") or shutil.which("gcc") or shutil.which("clang")
        self.assertTrue(compiler, "Set CC to a host C compiler")
        output = ROOT / "common/build" / ("ssp-vectors.exe" if os.name == "nt" else "ssp-vectors")
        output.parent.mkdir(exist_ok=True)
        subprocess.run([compiler, "-std=c11", "-ICore/Inc", "common/tests/encode_ssp.c", "Core/Src/ssp.c",
                        "-lm", "-o", str(output)], cwd=ROOT, check=True)
        actual = subprocess.check_output([str(output)], text=True).splitlines()
        expected = [case["frame"].encode("ascii") for case in VECTORS if "mqtt" in case]
        self.assertEqual([bytes.fromhex(line) for line in actual], expected)

    @patch("paho.mqtt.client.Client")
    def test_uart_to_subscriber(self, create):
        client = create.return_value
        client.publish.return_value = Mock(rc=0)
        publisher = MqttPublisher(MqttConfig(), "duo-s-01", "a" * 32)
        client.on_connect(client, None, None, Mock(is_failure=False), None)
        publisher.announce()
        topic, body = client.publish.call_args.args
        self.assertEqual(decode(topic, body), fixture("gateway_status.json"))
        serial = Mock(connected=True, parser=StreamParser(), disconnects=0, open_failures=0)
        health = Health(HealthConfig())
        tracker = SequenceTracker()
        tracker.session_id = "b" * 32
        for case in VECTORS:
            frame = case["frame"].encode("ascii")
            self.assertEqual(serial.parser.feed(frame[:-1]), [])
            messages = serial.parser.feed(frame[-1:])
            if "error" in case:
                self.assertEqual(messages, [])
                self.assertEqual(getattr(serial.parser.stats, case["error"]), 1)
                continue
            message, = messages
            self.assertTrue(tracker.observe(message))
            health.observe(message, 124)
            packet = envelope(message, "duo-s-01", tracker.session_id, "2026-12-19T12:34:56.000Z")
            packet["gateway_session_id"] = "a" * 32
            if isinstance(message, Heartbeat):
                publish_diagnostics(publisher, serial, tracker, health, packet, 125, None)
            else:
                self.assertTrue(publisher.publish(message.topic, packet))
            topic, body = client.publish.call_args.args
            self.assertEqual(decode(topic, body), fixture(case["mqtt"]))

    def test_durable_identity(self):
        worker = DeliveryWorker(StorageConfig(), DeliveryConfig(), Mock(connections=1))
        topic = "slopewatch/v1/nodes/duo-s-01/telemetry/motion"
        with patch("landslided.delivery.uuid4", return_value=Mock(hex="c" * 32)):
            self.assertTrue(worker.enqueue(topic, fixture("gateway_motion_event.json"), 125, False))
        record = worker._queue.get_nowait()
        self.assertTrue(record.protected)
        self.assertEqual(decode(record.topic, record.payload), fixture("gateway_motion_durable.json"))
