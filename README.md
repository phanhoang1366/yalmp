# SlopeWatch

SlopeWatch collects motion and environmental readings from an STM32F411 station and an iPhone 6s. Both publish MQTT v1 through a shared broker. The Milk-V Duo S translates the station's serial frames and buffers telemetry during outages.

## Start here

| Task | Entry point |
|---|---|
| Understand acquisition, delivery and ownership | [Architecture](docs/architecture.md) |
| Decode the MCU serial link | [SSP v1](common/ssp-v1.md) |
| Consume either publisher | [MQTT v1](common/mqtt-v1.md) and [examples](common/fixtures/mqtt/) |
| Plan Phase C.1 ingestion | [Protocol audit and open decisions](docs/protocol-audit.md) |
| Run a node | [Gateway](landslided/readme.md) or [iOS build and device tests](iosnode/README.md) |

## Check the contracts

Run from the repository root with Python 3.11+ and a host C compiler (GCC or Clang). The tests use the vendored gateway dependencies. The host test compiles only the portable SSP encoder and writes its executable under ignored `common/build/`.

```sh
python -B common/mqtt_subscriber.py --fixtures
python -B -m unittest discover -s common/tests -v
```

The [gateway checks](landslided/readme.md#check-locally) also exercise serial recovery, MQTT backpressure and SQLite replay. GitHub Actions runs [shared contract checks](.github/workflows/contracts.yml) and [iOS tests and packaging](.github/workflows/ios.yml). To inspect live messages, run `python common/mqtt_subscriber.py BROKER --tls` with the broker hostname. Plain TCP, custom ports and authentication options are described in the [shared notes](common/README.md).

The next milestone is Go ingestion with SQLite on an Azure ARM64 B2pts VM with 1 GiB RAM. A TypeScript dashboard is planned afterward. The current repository provides the publishers, reference observer and contracts.
