package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"sealchat/model"
	"sealchat/utils"
)

var (
	ErrMusicConflict = errors.New("音乐状态已更新，请重试")
	ErrMusicAction   = errors.New("无效操作、名称过长或收藏已满")
)

type MusicBroadcast struct {
	ID       string    `json:"id"`
	Card     MusicCard `json:"card"`
	World    bool      `json:"world"`
	Paused   bool      `json:"paused"`
	Started  int64     `json:"started"`
	Position int64     `json:"position"`
}

type musicDocument struct {
	World     *MusicBroadcast            `json:"world,omitempty"`
	Channels  map[string]*MusicBroadcast `json:"channels,omitempty"`
	Favorites []MusicCard                `json:"favorites"`
	Recent    []MusicCard                `json:"recent"`
}

type MusicCommand struct {
	Action   string    `json:"action"`
	Revision int64     `json:"revision"`
	World    bool      `json:"world"`
	Card     MusicCard `json:"card"`
	Position int64     `json:"position"`
	Index    int       `json:"index"`
}

type MusicSnapshot struct {
	Reports   map[string]int  `json:"reports,omitempty"`
	Revision  int64           `json:"revision"`
	Now       int64           `json:"now"`
	Current   *MusicBroadcast `json:"current"`
	Favorites []MusicCard     `json:"favorites,omitempty"`
	Recent    []MusicCard     `json:"recent,omitempty"`
}

type musicReceipt struct {
	status string
	expire *time.Timer
}

var musicReceipts = struct {
	sync.Mutex
	items map[string]map[string]*musicReceipt
}{items: make(map[string]map[string]*musicReceipt)}

// Only keep ephemeral, per-user acknowledgements. A loaded iframe is not proof of playback.
func ReportNetworkMusic(id, user, status string) {
	switch status {
	case "playing", "delivered", "off", "failed", "paused", "finished":
	default:
		return
	}
	musicReceipts.Lock()
	defer musicReceipts.Unlock()
	users := musicReceipts.items[id]
	if users == nil {
		users = make(map[string]*musicReceipt)
		musicReceipts.items[id] = users
	}
	if old := users[user]; old != nil {
		old.expire.Stop()
	}
	r := &musicReceipt{status: status}
	users[user] = r
	r.expire = time.AfterFunc(45*time.Second, func() {
		musicReceipts.Lock()
		defer musicReceipts.Unlock()
		if users[user] != r {
			return
		}
		delete(users, user)
		if len(users) == 0 {
			delete(musicReceipts.items, id)
		}
	})
}

func musicCounts(id string) map[string]int {
	counts := map[string]int{}
	musicReceipts.Lock()
	defer musicReceipts.Unlock()
	for _, value := range musicReceipts.items[id] {
		counts[value.status]++
	}
	return counts
}

func (doc *musicDocument) current(channel string) *MusicBroadcast {
	if doc.World != nil {
		return doc.World
	}
	return doc.Channels[channel]
}

func (doc *musicDocument) apply(channel string, cmd MusicCommand, now int64) error {
	current := doc.current(channel)
	switch cmd.Action {
	case "play", "save":
		// Only accept a canonical resource from the client, never its iframe URL.
		card, err := ResolveMusic(context.Background(), cmd.Card.URL, false)
		if err != nil || card.URL != cmd.Card.URL || card.Embed == "" {
			return ErrMusicLink
		}
		if utf8.RuneCountInString(cmd.Card.Title) > 128 || utf8.RuneCountInString(cmd.Card.Group) > 32 {
			return ErrMusicAction
		}
		if title := strings.TrimSpace(cmd.Card.Title); title != "" {
			card.Title = title
		}
		card.Cover = MusicCover(cmd.Card.Cover)
		card.Group = strings.TrimSpace(cmd.Card.Group)
		match := func(item MusicCard) bool { return item.URL == card.URL }
		if cmd.Action == "save" {
			if i := slices.IndexFunc(doc.Favorites, match); i >= 0 {
				doc.Favorites[i] = card
			} else if len(doc.Favorites) >= 100 {
				return ErrMusicAction
			} else {
				doc.Favorites = append(doc.Favorites, card)
			}
			break
		}
		doc.Recent = append([]MusicCard{card}, slices.DeleteFunc(doc.Recent, match)...)
		doc.Recent = doc.Recent[:min(15, len(doc.Recent))]
		card.Group = ""
		b := &MusicBroadcast{ID: utils.NewID(), Card: card, Started: now, World: cmd.World}
		// A scope change replaces the old broadcast; stopping never revives it.
		if cmd.World {
			doc.Channels = nil
			doc.World = b
		} else {
			doc.World = nil
			if doc.Channels == nil {
				doc.Channels = map[string]*MusicBroadcast{}
			}
			doc.Channels[channel] = b
		}
	case "remove", "move":
		i := slices.IndexFunc(doc.Favorites, func(item MusicCard) bool { return item.URL == cmd.Card.URL })
		if i < 0 {
			return ErrMusicAction
		}
		item := doc.Favorites[i]
		doc.Favorites = slices.Delete(doc.Favorites, i, i+1)
		if cmd.Action == "move" {
			if cmd.Index < 0 || cmd.Index > len(doc.Favorites) {
				return ErrMusicAction
			}
			doc.Favorites = slices.Insert(doc.Favorites, cmd.Index, item)
		}
	case "stop":
		doc.World = nil
		delete(doc.Channels, channel)
	case "pause", "resume", "seek":
		if current == nil || current.Card.Platform != "SoundCloud" {
			return ErrMusicAction
		}
		if !current.Paused {
			current.Position += max(0, now-current.Started)
		}
		if cmd.Action == "seek" {
			if cmd.Position < 0 || cmd.Position > 86400000 {
				return ErrMusicAction
			}
			current.Position = cmd.Position
		} else {
			current.Paused = cmd.Action == "pause"
		}
		current.Started = now
	default:
		return ErrMusicAction
	}
	return nil
}

// NetworkMusic handles one authorized world. A single CAS covers scope switches,
// history and favorites so concurrent GMs cannot restore a superseded session.
func NetworkMusic(world, channel string, manage bool, cmd *MusicCommand) (MusicSnapshot, error) {
	var result MusicSnapshot
	var row model.NetworkMusicState
	var doc musicDocument
	db := model.GetDB()
	// Serialize broadcast changes with take start/stop and anchor capture.
	var recorder *theaterReplayWorldRecorder
	if cmd != nil && manage {
		switch cmd.Action {
		case "play", "stop", "pause", "resume", "seek":
			replayRecorder.ensureLoaded()
			recorder = replayRecorder.worldRecorder(world)
			recorder.mu.Lock()
			defer recorder.mu.Unlock()
		}
	}
	err := db.Where("world_id = ?", world).Take(&row).Error
	if err == nil {
		if err = json.Unmarshal([]byte(row.Document), &doc); err != nil {
			return result, err
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return result, err
	}
	now := time.Now().UnixMilli()
	if cmd != nil {
		if !manage {
			return result, ErrMusicAction
		}
		if row.Revision != cmd.Revision {
			return result, ErrMusicConflict
		}
		wasWorld, wasActive := doc.World != nil, doc.current(channel) != nil
		if err = doc.apply(channel, *cmd, now); err != nil {
			return result, err
		}
		data, err := json.Marshal(doc)
		if err != nil {
			return result, err
		}
		row = model.NetworkMusicState{WorldID: world, Revision: row.Revision + 1, Document: string(data)}
		var tx *gorm.DB
		if row.Revision == 1 {
			tx = db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		} else {
			tx = db.Model(&model.NetworkMusicState{}).Where("world_id = ? AND revision = ?", world, cmd.Revision).Updates(map[string]any{"revision": row.Revision, "document": row.Document})
		}
		if tx.Error != nil {
			return result, tx.Error
		}
		if tx.RowsAffected != 1 {
			return result, ErrMusicConflict
		}
		if recorder != nil && (wasActive || doc.current(channel) != nil) {
			recordReplayMusicLocked(db, recorder, world, channel, wasWorld, doc, now)
		}
	}
	result = MusicSnapshot{Revision: row.Revision, Now: now, Current: doc.current(channel)}
	if manage {
		result.Favorites, result.Recent = doc.Favorites, doc.Recent
		if result.Current != nil {
			result.Reports = musicCounts(result.Current.ID)
		}
	}
	return result, nil
}
