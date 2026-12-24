package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"sealchat/model"
	"sealchat/utils"
)

// Text effect templates share the scopes, permissions, code policy and errors of UI
// customization packages, but are only applied to text that references them.
const (
	TextEffectTemplateInline  = "inline"
	TextEffectTemplateStage   = "stage"
	TextEffectTemplateFormat  = "sealchat-text-effect"
	TextEffectTemplateVersion = 1
	TextEffectTemplateMax     = 100
)

var (
	textEffectTemplateIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	// Serializes count/append/reorder within the single server process.
	textEffectTemplateMutationMu sync.Mutex
)

type TextEffectTemplatePatch struct {
	Kind    *string `json:"kind"`
	Name    *string `json:"name"`
	CSS     *string `json:"css"`
	JS      *string `json:"js"`
	Enabled *bool   `json:"enabled"`
}

type TextEffectTemplate struct {
	ID        string `json:"id"`
	ScopeType string `json:"scopeType"`
	ScopeID   string `json:"scopeId"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	CSS       string `json:"css"`
	JS        string `json:"js"`
	JSHash    string `json:"jsHash"`
	Enabled   bool   `json:"enabled"`
	SortOrder int    `json:"sortOrder"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

func textEffectTemplateView(m *model.TextEffectTemplateModel) *TextEffectTemplate {
	return &TextEffectTemplate{
		ID: m.ID, ScopeType: m.ScopeType, ScopeID: m.ScopeID, Kind: m.Kind, Name: m.Name,
		CSS: m.CSS, JS: m.JS, JSHash: UICustomizationJSHash(m.JS), Enabled: m.Enabled, SortOrder: m.SortOrder,
		CreatedAt: m.CreatedAt.UnixMilli(), UpdatedAt: m.UpdatedAt.UnixMilli(),
	}
}

func textEffectTemplateQuery(db *gorm.DB, scope UICustomizationScope) *gorm.DB {
	return db.Model(&model.TextEffectTemplateModel{}).Where("scope_type = ? AND scope_id = ?", scope.Type, scope.ID)
}

func textEffectTemplateRows(query *gorm.DB) ([]model.TextEffectTemplateModel, error) {
	rows := []model.TextEffectTemplateModel{}
	err := query.Order("sort_order ASC, created_at ASC, id ASC").Find(&rows).Error
	return rows, err
}

// ListTextEffectTemplates returns the managed templates of one scope. World managers also
// see enabled platform templates, which they can copy but not change.
func ListTextEffectTemplates(scope UICustomizationScope, actorID string) ([]*TextEffectTemplate, error) {
	if err := uiCustomizationManage(scope, actorID); err != nil {
		return nil, err
	}
	rows, err := textEffectTemplateRows(textEffectTemplateQuery(model.GetDB(), scope))
	if err != nil {
		return nil, err
	}
	if scope.Type == "world" {
		platform, err := textEffectTemplateRows(textEffectTemplateQuery(model.GetDB(), UICustomizationScope{Type: "platform"}).Where("enabled = ?", true))
		if err != nil {
			return nil, err
		}
		rows = append(platform, rows...)
	}
	result := make([]*TextEffectTemplate, 0, len(rows))
	for i := range rows {
		result = append(result, textEffectTemplateView(&rows[i]))
	}
	return result, nil
}

// applyTextEffectTemplatePatch validates create, update and import alike. World scripts
// follow the UI customization rule: stored JS survives a closed policy, new JS does not.
func applyTextEffectTemplatePatch(m *model.TextEffectTemplateModel, p TextEffectTemplatePatch, policy *utils.UICustomizationPolicyConfig) error {
	if p.Kind != nil {
		if m.Kind != "" && *p.Kind != m.Kind {
			return uiCustomizationInvalid("模板类型创建后不能更改")
		}
		m.Kind = *p.Kind
	}
	switch m.Kind {
	case TextEffectTemplateInline:
	case TextEffectTemplateStage:
		if m.ScopeType != "world" {
			return uiCustomizationInvalid("平台仅支持 inline 模板，stage 模板请导入到世界")
		}
	default:
		return uiCustomizationInvalid("kind 须为 inline 或 stage")
	}
	if p.Name != nil {
		m.Name = strings.TrimSpace(*p.Name)
	}
	if m.Name == "" || utf8.RuneCountInString(m.Name) > 100 {
		return uiCustomizationInvalid("名称须为 1～100 个字符")
	}
	if p.CSS != nil {
		m.CSS = *p.CSS
	}
	if p.JS != nil {
		if m.ScopeType == "world" && *p.JS != "" && *p.JS != m.JS && !utils.NormalizeUICustomizationPolicy(policy).AllowWorldJS {
			return uiCustomizationInvalid("平台未开放世界脚本，不能写入新的 JavaScript")
		}
		m.JS = *p.JS
	}
	if strings.TrimSpace(m.CSS) == "" && strings.TrimSpace(m.JS) == "" {
		return uiCustomizationInvalid("CSS 与 JavaScript 至少填写一项")
	}
	if p.Enabled != nil {
		m.Enabled = *p.Enabled
	}
	return validateUICustomizationCodeSize(m.CSS, m.JS, policy)
}

func CreateTextEffectTemplate(scope UICustomizationScope, actorID string, input TextEffectTemplatePatch, policy *utils.UICustomizationPolicyConfig) (*TextEffectTemplate, error) {
	if err := uiCustomizationManage(scope, actorID); err != nil {
		return nil, err
	}
	m := &model.TextEffectTemplateModel{ScopeType: scope.Type, ScopeID: scope.ID, Enabled: true, CreatedBy: actorID, UpdatedBy: actorID}
	if err := applyTextEffectTemplatePatch(m, input, policy); err != nil {
		return nil, err
	}
	items, err := createTextEffectTemplates(scope, []*model.TextEffectTemplateModel{m})
	if err != nil {
		return nil, err
	}
	return items[0], nil
}

// createTextEffectTemplates appends validated templates; an import fits entirely or not at all.
func createTextEffectTemplates(scope UICustomizationScope, models []*model.TextEffectTemplateModel) ([]*TextEffectTemplate, error) {
	textEffectTemplateMutationMu.Lock()
	defer textEffectTemplateMutationMu.Unlock()
	err := model.GetDB().Transaction(func(tx *gorm.DB) error {
		rows, err := textEffectTemplateRows(textEffectTemplateQuery(tx, scope).Select("id", "sort_order"))
		if err != nil {
			return err
		}
		if len(rows)+len(models) > TextEffectTemplateMax {
			return ErrUICustomizationLimit
		}
		next := 0
		if len(rows) > 0 {
			next = rows[len(rows)-1].SortOrder + 1
		}
		for i, m := range models {
			m.SortOrder = next + i
			if err := tx.Create(m).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := make([]*TextEffectTemplate, 0, len(models))
	for _, m := range models {
		result = append(result, textEffectTemplateView(m))
	}
	return result, nil
}

func UpdateTextEffectTemplate(scope UICustomizationScope, actorID, id string, patch TextEffectTemplatePatch, policy *utils.UICustomizationPolicyConfig) (*TextEffectTemplate, error) {
	if err := uiCustomizationManage(scope, actorID); err != nil {
		return nil, err
	}
	textEffectTemplateMutationMu.Lock()
	defer textEffectTemplateMutationMu.Unlock()
	var m model.TextEffectTemplateModel
	if err := textEffectTemplateQuery(model.GetDB(), scope).Where("id = ?", id).Take(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUICustomizationNotFound
		}
		return nil, err
	}
	if err := applyTextEffectTemplatePatch(&m, patch, policy); err != nil {
		return nil, err
	}
	m.UpdatedBy, m.UpdatedAt = actorID, time.Now()
	if err := textEffectTemplateQuery(model.GetDB(), scope).Where("id = ?", id).Updates(map[string]any{
		"name": m.Name, "css": m.CSS, "js": m.JS, "enabled": m.Enabled, "updated_by": m.UpdatedBy, "updated_at": m.UpdatedAt,
	}).Error; err != nil {
		return nil, err
	}
	return textEffectTemplateView(&m), nil
}

// DeleteTextEffectTemplate leaves references in messages and presentations alone; clients
// render unknown references as ordinary text.
func DeleteTextEffectTemplate(scope UICustomizationScope, actorID, id string) error {
	if err := uiCustomizationManage(scope, actorID); err != nil {
		return err
	}
	textEffectTemplateMutationMu.Lock()
	defer textEffectTemplateMutationMu.Unlock()
	result := textEffectTemplateQuery(model.GetDB(), scope).Where("id = ?", id).Delete(&model.TextEffectTemplateModel{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrUICustomizationNotFound
	}
	return nil
}

// ReorderTextEffectTemplates requires an exact permutation of the scope.
func ReorderTextEffectTemplates(scope UICustomizationScope, actorID string, ids []string) error {
	if err := uiCustomizationManage(scope, actorID); err != nil {
		return err
	}
	textEffectTemplateMutationMu.Lock()
	defer textEffectTemplateMutationMu.Unlock()
	return model.GetDB().Transaction(func(tx *gorm.DB) error {
		rows, err := textEffectTemplateRows(textEffectTemplateQuery(tx, scope).Select("id"))
		if err != nil {
			return err
		}
		remaining := map[string]bool{}
		for _, m := range rows {
			remaining[m.ID] = true
		}
		if len(ids) != len(rows) {
			return uiCustomizationInvalid("模板列表已变化，请刷新后重试")
		}
		for i, id := range ids {
			if !remaining[id] {
				return uiCustomizationInvalid("模板列表已变化，请刷新后重试")
			}
			delete(remaining, id)
			if err := textEffectTemplateQuery(tx, scope).Where("id = ?", id).UpdateColumn("sort_order", i).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// ImportTextEffectTemplates creates disabled copies with new IDs. Any invalid or
// incompatible template rejects the whole file and names the culprit.
func ImportTextEffectTemplates(scope UICustomizationScope, actorID string, raw []byte, policy *utils.UICustomizationPolicyConfig) ([]*TextEffectTemplate, error) {
	if err := uiCustomizationManage(scope, actorID); err != nil {
		return nil, err
	}
	var file struct {
		Format    string            `json:"format"`
		Version   json.RawMessage   `json:"version"`
		Templates []json.RawMessage `json:"templates"`
	}
	raw = bytes.TrimPrefix(bytes.TrimSpace(raw), []byte("\xef\xbb\xbf"))
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, uiCustomizationInvalid("文件不是有效的文字特效模板 JSON")
	}
	if file.Format != TextEffectTemplateFormat {
		return nil, uiCustomizationInvalid("format 须为 " + TextEffectTemplateFormat)
	}
	if version := string(file.Version); version != fmt.Sprint(TextEffectTemplateVersion) {
		if version == "" {
			return nil, uiCustomizationInvalid("缺少 version")
		}
		return nil, uiCustomizationInvalid(fmt.Sprintf("不支持的 version，当前仅支持 %d", TextEffectTemplateVersion))
	}
	if len(file.Templates) == 0 {
		return nil, uiCustomizationInvalid("文件中没有模板")
	}
	if len(file.Templates) > TextEffectTemplateMax {
		return nil, ErrUICustomizationLimit
	}
	disabled := false
	models := make([]*model.TextEffectTemplateModel, 0, len(file.Templates))
	for i, data := range file.Templates {
		var item struct {
			Kind *string `json:"kind"`
			Name *string `json:"name"`
			CSS  *string `json:"css"`
			JS   *string `json:"js"`
		}
		prefix := fmt.Sprintf("第 %d 个模板", i+1)
		if err := json.Unmarshal(data, &item); err != nil || string(data) == "null" {
			return nil, uiCustomizationInvalid(prefix + "格式不正确，kind、name、css、js 均须为字符串")
		}
		if item.Name != nil && utf8.RuneCountInString(*item.Name) <= 100 {
			prefix += "「" + strings.TrimSpace(*item.Name) + "」"
		}
		m := &model.TextEffectTemplateModel{ScopeType: scope.Type, ScopeID: scope.ID, CreatedBy: actorID, UpdatedBy: actorID}
		if err := applyTextEffectTemplatePatch(m, TextEffectTemplatePatch{Kind: item.Kind, Name: item.Name, CSS: item.CSS, JS: item.JS, Enabled: &disabled}, policy); err != nil {
			return nil, fmt.Errorf("%s：%w", prefix, err)
		}
		models = append(models, m)
	}
	return createTextEffectTemplates(scope, models)
}

type TextEffectTemplateRuntimeItem struct {
	ID        string `json:"id"`
	ScopeType string `json:"scopeType"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	CSS       string `json:"css"`
	// JS is empty whenever it may not run here. World scripts also need per-browser trust
	// of template ID + JSHash.
	JS            string `json:"js"`
	JSHash        string `json:"jsHash"`
	RequiresTrust bool   `json:"requiresTrust"`
	UpdatedAt     int64  `json:"updatedAt"`
}

type TextEffectTemplateRuntime struct {
	WorldID   string                          `json:"worldId"`
	Templates []TextEffectTemplateRuntimeItem `json:"templates"`
}

// ResolveTextEffectTemplates returns every enabled template usable in one page context.
// Access and the CSS/JS policy match UI customization packages on the same surface.
func ResolveTextEffectTemplates(ctx UICustomizationContext, actorID string, policy *utils.UICustomizationPolicyConfig) (*TextEffectTemplateRuntime, error) {
	if !ctx.Surface.Valid() || ctx.Surface == UISurfaceGlobal {
		return nil, ErrUICustomizationInvalid
	}
	ctx.WorldID, ctx.ChannelID, ctx.Slug = strings.TrimSpace(ctx.WorldID), strings.TrimSpace(ctx.ChannelID), strings.TrimSpace(ctx.Slug)
	result := &TextEffectTemplateRuntime{Templates: []TextEffectTemplateRuntimeItem{}}
	if ctx.Surface == UISurfaceInternal {
		return result, nil
	}
	worldID, public, err := resolveUICustomizationWorld(ctx, actorID)
	if err != nil {
		return nil, err
	}
	// Public LOG uses the publication's world only for server-side resolution.
	if ctx.Surface != UISurfaceLogPublic {
		result.WorldID = worldID
	}
	policy = utils.NormalizeUICustomizationPolicy(policy)
	worldJS := policy.AllowWorldJS && !public && actorID != ""
	scopes := []UICustomizationScope{{Type: "platform"}}
	if worldID != "" && policy.AllowWorldCSS && (!public || policy.AllowPublicWorldCSS) {
		scopes = append(scopes, UICustomizationScope{Type: "world", ID: worldID})
	}
	for _, scope := range scopes {
		rows, err := textEffectTemplateRows(textEffectTemplateQuery(model.GetDB(), scope).Where("enabled = ?", true))
		if err != nil {
			return nil, err
		}
		for _, m := range rows {
			item := TextEffectTemplateRuntimeItem{ID: m.ID, ScopeType: m.ScopeType, Kind: m.Kind, Name: m.Name, CSS: m.CSS, UpdatedAt: m.UpdatedAt.UnixMilli()}
			if m.JS != "" && (scope.Type == "platform" || worldJS) {
				item.JS, item.JSHash, item.RequiresTrust = m.JS, UICustomizationJSHash(m.JS), scope.Type == "world"
			}
			result.Templates = append(result.Templates, item)
		}
	}
	return result, nil
}
