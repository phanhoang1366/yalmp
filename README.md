# SlopeWatch

SlopeWatch collects motion and environmental readings from an STM32F411 station and an iPhone 6s. Both publish MQTT v1 through a shared broker. The Milk-V Duo S translates the station's serial frames and buffers telemetry during outages.

## Start here

| Task | Entry point |
|---|---|
| Understand acquisition, delivery and ownership | [Architecture](docs/architecture.md) |
| Decode the MCU serial link | [SSP v1](common/ssp-v1.md) |
| Check Black Pill sampling and runtime faults | [Firmware timing, stack inspection and bench tests](docs/stm32-integrity.md) |
| Consume either publisher | [MQTT v1](common/mqtt-v1.md) and [examples](common/fixtures/mqtt/) |
| Collect and view history | [Server setup and API](server/README.md) and [protocol audit](docs/protocol-audit.md) |
| Run a node | [Gateway](landslided/readme.md) or [iOS build and device tests](iosnode/README.md) |

## Check the contracts

Run from the repository root with Python 3.11+ and a host C compiler (GCC or Clang). The tests use the vendored gateway dependencies. The host test compiles only the portable SSP encoder and writes its executable under ignored `common/build/`.

```sh
python -B common/mqtt_subscriber.py --fixtures
python -B -m unittest discover -s common/tests -v
```

The [gateway checks](landslided/readme.md#check-locally) also exercise serial recovery, MQTT backpressure and SQLite replay. GitHub Actions runs [shared contract checks](.github/workflows/contracts.yml) and [iOS tests and packaging](.github/workflows/ios.yml). To inspect live messages, run `python common/mqtt_subscriber.py BROKER --tls` with the broker hostname. Plain TCP, custom ports and authentication options are described in the [shared notes](common/README.md).

The [Go service](server/) subscribes to MQTT v1 and stores history in SQLite. Build it independently or embed the TypeScript dashboard in the same executable.
