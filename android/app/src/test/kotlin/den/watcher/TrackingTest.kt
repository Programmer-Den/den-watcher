package den.watcher

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class TrackingTest {
    private val app = RuntimeEnvironment.getApplication()
    private val now = 1_800_000_000_000L

    @Test
    fun isNormalAtFirst() {
        assertEquals(Tracking.NORMAL, Tracking.of(Settings(app)))
    }

    @Test
    fun offWinsOverActive() {
        val settings = Settings(app).apply {
            activeTracking = true
            noTracking = true
        }
        assertEquals(Tracking.OFF, Tracking.of(settings))
    }

    @Test
    fun activeRunsForTheLimitPicked() {
        val settings = Settings(app).apply { activeTrackingMinutes = 30 }
        assertTrue(Tracking.pick(settings, Tracking.ACTIVE, now))
        assertEquals(Tracking.ACTIVE, Tracking.of(settings))
        assertEquals(now + 30 * 60_000L, settings.activeTrackingUntil)
        assertTrue(Tracking.pick(settings, Tracking.NORMAL, now))
        assertFalse(settings.activeTracking)
        assertEquals(0L, settings.activeTrackingUntil)
    }

    @Test
    fun offEndsActiveTracking() {
        val settings = Settings(app)
        Tracking.pick(settings, Tracking.ACTIVE, now)
        assertTrue(Tracking.pick(settings, Tracking.OFF, now))
        assertTrue(settings.noTracking)
        assertFalse(settings.activeTracking)
        assertTrue(Tracking.pick(settings, Tracking.ACTIVE, now))
        assertFalse(settings.noTracking)
        assertTrue(settings.activeTracking)
    }

    @Test
    fun theHubsLockKeepsOffAsItIs() {
        val settings = Settings(app).apply { paired = true }
        assertTrue(settings.locked())
        assertFalse(Tracking.pick(settings, Tracking.OFF, now))
        assertEquals(Tracking.NORMAL, Tracking.of(settings))
        assertTrue(Tracking.pick(settings, Tracking.ACTIVE, now))
        settings.noTracking = true
        assertFalse(Tracking.pick(settings, Tracking.NORMAL, now))
        assertEquals(Tracking.OFF, Tracking.of(settings))
    }
}
