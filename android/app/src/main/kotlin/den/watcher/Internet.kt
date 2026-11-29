package den.watcher

import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities

/**
 * Tells whether the phone reaches the internet, as Android's own check finds
 * it: Android marks a network validated once its check of the internet got
 * through. The app sends nothing for it.
 */
object Internet {
    /** Whether the phone's network reaches the internet, or null when Android does not tell. */
    fun connected(context: Context): Boolean? {
        val connectivity = context.getSystemService(ConnectivityManager::class.java) ?: return null
        return runCatching {
            val network = connectivity.activeNetwork ?: return@runCatching false
            val capabilities = connectivity.getNetworkCapabilities(network) ?: return@runCatching false
            capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET) &&
                capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)
        }.getOrNull()
    }

    /** The internet connection as the extra Internet, with the ids den-watcher's own check uses. */
    fun extra(connected: Boolean?): Extra = Extra(
        id = GROUP,
        title = Words("Internet", "Internet", "Internet", "Internet"),
        description = Words(
            "Whether the phone reaches the internet, as Android's own check of its network finds it. Online is the share of the time it did.",
            "Ob das Handy das Internet erreicht, wie Androids eigene Prüfung des Netzes es feststellt. Online ist der Anteil der Zeit, in der es das tat.",
            "Si le téléphone atteint Internet, d'après la vérification du réseau faite par Android. En ligne est la part du temps où c'était le cas.",
            "Si el teléfono llega a Internet, según la comprobación de la red que hace Android. En línea es la parte del tiempo en que lo hizo.",
        ),
        values = buildList {
            connected ?: return@buildList
            add(
                ExtraValue(
                    "status",
                    Words("Status", "Status", "État", "Estado"),
                    ExtraUnit.TEXT,
                    text = if (connected) {
                        Words("Connected", "Verbunden", "Connecté", "Conectado")
                    } else {
                        Words("No connection", "Keine Verbindung", "Pas de connexion", "Sin conexión")
                    },
                ),
            )
            add(
                ExtraValue(
                    "online",
                    Words("Online", "Online", "En ligne", "En línea"),
                    ExtraUnit.PERCENT,
                    value = if (connected) 100.0 else 0.0,
                    history = true,
                ),
            )
        },
    )

    /** How the values with a history are described, by the name the history keeps them under. */
    fun descriptions(): Map<String, org.json.JSONObject> = extra(true).descriptions()

    /** The group of the internet connection, the one den-watcher's own check uses. */
    const val GROUP = "internet"
}
