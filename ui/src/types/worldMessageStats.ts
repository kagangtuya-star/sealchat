/** 世界统计：总览与频道共用的五项聚合指标（世界所有人合计，不含个人维度）。 */
export interface WorldMessageStatsTotals {
  totalChars: number;
  icChars: number;
  oocChars: number;
  icMessages: number;
  oocMessages: number;
}

/** 历史消息字数回填状态，沿用后台世界统计的口径。 */
export type WorldMessageStatsCharQuality = 'ready' | 'rebuilding' | 'incomplete' | 'failed';

export interface WorldMessageStatsQuery {
  includeImported?: boolean;
}

export interface WorldMessageStatsOverview {
  worldId: string;
  worldName: string;
  includeImported: boolean;
  generatedAt: number;
  dataQuality: { messageChars: WorldMessageStatsCharQuality };
  stats: WorldMessageStatsTotals;
}

export interface WorldMessageStatsChannelItem {
  channelId: string;
  channelName: string;
  archived: boolean;
  stats: WorldMessageStatsTotals;
}

export interface WorldMessageStatsByChannel {
  worldId: string;
  includeImported: boolean;
  generatedAt: number;
  dataQuality: { messageChars: WorldMessageStatsCharQuality };
  items: WorldMessageStatsChannelItem[];
}

export interface WorldMessageStatsDay extends WorldMessageStatsTotals {
  date: string;
}

export interface WorldMessageStatsTimeline {
  worldId: string;
  includeImported: boolean;
  items: WorldMessageStatsDay[];
}
