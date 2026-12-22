import { DialogHarness } from './dialog-harness.testing';
import { EnergyUseDialog, MonthEnergy } from './energy-use-dialog';

describe('EnergyUseDialog', () => {
  let harness: DialogHarness<EnergyUseDialog>;

  beforeEach(() => (harness = new DialogHarness(EnergyUseDialog)));
  afterEach(() => harness.verify());

  async function answer(months: MonthEnergy[], perKwh: number | null): Promise<void> {
    harness.http.expectOne('/api/energy-use').flush({ months });
    harness.http.expectOne('/api/energy-price').flush({ perKwh, currency: 'EUR' });
    await harness.settle();
  }

  /** The table's rows, each cell's text with its spaces collapsed. */
  function table(): string[][] {
    return Array.from(harness.element().querySelectorAll('tr'), (row) =>
      Array.from(row.querySelectorAll('th, td'), (c) => c.textContent!.replace(/\s+/g, ' ').trim()),
    );
  }

  it('shows each month with what every device used and what it cost', async () => {
    const now = new Date().toISOString().slice(0, 7);
    await answer(
      [
        { month: now, device: 'pi', id: 'raspberry-pi', wattHours: 500 },
        { month: '2025-11', device: 'gone', id: 'nvidia-0', wattHours: 1000 },
        // The cores are within the package, so they are not counted twice.
        { month: '2025-11', device: 'local', id: 'rapl-0-0-core', wattHours: 4000 },
        { month: '2025-11', device: 'local', id: 'rapl-0-package-0', wattHours: 10000 },
        { month: '2025-11', device: 'local', id: 'rapl-0-2-dram', wattHours: 2000 },
        // A battery alone tells nothing of a month.
        { month: '2025-10', device: 'office-pc', id: 'battery-bat0', wattHours: 100 },
      ],
      0.5,
    );

    const rows = table();
    expect(rows[0]).toEqual(['Month', 'All devices', 'Host Hub', 'Pi', 'gone']);
    expect(rows[1][0]).toContain('so far');
    expect(rows[1].slice(1)).toEqual(['500 Wh €0.25', '–', '500 Wh €0.25', '–']);
    expect(rows[2]).toEqual(['November 2025', '13 kWh €6.50', '12 kWh €6.00', '–', '1 kWh €0.50']);
    expect(rows.length).toBe(3);
    expect(harness.element().textContent).toContain('current price of €0.50 per kWh');
  });

  it('shows the energy alone without a price, and no total for a single device', async () => {
    await answer([{ month: '2025-11', device: 'pi', id: 'raspberry-pi', wattHours: 2500 }], null);

    expect(table()).toEqual([
      ['Month', 'Pi'],
      ['November 2025', '2.5 kWh'],
    ]);
    expect(harness.element().textContent).toContain('Enter a price under Energy price');
  });

  it('says so when no device measured its power', async () => {
    await answer([], 0.5);
    expect(harness.element().textContent).toContain('No device has measured its power yet.');
  });

  it('says so when the energy cannot be read', async () => {
    harness.http
      .expectOne('/api/energy-use')
      .flush('', { status: 500, statusText: 'Internal Server Error' });
    await harness.settle();
    expect(harness.element().querySelector('[role="alert"]')!.textContent).toContain(
      'The energy use could not be read.',
    );
  });
});
