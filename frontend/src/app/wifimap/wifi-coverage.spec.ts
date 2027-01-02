import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { WiFiHistory } from '../compare/wifi';
import { DeviceService } from '../devices/devices';
import { SurveyFloor, SurveyNetwork, SurveyPoint } from '../metrics/metrics';
import { DOUBLE_TAP_MS } from './coverage-map';
import { SURVEY_REFRESH_MS, WAITING_REFRESH_MS, WifiCoverage } from './wifi-coverage';

function heard(box: string, signalDBm: number, frequencyMHz: number, ssid = 'Den'): SurveyNetwork {
  return { id: `${box}${frequencyMHz}`, box, ssid, signalDBm, frequencyMHz };
}

function measured(id: number, x: number, networks: SurveyNetwork[]): SurveyPoint {
  return { id, x, y: 1, phone: 'pixel', time: 1000 + id, state: 'done', networks };
}

function floors(extra: SurveyPoint[] = []): SurveyFloor[] {
  return [
    {
      id: 7,
      name: 'Ground floor',
      rooms: [
        { name: 'Kitchen', x: 0, y: 0, width: 4, length: 3 },
        { name: 'Bath', x: 4, y: 0, width: 2, length: 3 },
      ],
      points: [
        measured(1, 1, [heard('one', -48, 5180), heard('two', -70, 2437)]),
        measured(2, 5, [
          heard('one', -79, 5180),
          heard('two', -64, 2437),
          heard('c', -40, 2412, 'Cafe'),
        ]),
        measured(3, 2, [heard('c', -55, 2412, 'Cafe')]),
        ...extra,
      ],
    },
  ];
}

const WAITING: SurveyPoint = { id: 9, x: 2, y: 2, phone: 'pixel', time: 2000, state: 'waiting' };

describe('the Wi-Fi coverage', () => {
  let fixture: ComponentFixture<WifiCoverage>;
  let http: HttpTestingController;
  let element: HTMLElement;

  beforeEach(() => {
    vi.useFakeTimers();
    TestBed.configureTestingModule({
      imports: [WifiCoverage],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    TestBed.inject(DeviceService).devices.set([
      { id: 'local', name: 'Hub' },
      { id: 'node', name: 'Attic router', kind: 'server' },
      { id: 'pixel', name: 'Pixel', kind: 'phone' },
    ]);
    fixture = TestBed.createComponent(WifiCoverage);
    element = fixture.nativeElement as HTMLElement;
    fixture.detectChanges();
    vi.advanceTimersByTime(0);
    const point = {
      time: 0,
      seen: 5,
      connected: 5,
      signalPercent: 90,
      minPercent: 90,
      maxPercent: 90,
    };
    const ap = {
      ssid: 'Den',
      firstSeen: 1,
      lastSeen: 2,
      seenBy: [{ device: 'local', points: [point] }],
    };
    http
      .expectOne((r) => r.url === '/api/wifi')
      .flush({
        from: 0,
        to: 1,
        stepSeconds: 3600,
        devices: [],
        accessPoints: [
          { ...ap, id: 'x', box: 'one' },
          { ...ap, id: 'y', box: 'two', firstSeen: 2 },
        ],
        routers: { two: 'node' },
      } satisfies WiFiHistory);
  });

  afterEach(() => {
    http.verify();
    vi.useRealTimers();
  });

  function reply(body = floors()): void {
    http.expectOne({ method: 'GET', url: '/api/wifi/survey' }).flush({ floors: body });
    fixture.detectChanges();
  }

  function values(): string[] {
    return [...element.querySelectorAll('g.point text')].map((t) => t.textContent!.trim());
  }

  function choose(index: number, value: string): void {
    const select = element.querySelectorAll<HTMLSelectElement>('.filters select')[index];
    select.value = value;
    select.dispatchEvent(new Event('change'));
    fixture.detectChanges();
  }

  /** Taps the floor at a share of the map's width and height. */
  function tap(x: number, y: number, clicks = 1): void {
    const svg = element.querySelector('svg.map-zoom')!;
    svg.getBoundingClientRect = () => ({ left: 0, top: 0, width: 800, height: 520 }) as DOMRect;
    for (let detail = 1; detail <= clicks; detail++) {
      svg.dispatchEvent(new MouseEvent('click', { clientX: x * 800, clientY: y * 520, detail }));
    }
    vi.advanceTimersByTime(DOUBLE_TAP_MS);
    fixture.detectChanges();
  }

  function button(text: string): HTMLButtonElement {
    const found = [...element.querySelectorAll<HTMLButtonElement>('button')].find((b) =>
      b.textContent?.includes(text),
    );
    expect(found, text).toBeTruthy();
    return found!;
  }

  function click(text: string): void {
    button(text).click();
    fixture.detectChanges();
  }

  it("shows the home network's strongest signal at each point, and the weakest room", () => {
    reply();
    expect(values()).toEqual(['-48', '-64', '–']);
    expect(element.querySelectorAll('.patch').length).toBeGreaterThan(0);
    expect(element.querySelector('.legend')?.textContent).toContain('-60 to -51 dBm');
    // Not heard at the point 3 in the kitchen.
    expect(element.querySelector('.weakest')?.textContent).toContain('Kitchen, not heard');
  });

  it('filters by network, band and router, a mesh told apart by box', () => {
    reply();
    const routers = element.querySelectorAll<HTMLSelectElement>('.filters select')[2];
    expect([...routers.options].map((o) => o.textContent?.trim())).toEqual([
      'Strongest signal',
      'Access point 1 · near Hub',
      'Attic router',
    ]);
    choose(2, 'two');
    expect(values()).toEqual(['-70', '-64', '–']);
    choose(1, '5');
    expect(values()).toEqual(['–', '–', '–']);
    choose(2, '');
    expect(values()).toEqual(['-48', '-79', '–']);
    choose(0, 'Cafe');
    // The café sends on no 5 GHz, so the band is dropped.
    expect(values()).toEqual(['–', '-40', '-55']);
  });

  it('adds a point where the user taps and shows it as waiting until its scan is there', () => {
    reply();
    tap(0.5, 0.5);
    const request = http.expectOne('/api/wifi/survey/floors/7/points');
    const body = request.request.body as { x: number; y: number; phone: string };
    expect(body.phone).toBe('pixel');
    expect(body.x).toBeCloseTo(3, 1);
    expect(body.y).toBeCloseTo(1.5, 1);
    request.flush({ id: 9 });
    reply(floors([WAITING]));
    vi.advanceTimersByTime(0);
    reply(floors([WAITING]));
    expect(values().at(-1)).toBe('…');
    expect(element.querySelector('.waiting')?.textContent).toContain('Stay where you are');

    // No second one meanwhile.
    tap(0.5, 0.5);
    expect(element.querySelector('.problem')?.textContent).toContain('still waits');

    vi.advanceTimersByTime(WAITING_REFRESH_MS);
    reply(floors([{ ...WAITING, state: 'done', networks: [heard('one', -52, 5180)] }]));
    expect(values().at(-1)).toBe('-52');
    expect(element.querySelector('section.picked')?.textContent).toContain('Kitchen · -52 dBm');
    vi.advanceTimersByTime(0);
    reply();
    vi.advanceTimersByTime(SURVEY_REFRESH_MS);
    reply();
  });

  it('adds none for a double click, outside the rooms or without a phone', () => {
    reply();
    tap(0.5, 0.5, 2);
    tap(0.01, 0.01);
    expect(element.querySelector('.problem')?.textContent).toContain('inside a room');
    TestBed.inject(DeviceService).devices.set([{ id: 'local', name: 'Hub' }]);
    tap(0.5, 0.5);
    expect(element.querySelector('.problem')?.textContent).toContain('no phone');
  });

  it('forgets a tap once the user presses again, as on the point beside it', () => {
    reply();
    const svg = element.querySelector('svg.map-zoom')!;
    svg.getBoundingClientRect = () => ({ left: 0, top: 0, width: 800, height: 520 }) as DOMRect;
    svg.dispatchEvent(new MouseEvent('click', { clientX: 400, clientY: 260, detail: 1 }));
    const point = element.querySelector('g.point')!;
    point.dispatchEvent(new Event('pointerdown', { bubbles: true }));
    point.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    vi.advanceTimersByTime(DOUBLE_TAP_MS);
    fixture.detectChanges();
    expect(element.querySelector('section.picked')?.textContent).toContain('Kitchen · -48 dBm');
  });

  it('reads the floors again when that fails after a change, and adds no point meanwhile', () => {
    reply();
    tap(0.5, 0.5);
    http.expectOne('/api/wifi/survey/floors/7/points').flush({ id: 9 });
    http.expectOne('/api/wifi/survey').error(new ProgressEvent('error'));
    tap(0.5, 0.5);
    expect(element.querySelector('.problem')?.textContent).toContain('Still saving');
    vi.advanceTimersByTime(WAITING_REFRESH_MS);
    reply(floors([WAITING]));
    expect(element.querySelector('.problem')).toBeNull();
    expect(values().at(-1)).toBe('…');
    vi.advanceTimersByTime(0);
    reply(floors([WAITING]));
  });

  it('shows a changed floor before the floors are read again, and edits it only then', () => {
    reply();
    click('Edit the rooms');
    const name = element.querySelector<HTMLInputElement>('form input')!;
    name.value = 'Attic';
    name.dispatchEvent(new Event('input'));
    fixture.detectChanges();
    element.querySelector('form')!.dispatchEvent(new Event('submit'));
    http.expectOne({ method: 'PUT', url: '/api/wifi/survey/floors/7' }).flush(null);
    fixture.detectChanges();
    expect(element.querySelector('.floors [aria-pressed=true]')?.textContent).toContain('Attic');
    expect(button('Edit the rooms').disabled).toBe(true);
    reply();
    expect(button('Edit the rooms').disabled).toBe(false);
  });

  it('asks about no other floor once the one to delete is gone', () => {
    const upper = { ...floors()[0], id: 8, name: 'Upper floor' };
    reply([...floors(), upper]);
    click('Upper floor');
    click('Delete the floor');
    expect(element.querySelector('.edit')?.textContent).toContain('Delete Upper floor');
    vi.advanceTimersByTime(SURVEY_REFRESH_MS);
    reply();
    expect(element.querySelector('.edit')?.textContent).not.toContain('Delete Ground floor');
  });

  it('leaves out an answer from before a change', () => {
    reply(floors([{ ...WAITING, state: 'failed' }]));
    vi.advanceTimersByTime(SURVEY_REFRESH_MS);
    const before = http.expectOne('/api/wifi/survey');
    element
      .querySelectorAll('g.point')[3]
      .dispatchEvent(new MouseEvent('click', { bubbles: true }));
    fixture.detectChanges();
    click('Delete the point');
    http.expectOne({ method: 'DELETE', url: '/api/wifi/survey/points/9' }).flush(null);
    reply();
    before.flush({ floors: floors([{ ...WAITING, state: 'failed' }]) });
    fixture.detectChanges();
    expect(values()).not.toContain('!');
    vi.advanceTimersByTime(SURVEY_REFRESH_MS);
    reply();
  });

  it('asks which phone is carried when there are several', () => {
    TestBed.inject(DeviceService).devices.update((d) => [
      ...d,
      { id: 'galaxy', name: 'Galaxy', kind: 'phone' },
    ]);
    reply();
    tap(0.5, 0.5);
    expect(element.querySelector('.problem')?.textContent).toContain('Pick the phone');
    choose(0, 'galaxy');
    tap(0.5, 0.5);
    const request = http.expectOne('/api/wifi/survey/floors/7/points');
    expect((request.request.body as { phone: string }).phone).toBe('galaxy');
    request.flush({ problem: 'request' }, { status: 400, statusText: 'Bad Request' });
    reply();
    expect(element.querySelector('.problem')?.textContent).toContain('The hub refused it');
  });

  it('deletes the picked point, and tells why one failed', () => {
    reply(floors([{ ...WAITING, state: 'failed' }]));
    expect(values().at(-1)).toBe('!');
    element
      .querySelectorAll('g.point')[3]
      .dispatchEvent(new MouseEvent('click', { bubbles: true }));
    fixture.detectChanges();
    expect(element.querySelector('section.picked')?.textContent).toContain(
      'No scan came within a minute',
    );
    click('Delete the point');
    http.expectOne({ method: 'DELETE', url: '/api/wifi/survey/points/9' }).flush(null);
    reply();
    expect(element.querySelector('section.picked')).toBeNull();
    // The tap on the point added none.
    vi.advanceTimersByTime(DOUBLE_TAP_MS);
  });

  it('adds a floor with its rooms, drawn as they are typed, and deletes it after asking', () => {
    reply([]);
    expect(element.textContent).toContain('No floor yet');
    click('Add a floor');
    const type = (index: number, value: string) => {
      const input = element.querySelectorAll<HTMLInputElement>('form input')[index];
      input.value = value;
      input.dispatchEvent(new Event('input'));
      fixture.detectChanges();
    };
    type(0, ' Upper floor ');
    type(1, 'Bedroom');
    type(2, '5.5');
    click('Add a room');
    type(6, 'Office');
    expect(element.querySelectorAll('.room').length).toBe(2);
    type(7, '');
    // An unfinished number, which the browser tells as none, is not written back.
    expect(element.querySelectorAll<HTMLInputElement>('form input')[1].value).toBe('Bedroom');
    expect(element.querySelectorAll('.room').length).toBe(1);
    type(7, '3');
    element.querySelector('form')!.dispatchEvent(new Event('submit'));
    const request = http.expectOne({ method: 'POST', url: '/api/wifi/survey/floors' });
    const rooms = [
      { name: 'Bedroom', x: 0, y: 0, width: 5.5, length: 4 },
      { name: 'Office', x: 5.5, y: 0, width: 3, length: 4 },
    ];
    expect(request.request.body).toEqual({ name: 'Upper floor', rooms });
    // Nothing is typed while it is saved, which the answer would throw away.
    fixture.detectChanges();
    const form = element.querySelector('fieldset')!;
    expect(form.disabled).toBe(true);
    request.error(new ProgressEvent('error'));
    // The hub may have it all the same.
    reply([]);
    expect(form.disabled).toBe(false);
    element.querySelector('form')!.dispatchEvent(new Event('submit'));
    http.expectOne({ method: 'POST', url: '/api/wifi/survey/floors' }).flush({ id: 8 });
    const added = { id: 8, name: 'Upper floor', rooms, points: [] };
    reply([...floors(), added]);
    expect(element.querySelector('.floors [aria-pressed=true]')?.textContent).toContain('Upper');

    click('Delete the floor');
    expect(element.querySelector('.edit')?.textContent).toContain('Delete Upper floor');
    click('Delete the floor');
    http.expectOne({ method: 'DELETE', url: '/api/wifi/survey/floors/8' }).flush(null);
    reply();
    expect(element.querySelector('.floors [aria-pressed=true]')?.textContent).toContain('Ground');
  });

  it('tells when it cannot be read', () => {
    http
      .expectOne('/api/wifi/survey')
      .flush({ problem: 'locationLocked' }, { status: 401, statusText: 'Unauthorized' });
    fixture.detectChanges();
    expect(element.textContent).toContain('Could not read the coverage map');
  });
});
