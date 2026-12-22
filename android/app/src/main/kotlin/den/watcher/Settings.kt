package den.watcher

import android.content.Context
import org.json.JSONObject

/** What the app keeps between starts: its pairing code, the hub's address and how the last push went. */
class Settings(context: Context) {
    private val prefs = context.getSharedPreferences("settings", Context.MODE_PRIVATE)

    /**
     * The phone's pairing code, made the first time it is asked for. Every
     * Settings shares one lock for it, so the screen and the recorder never
     * make two codes at once.
     */
    val code: String
        get() {
            synchronized(codeLock) {
                val kept = prefs.getString(CODE, null)
                if (kept != null && PairingCode.isValid(kept)) {
                    return kept
                }
                val code = PairingCode.generate()
                prefs.edit().putString(CODE, code).apply()
                return code
            }
        }

    /** The hub's address as host:port, as scanned from its page; empty until it is. */
    var hubAddress: String
        get() = prefs.getString(HUB_ADDRESS, "") ?: ""
        set(value) = prefs.edit().putString(HUB_ADDRESS, value.trim()).apply()

    /**
     * Takes the address of the hub to send to from now on. Another hub than
     * the one before is locked once it takes a push; until then the address
     * can change again, as when the phone was not added, and the network
     * that hub is first reached on is the usual one. The caller holds
     * Recorder.hubLock, so a push that is taking the old hub's answer
     * finishes first.
     */
    fun changeHub(address: String) {
        if (address != hubAddress) {
            paired = false
            releasedUntil = 0
            releasedAt = 0
            hubKey = ""
            usualNetworks = emptySet()
            otherNetwork = null
            awayAddress = ""
            awayPin = ""
            nextAway = 0
            awayFailures = 0
            awayProblem = null
            alertsTold = emptySet()
        }
        hubAddress = address
    }

    /**
     * Whether the hub at hubAddress took a push. From then on the app keeps
     * the hub's address and recording locked until the hub allows a change,
     * so whoever has the phone cannot move it to another hub or stop it.
     */
    var paired: Boolean
        get() = prefs.getBoolean(PAIRED, false)
        set(value) = prefs.edit().putBoolean(PAIRED, value).apply()

    /**
     * The phone's key, in hex, that the hub at hubAddress gave it with its
     * first push and proves an allowed change with (see Release); empty
     * until then. It is never shown, unlike the pairing code.
     */
    var hubKey: String
        get() = prefs.getString(HUB_KEY, "") ?: ""
        set(value) = prefs.edit().putString(HUB_KEY, value).apply()

    /** Until when the hub allows a change, in Unix seconds; 0 when it never did. */
    var releasedUntil: Long
        get() = prefs.getLong(RELEASED_UNTIL, 0)
        set(value) = prefs.edit().putLong(RELEASED_UNTIL, value).apply()

    /**
     * When the push was sent whose answer allowed the change, in Unix seconds;
     * a proof for that push or an earlier one allows nothing again.
     */
    var releasedAt: Long
        get() = prefs.getLong(RELEASED_AT, 0)
        set(value) = prefs.edit().putLong(RELEASED_AT, value).apply()

    /**
     * Whether changing the hub or stopping recording waits for the hub to
     * allow it, at now; also when the clock was set back to before the hub
     * allowed it.
     */
    fun locked(now: Long = System.currentTimeMillis() / 1000): Boolean =
        paired && (now >= releasedUntil || now < releasedAt)

    /** Whether recording was switched on, so it starts again with the phone. */
    var recording: Boolean
        get() = prefs.getBoolean(RECORDING, false)
        set(value) = prefs.edit().putBoolean(RECORDING, value).apply()

    /** When the hub last took a push, in Unix seconds; 0 when it never did. */
    var lastPush: Long
        get() = prefs.getLong(LAST_PUSH, 0)
        set(value) = prefs.edit().putLong(LAST_PUSH, value).apply()

    /**
     * The hub's away port as host:port, which it is reached at from outside
     * the local network, and the pin of its certificate, as the hub told
     * them with a proof (see Away); empty while it has none.
     */
    var awayAddress: String
        get() = prefs.getString(AWAY_ADDRESS, "") ?: ""
        set(value) = prefs.edit().putString(AWAY_ADDRESS, value).apply()

    var awayPin: String
        get() = prefs.getString(AWAY_PIN, "") ?: ""
        set(value) = prefs.edit().putString(AWAY_PIN, value).apply()

    /** Whether the app sends to the away port while the hub's address does not answer: it knows the port and has the phone's key. */
    val sendsFromAway: Boolean
        get() = Away.pushUrl(awayAddress) != null && awayPin.isNotEmpty() && Release.isKey(hubKey)

    /** Why the last push to the away port failed, or null when it worked or none was tried. */
    var awayProblem: Problem?
        get() = prefs.getString(AWAY_PROBLEM, null)?.let { runCatching { Problem.valueOf(it) }.getOrNull() }
        set(value) = prefs.edit().putString(AWAY_PROBLEM, value?.name).apply()

    /** How many pushes over the internet failed in a row; see Away.next. */
    var awayFailures: Int
        get() = prefs.getInt(AWAY_FAILURES, 0)
        set(value) = prefs.edit().putInt(AWAY_FAILURES, value).apply()

    /** When to push over the internet next, in Unix seconds; see Away.due. */
    var nextAway: Long
        get() = prefs.getLong(NEXT_AWAY, 0)
        set(value) = prefs.edit().putLong(NEXT_AWAY, value).apply()

    /** Why the last push failed, or null when it worked or none was tried. */
    var problem: Problem?
        get() = prefs.getString(PROBLEM, null)?.let { runCatching { Problem.valueOf(it) }.getOrNull() }
        set(value) = prefs.edit().putString(PROBLEM, value?.name).apply()

    /**
     * The networks the hub is usually reached on, as Networks names them: the
     * first one it is reached on, and the ones confirmed in the app since.
     * Emptied when another hub address is saved.
     */
    var usualNetworks: Set<String>
        get() = prefs.getStringSet(USUAL_NETWORKS, null)?.toSet() ?: emptySet()
        set(value) = prefs.edit().putStringSet(USUAL_NETWORKS, value).apply()

    /** The network the hub was last reached on when that was not a usual one, or null. */
    var otherNetwork: String?
        get() = prefs.getString(OTHER_NETWORK, null)
        set(value) = prefs.edit().putString(OTHER_NETWORK, value).apply()

    /**
     * Where the hub last did not answer, as Hub.place names it, and when, in
     * Unix seconds; null after it answered.
     */
    var unreachable: Pair<String, Long>?
        get() {
            val place = prefs.getString(UNREACHABLE_PLACE, null) ?: return null
            return place to prefs.getLong(UNREACHABLE_AT, 0)
        }
        set(value) = prefs.edit().putString(UNREACHABLE_PLACE, value?.first).putLong(UNREACHABLE_AT, value?.second ?: 0).apply()

    /** Which data the app collects, as chosen on its screen; all of it until something is switched off. */
    var dataChoice: DataChoice
        get() = DataChoice(
            system = prefs.getBoolean(COLLECT_SYSTEM, true),
            battery = prefs.getBoolean(COLLECT_BATTERY, true),
            memory = prefs.getBoolean(COLLECT_MEMORY, true),
            storage = prefs.getBoolean(COLLECT_STORAGE, true),
            thermal = prefs.getBoolean(COLLECT_THERMAL, true),
            network = prefs.getBoolean(COLLECT_NETWORK, true),
            traffic = prefs.getBoolean(COLLECT_TRAFFIC, true),
            nearby = prefs.getBoolean(COLLECT_NEARBY, true),
            connected = prefs.getBoolean(COLLECT_CONNECTED, true),
            apps = prefs.getBoolean(COLLECT_APPS, true),
            bluetooth = prefs.getBoolean(COLLECT_BLUETOOTH, true),
            steps = prefs.getBoolean(COLLECT_STEPS, true),
            route = prefs.getBoolean(COLLECT_ROUTE, true),
        )
        set(value) = prefs.edit()
            .putBoolean(COLLECT_SYSTEM, value.system)
            .putBoolean(COLLECT_BATTERY, value.battery)
            .putBoolean(COLLECT_MEMORY, value.memory)
            .putBoolean(COLLECT_STORAGE, value.storage)
            .putBoolean(COLLECT_THERMAL, value.thermal)
            .putBoolean(COLLECT_NETWORK, value.network)
            .putBoolean(COLLECT_TRAFFIC, value.traffic)
            .putBoolean(COLLECT_NEARBY, value.nearby)
            .putBoolean(COLLECT_CONNECTED, value.connected)
            .putBoolean(COLLECT_APPS, value.apps)
            .putBoolean(COLLECT_BLUETOOTH, value.bluetooth)
            .putBoolean(COLLECT_STEPS, value.steps)
            .putBoolean(COLLECT_ROUTE, value.route)
            .apply()

    /**
     * Whether the user asked to save battery: the app then makes no Wi-Fi
     * scans of its own and reads less often while the screen is off. Never
     * locked by the hub, so the user can always spare the battery.
     */
    var saveBattery: Boolean
        get() = prefs.getBoolean(SAVE_BATTERY, false)
        set(value) = prefs.edit().putBoolean(SAVE_BATTERY, value).apply()

    /** Whether the app notifies about the hub's alerts; on until switched off, and never locked by the hub. */
    var alertNotices: Boolean
        get() = prefs.getBoolean(ALERT_NOTICES, true)
        set(value) = prefs.edit().putBoolean(ALERT_NOTICES, value).apply()

    /** The alerts that lasted when the hub last told them, as HubAlert.key, so none is told about twice. */
    var alertsTold: Set<String>
        get() = prefs.getStringSet(ALERTS_TOLD, null)?.toSet() ?: emptySet()
        set(value) = prefs.edit().putStringSet(ALERTS_TOLD, value).apply()

    /**
     * Whether the user switched on active tracking (see Active): a GPS
     * position and a Wi-Fi scan about every minute. Off until then, and
     * never locked by the hub.
     */
    var activeTracking: Boolean
        get() = prefs.getBoolean(ACTIVE_TRACKING, false)
        set(value) = prefs.edit().putBoolean(ACTIVE_TRACKING, value).apply()

    /**
     * For how many minutes active tracking runs once switched on, as the
     * user picked it; 0, the default, for no limit.
     */
    var activeTrackingMinutes: Int
        get() = prefs.getInt(ACTIVE_TRACKING_MINUTES, 0)
        set(value) = prefs.edit().putInt(ACTIVE_TRACKING_MINUTES, value).apply()

    /**
     * When active tracking switches itself off, in Unix milliseconds; 0 while
     * it runs until the user switches it off.
     */
    var activeTrackingUntil: Long
        get() = prefs.getLong(ACTIVE_TRACKING_UNTIL, 0)
        set(value) = prefs.edit().putLong(ACTIVE_TRACKING_UNTIL, value).apply()

    /**
     * Whether active tracking runs by itself while the phone is plugged in,
     * as the battery does not matter then; on until switched off, and never
     * locked by the hub.
     */
    var activeWhileCharging: Boolean
        get() = prefs.getBoolean(ACTIVE_WHILE_CHARGING, true)
        set(value) = prefs.edit().putBoolean(ACTIVE_WHILE_CHARGING, value).apply()

    /**
     * Whether the user switched off tracking: the app then keeps no GPS or
     * other positions and no scans of the Wi-Fi networks nearby, and asks
     * Android for none, while what it kept before stays. Off until switched
     * on, and locked by the hub as the data to collect is.
     */
    var noTracking: Boolean
        get() = prefs.getBoolean(NO_TRACKING, false)
        set(value) = prefs.edit().putBoolean(NO_TRACKING, value).apply()

    /** When the newest scan of the networks nearby that was kept was made, in Unix seconds. */
    var lastScan: Long
        get() = prefs.getLong(LAST_SCAN, 0)
        set(value) = prefs.edit().putLong(LAST_SCAN, value).apply()

    /**
     * When the app last asked Android to scan for the networks nearby, in
     * Unix milliseconds; 0 until it did.
     */
    var lastScanRequest: Long
        get() = prefs.getLong(LAST_SCAN_REQUEST, 0)
        set(value) = prefs.edit().putLong(LAST_SCAN_REQUEST, value).apply()

    /**
     * Up to when Android's usage log was read, in Unix milliseconds: the
     * start of a use still going on then, so it is read again whole; 0 until
     * it was first read.
     */
    var usesReadUntil: Long
        get() = prefs.getLong(USES_READ_UNTIL, 0)
        set(value) = prefs.edit().putLong(USES_READ_UNTIL, value).apply()

    /** The steps counted today, as kept between readings, or null before the first count. */
    var stepCount: StepCount?
        get() = prefs.getString(STEP_COUNT, null)?.split(',')?.mapNotNull { it.toLongOrNull() }
            ?.takeIf { it.size == 3 }?.let { (day, today, counter) -> StepCount(day, today, counter) }
        set(value) = prefs.edit().putString(STEP_COUNT, value?.let { "${it.day},${it.today},${it.counter}" }).apply()

    /**
     * Whether the last two scans kept were made at the same place, as
     * Still.samePlace tells it; null when not known.
     */
    var wifiStill: Boolean?
        get() = if (prefs.contains(WIFI_STILL)) prefs.getBoolean(WIFI_STILL, false) else null
        set(value) = prefs.edit().apply { if (value == null) remove(WIFI_STILL) else putBoolean(WIFI_STILL, value) }.apply()

    /** The access points the last scan kept saw, as Still.place tells them. */
    var lastPlace: Set<String>
        get() = prefs.getStringSet(LAST_PLACE, null)?.toSet() ?: emptySet()
        set(value) = prefs.edit().putStringSet(LAST_PLACE, value).apply()

    /**
     * The step counter's value and the network the phone was on, as
     * Networks names it, when the app last asked for its own scan or a
     * position, which Still measures from; each null when not known.
     */
    var stillAtAsk: Pair<Long?, String?>
        get() = (if (prefs.contains(STEPS_AT_ASK)) prefs.getLong(STEPS_AT_ASK, 0) else null) to prefs.getString(NETWORK_AT_ASK, null)
        set(value) = prefs.edit().apply {
            val (steps, network) = value
            if (steps == null) remove(STEPS_AT_ASK) else putLong(STEPS_AT_ASK, steps)
            putString(NETWORK_AT_ASK, network)
        }.apply()

    /** The point of the location route kept last, which the next one is measured from; null for none. */
    var lastRoutePoint: RoutePoint?
        get() = RoutePoint.parse(prefs.getString(LAST_ROUTE_POINT, null))
        set(value) = prefs.edit().putString(LAST_ROUTE_POINT, value?.text()).apply()

    /** When the app last asked Android for a position, in Unix milliseconds; 0 until it did. */
    var lastRouteAsk: Long
        get() = prefs.getLong(LAST_ROUTE_ASK, 0)
        set(value) = prefs.edit().putLong(LAST_ROUTE_ASK, value).apply()

    /** The reading before the newest, whose traffic the speeds are measured from. */
    var lastReading: Reading?
        get() = prefs.getString(LAST_READING, null)?.let { runCatching { readingFrom(JSONObject(it)) }.getOrNull() }
        set(value) = prefs.edit().putString(LAST_READING, value?.let { readingTo(it).toString() }).apply()

    private fun readingTo(r: Reading): JSONObject = JSONObject()
        .put("time", r.time)
        .put("uptime", r.uptimeSeconds)
        .put("boot", r.boot)
        .put("traffic", JSONObject().apply { r.traffic.forEach { (name, t) -> put(name, JSONObject().put("received", t.received).put("sent", t.sent)) } })

    private fun readingFrom(o: JSONObject): Reading {
        val traffic = o.getJSONObject("traffic")
        return Reading(
            time = o.getLong("time"),
            uptimeSeconds = o.getLong("uptime"),
            boot = o.optInt("boot"),
            batteryPercent = null,
            pluggedIn = false,
            batteryCelsius = null,
            memoryTotalBytes = 0,
            memoryAvailableBytes = 0,
            storageTotalBytes = 0,
            storageFreeBytes = 0,
            traffic = traffic.keys().asSequence().associateWith {
                val t = traffic.getJSONObject(it)
                Traffic(t.getLong("received"), t.getLong("sent"))
            },
        )
    }

    private companion object {
        val codeLock = Any()

        const val CODE = "code"
        const val HUB_ADDRESS = "hubAddress"
        const val RECORDING = "recording"
        const val PAIRED = "paired"
        const val RELEASED_UNTIL = "releasedUntil"
        const val RELEASED_AT = "releasedAt"
        const val HUB_KEY = "hubKey"
        const val LAST_PUSH = "lastPush"
        const val AWAY_ADDRESS = "awayAddress"
        const val AWAY_PIN = "awayPin"
        const val NEXT_AWAY = "nextAway"
        const val AWAY_FAILURES = "awayFailures"
        const val AWAY_PROBLEM = "awayProblem"
        const val PROBLEM = "problem"
        const val LAST_READING = "lastReading"
        const val USUAL_NETWORKS = "usualNetworks"
        const val OTHER_NETWORK = "otherNetwork"
        const val UNREACHABLE_PLACE = "unreachablePlace"
        const val UNREACHABLE_AT = "unreachableAt"
        const val LAST_SCAN = "lastScan"
        const val COLLECT_SYSTEM = "collectSystem"
        const val ALERT_NOTICES = "alertNotices"
        const val ALERTS_TOLD = "alertsTold"
        const val SAVE_BATTERY = "saveBattery"
        const val ACTIVE_TRACKING = "activeTracking"
        const val ACTIVE_TRACKING_MINUTES = "activeTrackingMinutes"
        const val ACTIVE_TRACKING_UNTIL = "activeTrackingUntil"
        const val ACTIVE_WHILE_CHARGING = "activeWhileCharging"
        const val NO_TRACKING = "noTracking"
        const val COLLECT_BATTERY = "collectBattery"
        const val COLLECT_MEMORY = "collectMemory"
        const val COLLECT_STORAGE = "collectStorage"
        const val COLLECT_THERMAL = "collectThermal"
        const val COLLECT_NETWORK = "collectNetwork"
        const val COLLECT_TRAFFIC = "collectTraffic"
        const val COLLECT_NEARBY = "collectNearby"
        const val COLLECT_CONNECTED = "collectConnected"
        const val LAST_SCAN_REQUEST = "lastScanRequest"
        const val COLLECT_APPS = "collectApps"
        const val COLLECT_BLUETOOTH = "collectBluetooth"
        const val COLLECT_STEPS = "collectSteps"
        const val STEP_COUNT = "stepCount"
        const val COLLECT_ROUTE = "collectRoute"
        const val LAST_ROUTE_POINT = "lastRoutePoint"
        const val LAST_ROUTE_ASK = "lastRouteAsk"
        const val USES_READ_UNTIL = "usesReadUntil"
        const val WIFI_STILL = "wifiStill"
        const val LAST_PLACE = "lastPlace"
        const val STEPS_AT_ASK = "stepsAtAsk"
        const val NETWORK_AT_ASK = "networkAtAsk"
    }
}

/** Why a push did not reach the hub, as the app tells it. */
enum class Problem {
    /** No hub address was scanned, or it is no address. */
    NO_ADDRESS,

    /** The phone is on no Wi-Fi or other network without a data limit, so it does not try. */
    NOT_HOME,

    /** The hub did not answer, as when the phone is on another network. */
    UNREACHABLE,

    /** The hub has no phone with this pairing code: it was not added there, or with another code. */
    NOT_ADDED,

    /** The hub answered with an error. */
    REFUSED,

    /** The hub's away port did not answer over the internet. */
    AWAY_UNREACHABLE,

    /** The hub's away port did not take the phone's key or code, as after the phone was removed there or the hub lost its database. */
    AWAY_KEY,

    /**
     * Something answered at the away port with a certificate without the
     * hub's key: the hub was set up anew, or a network in between, such as a
     * hotel Wi-Fi's sign-in page, answers in its place.
     */
    AWAY_CERTIFICATE,

    /** The hub's away port answered with an error; the push is sent again later. */
    AWAY_REFUSED,

    /**
     * Something answers at the hub's address on a network that is not a
     * usual one; nothing is sent there until the user says it is theirs.
     */
    OTHER_NETWORK,

    /** The hub's away port took too many pushes from this address; the next is sent later. */
    TOO_MANY,
}
