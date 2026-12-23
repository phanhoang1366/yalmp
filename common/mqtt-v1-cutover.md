# Mandatory source cutover for MQTT v1

Use this checklist for a pre-C.3.1.2 server with all publishers offline. Deploy directly to the [strict v1 revision](mqtt-v1.md#publisher-identity). Keep the broker configuration, ACLs, credentials, topic prefix, node IDs and client IDs unchanged.

## 1. Stage and back up

- [ ] Keep all four publishers stopped. Disable automatic restarts during the change. Stage the new gateway, iOS build and strict server. Confirm Android and ESP32 builds include `android` and `esp32` on every JSON topic, including the offline will. Hold back any publisher that fails this check.
- [ ] Record the current history range, node bindings, site roles and installation IDs, calibration revisions, maintenance intervals and active inclination references. Stop the old server. Save its executable, environment, calibration and site files and a consistent backup of the server SQLite state. Back up the gateway configuration, software and **separate** outbox. Use SQLite backup or copy the complete stopped database directories with any WAL files. Keep a pre-upgrade copy until replay has been reconciled.
- [ ] Leave existing paths, node assignments, site roles, installation IDs and calibration effective dates in place. Changing site membership or switching to portable mode can close a baseline independently of the upgrade.

## 2. Upgrade the stopped gateway's outbox

If storage has never been enabled and there is no database, skip this step. Otherwise verify the mounted volume and `storage.path` first. In the shipped setup this is `/var/lib/landslided/outbox.db`. Run from the updated gateway directory under the normal gateway account, with no other writer. Add the production `--config` argument if it differs from the launcher default. The empty pinmux setting skips hardware setup.

```sh
cd /opt/landslided
LANDSLIDED_PINMUX= sh run.sh --check-outbox
LANDSLIDED_PINMUX= sh run.sh --migrate-outbox
LANDSLIDED_PINMUX= sh run.sh --check-outbox
```

- [ ] Check the read-only row count, `needs_source`, projected `final_bytes` and `past_retention`. Allow headroom for SQLite journal growth and new arrivals. After migration expect the same count, `needs_source=0` and unchanged final size. Repeating migration should report `migrated=0`. The CLI never connects to MQTT, opens UART or creates a missing database.
- [ ] Resolve any reported error before starting. The [upgrader](../landslided/landslided/outbox_upgrade.py) validates all rows under one immediate transaction. It inserts only the top-level `"source":"gateway"` into legacy MOT/ENV objects, adjusts byte accounting and marks the outbox format as version 1. It preserves original JSON tokens, IDs, order, sessions, timestamps, ticks, sequences, priority, clock trust, topic and QoS. An invalid row, conflicting identity or write failure rolls back the batch. Inspect the reported row on a private copy, resolve the cause from trusted records or restore a good backup and rerun. Never drop a row to bypass an error.
- [ ] Review both retention policies **before** replay. Age expiry and capacity eviction resume with the gateway. If necessary, temporarily set `storage.max_age_days = 0`, allow sufficient `max_pending_mb` and free space, and choose `SW_DAYS` covering the backlog on the server. Confirm clock synchronization. Old observations outside server retention can be acknowledged and skipped. Keep the backup for reconciliation.

## 3. Audit retained controls and wills

From a trusted host with the repository and existing read access, use the appropriate broker options. The TLS example reads the password from `SLOPEWATCH_MQTT_PASSWORD` when using a username.

```sh
python -B common/mqtt_subscriber.py BROKER --tls --username READER --controls-only
```

- [ ] Compare the exact `meta` and `status` topics for each configured node with the [audit](publisher-audit.md). A fresh subscription reports retained deliveries and validation errors. Missing output alone cannot establish that a topic is empty. Verify subscription permissions. Legacy gateway controls and iOS statuses lack source. An old retained online flag can also be stale.
- [ ] Updated publishers replace their retained controls on reconnect. For a retired node, a wrong binding, or a stale control that must disappear before reconnect, clear **only that verified exact topic** while the server and publishers are stopped. Using the existing authenticated Mosquitto client profile, a zero-length retained publish has the form `mosquitto_pub -h BROKER -q 1 -r -n -t 'slopewatch/v1/nodes/NODE/status'`. Supply the site's existing port and TLS options. Substitute `meta` only for an affected metadata topic. Confirm removal with a fresh subscription. This is a broker operation outside the JSON contract. It leaves SQLite controls and history intact.
- [ ] A will is registered at CONNECT. Subscribing exposes only a will already delivered as status. Verify old client connections are gone, then reconnect each updated client to register its new retained will. Verify `online: false`, `reason: "connection_lost"` and the right source using a controlled disconnect in staging. Verify clean shutdown separately.

## 4. Start the server, then publishers

- [ ] Start one [updated server](../server/README.md) on the original database. It migrates SQLite through schema 4. Verify the historical records, calibration, site configuration, maintenance and baselines against step 1. Old unverified labels can appear as `legacy_source` until the first explicit binding arrives. Clearing a retained broker message does not clear the server's last observed status.
- [ ] Verify `mqtt: true` on `/api/v1/system` before starting the gateway. Record initial `missing_source`, `invalid_source`, `malformed`, `conflicts`, `expired`, `rejected` and `write_failures`. Old retained messages may account for initial errors. Resolve incorrect bindings before replay.
- [ ] Start updated publishers one at a time. Check fresh retained controls, diagnostics, actual capabilities and sample timestamps. Re-subscribe to confirm retained replacements. Verify that error counters stay flat. Monitor gateway pending, inflight, acknowledgements, expiry and eviction, and verify corresponding history rows and original times on the server. Duplicate counts can rise for records committed before the outage. PUBACK alone does not prove server storage.
- [ ] Restore temporary retention settings after reconciliation, taking account of which history would expire. Restore restart policies. Freeze this v1 revision once all four publishers pass these checks.

**Rollback.** Stop publishers before the server. Preserve both current databases for comparison. Restore matched software, configuration and pre-upgrade database backups together, and refresh retained controls and wills again. Reconcile anything accepted after backup. Never run an old gateway against the upgraded queue, as it could append source-less rows under the new format marker.
