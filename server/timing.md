# Interpreting freshness and phone diagnostics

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
