import { DialogHarness } from './dialog-harness.testing';
import { QuietHoursDialog } from './quiet-hours-dialog';

describe('QuietHoursDialog', () => {
  let h: DialogHarness<QuietHoursDialog>;

  beforeEach(() => {
    h = new DialogHarness(QuietHoursDialog);
  });

  afterEach(() => h.verify());

  async function pick(name: string, value: string): Promise<void> {
    const input = h.element().querySelector<HTMLInputElement>(`input[name=${name}]`)!;
    input.value = value;
    input.dispatchEvent(new Event('input'));
    await h.settle();
  }

  it('sets the hours picked with the password, then turns them off', async () => {
    h.http.expectOne('/api/quiet-hours').flush({ from: '', to: '', clock: '14:05' });
    await h.settle();
    expect(h.element().textContent).toContain("The hub's clock says 14:05");
    expect(h.button('Save').disabled).toBe(true);

    await pick('from', '22:00');
    await pick('to', '22:00');
    expect(h.button('Save').disabled).toBe(true);
    await pick('to', '07:00');
    h.button('Save').click();

    const put = h.http.expectOne('/api/quiet-hours');
    expect(put.request.method).toBe('PUT');
    expect(put.request.body).toEqual({ from: '22:00', to: '07:00', password: 'correct horse' });
    put.flush(null);
    h.listRead();
    await h.settle();
    expect(h.element().textContent).toContain('Saved.');

    h.button('Turn off').click();

    const off = h.http.expectOne('/api/quiet-hours');
    expect(off.request.body).toEqual({ from: '', to: '', password: 'correct horse' });
    off.flush(null);
    h.listRead();
    await h.settle();
    expect(h.element().querySelector<HTMLInputElement>('input[name=from]')!.value).toBe('');
  });

  it('says so when the hub cannot be read', async () => {
    h.http
      .expectOne('/api/quiet-hours')
      .flush(null, { status: 500, statusText: 'Internal Server Error' });
    await h.settle();
    expect(h.element().textContent).toContain('The quiet hours could not be read.');
  });
});
