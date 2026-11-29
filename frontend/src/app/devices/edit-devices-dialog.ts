import {
  Component,
  DestroyRef,
  ElementRef,
  Injector,
  afterNextRender,
  computed,
  inject,
  signal,
} from '@angular/core';
import { formatDate } from '@angular/common';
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
import { Observable, catchError, of, tap } from 'rxjs';

import { I18n } from '../i18n/i18n';
import { formatDuration } from '../metrics/format';
import { DeviceChange } from './device-change';
import { DeviceGroups } from './device-groups';
import {
  DEVICE_KINDS,
  Device,
  DeviceKind,
  DeviceService,
  Health,
  HealthProblem,
  LOCAL_DEVICE,
  deviceName,
  kindName,
} from './devices';
import { PasswordDialogData, PasswordDialogResult } from './password-dialog';

/**
 * Lists the other devices the hub collects from, with what needs a look about them, and renames,
 * removes or changes them. Every change asks for the password in a dialog of its own.
 */
@Component({
  selector: 'app-edit-devices-dialog',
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
  templateUrl: './edit-devices-dialog.html',
  styleUrls: ['./manage-dialog.css', './edit-devices-dialog.css'],
})
export class EditDevicesDialog {
  protected readonly i18n = inject(I18n);
  private readonly devices = inject(DeviceService);
  private readonly groups = inject(DeviceGroups);
  private readonly destroyRef = inject(DestroyRef);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly injector = inject(Injector);
  protected readonly change = inject(DeviceChange);

  /** Every device but the one the website runs on. */
  protected readonly others = computed(() =>
    this.devices.devices().filter((d) => d.id !== LOCAL_DEVICE.id),
  );

  /** What needs a look in how the devices are set up; null until it is read, and when it cannot be. */
  private readonly health = signal<Health | null>(null);

  /** The things that need a look, each with the name of its device and what it is, in words. */
  protected readonly healthProblems = computed(() => {
    const health = this.health();
    if (!health) {
      return [];
    }
    const list = this.devices.devices();
    return health.problems.map((problem) => {
      const device = list.find((d) => d.id === problem.device);
      return {
        name: device ? deviceName(device, this.i18n) : problem.device,
        text: this.healthText(problem, health.version),
      };
    });
  });

  /** The pairing codes typed in for the devices that wait for one, by their id. */
  protected readonly codes = signal<Record<string, string>>({});
  /** The id of the device being renamed, whose name shows as a field; null while none is. */
  protected readonly renaming = signal<string | null>(null);
  /** The new name typed in for the device being renamed. */
  protected readonly newName = signal('');
  protected readonly kinds = DEVICE_KINDS;
  protected readonly kindName = kindName;

  constructor() {
    this.loadHealth();
  }

  /** The pairing code typed in for a device that waits for one. */
  protected codeFor(device: Device): string {
    return this.codes()[device.id] ?? '';
  }

  protected typeCode(device: Device, code: string): void {
    this.codes.update((codes) => ({ ...codes, [device.id]: code }));
  }

  /** Gives a device that waits for its pairing code the one typed in. */
  protected setCode(device: Device): void {
    const code = this.codeFor(device).trim();
    if (!code) {
      return;
    }
    this.run({ action: 'pairing', deviceName: device.name }, (result) =>
      this.devices.setCode(device.id, code, result.password),
    ).subscribe(() => this.typeCode(device, ''));
  }

  /** Shows the device's name as a field to type its new name in. */
  protected startRename(device: Device): void {
    this.newName.set(device.name);
    this.renaming.set(device.id);
    afterNextRender(
      () => {
        const field =
          this.host.nativeElement.querySelector<HTMLInputElement>('input[name="new-name"]');
        field?.focus();
        field?.select();
      },
      { injector: this.injector },
    );
  }

  protected cancelRename(): void {
    this.renaming.set(null);
  }

  /** Gives the device being renamed the name typed in, with the password; the same name changes nothing. */
  protected rename(device: Device): void {
    const name = this.newName().trim();
    if (!name) {
      return;
    }
    if (name === device.name) {
      this.renaming.set(null);
      return;
    }
    this.run({ action: 'rename', deviceName: device.name, newName: name }, (result) =>
      this.devices.rename(device.id, name, result.password),
    ).subscribe(() => this.renaming.set(null));
  }

  protected setKind(device: Device, kind: DeviceKind): void {
    if (device.kind === kind) {
      return;
    }
    this.run({ action: 'kind', deviceName: device.name, kind }, (result) =>
      this.devices.setKind(device.id, kind, result.password),
    ).subscribe();
  }

  protected remove(device: Device): void {
    const phone = device.kind === 'phone';
    this.run({ action: 'remove', deviceName: device.name, phone }, (result) =>
      this.devices
        .remove(device.id, result.password, result.keepHistory)
        // Out of its group too, so a device added later under its name does not land in it.
        .pipe(tap(() => this.groups.setGroup(device, ''))),
    ).subscribe();
  }

  /** Lets a phone change its hub for a while; its app keeps it locked otherwise. */
  protected releasePhone(device: Device): void {
    this.run({ action: 'release', deviceName: device.name }, (result) =>
      this.devices.releasePhone(device.id, result.password),
    ).subscribe();
  }

  /** Until when a phone may change its hub, as a time of day; empty while it may not. */
  protected releasedUntil(device: Device): string {
    return device.releasedUntil
      ? formatDate(device.releasedUntil, this.i18n.t('format.time'), this.i18n.language())
      : '';
  }

  /** Makes a change with the password and reads again what needs a look once it is made. */
  private run(
    ask: Omit<PasswordDialogData, 'passwordSet'>,
    makeChange: (result: PasswordDialogResult) => Observable<unknown>,
  ): Observable<unknown> {
    return this.change.run(ask, makeChange, () => this.loadHealth());
  }

  /** Says in words what needs a look about a device, for the version of the hub. */
  private healthText(problem: HealthProblem, hubVersion: string): string {
    switch (problem.kind) {
      case 'pairing':
        return this.i18n.t(
          problem.detail === 'wrong'
            ? 'devicesDialog.healthPairingWrong'
            : 'devicesDialog.healthPairingNeeded',
        );
      case 'version':
        return this.i18n.t('devicesDialog.healthVersion', {
          version: problem.detail ?? '',
          hub: hubVersion,
        });
      case 'addOn':
        return this.i18n.t('devicesDialog.healthAddOn', { addOn: problem.detail ?? '' });
      case 'clock': {
        const seconds = problem.seconds ?? 0;
        return this.i18n.t(
          seconds < 0 ? 'devicesDialog.healthClockBehind' : 'devicesDialog.healthClockAhead',
          { time: formatDuration(Math.abs(seconds), this.i18n) },
        );
      }
    }
  }

  /**
   * Reads what needs a look in how the devices are set up; a list that cannot be read is left out,
   * as from a hub of an older version.
   */
  private loadHealth(): void {
    this.devices
      .health()
      .pipe(
        catchError(() => of(null)),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe((health) => this.health.set(health));
  }
}
