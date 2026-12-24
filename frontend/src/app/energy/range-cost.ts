import { I18n } from '../i18n/i18n';
import { ExtraItem } from '../metrics/extras';
import { History } from '../metrics/metrics';
import { EnergyPrice, energyCost, energyUsed, formatEnergy, formatMoney } from './energy-price';

/**
 * The energy a value of the power add-on used in the range of a history, or in the stretch `zoom`
 * of it, and what it cost, with a hint that tells how it was worked out; null for a value that is
 * no power, while no price was entered, and without the history. The energy is worked out from the
 * value's history, the same the chart draws.
 */
export function rangeCost(
  item: ExtraItem,
  history: History | null,
  price: EnergyPrice | null,
  zoom: { from: number; to: number } | null,
  i18n: I18n,
): { cost: string; hint: string } | null {
  if (item.unit !== 'watts' || !price || !history) {
    return null;
  }
  const series = history.series.find((s) => s.metric === `extra:power/${item.id}`);
  if (!series || history.stepSeconds <= 0) {
    return null;
  }
  const used = energyUsed(
    series.points,
    history.stepSeconds,
    zoom?.from ?? history.from,
    zoom?.to ?? history.to,
  );
  const cost = energyCost(used, price);
  if (cost === null) {
    return null;
  }
  const language = i18n.language();
  const energy = formatEnergy(used, language);
  return {
    cost: i18n.t('energy.inRange', {
      energy,
      cost: formatMoney(cost, price.currency, language),
    }),
    hint: i18n.t(zoom ? 'energy.inZoomHint' : 'energy.inRangeHint', {
      energy,
      price: formatMoney(price.perKwh ?? 0, price.currency, language, 4),
    }),
  };
}
