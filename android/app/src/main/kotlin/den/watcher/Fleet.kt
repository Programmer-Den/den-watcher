package den.watcher

import android.content.Context
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL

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
)

/**
 * Reads the hub's devices and their usage now for the Devices tab, with
 * the same requests as the hub's page, GET /api/devices and GET
 * /api/devices/metrics, which need no password. Only on the home network,
 * where the hub answers, and only while the tab is open.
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

    /** The hub's devices with their usage now, or null when the hub did not answer. */
    fun read(address: String): List<FleetDevice>? = reader(address)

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

    private fun get(url: String): String {
        val connection = URL(url).openConnection() as HttpURLConnection
        try {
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
     * call it unreachable and has its usage.
     */
    fun parse(devices: JSONObject, metrics: JSONObject): List<FleetDevice> {
        val list = devices.optJSONArray("devices") ?: JSONArray()
        return (0 until list.length()).mapNotNull { i ->
            val device = list.optJSONObject(i) ?: return@mapNotNull null
            val id = device.optString("id").ifEmpty { return@mapNotNull null }
            val usage = metrics.optJSONObject(id)
            val temperatures = usage?.optJSONArray("temperatures")
            FleetDevice(
                id = id,
                name = device.optString("name").ifEmpty { id },
                kind = device.optString("kind", "server"),
                answering = !device.optBoolean("unreachable") && usage != null,
                alerts = device.optJSONArray("alerts")?.length() ?: 0,
                cpuPercent = usage?.optJSONObject("cpu")?.number("usagePercent")
                    ?.takeIf { usage.optJSONObject("cpu")?.optInt("cores", 0) != 0 },
                memoryPercent = usage?.optJSONObject("memory")?.let { memory ->
                    memory.number("usedPercent")?.takeIf { memory.optLong("totalBytes") > 0 }
                },
                celsius = temperatures?.let { t -> (0 until t.length()).mapNotNull { t.optJSONObject(it)?.number("celsius") }.maxOrNull() },
                batteryPercent = usage?.optJSONObject("battery")?.number("percent"),
            )
        }
    }

    private fun JSONObject.number(name: String): Double? = if (has(name) && !isNull(name)) optDouble(name).takeIf { !it.isNaN() } else null
}
