import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Injector } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { MAT_DIALOG_DATA, MatDialog, MatDialogRef } from '@angular/material/dialog';

import { EMPTY_LAYOUT } from '../dashboard/page-layout';
import { DeviceService } from './devices';
import { ManageMenu } from './manage-menu';
import { PairingCodeDialog } from './pairing-code-dialog';
import { StatusPageDialog } from './status-page-dialog';

describe('ManageMenu', () => {
  let fixture: ComponentFixture<ManageMenu>;
  let http: HttpTestingController;
  const close = vi.fn();
  const button = document.createElement('button');

  beforeEach(() => {
    close.mockReset();
    TestBed.configureTestingModule({
      imports: [ManageMenu],
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: MatDialogRef, useValue: { close } },
        {
          provide: MAT_DIALOG_DATA,
          useFactory: () => ({ injector: TestBed.inject(Injector), button }),
        },
      ],
    });
    http = TestBed.inject(HttpTestingController);
    TestBed.inject(DeviceService).devices.set([{ id: 'local', name: '' }]);
    fixture = TestBed.createComponent(ManageMenu);
    fixture.detectChanges();
  });

  afterEach(() => http.verify());

  /** The menu's buttons, Add a device first, as "label" or "label = value". */
  function entries(): string[] {
    fixture.detectChanges();
    return Array.from((fixture.nativeElement as HTMLElement).querySelectorAll('button'), (b) => {
      const label = (b.querySelector('.label') ?? b).textContent?.trim() ?? '';
      const value = b.querySelector('.value')?.textContent?.trim();
      return value ? `${label} = ${value}` : label;
    });
  }

  function headings(): string[] {
    fixture.detectChanges();
    return Array.from(
      (fixture.nativeElement as HTMLElement).querySelectorAll('h2'),
      (h) => h.textContent?.trim() ?? '',
    );
  }

  function answer(
    code: string,
    statusEnabled: boolean,
    chosen = false,
    locked = false,
    groups: Record<string, string> = {},
  ): void {
    http.expectOne('/api/layout').flush({ ...EMPTY_LAYOUT, groups });
    http.expectOne('/api/pairing').flush({ code });
    http
      .expectOne('/api/status-page')
      .flush({ enabled: statusEnabled, port: '9443', passwordSet: false });
    http.expectOne('/api/internet-check').flush({ targets: [], chosen, defaults: [], max: 4 });
    http.expectOne('/api/location-lock').flush({ locked, unlocked: false });
    http
      .expectOne('/api/quiet-hours')
      .flush(
        locked
          ? { from: '22:00', to: '07:00', clock: '12:00' }
          : { from: '', to: '', clock: '12:00' },
      );
    http.expectOne('/api/energy-price').flush({ perKwh: null, currency: 'EUR' });
  }

  it('offers what can be done on a hub without other devices yet', () => {
    answer('', false);

    expect(headings()).toEqual(['Hub settings', 'This hub']);
    expect(entries()).toEqual([
      'Add a device',
      'Energy price',
      'Energy use per month',
      'Internet check = Defaults',
      'Location lock = Off',
      'Quiet hours for alerts = Off',
      'Backup',
      'Changes made with the password',
    ]);
  });

  it('offers editing and grouping once there are other devices, and the status page and pairing code where there are', () => {
    TestBed.inject(DeviceService).devices.update((d) => [...d, { id: 'pi', name: 'Pi' }]);
    answer('7KQM-X2RP', true, true, true, { pi: 'Garage' });

    expect(headings()).toEqual(['Devices', 'Hub settings', 'This hub']);
    expect(entries()).toEqual([
      'Add a device',
      'Edit devices = 2',
      'Group devices = 1',
      'Energy price',
      'Energy use per month',
      'Internet check = Own targets',
      'Location lock = Locked',
      'Quiet hours for alerts = 22:00 – 07:00',
      'Remote status page = On · port 9443',
      "This device's pairing code = 7KQM-X2RP",
      'Backup',
      'Changes made with the password',
    ]);
  });

  it('leaves out what cannot be read', () => {
    http.expectOne('/api/layout').flush(EMPTY_LAYOUT);
    http.expectOne('/api/pairing').flush('no', { status: 404, statusText: 'Not Found' });
    http.expectOne('/api/status-page').flush('no', { status: 404, statusText: 'Not Found' });
    http.expectOne('/api/internet-check').flush('no', { status: 404, statusText: 'Not Found' });
    http.expectOne('/api/location-lock').flush('no', { status: 404, statusText: 'Not Found' });
    http.expectOne('/api/quiet-hours').flush('no', { status: 404, statusText: 'Not Found' });
    http.expectOne('/api/energy-price').flush('no', { status: 404, statusText: 'Not Found' });

    expect(entries()).toEqual([
      'Add a device',
      'Energy price',
      'Energy use per month',
      'Internet check',
      'Location lock',
      'Quiet hours for alerts',
      'Backup',
      'Changes made with the password',
    ]);
  });

  it('shows the energy price per kilowatt-hour', () => {
    http.expectOne('/api/layout').flush(EMPTY_LAYOUT);
    http.expectOne('/api/pairing').flush({ code: '' });
    http.expectOne('/api/status-page').flush({ enabled: false, passwordSet: false });
    http.expectOne('/api/internet-check').flush('no', { status: 404, statusText: 'Not Found' });
    http.expectOne('/api/location-lock').flush('no', { status: 404, statusText: 'Not Found' });
    http.expectOne('/api/quiet-hours').flush('no', { status: 404, statusText: 'Not Found' });
    http.expectOne('/api/energy-price').flush({ perKwh: 0.32, currency: 'EUR' });

    expect(entries()).toContain('Energy price = €0.32/kWh');
  });

  it('closes and opens the dialog of the entry picked, with what it needs', () => {
    answer('7KQM-X2RP', true);
    const open = vi.spyOn(TestBed.inject(MatDialog), 'open').mockReturnValue({} as never);
    const entry = (label: string) =>
      Array.from((fixture.nativeElement as HTMLElement).querySelectorAll('button')).find(
        (b) => b.querySelector('.label')?.textContent?.trim() === label,
      )!;
    fixture.detectChanges();

    entry("This device's pairing code").click();
    expect(close).toHaveBeenCalledTimes(1);
    expect(open).toHaveBeenLastCalledWith(
      PairingCodeDialog,
      // Focus goes back to the Devices button once the dialog closes, as the menu is gone.
      expect.objectContaining({ data: '7KQM-X2RP', restoreFocus: button }),
    );

    entry('Remote status page').click();
    expect(open).toHaveBeenLastCalledWith(
      StatusPageDialog,
      expect.objectContaining({ data: expect.objectContaining({ port: '9443' }) }),
    );
  });
});
