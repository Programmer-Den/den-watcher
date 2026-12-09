package den.watcher

import java.net.URI
import java.net.URISyntaxException
import java.security.MessageDigest
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import java.util.Base64
import javax.net.ssl.HostnameVerifier
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLSocketFactory
import javax.net.ssl.X509TrustManager

/**
 * Sending to the hub's away port: over the internet, with HTTPS, while the
 * hub's address at home does not answer. The hub tells the port and the key
 * its certificate has with its answers at home (see Release.provesAway), and
 * the app trusts only a certificate with that key, so no certificate
 * authority and no other server at the address can stand in for the hub.
 */
object Away {
    /** How long after a push over the internet the next one is sent: the usage waits on the phone meanwhile. */
    const val EVERY_SECONDS = 60 * 60L

    /**
     * How long after a push over the internet that failed it is tried again;
     * twice as long after each failure in a row, up to EVERY_SECONDS.
     */
    const val RETRY_SECONDS = 5 * 60L

    /** Returns https://host:port/api/phone/minutes for the away port's host:port, or null for anything else. */
    fun pushUrl(address: String): String? {
        if (address.isEmpty() || address.any { it.isWhitespace() || it in "/?#@" }) {
            return null
        }
        val uri = try {
            URI("https://$address")
        } catch (_: URISyntaxException) {
            return null
        }
        if (uri.host == null || uri.port !in 1..65535) {
            return null
        }
        return "https://$address${HubAddress.PUSH_PATH}"
    }

    /** Where the away port at host:port tells a phone or PC the hub has how the hub's devices are, as pushUrl takes it. */
    const val STATUS_PATH = "/api/away/status"

    /** Returns https://host:port/api/away/status for the away port's host:port, or null for anything else. */
    fun statusUrl(address: String): String? = pushUrl(address)?.removeSuffix(HubAddress.PUSH_PATH)?.plus(STATUS_PATH)

    /**
     * Whether a push over the internet is due at now, Unix seconds, when the
     * next was planned for nextAt; also when the clock was set back before
     * it was planned.
     */
    fun due(nextAt: Long, now: Long): Boolean = now >= nextAt || nextAt - now > EVERY_SECONDS

    /** When to push over the internet next, after one at now that came after failures failed ones in a row (0 when it was taken). */
    fun next(failures: Int, now: Long): Long =
        now + if (failures == 0) EVERY_SECONDS else minOf(RETRY_SECONDS shl minOf(failures - 1, 10), EVERY_SECONDS)

    /**
     * Whether to send to the away port after the hub's address was tried
     * with homeProblem (null when the hub took the push), or was not tried
     * at all (tried false), as on mobile data or while it waits (see
     * Hub.waits). Only when the app knows the away port (known), and then:
     * when the hub's address does not answer, also on a network that looks
     * like a usual one (onUsual), as another router may use the same
     * addresses as the one at home; after another failure only elsewhere,
     * where another device may answer at the hub's address; and without a
     * try, when the phone has a network (online) and it is not a usual one,
     * where the hub's address should be tried instead.
     */
    fun tryAway(tried: Boolean, homeProblem: Problem?, onUsual: Boolean, online: Boolean, known: Boolean): Boolean = when {
        !known -> false
        tried -> homeProblem == Problem.UNREACHABLE || homeProblem != null && !onUsual
        else -> online && !onUsual
    }

    /**
     * What the app keeps of the away port told in a push answer as address,
     * pin and proof: the new address and pin when the phone's key proves
     * them, ("", "") to forget it when the key proves the hub has none, and
     * null to keep what it has, as for an answer without a right proof:
     * another device may answer at the hub's address.
     */
    fun fromAnswer(address: String, pin: String, proof: String, key: String): Pair<String, String>? = when {
        !Release.provesAway(key, address, pin, proof) -> null
        address.isEmpty() && pin.isEmpty() -> "" to ""
        pushUrl(address) != null && isPin(pin) -> address to pin
        else -> null
    }

    /**
     * The problem the app shows after the hub's address failed with
     * homeProblem and the away port last said awayProblem (null when it
     * took the push): on a network that looks like home (onUsual), why the
     * hub's address did not answer, as the hub may be down; elsewhere what
     * the away port said, as the hub's address is not expected to answer.
     */
    fun shown(homeProblem: Problem?, awayProblem: Problem?, onUsual: Boolean): Problem? =
        if (onUsual && homeProblem != null) homeProblem else awayProblem

    /** Whether pin is a pin as the hub tells it: the SHA-256 of a public key in Base64. */
    fun isPin(pin: String): Boolean = runCatching { Base64.getDecoder().decode(pin).size == 32 }.getOrDefault(false)

    /** Whether the certificate has the public key pin is the SHA-256 of. */
    fun matches(certificate: X509Certificate, pin: String): Boolean {
        val want = runCatching { Base64.getDecoder().decode(pin) }.getOrNull() ?: return false
        val have = MessageDigest.getInstance("SHA-256").digest(certificate.publicKey.encoded)
        return want.size == 32 && MessageDigest.isEqual(have, want)
    }

    /** The pin socketFactory and hostnameVerifier were last made for, and what they made, so they are not made anew for every push. */
    private var pinned: Triple<String, SSLSocketFactory, HostnameVerifier>? = null

    /** Connections that trust only a certificate with the key pin is the SHA-256 of. */
    fun socketFactory(pin: String): SSLSocketFactory = forPin(pin).second

    /**
     * Checks the name the same way: by the key of the certificate the
     * connection got, as the hub's own certificate names no host. The
     * trust manager refused any other already; this checks once more.
     */
    fun hostnameVerifier(pin: String): HostnameVerifier = forPin(pin).third

    @Synchronized
    private fun forPin(pin: String): Triple<String, SSLSocketFactory, HostnameVerifier> {
        pinned?.takeIf { it.first == pin }?.let { return it }
        val context = SSLContext.getInstance("TLS")
        context.init(null, arrayOf(PinnedTrust(pin)), null)
        val verifier = HostnameVerifier { _, session ->
            val certificate = runCatching { session.peerCertificates.firstOrNull() }.getOrNull()
            certificate is X509Certificate && matches(certificate, pin)
        }
        return Triple(pin, context.socketFactory, verifier).also { pinned = it }
    }

    private class PinnedTrust(private val pin: String) : X509TrustManager {
        override fun checkClientTrusted(chain: Array<out X509Certificate>?, authType: String?) {
            throw CertificateException("the app takes no clients")
        }

        override fun checkServerTrusted(chain: Array<out X509Certificate>?, authType: String?) {
            val leaf = chain?.firstOrNull() ?: throw CertificateException("no certificate")
            if (!matches(leaf, pin)) {
                throw CertificateException("not the hub's certificate")
            }
        }

        override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
    }
}
