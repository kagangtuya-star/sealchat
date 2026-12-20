package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"gorm.io/gorm"

	"sealchat/model"
	"sealchat/protocol"
)

func (s *ResolvedChannelExtensionScope) IsPortraitBinding(key string) bool {
	return s.Scope.Type == "iform" && s.Form != nil && s.Form.TemplateRef == "builtin:theater-character-portrait" &&
		strings.TrimSpace(key) == "theater-character-portrait.settings.v1"
}

type TheaterPortraitView struct {
	Portrait            *protocol.TheaterVisualLayer  `json:"portrait"`
	PortraitDecorations []protocol.TheaterVisualLayer `json:"portraitDecorations"`
}

// The persisted writer, not the viewer or a userId in the document, grants
// access to this one identity. Never return its other variants or chat skin.
func ResolveTheaterPortrait(channelID, writer string, raw json.RawMessage, writing bool) (*TheaterPortraitView, error) {
	var binding struct {
		Version    int    `json:"version"`
		IdentityID string `json:"identityId"`
		VariantID  string `json:"variantId"`
	}
	if json.Unmarshal(raw, &binding) != nil || binding.Version != 1 {
		if writing {
			return nil, errors.New("INVALID_PARAMS: invalid portrait binding")
		}
		return nil, nil
	}
	if binding.IdentityID == "" {
		return nil, nil
	}
	identity, err := model.ChannelIdentityGetByID(binding.IdentityID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if identity == nil || identity.IsHidden || writer == "" || identity.UserID != writer || identity.ChannelID != ResolveChannelResourceID(channelID) {
		if writing {
			return nil, errors.New("PERMISSION_DENIED")
		}
		return nil, nil
	}
	var variant *model.ChannelIdentityVariantModel
	if binding.VariantID != "" {
		variant, err = ChannelIdentityVariantValidateMessageVariant(writer, channelID, identity, binding.VariantID)
		if err != nil {
			if writing {
				return nil, errors.New("INVALID_PARAMS: invalid portrait variant")
			}
			variant = nil
		}
	}
	if writing {
		return nil, nil
	}
	view := &TheaterPortraitView{PortraitDecorations: []protocol.TheaterVisualLayer{}}
	presentation := ResolveChannelIdentityAppearance(identity, variant).TheaterPresentation
	if presentation != nil {
		if err := FillTheaterAppearanceLoopCounts(context.Background(), presentation); err != nil {
			return nil, err
		}
		if presentation.Portrait != nil && presentation.Portrait.Enabled {
			view.Portrait = presentation.Portrait
			for _, layer := range presentation.PortraitDecorations {
				if layer.Enabled {
					view.PortraitDecorations = append(view.PortraitDecorations, layer)
				}
			}
		}
	}
	return view, nil
}
