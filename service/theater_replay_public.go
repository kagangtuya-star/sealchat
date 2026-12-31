package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"
	"gorm.io/gorm"

	"sealchat/model"
	"sealchat/protocol"
	"sealchat/utils"
)

const theaterReplayPublicUnnamedChannel = "未命名频道"

type TheaterReplayPublicTakeSummary struct {
	ID          string     `json:"id"`
	ChannelName string     `json:"channelName"`
	Status      string     `json:"status"`
	StartedAt   time.Time  `json:"startedAt"`
	StoppedAt   *time.Time `json:"stoppedAt"`
}

type TheaterReplayPublicChannelTakes struct {
	ChannelName string                           `json:"channelName"`
	IsRecording bool                             `json:"isRecording"`
	Takes       []TheaterReplayPublicTakeSummary `json:"takes"`
}

type TheaterReplayPublicManifest struct {
	WorldName string                            `json:"worldName"`
	Channels  []TheaterReplayPublicChannelTakes `json:"channels"`
	Takes     []TheaterReplayPublicTakeSummary  `json:"takes"`
}

type TheaterReplayPublicChannel struct {
	Name string `json:"name"`
}

type TheaterReplayPublicUser struct {
	Name          string `json:"name"`
	Nick          string `json:"nick"`
	Avatar        string `json:"avatar"`
	Discriminator string `json:"discriminator,omitempty"`
	IsBot         bool   `json:"is_bot"`
}

type TheaterReplayPublicMember struct {
	Name   string `json:"name,omitempty"`
	Nick   string `json:"nick,omitempty"`
	Avatar string `json:"avatar,omitempty"`
	Title  string `json:"title,omitempty"`
}

type TheaterReplayPublicDiceVisual struct {
	Version       int                          `json:"version"`
	RollID        string                       `json:"rollId"`
	MessageID     string                       `json:"messageId"`
	Seed          int64                        `json:"seed"`
	Groups        []protocol.DiceVisualGroup   `json:"groups"`
	Appearance    protocol.Dice3DSkin          `json:"appearance"`
	Motion        protocol.Dice3DMotionConfig  `json:"motion"`
	Audio         protocol.Dice3DAudioConfig   `json:"audio"`
	SurfaceMode   string                       `json:"surfaceMode"`
	CustomSurface protocol.Dice3DCustomSurface `json:"customSurface"`
	CreatedAt     int64                        `json:"createdAt"`
}

type TheaterReplayPublicMessage struct {
	Version      int64                          `json:"version,omitempty"`
	TTS          *protocol.MessageTTS           `json:"tts,omitempty"`
	ID           string                         `json:"id"`
	Channel      *TheaterReplayPublicChannel    `json:"channel,omitempty"`
	User         *TheaterReplayPublicUser       `json:"user,omitempty"`
	Identity     *protocol.MessageIdentity      `json:"identity,omitempty"`
	Member       *TheaterReplayPublicMember     `json:"member,omitempty"`
	Content      string                         `json:"content"`
	WidgetData   string                         `json:"widgetData,omitempty"`
	Elements     []*protocol.Element            `json:"elements,omitempty"`
	Timestamp    int64                          `json:"timestamp"`
	Quote        *TheaterReplayPublicMessage    `json:"quote,omitempty"`
	CreatedAt    int64                          `json:"createdAt"`
	UpdatedAt    int64                          `json:"updatedAt"`
	DisplayOrder float64                        `json:"displayOrder"`
	IcMode       string                         `json:"icMode"`
	IsEdited     bool                           `json:"isEdited"`
	EditCount    int                            `json:"editCount"`
	DiceVisual   *TheaterReplayPublicDiceVisual `json:"diceVisual,omitempty"`
}

type TheaterReplayPublicBeat struct {
	NetworkMusic *ReplayMusic                `json:"networkMusic,omitempty"`
	Kind         string                      `json:"kind"` // "message" | "stage"
	Index        int                         `json:"index"`
	Prelude      []TheaterReplayBeatEvent    `json:"prelude,omitempty"`
	Events       []TheaterReplayBeatEvent    `json:"events,omitempty"`
	Message      *TheaterReplayPublicMessage `json:"message,omitempty"`
	Audio        *TheaterReplayAudioState    `json:"audio"`
}

type TheaterReplayPublicPageResponse struct {
	Presentation   *replayPresentationPage        `json:"presentation,omitempty"`
	PageStartMusic *ReplayMusic                   `json:"pageStartMusic,omitempty"`
	Take           TheaterReplayPublicTakeSummary `json:"take"`
	Version        string                         `json:"version"`
	Cursor         string                         `json:"cursor"`
	Next           string                         `json:"next"`
	TotalBeats     int                            `json:"totalBeats"`
	PageStartIndex int                            `json:"pageStartIndex"`
	PageStartState map[string]json.RawMessage     `json:"pageStartState"`
	PageStartAudio *TheaterReplayAudioState       `json:"pageStartAudio"`
	AudioFormats   map[string]string              `json:"audioFormats,omitempty"`
	Beats          []TheaterReplayPublicBeat      `json:"beats"`
}

var (
	replayManagedTheaterResourceURLRe = regexp.MustCompile(`/api/v1/(?:worlds/[^/?#]+(?:/channels/[^/?#]+)?|public/ob/(?:[^/?#]+|channels/[^/?#]+))/theater/resources/([^/?#]+)(?:/variants/([^/?#]+))?/content/?`)
	replayAttachmentPathRe            = regexp.MustCompile(`^/api/v1/attachment/(?:id:)?([A-Za-z0-9_-]{2,128})$`)
	replayBareAttachmentIDRe          = regexp.MustCompile(`^[A-Za-z0-9_-]{2,128}$`)
	replaySatoriAtTagRe               = regexp.MustCompile(`(?i)<at\b([^>]*)/?>`)
	replaySatoriIDAttrRe              = regexp.MustCompile(`(?i)\bid\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	replaySatoriNameAttrRe            = regexp.MustCompile(`(?i)\bname\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	replayInternalSurfacePathRe       = regexp.MustCompile(`(?i)(?:^|#|/)internal/(?:iform|note|character|clue|clue-board|theater|theater-dialogue)(?:/|$|\?)`)
)

var replaySensitiveURLQueryKeys = map[string]struct{}{
	"token":                {},
	"playtoken":            {},
	"access_token":         {},
	"auth":                 {},
	"ticket":               {},
	"sig":                  {},
	"signature":            {},
	"key":                  {},
	"api_key":              {},
	"apikey":               {},
	"ob_slug":              {},
	"world":                {},
	"worldid":              {},
	"channel":              {},
	"channelid":            {},
	"userid":               {},
	"x-amz-signature":      {},
	"x-amz-credential":     {},
	"x-amz-security-token": {},
	"x-amz-algorithm":      {},
	"x-amz-signedheaders":  {},
	"x-amz-date":           {},
	"x-amz-expires":        {},
}

var replayPublicForbiddenStageKeys = map[string]struct{}{
	"worldId":        {},
	"world_id":       {},
	"channelId":      {},
	"channel_id":     {},
	"userId":         {},
	"user_id":        {},
	"ownerUserId":    {},
	"owner_user_id":  {},
	"targetUserId":   {},
	"target_user_id": {},
	"createdBy":      {},
	"created_by":     {},
	"updatedBy":      {},
	"updated_by":     {},
	"uploadedBy":     {},
	"uploaded_by":    {},
	"editedByUserId": {},
	"deletedBy":      {},
	"archivedBy":     {},
	"pinnedBy":       {},
	"roomId":         {},
	"room_id":        {},
}

// ValidatePublicTheaterReplaySlug checks whether a public share slug exists and is currently enabled.
func ValidatePublicTheaterReplaySlug(slug string) error {
	_, _, err := resolveEnabledReplayArchiveBySlug(model.GetDB(), slug)
	return err
}

func loadReplayPageAudioFormats(db *gorm.DB, worldID string, pageIDs map[string]struct{}) (map[string]string, error) {
	refs := db.Model(&model.TheaterReplayResourceRefModel{}).Select("resource_id").
		Where("world_id = ? AND kind = ?", worldID, model.TheaterReplayResourceKindAudio)
	ids := make([]string, 0, len(pageIDs))
	for id := range pageIDs {
		ids = append(ids, id)
	}
	formats := make(map[string]string)
	for start := 0; start < len(ids); start += 500 {
		var assets []model.AudioAsset
		if err := db.Select("id, scope, world_id, object_key").
			Where("id IN ? AND id IN (?)", ids[start:min(start+500, len(ids))], refs).Find(&assets).Error; err != nil {
			return nil, err
		}
		for i := range assets {
			if format := replayAudioFormatFromObjectKey(assets[i].ObjectKey); format != "" && isAudioAssetAccessibleForWorld(&assets[i], worldID) {
				formats[assets[i].ID] = format
			}
		}
	}
	if len(formats) == 0 {
		return nil, nil
	}
	return formats, nil
}

func resolveEnabledReplayArchiveBySlug(db *gorm.DB, slug string) (*model.TheaterReplayArchiveModel, *model.WorldModel, error) {
	normalized, err := normalizeTheaterReplayShareSlug(slug)
	if err != nil {
		return nil, nil, ErrTheaterReplayNotFound
	}
	var archive model.TheaterReplayArchiveModel
	if err := db.Where("share_slug = ? AND share_enabled = ?", normalized, true).First(&archive).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrTheaterReplayNotFound
		}
		return nil, nil, err
	}
	var world model.WorldModel
	if err := db.Select("id", "name").Where("id = ?", archive.WorldID).First(&world).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrTheaterReplayNotFound
		}
		return nil, nil, err
	}
	return &archive, &world, nil
}

func safePublicReplayChannelName(name string, channelID string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == strings.TrimSpace(channelID) {
		return theaterReplayPublicUnnamedChannel
	}
	return trimmed
}

// GetPublicTheaterReplayManifest returns the anonymous manifest for a shared replay archive.
func GetPublicTheaterReplayManifest(slug string) (*TheaterReplayPublicManifest, error) {
	db := model.GetDB()
	archive, world, err := resolveEnabledReplayArchiveBySlug(db, slug)
	if err != nil {
		return nil, err
	}

	var takes []model.TheaterReplayTakeModel
	if err := db.Where("world_id = ?", archive.WorldID).Order("started_at ASC, id ASC").Find(&takes).Error; err != nil {
		return nil, err
	}

	channelIDs := make([]string, 0)
	seenChan := map[string]bool{}
	for _, t := range takes {
		if !seenChan[t.ChannelID] {
			seenChan[t.ChannelID] = true
			channelIDs = append(channelIDs, t.ChannelID)
		}
	}
	channelNameByID := map[string]string{}
	if len(channelIDs) > 0 {
		var channels []model.ChannelModel
		if err := db.Select("id", "name").Where("id IN ?", channelIDs).Find(&channels).Error; err != nil {
			return nil, err
		}
		for _, ch := range channels {
			channelNameByID[ch.ID] = strings.TrimSpace(ch.Name)
		}
	}

	manifest := &TheaterReplayPublicManifest{
		WorldName: strings.TrimSpace(world.Name),
		Channels:  []TheaterReplayPublicChannelTakes{},
		Takes:     make([]TheaterReplayPublicTakeSummary, 0, len(takes)),
	}
	groupOrder := make([]string, 0, len(channelIDs))
	groupMap := map[string]*TheaterReplayPublicChannelTakes{}
	for _, t := range takes {
		chName := safePublicReplayChannelName(channelNameByID[t.ChannelID], t.ChannelID)
		summary := TheaterReplayPublicTakeSummary{
			ID:          t.ID,
			ChannelName: chName,
			Status:      t.Status,
			StartedAt:   t.StartedAt,
			StoppedAt:   t.StoppedAt,
		}
		manifest.Takes = append(manifest.Takes, summary)
		group, exists := groupMap[t.ChannelID]
		if !exists {
			group = &TheaterReplayPublicChannelTakes{
				ChannelName: chName,
				Takes:       []TheaterReplayPublicTakeSummary{},
			}
			groupMap[t.ChannelID] = group
			groupOrder = append(groupOrder, t.ChannelID)
		}
		group.Takes = append(group.Takes, summary)
		if t.Status == model.TheaterReplayTakeStatusRecording {
			group.IsRecording = true
		}
	}
	for _, chID := range groupOrder {
		manifest.Channels = append(manifest.Channels, *groupMap[chID])
	}
	return manifest, nil
}

// GetPublicTheaterReplayBeats returns a content-layer projected page of beats for a shared replay archive.
func GetPublicTheaterReplayBeats(slug, takeID, cursor string, limit int) (*TheaterReplayPublicPageResponse, error) {
	db := model.GetDB()
	archive, _, err := resolveEnabledReplayArchiveBySlug(db, slug)
	if err != nil {
		return nil, err
	}
	resolvedSlug := strings.TrimSpace(*archive.ShareSlug)
	takeID = strings.TrimSpace(takeID)
	cursor = strings.TrimSpace(cursor)
	if takeID == "" {
		return nil, ErrTheaterReplayNotFound
	}
	if limit <= 0 {
		limit = theaterReplayDefaultPageLimit
	}
	if limit > theaterReplayMaxPageLimit {
		limit = theaterReplayMaxPageLimit
	}

	var parsedCursor *theaterReplayCursorToken
	if cursor != "" {
		tok, err := decodeReplayCursor(cursor)
		if err != nil {
			return nil, err
		}
		parsedCursor = &tok
	}

	maxAttempts := 1
	if parsedCursor == nil {
		maxAttempts = 2
	}

	for attempt := 0; attempt < maxAttempts; attempt++ {
		compiled, err := compileTheaterReplayTake(db, archive.WorldID, takeID)
		if err != nil {
			return nil, err
		}
		startIndex := 0
		if parsedCursor != nil {
			if parsedCursor.Version != compiled.Version {
				return nil, ErrTheaterReplayStale
			}
			startIndex = parsedCursor.BeatIndex
		}
		if startIndex > len(compiled.Beats) {
			startIndex = len(compiled.Beats)
		}
		endIndex := startIndex + limit
		if endIndex > len(compiled.Beats) {
			endIndex = len(compiled.Beats)
		}

		pageStartState := compiled.stateBeforeBeat(startIndex)
		pageStartAudio := compiled.audioBeforeBeat(startIndex)
		pageSkeletons := compiled.Beats[startIndex:endIndex]

		msgIDs := make([]string, 0, len(pageSkeletons))
		for _, b := range pageSkeletons {
			if b.Kind == "message" && b.MessageID != "" {
				msgIDs = append(msgIDs, b.MessageID)
			}
		}
		publicChannelName := safePublicReplayChannelName(compiled.ChannelName, compiled.ChannelID)
		hydratedMsgs, missingAny, err := hydrateReplayMessages(db, compiled.ChannelID, publicChannelName, msgIDs, compiled.MsgBeatIndex)
		if err != nil {
			return nil, err
		}
		if missingAny {
			replayCompilerCache.deleteKey(compiled.TakeID + "\x00" + compiled.Version)
			if parsedCursor != nil || attempt+1 >= maxAttempts {
				return nil, ErrTheaterReplayStale
			}
			continue
		}

		pageAudioIDs := map[string]struct{}{}
		addAudioState := func(state *TheaterReplayAudioState) {
			if state != nil {
				for _, track := range state.Tracks {
					if track.AssetID != nil {
						pageAudioIDs[*track.AssetID] = struct{}{}
					}
					for _, id := range track.PlaylistAssetIDs {
						pageAudioIDs[id] = struct{}{}
					}
				}
			}
		}
		addAudioState(pageStartAudio)
		projectedState := projectReplayStageEntitiesForPublic(pageStartState, resolvedSlug, pageAudioIDs)

		beats := make([]TheaterReplayPublicBeat, 0, len(pageSkeletons))
		for _, b := range pageSkeletons {
			addAudioState(b.Audio)
			beat := TheaterReplayPublicBeat{
				NetworkMusic: b.NetworkMusic,
				Kind:         b.Kind,
				Index:        b.Index,
				Audio:        projectReplayAudioStateForPublic(b.Audio),
			}
			if b.Kind == "message" {
				beat.Prelude = projectReplayBeatEventsForPublic(b.Prelude, resolvedSlug, pageAudioIDs)
				beat.Message = projectReplayMessageForPublic(hydratedMsgs[b.MessageID], publicChannelName)
			} else {
				beat.Events = projectReplayBeatEventsForPublic(b.Events, resolvedSlug, pageAudioIDs)
			}
			beats = append(beats, beat)
		}
		audioFormats, err := loadReplayPageAudioFormats(db, archive.WorldID, pageAudioIDs)
		if err != nil {
			return nil, err
		}

		nextCursor := ""
		if endIndex < len(compiled.Beats) {
			nextCursor = encodeReplayCursor(compiled.Version, endIndex)
		}

		return &TheaterReplayPublicPageResponse{
			Take: TheaterReplayPublicTakeSummary{
				ID:          compiled.TakeID,
				ChannelName: publicChannelName,
				Status:      compiled.Status,
				StartedAt:   compiled.StartedAt,
				StoppedAt:   compiled.StoppedAt,
			},
			Version:        compiled.Version,
			Cursor:         encodeReplayCursor(compiled.Version, startIndex),
			Next:           nextCursor,
			TotalBeats:     len(compiled.Beats),
			PageStartIndex: startIndex,
			PageStartState: projectedState,
			Presentation:   compiled.presentationPage(startIndex, endIndex, slug),
			PageStartAudio: projectReplayAudioStateForPublic(pageStartAudio),
			PageStartMusic: compiled.musicBeforeBeat(startIndex),
			AudioFormats:   audioFormats,
			Beats:          beats,
		}, nil
	}
	return nil, ErrTheaterReplayStale
}

// LocatePublicTheaterReplayMessage locates a message within a shared replay take.
func LocatePublicTheaterReplayMessage(slug, takeID, messageID string) (*TheaterReplayLocateResponse, error) {
	db := model.GetDB()
	archive, _, err := resolveEnabledReplayArchiveBySlug(db, slug)
	if err != nil {
		return nil, err
	}
	takeID = strings.TrimSpace(takeID)
	messageID = strings.TrimSpace(messageID)
	if takeID == "" || messageID == "" {
		return nil, ErrTheaterReplayNotFound
	}
	compiled, err := compileTheaterReplayTake(db, archive.WorldID, takeID)
	if err != nil {
		return nil, err
	}
	beatIndex, ok := compiled.MsgBeatIndex[messageID]
	if !ok {
		return nil, ErrTheaterReplayNotFound
	}
	pageStart := (beatIndex / theaterReplayDefaultPageLimit) * theaterReplayDefaultPageLimit
	return &TheaterReplayLocateResponse{
		TakeID:         compiled.TakeID,
		MessageID:      messageID,
		Version:        compiled.Version,
		Cursor:         encodeReplayCursor(compiled.Version, pageStart),
		BeatIndex:      beatIndex,
		PageStartIndex: pageStart,
		TotalBeats:     len(compiled.Beats),
	}, nil
}

// ResolvePublicTheaterReplayTheaterResource verifies reference authorization and resolves a theater resource for public replay.
func ResolvePublicTheaterReplayTheaterResource(ctx context.Context, slug, resourceID, variantName string) (*TheaterResourceContent, error) {
	db := model.GetDB()
	archive, _, err := resolveEnabledReplayArchiveBySlug(db, slug)
	if err != nil {
		return nil, err
	}
	resourceID = strings.TrimSpace(resourceID)
	if resourceID == "" {
		return nil, ErrTheaterReplayNotFound
	}
	var count int64
	if err := db.Model(&model.TheaterReplayResourceRefModel{}).
		Where("world_id = ? AND kind = ? AND resource_id = ?", archive.WorldID, model.TheaterReplayResourceKindTheater, resourceID).
		Count(&count).Error; err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, ErrTheaterReplayAssetForbidden
	}

	room, err := model.TheaterRoomFindByWorld(archive.WorldID)
	if err != nil {
		return nil, err
	}
	if room == nil {
		return nil, ErrTheaterReplayNotFound
	}
	resource, err := model.TheaterResourceGet(room.ID, resourceID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTheaterReplayNotFound
		}
		return nil, err
	}
	if resource == nil || resource.Status != "ready" {
		return nil, ErrTheaterReplayNotFound
	}
	attachmentID := resource.AttachmentID
	var variant *model.TheaterResourceVariantModel
	trimmedVariant := strings.TrimSpace(variantName)
	if trimmedVariant != "" && !strings.EqualFold(trimmedVariant, "original") {
		var row model.TheaterResourceVariantModel
		if err := db.Where("resource_id = ? AND name = ? AND status = ?", resource.ID, trimmedVariant, "ready").Limit(1).Find(&row).Error; err != nil {
			return nil, err
		}
		if row.ID == "" {
			return nil, ErrTheaterReplayNotFound
		}
		variant = &row
		attachmentID = row.AttachmentID
	}
	var attachment model.AttachmentModel
	if err := db.Where("id = ?", attachmentID).First(&attachment).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTheaterReplayNotFound
		}
		return nil, err
	}
	_ = ctx
	return &TheaterResourceContent{Resource: resource, Variant: variant, Attachment: &attachment}, nil
}

// ResolvePublicTheaterReplayAudioAsset verifies reference authorization and returns the audio asset.
func ResolvePublicTheaterReplayAudioAsset(slug, assetID string) (*model.AudioAsset, error) {
	db := model.GetDB()
	archive, _, err := resolveEnabledReplayArchiveBySlug(db, slug)
	if err != nil {
		return nil, err
	}
	assetID = strings.TrimSpace(assetID)
	if assetID == "" {
		return nil, ErrTheaterReplayNotFound
	}
	var count int64
	if err := db.Model(&model.TheaterReplayResourceRefModel{}).
		Where("world_id = ? AND kind = ? AND resource_id = ?", archive.WorldID, model.TheaterReplayResourceKindAudio, assetID).
		Count(&count).Error; err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, ErrTheaterReplayAssetForbidden
	}
	asset, err := AudioGetAsset(assetID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTheaterReplayNotFound
		}
		return nil, err
	}
	if !isAudioAssetAccessibleForWorld(asset, archive.WorldID) {
		return nil, ErrTheaterReplayAssetForbidden
	}
	return asset, nil
}

// ResolvePublicTheaterReplayAttachment verifies that the attachment belongs to a currently visible message
// inside at least one active take interval of the shared world, and returns the AttachmentModel.
func ResolvePublicTheaterReplayAttachment(slug, rawAttachmentID string) (*model.AttachmentModel, error) {
	db := model.GetDB()
	archive, _, err := resolveEnabledReplayArchiveBySlug(db, slug)
	if err != nil {
		return nil, err
	}
	attachmentID := normalizeReplayAttachmentID(rawAttachmentID)
	if attachmentID == "" {
		return nil, ErrTheaterReplayNotFound
	}
	authorized, err := isAttachmentAuthorizedForReplayWorld(db, archive.WorldID, attachmentID)
	if err != nil {
		return nil, err
	}
	if !authorized {
		return nil, ErrTheaterReplayAssetForbidden
	}
	var att model.AttachmentModel
	if err := db.Where("id = ?", attachmentID).Limit(1).Find(&att).Error; err != nil {
		return nil, err
	}
	if att.ID == "" || att.IsTTSManaged() {
		return nil, ErrTheaterReplayNotFound
	}
	return &att, nil
}

// ResolvePublicTheaterReplayTTSAttachment verifies that the requested TTS audio (by messageId or audioResourceId)
// belongs to a currently visible message inside an active take interval with valid ready TTS.
func ResolvePublicTheaterReplayTTSAttachment(slug, rawID string) (*model.AttachmentModel, error) {
	db := model.GetDB()
	archive, _, err := resolveEnabledReplayArchiveBySlug(db, slug)
	if err != nil {
		return nil, err
	}
	reqID := strings.TrimSpace(rawID)
	if reqID == "" {
		return nil, ErrTheaterReplayNotFound
	}
	resourceID, err := resolveAuthorizedTTSResourceForReplayWorld(db, archive.WorldID, reqID)
	if err != nil {
		return nil, err
	}
	if resourceID == "" {
		return nil, ErrTheaterReplayAssetForbidden
	}
	var att model.AttachmentModel
	if err := db.Where("id = ?", resourceID).First(&att).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTheaterReplayNotFound
		}
		return nil, err
	}
	return &att, nil
}

func loadActiveReplayTakesForWorld(db *gorm.DB, worldID string) ([]model.TheaterReplayTakeModel, error) {
	var takes []model.TheaterReplayTakeModel
	if err := db.Where("world_id = ?", worldID).Order("started_at ASC, id ASC").Find(&takes).Error; err != nil {
		return nil, err
	}
	if len(takes) == 0 {
		return nil, nil
	}
	chIDSet := map[string]struct{}{}
	chIDs := make([]string, 0, len(takes))
	for _, t := range takes {
		if _, ok := chIDSet[t.ChannelID]; !ok {
			chIDSet[t.ChannelID] = struct{}{}
			chIDs = append(chIDs, t.ChannelID)
		}
	}
	var activeChannels []struct {
		ID string `gorm:"column:id"`
	}
	if err := db.Model(&model.ChannelModel{}).
		Select("id").
		Where("id IN ? AND status = ?", chIDs, model.ChannelStatusActive).
		Find(&activeChannels).Error; err != nil {
		return nil, err
	}
	activeSet := make(map[string]struct{}, len(activeChannels))
	for _, ch := range activeChannels {
		activeSet[ch.ID] = struct{}{}
	}
	out := make([]model.TheaterReplayTakeModel, 0, len(takes))
	for _, t := range takes {
		if _, ok := activeSet[t.ChannelID]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

type replayTakeInterval struct {
	startMode string
	startKey  replaySortKey
	startTime time.Time
	endMode   string
	endKey    replaySortKey
	endTime   time.Time
}

func resolveReplayTakeInterval(db *gorm.DB, take model.TheaterReplayTakeModel) (replayTakeInterval, error) {
	sm, sk, st, err := resolveReplayStartBound(db, take)
	if err != nil {
		return replayTakeInterval{}, err
	}
	em, ek, et, err := resolveReplayEndBound(db, take)
	if err != nil {
		return replayTakeInterval{}, err
	}
	return replayTakeInterval{
		startMode: sm, startKey: sk, startTime: st,
		endMode: em, endKey: ek, endTime: et,
	}, nil
}

func (iv replayTakeInterval) applyCoarseBounds(q *gorm.DB) *gorm.DB {
	if iv.startMode == "msg" {
		q = q.Where("display_order >= ?", iv.startKey.Order)
	} else if iv.startMode == "time" {
		q = q.Where("created_at >= ?", iv.startTime.UTC().Add(-time.Second))
	}
	if iv.endMode == "msg" {
		q = q.Where("display_order <= ?", iv.endKey.Order)
	} else if iv.endMode == "time" {
		q = q.Where("created_at <= ?", iv.endTime.UTC().Add(time.Second))
	}
	return q
}

func (iv replayTakeInterval) contains(order float64, createdAt time.Time, msgID string) bool {
	mk := replaySortKey{Order: order, CreatedAt: createdAt, ID: msgID}
	switch iv.startMode {
	case "msg":
		if compareReplaySortKey(mk, iv.startKey) <= 0 {
			return false
		}
	case "time":
		if !createdAt.UTC().After(iv.startTime.UTC()) {
			return false
		}
	}
	switch iv.endMode {
	case "msg":
		if compareReplaySortKey(mk, iv.endKey) > 0 {
			return false
		}
	case "time":
		if createdAt.UTC().After(iv.endTime.UTC()) {
			return false
		}
	}
	return true
}

func isAttachmentAuthorizedForReplayWorld(db *gorm.DB, worldID, attachmentID string) (bool, error) {
	takes, err := loadActiveReplayTakesForWorld(db, worldID)
	if err != nil || len(takes) == 0 {
		return false, err
	}

	likePattern := "%" + escapeSQLLike(attachmentID) + "%"

	// Find users/members whose current avatar matches this attachmentID so sender avatars are covered without scanning all messages.
	var avatarUsers []struct {
		ID     string `gorm:"column:id"`
		Avatar string `gorm:"column:avatar"`
	}
	if err := db.Model(&model.UserModel{}).
		Select("id, avatar").
		Where("avatar LIKE ? ESCAPE '!'", likePattern).
		Find(&avatarUsers).Error; err != nil {
		return false, err
	}
	matchingUserIDs := make([]string, 0)
	for _, u := range avatarUsers {
		if attachmentRefMatchesID(u.Avatar, attachmentID) {
			matchingUserIDs = append(matchingUserIDs, u.ID)
		}
	}

	for _, take := range takes {
		iv, err := resolveReplayTakeInterval(db, take)
		if err != nil {
			return false, err
		}

		q := db.Model(&model.MessageModel{}).
			Preload("User").
			Where(theaterReplayVisibleMessageWhere, take.ChannelID, false, false, false, false)
		q = iv.applyCoarseBounds(q)

		cond := db.Where(
			"content LIKE ? ESCAPE '!' OR sender_identity_avatar_id LIKE ? ESCAPE '!' OR sender_identity_decoration LIKE ? ESCAPE '!' OR sender_theater_presentation LIKE ? ESCAPE '!' OR sender_chat_skin LIKE ? ESCAPE '!'",
			likePattern, likePattern, likePattern, likePattern, likePattern,
		)
		if len(matchingUserIDs) > 0 {
			cond = cond.Or("user_id IN ?", matchingUserIDs)
		}
		q = q.Where(cond)

		var candidates []*model.MessageModel
		if err := q.Find(&candidates).Error; err != nil {
			return false, err
		}
		for _, msg := range candidates {
			if msg == nil {
				continue
			}
			if !iv.contains(msg.DisplayOrder, msg.CreatedAt, msg.ID) {
				continue
			}
			if messageContainsAttachmentID(msg, attachmentID) {
				return true, nil
			}
		}
	}
	return false, nil
}

func resolveAuthorizedTTSResourceForReplayWorld(db *gorm.DB, worldID, reqID string) (string, error) {
	takes, err := loadActiveReplayTakesForWorld(db, worldID)
	if err != nil || len(takes) == 0 {
		return "", err
	}
	likePattern := "%" + escapeSQLLike(reqID) + "%"
	for _, take := range takes {
		iv, err := resolveReplayTakeInterval(db, take)
		if err != nil {
			return "", err
		}
		q := db.Model(&model.MessageModel{}).
			Select("id, display_order, created_at, edit_count, tts_data").
			Where(theaterReplayVisibleMessageWhere, take.ChannelID, false, false, false, false).
			Where("id = ? OR tts_data LIKE ? ESCAPE '!'", reqID, likePattern)
		q = iv.applyCoarseBounds(q)

		var candidates []model.MessageModel
		if err := q.Find(&candidates).Error; err != nil {
			return "", err
		}
		for i := range candidates {
			msg := &candidates[i]
			if !iv.contains(msg.DisplayOrder, msg.CreatedAt, msg.ID) {
				continue
			}
			valid := msg.ValidTTS()
			if valid == nil || valid.Status != "ready" {
				continue
			}
			audioResID := strings.TrimSpace(valid.AudioResourceID)
			if audioResID == "" {
				continue
			}
			if msg.ID == reqID || audioResID == reqID {
				return audioResID, nil
			}
		}
	}
	return "", nil
}

func escapeSQLLike(s string) string {
	s = strings.ReplaceAll(s, "!", "!!")
	s = strings.ReplaceAll(s, "%", "!%")
	s = strings.ReplaceAll(s, "_", "!_")
	return s
}

func normalizeReplayAttachmentID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	trimmed = strings.TrimPrefix(trimmed, "id:")
	if m := replayAttachmentPathRe.FindStringSubmatch(trimmed); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	if !replayBareAttachmentIDRe.MatchString(trimmed) {
		return ""
	}
	return trimmed
}

func attachmentRefMatchesID(raw, targetID string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || targetID == "" {
		return false
	}
	if trimmed == targetID || trimmed == "id:"+targetID {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Opaque != "" || u.User != nil {
		return false
	}
	path := u.EscapedPath()
	if u.Host != "" || u.Scheme != "" {
		cfg := utils.GetConfig()
		if cfg == nil || !IsTheaterInternalIFormURL(*cfg, u) {
			return false
		}
		path = strings.TrimPrefix(path, strings.TrimRight(cfg.WebUrl, "/"))
	} else if cfg := utils.GetConfig(); cfg != nil {
		path = strings.TrimPrefix(path, strings.TrimRight(cfg.WebUrl, "/"))
	}
	m := replayAttachmentPathRe.FindStringSubmatch(path)
	return len(m) == 2 && m[1] == targetID
}

func messageContainsAttachmentID(msg *model.MessageModel, targetID string) bool {
	if msg == nil || targetID == "" {
		return false
	}
	if msg.User != nil && attachmentRefMatchesID(msg.User.Avatar, targetID) {
		return true
	}
	if attachmentRefMatchesID(msg.SenderIdentityAvatarID, targetID) {
		return true
	}
	for _, dec := range msg.SenderIdentityDecorations {
		if attachmentRefMatchesID(dec.ResourceAttachmentID, targetID) ||
			attachmentRefMatchesID(dec.FallbackAttachmentID, targetID) {
			return true
		}
	}
	if p := msg.SenderTheaterPresentation; p != nil {
		if visualLayerHasAttachmentID(p.Portrait, targetID) || visualLayerHasAttachmentID(p.Dialogue.Frame, targetID) {
			return true
		}
		for i := range p.PortraitDecorations {
			if visualLayerHasAttachmentID(&p.PortraitDecorations[i], targetID) {
				return true
			}
		}
	}
	if structuredContentHasAttachmentID(msg.Content, targetID) {
		return true
	}
	for _, id := range protocol.ChatSkinAttachmentIDs(msg.SenderChatSkin) {
		if id == targetID {
			return true
		}
	}
	return false
}

func visualLayerHasAttachmentID(layer *protocol.TheaterVisualLayer, targetID string) bool {
	if layer == nil {
		return false
	}
	return attachmentRefMatchesID(layer.Media.ResourceAttachmentID, targetID) ||
		attachmentRefMatchesID(layer.Media.FallbackAttachmentID, targetID) ||
		attachmentRefMatchesID(layer.Media.AssetID, targetID)
}

var replayTipTapAttachmentNodeTypes = map[string]struct{}{
	"image":      {},
	"file":       {},
	"attachment": {},
	"audio":      {},
	"video":      {},
	"sticker":    {},
}

// structuredContentHasAttachmentID checks only structured media/attachment nodes in TipTap JSON
// or explicit HTML/Satori media tag attributes. Plain text occurrences of "id:xxx" never authorize access.
func structuredContentHasAttachmentID(raw, targetID string) bool {
	if raw == "" || !strings.Contains(raw, targetID) {
		return false
	}
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var parsed map[string]any
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil && parsed["type"] == "doc" {
			return tipTapNodeHasAttachmentID(parsed, targetID)
		}
		return false
	}
	z := html.NewTokenizer(strings.NewReader(raw))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return false
		case html.StartTagToken, html.SelfClosingTagToken:
			tag := z.Token()
			switch tag.Data {
			case "img", "image", "audio", "video", "file":
				for _, attr := range tag.Attr {
					if attr.Key == "src" || attr.Key == "url" {
						if strings.TrimSpace(attr.Val) != targetID && attachmentRefMatchesID(attr.Val, targetID) {
							return true
						}
						break
					}
				}
			}
		}
	}
}

func tipTapNodeHasAttachmentID(node any, targetID string) bool {
	rec, ok := node.(map[string]any)
	if !ok {
		return false
	}
	nodeType, _ := rec["type"].(string)
	if _, isMediaNode := replayTipTapAttachmentNodeTypes[strings.ToLower(strings.TrimSpace(nodeType))]; isMediaNode {
		if attrs, ok := rec["attrs"].(map[string]any); ok {
			for _, key := range []string{"src", "url", "attachmentId"} {
				if val, ok := attrs[key].(string); ok && strings.TrimSpace(val) != "" {
					// A fallback attribute is not a reference when a source is already set.
					if attachmentRefMatchesID(val, targetID) {
						return true
					}
					break
				}
			}
		}
	}
	if marks, ok := rec["marks"].([]any); ok && nodeType == "text" {
		for _, markRaw := range marks {
			mark, ok := markRaw.(map[string]any)
			if !ok {
				continue
			}
			markType, _ := mark["type"].(string)
			if markType == "link" || markType == "smartLink" {
				if attrs, ok := mark["attrs"].(map[string]any); ok {
					if href, ok := attrs["href"].(string); ok && strings.TrimSpace(href) != targetID && attachmentRefMatchesID(href, targetID) {
						return true
					}
				}
			}
		}
	}
	if children, ok := rec["content"].([]any); ok {
		for _, child := range children {
			if tipTapNodeHasAttachmentID(child, targetID) {
				return true
			}
		}
	}
	return false
}

func buildPublicReplayTheaterResourceURL(slug, resourceID, variant string) string {
	base := "/api/v1/public/theater-replay/" + url.PathEscape(slug) + "/assets/theater_resource/" + url.PathEscape(resourceID)
	v := strings.TrimSpace(variant)
	if v != "" && !strings.EqualFold(v, "original") {
		base += "?variant=" + url.QueryEscape(v)
	}
	return base
}

func rewriteManagedTheaterURLForPublic(rawURL, slug string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return rawURL, false
	}
	m := replayManagedTheaterResourceURLRe.FindStringSubmatch(u.Path)
	if len(m) < 2 {
		return rawURL, false
	}
	resID, err := url.PathUnescape(m[1])
	if err != nil {
		resID = m[1]
	}
	variant := ""
	if len(m) >= 3 && m[2] != "" {
		if decoded, decErr := url.PathUnescape(m[2]); decErr == nil {
			variant = decoded
		} else {
			variant = m[2]
		}
	}
	return buildPublicReplayTheaterResourceURL(slug, strings.TrimSpace(resID), variant), true
}

func projectReplayStageEntitiesForPublic(entities map[string]json.RawMessage, slug string, audioIDs map[string]struct{}) map[string]json.RawMessage {
	collectReplayStageAudioIDs(entities, audioIDs)
	out := make(map[string]json.RawMessage, len(entities))
	for path, raw := range entities {
		out[path] = projectReplayStageEntityForPublic(raw, slug)
	}
	return out
}

func projectReplayStageEntityForPublic(raw json.RawMessage, slug string) json.RawMessage {
	if len(raw) == 0 || !json.Valid(raw) {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		return raw
	}
	projected := projectReplayStageValueForPublic(parsed, slug)
	encoded, err := json.Marshal(projected)
	if err != nil {
		return raw
	}
	return encoded
}

func projectReplayStageValueForPublic(node any, slug string) any {
	switch v := node.(type) {
	case map[string]any:
		resID, _ := v["resourceId"].(string)
		resID = strings.TrimSpace(resID)
		rawURL, hasURL := v["url"].(string)

		if resID != "" {
			if !hasURL || strings.TrimSpace(rawURL) == "" {
				v["url"] = buildPublicReplayTheaterResourceURL(slug, resID, "")
			} else if rewritten, ok := rewriteManagedTheaterURLForPublic(rawURL, slug); ok {
				v["url"] = rewritten
			} else if isManagedOrSignedResourceURL(rawURL) {
				v["url"] = buildPublicReplayTheaterResourceURL(slug, resID, "")
			}
		}

		for key, val := range v {
			if _, forbidden := replayPublicForbiddenStageKeys[key]; forbidden {
				delete(v, key)
				continue
			}
			lower := strings.ToLower(key)
			if text, ok := val.(string); ok && (strings.HasSuffix(lower, "url") || lower == "src" || lower == "href" || lower == "source") {
				v[key] = projectReplayStageURL(text, slug)
			} else {
				v[key] = projectReplayStageValueForPublic(val, slug)
			}
		}
		return v
	case []any:
		for i, item := range v {
			v[i] = projectReplayStageValueForPublic(item, slug)
		}
		return v
	case string:
		lower := strings.ToLower(strings.TrimSpace(v))
		if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "/") || strings.HasPrefix(lower, "#/") {
			return projectReplayStageURL(v, slug)
		}
		return v
	default:
		return node
	}
}

func projectReplayStageURL(raw, slug string) string {
	if strings.Contains(raw, "/theater/resources/") {
		if rewritten, ok := rewriteManagedTheaterURLForPublic(raw, slug); ok {
			return rewritten
		}
	}
	return sanitizeReplayPublicURLString(raw)
}

func sanitizeReplayPublicURLString(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return raw
	}
	if replayInternalSurfacePathRe.MatchString(trimmed) {
		return ""
	}
	if !strings.ContainsAny(trimmed, "?#") && !strings.Contains(trimmed, "://") {
		return raw
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	if u.User != nil || replayInternalSurfacePathRe.MatchString(u.Path) || replayInternalSurfacePathRe.MatchString(u.Fragment) {
		return ""
	}
	changed := false
	if u.RawQuery != "" {
		q, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return ""
		}
		for k := range q {
			if strings.EqualFold(k, "playToken") {
				return ""
			}
			if _, sensitive := replaySensitiveURLQueryKeys[strings.ToLower(k)]; sensitive {
				q.Del(k)
				changed = true
			}
		}
		if changed {
			u.RawQuery = q.Encode()
		}
	}
	if idx := strings.IndexByte(u.Fragment, '?'); idx >= 0 || strings.Contains(u.Fragment, "=") {
		fragBase := ""
		if idx >= 0 {
			fragBase = u.Fragment[:idx+1]
		}
		fragQuery, parseErr := url.ParseQuery(u.Fragment[idx+1:])
		if parseErr != nil {
			return ""
		}
		fragChanged := false
		for k := range fragQuery {
			if _, sensitive := replaySensitiveURLQueryKeys[strings.ToLower(k)]; sensitive {
				fragQuery.Del(k)
				fragChanged = true
			}
		}
		if fragChanged {
			if encoded := fragQuery.Encode(); encoded != "" {
				u.Fragment = fragBase + encoded
			} else {
				u.Fragment = strings.TrimSuffix(fragBase, "?")
			}
			changed = true
		}
	}
	if !changed {
		return raw
	}
	return u.String()
}

func projectReplayAudioStateForPublic(state *TheaterReplayAudioState) *TheaterReplayAudioState {
	if state == nil {
		return nil
	}
	tracks := make([]TheaterReplayAudioTrack, len(state.Tracks))
	for i, tr := range state.Tracks {
		tr.PlaylistFolderID = nil
		tr.AssetID = cloneStringPtr(tr.AssetID)
		tr.PlaylistMode = cloneStringPtr(tr.PlaylistMode)
		if len(tr.PlaylistAssetIDs) > 0 {
			tr.PlaylistAssetIDs = append([]string(nil), tr.PlaylistAssetIDs...)
		}
		tracks[i] = tr
	}
	return &TheaterReplayAudioState{
		ScopeType:    state.ScopeType,
		Tracks:       tracks,
		PositionSec:  state.PositionSec,
		IsPlaying:    state.IsPlaying,
		LoopEnabled:  state.LoopEnabled,
		PlaybackRate: state.PlaybackRate,
	}
}

func projectReplayBeatEventsForPublic(events []TheaterReplayBeatEvent, slug string, audioIDs map[string]struct{}) []TheaterReplayBeatEvent {
	if len(events) == 0 {
		return nil
	}
	out := make([]TheaterReplayBeatEvent, len(events))
	for i, ev := range events {
		out[i] = TheaterReplayBeatEvent{
			ID:       ev.ID,
			Kind:     ev.Kind,
			OffsetMs: ev.OffsetMs,
			Payload:  projectReplayEventPayloadForPublic(ev.Kind, ev.Payload, slug, audioIDs),
		}
	}
	return out
}

func projectReplayEventPayloadForPublic(kind string, raw json.RawMessage, slug string, audioIDs map[string]struct{}) json.RawMessage {
	if kind == model.TheaterReplayEventKindMusic {
		_, encoded := decodeReplayMusic(raw)
		return encoded
	}
	if len(raw) == 0 || !json.Valid(raw) {
		return raw
	}
	switch kind {
	case model.TheaterReplayEventKindKeyframe:
		var kf theaterReplayKeyframePayload
		if err := json.Unmarshal(raw, &kf); err != nil {
			return raw
		}
		kf.Entities = projectReplayStageEntitiesForPublic(kf.Entities, slug, audioIDs)
		encoded, err := json.Marshal(kf)
		if err != nil {
			return raw
		}
		return encoded
	case model.TheaterReplayEventKindStageDiff:
		var diff theaterReplayStageDiffPayload
		if err := json.Unmarshal(raw, &diff); err != nil {
			return raw
		}
		if len(diff.Upsert) > 0 {
			diff.Upsert = projectReplayStageEntitiesForPublic(diff.Upsert, slug, audioIDs)
		}
		encoded, err := json.Marshal(diff)
		if err != nil {
			return raw
		}
		return encoded
	case model.TheaterReplayEventKindAudio:
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var payload map[string]any
		if err := dec.Decode(&payload); err != nil || payload == nil {
			return raw
		}
		delete(payload, "scopeId")
		delete(payload, "channelId")
		delete(payload, "worldId")
		if tracks, ok := payload["tracks"].([]any); ok {
			for _, item := range tracks {
				if tr, ok := item.(map[string]any); ok {
					delete(tr, "playlistFolderId")
					if id, ok := tr["assetId"].(string); ok {
						audioIDs[id] = struct{}{}
					}
					if playlist, ok := tr["playlistAssetIds"].([]any); ok {
						for _, item := range playlist {
							if id, ok := item.(string); ok {
								audioIDs[id] = struct{}{}
							}
						}
					}
				}
			}
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return raw
		}
		return encoded
	default:
		return raw
	}
}

func projectReplayDiceVisualForPublic(dv *protocol.DiceVisualPayload) *TheaterReplayPublicDiceVisual {
	if dv == nil {
		return nil
	}
	return &TheaterReplayPublicDiceVisual{
		Version:       dv.Version,
		RollID:        dv.RollID,
		MessageID:     dv.MessageID,
		Seed:          dv.Seed,
		Groups:        dv.Groups,
		Appearance:    dv.Appearance,
		Motion:        dv.Motion,
		Audio:         dv.Audio,
		SurfaceMode:   dv.SurfaceMode,
		CustomSurface: dv.CustomSurface,
		CreatedAt:     dv.CreatedAt,
	}
}

func projectReplayMessageForPublic(msg *protocol.Message, channelName string) *TheaterReplayPublicMessage {
	if msg == nil {
		return nil
	}
	out := &TheaterReplayPublicMessage{
		Version:      msg.Version,
		TTS:          msg.TTS,
		ID:           msg.ID,
		Channel:      &TheaterReplayPublicChannel{Name: channelName},
		Identity:     msg.Identity,
		Content:      sanitizeReplayPublicMessageContent(msg.Content),
		WidgetData:   msg.WidgetData,
		Elements:     msg.Elements,
		Timestamp:    msg.Timestamp,
		CreatedAt:    msg.CreatedAt,
		UpdatedAt:    msg.UpdatedAt,
		DisplayOrder: msg.DisplayOrder,
		IcMode:       msg.IcMode,
		IsEdited:     msg.IsEdited,
		EditCount:    msg.EditCount,
		DiceVisual:   projectReplayDiceVisualForPublic(msg.DiceVisual),
	}
	if msg.User != nil {
		out.User = &TheaterReplayPublicUser{
			Name:          msg.User.Name,
			Nick:          msg.User.Nick,
			Avatar:        msg.User.Avatar,
			Discriminator: msg.User.Discriminator,
			IsBot:         msg.User.IsBot,
		}
	}
	if msg.Member != nil {
		out.Member = &TheaterReplayPublicMember{
			Name:   msg.Member.Name,
			Nick:   msg.Member.Nick,
			Avatar: msg.Member.Avatar,
			Title:  msg.Member.Title,
		}
	}
	if msg.Quote != nil {
		out.Quote = projectReplayMessageForPublic(msg.Quote, channelName)
	}
	return out
}

func sanitizeSatoriMentionTags(text string, inTextNode bool) (string, bool) {
	if !strings.Contains(strings.ToLower(text), "<at") {
		return text, false
	}
	changed := false
	out := replaySatoriAtTagRe.ReplaceAllStringFunc(text, func(tag string) string {
		idMatch := replaySatoriIDAttrRe.FindStringSubmatch(tag)
		if len(idMatch) == 0 {
			return tag
		}
		idVal := idMatch[1]
		if idVal == "" && len(idMatch) > 2 {
			idVal = idMatch[2]
		}
		if strings.EqualFold(strings.TrimSpace(idVal), "all") {
			return tag
		}
		changed = true
		nameMatch := replaySatoriNameAttrRe.FindStringSubmatch(tag)
		nameVal := ""
		if len(nameMatch) > 0 {
			nameVal = nameMatch[1]
			if nameVal == "" && len(nameMatch) > 2 {
				nameVal = nameMatch[2]
			}
		}
		if strings.TrimSpace(nameVal) != "" {
			name := html.UnescapeString(nameVal)
			if !inTextNode {
				name = html.EscapeString(name)
			}
			return "@" + name
		}
		return "@用户"
	})
	return out, changed
}

func sanitizeReplayPublicMessageContent(content string) string {
	trimmed := strings.TrimSpace(content)
	if len(trimmed) == 0 {
		return content
	}
	if trimmed[0] == '{' {
		dec := json.NewDecoder(bytes.NewReader([]byte(content)))
		dec.UseNumber()
		var doc any
		if err := dec.Decode(&doc); err == nil {
			changed := false
			var walk func(any)
			walk = func(node any) {
				switch v := node.(type) {
				case map[string]any:
					nodeType, _ := v["type"].(string)
					if nodeType == "mention" || nodeType == "satoriMention" {
						if attrs, ok := v["attrs"].(map[string]any); ok {
							idStr, _ := attrs["id"].(string)
							if strings.TrimSpace(idStr) != "" && !strings.EqualFold(strings.TrimSpace(idStr), "all") {
								delete(attrs, "id")
								changed = true
							}
						}
					}
					if txt, ok := v["text"].(string); ok {
						if cleaned, c := sanitizeSatoriMentionTags(txt, true); c {
							v["text"] = cleaned
							changed = true
						}
					}
					for _, child := range v {
						walk(child)
					}
				case []any:
					for _, item := range v {
						walk(item)
					}
				}
			}
			walk(doc)
			if !changed {
				return content
			}
			if encoded, err := json.Marshal(doc); err == nil {
				return string(encoded)
			}
			return content
		}
	}
	if cleaned, changed := sanitizeSatoriMentionTags(content, false); changed {
		return cleaned
	}
	return content
}
