import { spotAt, MapViewport } from '../map/map-view';
import { SurveyFloor, SurveyNetwork, SurveyPoint, SurveyRoom } from '../metrics/metrics';
import {
  INDOORS,
  NOT_HEARD_DBM,
  REACH_METERS,
  asPlace,
  dBmLevel,
  heardNetworks,
  roomAt,
  roomPatches,
  signalAt,
  signalBetween,
  spotOnFloor,
  weakestRoom,
} from './coverage';

const ROOM: SurveyRoom = { name: 'Kitchen', x: 0, y: 0, width: 4, length: 3 };

function heard(signalDBm: number, extra: Partial<SurveyNetwork> = {}): SurveyNetwork {
  return { id: 'a', box: 'one', ssid: 'Den', signalDBm, frequencyMHz: 5180, ...extra };
}

function point(x: number, y: number, networks?: SurveyNetwork[]): SurveyPoint {
  return { id: 1, x, y, phone: 'pixel', time: 0, state: networks ? 'done' : 'waiting', networks };
}

describe('the signal at a point', () => {
  const at = point(1, 1, [
    heard(-60),
    heard(-48, { box: 'two', frequencyMHz: 2437 }),
    heard(-30, { ssid: 'Cafe', box: 'three' }),
    heard(-20, { ssid: undefined, box: 'four' }),
  ]);

  it('is the strongest of the network, in the picked band and of the picked router', () => {
    expect(signalAt(at, { ssid: 'Den' })).toBe(-48);
    expect(signalAt(at, { ssid: 'Den', band: 5 })).toBe(-60);
    expect(signalAt(at, { ssid: 'Den', box: 'one' })).toBe(-60);
    expect(signalAt(at, { ssid: 'Den', band: 2.4, box: 'one' })).toBeNull();
    expect(signalAt(at, { ssid: 'Den', band: 6 })).toBeNull();
    expect(signalAt(point(1, 1), { ssid: 'Den' })).toBeNull();
  });

  it('has a level at each threshold', () => {
    expect([-50, -51, -60, -67, -75, -76].map(dBmLevel)).toEqual([
      'great',
      'good',
      'good',
      'fair',
      'weak',
      'poor',
    ]);
  });

  it('lists the named networks, the one heard at the most points first', () => {
    expect(heardNetworks([at, point(2, 2, [heard(-70)])])).toEqual(['Den', 'Cafe']);
  });
});

describe('the signal between the points', () => {
  it('is the measured one at a point and between them in between, closer to the nearer', () => {
    const points = [
      { x: 0, y: 0, dBm: -40 },
      { x: 4, y: 0, dBm: -80 },
    ];
    expect(signalBetween(points, 0, 0)).toBe(-40);
    expect(signalBetween(points, 2, 0)).toBeCloseTo(-60);
    expect(signalBetween(points, 1, 0)).toBeCloseTo(-44);
  });

  it('is unknown far from every point', () => {
    const points = [{ x: 0, y: 0, dBm: -40 }];
    expect(signalBetween(points, REACH_METERS, 0)).toBe(-40);
    expect(signalBetween(points, REACH_METERS + 0.01, 0)).toBeNull();
    expect(signalBetween([], 0, 0)).toBeNull();
  });

  it('falls toward a point that did not hear the network', () => {
    expect(signalBetween([{ x: 0, y: 0, dBm: null }], 1, 0)).toBe(NOT_HEARD_DBM);
  });
});

describe('the colors of a room', () => {
  it('are one around a single point at a threshold', () => {
    const levels = roomPatches(ROOM, [{ x: 1.3, y: 1.1, dBm: -60 }]).map((p) => p.level);
    expect(new Set(levels)).toEqual(new Set(['good']));
  });

  it('fill it where a point is near, and no further', () => {
    const patches = roomPatches(ROOM, [{ x: 2, y: 1.5, dBm: -45 }]);
    expect(patches.length).toBe(12);
    expect(patches[0]).toEqual({ x: 0, y: 0, width: 4, length: 0.25, level: 'great' });
    expect(roomPatches(ROOM, [])).toEqual([]);

    const hall = { ...ROOM, width: 20 };
    const right = Math.max(
      ...roomPatches(hall, [{ x: 0, y: 1.5, dBm: -45 }]).map((p) => p.x + p.width),
    );
    expect(right).toBeGreaterThan(REACH_METERS - 1);
    expect(right).toBeLessThan(REACH_METERS + 1);
  });

  it('stay few for the largest room', () => {
    const points = [...Array(100).keys()].map((i) => ({ x: i, y: i, dBm: -40 - (i % 50) }));
    const patches = roomPatches({ ...ROOM, width: 100, length: 100 }, points);
    expect(patches.length).toBeLessThan(48 * 48);
  });
});

describe('the rooms', () => {
  const bath: SurveyRoom = { name: 'Bath', x: 4, y: 0, width: 2, length: 3 };
  const floor = (points: SurveyPoint[]): SurveyFloor => ({
    id: 1,
    name: 'Ground floor',
    rooms: [ROOM, bath],
    points,
  });

  it('hold the spots inside, the first one a shared wall', () => {
    expect(roomAt([ROOM, bath], { x: 4, y: 1 })).toBe(ROOM);
    expect(roomAt([ROOM, bath], { x: 5, y: 1 })).toBe(bath);
    expect(roomAt([ROOM, bath], { x: 5, y: 4 })).toBeUndefined();
  });

  it('tell the one with the weakest measured signal, once two were measured', () => {
    const kitchen = [point(1, 1, [heard(-50)]), point(2, 1, [heard(-58)])];
    expect(weakestRoom(floor(kitchen), { ssid: 'Den' })).toBeUndefined();
    expect(weakestRoom(floor([...kitchen, point(5, 1)]), { ssid: 'Den' })).toBeUndefined();
    const both = floor([...kitchen, point(5, 1, [heard(-71)]), point(9, 9, [heard(-90)])]);
    expect(weakestRoom(both, { ssid: 'Den' })).toEqual({ room: bath, dBm: -71 });
    // Not heard at all is weaker than any signal.
    const gone = floor([...kitchen, point(1, 2, []), point(5, 1, [heard(-71)])]);
    expect(weakestRoom(gone, { ssid: 'Den' })).toEqual({ room: ROOM, dBm: null });
  });
});

describe('a spot of the floor on the map', () => {
  it('is found again from where it is drawn, to the centimeter', () => {
    const map = new MapViewport(800, 520, 32, INDOORS);
    map.show([asPlace({ x: -3, y: -2 }), asPlace({ x: 9, y: 8 })], true);
    map.zoom(1.3, { x: 100, y: 50 });
    const view = map.view()!;
    for (const spot of [
      { x: 1.25, y: 7.5 },
      { x: -2.9, y: 0.01 },
    ]) {
      const at = spotAt(view, 800, 520, asPlace(spot));
      const back = spotOnFloor(view, 800, 520, at);
      expect(back.x).toBeCloseTo(spot.x, 1);
      expect(back.y).toBeCloseTo(spot.y, 1);
    }
  });
});
