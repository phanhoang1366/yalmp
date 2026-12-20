"""Read SlopeWatch v1 publications or check the offline interoperability fixtures."""

import argparse
import json
import os
import re
import sys
from datetime import datetime, timezone
from pathlib import Path


PREFIX = "slopewatch/v1/nodes"
FIXTURES = Path(__file__).parent / "fixtures" / "mqtt"
SUFFIXES = {
    "MOT": "telemetry/motion",
    "ENV": "telemetry/environment",
    "POS": "telemetry/position",
    "HEALTH": "diagnostics",
    "HB": "diagnostics",
}


def timestamp(value):
    if not isinstance(value, str):
        raise ValueError("timestamp must be a string")
    dt = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if dt.utcoffset() is None:
        raise ValueError("timestamp must carry a time zone")


def decode(topic, payload):
    def reject_constant(value):
        raise ValueError(f"invalid JSON number {value}")

    match = re.fullmatch(rf"{PREFIX}/([A-Za-z0-9_.-]{{1,64}})/(.+)", topic)
    packet = json.loads(payload, parse_constant=reject_constant)
    if not match or not isinstance(packet, dict):
        raise ValueError("invalid SlopeWatch topic or envelope")
    node, suffix = match.groups()
    if type(packet.get("schema_version")) is not int or packet["schema_version"] != 1 or packet.get("node_id") != node:
        raise ValueError("unsupported schema or mismatched node identity")
    if suffix in {"meta", "status"}:
        if suffix == "status" and not isinstance(packet.get("online"), bool):
            raise ValueError("missing status online flag")
        if suffix == "meta" and "capabilities" in packet:
            capabilities = packet["capabilities"]
            if not isinstance(capabilities, dict) or any(type(value) is not bool for value in capabilities.values()):
                raise ValueError("capabilities must be an object of booleans")
        return packet

    kind = packet.get("message_type")
    if not isinstance(kind, str) or not kind:
        raise ValueError("missing message type")
    if kind not in SUFFIXES:
        return None  # A future extension can use an existing wildcard subscription.
    if SUFFIXES[kind] != suffix:
        raise ValueError("message type does not match topic")
    if not isinstance(packet.get("session_id"), str) or not packet["session_id"]:
        raise ValueError("missing session identity")

    gateway_health = kind == "HEALTH" and "gateway_session_id" in packet and "reported_at" in packet
    if not gateway_health:
        if type(packet.get("sequence")) is not int or packet["sequence"] < 0:
            raise ValueError("missing or invalid sequence")
        if not isinstance(packet.get("data"), dict):
            raise ValueError("missing measurement data")
    if "source_uptime_ms" in packet:
        if type(packet["source_uptime_ms"]) is not int or packet["source_uptime_ms"] < 0:
            raise ValueError("invalid source uptime")
        timestamp(packet["measured_at"])
        if packet.get("deployment_mode") not in {"portable", "stationary"}:
            raise ValueError("invalid deployment mode")
    elif not gateway_health:
        if type(packet.get("mcu_uptime_ms")) is not int or packet["mcu_uptime_ms"] < 0:
            raise ValueError("missing MCU uptime")
        timestamp(packet["received_at"])
    else:
        timestamp(packet["reported_at"])

    if kind == "MOT":
        data = packet["data"]
        if not isinstance(data.get("valid"), bool) or not {"rms_g", "peak_g", "roll_deg", "pitch_deg"} <= data.keys():
            raise ValueError("incomplete motion summary")
        if data["valid"] and any(type(data[field]) not in (int, float) for field in ("rms_g", "peak_g")):
            raise ValueError("valid motion needs numeric RMS and peak")
        if not data["valid"] and any(data[field] is not None for field in ("rms_g", "peak_g", "roll_deg", "pitch_deg")):
            raise ValueError("invalid motion requires null measurements")
    elif kind == "POS":
        timestamp(packet["data"]["fix_at"])
        if not {"latitude_deg", "longitude_deg", "horizontal_accuracy_m", "fix_age_s", "valid"} <= packet["data"].keys():
            raise ValueError("incomplete location fix")
    return packet


def check_fixtures():
    expected = {
        "gateway_motion": "MOT", "gateway_environment": "ENV", "gateway_health": "HEALTH",
        "gateway_metadata": "meta",
        "gateway_status": "status", "gateway_heartbeat": "HB",
        "gateway_motion_invalid": "MOT", "gateway_environment_valid": "ENV",
        "gateway_motion_event": "MOT", "gateway_motion_durable": "MOT",
        "ios_status": "status", "ios_motion_degraded": "MOT",
        "ios_motion": "MOT", "ios_motion_invalid": "MOT", "ios_environment": "ENV",
        "ios_position": "POS", "ios_health": "HEALTH", "ios_health_background": "HEALTH", "ios_metadata": "meta",
    }
    for name, kind in expected.items():
        fixture = (FIXTURES / f"{name}.json").read_bytes()
        packet = json.loads(fixture)
        suffix = SUFFIXES.get(kind, kind)
        topic = f"{PREFIX}/{packet['node_id']}/{suffix}"
        if decode(topic, fixture) != packet:
            raise ValueError(f"unexpected result for {name}")
        packet["future_optional_field"] = True
        if decode(topic, json.dumps(packet)) != packet:
            raise ValueError("optional extension rejected")
        if kind == "meta":
            if not packet["capabilities"]:
                raise ValueError(f"missing advertised capabilities in {name}")
            packet["capabilities"]["future_measurement"] = False
            if decode(topic, json.dumps(packet)) != packet:
                raise ValueError("unknown capability rejected")
            del packet["capabilities"]
            if decode(topic, json.dumps(packet)) != packet:
                raise ValueError("older metadata without capabilities was rejected")
            for malformed in (None, [], {"accelerometer": "true"}):
                packet["capabilities"] = malformed
                try:
                    decode(topic, json.dumps(packet))
                except ValueError:
                    continue
                raise ValueError("malformed capabilities were accepted")

    original = json.loads((FIXTURES / "ios_motion.json").read_bytes())
    topic = f"{PREFIX}/{original['node_id']}/telemetry/motion"
    for key in ("sequence", "measured_at", "data", "message_type"):
        missing = dict(original)
        del missing[key]
        try:
            decode(topic, json.dumps(missing))
        except (ValueError, KeyError):
            continue
        raise ValueError(f"missing {key} was accepted")
    original["message_type"] = "FUTURE"
    if decode(topic, json.dumps(original)) is not None:
        raise ValueError("unknown message type was not ignored")
    print(f"Validated {len(expected)} shared fixtures plus compatibility checks.")


def subscribe(args):
    try:
        import paho.mqtt.client as mqtt
    except ImportError:
        sys.path.append(str(Path(__file__).resolve().parents[1] / "landslided" / "vendor"))
        import paho.mqtt.client as mqtt

    client = mqtt.Client(mqtt.CallbackAPIVersion.VERSION2, protocol=mqtt.MQTTv311)
    client.reconnect_delay_set(1, 60)
    if args.tls:
        client.tls_set()
    if args.username:
        client.username_pw_set(args.username, os.environ.get("SLOPEWATCH_MQTT_PASSWORD"))

    def connected(connection, _userdata, _flags, reason, _properties):
        if reason.is_failure:
            print(f"Broker refused connection ({reason})", file=sys.stderr)
        else:
            for suffix in ("telemetry/+", "diagnostics", "meta", "status"):
                connection.subscribe(f"{PREFIX}/+/{suffix}", qos=1)

    def message(_connection, _userdata, event):
        observed_at = datetime.now(timezone.utc).isoformat(timespec="milliseconds").replace("+00:00", "Z")
        try:
            packet = decode(event.topic, event.payload)
            if packet is not None:
                print(json.dumps({"observed_at": observed_at, "topic": event.topic,
                                  "retained": event.retain, "payload": packet}), flush=True)
        except (ValueError, TypeError, KeyError, AttributeError) as error:
            print(f"{event.topic}: {error}", file=sys.stderr)

    client.on_connect = connected
    client.on_message = message
    client.connect_async(args.host, args.port or (8883 if args.tls else 1883))
    try:
        client.loop_forever(retry_first_connection=True)
    except KeyboardInterrupt:
        client.disconnect()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("host", nargs="?")
    parser.add_argument("--port", type=int)
    parser.add_argument("--tls", action="store_true")
    parser.add_argument("--username", help="password comes from SLOPEWATCH_MQTT_PASSWORD")
    parser.add_argument("--fixtures", action="store_true")
    args = parser.parse_args()
    if args.fixtures:
        check_fixtures()
    elif args.host:
        subscribe(args)
    else:
        parser.error("provide a broker hostname or --fixtures")


if __name__ == "__main__":
    main()
