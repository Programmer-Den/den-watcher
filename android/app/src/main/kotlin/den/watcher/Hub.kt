package den.watcher

import org.json.JSONObject
import java.io.IOException
import java.net.HttpURLConnection
import java.net.InetSocketAddress
import java.net.Socket
import java.net.URL
import java.security.cert.CertificateException
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLHandshakeException

/** Sends the phone's usage to the hub. */
object Hub {
    private const val TIMEOUT_MILLIS = 10_000

    /** How long answers waits for a connection. */
    private const val PROBE_MILLIS = 3_000

    /** The away port's answer to an address that sent too many pushes in a minute. */
    private const val HTTP_TOO_MANY_REQUESTS = 429

    /** Carries the phone's key on a push to the away port. */
    const val KEY_HEADER = "Den-Watcher-Phone-Key"

    /** The header a push at home carries its proof in, made with the phone's key (see Release.pushProof). */
    const val PROOF_HEADER = "Den-Watcher-Phone-Proof"

    /** With the answer 403, "stale" for a right proof too far off the hub's clock, or sent before. */
    private const val PROBLEM_HEADER = "Den-Watcher-Pairing"

    /** How far the hub's clock is ahead of the phone's, in milliseconds, once it refused a proof as stale. */
    @Volatile
    private var proofSkew = 0L

    /**
     * How long the phone waits before it tries the hub again on a network
     * where it did not answer and that is not a usual one, such as a Wi-Fi
     * at work: each try there can keep the phone awake for TIMEOUT_MILLIS.
     */
    const val RETRY_ELSEWHERE_SECONDS = 5 * 60L

    /** The longest answer read; the hub's is a few hundred bytes. */
    private const val MAX_ANSWER_BYTES = 64 * 1024

    /**
     * The hub's answer to a push: the phone's time of the newest minute it
     * has, for how many more seconds the phone may change its hub or stop
     * recording (0 when it may not) with the hub's proof of that, the
     * phone's key when the push asked for it, and the phone's time of the
     * newest scan of the networks nearby it has (0 for a hub that takes
     * none), the largest number of the uses of apps it has, of the
     * connections to a Wi-Fi it has and of the points of the location route
     * it has (each 0 for a hub that takes none), and the hub's away port
     * with the pin of its certificate and their proof (empty while it has
     * none; see Away).
     */
    sealed interface Answer {
        data class Taken(
            val after: Long,
            val releaseSeconds: Long = 0,
            val releaseProof: String = "",
            val key: String = "",
            val wifiAfter: Long = 0,
            val usesAfter: Long = 0,
            val connectionsAfter: Long = 0,
            val routeAfter: Long = 0,
            val away: String = "",
            val awayPin: String = "",
            val awayProof: String = "",
            val alerts: List<HubAlert>? = null,
        ) : Answer
        data class Failed(val problem: Problem) : Answer
    }

    /**
     * Whether network is one the phone must not send to the hub's address
     * on: a network other than the usual ones, once the first is known. On
     * a café's or hotel's Wi-Fi another device may have the hub's address and
     * would get the phone's route and use, so the app only checks whether
     * something answers there (see answers) until the user says it is theirs.
     */
    fun strange(network: String?, usual: Set<String>): Boolean = network != null && usual.isNotEmpty() && network !in usual

    /**
     * Whether something takes a connection at the hub's address url, without
     * sending it anything, so a stranger's device learns nothing.
     */
    fun answers(url: String): Boolean = try {
        val target = URL(url)
        val port = if (target.port == -1) target.defaultPort else target.port
        Socket().use { it.connect(InetSocketAddress(target.host, port), PROBE_MILLIS) }
        true
    } catch (_: IOException) {
        false
    } catch (_: IllegalArgumentException) {
        false
    }

    /** The hub's address on the network, as Settings keeps where the hub did not answer. */
    fun place(address: String, network: String): String = "$address on $network"

    /**
     * Whether to leave out trying the hub at address now, Unix seconds, on
     * network (null when it has none): when it is not one of the usual ones
     * and the hub did not answer there within RETRY_ELSEWHERE_SECONDS, as
     * unreachable tells. On a usual network, before the first one is known
     * and on another network or address, the phone tries at once.
     */
    fun waits(address: String, network: String?, usual: Set<String>, unreachable: Pair<String, Long>?, now: Long): Boolean {
        if (network == null || usual.isEmpty() || network in usual || unreachable == null) {
            return false
        }
        val (place, at) = unreachable
        return place == place(address, network) && now - at in 0 until RETRY_ELSEWHERE_SECONDS
    }

    /**
     * Sends body to url with the phone's pairing code. To the away port,
     * with a pin, it trusts only the certificate with that key and sends the
     * phone's key too, which the hub asks for there. At home, it proves the
     * push with proofKey, and once more with the hub's time when the hub
     * says the proof is too far off its clock.
     */
    fun push(
        url: String,
        code: String,
        body: JSONObject,
        pin: String = "",
        key: String = "",
        proofKey: String = "",
        again: Boolean = false,
    ): Answer {
        val connection = try {
            URL(url).openConnection() as HttpURLConnection
        } catch (_: IOException) {
            return Answer.Failed(Problem.NO_ADDRESS)
        }
        if (pin.isNotEmpty()) {
            if (connection !is HttpsURLConnection) {
                connection.disconnect()
                return Answer.Failed(Problem.NO_ADDRESS)
            }
            connection.sslSocketFactory = Away.socketFactory(pin)
            connection.hostnameVerifier = Away.hostnameVerifier(pin)
            connection.setRequestProperty(KEY_HEADER, key)
        }
        return try {
            connection.requestMethod = "POST"
            connection.connectTimeout = TIMEOUT_MILLIS
            connection.readTimeout = TIMEOUT_MILLIS
            connection.doOutput = true
            connection.setRequestProperty("Content-Type", "application/json")
            connection.setRequestProperty(Push.CODE_HEADER, code)
            connection.setRequestProperty(Push.OLD_CODE_HEADER, code)
            val bytes = body.toString().toByteArray(Charsets.UTF_8)
            // At home, where the code crosses the network in clear; the away port has the key itself.
            if (pin.isEmpty()) {
                Release.pushProof(proofKey, System.currentTimeMillis() + proofSkew, bytes).takeIf { it.isNotEmpty() }?.let {
                    connection.setRequestProperty(PROOF_HEADER, it)
                }
            }
            connection.outputStream.use { it.write(bytes) }
            when (connection.responseCode) {
                HttpURLConnection.HTTP_OK -> {
                    val answer = connection.inputStream.use { readAtMost(it, MAX_ANSWER_BYTES) }.toString(Charsets.UTF_8)
                    val json = JSONObject(answer)
                    Answer.Taken(
                        json.getLong("after"),
                        if (json.optBoolean("release")) json.optLong("releaseSeconds") else 0,
                        json.optString("releaseProof"),
                        json.optString("key"),
                        json.optLong("wifiAfter"),
                        json.optLong("usesAfter"),
                        json.optLong("connectionsAfter"),
                        json.optLong("routeAfter"),
                        json.optString("away"),
                        json.optString("awayPin"),
                        json.optString("awayProof"),
                        AlertNotice.parse(json),
                    )
                }
                HttpURLConnection.HTTP_FORBIDDEN ->
                    if (!again && pin.isEmpty() && connection.getHeaderField(PROBLEM_HEADER) == "stale" && connection.date > 0) {
                        proofSkew = connection.date - System.currentTimeMillis()
                        push(url, code, body, proofKey = proofKey, again = true)
                    } else {
                        Answer.Failed(Problem.NOT_ADDED)
                    }
                HTTP_TOO_MANY_REQUESTS -> Answer.Failed(Problem.TOO_MANY)
                else -> Answer.Failed(Problem.REFUSED)
            }
        } catch (e: SSLHandshakeException) {
            // With a pin, a certificate without the hub's key; any other
            // failed handshake, as a connection closed or reset, did not get
            // through.
            Answer.Failed(if (pin.isNotEmpty() && refusedCertificate(e)) Problem.AWAY_CERTIFICATE else Problem.UNREACHABLE)
        } catch (_: IOException) {
            Answer.Failed(Problem.UNREACHABLE)
        } catch (_: org.json.JSONException) {
            Answer.Failed(Problem.REFUSED)
        } finally {
            connection.disconnect()
        }
    }

    /** Whether the handshake failed as the certificate was refused, by Away's trust manager. */
    private fun refusedCertificate(e: Throwable): Boolean =
        generateSequence<Throwable>(e) { it.cause }.take(10).any { it is CertificateException }

    /** The bytes of input, or an IOException when it holds more than limit. */
    private fun readAtMost(input: java.io.InputStream, limit: Int): ByteArray {
        val out = java.io.ByteArrayOutputStream()
        val buffer = ByteArray(8 * 1024)
        while (true) {
            val read = input.read(buffer)
            if (read < 0) {
                return out.toByteArray()
            }
            if (out.size() + read > limit) {
                throw IOException("the answer is longer than $limit bytes")
            }
            out.write(buffer, 0, read)
        }
    }
}
