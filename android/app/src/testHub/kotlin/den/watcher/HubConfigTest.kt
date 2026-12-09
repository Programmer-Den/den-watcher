package den.watcher

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class HubConfigTest {
    @Test
    fun settingsHaveTheDatabaseTheDiskAndTheOwnPhone() {
        assertEquals(
            "LISTEN_ADDR=:9393\nDATABASE_PATH=/data/files/den-watcher.db\nDISK_PATHS=/data/files\nINTERNET_CHECK=false\nHUB_OWN_PHONE=Old Pixel=7KQMX2RP",
            HubConfig.settings("/data/files/den-watcher.db", "/data/files", "Old Pixel=7KQMX2RP"),
        )
        assertEquals(
            "LISTEN_ADDR=:9393\nDATABASE_PATH=/db\nDISK_PATHS=/data\nINTERNET_CHECK=false",
            HubConfig.settings("/db", "/data", null),
        )
    }

    @Test
    fun phoneNameIsTheDevicesNameOrItsModel() {
        assertEquals("Old Pixel", HubConfig.phoneName(" Old Pixel ", "Pixel 6"))
        assertEquals("Pixel 6", HubConfig.phoneName(null, "Pixel 6"))
        assertEquals("Pixel 6", HubConfig.phoneName("  ", "Pixel 6"))
        // The setting is name=code, so the name holds no = or comma.
        assertEquals("ab cd", HubConfig.phoneName("a=b c,d", "Pixel 6"))
        assertEquals(64, HubConfig.phoneName("x".repeat(100), "Pixel 6").length)
    }

    @Test
    fun phoneNameIsNeverTheHubsOwn() {
        assertEquals("Hub phone", HubConfig.phoneName("Host Hub", "Pixel 6"))
        assertEquals("Hub phone", HubConfig.phoneName("local", "Pixel 6"))
        assertEquals("Hub phone", HubConfig.phoneName("---", "Pixel 6"))
    }

    @Test
    fun pageUrlHasThePort() {
        assertEquals("http://192.168.1.20:9393/", HubConfig.pageUrl("192.168.1.20"))
        assertEquals("http://[fd00::1]:9393/", HubConfig.pageUrl("fd00::1"))
        assertNull(HubConfig.pageUrl(null))
    }

    @Test
    fun theOwnRecordingSendsToTheHubNextToIt() {
        assertEquals("http://127.0.0.1:9393/api/phone/minutes", HubAddress.pushUrl(HubConfig.LOCAL_ADDRESS))
    }

    @Test
    fun theFirstNetworkBecomesHomeAndOthersAreAway() {
        val home = "192.168.1.0/24 via 192.168.1.1"
        val cafe = "10.0.0.0/24 via 10.0.0.1"
        assertEquals(setOf(home), HubConfig.homes(home, emptySet()))
        assertEquals(setOf(home), HubConfig.homes(cafe, setOf(home)))
        assertEquals(emptySet<String>(), HubConfig.homes(null, emptySet()))
        assertEquals(true, HubConfig.atHome(home, setOf(home)))
        assertEquals(false, HubConfig.atHome(cafe, setOf(home)))
        // Without an IPv4 network, as on mobile data, it is never home.
        assertEquals(false, HubConfig.atHome(null, setOf(home)))
    }

    @Test
    fun theWifiNameTellsApartNetworksWithTheSameRange() {
        val range = "192.168.1.0/24 via 192.168.1.1"
        val home = HubConfig.network(range, "Den")!!
        assertEquals("$range on Den", home)
        assertEquals(false, HubConfig.atHome(HubConfig.network(range, "Cafe"), setOf(home)))
        // While Android does not tell the name, the range decides.
        assertEquals(true, HubConfig.atHome(HubConfig.network(range, null), setOf(home)))
        assertEquals(null, HubConfig.network(null, "Den"))
        // A home kept without the name learns it, and then tells another Wi-Fi apart.
        val homes = HubConfig.homes(home, setOf(range))
        assertEquals(setOf(home), homes)
        assertEquals(true, HubConfig.atHome(home, setOf(range)))
        assertEquals(false, HubConfig.atHome(HubConfig.network(range, "Cafe"), homes))
    }
}
