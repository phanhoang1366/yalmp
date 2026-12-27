# Soil and rain calibration

Calibration is opt-in and runs when the server reads ENV observations containing soil_raw or rain_raw from any publisher. No database conversion, firmware change or publisher update is needed. The authoritative values are 12-bit ADC counts. Keep backups of both the database and the profiles used for each experiment.

[Soil signal conditioning](soil.md) runs independently of calibration. Every percentage uses a five-observation median. Original observations remain available in the raw ADC chart and CSV.

## Enable on Ubuntu

1. Install the dashboard binary following the [server upgrade procedure](README.md#operate-on-ubuntu-arm64). Review [the example JSON](deploy/calibration.example.json). It uses the Unix epoch to include all compatible retained measurements for `duo-s-01`. If that ID has covered different hardware, replace each start date with the first known compatible observation time.
2. From a copy of `server/` on the host, install the non-secret profile file. The systemd unit uses DynamicUser, so its process needs read access to the file and traversal access to the directory. Keep credentials in the separate root-only environment file.

```sh
sudo install -m 0644 deploy/calibration.example.json /etc/slopewatch/calibration.json
sudoedit /etc/slopewatch/slopewatch.env
```

3. Add this line to the environment file.

```sh
SW_CALIBRATION=/etc/slopewatch/calibration.json
```

4. Reload by restarting the service. The example does not alter the broker or the database schema. A restart briefly interrupts collection under the existing clean-session MQTT policy.

```sh
sudo systemctl restart slopewatch
sudo systemctl status slopewatch
sudo journalctl -u slopewatch -n 30
```

Open Node details and expand **Calibration**. Check the version, provisional flag, reference and effective date. Compare the filtered ADC with the derived value and use the combined chart to inspect raw disturbances. Unreadable or invalid configuration stops startup. To roll back, restore the previous file or remove SW_CALIBRATION and restart. Without a profile the dashboard shows raw and filtered soil counts. A DHT-only or pressure-only publisher has no calibratable ADC channels.

## Physical observations

The following single-station observations used tap water. They are provisional. Higher moisture gave lower counts on both devices.

| Capacitive soil moisture sensor V1.2 | ADC counts |
|---|---:|
| Dry air | 3260 |
| Almost fully submerged in water | 1270 |

Relative soil moisture is the normalized electrical response between these references.

```text
percent = clamp(100 × (filtered − dry_adc) / (wet_adc − dry_adc), 0, 100)
```

The checked-in Duo example uses provisional air and water references of 3260 and 1270 ADC, version 1. Check **Node details → Calibration** for the profile actually in service. A median of 2265 counts yields 50%. Exactly 1270 is **At wet reference**. At 1250 the response still reads 100% and the dashboard says **Beyond wet reference**. The latter reading is clamped. The dry end behaves analogously at 0%. A stable ADC outside the references can still be valid. Neither endpoint confirms saturation, volumetric water content or gravimetric water content.

Node JSON separates `soil.quality`, `soil.raw_range` and `soil.range`. The latter gives `input_adc`, `status` and `clamped` for the filtered input. Use the accompanying derived profile for node, sensor, version, effective time, provisional flag and endpoints. Possible statuses are `within_range`, `at_dry_reference`, `at_wet_reference`, `beyond_dry_reference`, `beyond_wet_reference`, `calibration_unavailable` and `invalid_input`. Missing calibration leaves the ADC available. Invalid configuration files still fail validation.

The site soil evidence includes `calibration_range`. The bounded level and its wetting trend still drive the original scoring model. Further ADC changes beyond a limit may contribute zero change to that trend. Any future change to scoring there needs independently characterized probe response and a separate policy review.

History inspection uses the revisions effective at the recorded times. ADC charts draw dashed references only within the displayed scale, from the first to the last plotted bucket of each revision. Inspect individual points for endpoints and status. A bucket may include other readings beyond the references even when its displayed percentage extrema are tied. Historical versions must remain in the configured file.

| MH-RD plate | ADC counts |
|---|---:|
| Dry | 4085 |
| One droplet | 2600 |
| Three droplets | 2140 |
| Five droplets | 1950 |
| Mostly wet | 1820 |

The resistive plate responds to surface conductivity. Droplet placement, dissolved material, residue, drying and corrosion can change the response. Droplet count is nonlinear here. The classifier reports surface state only. It cannot determine rainfall amount, rate or mm/h.

The plate starts unknown. Two consecutive valid readings at or below 3000 establish Wet. Six at or above 3800 establish Dry. A middle-band reading clears the pending count and retains the established state. An opposite qualifying sample starts the opposite run. Invalid readings and gaps longer than 15 seconds interrupt pending counts. Confirmed state persists internally, while invalid samples show gaps and stale current readings cannot assert Dry or Wet. Counts refer to distinct published ENV observations, normally about five seconds apart. MQTT retries and repeated capture ticks cannot confirm a transition.

## Profile lifecycle

The file is a JSON array. Each entry specifies an exact node, sensor (`soil` or `rain`), positive integer version, explicit RFC 3339 effective time with millisecond precision or coarser, reference name, provisional boolean, method and ADC endpoints. Use UTC with Z. This implementation supports decreasing responses with 0 ≤ wet_adc < dry_adc ≤ 4095. Rain requires ordered inclusive thresholds inside these endpoints, positive sample counts and positive max_gap_ms. Set the gap to suit the ENV cadence.

Append entries in increasing version and time order for each node and sensor. The effective instant belongs to the new profile. A new rain version starts unknown. Gateway reconnects or server restarts alone leave the observation sequence intact. Profiles are selected by the original gateway received_at or direct measured_at, even for late records. Use separate node and sensor revisions for different ADC hardware. Send an analog measurement at its capture time. An ENV packet omitting that channel leaves its state unchanged, while a null records a failed sample. Measurements before the first applicable profile have no calibrated result. Soil filtering restarts at a profile change. The JSON file is the version history. Editing or removing an old entry changes retrospective results, so archive it alongside exported data and append new entries for replacements.

## Replay and query cost

Each query uses one SQLite read snapshot. Soil uses a [bounded prefix](soil.md#api-chart-and-historical-reproducibility). For the plate, a reverse scan finds the most recent uninterrupted qualifying run in the applicable profile. Such a run establishes the same state in either scan direction. For a range, the server replays forward from the beginning of that run, including the pending evidence before the first requested row. If no run exists, replay starts from available history within that profile. The current state can use the most recent decisive run directly.

The server ignores suspect timestamps and repeated captures for calibration. It orders observations by source time, extended capture tick and stored row ID. A late observation can correct a later classification without replacing the newer raw measurement. History is classified at full resolution before aggregation. Current age and live diagnostic overrides apply to the dashboard snapshot. An old observation in a historical query is evaluated as of its observation time.

No mutable per-client state or derived row archive is needed. The common case reads a short confirmation run plus the requested observations. A long neutral or interrupted period can require scanning the entire retained profile. Evidence pruned by retention cannot be recovered. If no establishing run remains, state is unknown until reconfirmed. The normal seven-day request bound and query deadline still apply. A pathologically noisy plate can increase response size because transitions are preserved. The dashboard refreshes recent observations incrementally and periodically reloads the range for older replay. Reopen the chart for an immediate full refresh after backfill.

## API and CSV

- `GET /api/v1/nodes` keeps the latest packet under `latest.ENV.data`. Use `latest.ENV.fields` for channels reported separately. When configured, `latest.ENV.derived` adds `soil_relative_percent` and/or `rain_state`. Each contains value, profile and out_of_range. A null value means unavailable or unconfirmed. Use the original raw field and field_stale flag to distinguish invalid, stale and pending states.
- `GET /api/v1/history` accepts either derived field with the usual node, from, to and width. Soil percentage extrema use filtered counts as input. The additional `soil_filtered` channel uses counts. Rain uses 0 for Dry, 1 for Wet and null for gaps or unknown. The steps array retains timestamped run endpoints and transitions, including wet pulses inside a dry bucket. A bucket crossing a version boundary is split. Its profile_version identifies the calibration. A true out_of_range means at least one calibration input exceeded the references.
- `GET /api/v1/export.csv` with a derived field exports the selected channel's raw ADC counts, derived percent or Wet/Dry state, profile_version, provisional, out_of_range and repeated. Existing raw soil_raw and rain_raw exports keep their original columns first and append the calibration columns when configured. Soil exports also append `soil_filtered` after `repeated` even without calibration. Blank results never imply zero or Dry. Repeats and suspect records retain their original raw values. The original UTC source and server receipt clocks remain separate.

## Next soil experiment

Use consistent soil, packing density, insertion depth and orientation. Record the independent reference method, sample ID, preparation, time interval, wiring and sensor identity. Take repeated measurements at several known moisture levels, allow stabilization, and include wetting and drying runs. Retain raw values even outside the provisional span. Export each interval from the raw soil chart and join on source_utc. Exclude invalid, repeated and suspect observations from calibration estimates. Compare stable medians and spread with independently measured reference values and reserve separate observations to check the result.

If the measured response supports a two-point relative scale, append the next soil version with the new endpoints, reference name and effective time. Retain the provisional flag until independently validated. If the response needs multiple segments, extend the soil method and its validation in `internal/calibration` and add reference-point tests before using that profile. Piecewise interpolation is deferred.

## Reproduce checks

From `server/`, run `go test ./...`. Run `SW_LOAD=1 go test -run '^TestCalibrationLoad$' -count=1 -v .` for seven days of synthetic five-second ENV history. For the [local browser checks](README.md#local-development), use a fresh demo database and set `SW_CALIBRATION=deploy/calibration.example.json` in both the server and browser-test environments to include the calibration-specific assertions.
