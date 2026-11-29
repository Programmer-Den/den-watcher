import { DialogHarness } from './dialog-harness.testing';
import { InternetCheckDialog, validTarget } from './internet-check-dialog';

const DEFAULTS = ['github.com:443', '9.9.9.9:443'];

describe('InternetCheckDialog', () => {
  let h: DialogHarness<InternetCheckDialog>;

  beforeEach(async () => {
    h = new DialogHarness(InternetCheckDialog);
    h.http
      .expectOne('/api/internet-check')
      .flush({ targets: DEFAULTS, chosen: false, defaults: DEFAULTS, max: 5 });
    await h.settle();
  });

  afterEach(() => h.verify());

  it('shows the targets the hub tells, which can only be saved once changed', () => {
    expect(h.input('target-0').value).toBe('github.com:443');
    expect(h.input('target-1').value).toBe('9.9.9.9:443');
    expect(h.element().textContent).toContain('These are the default targets');
    expect(h.button('Save targets').disabled).toBe(true);
    expect(h.button('Use the defaults')).toBeUndefined();
  });

  it('saves changed targets with the password', async () => {
    await h.type('target-1', ' 149.112.112.112:443 ');
    h.button('Add a target').click();
    await h.settle();
    await h.type('target-2', 'example.org:443');

    h.button('Save targets').click();

    const put = h.http.expectOne('/api/internet-check');
    expect(put.request.method).toBe('PUT');
    expect(put.request.body).toEqual({
      targets: ['github.com:443', '149.112.112.112:443', 'example.org:443'],
      password: 'correct horse',
    });
    put.flush(null);
    h.listRead();
    await h.settle();
    expect(h.element().textContent).toContain('These targets were chosen here.');
    expect(h.element().textContent).toContain('Saved.');
    expect(h.button('Use the defaults')).toBeDefined();
  });

  it('goes back to the defaults with the password', async () => {
    await h.type('target-0', 'example.org:443');
    h.button('Save targets').click();
    h.http.expectOne('/api/internet-check').flush(null);
    h.listRead();
    await h.settle();

    h.button('Use the defaults').click();

    const put = h.http.expectOne('/api/internet-check');
    expect(put.request.body).toEqual({ targets: [], password: 'correct horse' });
    put.flush(null);
    h.listRead();
    await h.settle();
    expect(h.input('target-0').value).toBe('github.com:443');
    expect(h.element().textContent).toContain('These are the default targets');
  });

  it('does not save a target without a port', async () => {
    await h.type('target-0', 'github.com');
    expect(h.element().textContent).toContain('Write it as host:port');
    expect(h.button('Save targets').disabled).toBe(true);
  });

  it('says why the hub refused the targets', async () => {
    await h.type('target-0', 'example.org:443');
    h.button('Save targets').click();
    h.http
      .expectOne('/api/internet-check')
      .flush({ problem: 'targets' }, { status: 400, statusText: 'Bad Request' });
    h.listRead();
    await h.settle();
    expect(h.element().textContent).toContain('Write each target as host:port');
  });
});

describe('validTarget', () => {
  it('takes host:port and nothing else', () => {
    for (const good of ['github.com:443', '9.9.9.9:53', '[2620:fe::fe]:443', 'router:1']) {
      expect(validTarget(good)).toBe(true);
    }
    for (const bad of ['github.com', 'github.com:0', 'github.com:70000', ':443', 'a b:1', '-x:1']) {
      expect(validTarget(bad)).toBe(false);
    }
  });
});
