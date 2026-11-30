package den.watcher

import android.app.Activity
import android.content.Context

/**
 * What the app adds besides recording: nothing in the phone app. The hub
 * app has its own Flavor (src/hub), which adds its hub and its Hub tab.
 */
object Flavor {
    /** The screen of the tab the app adds in front of the others: none here. */
    val hubScreen: Class<out Activity>? = null

    /** Called by MainActivity after it set up its screen. */
    fun onCreate(activity: Activity) {}

    /** Called by Recorder with each reading, to add what the app reads beyond Sampler: nothing here. */
    fun read(context: Context, reading: Reading): Reading = reading
}
