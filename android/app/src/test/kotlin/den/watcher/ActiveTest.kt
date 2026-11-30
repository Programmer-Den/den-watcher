package den.watcher

import android.content.Intent
import android.os.BatteryManager
import android.os.PowerManager
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class ActiveTest {
    private val app = RuntimeEnvironment.getApplication()
    private val power = shadowOf(app.getSystemService(PowerManager::class.java))

    @Test
    fun isOffUntilSwitchedOn() {
        assertFalse(Settings(app).activeTracking)
        assertFalse(Active.on(app))
        Settings(app).activeTracking = true
        assertTrue(Active.on(app))
    }

    @Test
    fun pausesWhileSavingBattery() {
        val settings = Settings(app).apply { activeTracking = true }
        settings.saveBattery = true
        assertFalse(Active.on(app))
        settings.saveBattery = false
        power.setIsPowerSaveMode(true)
        assertFalse(Active.on(app))
        power.setIsPowerSaveMode(false)
        assertTrue(Active.on(app))
    }

    @Test
    fun asksEveryMinuteAlsoWhileStill() {
        assertEquals(Active.EVERY_MILLIS, Active.every(active = true, still = false))
        assertEquals(Active.EVERY_MILLIS, Active.every(active = true, still = true))
        assertEquals(Nearby.SCAN_EVERY_MILLIS, Active.every(active = false, still = false))
        assertEquals(Still.STILL_EVERY_MILLIS, Active.every(active = false, still = true))
    }

    @Test
    fun runsWithoutLimitByDefault() {
        val settings = Settings(app)
        assertEquals(0, settings.activeTrackingMinutes)
        Active.switch(settings, true, NOW)
        assertEquals(0L, settings.activeTrackingUntil)
        assertTrue(Active.on(app, NOW + 365L * 24 * 60 * 60_000))
        assertTrue(settings.activeTracking)
    }

    @Test
    fun switchesItselfOffAfterItsLimit() {
        val settings = Settings(app).apply { activeTrackingMinutes = 30 }
        Active.switch(settings, true, NOW)
        assertEquals(NOW + 30 * 60_000L, settings.activeTrackingUntil)
        assertTrue(Active.on(app, NOW + 30 * 60_000L - 1))
        assertFalse(Active.on(app, NOW + 30 * 60_000L))
        assertFalse(settings.activeTracking)
        assertEquals(0L, settings.activeTrackingUntil)
        // The limit stays picked for the next time.
        assertEquals(30, settings.activeTrackingMinutes)
    }

    @Test
    fun pickingALimitWhileOnRunsItFromNow() {
        val settings = Settings(app)
        Active.switch(settings, true, NOW)
        Active.limit(settings, 15, NOW + 60_000)
        assertEquals(NOW + 16 * 60_000L, settings.activeTrackingUntil)
        Active.limit(settings, 0, NOW + 120_000)
        assertEquals(0L, settings.activeTrackingUntil)
        assertFalse(Active.endIfOver(settings, NOW + 60 * 60_000L))
        assertTrue(settings.activeTracking)
    }

    @Test
    fun pickingALimitWhileOffOnlyRemembersIt() {
        val settings = Settings(app)
        Active.limit(settings, 60, NOW)
        assertFalse(settings.activeTracking)
        assertEquals(0L, settings.activeTrackingUntil)
        Active.switch(settings, true, NOW + 5_000)
        assertEquals(NOW + 5_000 + 60 * 60_000L, settings.activeTrackingUntil)
        Active.switch(settings, false, NOW + 10_000)
        assertEquals(0L, settings.activeTrackingUntil)
    }

    @Test
    fun runsWhileChargingUnlessSwitchedOff() {
        val settings = Settings(app)
        assertTrue(settings.activeWhileCharging)
        assertFalse(Active.on(app))
        plug(BatteryManager.BATTERY_PLUGGED_AC)
        assertTrue(Active.charging(app))
        assertTrue(Active.on(app))
        assertFalse(settings.activeTracking)
        settings.activeWhileCharging = false
        assertFalse(Active.charging(app))
        assertFalse(Active.on(app))
        settings.activeWhileCharging = true
        plug(0)
        assertFalse(Active.on(app))
    }

    @Test
    fun chargingKeepsRunningAfterTheLimit() {
        val settings = Settings(app).apply { activeTrackingMinutes = 15 }
        Active.switch(settings, true, NOW)
        plug(BatteryManager.BATTERY_PLUGGED_USB)
        assertTrue(Active.on(app, NOW + 20 * 60_000L))
        assertFalse(settings.activeTracking)
    }

    @Test
    fun noTrackingStopsItAlsoWhileCharging() {
        val settings = Settings(app)
        assertFalse(settings.noTracking)
        settings.activeTracking = true
        plug(BatteryManager.BATTERY_PLUGGED_AC)
        settings.noTracking = true
        assertFalse(Active.on(app))
        settings.noTracking = false
        assertTrue(Active.on(app))
    }

    @Test
    fun isNeverLockedByTheHub() {
        val settings = Settings(app).apply {
            paired = true
            releasedAt = 0
            releasedUntil = 0
        }
        assertTrue(settings.locked())
        settings.activeTracking = true
        assertTrue(settings.activeTracking)
    }

    /** Plugs the phone in (BatteryManager's BATTERY_PLUGGED_*) or out (0), as Android's battery broadcast tells it. */
    private fun plug(plugged: Int) {
        // Sticky broadcasts are only deprecated for apps; Android itself sends this one so.
        @Suppress("DEPRECATION")
        app.sendStickyBroadcast(Intent(Intent.ACTION_BATTERY_CHANGED).putExtra(BatteryManager.EXTRA_PLUGGED, plugged))
    }

    private companion object {
        const val NOW = 1_700_000_000_000L
    }
}
