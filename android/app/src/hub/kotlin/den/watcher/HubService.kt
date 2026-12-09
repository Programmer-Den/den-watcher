package den.watcher

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.PowerManager
import android.provider.Settings.Global
import den.watcher.go.mobile.Mobile
import java.io.File
import java.util.TimeZone
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Runs the den-watcher hub inside the app's own process, with a notification
 * of its own, as Android requires for that, until the hub is switched off.
 *
 * The hub asks every device every 5 seconds, so the service keeps the CPU
 * and the Wi-Fi awake while it runs: the device is meant to sit on its
 * charger. It checks every minute that the hub still runs and starts it
 * again when it stopped, such as when another app held its port.
 */
class HubService : Service() {
    private val handler = Handler(Looper.getMainLooper())
    private var wakeLock: PowerManager.WakeLock? = null
    private var wifiLock: WifiManager.WifiLock? = null
    private var multicastLock: WifiManager.MulticastLock? = null

    private val check = object : Runnable {
        override fun run() {
            worker.execute { keepRunning() }
            handler.postDelayed(this, CHECK_MILLIS)
        }
    }

    /**
     * Tells the hub at once when the network changes, not only with the next
     * check: until then it would serve a new network, such as a hotel's, as
     * home. Lost, it is away right away.
     */
    private val networkChanges = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            // Away until the new network was checked.
            Mobile.setHome(false)
            checkSoon()
        }

        override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) {
            checkSoon()
        }

        override fun onLost(network: Network) {
            Mobile.setHome(false)
            checkSoon()
        }
    }

    /** Set while a check for a network change waits, so a flurry of changes queues one. */
    private val checkQueued = AtomicBoolean(false)

    private fun checkSoon() {
        if (checkQueued.compareAndSet(false, true)) {
            worker.execute {
                checkQueued.set(false)
                keepRunning()
            }
        }
    }
    private var watchingNetworks = false

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val notification = notification(this)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            startForeground(NOTIFICATION_ID, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        } else {
            startForeground(NOTIFICATION_ID, notification)
        }
        holdLocks()
        if (!watchingNetworks) {
            getSystemService(ConnectivityManager::class.java).registerDefaultNetworkCallback(networkChanges)
            watchingNetworks = true
        }
        handler.removeCallbacks(check)
        handler.post(check)
        return START_STICKY
    }

    override fun onDestroy() {
        handler.removeCallbacks(check)
        if (watchingNetworks) {
            getSystemService(ConnectivityManager::class.java).unregisterNetworkCallback(networkChanges)
            watchingNetworks = false
        }
        // The locks are let go only once the hub has written its database,
        // so the device does not sleep while it stops.
        worker.execute {
            Mobile.stop()
            HubState(this).running = false
            releaseLocks()
        }
        super.onDestroy()
    }

    override fun onBind(intent: Intent?): IBinder? = null

    /**
     * Starts the hub unless it runs, and keeps how it went for the screen.
     * Each time, also while it runs, the hub is told the network's DNS
     * servers and this device's addresses, which it cannot read on Android
     * and which change with the network: a hub started before the Wi-Fi was
     * up, as after the device started, has neither yet. It is told first
     * whether the device is on its home network (see HubConfig.homes).
     */
    private fun keepRunning() {
        val state = HubState(this)
        val network = HubConfig.network(Networks.current(this), WifiLog.connected(this))
        state.homes = HubConfig.homes(network, state.homes)
        val home = HubConfig.atHome(network, state.homes)
        Mobile.setHome(home)
        if (state.away == home) {
            state.away = !home
            getSystemService(NotificationManager::class.java).notify(NOTIFICATION_ID, notification(this))
        }
        try {
            Mobile.setNetwork(LanAddress.dnsServers(this), LanAddress.addresses(this))
        } catch (_: Exception) {
            // An address the hub cannot read: it keeps the network it was told before.
        }
        if (Mobile.running()) {
            state.running = true
            return
        }
        try {
            Mobile.start(hubSettings(), TimeZone.getDefault().id, LanAddress.dnsServers(this))
            // It may stop at once, such as when another app holds its port.
            Thread.sleep(START_WAIT_MILLIS)
            state.running = Mobile.running()
            state.failure = Mobile.failure()
        } catch (e: Exception) {
            state.running = false
            state.failure = e.message ?: e.toString()
        }
        getSystemService(NotificationManager::class.java).notify(NOTIFICATION_ID, notification(this))
    }

    /** The hub's settings, with this device's phone part when its recording sends to this hub. */
    private fun hubSettings(): String {
        val settings = Settings(this)
        if (settings.hubAddress.isEmpty()) {
            settings.hubAddress = HubConfig.LOCAL_ADDRESS
        }
        val ownPhone = if (settings.hubAddress == HubConfig.LOCAL_ADDRESS) {
            HubConfig.phoneName(Global.getString(contentResolver, Global.DEVICE_NAME), Build.MODEL) + "=" + settings.code
        } else {
            null
        }
        return HubConfig.settings(File(filesDir, "den-watcher.db").path, filesDir.path, ownPhone)
    }

    private fun holdLocks() {
        if (wakeLock == null) {
            wakeLock = getSystemService(PowerManager::class.java)
                .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "den-watcher:hub")
                .apply { setReferenceCounted(false); acquire() }
        }
        val wifi = applicationContext.getSystemService(WifiManager::class.java) ?: return
        if (wifiLock == null) {
            // The mode that keeps Wi-Fi awake with the screen off.
            @Suppress("DEPRECATION")
            val mode = WifiManager.WIFI_MODE_FULL_HIGH_PERF
            wifiLock = wifi.createWifiLock(mode, "den-watcher:hub")
                .apply { setReferenceCounted(false); acquire() }
        }
        if (multicastLock == null) {
            multicastLock = wifi.createMulticastLock("den-watcher:hub")
                .apply { setReferenceCounted(false); acquire() }
        }
    }

    private fun releaseLocks() {
        wakeLock?.release()
        wifiLock?.release()
        multicastLock?.release()
        wakeLock = null
        wifiLock = null
        multicastLock = null
    }

    companion object {
        const val NOTIFICATION_ID = 2
        private const val CHANNEL = "hub"

        /**
         * Starts and stops the hub, which can take a few seconds, off the
         * main thread. One for every instance of the service, so the stop of
         * one that was switched off runs before the start of the next, also
         * while the first still waits to see whether its hub stays up: with
         * a worker each, the new one found the hub running, and the old
         * one's stop then ended it until the next check.
         */
        private val worker: ExecutorService = Executors.newSingleThreadExecutor()

        /** How often the service checks that the hub still runs. */
        private const val CHECK_MILLIS = 60_000L

        /** How long a start waits before it tells whether the hub runs. */
        private const val START_WAIT_MILLIS = 3_000L

        fun start(context: Context) {
            context.startForegroundService(Intent(context, HubService::class.java))
        }

        fun stop(context: Context) {
            context.stopService(Intent(context, HubService::class.java))
        }

        /** The text that tells how the hub goes: where it runs, why it stopped, or that it is starting. */
        fun statusText(context: Context): String {
            val state = HubState(context)
            return when {
                !state.wanted -> context.getString(R.string.hub_off)
                state.failure.isNotEmpty() && !state.running -> context.getString(R.string.hub_failed, state.failure)
                !state.running -> context.getString(R.string.hub_starting)
                state.away -> context.getString(R.string.hub_running_away)
                else -> LanAddress.ipv4(context)?.let { context.getString(R.string.hub_running, "$it:${HubConfig.PORT}") }
                    ?: context.getString(R.string.hub_running_no_network)
            }
        }

        private fun notification(context: Context): Notification {
            val manager = context.getSystemService(NotificationManager::class.java)
            manager.createNotificationChannel(
                NotificationChannel(CHANNEL, context.getString(R.string.hub_channel_name), NotificationManager.IMPORTANCE_MIN).apply {
                    description = context.getString(R.string.hub_channel_description)
                    setShowBadge(false)
                },
            )
            val open = PendingIntent.getActivity(
                context,
                0,
                Intent(context, MainActivity::class.java),
                PendingIntent.FLAG_IMMUTABLE,
            )
            return Notification.Builder(context, CHANNEL)
                .setSmallIcon(R.drawable.ic_notification)
                .setContentTitle(context.getString(R.string.hub_notification_title))
                .setContentText(statusText(context))
                .setContentIntent(open)
                .setOngoing(true)
                .build()
        }
    }
}
