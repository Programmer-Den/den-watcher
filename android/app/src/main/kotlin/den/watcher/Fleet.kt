package den.watcher

import android.content.Context
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import javax.net.ssl.HttpsURLConnection

/**
 * One device of the hub, as the Devices tab lists it: whether it answers
 * now, how many alerts last, and its usage now, null for what it does not
 * tell.
 */
data class FleetDevice(
    val id: String,
    val name: String,
    /** server, pc or phone, as the hub names the kinds. */
    val kind: String,
    val answering: Boolean,
    val alerts: Int,
    val cpuPercent: Double?,
    val memoryPercent: Double?,
    /** The hottest of its temperatures. */
    val celsius: Double?,
    val batteryPercent: Double?,
    /** Whether it is a router that answers, but that the hub cannot log in to. */
    val loginRefused: Boolean = false,
)

/**
 * Reads the hub's devices and their usage now for the Devices tab, with
 * the same requests as the hub's page, GET /api/devices and GET
 * /api/devices/metrics, which need no password, on the home network, where
 * the hub answers; away from home, what the hub's remote status page shows
 * of them, from its away port (see readAway). Only while the tab is open.
 */
object Fleet {
    private const val TIMEOUT_MILLIS = 5_000

    /** The longest answer read; a hub with many devices answers some tens of kilobytes. */
    private const val MAX_ANSWER_BYTES = 4 * 1024 * 1024

    /**
     * Whether the hub can be asked now: on the network the hub was first
     * reached on, or one the user said is home too, or the hub on this
     * device itself, as in the hub app. Before the hub was first reached,
     * no network is known yet, so the phone counts as at home.
     */
    fun reachable(context: Context): Boolean = atHome(context)

    /** Whether the phone is where the hub answers, as reachable tells; the screenshots set another. */
    var atHome: (Context) -> Boolean = ::onHomeNetwork

    /** Asks the hub, as read does; the screenshots set another. */
    var reader: (String) -> List<FleetDevice>? = ::fetch

    private fun onHomeNetwork(context: Context): Boolean {
        val settings = Settings(context)
        val usual = settings.usualNetworks
        return home(settings.hubAddress, usual) { Networks.current(context) }
    }

    /**
     * Whether the hub at address can be asked on the network [current]
     * returns, with the usual networks the hub was reached on: always for the
     * hub on this device, and while none are known yet, as right after
     * pairing; never without a hub.
     */
    fun home(address: String, usual: Set<String>, current: () -> String?): Boolean = when {
        HubAddress.pageUrl(address) == null -> false
        HubAddress.onThisDevice(address) || usual.isEmpty() -> true
        else -> current()?.let { it in usual } ?: false
    }

    /** Asks the hub's away port, as readAway does; the screenshots set another. */
    var awayReader: (Settings) -> List<FleetDevice>? = ::fetchAway

    /**
     * Whether the Devices tab can show the hub's devices now: at home, or
     * away once the hub told the phone its away port.
     */
    fun available(context: Context): Boolean = reachable(context) || Settings(context).sendsFromAway

    /** The hub's devices with their usage now, or null when the hub did not answer. */
    fun read(address: String): List<FleetDevice>? = reader(address)

    /**
     * The hub's devices as its remote status page shows them, whether each
     * answers and its alerts but not its usage, from the away port over the
     * internet with the phone's key, trusting only the hub's certificate
     * (see Away); null when the port did not answer or the app knows none.
     */
    fun readAway(settings: Settings): List<FleetDevice>? = awayReader(settings)

    private fun fetchAway(settings: Settings): List<FleetDevice>? {
        val url = Away.statusUrl(settings.awayAddress)?.takeIf { settings.sendsFromAway } ?: return null
        return try {
            parseAway(JSONObject(get(url, settings)))
        } catch (_: IOException) {
            null
        } catch (_: org.json.JSONException) {
            null
        }
    }

    private fun fetch(address: String): List<FleetDevice>? {
        val page = HubAddress.pageUrl(address) ?: return null
        return try {
            parse(JSONObject(get(page + "api/devices")), JSONObject(get(page + "api/devices/metrics")))
        } catch (_: IOException) {
            null
        } catch (_: org.json.JSONException) {
            null
        }
    }

    /** GETs url, or with away the away port's url, with the pin, pairing code and key it needs. */
    private fun get(url: String, away: Settings? = null): String {
        val connection = URL(url).openConnection() as HttpURLConnection
        try {
            if (away != null) {
                if (connection !is HttpsURLConnection) {
                    throw IOException("the away port takes only HTTPS")
                }
                connection.sslSocketFactory = Away.socketFactory(away.awayPin)
                connection.hostnameVerifier = Away.hostnameVerifier(away.awayPin)
                connection.setRequestProperty(Push.CODE_HEADER, away.code)
                connection.setRequestProperty(Hub.KEY_HEADER, away.hubKey)
            }
            connection.connectTimeout = TIMEOUT_MILLIS
            connection.readTimeout = TIMEOUT_MILLIS
            connection.instanceFollowRedirects = false
            if (connection.responseCode != HttpURLConnection.HTTP_OK) {
                throw IOException("HTTP ${connection.responseCode}")
            }
            val bytes = connection.inputStream.use { it.readNBytesCompat(MAX_ANSWER_BYTES + 1) }
            if (bytes.size > MAX_ANSWER_BYTES) {
                throw IOException("answer too long")
            }
            return String(bytes, Charsets.UTF_8)
        } finally {
            connection.disconnect()
        }
    }

    /** Reads up to limit bytes, as InputStream.readNBytes is only on Android 13 and later. */
    private fun java.io.InputStream.readNBytesCompat(limit: Int): ByteArray {
        val out = java.io.ByteArrayOutputStream()
        val buffer = ByteArray(8192)
        while (out.size() < limit) {
            val read = read(buffer, 0, minOf(buffer.size, limit - out.size()))
            if (read < 0) break
            out.write(buffer, 0, read)
        }
        return out.toByteArray()
    }

    /**
     * The devices of GET /api/devices, in its order, with their usage from
     * GET /api/devices/metrics: a device answers when the hub does not
     * call it unreachable and has its usage, or cannot log in to it.
     */
    fun parse(devices: JSONObject, metrics: JSONObject): List<FleetDevice> {
        val list = devices.optJSONArray("devices") ?: JSONArray()
        return (0 until list.length()).mapNotNull { i ->
            val device = list.optJSONObject(i) ?: return@mapNotNull null
            val id = device.optString("id").ifEmpty { return@mapNotNull null }
            val usage = metrics.optJSONObject(id)
            val loginRefused = device.optBoolean("loginRefused")
            val temperatures = usage?.optJSONArray("temperatures")
            FleetDevice(
                id = id,
                name = device.optString("name").ifEmpty { id },
                kind = device.optString("kind", "server"),
                answering = !device.optBoolean("unreachable") && (usage != null || loginRefused),
                alerts = device.optJSONArray("alerts")?.length() ?: 0,
                cpuPercent = usage?.optJSONObject("cpu")?.number("usagePercent")
                    ?.takeIf { usage.optJSONObject("cpu")?.optInt("cores", 0) != 0 },
                memoryPercent = usage?.optJSONObject("memory")?.let { memory ->
                    memory.number("usedPercent")?.takeIf { memory.optLong("totalBytes") > 0 }
                },
                celsius = temperatures?.let { t -> (0 until t.length()).mapNotNull { t.optJSONObject(it)?.number("celsius") }.maxOrNull() },
                batteryPercent = usage?.optJSONObject("battery")?.number("percent"),
                loginRefused = loginRefused,
            )
        }
    }

    /**
     * The devices of GET /api/away/status, in its order: online answers,
     * offline is a server that does not, an outage, and off a PC or phone
     * that does not, just not in use; the kind stands for that, as the tab
     * tells them apart by it.
     */
    fun parseAway(status: JSONObject): List<FleetDevice> {
        val list = status.optJSONArray("devices") ?: JSONArray()
        return (0 until list.length()).mapNotNull { i ->
            val device = list.optJSONObject(i) ?: return@mapNotNull null
            val name = device.optString("name").ifEmpty { return@mapNotNull null }
            val state = device.optString("state")
            FleetDevice(
                id = i.toString(),
                name = name,
                kind = if (state == "off") "pc" else "server",
                answering = state == "online",
                alerts = device.optInt("alerts").coerceAtLeast(0),
                cpuPercent = null,
                memoryPercent = null,
                celsius = null,
                batteryPercent = null,
            )
        }
    }

    private fun JSONObject.number(name: String): Double? = if (has(name) && !isNull(name)) optDouble(name).takeIf { !it.isNaN() } else null
}
