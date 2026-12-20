import CocoaMQTT
import Foundation

struct MQTTDiagnostics {
    var state = "Disconnected"
    var connectionRequested = false
    var submitted = 0
    var acknowledged = 0
    var sentQoS0 = 0
    var dropped = 0
    var expired = 0
    var capacityDrops = 0
    var pending = 0
    var reconnects = 0
    var lastPublication: Date?
    var validWindows = 0
    var invalidWindows = 0
    var maximumSampleGap = 0.0
    var maximumProcessingGap = 0.0
    var lastMotionAgeMilliseconds: Double?
}

final class MQTTPublisher {
    private struct Flight {
        let id: UInt16
        let record: PendingTelemetry?
        let offline: Bool
        let deadline: TimeInterval
    }

    private let queue = DispatchQueue(label: "org.slopewatch.mqtt", qos: .utility)
    private var timer: DispatchSourceTimer?
    private let report: (MQTTDiagnostics) -> Void
    private var diagnostics = MQTTDiagnostics()
    private var settings = MQTTSettings()
    private var credentials = MQTTCredentials()
    private var pending = TelemetryQueue()
    private var socket: CocoaMQTTSocket?
    private var client: CocoaMQTT?
    private var closingClient: CocoaMQTT?
    private var flight: Flight?
    private var online = false
    private var stopping = false
    private var monitoring = MonitoringContext()
    private var shouldConnect = false
    private var reconnectDelay: TimeInterval = 1
    private var nextConnect: TimeInterval = 0
    private var connectionDeadline: TimeInterval?
    private var attemptedConnection = false
    private var announceOnline = false
    private var announceMetadata = false
    private var lastReport: TimeInterval = -.infinity
    private var session: TelemetrySession?
    private var sequence: UInt64 = 0
    private var capabilities: [String: Bool] = [:]
    private var health: [String: Any] = [:]
    private var lastMotionTimestamp: TimeInterval?
    private var freshness = SensorFreshness()
    private var lastForegroundAbsence: TimeInterval?
    private var enteredBackgroundAt: TimeInterval?
    private var pressure: (value: Double, time: MeasurementTime)?
    private var lastPressurePublishedAt: TimeInterval?
    private var nextEnvironment: TimeInterval = 0
    private var nextHealth: TimeInterval = 0

    init(report: @escaping (MQTTDiagnostics) -> Void) {
        self.report = report
    }

    private var now: TimeInterval { ProcessInfo.processInfo.systemUptime }
    private var baseTopic: String { "slopewatch/v1/nodes/\(settings.nodeID)" }

    func connect(_ settings: MQTTSettings, credentials: MQTTCredentials) {
        queue.async {
            if let error = settings.validationError {
                self.diagnostics.state = error
                self.publishDiagnostics()
                return
            }
            // Closing the old transport also prevents an old identity from retrying queued messages.
            self.closeTransport(graceful: false)
            self.pending.clear()
            self.settings = settings
            self.credentials = credentials
            self.shouldConnect = settings.enabled
            self.stopping = false
            self.reconnectDelay = 1
            self.nextConnect = self.now
            self.attemptedConnection = false
            self.ensureTimer()
            self.tick()
            self.publishDiagnostics()
        }
    }

    func disconnect() {
        queue.async {
            self.shouldConnect = false
            self.stopConnection()
            self.publishDiagnostics()
        }
    }

    func updateMonitoring(_ context: MonitoringContext) {
        queue.async {
            guard self.monitoring != context else { return }
            let couldRun = self.monitoring.canRun
            let wasBackground = self.monitoring.applicationState == .background
            if context.applicationState == .background, !wasBackground {
                self.enteredBackgroundAt = self.now
            } else if wasBackground, context.applicationState != .background {
                self.lastForegroundAbsence = self.enteredBackgroundAt.map { self.now - $0 }
                self.enteredBackgroundAt = nil
            }
            self.monitoring = context
            if context.canRun, !couldRun {
                self.nextConnect = self.now
                self.tick()
            } else if !context.canRun, couldRun {
                self.stopConnection()
            }
            self.publishDiagnostics()
        }
    }

    func setLocationConsent(_ allowed: Bool) {
        queue.async {
            self.settings.publishLocation = allowed
            if !allowed {
                self.pending.clear(positionOnly: true)
                if self.flight?.record?.kind == .position {
                    self.connectionLost("Location publication disabled")
                    self.nextConnect = self.now
                }
            }
        }
    }

    func begin(_ session: TelemetrySession) {
        queue.async {
            self.ensureTimer()
            self.session = session
            self.sequence = 0
            self.freshness = SensorFreshness()
            self.health = [:]
            self.lastMotionTimestamp = nil
            self.pressure = nil
            self.lastPressurePublishedAt = nil
            self.nextEnvironment = self.now
            self.nextHealth = self.now
            self.diagnostics.validWindows = 0
            self.diagnostics.invalidWindows = 0
            self.diagnostics.maximumSampleGap = 0
            self.diagnostics.maximumProcessingGap = 0
        }
    }

    func end(_ id: UUID) {
        queue.async {
            guard self.session?.id == id else { return }
            self.session = nil
            self.pressure = nil
            self.health = [:]
            self.lastMotionTimestamp = nil
        }
    }

    func motion(_ window: MotionWindow, time: MeasurementTime, session: UUID) {
        queue.async {
            guard self.session?.id == session else { return }
            if window.measurements == nil {
                self.diagnostics.invalidWindows += 1
            } else {
                self.diagnostics.validWindows += 1
                self.freshness.lastValidMotion = time.uptime
            }
            self.diagnostics.maximumSampleGap = max(self.diagnostics.maximumSampleGap, window.maximumSampleGap)
            self.enqueue(.motion, time: time, data: TelemetryJSON.motion(window),
                         quality: TelemetryJSON.quality(window))
        }
    }

    func updatePressure(_ value: Double?, time: MeasurementTime, session: UUID) {
        queue.async {
            guard self.session?.id == session else { return }
            self.pressure = value.map { ($0, time) }
            if value != nil { self.freshness.lastValidPressure = time.uptime }
        }
    }

    func position(_ data: [String: Any], time: MeasurementTime, session: UUID) {
        queue.async {
            guard self.session?.id == session, self.settings.publishLocation else { return }
            self.enqueue(.position, time: time, data: data)
        }
    }

    func updateSensors(
        capabilities: [String: Bool], health: [String: Any], maximumSampleGap: TimeInterval,
        maximumProcessingGap: TimeInterval, lastMotionTimestamp: TimeInterval?,
        session: UUID
    ) {
        queue.async {
            guard self.session?.id == session else { return }
            if self.capabilities != capabilities {
                self.capabilities = capabilities
                self.announceMetadata = true
            }
            self.health = health
            self.lastMotionTimestamp = lastMotionTimestamp
            self.diagnostics.maximumSampleGap = max(self.diagnostics.maximumSampleGap, maximumSampleGap)
            self.diagnostics.maximumProcessingGap = max(self.diagnostics.maximumProcessingGap, maximumProcessingGap)
        }
    }

    private func ensureTimer() {
        guard timer == nil else { return }
        let timer = DispatchSource.makeTimerSource(queue: queue)
        timer.schedule(deadline: .now(), repeating: .milliseconds(250), leeway: .milliseconds(25))
        timer.setEventHandler { [weak self] in self?.tick() }
        self.timer = timer
        timer.resume()
    }

    private func tick() {
        let time = now
        if time - lastReport >= 1 { publishDiagnostics() }
        pending.expire(now: time, maxAge: settings.maximumAgeSeconds)
        if let flight, time >= flight.deadline {
            connectionLost("Publication timed out")
        } else if let connectionDeadline, time >= connectionDeadline {
            connectionLost("Connection timed out")
        }
        if stopping {
            sendNext()
            return
        }
        guard monitoring.canRun, shouldConnect else { return }
        if client == nil, time >= nextConnect { openTransport() }
        if time >= nextEnvironment, let pressure,
           pressure.time.uptime != lastPressurePublishedAt, time - pressure.time.uptime <= SensorFreshness.pressureLimit {
            nextEnvironment = time + Double(settings.environmentSeconds)
            lastPressurePublishedAt = pressure.time.uptime
            enqueue(.environment, time: pressure.time, data: ["pressure_hpa": pressure.value])
        }
        sendNext()
    }

    private func makeRecord(
        _ kind: TelemetryKind, time: MeasurementTime, data: [String: Any], quality: [String: Any]? = nil
    ) -> PendingTelemetry? {
        guard let session else { return nil }
        sequence += 1
        do {
            let body = try TelemetryJSON.envelope(kind, settings: settings, session: session, sequence: sequence,
                                                  time: time, data: data, quality: quality)
            diagnostics.submitted += 1
            return PendingTelemetry(kind: kind, body: body, measuredUptime: time.uptime)
        } catch {
            diagnostics.dropped += 1
            return nil
        }
    }

    private func enqueue(
        _ kind: TelemetryKind, time: MeasurementTime, data: [String: Any], quality: [String: Any]? = nil
    ) {
        guard monitoring.canRun, shouldConnect, let record = makeRecord(kind, time: time, data: data, quality: quality)
        else { return }
        pending.append(record, capacity: settings.queueCapacity - (flight?.record == nil ? 0 : 1),
                       now: now, maxAge: settings.maximumAgeSeconds)
        sendNext()
    }

    private func openTransport() {
        if attemptedConnection { diagnostics.reconnects += 1 }
        attemptedConnection = true
        diagnostics.state = "Connecting"
        let socket = CocoaMQTTSocket()
        let client = CocoaMQTT(clientID: settings.clientID, host: settings.host, port: UInt16(settings.port),
                               socket: socket)
        self.socket = socket
        self.client = client
        client.delegateQueue = queue
        client.cleanSession = true
        client.autoReconnect = false
        client.backgroundOnSocket = false
        client.enableSSL = settings.tls
        client.keepAlive = 20
        client.messageQueueSize = 2
        client.inflightWindowSize = 1
        client.username = credentials.username.isEmpty ? nil : credentials.username
        client.password = credentials.password.isEmpty ? nil : credentials.password
        if let will = controlStatus(online: false, reason: "connection_lost") {
            client.willMessage = CocoaMQTTMessage(topic: baseTopic + "/status", string: will, qos: .qos1, retained: true)
        }

        client.didConnectAck = { [weak self] source, ack in
            guard let self, source === self.client else { return }
            guard ack == .accept else {
                self.connectionLost("Broker refused connection (\(ack))")
                return
            }
            self.connectionDeadline = nil
            self.online = true
            self.diagnostics.state = "Connected"
            self.reconnectDelay = 1
            self.announceOnline = true
            self.announceMetadata = true
            self.nextHealth = self.now
            self.sendNext()
            self.publishDiagnostics()
        }
        client.didPublishAck = { [weak self] source, id in
            guard let self, source === self.client else { return }
            self.finish(id: id, acknowledged: true)
        }
        client.didPublishMessage = { [weak self] source, message, id in
            guard let self, source === self.client, message.qos == .qos0 else { return }
            self.finish(id: id, acknowledged: false)
        }
        client.didDisconnect = { [weak self] source, error in
            guard let self, source === self.client else { return }
            self.connectionLost(error?.localizedDescription ?? "Broker disconnected")
        }

        connectionDeadline = now + 15
        if !client.connect(timeout: 10) { connectionLost("Unable to connect") }
    }

    private func sendNext() {
        guard let client, online, flight == nil else { return }
        if stopping {
            sendControl("status", body: controlStatus(online: false, reason: "shutdown"), offline: true)
        } else if announceOnline {
            announceOnline = false
            sendControl("status", body: controlStatus(online: true, reason: "connected"))
        } else if announceMetadata {
            announceMetadata = false
            sendControl("meta", body: try? TelemetryJSON.metadata(settings, capabilities: capabilities))
        } else if now >= nextHealth, session != nil {
            nextHealth = now + Double(settings.healthSeconds)
            if let record = makeRecord(.health, time: .now(), data: healthPayload()) {
                send(record, client: client)
            }
        } else {
            pending.expire(now: now, maxAge: settings.maximumAgeSeconds)
            if let record = pending.next() { send(record, client: client) }
        }
    }

    private func send(_ record: PendingTelemetry, client: CocoaMQTT) {
        let id = client.publish(baseTopic + "/" + record.kind.suffix, withString: record.body,
                                qos: settings.qos == 0 ? .qos0 : .qos1)
        if let id = UInt16(exactly: id) {
            flight = Flight(id: id, record: record, offline: false, deadline: now + 10)
        } else {
            restore(record)
            connectionLost("Publication rejected locally")
        }
    }

    private func sendControl(_ suffix: String, body: String?, offline: Bool = false) {
        guard let client, let body,
              let id = UInt16(exactly: client.publish(baseTopic + "/" + suffix, withString: body,
                                                       qos: .qos1, retained: true)) else {
            connectionLost("Unable to publish \(suffix)")
            return
        }
        flight = Flight(id: id, record: nil, offline: offline, deadline: now + (offline ? 2 : 10))
    }

    private func controlStatus(online: Bool, reason: String) -> String? {
        try? TelemetryJSON.status(settings, online: online, reason: reason)
    }

    private func finish(id: UInt16, acknowledged: Bool) {
        guard let flight, flight.id == id else { return }
        self.flight = nil
        if flight.record != nil {
            if acknowledged { diagnostics.acknowledged += 1 }
            else { diagnostics.sentQoS0 += 1 }
            diagnostics.lastPublication = Date()
        }
        if flight.offline {
            closeTransport(graceful: true)
            stopping = false
            diagnostics.state = monitoring.canRun ? "Disconnected" : "Paused in background"
        } else {
            sendNext()
        }
    }

    private func stopConnection() {
        pending.clear()
        stopping = online
        if stopping {
            diagnostics.state = "Disconnecting"
            if let flight {
                self.flight = Flight(id: flight.id, record: flight.record, offline: flight.offline,
                                     deadline: min(flight.deadline, now + 2))
            }
            sendNext()
        } else {
            closeTransport(graceful: false)
            diagnostics.state = monitoring.canRun ? "Disconnected" : "Paused in background"
        }
    }

    private func restore(_ record: PendingTelemetry) {
        if record.kind == .health || (record.kind == .position && !settings.publishLocation) {
            diagnostics.dropped += 1
        } else {
            pending.restore(record, capacity: settings.queueCapacity, now: now, maxAge: settings.maximumAgeSeconds)
        }
    }

    private func connectionLost(_ reason: String) {
        if let record = flight?.record {
            if !stopping, monitoring.canRun, shouldConnect, settings.qos == 1 {
                restore(record)
            } else {
                diagnostics.dropped += 1
            }
        }
        closeTransport(graceful: false)
        stopping = false
        if monitoring.canRun, shouldConnect {
            diagnostics.state = "\(reason) · retry in \(Int(reconnectDelay)) s"
            nextConnect = now + reconnectDelay
            reconnectDelay = min(60, reconnectDelay * 2)
        } else {
            diagnostics.state = monitoring.canRun ? "Disconnected" : "Paused in background"
        }
        publishDiagnostics()
    }

    private func closeTransport(graceful: Bool) {
        let oldClient = client
        let oldSocket = socket
        socket = nil
        client = nil
        online = false
        flight = nil
        connectionDeadline = nil
        if graceful, let oldClient {
            closingClient = oldClient
            oldClient.didDisconnect = { [weak self] source, _ in
                guard let self, self.closingClient === source else { return }
                self.closingClient = nil
            }
            oldClient.disconnect()
            queue.asyncAfter(deadline: .now() + 6) { [weak self, weak oldClient] in
                guard let self, let oldClient, self.closingClient === oldClient else { return }
                self.closingClient = nil
            }
        } else {
            oldSocket?.disconnect()
        }
    }

    private func healthPayload() -> [String: Any] {
        var data = health
        data["application_state"] = monitoring.applicationState.rawValue
        data["background_monitoring_enabled"] = monitoring.backgroundMonitoringEnabled
        data["background_location_enabled"] = monitoring.backgroundLocationEnabled
        data["location_updates_paused"] = monitoring.locationUpdatesPaused
        data["last_motion_age_ms"] = TelemetryJSON.nullable(motionAgeMilliseconds)
        freshness.addHealth(to: &data, now: now)
        if !settings.publishLocation { data["last_location_age_s"] = nil }
        data["motion_valid_windows"] = diagnostics.validWindows
        data["motion_invalid_windows"] = diagnostics.invalidWindows
        data["max_sample_gap_ms"] = diagnostics.maximumSampleGap * 1000
        data["max_processing_gap_ms"] = diagnostics.maximumProcessingGap * 1000
        if let lastForegroundAbsence { data["foreground_absence_s"] = lastForegroundAbsence }
        data["mqtt_submitted"] = diagnostics.submitted
        data["mqtt_acknowledged"] = diagnostics.acknowledged
        data["mqtt_sent_qos0"] = diagnostics.sentQoS0
        data["mqtt_pending"] = pending.records.count
        data["mqtt_expired"] = pending.expired
        data["mqtt_capacity_drops"] = pending.capacityDrops
        data["mqtt_dropped"] = diagnostics.dropped + pending.expired + pending.capacityDrops + pending.discarded
        data["mqtt_reconnects"] = diagnostics.reconnects
        return data
    }

    private var motionAgeMilliseconds: Double? {
        lastMotionTimestamp.map { max(0, now - $0) * 1000 }
    }

    private func publishDiagnostics() {
        lastReport = now
        var snapshot = diagnostics
        snapshot.connectionRequested = shouldConnect
        snapshot.expired = pending.expired
        snapshot.capacityDrops = pending.capacityDrops
        snapshot.dropped += pending.expired + pending.capacityDrops + pending.discarded
        snapshot.pending = pending.records.count + (flight?.record == nil ? 0 : 1)
        snapshot.lastMotionAgeMilliseconds = motionAgeMilliseconds
        report(snapshot)
    }
}
