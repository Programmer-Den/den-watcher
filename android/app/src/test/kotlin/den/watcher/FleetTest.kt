package den.watcher

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class FleetTest {
    private val devices = JSONObject(
        """
        {"devices": [
          {"id": "hub", "name": "Host Hub", "kind": "server", "alerts": []},
          {"id": "pc", "name": "Desktop PC", "kind": "pc", "unreachable": true, "alerts": []},
          {"id": "garage", "name": "Garage Pi", "kind": "server", "alerts": [{"id": 1}, {"id": 2}]},
          {"id": "phone", "name": "Phone", "kind": "phone"},
          {"name": "no id"}
        ], "passwordSet": true}
        """,
    )
    private val metrics = JSONObject(
        """
        {
          "hub": {"cpu": {"usagePercent": 12.4, "cores": 4}, "memory": {"totalBytes": 8000, "usedPercent": 41.6},
                  "temperatures": [{"sensor": "cpu", "celsius": 48.2}, {"sensor": "nvme", "celsius": 39}]},
          "pc": {"cpu": {"usagePercent": 3, "cores": 8}},
          "garage": {"cpu": {"usagePercent": 1, "cores": 4}, "memory": {"totalBytes": 0, "usedPercent": 0}, "temperatures": []},
          "phone": {"cpu": {"usagePercent": 0, "cores": 0}, "memory": {"totalBytes": 6000, "usedPercent": 70}, "battery": {"percent": 64}}
        }
        """,
    )

    @Test
    fun listsTheDevicesInTheHubsOrder() {
        val list = Fleet.parse(devices, metrics)
        assertEquals(listOf("hub", "pc", "garage", "phone"), list.map { it.id })
        assertEquals("Host Hub", list[0].name)
    }

    @Test
    fun readsTheUsageNow() {
        val hub = Fleet.parse(devices, metrics)[0]
        assertTrue(hub.answering)
        assertEquals(12.4, hub.cpuPercent!!, 0.0)
        assertEquals(41.6, hub.memoryPercent!!, 0.0)
        assertEquals(48.2, hub.celsius!!, 0.0)
        assertNull(hub.batteryPercent)
    }

    @Test
    fun anUnreachableDeviceDoesNotAnswer() {
        assertFalse(Fleet.parse(devices, metrics)[1].answering)
    }

    @Test
    fun countsTheAlertsThatLast() {
        val list = Fleet.parse(devices, metrics)
        assertEquals(0, list[0].alerts)
        assertEquals(2, list[2].alerts)
        assertEquals(0, list[3].alerts)
    }

    @Test
    fun leavesOutWhatADeviceDoesNotTell() {
        val list = Fleet.parse(devices, metrics)
        // No memory total and no sensors.
        assertNull(list[2].memoryPercent)
        assertNull(list[2].celsius)
        // A phone has no processor's usage.
        assertNull(list[3].cpuPercent)
        assertEquals(64.0, list[3].batteryPercent!!, 0.0)
    }

    @Test
    fun aDeviceWithoutUsageDoesNotAnswer() {
        val list = Fleet.parse(devices, JSONObject("{}"))
        assertTrue(list.none { it.answering })
        assertTrue(list.all { it.cpuPercent == null })
    }

    @Test
    fun aRouterTheHubCannotLogInToAnswers() {
        val routers = """{"devices": [{"id": "a", "loginRefused": true}, {"id": "b", "loginRefused": true, "unreachable": true}]}"""
        val list = Fleet.parse(JSONObject(routers), JSONObject("{}"))
        assertEquals(listOf(true, false), list.map { it.answering })
        assertTrue(list[0].loginRefused)
    }

    @Test
    fun theHubCountsAsAtHomeUntilItsNetworkIsKnown() {
        val hub = "192.168.1.10:9393"
        // Right after pairing no network is known yet, so the hub is asked.
        assertTrue(Fleet.home(hub, emptySet()) { "Den" })
        assertTrue(Fleet.home(hub, emptySet()) { null })
        assertTrue(Fleet.home(hub, setOf("Den")) { "Den" })
        assertFalse(Fleet.home(hub, setOf("Den")) { "Cafe" })
        assertFalse(Fleet.home(hub, setOf("Den")) { null })
        assertFalse(Fleet.home("", emptySet()) { "Den" })
    }

    @Test
    fun readsWhatTheStatusPageShowsAway() {
        val away = Fleet.parseAway(
            JSONObject(
                """
                {"devices": [
                  {"name": "Host Hub", "state": "online", "alerts": 0},
                  {"name": "Garage Pi", "state": "offline", "alerts": 2},
                  {"name": "Desktop PC", "state": "off", "alerts": 0},
                  {"state": "online"}
                ]}
                """,
            ),
        )
        assertEquals(listOf("Host Hub", "Garage Pi", "Desktop PC"), away.map { it.name })
        assertEquals(listOf(true, false, false), away.map { it.answering })
        // A server that does not answer is an outage, a PC that does not just not in use.
        assertEquals(listOf("server", "server", "pc"), away.map { it.kind })
        assertEquals(2, away[1].alerts)
        assertNull(away[0].cpuPercent)
        assertTrue(Fleet.parseAway(JSONObject("{}")).isEmpty())
    }
}
