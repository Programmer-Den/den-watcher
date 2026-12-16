package den.watcher

import android.widget.TextView
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class LastSentTest {
    private val context = RuntimeEnvironment.getApplication()

    @After
    fun forget() {
        Settings(context).lastPush = 0
    }

    @Test
    fun saysWhenNothingWasSentYet() {
        assertEquals("Not sent to the hub yet", LastSent.text(context, 0))
    }

    @Test
    fun showsOnlyTheTimeToday() {
        val now = System.currentTimeMillis() / 1000
        val text = LastSent.text(context, now)
        assertTrue(text, text.startsWith("Last sent to the hub: "))
        val year = java.time.LocalDate.now().year.toString()
        assertFalse(text, text.contains(year))
    }

    @Test
    fun showsTheDayToo() {
        val text = LastSent.text(context, 1_793_000_000L)
        assertTrue(text, text.contains("2026"))
    }

    @Test
    fun isAboveTheTabsOnEveryTab() {
        Settings(context).lastPush = 0
        for (screen in listOf(MainActivity::class.java, MapActivity::class.java, SettingsActivity::class.java)) {
            val controller = Robolectric.buildActivity(screen).setup()
            try {
                val line = controller.get().findViewById<TextView>(R.id.last_sent)
                assertEquals(screen.simpleName, "Not sent to the hub yet", line.text.toString())
            } finally {
                controller.pause().stop().destroy()
            }
        }
    }
}
