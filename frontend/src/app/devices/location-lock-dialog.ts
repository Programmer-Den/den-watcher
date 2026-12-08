import { Component, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { MatButtonModule } from '@angular/material/button';
import {
  MatDialogActions,
  MatDialogClose,
  MatDialogContent,
  MatDialogTitle,
} from '@angular/material/dialog';

import { I18n } from '../i18n/i18n';
import { DeviceChange } from './device-change';
import { DeviceService, LocationLock } from './devices';

/**
 * Locks where the phones and laptops were (their routes, Wi-Fi places and ways) behind the password,
 * or unlocks it for everyone on the network again, with the password.
 */
@Component({
  selector: 'app-location-lock-dialog',
  imports: [MatButtonModule, MatDialogActions, MatDialogClose, MatDialogContent, MatDialogTitle],
  providers: [DeviceChange],
  template: `
    <h2 mat-dialog-title>{{ i18n.t('locationLock.title') }}</h2>
    <mat-dialog-content>
      <p class="hint">{{ i18n.t('locationLock.hint') }}</p>
      @if (failed()) {
        <p class="error" role="alert">{{ i18n.t('locationLock.failed') }}</p>
      } @else if (lock(); as lock) {
        <p>{{ i18n.t(lock.locked ? 'locationLock.on' : 'locationLock.off') }}</p>
        <div class="buttons">
          <button
            mat-stroked-button
            type="button"
            [disabled]="change.busy()"
            (click)="set(!lock.locked)"
          >
            {{ i18n.t(lock.locked ? 'locationLock.unlock' : 'locationLock.lock') }}
          </button>
        </div>
      } @else {
        <p class="hint">{{ i18n.t('dashboard.loading') }}</p>
      }
      @if (change.problem()) {
        <p class="error" role="alert">{{ change.problem() }}</p>
      }
    </mat-dialog-content>
    <mat-dialog-actions>
      <button mat-button type="button" mat-dialog-close>{{ i18n.t('devicesDialog.close') }}</button>
    </mat-dialog-actions>
  `,
  styleUrl: './manage-dialog.css',
  styles: `
    .buttons {
      display: flex;
      justify-content: flex-end;
      margin: 0 0 0.75rem;
    }
  `,
})
export class LocationLockDialog {
  protected readonly i18n = inject(I18n);
  private readonly devices = inject(DeviceService);
  protected readonly change = inject(DeviceChange);

  /** What the hub told; null until it is read. */
  protected readonly lock = signal<LocationLock | null>(null);
  protected readonly failed = signal(false);

  constructor() {
    this.devices
      .locationLock()
      .pipe(takeUntilDestroyed())
      .subscribe({
        next: (lock) => this.lock.set(lock),
        error: () => this.failed.set(true),
      });
  }

  /** Asks for the password and locks or unlocks the locations. */
  protected set(locked: boolean): void {
    this.change
      .run({ action: 'locationLock', deviceName: '', locked }, (result) =>
        this.devices.setLocationLock(locked, result.password),
      )
      .subscribe(() => this.lock.set({ locked, unlocked: locked }));
  }
}
