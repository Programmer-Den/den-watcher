package den.watcher

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ReleaseTest {
    // The same key and proof as in the hub's TestReleaseProofMatchesTheApp.
    private val key = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
    private val proof = "8631e5128a994884b4c4b87819685519a205cbe96828ac878a5662eb799b1660"

    @Test
    fun provesAPushAsTheHubChecksIt() {
        // The same as in the hub's TestPushProofMatchesTheApp.
        val body = "{\"now\":1}".toByteArray(Charsets.UTF_8)
        assertEquals(
            "1700000000000 f8b42ac3972138c8d2e576db9aef3c81d1b2db76352f8aef234c26f4a4f7b4e9",
            Release.pushProof(key, 1_700_000_000_000, body),
        )
        assertEquals("", Release.pushProof("", 1_700_000_000_000, body))
    }

    @Test
    fun takesTheHubsProof() {
        assertTrue(Release.proves(key, 1_700_000_000, 600, proof))
    }

    @Test
    fun refusesAProofOfAnotherPushTimeOrKey() {
        assertFalse(Release.proves(key, 1_700_000_001, 600, proof))
        assertFalse(Release.proves(key, 1_700_000_000, 601, proof))
        assertFalse(Release.proves(key.replaceFirst('0', '1'), 1_700_000_000, 600, proof))
        assertFalse(Release.proves(key, 1_700_000_000, 600, "zz" + proof.drop(2)))
        assertFalse(Release.proves(key, 1_700_000_000, 600, ""))
    }

    @Test
    fun provesNothingWithoutAKey() {
        assertFalse(Release.proves("", 1_700_000_000, 600, proof))
        assertFalse(Release.isKey(key.uppercase()))
        assertTrue(Release.isKey(key))
    }

    @Test
    fun provesTheAwayPortWithThePhonesKey() {
        // The same proof the hub makes (awayProof in backend/internal/hub/away.go).
        val key = "00".repeat(31) + "01"
        val proof = "1f55ff2b4564520f89c1ce7404371ed99c664b782ed58e3b7dca32d3a47a5532"
        assertTrue(Release.provesAway(key, "home.example.org:9444", "pin=", proof))
        assertFalse(Release.provesAway(key, "other.example.org:9444", "pin=", proof))
        assertFalse(Release.provesAway(key, "home.example.org:9444", "other=", proof))
        assertFalse(Release.provesAway("00".repeat(32), "home.example.org:9444", "pin=", proof))
        assertFalse(Release.provesAway("", "home.example.org:9444", "pin=", proof))
        assertFalse(Release.provesAway(key, "home.example.org:9444", "pin=", "zz"))
    }
}
