# Working in SlopeWatch

Read [the architecture](docs/architecture.md) and [protocol audit](docs/protocol-audit.md) before changing a producer or consumer. For ingestion, start with [MQTT v1](common/mqtt-v1.md) and the shared fixtures. The root `uart_implement.md` and phase prompts are design history. If examples disagree with operational code, capture the difference in the audit before changing a wire field.

- Keep the current layout. Firmware lives under `Core/`, gateway code under `landslided/landslided/`, and Swift under `iosnode/Sources/`. Keep language-independent samples under `common/fixtures/`. Keep implementation-specific tests with the corresponding component.
- Firmware uses the owner's STM32Cube/VS Code workflow. Leave CMake setup to that workflow. Preserve Cube-generated user sections. Use the portable encoder test for protocol changes.
- The gateway runs with Python 3.11+ and vendored dependencies. Keep the UART receive loop independent of broker and SQLite latency. Preserve stored payloads and identities on replay.
- The iPhone target is iOS 15.5 with deployment minimum 15.0. Edit `iosnode/project.yml` and Swift sources. XcodeGen produces the project. Preserve opt-in location publication and background monitoring as separate settings.
- For contract changes, check both publishers and the subscriber. Keep v1 additive. Include fixtures for valid, degraded and rejected inputs as appropriate. Run the [root checks](README.md#check-the-contracts) and relevant component tests. Distinguish host tests, simulator results and physical measurements in reports.
- Keep broker secrets, real site coordinates and live captures out of fixtures. Use synthetic values. Require explicit task scope for deployment, hardware changes or new services.
