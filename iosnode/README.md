# SlopeWatch iOS

SlopeWatch is a foreground sensor monitor for iPhone. The project targets iOS 15.0 in Swift 5 language mode and uses XcodeGen to generate the project from `project.yml`.

## Build from Windows

Commit and push the iOS source and workflow to GitHub. Changes under `iosnode/` trigger **Build SlopeWatch iOS** on pushes and pull requests. To trigger it manually, use **Actions → Build SlopeWatch iOS → Run workflow** once the workflow is on the default branch.

The workflow selects Xcode 16.4 on `macos-15`, resolves Swift packages, validates the shared MQTT fixtures, and runs the simulator tests with a loopback Mosquitto broker. It verifies that the packaged iPhone app is arm64 with a minimum OS of 15.0 and reports the IPA size in the Actions summary. Download **SlopeWatch-iOS-unsigned** from the successful run and extract `SlopeWatch.ipa`. Failed jobs upload logs and available simulator results. **Diagnostics** shows the app version and the GitHub Actions run number as its build identifier.

The bundle ID defaults to `org.slopewatch.iosnode`. Set `SLOPEWATCH_BUNDLE_ID` in `project.yml` or override that build setting in Xcode.

## Measurement behavior

- The Monitor tab and MQTT MOT show session totals. Each valid window reaching the impact threshold adds one impact. Vibration counts once when it becomes active. Counts survive invalid windows and MQTT disconnects and reset on acquisition start.
- MQTT HEALTH reports stale motion after four seconds without a valid window and stale pressure after five seconds without a valid sample. Both start stale. See the [shared contract](../common/mqtt-v1.md).
- Motion requests 100 Hz by default. In Core Motion mode, the gyro requests 50 Hz by default. Either can be set to 50 or 100 Hz. Raw mode uses the accelerometer alone for motion. Diagnostics uses delivered sample timestamps to report effective rates. Estimated missed samples are inferred from intervals relative to the request and can also reflect a hardware rate below the request.
- Raw mode estimates gravity with a 0.5 Hz low-pass filter using each sample's elapsed time. Core Motion mode uses the system gravity and user acceleration directly. Both modes use one-second windows and time-weighted RMS. Roll and pitch use the phone's device axes and the opposite of the reported gravity vector, with a face-up phone reading near zero on both axes.
- A gap over 100 ms, a repeated or reversed timestamp, or coverage below 80% invalidates the affected window by default. Gaps and invalid timestamps reset the gravity filter. All invalid windows reset the persistence timers and preserve the last known vibration state. The default impact threshold is 0.10 g. Sustained vibration triggers at 0.025 g for three valid seconds and releases at 0.012 g for five valid seconds.
- Pressure is shown in hPa. The default Balanced location mode requests a fix at startup and every five minutes. Settings also offers Disabled, Startup only, Portable (60 seconds), Power saving (15 minutes), and Continuous. **Refresh location** starts an immediate one-shot request and resets the interval. A failed one-shot request retries once after 10 seconds. A fix must satisfy the freshness limit to be accepted. The last accepted fix stays visible with its original timestamp, age, accuracy, and a stale indicator once it exceeds that limit. Battery values are polled about every 30 seconds.
- Start opens a fresh acquisition session, as do changes to motion or deployment settings while sampling. Changing location settings takes effect independently. Stop ends the session and cancels location activity. Backgrounding also ends it by default. Monitor values refresh at about 5 Hz while visible.
- Synthetic tests compare raw motion at 50, 100 and 200 Hz with a 0.002 g cross-rate RMS tolerance. They also cover irregular sampling, impact, tilt, coverage and invalid-window recovery.

## MQTT

In **Settings → MQTT**, enable publication, enter the broker, select TCP or TLS, and tap **Connect**. TLS uses the device trust store. Use distinct client and node IDs for every device. The phone node defaults to `iphone6s-01`. Broker credentials are saved to Keychain when you connect. **Publish location** is off by default and takes effect independently of the phone's location acquisition setting. Turning it off discards queued position messages.

The app uses the TCP product of CocoaMQTT 2.4.2 over MQTT 3.1.1. CocoaMQTT's TCP product links MqttCocoaAsyncSocket. Its package also declares Starscream for a separate WebSocket product. The app links the TCP product only.

Every MQTT v1 JSON payload uses `source: "ios"` including metadata, HEALTH, status and the registered offline will. Install the new build and reconnect during the [coordinated cutover](../common/mqtt-v1-cutover.md). The app has no persistent telemetry outbox.

One MOT record is created for each finalized window while publication is enabled. An interrupted window may finalize early with `valid: false`, null measurements and a quality reason. No windows are manufactured for suspended time. The app publishes pressure every five seconds when it has a fresh reading, position on newly accepted fixes when allowed, and health every ten seconds during acquisition while connected. These are the default intervals. The telemetry contract and fixture commands are in [the shared MQTT notes](../common/README.md).

The app queues up to 128 records in RAM by default and expires records older than 60 seconds, measured against monotonic time. Retries preserve the original message, timestamp and sequence. QoS 1 acknowledgements and QoS 0 sends are counted independently. A successful QoS 0 send indicates submission to the socket. Health, retained status and retained metadata reflect current state when the broker reconnects. In foreground-only mode, backgrounding ends acquisition and clears the MQTT queue. Returning to the foreground reconnects MQTT if requested. Start acquisition again to open a new sensor session.

## iPhone 6s validation checklist

1. Install the workflow artifact on the iPhone 6s running iOS 15.5. Open all three tabs in light and dark appearance. Confirm the build number matches the Actions run.
2. Start in Raw accelerometer mode on a level, rigid surface. In Diagnostics, check the measured accelerometer and gyro rates against their requested values and record any estimated missed samples. Confirm low stationary RMS and roll and pitch near zero after settling.
3. Tap the surface once and check the peak and impact indicator. Wobble it for several seconds and then let it settle. Check that sustained vibration needs three high-RMS windows to trigger and five low-RMS windows to clear with the default settings.
4. Try a controlled tilt, then repeat the stationary, tap, and wobble tests in Core Motion mode. Check that the session ID changes when switching mode. For the ADXL345 comparison, mount both devices to the same rigid surface, align their axes, and record their orientation before comparing readings.
5. Confirm pressure in hPa and battery percentage. Plug the phone in and allow up to 30 seconds for the charging state to refresh.
6. Test location outdoors in Balanced mode. Check the initial fix, horizontal accuracy, and increasing fix age. Tap **Refresh location**, then try Portable mode and verify a new request after 60 seconds. Confirm the motion session ID stays the same when changing location mode. Try Startup only, Continuous, and Disabled. Deny location access and verify motion continues. Repeat with Motion & Fitness access denied and check the pressure status.
7. Stop acquisition and confirm live readings clear. Start again, send the app to the background, and reopen it. Confirm acquisition is stopped and the screen auto-lock preference only takes effect during active acquisition.

## Two-node MQTT acceptance

1. Start the existing Duo S gateway and run `python common/mqtt_subscriber.py BROKER --tls` from the repository root. For port 1883 on a plain TCP broker, omit `--tls`. For authenticated brokers pass `--username` and set `SLOPEWATCH_MQTT_PASSWORD` in the environment.
2. Connect the iPhone to the same broker and start acquisition. Confirm real MOT messages from `duo-s-01` and `iphone6s-01` reach that subscriber. The iPhone should produce roughly one new MOT sequence per second across tabs. Verify ENV and HEALTH. Enable location publication explicitly to test POS.
3. Disconnect the phone's Wi-Fi while staying on the Monitor tab. Verify motion continues and pending/expired counters behave as configured. Reconnect and confirm fresh eligible records are delivered with their original measurement times. Verify that the subscriber sees an offline status on **Disconnect** and receives current retained metadata on reconnect.
4. Compare an invalid MOT record from an acquisition interruption with a valid quiet window. The invalid record should have null motion measurements and a quality reason.

## Background monitoring experiment

On the iPhone 6s with iOS 15.5, choose **Continuous** under Location and enable **Allow background monitoring**. Start acquisition while the app is visible and grant When In Use location access. The existing location indicator applies during background use. The option starts off, and switching away from Continuous clears it. MQTT location publication remains a separate opt-in.

An eligible session keeps its MQTT connection policy, sequence, and detector state when the screen locks or another app opens. Sensor gaps still invalidate affected windows and reset detection persistence. Background HEALTH includes application state, location policy and pause state, and the age of the latest reported motion sample. Only measurements the app processed appear in telemetry. iOS may interrupt processing or suspend the app.

Run the reference subscriber on a separate device with its clock synchronized to the phone. From the repository root, capture its output with `python -u common/mqtt_subscriber.py BROKER --tls > iphone-background.jsonl`. Use the TCP or TLS options for your broker. Each line has an observer-side UTC `observed_at` timestamp and the original payload.

| Run | Duration | Configuration |
|---|---:|---|
| Foreground baseline | 10 min | Continuous, screen on |
| Locked | 10 min | Background monitoring on |
| Locked stationary | 60 min | Background monitoring on |
| Another app visible | 10 min | Background monitoring on |
| Locked negative control | 10 min | Continuous, background monitoring off |

Start a fresh acquisition session for each run. Record the build number, start and end times on the observer's clock, and the starting and ending battery readings. Disable **Keep screen awake** for locked runs. Introduce one deliberate tap at a recorded time during each run with active monitoring, then check for an impact near that time. Confirm that stopping the app or revoking permission releases background location and that the negative control stops acquisition.

Deduplicate MOT by node, session, and sequence. For the one-hour locked run, divide the number of unique valid MOT windows measured during the run by 3,600. Report arrival intervals, sequence gaps, p95 of `observed_at - measured_at`, the maximum sample and processing gaps from HEALTH, impact detection, and battery consumed. Report messages measured while locked and received after unlocking separately. The preliminary targets are at least 99% valid coverage, no sample gap over 100 ms, p95 delivery latency at most two seconds, and impact detection without intervention. Compare the IPA size in Actions with the last successful B.5.3 build.
