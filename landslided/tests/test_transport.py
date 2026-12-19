import json
import unittest
from unittest.mock import Mock, patch

from landslided.config import MqttConfig, SerialConfig
from landslided.mqtt_client import MqttPublisher
from landslided.serial_rx import SerialReceiver


class TransportTests(unittest.TestCase):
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
            publisher = MqttPublisher(MqttConfig(max_pending=1), "node", "gateway-session")
            publisher.start()
            will_topic, will_body = client.will_set.call_args.args
            self.assertTrue(will_topic.endswith("/status"))
            self.assertFalse(json.loads(will_body)["online"])
            self.assertTrue(client.will_set.call_args.kwargs["retain"])
            self.assertFalse(publisher.publish("telemetry/motion", {}))
            client.on_connect(client, None, None, Mock(is_failure=False), None)
            publisher.announce()
            publisher.announce()
            self.assertEqual(client.publish.call_count, 1)
            pending.is_published.return_value = True
            publisher.announce()
            self.assertEqual([call.args[0].split("/")[-1] for call in client.publish.call_args_list], ["meta", "status"])
            self.assertTrue(json.loads(client.publish.call_args.args[1])["online"])
            client.on_disconnect(client, None, None, Mock(is_failure=False), None)
            self.assertFalse(publisher.connected)
            client.on_connect(client, None, None, Mock(is_failure=False), None)
            publisher.announce()
            self.assertEqual(client.publish.call_count, 4)
            publisher.close()
            self.assertFalse(json.loads(client.publish.call_args.args[1])["online"])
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
