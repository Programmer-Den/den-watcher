import { SurveyFloor, SurveyPoint, SurveyRoom } from '../metrics/metrics';
import { EARTH_CIRCUMFERENCE, LatLon, Spot, TILE, View, ZoomRange } from '../map/map-view';
import { SignalLevel, wifiBand } from '../compare/wifi';

/** How far a measured point colors its room, in meters: further off, the signal is not known. */
export const REACH_METERS = 4;

/**
 * What a point that did not hear the network counts as between the points, in dBm: less than any
 * usable signal, so the color fades toward it instead of the spot looking covered.
 */
export const NOT_HEARD_DBM = -95;

/** How close a floor plan zooms: to a corner of a room, and opens on a flat as large as it fits. */
export const INDOORS: ZoomRange = { max: 27, fit: 25, step: 0.25 };

/** The least signal of each level, in dBm, the best first; weaker than the last is poor. */
export const LEVELS: { level: SignalLevel; from: number }[] = [
  { level: 'great', from: -50 },
  { level: 'good', from: -60 },
  { level: 'fair', from: -67 },
  { level: 'weak', from: -75 },
  { level: 'poor', from: -Infinity },
];

/** How good a signal in dBm is, for its color: in whole dBm, as the legend tells them. */
export function dBmLevel(dBm: number): SignalLevel {
  return LEVELS.find((l) => Math.round(dBm) >= l.from)!.level;
}

/** Whose signal the map shows: a network by name, in every band and of every router unless given. */
export interface CoverageFilter {
  ssid: string;
  band?: 2.4 | 5 | 6;
  box?: string;
}

/** The strongest signal of the network at a measured point, in dBm, or null where it was not heard. */
export function signalAt(point: SurveyPoint, filter: CoverageFilter): number | null {
  const signals = (point.networks ?? [])
    .filter(
      (n) =>
        n.ssid === filter.ssid &&
        (!filter.band || wifiBand(n.frequencyMHz ?? 0) === filter.band) &&
        (!filter.box || n.box === filter.box),
    )
    .map((n) => n.signalDBm);
  return signals.length > 0 ? Math.max(...signals) : null;
}

/** The names of the networks heard at the points, the one heard at the most points first. */
export function heardNetworks(points: SurveyPoint[]): string[] {
  const heard = new Map<string, number>();
  for (const point of points) {
    for (const ssid of new Set((point.networks ?? []).flatMap((n) => (n.ssid ? [n.ssid] : [])))) {
      heard.set(ssid, (heard.get(ssid) ?? 0) + 1);
    }
  }
  return [...heard].sort(([a, x], [b, y]) => y - x || a.localeCompare(b)).map(([ssid]) => ssid);
}

/** The room a spot of the floor is in, the first where they overlap. */
export function roomAt(rooms: SurveyRoom[], spot: Spot): SurveyRoom | undefined {
  return rooms.find(
    (r) => spot.x >= r.x && spot.x <= r.x + r.width && spot.y >= r.y && spot.y <= r.y + r.length,
  );
}

/** A measured point, with the signal of the picked network there. */
export interface Measured extends Spot {
  dBm: number | null;
}

/**
 * The signal at a spot from the points measured in its room: each counts by one over its distance
 * squared, and none further than REACH_METERS. Null where none is that close.
 */
export function signalBetween(points: Measured[], x: number, y: number): number | null {
  let sum = 0;
  let weights = 0;
  for (const p of points) {
    const dBm = p.dBm ?? NOT_HEARD_DBM;
    const distance = Math.hypot(p.x - x, p.y - y);
    if (distance > REACH_METERS) {
      continue;
    }
    if (distance === 0) {
      return dBm;
    }
    sum += dBm / distance ** 2;
    weights += 1 / distance ** 2;
  }
  return weights > 0 ? sum / weights : null;
}

/** A part of a room with one color, in meters on the floor. */
export interface Patch extends Spot {
  width: number;
  length: number;
  level: SignalLevel;
}

/** The smallest square a room is colored in, in meters, and the most of them along one side. */
const SQUARE_METERS = 0.25;
const MOST_SQUARES = 48;

/**
 * The colors of a room from the points measured in it alone, as a wall changes the signal at once:
 * in squares, those of one color next to each other in a row as one.
 */
export function roomPatches(room: SurveyRoom, points: Measured[]): Patch[] {
  const columns = Math.min(MOST_SQUARES, Math.ceil(room.width / SQUARE_METERS));
  const rows = Math.min(MOST_SQUARES, Math.ceil(room.length / SQUARE_METERS));
  const width = room.width / columns;
  const length = room.length / rows;
  const patches: Patch[] = [];
  for (let row = 0; row < rows; row++) {
    const y = room.y + row * length;
    let last: Patch | undefined;
    for (let column = 0; column < columns; column++) {
      const x = room.x + column * width;
      const dBm = signalBetween(points, x + width / 2, y + length / 2);
      if (dBm === null) {
        last = undefined;
        continue;
      }
      const level = dBmLevel(dBm);
      if (last?.level === level) {
        last.width += width;
      } else {
        last = { x, y, width, length, level };
        patches.push(last);
      }
    }
  }
  return patches;
}

/**
 * The room with the weakest measured signal of the network and that signal, null where it was not
 * heard; undefined until two rooms were measured, as one alone is not weaker than another.
 */
export function weakestRoom(
  floor: SurveyFloor,
  filter: CoverageFilter,
): { room: SurveyRoom; dBm: number | null } | undefined {
  const weakest = new Map<SurveyRoom, number | null>();
  for (const point of floor.points) {
    const room = roomAt(floor.rooms, point);
    if (point.state !== 'done' || !room) {
      continue;
    }
    const dBm = signalAt(point, filter);
    const before = weakest.get(room);
    if (before === undefined || (before ?? -Infinity) > (dBm ?? -Infinity)) {
      weakest.set(room, dBm);
    }
  }
  if (weakest.size < 2) {
    return undefined;
  }
  const [room, dBm] = [...weakest].reduce((a, b) =>
    (b[1] ?? -Infinity) < (a[1] ?? -Infinity) ? b : a,
  );
  return { room, dBm };
}

/**
 * A spot of a floor as a place on the map, which so zooms and moves as the others do: in meters
 * from where the equator and the prime meridian meet, where the map is not distorted.
 */
export function asPlace(spot: Spot): LatLon {
  const degrees = 360 / EARTH_CIRCUMFERENCE;
  return { lat: -spot.y * degrees, lon: spot.x * degrees };
}

/** The spot of the floor drawn at a spot of a map of width by height units, in whole centimeters. */
export function spotOnFloor(view: View, width: number, height: number, at: Spot): Spot {
  const meters = (middle: number, off: number) =>
    Math.round(((middle - TILE / 2 + off / 2 ** view.zoom) * EARTH_CIRCUMFERENCE * 100) / TILE) /
    100;
  return { x: meters(view.x, at.x - width / 2), y: meters(view.y, at.y - height / 2) };
}
