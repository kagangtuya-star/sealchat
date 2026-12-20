package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"

	"sealchat/model"
)

// App Interop manifest section (manifest.interop). Exports and imports are
// explicit: an ordinary rpc.handle method is never reachable from another
// app unless it is listed under exports.rpc, and every export and import is
// turned into an approvable capability string so the existing approval,
// revocation, readiness and generation rules apply unchanged.

const (
	ChannelAppInteropAccessRead      = "read"
	ChannelAppInteropAccessWrite     = "write"
	ChannelAppInteropAccessReadWrite = "readwrite"

	channelAppInteropMaxRPC        = 64
	channelAppInteropMaxStorage    = 16
	channelAppInteropMaxEvents     = 32
	channelAppInteropMaxImports    = 16
	channelAppInteropMaxDescRunes  = 200
	channelAppInteropMaxSchemaSize = 8 * 1024
	channelAppInteropMaxSchemaDeep = 10
)

var (
	channelAppInteropMethodPattern  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]{0,63}$`)
	channelAppInteropPrefixPattern  = regexp.MustCompile(`^(?:[A-Za-z0-9][A-Za-z0-9._-]{0,63}/){1,4}$`)
	channelAppInteropVersionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)
	channelAppInteropRangePattern   = regexp.MustCompile(`^([\^~]?)((0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5}))$`)
	// Keywords that would make a schema load or reference other documents.
	channelAppInteropSchemaDenied = map[string]bool{"$ref": true, "$dynamicRef": true, "$id": true, "$anchor": true, "$dynamicAnchor": true, "$defs": true, "definitions": true, "$recursiveRef": true, "$recursiveAnchor": true, "$vocabulary": true}
)

type ChannelAppInteropRPCExport struct {
	Access       string          `json:"access"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"inputSchema,omitempty"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
}

type ChannelAppInteropStorageRule struct {
	Prefix      string `json:"prefix"`
	Access      string `json:"access"`
	Description string `json:"description,omitempty"`
}

type ChannelAppInteropExports struct {
	RPC     map[string]ChannelAppInteropRPCExport `json:"rpc,omitempty"`
	Storage []ChannelAppInteropStorageRule        `json:"storage,omitempty"`
	Events  []string                              `json:"events,omitempty"`
}

type ChannelAppInteropImport struct {
	Required   bool                           `json:"required,omitempty"`
	APIVersion string                         `json:"apiVersion,omitempty"`
	RPC        []string                       `json:"rpc,omitempty"`
	Storage    []ChannelAppInteropStorageRule `json:"storage,omitempty"`
	Events     []string                       `json:"events,omitempty"`
}

type ChannelAppInterop struct {
	APIVersion string                             `json:"apiVersion,omitempty"`
	Exports    *ChannelAppInteropExports          `json:"exports,omitempty"`
	Imports    map[string]ChannelAppInteropImport `json:"imports,omitempty"`
}

func validateChannelAppInterop(manifest *ChannelAppManifest) error {
	interop := manifest.Interop
	if interop == nil {
		return nil
	}
	if interop.APIVersion != "" && !channelAppInteropVersionPattern.MatchString(interop.APIVersion) {
		return embedPackageErr("interop.apiVersion 必须是 MAJOR.MINOR.PATCH 数字版本")
	}
	if exports := interop.Exports; exports != nil {
		if interop.APIVersion == "" {
			return embedPackageErr("声明 interop.exports 时必须提供 interop.apiVersion")
		}
		if len(exports.RPC) > channelAppInteropMaxRPC {
			return embedPackageErr("interop.exports.rpc 过多（最多 %d 个）", channelAppInteropMaxRPC)
		}
		for name, method := range exports.RPC {
			if !channelAppInteropMethodPattern.MatchString(name) {
				return embedPackageErr("interop.exports.rpc 方法名无效：%s", name)
			}
			if method.Access != ChannelAppInteropAccessRead && method.Access != ChannelAppInteropAccessWrite {
				return embedPackageErr("interop.exports.rpc.%s.access 只能是 read 或 write", name)
			}
			if utf8.RuneCountInString(method.Description) > channelAppInteropMaxDescRunes {
				return embedPackageErr("interop.exports.rpc.%s.description 过长", name)
			}
			for label, raw := range map[string]json.RawMessage{"inputSchema": method.InputSchema, "outputSchema": method.OutputSchema} {
				if _, err := compileChannelAppInteropSchema(raw); err != nil {
					return embedPackageErr("interop.exports.rpc.%s.%s 无效：%s", name, label, err.Error())
				}
			}
		}
		if err := validateChannelAppInteropStorage(exports.Storage, "interop.exports.storage"); err != nil {
			return err
		}
		if err := validateChannelAppInteropEvents(exports.Events, "interop.exports.events"); err != nil {
			return err
		}
		if len(exports.RPC) > 0 && manifest.Backend == nil {
			return embedPackageErr("导出 RPC 需要 backend")
		}
	}
	if len(interop.Imports) > channelAppInteropMaxImports {
		return embedPackageErr("interop.imports 过多（最多 %d 个）", channelAppInteropMaxImports)
	}
	for appID, item := range interop.Imports {
		if !channelAppIDPattern.MatchString(appID) {
			return embedPackageErr("interop.imports 应用 ID 无效：%s", appID)
		}
		if appID == manifest.ID {
			return embedPackageErr("interop.imports 不能引用应用自身")
		}
		if item.APIVersion != "" && !channelAppInteropRangePattern.MatchString(item.APIVersion) {
			return embedPackageErr("interop.imports.%s.apiVersion 只支持 X.Y.Z、^X.Y.Z 或 ~X.Y.Z", appID)
		}
		if len(item.RPC) > channelAppInteropMaxRPC {
			return embedPackageErr("interop.imports.%s.rpc 过多", appID)
		}
		seen := map[string]bool{}
		for _, name := range item.RPC {
			if !channelAppInteropMethodPattern.MatchString(name) || seen[name] {
				return embedPackageErr("interop.imports.%s.rpc 包含无效或重复的方法：%s", appID, name)
			}
			seen[name] = true
		}
		if err := validateChannelAppInteropStorage(item.Storage, "interop.imports."+appID+".storage"); err != nil {
			return err
		}
		if err := validateChannelAppInteropEvents(item.Events, "interop.imports."+appID+".events"); err != nil {
			return err
		}
		if len(item.RPC) == 0 && len(item.Storage) == 0 && len(item.Events) == 0 {
			return embedPackageErr("interop.imports.%s 至少需要声明 rpc、storage 或 events 之一", appID)
		}
	}
	return nil
}

func validateChannelAppInteropStorage(rules []ChannelAppInteropStorageRule, label string) error {
	if len(rules) > channelAppInteropMaxStorage {
		return embedPackageErr("%s 过多（最多 %d 个）", label, channelAppInteropMaxStorage)
	}
	seen := map[string]bool{}
	for _, rule := range rules {
		if len(rule.Prefix) > 100 || !channelAppInteropPrefixPattern.MatchString(rule.Prefix) {
			return embedPackageErr("%s 前缀无效：%q（必须以 / 结尾，只能使用字母、数字、点、下划线和连字符）", label, rule.Prefix)
		}
		if rule.Access != ChannelAppInteropAccessRead && rule.Access != ChannelAppInteropAccessReadWrite {
			return embedPackageErr("%s.%s.access 只能是 read 或 readwrite", label, rule.Prefix)
		}
		if utf8.RuneCountInString(rule.Description) > channelAppInteropMaxDescRunes {
			return embedPackageErr("%s.%s.description 过长", label, rule.Prefix)
		}
		if seen[rule.Prefix] {
			return embedPackageErr("%s 前缀重复：%s", label, rule.Prefix)
		}
		seen[rule.Prefix] = true
	}
	return nil
}

func validateChannelAppInteropEvents(events []string, label string) error {
	if len(events) > channelAppInteropMaxEvents {
		return embedPackageErr("%s 过多（最多 %d 个）", label, channelAppInteropMaxEvents)
	}
	seen := map[string]bool{}
	for _, topic := range events {
		if !ChannelEmbedTopicPattern.MatchString(topic) || seen[topic] {
			return embedPackageErr("%s 包含无效或重复的事件名：%s", label, topic)
		}
		seen[topic] = true
	}
	return nil
}

// compileChannelAppInteropSchema accepts the JSON Schema (draft 2020-12 /
// draft-07) keywords implemented by github.com/google/jsonschema-go, except
// references and definitions: a schema must be one self-contained document.
// Unknown keywords are rejected rather than silently ignored.
func compileChannelAppInteropSchema(raw json.RawMessage) (*jsonschema.Resolved, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if len(raw) > channelAppInteropMaxSchemaSize {
		return nil, fmt.Errorf("schema 超过 %d 字节", channelAppInteropMaxSchemaSize)
	}
	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil {
		return nil, fmt.Errorf("schema 不是合法 JSON")
	}
	if _, ok := tree.(map[string]any); !ok {
		return nil, fmt.Errorf("schema 必须是对象")
	}
	if err := checkChannelAppInteropSchemaTree(tree, 0); err != nil {
		return nil, err
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, fmt.Errorf("schema 无法解析")
	}
	var unknown []string
	walkChannelAppInteropSchema(&schema, func(s *jsonschema.Schema) {
		for key := range s.Extra {
			unknown = append(unknown, key)
		}
	})
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, fmt.Errorf("不支持的 schema 关键字：%s", strings.Join(unknown, ", "))
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("schema 无法编译")
	}
	return resolved, nil
}

func checkChannelAppInteropSchemaTree(node any, depth int) error {
	if depth > channelAppInteropMaxSchemaDeep {
		return fmt.Errorf("schema 嵌套超过 %d 层", channelAppInteropMaxSchemaDeep)
	}
	switch value := node.(type) {
	case map[string]any:
		for key, child := range value {
			if channelAppInteropSchemaDenied[key] {
				return fmt.Errorf("不支持 %s（schema 必须自包含）", key)
			}
			if err := checkChannelAppInteropSchemaTree(child, depth+1); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range value {
			if err := checkChannelAppInteropSchemaTree(child, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func walkChannelAppInteropSchema(s *jsonschema.Schema, visit func(*jsonschema.Schema)) {
	if s == nil {
		return
	}
	visit(s)
	for _, child := range []*jsonschema.Schema{s.Items, s.AdditionalItems, s.Contains, s.PropertyNames, s.AdditionalProperties, s.UnevaluatedItems, s.UnevaluatedProperties, s.Not, s.If, s.Then, s.Else, s.ContentSchema} {
		walkChannelAppInteropSchema(child, visit)
	}
	for _, list := range [][]*jsonschema.Schema{s.PrefixItems, s.ItemsArray, s.AllOf, s.AnyOf, s.OneOf} {
		for _, child := range list {
			walkChannelAppInteropSchema(child, visit)
		}
	}
	for _, group := range []map[string]*jsonschema.Schema{s.Properties, s.PatternProperties, s.DependentSchemas, s.DependencySchemas} {
		for _, child := range group {
			walkChannelAppInteropSchema(child, visit)
		}
	}
}

// ---- versions ----

func parseChannelAppInteropVersion(value string) ([3]int, bool) {
	var out [3]int
	match := channelAppInteropVersionPattern.FindStringSubmatch(value)
	if match == nil {
		return out, false
	}
	for index := 0; index < 3; index++ {
		out[index], _ = strconv.Atoi(match[index+1])
	}
	return out, true
}

func compareChannelAppInteropVersion(a, b [3]int) int {
	for index := 0; index < 3; index++ {
		if a[index] != b[index] {
			if a[index] < b[index] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// ChannelAppInteropVersionSatisfies implements the strict subset documented
// in doc/channel-app-interop.md: "" accepts any declared version; "X.Y.Z" is
// exact; "~X.Y.Z" keeps MAJOR.MINOR; "^X.Y.Z" keeps the left-most non-zero
// component (npm caret semantics without pre-release or build metadata).
func ChannelAppInteropVersionSatisfies(rangeValue, version string) bool {
	if rangeValue == "" {
		return true
	}
	have, ok := parseChannelAppInteropVersion(version)
	if !ok {
		return false
	}
	match := channelAppInteropRangePattern.FindStringSubmatch(rangeValue)
	if match == nil {
		return false
	}
	want, _ := parseChannelAppInteropVersion(match[2])
	if compareChannelAppInteropVersion(have, want) < 0 {
		return false
	}
	switch match[1] {
	case "":
		return have == want
	case "~":
		return have[0] == want[0] && have[1] == want[1]
	default:
		switch {
		case want[0] > 0:
			return have[0] == want[0]
		case want[1] > 0:
			return have[0] == 0 && have[1] == want[1]
		default:
			return have == want
		}
	}
}

// ---- capabilities ----

// Interop capability strings. AppIDs never contain "/", so the first "/"
// after the appId always separates it from the kind.
//
//	import:<appId>/rpc/<method>
//	import:<appId>/storage.read/<prefix>   import:<appId>/storage.write/<prefix>
//	import:<appId>/events/<topic>
//	export:rpc.read/<method>               export:rpc.write/<method>
//	export:storage.read/<prefix>           export:storage.write/<prefix>
//	export:events/<topic>
//
// The access level is part of the string, so turning a read export into a
// write export (or widening a storage rule) is a new capability that needs
// approval again; unchanged strings keep their approval across updates.
func ChannelAppInteropImportCapability(appID, kind, name string) string {
	return "import:" + appID + "/" + kind + "/" + name
}

func ChannelAppInteropExportCapability(kind, name string) string {
	return "export:" + kind + "/" + name
}

func IsChannelAppInteropCapability(capability string) bool {
	return strings.HasPrefix(capability, "import:") || strings.HasPrefix(capability, "export:")
}

func channelAppInteropCapabilities(manifest ChannelAppManifest) []string {
	interop := manifest.Interop
	if interop == nil {
		return nil
	}
	result := []string{}
	if exports := interop.Exports; exports != nil {
		for _, name := range sortedKeys(exports.RPC) {
			kind := "rpc.read"
			if exports.RPC[name].Access == ChannelAppInteropAccessWrite {
				kind = "rpc.write"
			}
			result = append(result, ChannelAppInteropExportCapability(kind, name))
		}
		for _, rule := range exports.Storage {
			result = append(result, ChannelAppInteropExportCapability("storage.read", rule.Prefix))
			if rule.Access == ChannelAppInteropAccessReadWrite {
				result = append(result, ChannelAppInteropExportCapability("storage.write", rule.Prefix))
			}
		}
		for _, topic := range exports.Events {
			result = append(result, ChannelAppInteropExportCapability("events", topic))
		}
	}
	for _, appID := range sortedKeys(interop.Imports) {
		item := interop.Imports[appID]
		for _, name := range item.RPC {
			result = append(result, ChannelAppInteropImportCapability(appID, "rpc", name))
		}
		for _, rule := range item.Storage {
			result = append(result, ChannelAppInteropImportCapability(appID, "storage.read", rule.Prefix))
			if rule.Access == ChannelAppInteropAccessReadWrite {
				result = append(result, ChannelAppInteropImportCapability(appID, "storage.write", rule.Prefix))
			}
		}
		for _, topic := range item.Events {
			result = append(result, ChannelAppInteropImportCapability(appID, "events", topic))
		}
	}
	return result
}

func sortedKeys[V any](items map[string]V) []string {
	keys := make([]string, 0, len(items))
	for key := range items {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// ---- world app DTO ----

// ChannelAppInteropDependency is the world-level state of one import. It
// does not depend on a user: per-user states (several instances to choose
// from, stale bindings) come from the runtime list/resolve operations.
type ChannelAppInteropDependency struct {
	AppID               string  `json:"appId"`
	Required            bool    `json:"required"`
	APIVersion          string  `json:"apiVersion,omitempty"`
	AvailableAPIVersion *string `json:"availableApiVersion"`
	Status              string  `json:"status"`
	InstanceCount       int64   `json:"instanceCount"`
}

type ChannelAppInteropDTO struct {
	APIVersion   string                             `json:"apiVersion,omitempty"`
	Exports      *ChannelAppInteropExports          `json:"exports,omitempty"`
	Imports      map[string]ChannelAppInteropImport `json:"imports,omitempty"`
	Dependencies []ChannelAppInteropDependency      `json:"dependencies"`
}

func buildChannelAppInteropDTO(app *model.WorldChannelAppModel, manifest ChannelAppManifest, approved []string) *ChannelAppInteropDTO {
	if manifest.Interop == nil {
		return nil
	}
	dto := &ChannelAppInteropDTO{APIVersion: manifest.Interop.APIVersion, Exports: manifest.Interop.Exports, Imports: manifest.Interop.Imports, Dependencies: []ChannelAppInteropDependency{}}
	source := &ResolvedChannelApp{WorldApp: app, Manifest: manifest, Approved: approved}
	for _, appID := range sortedKeys(manifest.Interop.Imports) {
		item := manifest.Interop.Imports[appID]
		dep := ChannelAppInteropDependency{AppID: appID, Required: item.Required, APIVersion: item.APIVersion}
		root, _ := model.WorldChannelAppGetByAppID(app.WorldID, appID)
		switch {
		case root == nil:
			dep.Status = ChannelAppInteropStatusNotInstalled
		case !root.Enabled:
			dep.Status = ChannelAppInteropStatusDisabled
		default:
			pkg, err := resolveWorldAppPackage(root)
			if err != nil {
				dep.Status = ChannelAppInteropStatusNotReady
				break
			}
			target, _ := EmbedPackageManifest(pkg)
			available := ""
			if target.Interop != nil {
				available = target.Interop.APIVersion
			}
			if available != "" {
				dep.AvailableAPIVersion = &available
			}
			_ = model.GetDB().Model(&model.ChannelIFormModel{}).Where("world_app_id = ?", root.ID).Count(&dep.InstanceCount).Error
			switch {
			case !ChannelAppInteropVersionSatisfies(item.APIVersion, available):
				dep.Status = ChannelAppInteropStatusIncompatible
			case !interopImportApproved(source, appID, target, decodeStringList(root.ApprovedCapabilitiesJSON)):
				dep.Status = ChannelAppInteropStatusUnauthorized
			case dep.InstanceCount == 0:
				dep.Status = ChannelAppInteropStatusNoInstance
			default:
				dep.Status = ChannelAppInteropStatusReady
			}
		}
		dto.Dependencies = append(dto.Dependencies, dep)
	}
	return dto
}

// ChannelAppInteropFrontendCapability is the internal session capability an
// app frontend gets for approved imports or exported events. It
// only opens an interop session; every operation is still authorized against
// the specific import and export approvals.
const ChannelAppInteropFrontendCapability = "apps.interop"

func channelAppHasFrontendInterop(app *ResolvedChannelApp) bool {
	if app == nil || app.Manifest.Interop == nil {
		return false
	}
	for _, capability := range channelAppInteropCapabilities(app.Manifest) {
		if (strings.HasPrefix(capability, "import:") || strings.HasPrefix(capability, "export:events/")) && stringSetContains(app.Approved, capability) {
			return true
		}
	}
	return false
}
