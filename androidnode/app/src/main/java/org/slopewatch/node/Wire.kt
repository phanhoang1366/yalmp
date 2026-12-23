package org.slopewatch.node

import org.json.JSONObject
import java.time.Instant
import java.time.format.DateTimeFormatterBuilder
import java.util.UUID

data class Config(
    val node: String = "android-01", val host: String = "", val port: Int = 8883,
    val user: String = "", val prefix: String = "slopewatch/v1/nodes",
    val portable: Boolean = false, val hz: Int = 100, val location: Int = -1,
    val publishPosition: Boolean = false, val awake: Boolean = true
) {
    fun valid() = node.matches(Regex("[A-Za-z0-9_.-]{1,64}")) && port in 1..65535 &&
        host.matches(Regex("[A-Za-z0-9.-]*")) && prefix.split('/').all { it.matches(Regex("[A-Za-z0-9_.-]+")) }
    val mode get() = if (portable) "portable" else "stationary"
    val root get() = "$prefix/$node/"
    fun locationAllowed(granted: Boolean, available: Boolean) = location >= 0 && granted && available
}

data class Packet(val topic: String, val body: String, val tick: Long)
fun obj(vararg fields: Pair<String,Any?>) = JSONObject().apply {
    fields.forEach { (key,value) -> put(key,value ?: JSONObject.NULL) }
}

class Wire(val config: Config, private val session: String = UUID.randomUUID().toString()) {
    private var sequence = 0L
    private fun identity() = obj("schema_version" to 1, "node_id" to config.node, "source" to "android")
    fun metadata(caps: Map<String,Boolean>) = identity().put("capabilities", JSONObject(caps)).toString()
    fun status(online: Boolean, reason: String) = identity().put("online",online).put("reason",reason).toString()

    fun packet(kind: String, tick: Long, wall: Long, data: JSONObject, quality: JSONObject? = null): Packet {
        val suffix = when (kind) {
            "MOT" -> "telemetry/motion"
            "POS" -> "telemetry/position"
            "ENV" -> "telemetry/environment"
            "HEALTH" -> "diagnostics"
            else -> error("Unknown kind")
        }
        val body = identity().put("session_id",session).put("sequence",++sequence)
            .put("deployment_mode",config.mode).put("source_uptime_ms",tick)
            .put("measured_at",stamp(wall)).put("message_type",kind).put("data",data)
        if (quality != null) body.put("quality",quality)
        return Packet(config.root+suffix,body.toString(),tick)
    }

    fun motion(w: Window, wall: Long) = packet("MOT",w.end/1_000_000,wall,obj(
        "rms_g" to w.rms,"peak_g" to w.peak,"crest_factor" to w.crest,
        "roll_deg" to w.roll,"pitch_deg" to w.pitch,"valid" to w.valid,
        "vibration_active" to w.vibrating,"impact" to w.impact,
        "impact_events" to w.impacts,"vibration_events" to w.vibrations
    ), w.reason?.let { obj("reason" to it,"sample_count" to w.samples,
        "expected_samples" to w.expected,"max_sample_gap_ms" to w.gapMs) })

    companion object {
        private val format = DateTimeFormatterBuilder().appendInstant(3).toFormatter()
        fun stamp(ms: Long): String = format.format(Instant.ofEpochMilli(ms))
    }
}

// At most one publish awaits PUBACK. Its slot remains reserved on disconnect.
class Outbox(private val capacity: Int = 128, private val maxAge: Long = 60_000) {
    private val waiting = java.util.ArrayDeque<Packet>()
    private var sending: Packet? = null
    var expired = 0L; private set
    var dropped = 0L; private set
    var submitted = 0L; private set
    var acknowledged = 0L; private set
    val pending get() = waiting.size + if (sending != null) 1 else 0

    fun expire(now: Long) {
        val before = waiting.size
        waiting.removeIf { now-it.tick > maxAge }
        expired += before-waiting.size
    }

    fun add(p: Packet, now: Long) {
        expire(now)
        if (now-p.tick > maxAge) { expired++; return }
        if (pending >= capacity) {
            dropped++
            if (waiting.pollFirst() == null) return
        }
        waiting.addLast(p)
    }

    fun next(now: Long): Packet? {
        expire(now)
        check(sending == null)
        sending = waiting.pollFirst()
        if (sending != null) submitted++
        return sending
    }

    fun finish(ok: Boolean) {
        val p = checkNotNull(sending)
        if (ok) acknowledged++ else waiting.addFirst(p)
        sending = null
    }
}
