import { formatDate, formatNumber } from '@angular/common';

import { I18n } from '../i18n/i18n';
import { formatBytes } from './bytes.pipe';
import { LoadAverage, NetworkInterface, Snapshot, TimeZone } from './metrics';

/** How much of a total is used, such as "2.8 GiB of 8.0 GiB". */
export function usedOfTotal(usedBytes: number, totalBytes: number, i18n: I18n): string {
  const language = i18n.language();
  return i18n.t('dashboard.usedOfTotal', {
    used: formatBytes(usedBytes, language),
    total: formatBytes(totalBytes, language),
  });
}

/** The cores of a CPU and its clock where the OS reports it, such as "4 cores · 1.2 GHz". */
export function cpuDetail(cpu: Snapshot['cpu'], i18n: I18n): string {
  const cores = i18n.plural(cpu.cores, 'dashboard.cores.one', 'dashboard.cores.other');
  return cpu.clockMHz
    ? `${cores} · ${formatNumber(cpu.clockMHz / 1000, i18n.language(), '1.1-1')} GHz`
    : cores;
}

/** The load average over 1, 5 and 15 minutes, such as "Load 0.34 · 0.34 · 0.33". */
export function loadAverageText(load: LoadAverage, i18n: I18n): string {
  const number = (value: number) => formatNumber(value, i18n.language(), '1.2-2');
  return i18n.t('dashboard.loadAverage', {
    one: number(load.one),
    five: number(load.five),
    fifteen: number(load.fifteen),
  });
}

/** An uptime as the page shows it: days and hours, or hours and minutes below a day. */
export function formatUptime(seconds: number, i18n: I18n): string {
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  return days > 0
    ? i18n.t('dashboard.uptimeDays', { days, hours })
    : i18n.t('dashboard.uptimeHours', { hours, minutes });
}

/** A length of time: seconds below a minute, minutes below an hour, else as an uptime. */
export function formatDuration(seconds: number, i18n: I18n): string {
  // Rounded first, so 59.6 s is a minute rather than 60 s.
  const rounded = Math.round(seconds);
  if (rounded < 60) {
    return i18n.t('dashboard.seconds', { seconds: rounded });
  }
  if (rounded < 3600) {
    return i18n.t('dashboard.minutes', { minutes: Math.floor(rounded / 60) });
  }
  return formatUptime(rounded, i18n);
}

/**
 * The interfaces that carried traffic since the machine started, busiest first, and how many
 * others are left out. Machines such as Windows PCs list many adapters that are never used.
 */
export function activeInterfaces(s: Snapshot): { shown: NetworkInterface[]; idle: number } {
  const total = (n: NetworkInterface) => n.receivedBytes + n.sentBytes;
  const shown = s.network
    .filter((n) => total(n) > 0)
    .sort((a, b) => total(b) - total(a) || a.name.localeCompare(b.name));
  return { shown, idle: s.network.length - shown.length };
}

/** The addresses of an interface and the speed it is connected at, as one line. */
export function linkDetails(n: NetworkInterface, i18n: I18n): string {
  const parts = [...(n.addresses ?? [])];
  if (n.linkMbps) {
    parts.push(
      n.linkMbps >= 1000
        ? i18n.t('dashboard.linkGbps', {
            speed: formatNumber(n.linkMbps / 1000, i18n.language(), '1.0-1'),
          })
        : i18n.t('dashboard.linkMbps', { speed: n.linkMbps }),
    );
  }
  return parts.join(' · ');
}

/** The time of a reading as the device's own clock shows it, in the device's time zone. */
export function deviceTime(time: string, zone: TimeZone, format: string, i18n: I18n): string {
  return formatDate(time, format, i18n.language(), offsetParts(zone.offsetSeconds).join(''));
}

/** The zone's name with its distance from UTC, such as "CEST (UTC+2)" or "IST (UTC+5:30)". */
export function zoneLabel(zone: TimeZone): string {
  if (zone.offsetSeconds === 0) {
    return 'UTC';
  }
  const [sign, hours, minutes] = offsetParts(zone.offsetSeconds);
  const offset = `UTC${sign}${Number(hours)}${minutes === '00' ? '' : `:${minutes}`}`;
  // Zones without a short name are named by their offset, such as "+03".
  return /^[+-]/.test(zone.name) ? offset : `${zone.name} (${offset})`;
}

/** The sign, hours and minutes of an offset from UTC, such as ["+", "02", "00"]. */
function offsetParts(seconds: number): [string, string, string] {
  const minutes = Math.abs(Math.round(seconds / 60));
  const pad = (n: number) => String(n).padStart(2, '0');
  return [seconds < 0 ? '-' : '+', pad(Math.floor(minutes / 60)), pad(minutes % 60)];
}
