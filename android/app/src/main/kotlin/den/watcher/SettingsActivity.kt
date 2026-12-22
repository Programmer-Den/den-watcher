package den.watcher

import android.Manifest
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS
import android.view.View
import android.widget.Button
import android.widget.Switch
import android.widget.TextView
import android.widget.Toast

/**
 * The Settings tab: the pairing code and the hub's address, saving
 * battery, the notifications about alerts, the permissions the data needs, which data to collect, what is
 * sent and updates. Once the hub took a push, the hub's address and which
 * data to collect are locked until the hub allows a change.
 */
class SettingsActivity : Screen() {
    private var showingDataChoice = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_settings)
        setUpHubCards()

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

        // Never locked by the hub: it is this phone's own choice.
        findViewById<Switch>(R.id.alert_notices).setOnCheckedChangeListener { _, on -> settings.alertNotices = on }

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

    override fun show() {
        findViewById<View>(R.id.battery_group).visibility = if (settings.recording) View.VISIBLE else View.GONE
        findViewById<Switch>(R.id.save_battery).isChecked = settings.saveBattery
        findViewById<TextView>(R.id.save_battery_state).visibility =
            if (!settings.saveBattery && Saving.on(this)) View.VISIBLE else View.GONE
        findViewById<Switch>(R.id.alert_notices).isChecked = settings.alertNotices
        showAddress()
        showNearby()
        showApps()
        showBluetooth()
        showSteps()
        showDataChoice()
    }

    private companion object {
        /** The newest release, with this app, the hub and the Windows installer. */
        const val RELEASES_URL = "https://github.com/Programmer-Den/den-watcher/releases/latest"
        const val NEARBY_REQUEST = 1
        const val BLUETOOTH_REQUEST = 2
        const val STEPS_REQUEST = 3
    }
}
