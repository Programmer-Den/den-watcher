import { DeviceWay, DeviceWayPoint } from '../app/metrics/metrics';
import { drift } from './fleet';
import { DEMO_PHONE } from './phone-usage';
import { PLACES, demoPhoneRoute } from './phone-route';

/** The laptop of the demo whose Wi-Fi add-on the hub places it by. */
export const DEMO_WAY_DEVICE = 'windows-laptop';

/** The places a phone nearby places the laptop at: home and the office, where the phone is too. */
const BY_PHONE = new Set(['Den', 'Office']);

/** The nearest of the demo's places to a point, by its name. */
function placeOf(lat: number, lon: number): string {
  let best = 'Den';
  let bestDistance = Infinity;
  for (const [name, p] of Object.entries(PLACES)) {
    const d = (p.lat - lat) ** 2 + (p.lon - lon) ** 2;
    if (d < bestDistance) {
      best = name;
      bestDistance = d;
    }
  }
  return best;
}

/**
 * What GET /api/device/way answers in the demo for the laptop, from `from` to `to` in Unix seconds:
 * the laptop goes along with the phone and scans where the phone stays, not on the way between.
 * At home and at the office the phone nearby places it; at the cafés the access points placed around
 * town do, and now and then a scan there hears none of them, which leaves a gap.
 */
export function demoDeviceWay(from: number, to: number): DeviceWay {
  const points: DeviceWayPoint[] = [];
  for (const p of demoPhoneRoute(from, to).points) {
    // Only where the phone stays, which keeps a point every quarter of an hour.
    if (p.accuracy !== 15) {
      continue;
    }
    const place = placeOf(p.lat, p.lon);
    if (BY_PHONE.has(place)) {
      points.push({
        time: p.time + 60,
        by: 'phone',
        lat: p.lat,
        lon: p.lon,
        meters: p.accuracy,
        phone: DEMO_PHONE,
        alike: Math.round(82 + 12 * drift(p.time, 3600, 520)),
        known: 6,
      });
    } else if (drift(p.time, 1800, 530) > 0.6) {
      points.push({ time: p.time + 60, known: 0 });
    } else {
      points.push({
        time: p.time + 60,
        by: 'wifi',
        lat: Math.round((p.lat + 0.0004 * drift(p.time, 900, 540)) * 1e6) / 1e6,
        lon: Math.round((p.lon + 0.0006 * drift(p.time, 900, 550)) * 1e6) / 1e6,
        meters: Math.round(35 + 20 * Math.abs(drift(p.time, 900, 560))),
        known: 3,
      });
    }
  }
  return { from, to, points: points.filter((p) => p.time >= from && p.time < to) };
}
