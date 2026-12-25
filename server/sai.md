# Experimental Slope Anomaly Index

SAI summarizes instrument response on a controlled laboratory platform. The weights, breakpoints and tolerances are provisional. The index has no validated relationship to landslide probability or hazard. It does not provide public safety warnings or operate a warning state machine.

## Inspect a site

Configure [site membership and stationary references](assessment.md) and the applicable [calibrations](calibration.md). Both Go builds embed [laboratory-v1](deploy/sai.laboratory-v1.json). No database migration, background worker or extra service is required.

`GET /api/v1/sites` adds `sai_profile` and `sai` to the existing response. For example, on the server host with the default listener, this command prints the site result including every candidate.

```sh
curl -fsS http://127.0.0.1:8080/api/v1/sites | jq '.sai["lab-01"]'
```

* `at` is the evaluation time in UTC milliseconds. `profile` and `version` identify the scoring configuration. Archive the whole profile alongside the site configuration, calibration revisions, cadence, references and source history when comparing experiments.
* `status` describes mathematical completeness. Only a complete result has a numeric `sai`. Always read `observed_contribution` alongside `available_weight`. A known zero carries weight. Missing measurements and their normalized scores are null.
* `quality` repeats the site's independent assessment state. A result can be complete with degraded diagnostic reporting, or partial with all configured sensors reporting. Check `reasons`, `summaries[site]` and `assessments[node]` for missing channels, reporting, maintenance and reference state. A provisional calibration can contribute and remains flagged.
* `features` is keyed by T, D, S, R and V. Each entry reports measurement, unit, normalized score, availability, quality or failure code, configured and measured weight, and contribution. `node` and `selection` explain the winning evidence. `nodes[].features` includes all candidates and specific failures, even when the site reports `no_eligible_source`. A selected T can have a missing D from the same source.
* Temporal `coverage` is the fraction of a particular window with eligible observations. `samples`, `window_s`, `eligible_ms` and, where relevant, `active_ms` help explain it. It is independent of feature weight. `calibration` carries the actual profile used. `baseline_revision` identifies the stationary reference.

## Profile and normalization

To try another profile, copy the JSON file, change its ID or increment its version, edit the parameters and set `SW_SAI_PROFILE` to the file path. Restart the service to load it. The server rejects missing or unknown fields, nulls, non-finite or out-of-range values, invalid durations and weights outside [0,1] or differing in total from one by more than 1e-9. Zero weight disables a feature's contribution and completeness requirement. Windows and plate warm-up are 3 to 3600 seconds. The tilt window fits inside the rate window, with room for at least three rate buckets. Keep windows long enough for the actual sampling cadence.

Each curve contains ordered [input, score] pairs. Inputs increase strictly and scores increase or stay constant from [0,0] to a final score of 100. Between adjacent pairs (a,A) and (b,B) the score is `A + (x-a)/(b-a) × (B-A)`. Clamp at both ends. Preserve signed physical rates. Only presentation should round the results.

| Feature | Laboratory calculation | Weight |
| --- | --- | ---: |
| T | Normalize median angular deviation in degrees | 0.35 |
| D | Normalize signed growth of angular deviation in degrees/minute | 0.25 |
| S | 0.70 × normalized relative level + 0.30 × normalized wetting rate | 0.20 |
| R | 100 × confirmed wet time / eligible plate time | 0.10 |
| V | 100 × confirmed active time / eligible motion time | 0.10 |

The complete index is `0.35T + 0.25D + 0.20S + 0.10R + 0.10V`. The JSON file contains every breakpoint. The profile owns scoring parameters. Existing site limits, sensor freshness, C.3.1.3 noise qualification and calibration rules continue to govern the underlying measurements.

### Motion

Use the existing unit gravity vectors and the angle between the current vector and the fixed installation reference. T requires at least three reliable observations in the last five seconds. Apply one median and retain `latest_deviation_deg`. Invalid or missing angles, acquisition faults, impacts, active vibration and excursions beyond the reference peak or RMS limits interrupt the quiet sequence. Distance from the reference itself never disqualifies an observation. No reference is adjusted automatically.

D uses the uninterrupted quiet sequence since reference establishment. Group the last 60 seconds into five-second buckets anchored at evaluation time. Regress bucket medians against the median measurement time of each bucket using ordinary least squares, with at least three distinct buckets. Use unrounded deviations independently of T's median. D requires current T. A return towards the reference retains a negative measured rate and scores zero. A displaced platform at rest retains T. Motion around a cone of constant angular separation can leave both T and D unchanged.

V uses valid publisher vibration flags over 60 seconds and needs no inclination baseline. Impact counts, vibration starts and peak acceleration remain diagnostics. One isolated active observation supplies no confirmed active interval. Sustained activity can suppress T and D and keep the result partial while a new quiet sequence builds.

### Environmental measurements

**S** replays the existing five-observation soil median and stability checks, then applies the node's calibration to each good filtered observation. Its `value` is the current relative instrument response in percent. It has no interpretation as volumetric water content, saturation or pore-water pressure. A noisy median can still be inspected in the existing soil diagnostics. A noisy, invalid or insufficient measurement cannot provide a scored level and breaks the trend.

Regress the trailing five minutes of contiguous good filtered levels against actual measurement times, with at least three samples. No second ADC filter is applied. Drying scores zero on the trend component. `components.level` and `components.trend` retain the measurements, including signed percentage points per minute. A valid level with insufficient trend history contributes only `0.20 × 0.70 × level_score`, carrying 0.14 weight. S remains incomplete, its score stays null and up to six points remain unknown. A missing level excludes S.

**R** uses the existing plate classifier with its calibration-specific thresholds, hysteresis and consecutive confirmations. The default five-minute window has ten minutes of additional warm-up. A plate remaining in the neutral band throughout that bounded history can be unknown even when the longer chart has an older confirmation. Unknown or invalid samples never count as dry. The measurement is surface wetness persistence. It cannot quantify rainfall intensity or accumulation.

### Coverage and timing

* Windows end at evaluation time and exclude the left endpoint for sample counts. Default minimum coverage is 80%. Require receipt span plus one nominal interval to cover at least the same fraction. This prevents a burst of queued observations from filling a window. T, D and soil trend credit at most one nominal interval per distinct sample, capped by measured spacing and the window edge.
* R and V use pairs of known observations. Clip each interval at the window boundary and cap it at one nominal interval. Both endpoints must be wet or active for the numerator. A transition interval counts only in the denominator. Unknown endpoints and excessive gaps add no time. Never extrapolate beyond the last observation.
* MOT has a nominal one-second interval, a two-second maximum gap and a two-second maximum delivery delay. A longer acquisition gap starts a new motion sequence. ENV uses `SW_INTERVALS` or a five-second default. Account for per-field age. Admit delays up to one nominal interval. Soil trend breaks at gaps over 1.5 intervals. Plate time also respects the calibration's maximum confirmation gap. Long gaps can leave too little evidence even when the latest measurement is fresh.
* The site snapshot shares a read transaction with the existing assessments. It honors member role, capabilities, freshness, disconnection, maintenance and deployment cutoffs. Portable motion is excluded. Publisher, gateway, mode and calibration boundaries separate evidence. A replacement reference restarts T and D. A server restart rebuilds evidence from retained rows.
* Use accepted source times, receipt times and commit order. Exclude future captures and receipts, suspect rows, repeats, duplicate timestamps and observations inserted after a newer capture on that channel. Preserve the original rows and publisher counters. MQTT v1 provides no universal replay flag. A first delivery with plausible timing can be indistinguishable from live data, especially with a receipt-derived clock. The snapshot cannot reconstruct overwritten status, capability metadata, retired configuration or pruned rows. It is not a historical audit trail.

## Fusion and missing data

For each configured site, compute evidence independently per node. Choose the largest **observed combined T and D contribution** from one node, even if only its T is available. Choose the largest observed S, R and V contributions independently, keeping soil components together. Break ties by greater measured weight and then lexical node ID. Equivalent additional sensors cannot add another copy of a weight. A maximum preserves a local excursion but can favor a noisy high reading. T and D share one signal and jointly carry 60% of the index. They provide correlated evidence.

Set optional `"comparison_group": "same-board"` on members only when the mounting and instrumentation justify comparison. Within that site and group, report each fully available feature whose normalized score spread reaches the configured 25 points. The diagnostic identifies both endpoints. It does not alter weights or choose a source. Shared site membership and matching installation names alone do not enable this comparison.

Let P be the sum of observed contributions and W their measured weight. The interval is **[P, P + 100 × (1 − W)]**. No renormalization occurs. With W = 0 the interval is [0,100], the status is unavailable and the observed sum is empty. The bounds describe missing mathematical terms **for the selected sources**. Another node can win after new evidence arrives. The bounds say nothing about that change, calibration error, statistical confidence or hazard.

### Example response excerpts

These are site objects under `sai`, shortened to the fields used for score interpretation. The [synthetic scenarios](testdata/sai-scenarios.json) supply normalized feature inputs and expected contributions for replay tests.

For T = 75, D = 60, S = 70, R = 75 and V = 17.5, the individual contributions are 26.25, 15, 14, 7.5 and 1.75.

```json
{
  "at": 1797683700000, "site": "lab-01", "profile": "laboratory-v1", "version": 1,
  "status": "complete", "quality": "available", "sai": 64.5,
  "observed_contribution": 64.5, "available_weight": 1,
  "lower_bound": 64.5, "upper_bound": 64.5,
  "contributing_nodes": ["env-01", "motion-01"]
}
```

For T = 60, D = 40 and V = 20, a disconnected environmental node leaves up to 30 points unknown.

```json
{
  "at": 1797683700000, "site": "lab-01", "profile": "laboratory-v1", "version": 1,
  "status": "partial", "quality": "degraded", "sai": null,
  "observed_contribution": 33, "available_weight": 0.7,
  "lower_bound": 33, "upper_bound": 63, "contributing_nodes": ["motion-01"],
  "reasons": ["S:disconnected", "R:disconnected", "site:degraded",
              "site:missing_environment", "site:incomplete_reporting", "site:disconnected"]
}
```

When every member is in maintenance the assessment is paused.

```json
{
  "at": 1797683700000, "site": "lab-01", "profile": "laboratory-v1", "version": 1,
  "status": "unavailable", "quality": "paused", "sai": null,
  "observed_contribution": 0, "available_weight": 0,
  "lower_bound": 0, "upper_bound": 100, "contributing_nodes": []
}
```

## C.3.2.1 handoff

Use `siteSnapshot(ctx, evaluationTimeMS)` on a scheduler independent of HTTP clients. Feed `report.SAI[siteID]` and `report.Summaries[siteID]` to a separate policy function. Preserve the measurement time, profile version, selected nodes, baseline revisions, coverage and reasons. Treat paused, unavailable and partial evidence explicitly. Repeated evaluations of the same samples must not advance a persistence timer as fresh measurements. Test changes of source, quiet recovery after vibration, and the correlated T/D response on the mechanical platform before choosing transition thresholds.

The scoring path reuses motion rows and performs one additional indexed, bounded ENV scan per eligible environmental member. The existing day cache still supplies longer site measurements. Run `go test -run TestSAI .` for synthetic checks and `go test -run '^$' -bench AssessmentDay -benchmem .` for snapshot cost without HTTP or JSON serialization.
