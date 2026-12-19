import CoreMotion
import Foundation

enum ProcessingMode: String, CaseIterable, Codable {
    case raw = "Raw accelerometer"
    case fusion = "Core Motion"
}

struct StreamStatus {
    var message = "Stopped"
    var rate: Double?
    var missed = 0
    var maximumSampleGap = 0.0
    private var firstTimestamp: TimeInterval?
    private(set) var lastTimestamp: TimeInterval?
    private var intervals = 0
    private var lastArrival: TimeInterval?

    mutating func sample(timestamp: TimeInterval, expectedHz: Int, arrival: TimeInterval) {
        guard timestamp.isFinite else { return }
        message = "Receiving"
        lastArrival = arrival
        if let lastTimestamp, timestamp > lastTimestamp, firstTimestamp != nil {
            intervals += 1
        } else {
            firstTimestamp = timestamp
            intervals = 0
            rate = nil
        }
        if let lastTimestamp, timestamp > lastTimestamp {
            let gap = timestamp - lastTimestamp
            maximumSampleGap = max(maximumSampleGap, gap)
            missed += max(0, Int(gap * Double(expectedHz) + 0.5) - 1)
        }
        if let firstTimestamp, timestamp - firstTimestamp >= 1 {
            rate = Double(intervals) / (timestamp - firstTimestamp)
            self.firstTimestamp = timestamp
            intervals = 0
        }
        lastTimestamp = timestamp
    }

    mutating func waiting(at time: TimeInterval) -> Bool {
        guard let lastArrival, time - lastArrival > 1, message == "Receiving" else { return false }
        message = "Waiting for samples"
        rate = nil
        firstTimestamp = nil
        return true
    }

    mutating func fail(_ error: Error) {
        message = error.localizedDescription
        rate = nil
        firstTimestamp = nil
    }
}

struct SensorSnapshot {
    var accelerometer = StreamStatus()
    var gyro = StreamStatus()
    var fusion = StreamStatus()
    var rawAcceleration: Vector3?
    var rotationRate: Vector3?
    var gravity: Vector3?
    var userAcceleration: Vector3?
    var pressure: Double?
    var pressureTimestamp: TimeInterval?
    var pressureStatus = "Stopped"
    var pressureAuthorization = "Unknown"
    var motion: MotionWindow?
    var capabilities: [String: Bool] = [:]
    var maximumProcessingGap = 0.0
}

final class MotionSensors {
    private let queue = DispatchQueue(label: "org.slopewatch.sensors", qos: .userInitiated)
    private let callbacks = OperationQueue()
    private let manager = CMMotionManager()
    private let altimeter = CMAltimeter()
    private var timer: DispatchSourceTimer?
    private var session: UUID?
    private var snapshot = SensorSnapshot()
    private var processor = MotionProcessor(requestedHz: 100)
    private var lastMotionArrival: TimeInterval?
    private var lastPressureArrival: TimeInterval?
    private var motionInterrupted = false
    private var dashboardVisible = true
    private var windowHandler: ((MotionWindow, MeasurementTime) -> Void)?
    private var pressureHandler: ((Double?, MeasurementTime) -> Void)?

    init() {
        callbacks.maxConcurrentOperationCount = 1
        callbacks.underlyingQueue = queue
    }

    func start(
        session: UUID,
        motionHz: Int,
        gyroHz: Int,
        mode: ProcessingMode,
        rules: MotionRules,
        onWindow: @escaping (MotionWindow, MeasurementTime) -> Void,
        onPressure: @escaping (Double?, MeasurementTime) -> Void,
        publish: @escaping (SensorSnapshot) -> Void
    ) {
        queue.async {
            self.stopStreams()
            self.session = session
            self.snapshot = SensorSnapshot()
            self.snapshot.capabilities = [
                "accelerometer": self.manager.isAccelerometerAvailable,
                "gyroscope": self.manager.isGyroAvailable,
                "device_motion": self.manager.isDeviceMotionAvailable,
                "pressure": CMAltimeter.isRelativeAltitudeAvailable()
            ]
            self.windowHandler = onWindow
            self.pressureHandler = onPressure
            self.processor = MotionProcessor(requestedHz: motionHz, rules: rules)
            self.lastMotionArrival = nil
            self.lastPressureArrival = nil
            self.motionInterrupted = false
            self.startAccelerometer(session: session, hz: motionHz, process: mode == .raw)
            if mode == .fusion {
                self.startGyroscope(session: session, hz: gyroHz)
                self.startFusion(session: session, hz: motionHz)
            } else {
                self.snapshot.gyro.message = "Off in raw mode"
                self.snapshot.fusion.message = "Off in raw mode"
            }
            self.startPressure(session: session)

            let timer = DispatchSource.makeTimerSource(queue: self.queue)
            timer.schedule(deadline: .now(), repeating: .milliseconds(200), leeway: .milliseconds(25))
            var lastSnapshotAt = -Double.infinity
            timer.setEventHandler { [weak self] in
                guard let self, self.session == session else { return }
                self.checkFreshness(maximumMotionGap: rules.maximumGap)
                let now = ProcessInfo.processInfo.systemUptime
                guard self.dashboardVisible || now - lastSnapshotAt >= 1 else { return }
                lastSnapshotAt = now
                publish(self.snapshot)
            }
            self.timer = timer
            timer.resume()
        }
    }

    func stop() {
        queue.async { self.stopStreams() }
    }

    func setDashboardVisible(_ visible: Bool) {
        queue.async { self.dashboardVisible = visible }
    }

    private func stopStreams() {
        session = nil
        timer?.cancel()
        timer = nil
        windowHandler = nil
        pressureHandler = nil
        manager.stopAccelerometerUpdates()
        manager.stopGyroUpdates()
        manager.stopDeviceMotionUpdates()
        altimeter.stopRelativeAltitudeUpdates()
    }

    private func startAccelerometer(session: UUID, hz: Int, process: Bool) {
        snapshot.accelerometer.message = manager.isAccelerometerAvailable ? "Waiting for samples" : "Unavailable"
        guard manager.isAccelerometerAvailable else { return }
        manager.accelerometerUpdateInterval = 1 / Double(hz)
        manager.startAccelerometerUpdates(to: callbacks) { [weak self] data, error in
            guard let self, self.session == session else { return }
            if let error {
                self.snapshot.accelerometer.fail(error)
                self.snapshot.rawAcceleration = nil
                if process { self.interruptMotion() }
                return
            }
            guard let data else { return }
            let arrival = ProcessInfo.processInfo.systemUptime
            let acceleration = Vector3(data.acceleration)
            self.snapshot.accelerometer.sample(timestamp: data.timestamp, expectedHz: hz, arrival: arrival)
            self.snapshot.rawAcceleration = acceleration.isFinite ? acceleration : nil
            if process {
                self.recordMotionArrival(arrival)
                if let window = self.processor.ingest(timestamp: data.timestamp, acceleration: acceleration) {
                    self.deliver(window)
                }
            }
        }
    }

    private func startGyroscope(session: UUID, hz: Int) {
        snapshot.gyro.message = manager.isGyroAvailable ? "Waiting for samples" : "Unavailable"
        guard manager.isGyroAvailable else { return }
        manager.gyroUpdateInterval = 1 / Double(hz)
        manager.startGyroUpdates(to: callbacks) { [weak self] data, error in
            guard let self, self.session == session else { return }
            if let error {
                self.snapshot.gyro.fail(error)
                self.snapshot.rotationRate = nil
                return
            }
            guard let data else { return }
            let rate = data.rotationRate
            let vector = Vector3(x: rate.x, y: rate.y, z: rate.z)
            self.snapshot.rotationRate = vector.isFinite ? vector : nil
            self.snapshot.gyro.sample(
                timestamp: data.timestamp, expectedHz: hz, arrival: ProcessInfo.processInfo.systemUptime
            )
        }
    }

    private func startFusion(session: UUID, hz: Int) {
        snapshot.fusion.message = manager.isDeviceMotionAvailable ? "Waiting for samples" : "Unavailable"
        guard manager.isDeviceMotionAvailable else { return }
        manager.deviceMotionUpdateInterval = 1 / Double(hz)
        manager.startDeviceMotionUpdates(to: callbacks) { [weak self] data, error in
            guard let self, self.session == session else { return }
            if let error {
                self.snapshot.fusion.fail(error)
                self.snapshot.gravity = nil
                self.snapshot.userAcceleration = nil
                self.interruptMotion()
                return
            }
            guard let data else { return }
            let arrival = ProcessInfo.processInfo.systemUptime
            let gravity = Vector3(data.gravity)
            let acceleration = Vector3(data.userAcceleration)
            self.snapshot.fusion.sample(timestamp: data.timestamp, expectedHz: hz, arrival: arrival)
            self.snapshot.gravity = gravity.isFinite ? gravity : nil
            self.snapshot.userAcceleration = acceleration.isFinite ? acceleration : nil
            self.recordMotionArrival(arrival)
            if let window = self.processor.ingest(
                timestamp: data.timestamp, gravity: gravity, userAcceleration: acceleration
            ) {
                self.deliver(window)
            }
        }
    }

    private func startPressure(session: UUID) {
        let authorization = CMAltimeter.authorizationStatus()
        snapshot.pressureAuthorization = Self.label(authorization)
        guard CMAltimeter.isRelativeAltitudeAvailable() else {
            snapshot.pressureStatus = "Unavailable"
            return
        }
        guard authorization != .denied, authorization != .restricted else {
            snapshot.pressureStatus = Self.label(authorization)
            return
        }

        snapshot.pressureStatus = "Waiting for samples"
        altimeter.startRelativeAltitudeUpdates(to: callbacks) { [weak self] data, error in
            guard let self, self.session == session else { return }
            self.snapshot.pressureAuthorization = Self.label(CMAltimeter.authorizationStatus())
            if let error {
                self.snapshot.pressureStatus = error.localizedDescription
                self.snapshot.pressure = nil
                self.snapshot.pressureTimestamp = nil
                self.pressureHandler?(nil, .now())
                return
            }
            guard let data else { return }
            let pressure = data.pressure.doubleValue * 10
            self.snapshot.pressure = pressure.isFinite && pressure > 0 && data.timestamp.isFinite ? pressure : nil
            self.snapshot.pressureTimestamp = self.snapshot.pressure == nil ? nil : data.timestamp
            let time = self.snapshot.pressureTimestamp.map { MeasurementTime.fromUptime($0) } ?? .now()
            self.pressureHandler?(self.snapshot.pressure, time)
            self.snapshot.pressureStatus = self.snapshot.pressure == nil ? "Invalid sample" : "Receiving"
            self.lastPressureArrival = ProcessInfo.processInfo.systemUptime
        }
    }

    private func checkFreshness(maximumMotionGap: TimeInterval) {
        let now = ProcessInfo.processInfo.systemUptime
        if let lastMotionArrival, now - lastMotionArrival > maximumMotionGap {
            interruptMotion()
        }
        if snapshot.accelerometer.waiting(at: now) { snapshot.rawAcceleration = nil }
        if snapshot.gyro.waiting(at: now) { snapshot.rotationRate = nil }
        if snapshot.fusion.waiting(at: now) {
            snapshot.gravity = nil
            snapshot.userAcceleration = nil
        }
        if let lastPressureArrival, now - lastPressureArrival > 5, snapshot.pressureStatus == "Receiving" {
            snapshot.pressure = nil
            snapshot.pressureTimestamp = nil
            snapshot.pressureStatus = "Waiting for samples"
            pressureHandler?(nil, .now())
        }
    }

    private func interruptMotion() {
        guard !motionInterrupted else { return }
        motionInterrupted = true
        let window = processor.interrupt(at: ProcessInfo.processInfo.systemUptime)
        deliver(window)
    }

    private func deliver(_ window: MotionWindow) {
        snapshot.motion = window
        if let timestamp = window.endTimestamp {
            windowHandler?(window, .fromUptime(timestamp))
        }
    }

    private func recordMotionArrival(_ arrival: TimeInterval) {
        if let lastMotionArrival {
            snapshot.maximumProcessingGap = max(snapshot.maximumProcessingGap, arrival - lastMotionArrival)
        }
        lastMotionArrival = arrival
        motionInterrupted = false
    }

    private static func label(_ status: CMAuthorizationStatus) -> String {
        switch status {
        case .authorized: return "Authorized"
        case .denied: return "Denied"
        case .restricted: return "Restricted"
        case .notDetermined: return "Not determined"
        @unknown default: return "Unknown"
        }
    }
}

private extension Vector3 {
    init(_ value: CMAcceleration) {
        self.init(x: value.x, y: value.y, z: value.z)
    }
}
