import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { MissingParts } from '../update/missing-part';
import { ManageButton } from './manage-button';

describe('ManageButton', () => {
  it('loads the menu through MissingParts, so one that is missing is not just ignored', async () => {
    TestBed.configureTestingModule({
      imports: [ManageButton],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    const openManageMenu = vi.fn();
    const load = vi
      .spyOn(TestBed.inject(MissingParts), 'load')
      .mockResolvedValue({ openManageMenu } as never);
    const fixture = TestBed.createComponent(ManageButton);
    fixture.detectChanges();

    const button = (fixture.nativeElement as HTMLElement).querySelector('button')!;
    button.click();
    await fixture.whenStable();

    expect(load).toHaveBeenCalledTimes(1);
    // Next to the button that opened it.
    expect(openManageMenu).toHaveBeenCalledWith(expect.anything(), button);
  });
});
