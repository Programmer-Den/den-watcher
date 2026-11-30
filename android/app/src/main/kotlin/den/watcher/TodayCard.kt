package den.watcher

import android.app.Activity
import android.content.Intent
import android.content.IntentFilter
import android.os.BatteryManager
import android.os.Handler
import android.os.Looper
import android.text.format.Formatter
import android.view.View
import android.view.ViewGroup
import android.widget.TextView
import java.text.NumberFormat
import java.util.Calendar
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors

/**
 * What the phone did today, read from the phone itself and only what is
 * collected, as the Today card shows it: null for what is not collected or
 * cannot be read, and the reason in the line under it.
 */
data class Day(
    /** The screen time and the unlocks, from the app usage log. */
    val screenMillis: Long?,
    val unlocks: Int?,
    /** The steps counted today. */
    val steps: Long?,
    /** How far the phone went and how many places it stayed at, from the route kept for the map. */
    val meters: Double?,
    val places: Int?,
    /** The data used over mobile data and Wi-Fi, from Android's count per app. */
    val mobileBytes: Long?,
    val wifiBytes: Long?,
) {
    companion object {
        /** The steps of today in what the recorder counted, which may be of a day before. */
        fun stepsOf(count: StepCount?, today: Long): Long? = count?.let { if (it.day == today) it.today else 0 }

        /** The screen time and unlocks of the uses, as the hub adds them up. */
        fun screenOf(uses: List<AppUse>): Pair<Long, Int> =
            uses.filterNot { it.isUnlock }.sumOf { it.millis } to uses.count { it.isUnlock }
    }
}

/**
 * The Today card on the Today tab, while recording: the battery, read at
 * every refresh, and the screen time, steps, the way travelled and the data
 * used today, read once a minute on a thread of its own while the tab is
 * open, as each takes a moment of work. Nothing is read in the background
 * for it.
 */
class TodayCard(private val activity: Activity) {
    private val settings = Settings(activity)
    private val main = Handler(Looper.getMainLooper())
    private val background: ExecutorService = Executors.newSingleThreadExecutor()
    private var readAt = 0L
    private var day: Day? = null

    /** Whether the figures read on the thread are shown, for the screenshots. */
    val loaded: Boolean get() = day != null

    fun show() {
        val card = activity.findViewById<View>(R.id.today_group)
        card.visibility = if (settings.recording) View.VISIBLE else View.GONE
        if (!settings.recording) {
            return
        }
        showBattery()
        val now = System.currentTimeMillis()
        if (now - readAt >= READ_MILLIS) {
            readAt = now
            val context = activity.applicationContext
            background.execute {
                val read = read(context, now)
                main.post {
                    day = read
                    showDay(read)
                }
            }
        }
        day?.let(::showDay)
    }

    /** Stops the thread, once the tab is closed. */
    fun close() {
        main.removeCallbacksAndMessages(null)
        background.shutdown()
    }

    private fun showBattery() {
        val battery = activity.registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
        val level = battery?.getIntExtra(BatteryManager.EXTRA_LEVEL, -1) ?: -1
        val scale = battery?.getIntExtra(BatteryManager.EXTRA_SCALE, -1) ?: -1
        val plugged = (battery?.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0) ?: 0) != 0
        val tenths = battery?.getIntExtra(BatteryManager.EXTRA_TEMPERATURE, 0) ?: 0
        val percent = if (level >= 0 && scale > 0) activity.getString(R.string.today_percent, level * 100 / scale) else null
        val line = when {
            plugged -> activity.getString(R.string.today_charging)
            tenths != 0 -> activity.getString(R.string.today_celsius, decimal(tenths / 10.0))
            else -> ""
        }
        tile(R.id.today_battery, R.string.today_battery, percent, line)
    }

    private fun showDay(day: Day) {
        val choice = settings.dataChoice
        val usage = Usage.allowed(activity)
        val appsWhy = when {
            !choice.collectsApps -> activity.getString(R.string.today_not_collected)
            !usage -> activity.getString(R.string.today_needs_usage)
            else -> null
        }
        tile(
            R.id.today_screen,
            R.string.today_screen,
            day.screenMillis?.let(::duration),
            appsWhy ?: day.unlocks?.let { activity.resources.getQuantityString(R.plurals.today_unlocks, it, it) } ?: "",
        )
        tile(
            R.id.today_steps,
            R.string.today_steps,
            day.steps?.let { NumberFormat.getIntegerInstance().format(it) },
            when {
                day.steps != null -> ""
                !choice.collectsSteps -> activity.getString(R.string.today_not_collected)
                !Steps.available(activity) -> activity.getString(R.string.today_no_counter)
                !Steps.allowed(activity) -> activity.getString(R.string.today_needs_activity)
                else -> ""
            },
        )
        tile(
            R.id.today_route,
            R.string.today_route,
            day.meters?.let { activity.getString(R.string.today_km, decimal(it / 1000)) },
            if (choice.collectsRoute) {
                day.places?.let { activity.resources.getQuantityString(R.plurals.today_places, it, it) } ?: ""
            } else {
                activity.getString(R.string.today_not_collected)
            },
        )
        tile(R.id.today_mobile, R.string.today_mobile, day.mobileBytes?.let { Formatter.formatShortFileSize(activity, it) }, appsWhy ?: "")
        tile(R.id.today_wifi, R.string.today_wifi, day.wifiBytes?.let { Formatter.formatShortFileSize(activity, it) }, appsWhy ?: "")
    }

    /** Sets a figure: its name, its value or a dash, and the line under it, left out when empty. */
    private fun tile(id: Int, name: Int, value: String?, line: String) {
        val tile = activity.findViewById<ViewGroup>(id)
        (tile.getChildAt(0) as TextView).setText(name)
        (tile.getChildAt(1) as TextView).text = value ?: activity.getString(R.string.today_none)
        (tile.getChildAt(2) as TextView).apply {
            text = line
            visibility = if (line.isEmpty()) View.GONE else View.VISIBLE
        }
    }

    private fun duration(millis: Long): String {
        val minutes = (millis / 60_000).toInt()
        return if (minutes < 60) activity.getString(R.string.map_minutes, minutes) else activity.getString(R.string.map_hours, minutes / 60, minutes % 60)
    }

    private fun decimal(value: Double): String = NumberFormat.getNumberInstance().apply {
        minimumFractionDigits = 1
        maximumFractionDigits = 1
    }.format(value)

    private companion object {
        /** How often the figures besides the battery are read again while the tab is open. */
        const val READ_MILLIS = 60_000L

        /** Reads today's figures, what is collected and allowed, on the card's thread. */
        fun read(context: android.content.Context, now: Long): Day {
            val settings = Settings(context)
            val choice = settings.dataChoice
            val midnight = Calendar.getInstance().apply {
                timeInMillis = now
                set(Calendar.HOUR_OF_DAY, 0)
                set(Calendar.MINUTE, 0)
                set(Calendar.SECOND, 0)
                set(Calendar.MILLISECOND, 0)
            }.timeInMillis
            val usage = choice.collectsApps && Usage.allowed(context)
            val screen = if (usage) Day.screenOf(Usage.read(context, midnight, now).uses) else null
            val traffic = if (usage) AppData.read(context, now) else null
            val points = if (choice.collectsRoute) {
                runCatching { Store(context).use { it.mapPoints(midnight) } }.getOrNull()
            } else {
                null
            }
            return Day(
                screenMillis = screen?.first,
                unlocks = screen?.second,
                steps = if (choice.collectsSteps && Steps.allowed(context)) {
                    Day.stepsOf(settings.stepCount, java.time.LocalDate.now().toEpochDay())
                } else {
                    null
                },
                meters = points?.let(RouteMap::distance),
                places = points?.let { RouteMap.places(RouteMap.stops(it)).size },
                mobileBytes = traffic?.mobile?.sumOf { it.bytes },
                wifiBytes = traffic?.wifi?.sumOf { it.bytes },
            )
        }
    }
}
