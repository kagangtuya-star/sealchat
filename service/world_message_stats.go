package service

import (
	"fmt"
	"strings"
	"time"

	"sealchat/model"
)

// WorldMessageStatsQuery 是世界统计的请求范围；IncludeImported 默认 false，与输入统计一致。
type WorldMessageStatsQuery struct {
	WorldID         string
	UserID          string
	IncludeImported bool
}

type WorldMessageStatsOverview struct {
	WorldID         string                          `json:"worldId"`
	WorldName       string                          `json:"worldName"`
	IncludeImported bool                            `json:"includeImported"`
	GeneratedAt     int64                           `json:"generatedAt"`
	DataQuality     AdminWorldStatisticsDataQuality `json:"dataQuality"`
	Stats           model.WorldMessageStatsTotals   `json:"stats"`
}

type WorldMessageStatsByChannel struct {
	WorldID         string                           `json:"worldId"`
	IncludeImported bool                             `json:"includeImported"`
	GeneratedAt     int64                            `json:"generatedAt"`
	DataQuality     AdminWorldStatisticsDataQuality  `json:"dataQuality"`
	Items           []model.WorldMessageStatsChannel `json:"items"`
}

type WorldMessageStatsTimeline struct {
	WorldID         string                       `json:"worldId"`
	IncludeImported bool                         `json:"includeImported"`
	Items           []model.WorldMessageStatsDay `json:"items"`
}

// resolveWorldMessageStatsWorld 仅允许世界 owner/admin 查看；先校验权限，避免向非管理员暴露世界是否存在。
func resolveWorldMessageStatsWorld(query WorldMessageStatsQuery) (*model.WorldModel, error) {
	worldID := strings.TrimSpace(query.WorldID)
	userID := strings.TrimSpace(query.UserID)
	if worldID == "" {
		return nil, ErrWorldNotFound
	}
	if userID == "" || !IsWorldAdmin(worldID, userID) {
		return nil, ErrWorldPermission
	}
	world, err := GetWorldByID(worldID)
	if err != nil {
		return nil, err
	}
	if world.Status == "deleted" {
		return nil, ErrWorldNotFound
	}
	return world, nil
}

func worldMessageStatsDataQuality() (AdminWorldStatisticsDataQuality, error) {
	state, err := model.ReadMessageVisibleCharCountBackfillState(model.GetDB())
	if err != nil {
		return AdminWorldStatisticsDataQuality{}, fmt.Errorf("load visible character count backfill state: %w", err)
	}
	return AdminWorldStatisticsDataQuality{MessageChars: worldStatisticsMessageCharsQuality(state)}, nil
}

// GetWorldMessageStatsOverview 返回世界所有人的聚合字数与条数，不含个人维度。
func GetWorldMessageStatsOverview(query WorldMessageStatsQuery) (*WorldMessageStatsOverview, error) {
	world, err := resolveWorldMessageStatsWorld(query)
	if err != nil {
		return nil, err
	}
	quality, err := worldMessageStatsDataQuality()
	if err != nil {
		return nil, err
	}
	stats, err := model.CountWorldMessageStats(model.GetDB(), world.ID, query.IncludeImported)
	if err != nil {
		return nil, fmt.Errorf("count world message stats: %w", err)
	}
	return &WorldMessageStatsOverview{
		WorldID:         world.ID,
		WorldName:       world.Name,
		IncludeImported: query.IncludeImported,
		GeneratedAt:     time.Now().UnixMilli(),
		DataQuality:     quality,
		Stats:           stats,
	}, nil
}

// ListWorldMessageStatsByChannel 返回世界内各频道的聚合，频道范围与总览一致。
func ListWorldMessageStatsByChannel(query WorldMessageStatsQuery) (*WorldMessageStatsByChannel, error) {
	world, err := resolveWorldMessageStatsWorld(query)
	if err != nil {
		return nil, err
	}
	quality, err := worldMessageStatsDataQuality()
	if err != nil {
		return nil, err
	}
	items, err := model.CountWorldMessageStatsByChannel(model.GetDB(), world.ID, query.IncludeImported)
	if err != nil {
		return nil, fmt.Errorf("count world message stats by channel: %w", err)
	}
	return &WorldMessageStatsByChannel{
		WorldID:         world.ID,
		IncludeImported: query.IncludeImported,
		GeneratedAt:     time.Now().UnixMilli(),
		DataQuality:     quality,
		Items:           items,
	}, nil
}

// ListWorldMessageStatsByDay 返回世界每日聚合，权限和计入范围与总览相同。
func ListWorldMessageStatsByDay(query WorldMessageStatsQuery) (*WorldMessageStatsTimeline, error) {
	world, err := resolveWorldMessageStatsWorld(query)
	if err != nil {
		return nil, err
	}
	items, err := model.CountWorldMessageStatsByDay(model.GetDB(), world.ID, query.IncludeImported)
	if err != nil {
		return nil, fmt.Errorf("count world message stats by day: %w", err)
	}
	return &WorldMessageStatsTimeline{WorldID: world.ID, IncludeImported: query.IncludeImported, Items: items}, nil
}
