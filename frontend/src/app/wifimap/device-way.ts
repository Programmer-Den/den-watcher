import { formatDate, formatNumber } from '@angular/common';
import { Component, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed, toObservable } from '@angular/core/rxjs-interop';
import { catchError, of, switchMap } from 'rxjs';

import { HubConnection } from '../connection/connection';
import { DeviceService } from '../devices/devices';
import { HistoryStore } from '../history/history-store';
import { I18n } from '../i18n/i18n';
import { DeviceWay, DeviceWayPoint, MetricsService, nowSeconds } from '../metrics/metrics';
import { MapFrame } from '../map/map-frame';
import { LatLon, MapViewport, Spot } from '../map/map-view';
import { MapZoom } from '../map/map-zoom';
import { PageVisibility } from '../page-visibility';
import { phoneName } from './phone-name';
import { BREAK_SECONDS } from './town';

/** How often the way is read again: a laptop keeps a scan every 5 minutes. */
export const WAY_REFRESH_MS = 5 * 60_000;

/** The size of the map, in its own units, as the phone's route. */
const MAP_WIDTH = 640;
const MAP_HEIGHT = 360;
const MAP_PADDING = 32;

/** How close two points may be drawn, in map units, before only the newer of them gets a dot. */
const DOT_SPACING = 8;

/** How long a degree of latitude is, in meters, near enough for a circle on the map. */
const METERS_PER_DEGREE = 111_320;

/** A scan that was placed, with where. */
export type PlacedPoint = DeviceWayPoint & { lat: number; lon: number; meters: number };

/** Whether a scan was placed, by a phone or by the Wi-Fi around town. */
export function placed(p: DeviceWayPoint): p is PlacedPoint {
  return !!p.by && p.lat !== undefined && p.lon !== undefined;
}

/**
 * The lines the way is drawn with, as indexes into the points: broken where a scan was not placed or
 * the laptop scanned nothing for BREAK_SECONDS, as while it slept.
 */
export function wayLines(points: DeviceWayPoint[]): number[][] {
  const lines: number[][] = [];
  let line: number[] = [];
  let last = -Infinity;
  points.forEach((p, i) => {
    if (!placed(p) || p.time - last > BREAK_SECONDS) {
      if (line.length > 0) {
        lines.push(line);
      }
      line = [];
    }
    if (placed(p)) {
      line.push(i);
    }
    last = p.time;
  });
  if (line.length > 0) {
    lines.push(line);
  }
  return lines;
}

/** A point as drawn: where, and its circle of how sure it is, in map units. */
type Drawn = Spot & { r: number };

/**
 * Where a PC or laptop was over the picked range, by the Wi-Fi networks it heard: at the position of a
 * phone nearby that heard much the same, or by the access points the phones placed around town. Shown
 * on an OpenStreetMap map, each point colored by how it was placed; a click on one tells how. Left out
 * for a device whose scans the hub does not keep, such as one without the Wi-Fi add-on.
 */
@Component({
  selector: 'app-device-way',
  imports: [MapFrame, MapZoom],
  templateUrl: './device-way.html',
  styleUrl: './device-way.css',
})
export class DeviceWayCard {
  protected readonly i18n = inject(I18n);
  protected readonly connection = inject(HubConnection);
  private readonly metrics = inject(MetricsService);
  private readonly devices = inject(DeviceService);
  private readonly store = inject(HistoryStore);
  private readonly page = inject(PageVisibility);

  protected readonly way = signal<DeviceWay | null>(null);

  /** The map, which opens on the whole way and keeps the user's zoom as it moves on. */
  protected readonly viewport = new MapViewport(MAP_WIDTH, MAP_HEIGHT, MAP_PADDING);
  protected readonly failedTiles = signal<ReadonlySet<string>>(new Set());

  /** The scans that were placed, and how many by each. */
  protected readonly placed = computed(() => (this.way()?.points ?? []).filter(placed));
  protected readonly byPhone = computed(() => this.placed().filter((p) => p.by === 'phone').length);
  protected readonly byWifi = computed(() => this.placed().length - this.byPhone());
  protected readonly gaps = computed(() => (this.way()?.points.length ?? 0) - this.placed().length);

  /** Each point as drawn, by its index among the way's points; null for a gap. */
  protected readonly drawn = computed((): (Drawn | null)[] => {
    if (!this.viewport.view()) {
      return [];
    }
    return (this.way()?.points ?? []).map((p) => (placed(p) ? this.at(p) : null));
  });

  /**
   * The points that get a dot, by their index, oldest first: of points drawn closer together than
   * DOT_SPACING, as while the laptop stays at a place, only the newest, so a month of scans every 5
   * minutes does not pile up thousands of dots. The newest and the picked point always get one.
   */
  protected readonly dots = computed(() => {
    const cells = new Map<string, number>();
    this.drawn().forEach((d, i) => {
      if (d) {
        cells.set(`${Math.round(d.x / DOT_SPACING)} ${Math.round(d.y / DOT_SPACING)}`, i);
      }
    });
    const dots = new Set(cells.values());
    for (const i of [this.latest(), this.selected()]) {
      if (this.drawn()[i]) {
        dots.add(i);
      }
    }
    return [...dots].sort((a, b) => a - b);
  });

  /** The lines of the way as SVG point lists. */
  protected readonly lines = computed(() => {
    const drawn = this.drawn();
    if (drawn.length === 0) {
      return [];
    }
    return wayLines(this.way()?.points ?? []).map((line) =>
      line.map((i) => `${drawn[i]!.x},${drawn[i]!.y}`).join(' '),
    );
  });

  /** The time of the point shown, kept by time as the way moves on. */
  protected readonly selectedTime = signal<number | null>(null);
  protected readonly selected = computed(() => {
    const time = this.selectedTime();
    return time === null ? -1 : (this.way()?.points.findIndex((p) => p.time === time) ?? -1);
  });
  protected readonly selectedPoint = computed(() => this.way()?.points[this.selected()] ?? null);

  /** The index of the newest placed point, which is drawn larger. */
  protected readonly latest = computed(() => {
    const points = this.way()?.points ?? [];
    for (let i = points.length - 1; i >= 0; i--) {
      if (placed(points[i])) {
        return i;
      }
    }
    return -1;
  });

  /** A time of the way, with the weekday and date, in the page's language. */
  protected time(seconds: number): string {
    return formatDate(seconds * 1000, this.i18n.t('format.dateTime'), this.i18n.language());
  }

  /** How a point was placed, such as "By Den's phone nearby, 85 % alike Wi-Fi · ± 15 m". */
  protected how(p: DeviceWayPoint): string {
    if (!placed(p)) {
      return this.i18n.t('deviceWay.gap');
    }
    const meters = this.i18n.t('phoneRoute.accuracy', {
      meters: formatNumber(p.meters, this.i18n.language(), '1.0-0'),
    });
    const how =
      p.by === 'phone'
        ? this.i18n.t('deviceWay.byPhoneDetail', {
            phone: phoneName(p.phone ?? '', this.devices.devices(), this.i18n),
            alike: formatNumber(p.alike ?? 0, this.i18n.language(), '1.0-0'),
          })
        : this.i18n.plural(p.known, 'deviceWay.byWifiDetail.one', 'deviceWay.byWifiDetail.other');
    return `${how} · ${meters}`;
  }

  /** Shows how the point at index was placed, or hides it when it is shown already. */
  protected select(index: number): void {
    const time = this.way()?.points[index]?.time ?? null;
    this.selectedTime.set(time === this.selectedTime() ? null : time);
  }

  /** Shows the placed point before or after the selected one, by step. */
  protected step(by: number): void {
    const points = this.way()?.points ?? [];
    for (let i = this.selected() + by; i >= 0 && i < points.length; i += by) {
      if (placed(points[i])) {
        this.selectedTime.set(points[i].time);
        return;
      }
    }
  }

  /** Whether there is a placed point before or after the selected one. */
  protected canStep(by: number): boolean {
    const points = this.way()?.points ?? [];
    for (let i = this.selected() + by; i >= 0 && i < points.length; i += by) {
      if (placed(points[i])) {
        return true;
      }
    }
    return false;
  }

  protected tileFailed(href: string): void {
    this.failedTiles.update((failed) => new Set([...failed, href]));
  }

  /** Where a place is drawn, with a circle of its meters around it. */
  private at(p: LatLon & { meters: number }): Drawn {
    const at = this.viewport.at(p);
    const north = this.viewport.at({ lat: p.lat + p.meters / METERS_PER_DEGREE, lon: p.lon });
    return { ...at, r: Math.abs(at.y - north.y) };
  }

  constructor() {
    const asked = computed(() => ({
      device: this.devices.selectedId(),
      span: this.store.span(),
    }));
    toObservable(asked)
      .pipe(
        switchMap(({ device, span }) => {
          this.way.set(null);
          this.selectedTime.set(null);
          this.viewport.show([], true);
          return this.page.poll(WAY_REFRESH_MS, () => {
            const to = nowSeconds();
            // A hub without the way, as an older one, leaves the card out.
            return this.metrics.deviceWay(to - span, to, device).pipe(catchError(() => of(null)));
          });
        }),
        takeUntilDestroyed(),
      )
      .subscribe((way) => {
        if (way) {
          this.way.set(way);
          this.viewport.show(way.points.filter(placed));
        }
      });
  }
}
