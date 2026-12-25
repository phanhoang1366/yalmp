# Soil ADC conditioning and quality

The server keeps the original ENV observation, clock, uptime and identity in SQLite. It computes filtered values at read time. There is no new sensor field, database migration or service. This applies to every publisher supplying `soil_raw`. Rain continues to use its own plate classifier. Other channels bypass this filter.

## How a reading reaches the display

1. The raw reading is the original 12-bit count. Zero is a valid measurement. Omitting soil from an ENV packet leaves the channel alone. An explicit null is a failed acquisition. The MQTT decoder rejects malformed packets before storage, so those packets cannot report a per-channel failure. Silence eventually creates a gap.
2. The filtered reading is the median of the last five distinct valid soil observations, including the current one. Each node has its own window. Five samples tolerate two extreme values in either direction. At a five-second cadence the first result takes about 20 seconds from the first reading. A clean step reaches the median on its third observation, about 10 seconds after the first changed reading. There is no additional smoothing or adaptive baseline.
3. When a [soil profile](calibration.md) applies, its linear conversion and reference bounds use the filtered measurement. The percentage represents a relative instrument response. Repeated counts can be stable even with a biased or disconnected sensor. Establish accuracy and a soil-specific calibration in separate physical experiments.

The [synthetic regression sequence](testdata/soil.json) includes a 1976-count excursion near a baseline of 2455. At that timestamp the median is 2455 and raw minus filtered is −479 counts. A sustained change toward 2140 then persists through the median and its return is visible. These numbers are test inputs only.

## Chronology and eligibility

Set `SW_INTERVALS` per node to the actual ENV publication interval in seconds, for example `{"esp32-01":{"env_s":5},"duo-s-01":{"env_s":5}}` for two five-second streams. The default is five seconds. If soil is published much less often than other ENV channels, verify coverage before using it for assessment. MQTT v1 does not advertise individual channel schedules.

The server reads trusted, non-repeated ENV rows in observation order with extended uptime and row ID as tie breakers. Chart time and profile selection follow the original `measured_at` or gateway `received_at`. For a supplied `soil_raw_age_s` the filter subtracts the age when checking capture time, uptime and spacing. A cached sample with unchanged or backward acquisition time or tick cannot add evidence. Transport retries retain the existing identity checks. Explicit failure, changes of acquisition session, gateway session, deployment mode or soil profile, and gaps exceeding the smaller of three expected intervals and the ENV freshness limit restart the window. A field already older than this gap at observation also interrupts the sequence.

History includes late observations in their source order. Current readings and live features have additional guards.

- A valid measurement arriving more than one expected interval after capture cannot advance the live filter. A later soil capture already stored before the incoming row also identifies backfill. A durable record ID by itself is normal on first delivery. Neither stored clock nor arrival order can reliably identify a prompt in-order retry with a new identity. Untrustworthy publisher clocks and unknown serial buffering limit what the server can establish.
- A live window must have real receipt coverage. A rapid flush cannot establish a good signal simply by delivering five records. A freshly received old observation remains subject to all normal [freshness checks](timing.md).
- During [maintenance](maintenance.md), a node remains inspectable and contributes no site features. After maintenance or an installation change, live soil windows start at the new boundary. Older observations remain in historical charts. Availability, diagnostic reporting, last valid raw times and quality are separate. A disconnected node cannot contribute.
- Site assessment accepts only fresh, calibrated, good soil readings and keeps the existing coverage and profile checks for 10-minute, one-hour and six-hour changes. Insufficient, invalid, stale and noisy soil cannot supply a live percentage or count toward the valid coverage of a trend. Other available channels still contribute independently. Missing evidence gives degraded or unavailable results under the existing site rules. It establishes no safety conclusion.

## Provisional stability checks

The [implementation](soil.go) defines the window, swing threshold, count and cadence multipliers centrally. They are engineering starting points, without a physical accuracy or hazard interpretation.

| Signal quality | Interpretation |
|---|---|
| Good | Five eligible counts span two to six expected intervals. Live receipts span at least two intervals. There is no active noise condition. |
| Insufficient | The window is warming up, coverage is too sparse or too compressed, or the latest reading cannot establish live evidence. |
| Invalid | The publisher explicitly reported an acquisition failure. |
| Stale | The observation aged out, a field or diagnostic freshness flag applies, or the reported channel age exceeds the filter gap. |
| Noisy | Repeated sharp reversals occurred in an otherwise populated window. Filtered and calibrated values remain visible for inspection. |

A reversal is a local peak or trough where **both** adjacent changes are at least 80 ADC counts and opposite in sign. Count it when the third reading arrives. A single isolated excursion normally creates one reversal. A monotonic step, ramp or new stable level produces none. This metric compares adjacent observations on the same instrument. It can miss long flat disturbances and gradual drift, and true rapid oscillations can also trigger it.

Three reversals within the trailing longer of 60 seconds and eight expected intervals flag noise. After the count drops below three, hold the noisy state for the longer of 20 seconds and four expected intervals. A new qualifying cluster extends this hold. An interrupted stream must warm up again. Quality updates on observations and freshness continues aging between them. The diagnostics panel shows recent reversals, period, swing threshold and median window coverage.

## API, chart and historical reproducibility

- `GET /api/v1/nodes` keeps `latest.ENV.fields.soil_raw` and adds `latest.ENV.soil` with `filtered`, `quality`, `samples`, `required`, `span_ms`, `period_ms`, `disturbances` and `swing_counts`. A missing filtered value is null. The profile, provisional status, filtered percentage and reference warning remain under `latest.ENV.derived.soil_relative_percent` when calibrated.
- `GET /api/v1/sites` exposes the result in `assessments[ID].environment.soil.state`. Eligible soil retains `available` and `percent`. The new `insufficient` and `noisy` states explain exclusions alongside existing validity, maintenance and freshness states.
- `GET /api/v1/history` supports `soil_raw`, `soil_filtered` and `soil_relative_percent`. The original raw endpoint remains available. Add `pairs=1` to an ADC request for the comparison data. In one read snapshot each bucket retains the first and last observations and the timestamps of both signals' minima and maxima, with exact `at`, `raw`, `filtered` and optional `break`. The chart uses these points on one scale and compares values at the same timestamp. A bucket can retain at most six pairs per profile. A retained spike can represent only part of a complex waveform. Use CSV to inspect every observation.
- `GET /api/v1/export.csv` accepts all three field names. Existing raw columns and configured calibration columns remain in order. Soil exports append `soil_filtered` in counts and include the repeated flag even without a profile. Missing, suspect and repeated readings cannot create a filtered value. The raw observations and source clocks remain available.

The filter runs **before** aggregation. Prefix reads use the indexed node, kind and time range and cover the stability period, recovery time and five possible gaps. The live site cache reuses the existing day of ENV points and rebuilds on backfill. Restarting with the same retained data and settings recovers the window. Pruning can remove the necessary prefix. Older points near the retention boundary may then be insufficient.

Historical percentages are recomputed under the current algorithm and cadence, with each measurement's effective calibration revision. Appending a profile starts a fresh window at its effective time. Editing old profiles, changing the algorithm or cadence, or adding late data can change historical results. Archive the server revision, intervals, profiles and CSV with each experiment. No derived values are persisted. History includes maintenance and replay for analysis, so a reconstructed historical value alone cannot prove past live eligibility.

## Physical check for esp32-01 and duo-s-01

1. Confirm node IDs, acquisition intervals, sensor identity, wiring and any existing profiles. Record a maintenance interval for each bench test. Keep each node's own references. The example profile belongs to one installation.
2. In Node details choose **Soil ADC — raw + filtered**. Leave each probe in a fixed dry condition for several minutes. Export CSV and inspect several five-count medians and any isolated dips. Compare raw variation, reversal counts and recovery separately for each node.
3. Move each probe to the same repeatable prepared soil condition, hold it for several minutes and return to dry. Note the physical transition times and check that sustained changes appear after the expected median delay. Verify that changing chart ranges preserves the same filtered counts.
4. End maintenance and verify a fresh five-observation warm-up before live soil evidence returns. Check the configured profile version and provisional label. A node with no profile should show counts only. Save the observations and any anomalies for calibration review.

## Before C.3.2

Validate reversal amplitude, cadence and recovery against labeled dry, wetting, drying, electrical disturbance and outage trials per acquisition setup. Account for median latency and actual time coverage in any persistence rule. Require distinct eligible live captures, restart persistence across maintenance and gaps, and report unknown or degraded evidence explicitly. Keep measurement quality separate from hazard decisions.
