package den.watcher

import android.Manifest
import android.app.Activity
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.text.format.DateFormat
import android.view.View
import android.widget.Button
import android.widget.TextView
import android.widget.Toast
import com.google.zxing.client.android.Intents
import com.journeyapps.barcodescanner.CaptureActivity

/**
 * What Today (MainActivity) and Settings (SettingsActivity) share: the
 * bottom bar, showing their state again every few seconds while they are
 * open, the cards with the pairing code and the hub's address, scanning the
 * hub's code, and switching recording on and off.
 */
abstract class Screen : Activity() {
    protected lateinit var settings: Settings
    private val handler = Handler(Looper.getMainLooper())

    private val refresh = object : Runnable {
        override fun run() {
            // The Devices tab greys out as the phone leaves the home network.
            Tabs.show(this@Screen)
            show()
            handler.postDelayed(this, REFRESH_MILLIS)
        }
    }

    /** Shows the screen's state again: after a change, and every REFRESH_MILLIS while it is open. */
    protected abstract fun show()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        settings = Settings(this)
    }

    /** Sets up the pairing code and the hub's address, once the screen's layout is set. */
    protected fun setUpHubCards() {
        findViewById<TextView>(R.id.code).text = PairingCode.format(settings.code)
        findViewById<Button>(R.id.scan).setOnClickListener { scanCode() }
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

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        show()
    }

    /** Opens the scanner for the code on the hub's page, unless the hub's address is locked. */
    private fun scanCode() {
        if (settings.locked()) {
            show()
            return
        }
        // Not the library's IntentIntegrator, which needs androidx.fragment for its fragment support.
        val intent = Intent(this, CaptureActivity::class.java)
            .setAction(Intents.Scan.ACTION)
            .putExtra(Intents.Scan.FORMATS, "QR_CODE")
            .putExtra(Intents.Scan.PROMPT_MESSAGE, getString(R.string.scan_prompt))
            .putExtra(Intents.Scan.BEEP_ENABLED, false)
            .putExtra(Intents.Scan.ORIENTATION_LOCKED, false)
        startActivityForResult(intent, SCAN_REQUEST)
    }

    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        if (requestCode != SCAN_REQUEST) {
            super.onActivityResult(requestCode, resultCode, data)
            return
        }
        // Null when the scan was cancelled.
        val code = data?.takeIf { resultCode == RESULT_OK }?.getStringExtra(Intents.Scan.RESULT) ?: return
        val scanned = HubAddress.fromCode(code)
        if (scanned == null) {
            Toast.makeText(this, R.string.scan_invalid, Toast.LENGTH_LONG).show()
            return
        }
        // A push that is taking the old hub's answer finishes first, so it is not kept for the new one.
        synchronized(Recorder.hubLock) {
            // The hub may have locked it while the scanner was open.
            if (settings.locked()) {
                show()
                return
            }
            settings.changeHub(scanned)
        }
        Toast.makeText(this, R.string.address_saved, Toast.LENGTH_SHORT).show()
        if (settings.recording) {
            // Tries the new address right away.
            RecorderService.start(this)
        } else {
            setRecording(true)
        }
    }

    protected fun setRecording(on: Boolean) {
        if (!on && settings.locked()) {
            show()
            return
        }
        settings.recording = on
        if (on) {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
                checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
            ) {
                requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 0)
            }
            SyncJob.schedule(this)
            RecorderService.start(this)
        } else {
            RecorderService.stop(this)
            SyncJob.cancel(this)
        }
        show()
    }

    /** The hub's address, and whether it is locked or the hub allows a change. */
    protected fun showAddress() {
        val address = findViewById<TextView>(R.id.address)
        val addressHint = findViewById<TextView>(R.id.address_hint)
        val scan = findViewById<Button>(R.id.scan)
        val locked = settings.locked()
        address.text = settings.hubAddress.ifEmpty { getString(R.string.address_none) }
        val releasedUntil = settings.releasedUntil
        val released = !locked && settings.paired && releasedUntil > 0
        addressHint.text = when {
            locked -> getString(R.string.address_locked)
            released -> {
                val time = DateFormat.getTimeFormat(this).format(java.util.Date(releasedUntil * 1000))
                getString(R.string.address_released, time)
            }
            else -> getString(R.string.address_hint)
        }
        address.setCompoundDrawablesRelativeWithIntrinsicBounds(
            when {
                locked -> R.drawable.ic_lock
                released -> R.drawable.ic_lock_open
                else -> 0
            },
            0,
            0,
            0,
        )
        addressHint.setTextColor(getColor(if (released) R.color.waiting else R.color.on_surface_variant))
        // Scanning is the first thing to do without a hub, and of no use while the hub locks it.
        scan.visibility = if (locked) View.GONE else View.VISIBLE
        showPicked(scan, settings.hubAddress.isEmpty())
        showAway()
    }

    /**
     * The away port the hub told the phone, read only: the hub hands it over
     * in its answers at home, so it shows only once the phone is paired.
     */
    private fun showAway() {
        findViewById<View>(R.id.away_group).visibility = if (settings.paired) View.VISIBLE else View.GONE
        val known = Away.pushUrl(settings.awayAddress) != null
        findViewById<TextView>(R.id.away_address).text =
            if (known) settings.awayAddress else getString(R.string.away_none)
        findViewById<TextView>(R.id.away_hint).setText(if (known) R.string.away_hint else R.string.away_none_hint)
    }

    /** A choice filled while picked and outlined otherwise, as the map's ranges. */
    protected fun showPicked(button: Button, picked: Boolean) {
        button.setBackgroundResource(if (picked) R.drawable.button_filled else R.drawable.button_outlined)
        button.setTextColor(getColorStateList(if (picked) R.color.button_filled_text else R.color.button_outlined_text))
    }

    protected fun openInBrowser(url: String) {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
        } catch (_: android.content.ActivityNotFoundException) {
            Toast.makeText(this, R.string.no_browser, Toast.LENGTH_SHORT).show()
        }
    }

    protected companion object {
        const val REFRESH_MILLIS = 5_000L
        private const val SCAN_REQUEST = 1
        const val DISABLED_ALPHA = 0.5f
    }
}
