package den.watcher

import android.app.Notification
import android.app.NotificationManager
import android.widget.Switch
import org.json.JSONObject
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

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class AlertNoticeTest {
    private val context = RuntimeEnvironment.getApplication()
    private val settings = Settings(context)
    private val offline = HubAlert(1, "NAS", "offline", "", "alert", null)
    private val disk = HubAlert(2, "", "disk", "/", "warning", 93.0)

    @Before
    fun forget() {
        context.getSharedPreferences("settings", 0).edit().clear().commit()
    }

    /** The title and text of each notification shown. */
    private fun shown(): List<Pair<String, String>> =
        shadowOf(context.getSystemService(NotificationManager::class.java)).allNotifications.map {
            it.extras.getString(Notification.EXTRA_TITLE).orEmpty() to it.extras.getString(Notification.EXTRA_TEXT).orEmpty()
        }

    @Test
    fun readsTheAlertsOfAnAnswer() {
        val answer = """{"after":1,"alerts":[{"id":1,"device":"NAS","kind":"offline","level":"alert"},
            {"id":2,"kind":"disk","subject":"/","level":"warning","value":93}]}"""
        assertEquals(listOf(offline, disk), AlertNotice.parse(JSONObject(answer)))
        assertNull(AlertNotice.parse(JSONObject("""{"after":1}""")))
    }

    @Test
    fun tellsAnAlertOnceAndAgainWhenAWarningBecomesOne() {
        AlertNotice.tell(context, settings, listOf(disk))
        AlertNotice.tell(context, settings, listOf(disk))
        assertEquals(listOf("Host Hub" to "Disk / is 93 % full"), shown())
        AlertNotice.tell(context, settings, listOf(disk.copy(level = "alert", value = 98.0)))
        assertEquals(2, shown().size)
        assertTrue(shown().toString(), "Host Hub" to "Disk / is 98 % full" in shown())
    }

    @Test
    fun tellsSeveralInOneNotification() {
        AlertNotice.tell(context, settings, listOf(offline, disk))
        assertEquals(listOf("2 new alerts" to "NAS: Does not answer\nHost Hub: Disk / is 93 % full"), shown())
    }

    @Test
    fun waitsForTheEndOfTheQuietHours() {
        AlertNotice.tell(context, settings, listOf(disk))
        AlertNotice.tell(context, settings, null)
        assertEquals(1, shown().size)
        AlertNotice.tell(context, settings, listOf(offline, disk))
        assertEquals(2, shown().size)
    }

    @Test
    fun tellsNothingWhileSwitchedOff() {
        val controller = Robolectric.buildActivity(SettingsActivity::class.java).setup()
        try {
            val switch = controller.get().findViewById<Switch>(R.id.alert_notices)
            assertTrue(switch.isChecked)
            switch.performClick()
        } finally {
            controller.pause().stop().destroy()
        }
        assertFalse(settings.alertNotices)
        AlertNotice.tell(context, settings, listOf(offline))
        assertEquals(emptyList<Pair<String, String>>(), shown())
    }
}
