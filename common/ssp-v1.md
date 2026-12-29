# SSP v1 serial contract

These three frames describe the implemented serial link. Phase B.8 will need a separately tested GPS extension for the [MQTT position handoff](mqtt-v1.md#gateway-pos-example-for-phase-b8). Keep the MCU uptime and the acquisition age independent of UTC and preserve timestamp provenance. This document assigns no POS frame syntax or flag bits.

The STM32 sends ASCII from USART6 TX (PA11) to the Duo S A18/UART1_RX, normally `/dev/ttyS1`, at 115200 baud, 8N1. The gateway is receive-only. Frames are at most 256 bytes including CRLF. The C buffer also reserves a terminating NUL outside the transmitted length.

```text
$SW,1,MOT,sequence,uptime_ms,rms_mg,peak_mg,roll_mdeg,pitch_mdeg,flags,vibration_events,impact_events*HHHH\r\n
$SW,1,ENV,sequence,uptime_ms,temp_centi_c,rh_centi_percent,rain_raw,soil_raw,valid_mask*HHHH\r\n
$SW,1,HB,sequence,uptime_ms,free_heap_bytes,flags*HHHH\r\n
```

The final escapes denote bytes 0D 0A. `HHHH` is four hex digits, uppercase on transmit, either case on receive. CRC-16/CCITT-FALSE covers bytes from `S` through the last decimal digit, excluding both delimiters. Polynomial 0x1021, initial 0xFFFF, no reflection, final XOR 0. Python uses `binascii.crc_hqx(body, 0xFFFF)`. A complete example is `$SW,1,MOT,10,124000,11,44,1500,-3200,4,1,2*110C\r\n`.

Fields are decimal integers, one to ten digits, optional leading minus within range. Exact header, kind and field counts are required. The incremental parser restarts on a new dollar sign, counts noise outside frames, and rejects malformed, oversized, bad-CRC and out-of-range frames. Numeric range checks apply even to invalidated fields. See [frame vectors](fixtures/ssp_v1.json).

| Fields | Accepted range and interpretation |
|---|---|
| sequence, uptime_ms, event counters, free_heap_bytes | Unsigned 32-bit. Sequence starts at 0, advances per attempted frame across all kinds and wraps. Uptime is the MCU HAL tick in milliseconds. |
| rms_mg, peak_mg | 0–8000 thousandths of g, divide by 1000 for MQTT |
| roll_mdeg, pitch_mdeg | −180001…180001 and −90001…90001 respectively, divide by 1000 for degrees |
| temp_centi_c, rh_centi_percent | −4000…8000 and 0…10000 respectively, divide by 100 for °C and percent RH |
| rain_raw, soil_raw | 0–4095 ADC counts. Calibration and polarity are deployment-specific. |
| flags, valid_mask | Unsigned byte. Preserve unknown bits. |

| Kind | Bit values in decimal | Timing and validity |
|---|---|---|
| MOT | 1 vibration active, 2 impact, 4 measurements valid, 8 overrun, 16 I²C fault | Latest snapshot sent about every second. Uptime is window completion. A snapshot older than 2500 ms loses validity. The encoder clears bits 1, 2 and 4 by value and writes four zero placeholders on invalid data. Counters survive. |
| ENV | 1 temperature, 2 humidity, 4 rain, 8 soil, each set for a valid field | Sent about every five seconds. Uptime marks the composite snapshot refresh. Age over 12000 ms clears the mask. The encoder zeroes each invalid field. |
| HB | 1 UART TX error | Sent after ENV with current uptime and free FreeRTOS heap bytes. A successful HB clears the accumulated error. A failed HB sets it for the next attempt. |

The gateway converts masked numeric placeholders to JSON null. A valid zero remains zero. MOT flags are also exposed as booleans. Overrun (value 8) indicates a [motion timing interruption](../docs/stm32-integrity.md), including a data-ready timeout or rejected interval/span. It does not count lost hardware samples. For invalid MOT the uptime can mark fault detection. Repeated invalid snapshots retain that uptime. GPS has no active SSP message. [Decoder](../landslided/landslided/protocol.py) · [Flag definitions](../Core/Inc/sensor_types.h)
