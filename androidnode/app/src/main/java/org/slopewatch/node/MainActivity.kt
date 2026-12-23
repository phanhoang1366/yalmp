package org.slopewatch.node

import android.Manifest.permission.*
import android.app.Activity
import android.content.*
import android.content.pm.PackageManager.PERMISSION_GRANTED
import android.graphics.Typeface
import android.hardware.SensorManager
import android.os.*
import android.text.InputType
import android.view.*
import android.widget.*
import android.widget.LinearLayout.LayoutParams
import android.widget.LinearLayout.VERTICAL

fun Context.granted(permission: String) = checkSelfPermission(permission) == PERMISSION_GRANTED

object Screen {
    @Volatile var running = false
    @Volatile var visible = false
    @Volatile var message = "Ready"
    @Volatile var monitor = ""
    @Volatile var diagnostics = ""
    @Volatile var mqtt = "Disconnected"
}

class MainActivity : Activity() {
    private val settings by lazy { Settings(this) }
    private val handler = Handler(Looper.getMainLooper())
    private lateinit var title: TextView
    private lateinit var action: Button
    private lateinit var monitor: TextView
    private lateinit var diagnostics: TextView
    private lateinit var status: TextView
    private lateinit var settingsTab: Button
    private lateinit var pages: ViewFlipper
    private var waiting = false
    private val intervals = listOf(-1,60,300,900,0)
    private val Int.dp get() = (this*resources.displayMetrics.density).toInt()
    private fun column() = LinearLayout(this).apply { orientation = VERTICAL }
    private fun LinearLayout.label(s: String, size: Float = 16f, bold: Boolean = false) =
        TextView(this@MainActivity).also {
            it.text = s
            it.textSize = size
            if (bold) it.setTypeface(null,Typeface.BOLD)
            it.setPadding(0,10.dp,0,4.dp)
            it.setLineSpacing(2.dp.toFloat(),1.1f)
            addView(it)
        }
    private fun LinearLayout.tab(name: String, index: Int) = Button(this@MainActivity).also {
        it.text = name
        it.isAllCaps = false
        it.textSize = 14f
        it.setOnClickListener { pages.displayedChild = index }
        addView(it,LayoutParams(0,LayoutParams.WRAP_CONTENT,1f))
    }
    private fun page() = column().also { body ->
        pages.addView(ScrollView(this).apply { addView(body) })
    }

    override fun onCreate(state: Bundle?) {
        super.onCreate(state)
        actionBar?.hide()
        val root = column()
        root.setOnApplyWindowInsetsListener { view, insets ->
            @Suppress("DEPRECATION")
            view.setPadding(16.dp+insets.systemWindowInsetLeft,insets.systemWindowInsetTop+4.dp,
                16.dp+insets.systemWindowInsetRight,insets.systemWindowInsetBottom)
            insets
        }
        title = root.label("",22f,true)
        status = root.label("",15f)
        action = Button(this).apply {
            isAllCaps = false
            setOnClickListener {
                if (Screen.running) stopService(Intent(this@MainActivity, MonitorService::class.java))
                else start()
            }
        }
        root.addView(action)
        root.addView(LinearLayout(this).apply {
            tab("Monitor",0)
            tab("Diagnostics",1)
            settingsTab = tab("Settings",2)
        })
        pages = ViewFlipper(this)
        root.addView(pages,LayoutParams(LayoutParams.MATCH_PARENT,0,1f))
        monitor = page().label("",17f)
        page().apply {
            diagnostics = label("")
            label("Sensor inventory",19f,true)
            val sensors = getSystemService(SensorManager::class.java)!!
            sensors.getSensorList(android.hardware.Sensor.TYPE_ALL).forEach {
                label(it.name,16f,true)
                label("${it.vendor} · ${it.stringType}\nRange ${it.maximumRange} · Resolution ${it.resolution}\n" +
                    "Minimum delay ${it.minDelay} µs · ${it.power} mA",14f)
            }
        }
        buildSettings(page())
        pages.displayedChild = state?.getInt("page") ?: 0
        waiting = state?.getBoolean("waiting") ?: false
        setContentView(root)
    }

    private fun buildSettings(body: LinearLayout) = with(body) {
        val c = settings.read()
        fun field(name: String, value: String, type: Int = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS): EditText {
            label(name,14f,true)
            return EditText(this@MainActivity).also {
                it.isSingleLine = true
                it.inputType = type
                it.setText(value)
                it.contentDescription = name
                it.isSaveEnabled = false
                addView(it)
            }
        }
        fun choice(name: String, options: List<String>, index: Int): Spinner {
            label(name,14f,true)
            return Spinner(this@MainActivity).also {
                it.adapter = ArrayAdapter(this@MainActivity,android.R.layout.simple_spinner_dropdown_item,options)
                it.setSelection(index)
                it.minimumHeight = 48.dp
                addView(it)
            }
        }
        fun check(name: String, value: Boolean) = CheckBox(this@MainActivity).also {
            it.text = name
            it.isChecked = value
            addView(it)
        }
        label("Station",19f,true)
        val id = field("Node ID",c.node)
        val deployment = choice("Deployment",listOf("Stationary","Portable"),if (c.portable) 1 else 0)
        val hz = choice("Accelerometer",listOf("100 Hz","50 Hz"),if (c.hz == 50) 1 else 0)
        val awake = check("Keep CPU awake while monitoring with screen off",c.awake)
        val location = choice("Location",listOf("Disabled","Every minute","Every 5 minutes","Every 15 minutes","Continuous"),intervals.indexOf(c.location))
        val publish = check("Publish location to MQTT",c.publishPosition)
        label("MQTT over TLS",19f,true)
        label("Leave host blank for local monitoring. TLS always checks the host and system trust chain.",14f)
        val host = field("Broker hostname",c.host)
        val port = field("TLS port",c.port.toString(),InputType.TYPE_CLASS_NUMBER)
        val prefix = field("Topic prefix",c.prefix)
        val user = field("Username",c.user)
        val password = field("Password", "",InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD)
        label("Blank keeps the saved password unless host, port or username changes.",14f)
        val clear = check("Forget saved password",false)
        addView(Button(this@MainActivity).apply {
            text = "Save settings"
            setOnClickListener {
                if (Screen.running) return@setOnClickListener toast("Stop monitoring before editing")
                val config = Config(id.text.toString().trim(),host.text.toString().trim(),port.text.toString().toIntOrNull() ?: 0,
                    user.text.toString(),prefix.text.toString().trim().trim('/'),deployment.selectedItemPosition == 1,
                    if (hz.selectedItemPosition == 1) 50 else 100,intervals[location.selectedItemPosition],publish.isChecked,awake.isChecked)
                if (!config.valid()) return@setOnClickListener toast("Check node ID, host, port and topic prefix")
                try {
                    settings.save(config,password.text.toString(),clear.isChecked)
                    password.text.clear()
                    clear.isChecked = false
                    pages.displayedChild = 0
                    Screen.message = "Settings saved"
                } catch (_: Exception) { toast("Could not protect password in Android Keystore") }
            }
        })
    }

    private fun toast(s: String) = Toast.makeText(this,s,Toast.LENGTH_LONG).show()
    private fun start() {
        if (pages.displayedChild == 2) return toast("Save settings or select Monitor to use saved settings")
        val ask = mutableListOf<String>()
        if (Build.VERSION.SDK_INT >= 33 && !granted(POST_NOTIFICATIONS)) ask += POST_NOTIFICATIONS
        if (settings.read().location >= 0 && !granted(ACCESS_COARSE_LOCATION))
            ask += listOf(ACCESS_COARSE_LOCATION,ACCESS_FINE_LOCATION)
        if (ask.isEmpty()) launch() else requestPermissions(ask.toTypedArray(),1)
    }

    private fun launch() {
        waiting = false
        if (!Screen.visible || Screen.running) return
        try { startForegroundService(Intent(this,MonitorService::class.java)) }
        catch (_: RuntimeException) { toast("Cannot start monitoring. Try again while visible.") }
    }

    override fun onRequestPermissionsResult(code: Int, permissions: Array<out String>, results: IntArray) {
        super.onRequestPermissionsResult(code,permissions,results)
        if (code == 1) {
            if (Screen.visible) launch() else waiting = true
        }
    }

    override fun onSaveInstanceState(out: Bundle) {
        out.putInt("page",pages.displayedChild)
        out.putBoolean("waiting",waiting)
        super.onSaveInstanceState(out)
    }

    override fun onResume() {
        super.onResume()
        Screen.visible = true
        if (waiting) launch()
        refresh.run()
    }

    override fun onPause() {
        Screen.visible = false
        handler.removeCallbacks(refresh)
        super.onPause()
    }

    private val refresh = object : Runnable {
        override fun run() {
            val c = settings.read()
            val on = Screen.running
            title.text = "SlopeWatch · ${c.node}"
            status.text = "${c.mode}   /   ${Screen.message}   /   ${Screen.mqtt}"
            action.text = if (on) "Stop monitoring" else "Start monitoring"
            settingsTab.isEnabled = !on
            if (pages.displayedChild == 0) monitor.text = if (on) Screen.monitor else
                "Start monitoring to collect motion and environmental readings.\n\n" +
                (if (c.host.isBlank()) "Local only · Set an MQTT broker in Settings." else "TLS · ${c.host}:${c.port}")
            if (pages.displayedChild == 1) diagnostics.text = Screen.diagnostics +
                "\nLocation permission · " + when {
                    granted(ACCESS_FINE_LOCATION) -> "Precise"
                    granted(ACCESS_COARSE_LOCATION) -> "Approximate"
                    else -> "Off"
                } + "\nNotifications · " + getSystemService(android.app.NotificationManager::class.java)!!.areNotificationsEnabled()
            handler.postDelayed(this,250)
        }
    }
}
