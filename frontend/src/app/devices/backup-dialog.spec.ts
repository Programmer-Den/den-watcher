import { BackupDialog } from './backup-dialog';
import { DialogHarness } from './dialog-harness.testing';

describe('BackupDialog', () => {
  let h: DialogHarness<BackupDialog>;

  beforeEach(() => {
    h = new DialogHarness(BackupDialog);
  });

  afterEach(() => h.verify());

  it('downloads a backup with the password, under the name the hub gave it', async () => {
    const createObjectURL = vi.fn(() => 'blob:backup');
    const { createObjectURL: create, revokeObjectURL: revoke } = URL;
    URL.createObjectURL = createObjectURL;
    URL.revokeObjectURL = vi.fn();
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(() => undefined);
    expect(h.element().textContent).toContain('Router passwords are not in it.');

    h.button('Download backup').click();

    const backup = h.http.expectOne('/api/backup');
    expect(backup.request.method).toBe('POST');
    expect(backup.request.body).toEqual({ password: 'correct horse' });
    const file = new Blob(['SQLite format 3']);
    backup.flush(file, {
      headers: { 'Content-Disposition': 'attachment; filename="den-watcher-2026-10-13.db"' },
    });
    h.listRead();
    await h.fixture.whenStable();

    expect(createObjectURL).toHaveBeenCalledWith(file);
    const link = click.mock.contexts[0] as HTMLAnchorElement;
    expect(link.download).toBe('den-watcher-2026-10-13.db');
    expect(link.href).toBe('blob:backup');
    URL.createObjectURL = create;
    URL.revokeObjectURL = revoke;
    click.mockRestore();
  });

  it('says why a backup was refused, from the problem in its answer', async () => {
    h.button('Download backup').click();

    h.http
      .expectOne('/api/backup')
      .flush(new Blob([JSON.stringify({ problem: 'wrongPassword' })]), {
        status: 403,
        statusText: 'Forbidden',
      });
    await vi.waitFor(() => {
      h.fixture.detectChanges();
      expect(h.element().textContent).toContain('The password is wrong.');
    });
    h.listRead();
  });
});
