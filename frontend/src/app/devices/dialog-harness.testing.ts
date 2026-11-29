import { Provider, Type } from '@angular/core';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { MatDialog, MatDialogRef } from '@angular/material/dialog';
import { of } from 'rxjs';

import { DeviceService } from './devices';
import { PasswordDialogResult } from './password-dialog';

/**
 * Sets up a dialog of the Devices menu for its tests: two other devices, the Pi set in .env and
 * the Office PC added on the page, and the password dialog answering as `answer` says.
 */
export class DialogHarness<T> {
  readonly fixture: ComponentFixture<T>;
  readonly http: HttpTestingController;
  /** What the password dialog answers; undefined cancels it. */
  answer: PasswordDialogResult | undefined = { password: 'correct horse', keepHistory: false };

  constructor(component: Type<T>, providers: Provider[] = []) {
    TestBed.configureTestingModule({
      imports: [component],
      providers: [provideHttpClient(), provideHttpClientTesting(), ...providers],
    });
    this.http = TestBed.inject(HttpTestingController);
    vi.spyOn(TestBed.inject(MatDialog), 'open').mockImplementation(
      () => ({ afterClosed: () => of(this.answer) }) as unknown as MatDialogRef<unknown>,
    );
    TestBed.inject(DeviceService).devices.set([
      { id: 'local', name: '' },
      { id: 'pi', name: 'Pi', address: '192.168.1.20:9393', kind: 'server', removable: false },
      {
        id: 'office-pc',
        name: 'Office PC',
        address: '192.168.1.30:9393',
        kind: 'server',
        removable: true,
      },
    ]);
    this.fixture = TestBed.createComponent(component);
    this.fixture.detectChanges();
  }

  element(): HTMLElement {
    return this.fixture.nativeElement as HTMLElement;
  }

  input(name: string): HTMLInputElement {
    return this.element().querySelector<HTMLInputElement>(`input[name="${name}"]`)!;
  }

  async type(name: string, value: string): Promise<void> {
    const input = this.input(name);
    input.value = value;
    input.dispatchEvent(new Event('input'));
    await this.settle();
  }

  button(label: string): HTMLButtonElement {
    const buttons = Array.from(this.element().querySelectorAll('button'));
    return buttons.find((b) => b.textContent?.trim() === label)!;
  }

  async settle(): Promise<void> {
    this.fixture.detectChanges();
    await this.fixture.whenStable();
    this.fixture.detectChanges();
  }

  /** Answers the reading of the list of devices that follows a change. */
  listRead(): void {
    this.http
      .expectOne((r) => r.method === 'GET' && r.url === '/api/devices')
      .flush({ devices: [{ id: 'local', name: '' }], passwordSet: true });
  }

  /** Leaves out what the tests do not look at, then checks nothing else was asked. */
  verify(): void {
    // The groups of the devices come with the page's layout; device-groups.spec.ts covers them.
    this.http.match('/api/layout');
    // The energy price has a form of its own, which its own tests cover.
    this.http.match('/api/energy-price');
    // The marks of the charts are read alongside the history; these tests leave them unanswered.
    this.http.match((r) => r.url === '/api/events');
    this.http.verify();
  }
}
