import { Component, computed, inject, input } from '@angular/core';

import { Device, deviceName } from '../devices/devices';
import { FleetValues } from '../devices/fleet-values';
import { I18n } from '../i18n/i18n';
import { Address } from './address';
import { Face } from './face';
import { Notes } from './notes';
import { VitalId, vitalsOf } from './vitals';

/** The values in the line under a device's face, as far as it tells them; the first ones show. */
const LINE: VitalId[] = ['temperature', 'network', 'clients', 'battery', 'power'];
const LINE_LENGTH = 3;

/** A device in its room: its face, how full its fullest disk is, and what needs a look. */
@Component({
  selector: 'app-device-tile',
  imports: [Face],
  template: `
    @let v = vitals();
    <a [href]="address.device(device().id)" [class]="mood()">
      <h3>{{ name() }}</h3>
      <app-face [device]="device()" [vitals]="v" [mood]="mood()" />
      @if (v.disk; as disk) {
        <span class="disk" [title]="disk.sub">
          <span>{{ i18n.t('home.disk') }}</span>
          <progress
            max="100"
            [value]="disk.percent"
            [class]="disk.level"
            aria-hidden="true"
          ></progress>
          <b [class]="disk.level">{{ disk.value }}</b>
        </span>
      }
      @if (line().length > 0) {
        <span class="line">
          @for (value of line(); track $index) {
            <span>{{ value }}</span>
          }
        </span>
      }
      @if (flag(); as text) {
        <span class="flag">{{ text }}</span>
      }
    </a>
  `,
  styleUrl: './device-tile.css',
})
export class DeviceTile {
  readonly device = input.required<Device>();

  protected readonly i18n = inject(I18n);
  protected readonly address = inject(Address);
  private readonly fleet = inject(FleetValues);
  private readonly notes = inject(Notes);

  protected readonly name = computed(() => deviceName(this.device(), this.i18n));
  protected readonly mood = computed(() => this.notes.mood(this.device()));
  protected readonly vitals = computed(() => {
    const snapshot = this.fleet.snapshots().get(this.device().id);
    return snapshot ? vitalsOf(this.device(), snapshot, this.i18n) : {};
  });
  /** The next values after those of the face; a phone's battery is one of its eyes. */
  protected readonly line = computed(() => {
    const vitals = this.vitals();
    const phone = this.device().kind === 'phone';
    // A router or mesh node without a CPU to show has its clients as its eye.
    const inFace = (id: VitalId) =>
      (id === 'battery' && phone) || (id === 'clients' && !vitals.cpu && !vitals.memory);
    return LINE.flatMap((id) => {
      const vital = vitals[id];
      if (!vital || inFace(id)) {
        return [];
      }
      return id === 'clients' || id === 'battery' ? `${vital.label} ${vital.value}` : vital.value;
    }).slice(0, LINE_LENGTH);
  });
  /** What is wrong first, and how many more things are. */
  protected readonly flag = computed(() => {
    switch (this.mood()) {
      case 'fine':
        return '';
      case 'off':
        return this.notes.offSince(this.device());
      case 'unknown':
        return this.i18n.t('home.unknown');
    }
    const [first, ...more] = this.notes.of(this.device());
    return more.length > 0 ? `${first.text} (+${more.length})` : first.text;
  });
}
