import { Component, DestroyRef, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { MatButtonModule } from '@angular/material/button';
import {
  MAT_DIALOG_DATA,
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
import { DeviceService, MAX_PASSWORD_LENGTH, MIN_PASSWORD_LENGTH, StatusPage } from './devices';

/**
 * Sets the password of the remote status page, with the password for changing devices, and tells
 * how to reach it.
 */
@Component({
  selector: 'app-status-page-dialog',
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
  templateUrl: './status-page-dialog.html',
  styleUrls: ['./manage-dialog.css', './status-page-dialog.css'],
})
export class StatusPageDialog {
  protected readonly i18n = inject(I18n);
  private readonly devices = inject(DeviceService);
  private readonly destroyRef = inject(DestroyRef);
  protected readonly change = inject(DeviceChange);

  /** The remote status page, as the menu read it, and as read again once its password is set. */
  protected readonly statusPage = signal<StatusPage | null>(inject(MAT_DIALOG_DATA));
  /** The new password typed in for the status page, and typed again. */
  protected readonly statusPassword = signal('');
  protected readonly statusRepeated = signal('');
  protected readonly minLength = MIN_PASSWORD_LENGTH;
  protected readonly maxLength = MAX_PASSWORD_LENGTH;
  protected readonly statusMismatch = computed(
    () => this.statusRepeated() !== '' && this.statusRepeated() !== this.statusPassword(),
  );
  protected readonly canSetStatusPassword = computed(
    () =>
      this.statusPassword().length >= MIN_PASSWORD_LENGTH &&
      this.statusPassword().length <= MAX_PASSWORD_LENGTH &&
      this.statusRepeated() === this.statusPassword(),
  );
  /** Set once the status page's password was set in this dialog. */
  protected readonly statusSaved = signal(false);

  /** Asks for the password for changing devices and sets the status page's password. */
  protected setStatusPassword(): void {
    if (!this.canSetStatusPassword()) {
      return;
    }
    const newPassword = this.statusPassword();
    this.statusSaved.set(false);
    this.change
      .run({ action: 'statusPassword', deviceName: '' }, (result) =>
        this.devices.setStatusPassword(newPassword, result.password),
      )
      .subscribe(() => {
        this.statusPassword.set('');
        this.statusRepeated.set('');
        this.statusSaved.set(true);
        this.loadStatusPage();
      });
  }

  /** Reads the remote status page again; one that cannot be read keeps what was shown. */
  private loadStatusPage(): void {
    this.devices
      .statusPage()
      .pipe(
        catchError(() => of(null)),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe((page) => {
        if (page?.enabled) {
          this.statusPage.set(page);
        }
      });
  }
}
