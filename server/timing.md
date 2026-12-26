# Interpreting freshness and phone diagnostics

## Telemetry delivery

Open **System → Telemetry delivery** for the rolling table or **Node details → Diagnostics → Telemetry delivery** for recent receipts. The same data appears in `GET /api/v1/system` under `delivery`. Times are UTC epoch milliseconds. Both builds collect it in memory without extra SQLite writes. No deployment, publisher or broker setting enables it separately.

**Apparent delivery delay** is the signed difference between the collector's MQTT callback time, captured before decoding and queueing, and the original publisher timestamp. For gateway envelopes this is `received_at` at the serial poll. For direct MOT and ENV this is `measured_at`. It includes clock differences, buffering, scheduling and transport. The paths start at different points in acquisition. These numbers alone cannot establish clock health, network latency, replay or delivery completeness.

* `from` through `at` covers the last five minutes of collector receipts or the shorter period since startup. The snapshot is shared for up to one second. Each node and stream has room for 512 events. The least recently seen stream is evicted above 128 streams. A stream's `truncated` flag identifies samples lost to its cap within the window. The report flag identifies stream eviction. Restart clears all timing statistics.
* `count` covers committed, distinct, timestamped observations, including old arrivals and sensor failures. The median averages the middle pair for even counts. P95 uses the nearest rank (round 0.95 × count up) and stays null below 20 observations. Empty statistics are null. `last_received_at`, `latest_ms` and `latest_receipt_to_commit_ms` describe the same counted observation. Receipt to commit includes decoding, queueing, batching, SQLite and retries. An outstanding batch only appears after success.
* Identity duplicates, repeated captures and invalid timestamps are separate counters outside that denominator. Invalid timestamps include missing or malformed stamps on identifiable envelopes reaching timestamp validation and pre-2000 dates. Other malformed, expired or conflicting packets remain in the existing collector counters. `out_of_order` counts older extended acquisition ticks within a session. `suspect_clock` counts other clock inconsistencies flagged by storage. These counts can overlap timing statistics. The evaluator also checks ordering by measurement time and insertion order.
* `late` means delay strictly above `limit_ms`. MOT uses the scoring profile's `max_motion_delay_ms` (default 2,000). ENV uses the node's configured interval (default 5,000). `future` means the source stamp is more than 5,000 ms ahead, even if storage used receipt time for display. `timing_eligible_pct` and `last_eligible_receipt_at` only apply these two bounds. A future observation inside tolerance still has to reach its source time. ENV channel ages can push individual captures over the delay limit.

### Diagnose an intermittently missing gateway

Compare these read-only responses while the problem is visible. They omit coordinates and payloads.

```sh
curl -fsS http://127.0.0.1:8080/api/v1/system | jq -c '{mqtt,queue,write_retrying,delivery:(.delivery | .streams |= map(select(.node=="duo-s-01")))}'
curl -fsS http://127.0.0.1:8080/api/v1/warnings | jq -c '.sites[] | {site,at,duo:[.assessment.nodes[]? | select(.node=="duo-s-01") | {connectivity,features:(.features | {T,D,V})}]}'
```

1. Check the interval, sample count, timing limits and signed range. High apparent delay with short receipt-to-commit times points to the path up to the callback. Check the clocks independently and compare gateway outbox age, pending records and flush cadence. A backlog can remain visible for the whole window after a restart.
2. Long receipt-to-commit times warrant checking collector queue depth, retries and database contention. A timely packet committed after an evaluation can still miss that evaluation.
3. Check the actual feature quality. A 79% inclination window fails the default 80% observation coverage requirement even with zero late packets. `short_receipt_span` means the arrivals were too tightly grouped. Baseline, stationarity, maintenance, sensor validity and observation age have their own checks. Changing the delivery limit cannot resolve these other failures.

## Why a healthy pressure stream could look stale

The [Core Motion handler](../iosnode/Sources/MotionSensors.swift) converts kPa to hPa, checks for a positive finite reading and timestamps the sample using sensor uptime. [MeasurementTime](../iosnode/Sources/Telemetry.swift) projects uptime onto UTC. The [publisher](../iosnode/Sources/MQTTPublisher.swift) checks roughly every 250 ms for a distinct pressure sample at most five seconds old. The default ENV interval is five seconds from the last enqueue. A delayed tick shifts the next deadline. ENV retains the sample's measured_at and source_uptime_ms through queueing and retry.

HEALTH independently reports whether the last valid **sensor sample** was over five seconds old. Its default transmission interval is ten seconds. A healthy sensor can supply multiple readings between ENV messages. A fresh HEALTH report cannot refresh a previously published ENV sample.

[Decoding](decode.go) and [storage](store.go) preserve source and receipt times separately. Previously the server applied the phone's five-second acquisition limit to the latest **published reading**. Any sample age at enqueue, tick jitter, transport delay or commit delay could leave the previous ENV over five seconds old before its successor was visible. An earlier HEALTH stale flag also continued to override a later ENV. The dashboard printed whole seconds and polled every three seconds. A displayed difference of five seconds can exceed 5,000 ms. These mechanisms reproduce the symptom without requiring sensor failure or background suspension. The snapshot alone cannot identify the exact millisecond age or flag in that observation.

## Server policy

[Freshness](freshness.go) uses observation time. A reading exactly on its limit is within age. Future readings are never current. Repeats and replay preserve the original time. Invalid fields remain null. The last valid time stays available separately. A newer diagnostic from another session makes the previous session stale. A same-session diagnostic at or after the observation can report serial loss, aggregate sensor staleness or individual channel faults. A new sample can supersede an older fault. Node state separately reflects offline status or recent diagnostics. Broker and HTTP outages have separate warnings.

| Reading | Default limit | With an operator-specified interval |
|---|---:|---|
| MOT | 5 s | Fixed |
| ENV | 15 s | Greater of 15 s and three publication intervals |
| HB | 15 s | Fixed |
| HEALTH | 20 s | Greater of 20 s and two publication intervals |
| POS, unknown mode | 30 s | Continuous 10 s, periodic twice the interval plus 30 s |

For [POS](../common/mqtt-v1.md#position-and-gps-time), use elapsed time since `fix_at` and the reported `fix_age_s` at acceptance as independent lower bounds on age. Both must be within the limit. A publisher can accept the same cached measurement at a later time. A new sequence, reboot, broker delivery or HEALTH cannot advance that fix. A same-session receiver disconnect, serial loss on a gateway or `fix_available: false` at or after capture marks the location stale until a later fix. Last known coordinates can remain visible as stale. Untimed or explicitly untrusted fixes never replace them.

MQTT v1 does not require publishers to advertise their schedule. Background permission, deployment mode and location capability cannot establish position cadence. Set SW_INTERVALS as JSON keyed by exact node ID, for example in the service environment file.

```sh
SW_INTERVALS='{"example-station":{"env_s":5,"health_s":10,"position_s":300},"example-mobile":{"position_s":0}}'
```

Values are seconds. Omit unknown settings. Explicit zero position interval means continuous. This changes the dashboard's expected publication age only. A periodic location marked current can still be minutes old. Check the displayed age before using coordinates.

## Why 1,126 seconds and 253 valid windows can coexist

| Statistic | Lifetime and measurement |
|---|---|
| Foreground absence | The publisher starts a monotonic timer on entering background and saves the duration on leaving. HEALTH repeats the last completed absence, even during a later background period or after acquisition restarts. It does not measure current acquisition time. |
| Valid and invalid windows | Publisher begin resets both counts and maximum gaps. Each completed motion callback increments one count before MQTT enqueue. A stopped or suspended interval may produce no window. Reconnecting alone preserves counts. |
| Effective rate and missed samples | StreamStatus estimates rate over recent sensor timestamp intervals of about one second. It estimates missing samples from positive gaps between observed timestamps and the requested rate. Zero missed samples cannot establish uninterrupted coverage outside the measured stream. |
| MQTT activity | The publisher instance counts serialized telemetry across kinds and acquisition sessions. Controls are excluded. QoS 1 acknowledgements and QoS 0 completions are separate. Pending is the current queue length. HEALTH constructs its snapshot before counting its own submission. |

[MonitorModel](../iosnode/Sources/MonitorModel.swift) stops acquisition on background entry when it cannot continue. An opted-in background session still depends on iOS scheduling and location conditions. Sensor snapshots update approximately once per second in background when running. Their cadence differs from HEALTH publication and the independent completed-window path.

The observed totals are consistent with different lifetimes. Dividing 253 by 1,126 does not measure coverage. No counter defect is established by that snapshot. For a physical check, record lock and unlock times, compare HEALTH snapshots within one session, check window deltas, sample and processing gaps, and inspect MOT source timestamps across the interval. Repeat with foreground-only and opted-in background operation. For pressure compare measured_at, server seen, HEALTH last_pressure_age_s and environment_stale through several publication cycles. Keep device logs and positions private.
