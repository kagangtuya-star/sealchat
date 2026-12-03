package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"sealchat/model"
	"sealchat/protocol"
)

func cloneTheaterPresentation(value *protocol.TheaterPresentation) *protocol.TheaterPresentation {
	if value == nil {
		return nil
	}
	clone := *value
	clone.PortraitDecorations = make([]protocol.TheaterVisualLayer, len(value.PortraitDecorations))
	copy(clone.PortraitDecorations, value.PortraitDecorations)
	if value.Portrait != nil {
		portrait := *value.Portrait
		clone.Portrait = &portrait
	}
	if value.Dialogue.Frame != nil {
		frame := *value.Dialogue.Frame
		clone.Dialogue.Frame = &frame
	}
	return &clone
}

type ChannelIdentityInput struct {
	ConfirmMCPAvatar           bool `json:"-"` // Internal: bind a verified MCP temporary avatar in the primary write transaction.
	ChannelID                  string
	DisplayName                string
	Color                      string
	AvatarAttachmentID         string
	AvatarTextStyle            string
	AvatarDecorations          protocol.AvatarDecorationList
	IsDefault                  bool
	IsTemporary                bool
	BotAppearanceMode          string
	VariantResetMatchMode      string
	VariantResetMatchConfig    string
	VariantResetMatchContent   string
	VariantResetMatchSet       bool
	ICOOCOnActivate            string
	FolderIDs                  []string
	TheaterPresentation        *protocol.TheaterPresentation
	TheaterPresentationSet     bool
	SkipTheaterAssetValidation bool
}

type ChannelIdentityReplaceResult struct {
	Item          *model.ChannelIdentityModel
	OldIdentityID string
	RemovedID     string
}

type ChannelIdentityUpdateResult struct {
	Item       *model.ChannelIdentityModel      `json:"item"`
	SharedSync *SharedChannelIdentitySyncResult `json:"sharedSync,omitempty"`
}

// Keep the historical key and helper names for compatibility; these preferences
// now apply to all user channel identities, scoped by the channel copy's ID.
const temporaryIdentityActivateModePrefPrefix = "tmpMode:"

var (
	ErrChannelIdentityModeConfigSameRole       = errors.New("场内和场外默认角色不能相同")
	ErrChannelIdentityModeConfigICRoleInvalid  = errors.New("场内角色不存在或不属于当前用户")
	ErrChannelIdentityModeConfigOOCRoleInvalid = errors.New("场外角色不存在或不属于当前用户")
)

func normalizeTemporaryIdentityActivateMode(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "ic":
		return "ic"
	case "ooc":
		return "ooc"
	default:
		return ""
	}
}

func temporaryIdentityActivateModePrefKey(identityID string) string {
	identityID = strings.TrimSpace(identityID)
	if identityID == "" {
		return ""
	}
	return temporaryIdentityActivateModePrefPrefix + identityID
}

func syncTemporaryIdentityActivateMode(userID, identityID, mode string) error {
	return syncTemporaryIdentityActivateModeTx(model.GetDB(), userID, identityID, mode)
}

func syncTemporaryIdentityActivateModeTx(conn *gorm.DB, userID, identityID, mode string) error {
	key := temporaryIdentityActivateModePrefKey(identityID)
	if key == "" {
		return nil
	}
	normalizedMode := normalizeTemporaryIdentityActivateMode(mode)
	if normalizedMode == "" {
		return model.UserPreferenceDeleteTx(conn, userID, key)
	}
	_, err := model.UserPreferenceUpsertTx(conn, userID, key, normalizedMode)
	return err
}

func loadTemporaryIdentityActivateModeMap(userID string) (map[string]string, error) {
	items, err := model.UserPreferenceListByPrefix(userID, temporaryIdentityActivateModePrefPrefix)
	if err != nil {
		return nil, err
	}
	result := make(map[string]string, len(items))
	for _, item := range items {
		key := strings.TrimSpace(item.PrefKey)
		if !strings.HasPrefix(key, temporaryIdentityActivateModePrefPrefix) {
			continue
		}
		identityID := strings.TrimSpace(strings.TrimPrefix(key, temporaryIdentityActivateModePrefPrefix))
		if identityID == "" {
			continue
		}
		mode := normalizeTemporaryIdentityActivateMode(item.PrefValue)
		if mode == "" {
			continue
		}
		result[identityID] = mode
	}
	return result, nil
}

func channelIdentityMappedActivateMode(config *model.ChannelIdentityModeConfigModel, identityID string) string {
	identityID = strings.TrimSpace(identityID)
	if config == nil || identityID == "" {
		return ""
	}
	isIC := strings.TrimSpace(config.ICIdentityID) == identityID
	isOOC := strings.TrimSpace(config.OOCIdentityID) == identityID
	if isIC == isOOC {
		return ""
	}
	if isOOC {
		return "ooc"
	}
	return "ic"
}

func ApplyTemporaryIdentityActivateModes(userID string, identities []*model.ChannelIdentityModel) error {
	if len(identities) == 0 {
		return nil
	}
	modeMap, err := loadTemporaryIdentityActivateModeMap(userID)
	if err != nil {
		return err
	}
	configs := map[string]*model.ChannelIdentityModeConfigModel{}
	loadedConfigs := map[string]bool{}
	for _, identity := range identities {
		if identity == nil {
			continue
		}
		identity.ICOOCOnActivate = modeMap[identity.ID]
		channelID := strings.TrimSpace(identity.ChannelID)
		if channelID == "" {
			continue
		}
		if !loadedConfigs[channelID] {
			config, err := model.ChannelIdentityModeConfigGet(userID, channelID)
			if err != nil {
				return err
			}
			configs[channelID] = config
			loadedConfigs[channelID] = true
		}
		if mappedMode := channelIdentityMappedActivateMode(configs[channelID], identity.ID); mappedMode != "" {
			identity.ICOOCOnActivate = mappedMode
		}
	}
	return nil
}

func ChannelIdentityModeConfigSet(userID, channelID, icRoleID, oocRoleID string) (*model.ChannelIdentityModeConfigModel, error) {
	channelID = ResolveChannelResourceID(channelID) // 讨论区共享父频道的身份资源
	userID = strings.TrimSpace(userID)
	channelID = strings.TrimSpace(channelID)
	icRoleID = strings.TrimSpace(icRoleID)
	oocRoleID = strings.TrimSpace(oocRoleID)
	if icRoleID != "" && icRoleID == oocRoleID {
		return nil, ErrChannelIdentityModeConfigSameRole
	}

	var result *model.ChannelIdentityModeConfigModel
	err := model.GetDB().Transaction(func(tx *gorm.DB) error {
		validateRole := func(identityID string, invalidErr error) error {
			if identityID == "" {
				return nil
			}
			var identity model.ChannelIdentityModel
			err := tx.Where("id = ? AND user_id = ? AND channel_id = ?", identityID, userID, channelID).Take(&identity).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return invalidErr
			}
			return err
		}
		if err := validateRole(icRoleID, ErrChannelIdentityModeConfigICRoleInvalid); err != nil {
			return err
		}
		if err := validateRole(oocRoleID, ErrChannelIdentityModeConfigOOCRoleInvalid); err != nil {
			return err
		}

		if icRoleID == "" && oocRoleID == "" {
			return model.ChannelIdentityModeConfigDeleteTx(tx, userID, channelID)
		}
		record, err := model.ChannelIdentityModeConfigUpsertTx(tx, userID, channelID, icRoleID, oocRoleID)
		if err != nil {
			return err
		}
		if icRoleID != "" {
			if err := syncTemporaryIdentityActivateModeTx(tx, userID, icRoleID, "ic"); err != nil {
				return err
			}
		}
		if oocRoleID != "" {
			if err := syncTemporaryIdentityActivateModeTx(tx, userID, oocRoleID, "ooc"); err != nil {
				return err
			}
		}
		result = record
		return nil
	})
	return result, err
}

func validateAvatarTextStyle(style, attachmentID string) error {
	switch style {
	case "", "a", "b", "c":
	default:
		return errors.New("文字头像样式无效，仅支持 a、b、c 或空字符串")
	}
	if style != "" && attachmentID != "" {
		return errors.New("文字头像与头像附件不能同时设置")
	}
	return nil
}

func validateIdentityInput(input *ChannelIdentityInput) error {
	if input == nil {
		return errors.New("参数不能为空")
	}
	if err := validateAvatarTextStyle(input.AvatarTextStyle, input.AvatarAttachmentID); err != nil {
		return err
	}
	if input.IsTemporary && input.AvatarTextStyle != "" {
		return errors.New("临时身份需使用上传的头像附件")
	}
	if strings.TrimSpace(input.DisplayName) == "" {
		return errors.New("频道昵称不能为空")
	}
	if len([]rune(input.DisplayName)) > 32 {
		return errors.New("频道昵称长度需在32个字符以内")
	}
	if input.Color != "" {
		color := model.ChannelIdentityNormalizeColor(input.Color)
		if color == "" {
			return errors.New("昵称颜色格式不正确")
		}
		input.Color = color
	}
	if len(input.FolderIDs) > 20 {
		return errors.New("文件夹数量过多")
	}
	input.ICOOCOnActivate = normalizeTemporaryIdentityActivateMode(input.ICOOCOnActivate)
	if input.VariantResetMatchSet {
		if err := normalizeChannelIdentityResetMatch(input); err != nil {
			return err
		}
	}
	if input.TheaterPresentation != nil {
		if err := protocol.ValidateTheaterPresentation(*input.TheaterPresentation); err != nil {
			return fmt.Errorf("演出外观无效: %w", err)
		}
	}
	return nil
}

func ensureAttachmentAccessible(ownerUserID string, operatorUserID string, channelID string, attachmentID string) error {
	if attachmentID == "" {
		return nil
	}
	_, err := ResolveAttachmentAccessible(ownerUserID, operatorUserID, channelID, attachmentID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("头像附件不存在")
		}
		return err
	}
	return nil
}

func ChannelIdentityCreate(userID string, input *ChannelIdentityInput) (*model.ChannelIdentityModel, error) {
	return ChannelIdentityCreateWithAccess(userID, userID, input)
}

func ChannelIdentityCreateWithAccess(ownerUserID string, operatorUserID string, input *ChannelIdentityInput) (*model.ChannelIdentityModel, error) {
	if input != nil {
		input.ChannelID = ResolveChannelResourceID(input.ChannelID) // 讨论区共享父频道的身份资源
	}
	if input != nil && input.TheaterPresentation == nil {
		input.TheaterPresentation = WorldTheaterPresentationDefaultsForChannel(input.ChannelID)
	}
	if err := validateIdentityInput(input); err != nil {
		return nil, err
	}
	if !input.IsTemporary && input.ICOOCOnActivate == "" {
		input.ICOOCOnActivate = "ic"
	}
	if strings.TrimSpace(operatorUserID) == "" {
		operatorUserID = ownerUserID
	}
	if err := ensureChannelIdentityOwnerAccessible(input.ChannelID, ownerUserID); err != nil {
		return nil, err
	}

	if err := ensureAttachmentAccessible(ownerUserID, operatorUserID, input.ChannelID, input.AvatarAttachmentID); err != nil {
		return nil, err
	}
	avatarDecorations, err := NormalizeAvatarDecorationsWithAccess(ownerUserID, operatorUserID, input.ChannelID, input.AvatarDecorations)
	if err != nil {
		return nil, err
	}
	if input.TheaterPresentation != nil && !input.SkipTheaterAssetValidation {
		if err := ValidateTheaterPresentationAppearanceAssets(model.GetDB(), input.ChannelID, ownerUserID, "", *input.TheaterPresentation); err != nil {
			return nil, err
		}
	}

	sortMax, err := model.ChannelIdentityMaxSort(input.ChannelID, ownerUserID)
	if err != nil {
		return nil, err
	}

	item := &model.ChannelIdentityModel{
		ChannelID:                input.ChannelID,
		UserID:                   ownerUserID,
		DisplayName:              strings.TrimSpace(input.DisplayName),
		Color:                    input.Color,
		AvatarAttachmentID:       input.AvatarAttachmentID,
		AvatarTextStyle:          input.AvatarTextStyle,
		AvatarDecorations:        avatarDecorations,
		SortOrder:                sortMax + 1,
		IsDefault:                input.IsDefault,
		IsTemporary:              input.IsTemporary,
		VariantResetMatchMode:    input.VariantResetMatchMode,
		VariantResetMatchConfig:  input.VariantResetMatchConfig,
		VariantResetMatchContent: input.VariantResetMatchContent,
		TheaterPresentation:      cloneTheaterPresentation(input.TheaterPresentation),
	}
	if item.IsDefault {
		if err := model.ChannelIdentityEnsureSingleDefault(item.ChannelID, item.UserID, ""); err != nil {
			return nil, err
		}
	}
	if input.ConfirmMCPAvatar && item.ID == "" {
		item.Init()
	}
	if err := persistMCPIdentityAvatar(input, ownerUserID, operatorUserID, item.ID, func(tx *gorm.DB) error { return tx.Save(item).Error }); err != nil {
		return nil, err
	}

	folderIDs := input.FolderIDs
	if folderIDs == nil {
		folderIDs = []string{}
	}
	membership, err := ChannelIdentityFolderAssignWithAccess(ownerUserID, operatorUserID, input.ChannelID, []string{item.ID}, folderIDs, "replace")
	if err != nil {
		return nil, err
	}
	item.FolderIDs = membership[item.ID]
	item.ICOOCOnActivate = input.ICOOCOnActivate
	if err := syncTemporaryIdentityActivateMode(ownerUserID, item.ID, input.ICOOCOnActivate); err != nil {
		return nil, err
	}

	// 如果当前无默认身份，则自动设置为默认
	if !item.IsDefault {
		if _, err := model.ChannelIdentityFindDefault(item.ChannelID, item.UserID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				item.IsDefault = true
				if errUpdate := model.ChannelIdentityUpdate(item.ID, map[string]any{"is_default": true}); errUpdate == nil {
					item.IsDefault = true
				}
			} else {
				return nil, err
			}
		}
	}

	return item, nil
}

func ChannelIdentityUpdate(userID string, identityID string, input *ChannelIdentityInput) (*model.ChannelIdentityModel, error) {
	return ChannelIdentityUpdateWithAccess(userID, userID, identityID, input)
}

func ChannelIdentityUpdateWithAccess(ownerUserID string, operatorUserID string, identityID string, input *ChannelIdentityInput) (*model.ChannelIdentityModel, error) {
	result, err := ChannelIdentityUpdateDetailedWithAccess(ownerUserID, operatorUserID, identityID, input, false)
	if err != nil {
		return nil, err
	}
	return result.Item, nil
}

func ChannelIdentityUpdateDetailedWithAccess(ownerUserID string, operatorUserID string, identityID string, input *ChannelIdentityInput, promoteToShared bool) (*ChannelIdentityUpdateResult, error) {
	if input == nil {
		return nil, errors.New("参数不能为空")
	}
	input.ChannelID = ResolveChannelResourceID(input.ChannelID)
	if promoteToShared {
		identity, err := model.ChannelIdentityValidateOwnership(identityID, ownerUserID, input.ChannelID)
		if err != nil {
			return nil, err
		}
		if identity.SharedIdentityID == "" {
			return channelIdentityUpdateAndPromoteWithAccess(ownerUserID, operatorUserID, identity, input)
		}
	}
	return channelIdentityUpdateDetailedWithAccess(ownerUserID, operatorUserID, identityID, input, false)
}

func channelIdentityUpdateAndPromoteWithAccess(ownerUserID, operatorUserID string, identity *model.ChannelIdentityModel, input *ChannelIdentityInput) (*ChannelIdentityUpdateResult, error) {
	if err := ensureSharedChannelIdentityOwner(ownerUserID, operatorUserID); err != nil {
		return nil, err
	}
	if err := validateIdentityInput(input); err != nil {
		return nil, err
	}
	if err := ensureAttachmentAccessible(ownerUserID, operatorUserID, input.ChannelID, input.AvatarAttachmentID); err != nil {
		return nil, err
	}
	avatarDecorations, err := NormalizeAvatarDecorationsWithAccess(ownerUserID, operatorUserID, input.ChannelID, input.AvatarDecorations)
	if err != nil {
		return nil, err
	}
	if input.TheaterPresentation != nil && !input.SkipTheaterAssetValidation {
		if err := ValidateTheaterPresentationAppearanceAssets(model.GetDB(), input.ChannelID, ownerUserID, identity.ID, *input.TheaterPresentation); err != nil {
			return nil, err
		}
	}
	folderIDs := sanitizeFolderIDs(input.FolderIDs)
	if input.FolderIDs != nil {
		if _, err := ChannelIdentityFoldersValidateOwnership(input.ChannelID, ownerUserID, folderIDs); err != nil {
			return nil, err
		}
	}
	affectedAssetIDs := theaterPresentationAssetIDs(identity.TheaterPresentation)
	result := &ChannelIdentityUpdateResult{}
	err = model.GetDB().Transaction(func(tx *gorm.DB) error {
		var locked model.ChannelIdentityModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND user_id = ? AND channel_id = ?", identity.ID, ownerUserID, input.ChannelID).Take(&locked).Error; err != nil {
			return err
		}
		if locked.SharedIdentityID != "" {
			return ErrChannelIdentityAlreadyShared
		}
		if err := ensureSharedChannelIdentityEligibleTx(tx, &locked); err != nil {
			return err
		}
		values := map[string]any{
			"display_name": strings.TrimSpace(input.DisplayName), "color": input.Color,
			"avatar_attachment_id": strings.TrimSpace(input.AvatarAttachmentID),
			"avatar_text_style":    input.AvatarTextStyle,
			"avatar_decoration":    avatarDecorations, "is_default": input.IsDefault,
		}
		if input.BotAppearanceMode != "" {
			values["bot_appearance_mode"] = input.BotAppearanceMode
		}
		if input.VariantResetMatchSet {
			values["variant_reset_match_mode"] = input.VariantResetMatchMode
			values["variant_reset_match_config"] = input.VariantResetMatchConfig
			values["variant_reset_match_content"] = input.VariantResetMatchContent
		}
		if input.TheaterPresentationSet || input.TheaterPresentation != nil {
			values["theater_presentation"] = input.TheaterPresentation
		}
		if err := model.ChannelIdentityEncodeStoredValues(values); err != nil {
			return err
		}
		if err := tx.Model(&locked).Updates(values).Error; err != nil {
			return err
		}
		if input.IsDefault {
			if err := tx.Model(&model.ChannelIdentityModel{}).
				Where("channel_id = ? AND user_id = ? AND id <> ?", locked.ChannelID, locked.UserID, locked.ID).
				Update("is_default", false).Error; err != nil {
				return err
			}
		} else if locked.IsDefault {
			var fallback model.ChannelIdentityModel
			if err := tx.Where("channel_id = ? AND user_id = ? AND id <> ?", locked.ChannelID, locked.UserID, locked.ID).
				Order("is_default DESC, sort_order ASC, created_at ASC").Limit(1).Find(&fallback).Error; err != nil {
				return err
			}
			if fallback.ID != "" {
				if err := tx.Model(&fallback).Update("is_default", true).Error; err != nil {
					return err
				}
			} else if err := tx.Model(&locked).Update("is_default", true).Error; err != nil {
				return err
			}
		}
		if input.FolderIDs != nil {
			if err := tx.Where("identity_id = ?", locked.ID).Delete(&model.ChannelIdentityFolderMemberModel{}).Error; err != nil {
				return err
			}
			for index, folderID := range folderIDs {
				member := &model.ChannelIdentityFolderMemberModel{
					ChannelID: locked.ChannelID, UserID: locked.UserID, FolderID: folderID, IdentityID: locked.ID, SortOrder: index,
				}
				if err := tx.Create(member).Error; err != nil {
					return err
				}
			}
		}
		if err := syncTemporaryIdentityActivateModeTx(tx, locked.UserID, locked.ID, input.ICOOCOnActivate); err != nil {
			return err
		}
		var updated model.ChannelIdentityModel
		if err := tx.Where("id = ?", locked.ID).Take(&updated).Error; err != nil {
			return err
		}
		sharedResult := &SharedChannelIdentitySyncResult{}
		if err := sharedChannelIdentityCreateFromCopyTx(tx, ownerUserID, updated.ID, sharedResult, false); err != nil {
			return err
		}
		for _, copy := range sharedResult.Copies {
			if copy.ID == updated.ID {
				updated = *copy
				break
			}
		}
		if err := migrateWorldCharacterStateSubjectTx(tx, locked.ChannelID,
			WorldCharacterSubjectKey(&locked), WorldCharacterSubjectKey(&updated)); err != nil {
			return err
		}
		if err := tx.Model(&model.ChannelIdentityFolderMemberModel{}).Where("identity_id = ?", updated.ID).
			Order("sort_order ASC, created_at ASC").Pluck("folder_id", &updated.FolderIDs).Error; err != nil {
			return err
		}
		result.Item = &updated
		result.SharedSync = sharedResult
		return nil
	})
	if err != nil {
		return nil, err
	}
	result.Item.ICOOCOnActivate = input.ICOOCOnActivate
	for _, copy := range result.SharedSync.Copies {
		affectedAssetIDs = append(affectedAssetIDs, theaterPresentationAssetIDs(copy.TheaterPresentation)...)
	}
	if err := reconcileTheaterAppearanceAssetOrphans(context.Background(), affectedAssetIDs); err != nil {
		log.Printf("共享角色提升后资源清理失败[identity=%s]: %v", result.Item.ID, err)
	}
	return result, nil
}

func channelIdentityUpdateDetailedWithAccess(ownerUserID string, operatorUserID string, identityID string, input *ChannelIdentityInput, botManaged bool) (*ChannelIdentityUpdateResult, error) {
	if input == nil {
		return nil, errors.New("参数不能为空")
	}
	input.BotAppearanceMode = strings.ToLower(strings.TrimSpace(input.BotAppearanceMode))
	if input.BotAppearanceMode != "" && input.BotAppearanceMode != "inherit" && input.BotAppearanceMode != "custom" {
		return nil, errors.New("BOT 外观继承模式无效")
	}
	if input.BotAppearanceMode != "" {
		owner := model.UserGet(ownerUserID)
		if owner == nil || !owner.IsBot {
			return nil, errors.New("仅 BOT 支持外观继承模式")
		}
		if input.BotAppearanceMode == "inherit" {
			input.DisplayName = strings.TrimSpace(owner.Nickname)
			if input.DisplayName == "" {
				input.DisplayName = strings.TrimSpace(owner.Username)
			}
			if input.DisplayName == "" {
				input.DisplayName = "Bot"
			}
			input.Color = model.ChannelIdentityNormalizeColor(owner.NickColor)
			input.AvatarAttachmentID = strings.TrimSpace(owner.Avatar)
			input.AvatarTextStyle = ""
		}
	}
	if err := validateIdentityInput(input); err != nil {
		return nil, err
	}
	identity, err := model.ChannelIdentityValidateOwnership(identityID, ownerUserID, input.ChannelID)
	if err != nil {
		return nil, err
	}
	if identity.IsTemporary && input.AvatarTextStyle != "" {
		return nil, errors.New("临时身份需使用上传的头像附件")
	}
	affectedAssetIDs := theaterPresentationAssetIDs(identity.TheaterPresentation)
	if strings.TrimSpace(operatorUserID) == "" {
		operatorUserID = ownerUserID
	}
	delegatedShared := identity.SharedIdentityID != "" && operatorUserID != ownerUserID && !botManaged
	sharedOwnerUpdate := identity.SharedIdentityID != "" && !delegatedShared
	var sharedResult *SharedChannelIdentitySyncResult
	avatarDecorations := append(protocol.AvatarDecorationList(nil), identity.AvatarDecorations...)
	if delegatedShared {
		if err := validateDelegatedSharedChannelIdentityInput(identity, input); err != nil {
			return nil, err
		}
	} else {
		if !(botManaged && input.BotAppearanceMode == "inherit") {
			if err := ensureAttachmentAccessible(ownerUserID, operatorUserID, input.ChannelID, input.AvatarAttachmentID); err != nil {
				return nil, err
			}
		}
		avatarDecorations, err = NormalizeAvatarDecorationsWithAccess(ownerUserID, operatorUserID, input.ChannelID, input.AvatarDecorations)
		if err != nil {
			return nil, err
		}
		if input.TheaterPresentation != nil && !input.SkipTheaterAssetValidation {
			if err := ValidateTheaterPresentationAppearanceAssets(model.GetDB(), input.ChannelID, ownerUserID, identity.ID, *input.TheaterPresentation); err != nil {
				return nil, err
			}
		}
	}
	// User-owned shared theater presentation has a dedicated authority endpoint.
	// BOT-managed updates synchronize it through the same shared transaction.
	sharedSyncChanged := sharedOwnerUpdate && (strings.TrimSpace(input.DisplayName) != identity.DisplayName ||
		input.Color != identity.Color ||
		strings.TrimSpace(input.AvatarAttachmentID) != identity.AvatarAttachmentID ||
		input.AvatarTextStyle != identity.AvatarTextStyle ||
		!sharedAvatarDecorationsEqual(avatarDecorations, identity.AvatarDecorations) ||
		botManaged && input.TheaterPresentationSet && !reflect.DeepEqual(input.TheaterPresentation, identity.TheaterPresentation) ||
		botManaged && input.BotAppearanceMode != "" && input.BotAppearanceMode != identity.BotAppearanceMode ||
		botManaged && input.VariantResetMatchSet && (input.VariantResetMatchMode != identity.VariantResetMatchMode ||
			input.VariantResetMatchConfig != identity.VariantResetMatchConfig || input.VariantResetMatchContent != identity.VariantResetMatchContent))
	if sharedSyncChanged {
		copies, copiesErr := model.SharedChannelIdentityCopies(identity.SharedIdentityID)
		if copiesErr != nil {
			return nil, copiesErr
		}
		for _, copy := range copies {
			affectedAssetIDs = append(affectedAssetIDs, theaterPresentationAssetIDs(copy.TheaterPresentation)...)
		}
	}

	values := map[string]any{"is_default": input.IsDefault}
	if !delegatedShared && !sharedOwnerUpdate {
		values["display_name"] = strings.TrimSpace(input.DisplayName)
		values["color"] = input.Color
		values["avatar_attachment_id"] = input.AvatarAttachmentID
		values["avatar_text_style"] = input.AvatarTextStyle
		values["avatar_decoration"] = avatarDecorations
	}
	if input.BotAppearanceMode != "" && !(botManaged && sharedOwnerUpdate) {
		values["bot_appearance_mode"] = input.BotAppearanceMode
	}
	if input.VariantResetMatchSet && !(botManaged && sharedOwnerUpdate) {
		values["variant_reset_match_mode"] = input.VariantResetMatchMode
		values["variant_reset_match_config"] = input.VariantResetMatchConfig
		values["variant_reset_match_content"] = input.VariantResetMatchContent
	}
	if !delegatedShared && !sharedOwnerUpdate && (input.TheaterPresentationSet || input.TheaterPresentation != nil) {
		values["theater_presentation"] = input.TheaterPresentation
	}

	if err := model.ChannelIdentityEncodeStoredValues(values); err != nil {
		return nil, err
	}
	if err := persistMCPIdentityAvatar(input, ownerUserID, operatorUserID, identity.ID, func(tx *gorm.DB) error {
		return tx.Model(&model.ChannelIdentityModel{}).Where("id = ?", identity.ID).Updates(values).Error
	}); err != nil {
		return nil, err
	}

	if input.IsDefault {
		if err := model.ChannelIdentityEnsureSingleDefault(identity.ChannelID, identity.UserID, identity.ID); err != nil {
			return nil, err
		}
	} else if identity.IsDefault && !input.IsDefault {
		if err := ChannelIdentityEnsureDefault(identity.ChannelID, identity.UserID); err != nil {
			return nil, err
		}
	}

	updated, err := model.ChannelIdentityGetByID(identity.ID)
	if err != nil {
		return nil, err
	}
	updated.ICOOCOnActivate = input.ICOOCOnActivate
	if botManaged {
		updated.ICOOCOnActivate = ""
	}
	if input.FolderIDs != nil {
		membership, err := ChannelIdentityFolderAssignWithAccess(ownerUserID, operatorUserID, input.ChannelID, []string{identity.ID}, input.FolderIDs, "replace")
		if err != nil {
			return nil, err
		}
		updated.FolderIDs = membership[identity.ID]
	} else {
		membership, err := loadIdentityFolderMembership([]string{identity.ID})
		if err == nil {
			updated.FolderIDs = membership[identity.ID]
		}
	}
	if err := syncTemporaryIdentityActivateMode(ownerUserID, updated.ID, updated.ICOOCOnActivate); err != nil {
		return nil, err
	}
	affectedAssetIDs = append(affectedAssetIDs, theaterPresentationAssetIDs(updated.TheaterPresentation)...)
	if sharedSyncChanged {
		folderIDs := append([]string(nil), updated.FolderIDs...)
		icOocOnActivate := updated.ICOOCOnActivate
		sharedInput := &SharedChannelIdentitySyncInput{
			DisplayName:            strings.TrimSpace(input.DisplayName),
			Color:                  input.Color,
			AvatarAttachmentID:     input.AvatarAttachmentID,
			AvatarTextStyle:        input.AvatarTextStyle,
			AvatarDecorations:      avatarDecorations,
			TheaterPresentation:    input.TheaterPresentation,
			TheaterPresentationSet: botManaged && input.TheaterPresentationSet,
		}
		if botManaged {
			sharedInput.BotAppearanceMode = updated.BotAppearanceMode
			if input.BotAppearanceMode != "" {
				sharedInput.BotAppearanceMode = input.BotAppearanceMode
			}
			sharedInput.VariantResetMatchMode = updated.VariantResetMatchMode
			sharedInput.VariantResetMatchConfig = updated.VariantResetMatchConfig
			sharedInput.VariantResetMatchContent = updated.VariantResetMatchContent
			if input.VariantResetMatchSet {
				sharedInput.VariantResetMatchMode = input.VariantResetMatchMode
				sharedInput.VariantResetMatchConfig = input.VariantResetMatchConfig
				sharedInput.VariantResetMatchContent = input.VariantResetMatchContent
			}
			sharedInput.BotSettingsSet = true
			sharedResult, err = sharedChannelIdentitySyncFromCopy(ownerUserID, operatorUserID, updated.ID, sharedInput, sharedChannelIdentitySyncOptions{
				botManaged:        true,
				trustStoredAvatar: input.BotAppearanceMode == "inherit",
			})
		} else {
			sharedInput.TheaterPresentation = nil
			sharedResult, err = SharedChannelIdentitySyncFromCopy(ownerUserID, operatorUserID, updated.ID, sharedInput)
		}
		if err != nil {
			return nil, err
		}
		for _, copy := range sharedResult.Copies {
			if copy.ID == updated.ID {
				updated = copy
				break
			}
		}
		updated.FolderIDs = folderIDs
		updated.ICOOCOnActivate = icOocOnActivate
		copies, copiesErr := model.SharedChannelIdentityCopies(identity.SharedIdentityID)
		if copiesErr != nil {
			return nil, copiesErr
		}
		for _, copy := range copies {
			affectedAssetIDs = append(affectedAssetIDs, theaterPresentationAssetIDs(copy.TheaterPresentation)...)
		}
	}
	if err := reconcileTheaterAppearanceAssetOrphans(context.Background(), affectedAssetIDs); err != nil {
		return nil, err
	}
	return &ChannelIdentityUpdateResult{Item: updated, SharedSync: sharedResult}, nil
}

func ChannelIdentityReplaceTemporary(userID string, identityID string, input *ChannelIdentityInput) (*ChannelIdentityReplaceResult, error) {
	return ChannelIdentityReplaceTemporaryWithAccess(userID, userID, identityID, input)
}

func ChannelIdentityReplaceTemporaryWithAccess(ownerUserID string, operatorUserID string, identityID string, input *ChannelIdentityInput) (*ChannelIdentityReplaceResult, error) {
	if err := validateIdentityInput(input); err != nil {
		return nil, err
	}
	input.ChannelID = ResolveChannelResourceID(input.ChannelID)
	identity, err := model.ChannelIdentityValidateOwnership(identityID, ownerUserID, input.ChannelID)
	if err != nil {
		return nil, err
	}
	if !identity.IsTemporary {
		return nil, errors.New("仅临时身份支持替换式编辑")
	}
	if input.AvatarTextStyle != "" {
		return nil, errors.New("临时身份需使用上传的头像附件")
	}
	affectedAssetIDs, err := channelIdentityReferencedTheaterAssetIDs(identity)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(operatorUserID) == "" {
		operatorUserID = ownerUserID
	}
	if err := ensureAttachmentAccessible(ownerUserID, operatorUserID, input.ChannelID, input.AvatarAttachmentID); err != nil {
		return nil, err
	}
	avatarDecorations, err := NormalizeAvatarDecorationsWithAccess(ownerUserID, operatorUserID, input.ChannelID, input.AvatarDecorations)
	if err != nil {
		return nil, err
	}
	presentation := identity.TheaterPresentation
	if input.TheaterPresentationSet || input.TheaterPresentation != nil {
		presentation = input.TheaterPresentation
	}
	if presentation != nil {
		if err := ValidateTheaterPresentationAppearanceAssets(model.GetDB(), input.ChannelID, ownerUserID, identity.ID, *presentation); err != nil {
			return nil, err
		}
	}

	folderIDs := sanitizeFolderIDs(input.FolderIDs)
	if input.FolderIDs == nil {
		membership, err := loadIdentityFolderMembership([]string{identity.ID})
		if err != nil {
			return nil, err
		}
		folderIDs = sanitizeFolderIDs(membership[identity.ID])
	}
	if _, err := ChannelIdentityFoldersValidateOwnership(input.ChannelID, ownerUserID, folderIDs); err != nil {
		return nil, err
	}

	result := &ChannelIdentityReplaceResult{
		OldIdentityID: identity.ID,
		RemovedID:     identity.ID,
	}
	err = model.GetDB().Transaction(func(tx *gorm.DB) error {
		item := &model.ChannelIdentityModel{
			ChannelID:           identity.ChannelID,
			UserID:              identity.UserID,
			DisplayName:         strings.TrimSpace(input.DisplayName),
			Color:               input.Color,
			AvatarAttachmentID:  input.AvatarAttachmentID,
			AvatarDecorations:   avatarDecorations,
			IsDefault:           input.IsDefault,
			IsTemporary:         true,
			SortOrder:           identity.SortOrder,
			TheaterPresentation: cloneTheaterPresentation(presentation),
			ChatSkin:            protocol.CloneChatSkin(identity.ChatSkin),
		}
		if err := tx.Create(item).Error; err != nil {
			return err
		}
		if err := migrateWorldCharacterStateSubjectTx(tx, identity.ChannelID,
			WorldCharacterSubjectKey(identity), WorldCharacterSubjectKey(item)); err != nil {
			return err
		}
		if err := reassignTheaterAppearanceAssetsIdentityTx(tx, identity.ID, item.ID, identity.ChannelID, identity.UserID); err != nil {
			return err
		}
		if item.IsDefault {
			if err := tx.Model(&model.ChannelIdentityModel{}).
				Where("channel_id = ? AND user_id = ? AND id <> ?", item.ChannelID, item.UserID, item.ID).
				Update("is_default", false).Error; err != nil {
				return err
			}
		}
		if len(folderIDs) > 0 {
			records := make([]*model.ChannelIdentityFolderMemberModel, 0, len(folderIDs))
			for idx, folderID := range folderIDs {
				records = append(records, &model.ChannelIdentityFolderMemberModel{
					ChannelID:  item.ChannelID,
					UserID:     item.UserID,
					FolderID:   folderID,
					IdentityID: item.ID,
					SortOrder:  idx,
				})
			}
			if err := tx.Create(&records).Error; err != nil {
				return err
			}
		}

		var config model.ChannelIdentityModeConfigModel
		if err := tx.Where("user_id = ? AND channel_id = ?", identity.UserID, identity.ChannelID).
			Limit(1).
			Find(&config).Error; err != nil {
			return err
		}
		configExists := config.ID != ""
		if configExists {
			nextICIdentityID := config.ICIdentityID
			nextOOCIdentityID := config.OOCIdentityID
			changed := false
			if nextICIdentityID == identity.ID {
				nextICIdentityID = item.ID
				changed = true
			}
			if nextOOCIdentityID == identity.ID {
				nextOOCIdentityID = item.ID
				changed = true
			}
			if changed {
				if _, err := model.ChannelIdentityModeConfigUpsertTx(tx, identity.UserID, identity.ChannelID, nextICIdentityID, nextOOCIdentityID); err != nil {
					return err
				}
			}
		}

		if err := syncTemporaryIdentityActivateModeTx(tx, identity.UserID, item.ID, input.ICOOCOnActivate); err != nil {
			return err
		}
		if err := syncTemporaryIdentityActivateModeTx(tx, identity.UserID, identity.ID, ""); err != nil {
			return err
		}

		if err := tx.Where("identity_id = ?", identity.ID).Delete(&model.ChannelIdentityVariantModel{}).Error; err != nil {
			return err
		}
		if err := tx.Where("identity_id = ?", identity.ID).Delete(&model.ChannelIdentityFolderMemberModel{}).Error; err != nil {
			return err
		}
		if err := model.CharacterRemarkDeleteByIdentityTx(tx, identity.ChannelID, identity.ID); err != nil {
			return err
		}
		if err := tx.Where("id = ?", identity.ID).Delete(&model.ChannelIdentityModel{}).Error; err != nil {
			return err
		}
		if !item.IsDefault {
			var hasDefault int64
			if err := tx.Model(&model.ChannelIdentityModel{}).
				Where("channel_id = ? AND user_id = ? AND is_default = ?", item.ChannelID, item.UserID, true).
				Count(&hasDefault).Error; err != nil {
				return err
			}
			if hasDefault == 0 {
				var fallback model.ChannelIdentityModel
				if err := tx.Where("channel_id = ? AND user_id = ?", item.ChannelID, item.UserID).
					Order("sort_order ASC, created_at ASC").
					Limit(1).
					Find(&fallback).Error; err != nil {
					return err
				}
				if fallback.ID != "" {
					if err := tx.Model(&model.ChannelIdentityModel{}).
						Where("id = ?", fallback.ID).
						Update("is_default", true).Error; err != nil {
						return err
					}
					if fallback.ID == item.ID {
						item.IsDefault = true
					}
				}
			}
		}
		item.FolderIDs = append([]string{}, folderIDs...)
		item.ICOOCOnActivate = input.ICOOCOnActivate
		result.Item = item
		return nil
	})
	if err != nil {
		return nil, err
	}
	affectedAssetIDs = append(affectedAssetIDs, theaterPresentationAssetIDs(result.Item.TheaterPresentation)...)
	if err := reconcileTheaterAppearanceAssetOrphans(context.Background(), affectedAssetIDs); err != nil {
		return nil, err
	}
	return result, nil
}

func ChannelIdentityDelete(userID string, channelID string, identityID string) error {
	return ChannelIdentityDeleteWithAccess(userID, userID, channelID, identityID)
}

func ChannelIdentityDeleteWithAccess(ownerUserID string, operatorUserID string, channelID string, identityID string) error {
	channelID = ResolveChannelResourceID(channelID) // 讨论区共享父频道的身份资源
	identity, err := model.ChannelIdentityValidateOwnership(identityID, ownerUserID, channelID)
	if err != nil {
		return err
	}
	if identity.SharedIdentityID != "" {
		if err := ensureSharedChannelIdentityOwner(ownerUserID, operatorUserID); err != nil {
			return err
		}
		copies, err := model.SharedChannelIdentityCopies(identity.SharedIdentityID)
		if err != nil {
			return err
		}
		var affectedAssetIDs []string
		for _, copy := range copies {
			ids, copyErr := channelIdentityReferencedTheaterAssetIDs(copy)
			if copyErr != nil {
				return copyErr
			}
			affectedAssetIDs = append(affectedAssetIDs, ids...)
		}
		_, err = SharedChannelIdentityDelete(ownerUserID, operatorUserID, identity.ID)
		if err != nil {
			return err
		}
		return reconcileTheaterAppearanceAssetOrphans(context.Background(), affectedAssetIDs)
	}
	affectedAssetIDs, err := channelIdentityReferencedTheaterAssetIDs(identity)
	if err != nil {
		return err
	}
	if err := model.ChannelIdentityVariantDeleteByIdentityIDs([]string{identity.ID}); err != nil {
		return err
	}
	if err := model.CharacterRemarkDeleteByIdentityTx(model.GetDB(), channelID, identity.ID); err != nil {
		return err
	}
	if err := model.ChannelIdentityDelete(identity.ID); err != nil {
		return err
	}
	if err := deleteWorldCharacterStateSubjectByChannel(channelID, WorldCharacterSubjectKey(identity)); err != nil {
		log.Printf("删除频道身份世界状态孤儿清理失败[channel=%s identity=%s]: %v", channelID, identity.ID, err)
	}
	if err := model.ChannelIdentityModeConfigClearIdentityReferences(ownerUserID, channelID, identity.ID); err != nil {
		return err
	}
	if err := syncTemporaryIdentityActivateMode(ownerUserID, identity.ID, ""); err != nil {
		return err
	}
	_ = model.ChannelIdentityFolderMemberDeleteByIdentityIDs([]string{identity.ID})

	if identity.IsDefault {
		// 重新指定一个默认身份
		items, err := model.ChannelIdentityList(channelID, ownerUserID)
		if err != nil {
			return err
		}
		if len(items) > 0 {
			if err := model.ChannelIdentityUpdate(items[0].ID, map[string]any{"is_default": true}); err != nil {
				return err
			}
		}
	}
	return reconcileTheaterAppearanceAssetOrphans(context.Background(), affectedAssetIDs)
}

func channelIdentityReferencedTheaterAssetIDs(identity *model.ChannelIdentityModel) ([]string, error) {
	if identity == nil {
		return nil, nil
	}
	assetIDs := theaterPresentationAssetIDs(identity.TheaterPresentation)
	variants, err := model.ChannelIdentityVariantListByIdentityID(identity.ChannelID, identity.UserID, identity.ID)
	if err != nil {
		return nil, err
	}
	for _, variant := range variants {
		if patch, exists := variantTheaterPresentationPatch(variant); exists {
			assetIDs = append(assetIDs, theaterPresentationPatchAssetIDs(patch)...)
		}
	}
	return assetIDs, nil
}

func ChannelIdentityResolve(userID string, channelID string, identityID string) (*model.ChannelIdentityModel, error) {
	channelID = ResolveChannelResourceID(channelID) // 讨论区共享父频道的身份资源
	if identityID == "" {
		identity, err := model.ChannelIdentityFindDefault(channelID, userID)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		return identity, nil
	}
	identity, err := model.ChannelIdentityValidateOwnership(identityID, userID, channelID)
	if err != nil {
		return nil, err
	}
	return identity, nil
}

func ChannelIdentityEnsureDefault(channelID string, userID string) error {
	channelID = ResolveChannelResourceID(channelID) // 讨论区共享父频道的身份资源
	_, err := model.ChannelIdentityFindDefault(channelID, userID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	items, err := model.ChannelIdentityList(channelID, userID)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	return model.ChannelIdentityUpdate(items[0].ID, map[string]any{"is_default": true})
}

func ChannelIdentitySerialize(item *model.ChannelIdentityModel) map[string]any {
	if item == nil {
		return nil
	}
	return map[string]any{
		"id":                       item.ID,
		"channelId":                item.ChannelID,
		"userId":                   item.UserID,
		"sharedIdentityId":         item.SharedIdentityID,
		"sharedRevision":           item.SharedRevision,
		"displayName":              item.DisplayName,
		"color":                    item.Color,
		"avatarAttachmentId":       item.AvatarAttachmentID,
		"avatarTextStyle":          item.AvatarTextStyle,
		"avatarDecorations":        item.AvatarDecorations,
		"theaterPresentation":      item.TheaterPresentation,
		"chatSkin":                 item.ChatSkin,
		"isDefault":                item.IsDefault,
		"isTemporary":              item.IsTemporary,
		"botAppearanceMode":        item.BotAppearanceMode,
		"variantResetMatchMode":    item.VariantResetMatchMode,
		"variantResetMatchConfig":  item.VariantResetMatchConfig,
		"variantResetMatchContent": item.VariantResetMatchContent,
		"icOocOnActivate":          item.ICOOCOnActivate,
		"sortOrder":                item.SortOrder,
		"folderIds":                item.FolderIDs,
	}
}

func ChannelIdentityValidateMessageIdentity(userID string, channelID string, identityID string) (*model.ChannelIdentityModel, error) {
	identity, err := ChannelIdentityResolve(userID, channelID, identityID)
	if err != nil {
		return nil, err
	}
	if identity == nil {
		return nil, nil
	}

	if ResolveChannelResourceID(channelID) != channelID {
		// 身份属于父频道；讨论区成员行会在发送时创建，不能把首次回复误判为不在频道内。
		if !ChannelDiscussionCanRead(userID, channelID) {
			return nil, fmt.Errorf("无权访问该讨论区")
		}
		return identity, nil
	}

	member, err := model.MemberGetByUserIDAndChannelIDBase(userID, channelID, "", false)
	if err != nil {
		return nil, err
	}
	if member == nil {
		return nil, fmt.Errorf("用户不在频道内")
	}
	return identity, nil
}

// EnsureHiddenDefaultIdentity 确保用户在频道内有一个隐形默认身份
// 如果不存在则根据用户主页信息自动创建
func EnsureHiddenDefaultIdentity(userID string, channelID string) (*model.ChannelIdentityModel, error) {
	channelID = ResolveChannelResourceID(channelID) // 讨论区共享父频道的身份资源
	userID = strings.TrimSpace(userID)
	channelID = strings.TrimSpace(channelID)
	if userID == "" || channelID == "" {
		return nil, nil
	}

	// 检查是否已存在隐形身份
	identity, err := model.ChannelIdentityFindHidden(channelID, userID)
	if err == nil && identity != nil {
		return identity, nil
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	// 获取用户信息
	user := model.UserGet(userID)
	if user == nil {
		return nil, fmt.Errorf("用户不存在")
	}

	// 创建隐形默认身份
	displayName := strings.TrimSpace(user.Nickname)
	if displayName == "" {
		displayName = strings.TrimSpace(user.Username)
	}
	if displayName == "" {
		displayName = "未知用户"
	}

	item := &model.ChannelIdentityModel{
		ChannelID:          channelID,
		UserID:             userID,
		DisplayName:        displayName,
		Color:              model.ChannelIdentityNormalizeColor(user.NickColor),
		AvatarAttachmentID: user.Avatar,
		IsDefault:          false,
		IsHidden:           true,
		SortOrder:          0,
	}

	if err := model.ChannelIdentityUpsert(item); err != nil {
		return nil, err
	}

	return item, nil
}
