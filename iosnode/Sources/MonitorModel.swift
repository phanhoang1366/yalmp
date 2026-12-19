import CoreLocation
import SwiftUI
import UIKit

enum DeploymentMode: String, CaseIterable, Codable {
    case stationary = "Stationary"
    case portable = "Portable"
}

enum LocationMode: String, CaseIterable, Codable {
    case disabled = "Disabled"
    case startup = "Startup only"
    case portable = "Portable · 60 s"
    case balanced = "Balanced · 5 min"
    case powerSaving = "Power saving · 15 min"
    case continuous = "Continuous"

    var interval: TimeInterval? {
        switch self {
        case .portable: return 60
        case .balanced: return 300
        case .powerSaving: return 900
        case .disabled, .startup, .continuous: return nil
        }
    }
}

struct AcquisitionSettings: Codable, Equatable {
    var motionHz = 100
    var gyroHz = 50
    var processing = ProcessingMode.raw
    var deployment = DeploymentMode.stationary
    var keepScreenAwake = false
    private var collectLocation: Bool? = nil // Decodes the previous location toggle.
    private var locationPolicy: LocationMode? = nil
    private var backgroundMonitoringPreference: Bool? = nil
    var locationMode: LocationMode {
        get { locationPolicy ?? (collectLocation == false ? .disabled : .balanced) }
        set {
            locationPolicy = newValue
            collectLocation = nil
            if newValue != .continuous { backgroundMonitoringPreference = nil }
        }
    }
    var allowBackgroundMonitoring: Bool {
        get { locationMode == .continuous && backgroundMonitoringPreference == true }
        set { backgroundMonitoringPreference = locationMode == .continuous && newValue }
    }
    var locationFreshnessSeconds = 30
    var motionRules = MotionRules()

    init() {}
}

struct LocationReading {
    let fix: CLLocation
    let age: TimeInterval
}

struct BatteryReading {
    let percentage: Double?
    let state: String
}

struct DiagnosticEntry: Identifiable {
    let id = UUID()
    let timestamp = Date()
    let message: String
}

@MainActor
final class MonitorModel: NSObject, ObservableObject, @preconcurrency CLLocationManagerDelegate {
    @Published var settings: AcquisitionSettings {
        didSet {
            guard oldValue != settings else { return }
            if let data = try? JSONEncoder().encode(settings) {
                defaults.set(data, forKey: Self.settingsKey)
            }
            let restart = oldValue.motionHz != settings.motionHz || oldValue.gyroHz != settings.gyroHz
                || oldValue.processing != settings.processing || oldValue.deployment != settings.deployment
                || oldValue.motionRules != settings.motionRules
            if session != nil, restart {
                stop(message: "Settings changed")
                start()
            } else if session != nil, oldValue.locationMode != settings.locationMode
                        || oldValue.allowBackgroundMonitoring != settings.allowBackgroundMonitoring {
                resetLocation()
                updateLocationAuthorization(requestPermission: true)
                stopIfBackgroundLocationUnavailable()
            }
            updateMonitoringContext()
            updateIdleTimer()
        }
    }
    @Published private(set) var session: UUID?
    @Published private(set) var sensors = SensorSnapshot()
    @Published private(set) var location: LocationReading?
    @Published private(set) var locationStatus = "Stopped"
    @Published private(set) var locationAuthorization = "Unknown"
    @Published private(set) var locationRequestInFlight = false
    @Published private(set) var battery: BatteryReading?
    @Published private(set) var monitoring = MonitoringContext()
    @Published private(set) var log: [DiagnosticEntry] = []
    @Published var mqttSettings: MQTTSettings {
        didSet {
            if let data = try? JSONEncoder().encode(mqttSettings) {
                defaults.set(data, forKey: Self.mqttSettingsKey)
            }
            if oldValue.enabled && !mqttSettings.enabled { mqtt.disconnect() }
            if oldValue.publishLocation != mqttSettings.publishLocation {
                mqtt.setLocationConsent(mqttSettings.publishLocation)
            }
        }
    }
    @Published var mqttCredentials: MQTTCredentials
    @Published private(set) var mqttDiagnostics = MQTTDiagnostics()
    @Published private(set) var mqttSetupMessage: String?

    private static let settingsKey = "SlopeWatch.acquisitionSettings"
    private static let mqttSettingsKey = "SlopeWatch.mqttSettings"
    private let defaults: UserDefaults
    private let motionSensors = MotionSensors()
    private lazy var mqtt = MQTTPublisher { [weak self] diagnostics in
        DispatchQueue.main.async {
            guard let self, self.lifecycleState != .background else { return }
            self.mqttDiagnostics = diagnostics
        }
    }
    private var locationManager = CLLocationManager()
    private var locationTimer: Task<Void, Never>?
    private var locationRunning = false
    private var locationUpdatesPaused = false
    private var retryingLocation = false
    private var nextRegularFixAt: TimeInterval?
    private var latestFix: CLLocation?
    private var latestPositionTimestamp: Date?
    private var lastSensorReport: TimeInterval = -.infinity
    private var lastBatteryPoll: TimeInterval?
    private var latestBattery: BatteryReading?
    private var previousIdleTimer: Bool?
    private var previousBatteryMonitoring: Bool?
    private var lifecycleState: MonitoringContext.ApplicationState = .active

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        mqttSettings = defaults.data(forKey: Self.mqttSettingsKey)
            .flatMap { try? JSONDecoder().decode(MQTTSettings.self, from: $0) } ?? MQTTSettings()
        mqttCredentials = MQTTCredentials.load()
        if let data = defaults.data(forKey: Self.settingsKey),
           let stored = try? JSONDecoder().decode(AcquisitionSettings.self, from: data) {
            settings = stored
        } else {
            settings = AcquisitionSettings()
        }
        super.init()
        updateLocationAuthorization()
        appendLog("Dashboard opened")
    }

    func connectMQTT() {
        guard mqttSettings.enabled else { return }
        if let error = mqttSettings.validationError {
            mqttSetupMessage = error
            return
        }
        if mqttCredentials.username.isEmpty, !mqttCredentials.password.isEmpty {
            mqttSetupMessage = "Enter a username when using a broker password."
            return
        }
        mqttSetupMessage = mqttCredentials.save() ? nil : "Keychain could not save the credentials for relaunch."
        mqtt.connect(mqttSettings, credentials: mqttCredentials)
    }

    func disconnectMQTT() {
        mqttSetupMessage = nil
        mqtt.disconnect()
    }

    func start() {
        guard session == nil else { return }
        let id = UUID()
        session = id
        let publisher = mqtt
        publisher.begin(TelemetrySession(id: id, deployment: settings.deployment.rawValue.lowercased()))
        latestPositionTimestamp = nil
        lastSensorReport = -.infinity
        appendLog("Started \(settings.processing.rawValue) · \(settings.deployment.rawValue)")
        previousBatteryMonitoring = UIDevice.current.isBatteryMonitoringEnabled
        UIDevice.current.isBatteryMonitoringEnabled = true
        lastBatteryPoll = nil
        updateBattery()
        updateIdleTimer()
        updateLocationAuthorization(requestPermission: true)

        motionSensors.start(
            session: id, motionHz: settings.motionHz, gyroHz: settings.gyroHz,
            mode: settings.processing, rules: settings.motionRules,
            onWindow: { publisher.motion($0, time: $1, session: id) },
            onPressure: { publisher.updatePressure($0, time: $1, session: id) }
        ) { [weak self] snapshot in
            DispatchQueue.main.async {
                guard let self, self.session == id else { return }
                self.receive(snapshot)
            }
        }
    }

    func stop(message: String = "Acquisition stopped") {
        guard let id = session else { return }
        session = nil
        mqtt.end(id)
        motionSensors.stop()
        resetLocation()
        locationStatus = "Stopped"
        sensors = SensorSnapshot(pressureAuthorization: sensors.pressureAuthorization)
        if let previousBatteryMonitoring {
            UIDevice.current.isBatteryMonitoringEnabled = previousBatteryMonitoring
            self.previousBatteryMonitoring = nil
        }
        battery = nil
        latestBattery = nil
        updateMonitoringContext()
        updateIdleTimer()
        appendLog(message)
    }

    func sceneChanged(to phase: ScenePhase) {
        let previous = lifecycleState
        switch phase {
        case .active: lifecycleState = .active
        case .inactive: lifecycleState = .inactive
        case .background: lifecycleState = .background
        @unknown default: lifecycleState = .inactive
        }
        if previous != lifecycleState { appendLog("Application · \(lifecycleState.rawValue)") }
        updateMonitoringContext()
        motionSensors.setDashboardVisible(lifecycleState != .background)
        if lifecycleState == .background, !monitoring.canRunInBackground {
            stop(message: "Acquisition stopped in background")
        }
        if lifecycleState == .active {
            battery = latestBattery
            updateLocationAuthorization()
        }
        updateIdleTimer()
    }

    private func updateMonitoringContext() {
        let current = MonitoringContext(
            applicationState: lifecycleState,
            backgroundMonitoringEnabled: settings.allowBackgroundMonitoring,
            backgroundLocationEnabled: session != nil && locationRunning
                && locationManager.allowsBackgroundLocationUpdates,
            locationUpdatesPaused: locationUpdatesPaused
        )
        guard monitoring != current else { return }
        monitoring = current
        mqtt.updateMonitoring(current)
    }

    private func stopIfBackgroundLocationUnavailable() {
        if lifecycleState == .background, !monitoring.canRunInBackground {
            stop(message: "Acquisition stopped · background location unavailable")
        }
    }

    func locationManagerDidChangeAuthorization(_ manager: CLLocationManager) {
        guard manager === locationManager else { return }
        updateLocationAuthorization()
    }

    func locationManagerDidPauseLocationUpdates(_ manager: CLLocationManager) {
        guard manager === locationManager, locationRunning, settings.locationMode == .continuous else { return }
        locationUpdatesPaused = true
        setLocationStatus("Location updates paused")
        updateMonitoringContext()
        stopIfBackgroundLocationUnavailable()
    }

    func locationManagerDidResumeLocationUpdates(_ manager: CLLocationManager) {
        guard manager === locationManager, locationRunning, settings.locationMode == .continuous else { return }
        locationUpdatesPaused = false
        setLocationStatus("Waiting for a fresh fix")
        updateMonitoringContext()
    }

    func locationManager(_ manager: CLLocationManager, didUpdateLocations locations: [CLLocation]) {
        let continuous = settings.locationMode == .continuous
        guard manager === locationManager, locationRunning,
              continuous || locationRequestInFlight else { return }

        let now = Date()
        let fix = locations.last(where: { candidate in
            let age = now.timeIntervalSince(candidate.timestamp)
            return candidate.horizontalAccuracy.isFinite && candidate.horizontalAccuracy >= 0
                && CLLocationCoordinate2DIsValid(candidate.coordinate)
                && (-1...Double(settings.locationFreshnessSeconds)).contains(age)
                && (latestFix.map { candidate.timestamp >= $0.timestamp } ?? true)
        })
        if let fix {
            if locationUpdatesPaused {
                locationUpdatesPaused = false
                updateMonitoringContext()
            }
            latestFix = fix
            if let id = session, latestPositionTimestamp.map({ fix.timestamp > $0 }) ?? true {
                latestPositionTimestamp = fix.timestamp
                if mqttSettings.publishLocation {
                    let time = MeasurementTime.fromDate(fix.timestamp)
                    var position: [String: Any] = [
                        "latitude_deg": fix.coordinate.latitude, "longitude_deg": fix.coordinate.longitude,
                        "horizontal_accuracy_m": fix.horizontalAccuracy, "fix_at": TelemetryJSON.timestamp(fix.timestamp),
                        "fix_age_s": max(0, now.timeIntervalSince(fix.timestamp)), "valid": true
                    ]
                    if fix.verticalAccuracy >= 0, fix.altitude.isFinite { position["altitude_m"] = fix.altitude }
                    mqtt.position(position, time: time, session: id)
                }
            }
        }
        if continuous {
            setLocationStatus(fix == nil ? "Waiting for a fresh fix" : "Receiving")
        } else {
            finishLocationRequest(failure: fix == nil ? "No fresh fix" : nil)
        }
    }

    func locationManager(_ manager: CLLocationManager, didFailWithError error: Error) {
        guard manager === locationManager, locationRunning else { return }
        if (error as? CLError)?.code == .denied {
            resetLocation()
            setLocationStatus("Location access unavailable")
            updateLocationAuthorization(startIfAuthorized: false)
            stopIfBackgroundLocationUnavailable()
        } else if settings.locationMode == .continuous {
            setLocationStatus((error as? CLError)?.code == .locationUnknown
                              ? "Waiting for a fix" : error.localizedDescription)
        } else {
            finishLocationRequest(failure: (error as? CLError)?.code == .locationUnknown
                                  ? "No fix available" : error.localizedDescription)
        }
    }

    func refreshLocation() {
        guard session != nil, settings.locationMode != .disabled,
              settings.locationMode != .continuous, !locationRequestInFlight else { return }
        if locationRunning {
            requestLocation(retry: false)
        } else {
            updateLocationAuthorization(requestPermission: true)
        }
    }

    private func updateLocationAuthorization(requestPermission: Bool = false, startIfAuthorized: Bool = true) {
        let mode = settings.locationMode
        switch locationManager.authorizationStatus {
        case .authorizedAlways, .authorizedWhenInUse:
            let accuracy = locationManager.accuracyAuthorization == .fullAccuracy ? "precise" : "approximate"
            locationAuthorization = "Authorized (\(accuracy))"
            if session != nil, mode != .disabled {
                guard startIfAuthorized, lifecycleState != .background else { return }
                if locationRunning {
                    if lifecycleState == .active, locationUpdatesPaused {
                        locationManager.startUpdatingLocation()
                    }
                    return
                }
                locationRunning = true
                locationManager.desiredAccuracy = kCLLocationAccuracyNearestTenMeters
                locationManager.delegate = self
                if mode == .continuous {
                    if settings.allowBackgroundMonitoring {
                        locationManager.allowsBackgroundLocationUpdates = true
                        locationManager.pausesLocationUpdatesAutomatically = false
                        locationManager.showsBackgroundLocationIndicator = true
                        locationManager.distanceFilter = kCLDistanceFilterNone
                    }
                    setLocationStatus("Waiting for a fix")
                    locationManager.startUpdatingLocation()
                } else {
                    requestLocation(retry: false)
                }
                updateMonitoringContext()
                return
            }
        case .notDetermined:
            locationAuthorization = "Not determined"
            if session != nil, mode != .disabled, requestPermission {
                locationManager.delegate = self
                locationManager.requestWhenInUseAuthorization()
            }
        case .restricted:
            locationAuthorization = "Restricted"
        case .denied:
            locationAuthorization = "Denied or Location Services off"
        @unknown default:
            locationAuthorization = "Unknown"
        }
        if locationRunning {
            resetLocation()
            stopIfBackgroundLocationUnavailable()
        }
        if session != nil {
            setLocationStatus(mode == .disabled ? "Disabled in Settings" : locationAuthorization)
        }
    }

    private func requestLocation(retry: Bool) {
        guard locationRunning, !locationRequestInFlight else { return }
        locationTimer?.cancel()
        locationTimer = nil
        locationRequestInFlight = true
        retryingLocation = retry
        if !retry {
            nextRegularFixAt = settings.locationMode.interval.map { ProcessInfo.processInfo.systemUptime + $0 }
        }
        setLocationStatus(retry ? "Retrying location fix" : "Requesting location fix")
        locationManager.requestLocation()
    }

    private func finishLocationRequest(failure: String?) {
        guard locationRequestInFlight else { return }
        locationRequestInFlight = false
        if let failure, !retryingLocation {
            setLocationStatus("\(failure) · retry in 10 s")
            scheduleLocation(after: 10, retry: true)
        } else {
            setLocationStatus(failure ?? "Fix acquired")
            if let nextRegularFixAt {
                scheduleLocation(after: max(0, nextRegularFixAt - ProcessInfo.processInfo.systemUptime), retry: false)
            }
        }
    }

    private func scheduleLocation(after delay: TimeInterval, retry: Bool) {
        locationTimer?.cancel()
        locationTimer = Task { [weak self] in
            try? await Task.sleep(nanoseconds: UInt64(delay * 1_000_000_000))
            guard !Task.isCancelled else { return }
            self?.requestLocation(retry: retry)
        }
    }

    private func resetLocation() {
        locationTimer?.cancel()
        locationTimer = nil
        locationManager.delegate = nil
        locationManager.stopUpdatingLocation()
        if locationManager.allowsBackgroundLocationUpdates {
            locationManager.allowsBackgroundLocationUpdates = false
            locationManager.pausesLocationUpdatesAutomatically = true
            locationManager.showsBackgroundLocationIndicator = false
        }
        locationManager = CLLocationManager()
        locationRunning = false
        locationUpdatesPaused = false
        locationRequestInFlight = false
        nextRegularFixAt = nil
        latestFix = nil
        location = nil
        updateMonitoringContext()
    }

    private func receive(_ snapshot: SensorSnapshot) {
        if lifecycleState != .background { refreshDashboard(snapshot) }
        updateBattery()
        let now = ProcessInfo.processInfo.systemUptime
        if let id = session, lifecycleState == .background || now - lastSensorReport >= 1 {
            lastSensorReport = now
            let motion = settings.processing == .raw ? snapshot.accelerometer : snapshot.fusion
            var capabilities = snapshot.capabilities
            capabilities["location"] = CLLocationManager.significantLocationChangeMonitoringAvailable()
                || locationManager.authorizationStatus == .authorizedWhenInUse
                || locationManager.authorizationStatus == .authorizedAlways
            capabilities["battery"] = latestBattery?.percentage != nil
            var health: [String: Any] = [
                "effective_sample_rate_hz": TelemetryJSON.nullable(motion.rate),
                "gyro_rate_hz": TelemetryJSON.nullable(snapshot.gyro.rate),
                "estimated_missed_motion_samples": motion.missed,
                "battery_pct": TelemetryJSON.nullable(latestBattery?.percentage)
            ]
            if mqttSettings.publishLocation, let latestFix {
                health["last_location_age_s"] = max(0, -latestFix.timestamp.timeIntervalSinceNow)
            }
            mqtt.updateSensors(capabilities: capabilities, health: health,
                               maximumSampleGap: motion.maximumSampleGap,
                               maximumProcessingGap: snapshot.maximumProcessingGap,
                               lastMotionTimestamp: motion.lastTimestamp, session: id)
        }
    }

    private func refreshDashboard(_ snapshot: SensorSnapshot) {
        let updates = [
            ("Accelerometer", sensors.accelerometer.message, snapshot.accelerometer.message),
            ("Gyroscope", sensors.gyro.message, snapshot.gyro.message),
            ("Device motion", sensors.fusion.message, snapshot.fusion.message),
            ("Pressure", sensors.pressureStatus, snapshot.pressureStatus)
        ]
        for (name, previous, current) in updates where previous != current {
            appendLog("\(name) · \(current)")
        }
        if let issue = snapshot.motion?.issue, issue != sensors.motion?.issue {
            appendLog(issue.rawValue)
        }
        if snapshot.motion?.vibrating == true, sensors.motion?.vibrating != true {
            appendLog("Sustained vibration detected")
        } else if snapshot.motion?.vibrating == false, sensors.motion?.vibrating == true {
            appendLog("Sustained vibration cleared")
        }
        sensors = snapshot
        if let latestFix {
            location = LocationReading(fix: latestFix, age: max(0, -latestFix.timestamp.timeIntervalSinceNow))
        }
    }

    private func setLocationStatus(_ status: String) {
        guard locationStatus != status else { return }
        locationStatus = status
        appendLog("Location · \(status)")
    }

    private func updateBattery() {
        let now = ProcessInfo.processInfo.systemUptime
        if let lastBatteryPoll, now - lastBatteryPoll < 30 { return }
        lastBatteryPoll = now
        let device = UIDevice.current
        let state: String
        switch device.batteryState {
        case .unplugged: state = "On battery"
        case .charging: state = "Charging"
        case .full: state = "Full"
        case .unknown: fallthrough
        @unknown default: state = "Unavailable"
        }
        latestBattery = BatteryReading(
            percentage: device.batteryLevel >= 0 ? Double(device.batteryLevel) * 100 : nil,
            state: state
        )
        if lifecycleState != .background { battery = latestBattery }
    }

    private func updateIdleTimer() {
        if lifecycleState == .active, session != nil, settings.keepScreenAwake {
            if previousIdleTimer == nil {
                previousIdleTimer = UIApplication.shared.isIdleTimerDisabled
                UIApplication.shared.isIdleTimerDisabled = true
            }
        } else if let previousIdleTimer {
            UIApplication.shared.isIdleTimerDisabled = previousIdleTimer
            self.previousIdleTimer = nil
        }
    }

    private func appendLog(_ message: String) {
        log.append(DiagnosticEntry(message: message))
        if log.count > 40 { log.removeFirst(log.count - 40) }
    }
}
