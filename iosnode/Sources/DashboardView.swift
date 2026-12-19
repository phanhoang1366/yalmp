import CoreLocation
import SwiftUI

struct DashboardView: View {
    @Environment(\.scenePhase) private var scenePhase
    @StateObject private var model = MonitorModel()

    var body: some View {
        TabView {
            NavigationView { monitor.navigationTitle("SlopeWatch") }
                .navigationViewStyle(.stack)
                .tabItem { Label("Monitor", systemImage: "waveform.path") }

            NavigationView { diagnostics.navigationTitle("Diagnostics") }
                .navigationViewStyle(.stack)
                .tabItem { Label("Diagnostics", systemImage: "stethoscope") }

            NavigationView { settings.navigationTitle("Settings") }
                .navigationViewStyle(.stack)
                .tabItem { Label("Settings", systemImage: "gearshape") }
        }
        .tint(.teal)
        .onChange(of: scenePhase) { model.sceneChanged(to: $0) }
    }

    private var monitor: some View {
        List {
            Section {
                Button {
                    if model.session == nil { model.start() } else { model.stop() }
                } label: {
                    Label(
                        model.session == nil ? "Start acquisition" : "Stop acquisition",
                        systemImage: model.session == nil ? "play.circle.fill" : "stop.circle.fill"
                    )
                    .font(.headline)
                }
                .accessibilityIdentifier("acquisition-control")
                row("Deployment", model.settings.deployment.rawValue)
                row("Processing", model.settings.processing.rawValue)
            }

            Section("Motion") {
                let motion = model.sensors.motion
                let measurement = motion?.measurements
                let source = model.settings.processing == .raw ? model.sensors.accelerometer : model.sensors.fusion
                row("Quality", motion?.issue?.rawValue ?? (measurement == nil ? source.message : "Valid"))
                row("Effective rate", number(source.rate, "%.1f Hz"))
                row("RMS", number(measurement?.rms, "%.4f g"))
                row("Peak", number(measurement?.peak, "%.4f g"))
                row("Crest factor", number(measurement?.crest, "%.2f"))
                row("Roll", number(measurement?.roll, "%.1f°"))
                row("Pitch", number(measurement?.pitch, "%.1f°"))
                row("Impact", measurement.map { $0.impact ? "Detected" : "Clear" } ?? "—")
                row("Vibration", vibrationLabel(motion))
            }

            Section("Environment & Power") {
                row("Pressure", number(model.sensors.pressure, "%.1f hPa"))
                row("Battery", number(model.battery?.percentage, "%.0f%%"))
                row("Power state", model.battery?.state ?? "—")
            }

            Section("Location") {
                row("Status", model.locationStatus)
                if let reading = model.location {
                    let fix = reading.fix
                    let fresh = reading.age <= Double(model.settings.locationFreshnessSeconds)
                    row("Latitude", number(fix.coordinate.latitude, "%.6f°"))
                    row("Longitude", number(fix.coordinate.longitude, "%.6f°"))
                    row("Altitude", number(fix.verticalAccuracy >= 0 ? fix.altitude : nil, "%.1f m"))
                    row("Horizontal accuracy", number(fix.horizontalAccuracy, "±%.1f m"))
                    row("Fix age", number(reading.age, "%.1f s") + (fresh ? "" : " · stale"))
                }
                if model.session != nil, model.settings.locationMode != .disabled,
                   model.settings.locationMode != .continuous {
                    Button("Refresh location") { model.refreshLocation() }
                        .disabled(model.locationRequestInFlight)
                }
            }
        }
    }

    private var diagnostics: some View {
        List {
            Section("Build") {
                row("Version", Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "—")
                row("Build", Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "—")
                row("Session", model.session?.uuidString ?? "—")
            }

            streamSection("Accelerometer", model.sensors.accelerometer,
                          requestedHz: model.settings.motionHz, vector: model.sensors.rawAcceleration, unit: "g")
            streamSection("Gyroscope", model.sensors.gyro,
                          requestedHz: model.settings.gyroHz, vector: model.sensors.rotationRate, unit: "rad/s")
            streamSection("Device Motion", model.sensors.fusion,
                          requestedHz: model.settings.motionHz, vector: model.sensors.gravity, unit: "g",
                          userAcceleration: model.sensors.userAcceleration)

            Section("Pressure & Location") {
                row("Pressure", model.sensors.pressureStatus)
                if let timestamp = model.sensors.pressureTimestamp {
                    row("Pressure sample uptime", number(timestamp, "%.1f s"))
                }
                row("Motion & Fitness", model.sensors.pressureAuthorization)
                row("Location", model.locationStatus)
                row("Location permission", model.locationAuthorization)
            }

            Section("MQTT") {
                let mqtt = model.mqttDiagnostics
                row("Connection", mqtt.state)
                row("Submitted", String(mqtt.submitted))
                row("Acknowledged · QoS 1", String(mqtt.acknowledged))
                row("Sent · QoS 0", String(mqtt.sentQoS0))
                row("Pending", String(mqtt.pending))
                row("Dropped", String(mqtt.dropped))
                row("Expired", String(mqtt.expired))
                row("Queue capacity drops", String(mqtt.capacityDrops))
                row("Reconnects", String(mqtt.reconnects))
                if let last = mqtt.lastPublication { row("Last telemetry sent", last.formatted()) }
                row("Valid / invalid windows", "\(mqtt.validWindows) / \(mqtt.invalidWindows)")
                row("Maximum sample gap", number(mqtt.maximumSampleGap * 1000, "%.1f ms"))
                row("Maximum processing gap", number(mqtt.maximumProcessingGap * 1000, "%.1f ms"))
                row("Latest motion sample age", number(mqtt.lastMotionAgeMilliseconds, "%.0f ms"))
                row("Battery", number(model.battery?.percentage, "%.0f%%"))
            }

            Section("Monitoring") {
                let context = model.monitoring
                row("Application state", context.applicationState.rawValue.capitalized)
                row("Background monitoring", context.backgroundMonitoringEnabled ? "Enabled" : "Off")
                row("Background location", context.backgroundLocationEnabled ? "Enabled" : "Off")
                row("Location updates paused", context.locationUpdatesPaused ? "Yes" : "No")
            }

            Section("Recent Logs") {
                ForEach(model.log.reversed()) { entry in
                    VStack(alignment: .leading, spacing: 4) {
                        Text(entry.message)
                        Text(entry.timestamp, style: .time)
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                    }
                }
            }
        }
    }

    private var settings: some View {
        Form {
            Section {
                NavigationLink("MQTT") { mqttSettings.navigationTitle("MQTT") }
            }
            Section("Acquisition") {
                Picker("Motion request", selection: $model.settings.motionHz) {
                    Text("50 Hz").tag(50)
                    Text("100 Hz").tag(100)
                }
                Picker("Gyroscope request", selection: $model.settings.gyroHz) {
                    Text("50 Hz").tag(50)
                    Text("100 Hz").tag(100)
                }
                .disabled(model.settings.processing == .raw)
                Picker("Processing", selection: $model.settings.processing) {
                    ForEach(ProcessingMode.allCases, id: \.self) { Text($0.rawValue).tag($0) }
                }
                Picker("Deployment", selection: $model.settings.deployment) {
                    ForEach(DeploymentMode.allCases, id: \.self) { Text($0.rawValue).tag($0) }
                }
            }

            Section("Detection") {
                Stepper(value: $model.settings.motionRules.impactMillig, in: 10...500, step: 10) {
                    row("Impact", number(Double(model.settings.motionRules.impactMillig) / 1000, "%.2f g"))
                }
                Stepper(value: $model.settings.motionRules.triggerMillig,
                        in: (model.settings.motionRules.releaseMillig + 1)...100) {
                    row("Vibration trigger", number(Double(model.settings.motionRules.triggerMillig) / 1000, "%.3f g"))
                }
                Stepper(value: $model.settings.motionRules.releaseMillig,
                        in: 0...(model.settings.motionRules.triggerMillig - 1)) {
                    row("Vibration release", number(Double(model.settings.motionRules.releaseMillig) / 1000, "%.3f g"))
                }
                Stepper(value: $model.settings.motionRules.triggerSeconds, in: 1...15) {
                    row("Trigger time", "\(model.settings.motionRules.triggerSeconds) s")
                }
                Stepper(value: $model.settings.motionRules.releaseSeconds, in: 1...15) {
                    row("Release time", "\(model.settings.motionRules.releaseSeconds) s")
                }
                Stepper(value: $model.settings.motionRules.maximumGapMilliseconds, in: 40...250, step: 10) {
                    row("Maximum gap", "\(model.settings.motionRules.maximumGapMilliseconds) ms")
                }
                Stepper(value: $model.settings.motionRules.minimumCoveragePercent, in: 50...100, step: 5) {
                    row("Minimum coverage", "\(model.settings.motionRules.minimumCoveragePercent)%")
                }
            }

            Section("Location") {
                Picker("Location acquisition", selection: $model.settings.locationMode) {
                    ForEach(LocationMode.allCases, id: \.self) { Text($0.rawValue).tag($0) }
                }
                .pickerStyle(.menu)
                .accessibilityIdentifier("location-acquisition")
                Stepper(value: $model.settings.locationFreshnessSeconds, in: 5...120, step: 5) {
                    row("Mark stale after", "\(model.settings.locationFreshnessSeconds) s")
                }
                .disabled(model.settings.locationMode == .disabled)
            }

            if model.settings.locationMode == .continuous {
                Section {
                    Toggle("Allow background monitoring", isOn: $model.settings.allowBackgroundMonitoring)
                        .accessibilityIdentifier("background-monitoring")
                } footer: {
                    Text("Experimental monitoring while locked or using another app increases battery use. GPS publication is controlled separately in MQTT settings.")
                }
            }

            Section("Display") {
                Toggle("Keep screen awake while acquiring", isOn: $model.settings.keepScreenAwake)
            }
        }
    }

    private var mqttSettings: some View {
        Form {
            Section("Connection") {
                Toggle("Publish telemetry", isOn: $model.mqttSettings.enabled)
                TextField("Broker hostname", text: $model.mqttSettings.host)
                    .keyboardType(.URL)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("Port", value: $model.mqttSettings.port, format: .number.grouping(.never))
                    .keyboardType(.numberPad)
                Toggle("Use TLS", isOn: $model.mqttSettings.tls)
                TextField("Username", text: $model.mqttCredentials.username)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                SecureField("Password", text: $model.mqttCredentials.password)
                Button("Connect") { model.connectMQTT() }
                    .disabled(!model.mqttSettings.enabled)
                Button("Disconnect") { model.disconnectMQTT() }
                    .disabled(!model.mqttDiagnostics.connectionRequested)
                row("Status", model.mqttDiagnostics.state)
                if let message = model.mqttSetupMessage { Text(message).foregroundStyle(.secondary) }
            }
            Section("Node identity") {
                TextField("Client ID", text: $model.mqttSettings.clientID)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("Node ID", text: $model.mqttSettings.nodeID)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("Site ID (optional)", text: $model.mqttSettings.siteID)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }
            Section {
                Picker("QoS", selection: $model.mqttSettings.qos) {
                    Text("0").tag(0)
                    Text("1").tag(1)
                }
                Stepper(value: $model.mqttSettings.environmentSeconds, in: 1...60) {
                    row("Environment", "\(model.mqttSettings.environmentSeconds) s")
                }
                Stepper(value: $model.mqttSettings.healthSeconds, in: 1...60) {
                    row("Health", "\(model.mqttSettings.healthSeconds) s")
                }
                Toggle("Publish location", isOn: $model.mqttSettings.publishLocation)
                Stepper(value: $model.mqttSettings.queueCapacity, in: 1...128) {
                    row("Queue capacity", String(model.mqttSettings.queueCapacity))
                }
                Stepper(value: $model.mqttSettings.maximumAgeSeconds, in: 1...300) {
                    row("Maximum queue age", "\(model.mqttSettings.maximumAgeSeconds) s")
                }
            } header: {
                Text("Publication")
            } footer: {
                Text("Use Connect to apply broker, identity and publication settings. Location consent takes effect immediately.")
            }
        }
    }

    private func streamSection(
        _ title: String, _ stream: StreamStatus, requestedHz: Int, vector: Vector3?, unit: String,
        userAcceleration: Vector3? = nil
    ) -> some View {
        Section(title) {
            row("Status", stream.message)
            row("Requested", "\(requestedHz) Hz")
            row("Effective rate", number(stream.rate, "%.1f Hz"))
            row("Estimated missed", model.session == nil ? "—" : String(stream.missed))
            if let vector { row("X / Y / Z", axes(vector, unit: unit)) }
            if let userAcceleration { row("User accel.", axes(userAcceleration, unit: "g")) }
        }
    }

    private func row(_ label: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(label)
            Spacer(minLength: 0)
            Text(value)
                .monospacedDigit()
                .multilineTextAlignment(.trailing)
                .foregroundStyle(.secondary)
        }
        .accessibilityElement(children: .combine)
    }

    private func number(_ value: Double?, _ format: String) -> String {
        value.map { String(format: format, $0) } ?? "—"
    }

    private func axes(_ vector: Vector3, unit: String) -> String {
        String(format: "%.2f / %.2f / %.2f %@", vector.x, vector.y, vector.z, unit)
    }

    private func vibrationLabel(_ motion: MotionWindow?) -> String {
        guard let motion, let active = motion.vibrating else { return "—" }
        if motion.issue != nil { return active ? "Last known active" : "Last known clear" }
        return active ? "Active" : "Clear"
    }
}
