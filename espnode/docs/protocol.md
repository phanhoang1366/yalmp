# Station interfaces

## UART setup v1

UART0 over the bridge at 115200 8N1, no flow control. Send one UTF-8 JSON object prefixed with `SW1>` and terminated with LF. Replies use `SW1<`. Ignore other lines. Request limit 2048 bytes including prefix and excluding LF. A partial frame expires after two seconds of silence. NUL, overflow and malformed input are rejected. On overflow the receiver discards through LF. Browser input is capped at 4096 characters per reply. Send one command at a time and match `v: 1` and the positive integer `id` (through 2147483647). Use a new ID for each request. Allow 2.5 seconds normally and five for storage or reboot. After an ambiguous write timeout, reconnect and inspect the board before retrying.

```text
SW1>{"v":1,"id":1,"op":"hello"}
SW1>{"v":1,"id":2,"op":"get_config"}
SW1>{"v":1,"id":3,"op":"set_config","config":{"rain":false,"env_s":10}}
SW1<{"v":1,"id":3,"ok":true}
SW1>{"v":1,"id":4,"op":"save","stage":3}
SW1<{"v":1,"id":4,"ok":true}
```

The partial change above assumes valid credentials are already stored. A success may include a `data` object. Errors use the same envelope with `ok: false` and a fixed `error` code. Unknown request IDs on malformed frames use zero. Codes are `bad_request`, `locked`, `unknown_operation`, `invalid_settings`, `no_stage`, `storage` and `confirmation_required`.

| Operation | Behavior |
|---|---|
| hello, device_info | Read chip, MAC-based device ID, node ID, firmware version, detected flash and PSRAM in bytes, configured and provisioning flags |
| status, sensor_read | Read synchronized snapshot, sample age, counters, heap, Wi-Fi, clock, MQTT and provisioning state |
| get_config | Read current settings with wifi_set and mqtt_set booleans replacing passwords |
| set_config | Validate a flat config object merged over active settings. Replace any previously staged candidate. RAM only, 30 seconds |
| save | Require stage equal to the last successful set_config ID. Revalidate before committing, acknowledge and restart. An unchanged blob skips the write |
| reboot | Discard staged edits and restart |
| factory_reset | Require a separate `"confirm":"ERASE"` field. Delete the application config, acknowledge and restart |

Only identity and diagnostic reads work while locked. Missing or invalid configuration opens provisioning at boot. A configured device requires a three-second BOOT press after normal startup. Connectivity loss never unlocks the device. Unlock expires after five minutes. On timeout, disconnect or reboot the browser must re-read the device. Unplugging the cable alone does not immediately revoke a powered board's unlock window.

### Configuration keys

String limits are UTF-8 bytes. Use printable text without control characters. The browser omits blank password fields. The device never returns either password and rejects an explicit empty password. Replacing a connection requires re-entering the associated secret.

| Key | Allowed values |
|---|---|
| node_id | 1–64 letters, digits, underscore, period or hyphen |
| ssid, wifi_password | 1–32 and 8–63 bytes respectively |
| host, port | Public DNS name up to 253 bytes, 1–65535 |
| username, mqtt_password | 1–80 and 1–128 bytes respectively |
| prefix | 1–96 bytes, node ID characters and single slash separators |
| env_s, health_s | 2–3600 and 5–3600 seconds respectively |
| capacity, max_age_s | 1–64 waiting ENV records, 15–86400 seconds |
| dht, rain, soil | Booleans, all enabled by default |
| dht_pin, rain_pin, soil_pin | Distinct integers from 1, 2, 4, 5, 6, 7, 8, 9, 10 |

One versioned binary NVS blob in namespace `slope`, key `config`, is the persistent unit. NVS handles interrupted blob replacement. Size, format version and field validation guard startup. Bump the format version and supply a migration before modifying the stored structure. Initialization failure never automatically formats storage. If NVS cannot open, use a confirmed factory installation for recovery. Wi-Fi uses `WIFI_STORAGE_RAM` before setting network credentials.

The protocol assumes trusted physical access. USB is plaintext. The browser holds form values transiently and shows only filtered device output, never request bodies. Pause stops monitor rendering while the UART reader continues. There is no unrestricted terminal. This build uses unencrypted NVS and no secure boot. A physical operator can inspect flash or replace firmware. Removing the NVS key is a logical reset and old bytes can survive until flash reclamation. Rotate credentials before transferring a board. See [Espressif's storage limitations](https://docs.espressif.com/projects/esp-idf/en/v5.5.7/esp32s3/api-reference/storage/nvs_flash.html).

## Acquisition and delivery

One FreeRTOS task samples enabled inputs every `env_s` (default five seconds) and overwrites a single snapshot. DHT11 uses an open-drain start pulse and 1 MHz RMT RX with a 20 ms task timeout. The driver checks pulse windows, DHT11 decimal bytes, range and checksum. Both ADC1 channels use 12-bit oneshot reads with 12 dB attenuation and independent nine-sample medians. Local pin millivolts use IDF curve fitting when available. No physical wetness or moisture calibration runs on the board.

The acquisition task yields between conversions for `ADC_SAMPLE_INTERVAL_MS` (10 ms, at least one tick). Eight gaps per successful batch add about 80 ms for one enabled ADC or 160 ms for rain followed by soil. No delay follows the ninth read. These are nominal delays before conversion overhead and scheduling jitter. The snapshot timestamp follows both batches. The existing `vTaskDelayUntil` schedule anchors each cycle to the configured period (minimum two seconds), so the gaps use part of that period.

USB `status` and `sensor_read` replies include `data.rain_adc` and `data.soil_adc` for successful batches, each with `min`, `median`, `max` and `spread` (max minus min) in raw counts. Disabled, pending or failed channels omit their statistics. Only the median supplies the raw ENV reading and optional local mV conversion. These summaries are absent from MQTT and no unsolicited serial messages are sent.

Disabled inputs have no key in `values`. A failed acquisition reports null. The diagnostics include age since capture and independent counters. Before the first capture the age is absent. The browser labels captures older than three nominal periods as stale. No enabled inputs means no ENV. Local reads work before network configuration.

Wi-Fi reconnect delays increase from one to sixty seconds. Once an address is available SNTP can start. Before the first valid sync, observations are local only. The publisher never fabricates wall time for them. TLS requires a trusted public chain, hostname and validity dates using the full IDF root bundle. The clock continues between synchronizations. Corrections affect subsequent UTC captures only. The monotonic tick and queue age never follow those corrections.

A separate task polls the snapshot every 200 ms. Waiting ENV records keep their original UTC and boot-relative tick. At capacity (32 by default) it evicts the oldest. Waiting records expire after 300 seconds by default. HEALTH is regenerated at connection and every ten seconds by default. The task assigns a shared 64-bit sequence starting at one as it creates packets. It removes ENV from the application queue only when ESP-MQTT accepts it. ESP-MQTT alone retries the serialized QoS 1 packet. Its outbox has a separate 8192-byte limit and a ten-second expiry setting. The application pauses measurement submissions at four outstanding packets. The maximum age setting applies before handoff. It cannot recall an in-flight packet. A stalled worker can miss intermediate snapshots. Power loss discards all queued records.

Every message has `source: "esp32"`, schema 1 and the configured node ID. The client ID is `sw-` plus the station MAC. A new boot creates a new session. Reconnecting preserves the session. ENV and HEALTH use stationary direct envelopes, UTC timestamps with milliseconds, and non-retained QoS 1 under `telemetry/environment` and `diagnostics`. Only configured environmental channels are advertised. Acquisition failure leaves those capabilities unchanged. Retained QoS 1 metadata and online status are refreshed at connection. The offline will uses `connection_lost`. An orderly USB reboot attempts `shutdown` with a bounded wait. PUBACK confirms broker delivery only.
