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


def validate_motion(data, gateway):
    valid = data.get("valid")
    fields = ("rms_g", "peak_g", "roll_deg", "pitch_deg")
    if type(valid) is not bool or not set(fields) <= data.keys():
        raise ValueError("incomplete motion summary")
    maximum = 8 if gateway else sys.float_info.max
    for key, low, high in zip(fields, (0, 0, -180.001, -90.001), (maximum, maximum, 180.001, 90.001)):
        value = data[key]
        if not valid:
            if value is not None:
                raise ValueError("invalid motion requires null measurements")
        elif not gateway and low < 0 and value is None:
            continue
        elif type(value) not in (int, float) or not low <= value <= high:
            raise ValueError(f"invalid {key}")

    counters = ("impact_events", "vibration_events")
    if gateway or any(key in data for key in counters):
        for key in counters:
            if type(data.get(key)) is not int or not 0 <= data[key] < 2**32:
                raise ValueError(f"invalid {key}")
    if gateway:
        flags = data.get("flags")
        if type(flags) is not int or not 0 <= flags <= 255:
            raise ValueError("invalid motion flags")
        for bit, key in enumerate(("vibration_active", "impact", "valid", "overrun", "i2c_fault")):
            if data.get(key) is not bool(flags & (1 << bit)):
                raise ValueError(f"flag mismatch for {key}")
    elif valid:
        crest = data.get("crest_factor")
        if (type(data.get("impact")) is not bool or type(data.get("vibration_active")) is not bool
                or crest is not None and (type(crest) not in (float, int) or not 0 <= crest <= sys.float_info.max)):
            raise ValueError("invalid motion indicators")
    elif ("impact" not in data or data["impact"] is not None or "vibration_active" not in data
          or data["vibration_active"] is not None and type(data["vibration_active"]) is not bool):
        raise ValueError("invalid degraded motion indicators")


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
    if not isinstance(value, str) or not re.fullmatch(
            r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?Z", value):
        raise ValueError("expected a UTC timestamp ending in Z")
    dt = datetime.fromisoformat(value[:-1] + "+00:00")
    return dt.replace(microsecond=dt.microsecond // 1000 * 1000)


def validate_position(data, envelope_time):
    if data.get("valid") is not True:
        raise ValueError("POS requires a valid fix")
    limit = sys.float_info.max
    for key, low, high in (
        ("latitude_deg", -90, 90), ("longitude_deg", -180, 180),
        ("fix_age_s", 0, limit), ("horizontal_accuracy_m", 0, limit),
        ("altitude_m", -limit, limit), ("hdop", 0, limit),
        ("satellites", 0, 255), ("fix_quality", 1, 255),
    ):
        value = data.get(key)
        if value is None and key not in ("latitude_deg", "longitude_deg", "fix_age_s"):
            continue
        if (type(value) not in (int, float) or not low <= value <= high
                or (key in ("satellites", "fix_quality") and type(value) is not int)):
            raise ValueError(f"invalid {key}")
    source = data.get("fix_time_source", "receiver")
    if source not in ("receiver", "estimated", "untrusted"):
        raise ValueError("invalid fix time source")
    if source == "untrusted" and data.get("fix_at") is None:
        return
    fix = timestamp(data.get("fix_at"))
    if source != "untrusted" and (fix - envelope_time).total_seconds() > 5:
        raise ValueError("fix postdates the envelope")


def validate_diagnostics(packet, gateway):
    data = packet.get("data", {})
    health = packet.get("health") if gateway else data
    if gateway and (not isinstance(health, dict) or type(health.get("serial_connected")) is not bool):
        raise ValueError("missing gateway serial status")
    for key in ("receiver_connected", "fix_available"):
        if key in health and type(health[key]) is not bool:
            raise ValueError(f"invalid {key}")
    for key in ("motion_stale", "environment_stale", "location_updates_paused",
                "background_location_enabled", "background_monitoring_enabled"):
        if key in data and type(data[key]) is not bool:
            raise ValueError(f"invalid {key}")
    battery = data.get("battery_pct")
    if battery is not None and (type(battery) not in (int, float) or not 0 <= battery <= 100):
        raise ValueError("invalid battery percentage")
    if packet["message_type"] == "HB":
        heap, flags = data.get("free_heap_bytes"), data.get("flags")
        if (type(heap) is not int or not 0 <= heap < 2**32
                or type(flags) is not int or not 0 <= flags <= 255
                or data.get("uart_tx_error") is not bool(flags & 1)):
            raise ValueError("invalid heartbeat")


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
    if packet.get("gateway") == "landslided" and source != "gateway":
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

    if "record_id" in packet and (not gateway or kind not in ("MOT", "ENV", "POS")
                                  or not isinstance(packet["record_id"], str) or not packet["record_id"]):
        raise ValueError("invalid durable record")
    gateway_health = kind == "HEALTH" and gateway
    if gateway_health and ("sequence" in packet or "data" in packet):
        raise ValueError("gateway timer HEALTH must be unsequenced")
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
        envelope_time = timestamp(packet.get("measured_at"))
        if packet.get("deployment_mode") not in {"portable", "stationary"}:
            raise ValueError("invalid deployment mode")
    elif not gateway_health:
        if type(packet.get("mcu_uptime_ms")) is not int or not 0 <= packet["mcu_uptime_ms"] < 2**32 or packet["sequence"] >= 2**32:
            raise ValueError("missing MCU uptime")
        envelope_time = timestamp(packet.get("received_at"))
    else:
        envelope_time = timestamp(packet.get("reported_at"))

    if kind == "ENV":
        validate_environment(packet["data"], gateway)
    elif kind == "MOT":
        validate_motion(packet["data"], gateway)
    elif kind == "POS":
        validate_position(packet["data"], envelope_time)
    elif kind in ("HB", "HEALTH"):
        validate_diagnostics(packet, gateway)
    return packet


def check_fixtures():
    expected = {
        "gateway_position": "POS", "gateway_position_untrusted": "POS",
        "esp32_gateway_position": "POS", "direct_position_cached": "POS",
        "gateway_health_no_fix": "HEALTH", "direct_heartbeat": "HB",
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

    for name in ("ios_position", "gateway_position"):
        original = json.loads((FIXTURES / f"{name}.json").read_bytes())
        topic = f"{PREFIX}/{original['node_id']}/telemetry/position"
        for case in json.loads((FIXTURES.parent / "mqtt_pos_rejected.json").read_bytes()):
            packet = dict(original, data={**original["data"], **case["override"]})
            try:
                decode(topic, json.dumps(packet))
            except ValueError:
                continue
            raise ValueError(f"accepted malformed {name}: {case['name']}")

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
