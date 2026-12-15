I'd actually take inspiration from NMEA, but not necessarily copy its protocol.

For SlopeWatch, you have two competing requirements:

- **Human-readable communication** while developing and debugging the STM32 and Milk-V Duo S independently.
- **Reliable, extensible communication** for an unattended monitoring system that will eventually support more sensors, configuration commands, diagnostic information and raw waveform transfers.

At your current data rate, bandwidth is practically irrelevant. Protocol correctness, recoverability and maintainability matter considerably more.

**I'd start with a structured, human-readable protocol, but design the software so the serialization layer can be replaced with binary encoding later without changing the sensor drivers.**

## **1. Choosing a UART protocol**

| Feature                     | NMEA-inspired    | NDJSON           | Binary + COBS         |
| --------------------------- | ---------------- | ---------------- | --------------------- |
| Human-readable              | Yes              | Yes              | No                    |
| Debug using serial terminal | Easy             | Easy             | Requires decoder      |
| Message size                | Small            | Moderate         | Very small            |
| Extensibility               | Moderate         | Excellent        | Excellent with schema |
| Parsing complexity          | Low–medium       | Medium           | Medium                |
| Floating-point formatting   | Required\*       | Required\*       | Not required          |
| Error detection             | Can add checksum | Can add checksum | CRC                   |
| Raw waveform transfer       | Poor             | Inefficient      | Excellent             |

\*Unless you transmit scaled integers instead.

NDJSON means newline-delimited JSON: one complete JSON object per line.

Given your recent stack overflow experience, I'd avoid building large JSON strings containing many floating-point values directly on the STM32. A compact, NMEA-inspired protocol using scaled integers would be a particularly good intermediate solution.

## **2. Proposed SlopeWatch Serial Protocol (SSP v1)**

I'd give your protocol a name and document it from the beginning. Treat it as an interface contract between two independent systems.

A sentence could look like this:

```
$SW,1,MOT,1042,120000,38,213,-1474,-2493,1,12,4*HHHH
$SW,1,ENV,1043,120000,2640,7820,3872,1610,7*HHHH
$SW,1,HB,1044,120000,13280,0*HHHH
```

`HHHH` is a placeholder for a four-digit hexadecimal CRC.

The general frame format would be:

$

Start

SW

Magic

1

Version

MOT

Type

1042

Seq

120000

Time

...

Payload

\*CRC

Integrity

Comma-separated ASCII fields, followed by CRC16 and CRLF.

This follows the same general principle as NMEA: explicit sentence boundaries, message identifiers and integrity checking.

Explicit start delimiters also make recovering from corrupted or incomplete messages easier. A similar framing principle is used by RFC 7464 for streaming JSON records.&#x20;

[image](https://www.google.com/s2/favicons?domain=https://www.rfc-editor.org\&sz=32)

rfc-editor.org



### **Common header**

| Field     | Description                            |
| --------- | -------------------------------------- |
| `$SW`     | SlopeWatch protocol identifier         |
| Version   | Protocol version, initially 1          |
| Type      | Message identifier                     |
| Sequence  | Incrementing packet number             |
| Timestamp | STM32 monotonic uptime in milliseconds |
| Payload   | Message-specific fields                |
| CRC       | CRC16-CCITT-FALSE                      |
| CRLF      | Sentence termination                   |

I'd specify a maximum frame length of 256 bytes initially.

## **3. Define your message types**

Don't make one enormous packet containing everything. Your sensors operate at different rates, and they can fail independently.

| Message | Purpose                           | Frequency        |
| ------- | --------------------------------- | ---------------- |
| `MOT`   | Motion features                   | 1 Hz             |
| `ENV`   | Environmental measurements        | 0.2 Hz           |
| `GPS`   | Location and UTC                  | 1 Hz, later      |
| `EVT`   | Impact and vibration transitions  | Event-driven     |
| `HB`    | System heartbeat                  | Every 5 seconds  |
| `DIAG`  | Stack, heap and sensor health     | Every 30 seconds |
| `BOOT`  | Firmware version and reset reason | At startup       |
| `CMD`   | SBC-to-MCU commands               | Future           |
| `ACK`   | Command acknowledgement           | Future           |
| `RAW`   | Raw acceleration samples          | Future           |

For now, implement only `MOT`, `ENV` and `HB`.

### **MOT — Motion data**

```
$SW,1,MOT,1042,120000,38,213,-1474,-2493,1,12,4*HHHH
```

| Payload field        | Encoded value | Decoded value    |
| -------------------- | ------------- | ---------------- |
| RMS (mg)             | 38            | 0.038 g          |
| Peak (mg)            | 213           | 0.213 g          |
| Roll (millidegrees)  | -1474         | -1.474°          |
| Pitch (millidegrees) | -2493         | -2.493°          |
| Flags                | 1             | Vibration active |
| Vibration events     | 12            | 12               |
| Impact windows       | 4             | 4                |

For motion flags, I'd reserve individual bits:

```
#define MOT_FLAG_VIBRATION  (1U << 0)
#define MOT_FLAG_IMPACT     (1U << 1)
#define MOT_FLAG_VALID      (1U << 2)
#define MOT_FLAG_OVERRUN    (1U << 3)
#define MOT_FLAG_I2C_FAULT  (1U << 4)
```

A bitmask allows you to add more states without introducing another field every time.

### **ENV — Environmental data**

```
$SW,1,ENV,1043,120000,2640,7820,3872,1610,7*HHHH
```

| Payload field              | Encoded value | Decoded value                      |
| -------------------------- | ------------- | ---------------------------------- |
| Temperature (centidegrees) | 2640          | 26.40 °C                           |
| Humidity (centipercent)    | 7820          | 78.20% RH                          |
| Rain ADC                   | 3872          | Raw ADC                            |
| Soil ADC                   | 1610          | Raw ADC                            |
| Validity mask              | 7             | DHT22 and rain valid; soil invalid |

```
#define ENV_VALID_TEMP  (1U << 0)
#define ENV_VALID_RH    (1U << 1)
#define ENV_VALID_RAIN  (1U << 2)
#define ENV_VALID_SOIL  (1U << 3)
```

Since you haven't installed the soil moisture sensor yet, leave its validity bit unset. The receiver must ignore its numeric value.

That way, you can reserve support for the soil sensor without pretending it's already connected.

## **4. How much bandwidth would this actually use?**

At 115200 baud with 8N1 framing, your UART can theoretically transfer 11,520 bytes per second.

Estimated throughput

# **102 B/s**

UART utilization

# **0.89%**

Baud rate

9600115200921600

Encoding

ASCIIBinary

Motion feature reports

**1 Hz**

Additional raw acceleration samples

**0 Hz**

Estimated frame sizes, including framing overhead. Actual throughput depends on the implemented encoding.

You're using approximately 1% of the available UART bandwidth for ordinary telemetry.

Binary becomes more attractive when you start streaming raw acceleration continuously, but even that is manageable at your current sampling rate.

## **5. Firmware architecture — don't couple the protocol to the sensors**

This is the important part if you don't want the project to become spaghetti as it grows.

**motionTask**

MotionSnapshot_t

**environmentTask**

EnvironmentSnapshot_t

**Sensor manager**

Snapshots · Mutex · Validity · Timestamps

**telemetryTask**

Message scheduling and publication

**Protocol encoder**

Typed messages → ASCII / binary

**UART transport**

USART6 · DMA · Timeout handling

**Milk-V Duo S**

Serial parser · SQLite · MQTT · Edge analytics

I'd establish four rules:

- Sensor drivers know nothing about UART.
- Motion processing knows nothing about serialization.
- Protocol encoding knows nothing about STM32 HAL.
- UART transport knows nothing about the contents of a message.

This allows you to compile and unit-test your protocol encoder and decoder on a regular PC.

## **7. Define the application data structures**

Keep the internal measurements as floating-point values. Convert them to scaled integers only when serializing.

### **sensor_types.h**

```
#ifndef SENSOR_TYPES_H
#define SENSOR_TYPES_H

#include <stdint.h>

typedef struct
{
    float rms;
    float peak;
    float roll;
    float pitch;
    float crest_factor;

    uint32_t timestamp_ms;
    uint32_t vibration_events;
    uint32_t impact_events;

    uint8_t flags;
} MotionSnapshot_t;

typedef struct
{
    float temperature;
    float humidity;

    uint16_t rain_raw;
    uint16_t soil_raw;

    uint32_t timestamp_ms;
    uint8_t valid_mask;
} EnvironmentSnapshot_t;

#endif
```

I'd give the environmental structure individual sensor timestamps eventually, because the rain sensor and DHT22 don't update at the same rate.

### **sensor_store.h**

```
#ifndef SENSOR_STORE_H
#define SENSOR_STORE_H

#include "sensor_types.h"

void SensorStore_UpdateMotion(
    const MotionSnapshot_t *data);

void SensorStore_UpdateEnvironment(
    const EnvironmentSnapshot_t *data);

void SensorStore_GetMotion(
    MotionSnapshot_t *data);

void SensorStore_GetEnvironment(
    EnvironmentSnapshot_t *data);

#endif
```

### **sensor_store.c**

```
#include "sensor_store.h"
#include "cmsis_os2.h"

extern osMutexId_t sensorMutexHandle;

static MotionSnapshot_t motion;
static EnvironmentSnapshot_t environment;

void SensorStore_UpdateMotion(
    const MotionSnapshot_t *data)
{
    osMutexAcquire(sensorMutexHandle, osWaitForever);
    motion = *data;
    osMutexRelease(sensorMutexHandle);
}

void SensorStore_GetMotion(MotionSnapshot_t *data)
{
    osMutexAcquire(sensorMutexHandle, osWaitForever);
    *data = motion;
    osMutexRelease(sensorMutexHandle);
}

void SensorStore_UpdateEnvironment(
    const EnvironmentSnapshot_t *data)
{
    osMutexAcquire(sensorMutexHandle, osWaitForever);
    environment = *data;
    osMutexRelease(sensorMutexHandle);
}

void SensorStore_GetEnvironment(
    EnvironmentSnapshot_t *data)
{
    osMutexAcquire(sensorMutexHandle, osWaitForever);
    *data = environment;
    osMutexRelease(sensorMutexHandle);
}
```

This assumes the mutex has been successfully created before the tasks start. Add error handling to the store API as you harden the implementation.

Now your motion processing code simply publishes a completed snapshot instead of formatting and transmitting it.

## **8. Implement CRC16**

NMEA traditionally uses an XOR checksum, but I'd use CRC16 instead for stronger accidental corruption detection.

```
#include <stdint.h>
#include <stddef.h>

uint16_t SSP_CRC16(const uint8_t *data, size_t len)
{
    uint16_t crc = 0xFFFFU;

    while (len--)
    {
        crc ^= (uint16_t)(*data++) << 8;

        for (unsigned i = 0; i < 8; i++)
        {
            if (crc & 0x8000U)
                crc = (uint16_t)((crc << 1) ^ 0x1021U);
            else
                crc = (uint16_t)(crc << 1);
        }
    }

    return crc;
}
```

Document the exact variant:

| Parameter       | Value         |
| --------------- | ------------- |
| Polynomial      | `0x1021`      |
| Initial value   | `0xFFFF`      |
| Reflect input   | False         |
| Reflect output  | False         |
| Final XOR       | `0x0000`      |
| Test input      | `"123456789"` |
| Expected result | `0x29B1`      |

The CRC covers all characters between `$` and `*`, excluding those delimiters.

Both the STM32 and SBC must use the same convention.

## **9. Implement the motion encoder**

The encoder writes into a caller-provided buffer rather than allocating its own large local buffer.

```
#include <stdio.h>
#include <stdint.h>
#include <stddef.h>
#include <math.h>

#include "ssp.h"
#include "sensor_types.h"

int SSP_EncodeMotion(
    char *buf,
    size_t capacity,
    uint32_t seq,
    const MotionSnapshot_t *m)
{
    int n = snprintf(
        buf, capacity,
        "$SW,1,MOT,%lu,%lu,%ld,%ld,%ld,%ld,%u,%lu,%lu",
        (unsigned long)seq,
        (unsigned long)m->timestamp_ms,
        (long)lroundf(m->rms * 1000.0f),
        (long)lroundf(m->peak * 1000.0f),
        (long)lroundf(m->roll * 1000.0f),
        (long)lroundf(m->pitch * 1000.0f),
        (unsigned)m->flags,
        (unsigned long)m->vibration_events,
        (unsigned long)m->impact_events
    );

    if (n < 0 || (size_t)n >= capacity)
        return -1;

    uint16_t crc = SSP_CRC16(
        (const uint8_t *)&buf[1],
        (size_t)n - 1U
    );

    int tail = snprintf(
        buf + n,
        capacity - (size_t)n,
        "*%04X\r\n",
        (unsigned)crc
    );

    if (tail < 0 ||
        (size_t)tail >= capacity - (size_t)n)
        return -1;

    return n + tail;
}
```

Notice that there is no `%f` anywhere.

This avoids invoking the expensive floating-point formatting path that caused your recent stack problem. The conversion still uses floating-point arithmetic, but the string formatting is entirely integer-based.

In the final implementation, also validate that the input floats are finite and within the expected measurement ranges before converting them.

The environment encoder follows exactly the same pattern, using its own payload definition.

## **10. Use telemetryTask as the publisher**

For the initial bring-up, blocking UART transmission is acceptable here because it no longer happens inside the high-priority motion task.

```
void StartTelemetryTask(void *argument)
{
    static char tx_buf[256];

    MotionSnapshot_t motion;
    EnvironmentSnapshot_t env;

    uint32_t seq = 0;
    uint32_t cycle = 0;
    uint32_t next = osKernelGetTickCount();

    for (;;)
    {
        SensorStore_GetMotion(&motion);

        int len = SSP_EncodeMotion(
            tx_buf,
            sizeof(tx_buf),
            seq++,
            &motion
        );

        if (len > 0)
        {
            HAL_UART_Transmit(
                &huart6,
                (uint8_t *)tx_buf,
                (uint16_t)len,
                100
            );
        }

        if (++cycle >= 5U)
        {
            cycle = 0;

            SensorStore_GetEnvironment(&env);

            len = SSP_EncodeEnvironment(
                tx_buf,
                sizeof(tx_buf),
                seq++,
                &env
            );

            if (len > 0)
            {
                HAL_UART_Transmit(
                    &huart6,
                    (uint8_t *)tx_buf,
                    (uint16_t)len,
                    100
                );
            }
        }

        next += 1000U;
        osDelayUntil(next);
    }
}
```

This assumes your 1 kHz RTOS tick and an environment encoder implemented using the same contract as the motion encoder.

Later, check UART return statuses, handle missed deadlines, and avoid repeatedly publishing stale snapshots as fresh data.

### **Why not use DMA immediately?**

You've already configured USART6 DMA, so it's available when needed. However, DMA introduces buffer ownership requirements.

You cannot reuse `tx_buf` while DMA is still transmitting it. Eventually, use a transmit-completion thread flag or a dedicated TX queue with properly managed buffers.

Start with blocking transmission, verify the protocol, then upgrade the transport.
