package org.slopewatch.node

import android.Manifest.permission.ACCESS_COARSE_LOCATION
import android.app.*
import android.content.*
import android.content.pm.ServiceInfo
import android.location.LocationManager
import android.os.*

class MonitorService : Service() {
    private val thread = HandlerThread("SlopeWatch sensors")
    private lateinit var worker: Handler
    private var capture: Capture? = null
    private var lock: PowerManager.WakeLock? = null
    private var started = false

    override fun onBind(intent: Intent?) = null
    override fun onCreate() {
        super.onCreate()
        thread.start()
        worker = Handler(thread.looper)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == "stop" || intent == null) {
            stopSelf()
            return START_NOT_STICKY
        }
        if (started) return START_NOT_STICKY
        val settings = Settings(this)
        val cfg = settings.read()
        val location = getSystemService(LocationManager::class.java)!!
        val available = runCatching { location.getProviders(true).any { it != LocationManager.PASSIVE_PROVIDER } }.getOrDefault(false)
        val useLocation = cfg.locationAllowed(granted(ACCESS_COARSE_LOCATION),available)
        try {
            val manager = getSystemService(NotificationManager::class.java)!!
            manager.createNotificationChannel(NotificationChannel("monitor","Monitoring",NotificationManager.IMPORTANCE_LOW))
            val stop = PendingIntent.getService(this,1,Intent(this,MonitorService::class.java).setAction("stop"),PendingIntent.FLAG_IMMUTABLE)
            val open = PendingIntent.getActivity(this,0,Intent(this,MainActivity::class.java),PendingIntent.FLAG_IMMUTABLE)
            val note = Notification.Builder(this,"monitor").setSmallIcon(R.drawable.pulse)
                .setContentTitle("SlopeWatch · ${cfg.node}").setContentText("Monitoring · ${cfg.mode}")
                .setOngoing(true).setUsesChronometer(true).setContentIntent(open)
                .addAction(Notification.Action.Builder(null,"Stop",stop).build()).build()
            var gps = useLocation
            if (Build.VERSION.SDK_INT >= 29) {
                val base = if (Build.VERSION.SDK_INT >= 34) ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE else 0
                try {
                    startForeground(1,note,base or if (gps) ServiceInfo.FOREGROUND_SERVICE_TYPE_LOCATION else 0)
                } catch (_: SecurityException) {
                    gps = false
                    startForeground(1,note,base)
                }
            } else startForeground(1,note)
            if (cfg.awake) {
                lock = getSystemService(PowerManager::class.java)!!.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK,"SlopeWatch:acquisition")
                // User-controlled session has no fixed end. onDestroy releases it.
                @Suppress("WakelockTimeout")
                lock?.acquire()
            }
            started = true
            Screen.running = true
            Screen.message = "Starting"
            val allowed = gps
            worker.post {
                try {
                    val secret = if (cfg.host.isEmpty()) "" else settings.password()
                    val session = Capture(this,worker,cfg,allowed,secret)
                    capture = session
                    session.begin()
                } catch (_: Exception) {
                    Screen.message = "Start failed · check sensors and saved password"
                    stopSelf()
                }
            }
        } catch (_: RuntimeException) {
            Screen.message = "Service unavailable · retry while visible"
            stopSelf()
        }
        return START_NOT_STICKY
    }

    override fun onDestroy() {
        worker.post {
            capture?.stop()
            thread.quitSafely()
        }
        lock?.let { if (it.isHeld) it.release() }
        Screen.running = false
        Screen.monitor = ""
        Screen.diagnostics = ""
        Screen.mqtt = "Disconnected"
        if (!Screen.message.contains("failed") && !Screen.message.contains("unavailable")) Screen.message = "Stopped"
        super.onDestroy()
    }
}
