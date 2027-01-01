package den.watcher

import android.app.Activity
import android.text.format.DateFormat
import android.view.View
import android.widget.Button
import android.widget.TextView
import java.text.DateFormat.MEDIUM
import java.util.Date

/**
 * The Wi-Fi survey card on the Route tab: starts and stops a Survey, and tells
 * until when it runs, when the hub got the newest scan and what is wrong.
 */
class SurveyCard(private val activity: Activity) {
    init {
        activity.findViewById<Button>(R.id.survey_toggle).setOnClickListener {
            if (Survey.on) {
                Survey.stop()
            } else {
                Survey.start(activity)
                if (Survey.problem == SurveyProblem.PERMISSION) {
                    Nearby.askPermission(activity, PERMISSION_REQUEST)
                }
            }
        }
    }

    fun show() {
        activity.findViewById<Button>(R.id.survey_toggle).setText(if (Survey.on) R.string.survey_stop else R.string.survey_start)
        show(
            R.id.survey_state,
            when {
                !Survey.on -> null
                Survey.sentAt > 0 -> activity.getString(R.string.survey_sent, time(Survey.endsAt), seconds(Survey.sentAt))
                else -> activity.getString(R.string.survey_running, time(Survey.endsAt))
            },
        )
        // Once it ended, only while it still holds, as until the permission was given.
        val problem = when (if (Survey.on) Survey.problem else Survey.problem?.let { Survey.blocker(activity) }) {
            SurveyProblem.NOT_RECORDING -> R.string.survey_not_recording
            SurveyProblem.NO_TRACKING -> R.string.survey_no_tracking
            SurveyProblem.NOT_COLLECTED -> R.string.survey_not_collected
            SurveyProblem.PERMISSION -> R.string.survey_permission
            SurveyProblem.LOCATION_OFF -> R.string.survey_location_off
            SurveyProblem.REFUSED -> R.string.survey_refused
            null -> if (Survey.on && Survey.notSent) R.string.survey_not_sent else null
        }
        show(R.id.survey_problem, problem?.let(activity::getString))
    }

    private fun show(id: Int, text: String?) {
        activity.findViewById<TextView>(id).apply {
            visibility = if (text == null) View.GONE else View.VISIBLE
            this.text = text
        }
    }

    private fun time(millis: Long): String = DateFormat.getTimeFormat(activity).format(Date(millis))

    /** With the seconds, so the user sees each scan arrive. */
    private fun seconds(millis: Long): String = java.text.DateFormat.getTimeInstance(MEDIUM).format(Date(millis))

    private companion object {
        const val PERMISSION_REQUEST = 1
    }
}
