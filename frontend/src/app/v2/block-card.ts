import { NgTemplateOutlet } from '@angular/common';
import { Component, computed, inject, input } from '@angular/core';

import { CardInfo } from '../dashboard/card-info';
import { coreColumns } from '../dashboard/cards';
import { DiskForecast } from '../dashboard/disk-forecast';
import { ChartEvents } from '../history/chart-events';
import { HistoryStore } from '../history/history-store';
import { LineChart } from '../history/line-chart';
import { I18n } from '../i18n/i18n';
import { formatExtra } from '../metrics/extras';
import { Block } from './topics';

/** The most values a card shows before the rest folds away. */
const MOST_ROWS = 12;

/** One card of a device's page: its charts over the picked range, then its values. */
@Component({
  selector: 'app-block-card',
  imports: [CardInfo, DiskForecast, LineChart, NgTemplateOutlet],
  templateUrl: './block-card.html',
  styleUrl: './block-card.css',
})
export class BlockCard {
  readonly block = input.required<Block>();

  protected readonly i18n = inject(I18n);
  protected readonly store = inject(HistoryStore);
  protected readonly events = inject(ChartEvents);
  protected readonly coreColumns = coreColumns;

  protected readonly rows = computed(() => {
    const { rows } = this.block();
    // One or two rows are not worth a fold.
    const cut = rows.length > MOST_ROWS + 2 ? MOST_ROWS : rows.length;
    return { shown: rows.slice(0, cut), more: rows.slice(cut) };
  });

  protected coreText(core: number, usage: number): string {
    return this.i18n.t('dashboard.coreUsage', {
      core,
      usage: formatExtra(Math.round(usage), 'number', this.i18n.language()),
    });
  }
}
