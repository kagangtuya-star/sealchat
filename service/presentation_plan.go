package service

import (
	"slices"
	"strings"
)

var presentationLayers = []string{"background", "foreground", "particles", "board"}

type layerSelection struct {
	Mode     string `json:"mode"`
	PresetID string `json:"presetId,omitempty"`
}

type presentationTemplate struct {
	ID           string                    `json:"id"`
	Name         string                    `json:"name"`
	Enabled      *bool                     `json:"enabled"`
	Layers       map[string]layerSelection `json:"layers"`
	TransitionMS int                       `json:"transitionMs"`
	EntryEffects []struct {
		EffectID string `json:"effectId"`
		DelayMS  int    `json:"delayMs"`
	} `json:"entryEffects"`
}

type presentationSequence struct {
	ID               string `json:"id"`
	Enabled          *bool  `json:"enabled"`
	AllowLiveChanges bool   `json:"allowLiveChanges"`
	LoopCount        int    `json:"loopCount"`
	Steps            []struct {
		SceneID  string `json:"sceneId"`
		Disabled bool   `json:"disabled"`
		Timing   struct {
			Mode    string `json:"mode"`
			DelayMS int    `json:"delayMs"`
		} `json:"timing"`
		Action struct {
			Type    string `json:"type"`
			Payload struct {
				EffectID     string `json:"effectId"`
				Kind         string `json:"kind"`
				Mode         string `json:"mode"`
				TargetID     string `json:"targetId"`
				TransitionMS int    `json:"transitionMs"`
			} `json:"payload"`
		} `json:"action"`
	} `json:"steps"`
}

func validLayerMode(mode string) bool {
	return mode == "set" || mode == "off" || mode == "default"
}

func (idx worldPresentationIndex) validComposition() bool {
	if len(idx.Templates) > 64 || len(idx.Sequences) > 64 {
		return false
	}
	seen := map[string]bool{}
	unique := func(kind, id string) bool {
		key := kind + ":" + id
		if strings.TrimSpace(id) == "" || len(id) > 512 || seen[key] {
			return false
		}
		seen[key] = true
		return true
	}
	for _, e := range idx.Effects {
		if !unique("effect", e.ID) {
			return false
		}
	}
	for _, t := range idx.Templates {
		if !unique("template", t.ID) || strings.TrimSpace(t.Name) == "" || len(t.Name) > 512 ||
			len(t.EntryEffects) > 16 || t.TransitionMS < 0 || t.TransitionMS > 5000 {
			return false
		}
		for k, l := range t.Layers {
			if !slices.Contains(presentationLayers, k) || (l.Mode != "keep" && !validLayerMode(l.Mode)) ||
				len(l.PresetID) > 512 {
				return false
			}
		}
		for _, e := range t.EntryEffects {
			if e.DelayMS < 0 || e.DelayMS > 60000 || len(e.EffectID) > 512 {
				return false
			}
		}
	}
	for _, s := range idx.Sequences {
		if !unique("sequence", s.ID) || len(s.Steps) > 32 || s.LoopCount < 0 || s.LoopCount > 100 {
			return false
		}
		for _, step := range s.Steps {
			p := step.Action.Payload
			if step.Timing.DelayMS < 0 || step.Timing.DelayMS > 60000 || p.TransitionMS < 0 || p.TransitionMS > 5000 {
				return false
			}
			if step.Action.Type != "presentation.apply" {
				continue
			}
			if len(p.TargetID) > 512 || !(slices.Contains(presentationLayers, p.Kind) && validLayerMode(p.Mode) ||
				p.Kind == "template" && (p.Mode == "set" || p.Mode == "default") ||
				p.Kind == "effect" && p.Mode == "stop" || p.Kind == "wait" && p.Mode == "wait") {
				return false
			}
		}
	}
	return true
}

type presentationCue struct {
	at, step, transition   int
	template, effect, stop string
	unsetTemplate          bool
	layers                 map[string]layerSelection
}

type presentationPlan struct {
	cues  []presentationCue
	total int
}

func (idx worldPresentationIndex) hasEffect(id string) bool {
	for _, e := range idx.Effects {
		if e.ID == id && e.Type == "effect" && (e.Visible == nil || *e.Visible) {
			return true
		}
	}
	return false
}

// Compile one immutable, bounded timeline. Simultaneous actions share a scene write.
func (idx worldPresentationIndex) plan(kind, id, mode string, automatic bool) (presentationPlan, error) {
	var plan presentationPlan
	invalid := ErrWorldPresentationInvalid
	if !idx.validComposition() {
		return plan, invalid
	}
	at, group := 0, 0
	writes := map[string]bool{}
	add := func(k, target, m string, transition int) bool {
		cue := presentationCue{at: at, step: plan.total, transition: transition, layers: map[string]layerSelection{}}
		switch k {
		case "effect":
			if !idx.hasEffect(target) {
				return false
			}
			if m == "stop" {
				cue.stop = target
			} else if m == "set" {
				cue.effect = target
			} else {
				return false
			}
		case "template":
			if m == "default" {
				for _, layer := range presentationLayers {
					cue.layers[layer] = layerSelection{Mode: "default"}
				}
				cue.unsetTemplate = true
				break
			}
			if m != "set" {
				return false
			}
			for _, t := range idx.Templates {
				if t.ID != target || (t.Enabled != nil && !*t.Enabled) {
					continue
				}
				cue.template = t.ID
				cue.transition = t.TransitionMS
				for name, l := range t.Layers {
					if l.Mode != "keep" {
						cue.layers[name] = l
					}
				}
				if len(cue.layers) == 0 && len(t.EntryEffects) == 0 {
					return false
				}
				for _, e := range t.EntryEffects {
					if !idx.hasEffect(e.EffectID) {
						return false
					}
					plan.cues = append(plan.cues, presentationCue{at: at + e.DelayMS, effect: e.EffectID})
				}
			}
			if cue.template == "" {
				return false
			}
		case "wait":
			if m != "wait" {
				return false
			}
		default:
			if !slices.Contains(presentationLayers, k) || !validLayerMode(m) {
				return false
			}
			cue.layers[k] = layerSelection{Mode: m, PresetID: target}
		}
		for name, l := range cue.layers {
			if writes[name] || (l.Mode == "set" && l.PresetID == "") {
				return false
			}
			writes[name] = true
		}
		plan.cues = append(plan.cues, cue)
		return len(plan.cues) <= 4096
	}
	if kind != "sequence" {
		if kind == "wait" || (automatic && (kind != "effect" || mode != "set")) || !add(kind, id, mode, 0) {
			return plan, invalid
		}
	} else {
		if mode != "set" {
			return plan, invalid
		}
		for _, s := range idx.Sequences {
			if s.ID != id || (s.Enabled != nil && !*s.Enabled) {
				continue
			}
			for loop := 0; loop < max(s.LoopCount, 1); loop++ {
				for _, step := range s.Steps {
					if step.Disabled || step.SceneID != "" || (step.Action.Type != "effect.play" && step.Action.Type != "presentation.apply") {
						continue
					}
					if step.Timing.Mode != "sync" || plan.total == 0 {
						clear(writes)
						group++
					}
					if step.Timing.Mode == "delay" {
						at += step.Timing.DelayMS
					}
					plan.total++
					p := step.Action.Payload
					if step.Action.Type == "effect.play" {
						if !add("effect", p.EffectID, "set", 0) {
							return plan, invalid
						}
					} else if (automatic && p.Kind != "wait" && !s.AllowLiveChanges) || !add(p.Kind, p.TargetID, p.Mode, p.TransitionMS) {
						return plan, invalid
					}
				}
				clear(writes)
			}
		}
		if group == 0 {
			return plan, invalid
		}
	}
	slices.SortStableFunc(plan.cues, func(a, b presentationCue) int { return a.at - b.at })
	// Bound fan-out even when a loop or several templates have no delays.
	burst, last := 0, 0
	for _, c := range plan.cues {
		if c.at != last {
			burst, last = 0, c.at
		}
		if c.effect != "" || c.stop != "" {
			burst++
			if burst > 128 {
				return presentationPlan{}, invalid
			}
		}
	}
	return plan, nil
}
