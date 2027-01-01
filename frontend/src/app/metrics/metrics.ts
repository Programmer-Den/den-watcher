import { HttpClient, HttpResponse } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { Observable, map } from 'rxjs';

import { Alert } from '../alerts/alert';
import { WiFiHistory, WiFiPlace } from '../compare/wifi';
import { LOCAL_DEVICE } from '../devices/devices';
import { Extra, ExtraInfo } from './extras';
import { System } from './system';

/** The usage of the machine at one point in time, as served by GET /api/metrics. */
export interface Snapshot {
  /** The version of den-watcher on the device; missing on versions from before it was reported. */
  version?: string;
  time: string;
  /** The time zone the device's clock is set to; missing on versions from before it was reported. */
  timeZone?: TimeZone;
  uptimeSeconds: number;
  cpu: {
    usagePercent: number;
    cores: number;
    /** The usage of each core; missing where the OS does not report it. */
    coreUsagePercent?: number[];
    /** The clock of the fastest group of cores; missing where the OS does not report it. */
    clockMHz?: number;
    /** Missing on Windows, which has no load average. */
    loadAverage?: LoadAverage;
    /** Share of time spent waiting for disks; only reported by Linux. */
    ioWaitPercent?: number;
    /** Share of time a virtual machine waited for its host; only reported by Linux. */
    stealPercent?: number;
    /** Only reported by Linux. */
    processes?: { total: number; running: number };
  };
  memory: {
    totalBytes: number;
    usedBytes: number;
    usedPercent: number;
    /** What programs can still get, including cache the system frees when needed. */
    availableBytes?: number;
    /** Cache and buffers; only reported by Linux. */
    cachedBytes?: number;
    /** Missing when the machine has no swap space. */
    swap?: Swap;
  };
  /** Empty when the machine exposes no temperature sensor. */
  temperatures: Temperature[];
  /** One entry per path in the backend's DISK_PATHS setting. */
  disks: Disk[];
  /** The machine's network cards; empty when it has none. */
  network: NetworkInterface[];
  /** The GPUs whose usage the OS reports; missing from devices that run an older version. */
  gpus?: Gpu[];
  /** Only reported by Raspberry Pis. */
  throttling?: Throttling;
  /** Only reported by machines with a battery. */
  battery?: Battery;
  /** Only reported where Linux knows the fans, such as a Raspberry Pi 5. */
  fans?: Fan[];
  /** Values beyond the ones above, which the device describes itself; missing when it has none. */
  extras?: Extra[];
  /** What the machine is, read once at start; missing on versions from before it was reported. */
  system?: System;
  /**
   * How long the device took to answer the hub's last reading, which the hub measures; missing for
   * the hub itself, routers, checks and from hubs of older versions.
   */
  responseMilliseconds?: number;
  /**
   * The add-ons whose report was left behind on the device, as they stopped unexpectedly, by name;
   * missing when there is none, and from devices of older versions.
   */
  addOnsStopped?: string[];
  /**
   * How far the device's clock is ahead of the hub's in seconds, behind when negative, as the hub
   * measures it; missing on the hub itself, routers, checks, phones and from hubs of older versions.
   */
  clockOffsetSeconds?: number;
}

export interface Fan {
  name: string;
  rpm: number;
}

/** The charge of the machine's batteries, and whether it runs on mains power. */
export interface Battery {
  percent: number;
  pluggedIn: boolean;
  /** Power flowing in or out; only reported by Linux. */
  watts?: number;
  /** How much the battery holds compared to when it was new; only reported by Linux. */
  healthPercent?: number;
}

/** The time zone of a device's clock: its short name, such as "CEST", and how far it is ahead of UTC. */
export interface TimeZone {
  name: string;
  offsetSeconds: number;
}

/** The average number of processes running or waiting over the last 1, 5 and 15 minutes. */
export interface LoadAverage {
  one: number;
  five: number;
  fifteen: number;
}

export interface Swap {
  totalBytes: number;
  usedBytes: number;
  usedPercent: number;
}

/** A condition a Raspberry Pi's firmware reports about its power supply and clock. */
export type ThrottlingCondition =
  'undervoltage' | 'frequencyCapped' | 'throttled' | 'softTemperatureLimit';

/** The conditions that hold now, and those that held at some point since the Pi started. */
export interface Throttling {
  now: ThrottlingCondition[];
  sinceBoot: ThrottlingCondition[];
}

export interface Temperature {
  sensor: string;
  celsius: number;
}

/** The usage of the filesystem that holds one path, and how fast its disk reads and writes. */
export interface Disk {
  path: string;
  totalBytes: number;
  usedBytes: number;
  usedPercent: number;
  /** Missing where the disk's counters cannot be read, such as a network share. */
  readBytesPerSecond?: number;
  writeBytesPerSecond?: number;
  /** Reads and writes per second. */
  operationsPerSecond?: number;
  /** Share of time the disk was busy; only reported by Linux. */
  busyPercent?: number;
  /** Average time per read or write; only reported by Linux. */
  latencyMs?: number;
}

/** The traffic of one network interface, with the speed since the previous request. */
export interface NetworkInterface {
  name: string;
  receivedBytes: number;
  sentBytes: number;
  receiveBytesPerSecond: number;
  sendBytesPerSecond: number;
  /** Packets with errors since the machine started; missing when there were none. */
  errors?: number;
  /** Packets thrown away since the machine started; missing when there were none. */
  dropped?: number;
  /** The speed the interface is connected at; missing where unknown, such as most Wi-Fi cards. */
  linkMbps?: number;
  /** IPv4 addresses. */
  addresses?: string[];
}

/** The usage of one graphics processor. Memory and temperature are missing where it does not report them. */
export interface Gpu {
  name: string;
  usagePercent: number;
  memoryTotalBytes?: number;
  memoryUsedBytes?: number;
  celsius?: number;
}

/**
 * The machine's usage over a time range, as served by GET /api/history.
 * Times are Unix seconds; each point is the average over one step.
 */
export interface History {
  from: number;
  to: number;
  stepSeconds: number;
  /** How many days of history the backend keeps (its RETENTION_DAYS setting). */
  retentionDays: number;
  series: Series[];
  /**
   * Set for a device that is not answering: when its newest reading is from,
   * in Unix seconds. The range then ends there instead of now.
   */
  lastReading?: number;
  /** Describes the series of extras ("extra:<group>/<value>"), by metric. */
  extras?: Record<string, ExtraInfo>;
}

/**
 * The values of one metric over time. The metric is "cpu", "memory", "swap" or "battery" (percent),
 * or a kind followed by the disk, sensor or interface it belongs to: "disk:/"
 * (percent), "disk.read:/" or "disk.write:/" (bytes per second), "temperature:cpu_thermal" (°C),
 * "network.receive:eth0" or "network.send:eth0" (bytes per second), "gpu:AMD GPU" or
 * "gpu.memory:AMD GPU" (percent), or an extra such as "extra:pressure/cpu" (as History.extras describes).
 */
export interface Series {
  metric: string;
  points: Point[];
}

export interface Point {
  time: number;
  value: number;
}

/** What happened to a device in a range, as GET /api/events serves it. */
export interface DeviceEvents {
  from: number;
  to: number;
  /** Oldest first. */
  events: DeviceEvent[];
}

/**
 * Something that happened to a device: an alert, a time it did not answer the hub, a reboot or an
 * update of Den-Watcher on it; a newer backend may name kinds this page does not know yet.
 */
export interface DeviceEvent {
  kind: 'alert' | 'outage' | 'reboot' | 'update';
  /** When it happened or started, in Unix seconds. */
  time: number;
  /** When an alert or outage ended, in Unix seconds; missing while an alert lasts. */
  end?: number;
  /** The new version of an update. */
  detail?: string;
  /** The alert of an alert event. */
  alert?: Alert;
}

/** Reads the usage of a device from the backend: the one it runs on unless another is named. */
@Injectable({ providedIn: 'root' })
export class MetricsService {
  private readonly http = inject(HttpClient);

  current(device = LOCAL_DEVICE.id): Observable<Snapshot> {
    return this.http.get<Snapshot>('/api/metrics', { params: deviceParam(device) });
  }

  /** The usage of every device that answers, by its id; one whose usage cannot be read is left out. */
  fleet(): Observable<Record<string, Snapshot>> {
    return this.http.get<Record<string, Snapshot>>('/api/devices/metrics');
  }

  /** The usage from `from` to `to`, both Unix seconds, such as from nowSeconds(). */
  history(
    from: number,
    to: number,
    device = LOCAL_DEVICE.id,
    prefix?: string,
  ): Observable<History> {
    return this.http.get<History>('/api/history', {
      params: { from, to, ...deviceParam(device), ...(prefix ? { prefix } : {}) },
    });
  }

  /** The usage from `from` to `to` as a CSV file, with the name the backend gives it. */
  historyCsv(from: number, to: number, device = LOCAL_DEVICE.id): Observable<HttpResponse<Blob>> {
    return this.http.get('/api/history.csv', {
      params: { from, to, ...deviceParam(device) },
      responseType: 'blob',
      observe: 'response',
    });
  }

  /** What the Wi-Fi of every device saw nearby from `from` to `to`, both Unix seconds. */
  wifi(from: number, to: number): Observable<WiFiHistory> {
    return this.http.get<WiFiHistory>('/api/wifi', { params: { from, to } });
  }

  /** How a phone was used from `from` to `to`, both Unix seconds: its screen time, unlocks and apps. */
  phoneUsage(from: number, to: number, device: string): Observable<PhoneUsage> {
    return this.http.get<PhoneUsage>('/api/phone/usage', {
      params: { from, to, ...deviceParam(device) },
    });
  }

  /** Which Wi-Fi a phone was connected to from `from` to `to`, both Unix seconds, and when. */
  phoneWifi(from: number, to: number, device: string): Observable<PhoneWifi> {
    return this.http.get<PhoneWifi>('/api/phone/wifi', {
      params: { from, to, ...deviceParam(device) },
    });
  }

  /** Where a phone was from `from` to `to`, both Unix seconds. */
  phoneRoute(from: number, to: number, device: string): Observable<PhoneRoute> {
    return this.http.get<PhoneRoute>('/api/phone/route', {
      params: { from, to, ...deviceParam(device) },
    });
  }

  /** Which Wi-Fi networks a phone's scan closest to `time`, in Unix seconds, found. */
  phoneScan(time: number, device: string): Observable<PhoneScanAnswer> {
    return this.http.get<PhoneScanAnswer>('/api/phone/scan', {
      params: { time, ...deviceParam(device) },
    });
  }

  /**
   * The places the phones scanned the Wi-Fi networks at from `from` to `to`, both Unix seconds, each
   * with every network any of them heard there.
   */
  wifiPositions(from: number, to: number): Observable<WiFiPositions> {
    return this.http.get<WiFiPositions>('/api/wifi/positions', { params: { from, to } });
  }

  /**
   * Where the hub learned the access points around town are, from the phones' scans with a GPS
   * position, and the phones' ways from `from` to `to`, in Unix seconds, placed by them alone.
   */
  townWifi(from: number, to: number): Observable<TownWiFi> {
    return this.http.get<TownWiFi>('/api/wifi/town', { params: { from, to } });
  }

  /**
   * Where a PC or laptop was from `from` to `to`, both Unix seconds, by the Wi-Fi it heard: at a phone
   * nearby that heard much the same, or by the access points placed around town.
   */
  deviceWay(from: number, to: number, device: string): Observable<DeviceWay> {
    return this.http.get<DeviceWay>('/api/device/way', { params: { from, to, device } });
  }

  /** Names a place of the phones' scans; an empty name takes its name away. */
  renamePosition(id: number, name: string): Observable<void> {
    return this.http.put<void>(`/api/wifi/positions/${id}/name`, { name });
  }

  /** Makes the scans of a place count to another from then on, or to itself again for null. */
  mergePosition(id: number, into: number | null): Observable<void> {
    return this.http.put<void>(`/api/wifi/positions/${id}/merged-into`, { into });
  }

  /** Tells the hub two places are not one, so they are not suggested as one. */
  keepPositionsApart(id: number, other: number): Observable<void> {
    return this.http.post<void>(`/api/wifi/positions/${id}/apart`, { other });
  }

  /** The places named on the page, by what a device's Wi-Fi hears there. */
  wifiPlaces(): Observable<WiFiPlace[]> {
    return this.http
      .get<{ places: WiFiPlace[] | null }>('/api/wifi/places')
      .pipe(map((answer) => answer.places ?? []));
  }

  /** Keeps the places named on the page, in place of the ones before. */
  saveWifiPlaces(places: WiFiPlace[]): Observable<unknown> {
    return this.http.put('/api/wifi/places', { places });
  }

  /** The floors drawn for the Wi-Fi coverage map, and the points measured on them. */
  survey(): Observable<SurveyFloor[]> {
    return this.http
      .get<{ floors: SurveyFloor[] }>('/api/wifi/survey')
      .pipe(map((answer) => answer.floors));
  }

  /** Adds a floor to the coverage map, or changes the one with the id. */
  saveSurveyFloor(
    id: number | null,
    name: string,
    rooms: SurveyRoom[],
  ): Observable<{ id: number } | null> {
    return id === null
      ? this.http.post<{ id: number }>('/api/wifi/survey/floors', { name, rooms })
      : this.http.put<null>(`/api/wifi/survey/floors/${id}`, { name, rooms });
  }

  /** Deletes a floor of the coverage map with its points. */
  deleteSurveyFloor(id: number): Observable<void> {
    return this.http.delete<void>(`/api/wifi/survey/floors/${id}`);
  }

  /** Adds a point where the user stands now with the phone, which its next scan fills. */
  addSurveyPoint(floor: number, x: number, y: number, phone: string): Observable<{ id: number }> {
    return this.http.post<{ id: number }>(`/api/wifi/survey/floors/${floor}/points`, {
      x,
      y,
      phone,
    });
  }

  deleteSurveyPoint(id: number): Observable<void> {
    return this.http.delete<void>(`/api/wifi/survey/points/${id}`);
  }

  /** What happened to a device from `from` to `to`, both Unix seconds. */
  events(from: number, to: number, device = LOCAL_DEVICE.id): Observable<DeviceEvents> {
    return this.http.get<DeviceEvents>('/api/events', {
      params: { from, to, ...deviceParam(device) },
    });
  }
}

/** The backend answers for the device it runs on when a request names none. */
function deviceParam(device: string): Record<string, string> {
  return device === LOCAL_DEVICE.id ? {} : { device };
}

/**
 * What GET /api/phone/usage answers: how a phone was used, from what its app reads with usage
 * access, in steps of whole hours. Times are Unix seconds.
 */
export interface PhoneUsage {
  from: number;
  to: number;
  stepSeconds: number;
  /** How long apps were in use in the range in all. */
  screenSeconds: number;
  /** How often the phone was unlocked in the range. */
  unlocks: number;
  /** The steps anything happened in, by time. */
  steps: { time: number; screenSeconds: number; unlocks?: number }[];
  /** The apps used in the range, the longest used first; opens counts the uses that started in it. */
  apps: { app: string; label?: string; seconds: number; opens: number }[];
}

/**
 * What GET /api/phone/wifi answers: which Wi-Fi a phone was connected to and when, from what its
 * app reads with the location permission, oldest first, each whole, also one that reaches over the
 * edge of the range. Times are Unix seconds.
 */
export interface PhoneWifi {
  from: number;
  to: number;
  connections: { ssid: string; start: number; end: number }[];
}

/**
 * What GET /api/phone/route answers: where a phone was, from what its app reads with the location
 * permission, oldest first. Times are Unix seconds, lat and lon degrees, accuracy meters.
 */
export interface PhoneRoute {
  from: number;
  to: number;
  points: RoutePoint[];
  /** Set when the range had more points than the hub returns, so only the newest are in points. */
  cut?: boolean;
}

/** One point of a phone's location route. */
export interface RoutePoint {
  time: number;
  lat: number;
  lon: number;
  accuracy: number;
}

/**
 * What GET /api/phone/scan answers: the phone's scan of the Wi-Fi networks nearby closest to
 * `time`, within a few minutes of it, or null when it made none then. Times are Unix seconds.
 */
export interface PhoneScanAnswer {
  time: number;
  scan: PhoneScan | null;
}

/** One scan of a phone: when, and the networks it found, the strongest first. */
export interface PhoneScan {
  time: number;
  networks: ScannedNetwork[];
}

/** One network a phone's scan found. The SSID is left out for a hidden network. */
export interface ScannedNetwork {
  /** Tells the access point apart; scans stored before it was kept have none. */
  id?: string;
  ssid?: string;
  signalPercent: number;
  signalDBm?: number;
  frequencyMHz?: number;
  security?: string;
  generation?: number;
  connected?: boolean;
}

/** The places the phones scanned the Wi-Fi networks at, the one with the most scans first. */
export interface WiFiPositions {
  from: number;
  to: number;
  places: WiFiPosition[];
}

/** What GET /api/wifi/town answers: the access points placed around town and the phones' ways. */
export interface TownWiFi {
  from: number;
  to: number;
  /** How many scans with a GPS position the hub learned from, the oldest at `learnedFrom`. */
  learned: number;
  learnedFrom?: number;
  /** How many access points were left out: heard too far apart (`moving`), or at one point only. */
  moving: number;
  once: number;
  /** The placed access points, those heard at the most points first. */
  accessPoints: TownAccessPoint[];
  tracks: TownTrack[];
}

/** An access point the hub placed: the middle of where it was heard, and how far around that. */
export interface TownAccessPoint {
  id: string;
  /** Left out for a hidden network. */
  ssid?: string;
  lat: number;
  lon: number;
  meters: number;
  /** At how many points of the phones' routes it was heard, in how many scans. */
  points: number;
  scans: number;
  signalPercent: number;
  first: number;
  last: number;
  connected?: boolean;
}

/** One phone's way, placed by the access points it heard. */
export interface TownTrack {
  device: string;
  points: TownTrackPoint[];
}

/** Where a scan places its phone; `known` is 0 for a scan without a placed access point, a gap. */
export interface TownTrackPoint {
  time: number;
  known: number;
  lat?: number;
  lon?: number;
  /** How sure the position is, in meters. */
  meters?: number;
  /** Where the phone's GPS was, and how far that is from the position by Wi-Fi. */
  gps?: { lat: number; lon: number; offMeters?: number };
}

/** Where a PC or laptop was, by the Wi-Fi it heard, as GET /api/device/way tells. */
export interface DeviceWay {
  from: number;
  to: number;
  /** Each scan of its Wi-Fi in the range, oldest first. */
  points: DeviceWayPoint[];
}

/**
 * Where one scan of a PC's Wi-Fi places it: by a phone nearby, at that phone's position, or by the
 * access points placed around town; neither leaves a gap, without `lat`, `lon` and `meters`.
 */
export interface DeviceWayPoint {
  time: number;
  by?: 'phone' | 'wifi';
  lat?: number;
  lon?: number;
  /** How sure the position is, in meters. */
  meters?: number;
  /** The phone that placed it, and how alike what both heard was, in percent. */
  phone?: string;
  alike?: number;
  /** How many of the access points it heard are placed around town. */
  known: number;
}

/** A place the phones scanned the Wi-Fi networks at, with all networks heard there. */
export interface WiFiPosition {
  lat: number;
  lon: number;
  /** Tells the place apart; the hub keeps it, so it stays the same as the range changes. */
  id: number;
  /** What the user called it, if anything. */
  name?: string;
  /** The places merged into it, whose scans count to it, and those kept apart from it, by id. */
  merged?: number[];
  apart?: number[];
  scans: number;
  /** When the first and the last scan there were made, in Unix seconds. */
  first: number;
  last: number;
  /** The phones that scanned there, by id. */
  devices: string[];
  /** The networks heard there, the best heard first. */
  networks: PositionNetwork[];
  /** The other places that heard some of the same access points, the most alike first. */
  related?: RelatedPosition[];
}

/** Another place that heard some of the same access points as a place. */
export interface RelatedPosition {
  /** Its index among the places. */
  place: number;
  /** How many access points both heard, and that share of all either heard, in percent. */
  shared: number;
  percent: number;
}

/**
 * A network heard at a place, all access points of its name together. A hidden network has no SSID
 * and is told apart by its id, if the scans had one.
 */
export interface PositionNetwork {
  ssid?: string;
  id?: string;
  /** How many access points had the name; left out when the scans did not tell them apart. */
  accessPoints?: number;
  frequenciesMHz?: number[];
  security?: string;
  /** The best signal any phone heard it at, in percent. */
  signalPercent: number;
  last: number;
  connected?: boolean;
  /** The phones that heard it there, the one hearing it best first. */
  devices: PositionSighting[];
}

/** How one phone heard a network at a place. */
export interface PositionSighting {
  device: string;
  signalPercent: number;
  last: number;
  scans: number;
}

/** A floor of the Wi-Fi coverage map; all lengths are in meters, from any corner the user picked. */
export interface SurveyFloor {
  id: number;
  name: string;
  rooms: SurveyRoom[];
  points: SurveyPoint[];
}

/** A room, a rectangle: x and width go to the right, y and length down. */
export interface SurveyRoom {
  name: string;
  x: number;
  y: number;
  width: number;
  length: number;
}

/** A point the user measured the Wi-Fi at. */
export interface SurveyPoint {
  id: number;
  x: number;
  y: number;
  phone: string;
  /** When the user tapped, in Unix seconds on the hub's clock. */
  time: number;
  /** Whether it waits for the phone's scan, got none within a minute, or has one. */
  state: 'waiting' | 'failed' | 'done';
  scanTime?: number;
  networks?: SurveyNetwork[];
}

/** An access point the phone heard at a point; ids and boxes as in WiFiAccessPoint. */
export interface SurveyNetwork {
  id: string;
  box: string;
  ssid?: string;
  signalDBm: number;
  frequencyMHz?: number;
}

/** This computer's time in whole Unix seconds, as the history is asked for. */
export function nowSeconds(): number {
  return Math.floor(Date.now() / 1000);
}
