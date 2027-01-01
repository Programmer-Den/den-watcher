import { SurveyFloor, SurveyNetwork, SurveyPoint, SurveyRoom } from '../app/metrics/metrics';
import { roomAt } from '../app/wifimap/coverage';

const PHONE = 'android-phone';

/** How long the demo's phone takes for a scan after a tap, in seconds. */
const SCAN_SECONDS = 4;

/** Den's radios, as in wifi.ts, and where each router stands: on which floor, and there in meters. */
const RADIOS = [
  { id: 'a1c4e2f00b51', box: '5d0e1f2a3b4c', mhz: 5180, floor: 1, x: 2, y: 1 },
  { id: 'a1c4e2f00b50', box: '5d0e1f2a3b4c', mhz: 2437, floor: 1, x: 2, y: 1 },
  { id: 'b7e09c3d11a0', box: '6e1f2a3b4c5d', mhz: 5500, floor: 2, x: 7.5, y: 6 },
];

const room = (name: string, x: number, y: number, width: number, length: number): SurveyRoom => ({
  name,
  x,
  y,
  width,
  length,
});

/** The demo's house, and the spots its phone was carried to. */
const HOUSE = [
  {
    id: 1,
    name: 'Ground floor',
    rooms: [
      room('Living room', 0, 0, 5.5, 4.5),
      room('Kitchen', 5.5, 0, 4, 4.5),
      room('Hall', 0, 4.5, 6, 1.8),
      room('Bathroom', 6, 4.5, 3.5, 3.5),
      room('Storage', 0, 6.3, 6, 1.7),
    ],
    spots: [
      [1.2, 1.2],
      [4.4, 1],
      [2.6, 3.6],
      [6.8, 1],
      [8.4, 3.4],
      [1.4, 5.4],
      [4.8, 5.4],
      [7.8, 6.6],
      [1.2, 7.2],
    ],
  },
  {
    id: 2,
    name: 'Upper floor',
    rooms: [
      room('Bedroom', 0, 0, 4.5, 4),
      room('Office', 4.5, 0, 5, 4),
      room('Landing', 0, 4, 9.5, 1.6),
      room('Children', 4.5, 5.6, 5, 2.4),
    ],
    spots: [
      [1.2, 1.2],
      [3.4, 2.8],
      [6, 2],
      [8.6, 1],
      [2, 4.8],
      [7, 4.8],
      [6, 6.8],
    ],
  },
];

/**
 * What the phone hears at a spot: weaker with the distance, through each wall and the ceiling, and
 * on 5 GHz; nothing once it is too weak.
 */
function networks(floor: number, rooms: SurveyRoom[], x: number, y: number): SurveyNetwork[] {
  return RADIOS.flatMap((r) => {
    const same = r.floor === floor;
    const wall = same && roomAt(rooms, r) === roomAt(rooms, { x, y }) ? 0 : 8;
    const meters = Math.max(1, Math.hypot(r.x - x, r.y - y));
    const signalDBm = Math.round(
      -38 - 30 * Math.log10(meters) - wall - (same ? 0 : 9) - (r.mhz > 5000 ? 5 : 0),
    );
    return signalDBm < -88
      ? []
      : [{ id: r.id, box: r.box, ssid: 'Den', signalDBm, frequencyMHz: r.mhz }];
  });
}

/** The floors and points of the demo's coverage map, which a visitor changes for the visit. */
export class DemoSurvey {
  private next = 100;
  private floors: SurveyFloor[] = HOUSE.map(({ spots, ...floor }) => ({
    ...floor,
    points: spots.map(([x, y], i) => this.measured(floor.id, floor.rooms, x, y, i)),
  }));

  private measured(
    floor: number,
    rooms: SurveyRoom[],
    x: number,
    y: number,
    index: number,
  ): SurveyPoint {
    // Yesterday, one point a minute.
    const time = Math.floor(Date.now() / 1000) - 86400 + (floor * 20 + index) * 60;
    return {
      id: this.next++,
      x,
      y,
      phone: PHONE,
      time,
      state: 'done',
      scanTime: time + 12,
      networks: networks(floor, rooms, x, y),
    };
  }

  /** What GET /api/wifi/survey answers at now, in Unix seconds. */
  read(now: number): { floors: SurveyFloor[] } {
    for (const floor of this.floors) {
      floor.points = floor.points.map((p) =>
        p.state === 'waiting' && now >= p.time + SCAN_SECONDS
          ? {
              ...p,
              state: 'done',
              scanTime: p.time + SCAN_SECONDS,
              networks: networks(floor.id, floor.rooms, p.x, p.y),
            }
          : p,
      );
    }
    return { floors: this.floors.map((f) => ({ ...f })) };
  }

  /** Makes a change as the hub does, and returns its answer, or undefined when there is no such. */
  change(
    method: string,
    path: string,
    body: unknown,
    now: number,
  ): { id: number } | null | undefined {
    const [, kind, item, points] = /^\/(floors|points)(?:\/(\d+)(\/points)?)?$/.exec(path) ?? [];
    const id = Number(item);
    const given = body as { name: string; rooms: SurveyRoom[] } & {
      x: number;
      y: number;
      phone: string;
    };
    const floor = this.floors.find((f) => f.id === id);
    if (kind === 'floors' && !item && method === 'POST') {
      const added = { id: this.next++, name: given.name, rooms: given.rooms, points: [] };
      this.floors.push(added);
      return { id: added.id };
    }
    if (kind === 'points' && method === 'DELETE') {
      this.floors.forEach((f) => (f.points = f.points.filter((p) => p.id !== id)));
      return null;
    }
    if (kind !== 'floors' || !floor) {
      return undefined;
    }
    if (points && method === 'POST') {
      const { x, y, phone } = given;
      const added: SurveyPoint = {
        id: this.next++,
        x,
        y,
        phone,
        time: Math.floor(now),
        state: 'waiting',
      };
      floor.points = [...floor.points, added];
      return { id: added.id };
    }
    if (method === 'PUT') {
      Object.assign(floor, { name: given.name, rooms: given.rooms });
      return null;
    }
    if (method === 'DELETE') {
      this.floors = this.floors.filter((f) => f !== floor);
      return null;
    }
    return undefined;
  }
}
