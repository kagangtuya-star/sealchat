package service

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	"golang.org/x/net/html"

	"sealchat/model"
)

// Catalog and manifests live for one job. Only referenced assets enter a chunk's scope.
type logPDFFontCatalog struct {
	items   []*model.PlatformFontAsset
	unique  map[logPDFFace]string
	loaded  map[string]*logPDFPayloadFont
	styles  logPDFFontRefs
	bundled map[string]bool
	cache   *logPDFFontCache
}

// Only used after the current chunk's ID and manifest checks. Do not hold the
// lock across storage I/O or retain failed reads across render retries.
type logPDFFontCache struct {
	mu    sync.Mutex
	bytes int
	files map[string]logPDFFontFile
}

type logPDFFontFile struct {
	data []byte
	mime string
}

func (c *logPDFFontCache) read(token string, storageType model.StorageType, key, mime string) ([]byte, string, error) {
	if c == nil {
		return readPlatformFontObject(storageType, key, mime)
	}
	c.mu.Lock()
	file, ok := c.files[token]
	c.mu.Unlock()
	if ok {
		return file.data, file.mime, nil
	}
	data, mime, err := readPlatformFontObject(storageType, key, mime)
	if err == nil && len(data) > 0 {
		c.mu.Lock()
		// Retain at most one full font budget per job, across all chunks.
		if _, exists := c.files[token]; !exists && len(data) <= logPDFMaxFontBytes-c.bytes {
			c.files[token] = logPDFFontFile{data, mime}
			c.bytes += len(data)
		}
		c.mu.Unlock()
	}
	return data, mime, err
}

type logPDFFace struct{ family, weight, style string }

var logPDFFontWeight = regexp.MustCompile(`^[1-9]00( [1-9]00)?$`)
var logPDFFamilyName = regexp.MustCompile(`^[\p{L}\p{M}\p{N} ._-]{1,120}$`)

func logPDFFaceKey(item *model.PlatformFontAsset) logPDFFace {
	weight := item.Weight
	if weight == "bold" {
		weight = "700"
	} else if !logPDFFontWeight.MatchString(weight) {
		weight = "400"
	}
	style := item.Style
	if style != "italic" && style != "oblique" {
		style = "normal"
	}
	return logPDFFace{logPDFFamilyKey(item.Family), weight, style}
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

// Keep in sync with localizedFamilies in logFontPlan.ts. The upload form also
// uses the filename stem when the administrator leaves the family blank.
var logPDFLocalizedFamilies = map[string]string{
	"楷体": "kaiti", "simkai": "kaiti",
	"仿宋": "fangsong", "simfang": "fangsong",
	"黑体": "simhei", "宋体": "simsun", "新宋体": "nsimsun",
	"微软雅黑": "microsoft yahei", "msyh": "microsoft yahei",
}

// Match the renderer's concrete family names, never CSS generics or internal aliases.
func logPDFFamilyKey(value string) string {
	name := strings.TrimSpace(value)
	if len(name) >= 2 && (name[0] == '"' || name[0] == '\'') && name[len(name)-1] == name[0] {
		name = name[1 : len(name)-1]
	}
	key := strings.ToLower(name)
	if !logPDFFamilyName.MatchString(name) || strings.HasPrefix(key, "sc-log-platform-") || strings.HasPrefix(key, "__logasset_") {
		return ""
	}
	if name == "FangSong" {
		return key
	}
	if family := logPDFLocalizedFamilies[key]; family != "" {
		return family
	}
	switch key {
	case "serif", "sans-serif", "monospace", "cursive", "fantasy", "system-ui", "emoji", "math", "fangsong",
		"ui-serif", "ui-sans-serif", "ui-monospace", "ui-rounded", "inherit", "initial", "unset", "revert", "revert-layer":
		return ""
	}
	return key
}

func (r logPDFFontRefs) stack(value string) {
	for part := range strings.SplitSeq(value, ",") {
		if key := logPDFFamilyKey(part); key != "" {
			r.families[key] = true
		}
	}
}

// Page presets mirror SYSTEM_FONTS in logRenderer.ts. Parse the validated style
// once per job, following only variables used by font declarations.
func newLogPDFFontCatalog(draft *LogDraft, style *LogStylePackage) logPDFFontCatalog {
	c := logPDFFontCatalog{
		styles:  logPDFFontRefs{families: map[string]bool{}},
		bundled: map[string]bool{},
		cache:   &logPDFFontCache{files: map[string]logPDFFontFile{}},
	}
	if !draft.Page.UnifyPlatformFont {
		switch draft.Page.FontFamily {
		case "serif":
			c.styles.stack("Songti SC,STSong,SimSun,Noto Serif CJK SC,Source Han Serif SC")
		case "monospace":
			c.styles.stack("SFMono-Regular,Consolas,Liberation Mono")
		default:
			c.styles.stack("PingFang SC,Hiragino Sans GB,Microsoft YaHei,Noto Sans CJK SC,Source Han Sans SC")
		}
	}
	if style == nil {
		return c
	}
	vars := map[string][]string{}
	for name, token := range style.Tokens {
		if override, ok := draft.ThemeTokens[name]; ok {
			token = override
		}
		if s, ok := token.(string); ok {
			vars["--log-"+name] = []string{s}
		}
	}
	var stacks []string
	p := css.NewParser(parse.NewInputString(style.CSS), false)
	inFace := false
	for {
		g, _, data := p.Next()
		if g == css.ErrorGrammar {
			break
		}
		name := string(data)
		switch g {
		case css.BeginAtRuleGrammar:
			inFace = strings.EqualFold(name, "@font-face")
		case css.EndAtRuleGrammar:
			inFace = false
		case css.CustomPropertyGrammar:
			for _, token := range p.Values() {
				vars[name] = append(vars[name], string(token.Data))
			}
		case css.DeclarationGrammar:
			if name != "font-family" && name != "font" {
				continue
			}
			var value strings.Builder
			for _, token := range p.Values() {
				if string(token.Data) == "!" {
					break
				}
				value.Write(token.Data)
			}
			if inFace {
				c.bundled[logPDFFamilyKey(value.String())] = true
			} else if !draft.Page.UnifyPlatformFont {
				stacks = append(stacks, value.String())
			}
		}
	}
	for len(stacks) > 0 {
		stack := stacks[0]
		stacks = stacks[1:]
		lexer := css.NewLexer(parse.NewInputString(stack))
		var family []string
		for {
			tt, data := lexer.Next()
			switch tt {
			case css.CustomPropertyNameToken:
				key := string(data)
				stacks = append(stacks, vars[key]...)
				delete(vars, key) // Also terminates cycles between custom properties.
			case css.StringToken, css.IdentToken:
				family = append(family, string(data))
			case css.WhitespaceToken, css.CommentToken:
			default:
				if tt == css.CommaToken || tt == css.ErrorToken || tt == css.RightParenthesisToken {
					c.styles.stack(strings.Join(family, " "))
				}
				family = nil
			}
			if tt == css.ErrorToken {
				break
			}
		}
	}
	return c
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
				r.stack(value)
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
	scope.fontCache = c.cache
	refs := logPDFBodyFontRefs(payload.Parts, scope, overrides, elements)
	if len(refs.ids)+len(refs.families)+len(c.styles.families) == 0 {
		return nil
	}
	if c.unique == nil {
		items, err := PlatformFontListPublic()
		if err != nil {
			return err
		}
		c.items, c.unique, c.loaded = items, map[logPDFFace]string{}, map[string]*logPDFPayloadFont{}
		for _, item := range items {
			key := logPDFFaceKey(item)
			if _, found := c.unique[key]; found {
				c.unique[key] = ""
			} else {
				c.unique[key] = item.ID
			}
		}
	}
	scope.BodyFonts = map[string]*logPDFPayloadFont{}
	for _, item := range c.items {
		name := strings.TrimSpace(item.Family)
		// Uniqueness must be determined before filtering to this chunk's explicit IDs.
		key := logPDFFaceKey(item)
		if c.unique[key] != item.ID || c.bundled[key.family] || !(refs.families[key.family] || c.styles.families[key.family]) {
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
