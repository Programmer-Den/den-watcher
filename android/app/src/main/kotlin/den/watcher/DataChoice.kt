package den.watcher

/**
 * Which data the app collects, as chosen under Which data do you want to
 * collect, in the same groups as den-watcher's installers: System basics
 * (the battery, memory and storage, and the phone's heat, and in a rooted hub app
 * the processor and the other temperatures) and Network (the
 * traffic and signal of Wi-Fi and mobile data, the Wi-Fi networks nearby, and the Wi-Fi
 * networks the phone was connected to and when), and App usage (the screen
 * time, which apps were used and how long, the unlocks and the data each
 * app used), Bluetooth (the devices connected to the phone), Steps and the
 * Location route, which a phone
 * has and a PC's installer does not offer. A value is collected when its
 * group and its own switch are on; everything is on until switched off.
 */
data class DataChoice(
    val system: Boolean = true,
    val battery: Boolean = true,
    val memory: Boolean = true,
    val storage: Boolean = true,
    val thermal: Boolean = true,
    val network: Boolean = true,
    val traffic: Boolean = true,
    val nearby: Boolean = true,
    val connected: Boolean = true,
    val apps: Boolean = true,
    val bluetooth: Boolean = true,
    val steps: Boolean = true,
    val route: Boolean = true,
) {
    val collectsBattery: Boolean get() = system && battery
    val collectsMemory: Boolean get() = system && memory
    val collectsStorage: Boolean get() = system && storage
    val collectsThermal: Boolean get() = system && thermal
    val collectsTraffic: Boolean get() = network && traffic
    val collectsNearby: Boolean get() = network && nearby
    val collectsConnected: Boolean get() = network && connected
    val collectsApps: Boolean get() = apps
    val collectsBluetooth: Boolean get() = bluetooth
    val collectsSteps: Boolean get() = steps
    val collectsRoute: Boolean get() = route

    /**
     * Whether a value kept under name, as Reading.values names it, is
     * collected, so a minute kept before its switch was turned off does not
     * send it after.
     */
    fun keeps(name: String): Boolean = when {
        name == "battery" || name == "temperature:${Reading.BATTERY_SENSOR}" -> collectsBattery
        name.startsWith("extra:${Health.BATTERY}/") -> collectsBattery
        name.startsWith("extra:${Health.THERMAL}/") -> collectsThermal
        name.startsWith("temperature:") -> collectsThermal
        name == "cpu" -> system
        name == "memory" -> collectsMemory
        name.startsWith("disk:") -> collectsStorage
        name.startsWith("network.") -> collectsTraffic
        name.startsWith("extra:${Bluetooth.GROUP}/") -> collectsBluetooth
        name.startsWith("extra:${Steps.GROUP}/") -> collectsSteps
        name.startsWith("extra:${Signal.WIFI}/") || name.startsWith("extra:${Signal.MOBILE}/") -> collectsTraffic
        name.startsWith("extra:${Internet.GROUP}/") -> collectsTraffic
        else -> true
    }
}

/**
 * The reading without the data the choice leaves out, as if the phone did not
 * tell it: the hub's page then leaves those values out, as it does for a
 * phone that cannot read them.
 */
fun Reading.limitedTo(choice: DataChoice): Reading = copy(
    batteryPercent = batteryPercent.takeIf { choice.collectsBattery },
    pluggedIn = pluggedIn && choice.collectsBattery,
    batteryCelsius = batteryCelsius.takeIf { choice.collectsBattery },
    batteryDetails = batteryDetails.takeIf { choice.collectsBattery },
    thermal = thermal.takeIf { choice.collectsThermal },
    appTraffic = appTraffic.takeIf { choice.collectsApps },
    appStorage = appStorage.takeIf { choice.collectsStorage },
    memoryTotalBytes = if (choice.collectsMemory) memoryTotalBytes else 0,
    memoryAvailableBytes = if (choice.collectsMemory) memoryAvailableBytes else 0,
    storageTotalBytes = if (choice.collectsStorage) storageTotalBytes else 0,
    storageFreeBytes = if (choice.collectsStorage) storageFreeBytes else 0,
    traffic = if (choice.collectsTraffic) traffic else emptyMap(),
    wifiLink = wifiLink.takeIf { choice.collectsTraffic },
    mobileSignal = mobileSignal.takeIf { choice.collectsTraffic },
    internet = internet.takeIf { choice.collectsTraffic },
    bluetooth = bluetooth.takeIf { choice.collectsBluetooth },
    steps = steps.takeIf { choice.collectsSteps },
    processor = processor.takeIf { choice.system },
    sensors = if (choice.collectsThermal) sensors else emptyList(),
)
