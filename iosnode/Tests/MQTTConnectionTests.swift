import CocoaMQTT
import Foundation
import XCTest

final class MQTTConnectionTests: XCTestCase {
    func testBrokerReconnectDeliversFreshWindowAndExpiresOldWindow() throws {
        guard let raw = ProcessInfo.processInfo.environment["SLOPEWATCH_TEST_MQTT_PORT"],
              let port = UInt16(raw) else { throw XCTSkip("Loopback Mosquitto is configured by CI.") }

        let node = "swift-test-" + String(UUID().uuidString.prefix(8))
        let subscribeReady = expectation(description: "wildcard subscriber connected")
        let initiallyConnected = expectation(description: "publisher connected")
        initiallyConnected.assertForOverFulfill = false
        let connectionLost = expectation(description: "publisher detected connection loss")
        connectionLost.assertForOverFulfill = false
        let freshDelivered = expectation(description: "fresh motion window reached the subscriber after reconnect")
        freshDelivered.assertForOverFulfill = false
        let expiredReported = expectation(description: "expired window counted")
        expiredReported.assertForOverFulfill = false
        let disconnected = expectation(description: "publisher closed cleanly")
        disconnected.assertForOverFulfill = false

        let observer = CocoaMQTT(clientID: "\(node)-observer", host: "127.0.0.1", port: port)
        observer.didConnectAck = { client, ack in
            if ack == .accept { client.subscribe("slopewatch/v1/nodes/+/telemetry/motion", qos: .qos1) }
        }
        observer.didSubscribeTopics = { _, _, _ in subscribeReady.fulfill() }
        observer.didReceiveMessage = { _, message, _ in
            guard message.topic == "slopewatch/v1/nodes/\(node)/telemetry/motion",
                  let payload = try? JSONSerialization.jsonObject(with: Data(message.payload)) as? [String: Any],
                  let data = payload["data"] as? [String: Any] else { return }
            if data["rms_g"] as? Double == 0.08 {
                XCTAssertEqual(payload["measured_at"] as? String, "2026-12-19T12:34:56.000Z")
                freshDelivered.fulfill()
            } else {
                XCTFail("Unexpected MOT reached the broker")
            }
        }
        defer { observer.disconnect() }
        XCTAssertTrue(observer.connect(timeout: 3))
        wait(for: [subscribeReady], timeout: 5)

        let publisher = MQTTPublisher { diagnostics in
            if diagnostics.state == "Connected" { initiallyConnected.fulfill() }
            if diagnostics.state.contains("retry in") { connectionLost.fulfill() }
            if diagnostics.expired > 0 { expiredReported.fulfill() }
            if diagnostics.state == "Disconnected", diagnostics.reconnects > 0 { disconnected.fulfill() }
        }
        var settings = MQTTSettings()
        settings.enabled = true
        settings.host = "127.0.0.1"
        settings.port = Int(port)
        settings.nodeID = node
        settings.clientID = node
        settings.tls = false
        settings.maximumAgeSeconds = 10
        let session = UUID()
        publisher.begin(TelemetrySession(id: session, deployment: "stationary"))
        publisher.connect(settings, credentials: MQTTCredentials())
        wait(for: [initiallyConnected], timeout: 5)

        // The test broker closes the first socket when a second client takes its client ID.
        let contender = CocoaMQTT(clientID: node, host: "127.0.0.1", port: port)
        contender.didConnectAck = { client, _ in client.disconnect() }
        defer { contender.disconnect() }
        XCTAssertTrue(contender.connect(timeout: 3))
        wait(for: [connectionLost], timeout: 5)

        publisher.updateMonitoring(MonitoringContext(
            applicationState: .background, backgroundMonitoringEnabled: true,
            backgroundLocationEnabled: true
        ))
        let now = MeasurementTime.now()
        publisher.motion(window(rms: 0.04), time: MeasurementTime(uptime: now.uptime - 20, date: now.date), session: session)
        let stamp = Date(timeIntervalSince1970: 1_797_683_696)
        publisher.motion(window(rms: 0.08), time: MeasurementTime(uptime: now.uptime, date: stamp), session: session)
        wait(for: [freshDelivered, expiredReported], timeout: 10)
        publisher.disconnect()
        wait(for: [disconnected], timeout: 5)
        withExtendedLifetime(publisher) {}
    }

    private func window(rms: Double) -> MotionWindow {
        let metrics = MotionWindow.Measurements(rms: rms, peak: 0.1, crest: 2, roll: 0, pitch: 0, impact: false)
        return MotionWindow(endTimestamp: 1, measurements: metrics, issue: nil, vibrating: false)
    }
}
