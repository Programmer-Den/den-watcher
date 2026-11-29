import { Component, inject } from '@angular/core';
import { MatButtonModule } from '@angular/material/button';
import {
  MAT_DIALOG_DATA,
  MatDialogActions,
  MatDialogClose,
  MatDialogContent,
  MatDialogTitle,
} from '@angular/material/dialog';

import { I18n } from '../i18n/i18n';

/** Shows this device's own pairing code, for a hub that collects from it. */
@Component({
  selector: 'app-pairing-code-dialog',
  imports: [MatButtonModule, MatDialogActions, MatDialogClose, MatDialogContent, MatDialogTitle],
  template: `
    <h2 mat-dialog-title>{{ i18n.t('devicesDialog.ownCodeTitle') }}</h2>
    <mat-dialog-content>
      <p class="hint">{{ i18n.t('devicesDialog.ownCodeHint') }}</p>
      <p class="own-code">{{ code }}</p>
    </mat-dialog-content>
    <mat-dialog-actions>
      <button mat-button type="button" mat-dialog-close>{{ i18n.t('devicesDialog.close') }}</button>
    </mat-dialog-actions>
  `,
  styleUrl: './manage-dialog.css',
  styles: `
    /* Large enough to read off and type in elsewhere. */
    .own-code {
      font: var(--mat-sys-title-large);
      font-family: ui-monospace, monospace;
      letter-spacing: 0.1em;
      user-select: all;
    }
  `,
})
export class PairingCodeDialog {
  protected readonly i18n = inject(I18n);
  /** The code, as the menu read it. */
  protected readonly code = inject<string>(MAT_DIALOG_DATA);
}
