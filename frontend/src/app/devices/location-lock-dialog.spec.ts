import { DialogHarness } from './dialog-harness.testing';
import { LocationLockDialog } from './location-lock-dialog';

describe('LocationLockDialog', () => {
  let h: DialogHarness<LocationLockDialog>;

  beforeEach(() => {
    h = new DialogHarness(LocationLockDialog);
  });

  afterEach(() => h.verify());

  it('locks the locations with the password, then offers to unlock them', async () => {
    h.http.expectOne('/api/location-lock').flush({ locked: false, unlocked: false });
    await h.settle();
    expect(h.element().textContent).toContain('Everyone on the network sees the locations.');

    h.button('Lock').click();

    const put = h.http.expectOne('/api/location-lock');
    expect(put.request.method).toBe('PUT');
    expect(put.request.body).toEqual({ locked: true, password: 'correct horse' });
    put.flush(null);
    h.listRead();
    await h.settle();
    expect(h.element().textContent).toContain('Locations are locked.');
    expect(h.button('Unlock')).toBeDefined();
  });

  it('says so when the hub cannot be read', async () => {
    h.http
      .expectOne('/api/location-lock')
      .flush(null, { status: 500, statusText: 'Internal Server Error' });
    await h.settle();
    expect(h.element().textContent).toContain('The hub could not be reached.');
  });
});
