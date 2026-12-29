# Synthetic plate response

## Objective

Evaluate the response and wetness classification of the rain plate under controlled surface wetting and drying conditions.

## Experimental setup

EXP-05A v1 · Run 1 · lab-01 · completed

2026-12-19 19:35:00.000 +07:00 to 19:41:32.540 · Asia/Ho_Chi_Minh · 392.540 s

- duo-s-01 · installation board-1 · plate calibration v1
- No settling interval was recorded. Variation can include ongoing physical changes.
- Step names describe the procedure. Action-only confirmations supply no droplet count.
- State times include settling. A first observation may continue an earlier state. The time between readings does not measure physical drying duration.
- Operator notes · Synthetic laboratory example. The counts were left blank.

## Procedure

| Local time | Action |
|---|---|
| 19:35:00.000 | Experiment started |
| 19:35:00.000 | Confirmed step · Dry plate (action only) |
| 19:35:15.000 | Finished observation · Dry plate |
| 19:35:30.000 | Confirmed step · One droplet (action only) |
| 19:36:30.000 | Finished observation · One droplet |
| 19:36:55.000 | Confirmed step · Three droplets (action only) |
| 19:37:20.000 | Finished observation · Three droplets |
| 19:37:50.000 | Confirmed step · Five droplets (action only) |
| 19:38:40.000 | Finished observation · Five droplets |
| 19:39:10.000 | Confirmed step · Mostly wet plate (action only) |
| 19:39:35.000 | Finished observation · Mostly wet plate |
| 19:40:55.000 | Confirmed step · Drying or reset (action only) |
| 19:41:30.000 | Finished observation · Drying or reset |
| 19:41:32.540 | Experiment completed |

## Reference conditions

| Step | Status | Suggested | Confirmed | Observation interval |
|---|---|---|---|---|
| Dry plate | completed | 0 drops | Action only | 19:35:00.000 – 19:35:15.000 |
| One droplet | completed | 1 drop | Action only | 19:35:30.000 – 19:36:30.000 |
| Three droplets | completed | 3 drops | Action only | 19:36:55.000 – 19:37:20.000 |
| Five droplets | completed | 5 drops | Action only | 19:37:50.000 – 19:38:40.000 |
| Mostly wet plate | completed | — | Action only | 19:39:10.000 – 19:39:35.000 |
| Drying or reset | completed | — | Action only | 19:40:55.000 – 19:41:30.000 |

## Measurement results

Results available · 42 valid rain plate readings · 471 stored records

### Rain plate response

| Condition | Samples | Mean ADC | Median ADC | SD | Final state |
|---|---|---|---|---|---|
| Dry plate | 3 | 4010.0 | 4050.0 | 87.2 | Dry |
| One droplet | 12 | 3295.0 | 3080.0 | 391.9 | Dry |
| Three droplets | 5 | 2630.0 | 2630.0 | 15.8 | Wet |
| Five droplets | 10 | 2502.5 | 2502.5 | 9.8 | Wet |
| Mostly wet plate | 5 | 1938.4 | 1939.0 | 5.8 | Wet |
| Drying or reset | 7 | 4061.4 | 4061.0 | 1.3 | Dry |

## Response and transition analysis

### Plate classifications

| Condition | Before action | First reading | At interval end |
|---|---|---|---|
| Dry plate | Already dry | Dry | Dry |
| One droplet | Already dry | Dry | Dry |
| Three droplets | Already dry | Dry | Wet |
| Five droplets | Already wet | Wet | Wet |
| Mostly wet plate | Already wet | Wet | Wet |
| Drying or reset | Already wet | Wet | Dry |

### First observations after confirmation

| Condition | Wet (s) | Dry (s) | Wet to dry spacing (s) |
|---|---|---|---|
| Dry plate | — | 1.528 | — |
| One droplet | — | 1.528 | — |
| Three droplets | 6.528 | 1.528 | — |
| Five droplets | 1.528 | — | — |
| Mostly wet plate | 1.528 | — | — |
| Drying or reset | 1.528 | 26.527 | 24.999 |

### Observed classification changes

| Condition | Change | Since action (s) |
|---|---|---|
| Three droplets | Dry → Wet | 6.528 |
| Drying or reset | Wet → Dry | 26.527 |

### Observation intervals

| Condition | Duration (s) | Included | Expected ≈ | Excluded | Coverage % |
|---|---|---|---|---|---|
| Dry plate | 15.000 | 3 | 3 | 0 | 89.8 |
| One droplet | 60.000 | 12 | 12 | 3 | 97.5 |
| Three droplets | 25.000 | 5 | 5 | 5 | 93.9 |
| Five droplets | 50.000 | 10 | 10 | 6 | 96.9 |
| Mostly wet plate | 25.000 | 5 | 5 | 6 | 93.9 |
| Drying or reset | 35.000 | 7 | 7 | 16 | 95.6 |

## Site assessment

Scoring laboratory-v1 v1

Initial state · NORMAL (start snapshot). New transitions · 0. Highest recorded · NORMAL. Highest newly entered · None. Final state · NORMAL.

## Delivery and data completeness

| Stream | Stored | Distinct ≈ | Usable | Expected ≈ | Missing ≈ | Usable time % | Median delay (ms) | P95 (ms) |
|---|---|---|---|---|---|---|---|---|
| duo-s-01 · MOT | 392 | 392 | 392 | 393 | 1 | 99.862 | 143.0 | 143.0 |
| duo-s-01 · ENV | 79 | 79 | 79 | 79 | 0 | 99.610 | 256.0 | 256.0 |

## Limitations

- No assessment samples available. The transition log is retained separately.
- Plate state uses at most ten minutes of pre-run history. Counts do not measure rainfall. Compare ADC only within a node.
- Live eligibility per reading, receipt-to-commit delay and uninterrupted candidate histories were not archived.

## Calculation methods

- Statistics use original eligible observations. Sample SD requires two values. Percentiles interpolate at (n − 1)p. MAD is the median absolute deviation from the median.
- Coverage is the union of nominal periods starting at valid samples, clipped to the interval. Counts and unsampled time cannot establish packet loss.
- Expected ≈ duration rounded up to whole nominal periods. Distinct ≈ stored envelopes excluding repeated and suspect records. Missing ≈ expected minus distinct, floored at zero. Invalid attempts can be distinct. Usable requires valid motion or at least one fresh ENV field.
- Signed delay is server receipt minus envelope time. Delivery P95 uses nearest rank with at least 20 observations. Device clocks and manual timing add uncertainty.
- Recorded warnings retain their original policy. Assessment quality durations cover at most five seconds after each snapshot. Gaps remain unknown.
- Expected counts use the observation duration. Exclusions include adjustment, settling, readings after the deadline and invalid samples within the interval.

Analysis 1.3 · cutoff 2026-12-20 19:35:00.000 +07:00 · generated 2026-12-20 19:35:01.000 +07:00 · Asia/Ho_Chi_Minh

Data ID a144a026628fea6718e088e6e4c2e10c3ed03fdd83c51e893dfc334efaaf1aa7
