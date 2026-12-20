import Foundation

struct MQTTSettings: Codable, Equatable {
    var enabled = false
    var host = ""
    var port = 8883
    var tls = true
    var clientID = "slopewatch-iphone6s-01"
    var nodeID = "iphone6s-01"
    var siteID = ""
    var qos = 1
    var environmentSeconds = 5
    var healthSeconds = 10
    var publishLocation = false
    var queueCapacity = 128
    var maximumAgeSeconds = 60

    var validationError: String? {
        if host.isEmpty || host.contains(where: { $0.isWhitespace }) || host.contains("/") {
            return "Enter a broker hostname or IP address."
        }
        if !(1...65535).contains(port) { return "Enter a port between 1 and 65535." }
        if nodeID.range(of: #"^[A-Za-z0-9_.-]{1,64}$"#, options: .regularExpression) == nil {
            return "Use 1–64 ASCII letters, digits, dots, underscores or hyphens in the node ID."
        }
        if clientID.isEmpty || clientID.utf8.count > 128 || clientID.contains("\0") {
            return "Enter a client ID of 1–128 UTF-8 bytes."
        }
        if !(0...1).contains(qos) || !(1...128).contains(queueCapacity) || !(1...300).contains(maximumAgeSeconds)
            || !(1...60).contains(environmentSeconds) || !(1...60).contains(healthSeconds) {
            return "Check publication intervals and queue limits."
        }
        return nil
    }
}

struct MeasurementTime {
    let uptime: TimeInterval
    let date: Date

    static func now() -> Self {
        Self(uptime: ProcessInfo.processInfo.systemUptime, date: Date())
    }

    static func fromUptime(_ uptime: TimeInterval) -> Self {
        let anchor = now()
        return Self(uptime: uptime, date: anchor.date.addingTimeInterval(uptime - anchor.uptime))
    }

    static func fromDate(_ date: Date) -> Self {
        let anchor = now()
        return Self(uptime: max(0, anchor.uptime + date.timeIntervalSince(anchor.date)), date: date)
    }
}

enum TelemetryKind: String {
    case motion = "MOT"
    case environment = "ENV"
    case position = "POS"
    case health = "HEALTH"

    var suffix: String {
        switch self {
        case .motion: return "telemetry/motion"
        case .environment: return "telemetry/environment"
        case .position: return "telemetry/position"
        case .health: return "diagnostics"
        }
    }
}

struct TelemetrySession {
    let id: UUID
    let deployment: String
}

struct MonitoringContext: Equatable {
    enum ApplicationState: String {
        case active, inactive, background
    }

    var applicationState: ApplicationState = .active
    var backgroundMonitoringEnabled = false
    var backgroundLocationEnabled = false
    var locationUpdatesPaused = false

    var canRunInBackground: Bool {
        backgroundMonitoringEnabled && backgroundLocationEnabled && !locationUpdatesPaused
    }

    var canRun: Bool { applicationState != .background || canRunInBackground }
}

struct SensorFreshness {
    static let pressureLimit: TimeInterval = 5
    var lastValidMotion: TimeInterval?
    var lastValidPressure: TimeInterval?

    func addHealth(to data: inout [String: Any], now: TimeInterval) {
        let pressureAge = lastValidPressure.map { max(0, now - $0) }
        data["last_pressure_age_s"] = TelemetryJSON.nullable(pressureAge)
        data["environment_stale"] = pressureAge.map { $0 > Self.pressureLimit } ?? true
        data["motion_stale"] = lastValidMotion.map { now - $0 > 4 } ?? true
    }
}

enum TelemetryJSON {
    static func nullable<T>(_ value: T?) -> Any {
        if let value { return value }
        return NSNull()
    }

    static func timestamp(_ date: Date) -> String {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return formatter.string(from: date)
    }

    static func encode(_ object: [String: Any]) throws -> String {
        let bytes = try JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])
        return String(decoding: bytes, as: UTF8.self)
    }

    static func identity(_ settings: MQTTSettings) -> [String: Any] {
        var result: [String: Any] = ["schema_version": 1, "node_id": settings.nodeID]
        if !settings.siteID.isEmpty { result["site_id"] = settings.siteID }
        return result
    }

    static func metadata(_ settings: MQTTSettings, capabilities: [String: Bool]) throws -> String {
        var payload = identity(settings)
        payload["source"] = "ios"
        payload["capabilities"] = capabilities
        return try encode(payload)
    }

    static func status(_ settings: MQTTSettings, online: Bool, reason: String) throws -> String {
        var payload = identity(settings)
        payload["online"] = online
        payload["reason"] = reason
        return try encode(payload)
    }

    static func envelope(
        _ kind: TelemetryKind, settings: MQTTSettings, session: TelemetrySession, sequence: UInt64,
        time: MeasurementTime, data: [String: Any], quality: [String: Any]? = nil
    ) throws -> String {
        var payload = identity(settings)
        payload["message_type"] = kind.rawValue
        payload["sequence"] = sequence
        payload["session_id"] = session.id.uuidString.lowercased()
        payload["deployment_mode"] = session.deployment
        payload["source_uptime_ms"] = Int64(max(0, time.uptime) * 1000)
        payload["measured_at"] = timestamp(time.date)
        payload["data"] = data
        if let quality { payload["quality"] = quality }
        return try encode(payload)
    }

    static func motion(_ window: MotionWindow) -> [String: Any] {
        let values = window.measurements
        return [
            "valid": values != nil,
            "rms_g": nullable(values?.rms),
            "peak_g": nullable(values?.peak),
            "roll_deg": nullable(values?.roll),
            "pitch_deg": nullable(values?.pitch),
            "crest_factor": nullable(values?.crest),
            "impact": nullable(values?.impact),
            "vibration_active": nullable(window.vibrating),
            "impact_events": window.impactEvents,
            "vibration_events": window.vibrationEvents
        ]
    }

    static func quality(_ window: MotionWindow) -> [String: Any]? {
        guard let issue = window.issue else { return nil }
        let reason: String
        switch issue {
        case .interrupted: reason = "sampling_interrupted"
        case .timing: reason = "sampling_gap"
        case .coverage: reason = "insufficient_coverage"
        case .invalidSample: reason = "invalid_sample"
        }
        return ["reason": reason, "sample_count": window.sampleCount,
                "expected_samples": window.expectedSamples, "max_sample_gap_ms": window.maximumSampleGap * 1000]
    }
}

struct PendingTelemetry {
    let kind: TelemetryKind
    let body: String
    let measuredUptime: TimeInterval
}

struct TelemetryQueue {
    private(set) var records: [PendingTelemetry] = []
    private(set) var expired = 0
    private(set) var capacityDrops = 0
    private(set) var discarded = 0

    mutating func expire(now: TimeInterval, maxAge: Int) {
        let count = records.count
        records.removeAll { now - $0.measuredUptime > Double(maxAge) }
        expired += count - records.count
    }

    mutating func append(_ record: PendingTelemetry, capacity: Int, now: TimeInterval, maxAge: Int) {
        expire(now: now, maxAge: maxAge)
        guard now - record.measuredUptime <= Double(maxAge) else {
            expired += 1
            return
        }
        guard capacity > 0 else {
            capacityDrops += 1
            return
        }
        if records.count >= capacity {
            records.removeFirst()
            capacityDrops += 1
        }
        records.append(record)
    }

    mutating func restore(_ record: PendingTelemetry, capacity: Int, now: TimeInterval, maxAge: Int) {
        expire(now: now, maxAge: maxAge)
        if now - record.measuredUptime > Double(maxAge) {
            expired += 1
        } else if records.count >= capacity {
            capacityDrops += 1
        } else {
            records.insert(record, at: 0)
        }
    }

    mutating func next() -> PendingTelemetry? {
        records.isEmpty ? nil : records.removeFirst()
    }

    mutating func clear(positionOnly: Bool = false) {
        let count = records.count
        records.removeAll { !positionOnly || $0.kind == .position }
        discarded += count - records.count
    }
}
