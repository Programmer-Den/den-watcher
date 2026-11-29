import { MAT_DIALOG_DATA } from '@angular/material/dialog';

import { DialogHarness } from './dialog-harness.testing';
import { StatusPageDialog } from './status-page-dialog';

describe('StatusPageDialog', () => {
  let h: DialogHarness<StatusPageDialog>;

  beforeEach(() => {
    // The menu reads the status page before it offers this dialog.
    h = new DialogHarness(StatusPageDialog, [
      {
        provide: MAT_DIALOG_DATA,
        useValue: { enabled: true, port: '9443', fingerprint: 'AB:CD', passwordSet: false },
      },
    ]);
  });

  afterEach(() => h.verify());

  it("sets the status page's password with the password for changing devices", async () => {
    expect(h.element().textContent).toContain('A minimal page on port 9443');
    expect(h.element().querySelector('.fingerprint')?.textContent).toBe('AB:CD');
    expect(h.element().textContent).toContain('No password is set yet');
    expect(h.button('Set password').disabled).toBe(true);

    await h.type('status-password', 'remote password');
    await h.type('status-repeated', 'remote passwort');
    expect(h.element().textContent).toContain('The passwords are not the same');
    expect(h.button('Set password').disabled).toBe(true);
    await h.type('status-repeated', 'remote password');
    h.button('Set password').click();

    const change = h.http.expectOne('/api/status-page/password');
    expect(change.request.method).toBe('POST');
    expect(change.request.body).toEqual({
      password: 'correct horse',
      newPassword: 'remote password',
    });
    change.flush(null, { status: 204, statusText: 'No Content' });
    h.listRead();
    h.http
      .expectOne('/api/status-page')
      .flush({ enabled: true, port: '9443', fingerprint: 'AB:CD', passwordSet: true });
    h.fixture.detectChanges();
    await h.fixture.whenStable();
    h.fixture.detectChanges();

    expect(h.element().textContent).toContain('The password of the status page is set.');
    expect(h.input('status-password').value).toBe('');
    expect(h.button('Change password')).toBeDefined();
  });
});
