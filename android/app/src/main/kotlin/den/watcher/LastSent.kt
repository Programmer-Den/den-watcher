package den.watcher

import android.content.Context
import android.text.format.DateFormat
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.util.Date

/** The line above the tabs that tells when the hub last took the usage, at home or at its away port. */
object LastSent {
    /** The line for lastPush, in Unix seconds, 0 before the hub took any: only the time today, else the day too. */
    fun text(context: Context, lastPush: Long): String {
        if (lastPush <= 0) {
            return context.getString(R.string.last_sent_never)
        }
        val millis = lastPush * 1000
        val time = DateFormat.getTimeFormat(context).format(Date(millis))
        val shown = if (Instant.ofEpochMilli(millis).atZone(ZoneId.systemDefault()).toLocalDate() == LocalDate.now()) {
            time
        } else {
            DateFormat.getMediumDateFormat(context).format(Date(millis)) + " " + time
        }
        return context.getString(R.string.last_sent, shown)
    }
}
