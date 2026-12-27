package service

import (
	"encoding/json"
	"strings"

	"golang.org/x/net/html"

	"sealchat/model"
)

// Catalog and manifests live for one job. Only referenced assets enter a chunk's scope.
type logPDFFontCatalog struct {
	items  []*model.PlatformFontAsset
	unique map[string]string
	loaded map[string]*logPDFPayloadFont
}

type logPDFFontRefs struct {
	ids, families map[string]bool
}

func (r logPDFFontRefs) document(content string) {
	if !strings.HasPrefix(strings.TrimSpace(content), "{") || !strings.Contains(content, `"marks"`) ||
		(!strings.Contains(content, "font") && !strings.Contains(content, "Font")) {
		return
	}
	var root tiptapNode
	if json.Unmarshal([]byte(content), &root) != nil || root.Type != "doc" {
		return
	}
	doc := AgentRichDocument{Type: "document", Blocks: richBlocksFromTipTap(&root, false, true)}
	r.body(renderLogRichDocumentHTML(doc, false))
}

// Match singleFontFamily in the client: no fallback stacks or generic CSS families.
func logPDFSingleFamily(value string) string {
	name := strings.TrimSpace(value)
	if len(name) >= 2 && (name[0] == '"' || name[0] == '\'') && name[len(name)-1] == name[0] {
		name = name[1 : len(name)-1]
	}
	if strings.ContainsAny(name, `,"'`) {
		return ""
	}
	if name == "FangSong" {
		return name
	}
	switch strings.ToLower(name) {
	case "serif", "sans-serif", "monospace", "cursive", "fantasy", "system-ui", "emoji", "math", "fangsong",
		"ui-serif", "ui-sans-serif", "ui-monospace", "ui-rounded":
		return ""
	}
	return name
}

// Only inspect server-rendered static marks, never HTML supplied as raw message text.
func (r logPDFFontRefs) body(body string) {
	if !strings.Contains(body, "font") {
		return
	}
	z := html.NewTokenizer(strings.NewReader(body))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return
		case html.StartTagToken:
			tag := z.Token()
			if tag.Data != "span" && tag.Data != "mark" && tag.Data != "ruby" {
				continue
			}
			var style string
			explicit := map[string]bool{}
			for _, attr := range tag.Attr {
				switch attr.Key {
				case "data-platform-font-id", "data-ruby-base-font-asset-id", "data-ruby-rt-font-asset-id":
					r.ids[attr.Val] = true
					explicit[attr.Key] = true
				case "style":
					style = attr.Val
				}
			}
			for decl := range strings.SplitSeq(style, ";") {
				key, value, _ := strings.Cut(decl, ":")
				key = strings.TrimSpace(key)
				// Ruby's common, base and reading fonts override names independently.
				attr := "data-platform-font-id"
				if tag.Data == "ruby" {
					switch key {
					case "--ruby-font-family":
					case "--ruby-base-font-family":
						attr = "data-ruby-base-font-asset-id"
					case "--ruby-rt-font-family":
						attr = "data-ruby-rt-font-asset-id"
					default:
						continue
					}
				} else if key != "font-family" {
					continue
				}
				if explicit[attr] {
					continue
				}
				if name := logPDFSingleFamily(value); name != "" {
					r.families[name] = true
				}
			}
		}
	}
}

func logPDFBodyFontRefs(parts []logPDFPayloadPart, scope *logPDFAssetScope, overrides map[string]string, elements []LogElement) logPDFFontRefs {
	refs := logPDFFontRefs{map[string]bool{}, map[string]bool{}}
	for _, part := range parts {
		for _, it := range part.Messages {
			if p := it.Presentation; p != nil && p.Embed != nil {
				refs.body(p.Embed.BodyHTML)
			} else if p != nil && p.Content != nil {
				refs.document(*p.Content)
			} else if content, ok := overrides[it.Message.ID]; ok {
				refs.document(content)
			} else {
				refs.document(it.Message.Content)
			}
		}
		for _, e := range elements {
			a := e.Anchor
			if a.SectionID == part.SectionID && (a.Kind == "sectionStart" && part.Slice == 0 ||
				a.Kind == "sectionEnd" && part.Slice == part.SliceCount-1 ||
				a.Kind == "message" && scope.SectionMessages[part.SectionID][a.MessageID]) {
				body, _ := e.Content["body"].(string)
				refs.document(body)
			}
		}
	}
	return refs
}

func (c *logPDFFontCatalog) bind(payload *logPDFPayload, scope *logPDFAssetScope, overrides map[string]string, elements []LogElement) error {
	refs := logPDFBodyFontRefs(payload.Parts, scope, overrides, elements)
	if len(refs.ids)+len(refs.families) == 0 {
		return nil
	}
	if c.unique == nil {
		items, err := PlatformFontListPublic()
		if err != nil {
			return err
		}
		c.items, c.unique, c.loaded = items, map[string]string{}, map[string]*logPDFPayloadFont{}
		for _, item := range items {
			name := strings.TrimSpace(item.Family)
			if _, found := c.unique[name]; found {
				c.unique[name] = ""
			} else {
				c.unique[name] = item.ID
			}
		}
	}
	scope.BodyFonts = map[string]*logPDFPayloadFont{}
	for _, item := range c.items {
		name := strings.TrimSpace(item.Family)
		// Uniqueness must be determined before filtering to this chunk's explicit IDs.
		if c.unique[name] != item.ID || !refs.families[name] {
			name = ""
		}
		if !refs.ids[item.ID] && name == "" {
			continue
		}
		var manifest *PlatformFontSubsetManifestData
		if item.ID != scope.FontID {
			font := c.loaded[item.ID]
			if font == nil {
				font = logPDFFontFromAsset(item)
				c.loaded[item.ID] = font
			}
			scope.BodyFonts[item.ID] = font
			manifest = font.Manifest
		} else if name == "" {
			continue // The page font already supplies this explicit ID and manifest.
		}
		// Keep storage keys on the server. Blank family means explicit ID only.
		meta := &model.PlatformFontAsset{Family: name, Weight: item.Weight, Style: item.Style,
			DeliveryMode: item.DeliveryMode, SourceFileName: item.SourceFileName, SourceMimeType: item.SourceMimeType}
		meta.ID = item.ID
		payload.BodyFonts = append(payload.BodyFonts, &logPDFPayloadFont{ID: item.ID, Meta: meta, Manifest: manifest})
	}
	return nil
}
