package den.watcher

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.ByteArrayInputStream
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
import java.util.Base64

class AwayTest {
    /** A self-signed certificate as the hub makes it, and the pin of its key. */
    private val certificate = CertificateFactory.getInstance("X.509").generateCertificate(
        ByteArrayInputStream(
            Base64.getDecoder().decode(
                "MIIBlzCCAT2gAwIBAgIUfmB6aSho2wpk4ENSdz2ZF8mLUfAwCgYIKoZIzj0EAwIwIDEeMBwGA1UEAwwVZGVuLXdhdGNoZXIgYXdheSBwb3J0MCAXDTI2MTIwMzEyNDUyN1oYDzIxMjYxMTA5MTI0NTI3WjAgMR4wHAYDVQQDDBVkZW4td2F0Y2hlciBhd2F5IHBvcnQwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAASwCzVD2wuSDwvyY8VTfcsw2/pkDFVwsOrrpoE483hLTyeMQWvihsBjOPIiHSxvhiJPW7USDlIiR0zi65pjtDN6o1MwUTAdBgNVHQ4EFgQU7uj7kT/jKOC3VquanAzSg0n7E7wwHwYDVR0jBBgwFoAU7uj7kT/jKOC3VquanAzSg0n7E7wwDwYDVR0TAQH/BAUwAwEB/zAKBggqhkjOPQQDAgNIADBFAiEA6X/w7O7VBo0LJ5/bFch/7WphBCy0QjK2NgmD6qXbCcoCIDW0xS239TUG16vWqgquDTe++PBjH22ZsaVET8thCNI4",
            ),
        ),
    ) as X509Certificate
    private val pin = "yrs2A2deep3x2QJFwd0nmXuonUzYc96Fb/7G/+YmulQ="

    @Test
    fun trustsOnlyTheCertificateWithThePinnedKey() {
        assertTrue(Away.matches(certificate, pin))
        assertFalse(Away.matches(certificate, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="))
        assertFalse(Away.matches(certificate, "not base64"))
        assertFalse(Away.matches(certificate, ""))
    }

    @Test
    fun takesOnlyAPinOfThirtyTwoBytes() {
        assertTrue(Away.isPin(pin))
        assertFalse(Away.isPin(""))
        assertFalse(Away.isPin("c2hvcnQ="))
        assertFalse(Away.isPin("not base64!"))
    }

    @Test
    fun pushesOverHttpsToTheAwayPort() {
        assertEquals("https://home.example.org:9444/api/phone/minutes", Away.pushUrl("home.example.org:9444"))
        assertEquals("https://203.0.113.5:443/api/phone/minutes", Away.pushUrl("203.0.113.5:443"))
        assertEquals("https://[2001:db8::1]:9444/api/phone/minutes", Away.pushUrl("[2001:db8::1]:9444"))
        assertNull(Away.pushUrl(""))
        assertNull(Away.pushUrl("home.example.org"))
        assertNull(Away.pushUrl("https://home.example.org:9444"))
        assertNull(Away.pushUrl("home.example.org:9444/path"))
        assertNull(Away.pushUrl("user@home.example.org:9444"))
    }

    @Test
    fun sendsOnceAnHourAndRetriesSoonerAfterAFailure() {
        assertTrue(Away.due(0, 1_000))
        val next = Away.next(failures = 0, now = 1_000)
        assertEquals(1_000 + Away.EVERY_SECONDS, next)
        assertFalse(Away.due(next, 1_000 + Away.EVERY_SECONDS - 1))
        assertTrue(Away.due(next, next))
        // A clock set back before the push does not hold up the next one.
        assertTrue(Away.due(next, 0))
    }

    @Test
    fun waitsLongerAfterEachFailureUpToAnHour() {
        assertEquals(1_000 + Away.RETRY_SECONDS, Away.next(failures = 1, now = 1_000))
        assertEquals(1_000 + 2 * Away.RETRY_SECONDS, Away.next(failures = 2, now = 1_000))
        assertEquals(1_000 + 4 * Away.RETRY_SECONDS, Away.next(failures = 3, now = 1_000))
        assertEquals(1_000 + 8 * Away.RETRY_SECONDS, Away.next(failures = 4, now = 1_000))
        assertEquals(1_000 + Away.EVERY_SECONDS, Away.next(failures = 5, now = 1_000))
        assertEquals(1_000 + Away.EVERY_SECONDS, Away.next(failures = 100, now = 1_000))
    }

    @Test
    fun triesTheAwayPortOnlyAwayFromTheUsualNetwork() {
        // On another Wi-Fi, where the hub's address does not answer or another device answers at it.
        assertTrue(Away.tryAway(tried = true, homeProblem = Problem.UNREACHABLE, onUsual = false, online = true, known = true))
        assertTrue(Away.tryAway(tried = true, homeProblem = Problem.NOT_ADDED, onUsual = false, online = true, known = true))
        assertTrue(Away.tryAway(tried = true, homeProblem = Problem.REFUSED, onUsual = false, online = true, known = true))
        // On mobile data, or while the hub's address waits on another Wi-Fi.
        assertTrue(Away.tryAway(tried = false, homeProblem = null, onUsual = false, online = true, known = true))
        // The hub took the push at its address.
        assertFalse(Away.tryAway(tried = true, homeProblem = null, onUsual = false, online = true, known = true))
        // On the usual network, why the hub's address did not answer is shown.
        assertFalse(Away.tryAway(tried = true, homeProblem = Problem.UNREACHABLE, onUsual = true, online = true, known = true))
        // Never on the usual network, also not on a metered one.
        assertFalse(Away.tryAway(tried = false, homeProblem = null, onUsual = true, online = true, known = true))
        // Without a network or an away port.
        assertFalse(Away.tryAway(tried = false, homeProblem = null, onUsual = false, online = false, known = true))
        assertFalse(Away.tryAway(tried = true, homeProblem = Problem.UNREACHABLE, onUsual = false, online = true, known = false))
    }

    @Test
    fun keepsTheAwayPortOnlyWithAProofOfThePhonesKey() {
        val key = "00".repeat(31) + "01"
        val address = "home.example.org:9444"
        // As the hub makes it (awayProof in backend/internal/hub/away.go).
        val proof = "6152ba2dac2109aa5de5e2cf6d1638327b245c13356e8689ad4c3d2719954acf"
        assertEquals(address to pin, Away.fromAnswer(address, pin, proof, key, onUsual = false))
        // Without a right proof, the usual network forgets it; elsewhere nothing changes.
        assertEquals("" to "", Away.fromAnswer(address, pin, proof, "00".repeat(32), onUsual = true))
        assertNull(Away.fromAnswer(address, pin, proof, "00".repeat(32), onUsual = false))
        assertEquals("" to "", Away.fromAnswer("", "", "", key, onUsual = true))
        assertNull(Away.fromAnswer("", "", "", key, onUsual = false))
        // Not an address or not a pin, even with a proof.
        assertNull(Away.fromAnswer("https://$address", pin, proof, key, onUsual = false))
        assertNull(Away.fromAnswer(address, "pin=", proof, key, onUsual = false))
    }
}
