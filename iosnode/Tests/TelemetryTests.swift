import Foundation
import XCTest

final class TelemetryTests: XCTestCase {
    private let session = TelemetrySession(
        id: UUID(uuidString: "8198687e-2873-4a53-90ef-68156dbad142")!, deployment: "stationary"
    )

    private func fixture(_ name: String) throws -> NSDictionary {
        let url = try XCTUnwrap(Bundle(for: TelemetryTests.self).url(
            forResource: name, withExtension: "json", subdirectory: "mqtt"
        ))
        return try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? NSDictionary)
    }

    private func assertEnvelope(
        _ name: String, _ kind: TelemetryKind, sequence: UInt64, data: [String: Any],
        quality: [String: Any]? = nil, file: StaticString = #filePath, line: UInt = #line
    ) throws {
        let fixture = try fixture(name)
        let date = Date(timeIntervalSince1970: 1_797_683_696)
        let time = MeasurementTime(uptime: 128, date: date)
        let body = try TelemetryJSON.envelope(
            kind, settings: MQTTSettings(), session: session, sequence: sequence, time: time, data: data, quality: quality
        )
        let value = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(body.utf8)) as? NSDictionary)
        XCTAssertEqual(value, fixture, file: file, line: line)
    }

    func testMotionSerializationMatchesFixtures() throws {
        let measurements = MotionWindow.Measurements(
            rms: 0.0125, peak: 0.05, crest: 4, roll: 1.25, pitch: -2.5, impact: false
        )
        let valid = MotionWindow(endTimestamp: 128, measurements: measurements, issue: nil, vibrating: false)
        let invalid = MotionWindow(endTimestamp: 128, measurements: nil, issue: .timing, vibrating: true,
                                   impactEvents: 3, vibrationEvents: 1,
                                   sampleCount: 42, expectedSamples: 100, maximumSampleGap: 0.5)
        try assertEnvelope("ios_motion", .motion, sequence: 1, data: TelemetryJSON.motion(valid))
        try assertEnvelope("ios_motion_invalid", .motion, sequence: 2, data: TelemetryJSON.motion(invalid),
                           quality: TelemetryJSON.quality(invalid))
    }

    func testEnvironmentAndLocationSerializationMatchFixtures() throws {
        try assertEnvelope("ios_environment", .environment, sequence: 3, data: ["pressure_hpa": 1008.42])
        try assertEnvelope("ios_position", .position, sequence: 4, data: [
            "latitude_deg": 10.77, "longitude_deg": 106.69, "horizontal_accuracy_m": 8.25,
            "altitude_m": 12.5, "fix_at": "2026-12-19T12:34:56.000Z", "fix_age_s": 0.5, "valid": true
        ])
    }

    func testMotionWithoutUsableGravityAndOfflineWill() throws {
        let measurements = MotionWindow.Measurements(
            rms: 0.0125, peak: 0.05, crest: 4, roll: nil, pitch: nil, impact: false
        )
        let window = MotionWindow(endTimestamp: 128, measurements: measurements, issue: nil, vibrating: false)
        try assertEnvelope("ios_motion_degraded", .motion, sequence: 1, data: TelemetryJSON.motion(window))

        let will = try TelemetryJSON.status(MQTTSettings(), online: false, reason: "connection_lost")
        let decoded = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(will.utf8)) as? NSDictionary)
        XCTAssertEqual(decoded, try fixture("ios_status"))
    }

    func testSharedGatewayMotionFields() throws {
        let gateway = try fixture("gateway_motion")
        let phone = try fixture("ios_motion")
        XCTAssertEqual(gateway["source"] as? String, "gateway")
        XCTAssertEqual(phone["source"] as? String, "ios")
        let gatewayData = try XCTUnwrap(gateway["data"] as? NSDictionary)
        let phoneData = try XCTUnwrap(phone["data"] as? NSDictionary)
        for key in ["rms_g", "peak_g", "roll_deg", "pitch_deg", "valid", "impact", "vibration_active",
                    "impact_events", "vibration_events"] {
            XCTAssertNotNil(gatewayData[key])
            XCTAssertNotNil(phoneData[key])
        }
        XCTAssertNil(phone["mcu_uptime_ms"])
        XCTAssertNil(phone["received_at"])
    }

    func testStatusIdentityForConnectShutdownAndWill() throws {
        for reason in ["connected", "shutdown", "connection_lost"] {
            let body = try TelemetryJSON.status(MQTTSettings(), online: reason == "connected", reason: reason)
            let status = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(body.utf8)) as? NSDictionary)
            XCTAssertEqual(status["source"] as? String, "ios")
            XCTAssertNil(status["message_type"])
            XCTAssertEqual(status["reason"] as? String, reason)
        }
    }

    func testCapabilitiesAndHealthFixtures() throws {
        let capabilities = ["accelerometer": true, "gyroscope": true, "device_motion": true,
                            "pressure": true, "location": true, "battery": true]
        let metadata = try TelemetryJSON.metadata(MQTTSettings(), capabilities: capabilities)
        let decoded = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(metadata.utf8)) as? NSDictionary)
        XCTAssertEqual(decoded, try fixture("ios_metadata"))
        var health: [String: Any] = [
            "effective_sample_rate_hz": 99.875, "gyro_rate_hz": NSNull(), "estimated_missed_motion_samples": 0,
            "battery_pct": 74.0, "motion_valid_windows": 120, "motion_invalid_windows": 1,
            "max_sample_gap_ms": 500, "max_processing_gap_ms": 500, "mqtt_submitted": 4,
            "mqtt_acknowledged": 4, "mqtt_sent_qos0": 0, "mqtt_pending": 0, "mqtt_expired": 0,
            "mqtt_capacity_drops": 0, "mqtt_dropped": 0, "mqtt_reconnects": 0, "foreground_absence_s": 0.5
        ]
        try assertEnvelope("ios_health", .health, sequence: 5, data: health)
        health["application_state"] = "background"
        health["background_monitoring_enabled"] = true
        health["background_location_enabled"] = true
        health["location_updates_paused"] = false
        health["last_motion_age_ms"] = 25
        SensorFreshness(lastValidMotion: 127, lastValidPressure: 127.5).addHealth(to: &health, now: 128)
        try assertEnvelope("ios_health_background", .health, sequence: 5, data: health)
    }

    func testFreshnessUsesLastValidCapture() {
        var data: [String: Any] = [:]
        SensorFreshness().addHealth(to: &data, now: 10)
        XCTAssertEqual(data["motion_stale"] as? Bool, true)
        XCTAssertEqual(data["environment_stale"] as? Bool, true)
        XCTAssertTrue(data["last_pressure_age_s"] is NSNull)
        let state = SensorFreshness(lastValidMotion: 6, lastValidPressure: 5)
        state.addHealth(to: &data, now: 10)
        XCTAssertEqual(data["motion_stale"] as? Bool, false)
        XCTAssertEqual(data["environment_stale"] as? Bool, false)
        state.addHealth(to: &data, now: 11)
        XCTAssertEqual(data["motion_stale"] as? Bool, true)
        XCTAssertEqual(data["environment_stale"] as? Bool, true)
        XCTAssertEqual(data["last_pressure_age_s"] as? Double, 6)
    }

    func testBackgroundRequiresOptInAndUnpausedLocation() {
        var context = MonitoringContext(applicationState: .background)
        XCTAssertFalse(context.canRun)
        context.backgroundMonitoringEnabled = true
        XCTAssertFalse(context.canRun)
        context.backgroundLocationEnabled = true
        XCTAssertTrue(context.canRun)
        context.locationUpdatesPaused = true
        XCTAssertFalse(context.canRun)
        context.locationUpdatesPaused = false
        context.backgroundMonitoringEnabled = false
        XCTAssertFalse(context.canRun)
        context.applicationState = .active
        XCTAssertTrue(context.canRun)
    }

    func testQueueKeepsFreshRecordsAndIdentities() {
        var queue = TelemetryQueue()
        func record(_ kind: TelemetryKind, age: Double, identity: String) -> PendingTelemetry {
            PendingTelemetry(kind: kind, body: identity, measuredUptime: age)
        }
        queue.append(record(.motion, age: 1, identity: "oldest"), capacity: 2, now: 20, maxAge: 60)
        queue.append(record(.motion, age: 10, identity: "retained"), capacity: 2, now: 20, maxAge: 60)
        queue.append(record(.position, age: 20, identity: "location"), capacity: 2, now: 20, maxAge: 60)
        XCTAssertEqual(queue.capacityDrops, 1)
        queue.append(record(.motion, age: 0, identity: "stale"), capacity: 2, now: 61, maxAge: 60)
        XCTAssertEqual(queue.capacityDrops, 1)
        XCTAssertEqual(queue.expired, 1)
        let sent = queue.next()!
        queue.restore(sent, capacity: 2, now: 61, maxAge: 60)
        XCTAssertEqual(queue.records.first?.body, "retained")
        queue.expire(now: 71, maxAge: 60)
        XCTAssertEqual(queue.expired, 2)
        queue.clear(positionOnly: true)
        XCTAssertEqual(queue.discarded, 1)
        XCTAssertTrue(queue.records.isEmpty)
        queue.append(record(.motion, age: 71, identity: "inflight reserves capacity"), capacity: 0, now: 71, maxAge: 60)
        XCTAssertEqual(queue.capacityDrops, 2)
    }

    func testInvalidFinalizationDoesNotBackfillWindowsAcrossGap() throws {
        var processor = MotionProcessor(requestedHz: 100)
        let down = Vector3(x: 0, y: 0, z: -1)
        XCTAssertNil(processor.ingest(timestamp: 20, acceleration: down))
        let closed = try XCTUnwrap(processor.ingest(timestamp: 25, acceleration: down))
        XCTAssertEqual(closed.endTimestamp, 21)
        XCTAssertNil(closed.measurements)
        XCTAssertEqual(closed.sampleCount, 1)
        XCTAssertEqual(closed.maximumSampleGap, 5)
        XCTAssertNil(processor.ingest(timestamp: 25.01, acceleration: down))
    }
}
