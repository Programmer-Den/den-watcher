import { HttpClient, provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { PAGE_RELOAD } from '../update/missing-part';
import { LocationAccess, locationLockInterceptor } from './location-access';
import { LocationLocked } from './location-locked';

describe('LocationLocked', () => {
  const reload = vi.fn();

  beforeEach(() => {
    reload.mockReset();
    TestBed.configureTestingModule({
      imports: [LocationLocked],
      providers: [
        provideHttpClient(withInterceptors([locationLockInterceptor])),
        provideHttpClientTesting(),
        { provide: PAGE_RELOAD, useValue: reload },
      ],
    });
  });

  it('shows up only once the hub refused locations as locked', () => {
    const http = TestBed.inject(HttpTestingController);
    const client = TestBed.inject(HttpClient);
    const fixture = TestBed.createComponent(LocationLocked);
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).querySelector('form')).toBeNull();

    client.get('/api/devices').subscribe({ error: () => undefined });
    http.expectOne('/api/devices').flush({}, { status: 401, statusText: 'Unauthorized' });
    expect(TestBed.inject(LocationAccess).locked()).toBe(false);

    client.get('/api/wifi/positions').subscribe({ error: () => undefined });
    http
      .expectOne('/api/wifi/positions')
      .flush({ problem: 'locationLocked' }, { status: 401, statusText: 'Unauthorized' });
    expect(TestBed.inject(LocationAccess).locked()).toBe(true);
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).textContent).toContain(
      'Where the phones and laptops were is locked on this hub.',
    );
  });

  it('gives the password and loads the page again, or says it is wrong', async () => {
    const http = TestBed.inject(HttpTestingController);
    TestBed.inject(LocationAccess).locked.set(true);
    const fixture = TestBed.createComponent(LocationLocked);
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    const input = element.querySelector<HTMLInputElement>('input[name="password"]')!;
    input.value = 'nope';
    input.dispatchEvent(new Event('input'));
    fixture.detectChanges();
    element.querySelector('form')!.dispatchEvent(new Event('submit'));

    const wrong = http.expectOne('/api/location-lock/unlock');
    expect(wrong.request.body).toEqual({ password: 'nope' });
    wrong.flush({ problem: 'wrongPassword' }, { status: 403, statusText: 'Forbidden' });
    fixture.detectChanges();
    expect(element.textContent).toContain('The password is wrong.');
    expect(reload).not.toHaveBeenCalled();

    element.querySelector('form')!.dispatchEvent(new Event('submit'));
    http.expectOne('/api/location-lock/unlock').flush(null);
    expect(reload).toHaveBeenCalled();
    http.verify();
    await fixture.whenStable();
  });
});
