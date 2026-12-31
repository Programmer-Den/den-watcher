import { Device, LOCAL_DEVICE } from '../app/devices/devices';
import { Extra, ExtraInfo, ExtraUnit } from '../app/metrics/extras';
import { Snapshot, Throttling, TimeZone } from '../app/metrics/metrics';
import { System } from '../app/metrics/system';
import { descriptions, pingReachability } from './descriptions';

/**
 * The made-up devices of the demo: a Raspberry Pi as the hub, and Windows and
 * Linux PCs and servers on the same network. Each one reports what the real
 * backend reports on that kind of machine, from values that drift smoothly
 * over time, so the live values and the history agree.
 */

const GB = 1024 ** 3;
const TB = 1024 ** 4;

/** The values of one moment, keyed like the history's series: "cpu", "disk:/", "network.receive:eth0" and so on. */
export type Values = Record<string, number>;

export interface DemoMachine {
  device: Device;
  os: 'linux' | 'windows';
  cores: number;
  maxClockMHz: number;
  memoryBytes: number;
  swapBytes?: number;
  disks: { path: string; totalBytes: number }[];
  /** Interfaces without traffic values are listed as idle, like the extra adapters of Windows PCs. */
  network: { name: string; addresses?: string[]; linkMbps?: number }[];
  gpus?: { name: string; memoryBytes?: number }[];
  fans?: string[];
  /** Values beyond the fixed ones; each value comes from values() as "extra:<group>/<value>", texts are fixed. */
  extras?: Extra[];
  throttling?: Throttling;
  /** What the machine is; routers and checks do not tell it. */
  system?: System;
  /** Linux laptops report the battery's power and health too. */
  batteryDetails?: boolean;
  /** Servers keep their clocks in UTC; the other devices use the visitor's time zone. */
  utc?: boolean;
  /**
   * A router the hub reads with its login, as an ASUS one: CPU per core, memory, traffic per port
   * and Wi-Fi band, temperatures and clients, but no disks, clock, load, version or time zone.
   */
  router?: boolean;
  /** A thing the hub only checks for whether it answers, such as a printer: no usage at all. */
  checked?: boolean;
  /** A device that stays on its charger, so its battery is always plugged in. */
  onCharger?: boolean;
  bootedDaysAgo: number;
  /** For a device that answers only part of the day, such as a laptop that sleeps at night. */
  online?: (t: number) => boolean;
  /**
   * The values at t, in Unix seconds. With a step, as for a long history range, changes
   * much faster than the step are left out, since averages over the step smooth them out.
   */
  values: (t: number, step: number) => Values;
}

/** When the page was opened, in Unix seconds. */
const openedAt = Math.floor(Date.now() / 1000);

/** A number from 0 to 1 for each whole number i, the same every time. */
function hash(i: number, seed: number): number {
  let h = Math.imul(i ^ Math.imul(seed, 0x9e3779b1), 0x27d4eb2d);
  h ^= h >>> 15;
  h = Math.imul(h, 0x85ebca6b);
  h ^= h >>> 13;
  return (h >>> 0) / 4294967296;
}

/** A value from -1 to 1 that changes smoothly, about once per period seconds. */
export function drift(t: number, period: number, seed: number): number {
  const x = t / period;
  const i = Math.floor(x);
  const f = x - i;
  const s = f * f * (3 - 2 * f);
  return (hash(i, seed) * (1 - s) + hash(i + 1, seed) * s) * 2 - 1;
}

/** base plus several drifts, each [amplitude, period], kept within min and max. */
function vary(
  t: number,
  step: number,
  seed: number,
  base: number,
  min: number,
  max: number,
  ...swings: [number, number][]
): number {
  const value = swings.reduce(
    (sum, [amplitude, period], i) =>
      sum + amplitude * Math.min(1, period / Math.max(1, step)) * drift(t, period, seed * 31 + i),
    base,
  );
  return Math.min(max, Math.max(min, value));
}

/** The hour of the day at t, from 0 to 24, in the visitor's time zone. */
function hourOf(t: number): number {
  return ((((t - new Date(t * 1000).getTimezoneOffset() * 60) / 3600) % 24) + 24) % 24;
}

/** 1 in the middle of the working day and 0 at night. */
function workday(t: number): number {
  return Math.max(0, Math.sin(((hourOf(t) - 7) / 12) * Math.PI));
}

/** A battery that runs down over about four hours and charges in about one and a half. */
function batteryPercent(t: number): number {
  const cycle = 5.5 * 3600;
  const phase = (((t + 9000) % cycle) + cycle) % cycle;
  const discharge = 4 * 3600;
  return phase < discharge
    ? 98 - (phase / discharge) * 78
    : 20 + ((phase - discharge) / (cycle - discharge)) * 78;
}

function charging(t: number): boolean {
  return batteryPercent(t + 60) > batteryPercent(t);
}

const cpuPackageLabels = { de: 'CPU-Paket 0', fr: 'Processeur 0', es: 'Procesador 0' };
const memoryLabels = { de: 'Arbeitsspeicher', fr: 'Mémoire', es: 'Memoria' };

/** A value of an add-on that keeps its history, with its label in English and other languages. */
function addOnValue(id: string, unit: ExtraUnit, label: string, labels: Record<string, string>) {
  return { id, label, labels, unit, history: true };
}

/** The status texts of the internet check, in English and other languages. */
const internetConnected = {
  text: 'Connected',
  texts: { de: 'Verbunden', fr: 'Connecté', es: 'Conectado' },
};

/**
 * The internet check as a device reports it, connected now; its values come from
 * internetValues(). answeredBy is the target that answered, or undefined for a phone, which
 * tells Android's own check and no response time.
 */
function internetCheck(answeredBy?: string): Extra[] {
  const description = answeredBy
    ? {
        description:
          'Whether this device reaches the internet. Every 30 seconds it opens a connection to github.com:443, then 9.9.9.9:443 and closes it at once, sending nothing. Online is the share of checks that got through.',
        descriptions: {
          de: 'Ob dieses Gerät das Internet erreicht. Alle 30 Sekunden öffnet es eine Verbindung zu github.com:443, dann 9.9.9.9:443 und schließt sie sofort, ohne etwas zu senden. Online ist der Anteil der Prüfungen, die durchkamen.',
          fr: 'Si cet appareil atteint Internet. Toutes les 30 secondes, il ouvre une connexion vers github.com:443, puis 9.9.9.9:443 et la ferme aussitôt, sans rien envoyer. En ligne est la part des vérifications réussies.',
          es: 'Si este dispositivo llega a Internet. Cada 30 segundos abre una conexión con github.com:443, luego 9.9.9.9:443 y la cierra enseguida, sin enviar nada. En línea es la parte de las comprobaciones que pasaron.',
        },
      }
    : {
        description:
          "Whether the phone reaches the internet, as Android's own check of its network finds it. Online is the share of the time it did.",
        descriptions: {
          de: 'Ob das Handy das Internet erreicht, wie Androids eigene Prüfung des Netzes es feststellt. Online ist der Anteil der Zeit, in der es das tat.',
          fr: "Si le téléphone atteint Internet, d'après la vérification du réseau faite par Android. En ligne est la part du temps où c'était le cas.",
          es: 'Si el teléfono llega a Internet, según la comprobación de la red que hace Android. En línea es la parte del tiempo en que lo hizo.',
        },
      };
  const items: Extra['items'] = [
    {
      id: 'status',
      label: 'Status',
      labels: { de: 'Status', fr: 'État', es: 'Estado' },
      unit: 'text',
      ...internetConnected,
    },
    addOnValue('online', 'percent', 'Online', { de: 'Online', fr: 'En ligne', es: 'En línea' }),
  ];
  if (answeredBy) {
    items.push(
      addOnValue('response-time', 'milliseconds', 'Response time', {
        de: 'Antwortzeit',
        fr: 'Temps de réponse',
        es: 'Tiempo de respuesta',
      }),
      {
        id: 'answered-by',
        label: 'Answered by',
        labels: { de: 'Antwort von', fr: 'Réponse de', es: 'Respuesta de' },
        unit: 'text',
        text: answeredBy,
      },
    );
  }
  return [
    {
      id: 'internet',
      title: 'Internet',
      titles: { de: 'Internet', fr: 'Internet', es: 'Internet' },
      ...description,
      items,
    },
  ];
}

/** When the demo's internet was down: for 7 minutes, ending 18 minutes before the page opened. */
const internetOutage: [number, number] = [openedAt - 25 * 60, openedAt - 18 * 60];

/**
 * The values of internetCheck(): online is the share of the time from t to t + step the
 * internet answered, so the outage shows as a dip; the response time, with responseMs, only
 * for a device that measures it.
 */
function internetValues(t: number, step: number, seed: number, responseMs?: number): Values {
  const span = Math.max(1, step);
  const down = Math.max(0, Math.min(t + span, internetOutage[1]) - Math.max(t, internetOutage[0]));
  const values: Values = { 'extra:internet/online': 100 * (1 - Math.min(1, down / span)) };
  if (responseMs !== undefined && down < span) {
    values['extra:internet/response-time'] = vary(
      t,
      step,
      seed,
      responseMs,
      3,
      500,
      [4, 120],
      [3, 3600],
    );
  }
  return values;
}

/** What the power add-on reports, with the given values; their watts come from values() as "extra:power/<id>". */
function powerAddOn(
  items: { id: string; label: string; labels?: Record<string, string> }[],
): Extra[] {
  return [
    {
      id: 'power',
      title: 'Power',
      titles: { de: 'Leistungsaufnahme', fr: 'Consommation', es: 'Consumo' },
      items: items.map((item) => ({ ...item, unit: 'watts', history: true })),
    },
  ];
}

/** What Den-Watcher itself uses, as the backend reports it; its values come from ownValues(). */
function ownUsage(): Extra[] {
  const item = (
    id: string,
    label: string,
    labels: Record<string, string>,
    unit: ExtraUnit,
    history = false,
  ) => ({ id, label, labels, unit, history });
  return [
    {
      id: 'den-watcher',
      title: 'Den-Watcher itself',
      titles: { de: 'Den-Watcher selbst', fr: 'Den-Watcher lui-même', es: 'El propio Den-Watcher' },
      items: [
        item('cpu', 'CPU', {}, 'percent', true),
        item('memory', 'Memory', memoryLabels, 'bytes', true),
        item('read', 'Read', { de: 'Gelesen', fr: 'Lecture', es: 'Lectura' }, 'bytesPerSecond'),
        item(
          'written',
          'Written',
          { de: 'Geschrieben', fr: 'Écriture', es: 'Escritura' },
          'bytesPerSecond',
        ),
        item(
          'database',
          'Database',
          { de: 'Datenbank', fr: 'Base de données', es: 'Base de datos' },
          'bytes',
        ),
        item(
          'programs',
          'Programs',
          { de: 'Programme', fr: 'Programmes', es: 'Programas' },
          'number',
        ),
      ],
    },
  ];
}

/**
 * The values of ownUsage(): programs of Den-Watcher running, each holding about 12 MB, and a
 * database of about databaseBytes, which stays the same size once it keeps all the days it should.
 */
function ownValues(
  t: number,
  step: number,
  seed: number,
  programs: number,
  databaseBytes: number,
): Values {
  return {
    'extra:den-watcher/cpu': vary(t, step, seed, 0.25 * programs, 0.05, 100, [0.1 * programs, 60]),
    'extra:den-watcher/memory': vary(t, step, seed + 1, 12e6 * programs, 1e6, 1e9, [2e6, 900]),
    'extra:den-watcher/read': vary(t, step, seed + 2, 400, 0, 1e9, [400, 60]),
    'extra:den-watcher/written': vary(t, step, seed + 3, 30e3, 0, 1e9, [20e3, 60]),
    'extra:den-watcher/database': databaseBytes * (1 + 0.01 * drift(t, 86400, seed + 4)),
    'extra:den-watcher/programs': programs,
  };
}

/** What the pressure add-on reports; its percentages come from values() as "extra:pressure/<id>". */
function pressureAddOn(): Extra[] {
  return [
    {
      id: 'pressure',
      title: 'Pressure',
      titles: { de: 'Engpässe', fr: 'Saturation', es: 'Saturación' },
      items: [
        addOnValue('cpu-some', 'percent', 'CPU: tasks waiting', {
          de: 'CPU: Prozesse warten',
          fr: 'Processeur : tâches en attente',
          es: 'CPU: tareas en espera',
        }),
        addOnValue('memory-some', 'percent', 'Memory: tasks waiting', {
          de: 'Arbeitsspeicher: Prozesse warten',
          fr: 'Mémoire : tâches en attente',
          es: 'Memoria: tareas en espera',
        }),
        addOnValue('memory-full', 'percent', 'Memory: all tasks stalled', {
          de: 'Arbeitsspeicher: alle Prozesse blockiert',
          fr: 'Mémoire : toutes les tâches bloquées',
          es: 'Memoria: todas las tareas bloqueadas',
        }),
        addOnValue('io-some', 'percent', 'Disks and I/O: tasks waiting', {
          de: 'Datenträger und E/A: Prozesse warten',
          fr: 'Disques et E/S : tâches en attente',
          es: 'Discos y E/S: tareas en espera',
        }),
        addOnValue('io-full', 'percent', 'Disks and I/O: all tasks stalled', {
          de: 'Datenträger und E/A: alle Prozesse blockiert',
          fr: 'Disques et E/S : toutes les tâches bloquées',
          es: 'Discos y E/S: todas las tareas bloqueadas',
        }),
      ],
    },
  ];
}

/** What the gpu add-on reports of one NVIDIA GPU; its values come from gpuAddOnValues(). */
function gpuAddOn(performanceState: string): Extra[] {
  const item = (
    id: string,
    label: string,
    labels: Record<string, string>,
    unit: ExtraUnit,
    history: boolean,
  ) => ({ id: `0-${id}`, label, labels, unit, history });
  return [
    {
      id: 'gpu',
      title: 'Graphics card',
      titles: { de: 'Grafikkarte', fr: 'Carte graphique', es: 'Tarjeta gráfica' },
      items: [
        item('fan', 'Fan', { de: 'Lüfter', fr: 'Ventilateur', es: 'Ventilador' }, 'percent', true),
        item(
          'graphics-clock',
          'Graphics clock (MHz)',
          {
            de: 'Grafiktakt (MHz)',
            fr: 'Fréquence graphique (MHz)',
            es: 'Frecuencia gráfica (MHz)',
          },
          'number',
          true,
        ),
        item(
          'memory-clock',
          'Memory clock (MHz)',
          {
            de: 'Speichertakt (MHz)',
            fr: 'Fréquence mémoire (MHz)',
            es: 'Frecuencia de memoria (MHz)',
          },
          'number',
          true,
        ),
        item(
          'encoder',
          'Video encoder',
          { de: 'Video-Encoder', fr: 'Encodeur vidéo', es: 'Codificador de vídeo' },
          'percent',
          true,
        ),
        item(
          'decoder',
          'Video decoder',
          { de: 'Video-Decoder', fr: 'Décodeur vidéo', es: 'Decodificador de vídeo' },
          'percent',
          true,
        ),
        {
          ...item(
            'performance-state',
            'Performance state',
            { de: 'Leistungszustand', fr: 'État de performance', es: 'Estado de rendimiento' },
            'text',
            false,
          ),
          text: performanceState,
        },
        item(
          'power-limit',
          'Power limit',
          { de: 'Leistungsgrenze', fr: 'Limite de puissance', es: 'Límite de potencia' },
          'watts',
          false,
        ),
      ],
    },
  ];
}

/** What the inodes add-on reports for the given mount points; their percentages come from values() as "extra:inodes/<id>". */
function inodesAddOn(items: { id: string; label: string }[]): Extra[] {
  return [
    {
      id: 'inodes',
      title: 'Inodes (files) in use',
      titles: {
        de: 'Belegte Inodes (Dateien)',
        fr: 'Inodes (fichiers) utilisés',
        es: 'Inodos (archivos) en uso',
      },
      items: items.map((item) => ({ ...item, unit: 'percent', history: true })),
    },
  ];
}

/** The I/O pressure of pressureAddOn(), with "all tasks stalled" a share of "tasks waiting", whose time it is part of. */
function ioPressure(some: number, fullShare: number): Record<string, number> {
  return { 'extra:pressure/io-some': some, 'extra:pressure/io-full': some * fullShare };
}

/** The values of gpuAddOn() at a GPU usage of gpu percent. */
function gpuAddOnValues(
  gpu: number,
  maxClockMHz: number,
  memoryClockMHz: number,
  powerLimitWatts: number,
  video: number,
): Record<string, number> {
  return {
    'extra:gpu/0-fan': gpu < 15 ? 0 : 30 + gpu * 0.4,
    'extra:gpu/0-graphics-clock': Math.round(210 + (maxClockMHz - 210) * Math.min(1, gpu / 40)),
    'extra:gpu/0-memory-clock': gpu < 5 ? 405 : memoryClockMHz,
    'extra:gpu/0-encoder': video,
    'extra:gpu/0-decoder': video * 0.6,
    'extra:gpu/0-power-limit': powerLimitWatts,
  };
}

/**
 * What the kernel add-on reports, in groups of values of a similar size, as the add-on writes them; its values
 * come from values() as "extra:<group>/<id>", from kernelValues().
 */
function kernelAddOn(): Extra[] {
  return [
    {
      id: 'kernel',
      title: 'Kernel',
      titles: { de: 'Kernel', fr: 'Noyau', es: 'Núcleo' },
      items: [
        addOnValue('context-switches', 'perSecond', 'Context switches', {
          de: 'Kontextwechsel',
          fr: 'Changements de contexte',
          es: 'Cambios de contexto',
        }),
        addOnValue('interrupts', 'perSecond', 'Interrupts', {
          de: 'Interrupts',
          fr: 'Interruptions',
          es: 'Interrupciones',
        }),
      ],
    },
    {
      id: 'kernel-processes',
      title: 'Kernel: processes',
      titles: { de: 'Kernel: Prozesse', fr: 'Noyau : processus', es: 'Núcleo: procesos' },
      items: [
        addOnValue('new-processes', 'perSecond', 'New processes and threads', {
          de: 'Neue Prozesse und Threads',
          fr: 'Nouveaux processus et threads',
          es: 'Procesos e hilos nuevos',
        }),
      ],
    },
    {
      id: 'kernel-in-use',
      title: 'Kernel: in use',
      titles: { de: 'Kernel: belegt', fr: 'Noyau : utilisés', es: 'Núcleo: en uso' },
      items: [
        addOnValue('open-files', 'number', 'Open files', {
          de: 'Offene Dateien',
          fr: 'Fichiers ouverts',
          es: 'Archivos abiertos',
        }),
        addOnValue('sockets', 'number', 'Sockets in use', {
          de: 'Belegte Sockets',
          fr: 'Sockets utilisés',
          es: 'Sockets en uso',
        }),
      ],
    },
    {
      id: 'kernel-tcp',
      title: 'Kernel: TCP',
      titles: { de: 'Kernel: TCP', fr: 'Noyau : TCP', es: 'Núcleo: TCP' },
      items: [
        addOnValue('tcp-established', 'number', 'Established TCP connections', {
          de: 'Aufgebaute TCP-Verbindungen',
          fr: 'Connexions TCP établies',
          es: 'Conexiones TCP establecidas',
        }),
        addOnValue('tcp-retransmissions', 'perSecond', 'TCP retransmissions', {
          de: 'TCP-Neuübertragungen',
          fr: 'Retransmissions TCP',
          es: 'Retransmisiones TCP',
        }),
      ],
    },
  ];
}

/** The kernel add-on's values at t for a machine with the given CPU usage, scaled by size (1 for a Raspberry Pi). */
function kernelValues(t: number, step: number, seed: number, cpu: number, size: number): Values {
  const count = (base: number, swing: number, period: number, i: number) =>
    Math.round(vary(t, step, seed + i, base * size, 0, 1e9, [swing * size, period]));
  return {
    'extra:kernel/context-switches': (900 + cpu * 60) * size + count(0, 200, 30, 0),
    'extra:kernel/interrupts': (700 + cpu * 35) * size + count(0, 150, 30, 1),
    'extra:kernel-processes/new-processes':
      vary(t, step, seed + 2, 1 + cpu * 0.08, 0, 1e6, [1, 60]) * size,
    'extra:kernel-in-use/open-files': count(1400, 150, 3600, 3),
    'extra:kernel-in-use/sockets': count(160, 20, 1800, 4),
    'extra:kernel-tcp/tcp-established': count(12, 6, 900, 5),
    'extra:kernel-tcp/tcp-retransmissions': vary(t, step, seed + 6, 0.2, 0, 1e6, [0.3, 120]) * size,
  };
}

/** A connected Bluetooth device as the add-on shows it: its name, and its battery in percent or its kind. */
type BluetoothDevice = [
  id: string,
  name: string,
  battery: number | Record<'en' | 'de' | 'fr' | 'es', string>,
];

const bluetoothKinds = {
  headphones: { en: 'Headphones', de: 'Kopfhörer', fr: 'Casque', es: 'Auriculares' },
  watch: { en: 'Watch', de: 'Uhr', fr: 'Montre', es: 'Reloj' },
  keyboard: { en: 'Keyboard', de: 'Tastatur', fr: 'Clavier', es: 'Teclado' },
  gameController: {
    en: 'Game controller',
    de: 'Gamecontroller',
    fr: 'Manette de jeu',
    es: 'Mando de juego',
  },
};

/**
 * What the Bluetooth add-on reports: how many devices are connected, from values() as "extra:bluetooth/connected", and
 * a row per connected device with its battery, or its kind where it tells no battery, whose id is a checksum of its address.
 * The count values() reports now should match the rows, as the rows are the devices connected now.
 */
function bluetoothAddOn(devices: BluetoothDevice[]): Extra[] {
  return [
    {
      id: 'bluetooth',
      title: 'Bluetooth',
      items: [
        {
          id: 'connected',
          label: 'Connected devices',
          labels: {
            de: 'Verbundene Geräte',
            fr: 'Appareils connectés',
            es: 'Dispositivos conectados',
          },
          unit: 'number',
          history: true,
        },
        ...devices.map(([id, label, battery]): Extra['items'][number] => {
          const { en, ...texts } =
            typeof battery === 'number'
              ? {
                  en: `Battery ${battery}%`,
                  de: `Akku ${battery} %`,
                  fr: `Batterie ${battery} %`,
                  es: `Batería ${battery} %`,
                }
              : battery;
          return { id: `device-${id}`, label, unit: 'text', text: en, texts };
        }),
      ],
    },
  ];
}

/** A network nearby, as the Wi-Fi add-on gathers its access points; see wifiNetworksGroup(). */
interface DemoWifiNetwork {
  /** The id its values start with, from its name, as the add-on makes it. */
  id: string;
  ssid: string;
  /** The frequency of its strongest access point's channel, and the channel's width, in MHz. */
  mhz: number;
  width?: number;
  /** The other bands its access points use. */
  also?: string[];
  security: string;
  /** What else the system tells: Windows the signal in dBm and the Wi-Fi generation, NetworkManager the fastest rate. */
  dBm?: number;
  generation?: string;
  rateMbps?: number;
  accessPoints?: number;
}

/** The channel and band of a frequency in MHz, as the add-on names them. */
function wifiChannel(mhz: number): [number, string] {
  if (mhz < 2500) return [mhz === 2484 ? 14 : (mhz - 2407) / 5, '2.4 GHz'];
  if (mhz <= 5925) return [(mhz - 5000) / 5, '5 GHz'];
  return [mhz === 5935 ? 2 : (mhz - 5950) / 5, '6 GHz'];
}

/**
 * The card of the networks nearby the Wi-Fi add-on reports: how many are in range and hidden, the one connected to, and
 * per network, in a section named after it, its signal, channel, security and details, translated as the add-on does.
 * The counts and signals come from values() as "extra:wifi-networks/in-range", "/hidden" and "/<id>-signal".
 */
function wifiNetworksGroup(networks: DemoWifiNetwork[], connected?: string): Extra {
  const languages = ['de', 'fr', 'es'] as const;
  const text = (en: string, texts: Record<string, string> = {}) => ({
    text: en,
    texts: Object.fromEntries(languages.map((l) => [l, texts[l] ?? en])),
  });
  const items: Extra['items'] = [
    {
      id: 'in-range',
      label: 'Networks in range',
      labels: { de: 'Netze in Reichweite', fr: 'Réseaux à portée', es: 'Redes al alcance' },
      unit: 'number',
      history: true,
    },
    {
      id: 'hidden',
      label: 'Hidden networks',
      labels: { de: 'Versteckte Netze', fr: 'Réseaux masqués', es: 'Redes ocultas' },
      unit: 'number',
    },
  ];
  if (connected) {
    items.push({
      id: 'connected',
      label: 'Connected to',
      labels: { de: 'Verbunden mit', fr: 'Connecté à', es: 'Conectado a' },
      unit: 'text',
      text: connected,
    });
  }
  for (const n of [...networks].sort((a, b) => a.ssid.localeCompare(b.ssid))) {
    const value = (suffix: string, what: string, whats: Record<string, string>) => ({
      id: `${n.id}-${suffix}`,
      label: `${n.ssid}: ${what}`,
      labels: Object.fromEntries(languages.map((l) => [l, `${n.ssid}: ${whats[l]}`])),
      section: n.ssid,
    });
    const [channel, band] = wifiChannel(n.mhz);
    const decimal = (bands: string) => bands.replaceAll('2.4', '2,4');
    const channelParts = [`${channel}`, band, ...(n.width ? [`${n.width} MHz`] : [])].join(' · ');
    const also = n.also?.join(', ');
    const details = {
      en: [] as string[],
      de: [] as string[],
      fr: [] as string[],
      es: [] as string[],
    };
    const add = (en: string, de = en, fr = en, es = en) => {
      details.en.push(en);
      details.de.push(de);
      details.fr.push(fr);
      details.es.push(es);
    };
    if (n.dBm !== undefined) add(`${n.dBm} dBm`);
    if (n.generation) add(n.generation);
    if (n.rateMbps) {
      const r = n.rateMbps;
      add(`up to ${r} Mbit/s`, `bis ${r} Mbit/s`, `jusqu'à ${r} Mbit/s`, `hasta ${r} Mbit/s`);
    }
    if (n.accessPoints && n.accessPoints > 1) {
      const c = n.accessPoints;
      add(
        `${c} access points`,
        `${c} Zugangspunkte`,
        `${c} points d'accès`,
        `${c} puntos de acceso`,
      );
    }
    items.push(
      {
        ...value('signal', 'signal', { de: 'Signal', fr: 'signal', es: 'señal' }),
        unit: 'percent',
        history: true,
      },
      {
        ...value('channel', 'channel', { de: 'Kanal', fr: 'canal', es: 'canal' }),
        unit: 'text',
        ...text(
          also ? `${channelParts} (also ${also})` : channelParts,
          also
            ? {
                de: `${decimal(channelParts)} (auch ${decimal(also)})`,
                fr: `${decimal(channelParts)} (aussi ${decimal(also)})`,
                es: `${decimal(channelParts)} (también ${decimal(also)})`,
              }
            : { de: decimal(channelParts), fr: decimal(channelParts), es: decimal(channelParts) },
        ),
      },
      {
        ...value('security', 'security', { de: 'Sicherheit', fr: 'sécurité', es: 'seguridad' }),
        unit: 'text',
        ...(n.security === 'Open'
          ? text('Open', { de: 'Offen', fr: 'Ouvert', es: 'Abierta' })
          : text(n.security)),
      },
    );
    if (details.en.length > 0) {
      items.push({
        ...value('details', 'details', { de: 'Details', fr: 'détails', es: 'detalles' }),
        unit: 'text',
        ...text(details.en.join(' · '), {
          de: details.de.join(' · '),
          fr: details.fr.join(' · '),
          es: details.es.join(' · '),
        }),
      });
    }
  }
  return {
    id: 'wifi-networks',
    title: 'Nearby Wi-Fi networks',
    titles: {
      de: 'WLAN-Netze in der Nähe',
      fr: 'Réseaux Wi-Fi à proximité',
      es: 'Redes Wi-Fi cercanas',
    },
    items,
  };
}

/** The networks around the house, as NetworkManager on the hub tells them. */
const NEARBY_NETWORKS: DemoWifiNetwork[] = [
  {
    id: 'den',
    ssid: 'Den',
    mhz: 5180,
    width: 80,
    also: ['2.4 GHz'],
    security: 'WPA2/WPA3',
    rateMbps: 1201,
    accessPoints: 3,
  },
  { id: 'den-guest', ssid: 'Den-Guest', mhz: 2437, width: 20, security: 'WPA2', rateMbps: 144 },
  {
    id: 'fritz-box-7590-kl',
    ssid: 'FRITZ!Box 7590 KL',
    mhz: 5500,
    width: 80,
    also: ['2.4 GHz'],
    security: 'WPA2',
    rateMbps: 866,
    accessPoints: 2,
  },
  {
    id: 'telekom-8c21f0',
    ssid: 'Telekom-8C21F0',
    mhz: 6115,
    width: 160,
    also: ['2.4 GHz', '5 GHz'],
    security: 'WPA3',
    rateMbps: 2402,
    accessPoints: 3,
  },
  {
    id: 'vodafone-hotspot',
    ssid: 'Vodafone Hotspot',
    mhz: 2462,
    width: 20,
    security: 'Open',
    rateMbps: 72,
  },
  {
    id: 'direct-4a-hp-laserjet',
    ssid: 'DIRECT-4A-HP LaserJet',
    mhz: 2437,
    security: 'WPA2',
    rateMbps: 72,
  },
];

/** The same networks as Windows on the laptop tells them, which it is connected to the first of. */
const LAPTOP_NETWORKS: DemoWifiNetwork[] = [
  { ...NEARBY_NETWORKS[0], rateMbps: undefined, dBm: -51, generation: 'Wi-Fi 6' },
  { ...NEARBY_NETWORKS[1], rateMbps: undefined, dBm: -55, generation: 'Wi-Fi 6' },
  { ...NEARBY_NETWORKS[2], rateMbps: undefined, dBm: -71, generation: 'Wi-Fi 5' },
  { ...NEARBY_NETWORKS[3], rateMbps: undefined, dBm: -77, generation: 'Wi-Fi 6E' },
  { ...NEARBY_NETWORKS[4], rateMbps: undefined, dBm: -83, generation: 'Wi-Fi 4' },
];

/** The signals of the networks nearby the hub, in percent, by id. */
const HUB_SIGNALS: Record<string, number> = {
  den: 64,
  'den-guest': 58,
  'fritz-box-7590-kl': 34,
  'telekom-8c21f0': 22,
  'vodafone-hotspot': 28,
  'direct-4a-hp-laserjet': 46,
};

/** The same at the laptop, by the window. */
const LAPTOP_SIGNALS: Record<string, number> = {
  den: 98,
  'den-guest': 90,
  'fritz-box-7590-kl': 58,
  'telekom-8c21f0': 46,
  'vodafone-hotspot': 34,
};

/**
 * The values of the networks nearby: how many are in range, the hidden ones, and each one's signal in percent around
 * base, the neighbours' coming and going. A network that is out of range has no signal, so its chart has a gap.
 */
function wifiNetworkValues(
  t: number,
  step: number,
  seed: number,
  signals: Record<string, number>,
  hidden: number,
): Values {
  const values: Values = {};
  let inRange = 0;
  for (const [i, [id, base]] of Object.entries(signals).entries()) {
    // The weakest dropped out now and then, for about an hour; all are in range now.
    if (t < openedAt - 3600 && base < 40 && hash(Math.floor(t / 3600), seed + i) < 0.3) continue;
    values[`extra:wifi-networks/${id}-signal`] = vary(
      t,
      step,
      seed + i,
      base,
      1,
      100,
      [6, 300],
      [8, 3600],
    );
    inRange++;
  }
  values['extra:wifi-networks/in-range'] = inRange;
  values['extra:wifi-networks/hidden'] = hidden;
  return values;
}

/**
 * What the Wi-Fi add-on reports for the interface name: on Linux its name, which is its id too, on Windows the
 * adapter's description, with the interface's GUID as id. Its values come from values() as "extra:wifi/<id>-quality"
 * and "-signal"; only the quality keeps its history, as the signal is below 0. Without a name, as on a hub on a cable,
 * no interface is connected, so it reports only the networks nearby, when there are any.
 */
function wifiAddOn(
  name?: string,
  id = name,
  networks: DemoWifiNetwork[] = [],
  connected?: string,
): Extra[] {
  const nearby = networks.length > 0 ? [wifiNetworksGroup(networks, connected)] : [];
  if (name === undefined) return nearby;
  // Like the add-on, a name too long for a label of 80 characters is cut so what the value is stays whole.
  const label = (what: string) =>
    name.length + 1 + what.length <= 80
      ? `${name} ${what}`
      : `${name.slice(0, 78 - what.length).trimEnd()}… ${what}`;
  return [
    {
      id: 'wifi',
      title: 'Wi-Fi',
      titles: { de: 'WLAN', fr: 'Wi-Fi', es: 'Wi-Fi' },
      items: [
        {
          id: `${id}-quality`,
          label: label('link quality'),
          labels: {
            de: label('Verbindungsqualität'),
            fr: label('qualité du lien'),
            es: label('calidad del enlace'),
          },
          unit: 'percent',
          history: true,
        },
        {
          id: `${id}-signal`,
          label: label('signal (dBm)'),
          labels: {
            de: label('Signal (dBm)'),
            fr: label('signal (dBm)'),
            es: label('señal (dBm)'),
          },
          unit: 'number',
        },
      ],
    },
    ...nearby,
  ];
}

/** The groups the memory add-on puts its values in, each with values of a similar size, as the add-on does. */
const memoryGroups: { id: string; title: string; titles: Record<string, string>; ids: string[] }[] =
  [
    {
      id: 'memory',
      title: 'Memory details',
      titles: { de: 'Speicherdetails', fr: 'Détails de la mémoire', es: 'Detalles de la memoria' },
      ids: ['slab', 'shared', 'page-tables', 'pool-paged', 'pool-nonpaged'],
    },
    {
      id: 'memory-committed',
      title: 'Memory: committed',
      titles: { de: 'Speicher: zugesagt', fr: 'Mémoire : engagée', es: 'Memoria: comprometida' },
      ids: ['committed'],
    },
    {
      id: 'memory-writeback',
      title: 'Memory: waiting to be written',
      titles: {
        de: 'Speicher: ungeschrieben',
        fr: 'Mémoire : pas encore écrite',
        es: 'Memoria: sin escribir',
      },
      ids: ['dirty', 'writeback', 'modified'],
    },
    {
      id: 'memory-faults',
      title: 'Memory: page faults',
      titles: {
        de: 'Speicher: Seitenfehler',
        fr: 'Mémoire : défauts de page',
        es: 'Memoria: fallos de página',
      },
      ids: ['page-faults'],
    },
    {
      id: 'memory-disk',
      title: 'Memory: disk access',
      titles: {
        de: 'Speicher: Plattenzugriffe',
        fr: 'Mémoire : accès disque',
        es: 'Memoria: accesos al disco',
      },
      ids: ['major-page-faults', 'page-reads', 'swap-in', 'swap-out', 'paged-in', 'paged-out'],
    },
  ];

/** Puts the memory add-on's items in its groups, leaving out groups without items. */
function inMemoryGroups(items: Extra['items']): Extra[] {
  return memoryGroups
    .map(({ id, title, titles, ids }) => ({
      id,
      title,
      titles,
      items: items.filter((item) => ids.includes(item.id)),
    }))
    .filter((group) => group.items.length > 0);
}

/** The group of the memory add-on that holds the value id, for its metric "extra:<group>/<id>". */
function memoryMetric(id: string): string {
  return `extra:${memoryGroups.find((group) => group.ids.includes(id))?.id}/${id}`;
}

/** Turns the memory add-on's values by id into values by metric. */
function memoryMetrics(values: Record<string, number>): Record<string, number> {
  return Object.fromEntries(Object.entries(values).map(([id, value]) => [memoryMetric(id), value]));
}

/** What the memory add-on reports; its values come from memoryValues(). */
function memoryAddOn(): Extra[] {
  return inMemoryGroups([
    addOnValue('dirty', 'bytes', 'Dirty (waiting to be written)', {
      de: 'Ungeschrieben (Dirty)',
      fr: 'Modifiée, pas encore écrite (Dirty)',
      es: 'Modificada, sin escribir (Dirty)',
    }),
    addOnValue('writeback', 'bytes', 'Being written back', {
      de: 'Wird geschrieben (Writeback)',
      fr: "En cours d'écriture (Writeback)",
      es: 'Escribiéndose (Writeback)',
    }),
    addOnValue('slab', 'bytes', 'Kernel caches (slab)', {
      de: 'Kernel-Caches (Slab)',
      fr: 'Caches du noyau (slab)',
      es: 'Cachés del núcleo (slab)',
    }),
    addOnValue('shared', 'bytes', 'Shared memory', {
      de: 'Gemeinsamer Speicher',
      fr: 'Mémoire partagée',
      es: 'Memoria compartida',
    }),
    addOnValue('page-tables', 'bytes', 'Page tables', {
      de: 'Seitentabellen',
      fr: 'Tables de pages',
      es: 'Tablas de páginas',
    }),
    addOnValue('committed', 'bytes', 'Committed', {
      de: 'Zugesagt (Committed)',
      fr: 'Engagée (Committed)',
      es: 'Comprometida (Committed)',
    }),
    addOnValue('page-faults', 'perSecond', 'Page faults', {
      de: 'Seitenfehler',
      fr: 'Défauts de page',
      es: 'Fallos de página',
    }),
    addOnValue('major-page-faults', 'perSecond', 'Major page faults (read from disk)', {
      de: 'Schwere Seitenfehler (von der Platte)',
      fr: 'Défauts de page majeurs (lus sur disque)',
      es: 'Fallos de página mayores (leídos del disco)',
    }),
    addOnValue('swap-in', 'bytesPerSecond', 'Swapped in', {
      de: 'Aus dem Swap gelesen',
      fr: 'Lu depuis le swap',
      es: 'Leído del swap',
    }),
    addOnValue('swap-out', 'bytesPerSecond', 'Swapped out', {
      de: 'In den Swap geschrieben',
      fr: 'Écrit dans le swap',
      es: 'Escrito en el swap',
    }),
  ]);
}

/**
 * The memory add-on's values for a machine with memoryBytes of memory, busy
 * by load (0 to 1), from seeds seed to seed + 9.
 */
function memoryValues(
  t: number,
  step: number,
  seed: number,
  memoryBytes: number,
  load: number,
): Record<string, number> {
  const m = memoryBytes;
  return memoryMetrics({
    dirty: vary(t, step, seed, m * (0.0005 + 0.004 * load), 0, m, [m * 0.001, 30]),
    writeback: vary(t, step, seed + 1, m * 0.0002 * load, 0, m, [m * 0.0002, 20]),
    slab: vary(t, step, seed + 2, m * 0.03, 0, m, [m * 0.005, 3600]),
    shared: vary(t, step, seed + 3, m * 0.01, 0, m, [m * 0.003, 1800]),
    'page-tables': vary(t, step, seed + 4, m * 0.002 * (1 + load), 0, m, [m * 0.0005, 600]),
    committed: vary(t, step, seed + 5, m * (0.4 + 0.3 * load), 0, 2 * m, [m * 0.05, 900]),
    'page-faults': vary(t, step, seed + 6, 800 + 40e3 * load, 0, 1e7, [600, 30]),
    'major-page-faults': vary(t, step, seed + 7, 0.5 + 20 * load, 0, 1e5, [1, 60]),
    'swap-in': vary(t, step, seed + 8, 0, 0, 1e9, [4e3, 300]),
    'swap-out': vary(t, step, seed + 9, 0, 0, 1e9, [6e3, 600]),
  });
}

/**
 * What the memory add-on reports on Windows, from the Memory performance
 * counters; its values come from windowsMemoryValues().
 */
function windowsMemoryAddOn(): Extra[] {
  return inMemoryGroups([
    addOnValue('modified', 'bytes', 'Modified (waiting to be written)', {
      de: 'Geändert, ungeschrieben (Modified)',
      fr: 'Modifiée, pas encore écrite (Modified)',
      es: 'Modificada, sin escribir (Modified)',
    }),
    addOnValue('pool-paged', 'bytes', 'Kernel paged pool', {
      de: 'Kernel-Pool, auslagerbar',
      fr: 'Pool paginé du noyau',
      es: 'Bloque paginado del núcleo',
    }),
    addOnValue('pool-nonpaged', 'bytes', 'Kernel nonpaged pool', {
      de: 'Kernel-Pool, nicht auslagerbar',
      fr: 'Pool non paginé du noyau',
      es: 'Bloque no paginado del núcleo',
    }),
    addOnValue('committed', 'bytes', 'Committed', {
      de: 'Zugesagt (Committed)',
      fr: 'Engagée (Committed)',
      es: 'Comprometida (Committed)',
    }),
    addOnValue('page-faults', 'perSecond', 'Page faults', {
      de: 'Seitenfehler',
      fr: 'Défauts de page',
      es: 'Fallos de página',
    }),
    addOnValue('page-reads', 'perSecond', 'Disk reads for page faults', {
      de: 'Lesezugriffe für Seitenfehler',
      fr: 'Lectures disque pour défauts de page',
      es: 'Lecturas de disco por fallos de página',
    }),
    addOnValue('paged-in', 'bytesPerSecond', 'Paged in (page file and mapped files)', {
      de: 'Eingelagert (Auslagerungsdatei und Dateien)',
      fr: "Pages lues (fichier d'échange et fichiers)",
      es: 'Páginas leídas (archivo de paginación y archivos)',
    }),
    addOnValue('paged-out', 'bytesPerSecond', 'Paged out (page file and mapped files)', {
      de: 'Ausgelagert (Auslagerungsdatei und Dateien)',
      fr: "Pages écrites (fichier d'échange et fichiers)",
      es: 'Páginas escritas (archivo de paginación y archivos)',
    }),
  ]);
}

/**
 * The Windows memory add-on's values for a machine with memoryBytes of
 * memory, busy by load (0 to 1), from seeds seed to seed + 7.
 */
function windowsMemoryValues(
  t: number,
  step: number,
  seed: number,
  memoryBytes: number,
  load: number,
): Record<string, number> {
  const m = memoryBytes;
  return memoryMetrics({
    modified: vary(t, step, seed, m * (0.002 + 0.006 * load), 0, m, [m * 0.002, 60]),
    'pool-paged': vary(t, step, seed + 1, m * 0.008, 0, m, [m * 0.001, 3600]),
    'pool-nonpaged': vary(t, step, seed + 2, m * 0.004, 0, m, [m * 0.0005, 3600]),
    committed: vary(t, step, seed + 3, m * (0.5 + 0.3 * load), 0, 2 * m, [m * 0.05, 900]),
    'page-faults': vary(t, step, seed + 4, 2e3 + 30e3 * load, 0, 1e7, [1500, 30]),
    'page-reads': vary(t, step, seed + 5, 2 + 30 * load, 0, 1e5, [3, 60]),
    'paged-in': vary(t, step, seed + 6, 50e3 + 2e6 * load, 0, 1e9, [200e3, 120]),
    'paged-out': vary(t, step, seed + 7, 10e3 * load, 0, 1e9, [30e3, 600]),
  });
}

const portsLabels = { de: 'Offene Ports', fr: 'Ports en écoute', es: 'Puertos en escucha' };

/**
 * What the ports add-on reports for the given ports, each as protocol, number
 * and addresses; their count comes from values() as "extra:ports/count".
 */
function portsAddOn(ports: ['tcp' | 'udp', number, string][]): Extra[] {
  return [
    {
      id: 'ports',
      title: 'Listening ports',
      titles: portsLabels,
      items: [
        addOnValue('count', 'number', 'Listening ports', portsLabels),
        ...ports.map(([protocol, port, addresses]) => ({
          id: `${protocol}-${port}`,
          label: `${protocol.toUpperCase()} ${port}`,
          unit: 'text' as const,
          text: addresses,
        })),
      ],
    },
  ];
}

/** The values the smart add-on reports for a disk, with their unit and labels as the add-on writes them. */
const smartValues = {
  temperature: {
    label: 'Temperature',
    labels: { de: 'Temperatur', fr: 'Température', es: 'Temperatura' },
    unit: 'celsius',
  },
  'power-on-hours': {
    label: 'Power-on hours',
    labels: {
      de: 'Betriebsstunden',
      fr: 'Heures de fonctionnement',
      es: 'Horas de funcionamiento',
    },
    unit: 'number',
  },
  reallocated: {
    label: 'Reallocated sectors',
    labels: { de: 'Ersetzte Sektoren', fr: 'Secteurs réalloués', es: 'Sectores reasignados' },
    unit: 'number',
  },
  'media-errors': {
    label: 'Media errors',
    labels: { de: 'Medienfehler', fr: 'Erreurs de support', es: 'Errores de medio' },
    unit: 'number',
  },
  used: {
    label: 'Wear',
    labels: { de: 'Verschleiß', fr: 'Usure', es: 'Desgaste' },
    unit: 'percent',
  },
} as const;

const passedLabels = {
  de: 'SMART-Prüfung bestanden',
  fr: 'Contrôle SMART réussi',
  es: 'Comprobación SMART superada',
};

/** When the smart add-on last read the disks before t: it reads them every 30 minutes. */
function smartReadAt(t: number): number {
  return Math.floor(t / 1800) * 1800;
}

/** Puts the disk before a label and each of its translations, and makes it the section, as the smart add-on does. */
function diskLabels(disk: string, label: string, labels: Record<string, string>) {
  return {
    section: disk,
    label: `${disk}: ${label}`,
    labels: Object.fromEntries(Object.entries(labels).map(([code, l]) => [code, `${disk}: ${l}`])),
  };
}

/**
 * What the smart add-on reports for the given disks: whether each one passes its own check, in a
 * group of its own, and the numbers it reports, which come from values() as "extra:smart/<disk id>-<value>". The id is
 * the disk's serial number, as the add-on keys each disk on it.
 */
function smartAddOn(
  disks: { id: string; name: string; values: (keyof typeof smartValues)[] }[],
): Extra[] {
  return [
    {
      id: 'smart-checks',
      title: 'SMART checks',
      titles: { de: 'SMART-Prüfungen', fr: 'Contrôles SMART', es: 'Comprobaciones SMART' },
      items: disks.map((disk) => ({
        id: `${disk.id}-health`,
        ...diskLabels(disk.name, 'SMART check passed', passedLabels),
        unit: 'text' as const,
        text: '✓',
      })),
    },
    {
      id: 'smart',
      title: 'Disk health',
      titles: { de: 'Laufwerkszustand', fr: 'Santé des disques', es: 'Salud de los discos' },
      items: disks.flatMap((disk) =>
        disk.values.map((value) => ({
          id: `${disk.id}-${value}`,
          ...diskLabels(disk.name, smartValues[value].label, smartValues[value].labels),
          unit: smartValues[value].unit,
          history: true,
        })),
      ),
    },
  ];
}

/**
 * What the containers add-on reports for the given containers, each under its name; their
 * values come from values() as "extra:containers-cpu/<name>" in percent and
 * "extra:containers-memory/<name>" in bytes.
 */
function containersAddOn(names: string[]): Extra[] {
  return [
    {
      id: 'containers-cpu',
      title: 'Containers: CPU',
      titles: { de: 'Container: CPU', fr: 'Conteneurs : processeur', es: 'Contenedores: CPU' },
      items: names.map((name) => ({ id: name, label: name, unit: 'percent', history: true })),
    },
    {
      id: 'containers-memory',
      title: 'Containers: memory',
      titles: {
        de: 'Container: Arbeitsspeicher',
        fr: 'Conteneurs : mémoire',
        es: 'Contenedores: memoria',
      },
      items: names.map((name) => ({ id: name, label: name, unit: 'bytes', history: true })),
    },
  ];
}

/**
 * What the processes add-on reports: the busiest processes by CPU and by memory, each as [pid, name]. Their values
 * come from values() as "extra:processes-cpu/pid-<pid>" and "extra:processes-memory/pid-<pid>", and snapshotOf()
 * sorts them busiest first, as the add-on does.
 */
function processesAddOn(cpu: [number, string][], memory: [number, string][]): Extra[] {
  const items = (processes: [number, string][], unit: 'percent' | 'bytes') =>
    processes.map(([pid, name]) => ({ id: `pid-${pid}`, label: name, unit, history: false }));
  return [
    {
      id: 'processes-cpu',
      title: 'Top processes by CPU',
      titles: {
        de: 'Prozesse mit der meisten CPU-Last',
        fr: 'Processus les plus gourmands en CPU',
        es: 'Procesos con más uso de CPU',
      },
      items: items(cpu, 'percent'),
    },
    {
      id: 'processes-memory',
      title: 'Top processes by memory',
      titles: {
        de: 'Prozesse mit dem meisten Arbeitsspeicher',
        fr: 'Processus les plus gourmands en mémoire',
        es: 'Procesos con más uso de memoria',
      },
      items: items(memory, 'bytes'),
    },
  ];
}

/** The values of the processes add-on: each process's share of cpu, and its memory, keyed by pid. */
function processValues(
  cpu: number,
  shares: Record<number, number>,
  memory: Record<number, number>,
): Values {
  const values: Values = {};
  for (const [pid, share] of Object.entries(shares)) {
    values[`extra:processes-cpu/pid-${pid}`] = cpu * share;
  }
  for (const [pid, bytes] of Object.entries(memory)) {
    values[`extra:processes-memory/pid-${pid}`] = bytes;
  }
  return values;
}

const piHub: DemoMachine = {
  device: LOCAL_DEVICE,
  os: 'linux',
  system: {
    os: 'Debian GNU/Linux 13 (trixie)',
    kernel: '6.12.47+rpt-rpi-2712',
    architecture: 'aarch64',
    cpu: 'Cortex-A76',
    model: 'Raspberry Pi 5 Model B Rev 1.0',
  },
  cores: 4,
  maxClockMHz: 2400,
  memoryBytes: 8 * GB,
  swapBytes: 0.5 * GB,
  disks: [
    { path: '/', totalBytes: 117 * GB },
    { path: '/mnt/usb', totalBytes: 932 * GB },
  ],
  network: [{ name: 'eth0', addresses: ['192.168.1.10'], linkMbps: 1000 }, { name: 'wlan0' }],
  gpus: [{ name: 'VideoCore VII' }],
  fans: ['pwmfan'],
  throttling: { now: [], sinceBoot: ['softTemperatureLimit'] },
  extras: [
    ...powerAddOn([
      {
        id: 'raspberry-pi',
        label: 'Raspberry Pi (total)',
        labels: {
          de: 'Raspberry Pi (gesamt)',
          fr: 'Raspberry Pi (total)',
          es: 'Raspberry Pi (total)',
        },
      },
    ]),
    ...inodesAddOn([
      { id: 'root', label: '/' },
      { id: 'mnt-usb', label: '/mnt/usb' },
    ]),
    ...pressureAddOn(),
    ...kernelAddOn(),
    ...memoryAddOn(),
    // On a cable, so its Wi-Fi only sees the networks nearby.
    ...wifiAddOn(undefined, undefined, NEARBY_NETWORKS),
    ...bluetoothAddOn([
      ['3f9a61c2', 'JBL Flip 6', 55],
      ['a40c7e19', 'Keychron K3', bluetoothKinds.keyboard],
    ]),
    ...portsAddOn([
      ['tcp', 22, '0.0.0.0, ::'],
      ['tcp', 9393, '0.0.0.0'],
      ['udp', 68, '0.0.0.0'],
      ['udp', 5353, '0.0.0.0, ::'],
    ]),
    ...processesAddOn(
      [
        [812, 'den-watcher'],
        [655, 'dockerd'],
        [1432, 'pihole-FTL'],
        [610, 'containerd'],
        [1, 'systemd'],
        [433, 'systemd-journald'],
      ],
      [
        [655, 'dockerd'],
        [1432, 'pihole-FTL'],
        [812, 'den-watcher'],
        [610, 'containerd'],
        [433, 'systemd-journald'],
        [1, 'systemd'],
      ],
    ),
    ...internetCheck('github.com:443'),
    ...ownUsage(),
  ],
  bootedDaysAgo: 12.3,
  values: (t, step) => {
    const cpu = vary(t, step, 1, 9, 1, 100, [5, 40], [4, 600], [3, 7200]);
    return {
      cpu,
      memory: vary(t, step, 2, 38, 0, 100, [3, 900], [2, 86400]),
      swap: vary(t, step, 3, 4, 0, 100, [2, 86400]),
      'temperature:cpu_thermal': 44 + cpu * 0.35 + vary(t, step, 4, 0, -5, 5, [2, 300]),
      'disk:/': vary(t, step, 5, 21, 0, 100, [0.3, 86400 * 5]),
      // Recordings fill the USB disk by about 1.6 % (15 GB) a day, so it is full in under two weeks.
      'disk:/mnt/usb': vary(t, step, 6, 79 + (1.6 * (t - openedAt)) / 86400, 0, 100, [0.3, 86400]),
      'disk.read:/': vary(t, step, 7, 40e3, 0, 1e9, [35e3, 60]),
      'disk.write:/': vary(t, step, 8, 180e3, 0, 1e9, [150e3, 30]),
      'disk.read:/mnt/usb': vary(t, step, 9, 5e3, 0, 1e9, [5e3, 120]),
      'disk.write:/mnt/usb': vary(t, step, 10, 175e3, 0, 1e9, [55e3, 90]),
      'network.receive:eth0': vary(t, step, 11, 90e3, 0, 1e9, [60e3, 30], [30e3, 900]),
      'network.send:eth0': vary(t, step, 12, 35e3, 0, 1e9, [25e3, 45]),
      'gpu:VideoCore VII': vary(t, step, 13, 3, 0, 100, [3, 120]),
      'extra:power/raspberry-pi': 2.6 + cpu * 0.045,
      ...internetValues(t, step, 15, 21),
      'extra:inodes/root': vary(t, step, 14, 9, 0, 100, [0.2, 86400 * 5]),
      'extra:inodes/mnt-usb': vary(t, step, 15, 3, 0, 100, [0.1, 86400 * 9]),
      'extra:pressure/cpu-some': Math.max(0, cpu * 0.12 - 0.3),
      'extra:pressure/memory-some': 0,
      'extra:pressure/memory-full': 0,
      // The SD card makes the Pi wait for I/O now and then.
      ...ioPressure(vary(t, step, 301, 1.5, 0, 100, [2, 120]), 0.5),
      ...kernelValues(t, step, 900, cpu, 1),
      ...memoryValues(t, step, 140, 8 * GB, cpu / 100),
      // The keyboard stays connected; the speaker comes and goes, and is on now.
      'extra:bluetooth/connected':
        t >= openedAt - 40 * 60 ? 2 : 1 + Math.round(hash(Math.floor(t / 1800), 140)),
      'extra:ports/count': 4,
      ...wifiNetworkValues(t, step, 400, HUB_SIGNALS, 2),
      ...processValues(
        cpu,
        { 812: 0.3, 655: 0.18, 1432: 0.12, 610: 0.08, 1: 0.03, 433: 0.02 },
        { 655: 92e6, 1432: 61e6, 812: 38e6, 610: 34e6, 433: 21e6, 1: 12e6 },
      ),
      // The program and its eight add-ons; the hub keeps the history of every device.
      ...ownValues(t, step, 320, 9, 180e6),
    };
  },
};

const windowsPc: DemoMachine = {
  device: {
    id: 'windows-pc',
    kind: 'pc',
    name: 'Windows PC',
    address: '192.168.1.21:9393',
    removable: true,
  },
  os: 'windows',
  system: {
    os: 'Microsoft Windows 11 Pro 24H2',
    kernel: '10.0.26100.6584',
    architecture: 'x86_64',
    cpu: 'AMD Ryzen 7 7700X 8-Core Processor',
    maker: 'Micro-Star International Co., Ltd.',
    model: 'MS-7E26',
  },
  cores: 16,
  maxClockMHz: 4700,
  memoryBytes: 32 * GB,
  swapBytes: 4.75 * GB,
  disks: [
    { path: 'C:\\', totalBytes: 931 * GB },
    { path: 'D:\\', totalBytes: 1.82 * TB },
  ],
  network: [
    { name: 'Ethernet', addresses: ['192.168.1.21'], linkMbps: 2500 },
    { name: 'WLAN', addresses: ['192.168.1.121'] },
    { name: 'Bluetooth-Netzwerkverbindung' },
    { name: 'vEthernet (WSL)', addresses: ['172.23.80.1'] },
    { name: 'OpenVPN Data Channel Offload' },
  ],
  gpus: [{ name: 'NVIDIA GeForce RTX 4070', memoryBytes: 12 * GB }],
  extras: [
    ...gpuAddOn('P2'),
    // Windows tells a device's kind but not its battery.
    ...bluetoothAddOn([
      ['6e2f04ab', 'WH-1000XM4', bluetoothKinds.headphones],
      ['b18d5c73', 'MX Keys', bluetoothKinds.keyboard],
    ]),
    ...internetCheck('github.com:443'),
  ],
  bootedDaysAgo: 0.4,
  values: (t, step) => {
    const busy = workday(t);
    const gpu = vary(t, step, 21, 8 + 35 * busy, 0, 100, [25, 1800], [10, 60]);
    return {
      cpu: vary(t, step, 22, 6 + 22 * busy, 1, 100, [12, 30], [8, 900]),
      memory: vary(t, step, 23, 41 + 15 * busy, 0, 100, [6, 1200]),
      swap: vary(t, step, 24, 11, 0, 100, [4, 7200]),
      ...internetValues(t, step, 31, 19),
      'disk:C:\\': vary(t, step, 25, 63, 0, 100, [0.5, 86400 * 4]),
      'disk:D:\\': vary(t, step, 26, 78, 0, 100, [1, 86400 * 7]),
      'disk.read:C:\\': vary(t, step, 27, 2e6 * busy + 300e3, 0, 2e9, [1.5e6, 20]),
      'disk.write:C:\\': vary(t, step, 28, 1e6 * busy + 200e3, 0, 2e9, [900e3, 25]),
      'disk.read:D:\\': vary(t, step, 29, 400e3 * busy, 0, 2e9, [3e6, 300]),
      'disk.write:D:\\': vary(t, step, 30, 100e3, 0, 2e9, [500e3, 400]),
      'network.receive:Ethernet': vary(
        t,
        step,
        31,
        600e3 + 3e6 * busy,
        0,
        3e8,
        [2.5e6, 120],
        [500e3, 15],
      ),
      'network.send:Ethernet': vary(t, step, 32, 120e3 + 300e3 * busy, 0, 3e8, [200e3, 60]),
      'network.receive:vEthernet (WSL)': vary(t, step, 33, 4e3, 0, 1e9, [4e3, 300]),
      'network.send:vEthernet (WSL)': vary(t, step, 34, 2e3, 0, 1e9, [2e3, 300]),
      'gpu:NVIDIA GeForce RTX 4070': gpu,
      'gpu.memory:NVIDIA GeForce RTX 4070': 18 + gpu * 0.5,
      ...gpuAddOnValues(gpu, 2475, 10501, 200, vary(t, step, 35, 4 * busy, 0, 100, [6, 900])),
      // The keyboard stays connected; the headphones join in the working day, and are on now.
      'extra:bluetooth/connected': t >= openedAt - 40 * 60 || busy > 0.3 ? 2 : 1,
    };
  },
};

/** The interface GUID of the Windows laptop's Wi-Fi adapter, which the Wi-Fi add-on keeps its values by. */
const WINDOWS_WIFI = '5c3e9a1f7b2d4e68a0c4d91f2b8e6a37';

const windowsLaptop: DemoMachine = {
  device: {
    id: 'windows-laptop',
    kind: 'pc',
    name: 'Windows laptop',
    address: '192.168.1.34:9393',
    removable: true,
  },
  os: 'windows',
  system: {
    os: 'Microsoft Windows 11 Home 24H2',
    kernel: '10.0.26100.6584',
    architecture: 'aarch64',
    cpu: 'Snapdragon(R) X Elite - X1E78100 - Qualcomm(R) Oryon(TM) CPU',
    maker: 'Microsoft Corporation',
    model: 'Microsoft Surface Laptop, 7th Edition',
  },
  cores: 12,
  maxClockMHz: 3400,
  memoryBytes: 16 * GB,
  swapBytes: 2.5 * GB,
  disks: [{ path: 'C:\\', totalBytes: 476 * GB }],
  network: [
    { name: 'WLAN', addresses: ['192.168.1.34'] },
    { name: 'Bluetooth-Netzwerkverbindung' },
    { name: 'LAN-Verbindung* 1' },
  ],
  gpus: [{ name: 'Qualcomm Adreno X1-85 GPU' }],
  extras: wifiAddOn(
    'Qualcomm FastConnect 7800 Wi-Fi 7 High Band Simultaneous (HBS) Network Adapter',
    WINDOWS_WIFI,
    LAPTOP_NETWORKS,
    'Den',
  ),
  bootedDaysAgo: 2.1,
  values: (t, step) => ({
    cpu: vary(t, step, 41, 14, 1, 100, [10, 20], [8, 600]),
    memory: vary(t, step, 42, 58, 0, 100, [7, 1500]),
    swap: vary(t, step, 43, 9, 0, 100, [3, 7200]),
    battery: batteryPercent(t),
    'disk:C:\\': vary(t, step, 44, 52, 0, 100, [0.5, 86400 * 3]),
    'disk.read:C:\\': vary(t, step, 45, 700e3, 0, 2e9, [600e3, 20]),
    'disk.write:C:\\': vary(t, step, 46, 400e3, 0, 2e9, [350e3, 30]),
    'network.receive:WLAN': vary(t, step, 47, 400e3, 0, 1e9, [350e3, 40], [200e3, 600]),
    'network.send:WLAN': vary(t, step, 48, 60e3, 0, 1e9, [50e3, 30]),
    'gpu:Qualcomm Adreno X1-85 GPU': vary(t, step, 49, 9, 0, 100, [7, 90]),
    ...wifiValues(WINDOWS_WIFI, vary(t, step, 50, -62, -88, -40, [5, 90], [6, 3600]), 'windows'),
    ...wifiNetworkValues(t, step, 420, LAPTOP_SIGNALS, 1),
  }),
};

const windowsServer: DemoMachine = {
  device: {
    id: 'windows-server',
    kind: 'server',
    name: 'Windows Server',
    address: '192.168.1.5:9393',
  },
  os: 'windows',
  system: {
    os: 'Microsoft Windows Server 2025 Standard 24H2',
    kernel: '10.0.26100.6584',
    architecture: 'x86_64',
    cpu: 'Intel(R) Xeon(R) E-2378 CPU @ 2.60GHz',
    maker: 'Dell Inc.',
    model: 'PowerEdge T350',
  },
  cores: 8,
  maxClockMHz: 3000,
  memoryBytes: 64 * GB,
  swapBytes: 8 * GB,
  disks: [
    { path: 'C:\\', totalBytes: 237 * GB },
    { path: 'E:\\', totalBytes: 7.28 * TB },
  ],
  network: [
    { name: 'Ethernet 1', addresses: ['192.168.1.5'], linkMbps: 10000 },
    { name: 'Ethernet 2', addresses: ['10.0.0.5'], linkMbps: 10000 },
    { name: 'Ethernet 3' },
    { name: 'Ethernet 4' },
  ],
  extras: [...windowsMemoryAddOn(), ...ownUsage()],
  utc: true,
  bootedDaysAgo: 23.6,
  values: (t, step) => {
    const busy = workday(t);
    return {
      cpu: vary(t, step, 51, 12 + 18 * busy, 1, 100, [8, 60], [6, 1200]),
      memory: vary(t, step, 52, 71, 0, 100, [4, 3600], [3, 86400]),
      swap: vary(t, step, 53, 6, 0, 100, [2, 86400]),
      'disk:C:\\': vary(t, step, 54, 48, 0, 100, [0.5, 86400 * 6]),
      'disk:E:\\': vary(t, step, 55, 64, 0, 100, [2, 86400 * 10]),
      'disk.read:C:\\': vary(t, step, 56, 300e3, 0, 2e9, [250e3, 30]),
      'disk.write:C:\\': vary(t, step, 57, 600e3, 0, 2e9, [400e3, 20]),
      'disk.read:E:\\': vary(t, step, 58, 4e6 + 20e6 * busy, 0, 2e9, [8e6, 120]),
      'disk.write:E:\\': vary(t, step, 59, 1e6 + 6e6 * busy, 0, 2e9, [3e6, 180]),
      'network.receive:Ethernet 1': vary(t, step, 60, 1.5e6 + 6e6 * busy, 0, 1e9, [3e6, 60]),
      'network.send:Ethernet 1': vary(t, step, 61, 3e6 + 22e6 * busy, 0, 1e9, [10e6, 90]),
      'network.receive:Ethernet 2': vary(t, step, 62, 800e3, 0, 1e9, [600e3, 300]),
      'network.send:Ethernet 2': vary(t, step, 63, 300e3, 0, 1e9, [250e3, 300]),
      ...windowsMemoryValues(t, step, 170, 64 * GB, busy),
      // The program, the add-on host and the memory add-on.
      ...ownValues(t, step, 330, 3, 25e6),
    };
  },
};

const linuxDesktop: DemoMachine = {
  device: {
    id: 'linux-desktop',
    kind: 'pc',
    name: 'Linux desktop',
    address: '192.168.1.22:9393',
    removable: true,
  },
  os: 'linux',
  // The board's firmware names only its maker, with a placeholder for the model.
  system: {
    os: 'Fedora Linux 43 (Workstation Edition)',
    kernel: '6.17.4-300.fc43.x86_64',
    architecture: 'x86_64',
    cpu: 'AMD Ryzen 5 7600X 6-Core Processor',
    maker: 'ASUS',
  },
  cores: 12,
  maxClockMHz: 5400,
  memoryBytes: 32 * GB,
  swapBytes: 8 * GB,
  disks: [
    { path: '/', totalBytes: 915 * GB },
    { path: '/home', totalBytes: 1.79 * TB },
  ],
  network: [
    { name: 'enp5s0', addresses: ['192.168.1.22'], linkMbps: 1000 },
    { name: 'wlp4s0' },
    { name: 'docker0', addresses: ['172.17.0.1'] },
  ],
  gpus: [{ name: 'AMD Radeon RX 7800 XT', memoryBytes: 16 * GB }],
  extras: bluetoothAddOn([
    ['5d21b8e4', 'WH-1000XM5', 70],
    ['c7e03a95', 'MX Master 3S', 85],
    ['9b46f1d0', 'Xbox Controller', bluetoothKinds.gameController],
  ]),
  bootedDaysAgo: 1.2,
  values: (t, step) => {
    const busy = workday(t);
    const cpu = vary(t, step, 71, 5 + 25 * busy, 1, 100, [15, 45], [8, 1200]);
    const gpu = vary(t, step, 72, 4 + 30 * busy, 0, 100, [25, 2400], [8, 60]);
    return {
      cpu,
      memory: vary(t, step, 73, 34 + 20 * busy, 0, 100, [5, 1800]),
      swap: vary(t, step, 74, 2, 0, 100, [2, 86400]),
      'temperature:k10temp Tctl': 42 + cpu * 0.4 + vary(t, step, 75, 0, -5, 5, [2, 120]),
      'temperature:amdgpu edge': 38 + gpu * 0.35,
      'temperature:nvme Composite': 38 + vary(t, step, 76, 0, -10, 10, [4, 900]),
      'disk:/': vary(t, step, 77, 37, 0, 100, [0.5, 86400 * 4]),
      'disk:/home': vary(t, step, 78, 58, 0, 100, [1, 86400 * 8]),
      'disk.read:/': vary(t, step, 79, 500e3 + 3e6 * busy, 0, 3e9, [2e6, 30]),
      'disk.write:/': vary(t, step, 80, 300e3 + 1e6 * busy, 0, 3e9, [800e3, 40]),
      'disk.read:/home': vary(t, step, 81, 200e3, 0, 3e9, [1e6, 200]),
      'disk.write:/home': vary(t, step, 82, 100e3, 0, 3e9, [400e3, 300]),
      'network.receive:enp5s0': vary(t, step, 83, 300e3 + 2e6 * busy, 0, 1.2e8, [1.5e6, 90]),
      'network.send:enp5s0': vary(t, step, 84, 80e3 + 200e3 * busy, 0, 1.2e8, [150e3, 60]),
      'network.receive:docker0': vary(t, step, 85, 20e3, 0, 1e9, [20e3, 120]),
      'network.send:docker0': vary(t, step, 86, 25e3, 0, 1e9, [25e3, 120]),
      'gpu:AMD Radeon RX 7800 XT': gpu,
      'gpu.memory:AMD Radeon RX 7800 XT': 10 + gpu * 0.45,
      // The headphones and the mouse are on through the working day, the controller joins in the evening.
      'extra:bluetooth/connected':
        t >= openedAt - 40 * 60 ? 3 : (busy > 0 ? 2 : 0) + (hourOf(t) >= 18 ? 1 : 0),
    };
  },
};

const linuxNas: DemoMachine = {
  device: { id: 'linux-nas', kind: 'server', name: 'Linux NAS', address: '192.168.1.6:9393' },
  os: 'linux',
  // A board whose firmware names neither maker nor model.
  system: {
    os: 'Debian GNU/Linux 13 (trixie)',
    kernel: '6.12.48+deb13-amd64',
    architecture: 'x86_64',
    cpu: 'Intel(R) Celeron(R) N5105 @ 2.00GHz',
  },
  cores: 4,
  maxClockMHz: 2900,
  memoryBytes: 16 * GB,
  disks: [
    { path: '/', totalBytes: 56 * GB },
    { path: '/srv/data', totalBytes: 21.8 * TB },
    { path: '/srv/backup', totalBytes: 10.9 * TB },
  ],
  network: [
    { name: 'enp1s0', addresses: ['192.168.1.6'], linkMbps: 2500 },
    { name: 'enp2s0', linkMbps: 2500 },
  ],
  fans: ['nct6798 fan1', 'nct6798 fan2'],
  extras: [
    ...pressureAddOn(),
    ...containersAddOn(['jellyfin', 'nextcloud', 'restic-backup']),
    ...smartAddOn([
      {
        id: 'wd-x1g2h3jk',
        name: 'WDC WD120EFBX-68B0EN0 (sda)',
        values: ['temperature', 'power-on-hours', 'reallocated'],
      },
      {
        id: 'zrt0abcd',
        name: 'ST12000VN0008-2YS101 (sdb)',
        values: ['temperature', 'power-on-hours', 'reallocated'],
      },
    ]),
  ],
  utc: true,
  bootedDaysAgo: 41.8,
  values: (t, step) => {
    // The backup runs at night and writes for a few hours.
    const backupAt = (x: number) =>
      Math.max(0, 1 - workday(x) * 3) * Math.max(0, drift(x, 7200, 99));
    const backup = backupAt(t);
    const drivesAt = (x: number) => ({
      sda: 34 + 4 * backupAt(x) + vary(x, step, 93, 0, -5, 5, [1.5, 1800]),
      sdb: 35 + 4 * backupAt(x) + vary(x, step, 94, 0, -5, 5, [1.5, 1800]),
    });
    const drives = drivesAt(t);
    const smart = drivesAt(smartReadAt(t));
    const cpu = vary(t, step, 91, 4 + 30 * backup, 1, 100, [3, 60], [3, 900]);
    return {
      cpu,
      memory: vary(t, step, 92, 27, 0, 100, [3, 3600]),
      'extra:pressure/cpu-some': Math.max(0, cpu * 0.15 - 0.4),
      'extra:pressure/memory-some': vary(t, step, 303, 0, 0, 100, [0.4, 600]),
      'extra:pressure/memory-full': 0,
      // The backup keeps the disks busy, so tasks wait for them.
      ...ioPressure(vary(t, step, 304, 0.5 + 35 * backup, 0, 100, [1, 300]), 0.55),
      'temperature:coretemp Package id 0': 39 + cpu * 0.3,
      'temperature:drivetemp sda': drives.sda,
      'temperature:drivetemp sdb': drives.sdb,
      // The smart add-on reads the disks every 30 minutes.
      'extra:smart/wd-x1g2h3jk-temperature': Math.round(smart.sda),
      'extra:smart/wd-x1g2h3jk-power-on-hours':
        Math.floor((smartReadAt(t) - openedAt) / 3600) + 21_408,
      'extra:smart/wd-x1g2h3jk-reallocated': 0,
      'extra:smart/zrt0abcd-temperature': Math.round(smart.sdb),
      'extra:smart/zrt0abcd-power-on-hours':
        Math.floor((smartReadAt(t) - openedAt) / 3600) + 21_395,
      'extra:smart/zrt0abcd-reallocated': t < openedAt - 9 * 86400 ? 0 : 8,
      'disk:/': vary(t, step, 95, 31, 0, 100, [0.3, 86400 * 5]),
      // The photos and videos fill the data disk slowly, so it is full in about a month.
      'disk:/srv/data': vary(
        t,
        step,
        96,
        71 + (0.9 * (t - openedAt)) / 86400,
        0,
        100,
        [0.3, 86400],
      ),
      'disk:/srv/backup': vary(t, step, 97, 96.5, 0, 100, [1.2, 86400 * 6]),
      'disk.read:/': vary(t, step, 98, 20e3, 0, 1e9, [20e3, 60]),
      'disk.write:/': vary(t, step, 99, 60e3, 0, 1e9, [50e3, 30]),
      'disk.read:/srv/data': vary(t, step, 100, 3e6 + 60e6 * backup, 0, 1e9, [4e6, 120]),
      'disk.write:/srv/data': vary(t, step, 101, 500e3, 0, 1e9, [1e6, 300]),
      'disk.read:/srv/backup': vary(t, step, 102, 100e3, 0, 1e9, [200e3, 300]),
      'disk.write:/srv/backup': vary(t, step, 103, 200e3 + 60e6 * backup, 0, 1e9, [300e3, 120]),
      'network.receive:enp1s0': vary(t, step, 104, 800e3, 0, 3e8, [600e3, 60], [400e3, 1800]),
      'network.send:enp1s0': vary(t, step, 105, 3e6, 0, 3e8, [3e6, 120], [2e6, 1800]),
      'extra:containers-cpu/jellyfin': vary(t, step, 106, 1.5, 0, 100, [1.5, 300]),
      'extra:containers-cpu/nextcloud': vary(t, step, 107, 0.8, 0, 100, [0.6, 120]),
      'extra:containers-cpu/restic-backup': 0.1 + 20 * backup,
      'extra:containers-memory/jellyfin': vary(t, step, 108, 1.1 * GB, 0, GB * 4, [0.2 * GB, 3600]),
      'extra:containers-memory/nextcloud': vary(t, step, 109, 0.6 * GB, 0, GB * 4, [
        0.1 * GB,
        1800,
      ]),
      'extra:containers-memory/restic-backup': 30e6 + 0.5 * GB * backup,
    };
  },
};

const linuxServer: DemoMachine = {
  device: {
    id: 'linux-server',
    kind: 'server',
    name: 'Linux build server',
    address: '192.168.1.7:9393',
  },
  os: 'linux',
  system: {
    os: 'Ubuntu 24.04.3 LTS',
    kernel: '6.8.0-85-generic',
    architecture: 'x86_64',
    cpu: 'AMD Ryzen 9 7950X3D 16-Core Processor',
    maker: 'Gigabyte Technology Co., Ltd.',
    model: 'B650 AORUS ELITE AX',
  },
  cores: 32,
  maxClockMHz: 4200,
  memoryBytes: 128 * GB,
  swapBytes: 16 * GB,
  disks: [
    { path: '/', totalBytes: 1.79 * TB },
    { path: '/var/lib/docker', totalBytes: 3.58 * TB },
  ],
  network: [
    { name: 'eno1', addresses: ['192.168.1.7'], linkMbps: 10000 },
    { name: 'eno2' },
    { name: 'docker0', addresses: ['172.17.0.1'] },
  ],
  gpus: [{ name: 'NVIDIA GeForce RTX 3090', memoryBytes: 24 * GB }],
  fans: ['nct6799 fan1', 'nct6799 fan2', 'nct6799 fan3'],
  extras: [
    ...powerAddOn([
      { id: 'rapl-0-package-0', label: 'CPU package 0', labels: cpuPackageLabels },
      { id: 'rapl-0-2-dram', label: 'Memory', labels: memoryLabels },
      { id: 'nvidia-0', label: 'NVIDIA GeForce RTX 3090' },
    ]),
    ...gpuAddOn('P2'),
    ...inodesAddOn([
      { id: 'root', label: '/' },
      { id: 'var-lib-docker', label: '/var/lib/docker' },
    ]),
    ...kernelAddOn(),
    ...memoryAddOn(),
    ...portsAddOn([
      ['tcp', 22, '0.0.0.0, ::'],
      ['tcp', 53, '127.0.0.53, 127.0.0.54'],
      ['tcp', 443, '0.0.0.0, ::'],
      ['tcp', 5000, '0.0.0.0, ::'],
      ['tcp', 9100, '::'],
      ['tcp', 9393, '0.0.0.0, ::'],
      ['udp', 53, '127.0.0.53, 127.0.0.54'],
      ['udp', 5353, '0.0.0.0, ::'],
    ]),
    ...containersAddOn(['gitea-runner', 'registry']),
    ...smartAddOn([
      {
        id: 's69enx0t123456a',
        name: 'Samsung SSD 980 PRO 2TB (nvme0)',
        values: ['temperature', 'power-on-hours', 'media-errors', 'used'],
      },
    ]),
    ...processesAddOn(
      [
        [48213, 'cc1plus'],
        [48207, 'cc1plus'],
        [48190, 'cc1plus'],
        [47950, 'ld'],
        [2210, 'dockerd'],
        [3304, 'java'],
      ],
      [
        [3304, 'java'],
        [5120, 'postgres'],
        [2210, 'dockerd'],
        [48213, 'cc1plus'],
        [48207, 'cc1plus'],
        [1890, 'containerd'],
        [4410, 'node'],
        [48190, 'cc1plus'],
        [612, 'systemd-journald'],
        [1, 'systemd'],
      ],
    ),
  ],
  utc: true,
  bootedDaysAgo: 87.4,
  values: (t, step) => {
    // Builds come in bursts of a few minutes.
    const buildAt = (x: number) => Math.max(0, drift(x, 240, 111)) ** 0.7;
    const build = buildAt(t);
    const cpu = vary(t, step, 112, 6 + 80 * build, 1, 100, [5, 20]);
    const gpu = vary(t, step, 113, 10, 0, 100, [40, 3600], [10, 120]);
    return {
      cpu,
      memory: vary(t, step, 114, 30 + 35 * build, 0, 100, [4, 600]),
      swap: vary(t, step, 115, 3, 0, 100, [2, 86400]),
      'temperature:k10temp Tctl': 45 + cpu * 0.38,
      'temperature:NVIDIA GeForce RTX 3090': 36 + gpu * 0.4,
      'temperature:nvme Composite': 41 + 8 * build,
      'disk:/': vary(t, step, 116, 44, 0, 100, [0.5, 86400 * 3]),
      'disk:/var/lib/docker': vary(t, step, 117, 61, 0, 100, [4, 86400 * 2]),
      'disk.read:/': vary(t, step, 118, 1e6 + 40e6 * build, 0, 4e9, [2e6, 15]),
      'disk.write:/': vary(t, step, 119, 500e3 + 25e6 * build, 0, 4e9, [1e6, 15]),
      'disk.read:/var/lib/docker': vary(t, step, 120, 300e3 + 15e6 * build, 0, 4e9, [1e6, 30]),
      'disk.write:/var/lib/docker': vary(t, step, 121, 200e3 + 30e6 * build, 0, 4e9, [1e6, 30]),
      'network.receive:eno1': vary(t, step, 122, 1e6 + 40e6 * build, 0, 1.2e9, [2e6, 30]),
      'network.send:eno1': vary(t, step, 123, 500e3 + 8e6 * build, 0, 1.2e9, [1e6, 30]),
      'network.receive:docker0': vary(t, step, 124, 50e3 + 3e6 * build, 0, 1e9, [100e3, 60]),
      'network.send:docker0': vary(t, step, 125, 80e3 + 5e6 * build, 0, 1e9, [100e3, 60]),
      'gpu:NVIDIA GeForce RTX 3090': gpu,
      'gpu.memory:NVIDIA GeForce RTX 3090': 6 + gpu * 0.6,
      'extra:power/rapl-0-package-0': 18 + cpu * 1.4,
      'extra:power/rapl-0-2-dram': 6 + 4 * build,
      'extra:power/nvidia-0': 32 + gpu * 3.1,
      ...gpuAddOnValues(gpu, 1695, 9751, 350, 0),
      'extra:inodes/root': vary(t, step, 126, 6, 0, 100, [0.3, 86400 * 3]),
      'extra:inodes/var-lib-docker': vary(t, step, 127, 38 + 2 * build, 0, 100, [5, 86400 * 2]),
      ...kernelValues(t, step, 950, cpu, 8),
      ...memoryValues(t, step, 160, 128 * GB, build),
      'extra:ports/count': 8,
      // The runner does the builds.
      'extra:containers-cpu/gitea-runner': 0.2 + 70 * build,
      'extra:containers-cpu/registry': vary(t, step, 128, 0.3, 0, 100, [0.3, 60]) + 2 * build,
      'extra:containers-memory/gitea-runner': 0.3 * GB + 30 * GB * build,
      'extra:containers-memory/registry': vary(t, step, 129, 0.15 * GB, 0, GB, [0.05 * GB, 3600]),
      // The smart add-on reads the disk every 30 minutes.
      'extra:smart/s69enx0t123456a-temperature': Math.round(41 + 8 * buildAt(smartReadAt(t))),
      'extra:smart/s69enx0t123456a-power-on-hours':
        Math.floor((smartReadAt(t) - openedAt) / 3600) + 9_874,
      'extra:smart/s69enx0t123456a-media-errors': 0,
      'extra:smart/s69enx0t123456a-used': 4,
      ...processValues(
        cpu,
        { 48213: 0.22, 48207: 0.2, 48190: 0.17, 47950: 0.08, 2210: 0.03, 3304: 0.02 },
        {
          3304: 8.2 * GB,
          5120: 3.1 * GB,
          2210: 0.9 * GB + 0.4 * GB * build,
          48213: 0.15 * GB + 0.6 * GB * build,
          48207: 0.15 * GB + 0.5 * GB * build,
          1890: 0.2 * GB,
          4410: 0.18 * GB,
          48190: 0.1 * GB + 0.4 * GB * build,
          612: 0.06 * GB,
          1: 0.012 * GB,
        },
      ),
    };
  },
};

/** The laptop sleeps at night, and went to sleep shortly before the page was opened. */
const laptopOnline = (t: number) => t < openedAt - 47 * 60 && hourOf(t) >= 6;

/** When a device that does not answer now stopped answering, to five minutes. */
export function offlineSince(online: (t: number) => boolean, now: number): number {
  let t = Math.floor(now / 300) * 300;
  while (!online(t - 300) && t > now - 7 * 86400) {
    t -= 300;
  }
  return t;
}

/**
 * The Wi-Fi add-on's values of the interface id at a signal level, with the quality the system derives from it: Linux's
 * cfg80211 link quality, or on Windows its signal quality, 0 % at -100 dBm and 100 % at -50 dBm.
 */
function wifiValues(id: string, signal: number, os: 'linux' | 'windows' = 'linux'): Values {
  const dBm = Math.round(signal);
  const quality =
    os === 'windows'
      ? Math.min(100, Math.max(0, (dBm + 100) * 2))
      : (Math.min(70, Math.max(0, dBm + 110)) / 70) * 100;
  return { [`extra:wifi/${id}-signal`]: dBm, [`extra:wifi/${id}-quality`]: quality };
}

const linuxLaptop: DemoMachine = {
  device: {
    id: 'linux-laptop',
    kind: 'pc',
    name: 'Linux laptop',
    address: '192.168.1.38:9393',
    removable: true,
    unreachable: true,
    unreachableSince: new Date(offlineSince(laptopOnline, openedAt) * 1000).toISOString(),
  },
  os: 'linux',
  system: {
    os: 'Arch Linux',
    kernel: '6.17.5-arch1-1',
    architecture: 'x86_64',
    cpu: 'AMD Ryzen 5 7640U w/ Radeon 760M Graphics',
    maker: 'Framework',
    model: 'Laptop 13 (AMD Ryzen 7040Series)',
  },
  cores: 8,
  maxClockMHz: 4400,
  memoryBytes: 16 * GB,
  swapBytes: 16 * GB,
  disks: [{ path: '/', totalBytes: 476 * GB }],
  network: [{ name: 'wlp1s0', addresses: ['192.168.1.38'] }],
  extras: wifiAddOn('wlp1s0'),
  batteryDetails: true,
  bootedDaysAgo: 0.3,
  online: laptopOnline,
  values: (t, step) => {
    const cpu = vary(t, step, 131, 12, 1, 100, [9, 30], [6, 900]);
    return {
      cpu,
      memory: vary(t, step, 132, 46, 0, 100, [6, 1200]),
      swap: vary(t, step, 133, 1, 0, 100, [1, 86400]),
      battery: batteryPercent(t + 4000),
      'temperature:coretemp Package id 0': 46 + cpu * 0.45,
      'disk:/': vary(t, step, 134, 68, 0, 100, [0.5, 86400 * 4]),
      'disk.read:/': vary(t, step, 135, 400e3, 0, 2e9, [350e3, 25]),
      'disk.write:/': vary(t, step, 136, 250e3, 0, 2e9, [200e3, 25]),
      'network.receive:wlp1s0': vary(t, step, 137, 300e3, 0, 1e9, [250e3, 60]),
      'network.send:wlp1s0': vary(t, step, 138, 50e3, 0, 1e9, [40e3, 60]),
      ...wifiValues('wlp1s0', vary(t, step, 139, -58, -85, -35, [6, 120], [5, 3600])),
    };
  },
};

/**
 * What the Android app tells of the battery and the phone's heat beyond the fixed values, as it
 * does; the power and the headroom come from values() as "extra:battery-health/power" and
 * "extra:thermal/headroom", and the cycles, voltage and current as "extra:battery-health/cycles",
 * "extra:battery-health/voltage" and "extra:battery-health/current".
 */
function phoneHealth(): Extra[] {
  return [
    {
      id: 'battery-health',
      title: 'Battery health',
      titles: { de: 'Akkuzustand', fr: 'État de la batterie', es: 'Estado de la batería' },
      description:
        "What the phone's battery tells: whether it charges and from what, its health, how often it was charged in full, and the power it takes in or gives out.",
      descriptions: {
        de: 'Was der Akku des Handys meldet: ob und woran er lädt, sein Zustand, wie oft er voll geladen wurde, und die Leistung, die er aufnimmt oder abgibt.',
        fr: "Ce que la batterie du téléphone indique : si elle charge et sur quoi, son état, combien de fois elle a été chargée à fond, et la puissance qu'elle reçoit ou fournit.",
        es: 'Lo que indica la batería del teléfono: si se carga y con qué, su estado, cuántas veces se cargó por completo y la potencia que recibe o entrega.',
      },
      items: [
        addOnValue('power', 'watts', 'Power', { de: 'Leistung', fr: 'Puissance', es: 'Potencia' }),
        {
          id: 'state',
          label: 'State',
          labels: { de: 'Status', fr: 'État', es: 'Estado' },
          unit: 'text',
          text: 'Discharging',
          texts: { de: 'Entlädt', fr: 'En décharge', es: 'Descargando' },
        },
        {
          id: 'charger',
          label: 'Charger',
          labels: { de: 'Ladegerät', fr: 'Chargeur', es: 'Cargador' },
          unit: 'text',
          text: 'Not plugged in',
          texts: { de: 'Nicht angesteckt', fr: 'Non branché', es: 'No conectado' },
        },
        {
          id: 'health',
          label: 'Health',
          labels: { de: 'Zustand', fr: 'Santé', es: 'Salud' },
          unit: 'text',
          text: 'Good',
          texts: { de: 'Gut', fr: 'Bonne', es: 'Buena' },
        },
        {
          id: 'cycles',
          label: 'Charge cycles',
          labels: { de: 'Ladezyklen', fr: 'Cycles de charge', es: 'Ciclos de carga' },
          unit: 'number',
        },
        {
          id: 'voltage',
          label: 'Voltage (V)',
          labels: { de: 'Spannung (V)', fr: 'Tension (V)', es: 'Tensión (V)' },
          unit: 'number',
        },
        {
          id: 'current',
          label: 'Current (mA)',
          labels: { de: 'Strom (mA)', fr: 'Courant (mA)', es: 'Corriente (mA)' },
          unit: 'number',
        },
      ],
    },
    {
      id: 'thermal',
      title: 'Heat',
      titles: { de: 'Wärme', fr: 'Chaleur', es: 'Calor' },
      description:
        'How hot the phone runs as Android judges it, and how close it is to slowing itself down for the heat: at 100 % it throttles hard.',
      descriptions: {
        de: 'Wie heiß das Handy läuft, wie Android es einschätzt, und wie nah es daran ist, sich wegen der Wärme zu drosseln: bei 100 % drosselt es stark.',
        fr: 'À quel point le téléphone chauffe selon Android, et à quel point il est proche de ralentir à cause de la chaleur : à 100 %, il ralentit fortement.',
        es: 'Lo caliente que va el teléfono según Android, y lo cerca que está de frenarse por el calor: al 100 % se frena mucho.',
      },
      items: [
        addOnValue('headroom', 'percent', 'Toward throttling', {
          de: 'Bis zur Drosselung',
          fr: 'Vers le ralentissement',
          es: 'Hacia la limitación',
        }),
        {
          id: 'status',
          label: 'Throttling',
          labels: { de: 'Drosselung', fr: 'Ralentissement', es: 'Limitación' },
          unit: 'text',
          text: 'None',
          texts: { de: 'Keine', fr: 'Aucun', es: 'Ninguna' },
        },
      ],
    },
  ];
}

/** The apps whose data the demo phone tells, most first as the app lists them, with the share of the day's data each used over Wi-Fi and mobile data. */
const phoneDataApps: { id: string; label: string; wifi: number; mobile: number }[] = [
  { id: 'org-schabi-newpipe', label: 'NewPipe', wifi: 0.52, mobile: 0.34 },
  { id: 'org-mozilla-firefox', label: 'Firefox', wifi: 0.21, mobile: 0.21 },
  { id: 'android', label: 'Android system', wifi: 0.12, mobile: 0.18 },
  { id: 'org-thoughtcrime-securesms', label: 'Signal', wifi: 0.08, mobile: 0.15 },
  { id: 'org-breezyweather', label: 'Breezy Weather', wifi: 0.01, mobile: 0.04 },
  { id: 'other', label: 'Other apps', wifi: 0.06, mobile: 0.08 },
];

const phoneDataLabels: Record<string, Record<string, string>> = {
  android: { de: 'Android-System', fr: 'Système Android', es: 'Sistema Android' },
  other: { de: 'Andere Apps', fr: 'Autres apps', es: 'Otras apps' },
};

/**
 * The data each app on the phone used today, as the Android app tells it, over Wi-Fi and mobile data; the bytes
 * come from values() as "extra:app-data-wifi/<id>" and "extra:app-data-mobile/<id>".
 */
function phoneAppData(): Extra[] {
  const description = 'How much each app sent and received since midnight, as Android counts it.';
  const descriptions = {
    de: 'Wie viel jede App seit Mitternacht gesendet und empfangen hat, wie Android es zählt.',
    fr: "Ce que chaque app a envoyé et reçu depuis minuit, selon le décompte d'Android.",
    es: 'Cuánto envió y recibió cada app desde medianoche, según lo cuenta Android.',
  };
  const items = phoneDataApps.map((app) => ({
    id: app.id,
    label: app.label,
    labels: phoneDataLabels[app.id] ?? { de: app.label, fr: app.label, es: app.label },
    unit: 'bytes' as const,
  }));
  return [
    {
      id: 'app-data-wifi',
      title: 'Data per app today: Wi-Fi',
      titles: {
        de: 'Daten pro App heute: WLAN',
        fr: "Données par app aujourd'hui : Wi-Fi",
        es: 'Datos por app hoy: Wi-Fi',
      },
      description,
      descriptions,
      items,
    },
    {
      id: 'app-data-mobile',
      title: 'Data per app today: mobile',
      titles: {
        de: 'Daten pro App heute: mobil',
        fr: "Données par app aujourd'hui : mobile",
        es: 'Datos por app hoy: móvil',
      },
      description,
      descriptions,
      items,
    },
  ];
}

/** The values of phoneAppData() at t: the data of the day so far, more over the waking hours. */
function phoneAppDataValues(t: number): Values {
  const hours = hourOf(t);
  const wifi = 1.6 * GB * Math.max(0.05, Math.min(1, (hours - 6) / 16));
  const mobile = 0.35 * GB * Math.max(0.02, Math.min(1, (hours - 7) / 12));
  const values: Values = {};
  for (const app of phoneDataApps) {
    values[`extra:app-data-wifi/${app.id}`] = Math.round(wifi * app.wifi);
    values[`extra:app-data-mobile/${app.id}`] = Math.round(mobile * app.mobile);
  }
  return values;
}

/**
 * What the Android app tells of its Wi-Fi and mobile signal, as it does: the link quality and signal come from
 * values() as "extra:wifi/wifi-quality" and "extra:wifi/wifi-signal" (see wifiValues), the link speed as
 * "extra:wifi/wifi-speed", and the signal bars and strength as "extra:mobile-signal/level" and
 * "extra:mobile-signal/signal".
 */
function phoneSignal(): Extra[] {
  return [
    {
      id: 'wifi',
      title: 'Wi-Fi',
      titles: { de: 'WLAN', fr: 'Wi-Fi', es: 'Wi-Fi' },
      description:
        "How good the phone's Wi-Fi connection is: its link quality from the signal, the signal level, the speed of the link and the band.",
      descriptions: {
        de: 'Wie gut die WLAN-Verbindung des Handys ist: die Verbindungsqualität aus dem Signal, der Signalpegel, die Geschwindigkeit der Verbindung und das Band.',
        fr: "La qualité de la connexion Wi-Fi du téléphone : la qualité du lien d'après le signal, le niveau du signal, le débit du lien et la bande.",
        es: 'La calidad de la conexión Wi-Fi del teléfono: la calidad del enlace según la señal, el nivel de señal, la velocidad del enlace y la banda.',
      },
      items: [
        addOnValue('wifi-quality', 'percent', 'Link quality', {
          de: 'Verbindungsqualität',
          fr: 'Qualité du lien',
          es: 'Calidad del enlace',
        }),
        {
          id: 'wifi-signal',
          label: 'Signal (dBm)',
          labels: { de: 'Signal (dBm)', fr: 'Signal (dBm)', es: 'Señal (dBm)' },
          unit: 'number',
        },
        {
          id: 'wifi-speed',
          label: 'Link speed (Mbit/s)',
          labels: {
            de: 'Verbindungsgeschwindigkeit (Mbit/s)',
            fr: 'Débit du lien (Mbit/s)',
            es: 'Velocidad del enlace (Mbit/s)',
          },
          unit: 'number',
        },
        {
          id: 'wifi-band',
          label: 'Band',
          labels: { de: 'Band', fr: 'Bande', es: 'Banda' },
          unit: 'text',
          text: '5 GHz',
          texts: { de: '5 GHz', fr: '5 GHz', es: '5 GHz' },
        },
      ],
    },
    {
      id: 'mobile-signal',
      title: 'Mobile signal',
      titles: { de: 'Mobilfunksignal', fr: 'Signal mobile', es: 'Señal móvil' },
      description:
        "How good the phone's mobile signal is: Android's signal bars from 0 to 4 as a percentage, the strength in dBm and the kind of network. At 0 % the phone has no service.",
      descriptions: {
        de: 'Wie gut das Mobilfunksignal des Handys ist: Androids Signalbalken von 0 bis 4 in Prozent, die Stärke in dBm und die Art des Netzes. Bei 0 % hat das Handy keinen Empfang.',
        fr: "La qualité du signal mobile du téléphone : les barres de signal d'Android de 0 à 4 en pourcentage, la puissance en dBm et le type de réseau. À 0 %, le téléphone n'a pas de réseau.",
        es: 'La calidad de la señal móvil del teléfono: las barras de señal de Android de 0 a 4 en porcentaje, la intensidad en dBm y el tipo de red. Al 0 % el teléfono no tiene cobertura.',
      },
      items: [
        addOnValue('level', 'percent', 'Signal bars', {
          de: 'Signalbalken',
          fr: 'Barres de signal',
          es: 'Barras de señal',
        }),
        {
          id: 'network',
          label: 'Network',
          labels: { de: 'Netz', fr: 'Réseau', es: 'Red' },
          unit: 'text',
          text: '5G',
          texts: { de: '5G', fr: '5G', es: '5G' },
        },
        {
          id: 'signal',
          label: 'Signal (dBm)',
          labels: { de: 'Signal (dBm)', fr: 'Signal (dBm)', es: 'Señal (dBm)' },
          unit: 'number',
        },
      ],
    },
  ];
}

/** The apps whose storage the demo phone tells, most first as the app lists them, in bytes. */
const phoneStorageApps: { id: string; label: string; bytes: number }[] = [
  { id: 'org-telegram-messenger', label: 'Telegram', bytes: 3.4 * GB },
  { id: 'org-mozilla-firefox', label: 'Firefox', bytes: 1.1 * GB },
  { id: 'org-thoughtcrime-securesms', label: 'Signal', bytes: 0.9 * GB },
  { id: 'org-schabi-newpipe', label: 'NewPipe', bytes: 0.4 * GB },
  { id: 'org-fossify-camera', label: 'Camera', bytes: 0.1 * GB },
  { id: 'other', label: 'Other apps', bytes: 2.7 * GB },
];

/** The storage each app on the phone takes, as the Android app tells it; the bytes come from values() as "extra:app-storage/<id>". */
function phoneAppStorage(): Extra[] {
  return [
    {
      id: 'app-storage',
      title: 'Storage per app',
      titles: { de: 'Speicher pro App', fr: 'Stockage par app', es: 'Almacenamiento por app' },
      description:
        'How much storage each app takes, with its data and cache, as Android counts it.',
      descriptions: {
        de: 'Wie viel Speicher jede App belegt, mit ihren Daten und dem Cache, wie Android es zählt.',
        fr: "L'espace de stockage de chaque app, avec ses données et son cache, selon le décompte d'Android.",
        es: 'Cuánto almacenamiento ocupa cada app, con sus datos y su caché, según lo cuenta Android.',
      },
      items: phoneStorageApps.map((app) => ({
        id: app.id,
        label: app.label,
        labels: phoneDataLabels[app.id] ?? { de: app.label, fr: app.label, es: app.label },
        unit: 'bytes' as const,
      })),
    },
  ];
}

/** The steps the Android app counts today, from values() as "extra:steps/today". */
function phoneSteps(): Extra[] {
  return [
    {
      id: 'steps',
      title: 'Steps',
      titles: { de: 'Schritte', fr: 'Pas', es: 'Pasos' },
      description:
        'The steps the phone counted today, from its step counter, which starts again at midnight.',
      descriptions: {
        de: 'Die Schritte, die das Handy heute gezählt hat, von seinem Schrittzähler, der um Mitternacht neu beginnt.',
        fr: "Les pas que le téléphone a comptés aujourd'hui, par son podomètre, qui repart de zéro à minuit.",
        es: 'Los pasos que el teléfono contó hoy, con su podómetro, que vuelve a empezar a medianoche.',
      },
      items: [
        addOnValue('today', 'number', 'Steps today', {
          de: 'Schritte heute',
          fr: "Pas aujourd'hui",
          es: 'Pasos hoy',
        }),
      ],
    },
  ];
}

/** The steps of the day at t: none at night, a walk in the morning and the evening, a few in between. */
function phoneStepsToday(t: number): number {
  const hours = hourOf(t);
  const walk = (from: number, to: number, steps: number) =>
    steps * Math.min(1, Math.max(0, (hours - from) / (to - from)));
  return Math.round(
    walk(7, 8, 2600) + walk(8, 18, 2400) + walk(18, 19.5, 3100) + walk(19.5, 23, 600),
  );
}

/** A phone that sends the hub its usage when it is back on the home Wi-Fi; at home now. */
const androidPhone: DemoMachine = {
  device: { id: 'android-phone', kind: 'phone', name: 'Android phone', removable: true },
  os: 'linux',
  system: {
    os: 'Android 15',
    kernel: '6.1.99-android14',
    architecture: 'aarch64',
    maker: 'Google',
    model: 'Pixel 8',
  },
  // The app cannot read the processor's usage, so the phone tells no cores.
  cores: 0,
  maxClockMHz: 2910,
  memoryBytes: 8 * GB,
  disks: [{ path: '/data', totalBytes: 128 * GB }],
  network: [{ name: 'wlan0', addresses: ['192.168.1.52'] }],
  extras: [
    ...phoneSignal(),
    ...phoneHealth(),
    ...phoneAppData(),
    ...phoneAppStorage(),
    ...phoneSteps(),
    ...internetCheck(),
    // The Android app tells the connected devices as the Bluetooth add-on does.
    ...bluetoothAddOn([
      ['4b1e9a07', 'Pixel Buds Pro', bluetoothKinds.headphones],
      ['c2d85f31', 'Pixel Watch 2', bluetoothKinds.watch],
    ]),
  ],
  bootedDaysAgo: 6.1,
  values: (t, step) => {
    // How busy the phone is, which only warms its battery: the app cannot read it.
    const cpu = vary(t, step, 141, 6, 1, 100, [4, 30], [8, 1800]);
    const plugged = charging(t);
    // Some phone makers turn the sign of the current around; this one tells it as Android defines it.
    const milliamps = plugged ? 1800 : -(180 + cpu * 9);
    const volts = 3.7 + (batteryPercent(t + 1500) / 100) * 0.6;
    return {
      'extra:battery-health/power': (volts * Math.abs(milliamps)) / 1000,
      'extra:battery-health/voltage': Math.round(volts * 1000) / 1000,
      'extra:battery-health/current': Math.round(milliamps),
      'extra:battery-health/cycles': 312,
      'extra:thermal/headroom': 18 + cpu * 0.5,
      ...internetValues(t, step, 142),
      ...phoneAppDataValues(t),
      ...Object.fromEntries(
        phoneStorageApps.map((app) => [`extra:app-storage/${app.id}`, app.bytes]),
      ),
      // The watch is on all day, the earbuds join in the evening, as now.
      'extra:bluetooth/connected': t >= openedAt - 50 * 60 ? 2 : 1,
      'extra:steps/today': phoneStepsToday(t),
      memory: vary(t, step, 142, 68, 0, 100, [5, 900]),
      'disk:/data': 61.4,
      battery: batteryPercent(t + 1500),
      'temperature:battery': 29 + cpu * 0.12,
      'network.receive:wlan0': vary(t, step, 146, 120e3, 0, 1e9, [100e3, 60]),
      'network.send:wlan0': vary(t, step, 147, 14e3, 0, 1e9, [12e3, 60]),
      ...wifiValues('wifi', vary(t, step, 148, -55, -80, -35, [6, 120], [5, 3600])),
      'extra:wifi/wifi-speed': 866,
      // Indoors the 5G signal comes and goes between two and four bars.
      'extra:mobile-signal/level': 25 * Math.round(vary(t, step, 149, 3, 1, 4, [1.4, 600])),
      'extra:mobile-signal/signal': Math.round(vary(t, step, 150, -98, -115, -80, [4, 300])),
    };
  },
};

const clientLabels = {
  online: { de: 'Online', fr: 'En ligne', es: 'En línea' },
  wired: { de: 'Per Kabel', fr: 'Par câble', es: 'Por cable' },
  wireless: { de: 'Per WLAN', fr: 'En Wi-Fi', es: 'Por Wi-Fi' },
};

/** The home router's clients online, with how each is connected in each language. */
const homeClients: [string, string, string, string, string][] = [
  ['Desktop', 'Cable, LAN 1', 'Kabel, LAN 1', 'Câble, LAN 1', 'Cable, LAN 1'],
  ['Laptop', '5 GHz', '5 GHz', '5 GHz', '5 GHz'],
  ['NAS', 'Cable, LAN 2', 'Kabel, LAN 2', 'Câble, LAN 2', 'Cable, LAN 2'],
  ['Phone', '5 GHz', '5 GHz', '5 GHz', '5 GHz'],
  ['Printer', '2.4 GHz', '2,4 GHz', '2,4 GHz', '2,4 GHz'],
  ['Visitor phone', 'Guest, 2.4 GHz', 'Gast, 2,4 GHz', 'Invité, 2,4 GHz', 'Invitado, 2,4 GHz'],
];

const homeRouter: DemoMachine = {
  device: {
    id: 'home-router',
    kind: 'server',
    name: 'Home router',
    address: '192.168.1.1',
    router: true,
  },
  os: 'linux',
  router: true,
  cores: 4,
  maxClockMHz: 0,
  memoryBytes: 1 * GB,
  disks: [],
  network: [{ name: 'WAN' }, { name: 'LAN' }, { name: 'Wi-Fi 2.4 GHz' }, { name: 'Wi-Fi 5 GHz' }],
  extras: [
    {
      id: 'clients',
      title: 'Clients',
      titles: { de: 'Geräte im Netz', fr: 'Appareils connectés', es: 'Dispositivos conectados' },
      items: [
        addOnValue('online', 'number', 'Online', clientLabels.online),
        { id: 'wired', label: 'On a cable', labels: clientLabels.wired, unit: 'number' },
        { id: 'wireless', label: 'On Wi-Fi', labels: clientLabels.wireless, unit: 'number' },
      ],
    },
    {
      id: 'connected',
      title: 'Online now',
      titles: { de: 'Gerade online', fr: 'En ligne maintenant', es: 'En línea ahora' },
      items: homeClients.map(([name, en, de, fr, es], i) => ({
        id: `client-${i + 1}`,
        label: name,
        unit: 'text' as const,
        text: en,
        texts: { de, fr, es },
      })),
    },
  ],
  bootedDaysAgo: 23,
  values: (t, step) => {
    const busy = workday(t);
    const wan = vary(t, step, 141, 1.5e6 + busy * 4e6, 2e4, 1e8, [1.2e6, 40], [2e6, 1800]);
    const wireless = Math.round(vary(t, step, 142, 9 + busy * 5, 4, 30, [2, 3600]));
    return {
      cpu: vary(t, step, 143, 6 + wan / 4e5, 1, 100, [3, 20]),
      memory: vary(t, step, 144, 58, 0, 100, [2, 7200]),
      'temperature:Wi-Fi 2.4 GHz': vary(t, step, 145, 49, 30, 90, [1.5, 900]),
      'temperature:Wi-Fi 5 GHz': vary(t, step, 146, 54, 30, 90, [1.5, 900]),
      'temperature:CPU': vary(t, step, 147, 63 + wan / 1e6, 30, 100, [2, 600]),
      'network.receive:WAN': wan,
      'network.send:WAN': wan / 8,
      'network.receive:LAN': wan * 0.3,
      'network.send:LAN': wan * 0.35,
      'network.receive:Wi-Fi 2.4 GHz': wan / 30,
      'network.send:Wi-Fi 2.4 GHz': wan / 6,
      'network.receive:Wi-Fi 5 GHz': wan / 10,
      'network.send:Wi-Fi 5 GHz': wan * 0.5,
      'extra:clients/online': wireless + 4,
      'extra:clients/wired': 4,
      'extra:clients/wireless': wireless,
    };
  },
};

/**
 * A node of the home router's AiMesh, which the hub shows as a device of its own from what the
 * main router tells about it: how it is linked to the mesh and how many devices use it.
 */
const meshNode: DemoMachine = {
  device: {
    id: 'living-room',
    kind: 'server',
    name: 'Living room',
    address: '192.168.1.2',
    router: true,
  },
  os: 'linux',
  checked: true,
  cores: 0,
  maxClockMHz: 0,
  memoryBytes: 0,
  disks: [],
  network: [],
  extras: [
    {
      id: 'aimesh-node',
      title: 'AiMesh node',
      titles: { de: 'AiMesh-Knoten', fr: 'Nœud AiMesh', es: 'Nodo AiMesh' },
      items: [
        addOnValue('clients', 'number', 'Clients', {
          de: 'Geräte',
          fr: 'Appareils',
          es: 'Dispositivos',
        }),
        {
          id: 'backhaul',
          label: 'Link to the mesh',
          labels: { de: 'Verbindung zum Mesh', fr: 'Liaison au maillage', es: 'Enlace a la malla' },
          unit: 'text',
          text: 'Wi-Fi 5 GHz',
          texts: { de: 'WLAN 5 GHz', fr: 'Wi-Fi 5 GHz', es: 'Wi-Fi 5 GHz' },
        },
        addOnValue('backhaul-signal', 'number', 'Signal of the link (dBm)', {
          de: 'Signal der Verbindung (dBm)',
          fr: 'Signal de la liaison (dBm)',
          es: 'Señal del enlace (dBm)',
        }),
        {
          id: 'model',
          label: 'Model',
          labels: { de: 'Modell', fr: 'Modèle', es: 'Modelo' },
          unit: 'text',
          text: 'RT-AX58U',
        },
        {
          id: 'firmware',
          label: 'Firmware',
          labels: { de: 'Firmware', fr: 'Firmware', es: 'Firmware' },
          unit: 'text',
          text: '3.0.0.4.388_24243',
        },
        {
          id: 'address',
          label: 'Address',
          labels: { de: 'Adresse', fr: 'Adresse', es: 'Dirección' },
          unit: 'text',
          text: '192.168.1.2',
        },
      ],
    },
  ],
  bootedDaysAgo: 0,
  values: (t, step) => ({
    'extra:aimesh-node/clients': Math.round(
      vary(t, step, 161, 3 + workday(t) * 3, 0, 12, [1.5, 3600]),
    ),
    'extra:aimesh-node/backhaul-signal': vary(t, step, 162, -58, -75, -40, [3, 1800]),
  }),
};

const printer: DemoMachine = {
  device: {
    id: 'printer',
    kind: 'server',
    name: 'Printer',
    address: '192.168.1.50:631',
    checked: true,
  },
  os: 'linux',
  checked: true,
  cores: 0,
  maxClockMHz: 0,
  memoryBytes: 0,
  disks: [],
  network: [],
  extras: [
    {
      id: 'reachability',
      title: 'Reachability',
      titles: { de: 'Erreichbarkeit', fr: 'Accessibilité', es: 'Accesibilidad' },
      items: [
        addOnValue('response-time', 'milliseconds', 'Response time', {
          de: 'Antwortzeit',
          fr: 'Temps de réponse',
          es: 'Tiempo de respuesta',
        }),
        {
          id: 'method',
          label: 'Checked with',
          labels: { de: 'Geprüft mit', fr: 'Vérifié par', es: 'Comprobado con' },
          unit: 'text',
          text: 'TCP port 631',
          texts: { de: 'TCP-Port 631', fr: 'Port TCP 631', es: 'Puerto TCP 631' },
        },
      ],
    },
  ],
  bootedDaysAgo: 0,
  values: (t, step) => ({
    'extra:reachability/response-time': vary(t, step, 151, 2.4, 0.6, 40, [1.2, 60]),
  }),
};

/**
 * A Raspberry Pi added without its pairing code: the hub counts its answers, so it has no outage,
 * but it shares no usage and no history until the code is given in the Edit devices dialog.
 */
const garagePi: DemoMachine = {
  device: {
    id: 'garage-pi',
    kind: 'server',
    name: 'Garage Pi',
    address: '192.168.1.40:9393',
    removable: true,
    unreachable: true,
    pairing: 'needed',
  },
  os: 'linux',
  cores: 0,
  maxClockMHz: 0,
  memoryBytes: 0,
  disks: [],
  network: [],
  bootedDaysAgo: 0,
  values: () => ({}),
};

/** A router whose password was changed: it answers, but the hub cannot log in to read its usage. */
const officeRouter: DemoMachine = {
  device: {
    id: 'office-router',
    kind: 'server',
    name: 'Office router',
    address: '192.168.2.1',
    router: true,
    loginRefused: true,
  },
  os: 'linux',
  router: true,
  cores: 0,
  maxClockMHz: 0,
  memoryBytes: 0,
  disks: [],
  network: [],
  bootedDaysAgo: 0,
  values: () => ({}),
};

/** Whether the hub knows only that a device answers, not its usage. */
export function keepsUsage({ device }: DemoMachine): boolean {
  return !!device.pairing || !!device.loginRefused;
}

/** A thing checked by ping, which also tells the share of pings lost and the jitter. */
const camera: DemoMachine = {
  device: {
    id: 'ip-camera',
    kind: 'server',
    name: 'IP camera',
    address: '192.168.1.60',
    checked: true,
  },
  os: 'linux',
  checked: true,
  cores: 0,
  maxClockMHz: 0,
  memoryBytes: 0,
  disks: [],
  network: [],
  extras: [
    {
      id: 'reachability',
      title: 'Reachability',
      titles: { de: 'Erreichbarkeit', fr: 'Accessibilité', es: 'Accesibilidad' },
      ...pingReachability,
      items: [
        addOnValue('response-time', 'milliseconds', 'Response time', {
          de: 'Antwortzeit',
          fr: 'Temps de réponse',
          es: 'Tiempo de respuesta',
        }),
        addOnValue('packet-loss', 'percent', 'Packet loss', {
          de: 'Paketverlust',
          fr: 'Perte de paquets',
          es: 'Pérdida de paquetes',
        }),
        addOnValue('jitter', 'milliseconds', 'Jitter', {
          de: 'Jitter',
          fr: 'Gigue',
          es: 'Fluctuación',
        }),
        {
          id: 'method',
          label: 'Checked with',
          labels: { de: 'Geprüft mit', fr: 'Vérifié par', es: 'Comprobado con' },
          unit: 'text',
          text: 'Ping',
        },
      ],
    },
  ],
  bootedDaysAgo: 0,
  values: (t, step) => {
    // A camera on Wi-Fi now and then loses one of the 5 pings of a check, 20 % of them.
    const loss = vary(t, step, 167, -6, 0, 40, [22, 900]);
    return {
      'extra:reachability/response-time': vary(t, step, 163, 4.2, 1.1, 60, [2.1, 120]),
      'extra:reachability/packet-loss': step <= 60 ? Math.round(loss / 20) * 20 : loss,
      'extra:reachability/jitter': vary(t, step, 165, 1.3, 0.1, 20, [0.9, 120]),
    };
  },
};

/**
 * A rooted tablet with the hub app, whose phone part sends here: with root, the app also reads
 * how busy the processor and each core are, its clock and the thermal zones, which no other
 * phone tells. It stays on its charger, with the charge limit on, and collects the system's
 * values only.
 */
const rootedTablet: DemoMachine = {
  device: { id: 'rooted-tablet', kind: 'phone', name: 'Rooted tablet', removable: true },
  os: 'linux',
  system: {
    os: 'Android 13',
    kernel: '4.14.190-perf',
    architecture: 'aarch64',
    maker: 'Samsung',
    model: 'Galaxy Tab S6 Lite',
  },
  cores: 8,
  maxClockMHz: 2304,
  memoryBytes: 4 * GB,
  disks: [{ path: '/data', totalBytes: 64 * GB }],
  network: [{ name: 'wlan0', addresses: ['192.168.1.53'] }],
  onCharger: true,
  bootedDaysAgo: 23.4,
  values: (t, step) => {
    const cpu = vary(t, step, 151, 9, 1, 100, [5, 40], [10, 2400]);
    return {
      cpu,
      memory: vary(t, step, 152, 54, 0, 100, [4, 900]),
      'disk:/data': 38.2,
      battery: 80,
      'temperature:battery': 30 + cpu * 0.06,
      // The thermal zones, by the names the kernel gives them.
      'temperature:cpu-0-0-usr': 37 + cpu * 0.3 + vary(t, step, 153, 0, -3, 3, [1.5, 240]),
      'temperature:cpu-1-0-usr': 38 + cpu * 0.34 + vary(t, step, 154, 0, -3, 3, [1.5, 200]),
      'temperature:gpuss-0-usr': 36 + cpu * 0.2 + vary(t, step, 155, 0, -2, 2, [1, 300]),
      'temperature:xo-therm-adc': 33 + cpu * 0.08,
      'network.receive:wlan0': vary(t, step, 156, 40e3, 0, 1e9, [30e3, 60]),
      'network.send:wlan0': vary(t, step, 157, 9e3, 0, 1e9, [8e3, 60]),
    };
  },
};

/**
 * A device the hub asks over the network, which answers in about ms milliseconds: a little slower
 * while it is busy, and over Wi-Fi now and then much slower. Its values get "response", as the hub
 * measures it; the hub itself, routers and checks have none.
 */
function answersIn(machine: DemoMachine, ms: number, wifi = false): DemoMachine {
  const seed = machine.device.id.length * 13;
  const swings: [number, number][] = wifi
    ? [
        [ms * 0.6, 600],
        [ms * 1.2, 40],
      ]
    : [
        [ms * 0.3, 900],
        [ms * 0.2, 60],
      ];
  return {
    ...machine,
    values: (t, step) => {
      const values = machine.values(t, step);
      const busy = (values['cpu'] ?? 0) / 100;
      return { ...values, response: vary(t, step, seed, ms * (1 + busy), ms / 3, 2000, ...swings) };
    },
  };
}

export const FLEET: readonly DemoMachine[] = [
  piHub,
  answersIn(windowsPc, 4),
  answersIn(windowsLaptop, 18, true),
  answersIn(windowsServer, 3),
  answersIn(linuxDesktop, 5),
  answersIn(linuxNas, 7),
  answersIn(linuxServer, 2.5),
  answersIn(linuxLaptop, 22, true),
  androidPhone,
  rootedTablet,
  garagePi,
  homeRouter,
  meshNode,
  officeRouter,
  printer,
  camera,
];

/**
 * The groups the demo's devices are put in, such as rooms, by their id; the phone is in none, as a
 * device can be.
 */
export const DEMO_GROUPS: Readonly<Record<string, string>> = {
  local: 'Rack',
  'windows-server': 'Rack',
  'linux-nas': 'Rack',
  'linux-server': 'Rack',
  'home-router': 'Rack',
  'windows-pc': 'Office',
  'linux-desktop': 'Office',
  'windows-laptop': 'Office',
  'office-router': 'Office',
  printer: 'Office',
  'living-room': 'Living room',
  'linux-laptop': 'Living room',
  'garage-pi': 'Garage',
  'ip-camera': 'Garage',
};

/** The values whose names start with kind and a colon, by what follows the colon. */
function named(values: Values, kind: string): [string, number][] {
  return Object.entries(values)
    .filter(([metric]) => metric.startsWith(kind + ':'))
    .map(([metric, value]) => [metric.slice(kind.length + 1), value]);
}

/** The visitor's time zone, or UTC for servers, as the backend reports it. */
function timeZone(machine: DemoMachine, t: number): TimeZone {
  if (machine.utc) {
    return { name: 'UTC', offsetSeconds: 0 };
  }
  const date = new Date(t * 1000);
  const offsetSeconds = -date.getTimezoneOffset() * 60;
  const name = new Intl.DateTimeFormat('en-US', { timeZoneName: 'short' })
    .formatToParts(date)
    .find((part) => part.type === 'timeZoneName')?.value;
  // Zones without a short name of their own are named by their offset, like Linux does.
  const hours = Math.trunc(Math.abs(offsetSeconds) / 3600);
  const offsetName = `${offsetSeconds < 0 ? '-' : '+'}${String(hours).padStart(2, '0')}`;
  return { name: name && /^[A-Z]{2,5}$/.test(name) ? name : offsetName, offsetSeconds };
}

/** What GET /api/metrics answers for the machine at t, in Unix seconds, running version. */
export function snapshotOf(machine: DemoMachine, t: number, version: string): Snapshot {
  const v = machine.values(t, 0);
  // A router tells no clock, load, version or time zone.
  const linux = machine.os === 'linux' && !machine.router;
  // A phone's app tells no load, waiting or processes, also not with root.
  const phone = machine.device.kind === 'phone';
  const uptimeSeconds = Math.round(machine.bootedDaysAgo * 86400 + (t - openedAt));
  const seed = machine.device.id.length * 17;
  const percentOf = (total: number, percent: number) => Math.round((total * percent) / 100);
  // The load average over a window: the usage at a few moments in it, as busy cores.
  const load = (window: number) => {
    const moments = [0, 1, 2, 3, 4, 5].map(
      (i) => machine.values(t - (i * window) / 6, 0)['cpu'] ?? 0,
    );
    return (moments.reduce((sum, cpu) => sum + cpu, 0) / moments.length / 100) * machine.cores;
  };
  const disks = machine.disks.map((disk) => {
    const read = v[`disk.read:${disk.path}`] ?? 0;
    const write = v[`disk.write:${disk.path}`] ?? 0;
    const busyPercent = Math.min(100, (read + write) / 2e6);
    return {
      path: disk.path,
      totalBytes: Math.round(disk.totalBytes),
      usedBytes: percentOf(disk.totalBytes, v[`disk:${disk.path}`]),
      usedPercent: v[`disk:${disk.path}`],
      readBytesPerSecond: read,
      writeBytesPerSecond: write,
      operationsPerSecond: (read + write) / (64 * 1024) + 2,
      ...(linux ? { busyPercent, latencyMs: 0.4 + busyPercent / 40 } : {}),
    };
  });
  const memoryUsed = percentOf(machine.memoryBytes, v['memory']);
  const temperatures = named(v, 'temperature').map(([sensor, celsius]) => ({ sensor, celsius }));
  const hottest = Math.max(45, ...temperatures.map((temp) => temp.celsius));
  const network = machine.network.map((n) => {
    const receive = v[`network.receive:${n.name}`] ?? 0;
    const send = v[`network.send:${n.name}`] ?? 0;
    return {
      name: n.name,
      // A rough total: the current speed over the time since the machine started.
      receivedBytes: Math.round(receive * uptimeSeconds * 0.8),
      sentBytes: Math.round(send * uptimeSeconds * 0.8),
      receiveBytesPerSecond: receive,
      sendBytesPerSecond: send,
      ...(n.linkMbps ? { linkMbps: n.linkMbps } : {}),
      ...(n.addresses ? { addresses: n.addresses } : {}),
    };
  });
  const extras = (machine.extras ?? []).map((group) => {
    const items = group.items.map((item) =>
      item.unit === 'text' ? item : { ...item, value: v[`extra:${group.id}/${item.id}`] },
    );
    return {
      ...descriptions[group.id],
      ...group,
      items: group.id.startsWith('processes-') ? busiestFirst(items) : items,
    };
  });

  if (machine.checked) {
    return {
      time: new Date(t * 1000).toISOString(),
      uptimeSeconds: 0,
      cpu: { usagePercent: 0, cores: 0 },
      memory: { totalBytes: 0, usedBytes: 0, usedPercent: 0 },
      temperatures: [],
      disks: [],
      network: [],
      gpus: [],
      extras,
    };
  }

  // A phone tells no processor usage, unless its app reads it with root; its page leaves the processor out.
  const cpu = v['cpu'] ?? 0;

  return {
    ...(machine.router
      ? {}
      : {
          version,
          timeZone: timeZone(machine, t),
          system: machine.system,
          responseMilliseconds: v['response'],
        }),
    time: new Date(t * 1000).toISOString(),
    uptimeSeconds,
    cpu: {
      usagePercent: cpu,
      cores: machine.cores,
      coreUsagePercent: Array.from({ length: machine.cores }, (_, core) =>
        vary(t, 0, seed + core, cpu, 0, 100, [cpu * 0.8 + 4, 6]),
      ),
      ...(machine.router
        ? {}
        : {
            clockMHz: Math.round(
              machine.maxClockMHz * (0.45 + (0.55 * Math.min(100, cpu * 3)) / 100),
            ),
          }),
      ...(linux && !phone
        ? {
            loadAverage: { one: load(60), five: load(300), fifteen: load(900) },
            ioWaitPercent: Math.min(
              20,
              disks.reduce((sum, d) => sum + (d.busyPercent ?? 0), 0) / 20,
            ),
            stealPercent: 0,
            processes: {
              total: Math.round(140 + machine.cores * 12 + v['memory']),
              running: Math.max(1, Math.round((cpu / 100) * machine.cores)),
            },
          }
        : {}),
    },
    memory: {
      totalBytes: machine.memoryBytes,
      usedBytes: memoryUsed,
      usedPercent: v['memory'],
      availableBytes: machine.memoryBytes - memoryUsed,
      ...(linux ? { cachedBytes: Math.round((machine.memoryBytes - memoryUsed) * 0.6) } : {}),
      ...(machine.swapBytes
        ? {
            swap: {
              totalBytes: machine.swapBytes,
              usedBytes: percentOf(machine.swapBytes, v['swap']),
              usedPercent: v['swap'],
            },
          }
        : {}),
    },
    temperatures,
    disks,
    network,
    gpus: (machine.gpus ?? []).map((gpu) => {
      const usage = v[`gpu:${gpu.name}`];
      return {
        name: gpu.name,
        usagePercent: usage,
        ...(gpu.memoryBytes
          ? {
              memoryTotalBytes: gpu.memoryBytes,
              memoryUsedBytes: percentOf(gpu.memoryBytes, v[`gpu.memory:${gpu.name}`]),
            }
          : {}),
        // Windows reports no GPU temperature.
        ...(linux && gpu.memoryBytes ? { celsius: 36 + usage * 0.4 } : {}),
      };
    }),
    ...(machine.throttling ? { throttling: machine.throttling } : {}),
    ...(v['battery'] !== undefined
      ? {
          battery: {
            percent: v['battery'],
            pluggedIn: machine.onCharger || charging(t),
            ...(machine.batteryDetails
              ? { watts: charging(t) ? 38 : 7 + cpu * 0.2, healthPercent: 91 }
              : {}),
          },
        }
      : {}),
    ...(machine.fans
      ? {
          fans: machine.fans.map((name, i) => ({
            name,
            rpm: Math.round(800 + (hottest - 35) * 60 + i * 140),
          })),
        }
      : {}),
    ...(machine.extras ? { extras } : {}),
  };
}

/**
 * Sorts the processes add-on's items busiest first, as the add-on lists them, and numbers processes of the same
 * name in that order, as it does: "cc1plus", "cc1plus (2)".
 */
function busiestFirst(items: Extra['items']): Extra['items'] {
  const seen: Record<string, number> = {};
  return [...items]
    .sort((a, b) => (b.value ?? 0) - (a.value ?? 0))
    .map((item) => {
      const name = item.label;
      seen[name] = (seen[name] ?? 0) + 1;
      return { ...item, label: seen[name] > 1 ? `${name} (${seen[name]})` : name };
    });
}

/** How the machine's extras that keep their history are described, by metric, as GET /api/history says. */
export function extraInfoOf(machine: DemoMachine): Record<string, ExtraInfo> {
  const info: Record<string, ExtraInfo> = {};
  for (const group of machine.extras ?? []) {
    for (const item of group.items.filter((i) => i.history)) {
      info[`extra:${group.id}/${item.id}`] = {
        title: group.title,
        titles: group.titles,
        label: item.label,
        labels: item.labels,
        unit: item.unit,
      };
    }
  }
  return info;
}
