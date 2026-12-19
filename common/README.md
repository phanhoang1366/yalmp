# SlopeWatch MQTT v1

Nodes publish under `slopewatch/v1/nodes/{node_id}/`. Each node uses distinct MQTT client and node IDs. The reference subscriber reads the motion, environment, position, diagnostics, metadata and status topics across nodes.

```sh
python common/mqtt_subscriber.py --fixtures
python common/mqtt_subscriber.py BROKER --tls
```

The subscriber uses Paho and falls back to the copy bundled with the gateway. The gateway examples in `fixtures/mqtt` were generated with the existing Python serializers using representative test values. The iOS examples are serialization fixtures. The coordinates are illustrative.

| Field | Meaning |
|---|---|
| `schema_version`, `node_id` | Shared envelope version and node identity |
| `message_type`, `sequence`, `session_id`, `data` | Measurement identity and payload. Gateway periodic HEALTH uses its existing `reported_at`, `health`, and `statistics` fields. |
| `source_uptime_ms`, `measured_at` | iPhone boot-relative time and UTC measurement time. MOT uses the end of its window, ENV uses the pressure sample time, and POS uses the original fix time. |
| `deployment_mode` | iPhone measurement context, either `stationary` or `portable`. |
| `mcu_uptime_ms`, `gateway_session_id`, `received_at` | Existing gateway fields with their original meanings. |

On the iPhone, sequence numbers advance when messages are created. QoS 1 retransmissions keep the same `node_id`, `session_id` and `sequence`. Queue expiry and drops can leave sequence gaps, and current health may arrive before older queued telemetry. Retained status and metadata sit outside the measurement sequence.

MOT shares `rms_g`, `peak_g`, `roll_deg`, `pitch_deg`, `valid`, `impact` and `vibration_active`. The iPhone adds `crest_factor`. Invalid windows carry null measurements and may retain the last known vibration state alongside `valid: false`. iPhone ENV adds `pressure_hpa` and omits unsupported sensors. POS uses decimal degrees, meters, the original UTC `fix_at`, and `fix_age_s` measured when the fix was accepted.
