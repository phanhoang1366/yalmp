# SlopeWatch ESP32-S3 environmental node

This standalone station sends MQTT v1 directly to Mosquitto. The browser installs the firmware and sends settings over the USB-UART bridge. After setup the board only needs power, Wi-Fi, time service and broker access.

## Commission on Windows 11

1. Check the N16R8 module marking and [wiring](docs/wiring.md). Leave analog outputs disconnected until measured. Use the **UART** USB-C port and a data cable. Verify the COM port in Device Manager by unplugging and reconnecting. Some clones need the bridge vendor's Windows driver. Close other serial tools.
2. Once Pages is enabled, open [SlopeWatch setup](https://phanhoang1366.github.io/yalmp/) in desktop Edge or Chrome over HTTPS. Check the origin before entering credentials. Click **Connect USB** and select that port. A blank board has no SlopeWatch response.
3. Click **Check board for installation**. This resets the board into its bootloader. On first use review the release, choose **Factory install** and confirm loss of saved settings. Keep the cable and browser connected until the board restarts. Existing compatible boards can use **Update application** instead. Nothing flashes on connection.
4. Confirm ESP32-S3, 16 MB flash and normally 8 MB PSRAM. Check the sensor readings before entering credentials. A failed DHT11 read should leave both ADC channels usable. Floating ADC pins can still report numbers.
5. Choose a unique node ID (default `esp32-01`). Enter a 2.4 GHz WPA2-Personal network, the broker's public DNS hostname without a scheme, TLS port (default 8883), and a dedicated MQTT account authorized for that node. Keep `slopewatch/v1/nodes` unless the server uses another prefix. Check enabled sensors and pins. Click **Save and reboot**.
6. Verify Wi-Fi, clock sync, MQTT and the dashboard entry. Allow DNS and outbound NTP to `pool.ntp.org`. Check the broker's certificate chain, DNS name, ACLs and the device time if TLS fails. Check **Connection and acquisition counters** for disconnect reasons, failed reads, queue pressure and acknowledgements.
7. To edit a running station, press and hold BOOT for three seconds **after startup**, then release. The settings window lasts five minutes. This does not erase anything. Leave passwords blank to keep them on unchanged connections. Re-enter the Wi-Fi password for a changed SSID and the MQTT password for a changed host, port or username. **Factory reset** requires confirmation, clears the application settings and restarts in provisioning mode.

## Update and recovery

During diagnostics, **Disconnect** closes USB serial. A powered station should keep publishing. The page requests inactive DTR and RTS on open and before close. Some USB drivers change those lines themselves, so opening PuTTY can also reset the chip. Check for new readings on the server before opening another terminal.

If reporting stops, close all serial tools, leave BOOT released and tap RESET/EN once. This preserves settings. If you see `ESP-ROM:esp32s3`, check the following `rst:` and `boot:` values. `SPI_FAST_FLASH_BOOT` means normal flash boot. `DOWNLOAD` indicates the ROM is waiting for a flash tool. See [Espressif's boot mode guide](https://docs.espressif.com/projects/esptool/en/latest/esp32s3/advanced-topics/boot-mode-selection.html).

The browser checks the ROM chip type and detected flash capacity. For an application update it reads the installed partition table, compares the full table SHA-256 with the release and checks the single factory application offset and capacity. It repeats the check at write time. An unknown layout blocks application updates. **Exit bootloader** returns to normal operation without writing. Factory installation overwrites the region from the bootloader through the application, including NVS.

If automatic bootloader entry fails, hold BOOT, tap RESET/EN, release BOOT and retry the board check. After writing, tap RESET with BOOT released if necessary. If opening the bridge resets the chip, try the manual sequence while the browser attempts connection. Reconnect after a cable pull. If the application cannot boot after an interrupted write, try a compatible application update via the ROM bootloader first. A factory installation requires reconfiguration. There is a single app slot and no OTA or rollback.

A missing or mismatched release can result from a cached page. Reload, then check the version and commit. Alternatively extract the **SlopeWatch-ESP32** Actions artifact. In **Local firmware**, select `manifest.json` and exactly one matching `app.bin` or `factory.bin` together (copy the selected binary next to the manifest first). Use only a trusted artifact. SHA-256 checks for corruption or mixed releases. Anyone who can replace both the manifest and images can replace those hashes.

## Operations

- [Wiring and measurement limits](docs/wiring.md)
- [USB protocol, persistence and MQTT behavior](docs/protocol.md)
- [Physical acceptance checklist](docs/acceptance.md)

The [shared v1 contract](../common/mqtt-v1.md) and [analog fixture](../common/fixtures/mqtt/esp32_environment_analog.json) agree with the Go decoder. Use `humidity_percent`, `air_temperature`, `relative_humidity`, `surface_wetness` and `soil_moisture` as applicable. The illustrative field aliases in the phase brief are unused. No shared schema changes are needed.

The dashboard can discover a reporting node before site assignment. For assessment configure [site membership](../server/assessment.md) for the ESP32 and the independent motion node, and [separate calibration revisions](../server/calibration.md) for the installed ESP32 probes and dividers. The server requires profiles for the analog channels to contribute. Match any modified reporting intervals to [SW_INTERVALS](../server/timing.md). Retire stale retained controls on the **old** topic when changing identity or prefix.

## Publish with GitHub Actions

Check that this repository's Pages site is available for the provisioner. Publishing replaces the site's contents. In **Settings → Pages → Build and deployment**, select **GitHub Actions** and allow deployments from the default branch in the `github-pages` environment. See [GitHub's custom workflow guide](https://docs.github.com/en/pages/getting-started-with-github-pages/using-custom-workflows-with-github-pages).

[The workflow](../.github/workflows/espnode.yml) builds and tests relevant pushes and pull requests. A successful default-branch push or default-branch manual run uploads the site and deploys with the official Pages actions. Other runs produce a download only. To publish initially, run **SlopeWatch ESP32-S3** from Actions on the default branch. Verify the deployment URL, manifest commit and version. The site uses relative asset and firmware paths. No tokens or deployment credentials are required from visitors.

## Developer checks

Use ESP-IDF v5.5.7 with its submodules, a host GCC, Python 3.11+ and Node 22.22.0. The SDK includes esp-mqtt and cJSON. From the repository root in an activated IDF environment, use an empty output directory for each bundle.

```sh
python -B common/mqtt_subscriber.py --fixtures
python -B -m unittest discover -s common/tests -v
cd espnode
python -B test/check.py
idf.py set-target esp32s3
idf.py build size
cd provisioner
npm ci
npm run build
cd ..
python tools/bundle.py build provisioner/dist build/pages "$(git rev-parse HEAD)"
cd provisioner
FIRMWARE_DIR=../build/pages/firmware npm test
node test/browser.mjs ../build/pages
```

Use the commit of a clean source tree. A local, uncommitted preview can use forty zeroes for the commit. The browser test uses installed Chrome, mocked Web Serial and intercepted requests under `/yalmp/`. The host test links the same protocol, validation, telemetry, queue and DHT code with a storage stand-in. Neither test demonstrates board timing, NVS durability, RF behavior or a working public deployment.
