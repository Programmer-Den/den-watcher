import {
  Component,
  DestroyRef,
  ElementRef,
  afterRenderEffect,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';

import { HubConnection } from '../connection/connection';
import { DeviceGroups } from '../devices/device-groups';
import { DEVICE_GROUPS, Device, DeviceService, LOCAL_DEVICE, deviceName } from '../devices/devices';
import { FleetValues } from '../devices/fleet-values';
import { EnergyPriceService, formatMoney } from '../energy/energy-price';
import { MonthCosts } from '../energy/month-costs';
import { isWan } from '../history/history';
import { I18n } from '../i18n/i18n';
import { localized } from '../metrics/extras';
import { Address } from './address';
import { DeviceTile } from './device-tile';
import { Face } from './face';
import { Mood, Notes } from './notes';
import { VitalId, vitalsOf } from './vitals';

/** Devices that are in one place, or of one kind while no device is in a group. */
export interface Room {
  name: string;
  devices: Device[];
}

/**
 * The devices by the groups they were put in, the largest first and the ones in none last; by kind
 * while there are no groups.
 */
export function roomsOf(
  devices: readonly Device[],
  groupOf: (device: Device) => string,
  i18n: I18n,
): Room[] {
  const names = [...new Set(devices.map(groupOf))].filter(Boolean);
  if (names.length === 0) {
    return DEVICE_GROUPS.map((kind) => ({
      name: i18n.t(`devices.group.${kind}`),
      devices: devices.filter((d) => (d.kind ?? 'server') === kind),
    })).filter((room) => room.devices.length > 0);
  }
  const rooms = names
    .map((name) => ({ name, devices: devices.filter((d) => groupOf(d) === name) }))
    .sort((a, b) => b.devices.length - a.devices.length || a.name.localeCompare(b.name));
  const others = devices.filter((d) => !groupOf(d));
  return others.length > 0 ? [...rooms, { name: i18n.t('v2.noRoom'), devices: others }] : rooms;
}

const GATE_FACTS: VitalId[] = ['clients', 'temperature'];

/**
 * Every device at once, in the room it is in: the router at the top, as the internet comes in
 * there, wired to each room, and each device as a tile with its main values and what is wrong.
 */
@Component({
  selector: 'app-overview',
  imports: [DeviceTile, Face],
  templateUrl: './overview.html',
  styleUrl: './overview.css',
})
export class Overview {
  protected readonly i18n = inject(I18n);
  protected readonly address = inject(Address);
  protected readonly connection = inject(HubConnection);
  protected readonly devices = inject(DeviceService);
  private readonly fleet = inject(FleetValues);
  private readonly groups = inject(DeviceGroups);
  private readonly notes = inject(Notes);
  private readonly costs = inject(MonthCosts);
  private readonly price = inject(EnergyPriceService).price;

  protected readonly counts = computed(() => {
    const devices = this.devices.devices();
    const moods = devices.map((d) => this.notes.mood(d));
    const count = (mood: Mood) => moods.filter((m) => m === mood).length;
    // What was last known to be wrong still counts while the hub does not answer.
    const worst = devices.flatMap((d, i) =>
      moods[i] === 'off' ? [] : this.notes.of(d).slice(0, 1),
    );
    return {
      look: worst.length,
      alert: worst.some((note) => note.level === 'alert'),
      fine: count('fine'),
      off: count('off'),
    };
  });

  /** What the energy of all devices that tell it costs a month. */
  protected readonly cost = computed(() => {
    const all = [...this.costs.costs().values()];
    const price = this.price();
    if (all.length === 0 || !price) {
      return '';
    }
    const sum = all.reduce((total, c) => total + c.amount, 0);
    const cost = formatMoney(sum, price.currency, this.i18n.language());
    return this.i18n.t('home.energyCost', { cost });
  });

  /** The router the internet comes in at: the first that tells its internet connection, if any. */
  protected readonly router = computed(() => {
    const routers = this.devices.devices().filter((d) => d.router);
    const snapshots = this.fleet.snapshots();
    return (
      routers.find((d) => snapshots.get(d.id)?.network.some((n) => isWan(n.name))) ?? routers[0]
    );
  });

  protected readonly gate = computed(() => {
    const device = this.router();
    if (!device) {
      return null;
    }
    const snapshot = this.fleet.snapshots().get(device.id);
    const vitals = snapshot ? vitalsOf(device, snapshot, this.i18n) : {};
    const mood = this.notes.mood(device);
    return {
      device,
      vitals,
      mood,
      name: deviceName(device, this.i18n),
      traffic: vitals.network ? `${vitals.network.value} ${vitals.network.sub}` : '',
      facts: GATE_FACTS.flatMap((id) => {
        const vital = vitals[id];
        return vital ? `${vital.label} ${vital.value}` : [];
      }),
      note:
        mood === 'unknown' ? this.i18n.t('home.unknown') : (this.notes.of(device)[0]?.text ?? ''),
    };
  });

  /** Whether the hub reaches the internet, in the words of its own check. */
  protected readonly internet = computed(() => {
    const group = this.fleet
      .snapshots()
      .get(LOCAL_DEVICE.id)
      ?.extras?.find((e) => e.id === 'internet');
    const status = group?.items.find((i) => i.id === 'status');
    return group && status
      ? `${localized(group.title, group.titles, this.i18n.language())}: ${localized(status.text ?? '', status.texts, this.i18n.language())}`
      : '';
  });

  protected readonly rooms = computed(() =>
    roomsOf(
      this.devices.devices().filter((d) => d.id !== this.router()?.id),
      (d) => this.groups.groupOf(d),
      this.i18n,
    ),
  );

  private readonly house = viewChild.required<ElementRef<HTMLElement>>('house');
  /** The wires from the router to each room, as one path measured from where the rooms are. */
  protected readonly wires = signal('');

  constructor() {
    this.fleet.watch.pipe(takeUntilDestroyed()).subscribe();
    this.costs.watch.pipe(takeUntilDestroyed()).subscribe();
    // Rooms move when the window or a tile above them changes its size.
    const moved =
      typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(() => this.wire());
    inject(DestroyRef).onDestroy(() => moved?.disconnect());
    afterRenderEffect(() => {
      this.rooms();
      this.gate();
      moved?.disconnect();
      for (const element of this.house().nativeElement.querySelectorAll('.gate, .room')) {
        moved?.observe(element);
      }
    });
  }

  private wire(): void {
    const house = this.house().nativeElement;
    const gate = house.querySelector('.gate');
    if (!gate) {
      this.wires.set('');
      return;
    }
    const origin = house.getBoundingClientRect();
    const start = gate.getBoundingClientRect().bottom - origin.top;
    let down = start;
    let branches = '';
    for (const room of house.querySelectorAll('.room')) {
      const box = room.getBoundingClientRect();
      const y = box.top - origin.top;
      down = Math.max(down, y - 14);
      branches += `M8 ${y - 14}H${box.left - origin.left + 24}V${y}`;
    }
    this.wires.set(`M50 ${start}V${start + 10}H8V${down}${branches}`);
  }
}
