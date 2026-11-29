import { Component, DOCUMENT, inject } from '@angular/core';
import { MatButtonModule } from '@angular/material/button';
import {
  MatDialogActions,
  MatDialogClose,
  MatDialogContent,
  MatDialogTitle,
} from '@angular/material/dialog';
import { tap } from 'rxjs';

import { saveFile } from '../browser';
import { I18n } from '../i18n/i18n';
import { DeviceChange } from './device-change';
import { DeviceService } from './devices';

/** Downloads a copy of the hub's database, with the password. */
@Component({
  selector: 'app-backup-dialog',
  imports: [MatButtonModule, MatDialogActions, MatDialogClose, MatDialogContent, MatDialogTitle],
  providers: [DeviceChange],
  template: `
    <h2 mat-dialog-title>{{ i18n.t('devicesDialog.backupTitle') }}</h2>
    <mat-dialog-content>
      <p class="hint">{{ i18n.t('devicesDialog.backupHint') }}</p>
      @if (change.problem()) {
        <p class="error" role="alert">{{ change.problem() }}</p>
      }
    </mat-dialog-content>
    <mat-dialog-actions>
      <button mat-flat-button type="button" [disabled]="change.busy()" (click)="backup()">
        {{ i18n.t('devicesDialog.backup') }}
      </button>
      <button mat-button type="button" mat-dialog-close>{{ i18n.t('devicesDialog.close') }}</button>
    </mat-dialog-actions>
  `,
  styleUrl: './manage-dialog.css',
})
export class BackupDialog {
  protected readonly i18n = inject(I18n);
  private readonly devices = inject(DeviceService);
  private readonly document = inject(DOCUMENT);
  protected readonly change = inject(DeviceChange);

  /** Asks for the password and downloads a copy of the hub's database. */
  protected backup(): void {
    this.change
      .run({ action: 'backup', deviceName: '' }, (result) =>
        this.devices
          .backup(result.password)
          .pipe(tap((backup) => saveFile(this.document, backup.file, backup.name))),
      )
      .subscribe();
  }
}
