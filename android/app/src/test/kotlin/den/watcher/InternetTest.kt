package den.watcher

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class InternetTest {
    private val reading = Reading(
        time = 1_000,
        uptimeSeconds = 500,
        batteryPercent = null,
        pluggedIn = false,
        batteryCelsius = null,
        memoryTotalBytes = 0,
        memoryAvailableBytes = 0,
        storageTotalBytes = 0,
        storageFreeBytes = 0,
        traffic = emptyMap(),
        internet = true,
    )

    @Test
    fun connectedIsOnlineWithItsHistory() {
        val extra = reading.extras().single { it.id == Internet.GROUP }
        assertEquals("Connected", extra.values.single { it.id == "status" }.text!!.en)
        assertEquals(100.0, reading.values(emptyMap())["extra:internet/online"]!!, 1e-9)
    }

    @Test
    fun noConnectionIsOffline() {
        val offline = reading.copy(internet = false)
        val extra = offline.extras().single { it.id == Internet.GROUP }
        assertEquals("Keine Verbindung", extra.values.single { it.id == "status" }.text!!.de)
        assertEquals(0.0, offline.values(emptyMap())["extra:internet/online"]!!, 1e-9)
    }

    @Test
    fun unknownTellsNothing() {
        val unknown = reading.copy(internet = null)
        assertTrue(unknown.extras().none { it.id == Internet.GROUP })
        assertNull(unknown.values(emptyMap())["extra:internet/online"])
    }

    @Test
    fun itGoesWithTheNetworkTraffic() {
        val choice = DataChoice(traffic = false)
        assertNull(reading.limitedTo(choice).internet)
        assertFalse(choice.keeps("extra:internet/online"))
        assertTrue(DataChoice().keeps("extra:internet/online"))
    }

    @Test
    fun descriptionsNameTheOnlineShare() {
        assertEquals(setOf("extra:internet/online"), Internet.descriptions().keys)
    }
}
