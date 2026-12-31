import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { Device, DeviceService, LOCAL_DEVICE } from '../devices/devices';
import { I18n } from '../i18n/i18n';
import { ENERGY_SECONDS } from '../energy/month-costs';
import { Home, problemsOf } from './home';

const DEVICES: Device[] = [
  LOCAL_DEVICE,
  {
    id: 'nas',
    name: 'NAS',
    address: '192.168.1.20:9393',
    kind: 'server',
    alerts: [
      {
        id: 1,
        device: 'nas',
        deviceName: 'NAS',
        kind: 'disk',
        subject: '/srv',
        level: 'alert',
        value: 96,
        started: '2026-10-24T06:00:00Z',
      },
    ],
  },
  { id: 'pi', name: 'Garage Pi', address: '192.168.1.30:9393', kind: 'server', unreachable: true },
  { id: 'laptop', name: 'Laptop', address: '192.168.1.40:9393', kind: 'pc', unreachable: true },
  { id: 'cam', name: 'Camera', address: '192.168.1.50:80', kind: 'server', checked: true },
];

describe('problemsOf', () => {
  it('lists alerts and servers that do not answer, but not a switched-off PC', () => {
    const problems = problemsOf(DEVICES, TestBed.inject(I18n));
    expect(problems.map((p) => [p.device.id, p.level, p.text])).toEqual([
      ['nas', 'alert', 'Disk /srv is 96 % full'],
      ['pi', 'alert', 'Not reachable'],
    ]);
  });

  it('lists a router the hub cannot log in to as a warning, not as one that does not answer', () => {
    const router = { id: 'router', name: 'Router', router: true, loginRefused: true };
    const problems = problemsOf([router], TestBed.inject(I18n));
    expect(problems.map((p) => [p.level, p.text])).toEqual([['warning', 'The hub cannot log in']]);
  });

  it('lists a device that waits for its pairing code as a warning, after the alerts', () => {
    const problems = problemsOf(
      [{ ...DEVICES[2], unreachable: false, pairing: 'needed' }, DEVICES[1]],
      TestBed.inject(I18n),
    );
    expect(problems.map((p) => [p.device.id, p.level])).toEqual([
      ['nas', 'alert'],
      ['pi', 'warning'],
    ]);
  });
});

describe('Home', () => {
  it('tells how the devices are and shows a device when its tile is clicked', () => {
    TestBed.configureTestingModule({
      imports: [Home],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    const devices = TestBed.inject(DeviceService);
    devices.devices.set(DEVICES);
    devices.goHome();
    const fixture = TestBed.createComponent(Home);
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;

    expect(element.querySelector('.headline')!.textContent!.trim()).toBe('2 devices need a look');
    expect(element.querySelector('.status')!.classList).toContain('alert');
    expect(element.querySelector('.status p:last-child')!.textContent).toContain('2 are fine');
    expect(element.querySelector('.status p:last-child')!.textContent).toContain('1 not in use');
    expect(element.querySelectorAll('.problems li').length).toBe(2);
    expect([...element.querySelectorAll('section h3')].map((h) => h.textContent)).toEqual([
      'Servers and IoT',
      'PCs and laptops',
    ]);
    expect(element.textContent).toContain('Answers; only checked whether it does');

    const nas = [...element.querySelectorAll<HTMLButtonElement>('.tiles button')].find((b) =>
      b.textContent!.includes('NAS'),
    )!;
    expect(nas.classList).toContain('alert');
    nas.click();
    expect(devices.home()).toBe(false);
    expect(devices.selectedId()).toBe('nas');

    TestBed.inject(HttpTestingController).match(() => true);
  });

  it('shows what the energy of each device costs a month once a price is set', () => {
    vi.useFakeTimers();
    TestBed.configureTestingModule({
      imports: [Home],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    const http = TestBed.inject(HttpTestingController);
    TestBed.inject(DeviceService).devices.set([DEVICES[1], DEVICES[4]]);
    const fixture = TestBed.createComponent(Home);
    fixture.detectChanges();
    http.expectOne('/api/energy-price').flush({ perKwh: 0.5, currency: 'EUR' });
    TestBed.tick();
    vi.advanceTimersByTime(0);

    // Only the device, not the check, is read: 2.4 kWh a day at 0.50 is 1.20 a day.
    const read = http.expectOne((r) => r.url === '/api/history');
    expect(read.request.params.get('device')).toBe('nas');
    expect(read.request.params.get('prefix')).toBe('extra:power/');
    const to = Number(read.request.params.get('to'));
    read.flush({
      from: to - ENERGY_SECONDS,
      to,
      stepSeconds: 3600,
      retentionDays: 30,
      series: [
        {
          metric: 'extra:power/raspberry-pi',
          points: Array.from({ length: 24 }, (_, i) => ({
            time: to - ENERGY_SECONDS + i * 3600,
            value: 100,
          })),
        },
      ],
      extras: {
        'extra:power/raspberry-pi': {
          title: 'Power',
          label: 'Raspberry Pi (total)',
          unit: 'watts',
        },
      },
    });
    fixture.detectChanges();

    const cost = (fixture.nativeElement as HTMLElement).querySelector('.cost')!;
    // 1.20 a day for an average month of 730.5 hours.
    expect(cost.textContent!.trim()).toBe('≈ €36.53 a month in energy');
    expect(cost.getAttribute('title')).toContain('Raspberry Pi (total) used 2.4 kWh');
    http.match(() => true);
    vi.useRealTimers();
  });

  it.each([
    { was: 'first measured today by that part', before: [], cost: '≈ €36.53', since: true },
    {
      was: 'only off for part of the day by the whole day',
      before: [{ time: 0, value: 100 }],
      cost: '≈ €9.13',
      since: false,
    },
  ])('tells the cost a month of a server $was', ({ before, cost: want, since }) => {
    vi.useFakeTimers();
    TestBed.configureTestingModule({
      imports: [Home],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    const http = TestBed.inject(HttpTestingController);
    TestBed.inject(DeviceService).devices.set([DEVICES[1]]);
    const fixture = TestBed.createComponent(Home);
    fixture.detectChanges();
    http.expectOne('/api/energy-price').flush({ perKwh: 0.5, currency: 'EUR' });
    TestBed.tick();
    vi.advanceTimersByTime(0);

    // Measured for 6 hours: 0.6 kWh in 6 hours is the same 100 W as a whole day of 2.4 kWh.
    const read = http.expectOne((r) => r.url === '/api/history');
    const to = Number(read.request.params.get('to'));
    read.flush({
      from: to - ENERGY_SECONDS,
      to,
      stepSeconds: 3600,
      retentionDays: 30,
      series: [
        {
          metric: 'extra:power/raspberry-pi',
          points: Array.from({ length: 6 }, (_, i) => ({
            time: to - 6 * 3600 + i * 3600,
            value: 100,
          })),
        },
      ],
    });
    const earlier = http.expectOne((r) => r.url === '/api/history');
    expect(earlier.request.params.get('to')).toBe(String(to - ENERGY_SECONDS));
    earlier.flush({
      from: 0,
      to: to - ENERGY_SECONDS,
      stepSeconds: 3600,
      retentionDays: 30,
      series: before.length ? [{ metric: 'extra:power/raspberry-pi', points: before }] : [],
    });
    fixture.detectChanges();

    const cost = (fixture.nativeElement as HTMLElement).querySelector('.cost')!;
    expect(cost.textContent!.trim()).toBe(`${want} a month in energy`);
    expect(
      cost.getAttribute('title')!.includes('From the 6 h since its power was first measured'),
    ).toBe(since);
    http.match(() => true);
    vi.useRealTimers();
  });

  it('does not ask a device without power values again for an hour', () => {
    vi.useFakeTimers();
    TestBed.configureTestingModule({
      imports: [Home],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    const http = TestBed.inject(HttpTestingController);
    TestBed.inject(DeviceService).devices.set([DEVICES[1]]);
    const fixture = TestBed.createComponent(Home);
    fixture.detectChanges();
    http.expectOne('/api/energy-price').flush({ perKwh: 0.5, currency: 'EUR' });
    TestBed.tick();
    vi.advanceTimersByTime(0);
    const read = http.expectOne((r) => r.url === '/api/history');
    read.flush({ from: 0, to: 1, stepSeconds: 60, retentionDays: 30, series: [] });

    vi.advanceTimersByTime(5 * 60 * 1000);
    expect(http.match((r) => r.url === '/api/history')).toHaveLength(0);
    vi.advanceTimersByTime(60 * 60 * 1000);
    const again = http.match((r) => r.url === '/api/history');
    expect(again).toHaveLength(1);
    again[0].flush({ from: 0, to: 1, stepSeconds: 60, retentionDays: 30, series: [] });

    // Opened anew it asks at once, as a power add-on may have been added meanwhile.
    fixture.destroy();
    TestBed.createComponent(Home).detectChanges();
    TestBed.tick();
    vi.advanceTimersByTime(0);
    expect(http.match((r) => r.url === '/api/history')).toHaveLength(1);
    http.match(() => true);
    vi.useRealTimers();
  });
});
