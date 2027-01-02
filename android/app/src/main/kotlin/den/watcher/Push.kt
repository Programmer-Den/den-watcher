package den.watcher

import org.json.JSONArray
import org.json.JSONObject

/** The averages of one minute, starting at time, in Unix seconds on the phone's clock. */
data class Minute(val time: Long, val values: Map<String, Double>)

/** The body of a push to the hub, and how much one may hold. */
object Push {
    /** The most minutes one push may hold, as many as the hub takes. */
    const val MAX_MINUTES = 120

    /** The most values one push may hold in all, as many as the hub takes. */
    const val MAX_VALUES = 10_000

    /** The most scans of the networks nearby one push may hold, as many as the hub takes. */
    const val MAX_SCANS = 30

    /** The most uses of apps and unlocks one push may hold, as many as the hub takes. */
    const val MAX_USES = 500

    /** The most connections to a Wi-Fi one push may hold, as many as the hub takes. */
    const val MAX_CONNECTIONS = 500

    /** The most points of the location route one push may hold, as many as the hub takes. */
    const val MAX_ROUTE = 500

    /** The header the pairing code is sent in, as a hub sends it to a device. */
    const val CODE_HEADER = "Den-Watcher-Pairing-Code"

    /**
     * The header's name up to 4.0.0, which hubs from then still read, so the
     * code goes under both names until a later release drops the old one.
     */
    const val OLD_CODE_HEADER = "Usage-Control-Pairing-Code"

    /**
     * The first of the minutes, oldest first, that fit in one push: at most
     * MAX_MINUTES, and MAX_VALUES values in all, but always the first one.
     */
    fun fit(minutes: List<Minute>): List<Minute> {
        var values = 0
        var count = 0
        for (minute in minutes.take(MAX_MINUTES)) {
            values += minute.values.size
            if (count > 0 && values > MAX_VALUES) {
                break
            }
            count++
        }
        return minutes.take(count)
    }

    /**
     * How the extras among the minutes are described, by the name the
     * history keeps them under, so the hub can draw them also when it has
     * not had a reading with them yet.
     */
    fun describe(minutes: List<Minute>): Map<String, JSONObject> =
        (Health.descriptions() + Signal.descriptions() + Internet.descriptions() + Bluetooth.descriptions() + Steps.descriptions()).filterKeys { metric -> minutes.any { metric in it.values } }

    /**
     * The body of a push sent at now, with the newest reading when there is
     * one, the scans of the networks nearby, the uses of apps, the
     * connections to a Wi-Fi and the points of the location route, asking
     * for the phone's key when needKey is set. surveySince is when the survey
     * that runs began, whose scans the hub may use for its coverage map, or 0.
     */
    fun body(
        now: Long,
        snapshot: JSONObject?,
        minutes: List<Minute>,
        needKey: Boolean = false,
        scans: List<JSONObject> = emptyList(),
        uses: List<JSONObject> = emptyList(),
        connections: List<JSONObject> = emptyList(),
        route: List<JSONObject> = emptyList(),
        surveySince: Long = 0,
    ): JSONObject = JSONObject().apply {
        put("now", now)
        if (needKey) put("needKey", true)
        if (scans.isNotEmpty()) put("wifi", JSONArray().apply { scans.forEach { put(it) } })
        if (surveySince > 0) put("surveySince", surveySince)
        if (uses.isNotEmpty()) put("uses", JSONArray().apply { uses.forEach { put(it) } })
        if (connections.isNotEmpty()) put("connections", JSONArray().apply { connections.forEach { put(it) } })
        if (route.isNotEmpty()) put("route", JSONArray().apply { route.forEach { put(it) } })
        snapshot?.let { put("snapshot", it) }
        describe(minutes).takeIf { it.isNotEmpty() }?.let { extras ->
            put("extras", JSONObject().apply { extras.toSortedMap().forEach { (metric, info) -> put(metric, info) } })
        }
        put(
            "minutes",
            JSONArray().apply {
                for (minute in minutes) {
                    val values = JSONObject()
                    for ((metric, value) in minute.values.toSortedMap()) {
                        values.put(metric, value)
                    }
                    put(JSONObject().put("time", minute.time).put("values", values))
                }
            },
        )
    }
}
