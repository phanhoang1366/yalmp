"""Exercise production SSP framing, gateway publication and subscriber decoding."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
from threading import Event
import unittest
from unittest.mock import Mock, patch

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [str(ROOT / directory) for directory in ("common", "landslided", "landslided/vendor")]

from landslided.__main__ import publish_diagnostics, run
from landslided.config import Config, DeliveryConfig, GatewayConfig, HealthConfig, MqttConfig, SerialConfig, StorageConfig
from landslided.delivery import DeliveryWorker
from landslided.health import Health, SequenceTracker
from landslided.models import Heartbeat, envelope
from landslided.mqtt_client import MqttPublisher
from landslided.protocol import StreamParser
from mqtt_subscriber import FIXTURES, SUFFIXES, decode, subscribe


def fixture(name):
    return json.loads((FIXTURES / name).read_bytes())


VECTORS = fixture("../ssp_v1.json")


class ContractTests(unittest.TestCase):
    def test_platform_independent_envelopes(self):
        for name in ("gateway_motion", "gateway_environment", "gateway_position", "gateway_heartbeat",
                     "gateway_health", "ios_motion", "ios_environment", "ios_position", "direct_heartbeat",
                     "ios_health", "esp32_gateway_position", "gateway_status", "gateway_metadata"):
            packet = fixture(name + ".json")
            packet.pop("gateway", None)
            packet["source"] = "future.v2"
            suffix = SUFFIXES.get(packet.get("message_type"), "status" if "online" in packet else "meta")
            with self.subTest(name=name):
                topic = f"slopewatch/v1/nodes/{packet['node_id']}/{suffix}"
                self.assertEqual(decode(topic, json.dumps(packet)), packet)

    def test_position_provenance_and_legacy_age(self):
        for name in ("ios_position", "gateway_position"):
            packet = fixture(name + ".json")
            topic = f"slopewatch/v1/nodes/{packet['node_id']}/telemetry/position"
            self.assertEqual(decode(topic, json.dumps(packet)), packet)
            data = packet["data"]
            del data["fix_at"]
            for source in ("receiver", "estimated"):
                data["fix_time_source"] = source
                with self.subTest(name=name, source=source), self.assertRaises(ValueError):
                    decode(topic, json.dumps(packet))
            data.update(fix_time_source="untrusted", hdop=0, satellites=0, horizontal_accuracy_m=None)
            self.assertEqual(decode(topic, json.dumps(packet)), packet)

    def test_no_fix_is_diagnostic_only(self):
        for name, key in (("gateway_health_no_fix", "health"), ("ios_health", "data")):
            packet = fixture(name + ".json")
            topic = f"slopewatch/v1/nodes/{packet['node_id']}/diagnostics"
            packet[key].update(receiver_connected=True, fix_available=False)
            self.assertEqual(decode(topic, json.dumps(packet)), packet)
            packet[key]["fix_available"] = 0
            with self.assertRaises(ValueError):
                decode(topic, json.dumps(packet))

    def test_snapshot_consistency(self):
        for name, key, value in (("gateway_motion", "valid", False), ("gateway_motion", "flags", 0),
                                 ("direct_heartbeat", "uart_tx_error", True), ("ios_motion", "roll_deg", 200)):
            packet = fixture(name + ".json")
            packet["data"][key] = value
            suffix = SUFFIXES[packet["message_type"]]
            with self.subTest(name=name, key=key), self.assertRaises(ValueError):
                decode(f"slopewatch/v1/nodes/{packet['node_id']}/{suffix}", json.dumps(packet))

    def test_source_is_mandatory_and_extensible(self):
        missing = fixture("../mqtt_missing_source.json")
        with self.assertRaisesRegex(ValueError, "missing source"):
            decode(f"slopewatch/v1/nodes/{missing['node_id']}/telemetry/environment", json.dumps(missing))
        for source in (None, "", False, 1, [], {}, " spaces", "a/b", "a" * 65):
            with self.subTest(source=source), self.assertRaisesRegex(ValueError, "invalid source"):
                decode("slopewatch/v1/nodes/x/status", json.dumps(dict(
                    schema_version=1, node_id="x", source=source, online=False, reason="connection_lost")))
        for name, source in (("gateway_motion", "gateway"), ("ios_health", "ios"),
                             ("android_environment", "android"), ("esp32_environment", "esp32"),
                             ("future_environment", "weather.v2")):
            self.assertEqual(fixture(name + ".json")["source"], source)

    def test_invalid_motion_cannot_be_quiet_motion(self):
        for name in ("gateway_motion_invalid.json", "ios_motion_invalid.json"):
            packet = fixture(name)
            topic = f"slopewatch/v1/nodes/{packet['node_id']}/telemetry/motion"
            self.assertFalse(decode(topic, json.dumps(packet))["data"]["valid"])
            packet["data"]["rms_g"] = 0
            with self.assertRaisesRegex(ValueError, "null measurements"):
                decode(topic, json.dumps(packet))

    @patch("landslided.__main__.SerialReceiver")
    @patch("landslided.__main__.MqttPublisher")
    def test_gateway_timer_health(self, create, receive):
        serial = receive.return_value
        serial.connected, serial.parser = True, StreamParser()
        serial.disconnects = serial.open_failures = 0
        serial.poll.return_value = []
        client = create.return_value
        client.connected = True
        client.pending = client.dropped = 0
        stop = Event()
        client.publish.side_effect = lambda *_: stop.set()
        run(Config(GatewayConfig(), SerialConfig(), MqttConfig(), HealthConfig()), stop)
        suffix, packet = client.publish.call_args.args
        self.assertEqual(suffix, "diagnostics")
        self.assertEqual(packet["source"], "gateway")
        self.assertEqual(packet["message_type"], "HEALTH")
        self.assertNotIn("sequence", packet)
        self.assertNotIn("data", packet)
        self.assertEqual(decode(f"slopewatch/v1/nodes/{packet['node_id']}/{suffix}", json.dumps(packet)), packet)

    @patch("paho.mqtt.client.Client")
    def test_control_audit_subscribes_only_to_controls(self, create):
        client = create.return_value
        subscribe(Mock(host="localhost", port=None, tls=False, username=None, controls_only=True))
        client.on_connect(client, None, None, Mock(is_failure=False), None)
        self.assertEqual([call.args[0] for call in client.subscribe.call_args_list],
                         ["slopewatch/v1/nodes/+/meta", "slopewatch/v1/nodes/+/status"])
        client.publish.assert_not_called()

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
