# Warning evaluation

Both server builds evaluate configured sites even when no dashboard is connected. This is a controlled laboratory experiment. The levels and timers have no validated public safety interpretation. The default **shadow** mode prevents all external notification delivery. **Experimental** mode permits [explicitly enabled Discord notifications](notifications.md) with the same decision rules. The service records decisions in SQLite and has no emergency action or actuator interface.

## Setup

1. Back up the database consistently, including outstanding WAL changes, before running the new executable. Pending migrations through [008](migrations/008.sql) run on database open, including CLI commands. Older executables refuse schema 8. Rollback requires the matching backup and binary.
2. Configure [site membership and baselines](assessment.md), [calibrations](calibration.md) and [cadences](timing.md). The evaluator consumes [SAI](sai.md) without changing its weights or normalization. It needs no new MQTT fields.
3. The built-in [laboratory-warning-v1](deploy/warning.laboratory-v1.json) version 1 pairs with [laboratory-v1](deploy/sai.laboratory-v1.json) version 1. To change the policy, copy the warning JSON, increment its version, set `SW_WARNING_PROFILE` to its path and restart. A different scoring identity needs matching `scoring_profile` and `scoring_version`. The parser checks these identities, mode, ordered thresholds, positive durations, release hysteresis, temporal limits and valid finite parameters.
4. Check `GET /api/v1/warnings`. A site without adequate evidence starts at `UNASSESSED`. No configured sites means an empty site map and no periodic work. Run one collector per database.

## State diagram

This diagram shows automatic decisions. Each upward arrow requires a confirmed rule for its destination. Initialization can enter any supported level. A telemetry outage retains the last confirmed level. A separate [administrative reset](#administrative-reset) can return an elevated site to UNASSESSED during full maintenance.

```mermaid
stateDiagram-v2
    [*] --> UNASSESSED
    UNASSESSED --> NORMAL
    UNASSESSED --> WATCH
    UNASSESSED --> WARNING
    UNASSESSED --> CRITICAL
    NORMAL --> WATCH
    NORMAL --> WARNING
    NORMAL --> CRITICAL
    WATCH --> WARNING
    WATCH --> CRITICAL
    WARNING --> CRITICAL
    CRITICAL --> WARNING
    WARNING --> WATCH
    WATCH --> NORMAL
```

## Decision table

All durations below are eligible elapsed seconds. Angle in this table means T's physical median deviation in degrees from the established gravity vector. Rate means the signed D measurement in degrees per minute from **the same node**. Scores are observed points.

| Target | Score path | Independent movement paths |
| --- | --- | --- |
| WATCH | ≥25 for 30 s with a positive contribution other than vibration | Angle ≥1° for 30 s |
| WARNING | ≥50 for 15 s with credible movement | Angle ≥3° for 10 s |
| CRITICAL | ≥75 for 10 s with severe movement | Angle ≥5° for 10 s, or angle ≥3° and corroborated rate ≥2°/min for 10 s |

* **Credible** means angle ≥1°, or angle ≥0.5° with corroborated rate ≥0.25°/min.
* **Severe** means angle ≥3°, or angle ≥2° with corroborated rate ≥1°/min.
* **Corroborated** means both the ordinary 60-second rate and an independent check of recent direction pass. The latter uses timestamp-aware regression on the last five seconds of the same quiet deviations, with SAI coverage and at least three distinct samples. It must reach at least half the required long-window rate. The windows overlap and do not provide independent sensor confirmation. If WARNING or CRITICAL depends on D's points to cross the threshold, require at least the credible progression test even when angle alone satisfies the movement gate. A single step can leave D elevated for much of a minute after the platform stops moving.
* Evaluate all higher targets independently. The highest confirmed target wins. At equal levels a physical rule wins over a score rule. Movement nodes are examined in lexical ID order, with the angle rule first on a given node. A lower confirmation preserves pending higher timers.
* Score gates use the selected T/D pair. Independent overrides run separately on **every** eligible stationary node to preserve local movement. They reuse T's five-second median, valid baseline and quiet-sample restrictions. A missing D can still allow the angle override. Portable mode, maintenance, invalid motion, vibration, impacts and excessive transient acceleration cannot supply reliable inclination. Individual impacts and peak magnitudes earn no warning points.
* The 60 combined T/D points share one source. Strong movement can qualify for CRITICAL in dry conditions through an override. Environmental evidence can reach 30 points and only establish WATCH. At maximum steady moisture with zero wetting trend and a continuously wet plate it reaches only 24 points. Sustained vibration by itself contributes at most ten points.

### Initial NORMAL and recovery

| From | To | Clearance score | Every monitored angle | Every signed rate | Hold |
| --- | --- | ---: | ---: | ---: | ---: |
| UNASSESSED | NORMAL | <15 | <0.5° | <0.15°/min | 30 s |
| CRITICAL | WARNING | <65 | <2.5° | <0.15°/min | 120 s |
| WARNING | WATCH | <40 | <0.8° | <0.15°/min | 180 s |
| WATCH | NORMAL | <15 | <0.5° | <0.15°/min | 300 s |

Equality activates an escalation and blocks release. The angle and rate comparisons allow 1e-9 for floating-point geometry. Score comparisons use the original precision. A confirmed reduction starts no timer for the next reduction until the next evaluation. An active higher candidate, measurement disagreement in a configured comparison group or maintenance at the site prevents initialization and recovery.

**Clearance evidence.** Every expected stationary motion mount must provide T, D and V. One available selected source per expected calibrated environmental channel is sufficient, subject to the original-source checks below. The existing assessment determines motion capability from role, metadata and observed MOT. A stationary member awaiting discovery is conservatively expected. A configured calibration establishes an environmental expectation unless capability metadata explicitly disables it. A site with only environmental capabilities can qualify for NORMAL or WATCH. No eligible channels cannot establish NORMAL.

At least 80% of the weight of the configured feature classes must be measured. `clearance_coverage` is this ratio. `clearance_score_ceiling` adds the possible missing contributions of those expected classes to the observed points for release checks. Missing required channels independently block release. A measured soil level can leave six points of trend unknown. If a positive wetting trend contributed to an escalation, its original node must supply a valid trend again before clearance. Unconfigured feature classes carry no clearance requirement. These checks never increase the score used for escalation.

The minimum is inclusive. With only soil and rain configured, soil level plus plate evidence gives `(0.20 × 0.70 + 0.10) / (0.20 + 0.10) = 0.80`. The binary64 result can be `0.79999999999999982`. For this comparison alone, allow a shortfall up to `minimum_clear_fraction × 8 × 2^-52` (about `1.42e-15` at 80%). This covers rounding of the configured weights, a soil fraction product, two sums of up to five nonnegative weights and division. The stored ratio and score retain full precision. Display rounding plays no role.

Observation time and receipt span compare their integer millisecond ratios directly to the configured minimum, avoiding rounding a required span upward during multiplication. These checks have no tolerance. Freshness, physical thresholds, escalation, required sources and persistence durations remain unchanged. C.4.1.1 applies to subsequent evaluations only. Historical decisions retain the recorded outcome.

**Original evidence.** Persist the channels and revisions that actually supported each upward transition. Keep them through intermediate recoveries until NORMAL. A disconnected, retired or uncalibrated source cannot be replaced by a newly selected quiet neighbor. No automatic equivalence across installations is assumed. The same source may resume after a session restart, following a new period of reliable evidence. A changed reference or pinned calibration revision blocks automatic recovery. Inspect `required_sources`, `baseline_changed`, `calibration_changed` and `original_source_missing` before interpreting a held state.

A stationary displacement continues to contribute T after D returns to zero. Return the platform to its original position with the original baseline intact to test recovery. Setting a new baseline can make the new deviation near zero while leaving the physical displacement unresolved. The old warning remains held across that change and across process restarts. For an intentional change of reference, see [administrative reset](#administrative-reset).

## Correct a site membership error

Audit F02 reproduced with one working motion instrument and one misspelled stationary ID. The working member can trigger WARNING. Even after it becomes quiet, missing movement evidence can block recovery. Maintenance accepts registered devices only, so the unknown member also prevents full maintenance and issuance of a reset token. [Check membership](assessment.md#check-membership-before-monitoring) before monitoring.

1. Check the affected ID in Site assessment against `SW_SITES` and the intended publisher. If the instrument is real, restore reporting, stationary operation, baseline and eligible evidence. Review the recovery blockers and allow the full confirmation interval. A missing instrument may hold a warning indefinitely.
2. For a verified configuration error, back up the configuration and database consistently. Correct the ID or remove the erroneous entry in the configured sites file. Keep the original site ID and database. Use the correct installation label, changing it for a replacement mount. Restart the existing service with the corrected file. Do not edit SQLite records or create an artificial publisher.
3. Verify membership, the previous transition and the current recovery checks. A change in membership invalidates in-progress confirmation time. It preserves the confirmed warning, original sources and decision history. Reassignment, removal or a role or installation change closes the affected old baseline. Establish a suitable reference for the corrected installation where needed. A first association can use existing compatible observations, so verify the physical identity.
4. If the original sources can still satisfy recovery, let the evaluator recover normally. A permanently removed original source or a changed baseline can prevent that. For an intentional administrative end to the experiment, register **all** corrected members and put each in maintenance. Verify a fresh paused site and administrator access through the proxy. Use the [audited reset](#administrative-reset) with a reason. Check the history, end maintenance and collect fresh evidence. A partial pause, stale evaluation or unregistered member cannot authorize this operation.

## Administrative reset

Use the [maintenance workflow](warning-dashboard.md#reset-a-warning-during-maintenance) when an experiment or installation change makes the original evidence unusable. Maintenance alone always retains an elevated state. Only an administrator can explicitly end a WATCH, WARNING or CRITICAL episode while **every configured node** at that site has an active maintenance interval. This action does not establish physical recovery.

The server records a state change to UNASSESSED with `last_rule=administrative_reset`. It discards pending timers, pinned sources and prior evidence times for the current decision. The next evaluation uses the existing post-maintenance cutoffs, freshness limits and confirmation periods. A new escalation can occur directly from UNASSESSED. Other sites, baselines, measurements and experiment records are unchanged.

An authenticated administrator's fresh `GET /api/v1/warnings` includes `reset_tokens` keyed by eligible site ID. Send `POST /api/v1/warnings/{site}/reset` through the [same authenticated proxy](maintenance.md), with the exact configured Origin, `X-Slopewatch-Action: warning-reset` and `Content-Type: application/json`. The body is `{"token":"<current site token>","confirm":true,"reason":"Replaced the test mount"}`. The reason must be a single nonblank line of up to 160 characters. The token checks the decision, policy and maintenance intervals. A stale, incomplete or repeated reset returns 409. Refresh and review the current decision before submitting again.

The audit entry, warning checkpoint and cancellation of outstanding site notifications commit together. History identifies this administrative transition by `detail.reset`, with the previous decision ID and maintenance interval IDs. Only administrators can see the account and reason. There is no winning candidate. The timeline uses the rule `administrative_reset`. Experiment analysis records the boundary as `kind=reset` and excludes it from confirmed transition counts, response times and recoveries. Schema 8 remains unchanged. Use the updated dashboard to inspect history containing reset events.

## Current recovery checks

For a fresh WATCH, WARNING or CRITICAL snapshot, read `sites[site].recovery` in `GET /api/v1/warnings`. The evaluator projects the actual release checks into this field. It is absent during startup, stale evaluation or failed persistence. History retains the original proof, assessment and policy. The transition tick checks the newly entered level for display while `blocked` still describes the decision that produced the transition.

* `supported` indicates that a current activation predicate reaches at least the displayed level. `support_rule` identifies the strongest matching rule. A lower override can be active without supporting the held level. Fresh evaluations recompute support. `last_support_at` records source time for supporting evidence, including the proof at entry.
* `recovery.target` names the next lower state. With `status: blocked`, read `blockers` in display order. Each has a stable code and, where applicable, a node, channel, quality, measured value, unit and exclusive upper bound (`below`). Missing original evidence and changed references are independent of who currently contributes to the score.
* `pending` reports the actual candidate's `eligible_ms` against `required_ms`. A switch in the selected inclination pair alone leaves recovery intact when every required clock continues. A gap, session change, lost channel or renewed movement can interrupt it. See `last_interruption` and `resets`. `ready` means checks passed on entry and the next timer has yet to start.
* Compare `required_sources` with `assessment.contributing_nodes` and `assessment.features.T.node`. A complete score around 9.9 with 1.13° on the gateway and a quiet iPhone is consistent with CRITICAL → WARNING after 120 eligible seconds below 2.5°. At 1.13° the gateway still blocks WARNING → WATCH, which needs **every** monitored angle below 0.8° plus the other clearance checks for 180 eligible seconds. A missing original iPhone channel would independently block that recovery. Check the actual snapshot for concurrent causes.

## Time, gaps and replay

The scheduler calls `siteSnapshot` about once per second. It shares the existing assessment lock, SQLite read transaction, bounded motion and environmental history and SAI computations. The pure policy sees the original per-feature capture, collector receipt, session, gateway, mode, revision and eligibility boundary. It never uses a chart trend or chart plate state to reconstruct a missing SAI value.

Each candidate begins at zero. For each supporting channel, credit the minimum of the advances in capture time, server receipt time and evaluation time since its last advancing sample. An unchanged capture earns nothing. Simultaneous deliveries cannot supply their entire historical span. A multi-channel timer takes the least accumulated duration across its channels. This permits asynchronous observations without counting a fast sensor for a slow one. Ordinary jitter can lengthen a hold.

* A score candidate requires every positive contributing channel and any additional movement gate. A physical candidate uses only its own qualifying motion. A recovery candidate requires all clearance channels and pinned origins. A changed source set, session, gateway, mode, revision or post-maintenance cutoff starts a new timer. Loss of the predicate cancels its timer.
* The SAI limits still apply. Default maximum delivery delay is two seconds for MOT and one ENV interval, normally five seconds including field age. Warning inputs also have maximum capture and receipt age of three seconds for MOT and two intervals for ENV. Check source and receipt gaps against two seconds for MOT and 1.5 intervals for ENV, capped by the plate profile's maximum gap for R. Existing freshness and minimum coverage can reject evidence earlier.
* A gap above three seconds between evaluations, clock reversal, wall/monotonic disagreement above 500 ms, evaluator error, restart or policy change discards pending time. No extrapolation through silence, downtime or database failure occurs. The scheduler samples the clock at execution and ignores stale buffered ticker timestamps.
* MQTT v1 keeps original measurement or gateway serial receipt time on delivery retries. Existing identity deduplication, repeated-capture checks, suspect-clock rejection, source ordering and bounded SAI reconstruction precede the FSM. Chart history may legitimately include a backfill excluded from live scoring. Future captures and future receipts cannot support the current evaluation.
* A short first delivery from an outbox can look identical to ordinary latency. A gateway timestamp also cannot reveal all delay before serial receipt. `HEALTH.delivery.replayed` is an aggregate. Neither it nor `record_id` identifies an individual replay. A future MQTT v2 could provide a separately versioned delivery envelope with queue residence time, delivery attempt and clock quality, preserving the immutable observation identity. This build makes no protocol changes.

## Diagnostics and audit

```sh
curl -fsS http://127.0.0.1:8080/api/v1/warnings | jq '.sites["lab-01"]'
curl -fsS 'http://127.0.0.1:8080/api/v1/warnings/history?site=lab-01&kind=all&limit=20' | jq .
```

The current endpoint reads the last committed evaluator snapshot. GET requests never advance timers. `evaluated_at`, per-site `at`, `entered_at`, `last_evidence_at` and candidate `started_at` are UTC milliseconds. `time_in_state_ms` is elapsed wall time. Only `eligible_ms` counts towards `required_ms`. Check `candidates[].evidence`, `active_overrides`, `resets`, `reasons`, `blocked`, `clearance_blocks` and `movement` for the current decision. `last_rule` and `last_transition_id` identify the entry event. `confirmed` appears on the confirming evaluation only.

| Field | Interpretation |
| --- | --- |
| `state` | Last confirmed level or UNASSESSED |
| `supported` | Fresh evidence currently meets that level's or a higher activation predicate, or meets clearance requirements for NORMAL. A false value can also mean recovery is underway. |
| `assessment_quality` | Existing site assessment state, preserved independently |
| `quality` | `paused` for all maintenance, `unavailable` for no live inputs, `insufficient` for clearance blockers, `degraded` for a partial, provisional or degraded assessment, otherwise `good` |
| `assessment` | Exact SAI snapshot used by this tick with observed points, feature weights, bounds, per-node measurements and selection reasons |
| `configuration_changed` | Current policy digest differs from the state entry policy. Fresh timers run against the current policy. |
| top-level `error` | Empty on success. During startup, stale evaluation or failure show the retained state with unavailable quality and no live support. Treat any attached measurements as historical. |

For 33 observed points and 0.70 weight, the selected-evidence interval is [33,63]. WATCH may qualify. The upper endpoint alone cannot qualify for WARNING. Bounds describe missing mathematical terms for the selected sensors only. They are neither probabilities nor guarantees about future selections.

### Initialization diagnostics

See [checking a site after upgrade](warning-dashboard.md#check-initialization-after-upgrade). A score alone cannot establish NORMAL. On an unassessed site, inspect `blocked` for the clearance checks as well as `clearance_blocks` for missing live evidence. The `critical:`, `warning:` and `watch:` prefixes describe higher score rules. Being below those thresholds does not block NORMAL. An active initial timer is the existing `initial_normal` candidate. Its evidence keys include every required mount regardless of the source selected for scoring.

* `minimum_observation_coverage` is the scoring profile's window minimum. In a point window, `short_receipt_span: true` means the first-to-last receipt interval plus one nominal step fell short of the required time. This check is separate from measured source-time coverage. A missing current T suppresses D even if its raw slope is present.
* `last_interruption` keeps the first reset from the most recent interrupted tick, including that tick's time and applicable clearance blocks. The current tick's full list remains in `resets`. This diagnostic clears on transition or restart. It carries no eligible time.
* `last_support_at` starts with the latest acquisition in the winning proof. While supported it tracks the latest observation used by a qualifying activation or NORMAL clearance check. Unrelated eligible channels can still advance `last_evidence_at`. The support time uses existing checkpoints, can lag on restart, and can be absent for a state retained from an earlier binary. No historical time is inferred.

### Example site objects

These excerpts come from `TestShadowScheduledCases` with a motion-only site. Values are rounded here for readability. The missing environmental weight makes all four observed scores partial. After telemetry loss the final example retains CRITICAL with no supporting measurement.

```json
[
  {"site":"lab-01","mode":"shadow","state":"NORMAL","supported":true,"quality":"degraded","last_rule":"initial_normal","assessment":{"status":"partial","sai":null,"observed_contribution":0,"available_weight":0.7,"lower_bound":0,"upper_bound":30}},
  {"site":"lab-01","mode":"shadow","state":"WATCH","supported":true,"quality":"degraded","last_rule":"inclination_watch","assessment":{"status":"partial","sai":null,"observed_contribution":13.125,"available_weight":0.7,"lower_bound":13.125,"upper_bound":43.125}},
  {"site":"lab-01","mode":"shadow","state":"WARNING","supported":true,"quality":"degraded","last_rule":"inclination_warning","assessment":{"status":"partial","sai":null,"observed_contribution":27.125,"available_weight":0.7,"lower_bound":27.125,"upper_bound":57.125}},
  {"site":"lab-01","mode":"shadow","state":"CRITICAL","supported":true,"quality":"degraded","last_rule":"inclination_critical","assessment":{"status":"partial","sai":null,"observed_contribution":35,"available_weight":0.7,"lower_bound":35,"upper_bound":65}},
  {"site":"lab-01","mode":"shadow","state":"CRITICAL","supported":false,"quality":"unavailable","last_rule":"inclination_critical","assessment":{"status":"unavailable","sai":null,"observed_contribution":0,"available_weight":0,"lower_bound":0,"upper_bound":100}}
]
```

### History and persistence

`GET /api/v1/warnings/history?site=ID` returns newest transitions first. Choose `kind=transition`, `quality`, `configuration` or `all`. Limit defaults to 20 with a maximum of 100. Pass `next_before` as the exclusive `before` cursor until null. Each event has an increasing SQLite ID, site, time, kind, policy digest and detail. An evidence-based transition includes previous and new state, rule, supporting channel clocks, elapsed time, movement, original sources and full SAI. Check for `detail.reset` before reading `detail.candidate`. A simultaneous quality change appears in the same record. The response maps each digest to its configuration under `policies`.

Migration 005 keeps the warning and scoring JSON, member configuration, assessment settings, cadences and calibrations once per digest. Events and state updates commit in one transaction on the existing writer. Quality-only events expire with `SW_DAYS`. Transition records, configuration changes, policy definitions and current states survive telemetry pruning. Monitor storage as experiments accumulate. The evaluator checkpoints changing evidence at most once per minute outside state, policy and quality changes. After an abrupt stop the last observation time can consequently lag. Pending timers always start fresh.

If SQLite rejects a write, the previous committed state remains visible, the API reports `persistence_failed`, and the next successful evaluation restarts candidates. The server logs the failure. After a configuration change the previous state and historical policy remain inspectable. Do not reuse a site ID for unrelated hardware.

## Verification and C.3.2.2

Run `go test -count=1 -run 'TestWarning|TestShadow' .` from `server/`. These use synthetic data, controlled clocks and temporary SQLite stores. For an independent physical check, use the existing [adjustable platform procedure](assessment.md) in a lab.

1. Mount a stationary motion node, establish its baseline, and verify both T and D have warmed up. Confirm the expected channels and check the first NORMAL timer. Record source time, receipt time and platform angle independently.
2. Hold angles just below and above 1°, 3° and 5°, allowing the median to settle. Compare eligible durations and transition IDs with the table. Repeat a step to 3.2° and a gradual ramp through 3° at over 2°/min. Compare the recent and trailing rates on the plateau.
3. Check one tap and sustained vibration separately. Inspect the quiet-window reset, impact counters and vibration fraction. With the configured environmental node, compare dry, steadily wet and actively wetting responses. Confirm that environmental inputs alone never produce WARNING.
4. During a held warning, interrupt telemetry, restore it and inspect queued delivery, then repeat using maintenance and a collector restart. Verify the same transition ID survives and no gap earns evidence. Return to the original angle and verify each recovery period separately. Reserve a baseline replacement test for a separate experiment because it can deliberately leave recovery blocked.
5. Archive settings, raw measurements, the warning history and timing observations. Cross-compilation and synthetic tests provide no physical validation.

The [Site assessment dashboard](warning-dashboard.md) uses the warning snapshot's own assessment. Its timeline preserves committed observations separately from transition evidence. Run `go test -count=1 -run 'TestLiveTimeline|TestTimelineFailure|TestWarningDisplaySnapshot' .` for the sample store and `node web/check-warnings.mjs` after building the dashboard for synthetic browser checks.
