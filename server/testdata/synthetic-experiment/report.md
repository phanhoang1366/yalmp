# Synthetic \| EXP-02

## Objective

EXP-02 · Static inclination (v1)

Use an independent reference. Finish each position before moving the board.

## Experimental configuration

Run 1 · lab-01 · completed · duo-s-01, iphone6s-01

2026-12-19 19:35:00.000 +07:00 to 2026-12-19 19:35:29.000 +07:00 (Asia/Ho_Chi_Minh) · 29.000 s

Scoring laboratory-v1 v1

- duo-s-01 · installation board-1 · baseline 2 · soil v1 · plate v1
- iphone6s-01 · installation board-1 · baseline 1

Pivot distance 300 mm

## Procedure

2 completed steps · 0 skipped steps

Synthetic test fixture only.

- 2026-12-19 19:35:00.000 +07:00 · start
- 2026-12-19 19:35:01.000 +07:00 · confirm   2 deg
- 2026-12-19 19:35:16.000 +07:00 · advance
- 2026-12-19 19:35:18.000 +07:00 · confirm   1 deg
- 2026-12-19 19:35:29.000 +07:00 · finish

## Reference measurements

|Step|Status|Target|Confirmed|Angle (°)|Observation (s)|
|---|---|---|---|---|---|
|1|completed|0 deg|2 deg|2.000|5.000|
|2|completed|1 deg|1 deg|1.000|1.000|
|3|Not started|2 deg| |—|—|
|4|Not started|3 deg| |—|—|
|5|Not started|5 deg| |—|—|
|6|Not started|2 deg| |—|—|
|7|Not started|0 deg| |—|—|

## Results

Partial measurements · 18 observations

|Node|Step|Measure|Unit|Basis|n|Mean|Median|SD|Bias|MAE|RMSE|Coverage (%)|
|---|---|---|---|---|---|---|---|---|---|---|---|---|
|duo-s-01|1|Inclination|deg|step|5|2.000|2.000|0.000|0.000|0.000|0.000|100.000|
|duo-s-01|2|Inclination|deg|step|1|2.000|2.000|—|1.000|1.000|1.000|100.000|
|duo-s-01||Inclination|deg|equal steps|2|—|—|—|0.500|0.500|0.707|—|
|duo-s-01||Inclination|deg|samples|6|—|—|—|0.167|0.167|0.408|—|
|iphone6s-01|1|Inclination|deg|step|5|2.000|2.000|0.071|0.000|0.040|0.063|100.000|
|iphone6s-01|2|Inclination|deg|step|1|2.000|2.000|—|1.000|1.000|1.000|100.000|
|iphone6s-01||Inclination|deg|equal steps|2|—|—|—|0.500|0.520|0.709|—|
|iphone6s-01||Inclination|deg|samples|6|—|—|—|0.167|0.200|0.412|—|

- duo-s-01  Valid motion · 100.000 % · Received windows
- duo-s-01  Impact count · 0.000 events · Stored counter deltas
- duo-s-01  Vibration starts · 0.000 events · Stored counter deltas
- duo-s-01  Vibration active · 0.000 s · Estimated using nominal periods
- iphone6s-01  Valid motion · 100.000 % · Received windows
- iphone6s-01  Impact count · 0.000 events · Stored counter deltas
- iphone6s-01  Vibration starts · 0.000 events · Stored counter deltas
- iphone6s-01  Vibration active · 0.000 s · Estimated using nominal periods

## Warning transitions

0 confirmed · highest recorded state Unknown


## Data quality and limitations

|Node|Stream|Received|Valid|Expected estimate|Coverage (%)|Median delay (ms)|P95 (ms)|
|---|---|---|---|---|---|---|---|
|duo-s-01|MOT|9|9|29|31.034|80.000|—|
|duo-s-01|ENV|0|0|6|—|—|—|
|iphone6s-01|MOT|9|9|29|31.034|80.000|—|
|iphone6s-01|ENV|0|0|6|—|—|—|

Not evaluated. The recorded template specifies no acceptance rule.

- Incomplete procedure. Only recorded intervals contribute.
- Relative inclination is unsigned. Compare only with an independent rise from horizontal.
- Reference uncertainty was not recorded.
- No assessment samples available. The transition log is retained separately.
- Live eligibility per reading, receipt-to-commit delay and uninterrupted candidate histories were not archived.

## Calculation methods

Version 1.0 · generated 2026-12-20 19:35:01.000 +07:00 · cutoff 2026-12-20 19:35:00.000 +07:00 · Asia/Ho_Chi_Minh

- Statistics use original eligible observations. Sample SD requires two values. Percentiles interpolate at (n − 1)p. MAD is the median absolute deviation from the median.
- Coverage is the union of nominal periods starting at valid samples, clipped to the interval. Counts and unsampled time cannot establish packet loss.
- Signed delay is server receipt minus envelope time. Delivery P95 uses nearest rank with at least 20 observations. Device clocks and manual timing add uncertainty.
- Recorded warnings retain their original policy. Assessment quality durations cover at most five seconds after each snapshot. Gaps remain unknown.
- Angle error is measured minus confirmed degrees. Equal-step RMSE uses the mean of plateau mean squares. Repeatability uses separate plateau means.
