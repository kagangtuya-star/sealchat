package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"path"
	"strings"

	xhtml "golang.org/x/net/html"

	"sealchat/model"
)

const embedRuntimeHTMLMax = 8 << 20

// EmbedRuntimeSandboxCSP isolates managed app documents even when opened
// directly: scripts run in an opaque origin without SealChat cookies/storage.
const EmbedRuntimeSandboxCSP = "sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads allow-pointer-lock"

// EmbedRuntimeOptions are SealChat-controlled URLs; none come from the package.
type EmbedRuntimeOptions struct {
	PackageHash string // selects manifest metadata when multiple packages share a tree
	RuntimeBase string // managed document directory, ends with "/frontend/"
	GatewayBase string // SealChat asset gateway for the same tree
	LibraryBase string // SealChat builtin library route prefix
	SDKURL      string // public ESM SDK
}

type EmbedRuntimeBootstrap struct {
	PublicHash   string            `json:"publicHash"`
	AppID        string            `json:"appId"`
	Version      string            `json:"version,omitempty"`
	ResourceBase string            `json:"resourceBase"`
	RuntimeBase  string            `json:"runtimeBase"`
	CDN          bool              `json:"cdn"`
	SDKURL       string            `json:"sdkUrl"`
	Builtins     map[string]string `json:"builtins,omitempty"`
}

var embedResourceAttributes = map[string][]string{
	"script": {"src"}, "img": {"src"}, "source": {"src"}, "video": {"src", "poster"},
	"audio": {"src"}, "track": {"src"}, "input": {"src"}, "link": {"href"},
}

var embedLinkResourceRels = map[string]bool{"stylesheet": true, "modulepreload": true, "preload": true, "prefetch": true, "icon": true, "manifest": true}

// BuildEmbedRuntimeHTML returns the managed entry document for one indexed
// HTML file. It keeps the app's DOM/script order, inserts SealChat bootstrap
// first in <head>, drops author <base>/CSP/refresh meta, and points recognised
// resource attributes at the selected resource base. JS is never rewritten.
func BuildEmbedRuntimeHTML(ctx context.Context, publicHash, relative string, options EmbedRuntimeOptions) ([]byte, error) {
	var pkg *model.EmbedPackageModel
	var err error
	if options.PackageHash == "" {
		pkg, err = model.EmbedPackageGetByPublicHash(publicHash)
	} else {
		pkg, err = model.EmbedPackageGetByHash(options.PackageHash)
	}
	if err != nil {
		return nil, err
	}
	if pkg == nil || pkg.PublicHash != publicHash {
		return nil, ErrEmbedAssetNotFound
	}
	index := EmbedPackagePublicFiles(pkg)
	if _, ok := index[relative]; !ok || !strings.HasPrefix(EmbedAssetMIMEType(relative), "text/html") {
		return nil, ErrEmbedAssetNotFound
	}
	source, _, err := readEmbedPublicFileBytes(ctx, publicHash, relative, embedRuntimeHTMLMax)
	if err != nil {
		return nil, err
	}
	manifest, _ := EmbedPackageManifest(pkg)
	resourceBase, cdn := EmbedResourceBase(pkg, options.GatewayBase)
	bootstrap := EmbedRuntimeBootstrap{
		PublicHash: pkg.PublicHash, AppID: pkg.AppID, Version: pkg.Version,
		ResourceBase: resourceBase, RuntimeBase: options.RuntimeBase, CDN: cdn, SDKURL: options.SDKURL,
		Builtins: manifest.Builtins,
	}
	return rewriteEmbedRuntimeHTML(source, relative, index, bootstrap, options)
}

func embedBootstrapMarkup(bootstrap EmbedRuntimeBootstrap, options EmbedRuntimeOptions) string {
	var builder strings.Builder
	if version := bootstrap.Builtins[ChannelAppThreeBuiltinKey]; version != "" {
		three := options.LibraryBase + "three/" + version + "/three.module.js"
		imports, _ := json.Marshal(map[string]any{"imports": map[string]string{"sealchat:three": three, "three": three}})
		builder.WriteString(`<script type="importmap">` + escapeInlineScriptJSON(imports) + `</script>`)
	}
	data, _ := json.Marshal(bootstrap)
	builder.WriteString(`<script>window.__SEALCHAT_APP__=Object.freeze(` + escapeInlineScriptJSON(data) + `);window.__SEALCHAT_EMBED_CONFIG__={sdkUrl:window.__SEALCHAT_APP__.sdkUrl};</script>`)
	return builder.String()
}

func escapeInlineScriptJSON(data []byte) string {
	text := string(data)
	text = strings.ReplaceAll(text, "<", `\u003c`)
	text = strings.ReplaceAll(text, ">", `\u003e`)
	text = strings.ReplaceAll(text, "&", `\u0026`)
	text = strings.ReplaceAll(text, "\u2028", `\u2028`)
	return strings.ReplaceAll(text, "\u2029", `\u2029`)
}

func rewriteEmbedRuntimeHTML(source []byte, relative string, index map[string]EmbedPackageFile, bootstrap EmbedRuntimeBootstrap, options EmbedRuntimeOptions) ([]byte, error) {
	tokenizer := xhtml.NewTokenizer(bytes.NewReader(source))
	var output bytes.Buffer
	injected := false
	inject := func() {
		if !injected {
			output.WriteString(embedBootstrapMarkup(bootstrap, options))
			injected = true
		}
	}
	directory := path.Dir(relative)
	for {
		kind := tokenizer.Next()
		if kind == xhtml.ErrorToken {
			if errors.Is(tokenizer.Err(), io.EOF) {
				break
			}
			return nil, tokenizer.Err()
		}
		raw := append([]byte(nil), tokenizer.Raw()...)
		switch kind {
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			token := tokenizer.Token()
			name := token.Data
			if name == "base" {
				continue
			}
			if name == "meta" && blockedEmbedMeta(token) {
				continue
			}
			if !injected && name != "html" && name != "head" {
				inject()
			}
			if rewritten, changed := rewriteEmbedResourceTag(token, kind == xhtml.SelfClosingTagToken, directory, index, bootstrap.ResourceBase); changed {
				output.WriteString(rewritten)
			} else {
				output.Write(raw)
			}
			if name == "head" {
				inject()
			}
		case xhtml.EndTagToken:
			name, _ := tokenizer.TagName()
			if !injected && (string(name) == "head" || string(name) == "html" || string(name) == "body") {
				inject()
			}
			output.Write(raw)
		case xhtml.TextToken:
			if !injected && strings.TrimSpace(string(raw)) != "" {
				inject()
			}
			output.Write(raw)
		default:
			output.Write(raw)
		}
	}
	inject()
	return output.Bytes(), nil
}

func blockedEmbedMeta(token xhtml.Token) bool {
	for _, attr := range token.Attr {
		if strings.EqualFold(attr.Key, "http-equiv") {
			switch strings.ToLower(strings.TrimSpace(attr.Val)) {
			case "refresh", "content-security-policy", "content-security-policy-report-only", "set-cookie":
				return true
			}
		}
	}
	return false
}

func rewriteEmbedResourceTag(token xhtml.Token, selfClosing bool, directory string, index map[string]EmbedPackageFile, resourceBase string) (string, bool) {
	attributes, ok := embedResourceAttributes[token.Data]
	if !ok || resourceBase == "" {
		return "", false
	}
	if token.Data == "link" {
		resource := false
		for _, attr := range token.Attr {
			if strings.EqualFold(attr.Key, "rel") {
				for _, rel := range strings.Fields(strings.ToLower(attr.Val)) {
					resource = resource || embedLinkResourceRels[rel]
				}
			}
		}
		if !resource {
			return "", false
		}
	}
	changed := false
	for i, attr := range token.Attr {
		for _, name := range attributes {
			if !strings.EqualFold(attr.Key, name) {
				continue
			}
			if resolved, ok := resolveEmbedResourceURL(attr.Val, directory, index, resourceBase); ok {
				token.Attr[i].Val = resolved
				changed = true
			}
		}
	}
	if !changed {
		return "", false
	}
	var builder strings.Builder
	builder.WriteString("<" + token.Data)
	for _, attr := range token.Attr {
		builder.WriteString(" " + attr.Key)
		builder.WriteString(`="` + html.EscapeString(attr.Val) + `"`)
	}
	if selfClosing {
		builder.WriteString(" /")
	}
	builder.WriteString(">")
	return builder.String(), true
}

// resolveEmbedResourceURL maps a package-relative URL to the resource base.
// Absolute, root-relative, scheme and unknown paths are left untouched.
func resolveEmbedResourceURL(value, directory string, index map[string]EmbedPackageFile, resourceBase string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "/") || strings.HasPrefix(value, "#") || strings.Contains(strings.SplitN(value, "/", 2)[0], ":") {
		return "", false
	}
	suffix := ""
	clean := value
	if cut := strings.IndexAny(clean, "?#"); cut >= 0 {
		suffix, clean = clean[cut:], clean[:cut]
	}
	joined := path.Clean(path.Join(directory, clean))
	if joined == "." || strings.HasPrefix(joined, "../") || joined == ".." {
		return "", false
	}
	if _, ok := index[joined]; !ok {
		return "", false
	}
	return resourceBase + joined + suffix, true
}
