package den.watcher

/** How the hub app sets up the den-watcher hub it runs, without Android, so it can be tested. */
object HubConfig {
    /** The port the hub listens on, as everywhere else. */
    const val PORT = HubAddress.DEFAULT_PORT

    /** The address the app's own recording sends to: the hub next to it. */
    const val LOCAL_ADDRESS = "127.0.0.1:$PORT"

    /** The longest name the hub takes for a device. */
    private const val MAX_NAME_LENGTH = 64

    /**
     * The IDs a phone must not have: the hub's own device's, which the hub
     * refuses, and that of its name, Host Hub, which would show two devices
     * by one name.
     */
    private val RESERVED = setOf("local", "host-hub")

    /**
     * The hub's settings, one NAME=value per line, as backend/mobile takes
     * them: its database in the app's own folder, the disk usage of the
     * folder's storage, and with ownPhone (name=pairing code) the phone part
     * of this device, which the hub pairs at every start. The daily check for
     * a newer release stays on. The hub's own check of the internet is off:
     * the phone part tells Android's own check instead, as every phone does.
     */
    fun settings(databasePath: String, diskPath: String, ownPhone: String?): String =
        listOfNotNull(
            "LISTEN_ADDR=:$PORT",
            "DATABASE_PATH=$databasePath",
            "DISK_PATHS=$diskPath",
            "INTERNET_CHECK=false",
            ownPhone?.let { "HUB_OWN_PHONE=$it" },
        ).joinToString("\n")

    /**
     * The name of this device's phone part on the hub's page: the device's
     * name, or its model when it has none, without the characters the
     * setting cannot hold and not the hub's own name.
     */
    fun phoneName(deviceName: String?, model: String): String {
        val name = (deviceName?.takeIf { it.isNotBlank() } ?: model)
            .filter { it != '=' && it != ',' && !it.isISOControl() }
            .trim()
            .take(MAX_NAME_LENGTH)
            .trim()
        val id = name.lowercase().replace(Regex("[^\\p{L}\\p{N}]+"), "-").trim('-')
        return if (id.isEmpty() || id in RESERVED) "Hub phone" else name
    }

    /**
     * The network for homes: network (see Networks) with the name of its
     * Wi-Fi, when Android tells it, as many routers hand out the same range
     * from the same address, such as 192.168.1.0/24 via 192.168.1.1, and a
     * café's would pass for home by that alone. Without the name, as without
     * the location permission, it is a network of its own, so a home kept
     * with the name is not taken for it.
     */
    fun network(network: String?, wifiName: String?): String? =
        if (network != null && !wifiName.isNullOrEmpty()) "$network on $wifiName" else network

    /**
     * The home networks after the device joined network (see network): the
     * first one it runs on becomes home. Away from them the hub shows its
     * page and talks only to this device, as every guest on a café's Wi-Fi
     * has a private address too. No network at all, as on mobile data, is
     * never home.
     */
    fun homes(network: String?, homes: Set<String>): Set<String> =
        if (network != null && homes.isEmpty()) setOf(network) else homes

    /** Whether network is one of homes. */
    fun atHome(network: String?, homes: Set<String>): Boolean = network != null && network in homes

    /** The hub's page at an address of this device, such as 192.168.1.20, or null without one. */
    fun pageUrl(ip: String?): String? = ip?.let { "http://${if (':' in it) "[$it]" else it}:$PORT/" }
}
