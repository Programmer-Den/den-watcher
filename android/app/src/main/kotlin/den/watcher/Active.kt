package den.watcher

import android.content.Context

/**
 * Active tracking, which the user switches on in the app's Battery card and
 * which is off until then: the app asks Android for a GPS position and scans
 * the Wi-Fi networks nearby every EVERY_MILLIS, also while the phone stands
 * still (see Still), instead of a position from the mobile and Wi-Fi networks
 * and a scan every 5 minutes. It costs noticeably more battery, so Save
 * battery and Android's battery saver pause it. The user can limit it to one
 * of MINUTES, after which it switches itself off at the next reading, within
 * a minute; with no limit it runs until switched off. Never locked by the
 * hub, as Save battery is not either.
 */
object Active {
    /**
     * How often the app asks for a position and a scan while tracking
     * actively: about every reading with the screen off, and within the 4
     * scans in 2 minutes Android allows an app in front.
     */
    const val EVERY_MILLIS = 60_000L

    /** The limits the user can pick, in minutes; 0, the default, is no limit. */
    val MINUTES = listOf(15, 30, 60, 120, 0)

    /** Whether the app tracks actively now: switched on, not over its limit, and not saving battery. */
    fun on(context: Context, now: Long = System.currentTimeMillis()): Boolean {
        val settings = Settings(context)
        return !endIfOver(settings, now) && settings.activeTracking && !Saving.on(context)
    }

    /** Switches active tracking on or off, from now for the minutes the user picked. */
    fun switch(settings: Settings, on: Boolean, now: Long) {
        settings.activeTracking = on
        settings.activeTrackingUntil = if (on) until(settings.activeTrackingMinutes, now) else 0
    }

    /** Picks the limit; while active tracking is on, it runs that long from now. */
    fun limit(settings: Settings, minutes: Int, now: Long) {
        settings.activeTrackingMinutes = minutes
        if (settings.activeTracking) {
            settings.activeTrackingUntil = until(minutes, now)
        }
    }

    /** Switches active tracking off once its limit passed, and says whether it did. */
    fun endIfOver(settings: Settings, now: Long): Boolean {
        val until = settings.activeTrackingUntil
        if (!settings.activeTracking || until <= 0 || now < until) {
            return false
        }
        switch(settings, false, now)
        return true
    }

    /** How often the app asks for its own scan and position, tracking actively or not, as the phone stands still or not. */
    fun every(active: Boolean, still: Boolean): Long = if (active) EVERY_MILLIS else Still.every(still)

    private fun until(minutes: Int, now: Long): Long = if (minutes > 0) now + minutes * 60_000L else 0
}
