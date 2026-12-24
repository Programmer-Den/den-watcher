import { formatDate, formatNumber } from '@angular/common';

import { AlertKind, AlertLevel } from '../alerts/alert';
import { throttlingText, worstLevel } from '../alerts/alerts';
import { Category, extraCategory, isDetailGroup } from '../dashboard/categories';
import { extraSections, hasDiskActivity, hottestFirst } from '../dashboard/cards';
import { Availability, Device, availablePercent, readByHub, switchedOff } from '../devices/devices';
import { Chart } from '../history/history';
import { I18n } from '../i18n/i18n';
import { MessageKey } from '../i18n/messages/en';
import { formatBytes } from '../metrics/bytes.pipe';
import { Extra, ExtraItem, extraLabel, extraValue, localized } from '../metrics/extras';
import {
  activeInterfaces,
  cpuDetail,
  deviceTime,
  formatDuration,
  formatUptime,
  linkDetails,
  loadAverageText,
  usedOfTotal,
  zoneLabel,
} from '../metrics/format';
import { Snapshot } from '../metrics/metrics';
import { systemFacts } from '../metrics/system';

/** What the tabs of a device's page are about, in their order. */
export const TOPICS = {
  phone: 'phoneUsage.title',
  cpu: 'dashboard.cpu',
  memory: 'dashboard.memory',
  storage: 'categories.storage',
  network: 'categories.network',
  temperature: 'categories.temperature',
  programs: 'categories.programs',
  other: 'categories.other',
  device: 'categories.device',
  map: 'categories.map',
} as const satisfies Record<string, MessageKey>;

export type TopicId = keyof typeof TOPICS;

/** One value with its label; `percent` draws a bar under it. */
export interface Row {
  /** What the values from here on belong to, such as a disk, where the block holds several. */
  section?: string;
  label: string;
  value: string;
  sub?: string;
  /** What `sub` means, as its tooltip. */
  hint?: string;
  percent?: number;
  level?: AlertLevel | null;
  /** The path of a disk, whose forecast shows under it. */
  disk?: string;
}

/** Values that belong together, with their charts. */
export interface Block {
  id: string;
  title: string;
  info?: string;
  rows: Row[];
  /** Values that say what they are themselves, such as "4 cores · 1.2 GHz". */
  lines?: string[];
  /** The usage of each core. */
  cores?: number[];
  charts: Chart[];
}

export interface Topic {
  id: TopicId;
  blocks: Block[];
  /** The blocks for experts, such as the kernel's counters. */
  details: Block[];
}

/** What a device's topics are made from. */
export interface TopicSource {
  device: Device;
  /** Null while the device does not answer; its charts up to its last reading show then. */
  snapshot: Snapshot | null;
  charts: ReadonlyMap<string, Chart[]>;
  availability: Availability | null;
  /** What a value of the power add-on used in the range shown, and what that cost. */
  cost: (item: ExtraItem) => { cost: string; hint: string } | null;
}

/** The topic of a category's card: the processor and the memory each have their own. */
function topicOf(category: Category, card: string): TopicId {
  if (category !== 'system') {
    return category;
  }
  return /^(extra:)?memory/.test(card) ? 'memory' : 'cpu';
}

/** Everything the hub knows about a device by topic, each value once; empty topics are left out. */
export function topicsOf(source: TopicSource, i18n: I18n): Topic[] {
  const { device, snapshot: s, charts, availability } = source;
  const language = i18n.language();
  const t = i18n.t.bind(i18n);
  const number = (value: number, digits = '1.0-1') => formatNumber(value, language, digits);
  const speed = (bytes: number) => `${formatBytes(bytes, language)}/s`;
  const alertOn = (kind: AlertKind, subject?: string) =>
    worstLevel(
      (device.alerts ?? []).filter(
        (a) => a.kind === kind && (subject === undefined || a.subject === subject),
      ),
    );
  const topics = new Map<TopicId, Topic>(
    (Object.keys(TOPICS) as TopicId[]).map((id) => [id, { id, blocks: [], details: [] }]),
  );
  const drawn = new Set<string>();
  const chartsOf = (matches: (card: string) => boolean) =>
    [...charts].flatMap(([card, all]) => {
      if (!matches(card)) {
        return [];
      }
      drawn.add(card);
      return all;
    });
  /** Adds the block of a card of the old page, with the chart of the same id. */
  const add = (
    topic: TopicId,
    id: string,
    title: MessageKey,
    block: Partial<Block>,
    info?: MessageKey,
  ) =>
    topics.get(topic)!.blocks.push({
      id,
      title: t(title),
      info: info && t(info),
      rows: [],
      charts: chartsOf((card) => card === id),
      ...block,
    });

  if (s && s.cpu.cores > 0) {
    const { cpu } = s;
    const lines = [cpuDetail(cpu, i18n)];
    if (cpu.loadAverage) {
      lines.push(loadAverageText(cpu.loadAverage, i18n));
    }
    if (cpu.processes) {
      lines.push(t('dashboard.processes', { ...cpu.processes }));
    }
    if (cpu.ioWaitPercent !== undefined) {
      lines.push(t('dashboard.ioWait', { percent: number(cpu.ioWaitPercent) }));
    }
    if (cpu.stealPercent) {
      lines.push(t('dashboard.steal', { percent: number(cpu.stealPercent) }));
    }
    const usage: Row = {
      label: t('dashboard.cpuUsage'),
      value: `${number(cpu.usagePercent)} %`,
      percent: cpu.usagePercent,
      level: alertOn('cpu'),
    };
    const block = { rows: [usage], lines, cores: cpu.coreUsagePercent };
    add('cpu', 'cpu', 'dashboard.cpu', block, 'dashboard.info.cpu');
  }
  if (s?.gpus?.length) {
    const rows = s.gpus.flatMap((g): Row[] => {
      const usage = {
        section: g.name,
        label: t('dashboard.usage'),
        value: `${number(g.usagePercent)} %`,
        percent: g.usagePercent,
      };
      const rows: Row[] = [usage];
      if (g.memoryTotalBytes) {
        const used = g.memoryUsedBytes ?? 0;
        const percent = (used / g.memoryTotalBytes) * 100;
        rows.push({
          label: t('dashboard.memory'),
          value: `${number(percent)} %`,
          sub: usedOfTotal(used, g.memoryTotalBytes, i18n),
          percent,
        });
      }
      if (g.celsius !== undefined) {
        rows.push({ label: t('dashboard.temperature'), value: `${number(g.celsius)} °C` });
      }
      return rows;
    });
    add('cpu', 'gpus', 'dashboard.gpu', { rows }, 'dashboard.info.gpu');
  }
  if (s && s.memory.totalBytes > 0) {
    const { memory } = s;
    const rows: Row[] = [
      {
        label: t('dashboard.memoryUsage'),
        value: `${number(memory.usedPercent)} %`,
        sub: usedOfTotal(memory.usedBytes, memory.totalBytes, i18n),
        percent: memory.usedPercent,
        level: alertOn('memory'),
      },
    ];
    if (memory.swap) {
      const { usedPercent: percent, usedBytes, totalBytes } = memory.swap;
      rows.push({
        label: t('dashboard.swap'),
        value: `${number(percent)} %`,
        sub: usedOfTotal(usedBytes, totalBytes, i18n),
        percent,
      });
    }
    const lines: string[] = [];
    if (memory.availableBytes) {
      const available = formatBytes(memory.availableBytes, language);
      lines.push(t('dashboard.available', { available }));
    }
    if (memory.cachedBytes) {
      lines.push(t('dashboard.cache', { cache: formatBytes(memory.cachedBytes, language) }));
    }
    add('memory', 'memory', 'dashboard.memory', { rows, lines }, 'dashboard.info.memory');
  }
  if (s && s.disks.length > 0) {
    const rows = s.disks.map((d): Row => ({
      label: d.path,
      value: `${number(d.usedPercent)} %`,
      sub: usedOfTotal(d.usedBytes, d.totalBytes, i18n),
      percent: d.usedPercent,
      level: alertOn('disk', d.path),
      disk: d.path,
    }));
    add('storage', 'disks', 'dashboard.disks', { rows }, 'dashboard.info.disks');
  }
  if (s && hasDiskActivity(s)) {
    const rows = s.disks
      .filter((d) => d.readBytesPerSecond !== undefined && d.writeBytesPerSecond !== undefined)
      .flatMap((d): Row[] => {
        const more: string[] = [];
        if (d.operationsPerSecond !== undefined) {
          const count = number(d.operationsPerSecond, '1.0-0');
          more.push(t('dashboard.diskOperations', { count }));
        }
        if (d.busyPercent !== undefined) {
          more.push(t('dashboard.diskBusy', { percent: number(d.busyPercent, '1.0-0') }));
        }
        if (d.latencyMs !== undefined) {
          more.push(t('dashboard.diskLatency', { ms: number(d.latencyMs) }));
        }
        return [
          { section: d.path, label: t('rows.read'), value: speed(d.readBytesPerSecond!) },
          { label: t('rows.written'), value: speed(d.writeBytesPerSecond!), sub: more.join(' · ') },
        ];
      });
    const info = 'dashboard.info.diskActivity';
    add('storage', 'diskActivity', 'dashboard.diskActivity', { rows }, info);
  }
  if (s && s.network.length > 0) {
    const { shown, idle } = activeInterfaces(s);
    const rows = shown.flatMap((n): Row[] => {
      const rows: Row[] = [
        {
          section: n.name,
          label: t('history.received'),
          value: speed(n.receiveBytesPerSecond),
          sub: `Σ ${formatBytes(n.receivedBytes, language)}`,
        },
        {
          label: t('history.sent'),
          value: speed(n.sendBytesPerSecond),
          sub: `Σ ${formatBytes(n.sentBytes, language)}`,
        },
      ];
      const link = linkDetails(n, i18n);
      if (link) {
        rows.push({ label: link, value: '' });
      }
      if (n.errors || n.dropped) {
        const counts = { errors: n.errors ?? 0, dropped: n.dropped ?? 0 };
        const hint = t('dashboard.networkProblemsHint');
        rows.push({ label: t('dashboard.networkProblems', counts), value: '', hint });
      }
      return rows;
    });
    const lines =
      idle > 0 ? [i18n.plural(idle, 'dashboard.idleHidden.one', 'dashboard.idleHidden.other')] : [];
    add('network', 'network', 'dashboard.network', { rows, lines }, 'dashboard.info.network');
  }
  if (s?.responseMilliseconds !== undefined) {
    const value = `${number(s.responseMilliseconds)} ms`;
    const rows = [{ label: t('dashboard.responseTime'), value }];
    add('network', 'connection', 'dashboard.connection', { rows }, 'dashboard.info.connection');
  }
  if (s && s.temperatures.length > 0) {
    const rows = hottestFirst(s.temperatures).map((x): Row => ({
      label: x.sensor,
      value: `${number(x.celsius)} °C`,
      level: alertOn('temperature', x.sensor),
    }));
    const info = 'dashboard.info.temperature';
    add('temperature', 'temperatures', 'dashboard.temperature', { rows }, info);
  }
  if (s?.fans?.length) {
    const rows = s.fans.map((f) => ({
      label: f.name,
      value: t('dashboard.rpm', { rpm: number(f.rpm, '1.0-0') }),
    }));
    add('temperature', 'fans', 'dashboard.fans', { rows }, 'dashboard.info.fans');
  }
  if (s?.battery) {
    const b = s.battery;
    const lines: string[] = [];
    if (b.watts) {
      const key = b.pluggedIn ? 'dashboard.batteryCharging' : 'dashboard.batteryDrawing';
      lines.push(t(key, { watts: number(b.watts) }));
    }
    if (b.healthPercent !== undefined) {
      lines.push(t('dashboard.batteryHealth', { percent: number(b.healthPercent, '1.0-0') }));
    }
    const charge: Row = {
      label: t('dashboard.batteryCharge'),
      value: `${number(b.percent, '1.0-0')} %`,
      sub: t(b.pluggedIn ? 'dashboard.pluggedIn' : 'dashboard.onBattery'),
      percent: b.percent,
    };
    const block = { rows: [charge], lines };
    add('temperature', 'battery', 'dashboard.battery', block, 'dashboard.info.battery');
  }
  if (s?.throttling) {
    const { now, sinceBoot } = s.throttling;
    const earlier = sinceBoot.filter((c) => !now.includes(c));
    const list = (all: typeof now) => all.map((c) => throttlingText(c, i18n)).join(', ');
    const lines = [
      ...(now.length ? [t('dashboard.throttlingNow', { conditions: list(now) })] : []),
      ...(earlier.length ? [t('dashboard.throttlingEarlier', { conditions: list(earlier) })] : []),
    ];
    const block = { lines: lines.length ? lines : [t('dashboard.powerNoProblems')] };
    add('temperature', 'throttling', 'dashboard.power', block, 'dashboard.info.power');
  }

  for (const group of s?.extras ?? []) {
    const id = `extra:${group.id}`;
    const topic = topics.get(topicOf(extraCategory(group.id), id))!;
    (isDetailGroup(group.id) ? topic.details : topic.blocks).push({
      id,
      title: localized(group.title, group.titles, language),
      info: group.description && localized(group.description, group.descriptions, language),
      rows: extraRows(group, source, i18n),
      charts: chartsOf((card) => card.startsWith(`${id}@`)),
    });
  }

  if (s?.timeZone) {
    const zone = s.timeZone;
    const rows = [
      {
        label: deviceTime(s.time, zone, 'fullDate', i18n),
        value: deviceTime(s.time, zone, 'shortTime', i18n),
        sub: zoneLabel(zone),
      },
    ];
    add('device', 'time', 'dashboard.time', { rows }, 'dashboard.info.time');
  }
  const showsUptime = !!s && (!readByHub(device) || s.uptimeSeconds > 0);
  if (showsUptime || availability) {
    const rows: Row[] = showsUptime
      ? [{ label: t('dashboard.uptime'), value: formatUptime(s.uptimeSeconds, i18n) }]
      : [];
    if (availability) {
      rows.push(...availabilityRows(availability, i18n));
    }
    const info = availability
      ? switchedOff(availability.kind)
        ? 'dashboard.info.usage'
        : 'dashboard.info.availability'
      : 'dashboard.info.uptime';
    const title = showsUptime ? 'dashboard.uptime' : 'dashboard.availability';
    add('device', 'uptime', title, { rows }, info);
  }
  const facts = systemFacts(s?.system ?? {}, s?.version).map((f) => ({
    label: t(f.label),
    value: f.value,
  }));
  if (device.address) {
    facts.push({ label: t('devicesDialog.address'), value: device.address });
  }
  if (facts.length > 0) {
    add('device', 'facts', 'dashboard.system', { rows: facts }, 'dashboard.info.system');
  }

  // Charts of values the device does not tell now, such as all of one that does not answer.
  for (const [card, all] of charts) {
    if (!drawn.has(card)) {
      const topic = topics.get(topicOf(all[0].category, card))!;
      topic.blocks.push({ id: card, title: all[0].title, rows: [], charts: all });
    }
  }
  return [...topics.values()].filter((topic) => topic.blocks.length + topic.details.length > 0);
}

/** The alerts whose kind is about a whole group of extras rather than one value. */
const GROUP_ALERTS: Record<string, AlertKind> = {
  'smart-checks': 'smart',
  'wifi-networks': 'wifi-lookalike',
};

function extraRows(group: Extra, { device, cost }: TopicSource, i18n: I18n): Row[] {
  const language = i18n.language();
  const kind = GROUP_ALERTS[group.id];
  const subjects = (device.alerts ?? []).filter((a) => a.kind === kind);
  return extraSections(group).flatMap(({ section, items }) =>
    items.map((item, i): Row => {
      const used = group.id === 'power' ? cost(item) : null;
      const label = extraLabel(item, language);
      const own = item.alert && (item.alert === 'critical' ? 'alert' : 'warning');
      return {
        section: i === 0 ? section : undefined,
        label,
        value: extraValue(item, language),
        sub: used?.cost,
        hint: used?.hint,
        percent: item.unit === 'percent' ? item.value : undefined,
        level:
          own ??
          worstLevel(subjects.filter((a) => !!a.subject && [section, label].includes(a.subject))),
      };
    }),
  );
}

/** How much of the time a device answered or was in use, and the last time it did not. */
function availabilityRows(a: Availability, i18n: I18n): Row[] {
  const off = switchedOff(a.kind);
  const date = (time: string) => formatDate(time, 'short', i18n.language());
  const duration = formatDuration(a.offlineSeconds, i18n);
  const key = off
    ? a.outages > 0
      ? 'dashboard.notInUseSince'
      : 'dashboard.alwaysInUseSince'
    : a.outages > 0
      ? 'dashboard.offlineSince'
      : 'dashboard.noOutageSince';
  const percent = availablePercent(a);
  const rows: Row[] = [
    {
      label: i18n.t(off ? 'dashboard.usage' : 'dashboard.availability'),
      value: `${formatNumber(percent, i18n.language(), '1.0-2')} %`,
      sub: i18n.t(key, { duration, date: date(a.since) }),
      percent,
    },
  ];
  if (a.lastOutage) {
    const { start, end } = a.lastOutage;
    const seconds = (Date.parse(end) - Date.parse(start)) / 1000;
    const count = off
      ? i18n.plural(a.outages, 'dashboard.offTimes.one', 'dashboard.offTimes.other')
      : i18n.plural(a.outages, 'dashboard.outages.one', 'dashboard.outages.other');
    const last = i18n.t(off ? 'dashboard.lastOff' : 'dashboard.lastOutage', {
      date: date(start),
      duration: formatDuration(seconds, i18n),
    });
    rows.push({ label: `${count} ${last}`, value: '' });
  }
  return rows;
}
