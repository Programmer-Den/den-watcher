# Database and history

Every device with a website keeps its history in one SQLite file. A hub keeps the history of every device it collects from in its own file. A data-only device keeps no history, only the minutes the hub has not fetched yet, in a `buffer` table in the same kind of file, with how far each hub has fetched them in `buffer_hubs`, how its extras are described in `buffer_extra_info` and where its hub's away port is in `away_send` and `away_keys`, and no other table (see [While the hub is away](architecture.md#while-the-hub-is-away)).

- [Where the file is](#where-the-file-is)
- [Tables](#tables)
- [From reading to chart](#from-reading-to-chart)
- [Retention](#retention)
- [Size](#size)
- [Updates to the layout](#updates-to-the-layout)
- [Backups](#backups)

## Where the file is

| Install | File |
| --- | --- |
| Docker | `/data/den-watcher.db` in the container, on the `data` volume, so it survives updates and recreated containers |
| Linux service | `/var/lib/den-watcher/den-watcher.db` |
| Windows | `C:\ProgramData\Den-Watcher\den-watcher.db`; uninstalling keeps it, unless **Delete the history** is ticked on the installer's Remove page or `msiexec /x` gets `DELETE_HISTORY=1` |
| From source | `den-watcher.db` in the folder the program was started from |

`DATABASE_PATH` moves it. The driver is a pure-Go SQLite, so the binary needs no C library. The file uses write-ahead logging (WAL), so the page can read while the recorders write; next to it you will see `den-watcher.db-wal` and `den-watcher.db-shm`, which belong to it.

## Tables

| Table | Holds | Kept |
| --- | --- | --- |
| `history_minutes` | one row per device and minute: `device`, `time` (Unix seconds) and `data`, the minute's values as float32, each with the id of its metric (see `history_metrics`) | for the retention |
| `history_metrics` | the name of each metric a value is stored under: `id`, `name` | for good; a name takes about 30 bytes |
| `samples_hourly` | the average of each hour per device and metric, with `count`, how many minute values it is over | for the retention |
| `samples_daily` | the average of each day (in UTC) per device and metric, with `count`, how many minute values it is over; filled from `samples_hourly` the first time a version with it starts | for good, past the retention, until its device is removed without its history |
| `extra_info` | how each stored [extra](data.md#extras) is described: `device`, `metric`, `info` (title, label and unit as JSON), `written` (Unix seconds) | while the extra has values, or for the retention after it was last written |
| `wifi_hours` | what each device's [Wi-Fi add-on](setup.md#add-ons) saw nearby, one row per device, hour and access point: `device`, `time` (Unix seconds, the start of the hour), `ap` and `box` (hashes of the access point's hardware address and of its middle four bytes, which the radios of one router share), `ssid`, `frequency` and `width` (MHz), `security`, `generation`, as last seen in the hour, and `seen` (readings it was in), `connected` (of those, the ones the device was connected to it), `signal_sum`, `signal_min`, `signal_max` (percent) and `dbm_sum` of `dbm_count` readings. Written with the minutes every `HISTORY_FLUSH_MINUTES`, adding to the hour's row | for the retention, or until the device is removed without its history |
| `wifi_scans` | per device and hour, `readings`: how many of the device's readings had its Wi-Fi add-on, so an access point `seen` in fewer was in range for that part of the hour | as `wifi_hours` |
| `app_uses` | when each app was in use on a phone and when the phone was unlocked, from its [Android app](setup.md#add-an-android-phone), one row each: `device`, `app` (the package name, empty for an unlock), `start` (Unix milliseconds on the phone's clock, which tells a use sent twice), `time` (the start in Unix milliseconds on the hub's clock), `millis` (how long it was in use, 0 for an unlock) and `label` (the app's name). Written when the phone sends them | as `wifi_hours`, or until the hub forgets the phone |
| `wifi_connections` | which Wi-Fi a phone was connected to, from its [Android app](setup.md#add-an-android-phone), one row per connection: `device`, `start` (Unix milliseconds on the phone's clock, which tells a connection sent again), `time` and `end_time` (its start and end in Unix milliseconds on the hub's clock; the end grows while the connection goes on) and `ssid` (the Wi-Fi's name). Written when the phone sends them | `PHONE_RETENTION_DAYS` (default for good), by `end_time`, or until the hub forgets the phone |
| `route_points` | where a phone was, from its [Android app](setup.md#add-an-android-phone) when its *Location route* is on, one row per point: `device`, `phone_time` (Unix milliseconds on the phone's clock, which tells a point sent again), `time` (Unix milliseconds on the hub's clock), `lat` and `lon` (degrees) and `accuracy` (meters, as Android tells it). Written when the phone sends them | `PHONE_RETENTION_DAYS` (default for good), by `time`; when the hub forgets the phone, kept under an id of its own that starts with `removed:` |
| `phone_scans` | each scan of the Wi-Fi networks nearby a phone on its own, from its [Android app](setup.md#add-an-android-phone), so the page can show which networks it found at a point of its route, and which networks all phones heard at each place: `device`, `time` (Unix seconds on the hub's clock) and `networks`, a JSON array of what the page shows of each network (`id`, the access point's hash, left out in scans stored before it was kept, `ssid`, left out when hidden, `signalPercent`, `signalDBm`, `frequencyMHz`, `security`, `generation`, `connected`), the strongest first. About 1 KB per scan, one every 5 minutes or so while the app records. Written when the phone sends its scans, which also go into `wifi_hours` | `PHONE_RETENTION_DAYS` (default for good), by `time`; when the hub forgets the phone, kept under an id of its own that starts with `removed:`, without `connected` |
| `device_scans` | each scan of the Wi-Fi networks nearby a data-only *PC or laptop* with the Wi-Fi add-on, once every 5 minutes, also from while it was away, so the hub can tell where it was: `device`, `time` (Unix seconds on the hub's clock) and `networks`, as in `phone_scans`. Not counted into `wifi_hours` again, as its readings are | `RETENTION_DAYS`, as the device's history, or `PHONE_RETENTION_DAYS` when that is shorter, by `time`; deleted with the device's history when it is removed |
| `hub_devices` | devices added on the page: `id` (from the name they were added with), `name` (as last renamed), `address` (empty for a [phone](architecture.md#phones)), `added` | until removed on the page |
| `hub_kept` | per device removed on the page with *Keep its history* ticked: `device`, whose availability and kind are kept too, and `removed` (Unix seconds). Added again, its `since` in `hub_watched` moves on by the time it was removed, so that time is not counted as available | until a device with the same name is added again, or for the retention, after which its availability, kind, alerts and events are deleted too |
| `buffer` | data-only devices: one row per minute and metric of the device's own usage, `time`, `metric`, `value` | until every hub has fetched it, at most `BUFFER_HOURS` |
| `buffer_scans` | data-only devices with the Wi-Fi add-on: what the device's Wi-Fi heard nearby, once every 5 minutes, also while away, `time` and `networks`, a JSON array of the access points as in a reading's `wifiNearby`, so a hub can tell where a laptop was ([while the hub is away](architecture.md#while-the-hub-is-away)) | until every hub has the minutes up to it, at most `BUFFER_HOURS` |
| `buffer_hubs` | data-only devices: per hub, by the id it sends (so a hub whose address changes, as with IPv6 privacy addresses, keeps one row), `fetched`, the newest minute it has, `sent`, the newest handed to it, and `asked`, when it last asked (Unix seconds) | while it is one of the 16 hubs that asked most recently |
| `buffer_extra_info` | data-only devices: how each of its own [extras](data.md#extras) is described, as `extra_info` without `device` | for `BUFFER_HOURS` after it was last written |
| `away_send` | data-only devices: one row with the [away port](architecture.md#pcs-and-laptops-away-from-home) of the hub that collects from it: the hub's id, `address`, `pin` and the device's `key` | until that hub told no away port for 5 minutes, or another hub that gave its own key replaces it |
| `away_keys` | data-only devices: per hub, by its id, the `key` it gave for its away port and when (`given`) | while it is one of the 16 hubs that gave one most recently |
| `pairing_code` | this device's [pairing code](architecture.md#pairing), which a hub must be given to collect its usage; made at random once, one row | for good |
| `pairing_hubs` | per hub that gave the pairing code, by the id it sends, or that already collected when the device was updated to pairing: `hub`, `paired` (Unix seconds) | for good |
| `hub_pairing_codes` | per other device that was given one on the hub: `device`, `code`, the pairing code the hub sends it, or the one a phone sends the hub | as long as the device is collected from, or kept with its history |
| `hub_pairing_proven` | per other device that took a proof of its pairing code: `device`, `code`, the code it proved, which the hub never sends it itself | until the code is given again, or the device is forgotten |
| `hub_watched` | per other device, since when the hub collects from it | as long as the device is collected from, or kept with its history |
| `hub_outages` | per other device, every time it did not answer: `started`, `ended` (Unix milliseconds) | as long as the device is collected from, or kept with its history |
| `hub_phone_secret` | the secret the hub makes each phone's key from (see [Phones](architecture.md#phones)); made at random once | for good |
| `hub_phone_keys_given` | `key_hash`, a SHA-256 of each phone key the hub gave, as it gives each only once, and of each PC's away key the PC proved it keeps ([PCs and laptops away from home](architecture.md#pcs-and-laptops-away-from-home)); deleted when the phone is allowed to change its hub, when the device is removed, and for a PC when its pairing code is given again on the page | for good |
| `hub_id` | the hub's own id, which it sends to every device, so a device that keeps its minutes for the hub tells it apart from other hubs; made at random once | for good |
| `hub_mesh_nodes` | per node of a router's mesh (an ASUS AiMesh) that the hub shows as a device: `router` (the main router's device id), `node` (the node's hardware address), `device`, `name` and `address`, so the node keeps its device and name across restarts | as long as the main router is in `HUB_ROUTERS` and lists the node, or until the node was missing from its list for an hour |
| `hub_device_kinds` | per other device that is a PC or laptop or a phone: `device`, `kind` (`pc` or `phone`); a device without a row is a server or IoT device | as long as the device is collected from, or kept with its history |
| `alerts` | every [alert](data.md#alerts): `device`, `device_name`, `kind`, `subject`, `level` and `value` (the highest reached), `started`, `ended` (Unix milliseconds, empty while it lasts) | while it lasts, then for the retention, or until the hub forgets its device: removed on the page without its history, taken out of `HUB_DEVICES`, `HUB_ROUTERS` or `HUB_CHECKS`, or removed with its history longer than the retention ago |
| `events` | the reboots and updates of each device, for the [marks on the charts](data.md#events-on-the-charts): `device`, `time` (Unix milliseconds), `kind` (`reboot` or `update`), `detail` (the new version of an update) | for the retention, or until the hub forgets its device, as for `alerts` |
| `change_log` | every change made with the password for changing devices, and every try with a wrong one, for the *Changes made with the password* dialog of the *Devices* menu: `time` (Unix milliseconds), `address` (of the browser), `action`, `device` (its id, or empty) and `detail` (see `GET /api/changes` in [the HTTP API](architecture.md#http-api)). Written with each change | `RETENTION_DAYS`, deleted with each new change |
| `events_seen` | per device, its uptime in seconds and version of den-watcher at a recent reading, and `written` (Unix milliseconds), so a reboot or update while the hub was stopped is noticed at its start; written when they change, and the uptime at most every 10 minutes | one row per device, until the hub forgets it, as for `alerts` |
| `password` | the salt and PBKDF2-SHA256 hash of the password for changing devices, one row at most | until `RESET_PASSWORD=true` |
| `page_layout` | how the page is arranged: the folded categories, the order of the cards, the hidden ones, the pinned ones, the values made into cards, the widths of the cards, whether they are grouped by category and the group each device is in, as JSON in `layout`, one row at most; see `PUT /api/layout` in [the HTTP API](architecture.md#http-api) | until the page changes it |
| `position_places` | the places the phones scanned the Wi-Fi networks at (see `GET /api/wifi/positions` in [the HTTP API](architecture.md#http-api)): where the first scan there was, the newest scan counted to it, the name the user gave it and the place it was merged into | an unnamed place that was not merged, has nothing merged into it and is not kept apart from another, once its newest scan is older than `PHONE_RETENTION_DAYS` (never by default), and one within 100 m of where a phone was in a stretch of its route that is deleted; the next look at the Wi-Fi map starts them again from the scans that are left. IDs are never given twice |
| `position_place_last_id` | the highest ID a place of `position_places` ever had, one row, so a deleted place's ID is not given to a new one | for good |
| `position_places_apart` | pairs of those places the user keeps apart, so the page does not suggest merging them | for good, as are both places of a pair, like a named one, until the user merges them |
| `route_deleted` | the stretches of a phone's route the user deleted: `device`, `start_time` and `end_time` (Unix milliseconds on the hub's clock; the end is at most 10 seconds after the deletion, for a phone's clock a little ahead), so route points, scans and Wi-Fi connections of them the phone sends later are left out, from `wifi_hours` too; a connection that reaches into the stretch is cut at its edge, and one over the whole stretch, or sent again over it, is shown without it. A few bytes per deletion | until the hub forgets the phone |
| `phone_unlinking` | per phone (or, at the start, per id with phone data of no device, as earlier versions left it) whose route and Wi-Fi are being moved to an id of their own as the hub forgets it: `device` and `unlinked`, that id, so a move cut short goes on under the same id at the next start, in the background, and one that failed with the next cleanup; while a row is there, no device is added under its `device` | until the move is done |
| `wifi_places` | the places named on the page under *Wi-Fi nearby*, each with what a device heard there, as JSON in `places`, one row at most; see `PUT /api/wifi/places` in [the HTTP API](architecture.md#http-api) | until the page changes them |
| `survey_floors` | the floors of the [Wi-Fi coverage map](architecture.md#wi-fi-coverage-map): `id`, `name` and `rooms`, a JSON array of each room's name, corner and sides in meters. IDs are never given twice | until the page deletes them |
| `survey_points` | the points measured on them: `id`, `floor`, `x` and `y` (meters), `device` (the phone), `time` (the tap) and `scan_time` (Unix milliseconds on the hub's clock) and `networks`, a JSON array of what the phone heard there (`id`, `box`, `ssid`, `signalDBm`, `frequencyMHz`), the strongest first; the last two are empty until a scan was matched. About 100 bytes per network heard | for good, whatever `PHONE_RETENTION_DAYS`; deleted one by one, with their floor, or with the stretch of the phone's route they were measured in. When the hub forgets the phone, kept under an id of its own that starts with `removed:` |
| `internet_check` | the targets of the [internet check](data.md#internet) chosen on the hub's page, as a JSON array in `targets`, one row at most; none while the defaults apply. See `PUT /api/internet-check` in [the HTTP API](architecture.md#http-api) | until the page changes it |
| `quiet_hours` | the quiet hours for [alerts](data.md#alerts), `start_time` and `end_time` as `HH:MM`, empty while they are off, one row at most; see `PUT /api/quiet-hours` in [the HTTP API](architecture.md#http-api) | until the page changes them |
| `energy_price` | what a kilowatt-hour costs and in which currency, as JSON in `price`, one row at most; see `PUT /api/energy-price` in [the HTTP API](architecture.md#http-api) | until the page changes it |

A minute is one row, not one row per value: the device's and the metric's names, the row's overhead and an index are paid once per minute instead of once per value, which takes about a twentieth of the space and of what is written to the SD card. A value is a float32, about 7 digits, which is more than a chart shows. `history_minutes` uses `(device, time)` as the key, so a device's minutes and the old ones of each device are ranges of it; `samples_hourly` uses `(device, time, metric)`; both are stored without a separate row id, `samples_hourly` with an index by time for deleting old rows. The metric names are listed in [What is kept in the history](data.md#what-is-kept-in-the-history). A new metric or a new device needs no change to the tables. Devices from `HUB_DEVICES` are not stored; they are read from the setting at every start. Their kind is stored, though, which is why it is a table of its own rather than a column of `hub_devices`; it also needs no migration, since a database without the table holds servers only.

## From reading to chart

```mermaid
flowchart LR
    r["Reading every 5 s"] --> m["Memory<br/>last 30 min"]
    m -- "average every minute" --> s[("history_minutes")]
    s -- "added into the hour's average" --> h[("samples_hourly")]
    m -- "ranges up to 30 min,<br/>5 s steps and up" --> chart["Chart"]
    s -- "ranges up to a few days,<br/>1 min steps and up" --> chart
    h -- "longer ranges,<br/>1 h steps and up" --> chart
```

**Writing.** Each device's recorder takes a reading every 5 seconds and keeps the readings of the last 30 minutes in memory. Every minute, at its 55th second (a hub's recorder of another device at second 5 of the next minute, see [While the hub is away](architecture.md#while-the-hub-is-away)), it writes their average to `history_minutes`, at the start of that minute, and, in the same transaction, adds it into the running average of the hour in `samples_hourly`. A value that is in its minute already, as when a hub stored a minute itself and later fetches the device's, is not written again, so it counts once in its hour; only what the minute lacks, such as how long the device took to answer, is added to it. The minutes of all devices wait in memory and are written together every `HISTORY_FLUSH_MINUTES` (default 10, from 1 to 60), in one transaction, with one update of each hour's average per metric instead of one per minute: a write to the database touches the same pages for ten minutes as for one, so the SD card of a Raspberry Pi is written to a tenth as often. Charts, the minutes a hub fetches and the newest time include the minutes that wait; the hourly averages, and so ranges over 5 days, are up to that long behind. A power cut or crash loses the minutes that wait; stopping the program, an update or a backup writes them first. The first reading after a start is not kept, since its CPU usage is the average since the machine booted.

**Reading.** The page opens on the last 30 minutes. A chart asks for a range and gets at most 360 points per metric, each the average over one step:

- Ranges up to 30 minutes come from memory, in steps of 5 seconds or more.
- Longer ranges come from `history_minutes`, in steps of whole minutes.
- As soon as a step would be over 20 minutes (ranges over 5 days), it is made whole hours, and the values come from `samples_hourly`, weighted by `count`, which gives the same averages from 60 times fewer rows. A 7-day range then has 168 points. The first step then has the whole step the range starts in.
- A step that would be over a day (ranges over 360 days), and every step of a range that starts before the retention, is made whole days in UTC, and the values come from `samples_daily`, weighted the same way. That is how the *Long term* ranges (90 days to 5 years) reach back past `RETENTION_DAYS`. The table *Energy use per month* comes from `samples_daily` too: the average power of each day times its `count` of minutes.
- Where memory has a gap of a few missed readings, as after the hub could not reach a device, or does not reach back far enough yet, as after a restart, only the steps of the gap come from the database: each gets the value of its minute there, such as one the hub fetched from the device since. The rest of the range still comes from memory. A minute is stored at its start but averages the readings of the minute before it was stored, so a step right next to a gap can show a value up to about a minute older than its time; it only shapes how the gap is drawn. A short range with no reading in memory at all comes from the database in 1-minute steps, so the chart is never empty.
- Database answers are kept for up to a minute per device and step, so every open tab and every viewer of the hub share one query.

A device that did not answer has no values for that time, which shows as a gap in its chart. While a device does not answer, a range that ends after its newest reading is moved back to end there, keeping its length, so its charts show the last data there is instead of an empty range. The newest reading comes from memory, or after a restart from `history_minutes` (one row of the primary key).

## Retention

`RETENTION_DAYS` (default 30, from 1 to 3650) sets how long values are kept, for every device on the hub alike. Once at start and then once a day, everything older is deleted from `history_minutes`, `samples_hourly`, `wifi_hours`, `wifi_scans` and `app_uses`. It is deleted 5,000 rows at a time, each in a transaction of its own, so a large cleanup (the first after a long downtime, or after shortening `RETENTION_DAYS`) never keeps the recorders from storing for long; afterwards the write-ahead log is shrunk back. Minutes and hours older than the retention are never returned, so values waiting for the next cleanup are not shown: a range that starts before the retention is read from the daily averages instead. The page offers every range on every hub, the *Long term* ones too.

`PHONE_RETENTION_DAYS` (from 1 to 36500, or 0 for good) sets how long where the phones were and the Wi-Fi they were on and scanned, and what the PCs and laptops scanned (at most as long as `RETENTION_DAYS` for those), are kept: `wifi_connections`, `route_points`, `phone_scans`, `device_scans` and the places of `position_places` the user did not name, merge or keep apart. Empty, the default, or 0 keeps them for good, so a phone's route of years ago can still be looked at; the *Delete its route* button under *Location route* on the phone's page deletes one day of it, with the phone's scans and Wi-Fi connections then (one that reaches into the day is cut at its edge), the places of `position_places` where it was that the user told nothing of, and the points of the coverage map measured with it then. With a number, they are deleted with the rest, the same way. It is deleted 5,000 rows at a time, each in a transaction of its own, so a large cleanup (the first after a long downtime, or after shortening `RETENTION_DAYS`) never keeps the recorders from storing for long; afterwards the write-ahead log is shrunk back. The API never returns values older than the retention, so values waiting for the next cleanup are not shown. When more is kept than the longest range the page offers within it (for example 10 days, where the longest is 7 days), the page also offers an *All* range.

Changing `RETENTION_DAYS` or `PHONE_RETENTION_DAYS` takes effect at the next start. Shortening it deletes the older values then; lengthening it cannot bring back what was already deleted.

The daily averages in `samples_daily` are not deleted with the retention: one row per day and metric keeps years of history for about 150 KB per device and year (15 values), so a chart of the last years shows one point per day or more, while minutes and hours go after `RETENTION_DAYS`. They go only with their device, when it is removed on the page without *Keep its history*, and the descriptions of extras stay as long as they have daily averages. Days before the first start of a version with daily averages have them only as far as `samples_hourly` reached then; days while an older version ran are missing.

Alerts and events (reboots and updates) are deleted once they are older than the retention too, checked every hour. Outages and the list of devices are not bound to the retention: they are kept as long as the device is. The one exception is a device removed with its history kept: its availability and kind are kept with it, and deleted once it was removed longer than the retention ago, unless a device with the same name was added again, on the page or in `HUB_DEVICES`.

## Size

Each kept minute is one row of a few bytes per value, and each hour has one row per value. As a guide, measured with a SQLite file filled like a Raspberry Pi's history (15 values per minute: CPU, memory, swap, two temperatures, one disk with read and write, three network cards, GPU), at about 6.5 bytes per value and minute:

| Values per device | Per day | 30 days | 365 days |
| --- | --- | --- | --- |
| 15 (a Raspberry Pi) | about 140 KB | about 4 MB | about 50 MB |
| 30 (a PC with more disks and cards) | about 280 KB | about 8 MB | about 100 MB |

A hub's file is the sum over its devices. A data-only device's buffer holds only minutes, no hours, and normally just one; while the hub cannot reach it, it grows with one row per value, up to `BUFFER_HOURS`: about 3 MB for a PC's 24 hours, about 20 MB for a week. `HISTORY_MAX_ENTRIES` (default 64) caps how many disks, sensors, network cards and GPUs each a device can add, and how many groups of extras and values per group, so one device with hundreds of virtual network cards cannot fill the disk. Each extra with `history: true` counts as one more value per device, at most 8 × `HISTORY_MAX_ENTRIES` (512) of them, and metric names are at most 256 bytes long.

Deleted rows leave free pages in the file, which SQLite reuses for new values; the file does not shrink on its own. The write-ahead log (`den-watcher.db-wal`) does: after a cleanup that deleted more than 5,000 rows it is truncated.

Metric names are never deleted from `history_metrics`; a device whose extras are named after things that come and go (containers, say) adds a name of about 30 bytes for each new one.

## Updates to the layout

The file's layout version is kept in SQLite's `user_version`. When a new version of den-watcher changes the layout:

1. It copies the file to `den-watcher.db.backup` next to it, replacing an older copy; not for version 3, see below.
2. It updates the file in one transaction.

An older version refuses to start on a file a newer version has changed, instead of damaging it, and says so in its log. To go back, put the old version and the `.backup` copy in place.

| Version | Change |
| --- | --- |
| 1 | the first layout: `samples`, plus the hub and password tables created when first used |
| 2 | adds `samples_hourly` and fills it from the values already kept |
| 3 | stores a minute as one row in `history_minutes` instead of one row per value in `samples` |

> **No way back from version 3 (den-watcher 3.0.0) without losing the history.** Once 3.0.0 has started on a file, earlier versions refuse it, and there is no `.backup` copy to go back to. Before updating a hub to 3.0.0, download a backup of its database (**Download backup** under *Devices* › *Backup*, see [Backups](#backups)); to go back to an earlier version later, put that file in place, which loses what was recorded since.

Version 3 moves the values already kept when the program starts, one device and one day at a time, and drops `samples` after the last one. It makes no copy of the file first: nothing is deleted before everything is converted, and a start that is cut short goes on with the first day it had not converted. The hub does not answer while it runs: it took 3 seconds for a file of 130 MB on a PC, and takes longer on a Raspberry Pi, in proportion to the size of the file. Afterwards the file shrinks to a twentieth of its size, if the temporary folder has room for a copy of what is kept; otherwise it keeps its size and the free space is reused. It needs room for the new rows next to the old ones while it runs.

## Backups

The file holds everything a device keeps: history, added devices with their addresses, outages, alerts and the password hash. It holds no router passwords: those are kept apart (see [Show the router](setup.md#5-show-the-router)). Still, keep a backup private, as it tells which devices are on the network and where.

The easiest way is the hub's *Devices* menu: *Backup* › **Download backup** asks for the password, like a change to the devices, and the browser saves the file as `den-watcher-<date>.db`. The hub makes a consistent copy with SQLite's `VACUUM INTO` while it keeps recording, into a temporary file next to the database (`.den-watcher-backup-*.db`), and deletes that once it is sent, or could not be; one left by a stop in between is deleted at the next start. The copy needs as much free space next to the database as the database takes without its free pages. Before a password is chosen, the first backup chooses it, as the first change does. A data-only device has no page and offers none; its file only holds the minutes the hub has not fetched yet.

To restore, stop den-watcher, put the downloaded file in place of the database under its name (`den-watcher.db`), delete the `-wal` and `-shm` files next to it, and start it again.

By hand, copy the file while den-watcher is stopped, or use SQLite's `.backup` command while it runs. With Docker:

```bash
docker compose stop
docker run --rm -v den-watcher_data:/data -v "$PWD":/backup alpine cp /data/den-watcher.db /backup/
docker compose start
```

The volume's name is the folder of `compose.yaml` followed by `_data`: `den-watcher_data` above. `docker volume ls` lists it.

A copy of a hub's file carries the hub's id (`hub_id`). Restoring it on the same hub is fine. When the copy starts a second hub while the first one still runs, both send the same id, and a data-only device takes them for one hub: it deletes the minutes either has fetched, so the other misses them while it cannot reach the device. Give the second hub an id of its own by deleting the row while it is stopped; it makes a new one at its next start. The image has no `sqlite3`, so with Docker:

```bash
docker compose stop
docker run --rm -v den-watcher_data:/data alpine sh -c 'apk add -q sqlite && sqlite3 /data/den-watcher.db "DELETE FROM hub_id"'
docker compose start
```

For the Linux service or Windows, stop it and run `sqlite3 den-watcher.db "DELETE FROM hub_id"` on the file in `DATABASE_PATH`.
