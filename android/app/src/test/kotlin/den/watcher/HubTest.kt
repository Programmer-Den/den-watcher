package den.watcher

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class HubTest {
    private val home = "192.168.1.0/24 via 192.168.1.1"
    private val work = "10.0.0.0/16 via 10.0.0.1"
    private val address = "192.168.1.9:9393"
    private val usual = setOf(home)

    @Test
    fun waitsOnAnotherNetworkWhereTheHubDidNotAnswerLately() {
        val unreachable = Hub.place(address, work) to 1_000L
        assertTrue(Hub.waits(address, work, usual, unreachable, 1_000L))
        assertTrue(Hub.waits(address, work, usual, unreachable, 1_000L + Hub.RETRY_ELSEWHERE_SECONDS - 1))
        assertFalse(Hub.waits(address, work, usual, unreachable, 1_000L + Hub.RETRY_ELSEWHERE_SECONDS))
    }

    @Test
    fun triesAtOnceOnTheUsualNetwork() {
        assertFalse(Hub.waits(address, home, usual, Hub.place(address, home) to 1_000L, 1_010L))
    }

    @Test
    fun triesAtOnceBeforeAUsualNetworkIsKnown() {
        assertFalse(Hub.waits(address, work, emptySet(), Hub.place(address, work) to 1_000L, 1_010L))
    }

    @Test
    fun triesAtOnceOnAnotherNetworkOrAddress() {
        val unreachable = Hub.place(address, work) to 1_000L
        assertFalse(Hub.waits(address, "172.16.0.0/24 via 172.16.0.1", usual, unreachable, 1_010L))
        assertFalse(Hub.waits("192.168.1.10:9393", work, usual, unreachable, 1_010L))
        assertFalse(Hub.waits(address, null, usual, unreachable, 1_010L))
        assertFalse(Hub.waits(address, work, usual, null, 1_010L))
    }

    @Test
    fun triesAtOnceAfterTheClockWentBack() {
        assertFalse(Hub.waits(address, work, usual, Hub.place(address, work) to 1_000L, 900L))
    }

    @Test
    fun sendsToTheHubsAddressOnlyOnAUsualNetwork() {
        assertFalse(Hub.strange(home, usual))
        assertTrue(Hub.strange(work, usual))
        // The first network the hub answers on becomes the usual one.
        assertFalse(Hub.strange(work, emptySet()))
        assertFalse(Hub.strange(null, usual))
    }

    @Test
    fun answersTellsWhetherSomethingTakesAConnection() {
        java.net.ServerSocket(0, 1, java.net.InetAddress.getLoopbackAddress()).use { server ->
            assertTrue(Hub.answers("http://127.0.0.1:${server.localPort}/api/phone/minutes"))
            val port = server.localPort
            server.close()
            assertFalse(Hub.answers("http://127.0.0.1:$port/api/phone/minutes"))
        }
        assertFalse(Hub.answers("not a url"))
    }

    @Test
    fun provesAPushAgainWithTheHubsTimeWhenItsClockIsOff() {
        val key = "00".repeat(31) + "01"
        val proofs = mutableListOf<Long>()
        java.net.ServerSocket(0, 2, java.net.InetAddress.getLoopbackAddress()).use { server ->
            val hub = kotlin.concurrent.thread {
                listOf(
                    "HTTP/1.1 403 Forbidden\r\nDen-Watcher-Pairing: stale\r\nDate: Tue, 14 Nov 2023 22:13:20 GMT\r\n" to "",
                    "HTTP/1.1 200 OK\r\n" to "{\"after\":7}",
                ).forEach { (head, body) ->
                    server.accept().use { connection ->
                        val input = connection.getInputStream()
                        val request = StringBuilder()
                        while (!request.endsWith("\r\n\r\n")) {
                            request.append(input.read().toChar())
                        }
                        val header = { name: String ->
                            request.lines().first { it.startsWith("$name: ", ignoreCase = true) }.substringAfter(": ").trim()
                        }
                        repeat(header("Content-Length").toInt()) { input.read() }
                        proofs += header(Hub.PROOF_HEADER).substringBefore(" ").toLong()
                        connection.getOutputStream().run {
                            write("${head}Content-Length: ${body.length}\r\nConnection: close\r\n\r\n$body".toByteArray())
                            flush()
                        }
                    }
                }
            }
            val url = "http://127.0.0.1:${server.localPort}/api/phone/minutes"
            val answer = Hub.push(url, "7KQM-X2RP", org.json.JSONObject().put("now", 1), proofKey = key)
            hub.join(10_000)
            assertTrue("$answer", answer is Hub.Answer.Taken && answer.after == 7L)
        }
        // The Date of the hub's answer, and what passed since.
        assertTrue("$proofs", proofs.size == 2 && proofs[1] - 1_700_000_000_000 in 0..10_000)
    }
}
