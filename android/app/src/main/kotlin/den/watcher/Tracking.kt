package den.watcher

/**
 * How the phone tracks where it is, as one choice on the Route tab: Off
 * (No tracking: no positions and no Wi-Fi scans of its own), Normal (a
 * position from the networks about every 5 minutes) or Active (a GPS
 * position and a scan about every minute, for the limit picked). Off
 * locks with the data to collect, so while the hub locks the phone it can
 * be neither picked nor left; Normal and Active never lock.
 */
enum class Tracking {
    OFF,
    NORMAL,
    ACTIVE,
    ;

    companion object {
        fun of(settings: Settings): Tracking = when {
            settings.noTracking -> OFF
            settings.activeTracking -> ACTIVE
            else -> NORMAL
        }

        /** Picks the choice from now, and says whether it could, which it cannot to or from Off while the hub locks the phone. */
        fun pick(settings: Settings, to: Tracking, now: Long): Boolean {
            val from = of(settings)
            if (from == to) {
                return true
            }
            if ((from == OFF || to == OFF) && settings.locked()) {
                return false
            }
            settings.noTracking = to == OFF
            if (settings.activeTracking != (to == ACTIVE)) {
                Active.switch(settings, to == ACTIVE, now)
            }
            return true
        }
    }
}
