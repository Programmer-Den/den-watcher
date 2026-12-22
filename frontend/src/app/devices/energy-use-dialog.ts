import { formatDate } from '@angular/common';
import { HttpClient } from '@angular/common/http';
import { Component, computed, inject, signal } from '@angular/core';
import { MatButtonModule } from '@angular/material/button';
import {
  MatDialogActions,
  MatDialogClose,
  MatDialogContent,
  MatDialogTitle,
} from '@angular/material/dialog';

import {
  EnergyPriceService,
  devicePowerIds,
  energyCost,
  formatEnergy,
  formatMoney,
} from '../energy/energy-price';
import { I18n } from '../i18n/i18n';
import { DeviceService, deviceName } from './devices';

/** The energy one value of a device's power add-on used in a month, as GET /api/energy-use lists it. */
export interface MonthEnergy {
  /** The month in UTC, such as "2026-12". */
  month: string;
  device: string;
  /** The value's id in the power add-on, such as "raspberry-pi". */
  id: string;
  wattHours: number;
}

/** What one month's row shows: the energy in watt-hours of each device measured in it, by id. */
interface Row {
  month: string;
  devices: ReadonlyMap<string, number>;
  total: number;
}

/** The energy each device used per month, newest first, and what it costs at the price set. */
@Component({
  selector: 'app-energy-use-dialog',
  imports: [MatButtonModule, MatDialogActions, MatDialogClose, MatDialogContent, MatDialogTitle],
  template: `
    <h2 mat-dialog-title>{{ i18n.t('energyUse.title') }}</h2>
    <mat-dialog-content>
      @if (failed()) {
        <p role="alert">{{ i18n.t('energyUse.failed') }}</p>
      } @else if (rows(); as rows) {
        @if (rows.length === 0) {
          <p>{{ i18n.t('energyUse.empty') }}</p>
        } @else {
          <p>{{ i18n.t('energyUse.hint') }} {{ priceHint() }}</p>
          <!-- Scrolls sideways on its own, with the months kept in view. -->
          <div class="table">
            <table>
              <thead>
                <tr>
                  <th scope="col">{{ i18n.t('energyUse.month') }}</th>
                  @if (columns().length > 1) {
                    <th scope="col">{{ i18n.t('energyUse.total') }}</th>
                  }
                  @for (column of columns(); track column.id) {
                    <th scope="col">{{ column.name }}</th>
                  }
                </tr>
              </thead>
              <tbody>
                @for (row of rows; track row.month) {
                  <tr>
                    <th scope="row">
                      {{ monthName(row.month) }}
                      @if (row.month === thisMonth) {
                        <span class="note">{{ i18n.t('energyUse.soFar') }}</span>
                      }
                    </th>
                    @if (columns().length > 1) {
                      <td>
                        {{ energy(row.total) }}
                        <span class="note">{{ cost(row.total) }}</span>
                      </td>
                    }
                    @for (column of columns(); track column.id) {
                      @let used = row.devices.get(column.id);
                      <td>
                        @if (used === undefined) {
                          –
                        } @else {
                          {{ energy(used) }}
                          <span class="note">{{ cost(used) }}</span>
                        }
                      </td>
                    }
                  </tr>
                }
              </tbody>
            </table>
          </div>
        }
      } @else {
        <p>{{ i18n.t('dashboard.loading') }}</p>
      }
    </mat-dialog-content>
    <mat-dialog-actions>
      <button mat-button type="button" mat-dialog-close>{{ i18n.t('devicesDialog.close') }}</button>
    </mat-dialog-actions>
  `,
  styleUrl: './manage-dialog.css',
  styles: `
    mat-dialog-content {
      max-width: none;
    }
    mat-dialog-content > p {
      max-width: 32rem;
    }
    .table {
      overflow-x: auto;
      border: 1px solid var(--mat-sys-outline-variant);
      border-radius: var(--mat-sys-corner-medium);
    }
    table {
      width: 100%;
      border-collapse: collapse;
      font-variant-numeric: tabular-nums;
    }
    th,
    td {
      padding: 0.5rem 0.75rem;
      text-align: right;
      vertical-align: top;
      white-space: nowrap;
    }
    th {
      font: var(--mat-sys-title-small);
    }
    th:first-child {
      position: sticky;
      left: 0;
      background: var(--mat-sys-surface);
      text-align: left;
    }
    tbody tr {
      border-top: 1px solid var(--mat-sys-outline-variant);
    }
    .note {
      display: block;
      color: var(--mat-sys-on-surface-variant);
      font: var(--mat-sys-body-small);
    }
  `,
})
export class EnergyUseDialog {
  protected readonly i18n = inject(I18n);
  private readonly devices = inject(DeviceService);
  private readonly price = inject(EnergyPriceService);

  /** Null until read. */
  private readonly used = signal<MonthEnergy[] | null>(null);
  protected readonly failed = signal(false);
  /** The hub's months are in UTC. */
  protected readonly thisMonth = new Date().toISOString().slice(0, 7);

  protected readonly rows = computed(() => {
    const used = this.used();
    return used && monthRows(used);
  });

  /**
   * The devices with energy in any month, in the order of the list of devices; then those removed
   * with their history kept, whose id stands in for their name.
   */
  protected readonly columns = computed(() => {
    const measured = new Set((this.rows() ?? []).flatMap((row) => [...row.devices.keys()]));
    const listed = this.devices.devices().filter((d) => measured.delete(d.id));
    return [
      ...listed.map((d) => ({ id: d.id, name: deviceName(d, this.i18n) })),
      ...[...measured].sort().map((id) => ({ id, name: id })),
    ];
  });

  protected readonly priceHint = computed(() => {
    const price = this.price.price();
    return price?.perKwh == null
      ? this.i18n.t('energyUse.noPrice')
      : this.i18n.t('energyUse.atPrice', {
          price: formatMoney(price.perKwh, price.currency, this.i18n.language(), 4),
        });
  });

  constructor() {
    this.price.load();
    inject(HttpClient)
      .get<{ months: MonthEnergy[] }>('/api/energy-use')
      .subscribe({
        next: (answer) => this.used.set(answer.months),
        error: () => this.failed.set(true),
      });
  }

  protected monthName(month: string): string {
    return formatDate(`${month}-01T00:00:00Z`, 'LLLL y', this.i18n.language(), 'UTC');
  }

  protected energy(wattHours: number): string {
    return formatEnergy(wattHours, this.i18n.language());
  }

  protected cost(wattHours: number): string {
    const price = this.price.price();
    const cost = energyCost(wattHours, price);
    return price && cost !== null ? formatMoney(cost, price.currency, this.i18n.language()) : '';
  }
}

/** The rows of the table, from the energy of each value: each device's adds up as on the home page. */
function monthRows(used: MonthEnergy[]): Row[] {
  const months = groupBy(used, (u) => u.month);
  return [...months]
    .map(([month, ofMonth]) => {
      const devices = new Map<string, number>();
      for (const [device, values] of groupBy(ofMonth, (u) => u.device)) {
        const counted = devicePowerIds(values.map((v) => v.id));
        if (counted.length > 0) {
          devices.set(
            device,
            sum(values.filter((v) => counted.includes(v.id)).map((v) => v.wattHours)),
          );
        }
      }
      return { month, devices, total: sum([...devices.values()]) };
    })
    .filter((row) => row.devices.size > 0);
}

function groupBy(used: MonthEnergy[], key: (u: MonthEnergy) => string): Map<string, MonthEnergy[]> {
  const groups = new Map<string, MonthEnergy[]>();
  for (const u of used) {
    groups.set(key(u), [...(groups.get(key(u)) ?? []), u]);
  }
  return groups;
}

function sum(values: number[]): number {
  return values.reduce((total, value) => total + value, 0);
}
