package org.slopewatch.node

import android.os.SystemClock.elapsedRealtime
import org.eclipse.paho.client.mqttv3.MqttClient
import org.eclipse.paho.client.mqttv3.MqttConnectOptions
import org.eclipse.paho.client.mqttv3.persist.MemoryPersistence
import org.json.JSONObject
import java.util.concurrent.ScheduledThreadPoolExecutor
import java.util.concurrent.TimeUnit

class Publisher(private val wire: Wire, private val password: String, private val metadata: String) {
    private val cfg = wire.config
    private val queue = Outbox()
    private val io = ScheduledThreadPoolExecutor(1)
    private var client: MqttClient? = null
    private var retryAt = 0L
    private var delay = 1
    private var connects = 0L
    @Volatile private var state = "Local only"
    @Volatile private var stopped = false
    val enabled get() = cfg.host.isNotEmpty()
    val connected get() = state == "Connected"

    init {
        if (enabled) {
            state = "Connecting"
            io.scheduleWithFixedDelay(::pump,0,100,TimeUnit.MILLISECONDS)
        }
    }

    fun offer(p: Packet) = synchronized(queue) {
        if (enabled && !stopped) queue.add(p,elapsedRealtime())
    }

    fun report(data: JSONObject): String = synchronized(queue) {
        queue.expire(elapsedRealtime())
        data.put("mqtt_submitted",queue.submitted).put("mqtt_acknowledged",queue.acknowledged)
            .put("mqtt_pending",queue.pending).put("mqtt_expired",queue.expired)
            .put("mqtt_capacity_drops",queue.dropped).put("mqtt_dropped",queue.dropped+queue.expired)
            .put("mqtt_reconnects",(connects-1).coerceAtLeast(0)).put("mqtt_sent_qos0",0)
        "$state\nSubmitted ${queue.submitted}   ACK ${queue.acknowledged}   Pending ${queue.pending}\n" +
            "Expired ${queue.expired}   Capacity drops ${queue.dropped}   Reconnects ${(connects-1).coerceAtLeast(0)}"
    }

    private fun open(): MqttClient {
        state = "Connecting"
        val c = MqttClient("ssl://${cfg.host}:${cfg.port}", "sw-${cfg.node}", MemoryPersistence())
        client = c
        c.setTimeToWait(12000)
        c.connect(MqttConnectOptions().apply {
            mqttVersion = MqttConnectOptions.MQTT_VERSION_3_1_1
            connectionTimeout = 8
            keepAliveInterval = 30
            isCleanSession = true
            setHttpsHostnameVerificationEnabled(true)
            if (cfg.user.isNotEmpty()) {
                userName = cfg.user
                this.password = this@Publisher.password.toCharArray()
            }
            setWill(cfg.root+"status",wire.status(false,"connection_lost").toByteArray(),1,true)
        })
        c.publish(cfg.root+"meta", metadata.toByteArray(),1,true)
        c.publish(cfg.root+"status",wire.status(true,"connected").toByteArray(),1,true)
        synchronized(queue) { connects++ }
        state = "Connected"
        delay = 1
        return c
    }

    private fun pump() {
        if (stopped || elapsedRealtime() < retryAt) return
        try {
            val c = client ?: open()
            check(c.isConnected)
            if (stopped) return
            val p = synchronized(queue) { queue.next(elapsedRealtime()) } ?: return
            var ok = false
            try {
                c.publish(p.topic,p.body.toByteArray(),1,false)
                ok = true
            } finally {
                synchronized(queue) { queue.finish(ok) }
            }
        } catch (e: Exception) {
            state = "Retry in $delay s · ${e.cause?.javaClass?.simpleName ?: e.javaClass.simpleName}"
            close(false)
            retryAt = elapsedRealtime() + delay*1000L
            delay = (delay*2).coerceAtMost(60)
        }
    }

    private fun close(clean: Boolean) {
        val c = client ?: return
        client = null
        val offline = clean && c.isConnected && runCatching {
            c.publish(cfg.root+"status",wire.status(false,"shutdown").toByteArray(),1,true)
        }.isSuccess
        runCatching { c.disconnectForcibly(0,1000,offline) }
        runCatching { c.close(true) }
    }

    fun stop() {
        stopped = true
        io.execute { close(true) }
        io.shutdown()
    }
}
