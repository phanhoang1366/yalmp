import serial
from binascii import crc_hqx

DEVICE = "/dev/ttyS1"
BAUDRATE = 115200
MAX_FRAME = 256


def decode(frame):
    body, sep, checksum = frame[1:].partition(b"*")

    if not sep or len(checksum) != 4:
        raise ValueError("Malformed checksum")

    if crc_hqx(body, 0xFFFF) != int(checksum, 16):
        raise ValueError("CRC mismatch")

    fields = body.decode("ascii").split(",")

    if fields[:2] != ["SW", "1"]:
        raise ValueError("Unsupported protocol")

    kind = fields[2]
    seq = int(fields[3])
    uptime = int(fields[4])
    payload = list(map(int, fields[5:]))

    return kind, seq, uptime, payload


def handle(kind, seq, uptime, payload):
    if kind == "MOT":
        rms, peak, roll, pitch, flags, vib, impact = payload

        print(
            f"[MOT #{seq}] "
            f"RMS={rms / 1000:.3f}g "
            f"Peak={peak / 1000:.3f}g "
            f"Roll={roll / 1000:.3f} "
            f"Pitch={pitch / 1000:.3f} "
            f"Vibration={bool(flags & 1)} "
            f"Impact={bool(flags & 2)} "
            f"Valid={bool(flags & 4)} "
            f"Events={vib}/{impact}"
        )

    elif kind == "ENV":
        temp, rh, rain, soil, valid = payload

        print(
            f"[ENV #{seq}] "
            f"T={temp / 100:.2f}C "
            f"RH={rh / 100:.2f}% "
            f"Rain={rain} "
            f"Soil={soil} "
            f"Valid=0x{valid:02X}"
        )

    elif kind == "HB":
        heap, status = payload

        print(
            f"[HB #{seq}] "
            f"Uptime={uptime / 1000:.1f}s "
            f"Heap={heap}B "
            f"Status={status}"
        )

    else:
        print(f"[UNKNOWN] {kind}: {payload}")


def main():
    buffer = bytearray()
    collecting = False

    last_seq = None
    received = 0
    errors = 0

    try:
        with serial.Serial(
            DEVICE,
            BAUDRATE,
            timeout=1.0,
        ) as uart:

            print(f"Listening on {DEVICE}")

            while True:
                chunk = uart.read(
                    min(uart.in_waiting or 1, 512)
                )

                for byte in chunk:
                    if byte == 0x24:  # $
                        buffer.clear()
                        collecting = True

                    if not collecting:
                        continue

                    buffer.append(byte)

                    if len(buffer) > MAX_FRAME:
                        buffer.clear()
                        collecting = False
                        errors += 1
                        continue

                    if byte != 0x0A:  # LF
                        continue

                    frame = bytes(buffer)
                    buffer.clear()
                    collecting = False

                    try:
                        if not frame.endswith(b"\r\n"):
                            raise ValueError("Invalid framing")

                        kind, seq, uptime, payload = decode(
                            frame[:-2]
                        )

                        if last_seq is not None:
                            expected = (last_seq + 1) & 0xFFFFFFFF

                            if seq != expected:
                                print(
                                    f"[SEQ] Expected {expected}, "
                                    f"received {seq}"
                                )

                        last_seq = seq

                        handle(kind, seq, uptime, payload)
                        received += 1

                    except ValueError as exc:
                        errors += 1
                        print(f"[ERR] {exc}: {frame!r}")

    except KeyboardInterrupt:
        print("\nReceiver stopped")

    finally:
        print(f"Received: {received}")
        print(f"Errors:   {errors}")


if __name__ == "__main__":
    main()