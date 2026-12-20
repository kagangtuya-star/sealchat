package service

import (
	"context"
	"encoding/json"
	"time"

	"sealchat/model"
	"sealchat/protocol"
)

// Missing source metadata is optional: an unavailable original must not prevent
// an otherwise ready appearance from being displayed.
func loadTheaterAppearanceLoopCount(ctx context.Context, asset *model.TheaterAppearanceAssetModel) error {
	if asset.Status != "ready" || asset.Kind != "animated_image" || asset.LoopCount != nil {
		return nil
	}
	if asset.SourceMimeType != "image/apng" && asset.SourceMimeType != "image/gif" && asset.SourceMimeType != "image/webp" {
		return nil
	}
	var source model.AttachmentModel
	if err := model.GetDB().Where("id = ?", asset.SourceAttachmentID).Limit(1).Find(&source).Error; err != nil {
		return err
	}
	if source.ID == "" {
		return nil
	}
	path, cleanup, err := resolveTheaterAttachmentPath(ctx, &source)
	if err != nil {
		return err
	}
	defer cleanup()
	metadata, err := probeAnimatedImage(path, asset.SourceMimeType)
	if err != nil {
		return err
	}
	if metadata.LoopCount == nil {
		return nil
	}
	// This is a read-through metadata cache, not a rewrite of saved appearances.
	if err := model.GetDB().Model(asset).Where("loop_count IS NULL").UpdateColumn("loop_count", metadata.LoopCount).Error; err != nil {
		return err
	}
	asset.LoopCount = metadata.LoopCount
	return nil
}

// FillTheaterAppearanceLoopCounts enriches legacy references in a response only.
// Lookups are batched, and existing counts (including explicit zero) are retained.
func FillTheaterAppearanceLoopCounts(ctx context.Context, presentations ...*protocol.TheaterPresentation) error {
	refs := map[string][]*protocol.TheaterMediaRef{}
	collect := func(layer *protocol.TheaterVisualLayer) {
		if layer != nil && layer.Media.Kind == protocol.TheaterMediaKindAnimatedImage && layer.Media.LoopCount == nil {
			refs[layer.Media.AssetID] = append(refs[layer.Media.AssetID], &layer.Media)
		}
	}
	for _, presentation := range presentations {
		if presentation == nil {
			continue
		}
		collect(presentation.Portrait)
		for index := range presentation.PortraitDecorations {
			collect(&presentation.PortraitDecorations[index])
		}
		collect(presentation.Dialogue.Frame)
	}
	if len(refs) == 0 {
		return nil
	}
	// Original attachments may live remotely; bound optional recovery per request.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ids := make([]string, 0, len(refs))
	for id := range refs {
		ids = append(ids, id)
	}
	var assets []model.TheaterAppearanceAssetModel
	if err := model.GetDB().Where("id IN ? AND status = ? AND deleted_at IS NULL", ids, "ready").Find(&assets).Error; err != nil {
		return err
	}
	for index := range assets {
		asset := &assets[index]
		if asset.LoopCount == nil && ctx.Err() != nil {
			continue
		}
		if err := loadTheaterAppearanceLoopCount(ctx, asset); err != nil {
			// Old originals may have been removed or become inaccessible. Keep the
			// legacy playback default instead of failing the entire character list.
			continue
		}
		for _, ref := range refs[asset.ID] {
			if theaterMediaRefMatchesAsset(*ref, *asset) {
				ref.LoopCount = asset.LoopCount
			}
		}
	}
	return nil
}

// FillTheaterVariantLoopCounts preserves patch null/omission and unrelated
// appearance fields; only the response model's JSON is enriched, never stored.
func FillTheaterVariantLoopCounts(ctx context.Context, variants ...*model.ChannelIdentityVariantModel) error {
	type entry struct {
		variant *model.ChannelIdentityVariantModel
		patch   *protocol.TheaterPresentationPatch
	}
	var entries []entry
	var presentations []*protocol.TheaterPresentation
	for _, variant := range variants {
		patch, _ := variantTheaterPresentationPatch(variant)
		if patch == nil {
			continue
		}
		presentation := &protocol.TheaterPresentation{Portrait: patch.Portrait.Value}
		if patch.PortraitDecorations.Value != nil {
			presentation.PortraitDecorations = *patch.PortraitDecorations.Value
		}
		if patch.Dialogue.Value != nil {
			presentation.Dialogue = *patch.Dialogue.Value
		}
		entries = append(entries, entry{variant, patch})
		presentations = append(presentations, presentation)
	}
	if err := FillTheaterAppearanceLoopCounts(ctx, presentations...); err != nil {
		return err
	}
	for _, entry := range entries {
		var appearance map[string]json.RawMessage
		if err := json.Unmarshal([]byte(entry.variant.AppearanceJSON), &appearance); err != nil {
			return err
		}
		patch, err := json.Marshal(entry.patch)
		if err != nil {
			return err
		}
		appearance["theaterPresentation"] = patch
		raw, err := json.Marshal(appearance)
		if err != nil {
			return err
		}
		entry.variant.AppearanceJSON = string(raw)
	}
	return nil
}
