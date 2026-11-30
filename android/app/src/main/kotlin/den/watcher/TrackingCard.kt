package den.watcher

import android.app.Activity
import android.text.format.DateFormat
import android.view.View
import android.widget.Button
import android.widget.Switch
import android.widget.TextView

/**
 * The Location tracking card on the Route tab: Off, Normal or Active
 * (Tracking), how long Active runs and when it switches itself off, that it
 * is paused while saving battery, and whether the phone tracks actively
 * while it charges.
 */
class TrackingCard(private val activity: Activity) {
    private val settings = Settings(activity)

    private val choices: List<Pair<Int, Tracking>> = listOf(
        R.id.tracking_off to Tracking.OFF,
        R.id.tracking_normal to Tracking.NORMAL,
        R.id.tracking_active to Tracking.ACTIVE,
    )

    /** The buttons for how long Active runs, with their minutes (0 for no limit). */
    private val limits: List<Pair<Int, Int>> = listOf(
        R.id.active_for_15 to 15,
        R.id.active_for_30 to 30,
        R.id.active_for_60 to 60,
        R.id.active_for_120 to 120,
        R.id.active_for_none to 0,
    )

    init {
        for ((id, choice) in choices) {
            activity.findViewById<Button>(id).setOnClickListener {
                if (Tracking.pick(settings, choice, System.currentTimeMillis())) {
                    restartRecording()
                }
                show()
            }
        }
        // How long it runs: picked while off for the next time, or from now while on.
        for ((id, minutes) in limits) {
            activity.findViewById<Button>(id).setOnClickListener {
                Active.limit(settings, minutes, System.currentTimeMillis())
                show()
            }
        }
        // On until switched off, and never locked by the hub.
        activity.findViewById<Switch>(R.id.active_while_charging).setOnCheckedChangeListener { _, on ->
            if (on != settings.activeWhileCharging) {
                settings.activeWhileCharging = on
                restartRecording()
                show()
            }
        }
    }

    /** Asks for a position and a scan at once, or stops asking, at the new pace. */
    private fun restartRecording() {
        if (settings.recording) {
            RecordAlarm.start(activity)
        }
    }

    fun show() {
        // Switched off here once over its limit, also while no reading is taken.
        Active.endIfOver(settings, System.currentTimeMillis())
        val tracking = Tracking.of(settings)
        val locked = settings.locked()
        for ((id, choice) in choices) {
            activity.findViewById<Button>(id).apply {
                showPicked(this, choice == tracking)
                // Off can be neither picked nor left while the hub locks the phone.
                isEnabled = !locked || (tracking != Tracking.OFF && choice != Tracking.OFF) || choice == tracking
                alpha = if (isEnabled) 1f else DISABLED_ALPHA
            }
        }
        activity.findViewById<TextView>(R.id.tracking_hint).setText(
            when (tracking) {
                Tracking.OFF -> R.string.tracking_off_hint
                Tracking.NORMAL -> R.string.tracking_normal_hint
                Tracking.ACTIVE -> R.string.tracking_active_hint
            },
        )
        activity.findViewById<View>(R.id.tracking_locked).visibility = if (locked) View.VISIBLE else View.GONE

        val active = tracking == Tracking.ACTIVE
        activity.findViewById<View>(R.id.active_limits).visibility = if (active) View.VISIBLE else View.GONE
        for ((id, minutes) in limits) {
            showPicked(activity.findViewById(id), minutes == settings.activeTrackingMinutes)
        }
        val until = settings.activeTrackingUntil
        activity.findViewById<TextView>(R.id.active_tracking_until).apply {
            visibility = if (active && until > 0) View.VISIBLE else View.GONE
            if (active && until > 0) {
                text = activity.getString(R.string.active_tracking_until, DateFormat.getTimeFormat(activity).format(java.util.Date(until)))
            }
        }
        val charging = Active.charging(activity)
        val saving = Saving.on(activity)
        activity.findViewById<View>(R.id.active_tracking_state).visibility =
            if ((active || charging) && tracking != Tracking.OFF && saving) View.VISIBLE else View.GONE
        activity.findViewById<Switch>(R.id.active_while_charging).apply {
            isChecked = settings.activeWhileCharging
            isEnabled = tracking != Tracking.OFF
            alpha = if (isEnabled) 1f else DISABLED_ALPHA
        }
        activity.findViewById<View>(R.id.active_charging_now).visibility =
            if (charging && tracking == Tracking.NORMAL && !saving) View.VISIBLE else View.GONE
    }

    /** A choice filled while picked and outlined otherwise, as the map's ranges. */
    private fun showPicked(button: Button, picked: Boolean) {
        button.setBackgroundResource(if (picked) R.drawable.button_filled else R.drawable.button_outlined)
        button.setTextColor(activity.getColorStateList(if (picked) R.color.button_filled_text else R.color.button_outlined_text))
    }

    private companion object {
        const val DISABLED_ALPHA = 0.5f
    }
}
