package service

import (
	"container/list"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"sealchat/model"
	"sealchat/protocol"
)

const (
	theaterReplayClusterGapMs     = 2000
	theaterReplayClusterMaxOffMs  = 3000
	theaterReplayDefaultPageLimit = 100
	theaterReplayMaxPageLimit     = 200
	theaterReplayCheckpointStride = 100
	theaterReplayLRUCapacity      = 64

	theaterReplayVisibleMessageWhere = "channel_id = ? AND is_deleted = ? AND deleted_at IS NULL AND is_revoked = ? AND is_whisper = ? AND (ic_mode IS NULL OR ic_mode = '' OR LOWER(ic_mode) <> 'ooc') AND is_archived = ?"
)

type TheaterReplayTakeSummary struct {
	ID          string     `json:"id"`
	ChannelID   string     `json:"channelId,omitempty"`
	ChannelName string     `json:"channelName"`
	Status      string     `json:"status"`
	StartedAt   time.Time  `json:"startedAt"`
	StoppedAt   *time.Time `json:"stoppedAt"`
}

type TheaterReplayChannelTakes struct {
	ChannelID   string                     `json:"channelId"`
	ChannelName string                     `json:"channelName"`
	IsRecording bool                       `json:"isRecording"`
	Takes       []TheaterReplayTakeSummary `json:"takes"`
}

type TheaterReplayArchiveOverview struct {
	Exists              bool                        `json:"exists"`
	WorldID             string                      `json:"worldId"`
	WorldName           string                      `json:"worldName"`
	IsAdmin             bool                        `json:"isAdmin"`
	ShareEnabled        bool                        `json:"shareEnabled"`
	ShareSlug           string                      `json:"shareSlug,omitempty"`
	RecordingChannelIDs []string                    `json:"recordingChannelIds"`
	Channels            []TheaterReplayChannelTakes `json:"channels"`
	Takes               []TheaterReplayTakeSummary  `json:"takes"`
}

type TheaterReplayShareStatus struct {
	ShareEnabled bool   `json:"shareEnabled"`
	ShareSlug    string `json:"shareSlug"`
}

type TheaterReplayBeatEvent struct {
	ID       int64           `json:"id"`
	Kind     string          `json:"kind"`
	OffsetMs int64           `json:"offsetMs"`
	Payload  json.RawMessage `json:"payload"`
}

type TheaterReplayAudioTrack struct {
	Type             string   `json:"type"`
	AssetID          *string  `json:"assetId"`
	Format           string   `json:"format,omitempty"`
	Volume           float64  `json:"volume"`
	Muted            bool     `json:"muted"`
	Solo             bool     `json:"solo"`
	FadeIn           int      `json:"fadeIn"`
	FadeOut          int      `json:"fadeOut"`
	IsPlaying        bool     `json:"isPlaying"`
	Position         float64  `json:"position"`
	LoopEnabled      bool     `json:"loopEnabled"`
	PlaybackRate     float64  `json:"playbackRate"`
	Ended            bool     `json:"ended,omitempty"`
	PlaylistFolderID *string  `json:"playlistFolderId,omitempty"`
	PlaylistMode     *string  `json:"playlistMode,omitempty"`
	PlaylistAssetIDs []string `json:"playlistAssetIds,omitempty"`
	PlaylistIndex    int      `json:"playlistIndex"`
}

type TheaterReplayAudioState struct {
	ScopeType    string                    `json:"scopeType,omitempty"`
	ScopeID      string                    `json:"scopeId,omitempty"`
	Tracks       []TheaterReplayAudioTrack `json:"tracks"`
	PositionSec  float64                   `json:"positionSec"`
	IsPlaying    bool                      `json:"isPlaying"`
	LoopEnabled  bool                      `json:"loopEnabled"`
	PlaybackRate float64                   `json:"playbackRate"`
}

type TheaterReplayBeat struct {
	NetworkMusic *ReplayMusic             `json:"networkMusic,omitempty"`
	Kind         string                   `json:"kind"` // "message" | "stage"
	Index        int                      `json:"index"`
	Prelude      []TheaterReplayBeatEvent `json:"prelude,omitempty"`
	Events       []TheaterReplayBeatEvent `json:"events,omitempty"`
	Message      *protocol.Message        `json:"message,omitempty"`
	Audio        *TheaterReplayAudioState `json:"audio"`
}

type TheaterReplayPageResponse struct {
	Presentation   *replayPresentationPage    `json:"presentation,omitempty"`
	PageStartMusic *ReplayMusic               `json:"pageStartMusic,omitempty"`
	Take           TheaterReplayTakeSummary   `json:"take"`
	Version        string                     `json:"version"`
	Cursor         string                     `json:"cursor"`
	Next           string                     `json:"next"`
	TotalBeats     int                        `json:"totalBeats"`
	PageStartIndex int                        `json:"pageStartIndex"`
	PageStartState map[string]json.RawMessage `json:"pageStartState"`
	PageStartAudio *TheaterReplayAudioState   `json:"pageStartAudio"`
	Beats          []TheaterReplayBeat        `json:"beats"`
}

type TheaterReplayLocateResponse struct {
	TakeID         string `json:"takeId"`
	MessageID      string `json:"messageId"`
	Version        string `json:"version"`
	Cursor         string `json:"cursor"`
	BeatIndex      int    `json:"beatIndex"`
	PageStartIndex int    `json:"pageStartIndex"`
	TotalBeats     int    `json:"totalBeats"`
}

type theaterReplayCursorToken struct {
	Version   string `json:"v"`
	BeatIndex int    `json:"i"`
}

type replaySortKey struct {
	Order     float64
	CreatedAt time.Time
	ID        string
}

func compareReplaySortKey(a, b replaySortKey) int {
	if a.Order < b.Order {
		return -1
	}
	if a.Order > b.Order {
		return 1
	}
	at := a.CreatedAt.UTC().UnixNano()
	bt := b.CreatedAt.UTC().UnixNano()
	if at < bt {
		return -1
	}
	if at > bt {
		return 1
	}
	if a.ID < b.ID {
		return -1
	}
	if a.ID > b.ID {
		return 1
	}
	return 0
}

type replayMessageSkeleton struct {
	ID           string
	DisplayOrder float64
	CreatedAt    time.Time
	UpdatedAt    time.Time
	EditCount    int
	Version      int64
	TTSStatus    string
}

type replayCompiledBeatSkeleton struct {
	StartMusic   *ReplayMusic
	NetworkMusic *ReplayMusic
	Kind         string
	Index        int
	MessageID    string
	Prelude      []TheaterReplayBeatEvent
	Events       []TheaterReplayBeatEvent
	StartAudio   *TheaterReplayAudioState
	Audio        *TheaterReplayAudioState
}

type replayCompiledTake struct {
	presentation replayPresentationIndex
	WorldID      string
	TakeID       string
	ChannelID    string
	ChannelName  string
	Status       string
	StartedAt    time.Time
	StoppedAt    *time.Time
	Version      string
	BaseState    map[string]json.RawMessage
	EndAudio     *TheaterReplayAudioState
	Beats        []replayCompiledBeatSkeleton
	Checkpoints  map[int]map[string]json.RawMessage
	MsgBeatIndex map[string]int
}

type replayDecodedEvent struct {
	presentation   *replayPresentationEvent
	Music          *ReplayMusic
	ID             int64
	At             time.Time
	Kind           string
	AnchorMsgID    string
	DecodedPayload json.RawMessage
	KeyframeMap    map[string]json.RawMessage
	DiffPayload    *theaterReplayStageDiffPayload
	AudioPayload   *theaterReplayAudioPayload
}

type replayAudioSource struct {
	Payload theaterReplayAudioPayload
	At      time.Time
}

type replayEventCluster struct {
	FirstAt time.Time
	Events  []TheaterReplayBeatEvent
}

type replayLRUCache struct {
	mu      sync.Mutex
	cap     int
	order   *list.List
	entries map[string]*list.Element
}

type replayLRUEntry struct {
	key     string
	worldID string
	value   *replayCompiledTake
}

var replayCompilerCache = newReplayLRUCache(theaterReplayLRUCapacity)

func init() {
	theaterReplayCompilerInvalidateHook = func(worldID string) {
		replayCompilerCache.invalidateWorld(worldID)
	}
}

func newReplayLRUCache(capacity int) *replayLRUCache {
	if capacity <= 0 {
		capacity = 64
	}
	return &replayLRUCache{
		cap:     capacity,
		order:   list.New(),
		entries: map[string]*list.Element{},
	}
}

func (c *replayLRUCache) get(key string) (*replayCompiledTake, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*replayLRUEntry).value, true
}

func (c *replayLRUCache) put(key, worldID string, val *replayCompiledTake) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		c.order.MoveToFront(el)
		el.Value.(*replayLRUEntry).value = val
		return
	}
	el := c.order.PushFront(&replayLRUEntry{key: key, worldID: worldID, value: val})
	c.entries[key] = el
	for c.order.Len() > c.cap {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		c.order.Remove(oldest)
		delete(c.entries, oldest.Value.(*replayLRUEntry).key)
	}
}

func (c *replayLRUCache) deleteKey(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		c.order.Remove(el)
		delete(c.entries, key)
	}
}

func (c *replayLRUCache) invalidateWorld(worldID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, el := range c.entries {
		if el.Value.(*replayLRUEntry).worldID == worldID {
			c.order.Remove(el)
			delete(c.entries, key)
		}
	}
}

func (c *replayLRUCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.order.Init()
	c.entries = map[string]*list.Element{}
}

func encodeReplayCursor(version string, beatIndex int) string {
	if beatIndex < 0 {
		beatIndex = 0
	}
	raw, _ := json.Marshal(theaterReplayCursorToken{Version: version, BeatIndex: beatIndex})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeReplayCursor(token string) (theaterReplayCursorToken, error) {
	var out theaterReplayCursorToken
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(token))
	if err != nil {
		return out, ErrTheaterReplayInvalidCursor
	}
	if err := json.Unmarshal(raw, &out); err != nil || strings.TrimSpace(out.Version) == "" || out.BeatIndex < 0 {
		return out, ErrTheaterReplayInvalidCursor
	}
	return out, nil
}

var theaterReplayShareSlugPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{3,63}$`)

func generateReplayShareSlug() string {
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return "r" + hex.EncodeToString([]byte(fmt.Sprintf("%d", time.Now().UnixNano())))
	}
	encoded := base64.RawURLEncoding.EncodeToString(buf)
	if len(encoded) > 0 && (encoded[0] == '-' || encoded[0] == '_') {
		const alnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
		encoded = string(alnum[int(buf[0])%len(alnum)]) + encoded[1:]
	}
	return encoded
}

func normalizeTheaterReplayShareSlug(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !theaterReplayShareSlugPattern.MatchString(trimmed) {
		return "", ErrTheaterReplayInvalidSlug
	}
	return trimmed, nil
}

// GetTheaterReplayOverview returns the world replay archive status and takes list.
func GetTheaterReplayOverview(actorID, worldID string) (*TheaterReplayArchiveOverview, error) {
	worldID = strings.TrimSpace(worldID)
	actorID = strings.TrimSpace(actorID)
	if worldID == "" {
		return nil, ErrTheaterReplayNotFound
	}
	if !IsWorldMember(worldID, actorID) {
		return nil, ErrWorldPermission
	}
	isAdmin := IsWorldAdmin(worldID, actorID)
	db := model.GetDB()

	var world model.WorldModel
	if err := db.Select("id", "name").Where("id = ?", worldID).First(&world).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTheaterReplayNotFound
		}
		return nil, err
	}

	overview := &TheaterReplayArchiveOverview{
		WorldID:             worldID,
		WorldName:           strings.TrimSpace(world.Name),
		IsAdmin:             isAdmin,
		RecordingChannelIDs: []string{},
		Channels:            []TheaterReplayChannelTakes{},
		Takes:               []TheaterReplayTakeSummary{},
	}

	var archive model.TheaterReplayArchiveModel
	err := db.Where("world_id = ?", worldID).First(&archive).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err == nil {
		overview.Exists = true
		overview.ShareEnabled = archive.ShareEnabled
		if isAdmin && archive.ShareSlug != nil {
			overview.ShareSlug = strings.TrimSpace(*archive.ShareSlug)
		}
	}

	var takes []model.TheaterReplayTakeModel
	if err := db.Where("world_id = ?", worldID).Order("started_at ASC, id ASC").Find(&takes).Error; err != nil {
		return nil, err
	}

	candidateChannelIDs := make([]string, 0)
	seenCand := map[string]bool{}
	for _, t := range takes {
		if !seenCand[t.ChannelID] {
			seenCand[t.ChannelID] = true
			candidateChannelIDs = append(candidateChannelIDs, t.ChannelID)
		}
	}
	channelNames, err := readableReplayChannelNames(db, actorID, candidateChannelIDs)
	if err != nil {
		return nil, err
	}

	groupOrder := make([]string, 0, len(channelNames))
	groupMap := map[string]*TheaterReplayChannelTakes{}
	recSet := map[string]bool{}
	for _, t := range takes {
		name, readable := channelNames[t.ChannelID]
		if !readable {
			continue
		}
		if name == "" {
			name = t.ChannelID
		}
		summary := TheaterReplayTakeSummary{
			ID:          t.ID,
			ChannelID:   t.ChannelID,
			ChannelName: name,
			Status:      t.Status,
			StartedAt:   t.StartedAt,
			StoppedAt:   t.StoppedAt,
		}
		overview.Takes = append(overview.Takes, summary)
		group, exists := groupMap[t.ChannelID]
		if !exists {
			group = &TheaterReplayChannelTakes{
				ChannelID:   t.ChannelID,
				ChannelName: name,
				Takes:       []TheaterReplayTakeSummary{},
			}
			groupMap[t.ChannelID] = group
			groupOrder = append(groupOrder, t.ChannelID)
		}
		group.Takes = append(group.Takes, summary)
		if t.Status == model.TheaterReplayTakeStatusRecording {
			group.IsRecording = true
			if !recSet[t.ChannelID] {
				recSet[t.ChannelID] = true
				overview.RecordingChannelIDs = append(overview.RecordingChannelIDs, t.ChannelID)
			}
		}
	}
	for _, chID := range groupOrder {
		overview.Channels = append(overview.Channels, *groupMap[chID])
	}
	return overview, nil
}

// UpdateTheaterReplayShare toggles sharing, sets a custom share slug, and/or regenerates a random share slug (admin only).
// Uses targeted column updates so concurrent disable and slug reset requests never overwrite each other's fields.
func UpdateTheaterReplayShare(actorID, worldID string, enabled *bool, resetSlug bool, customSlug *string) (*TheaterReplayShareStatus, error) {
	worldID = strings.TrimSpace(worldID)
	actorID = strings.TrimSpace(actorID)
	if worldID == "" {
		return nil, ErrTheaterReplayNotFound
	}
	if !IsWorldAdmin(worldID, actorID) {
		return nil, ErrWorldPermission
	}
	db := model.GetDB()
	var archive model.TheaterReplayArchiveModel
	if err := db.Select("id", "share_slug").Where("world_id = ?", worldID).First(&archive).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTheaterReplayNotFound
		}
		return nil, err
	}

	existingSlug := ""
	if archive.ShareSlug != nil {
		existingSlug = strings.TrimSpace(*archive.ShareSlug)
	}

	var validatedCustom string
	hasCustomSlug := !resetSlug && customSlug != nil
	if hasCustomSlug {
		normalized, err := normalizeTheaterReplayShareSlug(*customSlug)
		if err != nil {
			return nil, err
		}
		validatedCustom = normalized
	}

	needsRandomReset := resetSlug
	needsInitialSlugIfEmpty := !resetSlug && !hasCustomSlug && enabled != nil && *enabled

	maxAttempts := 1
	if needsRandomReset || needsInitialSlugIfEmpty {
		maxAttempts = 5
	}

	for attempt := 0; attempt < maxAttempts; attempt++ {
		var result TheaterReplayShareStatus
		txErr := db.Transaction(func(tx *gorm.DB) error {
			if needsRandomReset {
				candidate := generateReplayShareSlug()
				for candidate == existingSlug {
					candidate = generateReplayShareSlug()
				}
				updates := map[string]any{"share_slug": candidate}
				if enabled != nil {
					updates["share_enabled"] = *enabled
				}
				res := tx.Model(&model.TheaterReplayArchiveModel{}).Where("id = ?", archive.ID).Updates(updates)
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected == 0 {
					return ErrTheaterReplayNotFound
				}
			} else if hasCustomSlug {
				updates := map[string]any{"share_slug": validatedCustom}
				if enabled != nil {
					updates["share_enabled"] = *enabled
				}
				res := tx.Model(&model.TheaterReplayArchiveModel{}).Where("id = ?", archive.ID).Updates(updates)
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected == 0 {
					return ErrTheaterReplayNotFound
				}
			} else if enabled != nil {
				if *enabled {
					candidate := generateReplayShareSlug()
					// Fill an initial slug only if still empty, preserving any concurrently set slug.
					if err := tx.Model(&model.TheaterReplayArchiveModel{}).
						Where("id = ? AND (share_slug IS NULL OR share_slug = '')", archive.ID).
						Update("share_slug", candidate).Error; err != nil {
						return err
					}
				}
				res := tx.Model(&model.TheaterReplayArchiveModel{}).Where("id = ?", archive.ID).Update("share_enabled", *enabled)
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected == 0 {
					return ErrTheaterReplayNotFound
				}
			}

			var latest model.TheaterReplayArchiveModel
			if err := tx.Select("share_enabled", "share_slug").Where("id = ?", archive.ID).First(&latest).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrTheaterReplayNotFound
				}
				return err
			}
			result.ShareEnabled = latest.ShareEnabled
			if latest.ShareSlug != nil {
				result.ShareSlug = strings.TrimSpace(*latest.ShareSlug)
			}
			return nil
		})
		if txErr == nil {
			return &result, nil
		}
		if isWorldUniqueConstraintError(txErr) {
			if (needsRandomReset || needsInitialSlugIfEmpty) && attempt+1 < maxAttempts {
				continue
			}
			return nil, ErrTheaterReplaySlugConflict
		}
		return nil, txErr
	}
	return nil, ErrTheaterReplaySlugConflict
}

// GetTheaterReplayBeats compiles (with LRU cache) and returns one page of beats for a take.
func GetTheaterReplayBeats(actorID, worldID, takeID, cursor string, limit int) (*TheaterReplayPageResponse, error) {
	worldID = strings.TrimSpace(worldID)
	takeID = strings.TrimSpace(takeID)
	actorID = strings.TrimSpace(actorID)
	cursor = strings.TrimSpace(cursor)
	if !IsWorldMember(worldID, actorID) {
		return nil, ErrWorldPermission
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

	// Retry once on cursorless load if a message changed visibility between skeleton and hydration.
	maxAttempts := 1
	if parsedCursor == nil {
		maxAttempts = 2
	}

	db := model.GetDB()
	if err := ensureTheaterReplayTakeReadable(db, actorID, worldID, takeID); err != nil {
		return nil, err
	}
	for attempt := 0; attempt < maxAttempts; attempt++ {
		compiled, err := compileTheaterReplayTake(db, worldID, takeID)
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
		hydratedMsgs, missingAny, err := hydrateReplayMessages(db, compiled.ChannelID, compiled.ChannelName, msgIDs, compiled.MsgBeatIndex)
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

		beats := make([]TheaterReplayBeat, 0, len(pageSkeletons))
		for _, b := range pageSkeletons {
			beat := TheaterReplayBeat{
				NetworkMusic: b.NetworkMusic,
				Kind:         b.Kind,
				Index:        b.Index,
				Audio:        b.Audio,
			}
			if b.Kind == "message" {
				beat.Prelude = b.Prelude
				beat.Message = hydratedMsgs[b.MessageID]
			} else {
				beat.Events = b.Events
			}
			beats = append(beats, beat)
		}

		nextCursor := ""
		if endIndex < len(compiled.Beats) {
			nextCursor = encodeReplayCursor(compiled.Version, endIndex)
		}

		return &TheaterReplayPageResponse{
			Presentation: compiled.presentationPage(startIndex, endIndex, ""),
			Take: TheaterReplayTakeSummary{
				ID:          compiled.TakeID,
				ChannelID:   compiled.ChannelID,
				ChannelName: compiled.ChannelName,
				Status:      compiled.Status,
				StartedAt:   compiled.StartedAt,
				StoppedAt:   compiled.StoppedAt,
			},
			Version:        compiled.Version,
			Cursor:         encodeReplayCursor(compiled.Version, startIndex),
			Next:           nextCursor,
			TotalBeats:     len(compiled.Beats),
			PageStartIndex: startIndex,
			PageStartState: pageStartState,
			PageStartAudio: pageStartAudio,
			PageStartMusic: compiled.musicBeforeBeat(startIndex),
			Beats:          beats,
		}, nil
	}
	return nil, ErrTheaterReplayStale
}

// LocateTheaterReplayMessage locates a message within a take and returns its page cursor & beat index.
func LocateTheaterReplayMessage(actorID, worldID, takeID, messageID string) (*TheaterReplayLocateResponse, error) {
	worldID = strings.TrimSpace(worldID)
	takeID = strings.TrimSpace(takeID)
	messageID = strings.TrimSpace(messageID)
	actorID = strings.TrimSpace(actorID)
	if !IsWorldMember(worldID, actorID) {
		return nil, ErrWorldPermission
	}
	if messageID == "" {
		return nil, ErrTheaterReplayNotFound
	}
	db := model.GetDB()
	if err := ensureTheaterReplayTakeReadable(db, actorID, worldID, takeID); err != nil {
		return nil, err
	}
	compiled, err := compileTheaterReplayTake(db, worldID, takeID)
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

func compileTheaterReplayTake(db *gorm.DB, worldID, takeID string) (*replayCompiledTake, error) {
	var take model.TheaterReplayTakeModel
	if err := db.Where("id = ? AND world_id = ?", takeID, worldID).First(&take).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTheaterReplayNotFound
		}
		return nil, err
	}

	var ch model.ChannelModel
	chErr := db.Select("id", "name", "status").Where("id = ?", take.ChannelID).First(&ch).Error
	channelActive := chErr == nil && ch.Status == model.ChannelStatusActive
	channelName := strings.TrimSpace(ch.Name)
	if channelName == "" {
		channelName = take.ChannelID
	}

	// Deleted or archived channel -> return empty result without error (Contract §4.1).
	if !channelActive {
		emptyVer := computeEmptyReplayVersion(take)
		return &replayCompiledTake{
			WorldID:      take.WorldID,
			TakeID:       take.ID,
			ChannelID:    take.ChannelID,
			ChannelName:  channelName,
			Status:       take.Status,
			StartedAt:    take.StartedAt,
			StoppedAt:    take.StoppedAt,
			Version:      emptyVer,
			BaseState:    map[string]json.RawMessage{},
			Beats:        []replayCompiledBeatSkeleton{},
			Checkpoints:  map[int]map[string]json.RawMessage{},
			MsgBeatIndex: map[string]int{},
		}, nil
	}

	// 1. Resolve interval boundaries (Contract §5.1).
	startMode, startKey, startTime, err := resolveReplayStartBound(db, take)
	if err != nil {
		return nil, err
	}
	endMode, endKey, endTime, err := resolveReplayEndBound(db, take)
	if err != nil {
		return nil, err
	}

	// 2. Push coarse interval bounds down to SQL (utilizing idx_msg_channel_order),
	// then enforce exact tuple/time bounds in Go for cross-DB precision consistency.
	msgQuery := db.Model(&model.MessageModel{}).
		Select("id, display_order, created_at, updated_at, edit_count, version, tts_status").
		Where(theaterReplayVisibleMessageWhere, take.ChannelID, false, false, false, false)
	if startMode == "msg" {
		msgQuery = msgQuery.Where("display_order >= ?", startKey.Order)
	} else if startMode == "time" {
		msgQuery = msgQuery.Where("created_at >= ?", startTime.UTC().Add(-time.Second))
	}
	if endMode == "msg" {
		msgQuery = msgQuery.Where("display_order <= ?", endKey.Order)
	} else if endMode == "time" {
		msgQuery = msgQuery.Where("created_at <= ?", endTime.UTC().Add(time.Second))
	}

	var candidateVisible []replayMessageSkeleton
	if err := msgQuery.Order("display_order ASC, created_at ASC, id ASC").Find(&candidateVisible).Error; err != nil {
		return nil, err
	}

	intervalMsgs := make([]replayMessageSkeleton, 0, len(candidateVisible))
	for _, m := range candidateVisible {
		mk := replaySortKey{Order: m.DisplayOrder, CreatedAt: m.CreatedAt, ID: m.ID}
		switch startMode {
		case "msg":
			if compareReplaySortKey(mk, startKey) <= 0 {
				continue
			}
		case "time":
			if !m.CreatedAt.UTC().After(startTime.UTC()) {
				continue
			}
		}
		switch endMode {
		case "msg":
			if compareReplaySortKey(mk, endKey) > 0 {
				continue
			}
		case "time":
			if m.CreatedAt.UTC().After(endTime.UTC()) {
				continue
			}
		}
		intervalMsgs = append(intervalMsgs, m)
	}

	// 3. Load lightweight event headers (id, anchors) for this take to compute exact anchor-aware version
	// without fetching payload blobs on LRU hit or for unrelated takes.
	var maxEventID int64
	if err := db.Model(&model.TheaterReplayEventModel{}).
		Select("COALESCE(MAX(id), 0)").
		Where("world_id = ?", take.WorldID).
		Scan(&maxEventID).Error; err != nil {
		return nil, err
	}

	var eventHeaders []struct {
		ID      int64  `gorm:"column:id"`
		Anchors string `gorm:"column:anchors"`
	}
	if err := db.Model(&model.TheaterReplayEventModel{}).
		Select("id, anchors").
		Where("world_id = ? AND id >= ? AND anchors LIKE ?", take.WorldID, take.BaseEventID, `%"`+take.ID+`"%`).
		Order("id ASC").
		Find(&eventHeaders).Error; err != nil {
		return nil, err
	}

	takeEventIDs := make([]int64, 0, len(eventHeaders))
	eventAnchorByID := make(map[int64]string, len(eventHeaders))
	anchorIDSet := map[string]struct{}{}
	for _, h := range eventHeaders {
		var anchors map[string]string
		if json.Unmarshal([]byte(h.Anchors), &anchors) != nil {
			continue
		}
		anchorMsgID, belongs := anchors[take.ID]
		if !belongs {
			continue
		}
		takeEventIDs = append(takeEventIDs, h.ID)
		trimmedAnchor := strings.TrimSpace(anchorMsgID)
		eventAnchorByID[h.ID] = trimmedAnchor
		if h.ID != take.BaseEventID && trimmedAnchor != "" {
			anchorIDSet[trimmedAnchor] = struct{}{}
		}
	}

	// Batch-resolve anchor message sort keys (including invisible/OOC/deleted anchor messages)
	// so moving an invisible anchor invalidates compile version & cache.
	anchorKeys := map[string]replaySortKey{}
	anchorIDsSorted := make([]string, 0, len(anchorIDSet))
	for id := range anchorIDSet {
		anchorIDsSorted = append(anchorIDsSorted, id)
	}
	sort.Strings(anchorIDsSorted)
	if len(anchorIDsSorted) > 0 {
		const batchSize = 500
		for start := 0; start < len(anchorIDsSorted); start += batchSize {
			end := start + batchSize
			if end > len(anchorIDsSorted) {
				end = len(anchorIDsSorted)
			}
			var anchorRows []struct {
				ID           string    `gorm:"column:id"`
				DisplayOrder float64   `gorm:"column:display_order"`
				CreatedAt    time.Time `gorm:"column:created_at"`
			}
			if err := db.Model(&model.MessageModel{}).
				Select("id, display_order, created_at").
				Where("id IN ?", anchorIDsSorted[start:end]).
				Find(&anchorRows).Error; err != nil {
				return nil, err
			}
			for _, r := range anchorRows {
				anchorKeys[r.ID] = replaySortKey{Order: r.DisplayOrder, CreatedAt: r.CreatedAt, ID: r.ID}
			}
		}
	}

	version := computeReplayCompileVersion(
		take, startMode, startKey, startTime, endMode, endKey, endTime,
		maxEventID, intervalMsgs, anchorIDsSorted, anchorKeys,
	)
	cacheKey := take.ID + "\x00" + version
	if cached, ok := replayCompilerCache.get(cacheKey); ok {
		return cached, nil
	}

	// 4. Cache miss: fetch full event payloads ONLY for events belonging to this take.
	var rawEvents []model.TheaterReplayEventModel
	if len(takeEventIDs) > 0 {
		const batchSize = 500
		for start := 0; start < len(takeEventIDs); start += batchSize {
			end := start + batchSize
			if end > len(takeEventIDs) {
				end = len(takeEventIDs)
			}
			var batch []model.TheaterReplayEventModel
			if err := db.Where("id IN ?", takeEventIDs[start:end]).Order("id ASC").Find(&batch).Error; err != nil {
				return nil, err
			}
			rawEvents = append(rawEvents, batch...)
		}
	}

	baseState := map[string]json.RawMessage{}
	presentation := replayPresentationIndex{definitions: map[string]json.RawMessage{}, checkpoints: map[int]map[string]string{}}
	layers := map[string]string{}
	placedEvents := make([]replayDecodedEvent, 0, len(rawEvents))
	for _, ev := range rawEvents {
		anchorMsgID := eventAnchorByID[ev.ID]
		decoded, err := decodeReplayEventForCompiler(ev, anchorMsgID)
		if err != nil {
			continue
		}
		if ev.Kind == replayPresentationKind {
			var p replayPresentationEvent
			if json.Unmarshal(ev.Payload, &p) != nil {
				continue
			}
			maps.Copy(presentation.definitions, p.Definitions)
			if p.Initial {
				p.apply(layers)
				continue
			}
			p.Definitions = nil
			decoded.presentation = &p
			decoded.DecodedPayload, err = json.Marshal(p)
			if err != nil {
				return nil, err
			}
		}
		if ev.ID == take.BaseEventID && ev.Kind == model.TheaterReplayEventKindKeyframe {
			baseState = cloneEntities(decoded.KeyframeMap)
			continue
		}
		placedEvents = append(placedEvents, decoded)
	}

	// 5. Place events into gaps (Contract §5.2).
	type positionedEvent struct {
		gapIndex int
		sortKey  replaySortKey
		event    replayDecodedEvent
	}
	positioned := make([]positionedEvent, 0, len(placedEvents))
	msgKeys := make([]replaySortKey, len(intervalMsgs))
	for i, m := range intervalMsgs {
		msgKeys[i] = replaySortKey{Order: m.DisplayOrder, CreatedAt: m.CreatedAt, ID: m.ID}
	}

	for _, ev := range placedEvents {
		var gapIdx int
		var k replaySortKey
		if ev.AnchorMsgID == "" {
			gapIdx = 0
			k = startKey
		} else if ak, ok := anchorKeys[ev.AnchorMsgID]; ok {
			k = ak
			gapIdx = sort.Search(len(msgKeys), func(i int) bool {
				return compareReplaySortKey(k, msgKeys[i]) < 0
			})
		} else {
			// Anchor message was hard-deleted: find the latest interval message by created_at <= ev.At
			// (without assuming display_order is monotonic with created_at), then map to its display gap.
			bestIdx := -1
			var bestTime time.Time
			evTime := ev.At.UTC()
			for i, m := range intervalMsgs {
				mt := m.CreatedAt.UTC()
				if mt.After(evTime) {
					continue
				}
				if bestIdx == -1 || mt.After(bestTime) || (mt.Equal(bestTime) && intervalMsgs[i].ID > intervalMsgs[bestIdx].ID) {
					bestIdx = i
					bestTime = mt
				}
			}
			if bestIdx >= 0 {
				gapIdx = bestIdx + 1
				k = msgKeys[bestIdx]
			} else {
				gapIdx = 0
				k = startKey
			}
		}
		positioned = append(positioned, positionedEvent{gapIndex: gapIdx, sortKey: k, event: ev})
	}

	sort.SliceStable(positioned, func(i, j int) bool {
		if positioned[i].gapIndex != positioned[j].gapIndex {
			return positioned[i].gapIndex < positioned[j].gapIndex
		}
		if cmp := compareReplaySortKey(positioned[i].sortKey, positioned[j].sortKey); cmp != 0 {
			return cmp < 0
		}
		return positioned[i].event.ID < positioned[j].event.ID
	})

	gaps := make([][]replayDecodedEvent, len(intervalMsgs)+1)
	filter := newTheaterReplayEventFilter()
	filteredState := cloneEntities(baseState)
	for _, pe := range positioned {
		if pe.event.Kind == model.TheaterReplayEventKindAudio {
			if pe.event.AudioPayload == nil || !replayAudioEventCoversChannel(*pe.event.AudioPayload, take.WorldID, take.ChannelID) {
				continue
			}
		}
		if filter.keepEvent(&filteredState, pe.event) {
			gaps[pe.gapIndex] = append(gaps[pe.gapIndex], pe.event)
		}
	}

	// 6. Cluster within each gap and build beats (Contract §5.2).
	beats := make([]replayCompiledBeatSkeleton, 0, len(intervalMsgs)+len(placedEvents))
	rawTimes := make([]time.Time, 0, len(intervalMsgs)+len(placedEvents))
	msgBeatIndex := make(map[string]int, len(intervalMsgs))

	for i, msg := range intervalMsgs {
		clusters := clusterReplayGapEvents(gaps[i])
		var prelude []TheaterReplayBeatEvent
		if len(clusters) > 0 {
			for _, cl := range clusters[:len(clusters)-1] {
				beats = append(beats, replayCompiledBeatSkeleton{
					Kind:   "stage",
					Index:  len(beats),
					Events: cl.Events,
				})
				rawTimes = append(rawTimes, cl.FirstAt.UTC())
			}
			prelude = clusters[len(clusters)-1].Events
		}
		// Attach only the leading synchronous cues. Never overtake a recorded
		// stage change or move a hidden message's effect to a different line.
		var offset int64
		if len(prelude) > 0 {
			offset = prelude[len(prelude)-1].OffsetMs
		}
		for len(gaps[i+1]) > 0 {
			ev := gaps[i+1][0]
			if ev.presentation == nil || !ev.presentation.OnMessage || ev.AnchorMsgID != msg.ID {
				break
			}
			prelude = append(prelude, TheaterReplayBeatEvent{ID: ev.ID, Kind: ev.Kind, OffsetMs: offset, Payload: ev.DecodedPayload})
			gaps[i+1] = gaps[i+1][1:]
		}
		beatIdx := len(beats)
		msgBeatIndex[msg.ID] = beatIdx
		beats = append(beats, replayCompiledBeatSkeleton{
			Kind:      "message",
			Index:     beatIdx,
			MessageID: msg.ID,
			Prelude:   prelude,
		})
		rawTimes = append(rawTimes, msg.CreatedAt.UTC())
	}
	closingClusters := clusterReplayGapEvents(gaps[len(intervalMsgs)])
	for _, cl := range closingClusters {
		beats = append(beats, replayCompiledBeatSkeleton{
			Kind:   "stage",
			Index:  len(beats),
			Events: cl.Events,
		})
		rawTimes = append(rawTimes, cl.FirstAt.UTC())
	}

	// 7. Fold stage & audio state along final beat order & record checkpoints every 100 beats (Contract §5.3, §5.4 & §5.5).
	checkpoints := map[int]map[string]json.RawMessage{}
	decodedByID := make(map[int64]replayDecodedEvent, len(placedEvents))
	audioAssetIDSet := map[string]struct{}{}
	for _, ev := range placedEvents {
		decodedByID[ev.ID] = ev
	}
	for _, beat := range beats {
		evList := beat.Prelude
		if beat.Kind == "stage" {
			evList = beat.Events
		}
		for _, ev := range evList {
			decoded := decodedByID[ev.ID]
			if decoded.Kind == model.TheaterReplayEventKindAudio && decoded.AudioPayload != nil {
				for _, tr := range decoded.AudioPayload.Tracks {
					if tr.AssetID != nil {
						if id := strings.TrimSpace(*tr.AssetID); id != "" {
							audioAssetIDSet[id] = struct{}{}
						}
					}
				}
			}
		}
	}
	assetMeta, err := loadReplayAudioAssetMeta(db, audioAssetIDSet)
	if err != nil {
		return nil, err
	}
	refTimes := computeReplayBeatRefTimes(beats, rawTimes)

	curState := cloneEntities(baseState)
	var curAudio *replayAudioSource
	var music *ReplayMusic
	for idx := range beats {
		beats[idx].StartMusic = music.at(refTimes[idx])
		if idx%theaterReplayCheckpointStride == 0 {
			checkpoints[idx] = cloneEntities(curState)
			if len(presentation.definitions) > 0 {
				presentation.checkpoints[idx] = maps.Clone(layers)
			}
		}
		beats[idx].StartAudio = computeReplayAudioStateAt(curAudio, refTimes[idx], assetMeta)
		evList := beats[idx].Prelude
		if beats[idx].Kind == "stage" {
			evList = beats[idx].Events
		}
		for _, ev := range evList {
			decoded := decodedByID[ev.ID]
			applyDecodedEventToState(&curState, decoded)
			if decoded.presentation != nil {
				decoded.presentation.apply(layers)
			}
			if decoded.Kind == model.TheaterReplayEventKindMusic {
				music = decoded.Music
			}
			if decoded.Kind == model.TheaterReplayEventKindAudio && decoded.AudioPayload != nil {
				curAudio = &replayAudioSource{
					Payload: *decoded.AudioPayload,
					At:      decoded.At,
				}
			}
		}
		beats[idx].Audio = computeReplayAudioStateAt(curAudio, refTimes[idx], assetMeta)
		beats[idx].NetworkMusic = music.at(refTimes[idx])
	}
	if len(beats)%theaterReplayCheckpointStride == 0 {
		checkpoints[len(beats)] = cloneEntities(curState)
		if len(presentation.definitions) > 0 {
			presentation.checkpoints[len(beats)] = maps.Clone(layers)
		}
	}
	var endAudio *TheaterReplayAudioState
	if len(beats) > 0 {
		endAudio = beats[len(beats)-1].Audio
	}

	compiled := &replayCompiledTake{
		presentation: presentation,
		WorldID:      take.WorldID,
		TakeID:       take.ID,
		ChannelID:    take.ChannelID,
		ChannelName:  channelName,
		Status:       take.Status,
		StartedAt:    take.StartedAt,
		StoppedAt:    take.StoppedAt,
		Version:      version,
		BaseState:    baseState,
		EndAudio:     endAudio,
		Beats:        beats,
		Checkpoints:  checkpoints,
		MsgBeatIndex: msgBeatIndex,
	}
	replayCompilerCache.put(cacheKey, take.WorldID, compiled)
	return compiled, nil
}

func (c *replayCompiledTake) musicBeforeBeat(index int) *ReplayMusic {
	if index < len(c.Beats) {
		return c.Beats[index].StartMusic
	}
	if index > 0 && len(c.Beats) > 0 {
		return c.Beats[len(c.Beats)-1].NetworkMusic
	}
	return nil
}

func (c *replayCompiledTake) audioBeforeBeat(beatIndex int) *TheaterReplayAudioState {
	if len(c.Beats) == 0 || beatIndex <= 0 {
		return nil
	}
	if beatIndex >= len(c.Beats) {
		return c.EndAudio
	}
	return c.Beats[beatIndex].StartAudio
}

func (c *replayCompiledTake) stateBeforeBeat(beatIndex int) map[string]json.RawMessage {
	if beatIndex <= 0 {
		return cloneEntities(c.BaseState)
	}
	if beatIndex > len(c.Beats) {
		beatIndex = len(c.Beats)
	}
	cpIndex := (beatIndex / theaterReplayCheckpointStride) * theaterReplayCheckpointStride
	var state map[string]json.RawMessage
	if cp, ok := c.Checkpoints[cpIndex]; ok {
		state = cloneEntities(cp)
	} else {
		state = cloneEntities(c.BaseState)
		cpIndex = 0
	}
	for i := cpIndex; i < beatIndex; i++ {
		beat := c.Beats[i]
		evList := beat.Prelude
		if beat.Kind == "stage" {
			evList = beat.Events
		}
		for _, ev := range evList {
			applyBeatEventToState(&state, ev)
		}
	}
	return state
}

func readableReplayChannelNames(db *gorm.DB, actorID string, candidateIDs []string) (map[string]string, error) {
	allowed := make(map[string]string, len(candidateIDs))
	for start := 0; start < len(candidateIDs); start += 500 {
		var channels []model.ChannelModel
		if err := db.Select("id", "name", "discussion_parent_id").
			Where("id IN ?", candidateIDs[start:min(start+500, len(candidateIDs))]).Find(&channels).Error; err != nil {
			return nil, err
		}
		normal := make([]string, 0, len(channels))
		names := make(map[string]string, len(channels))
		for _, ch := range channels {
			name := strings.TrimSpace(ch.Name)
			if len(ch.ID) < 30 && strings.TrimSpace(ch.DiscussionParentID) != "" {
				if ChannelDiscussionCanRead(actorID, ch.ID) {
					allowed[ch.ID] = name
				}
				continue
			}
			normal = append(normal, ch.ID)
			names[ch.ID] = name
		}
		if len(normal) == 0 {
			continue
		}
		readable, err := readableChannelIDsByUserID(actorID, normal)
		if err != nil {
			return nil, err
		}
		for _, id := range readable {
			allowed[id] = names[id]
		}
	}
	return allowed, nil
}

func ensureTheaterReplayTakeReadable(db *gorm.DB, actorID, worldID, takeID string) error {
	var take struct {
		ChannelID string `gorm:"column:channel_id"`
	}
	if err := db.Model(&model.TheaterReplayTakeModel{}).
		Select("channel_id").
		Where("id = ? AND world_id = ?", takeID, worldID).
		Take(&take).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrTheaterReplayNotFound
		}
		return err
	}
	if !CanReadChannelByUserId(actorID, take.ChannelID) {
		return ErrWorldPermission
	}
	return nil
}

func clusterReplayGapEvents(events []replayDecodedEvent) []replayEventCluster {
	if len(events) == 0 {
		return nil
	}
	var clusters [][]replayDecodedEvent
	cur := []replayDecodedEvent{events[0]}
	for i := 1; i < len(events); i++ {
		gapMs := events[i].At.Sub(events[i-1].At).Milliseconds()
		if gapMs > theaterReplayClusterGapMs {
			clusters = append(clusters, cur)
			cur = []replayDecodedEvent{events[i]}
		} else {
			cur = append(cur, events[i])
		}
	}
	clusters = append(clusters, cur)

	out := make([]replayEventCluster, 0, len(clusters))
	for _, cl := range clusters {
		baseAt := cl[0].At
		items := make([]TheaterReplayBeatEvent, 0, len(cl))
		var prevOff int64
		for _, ev := range cl {
			off := ev.At.Sub(baseAt).Milliseconds()
			if off < prevOff {
				off = prevOff
			}
			if off > theaterReplayClusterMaxOffMs {
				off = theaterReplayClusterMaxOffMs
			}
			prevOff = off
			items = append(items, TheaterReplayBeatEvent{
				ID:       ev.ID,
				Kind:     ev.Kind,
				OffsetMs: off,
				Payload:  ev.DecodedPayload,
			})
		}
		out = append(out, replayEventCluster{
			FirstAt: baseAt,
			Events:  items,
		})
	}
	return out
}

func replayAudioEventCoversChannel(payload theaterReplayAudioPayload, worldID, channelID string) bool {
	switch strings.TrimSpace(payload.ScopeType) {
	case AudioPlaybackScopeWorld:
		return strings.TrimSpace(payload.ScopeID) == strings.TrimSpace(worldID)
	case AudioPlaybackScopeChannel:
		targetChannel := strings.TrimSpace(channelID)
		if scopeID := strings.TrimSpace(payload.ScopeID); scopeID != "" {
			return scopeID == targetChannel
		}
		return strings.TrimSpace(payload.ChannelID) == targetChannel
	default:
		return false
	}
}

type replayAudioAssetMeta struct {
	Duration float64
	Format   string
}

var replayAudioExtPattern = regexp.MustCompile(`^(mp3|mpeg|ogg|oga|opus|wav|aac|flac|webm|weba|mp4|m4a|m4b)$`)

func replayAudioFormatFromObjectKey(objectKey string) string {
	key := strings.TrimSpace(objectKey)
	if idx := strings.IndexAny(key, "?#"); idx >= 0 {
		key = key[:idx]
	}
	dot := strings.LastIndexByte(key, '.')
	if dot < 0 || dot+1 >= len(key) {
		return ""
	}
	ext := strings.ToLower(strings.TrimSpace(key[dot+1:]))
	if ext == "ogg" && strings.HasPrefix(strings.ToLower(key), "opus/") {
		return "opus"
	}
	if replayAudioExtPattern.MatchString(ext) {
		return ext
	}
	return ""
}

func loadReplayAudioAssetMeta(db *gorm.DB, assetIDSet map[string]struct{}) (map[string]replayAudioAssetMeta, error) {
	meta := make(map[string]replayAudioAssetMeta, len(assetIDSet))
	if db == nil || len(assetIDSet) == 0 {
		return meta, nil
	}
	ids := make([]string, 0, len(assetIDSet))
	for id := range assetIDSet {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	const batchSize = 500
	for start := 0; start < len(ids); start += batchSize {
		end := start + batchSize
		if end > len(ids) {
			end = len(ids)
		}
		var rows []struct {
			ID        string  `gorm:"column:id"`
			Duration  float64 `gorm:"column:duration"`
			ObjectKey string  `gorm:"column:object_key"`
		}
		if err := db.Model(&model.AudioAsset{}).
			Select("id, duration, object_key").
			Where("id IN ?", ids[start:end]).
			Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			entry := replayAudioAssetMeta{
				Format: replayAudioFormatFromObjectKey(row.ObjectKey),
			}
			if row.Duration > 0 && !math.IsNaN(row.Duration) && !math.IsInf(row.Duration, 0) {
				entry.Duration = row.Duration
			}
			meta[row.ID] = entry
		}
	}
	return meta, nil
}

func computeReplayBeatRefTimes(beats []replayCompiledBeatSkeleton, rawTimes []time.Time) []time.Time {
	n := len(beats)
	if n == 0 {
		return nil
	}
	refs := make([]time.Time, n)
	for i := 0; i < n; i++ {
		if beats[i].Kind == "stage" {
			refs[i] = rawTimes[i]
			continue
		}
		t := rawTimes[i]
		hasLo := i > 0
		var lo time.Time
		if hasLo {
			lo = refs[i-1]
			if t.Before(lo) {
				t = lo
			}
		}
		if i+1 < n {
			hi := rawTimes[i+1]
			if (!hasLo || !hi.Before(lo)) && t.After(hi) {
				t = hi
			}
		}
		refs[i] = t
	}
	return refs
}

func computeReplayAudioStateAt(src *replayAudioSource, tRef time.Time, assetMeta map[string]replayAudioAssetMeta) *TheaterReplayAudioState {
	if src == nil {
		return nil
	}
	payload := normalizeReplayAudio(src.Payload)
	capturedAtMs := payload.CapturedAtMs
	if capturedAtMs <= 0 && !src.At.IsZero() {
		capturedAtMs = src.At.UTC().UnixMilli()
	}
	elapsedSec := 0.0
	tRefMs := tRef.UTC().UnixMilli()
	if capturedAtMs > 0 && tRefMs > capturedAtMs {
		elapsedSec = float64(tRefMs-capturedAtMs) / 1000.0
	}

	anyTrackPos := false
	for _, tr := range payload.Tracks {
		if tr.Position > 0 {
			anyTrackPos = true
			break
		}
	}

	tracks := make([]TheaterReplayAudioTrack, 0, len(payload.Tracks))
	anyPlaying := false
	positionSec := 0.0
	pickedPrimaryPos := false

	for _, tr := range payload.Tracks {
		if tr.AssetID == nil {
			continue
		}
		assetID := strings.TrimSpace(*tr.AssetID)
		if assetID == "" {
			continue
		}
		basePos := tr.Position
		if basePos == 0 && !anyTrackPos && payload.BasePositionSec > 0 {
			basePos = payload.BasePositionSec
		}
		if basePos < 0 || math.IsNaN(basePos) || math.IsInf(basePos, 0) {
			basePos = 0
		}

		rate := tr.PlaybackRate
		if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
			rate = payload.PlaybackRate
		}
		if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
			rate = 1
		}

		loopEnabled := tr.LoopEnabled || payload.LoopEnabled
		if tr.PlaylistMode != nil && strings.TrimSpace(*tr.PlaylistMode) != "" && len(tr.PlaylistAssetIDs) > 0 {
			loopEnabled = strings.TrimSpace(*tr.PlaylistMode) == "single"
		}

		isPlaying := payload.IsPlaying && tr.IsPlaying
		pos := basePos
		if isPlaying && !tr.Muted && elapsedSec > 0 {
			pos += elapsedSec * rate
		}

		ended := false
		meta := assetMeta[assetID]
		if duration := meta.Duration; duration > 0 {
			if loopEnabled {
				pos = math.Mod(pos, duration)
				if pos < 0 {
					pos = 0
				}
			} else if pos >= duration {
				pos = duration
				ended = true
				isPlaying = false
			}
		}
		if pos == 0 {
			pos = 0
		}

		idCopy := assetID
		outTrack := TheaterReplayAudioTrack{
			Type:             tr.Type,
			AssetID:          &idCopy,
			Format:           meta.Format,
			Volume:           tr.Volume,
			Muted:            tr.Muted,
			Solo:             tr.Solo,
			FadeIn:           tr.FadeIn,
			FadeOut:          tr.FadeOut,
			IsPlaying:        isPlaying,
			Position:         pos,
			LoopEnabled:      loopEnabled,
			PlaybackRate:     rate,
			Ended:            ended,
			PlaylistFolderID: cloneStringPtr(tr.PlaylistFolderID),
			PlaylistMode:     cloneStringPtr(tr.PlaylistMode),
			PlaylistAssetIDs: append([]string(nil), tr.PlaylistAssetIDs...),
			PlaylistIndex:    tr.PlaylistIndex,
		}
		tracks = append(tracks, outTrack)
		if isPlaying && !tr.Muted && !ended {
			anyPlaying = true
			if !pickedPrimaryPos {
				positionSec = pos
				pickedPrimaryPos = true
			}
		}
	}
	if !pickedPrimaryPos && len(tracks) > 0 {
		positionSec = tracks[0].Position
	}

	return &TheaterReplayAudioState{
		ScopeType:    payload.ScopeType,
		ScopeID:      payload.ScopeID,
		Tracks:       tracks,
		PositionSec:  positionSec,
		IsPlaying:    anyPlaying,
		LoopEnabled:  payload.LoopEnabled,
		PlaybackRate: payload.PlaybackRate,
	}
}

func decodeReplayEventForCompiler(ev model.TheaterReplayEventModel, anchorMsgID string) (replayDecodedEvent, error) {
	out := replayDecodedEvent{
		ID:          ev.ID,
		At:          ev.At,
		Kind:        ev.Kind,
		AnchorMsgID: strings.TrimSpace(anchorMsgID),
	}
	switch ev.Kind {
	case model.TheaterReplayEventKindMusic:
		out.Music, out.DecodedPayload = decodeReplayMusic(ev.Payload)
	case model.TheaterReplayEventKindKeyframe:
		kf, err := decodeReplayKeyframe(ev.Payload)
		if err != nil {
			return out, err
		}
		normalizeReplayStageEntities(kf.Entities)
		raw, err := json.Marshal(kf)
		if err != nil {
			return out, err
		}
		out.DecodedPayload = raw
		out.KeyframeMap = kf.Entities
	case model.TheaterReplayEventKindStageDiff:
		var diff theaterReplayStageDiffPayload
		if err := json.Unmarshal(ev.Payload, &diff); err != nil {
			return out, err
		}
		normalizeReplayStageEntities(diff.Upsert)
		raw, err := json.Marshal(diff)
		if err != nil {
			return out, err
		}
		out.DecodedPayload = raw
		out.DiffPayload = &diff
	case model.TheaterReplayEventKindAudio:
		var audioPayload theaterReplayAudioPayload
		if err := json.Unmarshal(ev.Payload, &audioPayload); err != nil {
			return out, err
		}
		out.DecodedPayload = json.RawMessage(ev.Payload)
		out.AudioPayload = &audioPayload
	default:
		out.DecodedPayload = json.RawMessage(ev.Payload)
	}
	return out, nil
}

func applyDecodedEventToState(state *map[string]json.RawMessage, ev replayDecodedEvent) {
	switch ev.Kind {
	case model.TheaterReplayEventKindKeyframe:
		*state = cloneEntities(ev.KeyframeMap)
	case model.TheaterReplayEventKindStageDiff:
		if ev.DiffPayload == nil {
			return
		}
		if *state == nil {
			*state = map[string]json.RawMessage{}
		}
		for path, val := range ev.DiffPayload.Upsert {
			(*state)[path] = val
		}
		for _, path := range ev.DiffPayload.Delete {
			delete(*state, path)
		}
	}
}

func applyBeatEventToState(state *map[string]json.RawMessage, ev TheaterReplayBeatEvent) {
	switch ev.Kind {
	case model.TheaterReplayEventKindKeyframe:
		var kf theaterReplayKeyframePayload
		if json.Unmarshal(ev.Payload, &kf) == nil {
			*state = cloneEntities(kf.Entities)
		}
	case model.TheaterReplayEventKindStageDiff:
		var diff theaterReplayStageDiffPayload
		if json.Unmarshal(ev.Payload, &diff) == nil {
			if *state == nil {
				*state = map[string]json.RawMessage{}
			}
			for path, val := range diff.Upsert {
				(*state)[path] = val
			}
			for _, path := range diff.Delete {
				delete(*state, path)
			}
		}
	}
}

func cloneEntities(src map[string]json.RawMessage) map[string]json.RawMessage {
	dst := make(map[string]json.RawMessage, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func resolveReplayStartBound(db *gorm.DB, take model.TheaterReplayTakeModel) (string, replaySortKey, time.Time, error) {
	id := strings.TrimSpace(take.StartAfterMsgID)
	if id == "" {
		return "none", replaySortKey{}, time.Time{}, nil
	}
	var row struct {
		ID           string    `gorm:"column:id"`
		DisplayOrder float64   `gorm:"column:display_order"`
		CreatedAt    time.Time `gorm:"column:created_at"`
	}
	err := db.Model(&model.MessageModel{}).Select("id, display_order, created_at").Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "time", replaySortKey{}, take.StartedAt, nil
	}
	if err != nil {
		return "", replaySortKey{}, time.Time{}, err
	}
	return "msg", replaySortKey{Order: row.DisplayOrder, CreatedAt: row.CreatedAt, ID: row.ID}, time.Time{}, nil
}

func resolveReplayEndBound(db *gorm.DB, take model.TheaterReplayTakeModel) (string, replaySortKey, time.Time, error) {
	if take.Status == model.TheaterReplayTakeStatusRecording {
		return "none", replaySortKey{}, time.Time{}, nil
	}
	id := strings.TrimSpace(take.EndMsgID)
	if id == "" {
		if take.StoppedAt != nil {
			return "time", replaySortKey{}, *take.StoppedAt, nil
		}
		return "none", replaySortKey{}, time.Time{}, nil
	}
	var row struct {
		ID           string    `gorm:"column:id"`
		DisplayOrder float64   `gorm:"column:display_order"`
		CreatedAt    time.Time `gorm:"column:created_at"`
	}
	err := db.Model(&model.MessageModel{}).Select("id, display_order, created_at").Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if take.StoppedAt != nil {
			return "time", replaySortKey{}, *take.StoppedAt, nil
		}
		return "none", replaySortKey{}, time.Time{}, nil
	}
	if err != nil {
		return "", replaySortKey{}, time.Time{}, err
	}
	return "msg", replaySortKey{Order: row.DisplayOrder, CreatedAt: row.CreatedAt, ID: row.ID}, time.Time{}, nil
}

func computeEmptyReplayVersion(take model.TheaterReplayTakeModel) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "empty-v5|%s|%s|%d", take.ID, take.Status, take.BaseEventID)
	return hex.EncodeToString(h.Sum(nil))[:24]
}

func computeReplayCompileVersion(
	take model.TheaterReplayTakeModel,
	startMode string, startKey replaySortKey, startTime time.Time,
	endMode string, endKey replaySortKey, endTime time.Time,
	maxEventID int64,
	msgs []replayMessageSkeleton,
	anchorIDsSorted []string,
	anchorKeys map[string]replaySortKey,
) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "v5|%s|%s|%s|%s|%d|%d|",
		take.ID, take.Status, take.StartAfterMsgID, take.EndMsgID, take.BaseEventID, maxEventID)
	_, _ = fmt.Fprintf(h, "s:%s:%s:%d:%s|",
		startMode, strconv.FormatFloat(startKey.Order, 'g', 17, 64), startKey.CreatedAt.UTC().UnixNano(), startKey.ID)
	_, _ = fmt.Fprintf(h, "st:%d|", startTime.UTC().UnixNano())
	_, _ = fmt.Fprintf(h, "e:%s:%s:%d:%s|",
		endMode, strconv.FormatFloat(endKey.Order, 'g', 17, 64), endKey.CreatedAt.UTC().UnixNano(), endKey.ID)
	_, _ = fmt.Fprintf(h, "et:%d|n:%d|", endTime.UTC().UnixNano(), len(msgs))
	var maxUpdated int64
	for _, m := range msgs {
		u := m.UpdatedAt.UTC().UnixNano()
		if u > maxUpdated {
			maxUpdated = u
		}
		_, _ = fmt.Fprintf(h, "%s:%s:%d:%d:%d:%s;",
			m.ID, strconv.FormatFloat(m.DisplayOrder, 'g', 17, 64), u, m.EditCount, m.Version, m.TTSStatus)
	}
	_, _ = fmt.Fprintf(h, "|mu:%d|a:", maxUpdated)
	for _, aid := range anchorIDsSorted {
		if ak, ok := anchorKeys[aid]; ok {
			_, _ = fmt.Fprintf(h, "%s=%s:%d;", aid, strconv.FormatFloat(ak.Order, 'g', 17, 64), ak.CreatedAt.UTC().UnixNano())
		} else {
			_, _ = fmt.Fprintf(h, "%s=missing;", aid)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}

func hydrateReplayMessages(db *gorm.DB, channelID, channelName string, msgIDs []string, allowedQuoteIDs map[string]int) (map[string]*protocol.Message, bool, error) {
	result := make(map[string]*protocol.Message, len(msgIDs))
	if len(msgIDs) == 0 {
		return result, false, nil
	}
	uniqueIDs := map[string]struct{}{}
	for _, id := range msgIDs {
		uniqueIDs[id] = struct{}{}
	}
	var rows []*model.MessageModel
	if err := db.
		Preload("User").
		Preload("Member").
		Where("id IN ?", msgIDs).
		Where(theaterReplayVisibleMessageWhere, channelID, false, false, false, false).
		Find(&rows).Error; err != nil {
		return nil, false, err
	}
	if len(rows) != len(uniqueIDs) {
		return nil, true, nil
	}
	quoteIDSet := map[string]struct{}{}
	for _, m := range rows {
		if m == nil {
			continue
		}
		qid := strings.TrimSpace(m.QuoteID)
		if qid == "" {
			continue
		}
		// Quotes must stay within the take's visible interval so pre-recording messages cannot leak through replies.
		if allowedQuoteIDs != nil {
			if _, ok := allowedQuoteIDs[qid]; !ok {
				continue
			}
		}
		quoteIDSet[qid] = struct{}{}
	}
	quoteByID := map[string]*model.MessageModel{}
	if len(quoteIDSet) > 0 {
		qIDs := make([]string, 0, len(quoteIDSet))
		for id := range quoteIDSet {
			qIDs = append(qIDs, id)
		}
		var qRows []*model.MessageModel
		if err := db.
			Preload("User").
			Preload("Member").
			Where("id IN ?", qIDs).
			Where(theaterReplayVisibleMessageWhere, channelID, false, false, false, false).
			Find(&qRows).Error; err != nil {
			return nil, false, err
		}
		for _, qm := range qRows {
			if qm != nil {
				quoteByID[qm.ID] = qm
			}
		}
	}
	chData := &protocol.Channel{ID: channelID, Name: channelName}
	for _, m := range rows {
		if m == nil {
			continue
		}
		protoMsg := LogDesignMessageData(m, chData)
		if qid := strings.TrimSpace(m.QuoteID); qid != "" {
			if qm, ok := quoteByID[qid]; ok {
				protoMsg.Quote = LogDesignMessageData(qm, chData)
			}
		}
		result[m.ID] = protoMsg
	}
	return result, false, nil
}
