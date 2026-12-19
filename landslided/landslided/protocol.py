"""Incremental SSP v1 framing and decoding."""

import re
from binascii import crc_hqx
from dataclasses import dataclass

from .models import Environment, Heartbeat, Message, Motion

MAX_FRAME = 256
UINT32_MAX = 0xFFFFFFFF
INTEGER = re.compile(rb"-?[0-9]{1,10}")
CHECKSUM = re.compile(rb"[0-9a-fA-F]{4}")


class FrameError(ValueError):
    pass


class ChecksumError(FrameError):
    pass


def integer(field: bytes, minimum: int, maximum: int) -> int:
    if not INTEGER.fullmatch(field):
        raise FrameError("invalid integer")
    value = int(field)
    if not minimum <= value <= maximum:
        raise FrameError("integer out of range")
    return value


def decode(frame: bytes) -> Message:
    if len(frame) > MAX_FRAME or not frame.startswith(b"$") or not frame.endswith(b"\r\n"):
        raise FrameError("invalid delimiters or frame length")
    body, _, checksum = frame[1:-2].partition(b"*")
    if not CHECKSUM.fullmatch(checksum):
        raise FrameError("invalid checksum field")
    if crc_hqx(body, 0xFFFF) != int(checksum, 16):
        raise ChecksumError("CRC mismatch")

    fields = body.split(b",")
    if len(fields) < 5 or fields[:2] != [b"SW", b"1"]:
        raise FrameError("unsupported protocol header")
    kind = fields[2]
    if len(fields) != {b"MOT": 12, b"ENV": 10, b"HB": 7}.get(kind):
        raise FrameError("unsupported message type or incorrect field count")
    seq, uptime = (integer(field, 0, UINT32_MAX) for field in fields[3:5])
    data = fields[5:]

    if kind == b"MOT":
        rms = integer(data[0], 0, 8000) / 1000
        peak = integer(data[1], 0, 8000) / 1000
        roll = integer(data[2], -180001, 180001) / 1000
        pitch = integer(data[3], -90001, 90001) / 1000
        flags = integer(data[4], 0, 255)
        vibration, impact = (integer(field, 0, UINT32_MAX) for field in data[5:])
        measurements = (rms, peak, roll, pitch) if flags & 0x04 else (None,) * 4
        return Motion(seq, uptime, *measurements, flags, vibration, impact)

    if kind == b"ENV":
        temperature = integer(data[0], -4000, 8000) / 100
        humidity = integer(data[1], 0, 10000) / 100
        rain = integer(data[2], 0, 4095)
        soil = integer(data[3], 0, 4095)
        valid_mask = integer(data[4], 0, 255)
        return Environment(
            seq, uptime,
            temperature if valid_mask & 0x01 else None,
            humidity if valid_mask & 0x02 else None,
            rain if valid_mask & 0x04 else None,
            soil if valid_mask & 0x08 else None,
            valid_mask,
        )

    return Heartbeat(seq, uptime, integer(data[0], 0, UINT32_MAX), integer(data[1], 0, 255))


@dataclass(slots=True)
class FramingStats:
    frames_received: int = 0
    framing_errors: int = 0
    crc_errors: int = 0
    noise_bytes: int = 0


class StreamParser:
    def __init__(self) -> None:
        self._buffer = bytearray()
        self.stats = FramingStats()

    def reset(self) -> None:
        if self._buffer:
            self.stats.framing_errors += 1
            self._buffer.clear()

    def feed(self, chunk: bytes) -> list[Message]:
        messages = []
        for byte in chunk:
            if byte == ord("$"):
                self.reset()
                self._buffer.append(byte)
            elif not self._buffer:
                self.stats.noise_bytes += 1
            else:
                self._buffer.append(byte)
                if len(self._buffer) > MAX_FRAME:
                    self.reset()
                elif byte == ord("\n"):
                    try:
                        messages.append(decode(bytes(self._buffer)))
                    except ChecksumError:
                        self.stats.crc_errors += 1
                    except FrameError:
                        self.stats.framing_errors += 1
                    else:
                        self.stats.frames_received += 1
                    self._buffer.clear()
        return messages
