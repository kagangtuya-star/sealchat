package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"math"
)

// Web presentation values shared by channel iForms, app manifests, workbench
// panels and theater iframes. Keep in sync with
// ui/src/features/web-presentation/webPresentation.ts.
const (
	WebPresentationMaxBleedPercent = 100

	WebPresentationDefault     = "default"
	WebPresentationTransparent = "transparent"
	WebPresentationMinimal     = "minimal"
	WebPresentationFrameless   = "frameless"
	WebPresentationInteractive = "interactive"
	WebPresentationDisplay     = "display"
)

// WebPresentation is sparse: an empty field means "not configured", so a lower
// layer (author recommendation or built-in default) decides. BleedPercent is a
// pointer because an explicit 0 must be able to override a recommendation.
type WebPresentation struct {
	Background   string   `json:"background,omitempty"`
	Chrome       string   `json:"chrome,omitempty"`
	BleedPercent *float64 `json:"bleedPercent,omitempty"`
	Interaction  string   `json:"interaction,omitempty"`
}

func webPresentationOneOf(value string, allowed ...string) bool {
	for _, item := range allowed {
		if value == item {
			return true
		}
	}
	return false
}

func (p WebPresentation) IsZero() bool {
	return p.Background == "" && p.Chrome == "" && p.BleedPercent == nil && p.Interaction == ""
}

// Validate rejects explicit writes with unknown values or out-of-range bleed.
func (p WebPresentation) Validate() error {
	if p.Background != "" && !webPresentationOneOf(p.Background, WebPresentationDefault, WebPresentationTransparent) {
		return errors.New("网页呈现 background 只能是 default 或 transparent")
	}
	if p.Chrome != "" && !webPresentationOneOf(p.Chrome, WebPresentationDefault, WebPresentationMinimal, WebPresentationFrameless) {
		return errors.New("网页呈现 chrome 只能是 default、minimal 或 frameless")
	}
	if p.Interaction != "" && !webPresentationOneOf(p.Interaction, WebPresentationInteractive, WebPresentationDisplay) {
		return errors.New("网页呈现 interaction 只能是 interactive 或 display")
	}
	if p.BleedPercent != nil && (math.IsNaN(*p.BleedPercent) || *p.BleedPercent < 0 || *p.BleedPercent > WebPresentationMaxBleedPercent) {
		return errors.New("网页呈现 bleedPercent 范围 0-100")
	}
	return nil
}

// Normalized drops values this version does not understand, so stored data
// from other versions never breaks reads.
func (p WebPresentation) Normalized() WebPresentation {
	if !webPresentationOneOf(p.Background, WebPresentationDefault, WebPresentationTransparent) {
		p.Background = ""
	}
	if !webPresentationOneOf(p.Chrome, WebPresentationDefault, WebPresentationMinimal, WebPresentationFrameless) {
		p.Chrome = ""
	}
	if !webPresentationOneOf(p.Interaction, WebPresentationInteractive, WebPresentationDisplay) {
		p.Interaction = ""
	}
	if p.BleedPercent != nil {
		if math.IsNaN(*p.BleedPercent) {
			p.BleedPercent = nil
		} else {
			value := math.Round(math.Min(WebPresentationMaxBleedPercent, math.Max(0, *p.BleedPercent))*100) / 100
			p.BleedPercent = &value
		}
	}
	return p
}

// Merge overlays the configured fields of override on p.
func (p WebPresentation) Merge(override WebPresentation) WebPresentation {
	if override.Background != "" {
		p.Background = override.Background
	}
	if override.Chrome != "" {
		p.Chrome = override.Chrome
	}
	if override.BleedPercent != nil {
		p.BleedPercent = override.BleedPercent
	}
	if override.Interaction != "" {
		p.Interaction = override.Interaction
	}
	return p
}

// ChannelIFormPresentation is the shared presentation of one channel iForm.
// Panel overrides single fields for fixed panels; other hosts use the base.
type ChannelIFormPresentation struct {
	WebPresentation
	Panel *WebPresentation `json:"panel,omitempty"`
}

func (p ChannelIFormPresentation) IsZero() bool {
	return p.WebPresentation.IsZero() && (p.Panel == nil || p.Panel.IsZero())
}

func (p ChannelIFormPresentation) Validate() error {
	if err := p.WebPresentation.Validate(); err != nil {
		return err
	}
	if p.Panel != nil {
		return p.Panel.Validate()
	}
	return nil
}

func (p ChannelIFormPresentation) Normalized() ChannelIFormPresentation {
	p.WebPresentation = p.WebPresentation.Normalized()
	if p.Panel != nil {
		panel := p.Panel.Normalized()
		p.Panel = &panel
		if panel.IsZero() {
			p.Panel = nil
		}
	}
	return p
}

func (p ChannelIFormPresentation) Merge(override ChannelIFormPresentation) ChannelIFormPresentation {
	p.WebPresentation = p.WebPresentation.Merge(override.WebPresentation)
	if override.Panel != nil {
		panel := WebPresentation{}
		if p.Panel != nil {
			panel = *p.Panel
		}
		panel = panel.Merge(*override.Panel)
		p.Panel = &panel
	}
	return p
}

func (p ChannelIFormPresentation) Value() (driver.Value, error) {
	data, err := json.Marshal(p.Normalized())
	if err != nil {
		return nil, err
	}
	return string(data), nil
}

func (p *ChannelIFormPresentation) Scan(value interface{}) error {
	*p = ChannelIFormPresentation{}
	var data []byte
	switch v := value.(type) {
	case nil:
		return nil
	case []byte:
		data = v
	case string:
		data = []byte(v)
	default:
		return errors.New("unsupported iForm presentation type")
	}
	if len(data) == 0 {
		return nil
	}
	var decoded ChannelIFormPresentation
	if err := json.Unmarshal(data, &decoded); err != nil {
		// Presentation is cosmetic; damaged data falls back to the defaults
		// instead of hiding the whole iForm list.
		return nil
	}
	*p = decoded.Normalized()
	return nil
}
