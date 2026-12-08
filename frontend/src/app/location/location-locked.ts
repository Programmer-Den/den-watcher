import { Component, inject, signal } from '@angular/core';
import { MatButtonModule } from '@angular/material/button';
import { MatFormFieldModule } from '@angular/material/form-field';
import { MatInputModule } from '@angular/material/input';

import { DeviceService } from '../devices/devices';
import { I18n } from '../i18n/i18n';
import { PAGE_RELOAD } from '../update/missing-part';
import { LocationAccess } from './location-access';

/**
 * Says that where the phones and laptops were is locked on this hub, once the hub refused to show
 * it, and lets this browser see it with the password; the page then loads again with it.
 */
@Component({
  selector: 'app-location-locked',
  imports: [MatButtonModule, MatFormFieldModule, MatInputModule],
  template: `
    @if (access.locked()) {
      <form class="banner" (submit)="$event.preventDefault(); unlock()">
        <p>{{ i18n.t('locationLock.locked') }}</p>
        <div class="row">
          <mat-form-field subscriptSizing="dynamic">
            <mat-label>{{ i18n.t('passwordDialog.password') }}</mat-label>
            <input
              matInput
              type="password"
              name="password"
              autocomplete="current-password"
              [value]="password()"
              (input)="password.set($any($event.target).value)"
            />
          </mat-form-field>
          <button mat-flat-button type="submit" [disabled]="busy() || password() === ''">
            {{ i18n.t('locationLock.show') }}
          </button>
        </div>
        @if (problem()) {
          <p class="error" role="alert">{{ problem() }}</p>
        }
      </form>
    }
  `,
  styles: `
    .banner {
      display: flex;
      flex-direction: column;
      gap: 0.5rem;
      margin: 0 0 1.5rem;
      padding: 0.75rem 1rem;
      border-left: 0.375rem solid var(--mat-sys-primary);
      border-radius: var(--mat-sys-corner-medium);
      background: var(--mat-sys-surface-container-high);
    }
    p {
      margin: 0;
    }
    .row {
      display: flex;
      flex-wrap: wrap;
      align-items: center;
      gap: 0.75rem;
    }
    .error {
      color: var(--mat-sys-error);
    }
  `,
})
export class LocationLocked {
  protected readonly access = inject(LocationAccess);
  protected readonly i18n = inject(I18n);
  private readonly devices = inject(DeviceService);
  private readonly reloadPage = inject(PAGE_RELOAD);

  protected readonly password = signal('');
  protected readonly busy = signal(false);
  protected readonly problem = signal('');

  protected unlock(): void {
    if (this.busy() || this.password() === '') {
      return;
    }
    this.busy.set(true);
    this.problem.set('');
    this.devices.unlockLocations(this.password()).subscribe({
      next: () => this.reloadPage(),
      error: (error: { status?: number }) => {
        this.busy.set(false);
        this.problem.set(
          this.i18n.t(error.status === 403 ? 'locationLock.wrong' : 'locationLock.failed'),
        );
      },
    });
  }
}
