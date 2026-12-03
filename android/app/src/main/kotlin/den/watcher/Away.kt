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
     * after a failure on another network than a usual one (onUsual false),
     * where the hub's address does not answer or another device answers at
     * it, and without a try, when the phone has a network (online). Never on
     * a usual network, also not on a metered one: the hub's address should
     * answer there, so why it did not is shown instead.
     */
    fun tryAway(tried: Boolean, homeProblem: Problem?, onUsual: Boolean, online: Boolean, known: Boolean): Boolean = when {
        !known -> false
        onUsual -> false
        tried -> homeProblem != null
        else -> online
    }

    /**
     * What the app keeps of the away port told in a push answer as address,
     * pin and proof, proven with the phone's key: the new address and pin
     * when the proof is right, ("", "") to forget it on a usual network
     * (onUsual) when the answer tells none or the key does not prove it, as
     * after the hub lost its database, and null to keep what it has, as
     * elsewhere another device may answer at the hub's address.
     */
    fun fromAnswer(address: String, pin: String, proof: String, key: String, onUsual: Boolean): Pair<String, String>? = when {
        address.isNotEmpty() && pushUrl(address) != null && isPin(pin) && Release.provesAway(key, address, pin, proof) -> address to pin
        onUsual -> "" to ""
        else -> null
    }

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
