# SlopeWatch iOS

SlopeWatch is a foreground sensor monitor for iPhone. The project targets iOS 15.0 in Swift 5 language mode and uses XcodeGen to generate the project from `project.yml`.

## Build from Windows

Commit and push the iOS source and workflow to GitHub. Changes under `iosnode/` trigger **Build SlopeWatch iOS** on pushes and pull requests. To trigger it manually, use **Actions → Build SlopeWatch iOS → Run workflow** once the workflow is on the default branch.

The workflow selects Xcode 16.4 on `macos-15`, runs the launch and motion tests on the iOS 18.5 iPhone SE simulator, and verifies that the packaged iPhone app is arm64 with a minimum OS of 15.0. Download **SlopeWatch-iOS-unsigned** from the successful run and extract `SlopeWatch.ipa`. Failed jobs upload logs and any available simulator test results. **Diagnostics** shows the app version and the GitHub Actions run number as its build identifier.

The bundle ID defaults to `org.slopewatch.iosnode`. Set `SLOPEWATCH_BUNDLE_ID` in `project.yml` or override that build setting in Xcode.

## Measurement behavior

- Motion requests 100 Hz by default. In Core Motion mode, the gyro requests 50 Hz by default. Either can be set to 50 or 100 Hz. Raw mode uses the accelerometer alone for motion. Diagnostics uses delivered sample timestamps to report effective rates. Estimated missed samples are inferred from intervals relative to the request and can also reflect a hardware rate below the request.
- Raw mode estimates gravity with a 0.5 Hz low-pass filter using each sample's elapsed time. Core Motion mode uses the system gravity and user acceleration directly. Both modes use one-second windows and time-weighted RMS. Roll and pitch use the phone's device axes and the opposite of the reported gravity vector, with a face-up phone reading near zero on both axes.
- A gap over 100 ms, a repeated or reversed timestamp, or coverage below 80% invalidates the affected window by default. Gaps and invalid timestamps reset the gravity filter. All invalid windows reset the persistence timers and preserve the last known vibration state. The default impact threshold is 0.10 g. Sustained vibration triggers at 0.025 g for three valid seconds and releases at 0.012 g for five valid seconds.
- Pressure is shown in hPa. The default Balanced location mode requests a fix at startup and every five minutes. Settings also offers Disabled, Startup only, Portable (60 seconds), Power saving (15 minutes), and Continuous. **Refresh location** starts an immediate one-shot request and resets the interval. A failed one-shot request retries once after 10 seconds. A fix must satisfy the freshness limit to be accepted. The last accepted fix stays visible with its original timestamp, age, accuracy, and a stale indicator once it exceeds that limit. Battery values are polled about every 30 seconds.
- Start opens a fresh acquisition session, as do changes to motion or deployment settings while sampling. Changing location settings takes effect independently. Stop or backgrounding ends the session and cancels location activity. The screen can be kept awake during active acquisition. Monitor values refresh at about 5 Hz.
- Synthetic tests compare raw motion at 50, 100 and 200 Hz with a 0.002 g cross-rate RMS tolerance. They also cover irregular sampling, impact, tilt, coverage and invalid-window recovery.

## iPhone 6s validation checklist

1. Install the workflow artifact on the iPhone 6s running iOS 15.5. Open all three tabs in light and dark appearance. Confirm the build number matches the Actions run.
2. Start in Raw accelerometer mode on a level, rigid surface. In Diagnostics, check the measured accelerometer and gyro rates against their requested values and record any estimated missed samples. Confirm low stationary RMS and roll and pitch near zero after settling.
3. Tap the surface once and check the peak and impact indicator. Wobble it for several seconds and then let it settle. Check that sustained vibration needs three high-RMS windows to trigger and five low-RMS windows to clear with the default settings.
4. Try a controlled tilt, then repeat the stationary, tap, and wobble tests in Core Motion mode. Check that the session ID changes when switching mode. For the ADXL345 comparison, mount both devices to the same rigid surface, align their axes, and record their orientation before comparing readings.
5. Confirm pressure in hPa and battery percentage. Plug the phone in and allow up to 30 seconds for the charging state to refresh.
6. Test location outdoors in Balanced mode. Check the initial fix, horizontal accuracy, and increasing fix age. Tap **Refresh location**, then try Portable mode and verify a new request after 60 seconds. Confirm the motion session ID stays the same when changing location mode. Try Startup only, Continuous, and Disabled. Deny location access and verify motion continues. Repeat with Motion & Fitness access denied and check the pressure status.
7. Stop acquisition and confirm live readings clear. Start again, send the app to the background, and reopen it. Confirm acquisition is stopped and the screen auto-lock preference only takes effect during active acquisition.
