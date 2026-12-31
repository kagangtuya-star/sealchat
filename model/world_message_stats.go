package model

import (
	"cmp"
	"slices"

	"gorm.io/gorm"
)

// WorldMessageStatsTotals 是世界统计中总览与频道共用的五项聚合指标。
// TotalChars 恒等于 ICChars + OOCChars。
type WorldMessageStatsTotals struct {
	TotalChars  int64 `json:"totalChars" gorm:"column:total_chars"`
	ICChars     int64 `json:"icChars" gorm:"column:ic_chars"`
	OOCChars    int64 `json:"oocChars" gorm:"column:ooc_chars"`
	ICMessages  int64 `json:"icMessages" gorm:"column:ic_messages"`
	OOCMessages int64 `json:"oocMessages" gorm:"column:ooc_messages"`
}

// WorldMessageStatsChannel 是单个频道的聚合指标，不含任何个人维度。
type WorldMessageStatsChannel struct {
	ChannelID   string                  `json:"channelId"`
	ChannelName string                  `json:"channelName"`
	Archived    bool                    `json:"archived"`
	Stats       WorldMessageStatsTotals `json:"stats"`
}

// WorldMessageStatsDay 是按消息日期聚合的世界统计。
type WorldMessageStatsDay struct {
	Date string `json:"date" gorm:"column:date"`
	WorldMessageStatsTotals
}

// worldMessageStatsSelect 与 CountWorldMessages 相同：空 ic_mode 视为场内，大小写不敏感，非 ooc 均归场内。
func worldMessageStatsSelect(prefix string) string {
	lenExpr := visibleCharCountExpr("m.visible_char_count")
	modeExpr := "LOWER(COALESCE(NULLIF(m.ic_mode, ''), 'ic'))"
	return prefix +
		"COALESCE(SUM(" + lenExpr + "), 0) AS total_chars, " +
		"COALESCE(SUM(CASE WHEN " + modeExpr + " = 'ooc' THEN 0 ELSE " + lenExpr + " END), 0) AS ic_chars, " +
		"COALESCE(SUM(CASE WHEN " + modeExpr + " = 'ooc' THEN " + lenExpr + " ELSE 0 END), 0) AS ooc_chars, " +
		"COALESCE(SUM(CASE WHEN " + modeExpr + " = 'ooc' THEN 0 ELSE 1 END), 0) AS ic_messages, " +
		"COALESCE(SUM(CASE WHEN " + modeExpr + " = 'ooc' THEN 1 ELSE 0 END), 0) AS ooc_messages"
}

// worldStatsChannelScope 限定为世界内非私聊、未删除（含归档）的频道；讨论区不作为独立频道统计。
func worldStatsChannelScope(q *gorm.DB, worldID string) *gorm.DB {
	return q.Where("c.world_id = ? AND c.is_private = ? AND c.status IN ? AND COALESCE(c.discussion_parent_id, '') = ''",
		worldID, false, []string{ChannelStatusActive, ChannelStatusArchived})
}

func worldStatsMessageJoin(conn *gorm.DB) string {
	if conn.Dialector.Name() == "sqlite" && sqliteHistoryIndexesDB != nil && sqliteHistoryIndexesDB.Config.ConnPool == conn.Config.ConnPool {
		return "CROSS JOIN messages AS m INDEXED BY idx_messages_channel_created_at ON m.channel_id = c.id"
	}
	return "JOIN messages m ON m.channel_id = c.id"
}

// worldStatsMessageQuery 联表 channels 与 messages，并套用输入统计的消息计入规则。
func worldStatsMessageQuery(conn *gorm.DB, worldID string, includeImported bool) *gorm.DB {
	q := conn.Table("channels AS c").Joins(worldStatsMessageJoin(conn))
	q = worldStatsChannelScope(q, worldID)
	return applyInputStatsMessageRules(q, InputStatsFilter{IncludeImported: includeImported}, "m.")
}

// CountWorldMessageStats 汇总世界所有人在范围内频道的消息；排除删除、撤回消息，默认排除导入消息。
func CountWorldMessageStats(conn *gorm.DB, worldID string, includeImported bool) (WorldMessageStatsTotals, error) {
	return statsQuery(conn, "world_overview", func(c *gorm.DB) (WorldMessageStatsTotals, error) {
		var totals WorldMessageStatsTotals
		err := worldStatsMessageQuery(c, worldID, includeImported).
			Select(worldMessageStatsSelect("")).
			Scan(&totals).Error
		return totals, err
	})
}

// CountWorldMessageStatsByDay 与输入统计使用相同的数据库日期分组。
func CountWorldMessageStatsByDay(conn *gorm.DB, worldID string, includeImported bool) ([]WorldMessageStatsDay, error) {
	var dateExpr string
	switch conn.Dialector.Name() {
	case "sqlite":
		dateExpr = "strftime('%Y-%m-%d', m.created_at)"
	case "postgres":
		dateExpr = "TO_CHAR(m.created_at, 'YYYY-MM-DD')"
	default:
		dateExpr = "DATE_FORMAT(m.created_at, '%Y-%m-%d')"
	}
	return statsQuery(conn, "world_timeline", func(c *gorm.DB) ([]WorldMessageStatsDay, error) {
		points := make([]WorldMessageStatsDay, 0)
		err := worldStatsMessageQuery(c, worldID, includeImported).
			Select(worldMessageStatsSelect(dateExpr + " AS date, ")).
			Group(dateExpr).
			Order("date ASC").
			Scan(&points).Error
		return points, err
	})
}

// CountWorldMessageStatsByChannel 返回范围内全部频道（含零消息频道）的聚合，按总字数降序。
func CountWorldMessageStatsByChannel(conn *gorm.DB, worldID string, includeImported bool) ([]WorldMessageStatsChannel, error) {
	return statsQuery(conn, "world_channels", func(c *gorm.DB) ([]WorldMessageStatsChannel, error) {
		return countWorldMessageStatsByChannel(c, worldID, includeImported)
	})
}

func countWorldMessageStatsByChannel(conn *gorm.DB, worldID string, includeImported bool) ([]WorldMessageStatsChannel, error) {
	var channels []struct {
		ID     string
		Name   string
		Status string
	}
	if err := worldStatsChannelScope(conn.Table("channels AS c"), worldID).
		Select("c.id, c.name, c.status").
		Order("c.sort_order DESC").
		Order("c.id ASC").
		Scan(&channels).Error; err != nil {
		return nil, err
	}
	if len(channels) == 0 {
		return []WorldMessageStatsChannel{}, nil
	}

	var rows []struct {
		ChannelID string `gorm:"column:channel_id"`
		WorldMessageStatsTotals
	}
	if err := worldStatsMessageQuery(conn, worldID, includeImported).
		Select(worldMessageStatsSelect("c.id AS channel_id, ")).
		Group("c.id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	byChannel := make(map[string]WorldMessageStatsTotals, len(rows))
	for _, row := range rows {
		byChannel[row.ChannelID] = row.WorldMessageStatsTotals
	}

	items := make([]WorldMessageStatsChannel, 0, len(channels))
	for _, channel := range channels {
		items = append(items, WorldMessageStatsChannel{
			ChannelID:   channel.ID,
			ChannelName: channel.Name,
			Archived:    channel.Status == ChannelStatusArchived,
			Stats:       byChannel[channel.ID],
		})
	}
	// 稳定排序：总字数降序，同字数保持频道原有顺序。
	slices.SortStableFunc(items, func(a, b WorldMessageStatsChannel) int {
		return cmp.Compare(b.Stats.TotalChars, a.Stats.TotalChars)
	})
	return items, nil
}
