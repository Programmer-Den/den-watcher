import { DecimalPipe, formatDate, formatNumber } from '@angular/common';
import { Component, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed, toObservable } from '@angular/core/rxjs-interop';
import { Observable, catchError, forkJoin, map, of, switchMap } from 'rxjs';

import { AlertLevel } from '../alerts/alert';
import { AlertIcon } from '../alerts/alert-icon';
import { alertText, worstLevel } from '../alerts/alerts';
import { HubConnection } from '../connection/connection';
import { FleetValues } from '../devices/fleet-values';
import {
  DEVICE_GROUPS,
  Device,
  DeviceService,
  DeviceState,
  deviceName,
  deviceState,
} from '../devices/devices';
import { StatusDot } from '../devices/status-dot';
import {
  EnergyPriceService,
  HOURS_PER_MONTH,
  deviceEnergy,
  energyCost,
  formatEnergy,
  formatMoney,
} from '../energy/energy-price';
import { I18n } from '../i18n/i18n';
import { localized } from '../metrics/extras';
import { MetricsService, nowSeconds } from '../metrics/metrics';
import { Summary } from '../metrics/summary';
import { PageVisibility } from '../page-visibility';

/** Something on a device that needs a look, for the list at the top of the home page. */
export interface Problem {
  device: Device;
  level: AlertLevel;
  text: string;
}

/** One device on the home page, with its state and main values. */
interface Tile {
  device: Device;
  name: string;
  state: DeviceState;
  alert: AlertLevel | null;
  summary: Summary | null;
  /** What it does instead of values: that it does not answer, is not in use or is only checked. */
  note: string;
  /** What its energy costs a month, with how that was worked out; null without a price or power values. */
  cost: { text: string; hint: string } | null;
}

/** The stretch of history a device's cost a month is worked out from: the last day. */
export const ENERGY_SECONDS = 86400;

/** The least time measured that a device's cost a month is told from: an hour. */
const MIN_ENERGY_SECONDS = 3600;

/** How often the energy of the last day is read again: every 5 minutes, as it changes slowly. */
const ENERGY_REFRESH_MS = 5 * 60 * 1000;

/** How long a device whose history had no power values is not asked again. */
const NO_POWER_RETRY_MS = 60 * 60 * 1000;

/** What a device used in the last day by its history, and the names of the values that tell it. */
interface DayEnergy {
  wattHours: number;
  /** How many seconds of the last day it is from: all of them, but less for a server measured only for part of it. */
  seconds: number;
  parts: { label: string; labels?: Record<string, string> }[];
}

/**
 * The home page of a hub: one sentence on how the devices are, what needs a look, and every
 * device as an even tile with its main values, by group as in the list of devices. A click on a
 * problem or a tile shows the device on its own.
 */
@Component({
  selector: 'app-home',
  imports: [AlertIcon, DecimalPipe, StatusDot],
  templateUrl: './home.html',
  styleUrl: './home.css',
})
export class Home {
  protected readonly devices = inject(DeviceService);
  protected readonly i18n = inject(I18n);
  private readonly connection = inject(HubConnection);
  private readonly fleet = inject(FleetValues);
  private readonly metrics = inject(MetricsService);
  private readonly page = inject(PageVisibility);
  private readonly energy = inject(EnergyPriceService);
  protected readonly deviceName = (device: Device) => deviceName(device, this.i18n);

  /** Alerts first, then the devices that do not answer, each device's worst first. */
  protected readonly problems = computed((): Problem[] =>
    problemsOf(this.devices.devices(), this.i18n),
  );

  protected readonly counts = computed(() => {
    const states = this.devices.devices().map((d) => deviceState(d, this.connection.lost()));
    const looked = new Set(this.problems().map((p) => p.device.id));
    return {
      look: looked.size,
      fine: this.devices.devices().filter((d, i) => states[i] === 'reachable' && !looked.has(d.id))
        .length,
      notInUse: states.filter((s) => s === 'notInUse').length,
    };
  });

  /**
   * The devices whose energy is read while a price is set: all but checks, phones and routers,
   * which have no power add-on. Null without a price, so nothing is read then.
   */
  private readonly priced = computed(
    () =>
      this.energy.price()?.perKwh == null
        ? null
        : this.devices
            .devices()
            .filter((d) => !d.checked && !d.router && d.kind !== 'phone')
            .map((d) => ({ id: d.id, pc: d.kind === 'pc' })),
    // The list is read again every few seconds; the energy is read again only when it changes.
    { equal: (a, b) => JSON.stringify(a) === JSON.stringify(b) },
  );

  /** What each device used in the last day, by id; a device without power values is missing. */
  private readonly dayEnergy = signal<ReadonlyMap<string, DayEnergy>>(new Map());

  /** Until when each device whose history had no power values is not asked again, by id. */
  private readonly noPowerUntil = new Map<string, number>();

  protected readonly groups = computed(() => {
    const lost = this.connection.lost();
    const summaries = this.fleet.summaries();
    const energy = this.dayEnergy();
    return DEVICE_GROUPS.map((kind) => ({
      kind,
      tiles: this.devices
        .devices()
        .filter((d) => (d.kind ?? 'server') === kind)
        .map((device): Tile => {
          const state = deviceState(device, lost);
          return {
            device,
            name: deviceName(device, this.i18n),
            state,
            alert: worstLevel(device.alerts ?? []),
            summary: state === 'reachable' ? (summaries.get(device.id) ?? null) : null,
            note: this.noteOf(device, state),
            cost: this.costOf(energy.get(device.id)),
          };
        }),
    })).filter((group) => group.tiles.length > 0);
  });

  constructor() {
    this.fleet.watch.pipe(takeUntilDestroyed()).subscribe();
    this.energy.load();
    toObservable(this.priced)
      .pipe(
        switchMap((ids) =>
          ids ? this.page.poll(ENERGY_REFRESH_MS, () => this.readEnergy(ids)) : of(new Map()),
        ),
        takeUntilDestroyed(),
      )
      .subscribe((energy) => this.dayEnergy.set(energy));
  }

  /** What each device used in the last day, from its history; one that cannot be read is left out. */
  private readEnergy(all: { id: string; pc: boolean }[]): Observable<Map<string, DayEnergy>> {
    const ids = all.filter(({ id }) => (this.noPowerUntil.get(id) ?? 0) <= Date.now());
    if (ids.length === 0) {
      return of(new Map());
    }
    const to = nowSeconds();
    const from = to - ENERGY_SECONDS;
    return forkJoin(
      ids.map(({ id, pc }) =>
        this.metrics.history(from, to, id, 'extra:power/').pipe(
          switchMap((history): Observable<[string, DayEnergy] | null> => {
            const used = deviceEnergy(history, from, to);
            if (!used) {
              this.noPowerUntil.set(id, Date.now() + NO_POWER_RETRY_MS);
              return of(null);
            }
            const over = (seconds: number): [string, DayEnergy] => [
              id,
              {
                wattHours: used.wattHours,
                seconds,
                parts: used.metrics.map((metric) => history.extras?.[metric] ?? { label: metric }),
              },
            ];
            if (pc || used.first <= from) {
              return of(over(ENERGY_SECONDS));
            }
            // One never measured before, as a server added today, is counted from when it was;
            // one that was, such as a hub on a PC, was only off and used nothing then.
            return this.metrics
              .history(from - history.retentionDays * ENERGY_SECONDS, from, id, 'extra:power/')
              .pipe(
                map((before) =>
                  over(
                    before.series.some((s) => s.points.length > 0)
                      ? ENERGY_SECONDS
                      : to - used.first,
                  ),
                ),
              );
          }),
          catchError(() => of(null)),
        ),
      ),
    ).pipe(map((read) => new Map(read.filter((r) => r !== null))));
  }

  /** What a device's energy of the last day costs a month at the price; null without either. */
  private costOf(day: DayEnergy | undefined): Tile['cost'] {
    const price = this.energy.price();
    // Too short a time to tell a month by.
    const cost =
      day && day.seconds >= MIN_ENERGY_SECONDS
        ? energyCost((day.wattHours * HOURS_PER_MONTH * 3600) / day.seconds, price)
        : null;
    if (!day || !price || cost === null) {
      return null;
    }
    const language = this.i18n.language();
    return {
      text: this.i18n.t('home.energyCost', { cost: formatMoney(cost, price.currency, language) }),
      hint: this.i18n.t(
        day.seconds < ENERGY_SECONDS ? 'home.energyCostHintSince' : 'home.energyCostHint',
        {
          hours: formatNumber(day.seconds / 3600, language, '1.0-0'),
          parts: day.parts.map((p) => localized(p.label, p.labels, language)).join(', '),
          energy: formatEnergy(day.wattHours, language),
          price: formatMoney(price.perKwh ?? 0, price.currency, language, 4),
        },
      ),
    };
  }

  private noteOf(device: Device, state: DeviceState): string {
    if (state === 'unknown') {
      return this.i18n.t('home.unknown');
    }
    if (state !== 'reachable') {
      const key = state === 'notInUse' ? 'devices.notInUse' : 'devices.unreachable';
      if (!device.unreachableSince) {
        return this.i18n.t(key);
      }
      const since = formatDate(device.unreachableSince, 'short', this.i18n.language());
      return this.i18n.t(`${key}Since`, { since });
    }
    if (device.pairing) {
      return this.i18n.t('home.pairing');
    }
    return device.checked ? this.i18n.t('home.checked') : '';
  }
}

/**
 * What needs a look on the devices: each alert, a server that does not answer, and a device that
 * waits for its pairing code. A PC or laptop that is switched off needs nothing.
 */
export function problemsOf(devices: readonly Device[], i18n: I18n): Problem[] {
  const problems = devices.flatMap((device): Problem[] => {
    const alerts = (device.alerts ?? []).map((alert): Problem => ({
      device,
      level: alert.level,
      text: alertText(alert, i18n),
    }));
    const state = deviceState(device);
    if (state === 'unreachable') {
      const since = device.unreachableSince
        ? formatDate(device.unreachableSince, 'short', i18n.language())
        : null;
      alerts.push({
        device,
        level: 'alert',
        text: since ? i18n.t('devices.unreachableSince', { since }) : i18n.t('devices.unreachable'),
      });
    } else if (device.pairing) {
      alerts.push({ device, level: 'warning', text: i18n.t('home.pairing') });
    }
    return alerts;
  });
  return problems.sort((a, b) => rank(a.level) - rank(b.level));
}

function rank(level: AlertLevel): number {
  return level === 'alert' ? 0 : 1;
}
