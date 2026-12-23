package org.slopewatch.node

import org.json.JSONObject

/** One latest sample per registered channel. All times use elapsedRealtime milliseconds. */
class Environment(private val supported: Set<String>) {
    data class Reading(val value: Double, val tick: Long, val wall: Long)
    private val latest = mutableMapOf<String, Reading>()
    private val pending = mutableSetOf<String>()
    private var next = 0L

    fun observe(key: String, value: Double, tick: Long, wall: Long): Boolean {
        if (key !in supported || !value.isFinite() || tick <= (latest[key]?.tick ?: -1L)) return false
        val valid = when (key) {
            "pressure_hpa" -> value > 0
            "light_lux" -> value >= 0
            "temperature_c" -> value in -40.0..80.0
            "humidity_percent" -> value in 0.0..100.0
            else -> false
        }
        if (!valid) return false
        latest[key] = Reading(value, tick, wall)
        pending.add(key)
        return true
    }

    fun packets(wire: Wire, now: Long): List<Packet> {
        if (now < next || pending.isEmpty()) return emptyList()
        val groups = pending.groupBy { latest.getValue(it).tick }.toSortedMap()
        pending.clear()
        next = now + 5000
        return groups.map { (tick, keys) ->
            val data = JSONObject()
            keys.forEach { data.put(it, latest.getValue(it).value) }
            wire.packet("ENV", tick, latest.getValue(keys.first()).wall, data)
        }
    }

    fun addHealth(data: JSONObject, now: Long) {
        if (supported.isEmpty()) return
        data.put("environment_stale", latest.values.none { now - it.tick in 0L..5000L })
        if ("pressure_hpa" in supported) {
            val age = latest["pressure_hpa"]?.let { (now - it.tick).coerceAtLeast(0) / 1000.0 }
            data.put("last_pressure_age_s", age ?: JSONObject.NULL)
        }
    }
}
