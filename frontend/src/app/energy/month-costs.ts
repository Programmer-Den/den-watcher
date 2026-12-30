import { formatNumber } from '@angular/common';
import { Injectable, computed, inject, signal } from '@angular/core';
import { toObservable } from '@angular/core/rxjs-interop';
import { Observable, catchError, defer, forkJoin, map, of, share, switchMap, tap } from 'rxjs';

import { DeviceService } from '../devices/devices';
import { I18n } from '../i18n/i18n';
import { localized } from '../metrics/extras';
import { MetricsService, nowSeconds } from '../metrics/metrics';
import { PageVisibility } from '../page-visibility';
import {
  EnergyPriceService,
  HOURS_PER_MONTH,
  deviceEnergy,
  energyCost,
  formatEnergy,
  formatMoney,
} from './energy-price';

/** What a device's energy costs a month: the amount, and in words with how it was worked out. */
export interface MonthCost {
  amount: number;
  text: string;
  hint: string;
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

/** What the energy of each device costs a month, worked out from its last day. */
@Injectable({ providedIn: 'root' })
export class MonthCosts {
  private readonly devices = inject(DeviceService);
  private readonly i18n = inject(I18n);
  private readonly metrics = inject(MetricsService);
  private readonly page = inject(PageVisibility);
  private readonly energy = inject(EnergyPriceService);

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

  /** The cost of each device that has one, by id; none without a price. */
  readonly costs = computed(
    (): ReadonlyMap<string, MonthCost> =>
      new Map(
        [...this.dayEnergy()].flatMap(([id, day]) => {
          const cost = this.costOf(day);
          return cost ? [[id, cost] as const] : [];
        }),
      ),
  );

  private readonly reads = toObservable(this.priced).pipe(
    switchMap((ids) =>
      ids ? this.page.poll(ENERGY_REFRESH_MS, () => this.readEnergy(ids)) : of(new Map()),
    ),
    tap((energy) => this.dayEnergy.set(energy)),
  );

  /** Reads the price and the energy while it is subscribed to; any number of watchers share it. */
  readonly watch: Observable<unknown> = defer(() => {
    this.energy.load();
    // A power add-on may have been added since the page was last open.
    this.noPowerUntil.clear();
    return this.reads;
  }).pipe(share());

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
  private costOf(day: DayEnergy | undefined): MonthCost | null {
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
      amount: cost,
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
}
