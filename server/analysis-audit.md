# Experiment results audit · C.3.2.3.1.1

## Why the droplet counts were blank

The old plate form allowed **Confirm action** with an empty count. The first four plan steps had suggested targets. The last two had descriptive labels only. A suggestion was never a recorded measurement.

| Stage | Finding |
|---|---|
| Template and form | The plan stored a label for all six conditions. An empty optional count was valid. The control gave little indication of what would be saved. |
| HTTP and SQLite | With the count blank the browser sent a confirmation without `value` or `unit`. The server saved the event, step and confirmation time. A submitted zero survived as a number. Both the step and the event use the existing JSON records. |
| Reconstruction | Analysis read the saved value. A confirmed timestamp with a missing value meant the operator marked the action. The record cannot establish a droplet count. |
| Presentation | The old Markdown table showed step numbers, formatted only numeric references and always included an angle column. Generic timeline entries lost the meaning of the frozen step labels. CSV step numbers also required a separate lookup. |

This path reproduces the reported blanks. No persistence failure was found in the tested paths. The original database and HTTP requests were unavailable, so the operator’s exact inputs remain unknown. In an exported JSON file, compare `experiment.plan.steps` with `experiment.steps` and the corresponding `confirm` events. Check for a missing value separately from `0`.

**Confirm action** with an empty count now reads **Action only**. Entering a quantity records that value. **Applied 1 drop** explicitly records the suggested amount and its origin. The server verifies it against the frozen plan. None of these controls infers an independent measurement from the target. Older runs keep their saved references, labels and intervals.

## Findings by template

The dashboard and Markdown use the same primary tables. The chart keeps its own measurement units, and marker inspection includes operator actions and observation boundaries. Detailed statistics, exclusions, delivery and recorded site decisions remain available separately.

| Template | Issue or limit | First results and chart |
|---|---|---|
| EXP-01 | A stationary hold has no independent angle reference. Missing data cannot establish zero events. | Per-node inclination, spread, range, coverage and motion activity. Inspect the inclination and RMS traces with disturbance markers and the observed warning count. |
| EXP-02 | The intended position can differ from a measured height or angle. A long hold can dominate pooled error. | Compare participants at each confirmed angle, then inspect error and both weightings. Height, pivot distance, settling and repeated positions stay identifiable. The chart shows confirmed levels and separate reference plots. |
| EXP-03 | Repeated actions share names. A detected impact and a site escalation answer separate questions. | Trial counts and individual numbered actions show impacts, vibration starts, peaks, inclination and escalations. Inspect peak and RMS traces. Missing or ambiguous timing stays unavailable. |
| EXP-04 | The experiment records discrete positions. Continuous rotation and exact trend settling cannot be reconstructed. | Compare confirmed and measured plateaus, peaks and rates from at least three matched positions. The inclination chart limits each reference line to its own position. Trend contributions come only from recorded decisions. |
| EXP-05A | Generic step numbers hid categorical conditions. First wet readings could continue a preceding state. | Six named conditions, ADC summaries and final state, followed by state history and observed changes. Inspect the raw ADC trace at the action or observation boundary. |
| EXP-05B | Wetting can continue during a hold. Early median windows can span an earlier condition. | Compare cumulative water, raw and filtered ADC, relative response and paired variation. Inspect both traces and the water comparison. Mass, depth and calibration come from the run. Added water alone cannot establish volumetric content. |
| EXP-06 | Partial evidence and complete SAI differ. A marker can follow the beginning of a response. | Chronological actions, separate score maxima, recorded states and changes. Compare the assessment chart with sensor observations, band returns and confirmed decisions. A carried wet state supplies no new detection time. |
| EXP-07 | Silence cannot locate the cause of a fault. A stale estimate and the first impaired assessment describe different clocks. | Fault and restore markers, per-stream availability, missing estimates, late receipts and warning states. The chart shades interruptions. An unpaired fault has no known restoration time. |
| CUSTOM | A free-form name and unit supply no general reference matching rule. | Named markers, entered values, units and participant statistics. Select available measurement traces. No automatic angle or error model is assumed. |

## Before and after

The excerpts use synthetic data. The [full plate report](testdata/synthetic-experiment/plate-report.md) models a 392.540 s run with 392 MOT and 79 ENV envelopes, six observation counts of 3, 12, 5, 10, 5 and 7, a changing one-drop response and a delayed dry classification. Raw ADC values and delivery times are invented. The [board report](testdata/synthetic-experiment/report.md) shows a different confirmed angle from the target, two participants and one-sample intervals.

### Earlier presentation, abbreviated

```markdown
2026-12-19 12:35:30.000 +00:00 · confirm

| Step | Status | Target | Confirmed | Angle |
|---|---|---|---|---|
| 2 | completed | 1 drops | | — |
| 5 | completed | | | — |

Last plate state · 1.000 wet = 1 · Wet
```

### Revised presentation, abbreviated

```markdown
| Local time | Action |
|---|---|
| 19:35:30.000 | Confirmed step · One droplet (action only) |
| 19:36:30.000 | Finished observation · One droplet |

| Step | Status | Suggested | Confirmed | Observation interval |
|---|---|---|---|---|
| One droplet | completed | 1 drop | Action only | 19:35:30.000 – 19:36:30.000 |
| Mostly wet plate | completed | — | Action only | 19:39:10.000 – 19:39:35.000 |

| Condition | Samples | Mean ADC | Median ADC | SD | Final state |
|---|---|---|---|---|---|
| One droplet | 12 | 3295.0 | 3080.0 | 391.9 | Dry |
| Mostly wet plate | 5 | 1938.4 | 1939.0 | 5.8 | Wet |
```

The drying step first shows wet at 1.528 s and dry at 26.527 s after confirmation. The 24.999 s spacing is between observations. The physical start of drying and exact threshold crossing are unknown. The previous wet classification continues into the step. Only the later wet-to-dry change is observed.

## Interpretation and reproducibility

- New environmental plans use configurable settling and observation timers. The initial 15 s and 60 s for the plate, and 60 s and 120 s for soil, are laboratory suggestions. The timer cannot verify stability. Historical open-ended holds retain their original windows. An early departure can leave zero eligible samples. One sample supports a mean and no sample SD.
- Stable statistics use the observation window. Charts and raw exports preserve adjustment and settling data. Response timing starts at the operator confirmation. Comparison of filtered and raw soil variation requires paired observations with the whole filter window inside the observation interval.
- Markdown names the presentation timezone and dates entries across midnight. Browser aliases such as `Asia/Saigon` may represent `Asia/Ho_Chi_Minh`. The saved site zone has priority. Machine timestamp fields keep UTC precision.
- Downloads use the displayed receipt cutoff and verify the selected data ID. The regression adds a late envelope, checks all four formats at 471 stored observations, then selects a later cutoff with 472. Removing a selected reading makes the old download fail with HTTP 409. Generation times can differ. A cutoff alone cannot recover expired history or old counter deltas.
- The [export guide](analysis.md) describes the API, headers, statistical definitions and retention constraints. See the [recorder guide](experiments.md) for the controls. The change introduces no database migration or new service. Tests use host fixtures and a local browser. No instrument, field deployment or stabilization interval was validated by these tests.
