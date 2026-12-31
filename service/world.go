package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/samber/lo"
	"golang.org/x/text/width"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/protocol"
	"sealchat/utils"
)

var (
	ErrWorldNotFound              = errors.New("world not found")
	ErrWorldPermission            = errors.New("world permission denied")
	ErrWorldCreateForbidden       = errors.New("仅平台管理员可创建世界")
	ErrWorldInviteInvalid         = errors.New("world invite invalid")
	ErrWorldMemberInvalid         = errors.New("world member invalid")
	ErrWorldArchiveForbidden      = errors.New("无权归档该世界")
	ErrWorldOwnerImmutable        = errors.New("world owner immutable")
	ErrWorldOwnerTransferSelf     = errors.New("不能将世界所有权转移给自己")
	ErrWorldOwnerTransferTarget   = errors.New("目标用户不可作为世界拥有者")
	ErrWorldOwnerTransferConflict = errors.New("世界所有权状态已变更，请刷新后重试")
	ErrWorldDescriptionTooLong    = errors.New("世界简介不能超过100字（中文按1字、英文按0.5字计算）")
	ErrWorldSystemDefaultProtect  = errors.New("系统默认世界不可删除")
	ErrWorldObserverSlugInvalid   = errors.New("world observer slug invalid")
	ErrWorldObserverSlugConflict  = errors.New("world observer slug conflict")
	ErrWorldCursorThemeInvalid    = errors.New("世界鼠标样式无效")
	ErrWorldObserverLinkInvalid   = errors.New("world observer link invalid")
	ErrWorldDefaultDiceMode       = errors.New("world default dice mode invalid")
	ErrWorldDefaultDiceBotEmpty   = errors.New("world default dice bot required")
	ErrWorldDefaultDiceBotInvalid = errors.New("world default dice bot invalid")
	ErrWorldStickyNoteAppearance  = errors.New("world sticky note appearance invalid")
	ErrWorldCoverInvalid          = errors.New("世界封面无效")
)

var ErrWorldMessageSortBasisInvalid = errors.New("世界消息排序配置无效，仅支持 inherit / typing_start / send_time")

const (
	worldDescriptionMaxLength     = 100
	worldDescriptionMaxWidthUnits = worldDescriptionMaxLength * 2
)

var worldObserverSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{3,31}$`)

func worldObserverSlugValue(slug *string) string {
	if slug == nil {
		return ""
	}
	return strings.TrimSpace(*slug)
}

type WorldCreateParams struct {
	Name                      string
	Description               string
	Visibility                string
	Avatar                    string
	CoverAttachmentID         string
	ChannelDefaultDiceMode    string
	ChannelDefaultBotID       string
	ChannelDefaultBotIDs      []string
	ChannelDefaultEventBotIDs []string
}

type WorldUpdateParams struct {
	Name                                  string
	Description                           string
	Visibility                            string
	Avatar                                string
	EnforceMembership                     *bool
	MessageSortBasis                      *utils.MessageSortBasis `json:"messageSortBasis"`
	AllowAdminEditMessages                *bool
	AllowManageOtherUserChannelIdentities *bool
	AllowMemberEditKeywords               *bool
	AllowMemberAccessLogLayout            *bool `json:"allowMemberAccessLogLayout"`
	ExportRespectMessageVisibility        *bool `json:"exportRespectMessageVisibility"`
	AllowMemberExportMessages             *bool `json:"allowMemberExportMessages"`
	StrictWhisperPrivacy                  *bool
	ChannelDefaultDiceMode                *string
	ChannelDefaultBotID                   *string
	ChannelDefaultBotIDs                  *[]string
	ChannelDefaultEventBotIDs             *[]string
	CharacterCardBadgeTemplate            *string
	CursorTheme                           *utils.CursorThemeConfig
	ActionRibbonLayout                    *utils.WorldActionRibbonLayout `json:"actionRibbonLayout"`
	StickyNoteDefaultAppearance           *protocol.StickyNoteAppearance
	CoverAttachmentID                     *string `json:"coverAttachmentId"`
}

type WorldChannelDefaultDiceConfig struct {
	Mode         string
	PrimaryBotID string
	BoundBotIDs  []string
	EventBotIDs  []string
}

func normalizeWorldDescription(desc string) (string, error) {
	desc = strings.TrimSpace(desc)
	if countDisplayWidthUnits(desc) > worldDescriptionMaxWidthUnits {
		return "", ErrWorldDescriptionTooLong
	}
	return desc, nil
}

func countDisplayWidthUnits(text string) int {
	total := 0
	for _, r := range text {
		switch width.LookupRune(r).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			total += 2
		default:
			total++
		}
	}
	return total
}

func normalizeWorldBadgeTemplate(template string) (string, error) {
	template = strings.TrimSpace(template)
	if utf8.RuneCountInString(template) > 512 {
		return "", errors.New("徽章模板长度需在512个字符以内")
	}
	return template, nil
}

func normalizeWorldChannelDefaultDiceMode(mode string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(mode))
	if normalized == "" {
		return model.WorldChannelDefaultDiceModeBuiltin, nil
	}
	switch normalized {
	case model.WorldChannelDefaultDiceModeBuiltin, model.WorldChannelDefaultDiceModeBot, model.WorldChannelDefaultDiceModeDisabled:
		return normalized, nil
	default:
		return "", ErrWorldDefaultDiceMode
	}
}

func validateWorldDefaultBotID(botID string) (string, error) {
	trimmed := strings.TrimSpace(botID)
	if trimmed == "" {
		return "", nil
	}
	user := model.UserGet(trimmed)
	if user == nil || user.ID == "" || !user.IsBot {
		return "", ErrWorldDefaultDiceBotInvalid
	}
	return trimmed, nil
}

func validateWorldDefaultBotIDs(botIDs []string) ([]string, error) {
	normalized := NormalizeBotIDList(botIDs)
	out := make([]string, 0, len(normalized))
	for _, botID := range normalized {
		valid, err := validateWorldDefaultBotID(botID)
		if err != nil {
			return nil, err
		}
		if valid != "" {
			out = append(out, valid)
		}
	}
	return out, nil
}

func normalizeWorldChannelDefaultDiceConfig(mode string, primaryBotID string, boundBotIDs []string, eventBotIDs []string) (WorldChannelDefaultDiceConfig, error) {
	normalizedMode, err := normalizeWorldChannelDefaultDiceMode(mode)
	if err != nil {
		return WorldChannelDefaultDiceConfig{}, err
	}
	normalizedPrimary, err := validateWorldDefaultBotID(primaryBotID)
	if err != nil {
		return WorldChannelDefaultDiceConfig{}, err
	}
	normalizedBound, err := validateWorldDefaultBotIDs(boundBotIDs)
	if err != nil {
		return WorldChannelDefaultDiceConfig{}, err
	}
	normalizedEvent, err := validateWorldDefaultBotIDs(eventBotIDs)
	if err != nil {
		return WorldChannelDefaultDiceConfig{}, err
	}
	if normalizedMode != model.WorldChannelDefaultDiceModeBot {
		return WorldChannelDefaultDiceConfig{Mode: normalizedMode}, nil
	}
	if normalizedPrimary == "" {
		return WorldChannelDefaultDiceConfig{}, ErrWorldDefaultDiceBotEmpty
	}
	if len(normalizedBound) == 0 {
		normalizedBound = []string{normalizedPrimary}
	} else if !lo.Contains(normalizedBound, normalizedPrimary) {
		normalizedBound = append(normalizedBound, normalizedPrimary)
	}
	boundSet := map[string]struct{}{}
	for _, id := range normalizedBound {
		boundSet[id] = struct{}{}
	}
	filteredEvent := make([]string, 0, len(normalizedEvent))
	for _, id := range normalizedEvent {
		if _, ok := boundSet[id]; ok {
			filteredEvent = append(filteredEvent, id)
		}
	}
	if len(filteredEvent) == 0 {
		filteredEvent = append(filteredEvent, normalizedBound...)
	} else if !lo.Contains(filteredEvent, normalizedPrimary) {
		filteredEvent = append(filteredEvent, normalizedPrimary)
	}
	return WorldChannelDefaultDiceConfig{
		Mode:         normalizedMode,
		PrimaryBotID: normalizedPrimary,
		BoundBotIDs:  normalizedBound,
		EventBotIDs:  filteredEvent,
	}, nil
}

func ResolveWorldChannelDefaultDiceConfig(worldID string) (WorldChannelDefaultDiceConfig, error) {
	world, err := GetWorldByID(worldID)
	if err != nil {
		return WorldChannelDefaultDiceConfig{}, err
	}
	return normalizeWorldChannelDefaultDiceConfig(
		world.ChannelDefaultDiceMode,
		world.ChannelDefaultBotID,
		world.GetChannelDefaultBotIDs(),
		world.GetChannelDefaultEventBotIDs(),
	)
}

func ApplyWorldChannelDefaultDiceConfig(channelID string, config WorldChannelDefaultDiceConfig) error {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return errors.New("频道ID不能为空")
	}
	normalizedConfig, err := normalizeWorldChannelDefaultDiceConfig(
		config.Mode,
		config.PrimaryBotID,
		config.BoundBotIDs,
		config.EventBotIDs,
	)
	if err != nil {
		return err
	}
	if normalizedConfig.Mode != model.WorldChannelDefaultDiceModeBot {
		if normalizedConfig.Mode == model.WorldChannelDefaultDiceModeDisabled {
			return model.GetDB().Model(&model.ChannelModel{}).
				Where("id = ?", channelID).
				Updates(map[string]any{
					"built_in_dice_enabled": false,
					"bot_feature_enabled":   false,
					"primary_bot_id":        "",
					"event_bot_ids_json":    "",
					"updated_at":            time.Now(),
				}).Error
		}
		return model.GetDB().Model(&model.ChannelModel{}).
			Where("id = ?", channelID).
			Updates(map[string]any{
				"built_in_dice_enabled": true,
				"bot_feature_enabled":   false,
				"primary_bot_id":        "",
				"event_bot_ids_json":    "",
				"updated_at":            time.Now(),
			}).Error
	}
	roleID := fmt.Sprintf("ch-%s-bot", channelID)
	encodedEventBotIDs, err := EncodeBotIDListJSON(normalizedConfig.EventBotIDs)
	if err != nil {
		return err
	}
	tx := model.GetDB().Begin()
	if tx.Error != nil {
		return tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()
	if err := tx.Model(&model.ChannelModel{}).
		Where("id = ?", channelID).
		Updates(map[string]any{
			"built_in_dice_enabled": false,
			"bot_feature_enabled":   true,
			"primary_bot_id":        normalizedConfig.PrimaryBotID,
			"event_bot_ids_json":    encodedEventBotIDs,
			"updated_at":            time.Now(),
		}).Error; err != nil {
		tx.Rollback()
		return err
	}
	for _, botID := range normalizedConfig.BoundBotIDs {
		mapping := &model.UserRoleMappingModel{
			UserID:   botID,
			RoleID:   roleID,
			RoleType: "channel",
		}
		mapping.Init()
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(mapping).Error; err != nil {
			tx.Rollback()
			return err
		}
	}
	if err := tx.Commit().Error; err != nil {
		return err
	}
	for _, botID := range normalizedConfig.BoundBotIDs {
		if err := EnsureBotChannelIdentity(botID, channelID); err != nil {
			return err
		}
	}
	return nil
}

func normalizeWorldObserverSlug(slug string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(slug))
	if normalized == "" {
		return "", nil
	}
	if !worldObserverSlugPattern.MatchString(normalized) {
		return "", ErrWorldObserverSlugInvalid
	}
	return normalized, nil
}

func isWorldUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := err.Error()
	if strings.Contains(msg, "UNIQUE constraint failed") {
		return true
	}
	if strings.Contains(msg, "Error 1062") || strings.Contains(msg, "Duplicate entry") {
		return true
	}
	if strings.Contains(msg, "SQLSTATE 23505") || strings.Contains(msg, "duplicate key value") {
		return true
	}
	return false
}

func pickWorldObserverEntryChannelID(world *model.WorldModel) string {
	if world == nil || strings.TrimSpace(world.ID) == "" {
		return ""
	}
	defaultChannelID := strings.TrimSpace(world.DefaultChannelID)
	channels, err := ChannelListByWorld(world.ID)
	if err != nil {
		return ""
	}
	for _, channel := range channels {
		if channel == nil || strings.TrimSpace(channel.ID) == "" || channel.ID == defaultChannelID {
			continue
		}
		return channel.ID
	}
	if defaultChannelID != "" {
		if channel, err := CanObserverAccessChannel(defaultChannelID, world.ID); err == nil && channel != nil && strings.TrimSpace(channel.ID) != "" {
			return channel.ID
		}
	}
	return ""
}

func WorldObserverLinkGet(worldID, actorID string) (string, bool, error) {
	world, err := GetWorldByID(worldID)
	if err != nil {
		return "", false, err
	}
	if !IsWorldAdmin(worldID, actorID) {
		return "", false, ErrWorldPermission
	}
	slug := worldObserverSlugValue(world.ObserverSlug)
	if slug == "" {
		return "", false, nil
	}
	return slug, world.ObserverEnabled, nil
}

func WorldObserverLinkUpdate(worldID, actorID, slug string, enabled bool) (*model.WorldModel, error) {
	_, err := GetWorldByID(worldID)
	if err != nil {
		return nil, err
	}
	if !IsWorldAdmin(worldID, actorID) {
		return nil, ErrWorldPermission
	}
	normalizedSlug, err := normalizeWorldObserverSlug(slug)
	if err != nil {
		return nil, err
	}
	if enabled {
		if normalizedSlug == "" {
			return nil, ErrWorldObserverSlugInvalid
		}
	}
	updates := map[string]any{
		"updated_at":       time.Now(),
		"observer_enabled": enabled,
	}
	if normalizedSlug == "" {
		updates["observer_slug"] = nil
		updates["observer_enabled"] = false
	} else {
		updates["observer_slug"] = normalizedSlug
	}
	if err := model.GetDB().Model(&model.WorldModel{}).Where("id = ?", worldID).Updates(updates).Error; err != nil {
		if isWorldUniqueConstraintError(err) {
			return nil, ErrWorldObserverSlugConflict
		}
		return nil, err
	}
	return GetWorldByID(worldID)
}

func ResolveWorldObserverLink(slug string) (*model.WorldModel, string, error) {
	normalizedSlug, err := normalizeWorldObserverSlug(slug)
	if err != nil || normalizedSlug == "" {
		return nil, "", ErrWorldObserverLinkInvalid
	}
	var world model.WorldModel
	if err := model.GetDB().Where("observer_slug = ? AND status = ?", normalizedSlug, "active").Limit(1).Find(&world).Error; err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(world.ID) == "" {
		return nil, "", ErrWorldObserverLinkInvalid
	}
	if !world.ObserverEnabled {
		return nil, "", ErrWorldObserverLinkInvalid
	}
	channelID := pickWorldObserverEntryChannelID(&world)
	return &world, channelID, nil
}

func GetOrCreateDefaultWorld() (*model.WorldModel, error) {
	return model.GetOrCreateDefaultWorld()
}

func BootstrapDefaultWorldForOwner(ownerID string) (*model.WorldModel, error) {
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return nil, errors.New("owner_id required")
	}
	world, err := GetOrCreateDefaultWorld()
	if err != nil {
		return nil, err
	}
	if world.Visibility != model.WorldVisibilityPublic || (world.OwnerID != "" && world.OwnerID != ownerID) {
		return nil, ErrWorldPermission
	}
	if err := bootstrapWorldWithOwner(world, ownerID); err != nil {
		return nil, err
	}
	return world, nil
}

func bootstrapWorldWithOwner(world *model.WorldModel, ownerID string) error {
	if world == nil || strings.TrimSpace(world.ID) == "" {
		return errors.New("invalid world")
	}
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return errors.New("owner_id required")
	}
	db := model.GetDB()
	updates := map[string]any{}
	if strings.TrimSpace(world.OwnerID) == "" {
		updates["owner_id"] = ownerID
	}
	if strings.TrimSpace(world.Name) == "" || world.Name == "默认世界" {
		updates["name"] = "公共世界"
	}
	if strings.TrimSpace(world.Description) == "" {
		updates["description"] = "系统自动创建的默认世界"
	}
	if strings.TrimSpace(world.Visibility) == "" {
		updates["visibility"] = model.WorldVisibilityPublic
	}
	if len(updates) > 0 {
		updates["updated_at"] = time.Now()
		if err := db.Model(&model.WorldModel{}).Where("id = ? AND (COALESCE(owner_id, '') = '' OR owner_id = ?)", world.ID, ownerID).Updates(updates).Error; err != nil {
			return err
		}
		if err := db.Where("id = ?", world.ID).Limit(1).Find(world).Error; err != nil {
			return err
		}
	}
	if world.OwnerID != ownerID {
		return ErrWorldPermission
	}
	if err := ensureWorldOwnerRole(world.ID, ownerID); err != nil {
		return err
	}
	return ensureWorldDefaultChannel(world, ownerID)
}

func ensureWorldOwnerRole(worldID, ownerID string) error {
	db := model.GetDB()
	var member model.WorldMemberModel
	if err := db.Where("world_id = ? AND user_id = ?", worldID, ownerID).Limit(1).Find(&member).Error; err != nil {
		return err
	}
	if member.ID == "" {
		_, err := WorldJoin(worldID, ownerID, model.WorldRoleOwner)
		return err
	}
	if member.Role != model.WorldRoleOwner {
		return db.Model(&model.WorldMemberModel{}).Where("id = ?", member.ID).Update("role", model.WorldRoleOwner).Error
	}
	return nil
}

func RepairDefaultWorldChannel() error {
	world, err := GetOrCreateDefaultWorld()
	if err != nil {
		return err
	}
	// 空库由首个用户注册时初始化；不能为历史私有世界自动创建公开频道。
	if world.Visibility != model.WorldVisibilityPublic || world.OwnerID == "" || !IsWorldOwner(world.ID, world.OwnerID) {
		_, err := model.RepairWorldDefaultChannel(model.GetDB(), world)
		return err
	}
	return ensureWorldDefaultChannel(world, world.OwnerID)
}

func ensureWorldDefaultChannel(world *model.WorldModel, ownerID string) error {
	if world == nil || strings.TrimSpace(world.ID) == "" {
		return errors.New("invalid world")
	}
	db := model.GetDB()
	if found, err := model.RepairWorldDefaultChannel(db, world); err != nil || found {
		return err
	}
	name := strings.TrimSpace(world.Name)
	if name == "" {
		name = "公共世界"
	}
	channelName := fmt.Sprintf("%s大厅", name)
	channel := ChannelNew(utils.NewID(), "public", channelName, world.ID, ownerID, "")
	if channel == nil || channel.ID == "" {
		return errors.New("failed to create default channel")
	}
	var count int64
	if err := db.Model(&model.ChannelModel{}).Where("id = ? AND world_id = ? AND status = ?", channel.ID, world.ID, model.ChannelStatusActive).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return errors.New("default channel was not persisted")
	}
	world.DefaultChannelID = channel.ID
	return db.Model(&model.WorldModel{}).Where("id = ?", world.ID).Update("default_channel_id", channel.ID).Error
}

func GetWorldByID(worldID string) (*model.WorldModel, error) {
	if strings.TrimSpace(worldID) == "" {
		return nil, ErrWorldNotFound
	}
	var world model.WorldModel
	if err := model.GetDB().Where("id = ?", worldID).Limit(1).Find(&world).Error; err != nil {
		return nil, err
	}
	if world.ID == "" {
		return nil, ErrWorldNotFound
	}
	return &world, nil
}

func ResolveMessageSortBasisForWorld(worldID string) utils.MessageSortBasis {
	if worldID = strings.TrimSpace(worldID); worldID != "" && model.GetDB() != nil {
		var world model.WorldModel
		if err := model.GetDB().Select("message_sort_basis").Where("id = ?", worldID).Limit(1).Find(&world).Error; err == nil {
			switch world.MessageSortBasis {
			case utils.MessageSortBasisTypingStart, utils.MessageSortBasisSendTime:
				return world.MessageSortBasis
			}
		}
	}
	return model.DefaultWorldMessageSortBasis()
}

func ResolveMessageSortBasisForChannel(channel *model.ChannelModel) utils.MessageSortBasis {
	if channel == nil || channel.IsPrivate {
		return model.DefaultWorldMessageSortBasis()
	}
	return ResolveMessageSortBasisForWorld(channel.WorldID)
}

func WorldCreate(ownerID string, params WorldCreateParams) (*model.WorldModel, *model.ChannelModel, error) {
	// 检查是否允许非平台管理员创建世界
	config := utils.GetConfig()
	if config != nil && !config.Audio.AllowNonAdminCreateWorld {
		if !pm.CanWithSystemRole(ownerID, pm.PermModAdmin) {
			return nil, nil, ErrWorldCreateForbidden
		}
	}
	name := strings.TrimSpace(params.Name)
	if name == "" {
		return nil, nil, errors.New("世界名称不能为空")
	}
	description, err := normalizeWorldDescription(params.Description)
	if err != nil {
		return nil, nil, err
	}
	visibility := params.Visibility
	if visibility == "" {
		visibility = model.WorldVisibilityPublic
	}
	normalizedDefaultDiceConfig, err := normalizeWorldChannelDefaultDiceConfig(
		params.ChannelDefaultDiceMode,
		params.ChannelDefaultBotID,
		params.ChannelDefaultBotIDs,
		params.ChannelDefaultEventBotIDs,
	)
	if err != nil {
		return nil, nil, err
	}
	coverRef, coverID, err := normalizeWorldCoverAttachment("", ownerID, "", params.CoverAttachmentID)
	if err != nil {
		return nil, nil, err
	}
	world := &model.WorldModel{
		Name:                    name,
		Description:             description,
		Avatar:                  params.Avatar,
		CoverAttachmentID:       coverRef,
		Visibility:              visibility,
		OwnerID:                 ownerID,
		EnforceMembership:       false,
		AllowMemberEditKeywords: false,
		StrictWhisperPrivacy:    true,
		ChannelDefaultDiceMode:  normalizedDefaultDiceConfig.Mode,
		ChannelDefaultBotID:     normalizedDefaultDiceConfig.PrimaryBotID,
		Status:                  "active",
	}
	world.ChannelDefaultBotIDsJSON, _ = EncodeBotIDListJSON(normalizedDefaultDiceConfig.BoundBotIDs)
	world.ChannelDefaultEventBotIDsJSON, _ = EncodeBotIDListJSON(normalizedDefaultDiceConfig.EventBotIDs)
	db := model.GetDB()
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(world).Error; err != nil {
			return err
		}
		if coverID != "" {
			// Claim the unbound temporary upload atomically with world creation.
			result := tx.Model(&model.AttachmentModel{}).
				Where("id = ? AND user_id = ? AND root_id = ? AND root_id_type = ? AND is_temp = ?",
					coverID, ownerID, "", worldCoverAttachmentRootType, true).
				Updates(map[string]interface{}{"root_id": world.ID, "is_temp": false})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrWorldCoverInvalid
			}
		}
		member := &model.WorldMemberModel{
			WorldID:  world.ID,
			UserID:   ownerID,
			Role:     model.WorldRoleOwner,
			JoinedAt: time.Now(),
		}
		if err := tx.Create(member).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	channelName := fmt.Sprintf("%s大厅", name)
	defaultChannel := ChannelNew(utils.NewID(), "public", channelName, world.ID, ownerID, "")
	if defaultChannel != nil {
		if normalizedDefaultDiceConfig.Mode != model.WorldChannelDefaultDiceModeBuiltin {
			if err := ApplyWorldChannelDefaultDiceConfig(defaultChannel.ID, normalizedDefaultDiceConfig); err == nil {
				defaultChannel.BuiltInDiceEnabled = normalizedDefaultDiceConfig.Mode == model.WorldChannelDefaultDiceModeBuiltin
				defaultChannel.BotFeatureEnabled = normalizedDefaultDiceConfig.Mode == model.WorldChannelDefaultDiceModeBot
				defaultChannel.PrimaryBotID = normalizedDefaultDiceConfig.PrimaryBotID
				defaultChannel.EventBotIDsJSON, _ = EncodeBotIDListJSON(normalizedDefaultDiceConfig.EventBotIDs)
			}
		}
		_ = db.Model(&model.WorldModel{}).
			Where("id = ?", world.ID).
			Update("default_channel_id", defaultChannel.ID).Error
	}
	return world, defaultChannel, nil
}

func WorldUpdate(worldID, actorID string, params WorldUpdateParams) (*model.WorldModel, error) {
	world := &model.WorldModel{}
	if err := model.GetDB().Where("id = ? AND status = ?", worldID, "active").Limit(1).Find(world).Error; err != nil {
		return nil, err
	}
	if world.ID == "" {
		return nil, ErrWorldNotFound
	}
	if !IsWorldAdmin(worldID, actorID) {
		return nil, ErrWorldPermission
	}
	updates := map[string]interface{}{}
	if name := strings.TrimSpace(params.Name); name != "" {
		updates["name"] = name
	}
	if params.Description != "" {
		description, err := normalizeWorldDescription(params.Description)
		if err != nil {
			return nil, err
		}
		updates["description"] = description
	}
	if params.Avatar != "" {
		updates["avatar"] = params.Avatar
	}
	if params.Visibility != "" {
		visibility := strings.ToLower(strings.TrimSpace(params.Visibility))
		updates["visibility"] = visibility
	}
	if params.EnforceMembership != nil {
		updates["enforce_membership"] = *params.EnforceMembership
	}
	if params.MessageSortBasis != nil {
		switch *params.MessageSortBasis {
		case model.WorldMessageSortBasisInherit, utils.MessageSortBasisTypingStart, utils.MessageSortBasisSendTime:
			updates["message_sort_basis"] = *params.MessageSortBasis
		default:
			return nil, ErrWorldMessageSortBasisInvalid
		}
	}
	if params.AllowAdminEditMessages != nil {
		updates["allow_admin_edit_messages"] = *params.AllowAdminEditMessages
	}
	if params.AllowManageOtherUserChannelIdentities != nil {
		updates["allow_manage_other_user_channel_identities"] = *params.AllowManageOtherUserChannelIdentities
	}
	if params.AllowMemberEditKeywords != nil {
		updates["allow_member_edit_keywords"] = *params.AllowMemberEditKeywords
	}
	if params.AllowMemberAccessLogLayout != nil {
		updates["allow_member_access_log_layout"] = *params.AllowMemberAccessLogLayout
	}
	if params.StrictWhisperPrivacy != nil {
		updates["strict_whisper_privacy"] = *params.StrictWhisperPrivacy
	}
	if params.ExportRespectMessageVisibility != nil {
		updates["export_respect_message_visibility"] = *params.ExportRespectMessageVisibility
	}
	if params.AllowMemberExportMessages != nil {
		updates["allow_member_export_messages"] = *params.AllowMemberExportMessages
	}
	if params.ChannelDefaultDiceMode != nil || params.ChannelDefaultBotID != nil || params.ChannelDefaultBotIDs != nil || params.ChannelDefaultEventBotIDs != nil {
		nextMode := world.ChannelDefaultDiceMode
		if params.ChannelDefaultDiceMode != nil {
			nextMode = *params.ChannelDefaultDiceMode
		}
		nextPrimaryBotID := world.ChannelDefaultBotID
		if params.ChannelDefaultBotID != nil {
			nextPrimaryBotID = *params.ChannelDefaultBotID
		}
		nextBoundBotIDs := world.GetChannelDefaultBotIDs()
		if params.ChannelDefaultBotIDs != nil {
			nextBoundBotIDs = *params.ChannelDefaultBotIDs
		}
		nextEventBotIDs := world.GetChannelDefaultEventBotIDs()
		if params.ChannelDefaultEventBotIDs != nil {
			nextEventBotIDs = *params.ChannelDefaultEventBotIDs
		}
		nextConfig, err := normalizeWorldChannelDefaultDiceConfig(nextMode, nextPrimaryBotID, nextBoundBotIDs, nextEventBotIDs)
		if err != nil {
			return nil, err
		}
		encodedBoundBotIDs, err := EncodeBotIDListJSON(nextConfig.BoundBotIDs)
		if err != nil {
			return nil, err
		}
		encodedEventBotIDs, err := EncodeBotIDListJSON(nextConfig.EventBotIDs)
		if err != nil {
			return nil, err
		}
		updates["channel_default_dice_mode"] = nextConfig.Mode
		updates["channel_default_bot_id"] = nextConfig.PrimaryBotID
		updates["channel_default_bot_ids_json"] = encodedBoundBotIDs
		updates["channel_default_event_bot_ids_json"] = encodedEventBotIDs
	}
	if params.CharacterCardBadgeTemplate != nil {
		template, err := normalizeWorldBadgeTemplate(*params.CharacterCardBadgeTemplate)
		if err != nil {
			return nil, err
		}
		updates["character_card_badge_template"] = template
	}
	if params.CursorTheme != nil {
		if err := utils.ValidateCursorThemeConfig(*params.CursorTheme, true); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrWorldCursorThemeInvalid, err)
		}
		normalized := utils.NormalizeCursorThemeConfig(*params.CursorTheme, true)
		if err := validateWorldCursorThemeAttachments(worldID, actorID, normalized); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrWorldCursorThemeInvalid, err)
		}
		raw, err := json.Marshal(normalized)
		if err != nil {
			return nil, err
		}
		updates["cursor_theme_json"] = string(raw)
	}
	if params.ActionRibbonLayout != nil {
		raw, err := json.Marshal(utils.NormalizeWorldActionRibbonLayout(*params.ActionRibbonLayout))
		if err != nil {
			return nil, err
		}
		updates["action_ribbon_layout_json"] = string(raw)
	}
	if params.StickyNoteDefaultAppearance != nil {
		if err := ValidateStickyNoteAppearanceForWorld(worldID, actorID, params.StickyNoteDefaultAppearance); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrWorldStickyNoteAppearance, err)
		}
		raw, err := json.Marshal(params.StickyNoteDefaultAppearance)
		if err != nil {
			return nil, err
		}
		updates["sticky_note_default_appearance_json"] = string(raw)
	}
	confirmCoverID := ""
	if params.CoverAttachmentID != nil {
		coverRef, attachmentID, err := normalizeWorldCoverAttachment(worldID, actorID, world.CoverAttachmentID, *params.CoverAttachmentID)
		if err != nil {
			return nil, err
		}
		if coverRef != world.CoverAttachmentID {
			updates["cover_attachment_id"] = coverRef
			confirmCoverID = attachmentID
		}
	}
	if len(updates) > 0 {
		updates["updated_at"] = time.Now()
		if confirmCoverID != "" {
			// Keep the world reference and attachment confirmation atomic. Replaced/cleared
			// cover uploads are intentionally retained as durable attachments.
			if err := model.GetDB().Transaction(func(tx *gorm.DB) error {
				if err := tx.Model(world).Updates(updates).Error; err != nil {
					return err
				}
				return tx.Model(&model.AttachmentModel{}).
					Where("id = ?", confirmCoverID).
					Update("is_temp", false).Error
			}); err != nil {
				return nil, err
			}
		} else if err := model.GetDB().Model(world).Updates(updates).Error; err != nil {
			return nil, err
		}
	}
	if err := model.GetDB().Where("id = ? AND status = ?", worldID, "active").Limit(1).Find(world).Error; err != nil {
		return nil, err
	}
	return world, nil
}

const worldCoverAttachmentRootType = "world_cover"

// normalizeWorldCoverAttachment 校验封面附件并返回持久化引用（id:xxx）与附件 ID。
// 保持当前值不变时跳过校验；新封面必须是当前操作者为该世界上传的受支持的封面媒体。
func normalizeWorldCoverAttachment(worldID, actorID, current, raw string) (string, string, error) {
	attachmentID := strings.TrimPrefix(strings.TrimSpace(raw), "id:")
	if attachmentID == "" {
		return "", "", nil
	}
	ref := "id:" + attachmentID
	if ref == current {
		return ref, "", nil
	}
	attachment, err := ResolveAttachment(attachmentID)
	if err != nil {
		return "", "", err
	}
	if attachment == nil || attachment.ID != attachmentID {
		return "", "", fmt.Errorf("%w: 封面附件不存在", ErrWorldCoverInvalid)
	}
	mimeType := strings.ToLower(strings.TrimSpace(attachment.MimeType))
	switch mimeType {
	case "image/png", "image/jpeg", "image/webp", "image/gif", "image/avif", "video/webm":
	default:
		return "", "", fmt.Errorf("%w: 封面媒体格式不受支持", ErrWorldCoverInvalid)
	}
	if attachment.UserID != actorID || attachment.RootIDType != worldCoverAttachmentRootType || attachment.RootID != worldID {
		return "", "", fmt.Errorf("%w: 封面附件不属于当前世界", ErrWorldCoverInvalid)
	}
	return ref, attachment.ID, nil
}

func WorldDelete(worldID, actorID string) error {
	db := model.GetDB()
	// 先检查世界是否存在
	var world model.WorldModel
	if err := db.Where("id = ?", worldID).Limit(1).Find(&world).Error; err != nil {
		return err
	}
	if world.ID == "" {
		return ErrWorldNotFound
	}
	// 检查是否为系统默认世界
	if world.IsSystemDefault {
		return ErrWorldSystemDefaultProtect
	}
	// 最后检查权限
	if !IsWorldOwner(worldID, actorID) {
		return ErrWorldPermission
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.WorldModel{}).
			Where("id = ?", worldID).
			Updates(map[string]any{"status": "archived", "updated_at": time.Now()}).Error; err != nil {
			return err
		}
		if err := tx.Where("world_id = ?", worldID).Delete(&model.WorldMemberModel{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.ChannelModel{}).
			Where("world_id = ?", worldID).
			Updates(map[string]any{"status": "archived", "updated_at": time.Now()}).Error; err != nil {
			return err
		}
		if err := archiveTheaterRoomsByWorld(tx, worldID); err != nil {
			return err
		}
		if err := queueTheaterResourcesByWorld(tx, worldID); err != nil {
			return err
		}
		if err := tx.Model(&model.WorldInviteModel{}).
			Where("world_id = ?", worldID).
			Updates(map[string]any{"status": "archived", "updated_at": time.Now()}).Error; err != nil {
			return err
		}
		if err := tx.Where("world_id = ?", worldID).Delete(&model.WorldFavoriteModel{}).Error; err != nil {
			return err
		}
		if err := tx.Where("world_id = ?", worldID).Delete(&model.WorldArchiveModel{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.MessageModel{}).
			Where("channel_id IN (?)", tx.Table("channels").Select("id").Where("world_id = ?", worldID)).
			Updates(map[string]any{"is_archived": true, "archived_at": time.Now(), "archive_reason": "world_deleted"}).Error; err != nil {
			return err
		}
		if err := ArchiveAnnouncementsByScope(tx, model.AnnouncementScopeWorld, worldID); err != nil {
			return err
		}
		if err := archiveWorldClues(tx, worldID); err != nil {
			return err
		}
		if err := CleanupWorldClueBoardsForWorld(tx, worldID); err != nil {
			return err
		}
		return nil
	})
	if err == nil {
		// Archive keeps app config and storage; it only stops execution.
		StopChannelAppWorld(worldID)
	}
	return err
}

func WorldJoin(worldID, userID, role string) (*model.WorldMemberModel, error) {
	return worldJoin(worldID, userID, role, false)
}

// JoinDefaultWorld 注册时只允许自动加入仍然公开的系统默认世界。
func JoinDefaultWorld(userID string) error {
	world, err := GetOrCreateDefaultWorld()
	if err != nil || world.Visibility != model.WorldVisibilityPublic {
		return err
	}
	_, err = worldJoin(world.ID, userID, model.WorldRoleMember, true)
	return err
}

func worldJoin(worldID, userID, role string, autoJoin bool) (*model.WorldMemberModel, error) {
	role = normalizeWorldRole(role)
	db := model.GetDB()
	var world model.WorldModel
	if err := db.Where("id = ? AND status = ?", worldID, "active").Limit(1).Find(&world).Error; err != nil {
		return nil, err
	}
	if world.ID == "" {
		return nil, ErrWorldNotFound
	}
	member := &model.WorldMemberModel{}
	if err := db.Where("world_id = ? AND user_id = ?", worldID, userID).Limit(1).Find(member).Error; err != nil {
		return nil, err
	}
	if member.ID != "" {
		// 重复加入（包括重复消费邀请）不重新解释已有频道授权。
		return member, nil
	}
	member = &model.WorldMemberModel{
		WorldID:  worldID,
		UserID:   userID,
		Role:     role,
		JoinedAt: time.Now(),
	}
	prepareWorldSpectatorRoles(worldID, role)
	if err := db.Transaction(func(tx *gorm.DB) error {
		if autoJoin {
			var current model.WorldModel
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("id = ? AND status = ? AND is_system_default = ? AND visibility = ?", worldID, "active", true, model.WorldVisibilityPublic).
				Take(&current).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(member).Error; err != nil {
			return err
		}
		if err := ensureWorldChannelMembershipsTx(tx, worldID, userID); err != nil {
			return err
		}
		return syncWorldChannelRolesTx(tx, worldID, userID, role)
	}); err != nil {
		return nil, err
	}
	finishWorldChannelIdentitySync(worldID, userID)
	return member, nil
}

func WorldLeave(worldID, userID string) error {
	if IsWorldOwner(worldID, userID) {
		return errors.New("世界拥有者无法退出，请先转移所有权或删除世界")
	}
	db := model.GetDB()
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("world_id = ? AND user_id = ?", worldID, userID).Delete(&model.WorldMemberModel{}).Error; err != nil {
			return err
		}
		if err := removeWorldChannelMemberships(tx, worldID, userID); err != nil {
			return err
		}
		if err := tx.Where("world_id = ? AND user_id = ?", worldID, userID).Delete(&model.WorldFavoriteModel{}).Error; err != nil {
			return err
		}
		if err := tx.Where("world_id = ? AND user_id = ?", worldID, userID).Delete(&model.WorldArchiveModel{}).Error; err != nil {
			return err
		}
		if err := cleanupWorldCluesForMember(tx, worldID, userID); err != nil {
			return err
		}
		if err := CleanupWorldClueBoardForMember(tx, worldID, userID); err != nil {
			return err
		}
		return nil
	})
}

func IsWorldOwner(worldID, userID string) bool {
	return worldRoleEquals(worldID, userID, model.WorldRoleOwner)
}

func IsWorldAdmin(worldID, userID string) bool {
	if worldRoleEquals(worldID, userID, model.WorldRoleOwner) {
		return true
	}
	return worldRoleEquals(worldID, userID, model.WorldRoleAdmin)
}

func IsWorldMember(worldID, userID string) bool {
	return worldRoleEquals(worldID, userID, "")
}

func ListManagedWorldIDs(userID string) ([]string, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return []string{}, nil
	}
	ids := map[string]struct{}{}
	var ownedWorlds []model.WorldModel
	if err := model.GetDB().
		Where("owner_id = ? AND status = ?", userID, "active").
		Find(&ownedWorlds).Error; err != nil {
		return nil, err
	}
	for _, world := range ownedWorlds {
		if strings.TrimSpace(world.ID) != "" {
			ids[world.ID] = struct{}{}
		}
	}

	var memberships []model.WorldMemberModel
	if err := model.GetDB().
		Where("user_id = ? AND role IN ?", userID, []string{model.WorldRoleOwner, model.WorldRoleAdmin}).
		Find(&memberships).Error; err != nil {
		return nil, err
	}
	for _, member := range memberships {
		if strings.TrimSpace(member.WorldID) != "" {
			ids[member.WorldID] = struct{}{}
		}
	}

	out := make([]string, 0, len(ids))
	for id := range ids {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

func getActiveWorldMember(worldID, userID string) (*model.WorldMemberModel, error) {
	db := model.GetDB()

	var world model.WorldModel
	if err := db.Where("id = ? AND status = ?", worldID, "active").Limit(1).Find(&world).Error; err != nil {
		return nil, err
	}
	if world.ID == "" {
		return nil, ErrWorldNotFound
	}

	var member model.WorldMemberModel
	if err := db.Where("world_id = ? AND user_id = ?", worldID, userID).Limit(1).Find(&member).Error; err != nil {
		return nil, err
	}
	if member.ID == "" {
		return nil, ErrWorldArchiveForbidden
	}
	return &member, nil
}

func WorldArchiveSet(worldID, userID string, archived bool) error {
	if _, err := getActiveWorldMember(worldID, userID); err != nil {
		return err
	}

	db := model.GetDB()
	if !archived {
		return db.Where("world_id = ? AND user_id = ?", worldID, userID).Delete(&model.WorldArchiveModel{}).Error
	}

	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "world_id"}},
		DoNothing: true,
	}).Create(&model.WorldArchiveModel{
		WorldID: worldID,
		UserID:  userID,
	}).Error
}

func ListWorldArchives(userID string) ([]string, error) {
	var rows []model.WorldArchiveModel
	if err := model.GetDB().Where("user_id = ?", userID).Order("archived_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.WorldID != "" {
			ids = append(ids, row.WorldID)
		}
	}
	return ids, nil
}

func worldRoleEquals(worldID, userID, role string) bool {
	var member model.WorldMemberModel
	err := model.GetDB().Where("world_id = ? AND user_id = ?", worldID, userID).Limit(1).Find(&member).Error
	if err != nil || member.ID == "" {
		return false
	}
	if role == "" {
		return true
	}
	return member.Role == role
}

func ListWorldMembers(worldID string, limit int) ([]*model.WorldMemberModel, error) {
	if limit <= 0 {
		limit = 20
	}
	var members []*model.WorldMemberModel
	err := model.GetDB().Where("world_id = ?", worldID).
		Order("joined_at asc").
		Limit(limit).
		Find(&members).Error
	return members, err
}

type WorldMemberDetail struct {
	ID       string    `json:"id"`
	WorldID  string    `json:"worldId"`
	UserID   string    `json:"userId"`
	Role     string    `json:"role"`
	JoinedAt time.Time `json:"joinedAt"`
	Username string    `json:"username"`
	Nickname string    `json:"nickname"`
	Avatar   string    `json:"avatar"`
	IsBot    bool      `json:"isBot"`
	Disabled bool      `json:"disabled"`
}

// WorldAdminSummary is the minimal identity returned to trusted Embed callers.
// It intentionally omits internal role/user fields beyond owner/admin role.
type WorldAdminSummary struct {
	UserID      string `json:"userId"`
	DisplayName string `json:"displayName"`
	Avatar      string `json:"avatar,omitempty"`
	Role        string `json:"role"`
}

func ListWorldAdminSummaries(worldID string) ([]*WorldAdminSummary, error) {
	worldID = strings.TrimSpace(worldID)
	if worldID == "" {
		return []*WorldAdminSummary{}, nil
	}
	var rows []struct {
		UserID   string
		Role     string
		Username string
		Nickname string
		Avatar   string
	}
	if err := model.GetDB().Table("world_members AS wm").
		Select("wm.user_id, wm.role, u.username, u.nickname, u.avatar").
		Joins("LEFT JOIN users u ON u.id = wm.user_id").
		Where("wm.world_id = ? AND wm.role IN ?", worldID, []string{model.WorldRoleOwner, model.WorldRoleAdmin}).
		Order("wm.joined_at asc").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	admins := make([]*WorldAdminSummary, 0, len(rows))
	for _, row := range rows {
		userID := strings.TrimSpace(row.UserID)
		if userID == "" {
			continue
		}
		displayName := strings.TrimSpace(row.Nickname)
		if displayName == "" {
			displayName = strings.TrimSpace(row.Username)
		}
		if displayName == "" {
			displayName = userID
		}
		role := model.WorldRoleAdmin
		if row.Role == model.WorldRoleOwner {
			role = model.WorldRoleOwner
		}
		admins = append(admins, &WorldAdminSummary{
			UserID:      userID,
			DisplayName: displayName,
			Avatar:      strings.TrimSpace(row.Avatar),
			Role:        role,
		})
	}
	return admins, nil
}

func ListWorldMembersDetail(worldID string, page, pageSize int, keyword string) ([]*WorldMemberDetail, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	db := model.GetDB()
	query := db.Table("world_members AS wm").
		Select("wm.id, wm.world_id, wm.user_id, wm.role, wm.joined_at, u.username, u.nickname, u.avatar, u.is_bot, u.disabled, u.deleted_at").
		Joins("LEFT JOIN users u ON u.id = wm.user_id").
		Where("wm.world_id = ?", worldID)
	keyword = strings.TrimSpace(keyword)
	if keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("wm.user_id LIKE ? OR u.username LIKE ? OR u.nickname LIKE ?", like, like, like)
	}
	var total int64
	if err := query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	offset := (page - 1) * pageSize
	var rows []struct {
		ID        string
		WorldID   string
		UserID    string
		Role      string
		JoinedAt  time.Time
		Username  string
		Nickname  string
		Avatar    string
		IsBot     *bool
		Disabled  *bool
		DeletedAt *time.Time
	}
	if err := query.Order("wm.joined_at asc").
		Offset(offset).
		Limit(pageSize).
		Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	result := make([]*WorldMemberDetail, 0, len(rows))
	for _, row := range rows {
		isBot := row.IsBot != nil && *row.IsBot
		disabled := (row.Disabled != nil && *row.Disabled) || row.DeletedAt != nil
		result = append(result, &WorldMemberDetail{
			ID:       row.ID,
			WorldID:  row.WorldID,
			UserID:   row.UserID,
			Role:     row.Role,
			JoinedAt: row.JoinedAt,
			Username: row.Username,
			Nickname: row.Nickname,
			Avatar:   row.Avatar,
			IsBot:    isBot,
			Disabled: disabled,
		})
	}
	return result, total, nil
}

func ensureWorldChannelMembershipsTx(tx *gorm.DB, worldID, userID string) error {
	var channels []*model.ChannelModel
	err := tx.Where("world_id = ? AND status = ? AND is_private = ?", worldID, "active", false).Find(&channels).Error
	if err != nil {
		return err
	}
	for _, ch := range channels {
		if ch == nil || strings.TrimSpace(ch.ID) == "" {
			continue
		}
		var member model.MemberModel
		if err := tx.Where("user_id = ? AND channel_id = ?", userID, ch.ID).Limit(1).Find(&member).Error; err != nil {
			return err
		}
		if member.ID == "" {
			if err := tx.Create(&model.MemberModel{UserID: userID, ChannelID: ch.ID}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func ListWorldFavorites(userID string) ([]string, error) {
	return model.ListWorldFavoriteIDs(userID)
}

func ToggleWorldFavorite(worldID, userID string, favorite bool) ([]string, error) {
	worldID = strings.TrimSpace(worldID)
	if worldID == "" {
		return nil, ErrWorldNotFound
	}
	if !IsWorldMember(worldID, userID) {
		return nil, ErrWorldPermission
	}
	if err := model.SetWorldFavorite(worldID, userID, favorite); err != nil {
		return nil, err
	}
	return model.ListWorldFavoriteIDs(userID)
}

func WorldRemoveMember(worldID, actorID, targetUserID string) error {
	if strings.TrimSpace(targetUserID) == "" {
		return ErrWorldMemberInvalid
	}
	if !IsWorldAdmin(worldID, actorID) {
		return ErrWorldPermission
	}
	if IsWorldOwner(worldID, targetUserID) {
		return ErrWorldOwnerImmutable
	}
	return WorldLeave(worldID, targetUserID)
}

func WorldUpdateMemberRole(worldID, actorID, targetUserID, role string) error {
	role = strings.TrimSpace(role)
	if role != model.WorldRoleAdmin && role != model.WorldRoleMember && role != model.WorldRoleSpectator {
		return ErrWorldMemberInvalid
	}
	if !IsWorldAdmin(worldID, actorID) {
		return ErrWorldPermission
	}
	if IsWorldOwner(worldID, targetUserID) {
		return ErrWorldOwnerImmutable
	}
	prepareWorldSpectatorRoles(worldID, role)
	err := model.GetDB().Transaction(func(tx *gorm.DB) error {
		// 实际更新取得成员行写锁，后续授权同步与世界角色一起提交。
		res := tx.Model(&model.WorldMemberModel{}).
			Where("world_id = ? AND user_id = ? AND role <> ?", worldID, targetUserID, model.WorldRoleOwner).
			Updates(map[string]any{"role": role, "updated_at": time.Now()})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			// MySQL 在值未变化时可能返回 0；同角色更新仍应当幂等成功。
			var member model.WorldMemberModel
			if err := tx.Where("world_id = ? AND user_id = ? AND role <> ?", worldID, targetUserID, model.WorldRoleOwner).
				First(&member).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrWorldMemberInvalid
				}
				return err
			}
		}
		if role == model.WorldRoleSpectator {
			// 显式转为旁观者仍撤销读写/管理角色，保留原有降权语义。
			channelIDs := tx.Model(&model.ChannelModel{}).Select("id").
				Where("world_id = ? AND is_private = ?", worldID, false)
			roleIDs := tx.Model(&model.ChannelRoleModel{}).Select("id").
				Where("channel_id IN (?)", channelIDs).
				Where("id LIKE ? OR id LIKE ?", "%-admin", "%-member")
			if err := tx.Where("user_id = ? AND role_id IN (?)", targetUserID, roleIDs).
				Delete(&model.UserRoleMappingModel{}).Error; err != nil {
				return err
			}
		}
		return syncWorldChannelRolesTx(tx, worldID, targetUserID, role)
	})
	if err != nil {
		return err
	}
	finishWorldChannelIdentitySync(worldID, targetUserID)
	return nil
}

// WorldTransferOwner 原子转移世界所有权：更新 worlds.owner_id，将新拥有者在 world_members 中的角色置为 owner，
// 旧拥有者（及任何历史残留 owner 行）降为 admin，并确保同一世界内始终仅存在一个 owner。
func WorldTransferOwner(worldID, actorID, targetUserID string) (*model.WorldModel, error) {
	worldID = strings.TrimSpace(worldID)
	actorID = strings.TrimSpace(actorID)
	targetUserID = strings.TrimSpace(targetUserID)
	if worldID == "" {
		return nil, ErrWorldNotFound
	}
	if actorID == "" {
		return nil, ErrWorldPermission
	}
	if targetUserID == "" {
		return nil, ErrWorldMemberInvalid
	}
	if targetUserID == actorID {
		return nil, ErrWorldOwnerTransferSelf
	}

	var updatedWorld model.WorldModel
	err := model.GetDB().Transaction(func(tx *gorm.DB) error {
		var world model.WorldModel
		if err := tx.Where("id = ? AND status = ?", worldID, "active").Limit(1).Find(&world).Error; err != nil {
			return err
		}
		if world.ID == "" {
			return ErrWorldNotFound
		}

		var actorMember model.WorldMemberModel
		if err := tx.Where("world_id = ? AND user_id = ?", worldID, actorID).Limit(1).Find(&actorMember).Error; err != nil {
			return err
		}
		currentOwnerID := strings.TrimSpace(world.OwnerID)
		isOwnerByWorld := currentOwnerID != "" && currentOwnerID == actorID
		isOwnerByMember := actorMember.ID != "" && actorMember.Role == model.WorldRoleOwner
		if (!isOwnerByWorld && !isOwnerByMember) || (currentOwnerID != "" && currentOwnerID != actorID) {
			return ErrWorldPermission
		}

		var targetUser model.UserModel
		if err := tx.Where("id = ?", targetUserID).Limit(1).Find(&targetUser).Error; err != nil {
			return err
		}
		if targetUser.ID == "" || targetUser.DeletedAt != nil || targetUser.Disabled || targetUser.IsBot {
			return ErrWorldOwnerTransferTarget
		}

		var targetMember model.WorldMemberModel
		if err := tx.Where("world_id = ? AND user_id = ?", worldID, targetUserID).Limit(1).Find(&targetMember).Error; err != nil {
			return err
		}
		if targetMember.ID == "" {
			return ErrWorldMemberInvalid
		}

		now := time.Now()
		// 通过带旧 owner_id 条件的原子更新串行化并发转移请求。
		worldQuery := tx.Model(&model.WorldModel{}).Where("id = ? AND status = ?", worldID, "active")
		if currentOwnerID != "" {
			worldQuery = worldQuery.Where("owner_id = ?", currentOwnerID)
		} else {
			worldQuery = worldQuery.Where("owner_id = '' OR owner_id IS NULL")
		}
		worldRes := worldQuery.Updates(map[string]any{
			"owner_id":   targetUserID,
			"updated_at": now,
		})
		if worldRes.Error != nil {
			return worldRes.Error
		}
		if worldRes.RowsAffected == 0 {
			return ErrWorldOwnerTransferConflict
		}

		// 先将全部旧 owner 行及旧主降为 admin，再提升新主，避免出现双 owner 中间态。
		if err := tx.Model(&model.WorldMemberModel{}).
			Where("world_id = ? AND (role = ? OR user_id = ?) AND user_id <> ?", worldID, model.WorldRoleOwner, actorID, targetUserID).
			Updates(map[string]any{
				"role":       model.WorldRoleAdmin,
				"updated_at": now,
			}).Error; err != nil {
			return err
		}

		promoteRes := tx.Model(&model.WorldMemberModel{}).
			Where("world_id = ? AND user_id = ?", worldID, targetUserID).
			Updates(map[string]any{
				"role":       model.WorldRoleOwner,
				"updated_at": now,
			})
		if promoteRes.Error != nil {
			return promoteRes.Error
		}
		if promoteRes.RowsAffected == 0 {
			var verified model.WorldMemberModel
			if err := tx.Where("world_id = ? AND user_id = ? AND role = ?", worldID, targetUserID, model.WorldRoleOwner).
				First(&verified).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrWorldMemberInvalid
				}
				return err
			}
		}

		var ownerCount int64
		if err := tx.Model(&model.WorldMemberModel{}).
			Where("world_id = ? AND role = ?", worldID, model.WorldRoleOwner).
			Count(&ownerCount).Error; err != nil {
			return err
		}
		if ownerCount != 1 {
			return ErrWorldOwnerTransferConflict
		}

		if err := ensureWorldChannelMembershipsTx(tx, worldID, targetUserID); err != nil {
			return err
		}
		if err := syncWorldChannelRolesTx(tx, worldID, targetUserID, model.WorldRoleOwner); err != nil {
			return err
		}
		if actorMember.ID != "" && actorMember.Role != model.WorldRoleOwner && actorMember.Role != model.WorldRoleAdmin {
			if err := syncWorldChannelRolesTx(tx, worldID, actorID, model.WorldRoleAdmin); err != nil {
				return err
			}
		}

		if err := tx.Where("id = ?", worldID).First(&updatedWorld).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updatedWorld, nil
}

func listWorldUserIDsByRoles(worldID string, roles ...string) ([]string, error) {
	worldID = strings.TrimSpace(worldID)
	if worldID == "" || len(roles) == 0 {
		return []string{}, nil
	}
	var ids []string
	err := model.GetDB().Table("world_members").
		Where("world_id = ? AND role IN ?", worldID, roles).
		Pluck("user_id", &ids).Error
	return ids, err
}

func syncWorldRolesForNewChannel(worldID, channelID string) {
	worldID = strings.TrimSpace(worldID)
	channelID = strings.TrimSpace(channelID)
	if worldID == "" || channelID == "" {
		return
	}
	adminIDs, err := listWorldUserIDsByRoles(worldID, model.WorldRoleOwner, model.WorldRoleAdmin)
	if err == nil {
		for _, uid := range adminIDs {
			if _, err := model.MemberGetByUserIDAndChannelIDBase(uid, channelID, "", true); err != nil {
				continue
			}
			_ = ensureChannelRoleLink(uid, channelID, "admin")
		}
	}
	spectatorIDs, err := listWorldUserIDsByRoles(worldID, model.WorldRoleSpectator)
	if err == nil {
		for _, uid := range spectatorIDs {
			if _, err := model.MemberGetByUserIDAndChannelIDBase(uid, channelID, "", true); err != nil {
				continue
			}
			_ = ensureChannelRoleLink(uid, channelID, "spectator")
		}
	}
	// 为公开频道同步 member 角色
	var channel model.ChannelModel
	if err := model.GetDB().Where("id = ?", channelID).Limit(1).Find(&channel).Error; err != nil {
		return
	}
	if strings.ToLower(strings.TrimSpace(channel.PermType)) == "public" {
		memberIDs, err := listWorldUserIDsByRoles(worldID, model.WorldRoleMember)
		if err == nil {
			for _, uid := range memberIDs {
				if _, err := model.MemberGetByUserIDAndChannelIDBase(uid, channelID, "", true); err != nil {
					continue
				}
				_ = ensureChannelRoleLink(uid, channelID, "member")
			}
		}
	}
}

func BackfillWorldRoleAssignments() error {
	db := model.GetDB()
	var worlds []model.WorldModel
	if err := db.Where("status = ?", "active").Find(&worlds).Error; err != nil {
		return err
	}
	for _, world := range worlds {
		var members []model.WorldMemberModel
		if err := db.Where("world_id = ? AND role IN ?", world.ID, []string{model.WorldRoleOwner, model.WorldRoleAdmin, model.WorldRoleSpectator}).
			Find(&members).Error; err != nil {
			return err
		}
		for _, member := range members {
			if _, err := ensureWorldMemberChannelState(world.ID, member.UserID); err != nil {
				return err
			}
		}
	}
	return nil
}

func ensureWorldMemberChannelState(worldID, userID string) (*model.WorldMemberModel, error) {
	member := &model.WorldMemberModel{}
	if err := model.GetDB().Where("world_id = ? AND user_id = ?", worldID, userID).First(member).Error; err != nil {
		return nil, err
	}
	prepareWorldSpectatorRoles(worldID, member.Role)
	err := model.GetDB().Transaction(func(tx *gorm.DB) error {
		// 写锁之后重读，不能用回填开始时的旧角色覆盖并发角色变更。
		if err := tx.Model(&model.WorldMemberModel{}).Where("id = ?", member.ID).
			UpdateColumn("updated_at", gorm.Expr("updated_at")).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ?", member.ID).First(member).Error; err != nil {
			return err
		}
		if err := ensureWorldChannelMembershipsTx(tx, worldID, userID); err != nil {
			return err
		}
		return syncWorldChannelRolesTx(tx, worldID, userID, member.Role)
	})
	if err != nil {
		return nil, err
	}
	finishWorldChannelIdentitySync(worldID, userID)
	return member, nil
}

func normalizeWorldRole(role string) string {
	switch strings.TrimSpace(role) {
	case model.WorldRoleOwner:
		return model.WorldRoleOwner
	case model.WorldRoleAdmin:
		return model.WorldRoleAdmin
	case model.WorldRoleSpectator:
		return model.WorldRoleSpectator
	default:
		return model.WorldRoleMember
	}
}

func syncWorldChannelRoles(worldID, userID, worldRole string) error {
	prepareWorldSpectatorRoles(worldID, worldRole)
	err := model.GetDB().Transaction(func(tx *gorm.DB) error {
		return syncWorldChannelRolesTx(tx, worldID, userID, worldRole)
	})
	if err == nil {
		finishWorldChannelIdentitySync(worldID, userID)
	}
	return err
}

func syncWorldChannelRolesTx(tx *gorm.DB, worldID, userID, worldRole string) error {
	var channels []*model.ChannelModel
	// 讨论区没有自己的频道角色（权限委托给父频道），不参与世界角色同步。
	err := tx.Where("world_id = ? AND is_private = ? AND status IN ? AND COALESCE(discussion_parent_id, '') = ''", worldID, false,
		[]string{model.ChannelStatusActive, model.ChannelStatusArchived}).Find(&channels).Error
	if err != nil {
		return err
	}
	channelMap := make(map[string]*model.ChannelModel, len(channels))
	for _, ch := range channels {
		channelMap[ch.ID] = ch
	}
	for _, ch := range channels {
		if ch == nil || strings.TrimSpace(ch.ID) == "" {
			continue
		}
		desired := ""
		switch worldRole {
		case model.WorldRoleOwner, model.WorldRoleAdmin:
			desired = "admin"
		case model.WorldRoleSpectator:
			desired = "spectator"
		case model.WorldRoleMember:
			// 根频道也必须公开；非公开频道的手动授权不受同步影响。
			root := channelMap[ch.RootId]
			rootPublic := ch.RootId == "" || (root != nil && root.Status == model.ChannelStatusActive && strings.EqualFold(strings.TrimSpace(root.PermType), "public"))
			if rootPublic && strings.EqualFold(strings.TrimSpace(ch.PermType), "public") {
				desired = "member"
			}
		}
		for _, key := range []string{"admin", "spectator", "member"} {
			roleID := fmt.Sprintf("ch-%s-%s", ch.ID, key)
			if key == desired {
				// 不向归档频道新增权限，但保留仍然适用的历史继承权限。
				if ch.Status == model.ChannelStatusActive {
					if _, err := model.UserRoleLinkSourceTx(tx, []string{roleID}, []string{userID}, model.RoleGrantWorld); err != nil {
						return err
					}
				}
			} else if _, err := model.UserRoleUnlinkSourceTx(tx, []string{roleID}, []string{userID}, model.RoleGrantWorld); err != nil {
				return err
			}
		}
	}
	return MaterializeSharedChannelIdentitiesForUserTx(tx, userID)
}

func prepareWorldSpectatorRoles(worldID, role string) {
	if role != model.WorldRoleSpectator {
		return
	}
	channels, err := ChannelListByWorld(worldID)
	if err != nil {
		return
	}
	for _, ch := range channels {
		ensureChannelSpectatorRole(ch.ID)
	}
}

func finishWorldChannelIdentitySync(worldID, userID string) {
	user := model.UserGet(userID)
	if user == nil || !user.IsBot {
		return
	}
	channels, err := ChannelList(userID, worldID)
	if err != nil {
		return
	}
	for _, ch := range channels {
		if err := EnsureBotChannelIdentity(userID, ch.ID); err != nil {
			log.Printf("自动创建机器人身份失败[user=%s channel=%s]: %v", userID, ch.ID, err)
		}
	}
}

func revokeWorldChannelRoles(worldID, userID string) error {
	channels, err := ChannelListByWorld(worldID)
	if err != nil {
		return err
	}
	for _, ch := range channels {
		if ch == nil || strings.TrimSpace(ch.ID) == "" {
			continue
		}
		if err := removeChannelRoleLink(userID, ch.ID, "admin"); err != nil {
			return err
		}
		if err := removeChannelRoleLink(userID, ch.ID, "spectator"); err != nil {
			return err
		}
	}
	return nil
}

func removeWorldChannelMemberships(tx *gorm.DB, worldID, userID string) error {
	var channelIDs []string
	if err := tx.Model(&model.ChannelModel{}).
		Where("world_id = ? AND is_private = ?", worldID, false).
		Pluck("id", &channelIDs).Error; err != nil {
		return err
	}
	roleIDs := make([]string, 0, len(channelIDs)*3)
	for _, channelID := range channelIDs {
		if strings.TrimSpace(channelID) == "" {
			continue
		}
		roleIDs = append(roleIDs,
			fmt.Sprintf("ch-%s-admin", channelID),
			fmt.Sprintf("ch-%s-spectator", channelID),
			fmt.Sprintf("ch-%s-member", channelID),
		)
	}
	if len(channelIDs) > 0 {
		if err := tx.Where("user_id = ? AND channel_id IN ?", userID, channelIDs).Delete(&model.MemberModel{}).Error; err != nil {
			return err
		}
	}
	if len(roleIDs) > 0 {
		if err := tx.Unscoped().
			Where("user_id = ? AND role_id IN ?", userID, roleIDs).
			Delete(&model.UserRoleMappingModel{}).Error; err != nil {
			return err
		}
	}
	return nil
}

func ensureChannelRoleLink(userID, channelID, roleKey string) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(channelID) == "" {
		return nil
	}
	if roleKey == "spectator" {
		ensureChannelSpectatorRole(channelID)
	}
	roleID := fmt.Sprintf("ch-%s-%s", channelID, roleKey)
	linked := false
	err := model.GetDB().Transaction(func(tx *gorm.DB) error {
		var channel model.ChannelModel
		if err := tx.Where("id = ?", channelID).First(&channel).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.WorldMemberModel{}).
			Where("world_id = ? AND user_id = ?", channel.WorldID, userID).
			UpdateColumn("updated_at", gorm.Expr("updated_at")).Error; err != nil {
			return err
		}
		var member model.WorldMemberModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("world_id = ? AND user_id = ?", channel.WorldID, userID).Limit(1).Find(&member).Error; err != nil {
			return err
		}
		// 新建频道时的成员列表可能已过期，不能重新授予已被撤销的世界权限。
		if member.ID == "" || (roleKey == "admin" && member.Role != model.WorldRoleOwner && member.Role != model.WorldRoleAdmin) ||
			(roleKey == "spectator" && member.Role != model.WorldRoleSpectator) ||
			(roleKey == "member" && member.Role != model.WorldRoleMember) {
			return nil
		}
		if _, err := model.UserRoleLinkSourceTx(tx, []string{roleID}, []string{userID}, model.RoleGrantWorld); err != nil {
			return err
		}
		linked = true
		return MaterializeSharedChannelIdentitiesForUserTx(tx, userID)
	})
	if err == nil && linked {
		if err := EnsureBotChannelIdentity(userID, channelID); err != nil {
			log.Printf("自动创建机器人身份失败[user=%s channel=%s]: %v", userID, channelID, err)
		}
	}
	return err
}

func removeChannelRoleLink(userID, channelID, roleKey string) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(channelID) == "" {
		return nil
	}
	roleID := fmt.Sprintf("ch-%s-%s", channelID, roleKey)
	return model.GetDB().Transaction(func(tx *gorm.DB) error {
		_, err := model.UserRoleUnlinkSourceTx(tx, []string{roleID}, []string{userID}, model.RoleGrantWorld)
		return err
	})
}

func WorldInviteCreate(worldID, creatorID string, ttlMinutes int, maxUse int, memo string, role string) (*model.WorldInviteModel, error) {
	if !IsWorldAdmin(worldID, creatorID) {
		return nil, ErrWorldPermission
	}
	role = normalizeWorldRole(role)
	if role != model.WorldRoleMember && role != model.WorldRoleSpectator {
		return nil, ErrWorldMemberInvalid
	}
	// 合法化参数：负数一律视为无限
	if ttlMinutes < 0 {
		ttlMinutes = 0
	}
	if maxUse < 0 {
		maxUse = 0
	}
	db := model.GetDB()
	if err := db.Model(&model.WorldInviteModel{}).
		Where("world_id = ? AND status = ? AND role = ?", worldID, "active", role).
		Updates(map[string]any{"status": "archived", "updated_at": time.Now()}).Error; err != nil {
		return nil, err
	}
	invite := &model.WorldInviteModel{
		WorldID:   worldID,
		CreatorID: creatorID,
		Role:      role,
		MaxUse:    maxUse,
		Memo:      memo,
		Status:    "active",
	}
	if ttlMinutes > 0 {
		expire := time.Now().Add(time.Duration(ttlMinutes) * time.Minute)
		invite.ExpireAt = &expire
	}
	if err := db.Create(invite).Error; err != nil {
		return nil, err
	}
	return invite, nil
}

func WorldInviteConsume(slug, userID string) (*model.WorldInviteModel, *model.WorldModel, *model.WorldMemberModel, bool, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return nil, nil, nil, false, ErrWorldInviteInvalid
	}
	db := model.GetDB()
	var invite model.WorldInviteModel
	if err := db.Where("slug = ? AND status = ?", slug, "active").Limit(1).Find(&invite).Error; err != nil {
		return nil, nil, nil, false, err
	}
	if invite.ID == "" {
		return nil, nil, nil, false, ErrWorldInviteInvalid
	}
	now := time.Now()
	markInviteArchived := func() {
		_ = db.Model(&model.WorldInviteModel{}).
			Where("id = ?", invite.ID).
			Updates(map[string]any{"status": "archived", "updated_at": now}).Error
	}
	if invite.ExpireAt != nil && invite.ExpireAt.Before(now) {
		markInviteArchived()
		return nil, nil, nil, false, ErrWorldInviteInvalid
	}
	if invite.MaxUse > 0 && invite.UsedCount >= invite.MaxUse {
		markInviteArchived()
		return nil, nil, nil, false, ErrWorldInviteInvalid
	}
	world, err := GetWorldByID(invite.WorldID)
	if err != nil {
		return nil, nil, nil, false, err
	}
	existingMember := &model.WorldMemberModel{}
	_ = db.Where("world_id = ? AND user_id = ?", invite.WorldID, userID).Limit(1).Find(existingMember).Error
	wasMember := existingMember.ID != ""
	role := normalizeWorldRole(invite.Role)
	member, err := WorldJoin(invite.WorldID, userID, role)
	if err != nil {
		return nil, nil, nil, false, err
	}
	alreadyJoined := wasMember
	if !wasMember {
		_ = db.Model(&model.WorldInviteModel{}).
			Where("id = ?", invite.ID).
			Updates(map[string]any{"used_count": gorm.Expr("used_count + 1"), "updated_at": time.Now()}).Error
	}
	invite.Role = role
	return &invite, world, member, alreadyJoined, nil
}
