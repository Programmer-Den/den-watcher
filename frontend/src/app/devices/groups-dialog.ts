import { Component, inject } from '@angular/core';
import { MatButtonModule } from '@angular/material/button';
import {
  MatDialogActions,
  MatDialogClose,
  MatDialogContent,
  MatDialogTitle,
} from '@angular/material/dialog';
import { MatFormFieldModule } from '@angular/material/form-field';
import { MatInputModule } from '@angular/material/input';

import { I18n } from '../i18n/i18n';
import { DeviceGroups, MAX_GROUP_LENGTH } from './device-groups';
import { Device, DeviceService, deviceName } from './devices';

/**
 * Puts each device, the hub too, into a group such as a room. A group is part of the page's
 * layout, so it needs no password.
 */
@Component({
  selector: 'app-groups-dialog',
  imports: [
    MatButtonModule,
    MatDialogActions,
    MatDialogClose,
    MatDialogContent,
    MatDialogTitle,
    MatFormFieldModule,
    MatInputModule,
  ],
  template: `
    <h2 mat-dialog-title>{{ i18n.t('groups.title') }}</h2>
    <mat-dialog-content>
      <p class="hint">{{ i18n.t('groups.hint') }}</p>
      <datalist id="groups-dialog-names">
        @for (group of groups.names(); track group) {
          <option [value]="group"></option>
        }
      </datalist>
      <div class="groups">
        @for (device of devices.devices(); track device.id) {
          <mat-form-field subscriptSizing="dynamic">
            <mat-label>{{ deviceName(device, i18n) }}</mat-label>
            <input
              matInput
              list="groups-dialog-names"
              autocomplete="off"
              [name]="'group-' + device.id"
              [attr.maxlength]="maxGroupLength"
              [placeholder]="i18n.t('groups.none')"
              [value]="groups.groupOf(device)"
              (change)="setGroup(device, $event)"
            />
          </mat-form-field>
        }
      </div>
    </mat-dialog-content>
    <mat-dialog-actions>
      <button mat-button type="button" mat-dialog-close>{{ i18n.t('devicesDialog.close') }}</button>
    </mat-dialog-actions>
  `,
  styleUrl: './manage-dialog.css',
  styles: `
    /* A field for the group of each device, as many in a row as fit. */
    .groups {
      display: flex;
      flex-wrap: wrap;
      gap: 0.5rem 0.75rem;
    }
  `,
})
export class GroupsDialog {
  protected readonly i18n = inject(I18n);
  protected readonly devices = inject(DeviceService);
  protected readonly groups = inject(DeviceGroups);
  protected readonly maxGroupLength = MAX_GROUP_LENGTH;
  protected readonly deviceName = deviceName;

  /** Puts a device in the group typed in, or in none when it is left empty; the field shows the name as it was kept. */
  protected setGroup(device: Device, event: Event): void {
    const field = event.target as HTMLInputElement;
    this.groups.setGroup(device, field.value);
    field.value = this.groups.groupOf(device);
  }
}
