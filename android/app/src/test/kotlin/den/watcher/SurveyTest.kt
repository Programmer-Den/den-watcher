package den.watcher

import android.Manifest
import android.content.Intent
import android.location.LocationManager
import android.net.wifi.ScanResult
import android.net.wifi.WifiManager
import android.os.Looper
import android.os.SystemClock
import android.view.View
import android.widget.Button
import android.widget.TextView
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import java.time.Duration

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class SurveyTest {
    private val app = RuntimeEnvironment.getApplication()
    private val settings = Settings(app)
    private val main = shadowOf(Looper.getMainLooper())
    private val location = shadowOf(app.getSystemService(LocationManager::class.java))

    /** When each scan was asked for, in milliseconds since start. */
    private val asked = mutableListOf<Long>()
    private var allowed = true
    private var recorded = 0
    private var taken = true
    private val begun = SystemClock.uptimeMillis()

    @Before
    fun ready() {
        settings.recording = true
        location.setLocationEnabled(true)
        shadowOf(app).grantPermissions(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_BACKGROUND_LOCATION)
        Survey.scan = {
            asked += SystemClock.uptimeMillis() - begun
            allowed
        }
        Survey.record = {
            recorded++
            if (taken) {
                settings.lastPush = System.currentTimeMillis() / 1000
            }
        }
        Survey.run = { _, work -> work() }
    }

    @After
    fun reset() {
        Survey.stop()
        Survey.onChange = null
        Survey.scan = Nearby::requestScan
        Survey.record = Recorder::recordAndPush
        Survey.run = RecordAlarm::run
    }

    private fun pass(millis: Long) = main.idleFor(Duration.ofMillis(millis))

    private fun results(updated: Boolean) {
        app.sendBroadcast(Intent(WifiManager.SCAN_RESULTS_AVAILABLE_ACTION).putExtra(WifiManager.EXTRA_RESULTS_UPDATED, updated))
        main.idle()
    }

    @Test
    fun scansUntilItStopsByItself() {
        Survey.start(app)
        pass(Survey.LENGTH_MILLIS - 1)
        assertTrue(Survey.on)
        pass(1)
        assertFalse(Survey.on)
        val scans = asked.size
        assertEquals((Survey.LENGTH_MILLIS / Survey.EVERY_MILLIS + 1).toInt(), scans)
        // Never a fifth within Android's 2 minutes.
        asked.windowed(5).forEach { assertTrue(it.last() - it.first() > 120_000) }
        pass(5 * 60_000)
        assertEquals(scans, asked.size)
    }

    @Test
    fun countsTheScanTheAppAskedForBefore() {
        settings.lastScanRequest = System.currentTimeMillis() - 10_000
        Survey.start(app)
        pass(15_000)
        assertEquals(0, asked.size)
        pass(10_000)
        assertEquals(1, asked.size)
    }

    @Test
    fun sendsEachNewScanAtOnce() {
        Survey.start(app)
        results(true)
        assertEquals(1, recorded)
        assertTrue(Survey.sentAt > 0)
        assertFalse(Survey.notSent)
        settings.problem = Problem.NOT_HOME
        results(true)
        assertEquals(2, recorded)
        assertTrue(Survey.notSent)
        // Away from home, a reading may send nothing without a problem.
        settings.problem = null
        settings.lastPush = 0
        taken = false
        results(true)
        assertTrue(Survey.notSent)
        Survey.stop()
        results(true)
        assertEquals(3, recorded)
    }

    @Test
    fun queuesOneReadingAndDropsItOnceStopped() {
        val queue = mutableListOf<() -> Unit>()
        Survey.run = { _, work -> queue += work }
        Survey.start(app)
        results(true)
        results(true)
        assertEquals(1, queue.size)
        queue.removeAt(0)()
        assertEquals(1, recorded)
        results(true)
        Survey.stop()
        queue.removeAt(0)()
        assertEquals(1, recorded)
    }

    @Test
    fun tellsOfARefusedScanAndGoesOn() {
        allowed = false
        Survey.start(app)
        main.idle()
        assertEquals(SurveyProblem.REFUSED, Survey.problem)
        assertTrue(Survey.on)
        allowed = true
        pass(Survey.EVERY_MILLIS)
        assertEquals(2, asked.size)
        results(true)
        assertNull(Survey.problem)
        results(false)
        assertEquals(SurveyProblem.REFUSED, Survey.problem)
        assertEquals(1, recorded)
    }

    @Test
    fun startsOnlyWhenItsScansReachTheHub() {
        fun refuses(problem: SurveyProblem) {
            Survey.start(app)
            assertFalse(Survey.on)
            assertEquals(problem, Survey.problem)
        }
        location.setLocationEnabled(false)
        refuses(SurveyProblem.LOCATION_OFF)
        shadowOf(app).denyPermissions(Manifest.permission.ACCESS_BACKGROUND_LOCATION)
        refuses(SurveyProblem.PERMISSION)
        settings.dataChoice = settings.dataChoice.copy(nearby = false)
        refuses(SurveyProblem.NOT_COLLECTED)
        settings.noTracking = true
        refuses(SurveyProblem.NO_TRACKING)
        settings.recording = false
        refuses(SurveyProblem.NOT_RECORDING)
        main.idle()
        assertEquals(0, asked.size)
    }

    @Test
    fun endsOnceThePermissionIsTakenAway() {
        Survey.start(app)
        main.idle()
        shadowOf(app).denyPermissions(Manifest.permission.ACCESS_BACKGROUND_LOCATION)
        pass(Survey.EVERY_MILLIS)
        assertFalse(Survey.on)
        assertEquals(SurveyProblem.PERMISSION, Survey.problem)
        assertEquals(1, asked.size)
    }

    @Test
    fun keepsOnlyTheNewestScanWhileSurveying() {
        val now = System.currentTimeMillis() / 1000
        val seen = SystemClock.elapsedRealtime() + 60_000
        SystemClock.setCurrentTimeMillis(seen)
        fun network(mac: String, agoSeconds: Long) = ScanResult().apply {
            BSSID = mac
            SSID = "Den"
            level = -60
            timestamp = (seen - agoSeconds * 1000) * 1000
        }
        shadowOf(app.getSystemService(WifiManager::class.java))
            .setScanResults(listOf(network("aa:bb:cc:dd:ee:01", 1), network("aa:bb:cc:dd:ee:02", 32), network("aa:bb:cc:dd:ee:03", 6)))
        val usual = Nearby.read(app, now)!!
        assertEquals(3, usual.accessPoints.size)
        assertEquals(now - 1, usual.time)
        // From when the scan began, so one that was running at a tap does not count as made after it.
        val one = Nearby.read(app, now, oneScan = true)!!
        assertEquals(2, one.accessPoints.size)
        assertEquals(now - 6, one.time)
        // What another scan saw just before does not date it back to that one.
        val after = Nearby.read(app, now, oneScan = true, last = now - 6)!!
        assertEquals(1, after.accessPoints.size)
        assertEquals(now - 1, after.time)
        // The same scan read again keeps its time.
        assertEquals(now - 6, Nearby.read(app, now, oneScan = true, last = now - 1)!!.time)
        // The usual reading after the survey does not keep the same scan again.
        assertFalse(Nearby.isNew(usual.newest, one.newest, now))
        // The hub takes no others for its coverage map.
        assertTrue(one.json().getBoolean("survey"))
        assertFalse(usual.json().has("survey"))
    }

    @Test
    fun theCardStartsAndStopsIt() {
        val controller = Robolectric.buildActivity(MapActivity::class.java).setup()
        val activity = controller.get()
        val button = activity.findViewById<Button>(R.id.survey_toggle)
        val state = activity.findViewById<TextView>(R.id.survey_state)
        assertEquals(activity.getString(R.string.survey_start), button.text)
        assertEquals(View.GONE, state.visibility)
        button.performClick()
        assertTrue(Survey.on)
        assertEquals(activity.getString(R.string.survey_stop), button.text)
        assertEquals(View.VISIBLE, state.visibility)
        results(false)
        assertEquals(activity.getString(R.string.survey_refused), activity.findViewById<TextView>(R.id.survey_problem).text)
        button.performClick()
        assertFalse(Survey.on)
        assertEquals(activity.getString(R.string.survey_start), button.text)
        controller.pause().stop().destroy()
    }
}
