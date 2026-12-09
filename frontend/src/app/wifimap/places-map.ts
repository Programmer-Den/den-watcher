import { Component, computed, inject, input, output, signal } from '@angular/core';

import { I18n } from '../i18n/i18n';
import { SignalLevel } from '../compare/wifi';
import { WiFiPosition } from '../metrics/metrics';
import { MapFrame } from '../map/map-frame';
import { MapViewport } from '../map/map-view';
import { MapZoom } from '../map/map-zoom';
import { Cluster, clusters } from './places';

/** The size of the map, in its units, which it is drawn at and scaled from to fit the page. */
export const MAP_WIDTH = 800;
export const MAP_HEIGHT = 520;

/** How tall a name on the map is, in map units, with its halo. */
const NAME_HEIGHT = 16;

/** About how wide a name on the map is, in map units: its 13 px letters are about 7.5 wide. */
function nameWidth(text: string): number {
  return text.length * 7.5 + 4;
}

/** How many zoom levels a click on a numbered circle zooms in, so its places come apart. */
const CLUSTER_ZOOM = 2;

/**
 * The places on an OpenStreetMap map: the named ones with their names, the others as circles, the
 * places close together on the screen as one numbered circle until the map is zoomed in, and lines
 * from the picked one to the places that heard some of the same access points.
 */
@Component({
  selector: 'app-places-map',
  imports: [MapFrame, MapZoom],
  templateUrl: './places-map.html',
  styleUrl: './places-map.css',
})
export class PlacesMap {
  readonly map = input.required<MapViewport>();
  readonly places = input.required<WiFiPosition[]>();
  readonly labels = input.required<string[]>();
  /** The index of the picked place, or -1. */
  readonly selected = input.required<number>();
  /**
   * How well a network was heard at each place, by index, null where it was not: the map then
   * colours each place by it and draws every place on its own.
   */
  readonly levels = input<(SignalLevel | null)[] | null>(null);
  /** The index of a place the user picked on the map. */
  readonly pick = output<number>();

  protected readonly i18n = inject(I18n);
  protected readonly failedTiles = signal<ReadonlySet<string>>(new Set());

  /** Where each place is drawn, in map units; empty while the map has no view. */
  protected readonly spots = computed(() => {
    const map = this.map();
    return map.view() ? this.places().map((p) => map.at(p)) : [];
  });

  /**
   * What the map draws, in the order it is drawn, the last on top: the numbered circles and the
   * other places, then the named ones, then the picked one.
   */
  protected readonly drawn = computed(() => {
    const places = this.places();
    const picked = this.selected();
    const levels = this.levels();
    const alone = new Set(places.flatMap((p, i) => (levels || p.name || i === picked ? [i] : [])));
    // The places with the most scans first, which the numbered circles are drawn at.
    const order = places.map((_, i) => i);
    return clusters(this.spots(), order, alone).sort(
      (a, b) => this.layer(a, alone, picked) - this.layer(b, alone, picked),
    );
  });

  /**
   * The names drawn beside the named places and the picked one, over every circle. A name that
   * would cover one already placed is left out, the picked place's placed first; its circle still
   * tells it on hovering, and zooming in brings the places apart.
   */
  protected readonly names = computed(() => {
    const places = this.places();
    const labels = this.labels();
    const gap = this.levels() ? 11 : 12;
    const placed: { place: number; x: number; y: number; text: string; width: number }[] = [];
    // The last drawn, the picked one, first.
    for (const c of [...this.drawn()].reverse()) {
      const place = c.places[0];
      if (c.places.length > 1 || !(places[place].name || place === this.selected())) {
        continue;
      }
      const name = {
        place,
        x: c.x + gap,
        y: c.y,
        text: labels[place],
        width: nameWidth(labels[place]),
      };
      const covers = placed.some(
        (o) =>
          Math.abs(o.y - name.y) < NAME_HEIGHT &&
          name.x < o.x + o.width &&
          o.x < name.x + name.width,
      );
      if (!covers) {
        placed.push(name);
      }
    }
    return placed.reverse();
  });

  private layer(c: Cluster, alone: ReadonlySet<number>, picked: number): number {
    const first = c.places[0];
    const levels = this.levels();
    if (levels) {
      // The places that heard the network over those that did not.
      return first === picked ? 2 : levels[first] ? 1 : 0;
    }
    return first === picked ? 2 : alone.has(first) ? 1 : 0;
  }

  /**
   * The text shown on hovering a circle. SVG's title holds only text, so Angular's @if is not
   * parsed in it and the choice is made here.
   */
  protected tip(c: Cluster): string {
    return c.places.length > 1
      ? this.i18n.t('wifiMap.together', { count: c.places.length })
      : this.labels()[c.places[0]];
  }

  /** A click on a numbered circle zooms in on it; on a place, picks it. */
  protected open(c: Cluster): void {
    const map = this.map();
    if (c.places.length > 1 && map.canZoomIn()) {
      map.zoom(CLUSTER_ZOOM, c);
    } else {
      this.pick.emit(c.places[0]);
    }
  }

  protected tileFailed(href: string): void {
    this.failedTiles.update((failed) => new Set([...failed, href]));
  }
}
