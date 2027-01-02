package den.watcher

import android.annotation.SuppressLint
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.location.LocationManager
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import java.util.concurrent.atomic.AtomicBoolean

/** Why the survey cannot start or ended, or why a scan is missing. */
enum class SurveyProblem {
    /** The app does not record, so nothing is sent to the hub. */
    NOT_RECORDING,

    /** Location tracking is off, which keeps no scans. */
    NO_TRACKING,

    /** Wi-Fi networks nearby are switched off in the data to collect. */
    NOT_COLLECTED,

    /** The location permission is missing, or not given for all the time: the browser is in front, not the app. */
    PERMISSION,

    /** Android's location is switched off, without which it gives no networks. */
    LOCATION_OFF,

    /** Android refused or failed the last scan; the next one is still asked for. */
    REFUSED,
}

/**
 * The survey for the hub's Wi-Fi coverage map: for LENGTH_MILLIS, or until the
 * user stops it, the app asks Android for a scan of the Wi-Fi networks nearby
 * every EVERY_MILLIS and sends each to the hub as soon as it is there, where
 * it goes to the point the user tapped on the hub's page. Only the scans are
 * asked for here: Recorder reads, keeps and sends them as always. It also
 * runs while saving battery, as the user asked for it. It is not kept over a
 * restart of the app. Used on the main thread; on and since are read from any.
 */
@SuppressLint("StaticFieldLeak") // The application's context only.
object Survey {
    /**
     * How often a scan is asked for. Android allows an app in front, as one
     * with its notification counts, 4 in 2 minutes; the second more keeps the
     * fifth out of them.
     */
    const val EVERY_MILLIS = 31_000L

    /** How long a survey runs at most. */
    const val LENGTH_MILLIS = 20 * 60_000L

    @Volatile
    var on = false
        private set

    /** When it began, in Unix seconds, which a push tells the hub; 0 while none runs. */
    @Volatile
    var since = 0L
        private set

    /** What is wrong, or null; kept after the survey ended, until the next one starts. */
    var problem: SurveyProblem? = null
        private set

    /** When it ends by itself, and when the newest scan reached the hub, in Unix milliseconds; 0 for never. */
    var endsAt = 0L
        private set
    var sentAt = 0L
        private set

    /** Whether the newest scan did not reach the hub. */
    var notSent = false
        private set

    /** Called after any of it changed, by the card that shows it. */
    var onChange: (() -> Unit)? = null

    /** Asks Android for a scan, takes and sends a reading, and runs that on the worker; replaced in tests. */
    var scan: (Context) -> Boolean = Nearby::requestScan
    var record: (Context) -> Unit = Recorder::recordAndPush
    var run: (Context, () -> Unit) -> Unit = RecordAlarm::run

    /** Whether a reading waits on the worker: it takes the scans that come meanwhile too. */
    private val waiting = AtomicBoolean(false)

    private val main = Handler(Looper.getMainLooper())
    private var app: Context? = null
    private var lock: PowerManager.WakeLock? = null
    private val ask = Runnable { ask() }
    private val end = Runnable { stop() }

    private val results = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) =
            received(context.applicationContext, intent.getBooleanExtra(WifiManager.EXTRA_RESULTS_UPDATED, false))
    }

    /** What keeps a survey from running now, or null. */
    fun blocker(context: Context): SurveyProblem? {
        val settings = Settings(context)
        return when {
            !settings.recording -> SurveyProblem.NOT_RECORDING
            settings.noTracking -> SurveyProblem.NO_TRACKING
            !settings.dataChoice.collectsNearby -> SurveyProblem.NOT_COLLECTED
            !Nearby.allowedAlways(context) -> SurveyProblem.PERMISSION
            Build.VERSION.SDK_INT >= Build.VERSION_CODES.P &&
                context.getSystemService(LocationManager::class.java)?.isLocationEnabled == false -> SurveyProblem.LOCATION_OFF
            else -> null
        }
    }

    /** Starts a survey, unless something keeps it from running, which problem then tells. */
    fun start(context: Context) {
        if (on) {
            return
        }
        val app = context.applicationContext
        problem = blocker(app)
        if (problem == null) {
            this.app = app
            val now = System.currentTimeMillis()
            on = true
            since = now / 1000
            endsAt = now + LENGTH_MILLIS
            sentAt = 0
            notSent = false
            app.registerReceiver(results, IntentFilter(WifiManager.SCAN_RESULTS_AVAILABLE_ACTION))
            // The screen may go off on the way to the next spot.
            lock = app.getSystemService(PowerManager::class.java)
                .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "den.watcher:survey")
                .apply { acquire(LENGTH_MILLIS) }
            main.postDelayed(end, LENGTH_MILLIS)
            // The scan the app asked for last counts to Android's limit too.
            val ago = now - Settings(app).lastScanRequest
            main.postDelayed(ask, if (ago in 0 until EVERY_MILLIS) EVERY_MILLIS - ago else 0)
        }
        onChange?.invoke()
    }

    fun stop() {
        if (!on) {
            return
        }
        on = false
        since = 0
        main.removeCallbacks(ask)
        main.removeCallbacks(end)
        app?.unregisterReceiver(results)
        lock?.takeIf { it.isHeld }?.release()
        lock = null
        app = null
        if (problem == SurveyProblem.REFUSED) {
            problem = null
        }
        onChange?.invoke()
    }

    /** Asks for the next scan, and ends the survey once something keeps it from running. */
    private fun ask() {
        val app = app ?: return
        blocker(app)?.let {
            problem = it
            stop()
            return
        }
        main.postDelayed(ask, EVERY_MILLIS)
        if (scan(app)) {
            Settings(app).lastScanRequest = System.currentTimeMillis()
        } else {
            problem = SurveyProblem.REFUSED
            onChange?.invoke()
        }
    }

    /** Android finished a scan, also one another app asked for; updated is false when it failed. */
    private fun received(app: Context, updated: Boolean) {
        problem = if (updated) null else SurveyProblem.REFUSED
        onChange?.invoke()
        if (!updated || !waiting.compareAndSet(false, true)) {
            return
        }
        run(app) {
            waiting.set(false)
            val settings = Settings(app)
            if (on && settings.recording) {
                val began = System.currentTimeMillis() / 1000
                record(app)
                // No problem alone may also mean that nothing was due to be sent.
                val taken = settings.problem == null && settings.lastPush >= began
                main.post {
                    notSent = !taken
                    if (taken) {
                        sentAt = System.currentTimeMillis()
                    }
                    onChange?.invoke()
                }
            }
        }
    }
}
