import { Component, Injector, Type, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { MAT_DIALOG_DATA, MatDialog, MatDialogRef } from '@angular/material/dialog';
import { catchError, of } from 'rxjs';

import { EnergyPriceService, formatMoney } from '../energy/energy-price';
import { I18n } from '../i18n/i18n';
import { MessageKey } from '../i18n/messages/en';
import { AddDeviceDialog } from './add-device-dialog';
import { BackupDialog } from './backup-dialog';
import { ChangeLogDialog } from './change-log-dialog';
import { DeviceGroups } from './device-groups';
import {
  DeviceService,
  InternetCheck,
  LOCAL_DEVICE,
  LocationLock,
  QuietHours,
  StatusPage,
} from './devices';
import { EditDevicesDialog } from './edit-devices-dialog';
import { EnergyPriceDialog } from './energy-price-dialog';
import { EnergyUseDialog } from './energy-use-dialog';
import { GroupsDialog } from './groups-dialog';
import { InternetCheckDialog } from './internet-check-dialog';
import { LocationLockDialog } from './location-lock-dialog';
import { PairingCodeDialog } from './pairing-code-dialog';
import { QuietHoursDialog } from './quiet-hours-dialog';
import { StatusPageDialog } from './status-page-dialog';

/**
 * One entry of the menu: what it is called, the dialog it opens with what that is given, and what
 * it is set to now, if anything, shown on its right; `badge` shows that as a badge.
 */
interface Entry {
  label: string;
  dialog: Type<unknown>;
  data?: unknown;
  value?: string;
  badge?: boolean;
  code?: boolean;
  /** Lets the dialog grow with what it shows, such as a table with a column per device. */
  wide?: boolean;
}

/** A group of entries under a heading. */
interface Section {
  title: string;
  entries: Entry[];
}

/** Where the menu was opened from. */
interface ManageMenuData {
  injector: Injector;
  button: HTMLElement;
}

/** About as wide as the menu is, to keep it on the screen next to its button. */
const MENU_WIDTH = 340;
/**
 * About as tall as the menu is at most, to open it above its button near the bottom: twelve entries
 * of 3rem, the Add button, three headings and the padding.
 */
const MENU_HEIGHT = 12 * 48 + 64 + 3 * 36 + 16;

/**
 * What can be done with the devices, each in a dialog of its own named after what it does: the
 * Devices button opens it as a menu below or above itself. Adding a device comes first; the rest is
 * grouped into the devices, the hub's settings with what each is set to, and this hub's own things.
 */
@Component({
  selector: 'app-manage-menu',
  template: `
    <div class="add">
      <button type="button" (click)="open(add())">{{ add().label }}</button>
    </div>
    @for (section of sections(); track section.title) {
      <h2 class="heading">{{ section.title }}</h2>
      <ul>
        @for (entry of section.entries; track entry.label) {
          <li>
            <button type="button" (click)="open(entry)">
              <span class="label">{{ entry.label }}</span>
              @if (entry.value) {
                <span class="value" [class.badge]="entry.badge" [class.code]="entry.code">{{
                  entry.value
                }}</span>
              }
            </button>
          </li>
        }
      </ul>
    }
  `,
  styles: `
    :host {
      display: block;
      padding: 0.5rem 0;
    }
    .add {
      padding: 0.25rem 0.75rem 0.5rem;
    }
    .add button {
      width: 100%;
      height: 2.5rem;
      border: none;
      border-radius: var(--mat-sys-corner-full);
      background: var(--mat-sys-primary);
      color: var(--mat-sys-on-primary);
      font: var(--mat-sys-label-large);
      cursor: pointer;
    }
    .add button:hover,
    .add button:focus-visible {
      background: color-mix(in srgb, var(--mat-sys-on-primary) 8%, var(--mat-sys-primary));
      outline: 2px solid var(--mat-sys-primary);
      outline-offset: 2px;
    }
    .heading {
      margin: 0;
      padding: 0.75rem 1.5rem 0.25rem;
      border-top: 1px solid var(--mat-sys-outline-variant);
      color: var(--mat-sys-on-surface-variant);
      font: var(--mat-sys-label-small);
      letter-spacing: 0.06em;
      text-transform: uppercase;
    }
    .add + .heading {
      border-top: none;
    }
    ul {
      margin: 0;
      padding: 0 0 0.25rem;
      list-style: none;
    }
    li button {
      display: flex;
      align-items: center;
      gap: 1rem;
      width: 100%;
      min-height: 3rem;
      padding: 0.5rem 1.5rem;
      border: none;
      background: none;
      color: var(--mat-sys-on-surface);
      font: var(--mat-sys-label-large);
      text-align: start;
      cursor: pointer;
    }
    li button:hover,
    li button:focus-visible {
      background: color-mix(in srgb, var(--mat-sys-on-surface) 8%, transparent);
      outline: none;
    }
    li button:active {
      background: color-mix(in srgb, var(--mat-sys-on-surface) 12%, transparent);
    }
    .label {
      flex: 1;
    }
    .value {
      color: var(--mat-sys-on-surface-variant);
      font: var(--mat-sys-body-small);
      white-space: nowrap;
    }
    .value.badge {
      padding: 0.125rem 0.625rem;
      border-radius: var(--mat-sys-corner-full);
      background: var(--mat-sys-secondary-container);
      color: var(--mat-sys-on-secondary-container);
      font: var(--mat-sys-label-medium);
    }
    .value.code {
      color: var(--mat-sys-on-surface);
      font-family: ui-monospace, monospace;
      letter-spacing: 0.04em;
    }
  `,
})
export class ManageMenu {
  private readonly i18n = inject(I18n);
  private readonly devices = inject(DeviceService);
  private readonly groups = inject(DeviceGroups);
  private readonly energy = inject(EnergyPriceService);
  private readonly dialog = inject(MatDialog);
  private readonly ref = inject<MatDialogRef<ManageMenu>>(MatDialogRef);
  /**
   * Where the menu was opened from, for its dialogs: the menu's own injector goes once it is
   * closed, and so does the entry focused, so focus goes back to the Devices button.
   */
  private readonly opener = inject<ManageMenuData>(MAT_DIALOG_DATA);

  /** This device's own pairing code, for a hub that collects from it; empty until it is read. */
  private readonly ownCode = signal('');
  /** The remote status page; null until it is read, and when the hub has none. */
  private readonly statusPage = signal<StatusPage | null>(null);
  /** The internet check's targets; null until they are read, and when they cannot be. */
  private readonly internetCheck = signal<InternetCheck | null>(null);
  /** The location lock; null until it is read, and when it cannot be. */
  private readonly locationLock = signal<LocationLock | null>(null);

  /** The quiet hours for alerts; null until they are read, and when they cannot be. */
  private readonly quietHours = signal<QuietHours | null>(null);

  protected readonly add = computed((): Entry => ({
    label: this.i18n.t('devicesDialog.addTitle'),
    dialog: AddDeviceDialog,
  }));

  protected readonly sections = computed((): Section[] => {
    const t = (key: MessageKey, params?: Record<string, string>) => this.i18n.t(key, params);
    const devices = this.devices.devices();
    const others = devices.some((d) => d.id !== LOCAL_DEVICE.id);
    const groups = this.groups.names().length;
    const price = this.energy.price();
    const check = this.internetCheck();
    const lock = this.locationLock();
    const quiet = this.quietHours();
    const status = this.statusPage();
    const code = this.ownCode();
    const sections: Section[] = [
      {
        title: t('devices.manage'),
        entries: others
          ? [
              {
                label: t('devicesDialog.editTitle'),
                dialog: EditDevicesDialog,
                value: String(devices.length),
              },
              {
                label: t('groups.title'),
                dialog: GroupsDialog,
                value: groups ? String(groups) : undefined,
              },
            ]
          : [],
      },
      {
        title: t('manageMenu.hubSettings'),
        entries: [
          {
            label: t('energy.title'),
            dialog: EnergyPriceDialog,
            value:
              price?.perKwh != null
                ? `${formatMoney(price.perKwh, price.currency, this.i18n.language(), 4)}/kWh`
                : undefined,
          },
          { label: t('energyUse.title'), dialog: EnergyUseDialog, wide: true },
          {
            label: t('internetCheck.title'),
            dialog: InternetCheckDialog,
            value: check
              ? t(check.chosen ? 'manageMenu.ownTargets' : 'manageMenu.defaultTargets')
              : undefined,
          },
          {
            label: t('locationLock.title'),
            dialog: LocationLockDialog,
            value: lock ? t(lock.locked ? 'manageMenu.locked' : 'manageMenu.off') : undefined,
            badge: !!lock?.locked,
          },
          {
            label: t('quietHours.title'),
            dialog: QuietHoursDialog,
            value: quiet
              ? quiet.from
                ? `${quiet.from} – ${quiet.to}`
                : t('manageMenu.off')
              : undefined,
            badge: !!quiet?.from,
          },
          ...(status
            ? [
                {
                  label: t('devicesDialog.statusTitle'),
                  dialog: StatusPageDialog,
                  data: status,
                  value: t('manageMenu.statusOn', { port: status.port ?? '' }),
                  badge: true,
                },
              ]
            : []),
        ],
      },
      {
        title: t('manageMenu.thisHub'),
        entries: [
          ...(code
            ? [
                {
                  label: t('devicesDialog.ownCodeTitle'),
                  dialog: PairingCodeDialog,
                  data: code,
                  value: code,
                  code: true,
                },
              ]
            : []),
          { label: t('devicesDialog.backupTitle'), dialog: BackupDialog },
          { label: t('changeLog.title'), dialog: ChangeLogDialog },
        ],
      },
    ];
    return sections.filter((s) => s.entries.length);
  });

  constructor() {
    // Each is read when the menu opens; one that cannot be read leaves its entry or value out.
    this.devices
      .pairingCode()
      .pipe(
        catchError(() => of('')),
        takeUntilDestroyed(),
      )
      .subscribe((code) => this.ownCode.set(code));
    this.devices
      .statusPage()
      .pipe(
        catchError(() => of(null)),
        takeUntilDestroyed(),
      )
      .subscribe((page) => this.statusPage.set(page?.enabled ? page : null));
    this.devices
      .internetCheck()
      .pipe(
        catchError(() => of(null)),
        takeUntilDestroyed(),
      )
      .subscribe((check) => this.internetCheck.set(check));
    this.devices
      .locationLock()
      .pipe(
        catchError(() => of(null)),
        takeUntilDestroyed(),
      )
      .subscribe((lock) => this.locationLock.set(lock));
    this.devices
      .quietHours()
      .pipe(
        catchError(() => of(null)),
        takeUntilDestroyed(),
      )
      .subscribe((quiet) => this.quietHours.set(quiet));
    this.energy.load();
  }

  /** Closes the menu and opens the entry's dialog in its place. */
  protected open(entry: Entry): void {
    this.ref.close();
    this.dialog.open(entry.dialog, {
      autoFocus: 'first-tabbable',
      data: entry.data,
      injector: this.opener.injector,
      ...(entry.wide && { maxWidth: 'calc(100vw - 32px)' }),
      restoreFocus: this.opener.button,
    });
  }
}

/** Opens the menu of what can be done with the devices next to the button that opens it. */
export function openManageMenu(injector: Injector, button: HTMLElement): void {
  const rect = button.getBoundingClientRect();
  const width = window.innerWidth;
  const height = window.innerHeight;
  const left = Math.max(8, Math.min(rect.left, width - MENU_WIDTH - 8));
  // Above the button when there is no room below it, as at the bottom of the side bar.
  const above = rect.bottom + MENU_HEIGHT > height && rect.top > height - rect.bottom;
  const vertical = above
    ? { bottom: `${height - rect.top + 4}px` }
    : { top: `${rect.bottom + 4}px` };
  // Where even the larger side is too small, the menu scrolls instead of running off the window.
  const room = (above ? rect.top : height - rect.bottom) - 12;
  injector.get(MatDialog).open(ManageMenu, {
    ariaLabel: injector.get(I18n).t('devices.manage'),
    autoFocus: 'first-tabbable',
    backdropClass: 'cdk-overlay-transparent-backdrop',
    data: { injector, button } satisfies ManageMenuData,
    injector,
    maxHeight: `${Math.max(room, 96)}px`,
    maxWidth: `calc(100vw - 16px)`,
    position: { left: `${left}px`, ...vertical },
    width: `${MENU_WIDTH}px`,
  });
}
