package service

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"maps"
	"sync"
	"time"

	"sealchat/protocol"
)

// Timers belong to the chat gateway, never to a player's socket. A stopped
// timer may already be waiting for the lock, so callbacks also check its epoch.
type presentationRoom struct {
	sync.Mutex
	running map[string]*presentationRun
	recent  [128]string
	next    int
	effects []presentationEffectGrant
}

var presentationRooms [128]presentationRoom

func presentationRoomFor(channel string) *presentationRoom {
	h := fnv.New32a()
	h.Write([]byte(channel))
	return &presentationRooms[h.Sum32()%uint32(len(presentationRooms))]
}

type presentationRun struct {
	world, channel, user, key, revision, sequence string
	origin                                        string
	triggerMessage                                string
	plan                                          presentationPlan
	step, cursor, serial                          int
	paused                                        bool
	remaining                                     time.Duration
	due                                           time.Time
	timer                                         *time.Timer
	epoch                                         int
	before                                        *PresentationScene
	lastRevision                                  int64
	publish                                       func(protocol.WorldPresentationPlayback)
}

func (r *presentationRun) progress() *protocol.PresentationProgress {
	if r == nil || r.sequence == "" {
		return nil
	}
	return &protocol.PresentationProgress{ID: r.sequence, Step: r.step, Total: r.plan.total, Paused: r.paused}
}

func (r *presentationRun) send(kind, target string, version int64, progress *protocol.PresentationProgress) {
	r.serial++
	event := protocol.WorldPresentationPlayback{
		WorldID: r.world, ChannelID: r.channel, Revision: r.revision, Kind: kind, TargetID: target,
		ExecutionID: fmt.Sprintf("%s:%d", r.key, r.serial), SceneRevision: version, Progress: progress,
	}
	if r.channel != r.origin {
		event.Scope, event.ChannelID = "world", ""
	}
	if kind == "effect" || kind == "stop" {
		presentationRoomFor(r.channel).recordEffect(r.channel, event)
	}
	recordReplayPresentation(event, r.triggerMessage)
	r.publish(event)
}

func (r *presentationRun) cancel() {
	r.epoch++
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
}

func (r *presentationRun) schedule(room *presentationRoom, wait time.Duration) {
	r.cancel()
	epoch := r.epoch
	r.due = time.Now().Add(wait)
	r.timer = time.AfterFunc(wait, func() {
		room.Lock()
		defer room.Unlock()
		if room.running[r.channel] != r || r.epoch != epoch {
			return
		}
		if r.paused || !IsWorldAdmin(r.world, r.user) || !canReadPresentationChannel(r.world, r.origin, r.user) {
			delete(room.running, r.channel)
			r.send("cancelled", "", 0, nil)
			return
		}
		settings, err := ReadWorldPresentation(r.world)
		if err != nil || settings.Revision != r.revision || r.advance(room, true) != nil {
			delete(room.running, r.channel)
			r.send("cancelled", "", 0, nil)
		}
	})
}

func (r *presentationRun) advance(room *presentationRoom, scheduled bool) error {
	cues := r.plan.cues
	start := r.cursor
	at := cues[start].at
	end := start
	changes := false
	for end < len(cues) && cues[end].at == at {
		c := cues[end]
		r.step = max(r.step, c.step)
		changes = changes || len(c.layers) > 0 || c.template != ""
		end++
	}
	var version int64
	if changes {
		scene, err := readScene(r.world, r.channel)
		if err != nil {
			return err
		}
		if active := room.running[r.channel]; active != nil && active.before != nil && active.lastRevision != scene.Revision {
			if active == r {
				return ErrWorldPresentationConflict
			}
			active.before = nil
		}
		if r.before == nil && r.sequence != "" {
			before := scene
			before.Layers = maps.Clone(scene.Layers)
			r.before = &before
		}
		source := "manual"
		if r.sequence != "" {
			source = "sequence"
		}
		if err = scene.apply(cues[start:end], r.user, r.key, source); err != nil {
			return err
		}
		// A manual override during a run becomes the new baseline for that
		// layer. Restoring the sequence must not revert the operator's edit.
		if active := room.running[r.channel]; !scheduled && active != nil && active.before != nil {
			for name := range cues[start].layers {
				if layer, ok := scene.Layers[name]; ok {
					active.before.Layers[name] = layer
				} else {
					delete(active.before.Layers, name)
				}
			}
			active.before.Adjusted = active.before.TemplateID != ""
			active.lastRevision = scene.Revision
		}
		r.lastRevision = scene.Revision
		version = scene.Revision
	}
	r.cursor = end
	if scheduled {
		if end == len(cues) {
			delete(room.running, r.channel)
		} else {
			room.running[r.channel] = r
			r.schedule(room, time.Duration(cues[end].at-at)*time.Millisecond)
		}
	}
	if changes || scheduled {
		r.send("scene", "", version, room.running[r.channel].progress())
	}
	for _, c := range cues[start:end] {
		if c.effect != "" {
			r.send("effect", c.effect, 0, nil)
		}
		if c.stop != "" {
			r.send("stop", c.stop, 0, nil)
		}
	}
	return nil
}

func (r *presentationRun) control(room *presentationRoom, command string) error {
	active := room.running[r.channel]
	switch command {
	case "pause", "resume", "skip":
		if active == nil || active.sequence == "" {
			return ErrWorldPresentationInvalid
		}
		switch command {
		case "pause":
			if !active.paused {
				active.remaining = max(0, time.Until(active.due))
				active.paused = true
				active.schedule(room, 30*time.Minute)
			}
		case "resume", "skip":
			if command == "resume" && !active.paused {
				return nil
			}
			active.paused = false
			if command == "skip" {
				active.remaining = 0
			}
			active.schedule(room, active.remaining)
		}
		r.send("scene", "", 0, active.progress())
	case "clear", "reset", "stop", "restore":
		var version int64
		if command != "stop" && (command != "restore" || (active != nil && active.before != nil)) {
			scene, err := readScene(r.world, r.channel)
			if err != nil {
				return err
			}
			if command == "restore" {
				// A newer edit must never be undone by a stale rollback.
				if scene.Revision != active.lastRevision {
					return ErrWorldPresentationConflict
				}
				scene.Layers = active.before.Layers
				scene.TemplateID, scene.Adjusted = active.before.TemplateID, active.before.Adjusted
			} else {
				scene.TemplateID, scene.Adjusted = "", false
				clear(scene.Layers)
				if command == "clear" {
					for _, name := range presentationLayers {
						scene.Layers[name] = presentationLayer{layerSelection: layerSelection{Mode: "off"}, Source: "manual", Execution: r.key}
					}
				}
			}
			scene.TransitionMS = 0
			if err = scene.save(); err != nil {
				return err
			}
			version = scene.Revision
		}
		if active != nil {
			active.cancel()
			delete(room.running, r.channel)
		}
		r.send("stop", "", version, nil)
	default:
		return ErrWorldPresentationInvalid
	}
	return nil
}

func PlayPresentation(world, channel, user, key, revision, kind, id, mode string, automatic bool, publish func(protocol.WorldPresentationPlayback)) (err error) {
	return PlayScopedPresentation(world, channel, user, key, revision, kind, id, mode, "channel", automatic, publish)
}

func PlayScopedPresentation(world, channel, user, key, revision, kind, id, mode, scope string, automatic bool, publish func(protocol.WorldPresentationPlayback)) (err error) {
	return playScopedPresentation(world, channel, user, key, revision, kind, id, mode, scope, automatic, "", publish)
}

func PlayMessagePresentation(world, channel, user, key, revision, kind, id, mode, messageID string, publish func(protocol.WorldPresentationPlayback)) error {
	return playScopedPresentation(world, channel, user, key, revision, kind, id, mode, "channel", true, messageID, publish)
}

func playScopedPresentation(world, channel, user, key, revision, kind, id, mode, scope string, automatic bool, messageID string, publish func(protocol.WorldPresentationPlayback)) (err error) {
	if !IsWorldAdmin(world, user) || !canReadPresentationChannel(world, channel, user) {
		return ErrWorldPermission
	}
	origin := channel
	switch scope {
	case "", "channel":
	case "world":
		// Public messages may only trigger effects inside their own channel.
		if automatic {
			return ErrWorldPresentationInvalid
		}
		channel = worldSceneKey(world)
	default:
		return ErrWorldPresentationInvalid
	}
	room := presentationRoomFor(channel)
	room.Lock()
	defer room.Unlock()
	if key == "" {
		return ErrWorldPresentationInvalid
	}
	// The gateway hashes channel, user/message, request and target into key.
	for _, previous := range room.recent {
		if previous == key {
			return nil
		}
	}
	defer func() {
		if err == nil {
			room.recent[room.next] = key
			room.next = (room.next + 1) % len(room.recent)
		}
	}()
	if room.running == nil {
		room.running = map[string]*presentationRun{}
	}
	run := &presentationRun{world: world, channel: channel, origin: origin, user: user, key: key, revision: revision, publish: publish}
	if kind == "control" && !automatic {
		return run.control(room, id)
	}
	settings, err := ReadWorldPresentation(world)
	if err != nil || settings.Revision != revision {
		return ErrWorldPresentationConflict
	}
	var idx worldPresentationIndex
	if json.Unmarshal(settings.Config, &idx) != nil {
		return ErrWorldPresentationInvalid
	}
	if mode == "" {
		mode = "set"
	}
	run.plan, err = idx.plan(kind, id, mode, automatic)
	if err != nil {
		return err
	}
	if kind == "sequence" {
		run.sequence = id
	}
	current := room.running[channel]
	scheduled := kind == "sequence" || kind == "template"
	if automatic && current != nil && scheduled {
		return ErrWorldPresentationConflict
	}
	if run.plan.cues[0].at > 0 {
		room.running[channel] = run
		run.schedule(room, time.Duration(run.plan.cues[0].at)*time.Millisecond)
		run.send("scene", "", 0, run.progress())
	} else {
		// Only the synchronous first group belongs to the triggering dialogue.
		run.triggerMessage = messageID
		err = run.advance(room, scheduled)
		run.triggerMessage = ""
		if err != nil {
			return err
		}
	}
	if scheduled && current != nil {
		current.cancel()
	}
	return nil
}
