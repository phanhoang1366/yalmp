package org.slopewatch.node

import org.junit.Assert.*
import org.junit.Test
import org.json.JSONObject
import kotlin.math.*

class NodeTest {
    private val flat = Vec(0.0,0.0,1.0)
    private fun run(hz: Int, seconds: Int, signal: (Double) -> Vec): List<Window> {
        val m = Motion(hz)
        return (0..hz*seconds).mapNotNull {
            m.sample(it*Motion.SECOND/hz,signal(it.toDouble()/hz))
        }
    }

    @Test fun ratesMatchPhoneReference() {
        assertEquals(50,sampleTarget(100,20_000))
        assertEquals(100,sampleTarget(100,0))
        assertEquals(50,sampleTarget(50,5000))
        for (hz in listOf(50,100,200)) {
            val windows = run(hz,4) { Vec(.06*sin(10*PI*it),0.0,1.0) }
            assertEquals(4,windows.size)
            assertEquals(.041,windows.last().rms!!,.003)
            assertEquals(sqrt(2.0),windows.last().crest!!,.08)
            assertEquals(listOf(false,false,true,true),windows.map { it.vibrating })
            assertEquals(1L,windows.last().vibrations)
            assertEquals(0L,windows.last().impacts)
        }
    }

    @Test fun noiseImpactReleaseAndRetrigger() {
        val quiet = run(100,3) { Vec(.001*sin(20*PI*it),0.0,1.0) }
        assertTrue(quiet.all { it.valid && it.impact == false && it.vibrating == false })
        val hit = run(100,3) { if (it == 1.5) Vec(.4,0.0,1.0) else flat }
        assertEquals(listOf(0L,1L,1L),hit.map { it.impacts })
        val cycles = run(100,14) { if (it < 4 || it >= 10) Vec(.06*sin(10*PI*it),0.0,1.0) else flat }
        assertEquals(false,cycles[9].vibrating)
        assertEquals(2L,cycles.last().vibrations)
    }

    @Test fun faceUpAndSustainedInclination() {
        val w = run(100,7) { if (it < 1) flat else Vec(.5,0.0,sqrt(.75)) }
        assertEquals(0.0,w.first().roll!!,1e-6)
        assertEquals(-30.0,w.last().pitch!!,.01)
        assertTrue(w.last().rms!! < .001)
        assertEquals(90.0,run(50,1) { Vec(0.0,1.0,0.0) }.single().roll!!,.001)
    }

    @Test fun irregularTimingAndInterruptions() {
        val m = Motion(100)
        val windows = (0..200).mapNotNull {
            val t = it*10_000_000L + (it%2)*2_000_000L
            m.sample(t,flat)
        }
        assertEquals(2,windows.size)
        assertTrue(windows.all { it.valid && it.rms == 0.0 })
        assertEquals("sampling_gap",m.sample(6_000_000_000L,flat)!!.reason)
        assertTrue(m.missed > 300)
        assertEquals("sampling_interrupted",m.interrupt(6_050_000_000L)!!.reason)
        assertNull(m.interrupt(7_000_000_000L))
        val sparse = Motion(100)
        assertEquals("insufficient_coverage",(0..50).mapNotNull { sparse.sample(it*20_000_000L,flat) }.single().reason)
    }

    private fun shared(name: String) = JSONObject(javaClass.getResourceAsStream("/mqtt/$name.json")!!
        .bufferedReader().use { it.readText() })

    private fun fixture(name: String) = shared("ios_$name").put("node_id","android-01").put("source","android")

    private fun JSONObject.similar(other: JSONObject): Boolean {
        if (length() != other.length()) return false
        return keys().asSequence().all { key ->
            val a = get(key)
            val b = other.get(key)
            when {
                a is JSONObject && b is JSONObject -> a.similar(b)
                a is Number && b is Number -> a.toDouble() == b.toDouble()
                else -> a == b
            }
        }
    }

    @Test fun phoneFixtures() {
        val motion = fixture("motion")
        val wire = Wire(Config(),motion.getString("session_id"))
        val w = Window(128_000_000_000L,.0125,.05,1.25,-2.5,false,0,0,null,100,100,10.0)
        val wall = 1797683696000L
        val packet = wire.motion(w,wall)
        assertEquals("slopewatch/v1/nodes/android-01/telemetry/motion",packet.topic)
        assertTrue(motion.similar(JSONObject(packet.body)))
        val invalid = w.copy(rms=null,peak=null,roll=null,pitch=null,reason="sampling_gap",
            samples=42,gapMs=500.0,impacts=3,vibrations=1,vibrating=true)
        assertTrue(fixture("motion_invalid").similar(JSONObject(wire.motion(invalid,wall).body)))
        val env = wire.packet("ENV",128000,wall,obj("pressure_hpa" to 1008.42))
        assertTrue(fixture("environment").similar(JSONObject(env.body)))
        assertTrue(fixture("status").similar(JSONObject(wire.status(false,"connection_lost"))))
    }

    @Test fun androidWithoutPressure() {
        val wire = Wire(Config(node="handset-a",portable=true),"session-handset-a")
        val caps = mapOf("accelerometer" to true,"pressure" to false,"ambient_light" to true)
        assertTrue(shared("android_metadata").similar(JSONObject(wire.metadata(caps))))
        val w = Window(128_000_000_000L,.01,.04,2.0,-1.0,false,0,0,null,100,100,10.0)
        assertTrue(shared("android_motion").similar(JSONObject(wire.motion(w,1797683691000L).body)))
        val env = Environment(setOf("light_lux"))
        assertFalse(env.observe("pressure_hpa",1010.0,132000,1797683695000L))
        assertTrue(env.observe("light_lux",250.0,133000,1797683696000L))
        val actual = env.packets(wire,133500).single()
        val expected = shared("android_environment")
        // The packet uses the exact event tick, so the optional observation age is redundant.
        expected.getJSONObject("data").remove("light_lux_age_s")
        assertTrue(expected.similar(JSONObject(actual.body)))
        assertEquals("slopewatch/v1/nodes/handset-a/telemetry/environment",actual.topic)
        assertTrue(env.packets(wire,140000).isEmpty())
        val health = JSONObject()
        env.addHealth(health,133500)
        assertEquals(1,health.length())
        assertFalse(health.getBoolean("environment_stale"))
        env.addHealth(health,140000)
        assertTrue(health.getBoolean("environment_stale"))
    }

    @Test fun sparseChannelsPreserveCaptureTimes() {
        val env = Environment(setOf("temperature_c","humidity_percent","light_lux","pressure_hpa"))
        val wire = Wire(Config())
        assertFalse(env.observe("temperature_c",-41.0,1,1))
        assertFalse(env.observe("humidity_percent",101.0,1,1))
        assertFalse(env.observe("light_lux",Double.NaN,1,1))
        assertFalse(env.observe("pressure_hpa",0.0,1,1))
        assertTrue(env.packets(wire,1).isEmpty())
        env.observe("humidity_percent",0.0,100,1000)
        env.observe("temperature_c",-5.0,100,1000)
        env.observe("light_lux",0.0,200,1100)
        val samples = env.packets(wire,250)
        assertEquals(listOf(100L,200L),samples.map { it.tick })
        val first = JSONObject(samples.first().body)
        assertEquals(Wire.stamp(1000),first.getString("measured_at"))
        assertTrue(obj("humidity_percent" to 0,"temperature_c" to -5).similar(first.getJSONObject("data")))
        assertTrue(obj("light_lux" to 0).similar(JSONObject(samples.last().body).getJSONObject("data")))
        env.observe("pressure_hpa",1000.0,300,1200)
        assertTrue(env.packets(wire,400).isEmpty())
        env.observe("pressure_hpa",999.0,4500,5400)
        val last = env.packets(wire,5250).single()
        assertTrue(obj("pressure_hpa" to 999).similar(JSONObject(last.body).getJSONObject("data")))
    }

    @Test fun noEnvironmentalHardware() {
        val wire = Wire(Config(node="handset-b"),"session-handset-b")
        val env = Environment(emptySet())
        val data = obj("battery_pct" to 62,"motion_stale" to false)
        env.addHealth(data,128000)
        assertTrue(env.packets(wire,128000).isEmpty())
        val health = wire.packet("HEALTH",128000,1797683691000L,data)
        assertTrue(shared("android_health_no_env").similar(JSONObject(health.body)))
    }

    @Test fun optionalSensorsAndDeniedPermissions() {
        val cfg = Config(location=60)
        assertFalse(cfg.locationAllowed(false,true))
        assertFalse(cfg.locationAllowed(true,false))
        assertFalse(Config().locationAllowed(true,true))
        assertTrue(cfg.locationAllowed(true,true))
        assertFalse(Config(node="bad/id").valid())
        val caps = JSONObject(Wire(cfg).metadata(mapOf("pressure" to false,"accelerometer" to true)))
        assertFalse(caps.getJSONObject("capabilities").getBoolean("pressure"))
        assertEquals("android",caps.getString("source"))
    }

    @Test fun capacityExpiryAndReconnect() {
        val q = Outbox(2,60)
        val a = Packet("t","original",1)
        q.add(a,1)
        assertSame(a,q.next(2))
        q.add(Packet("t","old",2),2)
        q.add(Packet("t","new",3),3)
        assertEquals(1L,q.dropped)
        q.finish(false)
        assertSame(a,q.next(25))
        q.finish(true)
        assertEquals(2L,q.submitted)
        assertEquals(1L,q.acknowledged)
        assertNull(q.next(64))
        assertEquals(1L,q.expired)
        assertEquals(0,q.pending)
    }
}
