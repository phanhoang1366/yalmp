# Physical experiment recorder

For completed and aborted runs see [Results and export](analysis.md). New board runs can optionally record a height uncertainty in millimetres. This applies to measured heights only. New runs also retain available sensor capability flags alongside each participant.

The [template audit](analysis-audit.md) covers reference requirements for all nine procedures. An active run supplies its template ID to [experimental notifications](notifications.md) if separately enabled. Starting a run never enables delivery. Runs already in progress keep the plan and timers saved at start.

## Upgrade and check

1. Stage the embedded dashboard build for the Azure ARM64 host. Before opening the database with either new binary or CLI, stop the old service and save its executable and a consistent backup of the state directory, including the WAL. Leave Mosquitto running and keep the same client ID. Migrations through [008](migrations/008.sql) run automatically. Schema 7 executables refuse the new database. A rollback requires the matching backup and executable.
2. Keep the existing site inventory, baselines, calibrations and warning profiles. The [maintenance administrator configuration](maintenance.md) also controls recording. Nginx must forward the authenticated username and protected proxy header. Everyone who can read the dashboard can read experiment names and notes. Keep private information and secrets out.
3. Check **System** for ingestion and evaluator updates. Open **Experiments** on the authenticated HTTPS dashboard. A configured site and admin access enable starting a run. A viewer should see only history and read access. This read-only local check should list nine templates. A direct loopback request lacks administrator headers.

```sh
curl -fsS http://127.0.0.1:8080/api/v1/experiments/templates | jq '{can_record,plans:[.templates[].id]}'
```

## Operator guide

Choose the site, template and participating nodes. Review connectivity, calibration, baseline, maintenance, scoring completeness and the current experimental warning. These are advisory checks. Leave intended faults in place. The monitoring system continues assessing the full site, even if you select a subset for the experiment.

| Template | Procedure |
|---|---|
| EXP-01 · Stationary stability | Check the baselines, keep the mount and sensors still, and mark unexpected disturbances. Set 30 minutes or extend for an overnight run. Finish manually after the timer. |
| EXP-02 · Static inclination | Enter the actual angle, or a vertical rise if you measured the pivot distance. Leave the reference blank for an observation without a comparison. Confirm, wait through settling and observation, then press **Leave position** before touching the mount again. |
| EXP-03 · Disturbance rejection | Press a tap, vibration or handling button once per physical action. Pair **Start disturbance** with **End disturbance** for sustained vibration. Mark the return to stability. |
| EXP-04 · Progressive inclination | Aim for 0° through 3° in 0.5° increments one minute apart. Leave the previous position before adjusting, then confirm the actual reference. Hold the last position for two minutes. Deviations from the suggested schedule are allowed. |
| EXP-05A · Rain plate | Start dry, try one, three and five droplets, then mostly wet and drying conditions. Choose **Applied 1 drop** or the equivalent button only when that quantity was applied. Alternatively, enter the actual count and press **Confirm action**. A blank count records the action alone. Zero is a valid count. Finish each step before changing the plate. Droplet counts cannot establish rainfall intensity. |
| EXP-05B · Soil response | Enter mass and depth if known. Describe initial moisture, soil and whether the probe stayed fixed. Confirm the cumulative water added, including zero if known. Leave an unknown amount blank. Record mixing or reinsertion in the notes. Cumulative water alone cannot establish water content by mass or volume. |
| EXP-06 · Combined response | Mark stable conditions, impact, wetting, inclination changes, hold, return and recovery independently. Use a numerical marker for the actual angle. A suggested action label records no measured reference. Continue regardless of warning behaviour. |
| EXP-07 · Fault tolerance | Perform each fault and restoration manually. Record the intended interruption before stopping a service. After recovery add a retrospective note about anything that happened while the recorder was unavailable. Buttons have no device, service or maintenance effects. |
| CUSTOM · Free-form | Name the run. Enter named actions or measurements with units, optionally targeting a participant. Record observations in notes. |

For new environmental runs, choose settling and observation times before starting. The plate defaults to 15 s then 60 s. Soil defaults to 60 s then 120 s. These are laboratory starting points. Set settling to 0 to begin observation immediately. Confirm after manipulating the sensor. During the timed step, **Extend by 60 s** adds observation time before the deadline. Finishing early clips the interval. A completed timer says nothing about whether the signal stabilized. Version 1 plate and soil steps still run from confirmation to manual departure.

**Finish step** or **Leave position** closes the current step, including early completion. **Skip step** applies to a position you have not confirmed. After the final step use **Finish or abort**. Finishing closes an active plateau, including an early one. An unconfirmed step stays unfinished. Later untouched steps stay unstarted. An open disturbance must be ended before finishing. Aborting preserves the open disturbance without fabricating an end marker. Both terminal states retain the timeline and release the site for another run.

The list links to past and active experiments. Use **All sites** to find a run from an earlier inventory. A bookmarked run URL survives a refresh or restart. The timeline is newest first. Use **Older** to inspect earlier actions. Site and node links open their usual dashboards with their own history ranges.

## Timing and independent references

* All persisted times are UTC Unix milliseconds from the server. The action time is captured at HTTP handler entry, before database work. It includes human reaction, browser and network delay. Record physical actions as closely as possible to the press. No browser clock, MQTT receipt, scheduled time or warning transition substitutes for confirmation. A stopped collector cannot receive actions. A retrospective note carries its own later receipt time.
* A step starts when the previous one closes, or at experiment start. Its initial adjustment interval ends at confirmation. Settling runs from `confirmed_at` to `observe_from`. The stable interval is **[observe_from, observe_until)**. Static defaults are 10 s settling and 50 s observation. Earlier departure clips these boundaries. Departure during settling produces zero observation duration. A late departure leaves the original timed end intact. Open-ended holds end at manual departure. EXP-01 begins observing on start. EXP-04 offsets are suggestions relative to start.
* Timers use the last server time plus elapsed browser time between refreshes. Persisted deadlines survive both browser and server restarts. Expiry never advances a step, records a movement or establishes data availability. Mark the departure **before** adjusting the board. An unmarked early movement cannot be recovered automatically.
* Start horizontal. Measure vertical rise at distance `L` along the rigid board from the pivot. For 0–90°, `h = L × sin(θ × π / 180)` and `θ = asin(h / L) × 180 / π`. With L of 300 mm a 1° rise is about 5.24 mm. The calculator assumes negligible board flex and a fixed pivot. Leave the distance blank to use direct angles only.
* Check for a **Recorded** receipt and the event in the timeline. On an uncertain save, reconnect and check the timeline before repeating. The page never queues a physical confirmation for later automatic replay. Record a retrospective note if needed.

## Reference sources and later clarifications

Choose **Measured** for an independent measurement and **Estimated** for an approximation. Leave a number blank for **Unknown** or explicitly select **Not applicable**. A typed zero is a numeric value. **Unspecified** preserves the uncertainty about a number's origin. Suggested targets remain separate from confirmations. The initial moisture field accepts a qualitative description such as “damp” or “unknown”.

For an existing completed or aborted run, an administrator can open **Add retrospective clarification**, explain the uncertainty and select **Append note**. For example, “The recorded 500 g was a placeholder. The actual initial mass was unknown.” The timeline and regenerated reports keep the later receipt time and the original value. This never changes a confirmation, observation interval, numeric result or warning decision. Download a new set of files after appending a note because the data ID changes.

## History, provenance and retention

Each run freezes its template, actual parameters, participating installations, known source families, nominal MOT cadence, expected ENV intervals, baseline revisions, calibration profiles, maintenance IDs, scoring and warning identities, policy digest and last known warning state. The last evaluation may predate start. See **Starting configuration**. Policy changes are checked against archived warning events and the active or closing digest. The recorder also flags baseline and maintenance boundaries and scheduled calibration changes. Review those records before pooling intervals. Changes outside recorded history, physical remounts and unreported faults require notes.

The database retains experiment metadata and ordered events independently of telemetry. No readings, assessment samples or decision snapshots are copied. **Available history** probes first and last stored MOT and ENV timestamps by participant and the edges of the site's assessment history. It flags empty intervals, expiry and assessment edges missing by more than two sample periods. Endpoint presence cannot establish continuous coverage or eligibility. Delayed backfill may populate telemetry later. Recorded live warning history stays unchanged.

`SW_DAYS` defaults to **30 days**. Raw readings age by measurement time and assessment samples by five-second UTC bucket. Quality events also expire. Transitions, configuration events, baselines, maintenance and the recorder survive that pruning. Preserve important experiments **before the earliest required reading expires**, usually within 30 days of the start, earlier for warm-up data or shorter deployment retention. Pending broker data and collector outages can leave gaps even then. For now use a consistent SQLite backup plus the original non-secret site and profile files. Keep backups private because the underlying history may include locations.

Save the JSON and observations CSV before expiry. Downloads from one results view use a common receipt cutoff and check the data ID against each new database snapshot. If the data has changed, recalculate and download the set again. Preserve a consistent database backup for exact regeneration, including filter history before the run and original decision records.

## API

All paths are relative to `/api/v1`. Read endpoints follow the dashboard's existing access policy. Both writes require JSON, the trusted proxy, an allowed administrator, matching HTTPS Origin and `X-Slopewatch-Action: experiment`. Cross-site writes are rejected.

| Request | Result |
|---|---|
| GET `experiments/templates` | Versioned instructions and `can_record` for the current request |
| GET `experiments?site=lab-01&limit=30` | Runs newest first, site-specific `running_id` and `next_before`. Omit site for all sites. |
| GET `experiments/12?limit=25` | Run, steps, configuration, history availability, events, server time and access. For either list, pass the returned cursor as `before`. Limits are 1–100. |
| POST `experiments` | Create a run using `request_id` and `start`. Omitted participants default to the configured members. |
| POST `experiments/12/events` | Send `request_id`, the current run `revision` and `event`. Returns the committed ID, revision and receipt time. |

Optional `soil_mass_source`, `depth_source` and `length_source` accompany `soil_mass_g`, `depth_mm` and `length_mm`. Use `initial_moisture` for a short description. On a confirmation or marker, use `provenance`. Values `measured` and `estimated` require a number. Values `unknown` and `not_applicable` require omission of both value and unit. For example, `{"type":"confirm","step":2,"provenance":"unknown"}` records a confirmed step without inventing a reference. A soil confirmation with `"value":0,"unit":"mL","provenance":"measured"` records a measured zero.

Omitting provenance preserves compatibility. Legacy clients that omit both board length and its source still get a suggested 300 mm distance. New clients can explicitly send `"length_source":"unknown"`. A closed run accepts only a `retrospective` event containing a nonempty `notes` field. The same revision, idempotency, time ordering and administrator checks apply. It appends a `clarification` event and advances the revision while preserving the original run document.

Example bodies for a start and its first confirmation follow. Use a fresh 12–64 character identifier for each independent request. Repeat the identical body and identifier only to recover the same receipt.

```json
{"request_id":"example-run-0001","start":{"site":"lab-01","template":"EXP-02","name":"Board A","parameters":{"length_mm":300,"settle_s":10,"observe_s":50}}}
```

```json
{"request_id":"example-event-0001","revision":1,"event":{"type":"confirm","step":1,"value":0,"unit":"deg"}}
```

Step actions are `confirm`, `advance` and `skip` with a one-based current step. Timed environmental steps also accept `extend`, which adds 60 s up to the seven-day limit. Set `settle_s` and `observe_s` in the start parameters. For a plate step, `{"type":"confirm","step":1}` records an action only. A confirmation with `"value":0,"unit":"drops"` records an entered count. Add `"applied_target":true` only for explicit application of the saved suggestion. The server checks the value and unit against that step. References accept `deg` or `mm` for board steps, integer `drops` for plate steps and nondecreasing `mL` for soil. Other actions are `marker` with a label and optional numerical value and unit, `note`, `retrospective`, `disturbance_start`, `disturbance_end`, `finish` and `abort`. Runs allow up to 64 participants. Observation duration is 1 second through 7 days and settling is 0–3,600 seconds. Notes allow 1,000 characters. A stale revision, conflicting request identifier, invalid sequence or duplicate active site returns 409. Refresh before submitting another action.
