package org.slopewatch.node

import android.Manifest.permission.*
import android.annotation.SuppressLint
import android.content.*
import android.hardware.*
import android.hardware.Sensor.*
import android.location.*
import android.os.*
import android.os.SystemClock.elapsedRealtime
import org.json.JSONObject
import java.util.Locale
import kotlin.math.*

private class Rate(val requested: Int) {
    var last = -1L
    private var start = -1L
    private var count = 0
    var hz: Double? = null
    fun add(t: Long) {
        if (start < 0) start = t else count++
        last = t
        if (t-start >= Motion.SECOND) {
            hz = count*1e9/(t-start)
            start = t
            count = 0
        }
    }
}

private val types = mapOf(TYPE_ACCELEROMETER to "accelerometer", TYPE_GYROSCOPE to "gyroscope",
    TYPE_PRESSURE to "pressure", TYPE_LIGHT to "ambient_light",
    TYPE_AMBIENT_TEMPERATURE to "air_temperature", TYPE_RELATIVE_HUMIDITY to "relative_humidity")
private val channels = mapOf(TYPE_PRESSURE to "pressure_hpa",TYPE_LIGHT to "light_lux",
    TYPE_AMBIENT_TEMPERATURE to "temperature_c",TYPE_RELATIVE_HUMIDITY to "humidity_percent")

class Capture(private val context: Context, private val handler: Handler, private val cfg: Config,
              private val gps: Boolean, private val secret: String) : SensorEventListener, LocationListener {
    private val sensors = context.getSystemService(SensorManager::class.java)!!
    private val locations = context.getSystemService(LocationManager::class.java)!!
    private val wire = Wire(cfg)
    private val motion = Motion(sampleTarget(cfg.hz,sensors.getDefaultSensor(TYPE_ACCELEROMETER)?.minDelay ?: 0))
    private var publisher: Publisher? = null
    private val rates = mutableMapOf<Int,Rate>()
    private val values = mutableMapOf<Int,Double>()
    private val start = elapsedRealtime()
    private var lastValid = -1L
    private var latest: Window? = null
    private var good = 0L
    private var bad = 0L
    private var nextHealth = 0L
    private lateinit var environment: Environment
    private var nextBattery = 0L
    private var battery: Double? = null
    private var power = "Unknown"
    private var fix: Location? = null
    private var locationStatus = "Disabled"
    private var stopped = false

    fun begin() {
        val caps = mutableMapOf("device_motion" to false,"battery" to true,
            "location" to locations.allProviders.any { it != LocationManager.PASSIVE_PROVIDER })
        types.forEach { (type,key) ->
            val sensor = sensors.getDefaultSensor(type)
            val hz = when(type) {
                TYPE_ACCELEROMETER -> motion.hz
                TYPE_GYROSCOPE -> 50
                else -> 1
            }
            val registered = sensor != null && runCatching {
                sensors.registerListener(this,sensor,1_000_000/hz,0,handler)
            }.getOrDefault(false)
            caps[key] = registered
            if (registered) rates[type] = Rate(hz)
        }
        environment = Environment(rates.keys.mapNotNull { channels[it] }.toSet())
        publisher = Publisher(wire,secret,wire.metadata(caps))
        if (cfg.location >= 0) requestLocation()
        Screen.message = if (TYPE_ACCELEROMETER in rates) "Monitoring" else "Accelerometer unavailable"
        handler.post(timer)
    }

    @SuppressLint("MissingPermission")
    private fun requestLocation() {
        locationStatus = "Permission or provider unavailable"
        if (!gps || !context.granted(ACCESS_COARSE_LOCATION)) return
        val providers = if (context.granted(ACCESS_FINE_LOCATION))
            listOf(LocationManager.GPS_PROVIDER,LocationManager.NETWORK_PROVIDER)
            else listOf(LocationManager.NETWORK_PROVIDER,LocationManager.GPS_PROVIDER)
        for (provider in providers) {
            if (runCatching {
                if (!locations.isProviderEnabled(provider)) return@runCatching false
                locations.requestLocationUpdates(provider,max(1,cfg.location)*1000L,0f,this,handler.looper)
                true
            }.getOrDefault(false)) {
                locationStatus = "Waiting for $provider"
                break
            }
        }
    }

    override fun onLocationChanged(l: Location) {
        if (stopped || !gps || !context.granted(ACCESS_COARSE_LOCATION)) return
        val tick = l.elapsedRealtimeNanos/1_000_000
        val age = elapsedRealtime()-tick
        if (!l.hasAccuracy() || !l.accuracy.isFinite() || l.accuracy < 0 || age !in 0L..30000L ||
            l.elapsedRealtimeNanos <= (fix?.elapsedRealtimeNanos ?: 0L) ||
            l.latitude !in -90.0..90.0 || l.longitude !in -180.0..180.0) return
        fix = Location(l)
        locationStatus = "Fix"
        if (cfg.publishPosition) {
            val data = obj("latitude_deg" to l.latitude,"longitude_deg" to l.longitude,
                "horizontal_accuracy_m" to l.accuracy,"valid" to true,
                "fix_age_s" to age/1000.0,"fix_at" to Wire.stamp(l.time))
            if (l.hasAltitude() && l.altitude.isFinite()) data.put("altitude_m",l.altitude)
            publisher?.offer(wire.packet("POS",tick,l.time,data))
        }
    }
    override fun onProviderDisabled(provider: String) { locationStatus = "Provider off" }
    override fun onProviderEnabled(provider: String) { locationStatus = "Waiting for fix" }
    @Deprecated("Legacy callback")
    override fun onStatusChanged(provider: String?, status: Int, extras: Bundle?) {}
    override fun onAccuracyChanged(s: Sensor?, accuracy: Int) {}

    override fun onSensorChanged(event: SensorEvent) {
        if (stopped) return
        val type = event.sensor.type
        val v = event.values
        val t = event.timestamp
        val rate = rates[type] ?: return
        if (type == TYPE_ACCELEROMETER) {
            val scale = SensorManager.GRAVITY_EARTH.toDouble()
            motion.sample(t,Vec(v[0]/scale,v[1]/scale,v[2]/scale),SystemClock.elapsedRealtimeNanos())?.let(::deliver)
        } else if (type in channels) {
            val value = v[0].toDouble()
            val tick = t / 1_000_000
            val wall = System.currentTimeMillis() - (elapsedRealtime() - tick)
            if (!environment.observe(channels.getValue(type),value,tick,wall)) return
            values[type] = value
        }
        rate.add(t)
    }

    private fun deliver(w: Window) {
        latest = w
        if (w.valid) { good++; lastValid = w.end/1_000_000 } else bad++
        publisher?.offer(wire.motion(w,System.currentTimeMillis()-(elapsedRealtime()-w.end/1_000_000)))
    }

    private fun battery() {
        val intent = context.registerReceiver(null,IntentFilter(Intent.ACTION_BATTERY_CHANGED)) ?: return
        val level = intent.getIntExtra(BatteryManager.EXTRA_LEVEL,-1)
        val scale = intent.getIntExtra(BatteryManager.EXTRA_SCALE,0)
        battery = if (scale > 0 && level in 0..scale) 100.0*level/scale else null
        power = when (intent.getIntExtra(BatteryManager.EXTRA_STATUS,0)) {
            BatteryManager.BATTERY_STATUS_CHARGING -> "Charging"
            BatteryManager.BATTERY_STATUS_FULL -> "Full"
            else -> "On battery"
        }
    }

    private val timer = object : Runnable {
        override fun run() {
            if (stopped) return
            val now = elapsedRealtime()
            if (now >= nextBattery) { battery(); nextBattery = now+10_000 }
            val accel = rates[TYPE_ACCELEROMETER]
            if (accel != null && accel.last >= 0 && now-accel.last/1_000_000 > 1100)
                motion.interrupt(SystemClock.elapsedRealtimeNanos())?.let(::deliver)
            val p = publisher ?: return
            if (p.enabled) environment.packets(wire,now).forEach(p::offer)
            if (p.connected && now >= nextHealth || Screen.visible) {
                val data = obj("effective_sample_rate_hz" to accel?.hz,"gyro_rate_hz" to rates[TYPE_GYROSCOPE]?.hz,
                    "battery_pct" to battery,"motion_valid_windows" to good,"motion_invalid_windows" to bad,
                    "estimated_missed_motion_samples" to motion.missed,"max_sample_gap_ms" to motion.maxGap,
                    "max_processing_gap_ms" to motion.maxProcessing,"motion_stale" to (lastValid < 0 || now-lastValid > 4000),
                    "last_motion_age_ms" to latest?.let { max(0L,now-it.end/1_000_000) },
                    "application_state" to if (Screen.visible) "active" else "background",
                    "background_monitoring_enabled" to true,"background_location_enabled" to gps)
                environment.addHealth(data,now)
                val info = p.report(data)
                if (p.connected && now >= nextHealth) {
                    p.offer(wire.packet("HEALTH",now,System.currentTimeMillis(),data))
                    nextHealth = now+10_000
                }
                if (Screen.visible) display(now,info,data)
            }
            handler.postDelayed(this,if (Screen.visible) 250L else 1000L)
        }
    }

    private fun fmt(n: Number?, digits: Int = 1) = n?.let { String.format(Locale.US,"%.${digits}f",it.toDouble()) } ?: "—"
    private fun display(now: Long, info: String, data: JSONObject) {
        val w = latest
        Screen.mqtt = info.substringBefore('\n')
        Screen.monitor = buildString {
            appendLine("Motion   ·   ${w?.reason ?: if (w == null) "Waiting" else if (data.getBoolean("motion_stale")) "Stale" else "Valid"}")
            appendLine("RMS   ${fmt(w?.rms,4)} g       Peak   ${fmt(w?.peak,4)} g")
            appendLine("Roll   ${fmt(w?.roll)}°       Pitch   ${fmt(w?.pitch)}°")
            appendLine("Crest factor   ${fmt(w?.crest,2)}")
            fun state(value: Boolean?) = when (value) { true -> "Active"; false -> "Clear"; null -> "—" }
            appendLine("Vibration   ${state(w?.vibrating)}   ·   ${w?.vibrations ?: 0} events")
            appendLine("Impact   ${state(w?.impact)}   ·   ${w?.impacts ?: 0} events")
            appendLine("\nBattery   ${fmt(battery,0)}%   ·   $power")
            values.forEach { (type,value) ->
                val label = when (type) {
                    TYPE_PRESSURE -> "Pressure (hPa)"
                    TYPE_LIGHT -> "Light (lux)"
                    TYPE_RELATIVE_HUMIDITY -> "Humidity (%)"
                    else -> "Ambient temperature (°C)"
                }
                appendLine("$label   ${fmt(value)}   ·   ${(now-rates.getValue(type).last/1_000_000)/1000}s ago")
            }
            appendLine("\nLocation   ·   $locationStatus")
            fix?.let {
                val age = (now-it.elapsedRealtimeNanos/1_000_000)/1000
                appendLine("${fmt(it.latitude,6)}, ${fmt(it.longitude,6)}")
                appendLine("±${fmt(it.accuracy)} m   ·   $age s${if (age > 30) " stale" else ""}")
                if (it.hasAltitude()) appendLine("Altitude   ${fmt(it.altitude)} m")
            }
        }
        Screen.diagnostics = buildString {
            appendLine("${if (Screen.visible) "Foreground" else "Background"}   ·   ${(now-start)/1000} s   ·   $power")
            rates.forEach { (type,r) -> appendLine("${types[type]}   ${fmt(r.hz)} / ${r.requested} Hz") }
            appendLine("Missed samples (estimate)   ${motion.missed}")
            appendLine("Max gap   ${fmt(motion.maxGap)} ms sample   /   ${fmt(motion.maxProcessing)} ms processing")
            appendLine("Windows   $good valid   /   $bad invalid")
            appendLine("Motion age   ${data.opt("last_motion_age_ms").takeUnless { it == JSONObject.NULL } ?: "—"} ms")
            appendLine("\nMQTT   ·   $info")
        }
    }

    fun stop() {
        stopped = true
        handler.removeCallbacks(timer)
        sensors.unregisterListener(this)
        runCatching { locations.removeUpdates(this) }
        publisher?.stop()
    }
}
