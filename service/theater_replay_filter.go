package service

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"sort"
	"strings"

	"sealchat/model"
)

// Recorder and compiler share these rules so old journals receive the same noise filtering.
// A filter belongs to one take: a newly started take must not inherit another take's baseline.
type theaterReplayEventFilter struct {
	presentation replayPresentationFilter
	audio        map[string]theaterReplayAudioPayload
	audioScope   string
	fx           map[theaterReplayFXPayload]bool
}

func newTheaterReplayEventFilter() *theaterReplayEventFilter {
	return &theaterReplayEventFilter{
		audio: map[string]theaterReplayAudioPayload{},
		fx:    map[theaterReplayFXPayload]bool{},
	}
}

func normalizeReplayAudio(payload theaterReplayAudioPayload) theaterReplayAudioPayload {
	if payload.PlaybackRate <= 0 {
		payload.PlaybackRate = 1
	}
	tracks := normalizeTrackStates(payload.Tracks, payload.PlaybackRate)
	payload.Tracks = make([]model.AudioTrackState, 0, len(tracks))
	for _, track := range tracks {
		if track.AssetID != nil {
			payload.Tracks = append(payload.Tracks, track)
		}
	}
	sort.SliceStable(payload.Tracks, func(i, j int) bool { return payload.Tracks[i].Type < payload.Tracks[j].Type })
	return payload
}

func (f *theaterReplayEventFilter) audioChanged(payload theaterReplayAudioPayload) bool {
	payload = normalizeReplayAudio(payload)
	key := playbackScopeKey(payload.ScopeType, payload.ScopeID)
	previous, exists := f.audio[key]
	if len(payload.Tracks) == 0 {
		// Keep a real clear/stop transition, but never initial or repeated empty snapshots.
		return exists && len(previous.Tracks) > 0
	}
	if !exists || f.audioScope != key || len(previous.Tracks) != len(payload.Tracks) {
		return true
	}
	if previous.IsPlaying != payload.IsPlaying || previous.LoopEnabled != payload.LoopEnabled ||
		previous.PlaybackRate != payload.PlaybackRate || previous.WorldPlaybackEnabled != payload.WorldPlaybackEnabled {
		return true
	}
	// The aggregate position comes from the first local player, which may be paused while
	// another track is playing. Per-track positions are authoritative for detecting seeks.
	// Revisions, capture timestamps and scene/editor selection are synchronization metadata.
	aggregateFromTrack := false
	for i, nextTrack := range payload.Tracks {
		oldTrack := previous.Tracks[i]
		if math.Abs(previous.BasePositionSec-oldTrack.Position) <= 0.25 && math.Abs(payload.BasePositionSec-nextTrack.Position) <= 0.25 {
			aggregateFromTrack = true
		}
		if replayAudioPositionChanged(oldTrack.Position, nextTrack.Position, previous.CapturedAtMs,
			payload.CapturedAtMs, previous.IsPlaying && oldTrack.IsPlaying && !oldTrack.Muted, oldTrack.PlaybackRate) {
			return true
		}
		oldTrack.Position, nextTrack.Position = 0, 0
		if !reflect.DeepEqual(oldTrack, nextTrack) {
			return true
		}
	}
	// Preserve legacy callers that explicitly seek only the aggregate playback cursor.
	return !aggregateFromTrack && replayAudioPositionChanged(previous.BasePositionSec, payload.BasePositionSec,
		previous.CapturedAtMs, payload.CapturedAtMs, previous.IsPlaying, previous.PlaybackRate)
}

func replayAudioPositionChanged(previous, next float64, previousAt, nextAt int64, playing bool, rate float64) bool {
	expected := calcPlaybackPosition(previous, previousAt, playing, rate, nextAt)
	return math.Abs(next-expected) > 0.25
}

func (f *theaterReplayEventFilter) rememberAudio(payload theaterReplayAudioPayload) {
	payload = normalizeReplayAudio(payload)
	key := playbackScopeKey(payload.ScopeType, payload.ScopeID)
	f.audio[key] = payload
	f.audioScope = key
}

func normalizeReplayFX(payload theaterReplayFXPayload) theaterReplayFXPayload {
	payload.V = 0
	payload.TriggerID = strings.TrimSpace(payload.TriggerID)
	payload.EffectID = strings.TrimSpace(payload.EffectID)
	payload.SceneID = strings.TrimSpace(payload.SceneID)
	return payload
}

func (f *theaterReplayEventFilter) fxChanged(payload theaterReplayFXPayload) bool {
	payload = normalizeReplayFX(payload)
	return payload.TriggerID != "" && payload.EffectID != "" && !f.fx[payload]
}

func (f *theaterReplayEventFilter) rememberFX(payload theaterReplayFXPayload) {
	f.fx[normalizeReplayFX(payload)] = true
}

func (f *theaterReplayEventFilter) keepEvent(state *map[string]json.RawMessage, event replayDecodedEvent) bool {
	switch event.Kind {
	case model.TheaterReplayEventKindAudio:
		var payload theaterReplayAudioPayload
		if json.Unmarshal(event.DecodedPayload, &payload) != nil || !f.audioChanged(payload) {
			return false
		}
		f.rememberAudio(payload)
	case model.TheaterReplayEventKindFX:
		var payload theaterReplayFXPayload
		if json.Unmarshal(event.DecodedPayload, &payload) != nil || !f.fxChanged(payload) {
			return false
		}
		f.rememberFX(payload)
	case model.TheaterReplayEventKindKeyframe, model.TheaterReplayEventKindStageDiff:
		if !replayStageEventChanged(*state, event) {
			return false
		}
		applyDecodedEventToState(state, event)
	}
	return true
}

func replayStageEventChanged(state map[string]json.RawMessage, event replayDecodedEvent) bool {
	switch event.Kind {
	case model.TheaterReplayEventKindKeyframe:
		if len(state) != len(event.KeyframeMap) {
			return true
		}
		for path, raw := range event.KeyframeMap {
			if !bytes.Equal(state[path], raw) {
				return true
			}
		}
	case model.TheaterReplayEventKindStageDiff:
		for path, raw := range event.DiffPayload.Upsert {
			if !bytes.Equal(state[path], raw) {
				return true
			}
		}
		for _, path := range event.DiffPayload.Delete {
			if _, exists := state[path]; exists {
				return true
			}
		}
	}
	return false
}

// Normalize historical entities as well as newly captured snapshots. AspectRatioLocked stays:
// unlike editor position locks, it also controls image fit in the presentation renderer.
func normalizeReplayStageEntities(entities map[string]json.RawMessage) {
	for path, raw := range entities {
		if path == "root/liveState" {
			raw = sanitizeTheaterReplaySceneState(raw)
		} else if strings.HasPrefix(path, "scene/") || strings.HasPrefix(path, "object/") ||
			strings.HasPrefix(path, "persistent/") || strings.HasPrefix(path, "character/") {
			var entity map[string]json.RawMessage
			if json.Unmarshal(raw, &entity) == nil && entity != nil {
				if _, exists := entity["locked"]; exists {
					entity["locked"] = json.RawMessage(`false`)
				}
				if strings.HasPrefix(path, "scene/") {
					if state, exists := entity["state"]; exists {
						entity["state"] = sanitizeTheaterReplaySceneState(state)
					}
				}
				raw, _ = json.Marshal(entity)
			}
		}
		if canonical, _, err := canonicalReplayEntity(raw); err == nil {
			entities[path] = canonical
		}
	}
}
