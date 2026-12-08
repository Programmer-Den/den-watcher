import { Component, Injector, Type, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { MAT_DIALOG_DATA, MatDialog, MatDialogRef } from '@angular/material/dialog';
import { catchError, of } from 'rxjs';

import { I18n } from '../i18n/i18n';
import { MessageKey } from '../i18n/messages/en';
import { AddDeviceDialog } from './add-device-dialog';
import { BackupDialog } from './backup-dialog';
import { ChangeLogDialog } from './change-log-dialog';
import { DeviceService, LOCAL_DEVICE, StatusPage } from './devices';
import { EditDevicesDialog } from './edit-devices-dialog';
import { EnergyPriceDialog } from './energy-price-dialog';
import { GroupsDialog } from './groups-dialog';
import { InternetCheckDialog } from './internet-check-dialog';
import { LocationLockDialog } from './location-lock-dialog';
import { PairingCodeDialog } from './pairing-code-dialog';
import { StatusPageDialog } from './status-page-dialog';

/** One entry of the menu: what it is called, and the dialog it opens with what that is given. */
interface Entry {
  label: string;
  dialog: Type<unknown>;
  data?: unknown;
}

/** Where the menu was opened from. */
interface ManageMenuData {
  injector: Injector;
  button: HTMLElement;
}

/** About as wide as the menu is, to keep it on the screen next to its button. */
const MENU_WIDTH = 288;
/**
 * About as tall as the menu is at most, to open it above its button near the bottom: ten entries
 * of 3rem and its padding of 1rem.
 */
const MENU_HEIGHT = 10 * 48 + 16;

/**
 * What can be done with the devices, each in a dialog of its own named after what it does: the
 * Devices button opens it as a menu below or above itself.
 */
@Component({
  selector: 'app-manage-menu',
  template: `
    <ul>
      @for (entry of entries(); track entry.label) {
        <li>
          <button type="button" (click)="open(entry)">{{ entry.label }}</button>
        </li>
      }
    </ul>
  `,
  styles: `
    ul {
      margin: 0;
      padding: 0.5rem 0;
      list-style: none;
    }
    button {
      display: block;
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
    button:hover,
    button:focus-visible {
      background: color-mix(in srgb, var(--mat-sys-on-surface) 8%, transparent);
      outline: none;
    }
    button:active {
      background: color-mix(in srgb, var(--mat-sys-on-surface) 12%, transparent);
    }
  `,
})
export class ManageMenu {
  private readonly i18n = inject(I18n);
  private readonly devices = inject(DeviceService);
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

  protected readonly entries = computed((): Entry[] => {
    const t = (key: MessageKey) => this.i18n.t(key);
    const others = this.devices.devices().some((d) => d.id !== LOCAL_DEVICE.id);
    const status = this.statusPage();
    const code = this.ownCode();
    return [
      { label: t('devicesDialog.addTitle'), dialog: AddDeviceDialog },
      ...(others
        ? [
            { label: t('devicesDialog.editTitle'), dialog: EditDevicesDialog },
            { label: t('groups.title'), dialog: GroupsDialog },
          ]
        : []),
      { label: t('energy.title'), dialog: EnergyPriceDialog },
      { label: t('internetCheck.title'), dialog: InternetCheckDialog },
      { label: t('locationLock.title'), dialog: LocationLockDialog },
      ...(status
        ? [{ label: t('devicesDialog.statusTitle'), dialog: StatusPageDialog, data: status }]
        : []),
      ...(code
        ? [{ label: t('devicesDialog.ownCodeTitle'), dialog: PairingCodeDialog, data: code }]
        : []),
      { label: t('devicesDialog.backupTitle'), dialog: BackupDialog },
      { label: t('changeLog.title'), dialog: ChangeLogDialog },
    ];
  });

  constructor() {
    // Both are read when the menu opens; one that cannot be read leaves its entry out.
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
  }

  /** Closes the menu and opens the entry's dialog in its place. */
  protected open(entry: Entry): void {
    this.ref.close();
    this.dialog.open(entry.dialog, {
      autoFocus: 'first-tabbable',
      data: entry.data,
      injector: this.opener.injector,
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
