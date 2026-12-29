# Synthetic \| EXP-02

## Objective

Summarize relative inclination at each position and compare it with available references.

## Experimental setup

EXP-02 v1 · Run 1 · lab-01 · completed

2026-12-19 19:35:00.000 +07:00 to 19:35:29.000 · Asia/Ho_Chi_Minh · 29.000 s

- duo-s-01 · installation board-1 · baseline 2 · plate calibration v1 · soil calibration v1
- iphone6s-01 · installation board-1 · baseline 1
- Planned observation · 50 s after 10 s settling
- Pivot distance · 300 mm (suggested). Estimated and unspecified references give indicative deviations only.
- Adjustment and 10 s of planned settling are excluded.
- Operator notes · Synthetic test fixture only.

## Procedure

| Local time | Action |
|---|---|
| 19:35:00.000 | Experiment started |
| 19:35:01.000 | Confirmed step · Position 1 · entered 2° (source unspecified) |
| 19:35:16.000 | Finished observation · Position 1 · ended early |
| 19:35:18.000 | Confirmed step · Position 2 · entered 1° (source unspecified) |
| 19:35:29.000 | Experiment completed · Position 2 · ended early |

## Reference conditions

| Step | Status | Suggested | Confirmed | Observation interval |
|---|---|---|---|---|
| Position 1 | completed | 0° | 2° (source unspecified) | 19:35:11.000 – 19:35:16.000 |
| Position 2 | completed | 1° | 1° (source unspecified) | 19:35:28.000 – 19:35:29.000 |

## Measurement results

Partial results · 12 valid inclination readings · 2 of 7 steps observed · 18 stored records

### Inclination by position

| Step | Reference | Node | Samples | Mean ° | SD ° | Coverage % |
|---|---|---|---|---|---|---|
| 1 | 2° (source unspecified) | duo-s-01 | 5 | 2.000 | 0.000 | 100.0 |
| 1 | 2° (source unspecified) | iphone6s-01 | 5 | 2.000 | 0.071 | 100.0 |
| 2 | 1° (source unspecified) | duo-s-01 | 1 | 2.000 | — | 100.0 |
| 2 | 1° (source unspecified) | iphone6s-01 | 1 | 2.000 | — | 100.0 |

### Inclination error

| Step | Node | Bias ° | MAE ° | RMSE ° | Max absolute ° |
|---|---|---|---|---|---|
| 1 | duo-s-01 | 0.000 | 0.000 | 0.000 | 0.000 |
| 1 | iphone6s-01 | 0.000 | 0.040 | 0.063 | 0.100 |
| 2 | duo-s-01 | 1.000 | 1.000 | 1.000 | 1.000 |
| 2 | iphone6s-01 | 1.000 | 1.000 | 1.000 | 1.000 |

## Response and transition analysis

### Aggregate error

| Node | Weighting | Count | Bias ° | MAE ° | RMSE ° | Max absolute ° |
|---|---|---|---|---|---|---|
| duo-s-01 | equal steps · unspecified | 2 | 0.500 | 0.500 | 0.707 | 1.000 |
| duo-s-01 | samples · unspecified | 6 | 0.167 | 0.167 | 0.408 | 1.000 |
| iphone6s-01 | equal steps · unspecified | 2 | 0.500 | 0.520 | 0.709 | 1.000 |
| iphone6s-01 | samples · unspecified | 6 | 0.167 | 0.200 | 0.412 | 1.000 |

### Observation intervals

| Condition | Duration (s) | Included | Expected ≈ | Excluded | Coverage % | Availability |
|---|---|---|---|---|---|---|
| duo-s-01 · Position 1 | 5.000 | 5 | 5 | 2 | 100.0 | — |
| iphone6s-01 · Position 1 | 5.000 | 5 | 5 | 2 | 100.0 | — |
| duo-s-01 · Position 2 | 1.000 | 1 | 1 | 1 | 100.0 | One observation · SD unavailable |
| iphone6s-01 · Position 2 | 1.000 | 1 | 1 | 1 | 100.0 | One observation · SD unavailable |

### Additional measurements

| Source | Measure | Result | Context |
|---|---|---|---|
| duo-s-01 | Valid motion | 100.0 % | Received windows |
| duo-s-01 | Impact count | 0 events | Stored counter deltas |
| duo-s-01 | Vibration starts | 0 events | Stored counter deltas |
| duo-s-01 | Vibration active | 0.000 s | Estimated using nominal periods |
| iphone6s-01 | Valid motion | 100.0 % | Received windows |
| iphone6s-01 | Impact count | 0 events | Stored counter deltas |
| iphone6s-01 | Vibration starts | 0 events | Stored counter deltas |
| iphone6s-01 | Vibration active | 0.000 s | Estimated using nominal periods |

## Site assessment

Scoring laboratory-v1 v1

Initial state · Unknown. New transitions · 0. Highest recorded · Unknown. Highest newly entered · None. Final state · Unknown.

## Delivery and data completeness

| Stream | Stored | Distinct ≈ | Usable | Expected ≈ | Missing ≈ | Usable time % | Median delay (ms) |
|---|---|---|---|---|---|---|---|
| duo-s-01 · MOT | 9 | 9 | 9 | 29 | 20 | 31.034 | 80.0 |
| duo-s-01 · ENV · Configured environmental stream unavailable | 0 | 0 | 0 | 6 | — | — | — |
| iphone6s-01 · MOT | 9 | 9 | 9 | 29 | 20 | 31.034 | 80.0 |
| iphone6s-01 · ENV · Capability metadata unavailable at start | 0 | 0 | 0 | 6 | — | — | — |

## Limitations

- Incomplete procedure. Only recorded intervals contribute.
- Relative inclination is unsigned. Compare only with an independent rise from horizontal.
- Reference uncertainty was not recorded.
- No assessment samples available. The transition log is retained separately.
- Live eligibility per reading, receipt-to-commit delay and uninterrupted candidate histories were not archived.

## Calculation methods

- Statistics use original eligible observations. Sample SD requires two values. Percentiles interpolate at (n − 1)p. MAD is the median absolute deviation from the median.
- Coverage is the union of nominal periods starting at valid samples, clipped to the interval. Counts and unsampled time cannot establish packet loss.
- Expected ≈ duration rounded up to whole nominal periods. Distinct ≈ stored envelopes excluding repeated and suspect records. Missing ≈ expected minus distinct, floored at zero. Invalid attempts can be distinct. Usable requires valid motion or at least one fresh ENV field.
- Signed delay is server receipt minus envelope time. Delivery P95 uses nearest rank with at least 20 observations. Device clocks and manual timing add uncertainty.
- Recorded warnings retain their original policy. Assessment quality durations cover at most five seconds after each snapshot. Gaps remain unknown.
- Expected counts use the observation duration. Exclusions include adjustment, settling, readings after the deadline and invalid samples within the interval.
- Deviation is the observed angle minus the entered reference. Aggregate errors use separate groups by source. Estimated and unspecified references give indicative deviations only.

Analysis 1.3 · cutoff 2026-12-20 19:35:00.000 +07:00 · generated 2026-12-20 19:35:01.000 +07:00 · Asia/Ho_Chi_Minh

Data ID 4c397f8613b7275a7958eedc36f577ca0aed516e55b2c40da2b6c50c8b7bbf41
