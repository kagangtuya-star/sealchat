package service

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/protocol"
)

// Channel IDs are generated without colons. Keep world snapshots in a
// disjoint, bounded namespace, never accepting a storage key from the wire.
func worldSceneKey(world string) string {
	return fmt.Sprintf("world:%x", sha256.Sum256([]byte(world)))
}

type presentationLayer struct {
	layerSelection
	Preset    json.RawMessage `json:"preset,omitempty"`
	Source    string          `json:"source"`
	Execution string          `json:"execution"`
}

type PresentationScene struct {
	WorldID      string                         `json:"worldId"`
	ChannelID    string                         `json:"channelId"`
	Revision     int64                          `json:"revision"`
	Layers       map[string]presentationLayer   `json:"layers"`
	TemplateID   string                         `json:"templateId,omitempty"`
	Adjusted     bool                           `json:"adjusted,omitempty"`
	TransitionMS int                            `json:"transitionMs"`
	Progress     *protocol.PresentationProgress `json:"progress,omitempty"`
}

func canReadPresentationChannel(world, channel, user string) bool {
	if channel == "" || strings.HasPrefix(channel, "world:") || !IsWorldMember(world, user) {
		return false
	}
	c, err := model.ChannelGet(channel)
	return err == nil && c != nil && c.WorldID == world && !IsChannelDeletedForAccess(c) &&
		pm.CanWithChannelRole(user, channel, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll)
}

func readScene(world, channel string) (PresentationScene, error) {
	scene := PresentationScene{WorldID: world, ChannelID: channel, Layers: map[string]presentationLayer{}}
	var row model.ChannelPresentation
	err := model.GetDB().Where("channel_id = ? AND world_id = ?", channel, world).Limit(1).Find(&row).Error
	if err == nil && row.Revision != 0 {
		err = json.Unmarshal([]byte(row.SceneJSON), &scene)
		scene.Revision = row.Revision
	}
	return scene, err
}

func ReadPresentationScene(world, channel, user string) (PresentationScene, error) {
	if !canReadPresentationChannel(world, channel, user) {
		return PresentationScene{}, ErrWorldPermission
	}
	return currentPresentationScene(world, channel)
}

func ReadWorldScene(world, channel, user string) (PresentationScene, error) {
	if !canReadPresentationChannel(world, channel, user) {
		return PresentationScene{}, ErrWorldPermission
	}
	scene, err := currentPresentationScene(world, worldSceneKey(world))
	scene.ChannelID = ""
	return scene, err
}

func currentPresentationScene(world, channel string) (PresentationScene, error) {
	room := presentationRoomFor(channel)
	room.Lock()
	defer room.Unlock()
	scene, err := readScene(world, channel)
	if run := room.running[channel]; run != nil && run.world == world {
		scene.Progress = run.progress()
	}
	return scene, err
}

func (s *PresentationScene) save() error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	row := model.ChannelPresentation{ChannelID: s.ChannelID, WorldID: s.WorldID, Revision: s.Revision + 1, SceneJSON: string(raw)}
	db := model.GetDB()
	if s.Revision == 0 {
		err = db.Create(&row).Error
	} else {
		result := db.Model(&model.ChannelPresentation{}).Where("channel_id = ? AND world_id = ? AND revision = ?", s.ChannelID, s.WorldID, s.Revision).
			Updates(map[string]any{"revision": row.Revision, "scene_json": row.SceneJSON})
		err = result.Error
		if err == nil && result.RowsAffected != 1 {
			return ErrWorldPresentationConflict
		}
	}
	if err == nil {
		s.Revision = row.Revision
	}
	return err
}

func resolvePresentationPreset(world, user, layer, id string) (json.RawMessage, error) {
	if layer == "board" {
		if !strings.HasPrefix(id, "screen:") {
			return nil, ErrWorldPresentationInvalid
		}
		draft, err := ScreenDraftGet(world, user, id)
		if err != nil || draft.Scope != "shared" || draft.Document == nil {
			return nil, ErrWorldPresentationInvalid
		}
		draft.Document.Owners = nil
		draft.Document.Presentation = protocol.WorldScreenBoardPresentation{}
		return json.Marshal(draft)
	}
	l, ok := map[string]GlassLayer{"background": GlassBackground, "foreground": GlassForeground, "particles": Particles}[layer]
	if !ok {
		return nil, ErrWorldPresentationInvalid
	}
	var row model.WorldGlassPresetModel
	if err := l.presets(model.GetDB()).Where("id = ? AND world_id = ?", id, world).Take(&row).Error; err != nil {
		return nil, err
	}
	preset, err := l.presetView(row)
	if err != nil {
		return nil, err
	}
	return json.Marshal(preset)
}

// The shared renderer may use a readable channel whose own board is overridden.
func presentationHasImage(world, channel, user, id string, shared bool) bool {
	if !canReadPresentationChannel(world, channel, user) {
		return false
	}
	if shared {
		channel = worldSceneKey(world)
	}
	scene, err := readScene(world, channel)
	return err == nil && scene.hasBoardImage(id)
}

func (s PresentationScene) hasBoardImage(id string) bool {
	var draft ScreenDraft
	if json.Unmarshal(s.Layers["board"].Preset, &draft) != nil || draft.Document == nil {
		return false
	}
	records, err := worldScreenBoardRecords(*draft.Document)
	if err != nil {
		return false
	}
	for _, raw := range records {
		var record screenRecord
		if json.Unmarshal(raw, &record) == nil && record.TypeName == "asset" && record.Src == "id:"+id {
			return true
		}
	}
	return false
}

func (s *PresentationScene) apply(cues []presentationCue, user, execution, source string) error {
	// Stage all changes before storing a single snapshot, including simultaneous steps.
	pending := map[string]bool{}
	for _, cue := range cues {
		if cue.unsetTemplate {
			for k, l := range s.Layers {
				if l.Source == "template" || l.Source == "sequence-template" {
					delete(s.Layers, k)
				}
			}
			s.TemplateID, s.Adjusted = "", false
			s.TransitionMS = 0
			continue
		}
		origin := source
		if cue.template != "" {
			s.TemplateID, s.Adjusted = cue.template, false
			origin = "template"
			if source == "sequence" {
				origin = "sequence-template"
			}
		} else if len(cue.layers) > 0 && s.TemplateID != "" {
			s.Adjusted = true
		}
		if len(cue.layers) > 0 || cue.template != "" {
			s.TransitionMS = cue.transition
		}
		for name, sel := range cue.layers {
			if sel.Mode == "default" {
				delete(s.Layers, name)
				continue
			}
			layer := presentationLayer{layerSelection: sel, Source: origin, Execution: execution}
			if sel.Mode != "set" {
				layer.PresetID = ""
			}
			pending[name] = true
			s.Layers[name] = layer
		}
	}
	// Resolve only the final visible selection of each layer at this timestamp.
	for name := range pending {
		layer := s.Layers[name]
		if layer.Mode == "set" {
			preset, err := resolvePresentationPreset(s.WorldID, user, name, layer.PresetID)
			if err != nil {
				return err
			}
			layer.Preset = preset
			s.Layers[name] = layer
		}
	}
	return s.save()
}
