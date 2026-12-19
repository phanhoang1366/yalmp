"""Receive-only serial link with incremental parsing and reconnect backoff."""

import logging
from time import monotonic

from .config import SerialConfig
from .models import Message
from .protocol import StreamParser

LOG = logging.getLogger(__name__)


class SerialReceiver:
    def __init__(self, config: SerialConfig) -> None:
        import serial

        self._serial = serial
        self._config = config
        self._port = None
        self._retry_at = 0.0
        self.parser = StreamParser()
        self.disconnects = 0
        self.open_failures = 0

    @property
    def connected(self) -> bool:
        return self._port is not None

    def poll(self) -> list[Message]:
        if self._port is None:
            if monotonic() < self._retry_at:
                return []
            try:
                self._port = self._serial.serial_for_url(
                    self._config.device, baudrate=self._config.baudrate,
                    bytesize=self._serial.EIGHTBITS, parity=self._serial.PARITY_NONE,
                    stopbits=self._serial.STOPBITS_ONE, timeout=self._config.timeout_s,
                )
            except (self._serial.SerialException, OSError, ValueError) as exc:
                self.open_failures += 1
                self._retry_at = monotonic() + self._config.reconnect_s
                LOG.warning("Serial open failed for %s: %s", self._config.device, exc)
                return []
            LOG.info("Serial connected on %s", self._config.device)

        try:
            chunk = self._port.read(min(self._port.in_waiting or 1, 512))
        except (self._serial.SerialException, OSError) as exc:
            self.disconnects += 1
            LOG.warning("Serial disconnected: %s", exc)
            self.close()
            self._retry_at = monotonic() + self._config.reconnect_s
            return []
        return self.parser.feed(chunk)

    def close(self) -> None:
        self.parser.reset()
        if self._port is not None:
            port, self._port = self._port, None
            try:
                port.close()
            except OSError as exc:
                LOG.debug("Serial close failed: %s", exc)
