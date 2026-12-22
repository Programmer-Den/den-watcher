package den.watcher

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import org.json.JSONObject
import java.util.Locale

/** An alert that lasts on one of the hub's devices; device is empty for the hub itself. */
data class HubAlert(
    val id: Long,
    val device: String,
    val kind: String,
    val subject: String,
    val level: String,
    val value: Double?,
) {
    /** How Settings.alertsTold keeps it, so a warning that becomes an alert is told about again. */
    val key: String get() = "$id:$level"
}

/** The notification about the hub's new alerts, which it tells with its answer to a push. */
object AlertNotice {
    private const val NOTIFICATION_ID = 3
    private const val CHANNEL = "alerts"

    /** The alerts in the hub's answer, or null when it tells none, as in its quiet hours and before it knew them. */
    fun parse(answer: JSONObject): List<HubAlert>? {
        val alerts = answer.optJSONArray("alerts") ?: return null
        return (0 until alerts.length()).mapNotNull { alerts.optJSONObject(it) }.map {
            HubAlert(
                it.optLong("id"),
                it.optString("device"),
                it.optString("kind"),
                it.optString("subject"),
                it.optString("level"),
                it.optDouble("value").takeUnless(Double::isNaN),
            )
        }
    }

    /**
     * Shows a notification about the alerts that did not last yet when the
     * hub last told them. With null, or while the user wants none, it changes
     * nothing, so the ones that still last later are told about then.
     */
    fun tell(context: Context, settings: Settings, alerts: List<HubAlert>?) {
        if (alerts == null || !settings.alertNotices) {
            return
        }
        val told = settings.alertsTold
        val keys = alerts.map { it.key }.toSet()
        val fresh = alerts.filter { it.key !in told }
        if (fresh.isNotEmpty()) {
            show(context, fresh)
        }
        if (keys != told) {
            settings.alertsTold = keys
        }
    }

    private fun show(context: Context, alerts: List<HubAlert>) {
        val manager = context.getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(
            NotificationChannel(CHANNEL, context.getString(R.string.alerts_title), NotificationManager.IMPORTANCE_DEFAULT).apply {
                description = context.getString(R.string.alerts_channel_description)
            },
        )
        val open = PendingIntent.getActivity(
            context,
            0,
            Intent(context, DevicesActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE,
        )
        val one = alerts.singleOrNull()
        val title = if (one != null) device(context, one) else context.getString(R.string.alerts_new, alerts.size)
        val text = if (one != null) text(context, one) else alerts.joinToString("\n") { "${device(context, it)}: ${text(context, it)}" }
        // Tagged, so a later alert does not replace one not read yet.
        manager.notify(
            alerts.first().key,
            NOTIFICATION_ID,
            Notification.Builder(context, CHANNEL)
                .setSmallIcon(R.drawable.ic_notification)
                .setContentTitle(title)
                .setContentText(text)
                .setStyle(Notification.BigTextStyle().bigText(text))
                .setContentIntent(open)
                .setAutoCancel(true)
                .build(),
        )
    }

    private fun device(context: Context, alert: HubAlert): String = alert.device.ifEmpty { context.getString(R.string.alert_host_hub) }

    /** What the alert is about, as the website words it. */
    fun text(context: Context, alert: HubAlert): String {
        val unit = if (alert.kind == "temperature") "°C" else "%"
        val value = alert.value?.let { String.format(Locale.getDefault(), "%.0f %s", it, unit) } ?: ""
        return when (alert.kind) {
            "offline" -> context.getString(R.string.alert_offline)
            "disk" -> context.getString(R.string.alert_disk, alert.subject, value)
            "memory" -> context.getString(R.string.alert_memory, value)
            "cpu" -> context.getString(R.string.alert_cpu, value)
            "temperature" -> context.getString(R.string.alert_temperature, alert.subject, value)
            "throttling" -> context.getString(R.string.alert_throttling, alert.subject.split(",").joinToString { throttling(context, it) })
            "smart" -> context.getString(R.string.alert_smart, alert.subject)
            "wifi-lookalike" -> context.getString(R.string.alert_wifi_lookalike, alert.subject)
            "extra" -> context.getString(R.string.alert_extra, alert.subject)
            else -> context.getString(R.string.alert_other)
        }
    }

    /** A condition of a Raspberry Pi's power supply. */
    private fun throttling(context: Context, condition: String): String = when (condition) {
        "undervoltage" -> context.getString(R.string.alert_undervoltage)
        "frequencyCapped" -> context.getString(R.string.alert_frequency_capped)
        "throttled" -> context.getString(R.string.alert_throttled)
        "softTemperatureLimit" -> context.getString(R.string.alert_soft_temperature_limit)
        else -> condition
    }
}
