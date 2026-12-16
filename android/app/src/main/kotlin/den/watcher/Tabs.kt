package den.watcher

import android.app.Activity
import android.content.Intent
import android.content.res.ColorStateList
import android.graphics.Typeface
import android.view.ViewGroup
import android.widget.ImageView
import android.widget.TextView
import android.widget.Toast

/**
 * The bar at the bottom of each tab's screen (layout tab_bar): in the hub
 * app its Hub first (Flavor.hubScreen), then Today (MainActivity), Route
 * (MapActivity), Devices (DevicesActivity), greyed out away from the home
 * network, and Settings (SettingsActivity). Each tab is a screen of its
 * own; Today stays below the others, so Back from a tab goes to Today and
 * Back from Today leaves the app. Above the tabs, always, when the hub last
 * took the usage (LastSent).
 */
object Tabs {
    private val tabs: List<Pair<Int, Class<out Activity>>> = listOfNotNull(
        Flavor.hubScreen?.let { R.id.tab_hub to it },
        R.id.tab_today to MainActivity::class.java,
        R.id.tab_route to MapActivity::class.java,
        R.id.tab_devices to DevicesActivity::class.java,
        R.id.tab_settings to SettingsActivity::class.java,
    )

    /** Marks the activity's own tab as open and lets the others open their screens. */
    fun show(activity: Activity) {
        val bar = activity.findViewById<ViewGroup>(R.id.tab_bar) ?: return
        bar.findViewById<TextView>(R.id.last_sent).text = LastSent.text(activity, Settings(activity).lastPush)
        for ((id, screen) in tabs) {
            val tab = bar.findViewById<ViewGroup>(id)
            tab.visibility = android.view.View.VISIBLE
            val open = screen == activity.javaClass
            val icon = tab.getChildAt(0) as ImageView
            val label = tab.getChildAt(1) as TextView
            icon.setBackgroundResource(if (open) R.drawable.tab_pill else 0)
            icon.imageTintList = ColorStateList.valueOf(activity.getColor(if (open) R.color.on_tab_picked else R.color.on_surface_variant))
            label.setTextColor(activity.getColor(if (open) R.color.on_surface else R.color.on_surface_variant))
            label.typeface = if (open) Typeface.create("sans-serif-medium", Typeface.NORMAL) else Typeface.DEFAULT
            tab.isSelected = open
            // The hub's devices only where the hub answers: at home, or at its away port.
            val away = screen == DevicesActivity::class.java && !open && !Fleet.available(activity)
            tab.alpha = if (away) DISABLED_ALPHA else 1f
            tab.setOnClickListener {
                when {
                    open -> {}
                    away -> {
                        val noHub = HubAddress.pageUrl(Settings(activity).hubAddress) == null
                        Toast.makeText(activity, if (noHub) R.string.devices_no_hub else R.string.devices_away, Toast.LENGTH_SHORT).show()
                    }
                    else -> open(activity, screen)
                }
            }
        }
    }

    /**
     * Opens another tab's screen without an animation: Today is brought to
     * the front as it was, and any other tab closes when it is left, so only
     * Today and at most one other screen are open.
     */
    private fun open(activity: Activity, screen: Class<out Activity>) {
        activity.startActivity(
            Intent(activity, screen).addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT or Intent.FLAG_ACTIVITY_NO_ANIMATION),
        )
        if (activity !is MainActivity) {
            activity.finish()
            @Suppress("DEPRECATION")
            activity.overridePendingTransition(0, 0)
        }
    }

    /** How a tab looks that cannot be opened now, as Material greys out disabled controls. */
    private const val DISABLED_ALPHA = 0.38f
}
