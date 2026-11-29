import { TestBed } from '@angular/core/testing';
import { MatDialog } from '@angular/material/dialog';

import { EMPTY_LAYOUT } from '../dashboard/page-layout';
import { DialogHarness } from './dialog-harness.testing';
import { DeviceService } from './devices';
import { EditDevicesDialog } from './edit-devices-dialog';

describe('EditDevicesDialog', () => {
  let h: DialogHarness<EditDevicesDialog>;

  beforeEach(() => {
    h = new DialogHarness(EditDevicesDialog);
  });

  afterEach(() => {
    // Tests that do not look at what needs a look leave it unanswered.
    h.http.match('/api/devices/health');
    h.verify();
  });

  it('is named after what it does', () => {
    expect(h.element().querySelector('h2')?.textContent?.trim()).toBe('Edit devices');
  });

  it('lists what needs a look in how the devices are set up', async () => {
    h.http.expectOne('/api/devices/health').flush({
      version: '3.10.2',
      problems: [
        { device: 'local', kind: 'addOn', detail: 'power' },
        { device: 'pi', kind: 'version', detail: '3.9.1' },
        { device: 'pi', kind: 'clock', seconds: -312 },
        { device: 'office-pc', kind: 'clock', seconds: 90 },
        { device: 'office-pc', kind: 'pairing', detail: 'wrong' },
      ],
    });
    h.fixture.detectChanges();
    await h.fixture.whenStable();

    const items = Array.from(h.element().querySelectorAll('.health li')).map((li) =>
      li.textContent?.replace(/\s+/g, ' ').trim(),
    );
    expect(h.element().querySelector('.health h3')?.textContent).toContain('Needs a look');
    expect(items).toEqual([
      'Host Hub: the power add-on stopped',
      "Pi: runs version 3.9.1, older than the hub's 3.10.2",
      "Pi: its clock is 5 min behind the hub's",
      "Office PC: its clock is 1 min ahead of the hub's",
      'Office PC: has a pairing code that is not its own',
    ]);
  });

  it('shows no list of what needs a look when all is well or it cannot be read', async () => {
    h.http.expectOne('/api/devices/health').flush('no', { status: 404, statusText: 'Not Found' });
    h.fixture.detectChanges();
    await h.fixture.whenStable();

    expect(h.element().querySelector('.health')).toBeNull();
  });

  it('lists the other devices and which can be removed', () => {
    expect(h.element().textContent).toContain('Pi');
    expect(h.element().textContent).toContain('Set in .env');
    expect(h.element().textContent).toContain('192.168.1.30:9393');
    expect(h.element().querySelectorAll('li > button')).toHaveLength(1);
  });

  it('names a router as one instead of offering a kind', () => {
    const devices = TestBed.inject(DeviceService);
    devices.devices.set([
      ...devices.devices(),
      { id: 'router', name: 'Router', address: '192.168.1.1', kind: 'server', router: true },
    ]);
    h.fixture.detectChanges();

    const items = Array.from(h.element().querySelectorAll('ul.devices > li'));
    const router = items.find((li) => li.textContent?.includes('192.168.1.1'))!;
    expect(router.querySelector('.router')?.textContent?.trim()).toBe('Router');
    expect(router.querySelector('.kind')).toBeNull();
    expect(router.textContent).toContain('Set in .env');
  });

  it('gives a listed device that waits for one its pairing code', async () => {
    TestBed.inject(DeviceService).devices.update((devices) => [
      ...devices,
      {
        id: 'nas',
        name: 'NAS',
        address: '192.168.1.6:9393',
        kind: 'server',
        removable: true,
        unreachable: true,
        pairing: 'wrong',
      },
    ]);
    h.fixture.detectChanges();
    await h.fixture.whenStable();
    const nas = h.element().querySelectorAll('ul.devices > li')[2];
    expect(nas.textContent).toContain("The pairing code is not this device's");

    await h.type('device-code', '7kqm-x2rp');
    nas.querySelector<HTMLButtonElement>('form.pairing button')!.click();

    const change = h.http.expectOne('/api/devices/nas/pairing');
    expect(change.request.method).toBe('PUT');
    expect(change.request.body).toEqual({ code: '7kqm-x2rp', password: 'correct horse' });
    change.flush(null, { status: 204, statusText: 'No Content' });
    h.listRead();
  });

  it('lets a phone change its hub with the password and tells until when', async () => {
    const service = TestBed.inject(DeviceService);
    service.devices.update((devices) => [
      ...devices,
      { id: 'pixel', name: 'Pixel', kind: 'phone', removable: true },
    ]);
    h.fixture.detectChanges();
    await h.fixture.whenStable();
    const pixel = () => h.element().querySelectorAll('ul.devices > li')[2];
    expect(pixel().textContent).toContain("keeps this hub's address and recording locked");
    // Only a phone keeps its hub locked.
    expect(h.element().querySelectorAll('ul.devices > li')[1].querySelector('.release')).toBeNull();

    pixel().querySelector<HTMLButtonElement>('.release button')!.click();

    const change = h.http.expectOne('/api/phones/pixel/release');
    expect(change.request.method).toBe('POST');
    expect(change.request.body).toEqual({ password: 'correct horse' });
    change.flush(null, { status: 204, statusText: 'No Content' });
    const until = new Date(2026, 9, 25, 21, 5);
    h.http
      .expectOne((r) => r.method === 'GET' && r.url === '/api/devices')
      .flush({
        devices: [
          { id: 'local', name: '' },
          {
            id: 'pixel',
            name: 'Pixel',
            kind: 'phone',
            removable: true,
            releasedUntil: until.toISOString(),
          },
        ],
        passwordSet: true,
      });
    h.fixture.detectChanges();
    await h.fixture.whenStable();
    // The tests run in American English, with its 12-hour clock.
    expect(h.element().querySelectorAll('ul.devices > li')[0].textContent).toContain(
      'May change its hub or stop recording until 9:05 PM',
    );
  });

  it('says when the password is wrong', () => {
    h.button('Remove').click();

    const remove = h.http.expectOne('/api/devices/office-pc');
    expect(remove.request.method).toBe('DELETE');
    remove.flush({ problem: 'wrongPassword' }, { status: 403, statusText: 'Forbidden' });
    h.fixture.detectChanges();

    expect(h.element().textContent).toContain('The password is wrong.');
    // A change that failed may still have been made, so the list is read again.
    h.listRead();
  });

  it('lets a failed change be tried again while the list is read again', () => {
    h.button('Remove').click();

    h.http
      .expectOne('/api/devices/office-pc')
      .flush('down', { status: 504, statusText: 'Gateway Timeout' });
    h.fixture.detectChanges();

    expect(h.button('Remove').disabled).toBe(false);
    h.listRead();
  });

  it('keeps a new change busy when an earlier failed change reads the list late', () => {
    h.button('Remove').click();
    h.http
      .expectOne('/api/devices/office-pc')
      .flush('down', { status: 504, statusText: 'Gateway Timeout' });
    h.fixture.detectChanges();
    const staleReload = h.http.expectOne((r) => r.method === 'GET' && r.url === '/api/devices');

    h.button('Remove').click();
    h.fixture.detectChanges();

    // The new change stops the failed change's reading of the list.
    expect(staleReload.cancelled).toBe(true);
    expect(h.button('Remove').disabled).toBe(true);
    h.http
      .expectOne('/api/devices/office-pc')
      .flush(null, { status: 204, statusText: 'No Content' });
    h.listRead();
  });

  it('stops reading the list once the dialog is closed', async () => {
    h.button('Remove').click();
    h.http
      .expectOne('/api/devices/office-pc')
      .flush('down', { status: 504, statusText: 'Gateway Timeout' });
    const reload = h.http.expectOne((r) => r.method === 'GET' && r.url === '/api/devices');

    h.fixture.destroy();

    expect(reload.cancelled).toBe(true);
  });

  it('finishes a change once the dialog is closed, without reading the list', async () => {
    h.button('Remove').click();
    const remove = h.http.expectOne('/api/devices/office-pc');

    h.fixture.destroy();

    expect(remove.cancelled).toBe(false);
    remove.flush(null, { status: 204, statusText: 'No Content' });
    h.http.expectNone((r) => r.method === 'GET' && r.url === '/api/devices');
  });

  it('changes nothing when the password dialog is cancelled', () => {
    h.answer = undefined;

    h.button('Remove').click();

    h.http.expectNone('/api/devices/office-pc');
  });

  it('changes the kind of a listed device with the password', () => {
    const pi = h.element().querySelectorAll('ul.devices > li')[0];
    const pc = Array.from(pi.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === 'PC / laptop',
    )!;
    expect(pc.getAttribute('aria-pressed')).toBe('false');

    pc.click();

    const change = h.http.expectOne('/api/devices/pi/kind');
    expect(change.request.method).toBe('PUT');
    expect(change.request.body).toEqual({ kind: 'pc', password: 'correct horse' });
    change.flush(null, { status: 204, statusText: 'No Content' });
    h.listRead();
  });

  it('renames a device added on the page with the password', async () => {
    const open = vi.spyOn(TestBed.inject(MatDialog), 'open');
    expect(h.element().querySelectorAll('.rename-button')).toHaveLength(1);
    h.button('Rename').click();
    h.fixture.detectChanges();
    await h.fixture.whenStable();
    expect(h.input('new-name').value).toBe('Office PC');

    await h.type('new-name', '  Desk PC ');
    h.button('Save').click();

    expect(open.mock.lastCall?.[1]?.data).toEqual(
      expect.objectContaining({ action: 'rename', deviceName: 'Office PC', newName: 'Desk PC' }),
    );
    const rename = h.http.expectOne('/api/devices/office-pc/name');
    expect(rename.request.method).toBe('PUT');
    expect(rename.request.body).toEqual({ name: 'Desk PC', password: 'correct horse' });
    rename.flush(null, { status: 204, statusText: 'No Content' });
    h.listRead();
    h.fixture.detectChanges();
    expect(h.input('new-name')).toBeNull();
  });

  it('keeps the field to rename open and says why when the name is taken', async () => {
    h.button('Rename').click();
    h.fixture.detectChanges();
    await h.fixture.whenStable();
    await h.type('new-name', 'Pi');
    h.button('Save').click();

    h.http
      .expectOne('/api/devices/office-pc/name')
      .flush({ problem: 'nameTaken' }, { status: 409, statusText: 'Conflict' });
    h.http
      .expectOne((r) => r.method === 'GET' && r.url === '/api/devices')
      .flush({
        devices: TestBed.inject(DeviceService).devices(),
        passwordSet: true,
      });
    h.fixture.detectChanges();

    expect(h.input('new-name').value).toBe('Pi');
    expect(h.element().textContent).toContain('Another device already has this name.');
  });

  it('asks nothing when the name is left as it was or the renaming is cancelled', async () => {
    h.button('Rename').click();
    h.fixture.detectChanges();
    h.button('Save').click();
    h.fixture.detectChanges();
    expect(h.input('new-name')).toBeNull();

    h.button('Rename').click();
    h.fixture.detectChanges();
    await h.fixture.whenStable();
    await h.type('new-name', 'Desk PC');
    h.button('Cancel').click();
    h.fixture.detectChanges();

    expect(h.input('new-name')).toBeNull();
    h.http.expectNone('/api/devices/office-pc/name');
  });

  it('asks nothing when the kind the device has is picked again', () => {
    const pi = h.element().querySelectorAll('ul.devices > li')[0];
    Array.from(pi.querySelectorAll('button'))
      .find((b) => b.textContent?.trim() === 'Server / IoT')!
      .click();

    h.http.expectNone('/api/devices/pi/kind');
  });

  it('takes a removed device out of its group', () => {
    h.http
      .expectOne('/api/layout')
      .flush({ ...EMPTY_LAYOUT, groups: { pi: 'Rack', 'office-pc': 'Office' } });
    h.button('Remove').click();

    h.http
      .expectOne('/api/devices/office-pc')
      .flush(null, { status: 204, statusText: 'No Content' });

    const sent = h.http.expectOne((r) => r.method === 'PUT' && r.url === '/api/layout');
    expect(sent.request.body.groups).toEqual({ pi: 'Rack' });
    sent.flush(null);
    h.listRead();
  });

  it('says so when there are no other devices', async () => {
    TestBed.inject(DeviceService).devices.set([{ id: 'local', name: '' }]);
    await h.settle();

    expect(h.element().querySelector('ul.devices')?.textContent).toContain('No other devices yet.');
  });
});
