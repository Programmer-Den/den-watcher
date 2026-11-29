import { Component, inject } from '@angular/core';
import { MatButtonModule } from '@angular/material/button';
import {
  MatDialogActions,
  MatDialogClose,
  MatDialogContent,
  MatDialogTitle,
} from '@angular/material/dialog';

import { EnergyPriceForm } from '../energy/energy-price-form';
import { I18n } from '../i18n/i18n';

/** Sets the price of a kilowatt-hour, which the Power cards turn into what each value costs. */
@Component({
  selector: 'app-energy-price-dialog',
  imports: [
    EnergyPriceForm,
    MatButtonModule,
    MatDialogActions,
    MatDialogClose,
    MatDialogContent,
    MatDialogTitle,
  ],
  template: `
    <h2 mat-dialog-title>{{ i18n.t('energy.title') }}</h2>
    <mat-dialog-content>
      <app-energy-price-form />
    </mat-dialog-content>
    <mat-dialog-actions>
      <button mat-button type="button" mat-dialog-close>{{ i18n.t('devicesDialog.close') }}</button>
    </mat-dialog-actions>
  `,
  styleUrl: './manage-dialog.css',
})
export class EnergyPriceDialog {
  protected readonly i18n = inject(I18n);
}
