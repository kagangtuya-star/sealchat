package service

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"sealchat/model"
	"sealchat/utils"
)

var (
	ErrTheaterReplayNotFound         = errors.New("theater replay not found")
	ErrTheaterReplayInvalidAction    = errors.New("theater replay invalid action")
	ErrTheaterReplayInvalidChannel   = errors.New("theater replay channel invalid or inactive")
	ErrTheaterReplayStale            = errors.New("theater_replay_stale")
	ErrTheaterReplayInvalidCursor    = errors.New("theater replay invalid cursor")
	ErrTheaterReplayInvalidSlug      = errors.New("分享链接标识需为 4–64 位字母、数字、- 或 _，且首字符为字母或数字")
	ErrTheaterReplaySlugConflict     = errors.New("分享链接标识已被占用")
	ErrTheaterReplayAssetForbidden   = errors.New("无权访问该回访资源")
	ErrTheaterReplayInvalidAssetKind = errors.New("不支持的回访资源类型")
)

const (
	theaterReplayPayloadVersion = 1
)

var (
	theaterReplayDebounceWindow    = 400 * time.Millisecond
	theaterReplayMaxStageDiffBytes = 256 * 1024
)

type theaterReplaySceneEntity struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	SwitchText string          `json:"switchText"`
	Order      int64           `json:"order"`
	FolderID   string          `json:"folderId,omitempty"`
	Locked     bool            `json:"locked"`
	Published  bool            `json:"published"`
	State      json.RawMessage `json:"state"`
}

type theaterReplayKeyframePayload struct {
	V        int                        `json:"v"`
	Entities map[string]json.RawMessage `json:"entities"`
}

type theaterReplayStageDiffPayload struct {
	V      int                        `json:"v"`
	Upsert map[string]json.RawMessage `json:"upsert,omitempty"`
	Delete []string                   `json:"delete,omitempty"`
}

type theaterReplayAudioPayload struct {
	V                    int                     `json:"v"`
	ScopeType            string                  `json:"scopeType"`
	ScopeID              string                  `json:"scopeId"`
	ChannelID            string                  `json:"channelId"`
	SceneID              *string                 `json:"sceneId"`
	Tracks               []model.AudioTrackState `json:"tracks"`
	IsPlaying            bool                    `json:"isPlaying"`
	Position             float64                 `json:"position"`
	BasePositionSec      float64                 `json:"basePositionSec"`
	CapturedAtMs         int64                   `json:"capturedAtMs"`
	LoopEnabled          bool                    `json:"loopEnabled"`
	PlaybackRate         float64                 `json:"playbackRate"`
	WorldPlaybackEnabled bool                    `json:"worldPlaybackEnabled"`
	Revision             int64                   `json:"revision"`
}

type theaterReplayFXPayload struct {
	Stop      bool   `json:"stop,omitempty"`
	V         int    `json:"v"`
	EffectID  string `json:"effectId"`
	SceneID   string `json:"sceneId"`
	TriggerID string `json:"triggerId"`
}

type theaterReplayActiveTake struct {
	TakeID    string
	WorldID   string
	ChannelID string
}

type theaterReplayWorldRecorder struct {
	mu              sync.Mutex
	pending         bool
	pendingAnchors  map[string]string
	pendingAt       time.Time
	timer           *time.Timer
	timerGeneration uint64
	lastHashes      map[string]string
	filters         map[string]*theaterReplayEventFilter
}

type theaterReplayRecorderManager struct {
	mu          sync.RWMutex
	db          *gorm.DB
	initialized bool
	activeTakes map[string]map[string]theaterReplayActiveTake // worldID -> channelID -> take
	worlds      map[string]*theaterReplayWorldRecorder
}

var replayRecorder = &theaterReplayRecorderManager{
	activeTakes: map[string]map[string]theaterReplayActiveTake{},
	worlds:      map[string]*theaterReplayWorldRecorder{},
}

func InitTheaterReplayRecorder() {
	if err := replayRecorder.reloadFromDB(model.GetDB()); err != nil {
		log.Printf("[theater-replay] restore recording takes failed: %v", err)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "init"}, 1)
	}
}

func resetTheaterReplayRecorderForTest() {
	replayRecorder.resetLocked(model.GetDB())
}

func (m *theaterReplayRecorderManager) resetLocked(db *gorm.DB) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.worlds {
		w.mu.Lock()
		if w.timer != nil {
			w.timer.Stop()
			w.timer = nil
		}
		w.pending = false
		w.pendingAnchors = nil
		w.lastHashes = nil
		w.filters = nil
		w.mu.Unlock()
	}
	m.db = db
	m.initialized = false
	m.activeTakes = map[string]map[string]theaterReplayActiveTake{}
	m.worlds = map[string]*theaterReplayWorldRecorder{}
}

func (m *theaterReplayRecorderManager) ensureLoaded() {
	db := model.GetDB()
	if db == nil {
		return
	}
	m.mu.RLock()
	ready := m.initialized && m.db == db
	m.mu.RUnlock()
	if ready {
		return
	}
	_ = m.reloadFromDB(db)
}

func (m *theaterReplayRecorderManager) reloadFromDB(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	var takes []model.TheaterReplayTakeModel
	err := db.Where("status = ?", model.TheaterReplayTakeStatusRecording).Find(&takes).Error
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.db != db {
		for _, w := range m.worlds {
			w.mu.Lock()
			if w.timer != nil {
				w.timer.Stop()
				w.timer = nil
			}
			w.pending = false
			w.pendingAnchors = nil
			w.lastHashes = nil
			w.filters = nil
			w.mu.Unlock()
		}
		m.worlds = map[string]*theaterReplayWorldRecorder{}
	}
	m.db = db
	m.initialized = true
	next := map[string]map[string]theaterReplayActiveTake{}
	for _, t := range takes {
		if next[t.WorldID] == nil {
			next[t.WorldID] = map[string]theaterReplayActiveTake{}
		}
		next[t.WorldID][t.ChannelID] = theaterReplayActiveTake{
			TakeID:    t.ID,
			WorldID:   t.WorldID,
			ChannelID: t.ChannelID,
		}
	}
	m.activeTakes = next
	return nil
}

func (m *theaterReplayRecorderManager) hasAnyActiveTakes() bool {
	m.ensureLoaded()
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.activeTakes) > 0
}

func (m *theaterReplayRecorderManager) hasActiveTakesForWorld(worldID string) bool {
	m.ensureLoaded()
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.activeTakes[worldID]) > 0
}

func (m *theaterReplayRecorderManager) existingWorldRecorder(worldID string) *theaterReplayWorldRecorder {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.worlds[worldID]
}

func (m *theaterReplayRecorderManager) getActiveTakes(worldID string) []theaterReplayActiveTake {
	m.ensureLoaded()
	m.mu.RLock()
	defer m.mu.RUnlock()
	byChan := m.activeTakes[worldID]
	if len(byChan) == 0 {
		return nil
	}
	result := make([]theaterReplayActiveTake, 0, len(byChan))
	for _, t := range byChan {
		result = append(result, t)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].TakeID < result[j].TakeID })
	return result
}

func (m *theaterReplayRecorderManager) getActiveTakeForChannel(worldID, channelID string) (theaterReplayActiveTake, bool) {
	m.ensureLoaded()
	m.mu.RLock()
	defer m.mu.RUnlock()
	byChan := m.activeTakes[worldID]
	if len(byChan) == 0 {
		return theaterReplayActiveTake{}, false
	}
	t, ok := byChan[channelID]
	return t, ok
}

func (m *theaterReplayRecorderManager) setActiveTake(take theaterReplayActiveTake) {
	m.ensureLoaded()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.activeTakes[take.WorldID] == nil {
		m.activeTakes[take.WorldID] = map[string]theaterReplayActiveTake{}
	}
	m.activeTakes[take.WorldID][take.ChannelID] = take
}

func (m *theaterReplayRecorderManager) removeActiveTake(worldID, channelID string) bool {
	m.ensureLoaded()
	m.mu.Lock()
	defer m.mu.Unlock()
	byChan := m.activeTakes[worldID]
	if byChan != nil {
		delete(byChan, channelID)
		if len(byChan) == 0 {
			delete(m.activeTakes, worldID)
			return false
		}
		return true
	}
	return false
}

func (m *theaterReplayRecorderManager) clearWorldActiveTakes(worldID string) {
	m.mu.Lock()
	delete(m.activeTakes, worldID)
	m.mu.Unlock()
}

func (m *theaterReplayRecorderManager) worldRecorder(worldID string) *theaterReplayWorldRecorder {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.worlds[worldID]
	if w == nil {
		w = &theaterReplayWorldRecorder{}
		m.worlds[worldID] = w
	}
	return w
}

// StartTheaterReplayRecording starts recording for a world channel (idempotent).
func StartTheaterReplayRecording(actorID, worldID, channelID string) (*model.TheaterReplayTakeModel, error) {
	worldID = strings.TrimSpace(worldID)
	channelID = strings.TrimSpace(channelID)
	actorID = strings.TrimSpace(actorID)
	if worldID == "" || channelID == "" {
		return nil, ErrTheaterReplayInvalidChannel
	}
	if !IsWorldAdmin(worldID, actorID) {
		return nil, ErrWorldPermission
	}
	db := model.GetDB()
	var ch model.ChannelModel
	if err := db.Where("id = ? AND world_id = ? AND status = ?", channelID, worldID, model.ChannelStatusActive).First(&ch).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTheaterReplayInvalidChannel
		}
		return nil, err
	}

	replayRecorder.ensureLoaded()
	w := replayRecorder.worldRecorder(worldID)
	w.mu.Lock()
	defer w.mu.Unlock()

	var existing model.TheaterReplayTakeModel
	err := db.Where("world_id = ? AND channel_id = ? AND status = ?", worldID, channelID, model.TheaterReplayTakeStatusRecording).First(&existing).Error
	if err == nil {
		replayRecorder.setActiveTake(theaterReplayActiveTake{TakeID: existing.ID, WorldID: worldID, ChannelID: channelID})
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	// Flush any pending stage diff for already-recording takes in this world first.
	if err := flushWorldStageLocked(db, worldID, w); err != nil {
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "stage_diff"}, 1)
		return nil, err
	}

	// Prepare start anchor & sanitized stage snapshot before opening the recorder write transaction.
	startAfterMsgID, err := queryChannelLastMessageID(db, channelID)
	if err != nil {
		return nil, err
	}
	entities, hashes, err := captureSanitizedWorldStageEntities(db, worldID)
	if err != nil {
		return nil, err
	}
	payloadBytes, rawUncompressed, err := encodeReplayKeyframe(entities)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	take := &model.TheaterReplayTakeModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()},
		WorldID:           worldID,
		ChannelID:         channelID,
		Status:            model.TheaterReplayTakeStatusRecording,
		StartAfterMsgID:   startAfterMsgID,
		StartedAt:         now,
		CreatedBy:         actorID,
	}
	anchorsJSON, err := encodeReplayAnchors(map[string]string{take.ID: startAfterMsgID})
	if err != nil {
		return nil, err
	}

	filter := newTheaterReplayEventFilter()
	initial, err := filter.presentation.patch(worldID, channelID, true)
	if err != nil {
		return nil, err
	}
	// Commit archive, take, initial keyframe, BaseEventID, resource refs and holds atomically.
	if err := db.Transaction(func(tx *gorm.DB) error {
		archive := &model.TheaterReplayArchiveModel{
			StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()},
			WorldID:           worldID,
			CreatedBy:         actorID,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "world_id"}},
			DoNothing: true,
		}).Create(archive).Error; err != nil {
			return err
		}
		if err := tx.Create(take).Error; err != nil {
			return err
		}
		ev := &model.TheaterReplayEventModel{
			WorldID: worldID,
			At:      now,
			Kind:    model.TheaterReplayEventKindKeyframe,
			Anchors: anchorsJSON,
			Payload: payloadBytes,
		}
		if err := tx.Create(ev).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.TheaterReplayTakeModel{}).Where("id = ?", take.ID).Update("base_event_id", ev.ID).Error; err != nil {
			return err
		}
		take.BaseEventID = ev.ID
		if initial != nil {
			if err := initial.write(tx, worldID, anchorsJSON, now); err != nil {
				return err
			}
			filter.presentation.remember(initial)
		}
		var row model.NetworkMusicState
		if err := tx.Where("world_id = ?", worldID).Find(&row).Error; err != nil {
			return err
		}
		var music musicDocument
		if row.Document != "" && json.Unmarshal([]byte(row.Document), &music) == nil {
			if b := music.current(channelID); b != nil {
				if err := writeReplayMusic(tx, worldID, anchorsJSON, now, b); err != nil {
					return err
				}
			}
		}
		return recordStageResourceRefsTx(tx, worldID, rawUncompressed, entities)
	}); err != nil {
		return nil, err
	}

	// Only publish in-memory state after transaction commit.
	w.lastHashes = hashes
	if w.filters == nil {
		w.filters = map[string]*theaterReplayEventFilter{}
	}
	w.filters[take.ID] = filter
	replayRecorder.setActiveTake(theaterReplayActiveTake{
		TakeID:    take.ID,
		WorldID:   worldID,
		ChannelID: channelID,
	})
	return take, nil
}

// StopTheaterReplayRecording stops recording for a world channel (idempotent).
func StopTheaterReplayRecording(actorID, worldID, channelID string) (*model.TheaterReplayTakeModel, error) {
	worldID = strings.TrimSpace(worldID)
	channelID = strings.TrimSpace(channelID)
	actorID = strings.TrimSpace(actorID)
	if worldID == "" || channelID == "" {
		return nil, ErrTheaterReplayInvalidChannel
	}
	if !IsWorldAdmin(worldID, actorID) {
		return nil, ErrWorldPermission
	}
	db := model.GetDB()
	replayRecorder.ensureLoaded()
	w := replayRecorder.worldRecorder(worldID)
	w.mu.Lock()
	defer w.mu.Unlock()

	var take model.TheaterReplayTakeModel
	err := db.Where("world_id = ? AND channel_id = ? AND status = ?", worldID, channelID, model.TheaterReplayTakeStatusRecording).First(&take).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		replayRecorder.removeActiveTake(worldID, channelID)
		var latest model.TheaterReplayTakeModel
		if err2 := db.Where("world_id = ? AND channel_id = ?", worldID, channelID).Order("started_at DESC, id DESC").First(&latest).Error; err2 == nil {
			return &latest, nil
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	// Flush pending stage diff before marking stop boundary.
	if err := flushWorldStageLocked(db, worldID, w); err != nil {
		log.Printf("[theater-replay] flush stage before stop failed: %v", err)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "stage_diff"}, 1)
		return nil, err
	}

	endMsgID, err := queryChannelLastMessageID(db, channelID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	if err := db.Model(&model.TheaterReplayTakeModel{}).Where("id = ?", take.ID).Updates(map[string]any{
		"status":     model.TheaterReplayTakeStatusStopped,
		"end_msg_id": endMsgID,
		"stopped_at": &now,
	}).Error; err != nil {
		return nil, err
	}
	take.Status = model.TheaterReplayTakeStatusStopped
	take.EndMsgID = endMsgID
	take.StoppedAt = &now

	stillHasRecording := replayRecorder.removeActiveTake(worldID, channelID)
	delete(w.filters, take.ID)
	if !stillHasRecording {
		w.lastHashes = nil
	}
	return &take, nil
}

// DeleteTheaterReplayArchive deletes the entire archive, takes, journal events, refs, and holds for a world.
func DeleteTheaterReplayArchive(actorID, worldID string) error {
	worldID = strings.TrimSpace(worldID)
	actorID = strings.TrimSpace(actorID)
	if worldID == "" {
		return ErrTheaterReplayNotFound
	}
	if !IsWorldAdmin(worldID, actorID) {
		return ErrWorldPermission
	}

	replayRecorder.ensureLoaded()
	w := replayRecorder.worldRecorder(worldID)
	w.mu.Lock()
	defer w.mu.Unlock()

	db := model.GetDB()
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Unscoped().Where("world_id = ?", worldID).Delete(&model.TheaterReplayTakeModel{}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("world_id = ?", worldID).Delete(&model.TheaterReplayEventModel{}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("world_id = ?", worldID).Delete(&model.TheaterReplayResourceRefModel{}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("snapshot_id = ?", model.TheaterReplayHoldSnapshotID(worldID)).Delete(&model.TheaterResourceHoldModel{}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("world_id = ?", worldID).Delete(&model.TheaterReplayArchiveModel{}).Error; err != nil {
			return err
		}
		return nil
	}); err != nil {
		// DB transaction rolled back; preserve in-memory activeTakes and baseline so recording is never silently lost.
		return err
	}

	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	w.pending = false
	w.pendingAnchors = nil
	w.pendingAt = time.Time{}
	w.lastHashes = nil
	w.filters = nil
	replayRecorder.clearWorldActiveTakes(worldID)
	invalidateTheaterReplayCompilerForWorld(worldID)
	return nil
}

// NotifyTheaterReplayWorldStage schedules a debounced stage capture for a known world room.
// Non-world rooms and worlds without active takes exit in-memory without querying DB or allocating state.
func NotifyTheaterReplayWorldStage(worldID, channelID string) {
	if strings.TrimSpace(channelID) != "" {
		return
	}
	worldID = strings.TrimSpace(worldID)
	if worldID == "" || !replayRecorder.hasActiveTakesForWorld(worldID) {
		return
	}
	db := model.GetDB()
	if db == nil {
		return
	}

	w := replayRecorder.worldRecorder(worldID)
	w.mu.Lock()
	defer w.mu.Unlock()

	takes := replayRecorder.getActiveTakes(worldID)
	if len(takes) == 0 {
		return
	}

	if !w.pending {
		anchors, err := captureAnchorsForTakes(db, takes)
		if err != nil {
			log.Printf("[theater-replay] capture stage anchors failed: %v", err)
			RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "anchor"}, 1)
			return
		}
		w.pending = true
		w.pendingAnchors = anchors
		w.pendingAt = time.Now().UTC().Truncate(time.Millisecond)
	}
	if w.timer != nil {
		w.timer.Stop()
	}
	w.timerGeneration++
	generation := w.timerGeneration
	debounce := theaterReplayDebounceWindow
	if debounce <= 0 {
		if err := flushWorldStageLocked(db, worldID, w); err != nil {
			log.Printf("[theater-replay] flush stage failed: %v", err)
			RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "stage_diff"}, 1)
		}
		return
	}
	// Keep the first anchor, but wait for the last edit. A fixed window records drag trajectories.
	w.timer = time.AfterFunc(debounce, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		// Stop cannot cancel a callback that already started and is waiting on this lock.
		if generation != w.timerGeneration {
			return
		}
		if err := flushWorldStageLocked(db, worldID, w); err != nil {
			log.Printf("[theater-replay] flush stage failed: %v", err)
			RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "stage_diff"}, 1)
		}
	})
}

// NotifyTheaterReplayMutation is kept as a fallback wrapper when only mutationID is known.
func NotifyTheaterReplayMutation(mutationID string) {
	mutationID = strings.TrimSpace(mutationID)
	if mutationID == "" || !replayRecorder.hasAnyActiveTakes() {
		return
	}
	db := model.GetDB()
	if db == nil {
		return
	}
	var mutation model.TheaterMutationModel
	if err := db.Select("world_id", "channel_id", "status").
		Where("mutation_id = ? AND status = ?", mutationID, "applied").
		Order("created_at DESC").
		First(&mutation).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("[theater-replay] lookup mutation %s failed: %v", mutationID, err)
			RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "mutation_lookup"}, 1)
		}
		return
	}
	NotifyTheaterReplayWorldStage(mutation.WorldID, mutation.ChannelID)
}

// FlushTheaterReplayWorldStage synchronously flushes any pending stage diff for a world.
func FlushTheaterReplayWorldStage(worldID string) {
	worldID = strings.TrimSpace(worldID)
	if worldID == "" {
		return
	}
	db := model.GetDB()
	if db == nil {
		return
	}
	w := replayRecorder.existingWorldRecorder(worldID)
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := flushWorldStageLocked(db, worldID, w); err != nil {
		log.Printf("[theater-replay] flush stage for world %s failed: %v", worldID, err)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "stage_diff"}, 1)
	}
}

func flushWorldStageLocked(db *gorm.DB, worldID string, w *theaterReplayWorldRecorder) error {
	if !w.pending {
		return nil
	}
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	clearPending := func() {
		w.pending = false
		w.pendingAnchors = nil
		w.pendingAt = time.Time{}
	}
	anchors := w.pendingAnchors
	at := w.pendingAt

	if len(anchors) == 0 || len(replayRecorder.getActiveTakes(worldID)) == 0 {
		clearPending()
		return nil
	}
	if at.IsZero() {
		at = time.Now().UTC().Truncate(time.Millisecond)
	}

	entities, hashes, err := captureSanitizedWorldStageEntities(db, worldID)
	if err != nil {
		return err
	}

	anchorsJSON, err := encodeReplayAnchors(anchors)
	if err != nil {
		return err
	}

	var eventKind string
	var payloadBytes []byte
	var rawScanJSON []byte
	var scanEntities map[string]json.RawMessage

	if w.lastHashes == nil {
		// No previous in-memory state (e.g., after server restart): emit a keyframe.
		eventKind = model.TheaterReplayEventKindKeyframe
		payloadBytes, rawScanJSON, err = encodeReplayKeyframe(entities)
		if err != nil {
			return err
		}
		scanEntities = entities
	} else {
		upsert := map[string]json.RawMessage{}
		deleted := make([]string, 0)
		for path, hash := range hashes {
			if prevHash, ok := w.lastHashes[path]; !ok || prevHash != hash {
				upsert[path] = entities[path]
			}
		}
		for path := range w.lastHashes {
			if _, ok := hashes[path]; !ok {
				deleted = append(deleted, path)
			}
		}
		if len(upsert) == 0 && len(deleted) == 0 {
			clearPending()
			return nil
		}
		sort.Strings(deleted)
		diffPayload := theaterReplayStageDiffPayload{
			V:      theaterReplayPayloadVersion,
			Upsert: upsert,
			Delete: deleted,
		}
		rawDiff, marshalErr := json.Marshal(diffPayload)
		if marshalErr != nil {
			return marshalErr
		}
		if len(rawDiff) > theaterReplayMaxStageDiffBytes {
			eventKind = model.TheaterReplayEventKindKeyframe
			payloadBytes, rawScanJSON, err = encodeReplayKeyframe(entities)
			if err != nil {
				return err
			}
			scanEntities = entities
		} else {
			eventKind = model.TheaterReplayEventKindStageDiff
			payloadBytes = rawDiff
			rawScanJSON = rawDiff
			scanEntities = upsert
		}
	}

	// Event row, resource refs, and holds commit atomically; keep pending anchors/state on failure so retries preserve ordering.
	if err := db.Transaction(func(tx *gorm.DB) error {
		ev := &model.TheaterReplayEventModel{
			WorldID: worldID,
			At:      at,
			Kind:    eventKind,
			Anchors: anchorsJSON,
			Payload: payloadBytes,
		}
		if err := tx.Create(ev).Error; err != nil {
			return err
		}
		return recordStageResourceRefsTx(tx, worldID, rawScanJSON, scanEntities)
	}); err != nil {
		return err
	}
	clearPending()
	w.lastHashes = hashes
	return nil
}

// RecordTheaterReplayAudio records an audio playback state event after AudioUpsertPlaybackState succeeds.
func RecordTheaterReplayAudio(snapshot *AudioPlaybackStateSnapshot) {
	if snapshot == nil || !replayRecorder.hasAnyActiveTakes() {
		return
	}
	db := model.GetDB()
	if db == nil {
		return
	}
	var worldID string
	var channelFilter string
	switch snapshot.ScopeType {
	case AudioPlaybackScopeWorld:
		worldID = strings.TrimSpace(snapshot.ScopeID)
	case AudioPlaybackScopeChannel:
		chID := strings.TrimSpace(snapshot.ChannelID)
		if chID == "" {
			chID = strings.TrimSpace(snapshot.ScopeID)
		}
		if chID == "" {
			return
		}
		ch, err := model.ChannelGet(chID)
		if err != nil || ch == nil {
			return
		}
		worldID = strings.TrimSpace(ch.WorldID)
		channelFilter = chID
	default:
		return
	}
	if worldID == "" {
		return
	}

	w := replayRecorder.worldRecorder(worldID)
	w.mu.Lock()
	defer w.mu.Unlock()

	// Re-resolve active takes under world lifecycle lock so concurrent delete cannot be raced.
	var targetTakes []theaterReplayActiveTake
	if channelFilter == "" {
		targetTakes = replayRecorder.getActiveTakes(worldID)
	} else if take, ok := replayRecorder.getActiveTakeForChannel(worldID, channelFilter); ok {
		targetTakes = []theaterReplayActiveTake{take}
	}
	if len(targetTakes) == 0 {
		return
	}

	tracks := make([]model.AudioTrackState, len(snapshot.Tracks))
	copy(tracks, snapshot.Tracks)
	payload := theaterReplayAudioPayload{
		V:                    theaterReplayPayloadVersion,
		ScopeType:            snapshot.ScopeType,
		ScopeID:              snapshot.ScopeID,
		ChannelID:            snapshot.ChannelID,
		SceneID:              cloneStringPtr(snapshot.SceneID),
		Tracks:               tracks,
		IsPlaying:            snapshot.IsPlaying,
		Position:             snapshot.Position,
		BasePositionSec:      snapshot.BasePositionSec,
		CapturedAtMs:         snapshot.CapturedAtMs,
		LoopEnabled:          snapshot.LoopEnabled,
		PlaybackRate:         snapshot.PlaybackRate,
		WorldPlaybackEnabled: snapshot.WorldPlaybackEnabled,
		Revision:             snapshot.Revision,
	}
	changedTakes := make([]theaterReplayActiveTake, 0, len(targetTakes))
	for _, take := range targetTakes {
		filter, err := recordingFilterForTakeLocked(db, w, take)
		if err != nil {
			log.Printf("[theater-replay] restore audio baseline failed: %v", err)
			RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "audio_baseline"}, 1)
			return
		}
		if filter.audioChanged(payload) {
			changedTakes = append(changedTakes, take)
		}
	}
	if len(changedTakes) == 0 {
		return
	}
	// Ignored synchronization must not force an early stage flush.
	if err := flushWorldStageLocked(db, worldID, w); err != nil {
		log.Printf("[theater-replay] flush stage before audio failed: %v", err)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "stage_diff"}, 1)
		return
	}
	anchors, err := captureAnchorsForTakes(db, changedTakes)
	if err != nil {
		log.Printf("[theater-replay] capture audio anchors failed: %v", err)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "audio_anchor"}, 1)
		return
	}
	anchorsJSON, err := encodeReplayAnchors(anchors)
	if err != nil {
		return
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		log.Printf("[theater-replay] marshal audio payload failed: %v", err)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "audio"}, 1)
		return
	}

	if err := db.Transaction(func(tx *gorm.DB) error {
		ev := &model.TheaterReplayEventModel{
			WorldID: worldID,
			At:      time.Now().UTC().Truncate(time.Millisecond),
			Kind:    model.TheaterReplayEventKindAudio,
			Anchors: anchorsJSON,
			Payload: payloadBytes,
		}
		if err := tx.Create(ev).Error; err != nil {
			return err
		}
		return recordAudioResourceRefsTx(tx, worldID, tracks)
	}); err != nil {
		log.Printf("[theater-replay] write audio event failed: %v", err)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "audio"}, 1)
		return
	}
	for _, take := range changedTakes {
		w.filters[take.TakeID].rememberAudio(payload)
	}
}

// RecordTheaterReplayFX records an effect trigger event after an effect action succeeds.
func RecordTheaterReplayFX(worldID, channelID string, fx *TheaterEffectActionResult) {
	if fx == nil || strings.TrimSpace(channelID) != "" {
		return
	}
	worldID = strings.TrimSpace(worldID)
	if worldID == "" || !replayRecorder.hasAnyActiveTakes() {
		return
	}
	db := model.GetDB()
	if db == nil {
		return
	}

	w := replayRecorder.worldRecorder(worldID)
	w.mu.Lock()
	defer w.mu.Unlock()

	takes := replayRecorder.getActiveTakes(worldID)
	if len(takes) == 0 {
		return
	}
	payload := theaterReplayFXPayload{
		Stop:      fx.Stop,
		V:         theaterReplayPayloadVersion,
		EffectID:  strings.TrimSpace(fx.EffectID),
		SceneID:   strings.TrimSpace(fx.SceneID),
		TriggerID: strings.TrimSpace(fx.TriggerID),
	}
	changedTakes := make([]theaterReplayActiveTake, 0, len(takes))
	for _, take := range takes {
		filter, err := recordingFilterForTakeLocked(db, w, take)
		if err != nil {
			log.Printf("[theater-replay] restore fx baseline failed: %v", err)
			RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "fx_baseline"}, 1)
			return
		}
		if filter.fxChanged(payload) {
			changedTakes = append(changedTakes, take)
		}
	}
	if len(changedTakes) == 0 {
		return
	}

	// Ordering guarantee: flush pending stage diff before writing fx event; skip FX if stage flush fails.
	if err := flushWorldStageLocked(db, worldID, w); err != nil {
		log.Printf("[theater-replay] flush stage before fx failed (skipping dependent fx): %v", err)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "stage_diff"}, 1)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "fx_skipped_stage_flush"}, 1)
		return
	}

	anchors, err := captureAnchorsForTakes(db, changedTakes)
	if err != nil {
		log.Printf("[theater-replay] capture fx anchors failed: %v", err)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "fx_anchor"}, 1)
		return
	}
	anchorsJSON, err := encodeReplayAnchors(anchors)
	if err != nil {
		return
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		log.Printf("[theater-replay] marshal fx payload failed: %v", err)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "fx"}, 1)
		return
	}

	ev := &model.TheaterReplayEventModel{
		WorldID: worldID,
		At:      time.Now().UTC().Truncate(time.Millisecond),
		Kind:    model.TheaterReplayEventKindFX,
		Anchors: anchorsJSON,
		Payload: payloadBytes,
	}
	if err := db.Create(ev).Error; err != nil {
		log.Printf("[theater-replay] write fx event failed: %v", err)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "fx"}, 1)
		return
	}
	for _, take := range changedTakes {
		w.filters[take.TakeID].rememberFX(payload)
	}
}

// Restore once after a process restart, in bounded batches, using the take's actual anchors.
// Cache updates happen only after successful writes; failed journal writes remain retryable.
func recordingFilterForTakeLocked(db *gorm.DB, w *theaterReplayWorldRecorder, take theaterReplayActiveTake) (*theaterReplayEventFilter, error) {
	if filter := w.filters[take.TakeID]; filter != nil {
		return filter, nil
	}
	var row model.TheaterReplayTakeModel
	if err := db.Select("base_event_id").Where("id = ?", take.TakeID).First(&row).Error; err != nil {
		return nil, err
	}
	filter := newTheaterReplayEventFilter()
	lastID := row.BaseEventID
	for {
		var events []model.TheaterReplayEventModel
		if err := db.Select("id", "kind", "anchors", "payload").
			Where("world_id = ? AND id > ? AND kind IN ?", take.WorldID, lastID,
				[]string{model.TheaterReplayEventKindAudio, model.TheaterReplayEventKindFX, replayPresentationKind}).
			Order("id ASC").Limit(256).Find(&events).Error; err != nil {
			return nil, err
		}
		for _, event := range events {
			var anchors map[string]string
			if json.Unmarshal([]byte(event.Anchors), &anchors) != nil {
				continue
			}
			if _, exists := anchors[take.TakeID]; !exists {
				continue
			}
			if event.Kind == replayPresentationKind {
				var p replayPresentationEvent
				if json.Unmarshal(event.Payload, &p) == nil {
					filter.presentation.remember(&p)
				}
			} else if event.Kind == model.TheaterReplayEventKindAudio {
				var payload theaterReplayAudioPayload
				if json.Unmarshal(event.Payload, &payload) == nil && filter.audioChanged(payload) {
					filter.rememberAudio(payload)
				}
			} else {
				var payload theaterReplayFXPayload
				if json.Unmarshal(event.Payload, &payload) == nil && filter.fxChanged(payload) {
					filter.rememberFX(payload)
				}
			}
		}
		if len(events) < 256 {
			break
		}
		lastID = events[len(events)-1].ID
	}
	if w.filters == nil {
		w.filters = map[string]*theaterReplayEventFilter{}
	}
	w.filters[take.TakeID] = filter
	return filter, nil
}

func captureSanitizedWorldStageEntities(db *gorm.DB, worldID string) (map[string]json.RawMessage, map[string]string, error) {
	room, err := model.TheaterRoomFindByWorld(worldID)
	if err != nil {
		return nil, nil, err
	}
	var snapshot TheaterSharedSnapshot
	if room == nil {
		snapshot = TheaterSharedSnapshot{
			LiveState:         json.RawMessage(`{}`),
			SceneFolders:      []TheaterSceneFolder{},
			Scenes:            map[string]TheaterSceneSnapshot{},
			PersistentObjects: map[string]TheaterObjectSnapshot{},
			Characters:        map[string]TheaterObjectSnapshot{},
			Resources:         map[string]TheaterResourcePublic{},
		}
	} else {
		snapshot, _, err = buildTheaterSnapshot(db, room, true)
		if err != nil {
			return nil, nil, err
		}
		constructionSceneID := strings.TrimSpace(room.ConstructionSceneID)
		if _, exists := snapshot.Scenes[constructionSceneID]; !exists {
			constructionSceneID = ""
		}
		if constructionSceneID != "" {
			scene := snapshot.Scenes[constructionSceneID]
			snapshot.ActiveSceneID = &constructionSceneID
			snapshot.LiveState = scene.State
		}
		snapshot, _ = projectTheaterSnapshotForMember(snapshot)
	}
	snapshot = sanitizeTheaterReplaySnapshot(snapshot)
	return flattenTheaterReplaySnapshot(snapshot)
}

func sanitizeTheaterReplaySnapshot(snapshot TheaterSharedSnapshot) TheaterSharedSnapshot {
	snapshot.LiveState = sanitizeTheaterReplaySceneState(snapshot.LiveState)
	if snapshot.Scenes == nil {
		snapshot.Scenes = map[string]TheaterSceneSnapshot{}
	}
	for id, scene := range snapshot.Scenes {
		scene.Locked = false
		scene.State = sanitizeTheaterReplaySceneState(scene.State)
		scene.Objects = sanitizeTheaterReplayObjects(scene.Objects)
		snapshot.Scenes[id] = scene
	}
	snapshot.PersistentObjects = sanitizeTheaterReplayObjects(snapshot.PersistentObjects)
	snapshot.Characters = sanitizeTheaterReplayObjects(snapshot.Characters)
	if snapshot.Resources == nil {
		snapshot.Resources = map[string]TheaterResourcePublic{}
	}
	for id, res := range snapshot.Resources {
		if len(res.Variants) > 0 {
			variants := make([]TheaterResourceVariantPublic, len(res.Variants))
			copy(variants, res.Variants)
			for i := range variants {
				variants[i].URL = nil
			}
			res.Variants = variants
		}
		snapshot.Resources[id] = res
	}
	return snapshot
}

func sanitizeTheaterReplaySceneState(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || !json.Valid(raw) {
		return json.RawMessage(`{}`)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var state map[string]any
	if err := dec.Decode(&state); err != nil || state == nil {
		return raw
	}
	if embeds, ok := state["surfaceEmbeds"].(map[string]any); ok {
		for _, entry := range embeds {
			if cfg, ok := entry.(map[string]any); ok {
				cfg["interactive"] = false
			}
		}
	}
	delete(state, "alignWithGrid")
	if grid, ok := state["grid"].(map[string]any); ok {
		delete(grid, "align")
		if len(grid) == 0 {
			delete(state, "grid")
		}
	}
	stripManagedResourceSignedURLs(state)
	encoded, err := json.Marshal(state)
	if err != nil {
		return raw
	}
	return encoded
}

// stripManagedResourceSignedURLs clears volatile query signatures from managed SealChat resource URLs
// (or removes redundant `url` when a `resourceId` is present), while preserving stable external display URLs.
func stripManagedResourceSignedURLs(node any) {
	switch v := node.(type) {
	case map[string]any:
		resID, _ := v["resourceId"].(string)
		if rawURL, ok := v["url"].(string); ok && strings.TrimSpace(rawURL) != "" {
			if strings.TrimSpace(resID) != "" {
				if isManagedOrSignedResourceURL(rawURL) {
					delete(v, "url")
				}
			} else if isManagedOrSignedResourceURL(rawURL) {
				if cleaned := stripURLQuery(rawURL); cleaned != "" {
					v["url"] = cleaned
				}
			}
		}
		for _, child := range v {
			stripManagedResourceSignedURLs(child)
		}
	case []any:
		for _, child := range v {
			stripManagedResourceSignedURLs(child)
		}
	}
}

func isManagedOrSignedResourceURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	p := strings.ToLower(u.Path)
	if strings.Contains(p, "/api/v1/") && (strings.Contains(p, "/theater/resources/") || strings.Contains(p, "/attachment")) {
		return true
	}
	q := u.Query()
	for _, key := range []string{"X-Amz-Signature", "X-Amz-Credential", "sig", "signature", "token", "ticket", "expires", "Expires"} {
		if q.Has(key) {
			return true
		}
	}
	return false
}

func stripURLQuery(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func sanitizeTheaterReplayObjects(objects map[string]TheaterObjectSnapshot) map[string]TheaterObjectSnapshot {
	out := make(map[string]TheaterObjectSnapshot, len(objects))
	for id, obj := range objects {
		obj.Locked = false
		obj.Interactive = false
		obj.Editable = false
		obj.Actions = json.RawMessage(`[]`)
		obj.Metadata = stripReplayInteractiveMetadata(obj.Metadata)
		out[id] = obj
	}
	return out
}

func stripReplayInteractiveMetadata(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`{}`)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return raw
	}
	_, hasBindings := m["embedEventBindings"]
	if !hasBindings {
		return raw
	}
	delete(m, "embedEventBindings")
	encoded, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return encoded
}

func flattenTheaterReplaySnapshot(snapshot TheaterSharedSnapshot) (map[string]json.RawMessage, map[string]string, error) {
	entities := map[string]json.RawMessage{}
	hashes := map[string]string{}

	put := func(path string, val any) error {
		raw, hash, err := canonicalReplayEntity(val)
		if err != nil {
			return err
		}
		entities[path] = raw
		hashes[path] = hash
		return nil
	}

	if err := put("root/activeSceneId", snapshot.ActiveSceneID); err != nil {
		return nil, nil, err
	}
	liveState := snapshot.LiveState
	if len(liveState) == 0 || !json.Valid(liveState) {
		liveState = json.RawMessage(`{}`)
	}
	if err := put("root/liveState", liveState); err != nil {
		return nil, nil, err
	}
	if snapshot.DialogueController != nil {
		if err := put("root/dialogueController", snapshot.DialogueController); err != nil {
			return nil, nil, err
		}
	}
	if snapshot.DialogueControllerTemplate != nil {
		if err := put("root/dialogueControllerTemplate", snapshot.DialogueControllerTemplate); err != nil {
			return nil, nil, err
		}
	}
	folders := snapshot.SceneFolders
	if folders == nil {
		folders = []TheaterSceneFolder{}
	}
	if err := put("root/sceneFolders", folders); err != nil {
		return nil, nil, err
	}

	for sceneID, scene := range snapshot.Scenes {
		sceneEntity := theaterReplaySceneEntity{
			ID:         scene.ID,
			Name:       scene.Name,
			SwitchText: scene.SwitchText,
			Order:      scene.Order,
			FolderID:   scene.FolderID,
			Locked:     scene.Locked,
			Published:  scene.Published,
			State:      scene.State,
		}
		if len(sceneEntity.State) == 0 || !json.Valid(sceneEntity.State) {
			sceneEntity.State = json.RawMessage(`{}`)
		}
		if err := put("scene/"+sceneID, sceneEntity); err != nil {
			return nil, nil, err
		}
		for objID, obj := range scene.Objects {
			if err := put("object/"+sceneID+"/"+objID, obj); err != nil {
				return nil, nil, err
			}
		}
	}
	for objID, obj := range snapshot.PersistentObjects {
		if err := put("persistent/"+objID, obj); err != nil {
			return nil, nil, err
		}
	}
	for charID, ch := range snapshot.Characters {
		if err := put("character/"+charID, ch); err != nil {
			return nil, nil, err
		}
	}
	for resID, res := range snapshot.Resources {
		if err := put("resource/"+resID, res); err != nil {
			return nil, nil, err
		}
	}
	return entities, hashes, nil
}

// canonicalReplayEntity recursively sorts JSON object keys (including inside nested json.RawMessage)
// while preserving array order and exact numeric formatting via json.Number.
func canonicalReplayEntity(value any) (json.RawMessage, string, error) {
	first, err := json.Marshal(value)
	if err != nil {
		return nil, "", err
	}
	dec := json.NewDecoder(bytes.NewReader(first))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		return nil, "", err
	}
	canonical, err := json.Marshal(generic)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(canonical)
	return json.RawMessage(canonical), hex.EncodeToString(sum[:]), nil
}

func encodeReplayKeyframe(entities map[string]json.RawMessage) ([]byte, []byte, error) {
	if entities == nil {
		entities = map[string]json.RawMessage{}
	}
	raw, err := json.Marshal(theaterReplayKeyframePayload{
		V:        theaterReplayPayloadVersion,
		Entities: entities,
	})
	if err != nil {
		return nil, nil, err
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(raw); err != nil {
		_ = gz.Close()
		return nil, nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), raw, nil
}

func decodeReplayKeyframe(compressed []byte) (theaterReplayKeyframePayload, error) {
	var payload theaterReplayKeyframePayload
	r, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return payload, err
	}
	defer r.Close()
	raw, err := io.ReadAll(r)
	if err != nil {
		return payload, err
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return payload, err
	}
	if payload.Entities == nil {
		payload.Entities = map[string]json.RawMessage{}
	}
	return payload, nil
}

func encodeReplayAnchors(anchors map[string]string) (string, error) {
	if anchors == nil {
		anchors = map[string]string{}
	}
	raw, err := json.Marshal(anchors)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func queryChannelLastMessageID(db *gorm.DB, channelID string) (string, error) {
	var row struct {
		ID string `gorm:"column:id"`
	}
	err := db.Model(&model.MessageModel{}).
		Select("id").
		Where("channel_id = ?", channelID).
		Order("display_order DESC, created_at DESC, id DESC").
		Limit(1).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(row.ID), nil
}

func captureAnchorsForTakes(db *gorm.DB, takes []theaterReplayActiveTake) (map[string]string, error) {
	anchors := make(map[string]string, len(takes))
	for _, t := range takes {
		msgID, err := queryChannelLastMessageID(db, t.ChannelID)
		if err != nil {
			return nil, err
		}
		anchors[t.TakeID] = msgID
	}
	return anchors, nil
}

func recordStageResourceRefsTx(tx *gorm.DB, worldID string, rawJSON []byte, entities map[string]json.RawMessage) error {
	stageAudio := map[string]struct{}{}
	collectReplayStageAudioIDs(entities, stageAudio)
	if err := recordReplayAudioIDsTx(tx, worldID, stageAudio); err != nil {
		return err
	}
	idSet := map[string]struct{}{}
	counts := map[string]int64{}
	countResourceIDsInJSON(string(rawJSON), counts)
	for id := range counts {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			idSet[trimmed] = struct{}{}
		}
	}
	var parsed any
	if json.Unmarshal(rawJSON, &parsed) == nil {
		var walk func(any)
		walk = func(v any) {
			switch node := v.(type) {
			case map[string]any:
				if poster, ok := node["posterResourceId"].(string); ok {
					if trimmed := strings.TrimSpace(poster); trimmed != "" {
						idSet[trimmed] = struct{}{}
					}
				}
				for _, child := range node {
					walk(child)
				}
			case []any:
				for _, child := range node {
					walk(child)
				}
			}
		}
		walk(parsed)
	}
	for path := range entities {
		if strings.HasPrefix(path, "resource/") {
			if trimmed := strings.TrimSpace(strings.TrimPrefix(path, "resource/")); trimmed != "" {
				idSet[trimmed] = struct{}{}
			}
		}
	}
	return recordReplayTheaterIDsTx(tx, worldID, idSet)
}

func recordReplayTheaterIDsTx(tx *gorm.DB, worldID string, idSet map[string]struct{}) error {
	if len(idSet) == 0 {
		return nil
	}
	now := time.Now().UTC()
	snapshotID := model.TheaterReplayHoldSnapshotID(worldID)
	refs := make([]model.TheaterReplayResourceRefModel, 0, len(idSet))
	holds := make([]model.TheaterResourceHoldModel, 0, len(idSet))
	for id := range idSet {
		refs = append(refs, model.TheaterReplayResourceRefModel{
			WorldID:    worldID,
			Kind:       model.TheaterReplayResourceKindTheater,
			ResourceID: id,
			CreatedAt:  now,
		})
		holds = append(holds, model.TheaterResourceHoldModel{
			StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()},
			ResourceID:        id,
			SnapshotID:        snapshotID,
			ExpiresAt:         nil,
		})
	}
	if err := model.TheaterReplayUpsertResourceRefs(tx, refs); err != nil {
		return err
	}
	return model.TheaterReplayUpsertResourceHolds(tx, holds)
}

func isAudioAssetAccessibleForWorld(asset *model.AudioAsset, worldID string) bool {
	if asset == nil {
		return false
	}
	scope := strings.TrimSpace(string(asset.Scope))
	if scope == string(model.AudioScopeCommon) {
		return true
	}
	if scope == string(model.AudioScopeWorld) {
		return asset.WorldID != nil && strings.TrimSpace(*asset.WorldID) == strings.TrimSpace(worldID)
	}
	return false
}

// Only fields consumed by the stage player count as audio references.
func collectReplayStageAudioIDs(entities map[string]json.RawMessage, ids map[string]struct{}) {
	type audioRef struct{ AssetID string }
	type sceneAudio struct{ SwitchAudio audioRef }
	for path, raw := range entities {
		if !bytes.Contains(raw, []byte(`"assetId"`)) {
			continue
		}
		var ref audioRef
		switch {
		case path == "root/liveState":
			var state sceneAudio
			if json.Unmarshal(raw, &state) == nil {
				ref = state.SwitchAudio
			}
		case strings.HasPrefix(path, "scene/"):
			var scene struct{ State sceneAudio }
			if json.Unmarshal(raw, &scene) == nil {
				ref = scene.State.SwitchAudio
			}
		case strings.HasPrefix(path, "persistent/"), strings.HasPrefix(path, "object/"):
			var object struct {
				Kind    string
				Content struct{ Effect struct{ Audio audioRef } }
			}
			if json.Unmarshal(raw, &object) == nil && object.Kind == "effect" {
				ref = object.Content.Effect.Audio
			}
		}
		if id := strings.TrimSpace(ref.AssetID); id != "" {
			ids[id] = struct{}{}
		}
	}
}

func collectReplayTrackAudioIDs(tracks []model.AudioTrackState, idSet map[string]struct{}) {
	for _, track := range tracks {
		if track.AssetID != nil {
			if trimmed := strings.TrimSpace(*track.AssetID); trimmed != "" {
				idSet[trimmed] = struct{}{}
			}
		}
		for _, pid := range track.PlaylistAssetIDs {
			if trimmed := strings.TrimSpace(pid); trimmed != "" {
				idSet[trimmed] = struct{}{}
			}
		}
	}
}

func recordAudioResourceRefsTx(tx *gorm.DB, worldID string, tracks []model.AudioTrackState) error {
	idSet := map[string]struct{}{}
	collectReplayTrackAudioIDs(tracks, idSet)
	return recordReplayAudioIDsTx(tx, worldID, idSet)
}

func recordReplayAudioIDsTx(tx *gorm.DB, worldID string, idSet map[string]struct{}) error {
	if len(idSet) == 0 {
		return nil
	}
	ids := make([]string, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	now := time.Now().UTC()
	for start := 0; start < len(ids); start += 200 {
		var assets []model.AudioAsset
		if err := tx.Select("id, scope, world_id").Where("id IN ?", ids[start:min(start+200, len(ids))]).Find(&assets).Error; err != nil {
			return err
		}
		var refs []model.TheaterReplayResourceRefModel
		for i := range assets {
			if isAudioAssetAccessibleForWorld(&assets[i], worldID) {
				refs = append(refs, model.TheaterReplayResourceRefModel{
					WorldID: worldID, Kind: model.TheaterReplayResourceKindAudio, ResourceID: assets[i].ID, CreatedAt: now,
				})
			}
		}
		if err := model.TheaterReplayUpsertResourceRefs(tx, refs); err != nil {
			return err
		}
	}
	return nil
}

var theaterReplayCompilerInvalidateHook func(worldID string)

func invalidateTheaterReplayCompilerForWorld(worldID string) {
	if theaterReplayCompilerInvalidateHook != nil {
		theaterReplayCompilerInvalidateHook(worldID)
	}
}
