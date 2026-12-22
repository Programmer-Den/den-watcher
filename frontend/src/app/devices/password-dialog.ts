import { Component, computed, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { MatButtonModule } from '@angular/material/button';
import { MatCheckboxModule } from '@angular/material/checkbox';
import {
  MAT_DIALOG_DATA,
  MatDialogActions,
  MatDialogClose,
  MatDialogContent,
  MatDialogRef,
  MatDialogTitle,
} from '@angular/material/dialog';
import { MatFormFieldModule } from '@angular/material/form-field';
import { MatInputModule } from '@angular/material/input';

import { I18n } from '../i18n/i18n';
import { DeviceKind, MAX_PASSWORD_LENGTH, MIN_PASSWORD_LENGTH, kindName } from './devices';

/** What the password is asked for. */
export interface PasswordDialogData {
  action:
    | 'add'
    | 'remove'
    | 'rename'
    | 'kind'
    | 'pairing'
    | 'release'
    | 'backup'
    | 'statusPassword'
    | 'internetCheck'
    | 'deleteRoute'
    | 'locationLock'
    | 'quietHours';
  /** The name of the device that is changed; empty for a backup and the status page's password. */
  deviceName: string;
  /** For renaming: the new name. */
  newName?: string;
  /** For changing the kind: the new kind. */
  kind?: DeviceKind;
  /** For removing: whether the device is a phone, whose route and Wi-Fi stay on the Wi-Fi map. */
  phone?: boolean;
  /** For the location lock: whether it is locked or unlocked. */
  locked?: boolean;
  /** For deleting a day of a phone's route: the day, as the page writes it. */
  day?: string;
  /** Whether the password has been chosen; if not, this change chooses it. */
  passwordSet: boolean;
}

/** What the visitor confirmed. */
export interface PasswordDialogResult {
  password: string;
  /** For removing: keep the device's history. */
  keepHistory: boolean;
}

/**
 * Asks for the password before a device is added, removed, renamed or changed, a phone may change its hub, a
 * backup is downloaded or the status
 * page's password is set. Before the first
 * change it asks to choose one instead, twice, since it cannot be changed later.
 */
@Component({
  selector: 'app-password-dialog',
  imports: [
    FormsModule,
    MatButtonModule,
    MatCheckboxModule,
    MatDialogActions,
    MatDialogClose,
    MatDialogContent,
    MatDialogTitle,
    MatFormFieldModule,
    MatInputModule,
  ],
  templateUrl: './password-dialog.html',
  styleUrl: './password-dialog.css',
})
export class PasswordDialog {
  protected readonly data = inject<PasswordDialogData>(MAT_DIALOG_DATA);
  protected readonly i18n = inject(I18n);
  private readonly dialog =
    inject<MatDialogRef<PasswordDialog, PasswordDialogResult>>(MatDialogRef);

  protected readonly minLength = MIN_PASSWORD_LENGTH;
  protected readonly maxLength = MAX_PASSWORD_LENGTH;
  protected readonly password = signal('');
  protected readonly repeated = signal('');
  protected readonly keepHistory = signal(false);

  protected readonly tooShort = computed(
    () => !this.data.passwordSet && this.password().length < MIN_PASSWORD_LENGTH,
  );
  protected readonly mismatch = computed(
    () => !this.data.passwordSet && this.repeated() !== '' && this.repeated() !== this.password(),
  );
  protected readonly canConfirm = computed(() =>
    this.data.passwordSet
      ? this.password() !== ''
      : !this.tooShort() && this.repeated() === this.password(),
  );

  /** What the password is asked for, as a question to confirm. */
  protected readonly question = computed(() => {
    const device = this.data.deviceName;
    switch (this.data.action) {
      case 'add':
        return this.i18n.t('passwordDialog.add', { device });
      case 'remove':
        return this.i18n.t('passwordDialog.remove', { device });
      case 'rename':
        return this.i18n.t('passwordDialog.rename', { device, name: this.data.newName ?? '' });
      case 'kind':
        return this.i18n.t('passwordDialog.kind', {
          device,
          kind: kindName(this.data.kind ?? 'server', this.i18n),
        });
      case 'pairing':
        return this.i18n.t('passwordDialog.pairing', { device });
      case 'release':
        return this.i18n.t('passwordDialog.release', { device });
      case 'backup':
        return this.i18n.t('passwordDialog.backup');
      case 'statusPassword':
        return this.i18n.t('passwordDialog.statusPassword');
      case 'internetCheck':
        return this.i18n.t('passwordDialog.internetCheck');
      case 'deleteRoute':
        return this.i18n.t('passwordDialog.deleteRoute', { device, day: this.data.day ?? '' });
      case 'quietHours':
        return this.i18n.t('passwordDialog.quietHours');
      case 'locationLock':
        return this.i18n.t(
          this.data.locked ? 'passwordDialog.locationLock' : 'passwordDialog.locationUnlock',
        );
    }
  });

  protected readonly confirmLabel = computed(() => {
    switch (this.data.action) {
      case 'add':
        return this.i18n.t('passwordDialog.confirmAdd');
      case 'remove':
        return this.i18n.t('passwordDialog.confirmRemove');
      case 'rename':
        return this.i18n.t('passwordDialog.confirmRename');
      case 'kind':
      case 'pairing':
      case 'quietHours':
        return this.i18n.t('passwordDialog.confirmKind');
      case 'release':
        return this.i18n.t('passwordDialog.confirmRelease');
      case 'backup':
        return this.i18n.t('passwordDialog.confirmBackup');
      case 'statusPassword':
        return this.i18n.t('passwordDialog.confirmStatus');
      case 'internetCheck':
        return this.i18n.t('passwordDialog.confirmInternetCheck');
      case 'deleteRoute':
        return this.i18n.t('passwordDialog.confirmDelete');
      case 'locationLock':
        return this.i18n.t(
          this.data.locked
            ? 'passwordDialog.confirmLocationLock'
            : 'passwordDialog.confirmLocationUnlock',
        );
    }
  });

  protected confirm(): void {
    if (this.canConfirm()) {
      this.dialog.close({ password: this.password(), keepHistory: this.keepHistory() });
    }
  }
}
