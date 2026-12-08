package den.watcher

import android.content.res.ColorStateList
import android.os.Bundle
import android.text.format.DateFormat
import android.view.View
import android.widget.Button
import android.widget.TextView

/**
 * The Today tab, the app's first screen: how recording goes, with a dot as
 * on the hub's page, what the phone did today (TodayCard), a notice on a
 * network the phone was not on before, and until the hub took a push, the
 * pairing code and the hub's address, which Settings shows after. Once
 * the hub took a push, stopping is locked until the hub allows a change.
 */
class MainActivity : Screen() {
    private lateinit var toggle: Button
    private lateinit var state: TextView
    private lateinit var status: TextView
    private lateinit var problemLine: TextView
    private lateinit var dot: View
    private lateinit var openHub: Button
    private lateinit var today: TodayCard

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)
        // The hub app's hub, started before the rest reads the settings it may set.
        Flavor.onCreate(this)
        setUpHubCards()

        toggle = findViewById(R.id.toggle)
        toggle.setOnClickListener { setRecording(!settings.recording) }

        state = findViewById(R.id.state)
        status = findViewById(R.id.status)
        problemLine = findViewById(R.id.problem)
        dot = findViewById(R.id.dot)
        openHub = findViewById(R.id.open_hub)
        openHub.setOnClickListener { HubAddress.pageUrl(settings.hubAddress)?.let(::openInBrowser) }

        today = TodayCard(this)

        findViewById<Button>(R.id.network_usual).setOnClickListener {
            settings.otherNetwork?.let { settings.usualNetworks += it }
            settings.otherNetwork = null
            OtherNetworkNotice.hide(this)
            show()
        }
    }

    override fun show() {
        val recording = settings.recording
        val problem = settings.problem
        toggle.setText(if (recording) R.string.stop else R.string.start)
        toggle.isEnabled = !(recording && settings.locked())
        state.setText(if (recording) R.string.state_recording else R.string.state_stopped)
        val color = getColor(dotColor(recording, problem))
        dot.backgroundTintList = ColorStateList.valueOf(color)
        val lines = mutableListOf(getString(if (recording) R.string.status_recording else R.string.status_stopped))
        val lastPush = settings.lastPush
        if (lastPush > 0) {
            val time = DateFormat.getTimeFormat(this).format(java.util.Date(lastPush * 1000))
            val day = DateFormat.getMediumDateFormat(this).format(java.util.Date(lastPush * 1000))
            lines += getString(R.string.status_last_push, "$day $time")
        }
        if (recording && settings.sendsFromAway) {
            lines += getString(R.string.status_away)
        }
        status.text = lines.joinToString("\n")
        problemLine.text = problem?.let { getString(problemText(it)) }
        problemLine.setTextColor(if (recording) color else getColor(R.color.on_surface_variant))
        problemLine.visibility = if (problem == null) View.GONE else View.VISIBLE
        val other = settings.otherNetwork
        findViewById<View>(R.id.network_group).visibility = if (other == null) View.GONE else View.VISIBLE
        other?.let { findViewById<TextView>(R.id.network).text = getString(R.string.network_notice, it) }
        openHub.visibility = if (HubAddress.pageUrl(settings.hubAddress) == null) View.GONE else View.VISIBLE
        // Always open: the browser tells whether the hub answers, also over a
        // VPN or a network the app does not know as home.
        // Pairing is done once; after the hub took a push, Settings has it.
        val pairing = if (settings.paired) View.GONE else View.VISIBLE
        findViewById<View>(R.id.code_card).visibility = pairing
        findViewById<View>(R.id.address_card).visibility = pairing
        showAddress()
        today.show()
    }

    override fun onDestroy() {
        today.close()
        super.onDestroy()
    }

    /** Whether the Today card shows what it read on its thread, for the screenshots. */
    val todayLoaded: Boolean get() = today.loaded

    /**
     * Green while the hub takes the usage, amber while the app waits for the
     * home Wi-Fi or an address, red when the hub does not take it.
     */
    private fun dotColor(recording: Boolean, problem: Problem?): Int = when {
        !recording -> R.color.off
        problem == null -> R.color.ok
        problem == Problem.NOT_HOME || problem == Problem.NO_ADDRESS || problem == Problem.TOO_MANY || problem == Problem.OTHER_NETWORK -> R.color.waiting
        else -> R.color.error
    }

    private fun problemText(problem: Problem): Int = when (problem) {
        Problem.NO_ADDRESS -> R.string.problem_no_address
        Problem.NOT_HOME -> R.string.problem_not_home
        Problem.UNREACHABLE -> R.string.problem_unreachable
        Problem.NOT_ADDED -> R.string.problem_not_added
        Problem.REFUSED -> R.string.problem_refused
        Problem.AWAY_UNREACHABLE -> R.string.problem_away_unreachable
        Problem.TOO_MANY -> R.string.problem_too_many
        Problem.AWAY_KEY -> R.string.problem_away_key
        Problem.AWAY_CERTIFICATE -> R.string.problem_away_certificate
        Problem.AWAY_REFUSED -> R.string.problem_away_refused
        Problem.OTHER_NETWORK -> R.string.problem_other_network
    }
}
