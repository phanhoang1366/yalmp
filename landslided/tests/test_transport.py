import json
import unittest
from io import BytesIO
from pathlib import Path
from unittest.mock import Mock, patch

from landslided.config import MqttConfig, SerialConfig, load_config
from landslided.mqtt_client import MqttPublisher
from landslided.serial_rx import SerialReceiver


class TransportTests(unittest.TestCase):
    def test_capability_defaults_and_toml_overrides(self):
        path = Path("config.toml")
        with patch.object(Path, "open", return_value=BytesIO(b"")):
            defaults = load_config(path).capabilities
        self.assertTrue(defaults.relative_humidity)
        self.assertFalse(defaults.location)
        with patch.object(Path, "open", return_value=BytesIO(b"[capabilities]\nrelative_humidity = false\n")):
            config = load_config(path)
        with patch("paho.mqtt.client.Client") as create_client:
            client = create_client.return_value
            publisher = MqttPublisher(config.mqtt, "node", "session", config.capabilities)
            client.publish.return_value = Mock(rc=0)
            client.on_connect(client, None, None, Mock(is_failure=False), None)
            publisher.announce()
            meta = json.loads(client.publish.call_args_list[0].args[1])
            self.assertFalse(meta["capabilities"]["relative_humidity"])
            self.assertTrue(meta["capabilities"]["air_temperature"])
        for value in ("location = true", "relative_humidity = 1"):
            with patch.object(Path, "open", return_value=BytesIO(f"[capabilities]\n{value}\n".encode())):
                with self.assertRaisesRegex(ValueError, "capabilities"):
                    load_config(path)

    def test_qos_zero_discards_old_pending_receipts_on_reconnect(self):
        from paho.mqtt import client as mqtt

        with patch.object(mqtt, "Client") as create_client:
            client = create_client.return_value
            pending = Mock(rc=mqtt.MQTT_ERR_SUCCESS)
            pending.is_published.return_value = False
            client.publish.return_value = pending
            publisher = MqttPublisher(MqttConfig(qos=0, max_pending=1), "node", "session")
            client.on_connect(client, None, None, Mock(is_failure=False), None)
            publisher.announce()
            self.assertEqual(publisher.pending, 1)
            client.on_disconnect(client, None, None, Mock(is_failure=False), None)
            client.on_connect(client, None, None, Mock(is_failure=False), None)
            publisher.announce()
            self.assertEqual(publisher.dropped, 1)
            self.assertEqual(client.publish.call_count, 2)

    def test_mqtt_retention_backpressure_and_reconnect(self):
        from paho.mqtt import client as mqtt

        pending = Mock(rc=mqtt.MQTT_ERR_SUCCESS)
        pending.is_published.return_value = False
        with patch.object(mqtt, "Client") as create_client:
            client = create_client.return_value
            client.publish.return_value = pending
            client.loop_start.return_value = mqtt.MQTT_ERR_SUCCESS
            publisher = MqttPublisher(MqttConfig(max_pending=1), "duo-s-01", "a" * 32)
            publisher.start()
            will_topic, will_body = client.will_set.call_args.args
            self.assertTrue(will_topic.endswith("/status"))
            self.assertFalse(json.loads(will_body)["online"])
            self.assertEqual(json.loads(will_body)["source"], "gateway")
            self.assertNotIn("message_type", json.loads(will_body))
            self.assertTrue(client.will_set.call_args.kwargs["retain"])
            self.assertFalse(publisher.publish("telemetry/motion", {}))
            client.on_connect(client, None, None, Mock(is_failure=False), None)
            publisher.announce()
            publisher.announce()
            self.assertEqual(client.publish.call_count, 1)
            fixture = Path(__file__).resolve().parents[2] / "common/fixtures/mqtt/gateway_metadata.json"
            first_meta = client.publish.call_args
            self.assertEqual(first_meta.args[0], "slopewatch/v1/nodes/duo-s-01/meta")
            self.assertEqual(json.loads(first_meta.args[1]), json.loads(fixture.read_text(encoding="utf-8")))
            self.assertTrue(first_meta.kwargs["retain"])
            pending.is_published.return_value = True
            publisher.announce()
            self.assertEqual([call.args[0].split("/")[-1] for call in client.publish.call_args_list], ["meta", "status"])
            self.assertTrue(json.loads(client.publish.call_args.args[1])["online"])
            self.assertEqual(json.loads(client.publish.call_args.args[1])["source"], "gateway")
            client.on_disconnect(client, None, None, Mock(is_failure=False), None)
            self.assertFalse(publisher.connected)
            client.on_connect(client, None, None, Mock(is_failure=False), None)
            publisher.announce()
            self.assertEqual(client.publish.call_count, 4)
            self.assertEqual(client.publish.call_args_list[2], first_meta)
            publisher.close()
            self.assertFalse(json.loads(client.publish.call_args.args[1])["online"])
            self.assertEqual(json.loads(client.publish.call_args.args[1])["source"], "gateway")
            client.loop_stop.assert_called_once()

    def test_serial_loopback_and_reconnect(self):
        import serial

        with serial.serial_for_url("loop://", timeout=0.01) as port:
            second = Mock(in_waiting=0)
            second.read.return_value = b""
            with patch.object(serial, "serial_for_url", side_effect=[port, second]):
                receiver = SerialReceiver(SerialConfig(device="loop://?logging=debug"))
                receiver.poll()
                port.write(b"$SW,1,MOT,0,0,38,213,-1474,-2493,5,12,4*8D3D\r\n")
                self.assertEqual(receiver.poll()[0].sequence, 0)
                with patch.object(port, "read", side_effect=serial.SerialException("link lost")):
                    receiver.poll()
                self.assertFalse(receiver.connected)
                self.assertEqual(receiver.disconnects, 1)
                with patch("landslided.serial_rx.monotonic", return_value=receiver._retry_at):
                    receiver.poll()
                self.assertTrue(receiver.connected)
                receiver.close()
                second.close.assert_called_once()
