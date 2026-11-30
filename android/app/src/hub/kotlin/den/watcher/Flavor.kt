package den.watcher

import android.app.Activity
import android.content.Context

/**
 * What the hub app adds to the phone app: its Hub tab (HubActivity), first
 * in the bar, and the hub, started with the app. Everything else is the
 * phone app's, which here sends to this hub unless another hub is scanned.
 */
object Flavor {
    /** The screen of the tab the app adds in front of the others. */
    val hubScreen: Class<out Activity> = HubActivity::class.java

    /** Called by MainActivity, the app's first screen, after it set up its screen. */
    fun onCreate(activity: Activity) {
        start(activity)
    }

    /**
     * Lets this device's recording send to the hub next to it, unless
     * another hub was scanned, and starts the hub when it is switched on.
     */
    fun start(activity: Activity) {
        val settings = Settings(activity)
        if (settings.hubAddress.isEmpty()) {
            // The phone part sends to the hub next to it.
            settings.hubAddress = HubConfig.LOCAL_ADDRESS
        }
        if (HubState(activity).wanted) {
            HubService.start(activity)
        }
    }

    /** Adds what root reads to the phone part's reading, on a rooted device. */
    fun read(context: Context, reading: Reading): Reading =
        Root.read()?.let { reading.copy(processor = it.processor, sensors = it.sensors) } ?: reading
}
