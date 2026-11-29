import { TestBed } from '@angular/core/testing';
import { MAT_DIALOG_DATA } from '@angular/material/dialog';

import { PairingCodeDialog } from './pairing-code-dialog';

describe('PairingCodeDialog', () => {
  it("shows this device's own pairing code, as the menu read it", () => {
    TestBed.configureTestingModule({
      imports: [PairingCodeDialog],
      providers: [{ provide: MAT_DIALOG_DATA, useValue: '7KQM-X2RP' }],
    });
    const fixture = TestBed.createComponent(PairingCodeDialog);
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;

    expect(element.querySelector('h2')?.textContent?.trim()).toBe("This device's pairing code");
    expect(element.querySelector('.own-code')?.textContent?.trim()).toBe('7KQM-X2RP');
  });
});
