# Site assessment in the dashboard

The dashboard displays experimental decisions for controlled monitoring. Default **shadow** mode prevents external delivery. See [Notifications](notifications.md) for local previews, Discord delivery and receipt details in transition history. NORMAL describes a confirmed experimental state. It cannot establish slope safety.

## Upgrade and configuration

1. Stage the new binary. Stop the previous service and back up the state directory consistently, including any WAL files. Leave Mosquitto running and keep the [subscriber ID and queue settings](mqtt-durability.md).
2. Both builds apply pending migrations automatically on opening SQLite, including CLI use. [006](migrations/006.sql) adds live samples, [007](migrations/007.sql) adds the experiment recorder and [008](migrations/008.sql) adds notifications. Existing decisions and policies remain intact. Earlier builds refuse schema 8. Rolling back requires restoring the matching database backup and executable.
3. Keep the existing `SW_SITES`, references, calibration, scoring and warning configuration. Use the embedded dashboard build for the UI. Both builds record samples while the evaluator runs, with no browser connected. An empty inventory has no active evaluator.
4. Start the service. On **System**, check the MQTT subscription, evaluator cadence, last evaluation, last sample and history write failures. A new sample should normally appear within a five-second sampling period after startup. The last committed state or checkpoint can be older while the decision is stable. These diagnostic times and counters describe the current process.

The browser uses local time by default. Optionally add `"timezone": "Asia/Ho_Chi_Minh"` to a site object in the sites file. Use an IANA zone installed on the server. This changes the presentation of that site's assessment and transition times without changing its policy digest. The chart legend names the browser's resolved zone, which may use an equivalent alias. An unsupported browser zone falls back to local time. Node charts and the System page retain their original local clock.

**System check** is the server time of the system status poll, normally every three seconds. **Evaluated** is the scoring time for the warning snapshot, normally refreshed every second on the site page. Either can be newer. The displays include their time zones. Expand **Measurement details** for the exact scoring time.

## Verify delivery and recovery after upgrade

Use the existing service configuration. MQTT v1, warning thresholds and publisher settings stay unchanged. After startup confirm the subscription and fresh evaluation, then let the [delivery window](timing.md#telemetry-delivery) fill. Check the MOT and ENV limits on **System** and compare a stream with its expandable Node details summary. P95 needs 20 observations. A broker backlog can initially raise the late count.

For a retained warning compare the primary reason with **Assessment details**, then select the transition number under **Reason at entry**. That transition's measurements and thresholds belong to its recorded policy. The live [recovery checks](warnings.md#current-recovery-checks) describe the next step. A blocked recovery has no progress bar. A pending recovery shows eligible time and can still be interrupted.

```sh
curl -fsS http://127.0.0.1:8080/api/v1/warnings | jq -c '.error, (.sites[] | {site,at,state,supported,support_rule,last_rule,last_support_at,required_sources,selected:.assessment.features.T.node,score:.assessment.sai,recovery,last_interruption})'
```

## Check initialization after upgrade

Warning initialization continues to use the existing policy and baselines after the recorder migration.

1. On **System**, check the subscription and last successful evaluation. On **Overview**, open **Site conditions → View assessment**. Inspect **Assessment details** and the individual monitoring nodes. Look for the configured policy and the actual reason a site is awaiting assessment.
2. With the laboratory defaults, initial NORMAL needs 30 eligible seconds with the clearance score ceiling below 15, every monitored inclination below 0.5° and every signed trend below 0.15°/min. Maintenance and missing motion on any expected mount block clearance. A 0.60° reading can keep a site between NORMAL and the 1° inclination watch threshold indefinitely. A 4.6 score with every input present is compatible with this result. Provisional calibration alone does not block initialization.
3. For a quiet, fully installed test site, observe the eligible seconds and the recorded entry. If progress stalls, compare successive snapshots. Confirm the expected members, references and time windows before investigating delivery. Do not re-zero a displaced mount to clear the indicator.

Run this read-only check locally on the VM. Inspect several consecutive evaluations. The same snapshot includes both the selected score and the per-node failures.

```sh
curl -fsS http://127.0.0.1:8080/api/v1/warnings | jq '
  .error, (.sites[] | {site,at,state,quality,blocked,last_interruption,
    timers:[.candidates[]? | {rule,eligible_ms,required_ms}],
    motion:[.assessment.nodes[]? | {node,connectivity,
      tilt:(.features.T | {quality,samples,eligible_ms,coverage,short_receipt_span,at}),
      trend:.features.D.quality,vibration:.features.V.quality}]})'
```

### When one mount supplies no inclination

The server accepts an eligible zero-point pair. A stationary gateway can supply it alone. A comparison group only checks disagreement. A baseline belongs to the site, installation and node. A new acquisition session starts a new quiet window. Reporting describes diagnostics and an available reference describes calibration. Neither guarantees enough quiet observations.

An available inclination still counts while the trend warms up. Initial NORMAL needs both, plus vibration evidence from every expected motion node. If a phone disconnects, the Duo can take over scoring immediately while the phone's missing evidence still blocks NORMAL. Check **Assessment details** for the affected node and channel. Expand **Monitoring nodes** for sample counts, coverage and timing.

The [example site](deploy/sites.example.json) expects both devices. For a permanent gateway-only installation, list just the stationary gateway in that site's `nodes` in the file selected by `SW_SITES`. Preserve its site ID and installation ID for an unchanged mount. Removing a member closes that member's reference on restart. For a temporary outage, keep the membership and restore the phone's observations. Maintenance also blocks initial NORMAL.

For the default five-second inclination window, four seconds must be covered by eligible source observations. A second check requires at least three seconds between the first and last server receipts, plus one nominal second. For example, 3.533 seconds covered gives 70.66%. Even 90% capture coverage can fail if readings arrive in pairs. A missing inclination withholds its paired trend. Vibration uses its own 60-second window. The contribution table shows the individual reasons when nodes fail different checks.

The subscriber now flushes queued stationary motion once the current burst drains. This can increase SQLite commits at low traffic and removes up to one 250 ms batching interval. QoS 1 still waits for commit. A reading arriving after the evaluation cannot count for that tick. Compare `seen_ms - at_ms` in the motion CSV export and check clock alignment on both hosts. The gateway's source time is serial receipt time.

Alternating delays around one second and a few hundred milliseconds are consistent with the [gateway outbox](../landslided/landslided/delivery.py) collecting packets for the [example configuration's](../landslided/config.toml) one-second flush interval. Verify the deployed configuration. For a separate controlled gateway test, try `flush_interval_s = 0.1` under `[storage]` with the outbox enabled. Compare delivery delays, window failures and storage writes before and after. Shorter batching can increase writes. This server upgrade changes no publisher settings.

## Reading a decision

Follow **View assessment** on Overview, or open `/#site/lab-01` using a configured ID. The selector updates the URL. An unknown ID displays the first available site with a notice. The history range is saved locally.

* Read the state, evidence quality and time of the last eligible observation together. **Retained** means the current evidence does not support the displayed level, or the dashboard cannot verify current support. This can occur during recovery as well as telemetry loss. The last eligible observation may belong to just one channel. The entry time and rule refer to the last confirmed transition. Select its number to inspect the stored decision.
* The progress bar shows eligible seconds from paired observation and evaluation clocks. Holding a position for the displayed wall time cannot guarantee a transition. Motion and environmental observations advance independently. The highest active escalation appears first. Expand **Assessment details** for movement overrides, clearance requirements, the last interruption and diagnostic codes. A failed or overdue update hides progress and retains the last received warning. A retained state shows the [last supporting observation](warnings.md#initialization-diagnostics) when known.
* A complete SAI uses a 0–100 scale. A partial result shows observed points and available feature weight. Its range covers missing mathematical contributions for that selection only. It gives no confidence interval, probability or guarantee about future selections. Observation coverage in a measurement row describes its own window and can differ from the available weight.
* Point bars share a 100-point scale. Inclination and trend use the selected pair. Soil level and wetting trend use the same selected soil source. Older decisions with only a combined soil contribution retain that value. The display never redistributes missing points. Surface wetness measures time on a wet plate. Relative soil moisture depends on its calibration references.
* Open each monitoring node to see sensor support, feature quality, acquisition times, baseline and available calibration details. A reporting node need not win a feature. Disagreement appears only for comparisons recorded by the backend. Follow the node ID for its measurements, ADC comparison and maintenance controls.

## Reset a warning during maintenance

If **Recovery blocked** reports a changed baseline, first check whether the original reference was intentionally replaced. A near-zero angle relative to a new baseline says nothing about displacement from the old one. For a recovery test, preserve the original baseline.

1. Sign in as a [maintenance administrator](maintenance.md). In **Node details**, start maintenance for every configured member of the site, including offline and portable nodes. Finish any planned work on the mounts and baselines.
2. Open **Site assessment**, select the site and wait for **Monitoring is paused for maintenance**. For WATCH, WARNING or CRITICAL, expand **Reset warning assessment** below **Assessment details**.
3. Verify the site and level, enter the reason, tick the confirmation and choose **Confirm reset**. Check **Awaiting assessment** and the **Administrative reset** entry under **Warning transitions**. If the request was interrupted, check history before retrying.
4. End maintenance on each node when ready. Allow the observation windows to refill and the usual confirmation timers to run. With the laboratory defaults, NORMAL requires 30 eligible seconds after all clearance checks pass. Fresh evidence can also trigger another warning.

Reset is unavailable for stale evaluations, partial maintenance, NORMAL and UNASSESSED. Starting or ending maintenance alone keeps the previous warning. [Reset details and API](warnings.md#administrative-reset) cover the audit record and concurrency checks.

## Historical provenance

The solid trace shows complete SAI values recorded by the live evaluator. The dashed trace shows partial observed points. Gaps indicate missing samples or unavailable scores. The lines also break at policy changes. Use touch, hover or focus the plot and press arrow keys, Home or End to inspect samples and confirmed transitions.

The separate state strip follows recorded transitions, including the most recent transition before the visible range. The interval before any known entry is blank. A confirmed state may span downtime or an evidence gap. That continuity does not imply fresh support. The strip can predate schema 6 because transition records already existed. There is no retrospective reconstruction. MQTT backfill may fill node charts but cannot rewrite live samples or decision records.

Transition details use the original event, winning candidate, measurement clocks, assessment and saved policy. They survive sample expiry. The list loads 12 records at a time, newest first. Return to the latest page for new decisions. Do not reuse a site ID for unrelated installations.

## API and resource limits

* `GET /api/v1/warnings` returns the last published decision snapshot, its per-site name and summary, and process diagnostics. The site page polls roughly once per second, slowing in hidden tabs. `GET /api/v1/sites?cached=1` reuses a fresh evaluator report for node diagnostics and falls back to an immediate read when necessary.
* `GET /api/v1/warnings/timeline?site=ID&from=MS&to=MS` accepts inclusive UTC millisecond endpoints up to 24 hours apart. It returns at most 17,281 samples in timestamp order. Each tuple contains evaluation time, nullable SAI, observed points, available weight, evaluator quality, assessment quality and a zero-based index into the response's policy digest list. Zero weight means no score. The first of up to 2,048 transitions may precede the requested start. If `truncated` is true, choose a shorter range. The strip stops at the last returned transition.
* The browser refreshes the recent tail about every five seconds with a 15-second overlap for late writes. Changing range or site cancels the old request. The timeline uses the site and time indexes and never reads raw telemetry. `GET /api/v1/warnings/history?site=ID&before=ID&limit=12` supplies the expanded historical record and its policy. Omit `before` for the latest page. All these requests are read-only.
* A background writer accepts one pending batch of committed evaluator snapshots. It records the first selected evaluation in each UTC five-second bucket. A full channel, write timeout, process exit or outage can leave a gap. Sample failure is separate from decision persistence and cannot confirm a transition. Changes between samples may be absent from the curve. Transition evidence still commits independently in the warning transaction.
* Expect up to 17,280 samples per site per day. A host SQLite test of 518,400 synthetic rows for one site using a six-character ID and 64-character policy digest took about **81 MiB for 30 days** including the sample index. Budget separately for telemetry, retained transitions, indexes on events, WAL and backups. The service prunes samples with `SW_DAYS` in batches of up to 2,000. Measure disk usage and query latency on the VM.

## Controlled demonstration

1. Use an isolated test site and broker, a stationary mount on an adjustable platform, and the existing [baseline procedure](assessment.md). Record the profile versions and check the node's clock, cadence, baseline revision and reporting status. Allow the measurement windows to fill.
2. Open Site assessment on two devices. Confirm matching entry IDs, candidate evidence and site time. Select five minutes and watch the first live samples appear. Check that a missing channel shows partial points or unavailable evidence.
3. With the laboratory profile, move the platform to just above 3° and let vibration settle. Compare the inclination override with the selected score. Hold until the backend confirms the transition. Inspect the marker and expand the decision to compare the eligible duration, trigger, reference and source. Repeat with a shorter hold to observe interruption.
4. Interrupt the test node's telemetry. Confirm that loss of evidence cannot clear the warning. Resume at the displaced position and inspect the release blocks. Return to the reference orientation and observe the recovery candidate after the required windows refill. Confirm each step using the saved transition IDs.
5. Close the browser, allow several samples, then reopen the same site URL. During a separate test restart of the subscriber, keep the isolated broker running. Compare the gap in observed SAI with any backfilled node history. Check that the earlier decisions remain unchanged and pending time starts over.

For host verification, build the web assets, then run `node web/check-warnings.mjs` from `server/` with Chrome installed. It intercepts requests with synthetic responses. Run the [existing checks](README.md#local-development) for the embedded dashboard and the Go suite for migration, live sampling, replay exclusion and persistence. Browser emulation cannot verify physical motion, iOS Safari or VM performance.
