package api

import (
	"errors"
	"io"
	"os"
	"strings"

	"github.com/gofiber/fiber/v2"

	"sealchat/model"
	"sealchat/service"
)

// Channel App packages are at most 32 MiB; multipart overhead is allowed for.
const channelAppUploadRequestLimit = service.EmbedPackageZipMaxBytes + 2<<20

func bindChannelAppRoutes(v1Auth fiber.Router) {
	apps := v1Auth.Group("/worlds/:worldId/channel-apps")
	apps.Get("/", WorldChannelAppList)
	apps.Post("/", WorldChannelAppImport)
	apps.Post("/remote/preview", WorldChannelAppRemotePreview)
	apps.Post("/check-updates", WorldChannelAppCheckUpdates)
	apps.Get("/:worldAppId", WorldChannelAppGet)
	apps.Patch("/:worldAppId", WorldChannelAppPatch)
	apps.Delete("/:worldAppId", WorldChannelAppDelete)
	apps.Post("/:worldAppId/update", WorldChannelAppUpdateSource)
	apps.Post("/:worldAppId/rollback", WorldChannelAppRollback)
	apps.Get("/:worldAppId/export", WorldChannelAppExport)
	apps.Post("/:worldAppId/token/reset", WorldChannelAppTokenReset)
	apps.Get("/:worldAppId/instances", WorldChannelAppInstanceList)
	apps.Post("/:worldAppId/instances", WorldChannelAppInstanceCreate)
	apps.Delete("/:worldAppId/instances/:instanceId", WorldChannelAppInstanceDelete)
}

func isChannelAppUploadPath(requestURI string) bool {
	path := strings.SplitN(requestURI, "?", 2)[0]
	if strings.Contains(path, "/api/v1/worlds/") && strings.Contains(path, "/channel-apps") {
		return true
	}
	return strings.Contains(path, "/api/v1/admin/channel-embed-tools/templates/") && strings.HasSuffix(path, "/package")
}

func channelAppErrorResponse(c *fiber.Ctx, err error) error {
	var invalid *service.ChannelAppInvalidError
	var pkgErr *service.EmbedPackageError
	var conflict *service.ChannelAppConflictError
	switch {
	case errors.As(err, &conflict):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"message": conflict.Error(), "worldAppId": conflict.WorldAppID})
	case errors.As(err, &invalid):
		return wrapErrorStatus(c, fiber.StatusBadRequest, nil, invalid.Message)
	case errors.As(err, &pkgErr):
		return wrapErrorStatus(c, fiber.StatusBadRequest, nil, pkgErr.Message)
	case errors.Is(err, service.ErrChannelAppPermission):
		return wrapErrorStatus(c, fiber.StatusForbidden, nil, err.Error())
	case errors.Is(err, service.ErrChannelAppNotFound):
		return wrapErrorStatus(c, fiber.StatusNotFound, nil, err.Error())
	case errors.Is(err, service.ErrChannelAppConflict), errors.Is(err, service.ErrChannelAppTokenChanged):
		return wrapErrorStatus(c, fiber.StatusConflict, nil, err.Error())
	case errors.Is(err, service.ErrChannelAppDisabled):
		return wrapErrorStatus(c, fiber.StatusConflict, nil, err.Error())
	}
	return wrapErrorStatus(c, fiber.StatusInternalServerError, err, "频道应用操作失败")
}

// saveChannelAppUpload copies the multipart file to a private temp file with a
// hard size bound. The caller removes the returned path.
func saveChannelAppUpload(c *fiber.Ctx) (string, error) {
	header, err := c.FormFile("file")
	if err != nil {
		return "", &service.ChannelAppInvalidError{Message: "请上传应用包 ZIP"}
	}
	if header.Size > service.EmbedPackageZipMaxBytes {
		return "", &service.ChannelAppInvalidError{Message: "应用包超过 32 MiB"}
	}
	source, err := header.Open()
	if err != nil {
		return "", err
	}
	defer source.Close()
	target, err := os.CreateTemp("", "sealchat-channel-app-*.zip")
	if err != nil {
		return "", err
	}
	written, copyErr := io.Copy(target, io.LimitReader(source, service.EmbedPackageZipMaxBytes+1))
	closeErr := target.Close()
	if copyErr != nil || closeErr != nil || written > service.EmbedPackageZipMaxBytes {
		_ = os.Remove(target.Name())
		if written > service.EmbedPackageZipMaxBytes {
			return "", &service.ChannelAppInvalidError{Message: "应用包超过 32 MiB"}
		}
		return "", errors.Join(copyErr, closeErr)
	}
	return target.Name(), nil
}

// channelAppImportSource accepts a multipart ZIP or JSON {"templateRef"} / {"remoteUrl"|"manifestUrl"|"url", "useMirror"}.
func channelAppImportSource(c *fiber.Ctx) (service.ChannelAppImportSource, func(), error) {
	cleanup := func() {}
	if strings.HasPrefix(strings.ToLower(c.Get(fiber.HeaderContentType)), fiber.MIMEMultipartForm) {
		path, err := saveChannelAppUpload(c)
		if err != nil {
			return service.ChannelAppImportSource{}, cleanup, err
		}
		return service.ChannelAppImportSource{ZipPath: path}, func() { _ = os.Remove(path) }, nil
	}
	if len(strings.TrimSpace(string(c.Body()))) == 0 {
		return service.ChannelAppImportSource{}, cleanup, nil
	}
	var payload struct {
		TemplateRef string                             `json:"templateRef"`
		Expected    *service.ChannelAppExpectedRelease `json:"expected"`
		BatchUpdate bool                               `json:"batchUpdate"`
		RemoteURL   string                             `json:"remoteUrl"`
		ManifestURL string                             `json:"manifestUrl"`
		URL         string                             `json:"url"`
		UseMirror   *bool                              `json:"useMirror"`
		SourceType  string                             `json:"sourceType"`
		RegistryID  string                             `json:"registryId"`
		ListingID   string                             `json:"listingId"`
	}
	if err := c.BodyParser(&payload); err != nil {
		return service.ChannelAppImportSource{}, cleanup, &service.ChannelAppInvalidError{Message: "请求体解析失败"}
	}
	remoteURL := strings.TrimSpace(payload.RemoteURL)
	if remoteURL == "" {
		remoteURL = strings.TrimSpace(payload.ManifestURL)
	}
	if remoteURL == "" {
		remoteURL = strings.TrimSpace(payload.URL)
	}
	return service.ChannelAppImportSource{
		TemplateRef: payload.TemplateRef,
		Expected:    payload.Expected,
		BatchUpdate: payload.BatchUpdate,
		RemoteURL:   remoteURL,
		UseMirror:   payload.UseMirror,
		SourceType:  payload.SourceType,
		RegistryID:  payload.RegistryID,
		ListingID:   payload.ListingID,
	}, cleanup, nil
}

func broadcastChannelAppChannels(c *fiber.Ctx, channelIDs []string) {
	broadcastChannelAppChannelsByUser(getCurUser(c), channelIDs)
}

func broadcastWorldChannelAppChange(c *fiber.Ctx, worldID, worldAppID string) {
	broadcastWorldChannelAppChangeByUser(getCurUser(c), worldID, worldAppID)
}

// The ByUser variants serve transports without a Fiber context (MCP).
func broadcastChannelAppChannelsByUser(user *model.UserModel, channelIDs []string) {
	_ = broadcastIFormSnapshotsForChannels(user, channelIDs)
}

func broadcastWorldChannelAppChangeByUser(user *model.UserModel, worldID, worldAppID string) {
	channels, err := service.ChannelAppAffectedChannels(worldID, worldAppID)
	if err == nil {
		broadcastChannelAppChannelsByUser(user, channels)
	}
}

func WorldChannelAppList(c *fiber.Ctx) error {
	items, err := service.ListWorldChannelApps(getCurUser(c).ID, c.Params("worldId"))
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	return c.JSON(fiber.Map{"items": items})
}

func WorldChannelAppImport(c *fiber.Ctx) error {
	source, cleanup, err := channelAppImportSource(c)
	defer cleanup()
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	item, err := service.ImportWorldChannelApp(c.UserContext(), getCurUser(c).ID, c.Params("worldId"), source)
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"item": item})
}

func WorldChannelAppGet(c *fiber.Ctx) error {
	item, err := service.GetWorldChannelApp(getCurUser(c).ID, c.Params("worldId"), c.Params("worldAppId"))
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	return c.JSON(fiber.Map{"item": item})
}

func WorldChannelAppPatch(c *fiber.Ctx) error {
	var patch service.WorldChannelAppPatch
	if err := c.BodyParser(&patch); err != nil {
		return wrapErrorStatus(c, fiber.StatusBadRequest, err, "请求体解析失败")
	}
	worldID, worldAppID := c.Params("worldId"), c.Params("worldAppId")
	item, err := service.PatchWorldChannelApp(getCurUser(c).ID, worldID, worldAppID, patch)
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	broadcastWorldChannelAppChange(c, worldID, worldAppID)
	return c.JSON(fiber.Map{"item": item})
}

func WorldChannelAppUpdateSource(c *fiber.Ctx) error {
	source, cleanup, err := channelAppImportSource(c)
	defer cleanup()
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	worldID, worldAppID := c.Params("worldId"), c.Params("worldAppId")
	item, err := service.UpdateWorldChannelAppSource(c.UserContext(), getCurUser(c).ID, worldID, worldAppID, source)
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	broadcastWorldChannelAppChange(c, worldID, worldAppID)
	return c.JSON(fiber.Map{"item": item})
}

func WorldChannelAppRemotePreview(c *fiber.Ctx) error {
	var payload struct {
		URL         string `json:"url"`
		RemoteURL   string `json:"remoteUrl"`
		ManifestURL string `json:"manifestUrl"`
		UseMirror   *bool  `json:"useMirror"`
	}
	if err := c.BodyParser(&payload); err != nil {
		return wrapErrorStatus(c, fiber.StatusBadRequest, err, "请求体解析失败")
	}
	rawURL := strings.TrimSpace(payload.URL)
	if rawURL == "" {
		rawURL = strings.TrimSpace(payload.RemoteURL)
	}
	if rawURL == "" {
		rawURL = strings.TrimSpace(payload.ManifestURL)
	}
	preview, err := service.PreviewWorldChannelAppRemote(c.UserContext(), getCurUser(c).ID, c.Params("worldId"), rawURL, payload.UseMirror)
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	return c.JSON(fiber.Map{"preview": preview})
}

func WorldChannelAppCheckUpdates(c *fiber.Ctx) error {
	var payload struct {
		WorldAppID string `json:"worldAppId"`
		UseMirror  *bool  `json:"useMirror"`
	}
	if len(strings.TrimSpace(string(c.Body()))) > 0 {
		if err := c.BodyParser(&payload); err != nil {
			return wrapErrorStatus(c, fiber.StatusBadRequest, err, "请求体解析失败")
		}
	}
	items, checked, failed, err := service.CheckWorldChannelAppUpdates(c.UserContext(), getCurUser(c).ID, c.Params("worldId"), payload.WorldAppID, payload.UseMirror)
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	return c.JSON(fiber.Map{"items": items, "checked": checked, "failed": failed})
}

func WorldChannelAppRollback(c *fiber.Ctx) error {
	worldID, worldAppID := c.Params("worldId"), c.Params("worldAppId")
	item, err := service.RollbackWorldChannelApp(getCurUser(c).ID, worldID, worldAppID)
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	broadcastWorldChannelAppChange(c, worldID, worldAppID)
	return c.JSON(fiber.Map{"item": item})
}

func WorldChannelAppDelete(c *fiber.Ctx) error {
	affected, err := service.DeleteWorldChannelApp(getCurUser(c).ID, c.Params("worldId"), c.Params("worldAppId"))
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	broadcastChannelAppChannels(c, affected)
	return c.JSON(fiber.Map{"message": "已卸载"})
}

func WorldChannelAppExport(c *fiber.Ctx) error {
	archive, filename, err := service.ExportWorldChannelApp(getCurUser(c).ID, c.Params("worldId"), c.Params("worldAppId"))
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	data, err := os.ReadFile(archive)
	if err != nil {
		return wrapErrorStatus(c, fiber.StatusNotFound, nil, "应用包文件不存在")
	}
	c.Set(fiber.HeaderContentType, "application/zip")
	c.Set(fiber.HeaderContentDisposition, `attachment; filename="`+filename+`"`)
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.Send(data)
}

// WorldChannelAppTokenReset issues the world app's external gateway token.
// The plaintext appears only in this response.
func WorldChannelAppTokenReset(c *fiber.Ctx) error {
	result, err := service.ResetWorldChannelAppToken(getCurUser(c).ID, c.Params("worldId"), c.Params("worldAppId"))
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(result)
}

func WorldChannelAppInstanceList(c *fiber.Ctx) error {
	items, err := service.ListChannelAppInstances(getCurUser(c).ID, c.Params("worldId"), c.Params("worldAppId"))
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	return c.JSON(fiber.Map{"items": items})
}

func WorldChannelAppInstanceCreate(c *fiber.Ctx) error {
	var request service.ChannelAppInstanceRequest
	if err := c.BodyParser(&request); err != nil {
		return wrapErrorStatus(c, fiber.StatusBadRequest, err, "请求体解析失败")
	}
	worldID := c.Params("worldId")
	item, err := service.CreateChannelAppInstance(getCurUser(c).ID, worldID, c.Params("worldAppId"), request)
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	if item.Scope == "world" {
		channels, _ := service.ChannelAppWorldChannelIDs(worldID)
		broadcastChannelAppChannels(c, channels)
	} else {
		broadcastChannelAppChannels(c, []string{item.OwnerChannelID})
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"item": item})
}

func WorldChannelAppInstanceDelete(c *fiber.Ctx) error {
	affected, err := service.DeleteChannelAppInstance(getCurUser(c).ID, c.Params("worldId"), c.Params("worldAppId"), c.Params("instanceId"))
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	broadcastChannelAppChannels(c, affected)
	return c.JSON(fiber.Map{"message": "已删除"})
}

// AdminChannelIFormTemplatePackage attaches a validated app package to a
// platform template (via multipart ZIP or JSON remote URL); worlds following the
// template switch code with it.
func AdminChannelIFormTemplatePackage(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	if !strings.HasPrefix(strings.ToLower(c.Get(fiber.HeaderContentType)), fiber.MIMEMultipartForm) {
		source, _, err := channelAppImportSource(c)
		if err != nil {
			return channelAppErrorResponse(c, err)
		}
		pkg, err := service.SetChannelIFormTemplatePackageFromURL(c.UserContext(), getCurUser(c).ID, c.Params("templateId"), source)
		if err != nil {
			if errors.Is(err, service.ErrChannelIFormTemplateMissing) {
				return wrapErrorStatus(c, fiber.StatusNotFound, nil, "模板不存在")
			}
			return channelAppErrorResponse(c, err)
		}
		return c.JSON(fiber.Map{"appId": pkg.AppID, "version": pkg.Version, "packageHash": pkg.Hash, "publicHash": pkg.PublicHash})
	}
	path, err := saveChannelAppUpload(c)
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	defer os.Remove(path)
	pkg, err := service.SetChannelIFormTemplatePackage(c.UserContext(), getCurUser(c).ID, c.Params("templateId"), path)
	if err != nil {
		if errors.Is(err, service.ErrChannelIFormTemplateMissing) {
			return wrapErrorStatus(c, fiber.StatusNotFound, nil, "模板不存在")
		}
		return channelAppErrorResponse(c, err)
	}
	return c.JSON(fiber.Map{"appId": pkg.AppID, "version": pkg.Version, "packageHash": pkg.Hash, "publicHash": pkg.PublicHash})
}

// AdminChannelIFormTemplateCreateFromPackage creates a platform app template
// directly from an uploaded ZIP or a remote URL, without a placeholder URL/HTML.
func AdminChannelIFormTemplateCreateFromPackage(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	if !strings.HasPrefix(strings.ToLower(c.Get(fiber.HeaderContentType)), fiber.MIMEMultipartForm) {
		source, _, err := channelAppImportSource(c)
		if err != nil {
			return channelAppErrorResponse(c, err)
		}
		template, pkg, err := service.CreateChannelIFormTemplateFromURL(c.UserContext(), getCurUser(c).ID, source)
		if err != nil {
			return channelAppErrorResponse(c, err)
		}
		return c.Status(fiber.StatusCreated).JSON(fiber.Map{"item": template, "appId": pkg.AppID, "version": pkg.Version})
	}
	path, err := saveChannelAppUpload(c)
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	defer os.Remove(path)
	template, pkg, err := service.CreateChannelIFormTemplateFromPackage(c.UserContext(), getCurUser(c).ID, path)
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"item": template, "appId": pkg.AppID, "version": pkg.Version})
}

func AdminChannelIFormTemplateRemotePreview(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	var payload struct {
		URL         string `json:"url"`
		RemoteURL   string `json:"remoteUrl"`
		ManifestURL string `json:"manifestUrl"`
		UseMirror   *bool  `json:"useMirror"`
	}
	if err := c.BodyParser(&payload); err != nil {
		return wrapErrorStatus(c, fiber.StatusBadRequest, err, "请求体解析失败")
	}
	rawURL := strings.TrimSpace(payload.URL)
	if rawURL == "" {
		rawURL = strings.TrimSpace(payload.RemoteURL)
	}
	if rawURL == "" {
		rawURL = strings.TrimSpace(payload.ManifestURL)
	}
	preview, err := service.PreviewPlatformTemplateRemote(c.UserContext(), rawURL, payload.UseMirror)
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	return c.JSON(fiber.Map{"preview": preview})
}

func AdminChannelIFormTemplateCheckUpdates(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	var payload struct {
		TemplateID string `json:"templateId"`
		UseMirror  *bool  `json:"useMirror"`
	}
	if len(strings.TrimSpace(string(c.Body()))) > 0 {
		if err := c.BodyParser(&payload); err != nil {
			return wrapErrorStatus(c, fiber.StatusBadRequest, err, "请求体解析失败")
		}
	}
	checked, failed, err := service.CheckPlatformTemplateAppUpdates(c.UserContext(), payload.TemplateID, payload.UseMirror)
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	return c.JSON(fiber.Map{"checked": checked, "failed": failed})
}

func AdminChannelIFormTemplateRollback(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	pkg, err := service.RollbackPlatformTemplatePackage(getCurUser(c).ID, c.Params("templateId"))
	if err != nil {
		if errors.Is(err, service.ErrChannelIFormTemplateMissing) {
			return wrapErrorStatus(c, fiber.StatusNotFound, nil, "模板不存在")
		}
		return channelAppErrorResponse(c, err)
	}
	return c.JSON(fiber.Map{"appId": pkg.AppID, "version": pkg.Version, "packageHash": pkg.Hash, "publicHash": pkg.PublicHash})
}

// AdminEmbedAssetProbe checks whether Channel App assets may be read directly
// from the current S3 public URL. It never changes configuration.
func AdminEmbedAssetProbe(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(service.ProbeEmbedAssetDelivery(c.UserContext()))
}
