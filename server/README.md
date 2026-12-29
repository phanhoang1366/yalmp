# SlopeWatch history

One Go service subscribes to [MQTT v1](../common/mqtt-v1.md), stores history in SQLite and serves an API that defaults to read-only. The dashboard build adds the web assets. Both builds embed the same migrations. Run **one** instance against a database and give it a unique MQTT client ID. The [protocol audit](../docs/protocol-audit.md) explains the publisher clocks and limits.

See [node maintenance](maintenance.md) for the local CLI, interval and assessment behavior, and optional authenticated dashboard writes. **Back up the database before upgrading to schema 8**, including before running CLI commands.

[Experimental Discord notifications](notifications.md) default to disabled. Migration 008 adds an empty delivery queue. Use local previews first. External delivery requires both an experimental warning profile and explicit notification settings.

Use [Experiments](experiments.md) to record physical actions, independent references and timed observations. Both builds include the API and [migration 007](migrations/007.sql). Recording uses the same administrator allowlist as maintenance.

Open a completed or aborted experiment to [analyze observations and download the results](analysis.md). Analysis 1.2 identifies interrupted observations, calibration limits, reference sources and inherited warnings. Administrators can append a dated clarification. These additions need no database migration or configuration change.

Open [Site assessment](warning-dashboard.md) for live decisions, evidence, eligible timers, recorded scores and transition explanations. Administrators can [reset an elevated warning](warning-dashboard.md#reset-a-warning-during-maintenance) only during full site maintenance. Both builds record compact live samples every five seconds. Migration 006 starts history at upgrade. Earlier transitions remain inspectable. The guide includes storage estimates and a controlled demonstration.

See [experimental site assessment](assessment.md) for optional site membership, installation references, feature definitions and the adjustable platform procedure.

The [experimental Slope Anomaly Index](sai.md) adds per-site scores, evidence weights, missing contributions and node diagnostics to the same snapshot. The built-in `laboratory-v1` profile is for controlled experiments only.

Both builds run [warning evaluation](warnings.md) for configured sites without browser requests. The default shadow policy pairs with `laboratory-v1` version 1. Set `SW_WARNING_PROFILE` to a matching JSON file when customizing the scoring profile identity.

## Build and verify

Use Go 1.25 or later. For the dashboard use Node 22.12+ and npm. Run these commands in `server/`.

```sh
go test ./...
go vet ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o slopewatch-collector .
npm ci --prefix web
npm run build --prefix web
go test -tags dashboard ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags dashboard -o slopewatch .
```

PowerShell equivalents for the embedded build follow. Build web assets first with the npm commands above. Use a fresh shell for host tests after cross-compiling.

```powershell
$env:CGO_ENABLED="0"
$env:GOOS="linux"
$env:GOARCH="arm64"
go build -tags dashboard -o slopewatch .
```

The collector build serves only `/api/v1/`. Install either binary as `/usr/local/bin/slopewatch`. Replace the collector with the embedded build to enable the dashboard without converting the database.

## Local development

Use a new synthetic database and an unreachable loopback broker for isolated UI testing. The generator runs only when explicitly enabled and refuses an existing path. These examples use a POSIX shell.

```sh
SW_DEMO=demo.db go test -count=1 -run '^TestGenerateDemo$' .
SW_DB=demo.db SW_BROKER=tcp://127.0.0.1:1 go run .
# In another shell
npm run dev --prefix web
```

Vite proxies API requests to 127.0.0.1:8080. To inspect the embedded build use `go run -tags dashboard .` with the same environment and `SW_LISTEN=127.0.0.1:18081`. Run `node web/check.mjs` with Chrome installed. It exercises loading, stale, disconnected, error and empty states at 1200 and 375 px and writes screenshots to the system temporary directory. Regenerate a fresh demo under a new name if the samples have aged beyond the initial chart range. Never point the browser test at real telemetry.

`SW_LOAD=1 go test -count=1 -run TestHistoryLoad -v .` creates one million 1 Hz synthetic motion rows in a temporary SQLite database, then queries 15 minutes and seven days during 10 Hz diagnostic writes. Allow at least 1 GiB of free scratch space. The seed uses direct SQL and omits identity records. Its size and speed cannot predict production storage or MQTT throughput. At 250,000 observations/day, 30 days means about 7.5 million readings plus indexes, identities, WAL and backups. Measure actual growth and free space on the target.

## Overview nodes

Overview groups the nodes returned by `/api/v1/nodes` using [configured site membership](assessment.md) from `/api/v1/sites`. Each node can belong to one site. The server rejects duplicate membership. A publisher's site label and coordinates do not assign membership. Groups sort by site name and ID, then rows by node ID. **Unassigned** appears last when needed. A missing site snapshot shows a notice and uses the last known membership if available.

Open a site name for its assessment or a node ID for full measurements. The arrow folds the group. Site totals count all configured members, even if a member hasn't reported or is filtered out. The reporting fraction uses the server's eligible count, which excludes maintenance and other ineligible nodes. When fewer members appear in the inventory, the header also gives the unfiltered listed count. **Unassigned** has no assessment and counts reporting nodes outside maintenance.

**Filter** searches node and site IDs and names as plain text. Matching ignores case and surrounding spaces. Choose any number of sites and statuses. A row must match the search and both selections. Clearing a whole category gives no results. Maintenance takes precedence for filtering, with expiry and connection state still shown in the row. Other rows use their displayed connection state, including Stale, Unverified and Unknown. The button counts restricted categories, including search.

Filtering temporarily opens matching groups. Fold them again while reviewing results. **Reset filters** restores the saved layout. The browser stores folds by site ID in local storage and filters in session storage for the tab. This keeps existing dashboard links unchanged. If storage is disabled, preferences last until reload. Selecting every site automatically includes future sites. Obsolete selections are discarded on refresh.

The map shows matching nodes with measured or configured positions. A folded group keeps its markers. **Fit nodes** recenters the map. Site conditions, warning evaluation, motion history, comparisons and recent events always use their own data. Measurement ages use the individual observation times when available. Tap an age to inspect its timestamp. Raw ADC counts appear when calibration is unavailable. Provisional profiles and reference range warnings appear inline.

### Verify the listing

After building the web assets, run `node web/check-inventory.mjs` with Chrome installed. It serves the embedded assets through Playwright and intercepts all requests using synthetic readings, site snapshots, warnings and tiles. No running server is required. It saves `sw-overview-*.png` in the system temporary directory at 1440×900, 1024×768, 768×1024, 390×844, 375×667 and 320×568 in both themes.

For a manual check on a test deployment, use the following steps.

1. Fold a site, reload, then search for one of its nodes. Verify the full site counts, change the status selection and leave the dialog open through a refresh. Check the caret and scroll position. Reset and verify the original fold.
2. Open Map, pan, filter down to a node without a position, then clear the filter. Check the center, zoom and markers. Confirm the same site warnings, history selection and events remain visible even when no rows match.
3. At desktop width, tab through the controls and press Escape to return to Filter. On a phone, open the sheet with the keyboard closed. Tap search, rotate the device and scroll through a long site list with the keyboard up. Verify that Reset and Done stay reachable and the page behind the sheet stays put. Check calibration and invalid readings in both themes.

## Environmental calibration

[Soil conditioning and measurement quality](soil.md) covers the five-observation median, current assessment eligibility, paired history, CSV, provisional noise thresholds and the physical check for esp32-01 and duo-s-01. Filtering runs with or without a calibration profile. Only an eligible filtered reading can contribute to a calibrated soil feature.

[Enable provisional soil and rain profiles](calibration.md) by setting SW_CALIBRATION to a JSON file on the server. Calibration is optional. Raw 12-bit ADC readings remain authoritative. The [example](deploy/calibration.example.json) applies only to duo-s-01 and includes all its retained history. Review hardware identity and start times before enabling it.

## Compare observations

Choose **Compare nodes** on Overview and select up to four motion-capable nodes. Choose peak, RMS, roll or pitch. Turn comparison off to return to one node with both acceleration series. The shared cursor shows the nearest retained observation per series, including its signed millisecond offset. An empty interval shows no reading. The gateway records serial receipt time. Direct publishers record sample or window time. Clock skew, transport and window boundaries can differ. Markers show observed counter changes per node. Two impacts at similar times may refer to one physical event. The service does no automatic alignment or incident grouping.

Charts use straight segments and stepped battery levels. Null or suspect buckets interrupt lines. Gap limits use the larger of 2.5 bucket widths and 2.5 seconds for motion or the channel freshness limit for slower sensors. Long ranges preserve extrema but can hide details within buckets. Zoom in with a shorter range or export full resolution for analysis. At most four history requests are active per comparison, with up to 501 buckets per trace. Unchanged series reuse cached results until the periodic reload.

## Location and tile privacy

The current v1 metadata has no installation coordinates. Set `SW_INSTALLATIONS='{"example-station":[0.001,0.002]}'` to supply latitude then longitude in decimal degrees for known fixed stations. These synthetic values illustrate the format. Store real locations only in the private environment file. Only discovered nodes appear. The nodes endpoint adds `installation` when configured. A measured POS takes precedence. Installation coordinates create no telemetry, timestamps or position history.

Leaflet loads from the embedded application when someone opens **Map** or **Show map**. The default tile URL is `https://tile.openstreetmap.org/{z}/{x}/{y}.png`. The provider sees the requested geographic area, client IP and referring origin. Use **SW_TILES=off** for sites where this disclosure is inappropriate. Numeric positions remain available to authenticated readers. A custom provider needs an HTTPS template with {z}, {x} and {y}, a plain-text SW_TILE_CREDIT and a matching img-src origin in [Nginx](deploy/nginx.conf). Use OSM-derived tiles with compatible attribution terms. The system endpoint exposes both settings to browsers. Keep secrets out of them.

When upgrading an existing proxy, update both the image policy and referrer policy. The example sends the origin on cross-site HTTPS requests. Keep visible attribution and normal browser caching, avoid prefetch and offline downloads, and review the [OpenStreetMap tile policy](https://operations.osmfoundation.org/policies/tiles/) before deployment. Public tiles are best effort. No external script, stylesheet or font is required.

Stationary fixes can drift. Only portable mode offers **Show path** and **Follow**, both off initially. The path uses the selected history range. Repeated timestamps and unchanged coordinates add no movement. Changes of session, stationary intervals, reported receiver or fix loss, rejected quality, large time gaps and longitude jumps across the date line break the displayed path. The gap threshold uses the POS freshness limit from [timing.md](timing.md). Set the actual periodic interval for infrequent fixes. The track endpoint scans the bounded time range and thins paired positions before returning them. The client requests recent changes and rebuilds the selected range every five minutes for delayed arrivals.

## Operate on Ubuntu ARM64

1. Configure a dedicated broker reader with subscribe access to the four [v1 filters](../common/mqtt-v1.md). Restrict publishers to their own node IDs. Use unique station IDs across sites. Enforce payload and connection limits at the broker. The application checks a 32 KiB payload limit after delivery to the client library.
2. Install the chosen binary with mode 0755. Copy [the environment template](deploy/slopewatch.env.example) to `/etc/slopewatch/slopewatch.env`, owned by root with mode 0600. Set the broker hostname, credentials and client ID there. Use the full topic prefix ending in `nodes` without a trailing slash. The default broker is `ssl://localhost:8883`. TLS verifies host and system roots, or a PEM bundle at SW_CA if set. Make the CA readable by the dynamic service user. Use `tcp://` only for isolated local tests. SW_DAYS accepts 1–3650 and defaults to 30. The default database outside systemd is `./slopewatch.db`.
3. Install [the unit](deploy/slopewatch.service) in `/etc/systemd/system/`. Run `sudo systemctl daemon-reload` and `sudo systemctl enable --now slopewatch`. The unit creates a private state directory. Check `journalctl -u slopewatch` and `curl -fsS http://127.0.0.1:8080/api/v1/system`. Verify MQTT is connected, stored increases and rejects, conflicts and write failures stay low.
4. Keep the listener on loopback. Nginx authenticates readers. The API, dashboard, CSV, database and backups may expose position history. Use a dedicated HTTPS virtual host with restricted access. Adapt [the Nginx example](deploy/nginx.conf) to existing certificates and an operator-managed password file readable by Nginx. Protect every path, including assets and API. Run `sudo nginx -t` before reloading. Verify anonymous requests receive 401 and authenticated requests succeed. Limit administrative access, proxy logs and backup retention. Revoking a phone's publication consent stops future publication only.
5. For upgrades, stop the service, save the old executable and a consistent backup of the state directory including any WAL files, then install the new binary. Run daemon-reload for unit changes, start and verify health, inventory and history. Startup migrates by SQLite user_version in a transaction and refuses a newer schema. To roll back across schema changes, stop and restore both binary and matching backup. Account for any observations received after the backup.

## Publisher identity and ENV

See the [shared contract](../common/mqtt-v1.md#publisher-identity) and [integration notes](../common/publisher-audit.md). A direct publisher can send just MOT, just ENV or neither. Use the actual deployment mode. The gateway session selects SSP timing, counter and snapshot rules. A source label by itself selects no measurement rules.

Upgrade directly from pre-C.3.1.2 using the [coordinated cutover](../common/mqtt-v1-cutover.md). Every incoming JSON packet must include a valid `source`. Only historical rows lacking reliable evidence can return an empty `source` through the nodes API. Unknown identifiers are preserved verbatim. Before schema 4 the server assigned iOS to all direct telemetry. Migration 004 preserves confirmed iOS metadata and recovers valid explicit sources from retained direct status for otherwise unbound nodes. It keeps uncorroborated labels in SQLite, marks them provisional and exposes them as `legacy_source` until the node supplies a reliable identity. It preserves historical readings and replay keys. Confirmed source conflicts are quarantined. The system API and dashboard count `missing_source` and `invalid_source` within `malformed`. The latter includes an explicit `gateway: "landslided"` with another family. A gateway session on its own imposes no family requirement. Conflicts with an already bound node count under `conflicts`.

`latest.ENV.data` retains the latest packet. `latest.ENV.fields` maps each channel to its own packet time `at`, nullable `value` and optional reported `age_ms`. Direct packets can omit channels. The server looks back within the freshness interval in the same session and mode for independently reported fields. Check `field_stale` per key, including any reported age. Missing older channels can still have a `last_valid` time. Raw history and CSV use the packet clock and include explicit nulls as gaps. They skip packets that omit the requested channel. The same presence rule applies to calibration and site windows.

## Position readings

Both direct and gateway envelopes follow the [MQTT GPS contract](../common/mqtt-v1.md#position-and-gps-time). In `latest.POS`, `at` is fix UTC in milliseconds. The original envelope UTC and field name are `stamp` and `basis` (`measured_at` or `received_at`). The collector's receipt is `seen`, and `tick` is source or MCU uptime. The original fix string, age, optional provenance and receiver quality are in `data`. The dashboard shows a marker without an accuracy circle if horizontal accuracy is unavailable. Only explicit portable mode enables paths.

History and last-valid times use usable fix timestamps. The raw position CSV appends `fix_at`, `fix_time_source`, `fix_age_s` and `repeated`. Its `source_utc` is the envelope stamp. For suspect rows the audit time can be the envelope or collector receipt. Suspect rows and repeated captures are excluded from position charts and current readings. This uses existing schema 4 JSON storage and requires no rewrite or outbox migration.

## Delivery, ordering and retention

* MQTT 3.1.1 uses a persistent session. Keep **SW_CLIENT_ID** stable across releases and run one subscriber with that ID. Reconnection uses 1–60 s backoff. Health requires QoS 1 grants on all four filters. Broker downtime leaves the HTTP service available. See [subscriber durability and Azure queue sizing](mqtt-durability.md) before the first upgrade.
* Valid QoS 1 deliveries receive PUBACK after SQLite commits, including deduplication and quarantine decisions. Permanent validation errors are counted and acknowledged in order. A 512-slot queue feeds one writer. It flushes every 250 ms, at 64 records, or when the queue drains with a configured stationary node's motion in the batch. Failed batches retry in place. Sustained overload causes reconnection for redelivery. Shutdown disconnects and attempts to drain accepted work. QoS 0 remains best effort.
* SQLite uses WAL with up to three query-only readers. The service limits concurrent HTTP requests to 12. Diagnostics count process-lifetime activity. Database bytes include the WAL.
* Durable identities use node and record ID. Other sequenced readings use node, session and decimal sequence, including the full direct UInt64 range. The gateway sequence can cross zero. Reuse within one retained session after a complete counter cycle is treated as a collision. Canonically sorted JSON digests ignore key order and whitespace but distinguish different numeric spellings. Legacy durable gateway MOT/ENV digests exclude `source: "gateway"` after validation, allowing an unchanged migrated record to match an earlier commit. Source or site changes on a known ID and identity mismatches are isolated as node, time and digest. Correct conflicting publisher assignments before reuse. Timer HEALTH has no sequence. Identical canonical snapshots including `reported_at` deduplicate. Controls replace independently on observation.
* Source milliseconds order history and current values. Gateway receipt approximates capture for non-position snapshots. POS follows the original fix clock even for delayed or cached observations. Dates before 2000 or over five seconds ahead, large direct publisher clock disagreements against same-kind uptime (30 seconds, excluding fixes), and backward ticks with later dates outside POS use labeled receipt fallback and cannot advance current data. Session changes have no globally reliable order under clock error. Freshness and node status are independent. See [timing and counter interpretation](timing.md) for limits, optional per-node SW_INTERVALS configuration and background monitoring.
* Valid motion snapshots sharing a session and extended tick contribute once. Uptime is extended by nearest signed modular difference, ambiguous for gaps beyond half a uint32 cycle. Invalid windows preserve quality. Counter deltas use valid capture order, establish a baseline each session, handle wrap and ignore backward half-range changes. Late inserts recompute the next valid delta. Without counters, impact flags and observed vibration starts are candidates. An event time indicates when a change was observed. A gap can hide actual onset and several counts. No incident grouping or alerts are inferred.
* Every ten seconds, cleanup removes up to 2,000 expired rows per history, identity and conflict table. History and last-valid times use SW_DAYS. Old arrivals outside retention are counted and skipped. Identity digests survive for SW_DAYS + 7 days from receipt. Conflicts expire after 7 days. Node inventory and most recently observed controls persist. Readings keep selected envelope fields and the measurement or diagnostic object with typed generated columns. No full telemetry envelope archive is kept. SQLite reuses freed pages. Monitor filesystem space separately.

## API v1 reads

GET requests use `/api/v1/`. Times are UTC Unix milliseconds unless named otherwise. Arrays can be empty. Error codes include 400 for invalid parameters, 413 for oversized exports and 503 for busy or unavailable reads. Database requests have a 20 s deadline. Reduce the range if downloads time out.

| Path | Result |
|---|---|
| `system` | Server time, uptime, MQTT subscription state, mean messages/s since launch, counters, queue, database bytes and [rolling MOT and ENV delivery timing](timing.md#telemetry-delivery) |
| `sites` | Site inventory, [per-member preflight checks](assessment.md#check-membership-before-monitoring), availability summaries, individual [assessment measurements](assessment.md) and [experimental scores](sai.md) |
| `warnings` | Last completed evaluation by site, support, evidence, candidate progress and [current recovery checks](warnings.md#current-recovery-checks) |
| `notifications` | Delivery diagnostics and 25 recent previews. See [administrative tests](notifications.md#delivery-and-inspection). |
| `experiments/templates`, `experiments`, `experiments/{id}` | Plans, paginated runs and recorded actions. See [recorder access and requests](experiments.md#api) for administrative writes. |
| `experiments/{id}/analysis` | [Results and export formats](analysis.md#downloads) for a finished run. |
| `warnings/history?site=ID` | Newest confirmed transitions with policy snapshots. Use `kind=all` for quality and configuration events, `limit=1..100` and `before=ID` to page |
| `warnings/timeline?site=ID&from=MS&to=MS` | Recorded assessment samples and confirmed state intervals, up to 24 hours. See the [tuple format and limits](warning-dashboard.md#api-and-resource-limits). |
| `nodes/{id}/maintenance` | Current interval or null. See [maintenance](maintenance.md) for optional authorized PUT and DELETE requests. |
| `nodes?after=ID` | Up to 100 nodes sorted by exact ID, exclusive cursor. Includes metadata and capabilities, status and observation times, last non-control receipt, diagnostic state, last_valid times and latest by kind with source stamp, basis, session, sequence, data and stale flag. Dashboard reads up to 1,000 nodes. |
| `track?node=ID&from=MS&to=MS` | Portable positions only, [from,to), at most seven days. Each point contains at, lat, lon, session and break. At most 1,001 paired fixes, retaining the last fix per epoch-aligned bucket. Optional width in ms must be at least ceil(span/1000) and at most seven days. A break starts a new segment. |
| `events` | Last 50 observed motion counter changes across nodes, newest first, with peak and counts |
| `history` and `export.csv` with `field=soil_filtered`, `field=soil_relative_percent` or `field=rain_state` | Filtered ADC counts require no profile. Percentages and plate states use the profile effective at observation time. Use `field=soil_raw&pairs=1` on history for the [paired chart](soil.md#api-chart-and-historical-reproducibility). See [calibrated fields, timeline and CSV columns](calibration.md#api-and-csv). |
| `history?node=ID&field=peak_g&from=MS&to=MS` | One channel over [from,to), at most seven days. Up to 501 nonempty epoch-aligned buckets. Optional width in ms must be at least ceil(span/500) and at most seven days. Each bucket has start at, last observation end, low/high, missing and suspect counts, impacts and vibrations. Null extrema mean no valid value. |
| `export.csv?node=ID&field=peak_g&from=MS&to=MS` | Same bounds, up to 650,000 unbucketed transmissions, including repeats. Empty cells preserve missing values. Treat identifiers and sequences as text when importing. |

Fields are `rms_g`, `peak_g`, `roll_deg`, `pitch_deg`, `temperature_c`, `humidity_percent`, `rain_raw`, `soil_raw`, `pressure_hpa`, `light_lux`, `latitude_deg`, `longitude_deg`, `altitude_m`, `horizontal_accuracy_m`, `hdop`, `satellites`, `fix_quality` and `battery_pct`. Raw fields are ADC counts. Add `times=1` to a history query for the first occurrence of each minimum and maximum (`low_at`, `high_at`) and first observed impact and vibration count changes per bucket (`impact_at`, `vibration_at`). Missing extrema and event times are omitted. Node readings include `ttl_ms` and ENV includes per-channel `field_stale` flags for the returned channels.

The dashboard uses the browser's local timezone throughout. Inspection shows milliseconds and a timezone label. Source strings in exports remain UTC, and Unix milliseconds are UTC-based. Tap an age to show the local timestamp. Inspect points by pointer, touch or left/right arrows. Peak and RMS use separate CSV downloads. Log scale applies log(1 + acceleration / 0.001 g) so zero stays visible. Each bucket shows its extrema, with no line across gaps. Markers show the first observed change per type within a bucket, and totals include all its changes. The dashboard polls every three seconds, backing off to 30 seconds while hidden. Charts refresh up to the last minute plus overlapping buckets on new receipts, and reload the selected range every five minutes to incorporate older replay.
