import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { DeviceService } from '../devices/devices';
import { DeviceWay, DeviceWayPoint } from '../metrics/metrics';
import { DeviceWayCard, wayLines } from './device-way';
import { BREAK_SECONDS } from './town';

const MINUTE = 60;

function byPhone(minute: number, north: number): DeviceWayPoint {
  return {
    time: minute * MINUTE,
    by: 'phone',
    lat: 53.55 + north / 100,
    lon: 10,
    meters: 15,
    phone: 'pixel',
    alike: 85,
    known: 4,
  };
}

function byWifi(minute: number, north: number): DeviceWayPoint {
  return {
    time: minute * MINUTE,
    by: 'wifi',
    lat: 53.55 + north / 100,
    lon: 10,
    meters: 40,
    known: 3,
  };
}

/** At home by the phone, a scan that placed nothing, and then at a café by the Wi-Fi around town. */
function way(): DeviceWay {
  return {
    from: 0,
    to: 60 * MINUTE,
    points: [
      byPhone(0, 0),
      byPhone(5, 0),
      { time: 10 * MINUTE, known: 0 },
      byWifi(15, 1),
      byWifi(20, 1),
    ],
  };
}

describe('the lines of the way', () => {
  it('breaks where a scan placed nothing or the laptop slept', () => {
    expect(wayLines(way().points)).toEqual([
      [0, 1],
      [3, 4],
    ]);
    const slept = byWifi(5 + BREAK_SECONDS / MINUTE + 1, 1);
    expect(wayLines([byPhone(0, 0), byPhone(5, 0), slept])).toEqual([[0, 1], [2]]);
    expect(wayLines([])).toEqual([]);
  });
});

describe('DeviceWayCard', () => {
  let fixture: ComponentFixture<DeviceWayCard>;
  let http: HttpTestingController;

  beforeEach(() => {
    vi.useFakeTimers();
    TestBed.configureTestingModule({
      imports: [DeviceWayCard],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    const devices = TestBed.inject(DeviceService);
    devices.devices.set([
      { id: 'local', name: 'Hub' },
      { id: 'pixel', name: 'Pixel', kind: 'phone' },
      { id: 'laptop', name: 'Laptop', kind: 'pc' },
    ]);
    devices.selectedId.set('laptop');
    fixture = TestBed.createComponent(DeviceWayCard);
    fixture.detectChanges();
    vi.advanceTimersByTime(0);
  });

  afterEach(() => {
    http.verify();
    vi.useRealTimers();
  });

  function answer(body: DeviceWay | null): void {
    const request = http.expectOne((r) => r.url === '/api/device/way');
    expect(request.request.params.get('device')).toBe('laptop');
    if (body) {
      request.flush(body);
    } else {
      request.flush('not found', { status: 404, statusText: 'Not Found' });
    }
    fixture.detectChanges();
  }

  it('draws the way, each point by how it was placed, and counts them', () => {
    answer(way());
    const text = fixture.nativeElement.textContent as string;
    expect(text).toContain('Location by Wi-Fi');
    expect(text).toContain('2 by a phone nearby');
    expect(text).toContain('2 by Wi-Fi around town');
    expect(text).toContain('1 not placed');
    expect(fixture.nativeElement.querySelectorAll('polyline.line').length).toBe(2);
    // One dot for the two scans at home, and one for the two at the café, each the newer.
    expect(fixture.nativeElement.querySelectorAll('circle.dot').length).toBe(2);
    expect(fixture.nativeElement.querySelectorAll('circle.dot.phone').length).toBe(1);
    expect(fixture.nativeElement.querySelectorAll('circle.dot.latest').length).toBe(1);
  });

  it('tells how a point picked on the map was placed', () => {
    answer(way());
    const hits = fixture.nativeElement.querySelectorAll('circle.hit');
    hits[0].dispatchEvent(new Event('click'));
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).toContain(
      "At Pixel's position, which heard 85 % the same Wi-Fi · ± 15 m",
    );
    // The next skips the scan that placed nothing.
    const next = fixture.nativeElement.querySelectorAll('.step')[1] as HTMLButtonElement;
    next.click();
    fixture.detectChanges();
    next.click();
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).toContain(
      'By 3 access points placed around town · ± 40 m',
    );
  });

  it('tells how a laptop is placed when no scan of the range was', () => {
    answer({ from: 0, to: MINUTE, points: [{ time: 0, known: 0 }] });
    expect(fixture.nativeElement.textContent).toContain('Not placed in this range');
    expect(fixture.nativeElement.querySelector('svg')).toBeNull();
  });

  it('is left out for a device without scans, or a hub without the way', () => {
    answer({ from: 0, to: MINUTE, points: [] });
    expect(fixture.nativeElement.querySelector('section')).toBeNull();
    TestBed.inject(DeviceService).selectedId.set('pixel');
    fixture.detectChanges();
    vi.advanceTimersByTime(0);
    const request = http.expectOne((r) => r.url === '/api/device/way');
    request.flush('not found', { status: 404, statusText: 'Not Found' });
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('section')).toBeNull();
  });
});
