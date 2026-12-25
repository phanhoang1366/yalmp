# Physical acceptance record

All entries below require real measurements. Record board markings, bridge model, Windows and browser version, release commit and test date. Use a dedicated test node and broker account. Keep actual credentials, locations and live captures outside this repository.

## Electrical and acquisition

- [ ] Identify UART and native USB by actual enumeration. Verify the 3.3 V rail, common ground, DHT pull-up and worst-case divided AO voltages before connecting.
- [ ] Verify flash and PSRAM detection. Confirm local sensor inspection on a blank configuration before Wi-Fi is set.
- [ ] Record DHT success, timing and checksum counters under sustained Wi-Fi and MQTT traffic. Disconnect and reconnect the sensor. Both analog channels should continue and DHT should recover.
- [ ] Wet the MH-RD plate and then the soil probe separately. Compare raw counts and available pin mV with an external meter. Check saturation and noise with Wi-Fi active. Do not immerse probe electronics.
- [ ] Disable each sensor and then all three. Verify metadata, omitted channels and absence of ENV when all are disabled. Restore defaults and check the next boot.

## One-hour ADC comparison

1. Save the previous hour of raw ENV history. Use **Update application** to install 0.7.1 and reconnect with the updated provisioner. Keep the same probes, wiring, power, placement, moisture, Wi-Fi activity and ENV interval.
2. Leave the board idle for an hour. Keep **Diagnostics** visible and record just the ADC table and sample age with a clock, or poll USB `sensor_read` once per second from a separate serial tool with the browser disconnected. Count each batch once when sample age resets. Keep captures private.
3. Pick a dip threshold from the baseline and use it for both hours. Compare the soil median, minimum, fraction of readings below that threshold, gaps and errors. Check ENV cadence (about 720 observations per hour at five seconds).
4. Compare the new batch spreads with nearby batches. If only the minimum falls below the threshold, one to four conversions crossed it. If the median falls below, at least five crossed it. If the maximum falls below, all nine crossed it. These patterns cannot identify the cause. Rain pinned at 4095 with zero spread can hide variation above the ADC range.

## Browser and storage

- [ ] Install on an unconfigured N16R8 using Chrome and Edge. Try automatic and manual bootloader entry. Check unsupported browser, busy port, USB unplug and reconnect.
- [ ] Keep a reporting station powered. Observe live MQTT ENV messages before **Connect USB**, during diagnostics and for three reporting intervals after **Disconnect**. Avoid saving, entering the bootloader or opening another serial tool. Check for uninterrupted readings with the same `session_id` and increasing `source_uptime_ms`.
- [ ] Select a different target or flash capacity and verify no write. Reject altered images and stale or incompatible manifests.
- [ ] Save settings, power-cycle and confirm operation. Verify no passwords appear in reads, monitor, browser storage or web requests. Confirm a sensor-only edit preserves both passwords.
- [ ] Reject invalid settings, conflicting GPIOs and writes outside provisioning mode. Verify a BOOT hold unlocks without erasing and the window expires.
- [ ] Change Wi-Fi credentials without recompiling. On a test board interrupt configuration writes. Expect a valid complete configuration or recoverable provisioning, never mixed fields.
- [ ] Confirm application-only installation preserves NVS. With a mismatched partition table verify the update is unavailable and no factory install starts.
- [ ] On a spare board interrupt a flash and test ROM recovery. Confirm destructive operations require separate confirmation.
- [ ] Factory reset and power-cycle. Verify previous connections are not reused and the device returns to setup.

## Transport and site

- [ ] Block NTP on cold start. Verify local readings and no fabricated UTC traffic. Restore NTP and verify connection. Reject an expired, untrusted or mismatched broker certificate.
- [ ] Interrupt Wi-Fi, then MQTT separately. Verify continued sampling, bounded queues, expiry, drop counters, reconnect, controls and stable session ID. Power-cycle and check a new session.
- [ ] Verify retained metadata, online status, power-loss will, source identity, units, sequence, original retry time and absence of MOT/POS using the reference subscriber.
- [ ] Confirm the dashboard lists the independent node. Assign the environmental and Android motion nodes to the same test site with separate identities. Verify new ESP32 calibration profiles and interval settings before evaluating site contributions.
- [ ] Run a sustained soak and record free heap, task stack margins, missed observations, acknowledgment counts, reconnects and reset reasons.
