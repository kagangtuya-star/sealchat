package service

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"time"

	"sealchat/model"
	"sealchat/protocol"
)

// The transport must resolve the observer link or public guest channel first.
// Return only the visible layers, never the layers hidden under an override.
func ViewerPresentation(channel *model.ChannelModel) (PresentationScene, error) {
	return viewerLayers(channel, presentationLayers[:])
}

func viewerLayers(channel *model.ChannelModel, names []string) (PresentationScene, error) {
	world := channel.WorldID
	local, err := currentPresentationScene(world, channel.ID)
	if err != nil {
		return PresentationScene{}, err
	}
	shared, err := currentPresentationScene(world, worldSceneKey(world))
	if err != nil {
		return PresentationScene{}, err
	}
	return projectViewerLayers(channel, names, local, shared)
}

func projectViewerLayers(channel *model.ChannelModel, names []string, local, shared PresentationScene) (PresentationScene, error) {
	world := channel.WorldID
	result := PresentationScene{WorldID: world, ChannelID: channel.ID, Layers: make(map[string]presentationLayer),
		Revision: local.Revision + shared.Revision, TransitionMS: max(local.TransitionMS, shared.TransitionMS)}
	defaults := map[string]GlassLayer{"background": GlassBackground, "foreground": GlassForeground, "particles": Particles}
	for _, name := range names {
		layer, found := local.Layers[name]
		if !found {
			layer, found = shared.Layers[name]
		}
		if !found && name != "board" {
			state, err := defaults[name].Resolve(WorldGlassTriggerContext{WorldID: world, ChannelID: channel.ID})
			if err != nil {
				return PresentationScene{}, err
			}
			if state.Preset != nil {
				layer.Mode = "set"
				layer.Preset, err = json.Marshal(state.Preset)
				if err != nil {
					return PresentationScene{}, err
				}
			} else if state.Source == "off" {
				layer.Mode = "off"
			}
		}
		if layer.Mode == "" {
			continue
		}
		layer.Source, layer.PresetID = "live", ""
		if len(layer.Preset) > 0 {
			var err error
			var visible struct {
				ID           string                             `json:"id"`
				Revision     int64                              `json:"revision,omitempty"`
				AttachmentID string                             `json:"attachmentId,omitempty"`
				Settings     json.RawMessage                    `json:"settings,omitempty"`
				Document     *protocol.WorldScreenBoardDocument `json:"document,omitempty"`
			}
			if err := json.Unmarshal(layer.Preset, &visible); err != nil {
				return PresentationScene{}, err
			}
			if visible.Document != nil {
				if err := filterViewerBoard(visible.Document); err != nil {
					return PresentationScene{}, err
				}
			}
			if name == "particles" {
				var settings ParticleSettings
				if err := json.Unmarshal(visible.Settings, &settings); err != nil {
					return PresentationScene{}, err
				}
				settings.Overlays = slices.DeleteFunc(settings.Overlays, func(item ParticleBinding) bool {
					return (item.Enabled != nil && !*item.Enabled) || (item.Opacity != nil && *item.Opacity <= 0)
				})
				visible.Settings, err = json.Marshal(settings)
				if err != nil {
					return PresentationScene{}, err
				}
			}
			layer.Preset, err = json.Marshal(visible)
			if err != nil {
				return PresentationScene{}, err
			}
		}
		result.Layers[name] = layer
	}
	return result, nil
}

func filterViewerBoard(doc *protocol.WorldScreenBoardDocument) error {
	doc.Owners = nil
	doc.Presentation = protocol.WorldScreenBoardPresentation{}
	records, err := worldScreenBoardRecords(*doc)
	if err != nil {
		return err
	}
	// Quickdraw can retain assets after their last image shape is gone.
	var assets []string
	used := make(map[string]bool)
	for id, raw := range records {
		var record screenRecord
		if err := json.Unmarshal(raw, &record); err != nil {
			return err
		}
		if record.TypeName == "asset" {
			assets = append(assets, id)
		} else if record.Type == "image" && record.Props != nil {
			used[record.Props.AssetID] = true
		}
	}
	for _, id := range assets {
		if !used[id] {
			delete(records, id)
		}
	}
	return setWorldScreenBoardRecords(doc, records)
}

func ViewerPresentationAsset(channel *model.ChannelModel, kind, id string) (*model.AttachmentModel, error) {
	if id == "" || (kind != "board" && kind != "particles") {
		return nil, ErrWorldPermission
	}
	scene, err := viewerLayers(channel, []string{kind})
	if err != nil {
		return nil, ErrWorldPermission
	}
	db := model.GetDB()
	switch kind {
	case "board":
		var att model.AttachmentModel
		if scene.hasBoardImage(id) && db.Where("id = ? AND root_id = ? AND root_id_type = ?", id, channel.WorldID, model.ScreenAttachmentRoot).
			Take(&att).Error == nil && model.IsScreenImageType(att.MimeType) {
			return &att, nil
		}
	case "particles":
		var preset struct {
			Settings ParticleSettings `json:"settings"`
		}
		if json.Unmarshal(scene.Layers["particles"].Preset, &preset) != nil {
			return nil, ErrWorldPermission
		}
		for _, item := range preset.Settings.Overlays {
			if item.Media == nil ||
				(item.Media.AttachmentID != id && item.Media.FallbackAttachmentID != id) {
				continue
			}
			var asset model.ParticleAsset
			if db.Where("id = ? AND world_id = ? AND deleting = ?", id, channel.WorldID, false).Take(&asset).Error == nil {
				return &model.AttachmentModel{Size: asset.Size, MimeType: asset.MimeType, StorageType: asset.StorageType, ObjectKey: asset.ObjectKey}, nil
			}
		}
	}
	return nil, ErrWorldPermission
}

type presentationEffectGrant struct {
	world, room, execution, revision, target string
	until                                    time.Time
}

// Called under the scheduler lock. Keep IDs only, not arbitrary HTML or media.
func (room *presentationRoom) recordEffect(key string, event protocol.WorldPresentationPlayback) {
	now := time.Now()
	room.effects = slices.DeleteFunc(room.effects, func(g presentationEffectGrant) bool {
		return !g.until.After(now) || (event.Kind == "stop" && g.world == event.WorldID && g.room == key &&
			(event.TargetID == "" || event.TargetID == g.target))
	})
	if event.Kind == "effect" {
		if len(room.effects) >= 512 {
			room.effects = slices.Delete(room.effects, 0, 1)
		}
		room.effects = append(room.effects, presentationEffectGrant{event.WorldID, key, event.ExecutionID, event.Revision, event.TargetID, now.Add(30 * time.Second)})
	}
}

func viewerGrant(world, key, execution string) (presentationEffectGrant, bool) {
	room := presentationRoomFor(key)
	room.Lock()
	defer room.Unlock()
	for _, grant := range room.effects {
		if grant.execution == execution && grant.world == world && grant.room == key && grant.until.After(time.Now()) {
			return grant, true
		}
	}
	return presentationEffectGrant{}, false
}

type ViewerEffect struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Transform json.RawMessage `json:"transform"`
	Image     json.RawMessage `json:"image,omitempty"`
	Metadata  struct {
		MediaFx json.RawMessage `json:"mediaFx,omitempty"`
	} `json:"metadata"`
	Content struct {
		Effect map[string]json.RawMessage `json:"effect"`
	} `json:"content"`
}

// Only an execution actually broadcast in this audience can resolve a cue.
func ViewerPresentationEffect(channel *model.ChannelModel, execution string) (*ViewerEffect, error) {
	grant, ok := viewerGrant(channel.WorldID, channel.ID, execution)
	if !ok {
		grant, ok = viewerGrant(channel.WorldID, worldSceneKey(channel.WorldID), execution)
	}
	if !ok {
		return nil, ErrWorldPermission
	}
	settings, err := ReadWorldPresentation(channel.WorldID)
	if err != nil || settings.Revision != grant.revision {
		return nil, ErrWorldPermission
	}
	return projectViewerEffect(settings.Config, grant.target)
}

func projectViewerEffect(raw json.RawMessage, target string) (*ViewerEffect, error) {
	var config struct {
		Effects []struct {
			ViewerEffect
			Visible *bool `json:"visible"`
		} `json:"effects"`
	}
	if json.Unmarshal(raw, &config) != nil {
		return nil, ErrWorldPermission
	}
	for _, item := range config.Effects {
		if item.ID != target || (item.Visible != nil && !*item.Visible) {
			continue
		}
		effect := map[string]json.RawMessage{}
		for _, k := range []string{"version", "kind", "durationMs", "fadeOut", "media", "mediaLoopCount", "builtin", "web", "text"} {
			if value := item.Content.Effect[k]; value != nil {
				effect[k] = value
			}
		}
		if string(effect["kind"]) != `"text"` {
			delete(effect, "text")
		}
		switch string(effect["kind"]) {
		case `"text"`:
			delete(effect, "media")
			delete(effect, "mediaLoopCount")
			delete(effect, "builtin")
			delete(effect, "web")
			item.Image, item.Metadata.MediaFx = nil, nil
		case `"web"`:
			delete(effect, "media")
			delete(effect, "mediaLoopCount")
			delete(effect, "builtin")
			item.Image, item.Metadata.MediaFx = nil, nil
		case `"media"`:
			delete(effect, "web")
			// Media-only effects use the transform, not the builtin title.
			var builtin struct {
				Transform json.RawMessage `json:"mediaTransform,omitempty"`
			}
			if json.Unmarshal(effect["builtin"], &builtin) == nil {
				effect["builtin"], _ = json.Marshal(builtin)
			} else {
				delete(effect, "builtin")
			}
		default:
			delete(effect, "web")
		}
		if media := effect["media"]; len(media) != 0 && string(media) != "null" {
			item.Image = nil
		}
		item.Content.Effect = effect
		return &item.ViewerEffect, nil
	}
	return nil, ErrWorldPermission
}

func (v *ViewerEffect) mediaReferences() []textEffectImage {
	var refs []textEffectImage
	if raw := v.Content.Effect["text"]; hasTextEffect(raw) {
		refs, _ = parseTextEffect(raw)
	}
	for _, raw := range []json.RawMessage{v.Content.Effect["media"], v.Image} {
		var ref textEffectImage
		if json.Unmarshal(raw, &ref) == nil {
			refs = append(refs, ref)
		}
	}
	return refs
}

func (v *ViewerEffect) Media(ctx context.Context, world, id string) (*model.AttachmentModel, error) {
	for _, ref := range v.mediaReferences() {
		if id == "" || ref.ResourceID != id {
			continue
		}
		u, err := url.Parse(ref.URL)
		if err != nil || !strings.Contains(u.Path, "/theater/resources/"+id+"/") {
			continue
		}
		variant := ""
		if _, suffix, ok := strings.Cut(u.Path, "/variants/"); ok {
			variant = strings.TrimSuffix(suffix, "/content")
			if variant == "original" {
				variant = ""
			}
		}
		room, err := model.TheaterRoomFindByWorld(world)
		if err != nil || room == nil {
			break
		}
		content, err := resolveTheaterResourceContent(ctx, "observer", world, "", id, variant)
		if err == nil && content.Attachment != nil {
			return content.Attachment, nil
		}
	}
	return nil, ErrWorldPermission
}
