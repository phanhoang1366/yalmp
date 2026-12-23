package org.slopewatch.node

import kotlin.math.*

// Respect hardware limits without lowering the coverage requirement during an outage.
fun sampleTarget(requested: Int, minDelayUs: Int): Int =
    if (minDelayUs <= 0) requested else min(requested, (1e6/minDelayUs).roundToInt().coerceAtLeast(1))

data class Vec(val x: Double, val y: Double, val z: Double) {
    val norm get() = hypot(hypot(x, y), z)
    operator fun minus(b: Vec) = Vec(x-b.x, y-b.y, z-b.z)
    fun toward(b: Vec, a: Double) = Vec(x+a*(b.x-x), y+a*(b.y-y), z+a*(b.z-z))
}

data class Window(
    val end: Long, val rms: Double?, val peak: Double?, val roll: Double?, val pitch: Double?,
    val vibrating: Boolean?, val impacts: Long, val vibrations: Long,
    val reason: String?, val samples: Int, val expected: Int, val gapMs: Double
) {
    val valid get() = reason == null
    val impact get() = peak?.let { it >= 0.1 }
    val crest get() = rms?.let { if (it > .001) peak!! / it else 0.0 }
}

// Event and arrival clocks are elapsedRealtimeNanos. Android reports +Z at rest face up.
class Motion(val hz: Int) {
    private var start = -1L
    private var last = -1L
    private var arrival = -1L
    private var gravity = Vec(0.0,0.0,0.0)
    private var previous = 0.0
    private var peak = 0.0
    private var energy = 0.0
    private var count = 0
    private var gap = 0.0
    private var above = 0
    private var below = 0
    private var active: Boolean? = null
    private var impacts = 0L
    private var vibrations = 0L
    var missed = 0L; private set
    var maxGap = 0.0; private set
    var maxProcessing = 0.0; private set

    private fun reset(time: Long) {
        start = time
        energy = 0.0
        peak = 0.0
        count = 0
        gap = 0.0
    }

    private fun close(end: Long, issue: String? = null): Window {
        val reason = issue ?: if (count * 5 < hz * 4) "insufficient_coverage" else null
        if (reason != null) {
            above = 0
            below = 0
            return Window(end,null,null,null,null,active,impacts,vibrations,reason,count,hz,gap)
        }
        val rms = sqrt(energy)
        above = if (rms >= .025) min(3, above+1) else 0
        below = if (rms <= .012) min(5, below+1) else 0
        if (active == null || below == 5) active = false
        if (above == 3 && active != true) {
            active = true
            vibrations = (vibrations+1) and 0xffffffffL
        }
        if (peak >= .1) impacts = (impacts+1) and 0xffffffffL
        val up = gravity.takeIf { it.norm > .001 }
        return Window(end,rms,peak,up?.let { Math.toDegrees(atan2(it.y,it.z)) },
            up?.let { Math.toDegrees(atan2(-it.x,hypot(it.y,it.z))) },
            active,impacts,vibrations,null,count,hz,gap)
    }

    fun interrupt(time: Long, reason: String = "sampling_interrupted"): Window? {
        if (last < 0) return null
        gap = max(gap,(time-last)/1e6)
        maxGap = max(maxGap,gap)
        val w = close(time.coerceIn(last,start+SECOND),reason)
        last = -1
        reset(-1)
        return w
    }

    fun sample(time: Long, g: Vec, now: Long = time): Window? {
        if (arrival >= 0) maxProcessing = max(maxProcessing,(now-arrival)/1e6)
        arrival = now
        if (!g.norm.isFinite()) return interrupt(time,"invalid_sample")
        var result: Window? = null
        if (last >= 0) {
            val dt = time-last
            if (dt <= 0) return interrupt(last,"sampling_gap")
            missed += max(0L,(dt*hz/1e9).roundToLong()-1)
            gap = max(gap,dt/1e6)
            maxGap = max(maxGap,gap)
            if (dt > 100_000_000) result = interrupt(time,"sampling_gap")
        }
        if (last < 0) {
            reset(time)
            gravity = g
        } else {
            val end = start+SECOND
            // Carry the previous sample across a boundary, splitting energy by duration.
            energy += previous*previous*((min(time,end)-last)/1e9)
            if (time >= end) {
                result = close(end)
                reset(end)
                energy = previous*previous*((time-end)/1e9)
                gap = (time-last)/1e6
            }
            gravity = gravity.toward(g,1-exp(-PI*((time-last)/1e9)))
        }
        previous = (g-gravity).norm
        peak = max(peak,previous)
        count++
        last = time
        return result
    }

    companion object { const val SECOND = 1_000_000_000L }
}
