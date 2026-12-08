import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Injector } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { MAT_DIALOG_DATA, MatDialog, MatDialogRef } from '@angular/material/dialog';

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

  function entries(): string[] {
    fixture.detectChanges();
    return Array.from(
      (fixture.nativeElement as HTMLElement).querySelectorAll('button'),
      (b) => b.textContent?.trim() ?? '',
    );
  }

  function answer(code: string, statusEnabled: boolean): void {
    http.expectOne('/api/pairing').flush({ code });
    http
      .expectOne('/api/status-page')
      .flush({ enabled: statusEnabled, port: '9443', passwordSet: false });
  }

  it('offers what can be done on a hub without other devices yet', () => {
    answer('', false);

    expect(entries()).toEqual([
      'Add a device',
      'Energy price',
      'Internet check',
      'Location lock',
      'Backup',
      'Changes made with the password',
    ]);
  });

  it('offers editing and grouping once there are other devices, and the status page and pairing code where there are', () => {
    TestBed.inject(DeviceService).devices.update((d) => [...d, { id: 'pi', name: 'Pi' }]);
    answer('7KQM-X2RP', true);

    expect(entries()).toEqual([
      'Add a device',
      'Edit devices',
      'Group devices',
      'Energy price',
      'Internet check',
      'Location lock',
      'Remote status page',
      "This device's pairing code",
      'Backup',
      'Changes made with the password',
    ]);
  });

  it('leaves out what cannot be read', () => {
    http.expectOne('/api/pairing').flush('no', { status: 404, statusText: 'Not Found' });
    http.expectOne('/api/status-page').flush('no', { status: 404, statusText: 'Not Found' });

    expect(entries()).toHaveLength(6);
  });

  it('closes and opens the dialog of the entry picked, with what it needs', () => {
    answer('7KQM-X2RP', true);
    const open = vi.spyOn(TestBed.inject(MatDialog), 'open').mockReturnValue({} as never);
    const entry = (label: string) =>
      Array.from((fixture.nativeElement as HTMLElement).querySelectorAll('button')).find(
        (b) => b.textContent?.trim() === label,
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
