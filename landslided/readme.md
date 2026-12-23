# SlopeWatch Phase A gateway

## Run on the Duo S

Copy this folder to `/opt/landslided`, including the `landslided` Python package and the `vendor` directory. Use the vendored pyserial and Paho packages or install the pinned versions in `requirements.txt` into `vendor` on the target. Set the node ID, MQTT broker, and any credentials in `config.toml`. `password_env` names an environment variable to supply when starting the gateway.

```sh
cd /opt/landslided
sh run.sh
```

The launcher clears `LD_LIBRARY_PATH`, applies `A18/UART1_RX` through `duo-pinmux`, and opens `/dev/ttyS1` at 115200 baud, 8N1. Set `LANDSLIDED_PINMUX` to an empty string to skip pinmux when using an already configured port or a desktop test setup. The launcher accepts `--config /path/to/config.toml` for a local override.

Subscribe to `slopewatch/v1/nodes/duo-s-01/#` with an MQTT client, adjusting the node ID to match your config. The gateway reports its MQTT presence on `status` and reports serial health and measurement freshness on `diagnostics`. Invalid measurements are JSON `null`, while raw validity flags and event counters remain available. `session_id` identifies the current MCU session as tracked by this gateway, and `gateway_session_id` identifies the current daemon run.

## Required MQTT v1 source

All telemetry, diagnostics, retained controls and Last Will messages include `source: "gateway"`. Before starting this release against an existing outbox, follow the [offline upgrade and coordinated rollout](../common/mqtt-v1-cutover.md). The launcher supports `LANDSLIDED_PINMUX= sh run.sh --check-outbox` and `LANDSLIDED_PINMUX= sh run.sh --migrate-outbox` with acquisition stopped. These commands use the configured database without opening UART or connecting to MQTT. A nonempty pre-revision database prevents startup until upgraded.

## Phase B storage and delivery

The example enables the SQLite outbox. Verify that `storage.path` is on persistent, writable storage on the Duo S. Run one gateway per database and leave writes and checkpoints to the gateway's single SQLite connection. The startup log reports the SQLite library version and effective WAL and `synchronous=FULL` settings. Older configs without `[storage]` retain Phase A live publication. `storage.enabled = false` also selects live publication explicitly.

`MOT` and `ENV` become durable at SQLite commit. The outbox stores the final JSON and exact topic with a `record_id`, QoS, insertion ID, reception clock trust, byte count, and retention priority. Both `received_at` and `mcu_uptime_ms` survive replay unchanged. Committed records are submitted in insertion order at the configured rate using QoS 1. Paho owns retransmissions for its outstanding publications. A matching PUBACK allows deletion. A crash before that deletion commits can produce duplicate deliveries with the same `record_id`. `HB`, health, status, and metadata publish live.

The bounded RAM queue and flush interval define a pre-commit window. Abrupt termination can lose records in that window. Diagnostics distinguish queue overflow, write rejection, capacity rejection, eviction, expiry, and records left uncommitted after a bounded shutdown. They also report PUBACKs and committed deletions separately. Counters are process-scoped. The `replayed` counter counts backlog rows submitted by the gateway after a connection is established. Retransmission within Paho uses the original receipt and does not increment that counter.

`max_pending_mb` counts the UTF-8 bytes of pending topics and JSON payloads in MiB. `min_free_mb` is a separate free-space admission threshold. SQLite database and WAL sizes are reported separately, and deleting rows lets SQLite reuse pages. At capacity, ordinary frames replace the oldest eligible ordinary frames. Impact or vibration-active motion may also replace the oldest eligible protected frames after ordinary candidates are exhausted. Outstanding publications are excluded from eviction and expiry. When room cannot be made, the incoming record is rejected. Seven days is the default maximum age for eligible records.

### Clock trust

Arrange for your target's time-sync service or deployment script to create or refresh `storage.clock_sync_file` **after it confirms synchronization**. Use a boot-local path and ensure the marker starts absent after reboot. By default the daemon expects `/run/landslided-clock-synced`. It also requires a wall clock at or after 2025-01-01 UTC. A detected step larger than five seconds relative to monotonic time disables trust until the marker is refreshed. The trust decision is stored per record at reception. Records captured with unknown clock trust keep their original timestamps and are exempt from age expiry. Capacity rules still apply and unknown oldest-record age is reported as `null`.

### Manual Duo S acceptance test

1. Check that the database directory is writable by the gateway account and stays on the same persistent filesystem across reboot. Confirm Python can import `sqlite3` from the cleaned launcher environment.
2. Start the gateway while the broker is offline and feed SSP telemetry for five minutes. Stop the gateway and inspect the outbox. Around 360 durable rows should remain at the usual frame rate.
3. Save the committed `record_id` values, restart the gateway while still offline, and confirm that its diagnostics or logs show the pending data after restart. Inspect rows with the gateway stopped if using the SQLite CLI.
4. Subscribe with QoS 1 before restoring gateway connectivity. Restore access to the broker, feed live frames, and compare unique received IDs and original timestamps with the committed dataset. Confirm the outbox drains back to steady state.
5. Repeat with a process kill during replay. Duplicate IDs are allowed. Separately verify physical power-loss behavior on the actual storage medium before relying on it in the field.

## Check locally

Run from this directory with Python 3.12 or later. The commands below assume the two dependencies are installed in `vendor`.

```sh
PYTHONPATH=.:vendor python3 -m landslided --config config.toml --check-config
PYTHONPATH=.:vendor python3 -m unittest discover -s tests -v
```

On Windows PowerShell, set `$env:PYTHONPATH = '.;vendor'` and run the corresponding commands with `python`.

## Phase A specification

Implement Phase A (live gateway) of the SlopeWatch project, a Python-based gateway daemon named `landslided` running on the Milk-V Duo S.

### Current state

- STM32 firmware and SSP v1 are already implemented.
- MOT, ENV and HB messages have been successfully received and decoded on the Duo S, with no CRC or framing errors during initial testing.
- UART: `/dev/ttyS1`, 115200 baud, 8N1, receive-only.
- Pinmux: `duo-pinmux -w A18/UART1_RX`.
- Runtime: Python 3.12.9 on Buildroot (RISC-V, musl).
- pyserial 3.5 and Paho MQTT 2.1.0 are installed in `/opt/landslided/vendor`.
- SQLite 3.48.0 is available, but requires clearing `LD_LIBRARY_PATH` due to a conflicting vendor library.

### Requirements

1. **Protocol and data models**
   - Reuse the existing SSP v1 implementation and specification.
   - Implement typed Python dataclasses for MOT, ENV and HB messages.
   - Validate framing, CRC, field counts and numeric ranges.
   - Convert scaled integers into appropriate physical units.
   - Preserve sequence numbers, MCU uptime, validity flags and cumulative event counters.

2. **Serial receiver**
   - Use pyserial with a persistent, bounded streaming parser.
   - Handle fragmented frames, multiple frames per read, malformed messages and automatic resynchronization.
   - Track CRC errors, framing errors, sequence gaps and suspected MCU restarts.
   - Support serial reconnection and graceful shutdown.

3. **MQTT publication**
   - Use Paho MQTT 2.x with its background network loop.
   - Publish decoded measurements as JSON.
   - Use the following topic structure:
     - `slopewatch/v1/nodes/{node_id}/telemetry/motion`
     - `slopewatch/v1/nodes/{node_id}/telemetry/environment`
     - `slopewatch/v1/nodes/{node_id}/diagnostics`
     - `slopewatch/v1/nodes/{node_id}/status`
     - `slopewatch/v1/nodes/{node_id}/meta`
   - Include schema version, node ID, sequence number, MCU uptime, gateway reception timestamp and session identity in telemetry envelopes.
   - Implement automatic MQTT reconnection, retained node metadata, online status and Last Will.
   - Use configurable QoS, defaulting to 1. Bound pending messages during disconnections; persistent delivery will be implemented in Phase B.

4. **Health monitoring**
   - Track the last received time of each message type using a monotonic clock.
   - Detect stale measurements, missing heartbeats and serial/MQTT disconnections.
   - Expose communication statistics and STM32 heartbeat information.
   - Use Python's standard logging module.

5. **Configuration and deployment**
   - Use TOML configuration via `tomllib`.
   - Make node identity, serial settings, MQTT connection settings, credentials, health timeouts and logging level configurable.
   - Provide a startup script that clears `LD_LIBRARY_PATH`, configures pinmux and sets `PYTHONPATH` appropriately.
   - Avoid hardcoded credentials and hardware-specific assumptions outside configuration and deployment scripts.

### Architecture

Keep the implementation simple and modular. Prefer ordinary threads and bounded queues over asyncio or additional frameworks.

Suggested structure:

```text
landslided/
├── run.sh
├── config.toml
├── requirements.txt
├── landslided/
│   ├── __init__.py
│   ├── __main__.py
│   ├── config.py
│   ├── models.py
│   ├── protocol.py
│   ├── serial_rx.py
│   ├── mqtt_client.py
│   ├── outbox_upgrade.py
│   └── health.py
├── tests/
└── tools/
```

Adapt this structure to the existing repository where appropriate. Keep hardware-specific acquisition separate from MQTT serialization so future ESP32 or Linux-based nodes can use the same cloud-side data schema.

### Scope and deliverables

- Implement a working gateway from UART reception through MQTT publication.
- Include unit tests for protocol decoding, malformed frames, fragmented input, sequence wraparound and message serialization.
- Provide an example configuration and concise deployment/testing instructions.
- Preserve the existing STM32 firmware and SSP v1 compatibility.
- Do not implement SQLite offline buffering, advanced sensor fusion, risk prediction, cloud ingestion or the dashboard yet.
- Avoid unnecessary dependencies and premature abstractions.

Inspect the existing code before implementation. Run available tests and report any assumptions, unresolved issues or changes to existing interfaces.
