# SlopeWatch shared contracts

Start with [SSP v1](ssp-v1.md), [MQTT v1](mqtt-v1.md) and [the ingestion audit](../docs/protocol-audit.md). Run the [contract tests](../README.md#check-the-contracts) from the repository root.

Each [SSP vector](fixtures/ssp_v1.json) decodes to an ASCII frame including CRLF. The `mqtt` key names the expected gateway file under [fixtures/mqtt](fixtures/mqtt/). The `error` key names a parser counter for rejected frames. MQTT files are independent examples with fixed times and IDs. Some deliberately reuse identities across alternatives, including normal and degraded phone motion and the live and durable gateway event. Use a single variant when simulating retries.

Compare `gateway_environment` (rain invalid) with `gateway_environment_valid`, and `gateway_heartbeat` with `gateway_health` for the two gateway diagnostic shapes. The iOS examples include both foreground and background health, an offline will and motion with missing angles.

See the [breaking v1 revision and deployment order](mqtt-v1-cutover.md) and [publisher audit](publisher-audit.md). Synthetic direct examples include a handset with light but no pressure, a handset without ENV, DHT-only and analog nodes, explicit sensor failures, and a future publisher. The [missing source example](fixtures/mqtt_missing_source.json) is a rejected input. Both the reference subscriber and server check the [rejected ENV objects](fixtures/mqtt_env_rejected.json) and [conflicting metadata](fixtures/mqtt_source_conflict.json) separately from valid packets.

For positioning see the [envelope matrix](mqtt-v1.md#envelope-compatibility-matrix) and [gateway GPS handoff](mqtt-v1.md#gateway-pos-example-for-phase-b8). The [rejected POS cases](fixtures/mqtt_pos_rejected.json) apply the same data overrides to valid gateway and phone examples. Both consumers exercise them.

## Reference subscriber

Nodes publish under `slopewatch/v1/nodes/{node_id}/`. Each node uses distinct MQTT client and node IDs. The reference subscriber reads the motion, environment, position, diagnostics, metadata and status topics across nodes.

```sh
python common/mqtt_subscriber.py --fixtures
python common/mqtt_subscriber.py BROKER --tls
python common/mqtt_subscriber.py BROKER --tls --controls-only
```

Plain TCP defaults to port 1883 and TLS to 8883. Override with `--port`. Supply `--username` and set `SLOPEWATCH_MQTT_PASSWORD` for authenticated brokers.

The subscriber uses Paho and falls back to the copy bundled with the gateway. The gateway examples in `fixtures/mqtt` were generated with the existing Python serializers using representative test values. The iOS examples are serialization fixtures. The coordinates are illustrative.

The subscriber adds `observed_at` to each output line. This is the subscriber's UTC reception time and leaves the published payload intact.

| Field | Meaning |
|---|---|
| `schema_version`, `node_id` | Shared envelope version and node identity |
| `message_type`, `sequence`, `session_id`, `data` | Measurement identity and payload. Gateway periodic HEALTH uses its existing `reported_at`, `health`, and `statistics` fields. |
| `source` | Required publisher family on all JSON topics including Last Will, independent of capabilities and mode. See [publisher identity](mqtt-v1.md#publisher-identity). |
| `source_uptime_ms`, `measured_at` | Direct publisher boot-relative time and UTC measurement time. MOT uses the end of its window, ENV uses the observation time, and POS may observe a cached fix after acquisition. |
| `deployment_mode` | Direct publisher measurement context, either `stationary` or `portable`. |
| `mcu_uptime_ms`, `gateway_session_id`, `received_at` | Existing gateway fields with their original meanings. |

On the iPhone, sequence numbers advance when messages are created. QoS 1 retransmissions keep the same `node_id`, `session_id` and `sequence`. Queue expiry and drops can leave sequence gaps, and current health may arrive before older queued telemetry. Retained status and metadata sit outside the measurement sequence.

Retained metadata can include a `capabilities` object mapping measurement names to booleans. Shared names include `accelerometer`, `gyroscope`, `device_motion`, `pressure`, `location`, and `battery`. An absent key means the publisher did not advertise that capability. The gateway also reports its environmental capabilities from the optional `[capabilities]` table in `landslided/config.toml`. Omitted settings use the current STM32 pipeline defaults. Set a supported measurement to `false` if it is absent from the deployment. Enabling a measurement without a gateway telemetry path is a configuration error. Use diagnostics and individual measurement validity to determine current sensor health.

MOT shares `rms_g`, `peak_g`, `roll_deg`, `pitch_deg`, `valid`, `impact` and `vibration_active`. The iPhone adds `crest_factor`. Invalid windows carry null measurements and may retain the last known vibration state alongside `valid: false`. Direct ENV accepts any recognized subset, including iOS pressure alone. Omit unsupported channels and use explicit null for a failed reading. POS preserves original fix time, age at acceptance and optional quality fields. HDOP is dimensionless. Only horizontal accuracy is a radius in metres.
