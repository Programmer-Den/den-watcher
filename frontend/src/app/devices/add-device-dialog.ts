import { Component, DOCUMENT, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { MatButtonModule } from '@angular/material/button';
import {
  MatDialogActions,
  MatDialogClose,
  MatDialogContent,
  MatDialogTitle,
} from '@angular/material/dialog';
import { MatFormFieldModule } from '@angular/material/form-field';
import { MatInputModule } from '@angular/material/input';
import { catchError, of } from 'rxjs';

import { I18n } from '../i18n/i18n';
import { DeviceChange } from './device-change';
import { ADD_KINDS, DeviceKind, DeviceService, Suggestion, kindName } from './devices';
import { qrPath } from './qr-code';

/** The port den-watcher listens on unless it was set up otherwise, as the app assumes. */
const DEFAULT_PORT = 9393;

/**
 * Adds a device for the hub to collect from: a server or PC by its address, or a phone by the
 * pairing code its app shows, with the code the phone's app scans for the hub's address.
 */
@Component({
  selector: 'app-add-device-dialog',
  imports: [
    FormsModule,
    MatButtonModule,
    MatDialogActions,
    MatDialogClose,
    MatDialogContent,
    MatDialogTitle,
    MatFormFieldModule,
    MatInputModule,
  ],
  providers: [DeviceChange],
  templateUrl: './add-device-dialog.html',
  styleUrls: ['./manage-dialog.css', './add-device-dialog.css'],
})
export class AddDeviceDialog {
  protected readonly i18n = inject(I18n);
  private readonly devices = inject(DeviceService);
  private readonly document = inject(DOCUMENT);
  protected readonly change = inject(DeviceChange);

  protected readonly name = signal('');
  protected readonly address = signal('');
  protected readonly kind = signal<DeviceKind>('server');
  /** The pairing code typed in for the device to add. */
  protected readonly code = signal('');
  protected readonly addKinds = ADD_KINDS;
  protected readonly kindName = kindName;
  /** Whether the device to add is a phone, which has no address but needs its pairing code. */
  protected readonly addsPhone = computed(() => this.kind() === 'phone');
  /** Whether the form holds enough to add the device. */
  protected readonly canAdd = computed(
    () => !!this.name().trim() && !!(this.addsPhone() ? this.code().trim() : this.address().trim()),
  );
  /**
   * The hub's address for a phone's app: the name or address the page was opened with and the
   * port the hub tells, which differs behind a proxy. Empty when the page was opened on the hub
   * itself, whose own name a phone cannot reach.
   */
  protected readonly hubAddress = computed(() =>
    phoneAddress(this.document.location, this.devices.pagePort()),
  );
  /**
   * The QR code a phone's app scans for the hub's address, as the page's address; null without an
   * address to give.
   */
  protected readonly hubCode = computed(() => {
    const address = this.hubAddress();
    return address ? qrPath(`http://${address}/`) : null;
  });
  /** The port a phone's app is given with the hub's address. */
  protected readonly hubPort = computed(
    () => this.devices.pagePort() || this.document.location.port || String(DEFAULT_PORT),
  );
  /** The device the page is open on, as the hub suggested it. */
  private readonly suggestion = signal<Suggestion | null>(null);
  /** Whether the form holds the suggested device, which is never a phone. */
  protected readonly suggested = computed(
    () => !this.addsPhone() && this.suggestion()?.address === this.address().trim(),
  );

  constructor() {
    // Filled in only when nothing has been typed yet; a suggestion that
    // cannot be read leaves the form empty, as before.
    this.devices
      .suggestion()
      .pipe(
        catchError(() => of(null)),
        takeUntilDestroyed(),
      )
      .subscribe((suggestion) => {
        if (!suggestion || this.name() || this.address()) {
          return;
        }
        this.suggestion.set(suggestion);
        this.name.set(suggestion.name);
        this.address.set(suggestion.address);
        this.kind.set(suggestion.kind);
      });
  }

  protected add(): void {
    if (!this.canAdd()) {
      return;
    }
    const name = this.name().trim();
    const address = this.address().trim();
    const kind = this.kind();
    const code = this.code().trim();
    this.change
      .run({ action: 'add', deviceName: name }, (result) =>
        kind === 'phone'
          ? this.devices.addPhone(name, code, result.password)
          : this.devices.add(name, address, kind, code, result.password),
      )
      .subscribe(() => {
        this.name.set('');
        this.address.set('');
        this.kind.set('server');
        this.code.set('');
      });
  }
}

/**
 * The hub's address for a phone's app, from where the page was opened and the port the hub tells:
 * empty for a name only this machine knows, such as localhost.
 */
export function phoneAddress(
  location: Pick<Location, 'hostname' | 'port'>,
  pagePort: string,
): string {
  const host = location.hostname;
  if (
    host === 'localhost' ||
    host.endsWith('.localhost') ||
    host.startsWith('127.') ||
    host === '[::1]'
  ) {
    return '';
  }
  return `${host}:${pagePort || location.port || DEFAULT_PORT}`;
}
