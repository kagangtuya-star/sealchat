package service

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"strings"
	"time"

	"gorm.io/gorm"

	"sealchat/model"
	"sealchat/protocol"
)

const replayPresentationKind = "presentation"

// Replay media is scoped to the archive, never to the current live scene.
func ResolvePublicReplayPresentationAsset(slug, kind, id string) (*model.AttachmentModel, error) {
	db := model.GetDB()
	archive, _, err := resolveEnabledReplayArchiveBySlug(db, slug)
	if err != nil {
		return nil, err
	}
	return resolveReplayPresentationAsset(archive.WorldID, kind, id)
}

func ResolveReplayBoardImage(user, world, take, id string) (*model.AttachmentModel, error) {
	if !IsWorldMember(world, user) {
		return nil, ErrWorldPermission
	}
	db := model.GetDB()
	if err := ensureTheaterReplayTakeReadable(db, user, world, take); err != nil {
		return nil, err
	}
	compiled, err := compileTheaterReplayTake(db, world, take)
	if err != nil {
		return nil, err
	}
	for key, raw := range compiled.presentation.definitions {
		if strings.HasPrefix(key, "board:") {
			scene := PresentationScene{Layers: map[string]presentationLayer{"board": {Preset: raw}}}
			if scene.hasBoardImage(id) {
				return resolveReplayPresentationAsset(world, "board", id)
			}
		}
	}
	return nil, ErrTheaterReplayAssetForbidden
}

func resolveReplayPresentationAsset(world, kind, id string) (*model.AttachmentModel, error) {
	db := model.GetDB()
	var count int64
	if err := db.Model(&model.TheaterReplayResourceRefModel{}).
		Where("world_id = ? AND kind = ? AND resource_id = ?", world, kind, id).Count(&count).Error; err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, ErrTheaterReplayAssetForbidden
	}
	switch kind {
	case "particle":
		var a model.ParticleAsset
		if db.Where("id = ? AND world_id = ? AND deleting = ?", id, world, false).Take(&a).Error == nil {
			return &model.AttachmentModel{Size: a.Size, MimeType: a.MimeType, StorageType: a.StorageType, ObjectKey: a.ObjectKey}, nil
		}
	case "glass", "board":
		var att model.AttachmentModel
		if db.Where("id = ? AND is_temp = ?", id, false).Take(&att).Error != nil || att.IsTTSManaged() {
			break
		}
		if kind == "board" {
			if att.RootID == world && att.RootIDType == model.ScreenAttachmentRoot && model.IsScreenImageType(att.MimeType) {
				return &att, nil
			}
		} else if !att.IsScreenManaged() && !att.IsChannelManaged() && (strings.HasPrefix(att.MimeType, "image/") || att.MimeType == "video/webm") {
			return &att, nil
		}
	}
	return nil, ErrTheaterReplayNotFound
}

type replayPresentationEvent struct {
	Op           string                     `json:"op"`
	Initial      bool                       `json:"initial,omitempty"`
	OnMessage    bool                       `json:"onMessage,omitempty"`
	Layers       map[string]string          `json:"layers,omitempty"`
	TransitionMS int                        `json:"transitionMs,omitempty"`
	Scope        string                     `json:"scope,omitempty"`
	Target       string                     `json:"target,omitempty"`
	Execution    string                     `json:"executionId,omitempty"`
	Ref          string                     `json:"ref,omitempty"`
	Definitions  map[string]json.RawMessage `json:"definitions,omitempty"`
	mediaIDs     map[string]struct{}
}

type replayPresentationFilter struct {
	layers map[string]string
	seen   map[string]bool
}

func (p *replayPresentationEvent) define(f *replayPresentationFilter, kind string, raw json.RawMessage) string {
	sum := sha256.Sum256(raw)
	key := fmt.Sprintf("%s:%x", kind, sum[:16])
	if !f.seen[key] {
		if p.Definitions == nil {
			p.Definitions = make(map[string]json.RawMessage)
		}
		p.Definitions[key] = raw
	}
	return key
}

func (p *replayPresentationEvent) apply(state map[string]string) {
	for name, ref := range p.Layers {
		if ref == "" {
			delete(state, name)
		} else {
			state[name] = ref
		}
	}
}

func (f *replayPresentationFilter) remember(p *replayPresentationEvent) {
	if f.seen == nil {
		f.seen = map[string]bool{}
		f.layers = map[string]string{}
	}
	p.apply(f.layers)
	for ref := range p.Definitions {
		f.seen[ref] = true
	}
}

func (f *replayPresentationFilter) patch(world, channel string, initial bool) (*replayPresentationEvent, error) {
	// Playback already holds a room mutex. Read committed layers without re-entering it.
	local, err := readScene(world, channel)
	if err != nil {
		return nil, err
	}
	shared, err := readScene(world, worldSceneKey(world))
	if err != nil {
		return nil, err
	}
	ch := &model.ChannelModel{StringPKBaseModel: model.StringPKBaseModel{ID: channel}, WorldID: world}
	scene, err := projectViewerLayers(ch, presentationLayers, local, shared)
	if err != nil {
		return nil, err
	}
	p := &replayPresentationEvent{Op: "patch", Initial: initial, Layers: map[string]string{}}
	if !initial {
		p.TransitionMS = scene.TransitionMS
	}
	for _, name := range presentationLayers {
		ref := ""
		if layer := scene.Layers[name]; layer.Mode == "set" && len(layer.Preset) != 0 {
			ref = p.define(f, name, layer.Preset)
		}
		if f.layers[name] != ref {
			p.Layers[name] = ref
		}
	}
	if len(p.Layers) == 0 {
		return nil, nil
	}
	return p, nil
}

func recordReplayPresentation(event protocol.WorldPresentationPlayback, triggerMessage string) {
	if event.Kind != "effect" && event.Kind != "stop" && event.SceneRevision == 0 {
		return
	}
	world := event.WorldID
	if !replayRecorder.hasActiveTakesForWorld(world) {
		return
	}
	w := replayRecorder.worldRecorder(world)
	w.mu.Lock()
	defer w.mu.Unlock()
	db := model.GetDB()
	takes := replayRecorder.getActiveTakes(world)
	report := func(err error) {
		log.Printf("[theater-replay] presentation: %v", err)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": replayPresentationKind}, 1)
	}
	if err := flushWorldStageLocked(db, world, w); err != nil {
		report(err)
		return
	}
	var effect json.RawMessage
	var mediaIDs map[string]struct{}
	if event.Kind == "effect" {
		settings, err := ReadWorldPresentation(world)
		if err != nil {
			report(err)
			return
		}
		if settings.Revision != event.Revision {
			report(ErrWorldPresentationConflict)
			return
		}
		visible, err := projectViewerEffect(settings.Config, event.TargetID)
		if err != nil {
			report(err)
			return
		}
		mediaIDs = map[string]struct{}{}
		for _, image := range visible.mediaReferences() {
			if match := theaterResourceURLPattern.FindStringSubmatch(image.URL); match != nil && match[1] == image.ResourceID {
				mediaIDs[image.ResourceID] = struct{}{}
			}
		}
		raw, err := json.Marshal(visible)
		if err != nil {
			report(err)
			return
		}
		var node any
		if err := json.Unmarshal(raw, &node); err != nil {
			report(err)
			return
		}
		stripManagedResourceSignedURLs(node)
		effect, err = json.Marshal(node)
		if err != nil {
			report(err)
			return
		}
	}
	for _, take := range takes {
		if event.Scope != "world" && event.ChannelID != take.ChannelID {
			continue
		}
		filter, err := recordingFilterForTakeLocked(db, w, take)
		if err != nil {
			report(err)
			continue
		}
		f := &filter.presentation
		var events []*replayPresentationEvent
		if event.SceneRevision != 0 {
			patch, err := f.patch(world, take.ChannelID, false)
			if err != nil {
				report(err)
				continue
			}
			if patch != nil {
				events = append(events, patch)
			}
		}
		if event.Kind == "effect" || event.Kind == "stop" {
			p := &replayPresentationEvent{Scope: event.Scope, Op: "stop", Target: event.TargetID}
			if p.Scope == "" {
				p.Scope = "channel"
			}
			if event.Kind == "effect" {
				p.Op, p.Execution, p.Ref = "play", event.ExecutionID, p.define(f, "effect", effect)
				p.mediaIDs = mediaIDs
			}
			events = append(events, p)
		}
		if len(events) == 0 {
			continue
		}
		anchors, err := captureAnchorsForTakes(db, []theaterReplayActiveTake{take})
		if err != nil {
			report(err)
			continue
		}
		encoded, err := encodeReplayAnchors(anchors)
		if err != nil {
			report(err)
			continue
		}
		now := time.Now().UTC().Truncate(time.Millisecond)
		err = db.Transaction(func(tx *gorm.DB) error {
			for _, p := range events {
				p.OnMessage = triggerMessage != "" && anchors[take.TakeID] == triggerMessage
				if err := p.write(tx, world, encoded, now); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			report(err)
			continue
		}
		for _, p := range events {
			f.remember(p)
		}
	}
}

func (p *replayPresentationEvent) write(tx *gorm.DB, world, anchors string, at time.Time) error {
	payload, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err := tx.Create(&model.TheaterReplayEventModel{WorldID: world, At: at, Kind: replayPresentationKind, Anchors: anchors, Payload: payload}).Error; err != nil {
		return err
	}
	var refs []model.TheaterReplayResourceRefModel
	add := func(kind, id string) {
		if id != "" {
			refs = append(refs, model.TheaterReplayResourceRefModel{WorldID: world, Kind: kind, ResourceID: id, CreatedAt: at})
		}
	}
	for key, raw := range p.Definitions {
		kind, _, _ := strings.Cut(key, ":")
		switch kind {
		case "effect":
			if err := recordReplayTheaterIDsTx(tx, world, p.mediaIDs); err != nil {
				return err
			}
		case "background", "foreground":
			var preset struct {
				AttachmentID string
				Settings     struct{ FallbackAttachmentID string }
			}
			if err := json.Unmarshal(raw, &preset); err != nil {
				return err
			}
			add("glass", preset.AttachmentID)
			if kind == "foreground" {
				add("glass", preset.Settings.FallbackAttachmentID)
			}
		case "particles":
			var preset struct{ Settings ParticleSettings }
			if err := json.Unmarshal(raw, &preset); err != nil {
				return err
			}
			for _, b := range preset.Settings.Overlays {
				if b.Media != nil {
					add("particle", b.Media.AttachmentID)
					add("particle", b.Media.FallbackAttachmentID)
				}
			}
		case "board":
			var board ScreenDraft
			if err := json.Unmarshal(raw, &board); err != nil {
				return err
			}
			if board.Document == nil {
				continue
			}
			records, err := worldScreenBoardRecords(*board.Document)
			if err != nil {
				return err
			}
			for _, data := range records {
				var r screenRecord
				if json.Unmarshal(data, &r) == nil && r.TypeName == "asset" && strings.HasPrefix(r.Src, "id:") {
					add("board", strings.TrimPrefix(r.Src, "id:"))
				}
			}
		}
	}
	return model.TheaterReplayUpsertResourceRefs(tx, refs)
}

type replayPresentationIndex struct {
	definitions map[string]json.RawMessage
	checkpoints map[int]map[string]string
}

type replayPresentationPage struct {
	Layers    map[string]string          `json:"layers,omitempty"`
	Resources map[string]json.RawMessage `json:"resources,omitempty"`
}

func (c *replayCompiledTake) presentationPage(start, end int, slug string) *replayPresentationPage {
	index := c.presentation
	if len(index.definitions) == 0 {
		return nil
	}
	cp := start - start%theaterReplayCheckpointStride
	state := maps.Clone(index.checkpoints[cp])
	page := &replayPresentationPage{Layers: state, Resources: map[string]json.RawMessage{}}
	include := func(ref string) {
		if raw := index.definitions[ref]; raw != nil && page.Resources[ref] == nil {
			if slug != "" {
				raw = projectReplayStageEntityForPublic(raw, slug)
			}
			page.Resources[ref] = raw
		}
	}
	for i := cp; i < end; i++ {
		beat := c.Beats[i]
		events := beat.Prelude
		if beat.Kind == "stage" {
			events = beat.Events
		}
		for _, e := range events {
			if e.Kind != replayPresentationKind {
				continue
			}
			var p replayPresentationEvent
			if json.Unmarshal(e.Payload, &p) != nil {
				continue
			}
			if i < start {
				p.apply(state)
				continue
			}
			include(p.Ref)
			for _, ref := range p.Layers {
				include(ref)
			}
		}
	}
	for _, ref := range state {
		include(ref)
	}
	return page
}
