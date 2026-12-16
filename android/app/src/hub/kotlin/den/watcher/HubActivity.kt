package den.watcher

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Intent
import android.graphics.Bitmap
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.View
import android.widget.Button
import android.widget.ImageView
import android.widget.Switch
import android.widget.TextView
import android.widget.Toast
import com.google.zxing.BarcodeFormat
import com.google.zxing.WriterException
import com.journeyapps.barcodescanner.BarcodeEncoder

/**
 * The hub app's Hub tab: whether the hub runs and where, the page's
 * address as a code for the other phones to scan, switching the hub and
 * opening its page, and where this device's own recording sends.
 */
class HubActivity : Activity() {
    private val handler = Handler(Looper.getMainLooper())

    /** The page address the code shows, so it is drawn again only when it changes. */
    private var shownCode: String? = null

    private val refresh = object : Runnable {
        override fun run() {
            // The line above the tabs with when the hub last took the usage.
            Tabs.show(this@HubActivity)
            show()
            handler.postDelayed(this, REFRESH_MILLIS)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_hub)
        Flavor.start(this)
        val state = HubState(this)
        val run = findViewById<Switch>(R.id.hub_run)
        run.isChecked = state.wanted
        run.setOnCheckedChangeListener { _, on ->
            state.wanted = on
            if (on) {
                state.failure = ""
                HubService.start(this)
            } else {
                HubService.stop(this)
                state.running = false
            }
            show()
        }
        findViewById<Button>(R.id.hub_open).setOnClickListener {
            try {
                startActivity(Intent(Intent.ACTION_VIEW, Uri.parse("http://${HubConfig.LOCAL_ADDRESS}/")))
            } catch (_: ActivityNotFoundException) {
                Toast.makeText(this, R.string.no_browser, Toast.LENGTH_SHORT).show()
            }
        }
        findViewById<Button>(R.id.hub_send_here).setOnClickListener { sendHere() }
        findViewById<Button>(R.id.hub_home_too).setOnClickListener { homeToo() }
    }

    override fun onResume() {
        super.onResume()
        Tabs.show(this)
        handler.post(refresh)
    }

    override fun onPause() {
        handler.removeCallbacks(refresh)
        super.onPause()
    }

    /**
     * Sends this device's recording to its own hub again, after another
     * hub's code was scanned; this device cannot scan the code on its own
     * screen. As after a scan, the pairing starts anew, and not while the
     * other hub locks the address. A hub that runs is started again, as it
     * pairs the phone part of its device at its start.
     */
    private fun sendHere() {
        val settings = Settings(this)
        synchronized(Recorder.hubLock) {
            if (settings.locked()) {
                show()
                return
            }
            settings.changeHub(HubConfig.LOCAL_ADDRESS)
        }
        val state = HubState(this)
        if (state.wanted) {
            HubService.stop(this)
            state.running = false
            HubService.start(this)
        }
        show()
    }

    /**
     * Makes the network the device is on a home network too, as a second
     * Wi-Fi at home or a new router; the service, started again, tells the
     * hub at once.
     */
    private fun homeToo() {
        val state = HubState(this)
        val network = HubConfig.network(Networks.current(this), WifiLog.connected(this)) ?: return
        state.homes = state.homes + network
        state.away = false
        if (state.wanted) {
            HubService.start(this)
        }
        show()
    }

    fun show() {
        val state = HubState(this)
        findViewById<TextView>(R.id.hub_status).text = HubService.statusText(this)
        // Away from home only this device sees the page, so no code to scan.
        val page = if (state.wanted && state.running && !state.away) HubConfig.pageUrl(LanAddress.ipv4(this)) else null
        val code = findViewById<ImageView>(R.id.hub_code)
        if (page != shownCode) {
            code.setImageBitmap(page?.let(::drawCode))
            shownCode = page
        }
        val showCode = page != null && code.drawable != null
        code.visibility = if (showCode) View.VISIBLE else View.GONE
        findViewById<View>(R.id.hub_code_hint).visibility = code.visibility
        findViewById<View>(R.id.hub_open).isEnabled = state.wanted && state.running
        findViewById<View>(R.id.hub_home_too).visibility = if (state.wanted && state.away) View.VISIBLE else View.GONE
        // Only while this device's recording sends to its own hub.
        val settings = Settings(this)
        val own = settings.hubAddress == HubConfig.LOCAL_ADDRESS
        findViewById<View>(R.id.hub_own_phone).visibility = if (own) View.VISIBLE else View.GONE
        // While it sends to another hub: which, and the way back, unless that hub locks the address, as it locks scanning.
        val other = findViewById<TextView>(R.id.hub_other_hub)
        other.text = getString(R.string.hub_other_hub, settings.hubAddress)
        other.visibility = if (own) View.GONE else View.VISIBLE
        findViewById<View>(R.id.hub_send_here).visibility = if (own || settings.locked()) View.GONE else View.VISIBLE
        // Known once the recording took its first reading.
        val root = findViewById<TextView>(R.id.hub_root)
        when (Root.granted) {
            true -> root.setText(R.string.hub_root_on)
            false -> root.setText(R.string.hub_root_off)
            null -> {}
        }
        root.visibility = if (Root.granted == null) View.GONE else View.VISIBLE
    }

    /** The code of the page's address, as the phone app scans it from the hub's page, or null. */
    private fun drawCode(page: String): Bitmap? = try {
        BarcodeEncoder().encodeBitmap(page, BarcodeFormat.QR_CODE, CODE_PIXELS, CODE_PIXELS)
    } catch (_: WriterException) {
        null
    }

    private companion object {
        const val REFRESH_MILLIS = 5_000L

        /** The code's size in pixels, which the ImageView scales. */
        const val CODE_PIXELS = 512
    }
}
