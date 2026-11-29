import { TestBed } from '@angular/core/testing';
import { MatDialog } from '@angular/material/dialog';

import { EMPTY_LAYOUT } from '../dashboard/page-layout';
import { DialogHarness } from './dialog-harness.testing';
import { GroupsDialog } from './groups-dialog';

describe('GroupsDialog', () => {
  let h: DialogHarness<GroupsDialog>;

  beforeEach(() => {
    h = new DialogHarness(GroupsDialog);
  });

  afterEach(() => h.verify());

  it('puts each device, the hub too, in a group without asking for the password', () => {
    h.http.expectOne('/api/layout').flush({ ...EMPTY_LAYOUT, groups: { pi: 'Rack' } });
    h.fixture.detectChanges();
    const field = (id: string) => h.input(`group-${id}`);
    expect(field('local').value).toBe('');
    expect(field('pi').value).toBe('Rack');
    expect(
      Array.from(h.element().querySelectorAll('#groups-dialog-names option'), (o) =>
        o.getAttribute('value'),
      ),
    ).toEqual(['Rack']);

    field('local').value = ' Rack  ';
    field('local').dispatchEvent(new Event('change'));

    const sent = h.http.expectOne((r) => r.method === 'PUT' && r.url === '/api/layout');
    expect(sent.request.body.groups).toEqual({ pi: 'Rack', local: 'Rack' });
    expect(field('local').value).toBe('Rack');
    expect(TestBed.inject(MatDialog).open).not.toHaveBeenCalled();
    sent.flush(null);
  });
});
