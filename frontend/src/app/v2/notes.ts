import { formatDate } from '@angular/common';
import { Injectable, computed, inject, signal } from '@angular/core';
import { Observable, catchError, of, share, tap } from 'rxjs';

import { AlertLevel } from '../alerts/alert';
import { alertText } from '../alerts/alerts';
import { HubConnection } from '../connection/connection';
import {
  Device,
  DeviceService,
  Health,
  LOCAL_DEVICE,
  deviceName,
  deviceState,
  switchedOff,
} from '../devices/devices';
import { healthText } from '../devices/health-text';
import { I18n } from '../i18n/i18n';
import { PageVisibility } from '../page-visibility';

/** Something on a device that needs a look; `detail` tells what to do or since when. */
export interface Note {
  level: AlertLevel;
  text: string;
  detail: string;
}

/** How a device is: fine, by its worst note, off as a PC not in use, or unknown without the hub. */
export type Mood = AlertLevel | 'fine' | 'off' | 'unknown';

/** How often what needs a look in how the devices are set up is read again. */
export const HEALTH_REFRESH_MS = 60_000;

/** What needs a look on each device, worst first, and how each is. */
@Injectable({ providedIn: 'root' })
export class Notes {
  private readonly devices = inject(DeviceService);
  private readonly connection = inject(HubConnection);
  private readonly i18n = inject(I18n);
  private readonly health = signal<Health | null>(null);

  /** Reads how the devices are set up while subscribed to; a hub of an older version has no such list. */
  readonly watch: Observable<unknown> = inject(PageVisibility)
    .poll(HEALTH_REFRESH_MS, () => this.devices.health().pipe(catchError(() => of(null))))
    .pipe(
      tap((health) => this.health.set(health)),
      share(),
    );

  private readonly notes = computed(
    () =>
      new Map(
        this.devices.devices().map((d): [string, Note[]] => {
          const notes = notesOf(d, this.health(), this.i18n);
          // The hub cannot tell itself that it does not answer.
          return this.connection.lost() && d.id === LOCAL_DEVICE.id
            ? [
                d.id,
                [
                  { level: 'alert', text: this.i18n.t('devices.unreachable'), detail: '' },
                  ...notes,
                ],
              ]
            : [d.id, notes];
        }),
      ),
  );

  of(device: Device): Note[] {
    return this.notes().get(device.id) ?? [];
  }

  mood(device: Device): Mood {
    const state = deviceState(device, this.connection.lost());
    if (state === 'unknown') {
      return 'unknown';
    }
    if (state === 'notInUse' && !device.refused) {
      return 'off';
    }
    return this.of(device)[0]?.level ?? 'fine';
  }

  /** Since when a device that is not in use has not been, in words. */
  offSince(device: Device): string {
    return device.unreachableSince
      ? this.i18n.t('devices.notInUseSince', { since: when(device.unreachableSince, this.i18n) })
      : this.i18n.t('devices.notInUse');
  }
}

/** What needs a look on one device: alerts, no answer, its pairing code or login, then how it is set up. */
export function notesOf(device: Device, health: Health | null, i18n: I18n): Note[] {
  const name = { device: deviceName(device, i18n) };
  // That it does not answer has a note of its own below.
  const notes = (device.alerts ?? [])
    .filter((a) => a.kind !== 'offline')
    .map((a): Note => ({
      level: a.level,
      text: alertText(a, i18n),
      detail: i18n.t('alerts.since', { since: when(a.started, i18n) }),
    }));
  if (device.pairing) {
    const wrong = device.pairing === 'wrong';
    notes.push({
      level: 'warning',
      text: i18n.t('home.pairing'),
      detail: i18n.t(
        wrong ? 'dashboard.devicePairingWrong' : 'dashboard.devicePairingNeeded',
        name,
      ),
    });
  } else if (device.loginRefused) {
    notes.push({
      level: 'warning',
      text: i18n.t('home.loginRefused'),
      detail: i18n.t('dashboard.routerLoginRefused', name),
    });
  } else if (device.unreachable && (device.refused || !switchedOff(device.kind))) {
    const since = device.unreachableSince;
    notes.push({
      level: 'alert',
      text: since
        ? i18n.t('devices.unreachableSince', { since: when(since, i18n) })
        : i18n.t('devices.unreachable'),
      detail: i18n.t(
        device.refused
          ? 'dashboard.deviceRefused'
          : device.router
            ? 'dashboard.routerUnreachable'
            : device.checked
              ? 'dashboard.checkUnreachable'
              : 'dashboard.deviceUnreachable',
        name,
      ),
    });
  }
  for (const problem of health?.problems ?? []) {
    // The list of devices tells about a missing pairing code sooner.
    if (problem.device === device.id && problem.kind !== 'pairing') {
      const text = healthText(problem, health!.version, i18n);
      notes.push({
        level: 'warning',
        text: text[0].toLocaleUpperCase(i18n.language()) + text.slice(1),
        detail: '',
      });
    }
  }
  return notes.sort((a, b) => Number(b.level === 'alert') - Number(a.level === 'alert'));
}

function when(time: string, i18n: I18n): string {
  return formatDate(time, 'short', i18n.language());
}
