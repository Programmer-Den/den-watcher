import { Injectable, computed, inject, signal } from '@angular/core';
import { Observable, catchError, map, of, share, tap } from 'rxjs';

import { MetricsService, Snapshot } from '../metrics/metrics';
import { Summary, summarize } from '../metrics/summary';
import { PageVisibility } from '../page-visibility';
import { DeviceService, readByHub } from './devices';

/** How often the current values of all devices are read again, as often as the hub reads them. */
export const FLEET_REFRESH_MS = 5000;

/** How many reads in a row may fail before the values read before are no longer shown. */
export const FLEET_KEPT_FAILURES = 2;

/**
 * The main values of every device now, for the list of devices and the comparison. They are read
 * only while something watches them, and once for all watchers.
 */
@Injectable({ providedIn: 'root' })
export class FleetValues {
  private readonly metrics = inject(MetricsService);
  private readonly devices = inject(DeviceService);

  /** The values of each device read; null for one whose values could not be read. */
  readonly snapshots = signal<ReadonlyMap<string, Snapshot | null>>(new Map());

  /** The main values of each device read. */
  readonly summaries = computed((): ReadonlyMap<string, Summary | null> => {
    const byHub = new Set(
      this.devices
        .devices()
        .filter(readByHub)
        .map((d) => d.id),
    );
    return new Map([...this.snapshots()].map(([id, s]) => [id, s && summarize(s, byHub.has(id))]));
  });

  /** How many reads in a row failed. */
  private failures = 0;

  /** Reads the values while it is subscribed to; any number of watchers share one read. */
  readonly watch: Observable<unknown> = inject(PageVisibility)
    .poll(FLEET_REFRESH_MS, () => this.read())
    .pipe(
      tap((snapshots) => this.snapshots.set(snapshots)),
      share(),
    );

  /**
   * The values of every device that answers, in one request for all of them; the hub does not ask
   * for those of one that does not. When the request fails, the values read before stay for the
   * devices that still answer, for FLEET_KEPT_FAILURES reads; after that they could not be read.
   */
  private read(): Observable<Map<string, Snapshot | null>> {
    if (!this.devices.devices().some((d) => !d.unreachable)) {
      return of(new Map());
    }
    const answering = () => this.devices.devices().filter((d) => !d.unreachable);
    return this.metrics.fleet().pipe(
      map((usage) => {
        this.failures = 0;
        return new Map(
          answering().map((d): [string, Snapshot | null] => [d.id, usage[d.id] ?? null]),
        );
      }),
      catchError(() => {
        this.failures++;
        const before = this.snapshots();
        const kept = this.failures <= FLEET_KEPT_FAILURES;
        return of(
          new Map(
            answering().map((d): [string, Snapshot | null] => [
              d.id,
              (kept && before.get(d.id)) || null,
            ]),
          ),
        );
      }),
    );
  }
}
