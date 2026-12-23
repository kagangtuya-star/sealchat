package api

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	builtinassets "sealchat/builtin"
	"sealchat/model"
	"sealchat/pm"
	"sealchat/service"
	"sealchat/utils"
)

type channelIFormTemplateCatalogItem struct {
	Ref         string `json:"ref"`
	Origin      string `json:"origin"`
	Name        string `json:"name"`
	Description string `json:"description"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
	Installable bool   `json:"installable"`
	Archived    bool   `json:"archived"`
	Enabled     bool   `json:"enabled"`
	Editable    bool   `json:"editable"`
	ReadOnly    bool   `json:"readOnly"`
	References  int64  `json:"references,omitempty"`
	// AppPackage marks a platform Channel App template: worlds import it as
	// a world app instead of installing it as a plain iForm.
	AppPackage  bool                             `json:"appPackage,omitempty"`
	AppID       string                           `json:"appId,omitempty"`
	Version     string                           `json:"version,omitempty"`
	SourceType  string                           `json:"sourceType,omitempty"`
	ManifestURL string                           `json:"manifestUrl,omitempty"`
	AutoCheck   bool                             `json:"autoCheck"`
	CanRollback bool                             `json:"canRollback,omitempty"`
	Update      *service.ChannelAppUpdateInfoDTO `json:"update,omitempty"`
}

func ChannelIFormTemplateCatalog(c *fiber.Ctx) error {
	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("pageSize", 30)
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 30
	}
	if pageSize > 100 {
		pageSize = 100
	}
	search := strings.ToLower(strings.TrimSpace(c.Query("search")))
	originFilter := strings.TrimSpace(c.Query("origin"))
	isAdmin := pm.CanWithSystemRole(getCurUser(c).ID, pm.PermModAdmin)
	items, err := listChannelIFormTemplateCatalog(search, originFilter, isAdmin)
	if err != nil {
		return wrapIFormMutationError(c, err)
	}
	total := len(items)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	return c.JSON(fiber.Map{"items": items[start:end], "page": page, "pageSize": pageSize, "total": total})
}

// listChannelIFormTemplateCatalog returns builtin and platform templates. A
// non-admin view only contains enabled, unarchived platform templates.
func listChannelIFormTemplateCatalog(search, originFilter string, isAdmin bool) ([]channelIFormTemplateCatalogItem, error) {
	items := make([]channelIFormTemplateCatalogItem, 0)
	if originFilter == "" || originFilter == "builtin" {
		for _, registration := range service.BuiltinChannelIFormTools() {
			manifest, err := service.LoadBuiltinChannelIFormManifest(registration.Key)
			if err != nil {
				continue
			}
			if !catalogSearchMatch(search, manifest.Name, manifest.Description) {
				continue
			}
			items = append(items, channelIFormTemplateCatalogItem{
				Ref: "builtin:" + registration.Key, Origin: "builtin", Name: manifest.Name,
				Description: manifest.Description, Installable: true, Enabled: true,
				Editable: false, ReadOnly: true,
			})
		}
	}
	if originFilter == "" || originFilter == "platform" {
		referenceCounts := map[string]int64{}
		if isAdmin {
			var counts []struct {
				TemplateRef string
				Count       int64 `gorm:"column:reference_count"`
			}
			if err := model.GetDB().Model(&model.ChannelIFormModel{}).
				Select("template_ref, COUNT(*) AS reference_count").
				Where("template_ref LIKE ?", "platform:%").
				Group("template_ref").Scan(&counts).Error; err != nil {
				return nil, newIFormMutationError(fiber.StatusInternalServerError, err, "读取频道嵌入模板引用数量失败")
			}
			for _, count := range counts {
				referenceCounts[count.TemplateRef] = count.Count
			}
		}
		var templates []model.ChannelIFormTemplateModel
		query := model.GetDB().Order("updated_at DESC")
		if err := query.Find(&templates).Error; err != nil {
			return nil, newIFormMutationError(fiber.StatusInternalServerError, err, "读取频道嵌入模板失败")
		}
		var stateMap map[string]*model.ChannelAppUpdateStateModel
		if isAdmin {
			manifestURLs := make([]string, 0, len(templates))
			for _, tpl := range templates {
				if tpl.PackageHash != "" && strings.TrimSpace(tpl.ManifestURL) != "" {
					manifestURLs = append(manifestURLs, strings.TrimSpace(tpl.ManifestURL))
				}
			}
			stateMap, _ = model.ChannelAppUpdateStateListByURLs(manifestURLs)
		}
		for i := range templates {
			template := templates[i]
			if !isAdmin && (!template.Enabled || template.Archived) {
				continue
			}
			if !catalogSearchMatch(search, template.Name, template.Description) {
				continue
			}
			updatedAt := ""
			if !template.UpdatedAt.IsZero() {
				updatedAt = template.UpdatedAt.UTC().Format(time.RFC3339Nano)
			}
			item := channelIFormTemplateCatalogItem{
				Ref: "platform:" + template.ID, Origin: "platform", Name: template.Name,
				Description: template.Description, Installable: template.Enabled && !template.Archived && template.PackageHash == "",
				UpdatedAt: updatedAt, AppPackage: template.PackageHash != "", AppID: catalogTemplateAppID(template.PackageHash),
				Archived: template.Archived, Enabled: template.Enabled, Editable: isAdmin,
				References: referenceCounts["platform:"+template.ID],
			}
			if template.PackageHash != "" {
				if isAdmin {
					ver, srcType, autoCheck, canRollback, updateInfo := service.GetPlatformTemplateUpdateInfo(&template, stateMap)
					item.Version = ver
					item.SourceType = srcType
					item.ManifestURL = strings.TrimSpace(template.ManifestURL)
					item.AutoCheck = autoCheck
					item.CanRollback = canRollback
					item.Update = updateInfo
				} else if pkg, err := model.EmbedPackageGetByHash(template.PackageHash); err == nil && pkg != nil {
					item.Version = pkg.Version
				}
			}
			items = append(items, item)
		}
	}
	return items, nil
}

func catalogTemplateAppID(packageHash string) string {
	if packageHash == "" {
		return ""
	}
	if pkg, err := model.EmbedPackageGetByHash(packageHash); err == nil && pkg != nil {
		return pkg.AppID
	}
	return ""
}

func catalogSearchMatch(search string, values ...string) bool {
	if search == "" {
		return true
	}
	for _, value := range values {
		if strings.Contains(strings.ToLower(strings.TrimSpace(value)), search) {
			return true
		}
	}
	return false
}

type channelIFormTemplateWriteRequest struct {
	Name             string                         `json:"name"`
	Description      string                         `json:"description"`
	Url              string                         `json:"url"`
	EmbedCode        string                         `json:"embedCode"`
	DefaultWidth     int                            `json:"defaultWidth"`
	DefaultHeight    int                            `json:"defaultHeight"`
	DefaultCollapsed bool                           `json:"defaultCollapsed"`
	DefaultFloating  bool                           `json:"defaultFloating"`
	AllowPopout      bool                           `json:"allowPopout"`
	MediaOptions     model.ChannelIFormMediaOptions `json:"mediaOptions"`
	BridgePolicy     model.ChannelIFormBridgePolicy `json:"bridgePolicy"`
	// A submitted presentation replaces the stored one; omitted keeps it.
	Presentation *model.ChannelIFormPresentation `json:"presentation"`
	Enabled      *bool                           `json:"enabled"`
	ManifestURL  *string                         `json:"manifestUrl"`
	AutoCheck    *bool                           `json:"autoCheck"`
}

func requirePlatformAdmin(c *fiber.Ctx) error {
	if !CanWithSystemRole(c, pm.PermModAdmin) {
		return wrapErrorStatus(c, fiber.StatusForbidden, nil, "没有平台管理权限")
	}
	return nil
}

func AdminChannelIFormSettingsGet(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	maxCodeSizeKB := utils.DefaultChannelEmbedMaxCodeSizeKB
	if cfg := utils.GetConfig(); cfg != nil && cfg.ChannelEmbedTools.MaxCodeSizeKB > 0 {
		maxCodeSizeKB = cfg.ChannelEmbedTools.MaxCodeSizeKB
	}
	return c.JSON(fiber.Map{"maxCodeSizeKB": maxCodeSizeKB})
}

func AdminChannelIFormSettingsUpdate(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	var payload struct {
		MaxCodeSizeKB int `json:"maxCodeSizeKB"`
	}
	if err := c.BodyParser(&payload); err != nil {
		return wrapErrorStatus(c, fiber.StatusBadRequest, err, "请求体解析失败")
	}
	if payload.MaxCodeSizeKB < utils.MinChannelEmbedMaxCodeSizeKB || payload.MaxCodeSizeKB > utils.MaxChannelEmbedMaxCodeSizeKB {
		return wrapErrorStatus(c, fiber.StatusBadRequest, nil, fmt.Sprintf("嵌入代码大小限制必须在 %d-%d KB 之间", utils.MinChannelEmbedMaxCodeSizeKB, utils.MaxChannelEmbedMaxCodeSizeKB))
	}

	configMutationMu.Lock()
	defer configMutationMu.Unlock()
	current := appConfig
	if current == nil {
		current = utils.GetConfig()
	}
	if current == nil {
		return wrapErrorStatus(c, fiber.StatusServiceUnavailable, nil, "配置未加载")
	}
	merged := *current
	merged.ChannelEmbedTools.MaxCodeSizeKB = payload.MaxCodeSizeKB
	if err := utils.WriteConfigChecked(&merged); err != nil {
		return wrapErrorStatus(c, fiber.StatusInternalServerError, err, "配置文件写入失败，运行配置未修改")
	}
	appConfig = &merged
	SyncConfigToDB(appConfig, "api")
	return c.JSON(fiber.Map{"maxCodeSizeKB": merged.ChannelEmbedTools.MaxCodeSizeKB})
}

func AdminChannelIFormTemplateList(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	return ChannelIFormTemplateCatalog(c)
}

func AdminChannelIFormTemplateGet(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	template, err := loadPlatformIFormTemplate(c.Params("templateId"))
	if err != nil {
		return wrapIFormMutationError(c, err)
	}
	return c.JSON(fiber.Map{"item": template})
}

// loadPlatformIFormTemplate is shared by the admin REST handlers and the MCP
// platform template operations; callers have verified platform admin rights.
func loadPlatformIFormTemplate(templateID string) (*model.ChannelIFormTemplateModel, error) {
	var template model.ChannelIFormTemplateModel
	if err := model.GetDB().Where("id = ?", strings.TrimSpace(templateID)).First(&template).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, newIFormMutationError(fiber.StatusNotFound, err, "模板不存在")
		}
		return nil, newIFormMutationError(fiber.StatusInternalServerError, err, "读取频道嵌入模板失败")
	}
	return &template, nil
}

// platformIFormTemplateReferences counts channel iForms and world apps that
// still reference a platform template.
func platformIFormTemplateReferences(templateID string) (int64, int64, error) {
	ref := "platform:" + strings.TrimSpace(templateID)
	var references, appReferences int64
	if err := model.GetDB().Model(&model.ChannelIFormModel{}).Where("template_ref = ?", ref).Count(&references).Error; err != nil {
		return 0, 0, newIFormMutationError(fiber.StatusInternalServerError, err, "读取模板引用数量失败")
	}
	if err := model.GetDB().Model(&model.WorldChannelAppModel{}).Where("template_ref = ?", ref).Count(&appReferences).Error; err != nil {
		return 0, 0, newIFormMutationError(fiber.StatusInternalServerError, err, "读取模板引用数量失败")
	}
	return references, appReferences, nil
}

func getPlatformIFormTemplateDetail(templateID string) (*model.ChannelIFormTemplateModel, int64, int64, error) {
	template, err := loadPlatformIFormTemplate(templateID)
	if err != nil {
		return nil, 0, 0, err
	}
	references, appReferences, err := platformIFormTemplateReferences(template.ID)
	if err != nil {
		return nil, 0, 0, err
	}
	return template, references, appReferences, nil
}

func AdminChannelIFormBuiltinGet(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	key := strings.TrimSpace(c.Params("key"))
	_, ok := service.BuiltinChannelIFormTool(key)
	if !ok {
		return wrapErrorStatus(c, fiber.StatusNotFound, nil, "内置工具不存在")
	}
	manifest, err := service.LoadBuiltinChannelIFormManifest(key)
	if err != nil {
		return wrapErrorStatus(c, fiber.StatusInternalServerError, err, "读取内置工具元数据失败")
	}
	return c.JSON(fiber.Map{"item": fiber.Map{
		"ref": "builtin:" + key, "origin": "builtin", "name": manifest.Name,
		"description": manifest.Description, "entry": manifest.Entry,
		"installable": true, "editable": false, "readOnly": true,
		"defaultWidth": manifest.DefaultWidth, "defaultHeight": manifest.DefaultHeight,
	}})
}

func AdminChannelIFormTemplateCreate(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	payload := channelIFormTemplateWriteRequest{DefaultFloating: true}
	if err := c.BodyParser(&payload); err != nil {
		return wrapErrorStatus(c, fiber.StatusBadRequest, err, "请求体解析失败")
	}
	template, err := createPlatformIFormTemplate(getCurUser(c), &payload)
	if err != nil {
		return wrapIFormMutationError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"item": template})
}

// createPlatformIFormTemplate creates a URL/HTML platform template.
func createPlatformIFormTemplate(user *model.UserModel, payload *channelIFormTemplateWriteRequest) (*model.ChannelIFormTemplateModel, error) {
	if err := validateChannelIFormTemplateWrite(payload, false); err != nil {
		return nil, newIFormMutationError(fiber.StatusBadRequest, err, err.Error())
	}
	normalizedURL, err := normalizeURL(payload.Url)
	if err != nil {
		return nil, newIFormMutationError(fiber.StatusBadRequest, err, err.Error())
	}
	presentation, err := normalizeIFormPresentation(payload.Presentation)
	if err != nil {
		return nil, newIFormMutationError(fiber.StatusBadRequest, err, err.Error())
	}
	template := &model.ChannelIFormTemplateModel{
		Presentation: presentation,
		Name:         strings.TrimSpace(payload.Name), Description: strings.TrimSpace(payload.Description),
		Url: normalizedURL, EmbedCode: strings.TrimSpace(payload.EmbedCode),
		DefaultWidth: payload.DefaultWidth, DefaultHeight: payload.DefaultHeight,
		DefaultCollapsed: payload.DefaultCollapsed, DefaultFloating: payload.DefaultFloating,
		AllowPopout: payload.AllowPopout, MediaOptions: normalizeMediaOptions(payload.MediaOptions), BridgePolicy: normalizeBridgePolicy(&payload.BridgePolicy),
		Enabled: true, CreatedBy: user.ID, UpdatedBy: user.ID,
	}
	if payload.Enabled != nil {
		template.Enabled = *payload.Enabled
	}
	template.Normalize()
	if err := model.GetDB().Create(template).Error; err != nil {
		return nil, newIFormMutationError(fiber.StatusInternalServerError, err, "创建频道嵌入模板失败")
	}
	return template, nil
}

func AdminChannelIFormTemplateUpdate(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	template, err := updatePlatformIFormTemplate(getCurUser(c), c.Params("templateId"), func(payload *channelIFormTemplateWriteRequest) error {
		if err := c.BodyParser(payload); err != nil {
			return newIFormMutationError(fiber.StatusBadRequest, err, "请求体解析失败")
		}
		return nil
	})
	if err != nil {
		return wrapIFormMutationError(c, err)
	}
	return c.JSON(fiber.Map{"item": template})
}

// updatePlatformIFormTemplate pre-fills the write request from the stored
// template, lets apply overlay the submitted fields (partial update), then
// validates and saves. Disabling a template disconnects its shared backend.
func updatePlatformIFormTemplate(user *model.UserModel, templateID string, apply func(*channelIFormTemplateWriteRequest) error) (*model.ChannelIFormTemplateModel, error) {
	template, err := loadPlatformIFormTemplate(templateID)
	if err != nil {
		return nil, err
	}
	id := template.ID
	enabled := template.Enabled
	payload := channelIFormTemplateWriteRequest{
		Name: template.Name, Description: template.Description, Url: template.Url, EmbedCode: template.EmbedCode,
		DefaultWidth: template.DefaultWidth, DefaultHeight: template.DefaultHeight,
		DefaultCollapsed: template.DefaultCollapsed, DefaultFloating: template.DefaultFloating,
		AllowPopout: template.AllowPopout, MediaOptions: template.MediaOptions, BridgePolicy: template.BridgePolicy,
		Enabled: &enabled,
	}
	if err := apply(&payload); err != nil {
		return nil, err
	}
	// App package templates take their code from the package, not URL/HTML.
	if err := validateChannelIFormTemplateWrite(&payload, template.PackageHash != ""); err != nil {
		return nil, newIFormMutationError(fiber.StatusBadRequest, err, err.Error())
	}
	normalizedURL, err := normalizeURL(payload.Url)
	if err != nil {
		return nil, newIFormMutationError(fiber.StatusBadRequest, err, err.Error())
	}
	template.Name, template.Description = strings.TrimSpace(payload.Name), strings.TrimSpace(payload.Description)
	template.Url, template.EmbedCode = normalizedURL, strings.TrimSpace(payload.EmbedCode)
	template.DefaultWidth, template.DefaultHeight = payload.DefaultWidth, payload.DefaultHeight
	template.DefaultCollapsed, template.DefaultFloating = payload.DefaultCollapsed, payload.DefaultFloating
	template.AllowPopout, template.MediaOptions, template.BridgePolicy = payload.AllowPopout, normalizeMediaOptions(payload.MediaOptions), normalizeBridgePolicy(&payload.BridgePolicy)
	if payload.Presentation != nil {
		presentation, err := normalizeIFormPresentation(payload.Presentation)
		if err != nil {
			return nil, newIFormMutationError(fiber.StatusBadRequest, err, err.Error())
		}
		template.Presentation = presentation
	}
	if payload.Enabled != nil {
		template.Enabled = *payload.Enabled
	}
	if template.PackageHash != "" {
		if payload.ManifestURL != nil {
			normalized, err := service.ValidateChannelAppManifestURLForPatch(*payload.ManifestURL)
			if err != nil {
				return nil, newIFormMutationError(fiber.StatusBadRequest, err, err.Error())
			}
			template.ManifestURL = normalized
			if normalized != "" && (template.SourceType == "" || template.SourceType == model.ChannelAppSourceUpload) {
				template.SourceType = model.ChannelAppSourceURL
			} else if normalized == "" && template.SourceType == model.ChannelAppSourceURL {
				template.SourceType = model.ChannelAppSourceUpload
			}
		}
		if payload.AutoCheck != nil {
			template.SourceMetaJSON = service.ApplyChannelAppAutoCheckPatch(template.SourceMetaJSON, *payload.AutoCheck)
		}
	}
	template.UpdatedBy = user.ID
	template.Normalize()
	if err := model.GetDB().Omit("ReverseBackendHash").Save(template).Error; err != nil {
		return nil, newIFormMutationError(fiber.StatusInternalServerError, err, "更新频道嵌入模板失败")
	}
	if !template.Enabled {
		service.DisconnectTemplateBackend(id)
	}
	return template, nil
}

func AdminChannelIFormTemplateArchive(c *fiber.Ctx) error {
	return setChannelIFormTemplateArchived(c, true)
}

func AdminChannelIFormTemplateRestore(c *fiber.Ctx) error {
	return setChannelIFormTemplateArchived(c, false)
}

func setChannelIFormTemplateArchived(c *fiber.Ctx, archived bool) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	template, err := setPlatformIFormTemplateArchived(getCurUser(c), c.Params("templateId"), archived)
	if err != nil {
		return wrapIFormMutationError(c, err)
	}
	return c.JSON(fiber.Map{"item": template})
}

// setPlatformIFormTemplateArchived archives or restores a platform template;
// archiving disconnects its shared backend.
func setPlatformIFormTemplateArchived(user *model.UserModel, templateID string, archived bool) (*model.ChannelIFormTemplateModel, error) {
	template, err := loadPlatformIFormTemplate(templateID)
	if err != nil {
		return nil, err
	}
	template.Archived = archived
	template.UpdatedBy = user.ID
	if err := model.GetDB().Omit("ReverseBackendHash").Save(template).Error; err != nil {
		return nil, newIFormMutationError(fiber.StatusInternalServerError, err, "更新模板状态失败")
	}
	if archived {
		service.DisconnectTemplateBackend(template.ID)
	}
	return template, nil
}

func AdminChannelIFormTemplateUsage(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	id := strings.TrimSpace(c.Params("templateId"))
	var count int64
	if err := model.GetDB().Model(&model.ChannelIFormModel{}).Where("template_ref = ?", "platform:"+id).Count(&count).Error; err != nil {
		return wrapErrorStatus(c, fiber.StatusInternalServerError, err, "读取模板引用数量失败")
	}
	return c.JSON(fiber.Map{"templateRef": "platform:" + id, "references": count})
}

func AdminChannelIFormTemplateDelete(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	id := strings.TrimSpace(c.Params("templateId"))
	if err := deletePlatformIFormTemplate(id); err != nil {
		return wrapIFormMutationError(c, err)
	}
	return c.JSON(fiber.Map{"id": id})
}

// deletePlatformIFormTemplate refuses with 409 while channel iForms or world
// apps still reference the template.
func deletePlatformIFormTemplate(templateID string) error {
	template, err := loadPlatformIFormTemplate(templateID)
	if err != nil {
		return err
	}
	id := template.ID
	references, appReferences, err := platformIFormTemplateReferences(id)
	if err != nil {
		return err
	}
	if references > 0 {
		return newIFormMutationError(fiber.StatusConflict, nil, fmt.Sprintf("模板仍被 %d 个频道引用，请先解除引用", references))
	}
	if appReferences > 0 {
		return newIFormMutationError(fiber.StatusConflict, nil, fmt.Sprintf("模板仍被 %d 个世界应用引用，请先卸载", appReferences))
	}

	result := model.GetDB().Unscoped().Where("id = ?", id).Delete(template)
	if result.Error != nil {
		return newIFormMutationError(fiber.StatusInternalServerError, result.Error, "删除频道嵌入模板失败")
	}
	if result.RowsAffected == 0 {
		return newIFormMutationError(fiber.StatusNotFound, gorm.ErrRecordNotFound, "模板不存在")
	}
	service.DisconnectTemplateBackend(id)
	return nil
}

func validateChannelIFormTemplateWrite(payload *channelIFormTemplateWriteRequest, hasPackage bool) error {
	if payload == nil || strings.TrimSpace(payload.Name) == "" {
		return errors.New("模板名称不能为空")
	}
	if !hasPackage && payload.Url == "" && payload.EmbedCode == "" {
		return errors.New("需要提供 URL 或嵌入代码")
	}
	if payload.Url != "" {
		if _, err := normalizeURL(payload.Url); err != nil {
			return err
		}
	}
	if payload.EmbedCode != "" {
		if _, err := sanitizeEmbedCode(payload.EmbedCode); err != nil {
			return err
		}
	}
	return nil
}

func ChannelIFormBuiltinAsset(c *fiber.Ctx) error {
	key := strings.TrimSpace(c.Params("key"))
	registration, ok := service.BuiltinChannelIFormTool(key)
	if !ok {
		return c.SendStatus(fiber.StatusNotFound)
	}
	asset := strings.TrimSpace(c.Params("*"))
	if asset == "" {
		asset = "index.html"
	}
	if filepath.IsAbs(asset) || strings.Contains(asset, "\\") {
		return c.SendStatus(fiber.StatusBadRequest)
	}
	clean := filepath.Clean(filepath.FromSlash(asset))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return c.SendStatus(fiber.StatusBadRequest)
	}
	root := filepath.Join(service.BuiltinChannelIFormRoot(), registration.Directory)
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return sendEmbeddedChannelIFormBuiltinAsset(c, key, registration.Directory, clean)
	}
	target := filepath.Join(rootAbs, clean)
	rel, err := filepath.Rel(rootAbs, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return c.SendStatus(fiber.StatusBadRequest)
	}
	resolvedRoot, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return sendEmbeddedChannelIFormBuiltinAsset(c, key, registration.Directory, clean)
	}
	resolvedTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return sendEmbeddedChannelIFormBuiltinAsset(c, key, registration.Directory, clean)
	}
	rel, err = filepath.Rel(resolvedRoot, resolvedTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return c.SendStatus(fiber.StatusForbidden)
	}
	info, err := os.Stat(resolvedTarget)
	if err != nil || info.IsDir() {
		return sendEmbeddedChannelIFormBuiltinAsset(c, key, registration.Directory, clean)
	}
	weakETag := fmt.Sprintf("W/\"%d-%d\"", info.ModTime().UnixNano(), info.Size())
	c.Set(fiber.HeaderETag, weakETag)
	c.Set(fiber.HeaderLastModified, info.ModTime().UTC().Format(http.TimeFormat))
	c.Set(fiber.HeaderCacheControl, "public, max-age=300")
	if strings.Contains(c.Get(fiber.HeaderIfNoneMatch), weakETag) {
		return c.SendStatus(fiber.StatusNotModified)
	}
	if modifiedSince := c.Get(fiber.HeaderIfModifiedSince); modifiedSince != "" {
		if parsed, parseErr := http.ParseTime(modifiedSince); parseErr == nil && !info.ModTime().After(parsed.Add(time.Second)) {
			return c.SendStatus(fiber.StatusNotModified)
		}
	}
	data, err := os.ReadFile(resolvedTarget)
	if err != nil {
		return c.SendStatus(fiber.StatusNotFound)
	}
	contentType := mime.TypeByExtension(filepath.Ext(resolvedTarget))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if strings.HasPrefix(contentType, "text/") || contentType == "application/javascript" {
		contentType += "; charset=utf-8"
	}
	c.Set(fiber.HeaderContentType, contentType)
	c.Set(fiber.HeaderContentLength, strconv.Itoa(len(data)))
	return c.Send(data)
}

func sendEmbeddedChannelIFormBuiltinAsset(c *fiber.Ctx, key, directory, asset string) error {
	data, err := builtinassets.ReadChannelEmbedToolAsset(directory, filepath.ToSlash(asset))
	if err != nil {
		return c.SendStatus(fiber.StatusNotFound)
	}
	etag := fmt.Sprintf("W/\"embedded-%s-%s-%d\"", key, strings.ReplaceAll(filepath.ToSlash(asset), "/", "-"), len(data))
	c.Set(fiber.HeaderETag, etag)
	c.Set(fiber.HeaderCacheControl, "public, max-age=300")
	if strings.Contains(c.Get(fiber.HeaderIfNoneMatch), etag) {
		return c.SendStatus(fiber.StatusNotModified)
	}
	contentType := mime.TypeByExtension(filepath.Ext(asset))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if strings.HasPrefix(contentType, "text/") || contentType == "application/javascript" {
		contentType += "; charset=utf-8"
	}
	c.Set(fiber.HeaderContentType, contentType)
	c.Set(fiber.HeaderContentLength, strconv.Itoa(len(data)))
	return c.Send(data)
}
