package den.watcher

import android.Manifest
import android.app.Activity
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.ColorStateList
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.provider.Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS
import android.text.format.DateFormat
import android.view.View
import android.widget.Button
import android.widget.Switch
import android.widget.TextView
import android.widget.Toast
import com.google.zxing.integration.android.IntentIntegrator

/**
 * The app's main screen, in cards as on the website: how recording goes,
 * with a dot as on the hub's page and a way to the phone's route on a map
 * (MapActivity), the pairing code to enter on the hub, the hub's address,
 * scanned from the hub's page, which data to collect and what is sent. Once
 * the hub took a push, the hub's address, stopping and which data to collect
 * are locked until the hub allows a change.
 */
class MainActivity : Activity() {
    private lateinit var settings: Settings
    private lateinit var address: TextView
    private lateinit var addressHint: TextView
    private lateinit var scan: Button
    private lateinit var toggle: Button
    private lateinit var state: TextView
    private lateinit var status: TextView
    private lateinit var problemLine: TextView
    private lateinit var dot: View
    private lateinit var openHub: Button
    private val handler = Handler(Looper.getMainLooper())
    private var showingDataChoice = false

    private val refresh = object : Runnable {
        override fun run() {
            showStatus()
            Flavor.onShow(this@MainActivity)
            handler.postDelayed(this, REFRESH_MILLIS)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)
        settings = Settings(this)

        findViewById<TextView>(R.id.code).text = PairingCode.format(settings.code)
        // The hub app's hub, before the rest reads the settings it may set.
        Flavor.onCreate(this)

        address = findViewById(R.id.address)
        addressHint = findViewById(R.id.address_hint)
        scan = findViewById(R.id.scan)
        scan.setOnClickListener { scanCode() }

        toggle = findViewById(R.id.toggle)
        toggle.setOnClickListener { setRecording(!settings.recording) }

        state = findViewById(R.id.state)
        status = findViewById(R.id.status)
        problemLine = findViewById(R.id.problem)
        dot = findViewById(R.id.dot)
        openHub = findViewById(R.id.open_hub)
        openHub.setOnClickListener { openHubPage() }
        findViewById<Button>(R.id.open_map).setOnClickListener { startActivity(Intent(this, MapActivity::class.java)) }

        findViewById<Button>(R.id.network_usual).setOnClickListener {
            settings.otherNetwork?.let { settings.usualNetworks += it }
            settings.otherNetwork = null
            OtherNetworkNotice.hide(this)
            showStatus()
        }

        findViewById<Button>(R.id.battery).setOnClickListener {
            runCatching { startActivity(Intent(ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)) }
        }

        findViewById<Button>(R.id.nearby).setOnClickListener { allowNearby() }

        // Never locked by the hub: the user can always spare the battery.
        findViewById<Switch>(R.id.save_battery).setOnCheckedChangeListener { _, on ->
            if (on != settings.saveBattery) {
                settings.saveBattery = on
                if (settings.recording) {
                    // Takes the next reading at the new pace.
                    RecordAlarm.start(this)
                }
            }
        }

        // Off until switched on, and never locked by the hub either.
        findViewById<Switch>(R.id.active_tracking).setOnCheckedChangeListener { _, on ->
            if (on != settings.activeTracking) {
                Active.switch(settings, on, System.currentTimeMillis())
                if (settings.recording) {
                    // Asks for a position and a scan at once, at the new pace.
                    RecordAlarm.start(this)
                }
                showStatus()
            }
        }
        // Locked by the hub as the data to collect is.
        findViewById<Switch>(R.id.no_tracking).setOnCheckedChangeListener { _, on ->
            if (on != settings.noTracking) {
                if (!settings.locked()) {
                    settings.noTracking = on
                    if (settings.recording) {
                        // Stops or starts asking for positions and scans at once.
                        RecordAlarm.start(this)
                    }
                }
                showStatus()
            }
        }
        // On until switched off, and never locked by the hub.
        findViewById<Switch>(R.id.active_while_charging).setOnCheckedChangeListener { _, on ->
            if (on != settings.activeWhileCharging) {
                settings.activeWhileCharging = on
                if (settings.recording) {
                    RecordAlarm.start(this)
                }
                showStatus()
            }
        }
        // How long it runs: picked while off for the next time, or from now while on.
        for ((id, minutes) in activeLimits) {
            findViewById<Button>(id).setOnClickListener {
                Active.limit(settings, minutes, System.currentTimeMillis())
                showStatus()
            }
        }

        findViewById<Button>(R.id.apps).setOnClickListener { openUsageAccess() }

        findViewById<Button>(R.id.bluetooth).setOnClickListener { allowBluetooth() }
        findViewById<Button>(R.id.steps).setOnClickListener { allowSteps() }
        findViewById<TextView>(R.id.version).text = getString(R.string.updates_version, appVersion(this))
        findViewById<Button>(R.id.updates).setOnClickListener { openInBrowser(RELEASES_URL) }

        for ((id, change) in dataSwitches) {
            findViewById<Switch>(id).setOnCheckedChangeListener { _, on ->
                // Only the user changes it, not showDataChoice setting the switches.
                // The hub may have locked the phone since the switches were shown.
                if (!showingDataChoice) {
                    if (!settings.locked()) {
                        settings.dataChoice = settings.dataChoice.change(on)
                    }
                    showDataChoice()
                }
            }
        }
    }

    /** The buttons for how long active tracking runs, with their minutes (0 for no limit). */
    private val activeLimits: List<Pair<Int, Int>> = listOf(
        R.id.active_for_15 to 15,
        R.id.active_for_30 to 30,
        R.id.active_for_60 to 60,
        R.id.active_for_120 to 120,
        R.id.active_for_none to 0,
    )

    /** Each switch under Which data do you want to collect, with how it changes the choice. */
    private val dataSwitches: List<Pair<Int, DataChoice.(Boolean) -> DataChoice>> = listOf(
        R.id.collect_system to { on -> copy(system = on) },
        R.id.collect_battery to { on -> copy(battery = on) },
        R.id.collect_memory to { on -> copy(memory = on) },
        R.id.collect_storage to { on -> copy(storage = on) },
        R.id.collect_thermal to { on -> copy(thermal = on) },
        R.id.collect_network to { on -> copy(network = on) },
        R.id.collect_traffic to { on -> copy(traffic = on) },
        R.id.collect_nearby to { on -> copy(nearby = on) },
        R.id.collect_connected to { on -> copy(connected = on) },
        R.id.collect_apps to { on -> copy(apps = on) },
        R.id.collect_bluetooth to { on -> copy(bluetooth = on) },
        R.id.collect_steps to { on -> copy(steps = on) },
        R.id.collect_route to { on -> copy(route = on) },
    )

    /**
     * Which data is collected: a group's switches below it are greyed out while it
     * is off, and all of them while the hub locks the phone, as switching
     * everything off would stop recording.
     */
    private fun showDataChoice() {
        val choice = settings.dataChoice
        val locked = settings.locked()
        val switches = mapOf(
            R.id.collect_system to (choice.system to true),
            R.id.collect_battery to (choice.battery to choice.system),
            R.id.collect_memory to (choice.memory to choice.system),
            R.id.collect_storage to (choice.storage to choice.system),
            R.id.collect_thermal to (choice.thermal to choice.system),
            R.id.collect_network to (choice.network to true),
            R.id.collect_traffic to (choice.traffic to choice.network),
            R.id.collect_nearby to (choice.nearby to choice.network),
            R.id.collect_connected to (choice.connected to choice.network),
            R.id.collect_apps to (choice.apps to true),
            R.id.collect_bluetooth to (choice.bluetooth to true),
            R.id.collect_steps to (choice.steps to true),
            R.id.collect_route to (choice.route to true),
        )
        showingDataChoice = true
        for ((id, state) in switches) {
            val (on, groupOn) = state
            findViewById<Switch>(id).apply {
                isChecked = on
                isEnabled = groupOn && !locked
                alpha = if (isEnabled) 1f else DISABLED_ALPHA
            }
        }
        showingDataChoice = false
        findViewById<TextView>(R.id.collect_hint).setText(if (locked) R.string.collect_locked else R.string.collect_hint)
    }

    /**
     * Asks for the location permission the networks nearby need: first while
     * the app is open, then all the time, which Android asks for on its own
     * and, from Android 11 on, only in its settings.
     */
    private fun allowNearby() {
        when {
            !Nearby.allowed(this) -> requestPermissions(
                arrayOf(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION),
                NEARBY_REQUEST,
            )
            !Nearby.allowedAlways(this) ->
                requestPermissions(arrayOf(Manifest.permission.ACCESS_BACKGROUND_LOCATION), NEARBY_REQUEST)
            else -> runCatching {
                startActivity(Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", packageName, null)))
            }
        }
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        showStatus()
    }

    /** Whether the networks nearby are read: not, only while the app is open, or all the time. */
    private fun showNearby() {
        val always = Nearby.allowedAlways(this)
        findViewById<TextView>(R.id.nearby_state).setText(
            when {
                always -> R.string.nearby_always
                Nearby.allowed(this) -> R.string.nearby_open
                else -> R.string.nearby_off
            },
        )
        findViewById<Button>(R.id.nearby).setText(
            when {
                always -> R.string.nearby_settings
                Nearby.allowed(this) -> R.string.nearby_allow_always
                else -> R.string.nearby_allow
            },
        )
    }

    /**
     * Opens Android's settings for usage access, which has no popup to ask
     * with: at this app where Android allows it, otherwise at the list of apps.
     */
    private fun openUsageAccess() {
        val intent = Intent(android.provider.Settings.ACTION_USAGE_ACCESS_SETTINGS)
        val atApp = Intent(intent).setData(Uri.fromParts("package", packageName, null))
        val opened = runCatching { startActivity(atApp) }.isSuccess || runCatching { startActivity(intent) }.isSuccess
        if (!opened) {
            Toast.makeText(this, R.string.apps_no_settings, Toast.LENGTH_LONG).show()
        }
    }

    /**
     * Asks for the Nearby devices permission the connected Bluetooth devices
     * need from Android 12 on, or opens the app's settings once it was given
     * or Android asks no more.
     */
    private fun allowBluetooth() {
        if (!Bluetooth.allowed(this) && Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            requestPermissions(arrayOf(Manifest.permission.BLUETOOTH_CONNECT), BLUETOOTH_REQUEST)
        } else {
            runCatching {
                startActivity(Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", packageName, null)))
            }
        }
    }

    /**
     * Asks for the Physical activity permission the steps need from Android
     * 10 on, or opens the app's settings once it was given or Android asks
     * no more.
     */
    private fun allowSteps() {
        if (!Steps.allowed(this) && Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            requestPermissions(arrayOf(Manifest.permission.ACTIVITY_RECOGNITION), STEPS_REQUEST)
        } else {
            runCatching {
                startActivity(Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", packageName, null)))
            }
        }
    }

    /** Whether the connected Bluetooth devices are read: allowed, or not. */
    private fun showBluetooth() {
        val allowed = Bluetooth.allowed(this)
        findViewById<TextView>(R.id.bluetooth_state).setText(if (allowed) R.string.bluetooth_on else R.string.bluetooth_off)
        findViewById<Button>(R.id.bluetooth).setText(if (allowed) R.string.nearby_settings else R.string.nearby_allow)
    }

    /** Whether the steps are counted: allowed, or not; a phone without a step counter shows no card for them. */
    private fun showSteps() {
        val available = Steps.available(this)
        findViewById<View>(R.id.steps_group).visibility = if (available) View.VISIBLE else View.GONE
        findViewById<View>(R.id.collect_steps).visibility = if (available) View.VISIBLE else View.GONE
        val allowed = Steps.allowed(this)
        findViewById<TextView>(R.id.steps_state).setText(if (allowed) R.string.steps_on else R.string.steps_off)
        findViewById<Button>(R.id.steps).setText(if (allowed) R.string.nearby_settings else R.string.nearby_allow)
    }

    /** Whether the uses of apps are read: allowed in Android's settings, or not. */
    private fun showApps() {
        val allowed = Usage.allowed(this)
        findViewById<TextView>(R.id.apps_state).setText(if (allowed) R.string.apps_on else R.string.apps_off)
        findViewById<Button>(R.id.apps).setText(if (allowed) R.string.apps_settings else R.string.apps_allow)
    }

    override fun onResume() {
        super.onResume()
        handler.post(refresh)
    }

    override fun onPause() {
        handler.removeCallbacks(refresh)
        super.onPause()
    }

    /** Opens the scanner for the code on the hub's page, unless the hub's address is locked. */
    private fun scanCode() {
        if (settings.locked()) {
            showStatus()
            return
        }
        IntentIntegrator(this)
            .setDesiredBarcodeFormats(IntentIntegrator.QR_CODE)
            .setPrompt(getString(R.string.scan_prompt))
            .setBeepEnabled(false)
            .setOrientationLocked(false)
            .initiateScan()
    }

    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        val result = IntentIntegrator.parseActivityResult(requestCode, resultCode, data)
        if (result == null) {
            super.onActivityResult(requestCode, resultCode, data)
            return
        }
        // Null when the scan was cancelled.
        val code = result.contents ?: return
        val scanned = HubAddress.fromCode(code)
        if (scanned == null) {
            Toast.makeText(this, R.string.scan_invalid, Toast.LENGTH_LONG).show()
            return
        }
        // A push that is taking the old hub's answer finishes first, so it is not kept for the new one.
        synchronized(Recorder.hubLock) {
            // The hub may have locked it while the scanner was open.
            if (settings.locked()) {
                showStatus()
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

    private fun setRecording(on: Boolean) {
        if (!on && settings.locked()) {
            showStatus()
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
        showStatus()
    }

    private fun showStatus() {
        val recording = settings.recording
        val problem = settings.problem
        toggle.setText(if (recording) R.string.stop else R.string.start)
        state.setText(if (recording) R.string.state_recording else R.string.state_stopped)
        val color = getColor(dotColor(recording, problem))
        dot.backgroundTintList = ColorStateList.valueOf(color)
        val lines = mutableListOf(getString(if (recording) R.string.status_recording else R.string.status_stopped))
        val lastPush = settings.lastPush
        if (lastPush > 0) {
            val time = DateFormat.getTimeFormat(this).format(java.util.Date(lastPush * 1000))
            val day = DateFormat.getMediumDateFormat(this).format(java.util.Date(lastPush * 1000))
            lines += getString(R.string.status_last_push, "$day $time")
        }
        status.text = lines.joinToString("\n")
        problemLine.text = problem?.let { getString(problemText(it)) }
        problemLine.setTextColor(if (recording) color else getColor(R.color.on_surface_variant))
        problemLine.visibility = if (problem == null) View.GONE else View.VISIBLE
        findViewById<View>(R.id.battery_group).visibility = if (recording) View.VISIBLE else View.GONE
        findViewById<Switch>(R.id.save_battery).isChecked = settings.saveBattery
        findViewById<TextView>(R.id.save_battery_state).visibility =
            if (!settings.saveBattery && Saving.on(this)) View.VISIBLE else View.GONE
        showActiveTracking()
        showAddress(recording)
        val other = settings.otherNetwork
        findViewById<View>(R.id.network_group).visibility = if (other == null) View.GONE else View.VISIBLE
        other?.let { findViewById<TextView>(R.id.network).text = getString(R.string.network_notice, it) }
        openHub.visibility = if (HubAddress.pageUrl(settings.hubAddress) == null) View.GONE else View.VISIBLE
        // The map shows the route the phone keeps, which it keeps only while it is collected.
        findViewById<View>(R.id.open_map).visibility = if (settings.dataChoice.collectsRoute) View.VISIBLE else View.GONE
        showNearby()
        showApps()
        showBluetooth()
        showSteps()
        showDataChoice()
    }

    /**
     * No tracking, which locks with the data to collect, and active tracking:
     * on or off, how long it runs, and when it switches itself off, that it
     * is paused or off for No tracking, and whether it runs while charging.
     */
    private fun showActiveTracking() {
        val noTracking = settings.noTracking
        findViewById<Switch>(R.id.no_tracking).apply {
            isChecked = noTracking
            isEnabled = !settings.locked()
            alpha = if (isEnabled) 1f else DISABLED_ALPHA
        }
        // Switched off here once over its limit, also while no reading is taken.
        Active.endIfOver(settings, System.currentTimeMillis())
        val on = settings.activeTracking
        val charging = Active.charging(this)
        val activeControls = listOf(R.id.active_tracking, R.id.active_while_charging) + activeLimits.map { it.first }
        for (id in activeControls) {
            findViewById<View>(id).apply {
                isEnabled = !noTracking
                alpha = if (isEnabled) 1f else DISABLED_ALPHA
            }
        }
        findViewById<Switch>(R.id.active_tracking).isChecked = on
        for ((id, minutes) in activeLimits) {
            showPicked(findViewById(id), minutes == settings.activeTrackingMinutes)
        }
        val until = settings.activeTrackingUntil
        findViewById<TextView>(R.id.active_tracking_until).apply {
            visibility = if (on && !noTracking && until > 0) View.VISIBLE else View.GONE
            if (on && until > 0) {
                text = getString(R.string.active_tracking_until, DateFormat.getTimeFormat(this@MainActivity).format(java.util.Date(until)))
            }
        }
        findViewById<TextView>(R.id.active_tracking_state).apply {
            val state = when {
                !on && !charging -> null
                noTracking -> R.string.active_tracking_off
                Saving.on(this@MainActivity) -> R.string.active_tracking_paused
                else -> null
            }
            visibility = if (state == null) View.GONE else View.VISIBLE
            state?.let { setText(it) }
        }
        findViewById<Switch>(R.id.active_while_charging).isChecked = settings.activeWhileCharging
        findViewById<TextView>(R.id.active_charging_now).visibility =
            if (charging && !on && !noTracking && !Saving.on(this)) View.VISIBLE else View.GONE
    }

    /** A choice filled while picked and outlined otherwise, as the map's ranges. */
    private fun showPicked(button: Button, picked: Boolean) {
        button.setBackgroundResource(if (picked) R.drawable.button_filled else R.drawable.button_outlined)
        button.setTextColor(getColorStateList(if (picked) R.color.button_filled_text else R.color.button_outlined_text))
    }

    /** The hub's address, and whether it and stopping are locked or the hub allows a change. */
    private fun showAddress(recording: Boolean) {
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
        if (settings.hubAddress.isEmpty()) {
            scan.setBackgroundResource(R.drawable.button_filled)
            scan.setTextColor(getColorStateList(R.color.button_filled_text))
        } else {
            scan.setBackgroundResource(R.drawable.button_outlined)
            scan.setTextColor(getColorStateList(R.color.button_outlined_text))
        }
        toggle.isEnabled = !(recording && locked)
    }

    /** Opens the hub's page in the browser, at the address that was saved. */
    private fun openHubPage() {
        openInBrowser(HubAddress.pageUrl(settings.hubAddress) ?: return)
    }

    private fun openInBrowser(url: String) {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
        } catch (_: android.content.ActivityNotFoundException) {
            Toast.makeText(this, R.string.no_browser, Toast.LENGTH_SHORT).show()
        }
    }

    /**
     * Green while the hub takes the usage, amber while the app waits for the
     * home Wi-Fi or an address, red when the hub does not take it.
     */
    private fun dotColor(recording: Boolean, problem: Problem?): Int = when {
        !recording -> R.color.off
        problem == null -> R.color.ok
        problem == Problem.NOT_HOME || problem == Problem.NO_ADDRESS -> R.color.waiting
        else -> R.color.error
    }

    private fun problemText(problem: Problem): Int = when (problem) {
        Problem.NO_ADDRESS -> R.string.problem_no_address
        Problem.NOT_HOME -> R.string.problem_not_home
        Problem.UNREACHABLE -> R.string.problem_unreachable
        Problem.NOT_ADDED -> R.string.problem_not_added
        Problem.REFUSED -> R.string.problem_refused
    }

    private companion object {
        /** The newest release, with this app, the hub and the Windows installer. */
        const val RELEASES_URL = "https://github.com/Programmer-Den/den-watcher/releases/latest"
        const val REFRESH_MILLIS = 5_000L
        const val NEARBY_REQUEST = 1
        const val BLUETOOTH_REQUEST = 2
        const val STEPS_REQUEST = 3
        const val DISABLED_ALPHA = 0.5f
    }
}
