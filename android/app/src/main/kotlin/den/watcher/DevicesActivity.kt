package den.watcher

import android.app.Activity
import android.content.Intent
import android.content.res.ColorStateList
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.View
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * The Devices tab: the hub's devices with whether they answer, their usage
 * now and their alerts, read from the hub every few seconds while the tab
 * is open (Fleet), on a thread of its own. Away from the home network the
 * hub cannot be reached, so the tab says so instead, and the bar shows it
 * greyed out.
 */
class DevicesActivity : Activity() {
    private lateinit var settings: Settings
    private val main = Handler(Looper.getMainLooper())
    private val background: ExecutorService = Executors.newSingleThreadExecutor()
    private var resumed = false

    /** The devices last read, or null before the first answer. */
    private var devices: List<FleetDevice>? = null

    /** Whether the hub did not answer the last time it was asked. */
    private var failed = false

    /** Whether the hub was asked at least once since the tab was opened, for the screenshots. */
    var asked = false
        private set

    private val refresh = object : Runnable {
        override fun run() {
            read()
            main.postDelayed(this, REFRESH_MILLIS)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_devices)
        settings = Settings(this)
        findViewById<View>(R.id.devices_open_hub).setOnClickListener {
            val page = HubAddress.pageUrl(settings.hubAddress) ?: return@setOnClickListener
            try {
                startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(page)))
            } catch (_: android.content.ActivityNotFoundException) {
                Toast.makeText(this, R.string.no_browser, Toast.LENGTH_SHORT).show()
            }
        }
    }

    override fun onResume() {
        super.onResume()
        resumed = true
        Tabs.show(this)
        main.post(refresh)
    }

    override fun onPause() {
        resumed = false
        main.removeCallbacks(refresh)
        super.onPause()
    }

    override fun onDestroy() {
        main.removeCallbacksAndMessages(null)
        background.shutdown()
        super.onDestroy()
    }

    /** Asks the hub for its devices, only on the home network, and shows the answer. */
    private fun read() {
        Tabs.show(this)
        if (!Fleet.reachable(this)) {
            devices = null
            show()
            return
        }
        val address = settings.hubAddress
        background.execute {
            val read = Fleet.read(address)
            main.post {
                if (!resumed) return@post
                asked = true
                failed = read == null
                if (read != null) {
                    devices = read
                }
                show()
            }
        }
        show()
    }

    private fun show() {
        val home = Fleet.reachable(this)
        val list = findViewById<LinearLayout>(R.id.devices_list)
        val state = findViewById<TextView>(R.id.devices_state)
        val shown = if (home) devices else null
        findViewById<TextView>(R.id.devices_heading).text = shown?.let { all ->
            resources.getQuantityString(R.plurals.devices_answering, all.size, all.count { it.answering }, all.size)
        } ?: getString(R.string.tab_devices)
        state.text = when {
            HubAddress.pageUrl(settings.hubAddress) == null -> getString(R.string.devices_no_hub)
            !home -> getString(R.string.devices_away)
            failed -> getString(R.string.devices_failed)
            shown == null -> getString(R.string.devices_asking)
            shown.isEmpty() -> getString(R.string.devices_none)
            else -> ""
        }
        state.visibility = if (state.text.isEmpty()) View.GONE else View.VISIBLE
        findViewById<View>(R.id.devices_open_hub).visibility = if (home) View.VISIBLE else View.GONE
        list.removeAllViews()
        for (device in shown.orEmpty()) {
            val row = layoutInflater.inflate(R.layout.device_row, list, false)
            row.findViewById<View>(R.id.device_dot).backgroundTintList = ColorStateList.valueOf(getColor(dotColor(device)))
            row.findViewById<TextView>(R.id.device_name).text = device.name
            row.findViewById<TextView>(R.id.device_detail).text = detail(device)
            row.findViewById<TextView>(R.id.device_alerts).apply {
                text = if (device.alerts > 0) resources.getQuantityString(R.plurals.devices_alerts, device.alerts, device.alerts) else ""
                visibility = if (device.alerts > 0) View.VISIBLE else View.GONE
            }
            list.addView(row)
        }
    }

    /** Green while it answers; red for a server that does not, as that is an outage, and grey for a PC or phone, which is just not in use. */
    private fun dotColor(device: FleetDevice): Int = when {
        device.answering -> R.color.ok
        device.kind == "server" -> R.color.error
        else -> R.color.off
    }

    private fun detail(device: FleetDevice): String {
        if (!device.answering) {
            return getString(if (device.kind == "server") R.string.devices_no_answer else R.string.devices_not_in_use)
        }
        return listOfNotNull(
            device.cpuPercent?.let { getString(R.string.devices_cpu, Math.round(it)) },
            device.memoryPercent?.let { getString(R.string.devices_memory, Math.round(it)) },
            device.batteryPercent?.let { getString(R.string.devices_battery, Math.round(it)) },
            device.celsius?.let { getString(R.string.devices_celsius, Math.round(it)) },
        ).joinToString(" · ")
    }

    private companion object {
        /** How often the hub is asked while the tab is open, as often as its own page asks. */
        const val REFRESH_MILLIS = 5_000L
    }
}
