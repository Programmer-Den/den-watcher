import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { App } from '../app';
import { HubConnection } from '../connection/connection';
import { DeviceGroups } from '../devices/device-groups';
import { Device, DeviceService, LOCAL_DEVICE } from '../devices/devices';
import { FleetValues } from '../devices/fleet-values';
import { I18n } from '../i18n/i18n';
import { Snapshot } from '../metrics/metrics';
import { Address } from './address';
import { DevicePage } from './device-page';
import { Notes, notesOf } from './notes';
import { Overview, roomsOf } from './overview';
import { rootOf } from './root';
import { topicsOf } from './topics';
import { V2 } from './v2';
import { eyesOf, vitalsOf } from './vitals';

const NAS: Device = {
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
};
const PI: Device = {
  id: 'pi',
  name: 'Garage Pi',
  address: '192.168.1.30:9393',
  kind: 'server',
  unreachable: true,
};
const LAPTOP: Device = { ...PI, id: 'laptop', name: 'Laptop', kind: 'pc' };
const ROUTER: Device = {
  id: 'router',
  name: 'Router',
  address: '192.168.1.1:80',
  kind: 'server',
  router: true,
};

const snapshot: Snapshot = {
  time: '2026-10-02T17:00:00Z',
  uptimeSeconds: 3 * 86400,
  cpu: { usagePercent: 12.5, cores: 4 },
  memory: { totalBytes: 8 * 1024 ** 3, usedBytes: 2 * 1024 ** 3, usedPercent: 25 },
  temperatures: [{ sensor: 'cpu_thermal', celsius: 48.3 }],
  disks: [
    { path: '/', totalBytes: 100, usedBytes: 25, usedPercent: 25 },
    { path: '/srv', totalBytes: 100, usedBytes: 96, usedPercent: 96 },
  ],
  network: [],
  extras: [
    {
      id: 'kernel',
      title: 'Kernel',
      items: [{ id: 'forks', label: 'Forks', value: 3, unit: 'number' }],
    },
    {
      id: 'power',
      title: 'Power',
      items: [{ id: 'psys', label: 'Machine', value: 40, unit: 'watts' }],
    },
  ],
};

const text = (element: Element) => element.textContent!.replace(/\s+/g, ' ').trim();

beforeEach(() => {
  // jsdom has no ResizeObserver.
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe = vi.fn();
      disconnect = vi.fn();
    },
  );
  vi.stubGlobal('scrollTo', vi.fn());
  location.hash = '';
  TestBed.configureTestingModule({
    providers: [provideHttpClient(), provideHttpClientTesting()],
  });
});

afterEach(() => {
  TestBed.inject(HttpTestingController).match(() => true);
  vi.unstubAllGlobals();
});

describe('rootOf', () => {
  it('opens the new page at /v2 only', async () => {
    const at = (pathname: string) => rootOf({ pathname } as Location);
    for (const path of ['/v2', '/V2/', '/den-watcher/v2', '/v2.html']) {
      expect(await at(path)).toBe(V2);
    }
    for (const path of ['/', '/index.html', '/v22', '/v2/x']) {
      expect(await at(path)).toBe(App);
    }
  });
});

describe('vitalsOf', () => {
  it('tells the main values, with the level of their alerts', () => {
    const vitals = vitalsOf(NAS, snapshot, TestBed.inject(I18n));
    expect(vitals.cpu).toMatchObject({ value: '13 %', percent: 12.5, level: null });
    expect(vitals.disk).toMatchObject({ value: '96 %', sub: '/srv', level: 'alert' });
    expect(vitals.temperature!.value).toBe('48 °C');
    expect(vitals.power!.value).toBe('40 W');
    expect(vitals.battery).toBeUndefined();
    expect(eyesOf(NAS, vitals)).toEqual(['cpu', 'memory']);
  });

  it('gives a device that is only checked its response time as its one eye', () => {
    const checked: Snapshot = {
      ...snapshot,
      cpu: { usagePercent: 0, cores: 0 },
      memory: { totalBytes: 0, usedBytes: 0, usedPercent: 0 },
      disks: [],
      temperatures: [],
      extras: [],
      responseMilliseconds: 250,
    };
    const device = { ...ROUTER, router: undefined, checked: true };
    const vitals = vitalsOf(device, checked, TestBed.inject(I18n));
    expect(eyesOf(device, vitals)).toEqual(['response']);
    expect(vitals.response!.percent).toBe(100);
  });
});

describe('notesOf', () => {
  it('lists alerts first, then how the device is set up', () => {
    const health = {
      version: '4.0.0',
      problems: [{ device: 'nas', kind: 'clock' as const, seconds: 300 }],
    };
    const notes = notesOf(NAS, health, TestBed.inject(I18n));
    expect(notes.map((n) => n.level)).toEqual(['alert', 'warning']);
    expect(notes[0].text).toBe('Disk /srv is 96 % full');
  });

  it('tells about a server without an answer, but not a PC that is switched off', () => {
    const i18n = TestBed.inject(I18n);
    expect(notesOf(PI, null, i18n).map((n) => n.level)).toEqual(['alert']);
    expect(notesOf(LAPTOP, null, i18n)).toEqual([]);
  });

  it('warns about a router the hub cannot log in to', () => {
    const router = { id: 'router', name: 'Router', router: true, loginRefused: true };
    const [note, ...others] = notesOf(router, null, TestBed.inject(I18n));
    expect(note.level).toBe('warning');
    expect(note.detail).toContain('Router answers, but the hub cannot log in');
    expect(others).toEqual([]);
  });

  it('tells why a PC the hub does not connect to is not reachable', () => {
    const refused = { ...LAPTOP, refused: true };
    expect(notesOf(refused, null, TestBed.inject(I18n))[0].detail).toContain('HUB_DEVICES');
    expect(TestBed.inject(Notes).mood(LAPTOP)).toBe('off');
    TestBed.inject(DeviceService).devices.set([LOCAL_DEVICE, refused]);
    expect(TestBed.inject(Notes).mood(refused)).toBe('alert');
  });
});

describe('topicsOf', () => {
  const source = { device: NAS, availability: null, cost: () => null };

  it('puts each value under its topic, and those for experts apart', () => {
    const topics = topicsOf({ ...source, snapshot, charts: new Map() }, TestBed.inject(I18n));
    expect(topics.map((t) => t.id)).toEqual(['cpu', 'memory', 'storage', 'temperature', 'device']);
    expect(topics[0].blocks.map((b) => b.id)).toEqual(['cpu']);
    expect(topics[0].details.map((b) => b.id)).toEqual(['extra:kernel']);
    const disks = topics[2].blocks[0].rows;
    expect(disks.map((r) => [r.label, r.level])).toEqual([
      ['/', null],
      ['/srv', 'alert'],
    ]);
  });

  it('shows the charts of a device that does not answer', () => {
    const chart = { card: 'disks', category: 'storage', title: 'Disks' } as never;
    const topics = topicsOf(
      { ...source, snapshot: null, charts: new Map([['disks', [chart]]]) },
      TestBed.inject(I18n),
    );
    expect(topics.map((t) => t.id)).toEqual(['storage', 'device']);
    expect(topics[0].blocks[0]).toMatchObject({ title: 'Disks', charts: [chart] });
  });
});

describe('Address', () => {
  it('opens the page the address names and follows what is shown', () => {
    location.hash = '#/device/nas';
    const devices = TestBed.inject(DeviceService);
    devices.devices.set([LOCAL_DEVICE, NAS]);
    const address = TestBed.inject(Address);
    expect(devices.selectedId()).toBe('nas');
    expect(devices.home()).toBe(false);

    devices.showWifiMap();
    TestBed.tick();
    expect(location.hash).toBe('#/wifi');
    devices.goHome();
    TestBed.tick();
    expect(location.hash).toBe('');
    expect(address.device('a b')).toBe(`${location.pathname}#/device/a%20b`);
  });

  it('goes to the overview for a device that was removed', () => {
    location.hash = '#/device/gone';
    const devices = TestBed.inject(DeviceService);
    TestBed.inject(Address);
    TestBed.tick();
    expect(devices.home()).toBe(false);
    const steps = history.length;
    devices.load().subscribe();
    TestBed.inject(HttpTestingController)
      .expectOne('/api/devices')
      .flush({ devices: [LOCAL_DEVICE, NAS], passwordSet: false });
    TestBed.tick();
    expect(devices.home()).toBe(true);
    expect(location.hash).toBe('');
    expect(history.length).toBe(steps);

    // As from the alert log, which still names it.
    devices.show('gone');
    TestBed.tick();
    expect(devices.home()).toBe(true);
    expect(location.hash).toBe('');
  });

  it('puts an unknown address right without a step for Back', () => {
    location.hash = '#foo';
    const steps = history.length;
    TestBed.inject(Address);
    TestBed.tick();
    expect(location.hash).toBe('');
    expect(history.length).toBe(steps);
  });
});

describe('roomsOf', () => {
  const devices = [LOCAL_DEVICE, NAS, PI, LAPTOP];

  it('lists the groups, the largest first and the devices in none last', () => {
    const groups: Record<string, string> = { nas: 'Attic', pi: 'Rack', local: 'Rack' };
    const rooms = roomsOf(devices, (d) => groups[d.id] ?? '', TestBed.inject(I18n));
    expect(rooms.map((r) => [r.name, r.devices.length])).toEqual([
      ['Rack', 2],
      ['Attic', 1],
      ['Not in a room', 1],
    ]);
  });

  it('goes by kind while no device is in a group', () => {
    const rooms = roomsOf(devices, () => '', TestBed.inject(I18n));
    expect(rooms.map((r) => r.name)).toEqual(['Servers and IoT', 'PCs and laptops']);
  });
});

/** The devices with the values of two of them, as after the first read. */
function fleet(): DeviceService {
  const devices = TestBed.inject(DeviceService);
  devices.devices.set([LOCAL_DEVICE, NAS, PI, LAPTOP, ROUTER]);
  TestBed.inject(FleetValues).snapshots.set(
    new Map([
      ['nas', snapshot],
      ['router', snapshot],
    ]),
  );
  return devices;
}

describe('Overview', () => {
  it('shows every device once, the router at the top', () => {
    fleet().goHome();
    const fixture = TestBed.createComponent(Overview);
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;

    expect(text(element.querySelector('.head')!)).toContain('2 devices need a look');
    expect(text(element.querySelector('.head')!)).toContain('1 not in use');
    expect(text(element.querySelector('.gate h2')!)).toBe('Router');
    const tiles = [...element.querySelectorAll('app-device-tile a')];
    expect(tiles.length).toBe(4);
    const nas = tiles.find((t) => t.textContent!.includes('NAS'))!;
    expect(nas.getAttribute('href')).toMatch(/#\/device\/nas$/);
    expect(text(nas)).toContain('13 % CPU');
    expect(text(nas.querySelector('.flag')!)).toBe('Disk /srv is 96 % full');
    const laptop = tiles.find((t) => t.textContent!.includes('Laptop'))!;
    expect(laptop.classList).toContain('off');
  });

  it('keeps what needs a look, and does not call the hub fine, while the hub does not answer', () => {
    fleet().goHome();
    TestBed.inject(HubConnection).failed();
    const fixture = TestBed.createComponent(Overview);
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;

    const head = text(element.querySelector('.head')!);
    expect(head).toContain('3 devices need a look');
    expect(head).toContain('0 are fine');
    const hub = element.querySelector('app-device-tile a[href$="/local"]')!;
    expect(hub.classList).toContain('alert');
    expect(text(hub.querySelector('.flag')!)).toBe('Not reachable');
  });
});

describe('DevicePage', () => {
  it('shows the topic picked, and the values for experts once asked for', () => {
    const devices = fleet();
    vi.spyOn(TestBed.inject(DeviceGroups), 'groupOf').mockReturnValue('Rack');
    devices.show('nas');
    const fixture = TestBed.createComponent(DevicePage);
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;

    expect(text(element.querySelector('h1')!)).toBe('NAS');
    expect(text(element.querySelector('.note')!)).toContain('Disk /srv is 96 % full');
    expect(element.querySelectorAll('.tiles app-device-tile').length).toBe(4);
    expect(element.textContent).not.toContain('Forks');
    element.querySelector<HTMLButtonElement>('.fold')!.click();
    fixture.detectChanges();
    expect(element.textContent).toContain('Forks');

    const topics = [...element.querySelectorAll<HTMLButtonElement>('.topics button')];
    topics.find((b) => b.textContent!.trim() === 'Storage')!.click();
    fixture.detectChanges();
    expect(text(element.querySelector('app-block-card')!)).toContain('/srv96 %');

    // Another device keeps the topic where it has it.
    devices.show('router');
    fixture.detectChanges();
    expect(text(element.querySelector('.topics [aria-pressed="true"]')!)).toBe('Storage');
  });

  it('has a map for a phone, but none for a server', () => {
    const devices = fleet();
    const phone: Device = { ...PI, id: 'phone', name: 'Phone', kind: 'phone' };
    devices.devices.update((all) => [...all, phone]);
    const fixture = TestBed.createComponent(DevicePage);
    const topics = (id: string) => {
      devices.show(id);
      fixture.detectChanges();
      return [...(fixture.nativeElement as HTMLElement).querySelectorAll('.topics button')].map(
        text,
      );
    };
    expect(topics('phone')).toContain('Map');
    expect(topics('nas')).not.toContain('Map');
  });
});

describe('V2', () => {
  it('shows a device on its own right away, and an overview once there are several', () => {
    const devices = TestBed.inject(DeviceService);
    devices.loaded.set(true);
    const fixture = TestBed.createComponent(V2);
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('app-device-page')).not.toBeNull();
    expect(element.querySelector('header select')).toBeNull();

    devices.devices.set([LOCAL_DEVICE, NAS]);
    fixture.detectChanges();
    expect(element.querySelector('app-overview')).not.toBeNull();

    const select = element.querySelector<HTMLSelectElement>('header select')!;
    select.value = 'nas';
    select.dispatchEvent(new Event('change'));
    fixture.detectChanges();
    expect(text(element.querySelector('h1')!)).toBe('NAS');
  });
});
