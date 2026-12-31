import { formatDate } from '@angular/common';
import { Component, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed, toObservable } from '@angular/core/rxjs-interop';
import { EMPTY, catchError, switchMap } from 'rxjs';

import { AlertIcon } from '../alerts/alert-icon';
import { HubConnection } from '../connection/connection';
import { AVAILABILITY_REFRESH_MS } from '../dashboard/dashboard';
import { hostOf } from '../dashboard/device-header';
import { DeviceGroups } from '../devices/device-groups';
import { Availability, DeviceService, LOCAL_DEVICE, deviceName } from '../devices/devices';
import { FleetValues } from '../devices/fleet-values';
import { EnergyPriceService } from '../energy/energy-price';
import { MonthCosts } from '../energy/month-costs';
import { rangeCost } from '../energy/range-cost';
import { ChartEvents } from '../history/chart-events';
import { DeviceCharts } from '../history/history';
import { HistoryStore } from '../history/history-store';
import { RangePicker } from '../history/range-picker';
import { I18n } from '../i18n/i18n';
import { formatUptime } from '../metrics/format';
import { Snapshot } from '../metrics/metrics';
import { modelName } from '../metrics/system';
import { PageVisibility } from '../page-visibility';
import { PhoneRouteCard } from '../phone/phone-route';
import { PhoneUsageCard } from '../phone/phone-usage';
import { PhoneWifiCard } from '../phone/phone-wifi';
import { DeviceWayCard } from '../wifimap/device-way';
import { BlockCard } from './block-card';
import { DeviceTile } from './device-tile';
import { Face } from './face';
import { Notes } from './notes';
import { TOPICS, Topic, TopicId, topicsOf } from './topics';
import { VitalId, eyesOf, vitalsOf } from './vitals';

/** The values beside the bear, in their order; its eyes show two of them already. */
const FACTS: VitalId[] = [
  'cpu',
  'memory',
  'disk',
  'temperature',
  'network',
  'clients',
  'battery',
  'power',
  'response',
];

/**
 * One device's own page: the bear with the device's main values as its eyes beside what it is, what
 * needs a look and the other main values, and below, by topic, everything the hub knows of it.
 */
@Component({
  selector: 'app-device-page',
  imports: [
    AlertIcon,
    BlockCard,
    DeviceTile,
    DeviceWayCard,
    Face,
    PhoneRouteCard,
    PhoneUsageCard,
    PhoneWifiCard,
    RangePicker,
  ],
  templateUrl: './device-page.html',
  styleUrl: './device-page.css',
})
export class DevicePage {
  protected readonly i18n = inject(I18n);
  protected readonly connection = inject(HubConnection);
  private readonly devices = inject(DeviceService);
  private readonly fleet = inject(FleetValues);
  private readonly groups = inject(DeviceGroups);
  private readonly notesOf = inject(Notes);
  private readonly charts = inject(DeviceCharts);
  private readonly events = inject(ChartEvents);
  private readonly history = inject(HistoryStore);
  private readonly costs = inject(MonthCosts);
  private readonly price = inject(EnergyPriceService).price;
  private readonly page = inject(PageVisibility);

  protected readonly device = this.devices.selected;
  protected readonly name = computed(() => deviceName(this.device(), this.i18n));
  protected readonly snapshot = computed(
    (): Snapshot | null => this.fleet.snapshots().get(this.device().id) ?? null,
  );
  /** Whether values are still to come, rather than the device not telling any. */
  protected readonly loading = computed(
    () =>
      !this.fleet.snapshots().has(this.device().id) &&
      !this.device().unreachable &&
      !this.device().loginRefused,
  );
  protected readonly mood = computed(() => this.notesOf.mood(this.device()));
  protected readonly notes = computed(() => this.notesOf.of(this.device()));
  protected readonly offSince = computed(() => this.notesOf.offSince(this.device()));

  /** What the device is: its model or kind, system, address and how long it has been up. */
  protected readonly what = computed(() => {
    const device = this.device();
    const s = this.snapshot();
    return [
      device.router && this.i18n.t('deviceHeader.router'),
      device.checked && this.i18n.t('deviceHeader.checked'),
      s?.system && modelName(s.system),
      s?.system?.os,
      device.address && hostOf(device.address),
      s &&
        s.uptimeSeconds > 0 &&
        this.i18n.t('deviceHeader.up', { uptime: formatUptime(s.uptimeSeconds, this.i18n) }),
    ].filter((fact) => !!fact);
  });

  protected readonly vitals = computed(() => {
    const s = this.snapshot();
    return s ? vitalsOf(this.device(), s, this.i18n) : {};
  });
  protected readonly facts = computed(() => {
    const vitals = this.vitals();
    const eyes = eyesOf(this.device(), vitals);
    const cost = this.costs.costs().get(this.device().id);
    return FACTS.filter((id) => vitals[id] && !eyes.includes(id)).map((id) => ({
      ...vitals[id]!,
      ...(id === 'power' && cost ? { sub: cost.text, hint: cost.hint } : { hint: '' }),
    }));
  });

  /** How long another device did not answer since it was added; null for the hub itself. */
  private readonly availability = signal<Availability | null>(null);

  private readonly told = computed(() => {
    const device = this.device();
    return topicsOf(
      {
        device,
        snapshot: this.snapshot(),
        charts: this.charts.byCard(),
        // The time a refused device did not answer is not counted, so it would look always there.
        availability: device.refused ? null : this.availability(),
        cost: (item) => rangeCost(item, this.history.history(), this.price(), null, this.i18n),
      },
      this.i18n,
    );
  });

  /** The topics with values, and those with cards of their own: a phone's use, and the map. */
  protected readonly topics = computed((): Topic[] => {
    const device = this.device();
    const empty = (id: TopicId): Topic => ({ id, blocks: [], details: [] });
    const told = this.told();
    const phone = device.kind === 'phone';
    const has = (id: TopicId) => told.some((topic) => topic.id === id);
    return (Object.keys(TOPICS) as TopicId[]).flatMap((id) => {
      if (id === 'phone' || (id === 'network' && !has(id))) {
        return phone ? [empty(id)] : [];
      }
      if (id === 'map') {
        return phone || device.kind === 'pc' ? [empty(id)] : [];
      }
      return told.find((topic) => topic.id === id) ?? [];
    });
  });
  protected readonly titles = TOPICS;
  /** The topic picked last, kept when another device is shown. */
  private readonly picked = signal<TopicId | null>(null);
  protected readonly topic = computed(
    () => this.topics().find((topic) => topic.id === this.picked()) ?? this.topics()[0],
  );
  protected readonly experts = signal(false);
  protected readonly expertCount = computed(() =>
    this.topic().details.reduce((sum, block) => sum + block.rows.length, 0),
  );

  /** What happened to the device in the range shown, newest first. */
  protected readonly happened = computed(() => ({
    id: 'events',
    title: this.i18n.t('timeline.events'),
    charts: [],
    rows: [...this.events.markers()]
      .sort((a, b) => b.time - a.time)
      .map((m) => ({
        label: m.text,
        value: this.when(m.time) + (m.end && m.end > m.time ? ` – ${this.when(m.end)}` : ''),
        level: m.kind === 'alert' ? m.level : null,
      })),
  }));

  /** The other devices of its room, once it was put in one. */
  protected readonly room = computed(() => {
    const name = this.groups.groupOf(this.device());
    const devices = this.devices
      .devices()
      .filter((d) => d.id !== this.device().id && this.groups.groupOf(d) === name);
    return name && devices.length > 0 ? { name, devices } : null;
  });

  constructor() {
    this.fleet.watch.pipe(takeUntilDestroyed()).subscribe();
    this.costs.watch.pipe(takeUntilDestroyed()).subscribe();
    this.events.watch.pipe(takeUntilDestroyed()).subscribe();
    toObservable(this.devices.selectedId)
      .pipe(
        switchMap((id) => {
          this.availability.set(null);
          return id === LOCAL_DEVICE.id
            ? EMPTY
            : this.page.poll(AVAILABILITY_REFRESH_MS, () =>
                this.devices.availability(id).pipe(catchError(() => EMPTY)),
              );
        }),
        takeUntilDestroyed(),
      )
      .subscribe((availability) => this.availability.set(availability));
  }

  protected pick(id: TopicId): void {
    this.picked.set(id);
  }

  private when(seconds: number): string {
    return formatDate(seconds * 1000, 'short', this.i18n.language());
  }
}
