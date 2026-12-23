# SlopeWatch for Android

A standalone Kotlin sensor node for Android 8.0 or later. Default node `android-01` starts in stationary mode with MQTT and location off. The phone measures motion locally even without a network, pressure sensor or location permission. It does not issue hazard warnings.

## Install from GitHub Actions

1. Push the Android project, wrapper and [workflow](../.github/workflows/android.yml) together. In Actions choose **Build SlopeWatch Android** on the trusted branch. Run manually or let changes to Android, the workflow or common contracts trigger it.
2. Check the job summary for APK bytes and the verification step for the certificate fingerprint. Download **SlopeWatch-Android-debug**, extract the ZIP and transfer `app-debug.apk` to the phone. Open the APK with the file manager and allow installation from that source if prompted. Revoke that permission afterward. With USB debugging already configured, `adb install -r app-debug.apk` is another option.
3. Open **SlopeWatch**. Start a local session first. Allow notifications to see the ongoing timer and Stop action. Stop before editing settings. If permissions are denied, open the app to stop monitoring. A forced process termination ends the session. Reopen and explicitly start another one.

### Keep the signing certificate stable

Unsigned release distribution is outside this project. The fallback debug certificate is local to each runner. A different certificate requires uninstalling the old package, which erases local settings. For in-place updates use one dedicated test key from the first installation onward. Keep an encrypted backup outside this repository. Never use a production signing key for debug builds.

In PowerShell on a trusted machine, create a fresh key outside the checkout. Use the same password for the store and key.

```powershell
$key = Join-Path $HOME 'slopewatch-debug.jks'
keytool -genkeypair -keystore $key -storetype PKCS12 -alias slopewatch -keyalg RSA -keysize 3072 -validity 10000 -dname "CN=SlopeWatch Debug"
[Convert]::ToBase64String([IO.File]::ReadAllBytes($key)) | gh secret set ANDROID_DEBUG_STORE_B64
gh secret set ANDROID_DEBUG_STORE_PASSWORD
```

Run the last two commands in the GitHub repository with an authenticated GitHub CLI. Enter the store password at the prompt. Alternatively set both Actions repository secrets in GitHub settings. Base64 is only an encoding. Keep it confidential. Both secrets must be present together. Pull requests always use disposable signing. Restrict write access to trusted contributors because push and manual workflows can use repository secrets. The workflow places the decoded store in runner temporary storage only for assembly. Android also checks version codes. CI uses the workflow run number. Local builds default to 1.

## Windows build without Android Studio

Use a JDK 17 installation with `JAVA_HOME` and PATH set, plus the Android SDK command-line tools. From the checkout root, with the tools unpacked under `cmdline-tools/latest` in your SDK, run the following. Review the SDK license prompt.

```powershell
$env:ANDROID_HOME = Join-Path $env:LOCALAPPDATA 'Android\Sdk'
& "$env:ANDROID_HOME\cmdline-tools\latest\bin\sdkmanager.bat" "platforms;android-36" "build-tools;35.0.0"
python -B common/mqtt_subscriber.py --fixtures
python -B -m unittest discover -s common/tests -v
Set-Location androidnode
.\gradlew.bat testDebugUnitTest lintDebug assembleDebug
& "$env:ANDROID_HOME\build-tools\35.0.0\apksigner.bat" verify --print-certs app/build/outputs/apk/debug/app-debug.apk
```

The shared checks require Python 3.11+ and GCC or Clang. The first Gradle build downloads dependencies. Gradle 8.13 uses a pinned distribution checksum, Android Gradle Plugin 8.13.2 and Kotlin 2.2.21. Linux users can run `bash gradlew` with the same tasks. Reports are under `app/build/reports`. The local JVM tests load the repository's MQTT fixtures directly. No phone or live broker is needed. For local signing continuity the build also reads `SW_STORE` (absolute keystore path) and `SW_PASSWORD` from the environment.

## Operating the node

- Set a unique node ID for each phone. Select stationary only for a fixed mounting. Set portable during transport. The backend separately assigns site membership and roles. The ESP32 has its own node ID.
- Set the broker DNS name without a scheme, TLS port (default 8883), username and password. TLS and hostname verification are mandatory. Use a certificate trusted by Android and matching the configured host. The prefix defaults to `slopewatch/v1/nodes`. Custom prefixes require matching subscriptions and broker permissions. Blank host keeps readings local. Saved passwords use AES-GCM with an Android Keystore key. Changing host, port or username clears the prior password unless replaced.
- **Start monitoring** begins a new session. Android Views are built in Kotlin to keep this small single-Activity interface free of extra runtime UI frameworks. The dashboard reads snapshots at most four times per second. The service handles sensors on a HandlerThread. The separate network worker can wait for acknowledgements without blocking motion. The icon is copied from the iOS asset set.
- The accelerometer requests 100 Hz by default. Select 50 Hz if the delivered rate consistently falls below 80 Hz. The advertised minimum delay caps the request on slower hardware. Effective rates can still be lower. The processor uses event timestamps, converts m/s² to g, estimates gravity with a 0.5 Hz time-adjusted filter and integrates squared dynamic magnitude over one-second windows. Face-up gravity is +Z on Android, equivalent to negating iOS gravity. Gyro reports rate only.
- Coverage below 80%, gaps over 100 ms and timestamp reversals invalidate a window. A long interruption yields one partial window without invented samples. A valid peak ≥0.10 g counts one impact. Three qualifying RMS windows ≥0.025 g activate vibration and count one onset. Five windows ≤0.012 g release it. Invalid windows reset persistence and keep the last state and totals. Session counters survive MQTT outages.
- Pressure is hPa. Light is lux. Ambient temperature and humidity come only from dedicated sensors. The dashboard shows the age of each reading. Battery is polled every ten seconds. Inventory lists reported hardware, including sensors the app does not activate.
- Location starts disabled. Choose a minimum update interval of 1, 5 or 15 minutes or continuous (one second requested). Native providers can deliver later, especially with approximate access. Choose **Publish location to MQTT** separately. Only new fixes with accuracy and age ≤30 s are published. Position timestamps use the original fix. Re-enable a missing provider or grant permission and restart the session to retry. Android may terminate an app after permissions change.

### Screen-off operation

The service starts only from the visible Activity. Its [specialUse declaration](https://developer.android.com/develop/background-work/services/fgs/service-types) describes ongoing ground vibration analysis. Location service type is added only for enabled, permitted location with an available provider. No background location, high-rate sensor permission, boot start or automatic battery exemption is requested. A foreground service alone cannot keep a non-wakeup accelerometer sampling during suspend. The CPU wake lock defaults on for the monitoring session and is released on stop. Disable it to compare power draw and missed windows. It does not guarantee network readiness or prevent vendor process termination.

On HyperOS, test default settings first. If locking the screen suspends delivery or stops acquisition, look for **Settings → Battery → SlopeWatch → No restrictions** or the equivalent per-app battery saver option. Menu names vary by build. Compare valid windows, processing gaps, MQTT drops and battery drain before and after. [Xiaomi describes background network restrictions](https://www.mi.com/sg/support/faq/details/KA-538010/) on related firmware. No Redmi-specific behavior is assumed.

## MQTT and server boundary

Use the [shared contract](../common/mqtt-v1.md). All Android messages, including metadata, status and the offline will, carry `source=android`. Direct telemetry includes boot-relative uptime, UTC capture time, deployment mode, one UUID per session and a single sequence across kinds. MOT uses phone validity, quality, nullable angles and event indicators. Raw SSP error flags have no phone equivalent. One completed window creates one packet when MQTT is configured. QoS 1 can deliver duplicates.

Metadata and online/offline status are retained at QoS 1. Unexpected loss uses the broker will. MOT, ENV, POS and HEALTH are non-retained QoS 1. The RAM queue holds 128 records including one reserved inflight slot. It expires waiting records older than 60 seconds, evicts the oldest waiting item at capacity and retries the same serialized identity after failure. Backoff doubles from one to 60 seconds. Stop or process death discards remaining records. HEALTH samples connected sessions every ten seconds. Submitted counts attempts, acknowledged counts successful PUBACKs, pending includes inflight, dropped combines capacity drops and expiry. Retained controls are excluded.

The phone advertises successfully registered environmental sensors. ENV can contain any available subset of `light_lux`, `pressure_hpa`, `temperature_c` and `humidity_percent`. About every five seconds the phone sends the newest unreported reading for each channel. Readings captured in the same millisecond share a packet. Different capture times produce separate packets with their own `source_uptime_ms` and `measured_at`. The phone omits optional field ages because it timestamps each packet at capture. A quiet on-change sensor produces no repeated observations. Unsupported channels, invalid values and empty snapshots are omitted.

HEALTH carries diagnostics only. On nodes with environmental sensors, `environment_stale` is true until a valid reading arrives and whenever all registered channels have gone more than five seconds without a valid reading. This can happen under constant illumination on a light-only phone. Only phones with pressure report `last_pressure_age_s`. A motion-only node omits ENV and both environmental diagnostics.

The updated [Go decoder](../server/decode.go) accepts Android and sparse ENV. Older server builds can reject Android metadata and pressure-free ENV or classify direct readings as iOS. Use the [publisher cutover checklist](../common/mqtt-v1-cutover.md) before deployment. Configure the phone and ESP32 as separate nodes with their actual sources and site roles.

## Redmi acceptance checklist

Record firmware build, battery mode, actual sensor inventory, deployment and session ID. No physical results are implied by JVM tests.

| Check | Expected observation |
|---|---|
| Install, launch and update | Opens without a crash. A second build with the same certificate installs over it. |
| Local monitoring | Motion continues with location disabled, permission denied, no barometer and no MQTT. Record stationary RMS and effective rate, preferably 50–100 Hz. |
| Motion | Compare flat and tilted orientations. Check isolated impacts, sustained vibration, release and totals across rotation. |
| Screen off | Lock for 30 minutes and repeat for 60 minutes. Aim for valid windows divided by elapsed seconds ≥95%. Include time with missing windows in the denominator. Record battery change. |
| Broker outage | Interrupt Wi-Fi. Confirm acquisition continues, queue stays bounded and expiry is visible. Restore Wi-Fi and check original timestamps, retries and ACK counts. |
| Privacy | Confirm no POS before publication consent. Compare approximate and precise permission, fix age, original timestamp and disabled provider behavior. |
| Stop and restart | Stop from notification and app. Verify acquisition stops, retained offline status appears, and restart creates a new session with zero counts. |
| Server | Confirm Android identity, stationary eligibility and portable exclusion. On a light-only device vary illumination and verify light history advances through ENV. Check that HEALTH contains no environmental measurements. |
