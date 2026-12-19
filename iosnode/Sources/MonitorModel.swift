import CoreLocation
import SwiftUI
import UIKit

enum DeploymentMode: String, CaseIterable, Codable {
    case stationary = "Stationary"
    case portable = "Portable"
}

struct AcquisitionSettings: Codable, Equatable {
    var motionHz = 100
    var gyroHz = 50
    var processing = ProcessingMode.raw
    var deployment = DeploymentMode.stationary
    var keepScreenAwake = false
    var collectLocation = true
    var locationFreshnessSeconds = 30
    var motionRules = MotionRules()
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
            var oldAcquisition = oldValue
            oldAcquisition.keepScreenAwake = settings.keepScreenAwake
            if session != nil, oldAcquisition != settings {
                stop(message: "Settings changed")
                start()
            }
            updateIdleTimer()
        }
    }
    @Published private(set) var session: UUID?
    @Published private(set) var sensors = SensorSnapshot()
    @Published private(set) var location: LocationReading?
    @Published private(set) var locationStatus = "Stopped"
    @Published private(set) var locationAuthorization = "Unknown"
    @Published private(set) var battery: BatteryReading?
    @Published private(set) var log: [DiagnosticEntry] = []

    private static let settingsKey = "SlopeWatch.acquisitionSettings"
    private let defaults: UserDefaults
    private let motionSensors = MotionSensors()
    private let locationManager = CLLocationManager()
    private var latestFix: CLLocation?
    private var lastBatteryPoll: TimeInterval?
    private var previousIdleTimer: Bool?
    private var previousBatteryMonitoring: Bool?
    private var sceneIsActive = true

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        if let data = defaults.data(forKey: Self.settingsKey),
           let stored = try? JSONDecoder().decode(AcquisitionSettings.self, from: data) {
            settings = stored
        } else {
            settings = AcquisitionSettings()
        }
        super.init()
        locationManager.desiredAccuracy = kCLLocationAccuracyBest
        locationManager.delegate = self
        updateLocationAuthorization()
        appendLog("Dashboard opened")
    }

    func start() {
        guard session == nil else { return }
        let id = UUID()
        session = id
        appendLog("Started \(settings.processing.rawValue) · \(settings.deployment.rawValue)")
        previousBatteryMonitoring = UIDevice.current.isBatteryMonitoringEnabled
        UIDevice.current.isBatteryMonitoringEnabled = true
        lastBatteryPoll = nil
        updateBattery()
        updateIdleTimer()
        updateLocationAuthorization(requestPermission: true)

        motionSensors.start(
            session: id, motionHz: settings.motionHz, gyroHz: settings.gyroHz,
            mode: settings.processing, rules: settings.motionRules
        ) { [weak self] snapshot in
            DispatchQueue.main.async {
                guard let self, self.session == id else { return }
                self.receive(snapshot)
            }
        }
    }

    func stop(message: String = "Acquisition stopped") {
        guard session != nil else { return }
        session = nil
        motionSensors.stop()
        locationManager.stopUpdatingLocation()
        latestFix = nil
        location = nil
        locationStatus = "Stopped"
        sensors = SensorSnapshot(pressureAuthorization: sensors.pressureAuthorization)
        if let previousBatteryMonitoring {
            UIDevice.current.isBatteryMonitoringEnabled = previousBatteryMonitoring
            self.previousBatteryMonitoring = nil
        }
        battery = nil
        updateIdleTimer()
        appendLog(message)
    }

    func sceneChanged(to phase: ScenePhase) {
        sceneIsActive = phase == .active
        if phase == .background { stop(message: "Acquisition stopped in background") }
        if sceneIsActive { updateLocationAuthorization() }
        updateIdleTimer()
    }

    func locationManagerDidChangeAuthorization(_ manager: CLLocationManager) {
        updateLocationAuthorization()
    }

    func locationManager(_ manager: CLLocationManager, didUpdateLocations locations: [CLLocation]) {
        guard session != nil, settings.collectLocation,
              let fix = locations.last(where: {
                  $0.horizontalAccuracy.isFinite && $0.horizontalAccuracy >= 0
                      && CLLocationCoordinate2DIsValid($0.coordinate)
              }),
              latestFix.map({ fix.timestamp >= $0.timestamp }) ?? true else { return }

        latestFix = fix
        setLocationStatus("Receiving")
    }

    func locationManager(_ manager: CLLocationManager, didFailWithError error: Error) {
        guard session != nil, settings.collectLocation else { return }
        if (error as? CLError)?.code == .denied {
            updateLocationAuthorization()
        } else if (error as? CLError)?.code == .locationUnknown {
            setLocationStatus("Waiting for a fix")
        } else {
            setLocationStatus(error.localizedDescription)
        }
    }

    private func updateLocationAuthorization(requestPermission: Bool = false) {
        switch locationManager.authorizationStatus {
        case .authorizedAlways, .authorizedWhenInUse:
            let accuracy = locationManager.accuracyAuthorization == .fullAccuracy ? "precise" : "approximate"
            locationAuthorization = "Authorized (\(accuracy))"
            if session != nil, settings.collectLocation {
                locationManager.startUpdatingLocation()
                if latestFix == nil { setLocationStatus("Waiting for a fix") }
                return
            }
        case .notDetermined:
            locationAuthorization = "Not determined"
            if session != nil, settings.collectLocation, requestPermission {
                locationManager.requestWhenInUseAuthorization()
            }
        case .restricted:
            locationAuthorization = "Restricted"
        case .denied:
            locationAuthorization = "Denied or Location Services off"
        @unknown default:
            locationAuthorization = "Unknown"
        }
        locationManager.stopUpdatingLocation()
        latestFix = nil
        location = nil
        if session != nil {
            setLocationStatus(settings.collectLocation ? locationAuthorization : "Disabled in Settings")
        }
    }

    private func receive(_ snapshot: SensorSnapshot) {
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
        updateBattery()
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
        battery = BatteryReading(
            percentage: device.batteryLevel >= 0 ? Double(device.batteryLevel) * 100 : nil,
            state: state
        )
    }

    private func updateIdleTimer() {
        if sceneIsActive, session != nil, settings.keepScreenAwake {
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
