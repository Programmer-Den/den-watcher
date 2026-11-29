import { AddDeviceDialog, phoneAddress } from './add-device-dialog';
import { DialogHarness } from './dialog-harness.testing';
import { DeviceService, Suggestion } from './devices';
import { TestBed } from '@angular/core/testing';

describe('AddDeviceDialog', () => {
  let h: DialogHarness<AddDeviceDialog>;

  beforeEach(() => {
    h = new DialogHarness(AddDeviceDialog);
  });

  afterEach(() => {
    // Tests that do not look at the suggestion leave it unanswered.
    h.http.match('/api/devices/suggestion').forEach((r) => r.flush(null));
    h.verify();
  });

  /** Answers the dialog's question which device the page is open on. */
  async function suggest(suggestion: Suggestion | null): Promise<void> {
    h.http.expectOne('/api/devices/suggestion').flush(suggestion);
    await h.settle();
  }

  /** The button that picks a kind in the form to add a device. */
  function formKind(label: string): HTMLButtonElement {
    const buttons = Array.from(h.element().querySelectorAll('form .kind button'));
    return buttons.find((b) => b.textContent?.trim() === label) as HTMLButtonElement;
  }

  it('is named after what it does', () => {
    expect(h.element().querySelector('h2')?.textContent?.trim()).toBe('Add a device');
  });

  it('fills in the device the page is open on', async () => {
    await suggest({ address: '192.168.1.47:9393', name: 'Kitchen tablet', kind: 'pc' });

    expect(h.input('name').value).toBe('Kitchen tablet');
    expect(h.input('address').value).toBe('192.168.1.47:9393');
    expect(formKind('PC / laptop').getAttribute('aria-pressed')).toBe('true');
    expect(h.element().textContent).toContain('Filled in with the device this page is open on.');

    formKind('Phone').click();
    await h.settle();
    expect(formKind('Phone').getAttribute('aria-pressed')).toBe('true');
    expect(h.element().textContent).not.toContain('Filled in with the device');
    formKind('PC / laptop').click();
    await h.settle();
    expect(h.element().textContent).toContain('Filled in with the device this page is open on.');

    await h.type('address', '192.168.1.48:9393');
    expect(h.element().textContent).not.toContain('Filled in with the device');
  });

  it('keeps what was typed before the suggestion arrives', async () => {
    await h.type('name', 'Laptop');
    await suggest({ address: '192.168.1.47:9393', name: 'Kitchen tablet', kind: 'pc' });

    expect(h.input('name').value).toBe('Laptop');
    expect(h.input('address').value).toBe('');
  });

  it('leaves the form empty without a suggestion', async () => {
    await suggest(null);

    expect(h.input('name').value).toBe('');
    expect(h.input('address').value).toBe('');
    expect(h.element().textContent).not.toContain('Filled in with the device');
  });

  it('adds a device with the password and reads the list again', async () => {
    await h.type('name', 'Laptop');
    await h.type('address', '192.168.1.40:9393');
    formKind('PC / laptop').click();
    h.fixture.detectChanges();
    h.button('Add').click();

    const add = h.http.expectOne('/api/devices');
    expect(add.request.method).toBe('POST');
    expect(add.request.body).toEqual({
      name: 'Laptop',
      address: '192.168.1.40:9393',
      kind: 'pc',
      code: '',
      password: 'correct horse',
    });
    add.flush(
      { id: 'laptop', name: 'Laptop', removable: true },
      { status: 201, statusText: 'Created' },
    );
    h.listRead();
    await h.settle();

    expect(TestBed.inject(DeviceService).passwordSet()).toBe(true);
    expect(h.input('name').value).toBe('');
  });

  it('adds a phone with the code its app shows and without an address', async () => {
    formKind('Phone').click();
    h.fixture.detectChanges();
    expect(h.input('address')).toBeNull();
    // The tests open the page on localhost, a name the phone cannot reach.
    expect(h.element().textContent).toContain(
      "which this dialog shows when the page is opened by the hub's address on the network",
    );
    expect(h.element().querySelector('svg.hub-code')).toBeNull();
    await h.type('name', 'Pixel');
    expect(h.button('Add').disabled).toBe(true);
    await h.type('code', '7KQM-X2RP');
    h.button('Add').click();

    const add = h.http.expectOne('/api/phones');
    expect(add.request.method).toBe('POST');
    expect(add.request.body).toEqual({
      name: 'Pixel',
      code: '7KQM-X2RP',
      password: 'correct horse',
    });
    add.flush(
      { id: 'pixel', name: 'Pixel', kind: 'phone', removable: true },
      { status: 201, statusText: 'Created' },
    );
    h.listRead();
    await h.settle();

    expect(h.input('code').value).toBe('');
    expect(h.input('address')).not.toBeNull();
  });

  it('adds a device with the pairing code it shows', async () => {
    await h.type('name', 'Laptop');
    await h.type('address', '192.168.1.40:9393');
    await h.type('code', ' 7KQM-X2RP ');
    h.button('Add').click();

    const add = h.http.expectOne('/api/devices');
    expect(add.request.body).toEqual({
      name: 'Laptop',
      address: '192.168.1.40:9393',
      kind: 'server',
      code: '7KQM-X2RP',
      password: 'correct horse',
    });
    add.flush(
      { id: 'laptop', name: 'Laptop', removable: true },
      { status: 201, statusText: 'Created' },
    );
    h.listRead();
    await h.settle();

    expect(h.input('code').value).toBe('');
  });

  it('explains a device that asks for its pairing code', async () => {
    await h.type('name', 'Laptop');
    await h.type('address', '192.168.1.40:9393');
    h.button('Add').click();

    h.http
      .expectOne('/api/devices')
      .flush(
        { problem: 'pairingNeeded', message: 'the device asks for its pairing code' },
        { status: 422, statusText: 'Unprocessable Entity' },
      );
    h.listRead();
    h.fixture.detectChanges();

    expect(h.element().querySelector('.error')?.textContent).toContain(
      'The device asks for its pairing code.',
    );
  });

  it('counts a change as done when the list cannot be read afterwards', async () => {
    await h.type('name', 'Laptop');
    await h.type('address', '192.168.1.40:9393');
    h.button('Add').click();

    h.http
      .expectOne('/api/devices')
      .flush(
        { id: 'laptop', name: 'Laptop', removable: true },
        { status: 201, statusText: 'Created' },
      );
    h.http
      .expectOne((r) => r.method === 'GET' && r.url === '/api/devices')
      .flush('down', { status: 502, statusText: 'Bad Gateway' });
    await h.settle();

    expect(h.element().querySelector('.error')).toBeNull();
    expect(h.input('name').value).toBe('');
    await h.type('name', 'Desk PC');
    await h.type('address', '192.168.1.41:9393');
    expect(h.button('Add').disabled).toBe(false);
  });

  it("says when the address is the hub's own", async () => {
    await h.type('name', 'Laptop');
    await h.type('address', '127.0.0.1:9393');
    h.button('Add').click();

    h.http
      .expectOne('/api/devices')
      .flush({ problem: 'addressOwn' }, { status: 400, statusText: 'Bad Request' });
    h.fixture.detectChanges();

    expect(h.element().textContent).toContain('This address is the hub itself.');
    h.listRead();
  });

  it('says when the device does not answer to the name it was added by', async () => {
    await h.type('name', 'Pi');
    await h.type('address', 'raspberrypi:9393');
    h.button('Add').click();

    h.http
      .expectOne('/api/devices')
      .flush({ problem: 'hostUnknown' }, { status: 422, statusText: 'Unprocessable Entity' });
    h.fixture.detectChanges();

    expect(h.element().textContent).toContain("The device doesn't answer to this name");
    expect(h.element().textContent).toContain('ALLOWED_HOSTS');
    h.listRead();
  });

  it('changes nothing when the password dialog is cancelled', async () => {
    h.answer = undefined;
    await h.type('name', 'Laptop');
    await h.type('address', '192.168.1.40:9393');

    h.button('Add').click();

    h.http.expectNone('/api/devices');
    expect(h.input('name').value).toBe('Laptop');
  });
});

describe('phoneAddress', () => {
  it('gives the phone the name the page was opened with and the port the hub tells', () => {
    expect(phoneAddress({ hostname: '192.168.1.20', port: '' }, '9393')).toBe('192.168.1.20:9393');
    expect(phoneAddress({ hostname: 'den.lan', port: '443' }, '8080')).toBe('den.lan:8080');
    expect(phoneAddress({ hostname: 'den.lan', port: '9000' }, '')).toBe('den.lan:9000');
    expect(phoneAddress({ hostname: 'den.lan', port: '' }, '')).toBe('den.lan:9393');
  });

  it('gives none for a name only the hub itself knows', () => {
    for (const hostname of ['localhost', 'hub.localhost', '127.0.0.1', '[::1]']) {
      expect(phoneAddress({ hostname, port: '9393' }, '9393')).toBe('');
    }
  });
});
