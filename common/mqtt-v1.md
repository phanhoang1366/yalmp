# MQTT v1 ingestion contract

**Breaking pre-release revision, C.3.1.2.** Every JSON payload now requires `source`. The topic prefix and `schema_version: 1` are unchanged by design. Follow the [coordinated cutover](mqtt-v1-cutover.md) before resuming publication. The following matrix and POS rules complete the v1 contract for consumers. Freeze the required fields, types and meanings here. Optional compatible fields, capability keys and publisher identifiers can be added. Document any new kind and route, and allow existing consumers to skip it safely. Renaming or removing fields, introducing a required field or changing semantics requires v2.

SlopeWatch uses MQTT 3.1.1. The application schema version is the JSON integer `1`. Subscribe to `slopewatch/v1/nodes/+/telemetry/+`, `slopewatch/v1/nodes/+/diagnostics`, `slopewatch/v1/nodes/+/meta` and `slopewatch/v1/nodes/+/status`. Request QoS 1 for the current default publishers. Each payload is a UTF-8 JSON object. The node topic segment must match `node_id` exactly and match `^[A-Za-z0-9_.-]{1,64}$`. IDs are case-sensitive.

| Suffix after node ID | message_type | Retained | Normal publication |
|---|---|---|---|
| meta | absent | yes | Connect or reconnect and capability changes |
| status | absent | yes | Online at connect, offline at clean disconnect or broker will |
| telemetry/motion | MOT | no | Gateway snapshot about 1 Hz, phone once per finalized window |
| telemetry/environment | ENV | no | About every 5 s when supported, any recognized subset |
| telemetry/position | POS | no | Direct or gateway, valid fixes with applicable consent |
| diagnostics | HB | no | Device heartbeat, currently about every 5 s on the gateway |
| diagnostics | HEALTH | no | Gateway timer or health transition, direct publishers typically every 10 s |

## Envelope compatibility matrix

These are consumer capabilities. A publisher implements only the measurements and diagnostics it supports. The presence of a nonempty `gateway_session_id` selects gateway rules independently of platform.

| Kind or control | Direct | Gateway |
|---|---|---|
| MOT | Sequenced, nullable angles and optional paired counters | Sequenced SSP snapshot with flags and counters |
| ENV | Sequenced, recognized subset | Sequenced SSP snapshot with four masked keys and optional extra channels |
| POS | Sequenced, original or cached fix | Sequenced, same fix rules and separate gateway receipt clock |
| HB | [Sequenced device counters and flags](fixtures/mqtt/direct_heartbeat.json) | Sequenced HB plus top-level health |
| HEALTH | Sequenced diagnostic data | Timer snapshot with reported_at and top-level health, no sequence or data |
| meta | Retained identity and optional capabilities | Same plus gateway session, optionally implementation and protocol |
| status and will | Retained identity, online and reason | Same plus gateway session |

Only gateway MOT, ENV and POS may use `record_id` for durable delivery. Deployment mode, clock names, integer widths, serial snapshot validation and timer shape follow the selected envelope. No measurement kind requires a particular publisher family. The Python subscriber skips unknown kinds and the collector counts them as unsupported. Neither promotes an unknown kind to a known measurement.

## Routing and fields

Require `schema_version`, `node_id` and `source` throughout. Route control messages by topic first. For known measurement kinds require the matching suffix, a nonempty `session_id`, nonnegative integer `sequence`, and object `data`. **Gateway timer HEALTH is the exception** described below. Allow additive fields. Count or quarantine unknown versions, message kinds, topic mismatches and malformed input independently of valid traffic. Preserve absent, null, false and numeric zero separately. Reject nonfinite numbers. Timestamps are UTC ISO 8601 strings with milliseconds and Z from current producers. Preserve the original value and record the consumer's own UTC receipt time.

### Publisher identity

The required top-level string `source` identifies the publisher family. Use a stable case-sensitive ASCII identifier matching `^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`. Use the same value for all telemetry, diagnostics (including HB and timer HEALTH), retained metadata and every status (connected, shutdown and Last Will). Keep node IDs unique across families.

| Implementation | Required value |
|---|---|
| landslided | `gateway` |
| iosnode | `ios` |
| androidnode | `android` |
| espnode | `esp32` |

The names above identify the current implementations. Future identifiers such as `weather.v2` are valid without server changes. Missing, null, blank, non-string, overlength and malformed identifiers invalidate the entire packet, including on an already known node.

The explicit implementation declaration `gateway: "landslided"` requires `source: "gateway"`. A gateway session alone permits any valid publisher family, including `esp32`, and cannot supply a missing source. Never derive source from an ID prefix, a sensor, a clock shared by direct publishers or deployment mode. Detect conflicting declarations and isolate them without replacing a known identity. Source is descriptive metadata and conveys no authorization.

Deployment mode and capabilities are independent of source. Gateway deployment mode is optional. Direct measurements and direct HEALTH require `deployment_mode`. When present, use `stationary` or `portable`. Use boolean capability keys when known. Omission means unknown. A node can publish MOT without ENV, ENV without MOT or neither. A publisher with no environmental measurements should omit ENV. See [the publisher audit and integration notes](publisher-audit.md).

| Envelope | Additional fields |
|---|---|
| Gateway MOT, ENV, POS and HB | `gateway_session_id` (process UUID), `mcu_uptime_ms` (uint32), `received_at` (gateway UTC serial poll time). `session_id` identifies a gateway-observed MCU epoch. `sequence` is the SSP uint32. Durable MOT/ENV/POS add `record_id` (UUID hex). |
| Gateway timer HEALTH | `gateway_session_id`, `session_id`, `reported_at` and top-level diagnostics. Omits sequence, data, uptime and received_at. |
| Direct MOT, ENV, POS, HB and HEALTH | `deployment_mode` is `stationary` or `portable`. `session_id` identifies one acquisition session. `sequence` is a UInt64 starting at 1 across kinds. `source_uptime_ms` is a nonnegative integer derived from boot-relative time, up to 2^63−1. `measured_at` is UTC. Optional `site_id` also occurs on controls. |

Treat IDs as opaque strings. Gateway UUIDs are compact hex, iPhone session UUIDs are lowercase and hyphenated. Go consumers should decode integers directly into typed fields or use `json.Number` to preserve sequence precision. SQLite integers are signed 64-bit. Use a lossless representation for the full unsigned range.

## Measurement payloads

**MOT** carries boolean `valid`, numbers `rms_g` and `peak_g` in g, `roll_deg` and `pitch_deg` in degrees, and event indicators `impact` and `vibration_active`. An invalid window carries null for all four measurements. An iOS window can have valid acceleration with null angles when gravity is unusable. An invalid iOS window has null impact and a nullable last known vibration state. The gateway expands flags even on invalid snapshots. Gate event processing on validity.

- Current gateway and phone publishers report uint32 `impact_events` (valid windows at or above the peak threshold) and `vibration_events` (transitions into active vibration). Invalid windows retain counts. The phone counts per acquisition session even with MQTT off. The STM32 counts per MCU run. Older phone builds omit both fields.
- Gateway MOT adds byte `flags` and boolean `overrun` and `i2c_fault`. [SSP v1](ssp-v1.md) defines the scaling and flags. Gateway JSON already uses physical units.
- Phone MOT adds nullable dimensionless `crest_factor`. On invalid windows the top-level `quality` object can include `reason` (sampling_gap, sampling_interrupted, insufficient_coverage or invalid_sample), integer `sample_count` and `expected_samples`, and numeric `max_sample_gap_ms`. Timestamp is window end, possibly early for an interrupted window. Missing intervals can produce no message.
- The STM32 and iOS implementations use dynamic acceleration magnitude. Defaults are peak ≥0.10 g for impact, RMS ≥0.025 g for three windows to activate vibration and ≤0.012 g for five to clear. Phone thresholds are adjustable. STM32 uses 100 samples per window. iOS uses one-second windows, time-weighted RMS, default 80% coverage and a 100 ms maximum gap. Invalid iOS windows clear persistence. Phone angles use the opposite of Core Motion gravity. Mounting and axis alignment matter.

**ENV** carries one or more recognized keys in `data`. A direct publisher can send any subset. Validate every supplied channel, including those alongside valid pressure. Unknown extension keys alone cannot form a measurement.

| Key | Capability | Numeric value | SSP mask bit value |
|---|---|---|---|
| temperature_c | air_temperature | −40 to 80 °C | 1 |
| humidity_percent | relative_humidity | 0 to 100% | 2 |
| rain_raw | surface_wetness | integer 0–4095 | 4 |
| soil_raw | soil_moisture | integer 0–4095 | 8 |
| pressure_hpa | pressure | positive hPa | — |
| light_lux | ambient_light | nonnegative lux | — |

Omit channels outside a snapshot. An explicit null reports a failed channel and interrupts its valid series. All-null recognized channels can report a complete sensor failure. Zero is an observation where in range. Empty objects, strings, booleans, nonfinite numbers and contradictory masks are invalid. The SSP gateway always includes its four masked fields and a byte `valid_mask`. Direct publishers can omit the mask. If included, each known bit must agree with presence of a non-null value. Preserve unknown bits. Optional `<key>_age_s` for a supplied channel is elapsed seconds at observation, from 0 to 2147483647. Use fresh samples and their actual timestamps for analog assessment. Updated ages alone do not constitute new observations.

Keep channels sampled together in one packet. Use distinct capture ticks for subsequent observations and reuse the original identity on retry. The legacy iPhone publishes only pressure, converted from kPa by multiplying by 10. See [Android without pressure](fixtures/mqtt/android_environment.json), [DHT only](fixtures/mqtt/esp32_environment.json), [with analog sensors](fixtures/mqtt/esp32_environment_analog.json) and [explicit failures](fixtures/mqtt/esp32_environment_failed.json).

## Position and GPS time

Publish a POS only for a valid coordinate fix, subject to location consent where applicable. A cached fix is allowed. Preserve its original acquisition time. A channel that has never had a fix needs no POS.

| Field in `data` | Rule |
|---|---|
| `valid` | Required JSON boolean true. Report loss of fix through diagnostics. |
| `latitude_deg`, `longitude_deg` | Required finite decimal degrees in [−90, 90] and [−180, 180]. Zero is a real coordinate. Never substitute a sentinel point. |
| `fix_age_s` | Required finite, nonnegative seconds from capture to publisher acceptance, including time cached at that point. Use monotonic elapsed time when possible. Keep unchanged on retry. |
| `fix_at` | Original fix UTC with Z. Required except for explicit `untrusted`. Preserve millisecond precision and use the same value for each copy. |
| `fix_time_source` | Optional string. Omission preserves the existing publisher's asserted UTC. Use `receiver` for trusted GPS UTC, `estimated` for a publisher estimate, or `untrusted` for an unusable clock. |
| `altitude_m` | Optional finite metres, including negative values. |
| `horizontal_accuracy_m` | Optional nonnegative finite metres when reported. Only this field supplies the map accuracy radius. |
| `hdop` | Optional finite nonnegative horizontal dilution of precision, dimensionless. Never convert it directly to metres. |
| `satellites` | Optional integer 0–255, count used for the fix. |
| `fix_quality` | Optional integer 1–255, receiver fix quality code. Zero signifies no fix and precludes POS. |

Omit unavailable optional numeric fields or send null. Keep the receiver's quality code and precision. Do not infer confidence or quality from the satellite count.

### Which clock to send

1. Direct `measured_at` is the publisher's observation time. Current phones set it to `fix_at`. A later observation of a cached fix may differ. Gateway `received_at` is the original gateway receipt time. Keep the source or MCU monotonic tick from the corresponding observation. Neither time changes on MQTT retry.
2. Prefer trusted full-date GPS UTC. If the receiver lacks that clock, an estimate requires an explicit `fix_time_source: "estimated"` and a stable `fix_at`. Derive it once at the publisher using a trusted UTC anchor and a known monotonic interval to acquisition. Account for rollover, buffering and clock validity. Never recompute from outbox delivery. Time of day alone or uptime without an anchor is insufficient.
3. With valid coordinates and known age but no usable UTC, set `fix_time_source: "untrusted"` and omit `fix_at` or send null. An explicitly untrusted UTC string can be retained for audit. [Example](fixtures/mqtt/gateway_position_untrusted.json). If even age is unknown, publish diagnostics alone.
4. The collector records its own receipt separately. History and freshness use the trusted or estimated fix time. A fix more than five seconds after the envelope is contradictory. Dates before 2000 or more than five seconds ahead of collector receipt are suspect. Untrusted and suspect rows are available in raw CSV at the envelope or fallback receipt time. They cannot set current coordinates, update last-valid times, contribute to chart extrema or create a map point. A delayed valid fix remains historical within retention.

Retries preserve all fields, including sessions, sequence, tick, original clocks and optional durable ID. Deduplicate by node and record ID when present, otherwise by node, session and sequence. A separate transmission of a cached fix can have a new identity. The collector counts the first usable fix per node and UTC millisecond once. It retains later copies in raw CSV with `repeated=true`. Age at acceptance is a lower bound on current age and is never subtracted from `fix_at`.

### Gateway POS example for Phase B.8

Publish [this synthetic packet](fixtures/mqtt/gateway_position.json) on `slopewatch/v1/nodes/bridge-gps/telemetry/position`, non-retained. Here the gateway accepted the fix ten seconds after capture. The receiver reports HDOP without a horizontal error estimate.

```json
{
  "schema_version": 1,
  "node_id": "bridge-gps",
  "source": "gateway",
  "message_type": "POS",
  "session_id": "0123456789abcdef0123456789abcdef",
  "gateway_session_id": "fedcba9876543210fedcba9876543210",
  "sequence": 42,
  "mcu_uptime_ms": 720000,
  "received_at": "2026-12-19T12:34:56.000Z",
  "deployment_mode": "portable",
  "data": {
    "valid": true,
    "latitude_deg": 0.005,
    "longitude_deg": 0.006,
    "altitude_m": 25.5,
    "satellites": 8,
    "fix_quality": 1,
    "hdop": 0.9,
    "fix_at": "2026-12-19T12:34:46.000Z",
    "fix_time_source": "receiver",
    "fix_age_s": 10
  }
}
```

The planned NEO-6M → STM32 USART2 → SSP → landslided path needs to preserve coordinates, validity, time provenance, monotonic capture age and available quality fields through the serial hop. The current [SSP v1](ssp-v1.md) encoder and parser have no POS frame. This example defines the MQTT boundary only. The deployed outbox still stores MOT and ENV. A future durable implementation can follow the [estimated ESP32 gateway example](fixtures/mqtt/esp32_gateway_position.json). Compare the [existing phone packet](fixtures/mqtt/ios_position.json) and [cached direct observation](fixtures/mqtt/direct_position_cached.json).

## Diagnostics

Both HB envelopes require `data.free_heap_bytes` (uint32), `data.flags` (uint8) and `data.uart_tx_error` (boolean matching bit 0). Gateway HB and timer HEALTH require top-level `health.serial_connected` (boolean). The deployed gateway supplies additional diagnostic fields.

**GPS availability** uses optional booleans `receiver_connected` and `fix_available` inside gateway `health` or direct diagnostic `data`. Omit unknown state. A working receiver can report [connected with no fix](fixtures/mqtt/gateway_health_no_fix.json). A later receiver disconnect, gateway serial loss or explicit loss of fix makes the previous fix stale until a new fix arrives. Neither a healthy receiver nor a positive availability report advances position time. A capability describes fitted support independently of permission, connectivity and current fix.

- `health` includes booleans `serial_connected`, `mqtt_connected`, `motion_stale`, `environment_stale`, `heartbeat_missing`, per-channel `environment_fields_stale` (temperature, humidity, rain, soil), and nullable per-kind seconds in `last_received_age_s` (MOT, ENV, HB). Defaults are 4 s for motion and 15 s for environment and heartbeat. All environmental fields must go stale for the aggregate to go stale with serial connected. Repeated capture ticks do not refresh valid-measurement time.
- `last_heartbeat` is null until observed or after reset. Otherwise it contains HB data plus sequence and MCU uptime. `statistics` includes received frames, CRC, framing, noise, sequence anomalies, serial failures and live MQTT drops/pending counts. See [heartbeat](fixtures/mqtt/gateway_heartbeat.json) and [timer HEALTH](fixtures/mqtt/gateway_health.json).
- When storage is enabled, `storage` reports health, optional error, clock trust, pending counts/bytes, oldest pending age in seconds (nullable), database/WAL/free disk bytes and commit, expiry, eviction, rejection, overflow and shutdown counters. `delivery` reports publish attempts, acknowledgements, removals, replayed count, inflight, acknowledged pending removal and reconnects. Fields can be absent during initialization or failure.

Direct HEALTH uses `data`. Publish measurements on ENV even if pressure is unavailable. A diagnostic field with the same name does not update a measurement. If reporting `environment_stale`, base it on the actual supported channels. A node without ENV can omit this flag.

The following details describe the deployed iOS implementation. Accept partial snapshots at startup and older builds. Rates are Hz, gaps and motion age are ms, location age and foreground absence are seconds, battery is percent, and counts are nonnegative integers.

- `motion_stale` is true until a valid window completes and after four seconds without one. `environment_stale` is true until a valid pressure sample arrives and after five seconds without one. `last_pressure_age_s` measures seconds since the last valid sample and is null before the first. Invalid readings do not refresh these timers. The [older HEALTH fixture](fixtures/mqtt/ios_health.json) omits these additions.

- `application_state` is active, inactive or background. `background_monitoring_enabled`, `background_location_enabled` and `location_updates_paused` are booleans. Optional `foreground_absence_s` measures time away from foreground. `last_location_age_s` depends on publication consent.
- `effective_sample_rate_hz`, `gyro_rate_hz`, `last_motion_age_ms` and `battery_pct` may be null. `estimated_missed_motion_samples`, `motion_valid_windows`, `motion_invalid_windows`, `max_sample_gap_ms` and `max_processing_gap_ms` describe acquisition. Sample gaps use sensor time and processing gaps use callback arrival time.
- `mqtt_submitted`, `mqtt_acknowledged`, `mqtt_sent_qos0`, `mqtt_pending`, `mqtt_expired`, `mqtt_capacity_drops`, `mqtt_dropped` and `mqtt_reconnects` describe publisher activity. Pending is a gauge. Counts can span acquisition sessions. [Background example](fixtures/mqtt/ios_health_background.json)

## Discovery, delivery and replay

Gateway controls include `gateway_session_id`. landslided metadata adds `gateway: "landslided"`, `protocol: "SSP"`, `protocol_version: 1`. Controls omit `message_type` because the topic provides the route. Any publisher can include a `capabilities` map of booleans. Metadata may contain just the three required identity fields. Shared keys include accelerometer, gyroscope, device_motion, magnetometer, location, battery and the environmental capabilities above. Advertise only supported features as true. Explicit false means unsupported. Unknown or omitted keys are possible. Status carries boolean `online` and string `reason` (connected, shutdown or connection_lost). Register the retained offline status will on every CONNECT, with the same source and node ID. Controls have no measurement sequence or acquisition time.

The shipped gateway stores MOT and ENV in a bounded SQLite outbox. New records have their explicit source before storage. The [offline upgrade](mqtt-v1-cutover.md) is the single exception to preserving stored payloads byte for byte. Durability starts at commit. Replay uses the original topic and payload in insertion order with QoS 1, default ten inflight and ten submissions per second. PUBACK permits deletion. Pressure on storage evicts older ordinary records before protected impact or vibration records. Low disk space, queue overflow, expiry or write failure can lose readings. Default retention is seven days for trusted records with current clock trust. Other gateway messages use configured live QoS (0, 1 or 2, default 1). With storage off all gateway publications are live.

iOS telemetry defaults to QoS 1 with QoS 0 selectable. Retained controls use QoS 1. The phone keeps up to 128 telemetry entries in RAM by default, drops oldest eligible queued records at capacity, expires measurements after 60 s by monotonic age, and retries connections with 1–60 s exponential backoff. It resends eligible unacknowledged QoS 1 records with their original identity. Health and retained announcements are regenerated. Explicit disconnect, connection reconfiguration and foreground-only backgrounding clear pending records. Revoking POS consent clears queued position entries. A reconnect can deliver older readings after newer health.

See [the audit](../docs/protocol-audit.md) for deduplication and event rules. A broker acknowledgement covers publisher-to-broker delivery. End-to-end storage requires separate consumer handling.
