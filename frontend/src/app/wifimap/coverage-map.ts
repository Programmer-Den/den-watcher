import { DestroyRef, Component, computed, effect, inject, input, output } from '@angular/core';

import { I18n } from '../i18n/i18n';
import { MapFrame } from '../map/map-frame';
import { MapViewport, Spot } from '../map/map-view';
import { MapZoom } from '../map/map-zoom';
import { SurveyFloor, SurveyPoint } from '../metrics/metrics';
import {
  CoverageFilter,
  INDOORS,
  asPlace,
  dBmLevel,
  roomAt,
  roomPatches,
  signalAt,
  spotOnFloor,
} from './coverage';

/** How long a tap waits for a second one, which zooms the map instead, in milliseconds. */
export const DOUBLE_TAP_MS = 300;

/** How much of the map's side the zoom buttons cover, which the whole floor leaves free. */
const ZOOM_BUTTONS = 46;

/** Below this many pixels the page is a phone's, whose map is drawn smaller and higher. */
const NARROW = '(max-width: 760px)';

/**
 * A floor from above: its rooms colored by how strong the network is, each measured point with its
 * signal in dBm, and where the user taps to add one.
 */
@Component({
  selector: 'app-coverage-map',
  imports: [MapFrame, MapZoom],
  templateUrl: './coverage-map.html',
  styleUrl: './coverage-map.css',
})
export class CoverageMap {
  readonly floor = input.required<SurveyFloor>();
  readonly filter = input.required<CoverageFilter>();
  /** The id of the picked point, or null. */
  readonly picked = input.required<number | null>();

  /** The user tapped a spot of the floor, in meters. */
  readonly tapped = output<Spot>();
  /** The user picked a measured point, by its id. */
  readonly pick = output<number>();

  protected readonly i18n = inject(I18n);

  // In the units it is drawn at, or its letters would shrink with it on a phone.
  protected readonly map = globalThis.matchMedia?.(NARROW).matches
    ? new MapViewport(400, 440, ZOOM_BUTTONS, INDOORS)
    : new MapViewport(800, 520, ZOOM_BUTTONS, INDOORS);

  private timer: ReturnType<typeof setTimeout> | undefined;
  private shown: number | undefined;

  private readonly points = computed(() =>
    this.floor()
      .points.filter((p) => p.state === 'done')
      .map((p) => ({ x: p.x, y: p.y, dBm: signalAt(p, this.filter()) })),
  );

  /** The colored parts of the rooms, in meters, which zooming leaves as they are. */
  private readonly patches = computed(() => {
    const { rooms } = this.floor();
    return rooms.flatMap((room) =>
      roomPatches(
        room,
        this.points().filter((p) => roomAt(rooms, p) === room),
      ),
    );
  });

  protected readonly drawnPatches = computed(() =>
    this.patches().map((p) => ({ ...this.box(p), level: p.level })),
  );

  protected readonly rooms = computed(() =>
    this.floor().rooms.map((r) => ({ ...this.box(r), name: r.name })),
  );

  protected readonly markers = computed(() =>
    this.floor().points.map((p) => {
      const dBm = signalAt(p, this.filter());
      return {
        id: p.id,
        ...this.map.at(asPlace(p)),
        level: p.state === 'done' && dBm !== null ? dBmLevel(dBm) : 'none',
        text: this.text(p, dBm),
      };
    }),
  );

  constructor() {
    effect(() => {
      const floor = this.floor();
      const corners = floor.rooms.flatMap((r) => [r, { x: r.x + r.width, y: r.y + r.length }]);
      this.map.show([...corners, ...floor.points].map(asPlace), floor.id !== this.shown);
      this.shown = floor.id;
    });
    inject(DestroyRef).onDestroy(() => this.cancel());
  }

  /** Forgets a tap once the user presses again, to zoom, move the map or pick a point. */
  protected cancel(): void {
    clearTimeout(this.timer);
  }

  private text(point: SurveyPoint, dBm: number | null): string {
    if (point.state === 'waiting') {
      return '…';
    }
    return point.state === 'failed' ? '!' : dBm === null ? '–' : `${dBm}`;
  }

  /** Where a rectangle of the floor is drawn. */
  private box(r: { x: number; y: number; width: number; length: number }) {
    const from = this.map.at(asPlace(r));
    const to = this.map.at(asPlace({ x: r.x + r.width, y: r.y + r.length }));
    return { x: from.x, y: from.y, width: to.x - from.x, height: to.y - from.y };
  }

  protected tap(event: MouseEvent): void {
    const box = (event.currentTarget as SVGSVGElement).getBoundingClientRect();
    this.cancel();
    if (event.detail > 1 || box.width === 0) {
      return;
    }
    const at = {
      x: ((event.clientX - box.left) * this.map.width) / box.width,
      y: ((event.clientY - box.top) * this.map.height) / box.height,
    };
    // Where it is now: the map may move before the time is over.
    const spot = this.spot(at);
    this.timer = setTimeout(() => this.emit(spot), DOUBLE_TAP_MS);
  }

  /** Adds a point in the middle of the map, which the arrow keys move. */
  protected enter(event: Event): void {
    if (event.target === event.currentTarget) {
      this.emit(this.spot({ x: this.map.width / 2, y: this.map.height / 2 }));
    }
  }

  private spot(at: Spot): Spot | undefined {
    const view = this.map.view();
    return view ? spotOnFloor(view, this.map.width, this.map.height, at) : undefined;
  }

  private emit(spot: Spot | undefined): void {
    if (spot) {
      this.tapped.emit(spot);
    }
  }
}
