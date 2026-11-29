import { Component, inject } from '@angular/core';
import { MatButtonModule } from '@angular/material/button';
import {
  MatDialogActions,
  MatDialogClose,
  MatDialogContent,
  MatDialogTitle,
} from '@angular/material/dialog';

import { I18n } from '../i18n/i18n';
import { ChangeLog } from './change-log';

/** Lists the changes made to the hub with the password. */
@Component({
  selector: 'app-change-log-dialog',
  imports: [
    ChangeLog,
    MatButtonModule,
    MatDialogActions,
    MatDialogClose,
    MatDialogContent,
    MatDialogTitle,
  ],
  template: `
    <h2 mat-dialog-title>{{ i18n.t('changeLog.title') }}</h2>
    <mat-dialog-content>
      <app-change-log />
    </mat-dialog-content>
    <mat-dialog-actions>
      <button mat-button type="button" mat-dialog-close>{{ i18n.t('devicesDialog.close') }}</button>
    </mat-dialog-actions>
  `,
  styleUrl: './manage-dialog.css',
})
export class ChangeLogDialog {
  protected readonly i18n = inject(I18n);
}
