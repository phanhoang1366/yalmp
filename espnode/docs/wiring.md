# ESP32-S3-N16R8 wiring

Disconnect power before wiring. Confirm the actual clone's module marking, pin labels, regulator capacity and USB routing. Connect all grounds. Use the USB-UART bridge for flashing and 115200-baud setup. The native USB connector can expose the ROM and Serial/JTAG on some boards. This firmware listens for provisioning on UART0 only.

| Signal | Pin | Connection |
|---|---|---|
| DHT11 DATA | GPIO4 | Open drain with a 4.7–5.1 kΩ pull-up to 3.3 V on short leads, unless already fitted |
| MH-RD AO | GPIO5, ADC1_CH4 | Verified analog output through a divider where needed. Leave DO disconnected. |
| Capacitive soil V1.2 AO | GPIO6, ADC1_CH5 | Verified analog output through a divider where needed |
| Sensor GND | GND | Common ground |
| Sensor VCC | 3V3 if rated | Verify each module's supply requirements first |

Use a DHT11 rated for 3.3 V. Check that breakout pull-ups also go to 3.3 V. Never pull the data line to 5 V. Use a suitable level translator with a higher-voltage sensor. A 100 nF bypass capacitor at the sensor helps with supply noise. See the [Aosong DHT11 sheet](https://www.electronicoscaldas.com/datasheet/DHT11_Aosong.pdf).

GPIO1, 2 and 4–10 are the allowed reassignment set. Use three distinct pins and check board peripherals before moving any wire. These are ADC1 inputs on the S3. The allowlist avoids strapping pins 0/3/45/46, native USB 19/20, memory pins including 33–37 and UART0 43/44. The project selects 16 MB Quad SPI flash and Octal PSRAM. IDF can bootstrap the flash with a DIO header before switching to QIO. Missing PSRAM is tolerated. Verify the reported capacities on every board.

## Verify AO before connecting

1. Power each module within its rating with AO **disconnected from the ESP32**. Measure AO relative to common ground across dry, wet, startup and supply extremes. Check the load and worst-case output of this particular MH-RD board. A measurement on one clone cannot establish limits for another.
2. Design for nonnegative pin voltages with margin below 2.9 V. The S3 datasheet lists a 0–2.9 V effective range at maximum attenuation. This is a measurement range. Never drive a 3.3 V GPIO from a 5 V output or feed it while the ESP32 is unpowered.
3. For a divider, connect AO through R1 to the ADC pin and R2 from the pin to GND. The ideal pin voltage is `AO × R2 / (R1 + R2)`. Example 1% resistors for a source bounded at 3.3 V are R1 = 2.2 kΩ and R2 = 10 kΩ (about 2.70 V at full scale). For a source bounded at 5 V use 10 kΩ and 10 kΩ (about 2.50 V). Account for tolerance, supply excursions and module output impedance. Verify the divided voltage before connecting it. Consider 100 nF from the ADC pin to GND for these slowly varying signals.
4. Use the local raw counts and optional calibrated pin mV to check both endpoints with Wi-Fi active. Counts near 0 or 4095 can indicate clipping. An open pin can float anywhere. An ADC driver success cannot prove probe continuity. Calibrate each final wiring arrangement separately on the server.

See Espressif's [pin restrictions](https://docs.espressif.com/projects/esp-idf/en/latest/esp32s3/api-reference/peripherals/gpio.html), [S3 datasheet](https://documentation.espressif.com/esp32_s3_datasheet_en.pdf), [hardware checklist](https://docs.espressif.com/projects/esp-hardware-design-guidelines/en/latest/esp32s3/schematic-checklist.html) and [boot modes](https://docs.espressif.com/projects/esptool/en/latest/esp32s3/advanced-topics/boot-mode-selection.html).
