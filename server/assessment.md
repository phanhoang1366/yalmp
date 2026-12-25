# Experimental site measurements

These features describe instrument observations. No warning level, probability, displacement or automatic response is inferred. The numbers below are provisional lab settings.

## Enable a site

1. Follow the [server build and deployment guide](README.md). Back up the database with the existing SQLite backup procedure before upgrading. Both builds automatically migrate older schemas through version 4 on open. Allow time for a one-time partial index build over readings when coming from version 1. Older binaries reject newer schema versions. Roll back with a matching backup.
2. Copy [sites.example.json](deploy/sites.example.json) to `/etc/slopewatch/sites.json` and make it readable by the service. Edit the IDs to match the actual publishers. Set `SW_SITES=/etc/slopewatch/sites.json` in the private environment file. For soil or plate features also configure [C.2 profiles](calibration.md). Keep calibration revisions immutable and add a new effective revision on sensor replacement.
3. Restart the existing service after editing either file. Check `journalctl -u slopewatch` and `curl -fsS http://127.0.0.1:8080/api/v1/sites` on the host. Verify each role and node ID before setting references. Site and baseline administration remain local. See [maintenance](maintenance.md) for the site summary, live observation boundaries and optional dashboard controls.

The file uses the same JSON convention as calibration. Settings can be omitted for the example defaults. Site IDs are unique and each node can belong to one site. Assign `stationary` or `portable` and optionally an installation ID per member. ID syntax matches MQTT node IDs. The server rejects unknown keys, duplicate memberships and invalid limits. Recent, short and long windows must be nondecreasing, at least two seconds and at most one hour. Event windows have the same bounds. Acquisition accepts 5–3600 seconds. Coverage settings are fractions in (0,1].

Coordinates, publisher site labels and configured membership are independent. Unassigned nodes keep their normal inventory, history and exports. The first association can use existing retained measurements. A change to site ID, role or installation closes the old reference on service startup and limits new windows to subsequent observations. To clear all memberships explicitly, start with `{"sites":[]}`. Omitting SW_SITES disables the view and leaves the saved configuration history intact. Keep the file enabled during installation changes.

## Establish an installation reference

Use the same binary, database and sites file as the running service. The CLI uses SQLite directly and opens no listener or MQTT connection. Run with database write access. For the example systemd unit use the commands below while the service is running with its state directory and WAL already open. Adjust the paths for local development.

```sh
sw_baseline() {
  sudo env SW_DB=/var/lib/slopewatch/history.db SW_SITES=/etc/slopewatch/sites.json \
    /usr/local/bin/slopewatch baseline "$@"
}

sw_baseline set duo-s-01
sw_baseline set iphone6s-01
sw_baseline show duo-s-01
```

Set the iPhone to stationary. Secure the devices, wait until motion settles, then collect at least 120 seconds of live data before running set. Run show for the JSON reference or null. Set evaluates the trailing window immediately within one transaction. A failed attempt exits with an error and preserves the previous reference. Wait for a clean interval and retry. There is no automatic acquisition, drift correction or periodic replacement.

Before moving the instrument run `sw_baseline reset duo-s-01` with the relevant node ID. Reset closes its reference and imposes a new acquisition period. Record a new installation ID on remount, restart the service, then acquire again. A trusted portable observation from any phone stream closes a matching reference at observation time, including on late replay. Returning to stationary requires another set. A stationary reboot alone preserves the reference. The system cannot detect every physical move or silent hardware substitution.

## What the values mean

**Clocks and coverage.** Windows end at the latest fresh observation of the relevant stream. Acquisition ends at command time. Gateway received_at approximates the capture time, and direct publishers report measured_at. Server receipt is a delay check. Suspect clocks and repeated captures are excluded. Identity and event repair use the existing [storage semantics](timing.md). Newer diagnostics can invalidate observations independently of broker connectivity. A delayed publication can correct history without advancing the latest source time. A saved reference records the acquisition snapshot. Subsequent backfilled measurements do not refit it. Review the reference if a delayed disturbance is discovered.

A valid observation contributes at most one nominal interval ending at its timestamp, clipped to the window and preceding observation. Bursts cannot fill a long outage. MOT uses one second and ENV uses five seconds by default, overridable for ENV with SW_INTERVALS. Fractional coverage estimates observed time from summaries. Counts describe actual observations, excluding absent ones. Missing values, short history, poor coverage and stale measurements have separate states. An absent value is unknown. The default rolling minimum is 80%. Session boundaries interrupt fits and duration pairs.

**Acquisition.** Require at least 95% elapsed coverage, at least two observations, a current MOT, at most five seconds between source and ingestion, one acquisition session and, where present, one gateway session, and no portable operation during the interval. Invalid samples, faults, overruns, event increments, active vibration, impacts, missing angles and samples over either acceleration limit reject the attempt. Limits include equality. The shared gateway fixture has 0.011 g RMS and 0.044 g peak. The phone example has 0.0125 g RMS and 0.050 g peak, exactly on the peak limit. Synthetic fixtures cannot establish the noise distribution or the probability of a clean two-minute acquisition. Measure stationary runs on each device before tuning.

**Inclination.** [STM32](../Core/Src/freertos.c) estimates an up direction from low-pass filtered acceleration. [Swift](../iosnode/Sources/MotionProcessor.swift) negates Core Motion gravity. Both use roll = atan2(y,z) and pitch = atan2(−x,hypot(y,z)). Reconstruct each unit vector as (−sin pitch, sin roll cos pitch, cos roll cos pitch). Reference angles come from the direction of the vector sum. Spread is maximum angular distance from this direction, limited to 0.5° by default. Compute separation in degrees with acos of the dot product clamped to [−1,1]. Wrapping across ±180° is continuous.

Axes, filters and sampling differ per device. Compare changes from each instrument's own baseline. This scalar loses direction and yaw. A rotation around gravity is invisible. Strong acceleration can bias gravity estimation, and the summary can miss motion within the window. Impact, vibration or exceeding the saved limits marks orientation dynamic. Quiet measurements after a disturbance can still reveal persistent tilt. No acceleration integration is performed.

**Movement.** Recent change is final minus initial separation over the quiet sequence in the last 10 seconds. Short and long fits use ordinary least squares against actual elapsed minutes over 60 and 600 seconds. Fits use only the final uninterrupted reliable sequence since acquisition, with separate coverage. A gap over two seconds, session change or unreliable sample breaks it. Positive slope means increasing angular separation. Persistence measures time continuously outside the configurable 0.5° return band, bounded by the longer of the long and event windows. Returned means a reliable sample inside that band followed a dynamic sample or excursion in the same observed sequence. The band is an experimental measurement tolerance.

For each window the API also provides peak maximum, median RMS, impact and vibration-start deltas and observed active seconds. Use the short window for acceleration, activity and one-minute impacts, and events for five-minute counts. Activity needs two consecutive valid active observations in the same session and credits up to one second per pair. Counter changes are attributed at observation. A jump after an outage can include earlier events. Active windows do not generate repeated starts.

**Environment.** Only [eligible filtered soil](soil.md) and rain plate measurements with corresponding calibration profiles can contribute. Soil uses the five-observation median before calibration. The states `insufficient`, `noisy`, `stale` and `invalid` exclude soil evidence. The current node display retains diagnostic readings independently. Temperature, humidity, ambient light and pressure alone provide no soil or plate evidence. Independent channels use their own observation times. Omissions leave the previous channel clock unchanged and explicit nulls mark invalid observations.

Relative moisture uses the effective calibrated percentage. Changes in percentage points subtract the median of the first minute from the median of the last minute of each 10-minute, one-hour or six-hour window. Each edge needs three valid values. A new calibration within the window suppresses that comparison. Clamping near either ADC endpoint can mask change. See raw channels and calibration diagnostics. Relative response does not establish saturation.

The C.2 plate state uses hysteresis and consecutive confirmations. Confirmed wet time sums intervals with two Wet endpoints of the same revision, separated by at most the smaller of the profile gap and 1.5 nominal intervals. Missing observations, invalid channels and gaps break continuity. Accumulation resumes only over observed wet pairs. Continuous time looks back through the latest wet run, with a lower bound marked ≥ if the run reaches the start of the retained one-day series. One-hour and 24-hour totals require coverage and a single profile. This measures surface wetness only. Temperature, humidity and pressure remain contextual.

## Read and reproduce

* `GET /api/v1/sites` returns snapshot time in UTC milliseconds, settings, inventory and assessments keyed by node. Movement includes state, baseline_state, reference, age_s and recent, short, long and events windows. Each window separates motion and orientation quality. Environmental channels include profile metadata and independent quality per period. Stale or unsupported streams can omit all dependent windows.
* The same snapshot includes [experimental SAI](sai.md) under `sai[siteID]`, with separate completeness, evidence weights and diagnostic reasons. Late evidence can revise a C.3 measurement or its quality without becoming a live scoring input.
* `GET /api/v1/history?node=ID&field=inclination_deg&from=MS&to=MS` uses the existing range and width conventions. Only reference intervals [establishment, closure) contribute. Profile_version in these buckets is the baseline revision. An interval boundary can split a bucket. The chart breaks at revision changes. Dynamic or invalid orientations count as missing. Existing raw and calibrated CSV routes remain available. Inclination is chart-only in the export UI. Retain the database, sites file, calibration revisions, cadence settings and server version with experimental results.
* The read path streams inclination history and bounds current motion by configured windows. An in-memory series per assessed environmental node holds one day plus the freshness interval of calibrated ENV points, about 17,281 at five-second cadence. Polls append new observations using an SQLite row cursor and scan compact points in memory. A late insertion rebuilds the day in source order. C.2 may look further back to resolve hysteresis. Memory scales with nodes and publication rate. Long history queries still read raw rows. Run `go test -run '^$' -bench AssessmentDay -benchmem .` to measure one gateway with a day of ENV and ten minutes of MOT, excluding network and JSON encoding.

## Adjustable platform check

1. Rigidly mount both instruments on one board with no cable pull. Mark two support locations and measure horizontal run and vertical rise between the same points at each step. Start level. Collect a quiet run, set each baseline and record its quality. Keep a separate stationary run to estimate drift and false disturbances.
2. Give the board one light tap, let it settle, then apply gentle sustained vibration and stop. Log actual times, impacts, vibration starts, active duration, dynamic exclusions and recovery. Check that continuous activity is counted once per observed start. Compare timing with the two capture clocks.
3. Raise one end slowly with stable shims. For 30 cm **horizontal** run, rises of 0.5, 1, 2, 3, 5 and 10 cm give 0.95°, 1.91°, 3.81°, 5.71°, 9.46° and 18.43° using atan(rise/run). For a fixed distance along the board use asin(rise/length). Hold each step for over a minute and one step for over ten minutes. Return to level and repeat in descending order. Leave references fixed.
4. Record timestamp, rise, run, expected angle, each device's quiet median, signed error, spread, coverage and recovery time. Repeat across mounts. Test a portable interval and reacquire after remount. Inspect gaps and replay separately from physical motion.

For C.3.2, quantify repeatability, noise, recovery lag and missing-data behavior first. Replay labeled experiments through candidate rules, retain contributing evidence and explicitly represent unknown outcomes. Platform measurements alone cannot validate geotechnical warning thresholds.
