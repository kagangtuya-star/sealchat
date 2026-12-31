package service

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

const (
	textEffectDocMaxBytes = 128 << 10
	textEffectMaxDepth    = 64
	textEffectMaxImages   = 16
)

var (
	theaterResourceURLPattern = regexp.MustCompile(`/theater/resources/([A-Za-z0-9_-]{1,128})(?:/|$)`)
	urlSchemePattern          = regexp.MustCompile(`(?i)^\s*([a-z][a-z0-9+.-]*):`)
)

type textEffectImage struct {
	ResourceID string `json:"resourceId"`
	URL        string `json:"url"`
}

type textEffectNode struct {
	Type  string `json:"type"`
	Attrs struct {
		Src       any `json:"src"`
		TextType  any `json:"textType"`
		TextValue any `json:"textValue"`
	} `json:"attrs"`
	Content []*textEffectNode `json:"content"`
}

// textEffect holds the parts of the client's text config that matter for storage and access.
// Everything visual is normalized by every client that reads it, like the other effect kinds.
type textEffect struct {
	Version          int               `json:"version"`
	Doc              json.RawMessage   `json:"doc"`
	Images           []textEffectImage `json:"images"`
	CustomTemplateID *string           `json:"customTemplateId"`
	Backdrop         struct {
		Image *textEffectImage `json:"image"`
	} `json:"backdrop"`
	Companion *struct {
		Effect struct {
			EffectID string          `json:"effectId"`
			Media    json.RawMessage `json:"media"`
		} `json:"effect"`
	} `json:"companion"`
}

func hasTextEffect(raw json.RawMessage) bool { return len(raw) != 0 && string(raw) != "null" }

func safeTextEffectImageURL(url string) bool {
	if url == "" || len(url) > 8192 {
		return false
	}
	scheme := urlSchemePattern.FindStringSubmatch(url)
	return scheme == nil || slices.Contains([]string{"http", "https", "id"}, strings.ToLower(scheme[1]))
}

// parseTextEffect returns the images the document and backdrop really show; the stored
// resource list is only trusted when the document backs it up.
func parseTextEffect(raw json.RawMessage) ([]textEffectImage, bool) {
	return parseTextEffectImages(raw, false)
}

func parseTextEffectImages(raw json.RawMessage, stage bool) ([]textEffectImage, bool) {
	var text textEffect
	if json.Unmarshal(raw, &text) != nil || text.Version != 1 || len(text.Doc) > textEffectDocMaxBytes || len(text.Images) > textEffectMaxImages {
		return nil, false
	}
	// Only a reference is stored; the runtime resolver decides whether it may be used.
	if text.CustomTemplateID != nil && !textEffectTemplateIDPattern.MatchString(*text.CustomTemplateID) {
		return nil, false
	}
	var doc textEffectNode
	if json.Unmarshal(text.Doc, &doc) != nil || doc.Type != "doc" {
		return nil, false
	}
	shown := map[string]bool{}
	var walk func(node *textEffectNode, depth int) bool
	walk = func(node *textEffectNode, depth int) bool {
		if node == nil || node.Type == "" || depth > textEffectMaxDepth {
			return false
		}
		var source any
		if node.Type == "image" {
			source = node.Attrs.Src
		} else if node.Attrs.TextType == "image" {
			source = node.Attrs.TextValue
		}
		if url, _ := source.(string); url != "" {
			if !safeTextEffectImageURL(url) || (stage && !theaterResourceURLPattern.MatchString(url)) {
				return false
			}
			shown[url] = true
		}
		for _, child := range node.Content {
			if !walk(child, depth+1) {
				return false
			}
		}
		return true
	}
	if !walk(&doc, 0) || len(shown) > textEffectMaxImages {
		return nil, false
	}
	images := make([]textEffectImage, 0, len(text.Images)+1)
	listed := map[string]bool{}
	for _, image := range text.Images {
		if match := theaterResourceURLPattern.FindStringSubmatch(image.URL); !shown[image.URL] || match == nil || match[1] != image.ResourceID {
			return nil, false
		}
		listed[image.URL] = true
		images = append(images, image)
	}
	// An unlisted resource would not count as referenced and could be cleaned up.
	for url := range shown {
		if theaterResourceURLPattern.MatchString(url) && !listed[url] {
			return nil, false
		}
	}
	if image := text.Backdrop.Image; image != nil {
		if match := theaterResourceURLPattern.FindStringSubmatch(image.URL); stage && (match == nil || match[1] != image.ResourceID) {
			return nil, false
		}
		if !safeTextEffectImageURL(image.URL) {
			return nil, false
		}
		images = append(images, *image)
	}
	if companion := text.Companion; companion != nil {
		effect := companion.Effect
		if effect.EffectID == "" || len(effect.EffectID) > 128 || effect.EffectID == "custom.media" || hasTextEffect(effect.Media) {
			return nil, false
		}
	}
	return images, true
}
