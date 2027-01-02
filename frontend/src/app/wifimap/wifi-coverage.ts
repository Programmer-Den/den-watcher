import { formatDate } from '@angular/common';
import { HttpErrorResponse } from '@angular/common/http';
import { Component, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed, toObservable } from '@angular/core/rxjs-interop';
import { Observable, catchError, filter, of, retry, switchMap } from 'rxjs';

import {
  NetworkBox,
  WiFiHistory,
  bandText,
  boxName,
  homeNetwork,
  networkBoxes,
  wifiBand,
} from '../compare/wifi';
import { HubConnection } from '../connection/connection';
import { DeviceService, deviceName } from '../devices/devices';
import { I18n } from '../i18n/i18n';
import { LocationAccess } from '../location/location-access';
import { Spot } from '../map/map-view';
import {
  MetricsService,
  SurveyFloor,
  SurveyPoint,
  SurveyRoom,
  nowSeconds,
} from '../metrics/metrics';
import { PageVisibility } from '../page-visibility';
import { LEVELS, CoverageFilter, heardNetworks, roomAt, signalAt, weakestRoom } from './coverage';
import { CoverageMap } from './coverage-map';
import { phoneName } from './phone-name';

/** How often the points are read again, and while one waits for its scan. */
export const SURVEY_REFRESH_MS = 60_000;
export const WAITING_REFRESH_MS = 3_000;

/** How often the floors are read again after a change when that fails. */
const READ_TRIES = 5;

/** How many points the list shows until all are asked for. */
export const LIST_POINTS = 12;

/** A new room, until the user types its own size. */
const NEW_ROOM = { width: 4, length: 4 };

/**
 * A room being typed. Its fields start with before and are never written back to: a browser tells an
 * unfinished number, such as "5.", as none, and writing that would clear the field.
 */
interface DraftRoom {
  before: SurveyRoom;
  now: SurveyRoom;
}

/** A floor being added, with id null, or changed. */
interface Draft {
  id: number | null;
  name: string;
  rooms: DraftRoom[];
}

/**
 * How well the home's Wi-Fi covers it: the user enters the rooms of a floor, walks around with a
 * phone whose app runs a survey and taps where they stand, and the hub gives each point the
 * phone's next scan.
 */
@Component({
  selector: 'app-wifi-coverage',
  imports: [CoverageMap],
  templateUrl: './wifi-coverage.html',
  styleUrls: ['./wifi-map.css', './wifi-coverage.css'],
})
export class WifiCoverage {
  private readonly metrics = inject(MetricsService);
  private readonly page = inject(PageVisibility);
  private readonly devices = inject(DeviceService);
  protected readonly i18n = inject(I18n);
  protected readonly access = inject(LocationAccess);
  protected readonly connection = inject(HubConnection);
  protected readonly LEVELS = LEVELS;
  protected readonly LIST_POINTS = LIST_POINTS;

  protected readonly floors = signal<SurveyFloor[] | null>(null);
  protected readonly failed = signal(false);
  /** What the devices heard over the last day, which tells the home network and its routers. */
  private readonly history = signal<WiFiHistory | null>(null);

  private readonly pickedFloor = signal<number | null>(null);
  protected readonly floor = computed(
    () => this.floors()?.find((f) => f.id === this.pickedFloor()) ?? this.floors()?.[0],
  );

  /** The phones of the hub, and the one the user carries: the only one, or else the picked one. */
  protected readonly phones = computed(() =>
    this.devices.devices().filter((d) => d.kind === 'phone'),
  );
  protected readonly pickedPhone = signal('');
  private readonly phone = computed(() =>
    this.phones().length === 1
      ? this.phones()[0].id
      : this.phones().find((p) => p.id === this.pickedPhone())?.id,
  );

  private readonly points = computed(() => (this.floors() ?? []).flatMap((f) => f.points));
  protected readonly waiting = computed(() => this.points().some((p) => p.state === 'waiting'));

  protected readonly networks = computed(() => heardNetworks(this.points()));
  private readonly pickedNetwork = signal('');
  protected readonly network = computed(() => {
    const networks = this.networks();
    const home = this.history() && homeNetwork(this.history()!);
    return [this.pickedNetwork(), home].find((n) => n && networks.includes(n)) ?? networks[0] ?? '';
  });

  /** The access points of the network heard at the points. */
  private readonly accessPoints = computed(() =>
    this.points().flatMap((p) => (p.networks ?? []).filter((n) => n.ssid === this.network())),
  );
  protected readonly bands = computed(() =>
    ([2.4, 5, 6] as const).filter((b) =>
      this.accessPoints().some((n) => wifiBand(n.frequencyMHz ?? 0) === b),
    ),
  );
  protected readonly routers = computed(() => {
    const heard = [...new Set(this.accessPoints().map((n) => n.box))];
    const history = this.history();
    const known = new Map(
      (history ? networkBoxes(history, this.network()) : []).map((b) => [b.box, b]),
    );
    let number = known.size;
    return heard
      .map((box): NetworkBox => known.get(box) ?? { box, number: ++number })
      .sort((a, b) => a.number - b.number)
      .map((b) => ({ box: b.box, name: boxName(b, this.i18n, (id) => this.name(id)) }));
  });
  private readonly pickedBand = signal(0);
  private readonly pickedRouter = signal('');
  /** The picked band and router, or none once the network has no such. */
  protected readonly band = computed(() => this.bands().find((b) => b === this.pickedBand()));
  protected readonly router = computed(
    () => this.routers().find((r) => r.box === this.pickedRouter())?.box,
  );
  protected readonly filter = computed((): CoverageFilter => ({
    ssid: this.network(),
    band: this.band(),
    box: this.router(),
  }));

  protected readonly weakest = computed(() => {
    const floor = this.floor();
    return floor && this.network() ? weakestRoom(floor, this.filter()) : undefined;
  });

  private readonly pickedPoint = signal<number | null>(null);
  protected readonly point = computed(() =>
    this.floor()?.points.find((p) => p.id === this.pickedPoint()),
  );
  protected readonly showAll = signal(false);
  /** The floor's points, the newest first. */
  protected readonly newest = computed(() => [...(this.floor()?.points ?? [])].reverse());
  protected readonly listed = computed(() =>
    this.showAll() ? this.newest() : this.newest().slice(0, LIST_POINTS),
  );

  protected readonly draft = signal<Draft | null>(null);
  /** The floor the user is asked about deleting: not the one shown once that is gone. */
  protected readonly deleting = signal<number | null>(null);
  protected readonly busy = signal(false);
  /** Whether the floor being changed is sent: its form is closed then, so nothing typed meanwhile is lost. */
  protected readonly saving = signal(false);
  /** Counts up when a change is sent and when the hub has it, so an older answer is known. */
  private changes = 0;
  /** What went wrong last, or ''. */
  protected readonly problem = signal('');

  /** The floor on the map: while it is changed, as it will be. */
  protected readonly shown = computed((): SurveyFloor | undefined => {
    const draft = this.draft();
    if (!draft) {
      return this.floor();
    }
    const points = draft.id === null ? [] : (this.floor()?.points ?? []);
    return {
      id: draft.id ?? 0,
      name: draft.name,
      rooms: draft.rooms.map((r) => r.now).filter(drawable),
      points,
    };
  });

  constructor() {
    toObservable(this.waiting)
      .pipe(
        switchMap((waiting) =>
          this.page.poll(waiting ? WAITING_REFRESH_MS : SURVEY_REFRESH_MS, () => this.read()),
        ),
        takeUntilDestroyed(),
      )
      .subscribe((floors) => this.show(floors));
    const to = nowSeconds();
    this.metrics
      .wifi(to - 86400, to)
      .pipe(
        catchError(() => of(null)),
        takeUntilDestroyed(),
      )
      .subscribe((history) => this.history.set(history));
  }

  /** Reads the floors; an answer from before a change is left out, as it would undo it on the page. */
  private read(): Observable<SurveyFloor[] | null> {
    const changes = this.changes;
    return this.metrics.survey().pipe(
      catchError(() => of(null)),
      filter(() => changes === this.changes),
    );
  }

  private show(floors: SurveyFloor[] | null): void {
    this.failed.set(!floors);
    if (floors) {
      this.floors.set(floors);
    }
  }

  protected name(id: string): string {
    return phoneName(id, this.devices.devices(), this.i18n);
  }

  protected phoneLabel(index: number): string {
    return deviceName(this.phones()[index], this.i18n);
  }

  protected showFloor(floor: SurveyFloor): void {
    this.pickedFloor.set(floor.id);
    this.pickedPoint.set(null);
    this.showAll.set(false);
    this.deleting.set(null);
    this.problem.set('');
  }

  protected pickNetwork(ssid: string): void {
    this.pickedNetwork.set(ssid);
  }

  protected pickBand(band: string): void {
    this.pickedBand.set(Number(band));
  }

  protected pickRouter(box: string): void {
    this.pickedRouter.set(box);
  }

  protected pick(id: number): void {
    this.pickedPoint.set(id);
  }

  protected bandName(band: 2.4 | 5 | 6): string {
    return bandText(band, this.i18n);
  }

  /** What a level of the legend stands for, such as "−60 to −51 dBm". */
  protected levelText(index: number): string {
    const from = LEVELS[index].from;
    const below = LEVELS[index - 1]?.from;
    if (below === undefined) {
      return this.i18n.t('coverage.from', { dBm: from });
    }
    return from === -Infinity
      ? this.i18n.t('coverage.below', { dBm: below })
      : this.i18n.t('coverage.fromTo', { from, to: below - 1 });
  }

  /** Where a point is and what was measured there, such as "Kitchen · −58 dBm". */
  protected describe(point: SurveyPoint): string {
    const room = roomAt(this.floor()?.rooms ?? [], point)?.name ?? this.i18n.t('coverage.noRoom');
    return `${room} · ${this.measured(point)}`;
  }

  private measured(point: SurveyPoint): string {
    if (point.state !== 'done') {
      return this.i18n.t(
        point.state === 'waiting' ? 'coverage.state.waiting' : 'coverage.state.failed',
      );
    }
    return this.signal(signalAt(point, this.filter()));
  }

  protected signal(dBm: number | null): string {
    return dBm === null ? this.i18n.t('coverage.notHeard') : this.i18n.t('coverage.dBm', { dBm });
  }

  protected time(seconds: number): string {
    return formatDate(seconds * 1000, this.i18n.t('format.dateTime'), this.i18n.language());
  }

  /** Adds a point where the user tapped, unless the one before still waits for its scan. */
  protected add(spot: Spot): void {
    const floor = this.floor();
    if (!floor || this.draft()) {
      return;
    }
    if (this.busy()) {
      this.problem.set(this.i18n.t('coverage.busy'));
      return;
    }
    const phone = this.phone();
    this.problem.set('');
    if (!roomAt(floor.rooms, spot)) {
      this.problem.set(this.i18n.t('coverage.tapRoom'));
    } else if (!phone) {
      this.problem.set(
        this.i18n.t(this.phones().length === 0 ? 'coverage.noPhone' : 'coverage.pickPhone'),
      );
    } else if (this.points().some((p) => p.state === 'waiting' && p.phone === phone)) {
      this.problem.set(this.i18n.t('coverage.stillWaiting'));
    } else {
      this.change(this.metrics.addSurveyPoint(floor.id, spot.x, spot.y, phone), ({ id }) =>
        this.pickedPoint.set(id),
      );
    }
  }

  protected deletePoint(point: SurveyPoint): void {
    this.change(this.metrics.deleteSurveyPoint(point.id));
  }

  protected deleteFloor(floor: SurveyFloor): void {
    this.change(this.metrics.deleteSurveyFloor(floor.id), () => this.deleting.set(null));
  }

  protected newFloor(): void {
    this.edit({ id: null, name: '', rooms: [draftRoom({ name: '', x: 0, y: 0, ...NEW_ROOM })] });
  }

  protected editFloor(floor: SurveyFloor): void {
    this.edit({ id: floor.id, name: floor.name, rooms: floor.rooms.map(draftRoom) });
  }

  private edit(draft: Draft): void {
    this.problem.set('');
    this.deleting.set(null);
    this.draft.set(draft);
  }

  protected rename(name: string): void {
    this.draft.update((d) => d && { ...d, name });
  }

  /** Adds a room to the right of the last one. */
  protected addRoom(): void {
    this.draft.update((d) => {
      const last = d?.rooms.at(-1)?.now;
      const at =
        last && drawable(last) ? { x: round(last.x + last.width), y: last.y } : { x: 0, y: 0 };
      return d && { ...d, rooms: [...d.rooms, draftRoom({ name: '', ...at, ...NEW_ROOM })] };
    });
  }

  protected changeRoom(index: number, change: Partial<SurveyRoom>): void {
    this.draft.update(
      (d) =>
        d && {
          ...d,
          rooms: d.rooms.map((r, i) => (i === index ? { ...r, now: { ...r.now, ...change } } : r)),
        },
    );
  }

  protected removeRoom(index: number): void {
    this.draft.update((d) => d && { ...d, rooms: d.rooms.filter((_, i) => i !== index) });
  }

  protected save(draft: Draft): void {
    const name = draft.name.trim();
    const rooms = draft.rooms.map((r) => r.now);
    this.saving.set(true);
    this.change(this.metrics.saveSurveyFloor(draft.id, name, rooms), (added) => {
      this.saving.set(false);
      this.draft.set(null);
      // At once, as editing it again before the floors are read would undo this.
      this.floors.update(
        (all) => all && all.map((f) => (f.id === draft.id ? { ...f, name, rooms } : f)),
      );
      if (added) {
        this.pickedFloor.set(added.id);
      }
    });
  }

  /**
   * Sends a change, and reads the floors again once the hub has it, a few times where the Wi-Fi is
   * weak: a point the user does not see would be added twice.
   */
  private change<T>(request: Observable<T>, done?: (answer: T) => void): void {
    this.busy.set(true);
    this.problem.set('');
    this.changes++;
    request
      .pipe(
        switchMap((answer) => {
          this.changes++;
          done?.(answer);
          return this.metrics.survey().pipe(
            retry({ count: READ_TRIES, delay: WAITING_REFRESH_MS }),
            catchError(() => of(null)),
          );
        }),
      )
      .subscribe({
        next: (floors) => {
          this.busy.set(false);
          // What a tap meanwhile was told.
          this.problem.set('');
          this.show(floors);
        },
        error: (error: HttpErrorResponse) => {
          this.busy.set(false);
          this.saving.set(false);
          this.problem.set(
            this.i18n.t(error.status === 400 ? 'coverage.refused' : 'coverage.changeFailed'),
          );
          // The hub may have it all the same, when only its answer was lost.
          this.changes++;
          this.read().subscribe((floors) => this.show(floors));
        },
      });
  }
}

function draftRoom(room: SurveyRoom): DraftRoom {
  return { before: room, now: room };
}

/** Whether a room being typed has a place and a size yet: an empty field is not a number. */
function drawable(r: SurveyRoom): boolean {
  return Number.isFinite(r.x + r.y + r.width + r.length) && r.width > 0 && r.length > 0;
}

function round(meters: number): number {
  return Math.round(meters * 100) / 100;
}
