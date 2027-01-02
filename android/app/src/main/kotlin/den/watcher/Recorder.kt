package den.watcher

import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities

/**
 * Takes a reading, keeps its values, the networks nearby, the Wi-Fi the
 * phone is connected to, the location route and the uses of apps, and sends what
 * the hub does not have yet. RecordAlarm does this every half minute (every
 * minute with the screen off, see Saving), and
 * SyncJob every quarter of an hour, so one reading is taken at a time.
 */
object Recorder {
    /** The most pushes in a row, enough for a week of minutes. */
    private const val MAX_PUSHES = 100

    /**
     * Held while the hub's address and what belongs to it change: by a push
     * taking the hub's answer and by scanning another hub, so an answer of
     * the old hub is never kept for the new one.
     */
    val hubLock = Any()

    @Synchronized
    fun recordAndPush(context: Context) {
        val app = context.applicationContext
        val settings = Settings(app)
        val choice = settings.dataChoice
        // While steps are off, the count is let go, so switching them on again starts today at 0.
        if (!choice.collectsSteps) {
            settings.stepCount = null
        }
        // The hub app adds what it reads with root, unless the system's data is off.
        val sampled = Sampler.read(app).let { if (choice.system) Flavor.read(app, it) else it }
        val reading = sampled.limitedTo(choice).let {
            // Read only while collected, as they take a moment or open Android's Bluetooth profiles or start the step counter.
            val now = System.currentTimeMillis()
            it.copy(
                appTraffic = if (choice.collectsApps) AppData.read(app, now) else null,
                appStorage = if (choice.collectsStorage) AppStorage.read(app, now) else null,
                bluetooth = if (choice.collectsBluetooth) Bluetooth.read(app) else null,
                steps = if (choice.collectsSteps) countSteps(app, settings) else null,
            )
        }
        // How often to ask for a scan and a position: every minute while tracking
        // actively, else less often while the phone stands still.
        val active = Active.on(app)
        val every = Active.every(active, !active && still(app, settings))
        val rates = reading.ratesSince(settings.lastReading)
        settings.lastReading = reading
        Store(app).use { store ->
            store.add(reading.time, reading.values(rates))
            // A scan is kept once, when Android scanned again since, also
            // after the clock went back. While they are not collected, none
            // is kept and the ones kept before are not sent any more.
            // While tracking is switched off, no scan is kept or asked for, and the ones kept stay.
            if (choice.collectsNearby && !settings.noTracking) {
                // While surveying, Survey asks for the scans, as often as Android allows.
                val survey = Survey.on
                // Not reading.time, from before the slow reads above, which would date the same scan differently each time.
                val readAt = System.currentTimeMillis() / 1000
                val scan = Nearby.read(app, readAt, oneScan = survey, last = settings.lastScan)
                scan?.takeIf { Nearby.isNew(it.newest, settings.lastScan, readAt) }?.let {
                    store.addScan(it)
                    store.addMapScan(SeenScan.of(it))
                    settings.lastScan = it.newest
                    val place = Still.place(it)
                    settings.wifiStill = Still.samePlace(settings.lastPlace, place)
                    settings.lastPlace = place
                }
                // Its results are read at the next reading, half a minute or a minute later.
                // While saving battery, only the scans Android makes on its own are read.
                val now = System.currentTimeMillis()
                if (!survey && !Saving.on(app) && Nearby.scanDue(settings.lastScanRequest, (scan?.time ?: 0) * 1000, now, every) && Nearby.requestScan(app)) {
                    settings.lastScanRequest = now
                    asked(app, settings)
                }
            } else if (choice.collectsNearby) {
                // So a scan Android made on its own meanwhile is not kept once tracking is on again.
                settings.lastScan = reading.time
            } else {
                store.deleteScansUpTo(Long.MAX_VALUE)
                store.deleteMapScans()
                settings.wifiStill = null
                settings.lastPlace = emptySet()
            }
            // While they are not collected, none is kept and the ones kept
            // before are not sent any more.
            if (choice.collectsConnected) {
                store.addConnection(WifiLog.connected(app), System.currentTimeMillis())
            } else {
                store.deleteConnections()
            }
            recordRoute(app, settings, store, choice, every, active)
            recordUses(app, settings, store, choice)
            push(app, settings, store) { reading.snapshot(rates, Sampler.device(app)) }
        }
    }

    /**
     * Keeps the newest position Android has as a point of the route when the
     * phone moved since the point before or stayed for a while, and asks
     * Android for a new one every Route.ASK_EVERY_MILLIS (Still.STILL_EVERY_MILLIS
     * while the phone stands still, Active.EVERY_MILLIS from GPS while tracking
     * actively), which the next reading finds; while saving battery it asks for none. While the route
     * is not collected, none is kept and the ones kept before are not sent
     * any more, nor shown on the app's map. While tracking is switched off, it
     * keeps and asks for none, and the points kept stay.
     */
    private fun recordRoute(context: Context, settings: Settings, store: Store, choice: DataChoice, every: Long, active: Boolean) {
        if (!choice.collectsRoute) {
            store.deleteRouteUpTo(Long.MAX_VALUE)
            store.deleteMapRoute()
            settings.lastRoutePoint = null
            return
        }
        // While tracking is switched off, no point is kept or asked for, and the ones kept stay.
        if (settings.noTracking) {
            return
        }
        val now = System.currentTimeMillis()
        Route.latest(context, now)?.takeIf { Route.keeps(settings.lastRoutePoint, it) }?.let {
            store.addRoutePoint(it)
            store.addMapPoint(it)
            settings.lastRoutePoint = it
        }
        if (!Saving.on(context) && Route.askDue(settings.lastRouteAsk, now, every) && Route.ask(context, gps = active)) {
            settings.lastRouteAsk = now
            asked(context, settings)
        }
    }

    /** Whether the phone stands still since the app last asked for a scan or a position, as Still tells it. */
    private fun still(context: Context, settings: Settings): Boolean {
        val (stepsAtAsk, networkAtAsk) = settings.stillAtAsk
        return Still.isStill(settings.wifiStill, settings.stepCount?.counter, stepsAtAsk, wifiNetwork(context), networkAtAsk)
    }

    /** Keeps the step counter and the network at the time the app asked for a scan or a position, for still. */
    private fun asked(context: Context, settings: Settings) {
        settings.stillAtAsk = settings.stepCount?.counter to wifiNetwork(context)
    }

    /** The Wi-Fi or cable network the phone is on, as Networks names it, or null on mobile data or none. */
    private fun wifiNetwork(context: Context): String? {
        val connectivity = context.getSystemService(ConnectivityManager::class.java)
        val capabilities = connectivity.getNetworkCapabilities(connectivity.activeNetwork) ?: return null
        val local = capabilities.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) || capabilities.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)
        return if (local) Networks.current(context) else null
    }

    /**
     * Keeps the uses of apps and unlocks Android logged since the last read,
     * once the user allowed usage access, from as far back as Android keeps
     * its log the first time. While they are not collected, the next read
     * starts from now, so nothing from the time they were switched off is
     * read, none is kept, and the ones kept before are not sent any more.
     */
    private fun recordUses(context: Context, settings: Settings, store: Store, choice: DataChoice) {
        val now = System.currentTimeMillis()
        if (!choice.collectsApps) {
            settings.usesReadUntil = now
            store.deleteUsesUpTo(Long.MAX_VALUE)
            return
        }
        if (!Usage.allowed(context)) {
            return
        }
        // After the clock went back, from as far back as the first time.
        val until = settings.usesReadUntil
        val from = if (until in 1..now) until else now - Usage.FIRST_READ_MILLIS
        val read = Usage.read(context, from, now)
        store.addUses(read.uses)
        settings.usesReadUntil = read.openSince ?: now
    }

    /**
     * The steps of today, from the step counter's newest value, which the
     * count kept since the reading before goes on from; null until the
     * counter told one.
     */
    private fun countSteps(context: Context, settings: Settings): Long? {
        val counter = Steps.read(context) ?: return null
        val day = java.time.LocalDate.now().toEpochDay()
        // The first count starts today at 0, as the counter's steps since the phone started are not all today's.
        val count = (settings.stepCount ?: StepCount(day, 0, counter)).next(counter, day)
        settings.stepCount = count
        return count.today
    }

    /**
     * Sends what the hub does not have yet, with the newest reading, which is
     * made only when it is sent. On a network that is not a usual one, where
     * the hub did not answer lately, it waits (see Hub.waits), so a Wi-Fi at
     * work does not keep the phone awake at every reading. Where the hub's
     * address does not answer, or on mobile data, it sends to the hub's away
     * port over the internet instead, once it told one, but only once an
     * hour (see Away), without the newest reading, so the hub does not show
     * the phone as within reach.
     */
    private fun push(context: Context, settings: Settings, store: Store, snapshot: () -> org.json.JSONObject) {
        val address = settings.hubAddress
        val url = HubAddress.pushUrl(address)
        if (url == null) {
            settings.problem = Problem.NO_ADDRESS
            return
        }
        // The hub on this device itself, as in the hub app, is reached without
        // any network: none to wait for, to spare or to tell from the usual one.
        val own = HubAddress.onThisDevice(address)
        if (own) {
            tell(settings, address, send(context, settings, store, address, url, null, snapshot(), own = true))
            return
        }
        val network = Networks.current(context)
        val unmetered = unmetered(context)
        val onUsual = network != null && network in settings.usualNetworks
        val tried = unmetered && !Hub.waits(address, network, settings.usualNetworks, settings.unreachable, System.currentTimeMillis() / 1000)
        val homeProblem = when {
            !tried -> null
            Hub.strange(network, settings.usualNetworks) -> otherNetwork(context, settings, address, url, network!!)
            else -> send(context, settings, store, address, url, network, snapshot(), own = false)
        }
        if (tried && homeProblem == null) {
            // Home again: what happened away is over, and the next time away
            // the away port is tried at once.
            settings.awayFailures = 0
            settings.awayProblem = null
            settings.nextAway = 0
        }
        // Read after the try at home, whose answer may have told a new one.
        val pin = settings.awayPin
        val awayUrl = Away.pushUrl(settings.awayAddress)?.takeIf { settings.sendsFromAway }
        if (!Away.tryAway(tried, homeProblem, onUsual, online(context), awayUrl != null)) {
            tell(settings, address, if (tried) homeProblem else if (unmetered) Problem.UNREACHABLE else Problem.NOT_HOME)
            return
        }
        val now = System.currentTimeMillis() / 1000
        if (!Away.due(settings.nextAway, now)) {
            // What the away port last said stays shown until the next push there.
            tell(settings, address, Away.shown(homeProblem, settings.awayProblem, onUsual))
            return
        }
        val away = awayUrl ?: return
        val problem = send(context, settings, store, address, away, null, null, own = false, pin = pin, key = settings.hubKey)
        // Another hub scanned meanwhile starts without an away port.
        synchronized(hubLock) {
            if (settings.hubAddress == address) {
                settings.awayProblem = when (problem) {
                    Problem.UNREACHABLE -> Problem.AWAY_UNREACHABLE
                    // The code is the one the hub has at home, so its key is not.
                    Problem.NOT_ADDED -> Problem.AWAY_KEY
                    Problem.REFUSED -> Problem.AWAY_REFUSED
                    else -> problem
                }
                settings.problem = Away.shown(homeProblem, settings.awayProblem, onUsual)
                settings.awayFailures = if (problem == null) 0 else settings.awayFailures + 1
                settings.nextAway = Away.next(settings.awayFailures, now)
            }
        }
    }

    /**
     * On a network that is not a usual one, only checks whether something
     * answers at the hub's address, and sends nothing: when it does, asks
     * once per network whether it is the user's own (see checkNetwork), and
     * returns OTHER_NETWORK; when not, notes it as unreachable there, so it
     * is checked again only after a while, and returns UNREACHABLE.
     */
    private fun otherNetwork(context: Context, settings: Settings, address: String, url: String, network: String): Problem {
        if (Hub.answers(url)) {
            synchronized(hubLock) {
                if (settings.hubAddress == address && network != settings.otherNetwork) {
                    settings.otherNetwork = network
                    OtherNetworkNotice.show(context, network)
                }
            }
            return Problem.OTHER_NETWORK
        }
        synchronized(hubLock) {
            if (settings.hubAddress == address) {
                settings.unreachable = Hub.place(address, network) to System.currentTimeMillis() / 1000
            }
        }
        return Problem.UNREACHABLE
    }

    /** Keeps why the push to the hub at address failed, unless another hub was scanned meanwhile. */
    private fun tell(settings: Settings, address: String, problem: Problem?) {
        synchronized(hubLock) {
            if (settings.hubAddress == address) {
                settings.problem = problem
            }
        }
    }

    /**
     * Sends to url what the hub at address does not have yet, in up to
     * MAX_PUSHES pushes, the first one with newest when it is not null, and
     * returns why the last one failed, or null when the hub took them. With a
     * pin, it goes to the away port (see Hub.push).
     */
    private fun send(
        context: Context,
        settings: Settings,
        store: Store,
        address: String,
        url: String,
        network: String?,
        newestReading: org.json.JSONObject?,
        own: Boolean,
        pin: String = "",
        key: String = "",
    ): Problem? {
        var newest = newestReading
        repeat(MAX_PUSHES) {
            val now = System.currentTimeMillis() / 1000
            // The values switched off since they were kept are not sent.
            val choice = settings.dataChoice
            val stored = store.minutes(now).map { minute ->
                minute.copy(values = minute.values.filterKeys(choice::keeps))
            }
            val minutes = Push.fit(stored)
            val scans = store.scans()
            val uses = if (choice.collectsApps) store.uses() else emptyList()
            val connections = if (choice.collectsConnected) store.connections() else emptyList()
            val route = if (choice.collectsRoute) store.routePoints() else emptyList()
            // The key is given only at home, never at the away port.
            val needKey = settings.hubKey.isEmpty() && pin.isEmpty()
            val answer = Hub.push(url, settings.code, Push.body(now, newest, minutes, needKey, scans, uses, connections, route), pin, key, proofKey = settings.hubKey)
            synchronized(hubLock) {
                // Another hub was scanned meanwhile, whose pairing starts anew.
                if (settings.hubAddress != address) {
                    return null
                }
                when (answer) {
                    is Hub.Answer.Failed -> {
                        if (answer.problem == Problem.UNREACHABLE && network != null) {
                            settings.unreachable = Hub.place(address, network) to now
                        }
                        return answer.problem
                    }
                    is Hub.Answer.Taken -> {
                        if (pin.isEmpty()) {
                            settings.unreachable = null
                        }
                        settings.lastPush = now
                        // A key is taken only while the app has none, so another
                        // server at the hub's address cannot give its own.
                        if (needKey && Release.isKey(answer.key)) {
                            settings.hubKey = answer.key
                        }
                        // Locked only with a key, which a change is allowed with.
                        settings.paired = settings.hubKey.isNotEmpty()
                        // A proof for a push no later than the one that last allowed a
                        // change is an old answer again, as after the clock was set back.
                        if (answer.releaseSeconds > 0 && now > settings.releasedAt &&
                            Release.proves(settings.hubKey, now, answer.releaseSeconds, answer.releaseProof)
                        ) {
                            settings.releasedAt = now
                            settings.releasedUntil = now + minOf(answer.releaseSeconds, Release.MAX_SECONDS)
                        }
                        takeAway(settings, answer)
                        AlertNotice.tell(context, settings, answer.alerts)
                        if (newest != null && !own) {
                            checkNetwork(context, settings)
                        }
                        newest = null
                        // Every minute sent is deleted, also one the hub left out, such as
                        // one older than it keeps, so it is not sent again and again; none
                        // that was not sent, whatever the answer says.
                        if (minutes.isNotEmpty()) {
                            store.deleteUpTo(minutes.last().time)
                        }
                        // A hub that takes no scans answers none; they are kept for a week.
                        val lastScan = scans.lastOrNull()?.optLong("time") ?: 0L
                        if (answer.wifiAfter > 0) {
                            store.deleteScansUpTo(minOf(answer.wifiAfter, lastScan))
                        }
                        // A hub that takes no uses answers none; they are kept until one does.
                        val lastUse = uses.lastOrNull()?.optLong("id") ?: 0L
                        if (answer.usesAfter > 0) {
                            store.deleteUsesUpTo(minOf(answer.usesAfter, lastUse))
                        }
                        // A hub that takes no connections answers none; they are kept until one does.
                        val lastConnection = connections.lastOrNull()?.optLong("id") ?: 0L
                        if (answer.connectionsAfter > 0) {
                            store.connectionsTaken(minOf(answer.connectionsAfter, lastConnection))
                        }
                        // A hub that takes no route answers none; the points are kept until one does.
                        val lastPoint = route.lastOrNull()?.optLong("id") ?: 0L
                        if (answer.routeAfter > 0) {
                            store.deleteRouteUpTo(minOf(answer.routeAfter, lastPoint))
                        }
                        val moreMinutes = minutes.size < stored.size || stored.size == Push.MAX_MINUTES
                        val moreScans = scans.size == Push.MAX_SCANS && answer.wifiAfter > 0
                        val moreUses = uses.size == Push.MAX_USES && answer.usesAfter > 0
                        val moreConnections = connections.size == Push.MAX_CONNECTIONS && answer.connectionsAfter > 0
                        val moreRoute = route.size == Push.MAX_ROUTE && answer.routeAfter > 0
                        if (!moreMinutes && !moreScans && !moreUses && !moreConnections && !moreRoute) {
                            return null
                        }
                    }
                }
            }
        }
        return null
    }

    /** Keeps the away port the hub told with its answer, or forgets it, as Away.fromAnswer says. */
    private fun takeAway(settings: Settings, answer: Hub.Answer.Taken) {
        val (address, pin) = Away.fromAnswer(answer.away, answer.awayPin, answer.awayProof, settings.hubKey) ?: return
        settings.awayAddress = address
        settings.awayPin = pin
    }

    /**
     * Remembers the network the hub was first reached on as the usual one,
     * and tells the user, once per network, when it is reached on another:
     * another device may answer at the hub's address there.
     */
    private fun checkNetwork(context: Context, settings: Settings) {
        val network = Networks.current(context) ?: return
        val usual = settings.usualNetworks
        when {
            usual.isEmpty() -> settings.usualNetworks = setOf(network)
            network in usual -> settings.otherNetwork = null
            network != settings.otherNetwork -> {
                settings.otherNetwork = network
                OtherNetworkNotice.show(context, network)
            }
        }
    }

    /** Whether the phone has a network at all, so a push over the internet can get through. */
    private fun online(context: Context): Boolean =
        context.getSystemService(ConnectivityManager::class.java).activeNetwork != null

    /**
     * Whether the phone is on a network without a data limit, such as the
     * home Wi-Fi: only there is the hub's address tried, so mobile data is
     * not spent on it.
     */
    private fun unmetered(context: Context): Boolean {
        val connectivity = context.getSystemService(ConnectivityManager::class.java)
        val capabilities = connectivity.getNetworkCapabilities(connectivity.activeNetwork) ?: return false
        return capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED)
    }
}
