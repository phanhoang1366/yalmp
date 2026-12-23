"""Read SlopeWatch v1 publications or check the offline interoperability fixtures."""

import argparse
import json
import math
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
ENV_FIELDS = {
    "temperature_c": (1, -40, 80),
    "humidity_percent": (2, 0, 100),
    "rain_raw": (4, 0, 4095),
    "soil_raw": (8, 0, 4095),
    "pressure_hpa": (0, 0, sys.float_info.max),
    "light_lux": (0, 0, sys.float_info.max),
}


def validate_environment(data, ssp):
    if not ENV_FIELDS.keys() & data.keys():
        raise ValueError("missing environmental channels")
    mask = data.get("valid_mask")
    if ssp or "valid_mask" in data:
        if type(mask) is not int or not 0 <= mask <= 255:
            raise ValueError("invalid environmental mask")
    for key, (bit, low, high) in ENV_FIELDS.items():
        value = data.get(key)
        if bit and mask is not None:
            if (ssp and key not in data) or bool(mask & bit) != (value is not None):
                raise ValueError(f"mask mismatch for {key}")
        if key + "_age_s" in data:
            age = data[key + "_age_s"]
            if key not in data or type(age) not in (int, float) or not 0 <= age <= 2147483647:
                raise ValueError(f"invalid age for {key}")
        if value is None:
            continue
        if (type(value) not in (int, float) or not low <= value <= high
                or (bit in (4, 8) and type(value) is not int)
                or (key == "pressure_hpa" and value == 0)):
            raise ValueError(f"invalid {key}")


def timestamp(value):
    if not isinstance(value, str):
        raise ValueError("timestamp must be a string")
    dt = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if dt.utcoffset() is None:
        raise ValueError("timestamp must carry a time zone")


def decode(topic, payload):
    def reject_constant(value):
        raise ValueError(f"invalid JSON number {value}")

    def finite_number(value):
        number = float(value)
        if not math.isfinite(number):
            reject_constant(value)
        return number

    match = re.fullmatch(rf"{PREFIX}/([A-Za-z0-9_.-]{{1,64}})/(.+)", topic)
    packet = json.loads(payload, parse_constant=reject_constant, parse_float=finite_number)
    if not match or not isinstance(packet, dict):
        raise ValueError("invalid SlopeWatch topic or envelope")
    node, suffix = match.groups()
    if type(packet.get("schema_version")) is not int or packet["schema_version"] != 1 or packet.get("node_id") != node:
        raise ValueError("unsupported schema or mismatched node identity")
    source = packet.get("source")
    if "source" not in packet:
        raise ValueError("missing source")
    if not isinstance(source, str) or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,63}", source):
        raise ValueError("invalid source")
    gateway = "gateway_session_id" in packet
    if gateway and (not isinstance(packet["gateway_session_id"], str) or not packet["gateway_session_id"]):
        raise ValueError("invalid gateway session")
    if (gateway or packet.get("gateway") == "landslided") and source != "gateway":
        raise ValueError("conflicting gateway source")
    if "deployment_mode" in packet and packet["deployment_mode"] not in ("portable", "stationary"):
        raise ValueError("invalid deployment mode")
    if "site_id" in packet and (not isinstance(packet["site_id"], str) or not packet["site_id"]):
        raise ValueError("invalid site identifier")
    if suffix in {"meta", "status"}:
        if "message_type" in packet:
            raise ValueError("unexpected message type on control")
        if suffix == "status" and (not isinstance(packet.get("online"), bool)
                                   or not isinstance(packet.get("reason"), str) or not packet["reason"]):
            raise ValueError("missing status online flag")
        if suffix == "meta" and "gateway" in packet and (not isinstance(packet["gateway"], str) or not packet["gateway"]):
            raise ValueError("invalid gateway")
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
    if not gateway:
        if type(packet.get("source_uptime_ms")) is not int or not 0 <= packet["source_uptime_ms"] < 2**63:
            raise ValueError("invalid source uptime")
        if not 1 <= packet["sequence"] < 2**64:
            raise ValueError("invalid direct sequence")
        timestamp(packet["measured_at"])
        if packet.get("deployment_mode") not in {"portable", "stationary"}:
            raise ValueError("invalid deployment mode")
    elif not gateway_health:
        if type(packet.get("mcu_uptime_ms")) is not int or not 0 <= packet["mcu_uptime_ms"] < 2**32 or packet["sequence"] >= 2**32:
            raise ValueError("missing MCU uptime")
        timestamp(packet["received_at"])
    else:
        timestamp(packet["reported_at"])

    if kind == "ENV":
        validate_environment(packet["data"], gateway)
    elif kind == "MOT":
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
        "android_metadata": "meta", "android_motion": "MOT", "android_health_no_env": "HEALTH",
        "android_environment": "ENV", "esp32_metadata": "meta", "esp32_environment": "ENV",
        "esp32_environment_analog": "ENV", "esp32_environment_failed": "ENV",
        "future_metadata": "meta", "future_environment": "ENV",
    }
    for name, kind in expected.items():
        fixture = (FIXTURES / f"{name}.json").read_bytes()
        packet = json.loads(fixture)
        suffix = SUFFIXES.get(kind, kind)
        topic = f"{PREFIX}/{packet['node_id']}/{suffix}"
        if decode(topic, fixture) != packet:
            raise ValueError(f"unexpected result for {name}")
        missing = dict(packet)
        del missing["source"]
        try:
            decode(topic, json.dumps(missing))
        except ValueError as error:
            if str(error) != "missing source":
                raise
        else:
            raise ValueError(f"accepted missing source for {name}")
        packet["future_optional_field"] = True
        if decode(topic, json.dumps(packet)) != packet:
            raise ValueError("optional extension rejected")
        if kind == "meta":
            packet.setdefault("capabilities", {})["future_measurement"] = False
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

    conflict = (FIXTURES.parent / "mqtt_source_conflict.json").read_bytes()
    topic = f"{PREFIX}/{json.loads(conflict)['node_id']}/meta"
    try:
        decode(topic, conflict)
    except ValueError:
        pass
    else:
        raise ValueError("accepted conflicting source evidence")

    bad_env = json.loads((FIXTURES / "esp32_environment.json").read_bytes())
    for case in json.loads((FIXTURES.parent / "mqtt_env_rejected.json").read_bytes()):
        bad_env["data"] = case["data"]
        try:
            decode(f"{PREFIX}/{bad_env['node_id']}/telemetry/environment", json.dumps(bad_env))
        except ValueError:
            continue
        raise ValueError(f"accepted malformed ENV: {case['name']}")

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
            topics = ("meta", "status") if args.controls_only else ("telemetry/+", "diagnostics", "meta", "status")
            for suffix in topics:
                connection.subscribe(f"{PREFIX}/+/{suffix}", qos=1)

    def message(_connection, _userdata, event):
        observed_at = datetime.now(timezone.utc).isoformat(timespec="milliseconds").replace("+00:00", "Z")
        try:
            packet = decode(event.topic, event.payload)
            if packet is not None:
                print(json.dumps({"observed_at": observed_at, "topic": event.topic,
                                  "retained": event.retain, "payload": packet}), flush=True)
        except (ValueError, TypeError, KeyError, AttributeError) as error:
            print(f"{event.topic} retained={event.retain}: {error}", file=sys.stderr)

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
    parser.add_argument("--controls-only", action="store_true", help="inspect metadata and status without telemetry")
    args = parser.parse_args()
    if args.fixtures:
        check_fixtures()
    elif args.host:
        subscribe(args)
    else:
        parser.error("provide a broker hostname or --fixtures")


if __name__ == "__main__":
    main()
