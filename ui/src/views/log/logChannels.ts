// 多频道来源片段与频道标识的纯函数。
// 规则与服务端 service/log_multi_channel.go 保持一致：channelIds 去重 1–8 个、首项等于 channelId，
// 单频道时折回旧格式（只有 channelId）；channelMarks 最多 64 项，key 必须是草稿用到的频道。
import type { LogChannelMark, LogDraft, LogSection, LogSourceSpec } from '@/types/log';

export const LOG_MAX_SECTION_CHANNELS = 8;
export const LOG_MAX_CHANNEL_MARKS = 64;
export const LOG_MAX_CHANNEL_MARK_LABEL = 40;
export const CHANNEL_COLOR_RE = /^#[0-9a-fA-F]{6}$/;

/** 取色器预设：与默认频道色并列提供；均为中等明度，浅色与深色主题下都可辨认。 */
export const CHANNEL_PRESET_COLORS = ['#d9534f', '#e8833a', '#c9a227', '#4caf50', '#26a69a', '#3f8ee8', '#7e57c2', '#d063a8'];

/** 片段来源的频道列表（唯一读取入口）；旧片段返回 [channelId]。 */
export const sectionChannels = (source: Pick<LogSourceSpec, 'channelId' | 'channelIds'> | null | undefined): string[] =>
  source?.channelIds?.length ? source.channelIds : source?.channelId ? [source.channelId] : [];

export const isMultiChannel = (source: Pick<LogSourceSpec, 'channelId' | 'channelIds'> | null | undefined) => sectionChannels(source).length > 1;

export const sectionHasChannel = (source: Pick<LogSourceSpec, 'channelId' | 'channelIds'>, channelId: string) =>
  sectionChannels(source).includes(channelId);

/** 写入频道列表：去重、截断到上限；只剩一个时回到旧格式（删除 channelIds）。 */
export const withSectionChannels = <T extends LogSourceSpec>(source: T, ids: string[]): T => {
  const list = [...new Set(ids.filter(Boolean))].slice(0, LOG_MAX_SECTION_CHANNELS);
  const next = { ...source, channelId: list[0] || '' } as T;
  if (list.length > 1) next.channelIds = list;
  else {
    delete next.channelIds;
    delete next.mergeMode;
  }
  return next;
};

export const draftUsesMultiChannel = (d: Pick<LogDraft, 'sections'>) => d.sections.some((s) => isMultiChannel(s.source));

/** 草稿各片段用到的频道（按片段顺序首次出现）。 */
export const draftChannels = (d: Pick<LogDraft, 'sections'>): string[] => {
  const out: string[] = [];
  for (const s of d.sections.slice().sort((a, b) => a.order - b.order)) {
    for (const id of sectionChannels(s.source)) if (!out.includes(id)) out.push(id);
  }
  return out;
};

/** 频道的稳定色相（UTF-16 码元），用于区分不同频道。 */
export const channelHue = (channelId: string) => {
  let h = 0;
  for (let i = 0; i < channelId.length; i++) h = (h * 31 + channelId.charCodeAt(i)) % 360;
  return h;
};

/** 默认频道色：hsl(hue 62% 52%) → #rrggbb；服务端 logDefaultChannelColor 使用同一公式。 */
export const channelDefaultColor = (channelId: string) => {
  const h = channelHue(channelId);
  const s = 0.62;
  const l = 0.52;
  const c = (1 - Math.abs(2 * l - 1)) * s;
  const hp = h / 60;
  const x = c * (1 - Math.abs((hp % 2) - 1));
  let r = 0;
  let g = 0;
  let b = 0;
  if (hp < 1) [r, g] = [c, x];
  else if (hp < 2) [r, g] = [x, c];
  else if (hp < 3) [g, b] = [c, x];
  else if (hp < 4) [g, b] = [x, c];
  else if (hp < 5) [r, b] = [x, c];
  else [r, b] = [c, x];
  const m = l - c / 2;
  const hex = (v: number) => Math.round((v + m) * 255).toString(16).padStart(2, '0');
  return `#${hex(r)}${hex(g)}${hex(b)}`;
};

/** 规范单条频道标识：去首尾空白，空字段删除；全空返回 null。 */
export const normalizeChannelMark = (mark: LogChannelMark | null | undefined): LogChannelMark | null => {
  const out: LogChannelMark = {};
  const label = (mark?.label || '').trim();
  const color = (mark?.color || '').trim();
  if (label) out.label = label;
  if (color) out.color = color.toLowerCase();
  return out.label || out.color ? out : null;
};

const hasControl = (s: string) => /[\u0000-\u001f\u007f-\u009f]/.test(s);

/** 与服务端 validateLogChannelMarks 相同的校验；合法返回空串。 */
export const validateChannelMarks = (d: Pick<LogDraft, 'sections' | 'channelMarks'>): string => {
  const marks = d.channelMarks;
  if (!marks) return '';
  const entries = Object.entries(marks);
  if (entries.length > LOG_MAX_CHANNEL_MARKS) return '频道标识数量超出上限';
  const used = new Set(draftChannels(d));
  for (const [id, mark] of entries) {
    if (!used.has(id)) return '频道标识引用了未使用的频道';
    if (!mark?.label && !mark?.color) return '频道标识为空';
    if (mark.color && !CHANNEL_COLOR_RE.test(mark.color)) return '频道颜色须为 #RRGGBB';
    if (mark.label && (mark.label.trim() !== mark.label || [...mark.label].length > LOG_MAX_CHANNEL_MARK_LABEL || hasControl(mark.label))) return '频道显示名无效';
  }
  return '';
};

/**
 * 保存前修剪：删除不再被任何片段使用的频道、空标识；映射为空时删除字段。
 * 原地修改（在 draftCtl.update 的 mutate 内或序列化前调用）。返回是否有改动。
 */
export const pruneChannelMarks = (d: Pick<LogDraft, 'sections' | 'channelMarks'>): boolean => {
  if (!d.channelMarks) return false;
  const used = new Set(draftChannels(d));
  let changed = false;
  const next: Record<string, LogChannelMark> = {};
  for (const [id, mark] of Object.entries(d.channelMarks)) {
    const clean = used.has(id) ? normalizeChannelMark(mark) : null;
    if (!clean) {
      changed = true;
      continue;
    }
    if (clean.label !== mark.label || clean.color !== mark.color) changed = true;
    next[id] = clean;
  }
  if (!Object.keys(next).length) {
    delete d.channelMarks;
    return true;
  }
  if (changed) d.channelMarks = next;
  return changed;
};

/** 在 mutate 内写入一条频道标识；mark 为空时删除该项。 */
export const setChannelMark = (d: Pick<LogDraft, 'channelMarks'>, channelId: string, mark: LogChannelMark | null) => {
  const clean = normalizeChannelMark(mark);
  const marks = { ...(d.channelMarks || {}) };
  if (clean) marks[channelId] = clean;
  else delete marks[channelId];
  if (Object.keys(marks).length) d.channelMarks = marks;
  else delete d.channelMarks;
};

export interface ResolvedChannelMark {
  id: string;
  label: string;
  color: string;
  customLabel: boolean;
  customColor: boolean;
}

/** 生效的频道显示名与颜色：自定义优先，否则频道原名与默认色。 */
export const resolveChannelMark = (
  d: Pick<LogDraft, 'channelMarks'> | null | undefined,
  channelId: string,
  channelName: (id: string) => string,
): ResolvedChannelMark => {
  const mark = d?.channelMarks?.[channelId];
  return {
    id: channelId,
    label: mark?.label || channelName(channelId) || '未知频道',
    color: mark?.color || channelDefaultColor(channelId),
    customLabel: !!mark?.label,
    customColor: !!mark?.color,
  };
};

export interface ChannelLegendEntry extends ResolvedChannelMark {
  count: number;
}

/** 片段图例：按 channelIds 顺序列出每个频道已加载的消息数。 */
export const channelLegend = (
  channels: string[],
  messageChannels: Iterable<string | null | undefined>,
  resolve: (id: string) => ResolvedChannelMark,
): ChannelLegendEntry[] => {
  const counts = new Map<string, number>(channels.map((id) => [id, 0]));
  for (const id of messageChannels) if (id && counts.has(id)) counts.set(id, (counts.get(id) || 0) + 1);
  return channels.map((id) => ({ ...resolve(id), count: counts.get(id) || 0 }));
};

/**
 * 合并时间线中“频道切换后的第一条消息”：返回这些消息的 id。
 * 第一条消息总是视为切换起点；元素等非消息项不打断频道连续性。
 */
export const channelRunStarts = (items: Array<{ id: string; channelId?: string | null }>): Set<string> => {
  const out = new Set<string>();
  let prev: string | null | undefined;
  for (const item of items) {
    if (!item.channelId) continue;
    if (item.channelId !== prev) out.add(item.id);
    prev = item.channelId;
  }
  return out;
};

/**
 * 同频道邻居：从 index 往 dir 方向找第一条同频道消息的下标；没有返回 -1。
 * 跨过其他频道的消息即是 visualStep 跳过他频道。
 */
export const sameChannelNeighbor = (channels: Array<string | null | undefined>, index: number, dir: -1 | 1): number => {
  const own = channels[index];
  if (!own) return -1;
  for (let i = index + dir; i >= 0 && i < channels.length; i += dir) if (channels[i] === own) return i;
  return -1;
};

/** 一组被选消息是否同属一个频道。 */
export const singleChannelOf = (channels: Array<string | null | undefined>): string | null => {
  const set = new Set(channels.filter(Boolean));
  return set.size === 1 ? ([...set][0] as string) : null;
};

/** 片段在图例/行内显示的频道堆叠点：最多 3 个，其余折叠为 +N。 */
export const stackedChannelDots = (channels: string[], max = 3) => ({
  shown: channels.slice(0, max),
  more: Math.max(0, channels.length - max),
});

export const CROSS_CHANNEL_TIP = '只能在同一频道的消息之间调整';

/** 片段的频道说明，用于悬停提示。 */
export const sectionChannelSummary = (s: Pick<LogSection, 'source'>, channelName: (id: string) => string) =>
  sectionChannels(s.source).map(channelName).join('、');
