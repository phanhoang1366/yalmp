# SlopeWatch architecture

```mermaid
flowchart LR
    D[ADXL345] --> M[STM32F411 / FreeRTOS]
    E[DHT22 and two ADC channels] --> M
    M -->|SSP v1 on USART6| G[Milk-V Duo S / landslided]
    G -->|MOT and ENV when enabled| Q[(SQLite outbox)]
    Q -->|QoS 1| B[MQTT broker]
    G -->|Live publications| B
    I[iPhone 6s / SlopeWatch] -->|Bounded RAM queue| B
    B --> S[Reference subscriber]
    B -. planned .-> C[Go ingestion / Azure ARM64]
    C -. planned .-> H[(SQLite history)]
    H -. planned via API .-> U[TypeScript dashboard]
```

## Acquisition boundaries

The STM32 samples the ADXL345 over I²C and computes dynamic acceleration, tilt and event state. Its environment task scans ADC1 every 100 ms, refreshes rain about once per second, averages successful soil scans over five seconds and reads the DHT22 about every five seconds. A mutex protects the latest snapshots. An independent task sends them on USART6. USART1 carries human-readable logs. See [the tasks](../Core/Src/freertos.c), [snapshot store](../Core/Src/sensor_store.c) and [SSP encoder](../Core/Src/ssp.c).

The Duo S reads UART1, resynchronizes framing, checks CRC and ranges, tracks MCU sessions and converts integer measurements into MQTT units. Health uses monotonic time. Paho owns the network loop. A separate worker owns the optional SQLite outbox. The shipped TOML enables it. The dataclass default for configurations omitting storage is disabled. Live health and retained controls bypass SQLite. See [gateway loop](../landslided/landslided/__main__.py) and [delivery worker](../landslided/landslided/delivery.py).

The phone acquires native motion and pressure on a serial queue. Raw and fused acceleration feed the same time-aware processor. Location and battery enter through the monitoring model. Completed windows reach MQTT independently of dashboard snapshots. Position requires separate publication consent. Foreground-only acquisition is the default. An opted-in continuous location session can attempt background acquisition. A lack of messages during a lock interval is missing evidence. See [sensors](../iosnode/Sources/MotionSensors.swift), [lifecycle](../iosnode/Sources/MonitorModel.swift) and [publisher](../iosnode/Sources/MQTTPublisher.swift).

## Backend boundary

The broker is the common integration point. Each node owns its ID and publication sequence. The gateway outbox belongs to one station and can discard old records. The planned backend needs its own history and receipt clock. On the 1 GiB VM, favor bounded admission, one SQLite writer, short batched transactions and indexed time-range reads. Measure memory, disk growth and replay lag before selecting retention. Separate latest state from historical rows so replay can fill gaps safely. See [ingestion decisions](protocol-audit.md).
