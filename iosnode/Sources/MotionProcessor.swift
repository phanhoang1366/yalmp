import Foundation

struct Vector3: Equatable {
    let x: Double
    let y: Double
    let z: Double

    var isFinite: Bool { x.isFinite && y.isFinite && z.isFinite }
    var magnitude: Double { hypot(hypot(x, y), z) }

    static func + (lhs: Self, rhs: Self) -> Self {
        Self(x: lhs.x + rhs.x, y: lhs.y + rhs.y, z: lhs.z + rhs.z)
    }

    static func - (lhs: Self, rhs: Self) -> Self {
        Self(x: lhs.x - rhs.x, y: lhs.y - rhs.y, z: lhs.z - rhs.z)
    }

    static func * (lhs: Self, rhs: Double) -> Self {
        Self(x: lhs.x * rhs, y: lhs.y * rhs, z: lhs.z * rhs)
    }
}

struct MotionWindow {
    struct Measurements {
        let rms: Double
        let peak: Double
        let crest: Double
        let roll: Double?
        let pitch: Double?
        let impact: Bool
    }

    enum Issue: String {
        case interrupted = "Sampling interrupted"
        case invalidSample = "Invalid sample"
        case timing = "Sample timestamp gap or reversal"
        case coverage = "Insufficient sample coverage"
    }

    let endTimestamp: TimeInterval?
    let measurements: Measurements?
    let issue: Issue?
    let vibrating: Bool?
    var impactEvents: UInt32 = 0
    var vibrationEvents: UInt32 = 0
    var sampleCount = 0
    var expectedSamples = 0
    var maximumSampleGap: TimeInterval = 0
}

struct MotionRules: Codable, Equatable {
    var maximumGapMilliseconds = 100
    var minimumCoveragePercent = 80
    var impactMillig = 100
    var triggerMillig = 25
    var releaseMillig = 12
    var triggerSeconds = 3
    var releaseSeconds = 5

    var maximumGap: TimeInterval { Double(maximumGapMilliseconds) / 1000 }
}

struct MotionProcessor {
    private let rules: MotionRules
    private let requestedHz: Int
    private let minimumSamples: Int
    private var windowStart: TimeInterval?
    private var previousTimestamp: TimeInterval?
    private var previousMagnitude = 0.0
    private var gravityEstimate: Vector3?
    private var samples = 0
    private var peak = 0.0
    private var energy = 0.0
    private var duration = 0.0
    private var maximumSampleGap = 0.0
    private var aboveThreshold = 0
    private var belowThreshold = 0
    private var vibrating: Bool?
    private var impactEvents: UInt32 = 0
    private var vibrationEvents: UInt32 = 0

    init(requestedHz: Int, rules: MotionRules = MotionRules()) {
        self.rules = rules
        self.requestedHz = requestedHz
        minimumSamples = Int(ceil(Double(requestedHz) * Double(rules.minimumCoveragePercent) / 100))
    }

    mutating func ingest(timestamp: TimeInterval, acceleration: Vector3) -> MotionWindow? {
        ingest(timestamp: timestamp, acceleration: acceleration, motion: nil)
    }

    mutating func ingest(timestamp: TimeInterval, gravity: Vector3, userAcceleration: Vector3) -> MotionWindow? {
        ingest(timestamp: timestamp, acceleration: gravity, motion: userAcceleration)
    }

    mutating func interrupt(at timestamp: TimeInterval? = nil) -> MotionWindow {
        if let timestamp, let previousTimestamp {
            maximumSampleGap = max(maximumSampleGap, timestamp - previousTimestamp)
        }
        return invalidate(.interrupted, at: timestamp)
    }

    private mutating func ingest(
        timestamp: TimeInterval,
        acceleration: Vector3,
        motion: Vector3?
    ) -> MotionWindow? {
        guard timestamp.isFinite, acceleration.isFinite, motion?.isFinite ?? true else {
            return invalidate(.invalidSample)
        }

        var result: MotionWindow?
        if let previousTimestamp {
            let dt = timestamp - previousTimestamp
            if dt <= 0 {
                return invalidate(.timing)
            }
            if dt > rules.maximumGap + 1e-9 {
                maximumSampleGap = max(maximumSampleGap, dt)
                result = invalidate(.timing, at: timestamp)
            } else {
                maximumSampleGap = max(maximumSampleGap, dt)
            }
        }

        let gravity: Vector3
        let dynamic: Vector3
        if let motion {
            gravity = acceleration
            dynamic = motion
        } else {
            if let estimate = gravityEstimate, let previousTimestamp {
                let alpha = 1 - exp(-Double.pi * (timestamp - previousTimestamp))
                gravity = estimate + (acceleration - estimate) * alpha
            } else {
                gravity = acceleration
            }
            dynamic = acceleration - gravity
        }

        if let start = windowStart, let previousTimestamp {
            let end = start + 1
            // Hold each sample until the next timestamp and split its energy at the window boundary.
            if timestamp >= end - 1e-9 {
                accumulate(seconds: max(0, min(timestamp, end) - previousTimestamp))
                result = finish(end: end, gravity: gravityEstimate ?? gravity)
                resetWindow(start: end)
                maximumSampleGap = timestamp - previousTimestamp
                accumulate(seconds: max(0, timestamp - end))
            } else {
                accumulate(seconds: timestamp - previousTimestamp)
            }
        } else {
            resetWindow(start: timestamp)
        }

        previousMagnitude = dynamic.magnitude
        previousTimestamp = timestamp
        gravityEstimate = gravity
        samples += 1
        peak = max(peak, previousMagnitude)
        return result
    }

    private mutating func accumulate(seconds: TimeInterval) {
        duration += seconds
        energy += previousMagnitude * previousMagnitude * seconds
    }

    private mutating func finish(end: TimeInterval, gravity: Vector3) -> MotionWindow {
        guard samples >= minimumSamples, duration > 0 else {
            aboveThreshold = 0
            belowThreshold = 0
            return window(end: end, measurements: nil, issue: .coverage)
        }

        let rms = sqrt(energy / duration)
        aboveThreshold = rms >= Double(rules.triggerMillig) / 1000 ? min(rules.triggerSeconds, aboveThreshold + 1) : 0
        belowThreshold = rms <= Double(rules.releaseMillig) / 1000 ? min(rules.releaseSeconds, belowThreshold + 1) : 0
        if vibrating == nil || belowThreshold == rules.releaseSeconds { vibrating = false }
        if aboveThreshold == rules.triggerSeconds && vibrating != true {
            vibrating = true
            vibrationEvents &+= 1
        }

        // Core Motion gravity points down. Use its opposite so face-up is level.
        let up = gravity * -1
        let hasOrientation = up.magnitude > 0.001
        let measurements = MotionWindow.Measurements(
            rms: rms,
            peak: peak,
            crest: rms > 0.001 ? peak / rms : 0,
            roll: hasOrientation ? atan2(up.y, up.z) * 180 / .pi : nil,
            pitch: hasOrientation ? atan2(-up.x, hypot(up.y, up.z)) * 180 / .pi : nil,
            impact: peak >= Double(rules.impactMillig) / 1000
        )
        if measurements.impact { impactEvents &+= 1 }
        return window(end: end, measurements: measurements, issue: nil)
    }

    private func window(
        end: TimeInterval?, measurements: MotionWindow.Measurements?, issue: MotionWindow.Issue?
    ) -> MotionWindow {
        MotionWindow(endTimestamp: end, measurements: measurements, issue: issue, vibrating: vibrating,
                     impactEvents: impactEvents, vibrationEvents: vibrationEvents,
                     sampleCount: samples, expectedSamples: requestedHz, maximumSampleGap: maximumSampleGap)
    }

    private mutating func invalidate(_ issue: MotionWindow.Issue, at timestamp: TimeInterval? = nil) -> MotionWindow {
        let end = windowStart.map { min($0 + 1, max(previousTimestamp ?? $0, timestamp ?? $0)) }
        let result = window(end: end, measurements: nil, issue: issue)
        resetWindow(start: nil)
        previousTimestamp = nil
        gravityEstimate = nil
        aboveThreshold = 0
        belowThreshold = 0
        return result
    }

    private mutating func resetWindow(start: TimeInterval?) {
        windowStart = start
        samples = 0
        peak = 0
        energy = 0
        duration = 0
        maximumSampleGap = 0
    }
}
