import { formatNumber } from '@angular/common';

import { AlertKind, AlertLevel } from '../alerts/alert';
import { worstLevel } from '../alerts/alerts';
import { Device, readByHub } from '../devices/devices';
import { devicePowerIds } from '../energy/energy-price';
import { I18n } from '../i18n/i18n';
import { formatBytes } from '../metrics/bytes.pipe';
import { formatExtra } from '../metrics/extras';
import { usedOfTotal } from '../metrics/format';
import { Snapshot } from '../metrics/metrics';
import { summarize } from '../metrics/summary';

/** One of the main values of a device, ready to show. */
export interface Vital {
  label: string;
  value: string;
  /** What the value goes with, such as the disk's path. */
  sub: string;
  /** How far a gauge or bar of it is filled, from 0 to 100. */
  percent: number;
  level: AlertLevel | null;
}

export type VitalId =
  | 'cpu'
  | 'memory'
  | 'battery'
  | 'disk'
  | 'temperature'
  | 'network'
  | 'clients'
  | 'power'
  | 'response';

export type Vitals = Partial<Record<VitalId, Vital>>;

/** The response time and number of clients that fill a gauge. */
const FULL_RESPONSE_MS = 100;
const FULL_CLIENTS = 50;

/** The main values a device tells, each left out where it does not. */
export function vitalsOf(device: Device, s: Snapshot, i18n: I18n): Vitals {
  const language = i18n.language();
  const vitals: Vitals = {};
  const alertOn = (kind: AlertKind, subject?: string) =>
    worstLevel(
      (device.alerts ?? []).filter(
        (a) => a.kind === kind && (subject === undefined || a.subject === subject),
      ),
    );
  const percent = (value: number) => `${formatNumber(value, language, '1.0-0')} %`;
  const put = (
    id: VitalId,
    label: string,
    value: string,
    filled = 0,
    sub = '',
    level: AlertLevel | null = null,
  ) => (vitals[id] = { label, value, sub, level, percent: Math.max(0, Math.min(100, filled)) });

  // The network of a device the hub reads counts only its internet connection.
  const main = summarize(s, readByHub(device));
  if (main.cpu !== undefined) {
    put('cpu', i18n.t('dashboard.cpu'), percent(main.cpu), main.cpu, '', alertOn('cpu'));
  }
  if (main.memory !== undefined) {
    const used = usedOfTotal(s.memory.usedBytes, s.memory.totalBytes, i18n);
    const label = i18n.t('dashboard.memory');
    put('memory', label, percent(main.memory), main.memory, used, alertOn('memory'));
  }
  if (s.battery) {
    const plugged = i18n.t(s.battery.pluggedIn ? 'dashboard.pluggedIn' : 'dashboard.onBattery');
    const charge = s.battery.percent;
    put('battery', i18n.t('dashboard.battery'), percent(charge), charge, plugged);
  }
  if (main.disk) {
    const { path, percent: used } = main.disk;
    put('disk', i18n.t('compare.disk'), percent(used), used, path, alertOn('disk', path));
  }
  if (main.temperature) {
    const { sensor, celsius } = main.temperature;
    const value = `${formatNumber(celsius, language, '1.0-0')} °C`;
    const level = alertOn('temperature');
    put('temperature', i18n.t('dashboard.temperature'), value, celsius, sensor, level);
  }
  if (main.network) {
    const speed = (bytes: number) => `${formatBytes(bytes, language)}/s`;
    const label = i18n.t(device.router ? 'glance.internet' : 'dashboard.network');
    put('network', label, `↓ ${speed(main.network.receive)}`, 0, `↑ ${speed(main.network.send)}`);
  }
  const items = (group: string) => s.extras?.find((e) => e.id === group)?.items ?? [];
  // A router counts the devices of the whole network, a node of its mesh those connected to it.
  const clients = (
    items('clients').find((i) => i.id === 'online') ??
    items('aimesh-node').find((i) => i.id === 'clients')
  )?.value;
  if (clients !== undefined) {
    const value = formatNumber(clients, language, '1.0-0');
    put('clients', i18n.t('glance.clients'), value, (clients / FULL_CLIENTS) * 100);
  }
  const power = items('power');
  const counted = new Set(devicePowerIds(power.map((i) => i.id)));
  const watts = power.filter((i) => counted.has(i.id) && i.value !== undefined);
  if (watts.length > 0) {
    const sum = watts.reduce((total, i) => total + (i.value ?? 0), 0);
    put('power', i18n.t('glance.power'), formatExtra(sum, 'watts', language));
  }
  const response =
    items('reachability').find((i) => i.unit === 'milliseconds')?.value ?? s.responseMilliseconds;
  if (response !== undefined) {
    const value = formatExtra(response, 'milliseconds', language);
    put('response', i18n.t('history.responseTime'), value, (response / FULL_RESPONSE_MS) * 100);
  }
  return vitals;
}

/** The values a device's eyes show: two for most, one for a router or check that tells only one. */
export function eyesOf(device: Device, vitals: Vitals): VitalId[] {
  const told = (...ids: VitalId[]) => ids.filter((id) => vitals[id]);
  const pair = told(...(device.kind === 'phone' ? PHONE_EYES : EYES));
  return pair.length > 0 ? pair : told('clients', 'response', 'battery').slice(0, 1);
}

const EYES: VitalId[] = ['cpu', 'memory'];
const PHONE_EYES: VitalId[] = ['battery', 'memory'];
