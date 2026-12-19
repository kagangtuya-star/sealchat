package service

import (
	"context"
	"encoding/json"
	"log"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"sealchat/model"
)

// Never persist embeds, covers, library metadata or listener state.
type ReplayMusic struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Platform string `json:"platform"`
	URL      string `json:"url"`
	Paused   bool   `json:"paused"`
	Started  int64  `json:"started"`
	Position int64  `json:"position"`
}

type replayMusicPayload struct {
	V       int          `json:"v"`
	At      int64        `json:"at"`
	Current *ReplayMusic `json:"current"`
}

func decodeReplayMusic(raw []byte) (*ReplayMusic, json.RawMessage) {
	var payload replayMusicPayload
	if json.Unmarshal(raw, &payload) != nil || payload.V != theaterReplayPayloadVersion {
		payload = replayMusicPayload{V: theaterReplayPayloadVersion}
	}
	payload.Current = payload.Current.normalized()
	encoded, _ := json.Marshal(payload)
	return payload.Current, encoded
}

func (m *ReplayMusic) normalized() *ReplayMusic {
	if m == nil || m.ID == "" || len(m.ID) > 128 || m.Position < 0 || m.Started <= 0 || utf8.RuneCountInString(m.Title) > 128 {
		return nil
	}
	card, err := ResolveMusic(context.Background(), m.URL, false)
	if err != nil || card.URL != m.URL || card.Embed == "" || card.Platform != m.Platform {
		return nil
	}
	return m
}

func (m *ReplayMusic) at(t time.Time) *ReplayMusic {
	if m == nil || m.Paused || t.UnixMilli() <= m.Started {
		return m
	}
	result := *m
	result.Position += t.UnixMilli() - m.Started
	result.Started = t.UnixMilli()
	return &result
}

func writeReplayMusic(db *gorm.DB, world, anchors string, at time.Time, b *MusicBroadcast) error {
	var state *ReplayMusic
	if b != nil {
		state = (&ReplayMusic{
			ID: b.ID, Title: b.Card.Title, Platform: b.Card.Platform, URL: b.Card.URL,
			Paused: b.Paused, Started: b.Started, Position: b.Position,
		}).normalized()
	}
	raw, err := json.Marshal(replayMusicPayload{V: theaterReplayPayloadVersion, At: at.UnixMilli(), Current: state})
	if err != nil {
		return err
	}
	return db.Create(&model.TheaterReplayEventModel{
		WorldID: world, At: at, Kind: model.TheaterReplayEventKindMusic, Anchors: anchors, Payload: raw,
	}).Error
}

func recordReplayMusicLocked(db *gorm.DB, w *theaterReplayWorldRecorder, world, channel string, wasWorld bool, doc musicDocument, now int64) {
	if err := appendReplayMusicLocked(db, w, world, channel, wasWorld, doc, now); err != nil {
		log.Printf("[theater-replay] record network music failed: %v", err)
		RecordTheaterMetric("theater_replay_record_error_total", map[string]string{"kind": "network_music"}, 1)
	}
}

func appendReplayMusicLocked(db *gorm.DB, w *theaterReplayWorldRecorder, world, channel string, wasWorld bool, doc musicDocument, now int64) error {
	// A channel replacing a world broadcast also stops it in every other take.
	var affected []theaterReplayActiveTake
	for _, take := range replayRecorder.getActiveTakes(world) {
		if wasWorld || doc.World != nil || take.ChannelID == channel {
			affected = append(affected, take)
		}
	}
	if len(affected) == 0 {
		return nil
	}
	if err := flushWorldStageLocked(db, world, w); err != nil {
		return err
	}
	anchors, err := captureAnchorsForTakes(db, affected)
	if err != nil {
		return err
	}
	groups := map[*MusicBroadcast]map[string]string{}
	for _, take := range affected {
		b := doc.current(take.ChannelID)
		if groups[b] == nil {
			groups[b] = map[string]string{}
		}
		groups[b][take.TakeID] = anchors[take.TakeID]
	}
	return db.Transaction(func(tx *gorm.DB) error {
		for b, group := range groups {
			raw, err := encodeReplayAnchors(group)
			if err != nil {
				return err
			}
			if err := writeReplayMusic(tx, world, raw, time.UnixMilli(now).UTC(), b); err != nil {
				return err
			}
		}
		return nil
	})
}
