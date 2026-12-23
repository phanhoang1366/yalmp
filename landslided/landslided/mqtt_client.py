"""Bounded, live MQTT publishing with Paho's reconnecting network loop."""

import json
import logging
from dataclasses import asdict
from threading import Event

from .config import CapabilitiesConfig, MqttConfig
from .models import identity

LOG = logging.getLogger(__name__)


class MqttPublisher:
    def __init__(
        self, config: MqttConfig, node_id: str, gateway_session_id: str,
        capabilities: CapabilitiesConfig = CapabilitiesConfig(),
    ) -> None:
        from paho.mqtt import client as mqtt

        self._mqtt = mqtt
        self._config = config
        self._base_topic = f"slopewatch/v1/nodes/{node_id}"
        self._identity = {**identity(node_id), "gateway_session_id": gateway_session_id}
        self._metadata = {
            **self._identity, "gateway": "landslided", "protocol": "SSP", "protocol_version": 1,
            "capabilities": asdict(capabilities),
        }
        self._connected = Event()
        self._announce = Event()
        self._announcement_index = 2
        self._pending = []
        self.dropped = 0
        self.connections = 0
        self._started = False
        self._client = mqtt.Client(
            callback_api_version=mqtt.CallbackAPIVersion.VERSION2,
            client_id=config.client_id or f"landslided-{node_id}",
            protocol=mqtt.MQTTv311,
        )
        self._client.on_connect = self._on_connect
        self._client.on_disconnect = self._on_disconnect
        self._client.on_connect_fail = self._on_connect_fail
        self._client.reconnect_delay_set(min_delay=1, max_delay=30)
        self._client.max_queued_messages_set(config.max_pending)
        self._client.max_inflight_messages_set(min(20, config.max_pending))
        if config.username:
            self._client.username_pw_set(config.username, config.get_password())
        if config.tls:
            self._client.tls_set(ca_certs=config.ca_file or None)
        self._client.will_set(
            self.topic("status"), self._json(self._status(False, "connection_lost")),
            qos=config.qos, retain=True,
        )

    @property
    def connected(self) -> bool:
        return self._connected.is_set()

    @property
    def pending(self) -> int:
        self._pending = [info for info in self._pending if not info.is_published()]
        return len(self._pending)

    def topic(self, suffix: str) -> str:
        return f"{self._base_topic}/{suffix}"

    @staticmethod
    def _json(payload: dict) -> str:
        return json.dumps(payload, separators=(",", ":"), allow_nan=False)

    def _status(self, online: bool, reason: str) -> dict:
        return {**self._identity, "online": online, "reason": reason}

    def _on_connect(self, client, userdata, flags, reason, properties) -> None:
        if reason.is_failure:
            LOG.warning("MQTT connection refused: %s", reason)
            return
        self.connections += 1
        self._announce.set()
        self._connected.set()
        LOG.info("MQTT connected")

    def _on_disconnect(self, client, userdata, flags, reason, properties) -> None:
        self._connected.clear()
        if reason.is_failure:
            LOG.warning("MQTT disconnected: %s", reason)

    def _on_connect_fail(self, client, userdata) -> None:
        LOG.warning("MQTT connection failed for %s:%d", self._config.host, self._config.port)

    def start(self) -> None:
        self._client.connect_async(self._config.host, self._config.port, self._config.keepalive_s)
        result = self._client.loop_start()
        if result != self._mqtt.MQTT_ERR_SUCCESS:
            raise RuntimeError(f"MQTT network loop failed to start: {result}")
        self._started = True

    def publish(self, suffix: str, payload: dict, *, retained: bool = False) -> bool:
        if self.connected and self.pending < self._config.max_pending:
            info = self._client.publish(
                self.topic(suffix), self._json(payload), qos=self._config.qos, retain=retained,
            )
            if info.rc == self._mqtt.MQTT_ERR_SUCCESS:
                self._pending.append(info)
                return True
        self.dropped += 1
        return False

    def publish_durable(self, topic: str, payload: str, qos: int):
        if not self.connected:
            return None
        info = self._client.publish(topic, payload, qos=qos, retain=False)
        if info.rc == self._mqtt.MQTT_ERR_NO_CONN:
            # Paho 2.1.0 keeps an admitted QoS 1 publish even if the socket
            # disappeared. Normalize its receipt so is_published can track PUBACK.
            info.rc = self._mqtt.MQTT_ERR_SUCCESS
        return info if info.rc == self._mqtt.MQTT_ERR_SUCCESS else None

    def announce(self) -> None:
        if self._announce.is_set():
            self._announce.clear()
            self._announcement_index = 0
            if self._config.qos == 0:
                # Paho drops unfinished QoS 0 packets on reconnect.
                self.dropped += self.pending
                self._pending.clear()
        if self._announcement_index == 0 and self.connected and self.pending < self._config.max_pending:
            if self.publish("meta", self._metadata, retained=True):
                self._announcement_index = 1
        if self._announcement_index == 1 and self.connected and self.pending < self._config.max_pending:
            if self.publish("status", self._status(True, "connected"), retained=True):
                self._announcement_index = 2

    def close(self) -> None:
        if not self._started:
            return
        try:
            if self.connected:
                topic = self.topic("status")
                payload = self._json(self._status(False, "shutdown"))
                info = self._client.publish(topic, payload, qos=self._config.qos, retain=True)
                if info.rc == self._mqtt.MQTT_ERR_QUEUE_SIZE:
                    info = self._client.publish(topic, payload, qos=0, retain=True)
                info.wait_for_publish(timeout=1.0)
                if not info.is_published():
                    LOG.warning("MQTT shutdown status was not confirmed")
        except (RuntimeError, OSError, ValueError) as exc:
            LOG.warning("Could not send MQTT shutdown status: %s", exc)
        finally:
            self._client.disconnect()
            self._client.loop_stop()
            self._started = False
