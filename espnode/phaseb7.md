# Phase B.7 — Standalone ESP32 Environmental Node and Browser-Based Commissioning

You are working on YALMP (Yet Another Landslide Monitoring Project), with
the user-facing name SlopeWatch.

Repository: https://github.com/phanhoang1366/yalmp

Implement a standalone ESP32 environmental monitoring node, including
firmware, USB provisioning, browser-based firmware installation and
automated GitHub Pages deployment.

The intended deployment experience is:

1. Open the SlopeWatch provisioner in a browser.
2. Connect an ESP32 development board through USB.
3. Select the serial port.
4. Install the latest compatible firmware directly from GitHub Pages.
5. Configure Wi-Fi, MQTT and sensors.
6. Save configuration and reboot.
7. Observe the new node on the existing SlopeWatch dashboard.

The deployment machine runs Windows 11. Normal commissioning must not
require ESP-IDF, PlatformIO, Arduino IDE, Python, Node.js or manual
firmware downloads.

## 1. Existing project and architecture

Inspect the repository before implementation, particularly:

- Root AGENTS.md and README.md.
- Shared contracts, fixtures and protocol documentation under common/.
- Existing STM32 environmental acquisition.
- landslided/ MQTT serialization and sensor validity conventions.
- iosnode/ and androidnode/ where available.
- server/ decoding, capability discovery, calibration and assessment.
- Existing GitHub Actions workflows.

The current architecture consists of:

- STM32F411 running FreeRTOS and publishing SSP v1 over UART.
- Milk-V Duo S running a Python MQTT gateway.
- Native iOS and Android sensor nodes.
- A Go backend with SQLite and a TypeScript dashboard.
- A self-hosted Mosquitto broker supporting authenticated MQTT over TLS.

The ESP32 communicates directly with the MQTT broker.

It will participate in a second experimental monitoring site alongside
an Android smartphone responsible for motion and position measurements.

Do not implement SSP v1, require a gateway or duplicate server-side
assessment logic.

## 2. Hardware

The physical target is an ESP32-S3-N16R8 development board,
potentially a third-party clone.

Expected hardware:

- ESP32-S3 dual-core Xtensa LX7.
- 16 MB Quad SPI flash.
- 8 MB Octal SPI PSRAM.
- Native USB Serial/JTAG capability.
- DHT11 temperature and humidity sensor.
- MH-RD analog rain sensor.
- Capacitive soil moisture sensor V1.2.

Use esp32s3 as the ESP-IDF build target throughout development
and GitHub Actions.

Provisional GPIO assignments:

| Component | GPIO |
|---|---:|
| DHT11 DATA | GPIO4 |
| MH-RD AO | GPIO5 (ADC1_CH4) |
| Soil moisture AO | GPIO6 (ADC1_CH5) |

Reserve GPIO19 and GPIO20 for native USB.
Reserve GPIO35–37 for Octal PSRAM.
Avoid conflicts with boot strapping, flash and console pins.

Verify target-specific pin restrictions and document wiring.

Configure the expected flash and PSRAM correctly. Avoid making
PSRAM essential for basic environmental acquisition or MQTT.
Report detected memory capacities through startup diagnostics.

Account for third-party board variations, including differences
in USB-UART bridges, native USB connections and automatic reset
circuitry.

Prefer USB-UART through the onboard bridge as the initial
provisioning transport where available. Evaluate native USB
Serial/JTAG support as an alternative.

Ensure the browser provisioner and generated firmware manifest
explicitly support ESP32-S3 and reject incompatible targets.

Do not use classic ESP32 flash offsets, ADC mappings or memory
configuration assumptions.

All existing credential-independent firmware, Web Serial
provisioning and GitHub Pages deployment requirements remain.

## 3. Technology and repository structure

Create a self-contained project under espnode/.

Suggested structure:

```text
espnode/
├── CMakeLists.txt
├── sdkconfig.defaults
├── main/
│   ├── CMakeLists.txt
│   ├── Kconfig.projbuild
│   ├── app_main.c
│   ├── environment.c
│   ├── environment.h
│   ├── connectivity.c
│   ├── connectivity.h
│   ├── telemetry.c
│   ├── telemetry.h
│   ├── config.c
│   ├── config.h
│   ├── provision.c
│   └── provision.h
├── components/
├── provisioner/
│   ├── src/
│   │   ├── main.ts
│   │   ├── serial.ts
│   │   ├── protocol.ts
│   │   ├── flash.ts
│   │   └── styles.css
│   ├── index.html
│   ├── package.json
│   ├── package-lock.json
│   └── vite.config.ts
├── test/
├── docs/
└── README.md
```

Adapt this structure to actual implementation needs.

Firmware preferences:

- C.
- Pinned, supported stable ESP-IDF release.
- ESP-IDF FreeRTOS.
- Native ESP-IDF Wi-Fi and SNTP APIs.
- Supported Espressif MQTT component.
- ESP-IDF NVS.
- Lightweight JSON serialization.

Provisioner preferences:

- Vanilla TypeScript.
- HTML and CSS.
- Vite.
- Web Serial API.
- Espressif esptool-js.

Avoid Arduino dependencies, unnecessary frameworks, cloud provisioning
services and excessive abstraction.

Pin compatible dependencies and commit relevant lockfiles.

## 4. Environmental acquisition

### 4.1. DHT11

Implement temperature and relative humidity acquisition.

Requirements:

- Default sampling interval of five seconds.
- Configurable GPIO.
- Correct DHT11 timing and encoding.
- Checksum verification.
- Bounded acquisition timeouts.
- Automatic recovery after sensor disconnection.
- Appropriate validity tracking.
- Read attempts, successful reads, checksum errors and timeout counters.

Use a maintained compatible driver or implement a reliable driver using
appropriate ESP-IDF peripherals.

Avoid long critical sections and interference with Wi-Fi and FreeRTOS.

Do not assume DHT11 and DHT22 encoding are identical.

### 4.2. MH-RD and capacitive soil moisture

Implement both analog sensors as first-class supported hardware.

Requirements:

- Enable all three sensors in the intended deployment configuration.
- Allow independent sensor enable/disable through provisioning.
- Prefer ADC1 channels compatible with Wi-Fi operation.
- Use the appropriate ESP-IDF ADC oneshot driver.
- Default to 12-bit raw acquisition where supported.
- Configure attenuation appropriately.
- Use bounded multisampling or median filtering.
- Report raw ADC counts using the shared ENV contract.
- Preserve independent acquisition validity and error counters.
- Handle ADC driver failures gracefully.
- Document ADC saturation and usable measurement ranges.

Do not assume that a floating analog input can reliably identify a
disconnected sensor.

Document safe sensor supply and signal voltages, common ground,
DHT11 pull-up requirements and any necessary voltage dividers.

In particular, verify that the MH-RD analog output cannot exceed the
selected ESP32 input limits.

### 4.3. Calibration

Calibration belongs to the existing Go server.

Do not convert rain or soil ADC readings into percentages in firmware.

Do not reuse STM32 calibration endpoints. The ESP32 requires its own
physical calibration profile because ADC characteristics differ.

Ensure raw readings are available through MQTT and the provisioning
utility's local diagnostics.

## 5. Firmware architecture

Suggested responsibilities:

| Responsibility | Implementation |
|---|---|
| Environmental acquisition | Periodic FreeRTOS task |
| Telemetry | Bounded worker or publisher task |
| Wi-Fi | ESP-IDF event handlers |
| MQTT | MQTT client events |
| Configuration | NVS-backed configuration |
| Provisioning | USB serial command handler |
| Health | Periodic diagnostics |

Avoid a separate task for every sensor.

Requirements:

- Acquisition continues during network failures.
- No blocking MQTT operations in the sensor acquisition path.
- Bounded queues and memory consumption.
- Synchronized sensor snapshots.
- Appropriate task priorities and stack allocations.
- Watchdog-compatible operation.
- Stack high-water mark diagnostics where practical.
- Avoid excessive heap allocation and flash writes.
- Avoid unnecessary busy waiting.

The firmware should remain operational with any supported subset of
enabled sensors.

## 6. Wi-Fi and time synchronization

Implement Wi-Fi station mode with:

- Configurable network credentials.
- Automatic reconnection.
- Bounded retry backoff.
- Connection and disconnection diagnostics.
- RSSI reporting.
- SNTP synchronization.
- Monotonic source uptime.

Respect the existing MQTT timestamp contract.

Do not fabricate UTC timestamps before successful synchronization.

Document startup behavior, clock corrections and handling of
measurements acquired before wall-clock synchronization.

Preserve TLS certificate and hostname verification.

Never disable TLS verification to work around clock synchronization
problems.

## 7. MQTT v1 interoperability

Default node identifier:

```text
esp32-01
```

Make it configurable through runtime provisioning.

IMPORTANT: The project has adopted a mandatory publisher identity
revision of MQTT v1.

Include:

```json
"source": "esp32"
```

in every applicable JSON message, including telemetry, diagnostics,
metadata, availability and Last Will payloads.

This requirement takes precedence over older implementations that infer
publisher identity.

Keep schema_version = 1.

Do not impersonate gateway, iOS or Android publishers.

Inspect the latest shared contracts and preserve their actual field
names, topic hierarchy, QoS, retained-message behavior, validity flags,
units and identity conventions.

Publish:

| Message | Default frequency |
|---|---|
| ENV | Every 5 seconds |
| HEALTH | Every 10 seconds |
| Metadata | On connection and configuration changes |
| Availability | According to the shared contract |

Do not publish MOT or POS without corresponding sensor capabilities.

An illustrative ENV data object is:

```json
{
  "temperature_c": 24,
  "humidity_pct": 71,
  "rain_raw": 3850,
  "soil_raw": 2700
}
```

Use the actual contract rather than assuming the example is exhaustive.

Preserve applicable envelope fields:

- schema_version
- node_id
- source
- message_type where required
- sequence
- session_id
- deployment_mode where applicable
- measured_at
- source_uptime_ms
- data

Generate a new session identifier on boot and preserve session identity
through ordinary MQTT reconnects.

Do not fabricate gateway-specific fields such as gateway_session_id,
mcu_uptime_ms or received_at.

### Transport reliability

Implement:

- MQTT over TLS.
- CA and hostname verification.
- Configurable broker address and port.
- Authentication.
- Last Will and Testament.
- Automatic reconnection.
- Metadata republication.
- Bounded in-memory publication buffering.
- Configurable queue capacity and maximum record age.
- Preservation of measurement timestamps during retries.

Track:

- Submitted messages.
- Acknowledged messages where applicable.
- Pending messages.
- Queue capacity drops.
- Expired messages.
- Reconnects.
- Publication failures.

Account for buffering already performed by the MQTT client.

Avoid duplicate application-level retry mechanisms and unbounded
memory consumption.

Persistent telemetry storage is outside this milestone. Document
potential data loss across power failures.

## 8. Capabilities and sensor validity

Advertise genuine configured capabilities.

The initial intended capability set is conceptually:

```json
{
  "temperature": true,
  "humidity": true,
  "rain": true,
  "soil": true,
  "motion": false,
  "position": false,
  "pressure": false
}
```

Adapt the representation to the actual shared contract.

Distinguish:

- Unsupported sensor.
- Disabled sensor.
- Configured but unavailable sensor.
- Invalid acquisition.
- Valid acquisition.
- Stale measurement.

Do not silently remove a configured capability when acquisition fails.

Never substitute zero for missing measurements.

Ensure that an environmental-only node can participate in a monitoring
site alongside an independent motion-only Android node.

Report any remaining server-side compatibility problems separately.

## 9. Persistent runtime configuration

The firmware distributed through GitHub Actions and GitHub Pages must
be generic and contain no deployment credentials.

Use ESP-IDF NVS for persistent configuration.

Support:

- Node identifier.
- Wi-Fi SSID.
- Wi-Fi password.
- MQTT hostname.
- MQTT port.
- MQTT username.
- MQTT password.
- MQTT topic prefix.
- Environmental publication interval.
- Health publication interval.
- Individual sensor enable flags.
- Supported GPIO assignments where practical.

Use appropriate build-time defaults for hardware-specific settings.

Boot behavior:

1. Initialize persistent storage.
2. Load and validate configuration.
3. Enter provisioning mode when configuration is absent or invalid.
4. Otherwise initialize sensors, Wi-Fi, time synchronization and MQTT.

Provide an explicit physical mechanism for re-entering provisioning
mode after normal boot.

Do not automatically enter configuration mode merely because Wi-Fi or
MQTT is temporarily unavailable.

Requirements:

- Persist configuration across reboots.
- Validate before committing.
- Preserve existing configuration following invalid submissions.
- Handle interrupted configuration writes safely.
- Version stored configuration for future migrations.
- Support explicit configuration reset.
- Avoid unnecessary NVS writes.
- Never expose stored passwords through configuration inspection.
- Never log credentials.
- Document limitations of unencrypted NVS and physical device access.

Changing network credentials must not require firmware recompilation.

## 10. USB serial provisioning protocol

Implement a documented provisioning protocol over the existing USB
serial connection, using 115200 baud by default.

Prefer bounded newline-delimited JSON messages with an unambiguous
protocol prefix or equivalent framing.

Suggested operations:

| Operation | Purpose |
|---|---|
| hello | Identify device and protocol |
| device_info | Read chip and firmware details |
| get_config | Retrieve sanitized configuration |
| set_config | Validate proposed configuration |
| save | Commit configuration |
| sensor_read | Inspect sensor readings |
| status | Inspect connection and acquisition state |
| reboot | Restart device |
| factory_reset | Clear configuration with confirmation |

Include:

- Protocol version.
- Request identifiers.
- Structured responses and errors.
- Maximum input lengths.
- Bounded operation timeouts.
- Handling of partial and consecutive frames.
- Recovery from malformed messages.
- Protection against unauthorized configuration outside provisioning mode.

Ensure ordinary firmware logs cannot be mistaken for provisioning
responses.

Support preserving existing credentials when updating unrelated
configuration fields without revealing those credentials to the browser.

Do not implement an unrestricted command shell.

## 11. Browser-based commissioning utility

Implement a standalone static browser application under
espnode/provisioner/.

Target desktop Microsoft Edge and Google Chrome on Windows 11.

Use the Web Serial API and Espressif's esptool-js library.

The utility must work independently of the existing production
SlopeWatch dashboard and Azure backend.

### 11.1. Device

Provide:

- Connect and disconnect controls.
- Browser compatibility detection.
- Serial port selection.
- Connected chip identification where supported.
- Firmware version.
- Device identifier.
- Flash size.
- Provisioning state.

Handle unavailable devices, occupied ports and disconnected USB cables.

### 11.2. Firmware

Provide browser-based installation using firmware distributed alongside
the utility through GitHub Pages.

Display:

- Available firmware version.
- Git commit.
- Build date.
- Target chip family.
- Firmware size.
- Installed version where available.

Support:

- Factory installation.
- Application-only updates.
- Automatic retrieval of compatible firmware from the hosted manifest.
- SHA-256 integrity verification.
- Explicit chip compatibility checks.
- Progress reporting.
- Actionable failure messages.
- Manual local firmware selection as an advanced fallback.

Require explicit user action before flashing.

Require additional confirmation before operations that may overwrite
existing configuration.

Never automatically flash a connected device.

Detect incompatible application partition layouts before offering an
application-only update.

Handle serial reader/writer locks and device resets correctly when
switching between bootloader flashing, normal firmware communication
and diagnostics.

Document manual BOOT and RESET procedures for boards without functional
automatic reset circuitry.

### 11.3. Configuration

Provide a compact configuration form containing:

- Node identifier.
- Wi-Fi SSID and password.
- MQTT broker hostname and port.
- MQTT username and password.
- Topic prefix.
- Publication intervals.
- Sensor enable flags.
- Supported GPIO assignments.

Support:

- Reading sanitized current settings.
- Input validation.
- Saving configuration.
- Rebooting the device.
- Explicit factory reset.

Mask password inputs.

Never save credentials in localStorage, sessionStorage, URLs, analytics,
browser logs or exported diagnostics.

Never transmit device credentials over HTTP to GitHub Pages, the Azure
server or any third-party service.

Credentials should travel directly from the browser to the device over
the selected USB serial connection.

### 11.4. Diagnostics

Provide:

- Live serial monitor.
- Clear and pause output.
- Temperature and humidity.
- Raw rain and soil ADC readings.
- Sensor validity.
- Wi-Fi state and RSSI.
- MQTT connection state.
- Heap availability.
- Acquisition errors.

Allow sensor inspection before cloud connectivity is configured.

This interface should be useful during wiring verification and physical
calibration experiments.

### 11.5. UI requirements

Follow the design language of the existing SlopeWatch applications and
LLM_UI_SMELLS.md where available.

- Compact, practical interface.
- Native controls where appropriate.
- System fonts.
- Clear labels.
- Restrained teal accents.
- Light and dark mode.
- Accessible keyboard navigation.
- Actual device state and progress.
- No decorative animations or fabricated telemetry.
- No marketing copy or landing page.

Bundle JavaScript and CSS locally.

Avoid external CDNs, trackers, analytics and unnecessary runtime network
requests.

Provide useful instructions when Web Serial is unavailable.

## 12. GitHub Actions firmware builds

Create:

```text
.github/workflows/espnode.yml
```

Trigger appropriate build and test jobs on:

- Changes under espnode/.
- Relevant shared contracts and fixtures.
- Changes to the ESP32 workflow.
- Manual workflow_dispatch.

Use GitHub-hosted Ubuntu runners with pinned compatible ESP-IDF and
Node.js environments.

The workflow should:

1. Check out the repository.
2. Configure the ESP-IDF build environment.
3. Build the firmware.
4. Execute available automated tests.
5. Report firmware and static memory usage.
6. Build and test the TypeScript provisioner.
7. Generate firmware checksums and a machine-readable manifest.
8. Assemble the deployment bundle.
9. Upload downloadable artifacts.
10. Deploy successful eligible builds to GitHub Pages.

Produce a bundle resembling:

```text
SlopeWatch-ESP32/
├── firmware/
│   ├── manifest.json
│   └── <commit-sha>/
│       ├── factory.bin
│       ├── app.bin
│       ├── bootloader.bin
│       ├── partition-table.bin
│       └── SHA256SUMS
├── provisioner/
│   ├── index.html
│   └── assets/
└── README.md
```

The manifest should identify:

- Target chip.
- Firmware version.
- Build timestamp.
- Git commit.
- Flash offsets derived from actual build metadata.
- Partition layout or compatibility identifier.
- Image paths.
- Image sizes.
- SHA-256 checksums.
- Supported provisioning protocol version.

Produce separate installation paths for:

- Initial factory installation.
- Application-only updates preserving NVS where compatible.

Do not assume that reflashing a merged factory image preserves NVS.

Do not require Wi-Fi credentials, MQTT credentials or GitHub deployment
secrets to compile usable firmware.

## 13. GitHub Pages deployment

Deploy the browser provisioner and matching firmware binaries together
through GitHub Pages.

The intended public URL is:

https://phanhoang1366.github.io/yalmp/

Inspect existing Pages configuration before making changes. Avoid
overwriting unrelated hosted content.

Requirements:

- Build firmware and provisioner from the same commit.
- Use GitHub's official Pages deployment actions.
- Deploy only successful builds from the default branch or explicitly
  authorized manual deployments from the default branch.
- Never deploy pull request builds automatically.
- Restrict Pages deployment permissions to the deployment job.
- Configure deployment concurrency to avoid conflicting deployments.
- Support the /yalmp/ repository subpath.
- Preserve compatibility with custom domains.
- Use relative or correctly configured Vite asset paths.
- Keep firmware and provisioner on the same origin.
- Use commit-specific firmware paths.
- Handle cached or outdated manifests gracefully.
- Verify firmware integrity before flashing.
- Keep downloadable GitHub Actions artifacts as an alternative.

The published directory should resemble:

```text
dist/
├── index.html
├── assets/
│   ├── index.js
│   └── index.css
└── firmware/
    ├── manifest.json
    └── <commit-sha>/
        ├── factory.bin
        ├── app.bin
        └── ...
```

The user must be able to open the hosted application, connect an ESP32,
install firmware and configure it without manually downloading files.

Do not require GitHub authentication or REST API tokens from visitors.

Document the one-time repository configuration required to enable
GitHub Pages using GitHub Actions.

Do not publish credentials, private keys, local configuration or
sensitive build materials.

Document that the checksum protects against accidental corruption or
mismatched files and is not an independent firmware signature.

## 14. Testing

Implement automated tests where practical for:

- DHT11 decoding and checksum rejection.
- Environmental measurement serialization.
- Mandatory source identity.
- Shared MQTT contract compatibility.
- Missing and disabled sensors.
- Capability advertisement.
- Configuration validation and persistence.
- Serial protocol framing.
- Malformed and oversized provisioning messages.
- Credential redaction.
- Queue expiration and saturation.
- Session and sequence behavior.
- Clock synchronization failure.
- Firmware manifest parsing.
- Firmware integrity verification.
- Chip and partition compatibility checks.
- Browser serial communication using mocked transports.

Physical acceptance tests:

| Experiment | Expected behavior |
|---|---|
| Unconfigured ESP32 | Enters provisioning mode |
| Browser factory installation | Bootable firmware |
| USB configuration | Settings validated and saved |
| Power cycle | Configuration persists |
| Invalid configuration | Previous settings preserved |
| Wi-Fi credentials changed | No recompilation |
| Application-only update | NVS preserved |
| Incorrect target selected | Flashing prevented |
| USB disconnected during provisioning | Recoverable state |
| DHT11 disconnected | ADC acquisition continues |
| Wi-Fi and ADC active simultaneously | Valid analog acquisition |
| MH-RD wetted | Observable ADC response |
| Soil probe wetted | Observable ADC response |
| Sensor disabled | Updated capabilities |
| Wi-Fi interrupted | Acquisition continues |
| MQTT restored | Publication resumes |
| Factory reset | Stored credentials removed |
| Cloud connection | Independent node appears in SlopeWatch |

Automated tests must not require physical hardware or production
credentials.

Physical validation will be performed separately. Clearly distinguish
automatically verified behavior from hardware-dependent acceptance tests.

## 15. Implementation milestones

Implement in independently verifiable increments.

| Milestone | Deliverable |
|---|---|
| B.7.0 | ESP-IDF project and credential-independent CI firmware |
| B.7.1 | DHT11, MH-RD and soil ADC acquisition |
| B.7.2 | Persistent configuration and USB provisioning protocol |
| B.7.3 | Web Serial configuration and diagnostic interface |
| B.7.4 | Wi-Fi, SNTP and MQTT over TLS |
| B.7.5 | Browser firmware installation and update support |
| B.7.6 | GitHub Pages deployment and automatic firmware retrieval |
| B.7.7 | Reliability testing and documentation |

Prioritize producing a usable firmware image and USB configuration
interface early.

Continue with subsequent milestones without requiring confirmation
between them unless a genuine technical blocker is encountered.

## 16. Scope boundaries

- Keep implementation under espnode/ and its GitHub Actions workflow.
- Avoid modifications to existing STM32, gateway, iOS, Android and
  server implementations.
- Reuse shared contracts and fixtures.
- Document incompatible shared contract assumptions separately.
- Do not implement motion processing.
- Do not implement local landslide warning logic.
- Do not implement OTA updates.
- Do not implement captive portal or Bluetooth provisioning.
- Do not introduce unnecessary persistent telemetry storage.
- Defer deep sleep and advanced power optimization.
- Do not embed production credentials.
- Do not require a production server to commission the device.
- Do not add additional root-level component directories.

## 17. Deliverables

- Complete ESP-IDF firmware.
- Configurable environmental acquisition.
- Persistent runtime configuration.
- Documented USB provisioning protocol.
- Standalone browser commissioning utility.
- Firmware manifest and installation bundles.
- GitHub Actions build and test automation.
- GitHub Pages deployment workflow.
- Wiring documentation, including a pin assignment table.
- Windows 11 commissioning instructions.
- Firmware update and configuration recovery instructions.
- Automated tests.
- Physical acceptance checklist.

Before implementation, challenge this brief against the current
repository and available ESP-IDF and browser APIs.

Pay particular attention to:

- Actual ESP32 target compatibility.
- ADC voltage range and Wi-Fi coexistence.
- DHT11 acquisition reliability.
- MQTT v1 interoperability.
- Browser serial port ownership.
- Bootloader reset behavior.
- Firmware partition layout and NVS preservation.
- Credential handling.
- GitHub Pages deployment paths and workflow permissions.

Identify unnecessary complexity and recommend adjustments where
appropriate. Proceed with compatible implementation work.

Report completed milestones, architectural decisions, test results,
firmware size, static RAM usage, provisioner bundle size, deployment
instructions and outstanding physical verification requirements.