package api

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"html"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"strings"
	"sync"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/compress"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/filesystem"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/spf13/afero"
	"github.com/valyala/fasthttp"

	"sealchat/model"
	"sealchat/service"
	"sealchat/service/perfprofiler"
	"sealchat/service/storage"
	"sealchat/utils"
)

var appConfig *utils.AppConfig
var configMutationMu sync.Mutex
var appFs afero.Fs
var agentCrawlGuideMarkdown string
var serveAppWithOptionalCertificateForInit = serveAppWithOptionalCertificate
var startOneBotReverseRuntimeForInit = startOneBotReverseRuntime

// SyncConfigToDB 将配置同步到数据库
func SyncConfigToDB(config *utils.AppConfig, source string) {
	if config == nil {
		return
	}

	configJSON, err := json.Marshal(config)
	if err != nil {
		log.Printf("[配置] 序列化配置失败: %v", err)
		return
	}

	note := ""
	switch source {
	case "file":
		note = "从配置文件同步"
	case "init":
		note = "初始安装"
	case "api":
		note = "通过 API 修改"
	}

	if err := model.SaveConfigVersion(string(configJSON), source, note); err != nil {
		log.Printf("[配置] 保存配置版本失败: %v", err)
	}
}

type listenMode int

const (
	listenIPv4 listenMode = iota
	listenIPv6
	listenDual
)

func extractPort(addr string) string {
	_, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return ""
	}
	return port
}

func stripIPv6Zone(host string) string {
	if idx := strings.LastIndex(host, "%"); idx >= 0 {
		return host[:idx]
	}
	return host
}

func classifyListenMode(host string) listenMode {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" || trimmed == "0.0.0.0" {
		return listenDual
	}
	if ip := net.ParseIP(stripIPv6Zone(trimmed)); ip != nil {
		if ip.To4() != nil {
			return listenIPv4
		}
		return listenIPv6
	}
	return listenIPv4
}

func updateSingleDomainPort(domain, newPort string) (string, bool) {
	trimmed := strings.TrimSpace(domain)
	if trimmed == "" {
		return "", false
	}

	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		parsed, err := url.Parse(trimmed)
		if err != nil || parsed.Host == "" {
			return domain, false
		}
		host := parsed.Hostname()
		if host == "" {
			return domain, false
		}
		parsed.Host = utils.FormatHostPort(host, newPort)
		return parsed.String(), true
	}

	host, _, err := net.SplitHostPort(trimmed)
	if err == nil {
		if host == "" {
			host = "127.0.0.1"
		}
		return utils.FormatHostPort(host, newPort), true
	}
	return utils.FormatHostPort(trimmed, newPort), true
}

func updateDomainPort(domain, newPort string) (string, bool) {
	if strings.TrimSpace(newPort) == "" {
		return domain, false
	}
	domains := utils.DomainList(domain)
	if len(domains) == 0 {
		return utils.FormatHostPort("127.0.0.1", newPort), true
	}
	updated := make([]string, 0, len(domains))
	for _, item := range domains {
		value, ok := updateSingleDomainPort(item, newPort)
		if !ok {
			return domain, false
		}
		updated = append(updated, value)
	}
	return strings.Join(updated, ";"), true
}

func buildIndexPaths(webURL string) []string {
	webRoot := normalizeWebRoot(webURL)
	if webRoot == "/" {
		return []string{"/", "/index.html"}
	}
	paths := []string{webRoot}
	paths = append(paths, webRoot+"/")
	paths = append(paths, path.Join(webRoot, "index.html"))
	return paths
}

func buildObserverPrintPaths(webURL string) []string {
	paths := []string{"/ob-print/:slug"}
	webRoot := strings.TrimSpace(webURL)
	if webRoot == "" {
		return paths
	}
	if !strings.HasPrefix(webRoot, "/") {
		webRoot = "/" + webRoot
	}
	webRoot = strings.TrimRight(webRoot, "/")
	if webRoot == "" || webRoot == "/" {
		return paths
	}
	paths = append(paths, path.Join(webRoot, "ob-print", ":slug"))
	return paths
}

func buildAgentAccessPaths(webURL string) []string {
	paths := []string{"/ob-print/v1/:token"}
	webRoot := strings.TrimSpace(webURL)
	if webRoot == "" {
		return paths
	}
	if !strings.HasPrefix(webRoot, "/") {
		webRoot = "/" + webRoot
	}
	webRoot = strings.TrimRight(webRoot, "/")
	if webRoot == "" || webRoot == "/" {
		return paths
	}
	paths = append(paths, path.Join(webRoot, "ob-print", "v1", ":token"))
	return paths
}

func buildAgentGuidePaths(webURL string) []string {
	paths := []string{"/ob-print/v1/docs"}
	webRoot := strings.TrimSpace(webURL)
	if webRoot == "" {
		return paths
	}
	if !strings.HasPrefix(webRoot, "/") {
		webRoot = "/" + webRoot
	}
	webRoot = strings.TrimRight(webRoot, "/")
	if webRoot == "" || webRoot == "/" {
		return paths
	}
	return append(paths, path.Join(webRoot, "ob-print", "v1", "docs"))
}

func normalizeWebRoot(webURL string) string {
	webRoot := strings.TrimSpace(webURL)
	if webRoot == "" {
		return "/"
	}
	if !strings.HasPrefix(webRoot, "/") {
		webRoot = "/" + webRoot
	}
	// Collapse consecutive leading slashes to prevent protocol-relative URLs (e.g. "//evil.com")
	for strings.HasPrefix(webRoot, "//") {
		webRoot = webRoot[1:]
	}
	webRoot = strings.TrimRight(webRoot, "/")
	if webRoot == "" {
		return "/"
	}
	return webRoot
}

func joinWebPath(webURL string, elem ...string) string {
	parts := append([]string{normalizeWebRoot(webURL)}, elem...)
	joined := path.Join(parts...)
	if !strings.HasPrefix(joined, "/") {
		return "/" + joined
	}
	return joined
}

func applyPageTitleToIndex(htmlSource string, title string) string {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return htmlSource
	}
	start := strings.Index(htmlSource, "<title>")
	if start == -1 {
		return htmlSource
	}
	end := strings.Index(htmlSource[start:], "</title>")
	if end == -1 {
		return htmlSource
	}
	end += start
	escapedTitle := html.EscapeString(trimmed)
	return htmlSource[:start+len("<title>")] + escapedTitle + htmlSource[end:]
}

func applyFaviconToIndex(htmlSource string, attachmentID string, webURL string) string {
	trimmed := strings.TrimPrefix(strings.TrimSpace(attachmentID), "id:")
	if trimmed != "" {
		iconURL := joinWebPath(webURL, "api/v1/attachment", url.PathEscape(trimmed)) + "?v=" + url.QueryEscape(trimmed)
		return strings.ReplaceAll(htmlSource, `href="/favicon.ico"`, `href="`+html.EscapeString(iconURL)+`"`)
	}
	webRoot := normalizeWebRoot(webURL)
	if webRoot != "/" {
		newHref := webRoot + "/favicon.ico"
		return strings.ReplaceAll(htmlSource, `href="/favicon.ico"`, `href="`+html.EscapeString(newHref)+`"`)
	}
	return htmlSource
}

func applyBasePathToIndex(htmlSource string, webURL string) string {
	webRoot := normalizeWebRoot(webURL)
	base := ""
	if webRoot != "/" {
		base = webRoot
	}
	baseJSON, err := json.Marshal(base)
	if err != nil {
		return htmlSource
	}
	script := "<script>window.__SEALCHAT_BASE__=" + string(baseJSON) + ";</script>"
	headStart := strings.Index(htmlSource, "<head>")
	if headStart == -1 {
		return htmlSource
	}
	insertAt := headStart + len("<head>")
	return htmlSource[:insertAt] + script + htmlSource[insertAt:]
}

const (
	frontendIndexCacheControl = "no-cache"
	frontendAssetCacheControl = "public, max-age=31536000, immutable"
	frontendShortCacheControl = "public, max-age=300"
)

func frontendCompressMiddleware(webURL string) fiber.Handler {
	apiPrefix := joinWebPath(webURL, "api/v1")
	return compress.New(compress.Config{
		Level: compress.LevelBestSpeed,
		Next: func(c *fiber.Ctx) bool {
			p := c.Path()
			return strings.HasPrefix(p, apiPrefix+"/audio/stream") ||
				strings.HasPrefix(p, apiPrefix+"/attachment/") ||
				strings.HasPrefix(p, apiPrefix+"/attachments") ||
				strings.HasPrefix(p, apiPrefix+"/gallery/thumbs")
		},
	})
}

func frontendCacheControl(value string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if err := c.Next(); err != nil {
			return err
		}
		if c.Response().StatusCode() < fiber.StatusBadRequest {
			c.Set(fiber.HeaderCacheControl, value)
		}
		return nil
	}
}

func strongETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

func matchETag(headerValue string, etagValue string) bool {
	for _, item := range strings.Split(headerValue, ",") {
		token := strings.TrimSpace(item)
		if token == "*" || token == etagValue || strings.TrimPrefix(token, "W/") == etagValue {
			return true
		}
	}
	return false
}

func renderIndexHTML(c *fiber.Ctx, indexHTML []byte, config *utils.AppConfig) error {
	page := string(indexHTML)
	if config != nil {
		page = applyPageTitleToIndex(page, config.PageTitle)
		page = applyFaviconToIndex(page, config.FaviconAttachmentID, config.WebUrl)
		page = applyBasePathToIndex(page, config.WebUrl)
	}
	body := []byte(page)
	etagValue := strongETag(body)

	c.Set(fiber.HeaderContentType, "text/html; charset=utf-8")
	c.Set(fiber.HeaderCacheControl, frontendIndexCacheControl)
	c.Set(fiber.HeaderETag, etagValue)
	c.Set(fiber.HeaderVary, fiber.HeaderAcceptEncoding)
	if matchETag(c.Get(fiber.HeaderIfNoneMatch), etagValue) {
		return c.SendStatus(fiber.StatusNotModified)
	}
	return c.Status(http.StatusOK).Send(body)
}

func normalizeTrustedProxies(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func resolveFiberProxyConfig(cfg *utils.AppConfig) (string, bool, []string) {
	if cfg == nil {
		return "", false, nil
	}
	trusted := normalizeTrustedProxies(cfg.Proxy.TrustedProxies)
	if len(trusted) == 0 {
		return "", false, nil
	}
	header := strings.TrimSpace(cfg.Proxy.ProxyHeader)
	if header == "" {
		header = fiber.HeaderXForwardedFor
	}
	return header, true, trusted
}

func registerFrontendStaticRoutes(app *fiber.App, webURL string, uiStatic fs.FS, indexHandler fiber.Handler) {
	if indexHandler != nil {
		for _, routePath := range buildIndexPaths(webURL) {
			app.Get(routePath, indexHandler)
		}
	}

	app.Use(joinWebPath(webURL, "assets"), frontendCacheControl(frontendAssetCacheControl), filesystem.New(filesystem.Config{
		Root:       http.FS(uiStatic),
		PathPrefix: "ui/dist/assets",
	}))

	app.Use(normalizeWebRoot(webURL), frontendCacheControl(frontendShortCacheControl), filesystem.New(filesystem.Config{
		Root:       http.FS(uiStatic),
		PathPrefix: "ui/dist",
	}))
}

func Init(config *utils.AppConfig, uiStatic fs.FS) error {
	appConfig = config
	service.SetChannelIFormStorageGCNotifier(broadcastEmbedStorageGCEvent)
	service.SetChannelAppForegroundActionPort(channelAppForegroundPort{})
	service.SetChannelAppNotifier(channelAppNotifier{})
	corsConfig := cors.New(cors.Config{
		AllowMethods:     "GET, POST, PUT, PATCH, DELETE, OPTIONS",
		AllowHeaders:     "Origin, Content-Type, Accept, Authorization, ObjectId, X-SealChat-Device-ID, Last-Event-ID",
		ExposeHeaders:    "Content-Length, X-Access-Token-Refresh",
		MaxAge:           3600,
		AllowOrigins:     "",
		AllowCredentials: true,
		AllowOriginsFunc: func(origin string) bool {
			return origin != ""
		},
	})

	appFs = afero.NewOsFs()

	imageLimitBytes := int(config.ImageSizeLimit * 1024)
	audioLimitBytes := int(config.Audio.MaxUploadSizeMB * 1024 * 1024)
	bodyLimit := imageLimitBytes
	if audioLimitBytes > bodyLimit {
		bodyLimit = audioLimitBytes
	}
	if bodyLimit < 32*1024*1024 {
		bodyLimit = 32 * 1024 * 1024
	}
	proxyHeader, enableTrustedProxyCheck, trustedProxies := resolveFiberProxyConfig(config)

	app := fiber.New(fiber.Config{
		BodyLimit:               bodyLimit,
		ProxyHeader:             proxyHeader,
		EnableTrustedProxyCheck: enableTrustedProxyCheck,
		TrustedProxies:          trustedProxies,
	})
	app.Server().HeaderReceived = func(header *fasthttp.RequestHeader) fasthttp.RequestConfig {
		requestURI := string(header.RequestURI())
		if strings.SplitN(requestURI, "?", 2)[0] == joinWebPath(config.WebUrl, "api/v1/mcp/uploads") {
			limit := int64(bodyLimit)
			for _, profile := range []string{"attachment", "audio", "theater_media", "text", "channel_app"} {
				maxBytes, _, _ := service.MCPUploadLimits(*config, profile)
				headroom := int64(1 << 20)
				if profile == "channel_app" {
					// Same multipart headroom as the native channel app upload route.
					headroom = channelAppUploadRequestLimit - service.EmbedPackageZipMaxBytes
				}
				if maxBytes+headroom > limit {
					limit = maxBytes + headroom
				}
			}
			return fasthttp.RequestConfig{MaxRequestBodySize: int(limit)}
		}
		if strings.Contains(requestURI, "/api/v1/worlds/") && strings.Contains(requestURI, "/theater/packages/import") {
			return fasthttp.RequestConfig{MaxRequestBodySize: service.TheaterPackageRequestBodyLimit()}
		}
		if isChannelAppExternalPath(requestURI) {
			return fasthttp.RequestConfig{MaxRequestBodySize: service.ChannelAppExternalMaxBytes}
		}
		if isChannelAppUploadPath(requestURI) && int(channelAppUploadRequestLimit) > bodyLimit {
			return fasthttp.RequestConfig{MaxRequestBodySize: int(channelAppUploadRequestLimit)}
		}
		return fasthttp.RequestConfig{MaxRequestBodySize: bodyLimit}
	}
	app.Use(certificateHTTPRedirectMiddleware(config))
	app.Use(recover.New())
	app.Use(logger.New())
	qos := newHTTPQoS(config.WebUrl, config.QoS)
	app.Use(qos.middleware)
	bindMCPRoutes(app, config.WebUrl)
	app.Use(corsConfig)
	app.Use(frontendCompressMiddleware(config.WebUrl))
	bindAppNotificationRoutes(app, config.WebUrl)

	v1 := app.Group(joinWebPath(config.WebUrl, "api/v1"))
	v1.Post("/user-signup", UserSignup)
	v1.Post("/user-signin", UserSignin)
	v1.Post("/auth/quick-login/check", QuickLoginCheck)
	v1.Post("/auth/quick-login/request", QuickLoginRequest)
	v1.Post("/auth/quick-login/poll", QuickLoginPoll)
	v1.Get("/captcha/new", CaptchaNew)
	v1.Get("/captcha/:id.png", CaptchaImage)
	v1.Get("/captcha/:id/reload", CaptchaReload)
	v1.Post("/captcha/cap/:scene/challenge", CaptchaCapChallenge)
	v1.Post("/captcha/cap/:scene/redeem", CaptchaCapRedeem)

	// Email auth routes (public)
	v1.Post("/email-auth/signup-code", EmailAuthSignupCodeSend)
	v1.Post("/email-auth/signup", EmailAuthSignupWithCode)
	v1.Post("/register-invite/verify", RegisterInviteVerify)
	v1.Post("/password-reset/verify", EmailAuthPasswordResetVerify)
	v1.Post("/password-reset/request", EmailAuthPasswordResetRequest)
	v1.Post("/password-reset/confirm", EmailAuthPasswordResetConfirm)

	v1.Get("/config", OptionalSignCheckMiddleware, ConfigGetHandler)
	v1.Get("/ui-customizations/runtime", OptionalSignCheckMiddleware, uiCustomizationRuntime)
	v1.Get("/text-effect-templates/runtime", OptionalSignCheckMiddleware, textEffectTemplateRuntime)
	BindTTSPublicRoutes(v1)
	v1.Get("/public/worlds/:worldId", WorldPublicDetail)
	v1.Get("/public/ob/:slug", WorldPublicObserverResolveHandler)
	v1.Get("/public/ob/channels/:channelId/messages/search", ChannelMessageSearchObserver)
	v1.Get("/public/ob/channels/:channelId/messages/search/refine", ChannelMessageSearchRefineObserver)
	v1.Get("/public/ob/channels/:channelId/sticky-notes", ObserverStickyNoteList)
	v1.Get("/public/ob/channels/:channelId/presentation", viewerPresentation)
	v1.Get("/public/ob/channels/:channelId/presentation/effects/:execution", viewerPresentation)
	v1.Get("/public/ob/channels/:channelId/presentation/effects/:execution/media/:id", viewerPresentation)
	v1.Get("/public/ob/channels/:channelId/presentation/assets/:kind/:id", viewerPresentation)
	v1.Get("/public/ob/channels/:channelId/sticky-note-folders", ObserverStickyNoteFolderList)
	v1.Get("/public/ob/channels/:channelId/images", ObserverChannelImagesList)
	v1.Get("/public/ob/channels/:channelId/speaker-options", ObserverChannelSpeakerOptions)
	v1.Get("/public/ob/channels/:channelId/battle-reports", ObserverBattleReportList)
	v1.Get("/public/ob/channels/:channelId/battle-reports/:reportId", ObserverBattleReportGet)
	v1.Get("/public/ob/channels/:channelId/battle-reports/:reportId/jump-target", ObserverBattleReportJumpTarget)
	v1.Get("/public/ob/channels/:channelId/iforms", ObserverChannelIFormList)
	v1.Get("/battle-reports/:reportId/jump-target", BattleReportJumpTarget)
	BindTheaterObserverRoutes(v1)
	BindPublicTheaterReplayRoutes(v1)
	v1.Get("/public/worlds/:worldId/keywords", WorldKeywordPublicListHandler)
	v1.Get("/public/worlds/:worldId/keywords/effective", EffectiveWorldKeywordPublicListHandler)
	v1.Get("/public/worlds/:worldId/keywords/categories", WorldKeywordPublicCategoriesHandler)
	for _, routePath := range buildObserverPrintPaths(config.WebUrl) {
		pathCopy := routePath
		app.Get(pathCopy, ObserverPrintPageHandler)
	}
	for _, routePath := range buildAgentGuidePaths(config.WebUrl) {
		pathCopy := routePath
		app.Get(pathCopy, AgentCrawlGuideHandler)
	}
	for _, routePath := range buildAgentAccessPaths(config.WebUrl) {
		pathCopy := routePath
		app.Get(pathCopy, AgentAccessHandler)
	}

	v1.Get("/attachment/:id", AttachmentGet)
	v1.Get("/attachment/:id/thumb", AttachmentThumb)

	// External webhook API (channelId + token auth) - 必须在 v1Auth 之前定义
	v1.Get("/webhook/channels/:channelId/changes", WebhookAuthMiddleware, WebhookChanges)
	v1.Get("/webhook/channels/:channelId/digests", WebhookAuthMiddleware, WebhookDigestList)
	v1.Get("/webhook/channels/:channelId/digests/latest", WebhookAuthMiddleware, WebhookDigestLatest)
	v1.Get("/webhook/worlds/:worldId/digests", WebhookWorldDigestList)
	v1.Get("/webhook/worlds/:worldId/digests/latest", WebhookWorldDigestLatest)
	v1.Post("/webhook/channels/:channelId/messages", WebhookAuthMiddleware, WebhookMessages)
	// 必须在 v1Auth.Use(SignCheckMiddleware) 之前注册。
	// Fiber 同前缀 group middleware 会按注册顺序吞掉后续路由；若放在后面，playToken 请求会先被 SignCheckMiddleware 拦成 401。
	v1.Get("/audio/stream/:id", OptionalSignCheckMiddleware, qos.assetMiddleware, AudioAssetStream)
	// 平台字体会被嵌入页直接拉取，必须在 v1Auth.Use(SignCheckMiddleware) 之前注册。
	// 若放在后面，iframe / 外部嵌入场景会先被 SignCheckMiddleware 拦成 401。
	v1.Get("/platform-fonts", PlatformFontListPublicHandler)
	v1.Get("/platform-fonts/:id/meta", PlatformFontMetaHandler)
	v1.Get("/platform-fonts/:id/file", PlatformFontFileHandler)
	v1.Get("/platform-fonts/:id/subset-manifest", PlatformFontSubsetManifestHandler)
	v1.Get("/platform-fonts/:id/subset/*", PlatformFontSubsetFileHandler)
	// Embed SDK 只提供静态客户端代码，不读取用户数据，保持无鉴权。
	v1.Get("/channel-embed-sdk.js", ChannelEmbedSDKHandler)
	// SealChat Connect 外站授权入口与 code 兑换由浏览器跳转 / 外站后端直接调用，不走 SignCheck。
	bindExternalAuthPublicRoutes(v1)
	// Builtin channel tools stay outside frontend bundle and are opened only on
	// the browser's explicit iframe request.
	v1.Get("/channel-embed-tools/builtin/:key/assets/*", ChannelIFormBuiltinAsset)
	// Channel App public frontend trees, managed documents, pinned libraries
	// and SDK are read by opaque-origin iframes without cookies.
	bindEmbedAssetPublicRoutes(v1, uiStatic)
	// Channel App external gateway: the world app token is the only
	// credential, so these routes must stay ahead of SignCheckMiddleware.
	bindChannelAppExternalRoutes(v1)

	bindLogProjectRoutes(v1)
	v1Auth := v1.Group("")
	v1Auth.Use(SignCheckMiddleware)
	bindUICustomizationRoutes(v1Auth)
	bindTextEffectTemplateRoutes(v1Auth)
	bindPersonalAPIKeyRoutes(v1Auth)
	bindMCPOAuthConsentRoutes(v1Auth)
	bindExternalAuthUserRoutes(v1Auth)
	v1Auth.Post("/user-password-change", UserChangePassword)
	v1Auth.Get("/user-info", UserInfo)
	v1Auth.Post("/user-info-update", UserInfoUpdate)
	v1Auth.Get("/user-lookup", UserLookup)
	v1Auth.Post("/user-emoji-add", UserEmojiAdd)
	v1Auth.Post("/user-reaction-emoji-add", UserReactionEmojiAdd)
	v1Auth.Get("/user-emoji-list", UserEmojiList)
	v1Auth.Post("/user-emoji-delete", UserEmojiDelete)
	v1Auth.Patch("/user-emoji/:id", UserEmojiUpdate)

	// Email auth routes (authenticated)
	v1Auth.Post("/email-auth/bind-code", EmailAuthBindCodeSend)
	v1Auth.Post("/email-auth/bind-confirm", EmailAuthBindConfirm)

	// User preferences
	v1Auth.Get("/user/preferences", UserPreferencesGet)
	v1Auth.Post("/user/preferences", UserPreferencesUpsert)
	v1Auth.Get("/app-notification/settings", AppNotificationSettingsGet)
	v1Auth.Put("/app-notification/settings", AppNotificationSettingsPut)
	v1Auth.Post("/app-notification/server-chan/test", AppNotificationServerChanTest)
	v1Auth.Post("/app-notification/bark/test", AppNotificationBarkTest)
	v1Auth.Post("/app-notification/meow/test", AppNotificationMeowTest)
	v1Auth.Post("/app-notification/manual-code", AppNotificationManualCodeCreate)
	v1Auth.Get("/user/ai-profiles", UserAIProfilesGet)
	v1Auth.Post("/user/ai-profiles", UserAIProfilesUpsert)

	// User input stats
	v1Auth.Get("/user/input-stats/overview", UserInputStatsOverview)
	v1Auth.Get("/user/input-stats/by-world", UserInputStatsByWorld)
	v1Auth.Get("/user/input-stats/by-channel", UserInputStatsByChannel)
	v1Auth.Get("/user/input-stats/timeline", UserInputStatsTimeline)
	v1Auth.Get("/user/input-stats/sessions", UserInputStatsSessions)
	v1Auth.Get("/user/input-stats/heroes", UserInputStatsHeroes)
	v1Auth.Get("/user/input-stats/heroes/active-days", UserInputStatsHeroesActiveDays)

	v1Auth.Get("/gallery/collections", GalleryCollectionsList)
	v1Auth.Post("/gallery/collections", GalleryCollectionCreate)
	v1Auth.Patch("/gallery/collections/:id", GalleryCollectionUpdate)
	v1Auth.Delete("/gallery/collections/:id", GalleryCollectionDelete)

	v1Auth.Get("/gallery/items", GalleryItemsList)
	v1Auth.Post("/gallery/items/upload", GalleryItemsUpload)
	v1Auth.Patch("/gallery/items/:id", GalleryItemUpdate)
	v1Auth.Post("/gallery/items/delete", GalleryItemsDelete)

	v1Auth.Get("/gallery/search", GallerySearch)

	v1Auth.Get("/timeline-list", TimelineList)
	v1Auth.Post("/timeline-mark-read", TimelineMarkRead)
	v1Auth.Get("/lobby-announcements", LobbyAnnouncementListHandler)
	v1Auth.Get("/lobby-announcements/pending-popup", LobbyAnnouncementPendingPopupHandler)
	v1Auth.Post("/lobby-announcements/:announcementId/mark-popup", LobbyAnnouncementMarkPopupHandler)
	v1Auth.Post("/admin/lobby-announcements", LobbyAnnouncementCreateHandler)
	v1Auth.Patch("/admin/lobby-announcements/:announcementId", LobbyAnnouncementUpdateHandler)
	v1Auth.Delete("/admin/lobby-announcements/:announcementId", LobbyAnnouncementDeleteHandler)

	v1Auth.Post("/upload", Upload)
	v1Auth.Post("/upload-quick", UploadQuick)
	v1Auth.Get("/attachments-list", AttachmentList)

	v1Auth.Post("/attachment-upload", AttachmentUploadTempFile)
	v1Auth.Post("/channel-extension/attachments/:action", ChannelAttachmentAction)
	v1Auth.Post("/cursor-assets", CursorAssetUploadHandler)
	v1Auth.Post("/attachment-upload-quick", AttachmentUploadQuick)
	v1Auth.Post("/attachment-import-from-url", AttachmentImportFromURL)
	v1Auth.Post("/attachment-confirm", AttachmentSetConfirm)
	v1Auth.Post("/attachments-delete", AttachmentDelete)
	v1Auth.Get("/attachment/:id/meta", AttachmentMeta)

	v1Auth.Get("/channel-identities", ChannelIdentityList)
	v1Auth.Get("/channel-identities/:id", ChannelIdentityGet)
	v1Auth.Post("/channel-identities", ChannelIdentityCreate)
	v1Auth.Put("/channel-identities/:id", ChannelIdentityUpdate)
	v1Auth.Put("/channel-identities/:id/shared-theater-presentation", SharedChannelIdentityTheaterPresentationSet)
	v1Auth.Put("/channel-identities/:id/chat-skin", ChannelIdentityChatSkinSet)
	v1Auth.Post("/channel-identities/:id/replace-temporary", ChannelIdentityReplaceTemporary)
	v1Auth.Delete("/channel-identities/:id", ChannelIdentityDelete)
	v1Auth.Post("/worlds/:worldId/theater-presentations/resolve", WorldTheaterPresentationsResolve)
	v1Auth.Post("/channels/:channelId/channel-identity-avatar-reissue", ChannelIdentityAvatarReissue)
	v1Auth.Post("/channels/:channelId/theater-appearance-assets", TheaterAppearanceAssetUpload)
	v1Auth.Post("/channels/:channelId/theater-appearance-assets/import", TheaterAppearanceAssetImport)
	v1Auth.Post("/channels/:channelId/theater-appearance-assets/import-s3", TheaterAppearanceAssetImportS3)
	v1Auth.Get("/channels/:channelId/theater-appearance-assets/:assetId", qos.assetMiddleware, TheaterAppearanceAssetGet)
	v1Auth.Delete("/channels/:channelId/theater-appearance-assets/:assetId", TheaterAppearanceAssetDelete)
	v1Auth.Get("/channel-identity-variants", ChannelIdentityVariantList)
	v1Auth.Get("/channel-identity-variants/:id", ChannelIdentityVariantGet)
	v1Auth.Post("/channel-identity-variants", ChannelIdentityVariantCreate)
	v1Auth.Put("/channel-identity-variants/:id", ChannelIdentityVariantUpdate)
	v1Auth.Put("/channel-identity-variants/:id/chat-skin", ChannelIdentityVariantChatSkinSet)
	v1Auth.Delete("/channel-identity-variants/:id", ChannelIdentityVariantDelete)
	v1Auth.Post("/channel-identity-variants/reorder", ChannelIdentityVariantReorder)
	v1Auth.Put("/channels/:channelId/identity-mode-config", ChannelIdentityModeConfigUpsert)
	v1Auth.Get("/ai/capabilities", AICapabilitiesGet)
	v1Auth.Post("/ai/tasks/:featureKey", AITaskRun)
	v1Auth.Post("/channel-identities/:id/bind-character-card", ChannelIdentityBindCharacterCard)
	v1Auth.Post("/channel-identities/:id/unbind-character-card", ChannelIdentityUnbindCharacterCard)

	v1Auth.Get("/character-cards", CharacterCardList)
	v1Auth.Post("/character-cards", CharacterCardCreate)
	v1Auth.Get("/character-cards/:id", CharacterCardGet)
	v1Auth.Put("/character-cards/:id", CharacterCardUpdate)
	v1Auth.Delete("/character-cards/:id", CharacterCardDelete)
	v1Auth.Get("/character-card-templates", CharacterCardTemplateList)
	v1Auth.Post("/character-card-templates", CharacterCardTemplateCreate)
	v1Auth.Put("/character-card-templates/:id", CharacterCardTemplateUpdate)
	v1Auth.Post("/character-card-templates/:id/replace-references", CharacterCardTemplateReplaceReferences)
	v1Auth.Delete("/character-card-templates/:id", CharacterCardTemplateDelete)
	v1Auth.Post("/character-card-templates/:id/set-default", CharacterCardTemplateSetDefault)
	v1Auth.Post("/worlds/:worldId/character-card-templates/:templateId/share", WorldCharacterCardTemplateShareHandler)
	v1Auth.Delete("/worlds/:worldId/character-card-templates/:templateId/share", WorldCharacterCardTemplateUnshareHandler)
	v1Auth.Get("/character-card-template-bindings", CharacterCardTemplateBindingList)
	v1Auth.Post("/character-card-template-bindings/upsert", CharacterCardTemplateBindingUpsert)
	v1Auth.Get("/character-card-avatar-bindings", CharacterCardAvatarBindingList)
	v1Auth.Post("/character-card-avatar-bindings/upsert", CharacterCardAvatarBindingUpsert)
	v1Auth.Delete("/character-card-avatar-bindings", CharacterCardAvatarBindingDelete)
	v1Auth.Post("/character-card-avatar-bindings/migrate-legacy", CharacterCardAvatarBindingMigrateLegacy)

	v1Auth.Get("/channel-identity-folders", ChannelIdentityFolderList)
	v1Auth.Post("/channel-identity-folders", ChannelIdentityFolderCreate)
	v1Auth.Put("/channel-identity-folders/:id", ChannelIdentityFolderUpdate)
	v1Auth.Delete("/channel-identity-folders/:id", ChannelIdentityFolderDelete)
	v1Auth.Post("/channel-identity-folders/:id/favorite", ChannelIdentityFolderToggleFavorite)
	v1Auth.Post("/channel-identity-folders/assign", ChannelIdentityFolderAssign)

	diceMacros := v1Auth.Group("/channels/:channelId/dice-macros")
	diceMacros.Get("/", ChannelDiceMacroList)
	diceMacros.Post("/", ChannelDiceMacroCreate)
	diceMacros.Put("/:macroId", ChannelDiceMacroUpdate)
	diceMacros.Delete("/:macroId", ChannelDiceMacroDelete)
	diceMacros.Post("/import", ChannelDiceMacroImport)

	v1Auth.Get("/channels/:channelId/messages/search", ChannelMessageSearch)
	v1Auth.Get("/channels/:channelId/messages/search/refine", ChannelMessageSearchRefine)
	v1Auth.Post("/messages/:messageId/reactions", MessageReactionAdd)
	v1Auth.Delete("/messages/:messageId/reactions", MessageReactionRemove)
	v1Auth.Get("/messages/:messageId/reactions", MessageReactionList)
	v1Auth.Get("/messages/:messageId/reactions/users", MessageReactionUsers)
	v1Auth.Get("/channels/:channelId/images", ChannelImagesList)
	v1Auth.Get("/channels/:channelId/image-layouts", ChannelImageLayoutsGet)
	v1Auth.Post("/channels/:channelId/messages/:messageId/image-layouts", ChannelMessageImageLayoutsSave)
	v1Auth.Get("/channels/:channelId/mentionable-members", ChannelMentionableMembers)
	v1Auth.Get("/channels/:channelId/mentionable-members-all", ChannelMentionableMembersAll)
	v1Auth.Get("/channels/:channelId/whisper-candidates", ChannelWhisperCandidates)

	// Sticky Note routes
	BindStickyNoteRoutes(v1Auth)
	BindWorldTheaterRoutes(v1Auth)
	BindTheaterAudioRoutes(v1Auth)
	BindTTSRoutes(v1Auth)

	// Channel webhook integrations (admin-only in channel)
	webhookIntegrations := v1Auth.Group("/channels/:channelId/webhook-integrations")
	webhookIntegrations.Get("/", WebhookIntegrationList)
	webhookIntegrations.Post("/", WebhookIntegrationCreate)
	webhookIntegrations.Post("/:id/rotate", WebhookIntegrationRotate)
	webhookIntegrations.Post("/:id/revoke", WebhookIntegrationRevoke)

	// Digest push settings (reuse original UI entry position, replace capability semantics)
	v1Auth.Get("/channels/:channelId/digest-push", DigestPushSettingsGet)
	v1Auth.Post("/channels/:channelId/digest-push", DigestPushSettingsUpsert)
	v1Auth.Delete("/channels/:channelId/digest-push", DigestPushSettingsDelete)
	v1Auth.Post("/channels/:channelId/digest-push/test", DigestPushTest)
	BindWorldGlassRoutes(v1Auth)
	bindChannelWorkbenchRoutes(v1Auth)
	v1Auth.Get("/worlds/:worldId/digest-push", WorldDigestPushSettingsGet)
	v1Auth.Post("/worlds/:worldId/digest-push", WorldDigestPushSettingsUpsert)
	v1Auth.Delete("/worlds/:worldId/digest-push", WorldDigestPushSettingsDelete)
	v1Auth.Post("/worlds/:worldId/digest-push/test", WorldDigestPushTest)
	v1Auth.Get("/worlds/:worldId/digest-integrations", WorldDigestIntegrationList)
	v1Auth.Post("/worlds/:worldId/digest-integrations", WorldDigestIntegrationCreate)
	v1Auth.Post("/worlds/:worldId/digest-integrations/:id/rotate", WorldDigestIntegrationRotate)
	v1Auth.Post("/worlds/:worldId/digest-integrations/:id/revoke", WorldDigestIntegrationRevoke)

	v1Auth.Get("/commands", func(c *fiber.Ctx) error {
		m := map[string](map[string]string){}
		commandTips.Range(func(key string, value map[string]string) bool {
			m[key] = value
			return true
		})
		return c.Status(http.StatusOK).JSON(m)
	})
	uploadRoot := strings.TrimSpace(config.Storage.Local.UploadDir)
	if uploadRoot == "" {
		uploadRoot = "./data/upload"
	}
	v1Auth.Use("/attachments", qos.assetMiddleware, func(c *fiber.Ctx) error {
		_, token, _ := strings.Cut(string(c.Request().URI().Path()), "/attachments/")
		if token == "" || !legacyAttachmentAllowed(c, token) {
			return c.SendStatus(fiber.StatusNotFound)
		}
		return c.Next()
	})
	v1Auth.Static("/attachments", uploadRoot)
	v1Auth.Get("/gallery/thumbs/:filename", qos.assetMiddleware, GalleryThumbServe)

	v1Auth.Get("/status", StatusAccessMiddleware, StatusLatest)
	v1Auth.Get("/status/history", StatusAccessMiddleware, StatusHistory)

	audio := v1Auth.Group("/audio")
	audio.Get("/library/settings", AudioLibrarySettingsGet)
	audio.Put("/library/settings", AudioLibrarySettingsPut)
	audio.Get("/library/s3/prefixes", AudioLibraryS3Prefixes)
	audio.Get("/library/assets", AudioLibraryS3Assets)
	audio.Get("/library/assets/selector", AudioLibraryS3SelectorAssets)
	audio.Post("/library/assets/resolve", AudioLibraryResolveAssets)
	audio.Post("/library/play-token", AudioLibraryPlayToken)
	audioAdminLibrary := audio.Group("/library", AudioWorkbenchMiddleware)
	audioAdminLibrary.Post("/upload", AudioLibraryUpload)
	audioAdminLibrary.Post("/folders", AudioLibraryFolderCreate)
	audioAdminLibrary.Delete("/folders", AudioLibraryFolderDelete)
	audioAdminLibrary.Patch("/assets", AudioLibraryAssetUpdate)
	audioAdminLibrary.Delete("/assets", AudioLibraryAssetDelete)
	audio.Get("/assets", AudioAssetList)
	audio.Get("/assets/:id", AudioAssetGet)
	audio.Post("/assets/:id/play-token", AudioAssetPlayToken)
	audio.Get("/folders", AudioFolderList)
	audio.Get("/scenes", AudioSceneList)
	audio.Get("/state", AudioPlaybackStateGet)
	audio.Get("/network-music", networkMusicRead)
	audio.Post("/network-music/report", networkMusicReport)
	audioManage := audio.Group("/manage")
	audioManage.Get("/assets", AudioManageAssetList)
	audioManage.Get("/assets/:id/usage", AudioManageAssetUsageGet)
	audioManage.Delete("/assets/:id", AudioManageAssetDeleteSafe)
	audioManage.Post("/assets/bulk-delete", AudioManageAssetBulkDeleteSafe)
	audioAdmin := audio.Group("", AudioWorkbenchMiddleware)
	audioAdmin.Get("/soundboard/copy-targets", boardCopyTargets)
	audioAdmin.Post("/soundboard/copy-preview", boardCopySubmit(true))
	audioAdmin.Post("/soundboard/copy-jobs", boardCopySubmit(false))
	audioAdmin.Get("/soundboard/copy-jobs", boardCopyInbox)
	audioAdmin.Get("/soundboard/copy-jobs/:id", boardCopyInbox)
	audioAdmin.Post("/soundboard/copy-jobs/:id/ack", boardCopyAck)
	audioAdmin.Post("/assets/upload", AudioAssetUpload)
	audioAdmin.Get("/assets/import/browser", AudioAssetImportBrowse)
	audioAdmin.Get("/assets/import/preview", AudioAssetImportPreview)
	audioAdmin.Post("/assets/import", AudioAssetImport)
	audioAdmin.Get("/assets/import/jobs/:jobId", AudioAssetImportJobStatus)
	audioAdmin.Post("/assets/reorder", AudioAssetReorder)
	audioAdmin.Patch("/assets/:id", AudioAssetUpdate)
	audioAdmin.Delete("/assets/:id", AudioAssetDelete)
	audioAdmin.Post("/folders", AudioFolderCreate)
	audioAdmin.Patch("/folders/:id", AudioFolderUpdate)
	audioAdmin.Delete("/folders/:id", AudioFolderDelete)
	audioAdmin.Post("/scenes", AudioSceneCreate)
	audioAdmin.Patch("/scenes/:id", AudioSceneUpdate)
	audioAdmin.Delete("/scenes/:id", AudioSceneDelete)
	audioAdmin.Post("/state", AudioPlaybackStateSet)
	audioAdmin.Post("/network-music", networkMusicWrite)

	v1Auth.Get("/channel-role-list", ChannelRoles)
	v1Auth.Get("/channel-member-list", ChannelMembers)
	v1Auth.Get("/channels/:channelId/member-candidates", ChannelMemberCandidates)
	v1Auth.Post("/channels/:channelId/add-world-members", ChannelAddWorldMembers)
	v1Auth.Get("/channels/:channelId/member-options", ChannelMemberOptions)
	v1Auth.Get("/channels/:channelId/speaker-options", ChannelSpeakerOptions)
	v1Auth.Get("/channels/:channelId/speaker-role-options", ChannelSpeakerRoleOptions)
	v1Auth.Get("/channels/:channelId/identity-manage-candidates", ChannelIdentityManageCandidates)
	v1Auth.Get("/channels/:channelId/export-color-profile", ExportColorProfileGet)
	v1Auth.Post("/channels/:channelId/export-color-profile", ExportColorProfileUpsert)
	v1Auth.Delete("/channels/:channelId/export-color-profile", ExportColorProfileDelete)
	v1Auth.Post("/channels/:channelId/copy", ChannelCopy)
	v1Auth.Delete("/channels/:channelId", ChannelDissolve)
	v1Auth.Post("/channels/:channelId/move", ChannelMove)
	v1Auth.Post("/channel-background-edit", ChannelBackgroundEdit)
	v1Auth.Post("/channel-info-edit", ChannelInfoEdit)
	v1Auth.Get("/channel-info", ChannelInfoGet)
	v1Auth.Get("/channel-discussions", ChannelDiscussionList)
	v1Auth.Post("/channel-discussions", ChannelDiscussionCreate)
	v1Auth.Get("/channel-discussions/:id", ChannelDiscussionGet)
	v1Auth.Patch("/channel-discussions/:id", ChannelDiscussionUpdate)
	v1Auth.Delete("/channel-discussions/:id", ChannelDiscussionDelete)
	v1Auth.Put("/channel-discussions/:id/follow", ChannelDiscussionFollow)
	v1Auth.Put("/channel-discussions/:id/read", ChannelDiscussionMarkRead)
	v1Auth.Put("/channel-discussions/:id/config", ChannelDiscussionConfigUpdate)
	v1Auth.Get("/channel-perm-tree", ChannelPermTree)
	v1Auth.Get("/channel-role-perms", ChannelRolePermGet)
	v1Auth.Post("/channel-role-perms-batch", ChannelRolePermBatchGet)
	v1Auth.Post("/role-perms-apply", RolePermApply)

	BindShortcutRuleRoutes(v1Auth)
	BindMessageFavoriteRoutes(v1Auth)

	worldGroup := v1Auth.Group("/worlds")
	BindWorldClueRoutes(worldGroup)
	BindWorldClueBoardRoutes(worldGroup)
	BindWorldScreenBoardRoutes(worldGroup)
	worldGroup.Get("/", WorldList)
	worldGroup.Get("", WorldList)
	worldGroup.Post("/", WorldCreateHandler)
	worldGroup.Post("", WorldCreateHandler)
	worldGroup.Get("/:worldId", WorldDetail)
	worldGroup.Get("/:worldId/observer-link", WorldObserverLinkGetHandler)
	worldGroup.Put("/:worldId/observer-link", WorldObserverLinkUpdateHandler)
	worldGroup.Get("/:worldId/agent-access", WorldAgentAccessGetHandler)
	worldGroup.Put("/:worldId/agent-access", WorldAgentAccessUpdateHandler)
	worldGroup.Patch("/:worldId", WorldUpdateHandler)
	worldGroup.Get("/:worldId/dice3d", WorldDice3DConfigGet)
	worldGroup.Put("/:worldId/dice3d", WorldDice3DConfigPut)
	worldGroup.Get("/:worldId/presentation", worldPresentationGet)
	worldGroup.Get("/:worldId/presentation/live/:channelId", worldPresentationSceneGet)
	worldGroup.Put("/:worldId/presentation", worldPresentationPut)
	worldGroup.Get("/:worldId/dice3d/profile", WorldDice3DProfileGet)
	worldGroup.Put("/:worldId/dice3d/profile", WorldDice3DProfilePut)
	worldGroup.Put("/:worldId/theater-presentation-template", WorldTheaterPresentationTemplateSet)
	worldGroup.Delete("/:worldId", WorldDeleteHandler)
	worldGroup.Post("/:worldId/join", WorldJoinHandler)
	worldGroup.Post("/:worldId/leave", WorldLeaveHandler)
	worldGroup.Post("/:worldId/transfer-owner", WorldTransferOwnerHandler)
	worldGroup.Post("/:worldId/archive", WorldArchiveSetHandler)
	worldGroup.Delete("/:worldId/archive", WorldArchiveSetHandler)
	worldGroup.Get("/:worldId/sections", WorldSectionsHandler)
	worldGroup.Get("/:worldId/stats/overview", WorldMessageStatsOverviewHandler)
	worldGroup.Get("/:worldId/stats/by-channel", WorldMessageStatsByChannelHandler)
	worldGroup.Get("/:worldId/stats/timeline", WorldMessageStatsTimelineHandler)
	worldGroup.Post("/:worldId/invites", WorldInviteCreateHandler)
	worldGroup.Get("/favorites", WorldFavoriteListHandler)
	worldGroup.Post("/:worldId/favorite", WorldFavoriteToggleHandler)
	worldGroup.Post("/:worldId/ack-edit-notice", WorldAckEditNoticeHandler)
	worldGroup.Post("/:worldId/ack-manage-identity-notice", WorldAckManageIdentityNoticeHandler)
	worldGroup.Get("/:worldId/announcements", WorldAnnouncementListHandler)
	worldGroup.Post("/:worldId/announcements", WorldAnnouncementCreateHandler)
	worldGroup.Get("/:worldId/announcements/pending-popup", WorldAnnouncementPendingPopupHandler)
	worldGroup.Patch("/:worldId/announcements/:announcementId", WorldAnnouncementUpdateHandler)
	worldGroup.Delete("/:worldId/announcements/:announcementId", WorldAnnouncementDeleteHandler)
	worldGroup.Post("/:worldId/announcements/:announcementId/mark-popup", WorldAnnouncementMarkPopupHandler)
	worldGroup.Post("/:worldId/announcements/:announcementId/ack", WorldAnnouncementAckHandler)
	worldGroup.Get("/:worldId/members", WorldMemberListHandler)
	worldGroup.Delete("/:worldId/members/:userId", WorldMemberRemoveHandler)
	worldGroup.Post("/:worldId/members/:userId/role", WorldMemberRoleHandler)
	worldGroup.Get("/:worldId/keywords", WorldKeywordListHandler)
	worldGroup.Get("/:worldId/keywords/effective", EffectiveWorldKeywordListHandler)
	worldGroup.Get("/:worldId/keywords/categories", WorldKeywordCategoriesHandler)
	worldGroup.Get("/:worldId/keywords/categories/manage", WorldKeywordCategoryInfoListHandler)
	worldGroup.Post("/:worldId/keywords/categories", WorldKeywordCategoryCreateHandler)
	worldGroup.Post("/:worldId/keywords/categories/rename", WorldKeywordCategoryRenameHandler)
	worldGroup.Post("/:worldId/keywords/categories/delete", WorldKeywordCategoryDeleteHandler)
	worldGroup.Post("/:worldId/keywords/categories/priority", WorldKeywordCategoryPriorityUpdateHandler)
	worldGroup.Post("/:worldId/keywords/categories/priority/bulk", WorldKeywordCategoryPriorityBulkUpdateHandler)
	worldGroup.Post("/:worldId/keywords", WorldKeywordCreateHandler)
	worldGroup.Patch("/:worldId/keywords/:keywordId", WorldKeywordUpdateHandler)
	worldGroup.Delete("/:worldId/keywords/:keywordId", WorldKeywordDeleteHandler)
	worldGroup.Post("/:worldId/keywords/bulk-update", WorldKeywordBulkUpdateHandler)
	worldGroup.Post("/:worldId/keywords/bulk-delete", WorldKeywordBulkDeleteHandler)
	worldGroup.Post("/:worldId/keywords/reorder", WorldKeywordReorderHandler)
	worldGroup.Post("/:worldId/keywords/import", WorldKeywordImportHandler)
	worldGroup.Get("/:worldId/keywords/export", WorldKeywordExportHandler)
	worldGroup.Get("/:worldId/external-glossaries", WorldExternalGlossaryListHandler)
	worldGroup.Post("/:worldId/external-glossaries/:libraryId/enable", WorldExternalGlossaryEnableHandler)
	worldGroup.Post("/:worldId/external-glossaries/:libraryId/disable", WorldExternalGlossaryDisableHandler)
	worldGroup.Post("/:worldId/external-glossaries/bulk-enable", WorldExternalGlossaryBulkEnableHandler)
	worldGroup.Post("/:worldId/external-glossaries/bulk-disable", WorldExternalGlossaryBulkDisableHandler)
	worldGroup.Get("/:worldId/archived-channels", ArchivedChannelList)
	v1Auth.Post("/worlds/invites/:slug/consume", WorldInviteConsumeHandler)
	v1Auth.Post("/channels/archive", ChannelArchive)
	v1Auth.Post("/channels/unarchive", ChannelUnarchive)
	v1Auth.Delete("/channels/archived", ChannelPermanentDelete)
	v1Auth.Get("/channel-presence", ChannelPresence)
	v1Auth.Get("/channels/:channelId/message-active-days", ChannelMessageActiveDaysHandler)
	v1Auth.Get("/channels/:channelId/battle-reports", BattleReportList)
	v1Auth.Post("/channels/:channelId/battle-reports", BattleReportCreate)
	v1Auth.Post("/channels/:channelId/battle-reports/summarize-input", BattleReportSummarizeInput)
	v1Auth.Post("/channels/:channelId/battle-reports/summarize", BattleReportSummarize)
	v1Auth.Post("/channels/:channelId/battle-reports/reorder", BattleReportReorder)
	v1Auth.Get("/channels/:channelId/battle-report-display", BattleReportDisplayGet)
	v1Auth.Post("/channels/:channelId/battle-report-display", BattleReportDisplayEnsure)
	v1Auth.Patch("/channels/:channelId/battle-report-display", BattleReportDisplayUpdate)
	v1Auth.Delete("/channels/:channelId/battle-report-display", BattleReportDisplayDelete)
	v1Auth.Post("/channels/:channelId/battle-report-display/resync", BattleReportDisplayResync)
	v1Auth.Get("/battle-reports/:reportId", BattleReportGet)
	v1Auth.Patch("/battle-reports/:reportId", BattleReportUpdate)
	v1Auth.Delete("/battle-reports/:reportId", BattleReportDelete)
	v1Auth.Post("/chat/export", ChatExportCreate)
	v1Auth.Post("/chat/export/batch", ChatExportBatchCreate)
	v1Auth.Get("/chat/export", ChatExportList)
	v1Auth.Get("/chat/export/:taskId", ChatExportGet)
	v1Auth.Delete("/chat/export/:taskId", ChatExportDelete)
	v1Auth.Post("/chat/export/:taskId/retry", ChatExportRetry)
	v1Auth.Post("/chat/export/test", ChatExportTest)
	v1Auth.Post("/chat/export/:taskId/upload", ChatExportUpload)
	v1Auth.Post("/chat/export/:taskId/upload-batch", ChatExportBatchUpload)
	// 聊天记录导入
	chatImport := v1Auth.Group("/channels/:channelId/import")
	chatImport.Get("/templates", ChatImportTemplates)
	chatImport.Post("/preview", ChatImportPreview)
	chatImport.Post("/execute", ChatImportExecute)
	chatImport.Get("/jobs/:jobId", ChatImportJobStatus)
	chatImport.Get("/reusable-identities", ChatImportReusableIdentities)

	iform := v1Auth.Group("/channels/:channelId/iforms")
	iform.Get("/", ChannelIFormList)
	iform.Post("/", ChannelIFormCreate)
	iform.Patch("/:formId", ChannelIFormUpdate)
	iform.Delete("/:formId", ChannelIFormDelete)
	iform.Post("/push", ChannelIFormPush)
	iform.Post("/migrate", ChannelIFormMigrate)
	iform.Post("/world-share", ChannelIFormWorldShare)
	v1Auth.Get("/channel-embed-tools/catalog", ChannelIFormTemplateCatalog)
	bindChannelAppRoutes(v1Auth)

	v1Auth.Post("/user-role-link", UserRoleLink)
	v1Auth.Post("/user-role-unlink", UserRoleUnlink)
	v1Auth.Get("/friend-list", FriendList)
	v1Auth.Get("/bot-list", BotList)

	v1AuthAdmin := v1Auth.Group("", UserRoleAdminMiddleware)
	v1AuthAdmin.Post("/admin/channel-app/development/enable", enableChannelAppDevelopment)
	bindExternalAuthAdminRoutes(v1AuthAdmin)
	BindTTSAdminRoutes(v1AuthAdmin)
	v1AuthAdmin.Get("/admin/bot-token-list", BotTokenList)
	v1AuthAdmin.Post("/admin/bot-token-add", BotTokenAdd)
	v1AuthAdmin.Post("/admin/bot-token-update", BotTokenUpdate)
	v1AuthAdmin.Post("/admin/bot-token-delete", BotTokenDelete)
	v1AuthAdmin.Post("/admin/bot-token-batch-delete", BotTokenBatchDelete)
	v1AuthAdmin.Post("/admin/system-bots/cleanup-orphaned", CleanupOrphanSystemBots)
	v1AuthAdmin.Get("/admin/user-list", AdminUserList)
	v1AuthAdmin.Get("/admin/user-detail", AdminUserDetail)
	v1AuthAdmin.Post("/admin/user-disable", AdminUserDisable)
	v1AuthAdmin.Post("/admin/user-enable", AdminUserEnable)
	v1AuthAdmin.Post("/admin/user-delete", AdminUserDelete)
	v1AuthAdmin.Post("/admin/user-password-reset", AdminUserResetPassword)
	v1AuthAdmin.Post("/admin/user-role-link-by-user-id", AdminUserRoleLinkByUserId)
	v1AuthAdmin.Post("/admin/user-role-unlink-by-user-id", AdminUserRoleUnlinkByUserId)
	v1AuthAdmin.Post("/admin/user-create", AdminUserCreate)
	v1AuthAdmin.Get("/admin/user-check-username", AdminCheckUsername)
	v1AuthAdmin.Get("/admin/user-import-template", AdminUserImportTemplate)
	v1AuthAdmin.Post("/admin/user-batch-create", AdminUserBatchCreate)
	v1AuthAdmin.Get("/admin/update-status", AdminUpdateStatus)
	v1AuthAdmin.Post("/admin/update-check", AdminUpdateCheck)
	v1AuthAdmin.Post("/admin/update-apply", AdminUpdateApply)
	v1AuthAdmin.Post("/admin/update-version", AdminUpdateVersion)
	v1AuthAdmin.Get("/admin/ai/config", AdminAIConfigGet)
	v1AuthAdmin.Put("/admin/ai/config", AdminAIConfigUpdate)
	v1AuthAdmin.Post("/admin/ai/test", AdminAIProviderTest)
	v1AuthAdmin.Post("/admin/ai/models", AdminAIProviderModelsDiscover)
	v1AuthAdmin.Get("/admin/ai/usage-logs", AdminAIUsageLogs)
	v1AuthAdmin.Post("/admin/ai/usage-logs/cleanup", AdminAIUsageLogsCleanup)
	v1AuthAdmin.Get("/admin/channel-embed-tools/settings", AdminChannelIFormSettingsGet)
	v1AuthAdmin.Patch("/admin/channel-embed-tools/settings", AdminChannelIFormSettingsUpdate)
	v1AuthAdmin.Get("/admin/channel-embed-tools/templates", AdminChannelIFormTemplateList)
	v1AuthAdmin.Get("/admin/channel-embed-tools/builtin/:key", AdminChannelIFormBuiltinGet)
	v1AuthAdmin.Get("/admin/channel-embed-tools/templates/:templateId", AdminChannelIFormTemplateGet)
	v1AuthAdmin.Post("/admin/channel-embed-tools/templates", AdminChannelIFormTemplateCreate)
	v1AuthAdmin.Post("/admin/channel-embed-tools/templates/package", AdminChannelIFormTemplateCreateFromPackage)
	v1AuthAdmin.Post("/admin/channel-embed-tools/templates/remote/preview", AdminChannelIFormTemplateRemotePreview)
	v1AuthAdmin.Post("/admin/channel-embed-tools/templates/check-updates", AdminChannelIFormTemplateCheckUpdates)
	v1AuthAdmin.Patch("/admin/channel-embed-tools/templates/:templateId", AdminChannelIFormTemplateUpdate)
	v1AuthAdmin.Post("/admin/channel-embed-tools/templates/:templateId/archive", AdminChannelIFormTemplateArchive)
	v1AuthAdmin.Post("/admin/channel-embed-tools/templates/:templateId/restore", AdminChannelIFormTemplateRestore)
	v1AuthAdmin.Get("/admin/channel-embed-tools/templates/:templateId/usage", AdminChannelIFormTemplateUsage)
	v1AuthAdmin.Delete("/admin/channel-embed-tools/templates/:templateId", AdminChannelIFormTemplateDelete)
	v1AuthAdmin.Post("/admin/channel-embed-tools/templates/:templateId/package", AdminChannelIFormTemplatePackage)
	v1AuthAdmin.Post("/admin/channel-embed-tools/templates/:templateId/rollback", AdminChannelIFormTemplateRollback)
	v1AuthAdmin.Get("/admin/channel-embed-tools/templates/:templateId/backend", adminTemplateBackend)
	v1AuthAdmin.Post("/admin/channel-embed-tools/templates/:templateId/backend", adminTemplateBackend)
	v1AuthAdmin.Get("/admin/character-card-templates", AdminCharacterCardTemplateList)
	v1AuthAdmin.Get("/admin/character-card-templates/:id", AdminCharacterCardTemplateGet)
	v1AuthAdmin.Post("/admin/character-card-templates", AdminCharacterCardTemplateCreate)
	v1AuthAdmin.Patch("/admin/character-card-templates/:id", AdminCharacterCardTemplateUpdate)
	v1AuthAdmin.Post("/admin/character-card-templates/:id/enable", AdminCharacterCardTemplateEnable)
	v1AuthAdmin.Post("/admin/character-card-templates/:id/disable", AdminCharacterCardTemplateDisable)
	v1AuthAdmin.Delete("/admin/character-card-templates/:id", AdminCharacterCardTemplateDelete)
	v1AuthAdmin.Get("/admin/ai-quotas", AdminAIQuotaList)
	v1AuthAdmin.Get("/admin/ai-quotas/:userId", AdminAIQuotaGet)
	v1AuthAdmin.Put("/admin/ai-quotas/:userId", AdminAIQuotaUpsert)
	v1AuthAdmin.Delete("/admin/ai-quotas/:userId", AdminAIQuotaDelete)
	v1AuthAdmin.Get("/admin/export-pdf", AdminExportPDFGet)
	v1AuthAdmin.Put("/admin/export-pdf", AdminExportPDFUpdate)
	v1AuthAdmin.Post("/admin/export-pdf/probe", AdminExportPDFProbe)
	v1AuthAdmin.Get("/admin/certificates/config", AdminCertificateConfigGet)
	v1AuthAdmin.Put("/admin/certificates/config", AdminCertificateConfigUpdate)
	v1AuthAdmin.Get("/admin/certificates/status", AdminCertificateStatus)
	v1AuthAdmin.Get("/admin/certificates/logs", AdminCertificateLogs)
	v1AuthAdmin.Post("/admin/certificates/obtain", AdminCertificateObtain)
	v1AuthAdmin.Get("/admin/backup/list", AdminBackupList)
	v1AuthAdmin.Post("/admin/backup/execute", AdminBackupExecute)
	v1AuthAdmin.Post("/admin/backup/delete", AdminBackupDelete)
	v1AuthAdmin.Get("/admin/storage/status", AdminStorageStatus)
	v1AuthAdmin.Post("/admin/storage/s3/test", AdminStorageS3Test)
	v1AuthAdmin.Post("/admin/storage/embed-assets/probe", AdminEmbedAssetProbe)
	v1AuthAdmin.Get("/admin/sqlite/vacuum/status", AdminSQLiteVacuumStatus)
	v1AuthAdmin.Post("/admin/sqlite/vacuum", AdminSQLiteVacuumExecute)
	v1AuthAdmin.Get("/admin/message-visible-char-count/status", AdminMessageVisibleCharCountStatus)
	v1AuthAdmin.Post("/admin/message-visible-char-count/rebuild", AdminMessageVisibleCharCountRebuild)
	v1AuthAdmin.Get("/admin/perf/status", AdminPerfStatus)
	v1AuthAdmin.Get("/admin/status/worlds", AdminWorldStatistics)
	v1AuthAdmin.Get("/admin/perf/history", AdminPerfHistory)
	v1AuthAdmin.Get("/admin/perf/artifacts", AdminPerfArtifacts)
	v1AuthAdmin.Get("/admin/perf/top-functions", AdminPerfTopFunctions)
	v1AuthAdmin.Post("/admin/perf/cpu-session/start", AdminPerfCPUSessionStart)
	v1AuthAdmin.Post("/admin/perf/cpu-session/stop", AdminPerfCPUSessionStop)
	v1AuthAdmin.Get("/admin/perf/message-pipeline", AdminPerfMessagePipeline)
	v1AuthAdmin.Post("/admin/perf/message-pipeline/reset", AdminPerfMessagePipelineReset)
	v1AuthAdmin.Post("/admin/perf/trace-session/start", AdminPerfTraceSessionStart)
	v1AuthAdmin.Post("/admin/perf/trace-session/stop", AdminPerfTraceSessionStop)
	v1AuthAdmin.Get("/admin/perf/artifacts/:name/download", AdminPerfArtifactDownload)
	v1AuthAdmin.Get("/admin/external-glossaries", ExternalGlossaryLibraryListHandler)
	v1AuthAdmin.Post("/admin/external-glossaries", ExternalGlossaryLibraryCreateHandler)
	v1AuthAdmin.Post("/admin/external-glossaries/import", ExternalGlossaryLibraryImportHandler)
	v1AuthAdmin.Post("/admin/external-glossaries/:libraryId/import", ExternalGlossaryLibraryOverwriteImportHandler)
	v1AuthAdmin.Post("/admin/external-glossaries/reorder", ExternalGlossaryLibraryReorderHandler)
	v1AuthAdmin.Get("/admin/external-glossaries/:libraryId/export", ExternalGlossaryLibraryExportHandler)
	v1AuthAdmin.Patch("/admin/external-glossaries/:libraryId", ExternalGlossaryLibraryUpdateHandler)
	v1AuthAdmin.Delete("/admin/external-glossaries/:libraryId", ExternalGlossaryLibraryDeleteHandler)
	v1AuthAdmin.Post("/admin/external-glossaries/bulk-delete", ExternalGlossaryLibraryBulkDeleteHandler)
	v1AuthAdmin.Get("/admin/external-glossaries/:libraryId/terms", ExternalGlossaryTermListHandler)
	v1AuthAdmin.Post("/admin/external-glossaries/:libraryId/terms", ExternalGlossaryTermCreateHandler)
	v1AuthAdmin.Post("/admin/external-glossaries/:libraryId/terms/import", ExternalGlossaryTermImportHandler)
	v1AuthAdmin.Post("/admin/external-glossaries/:libraryId/terms/reorder", ExternalGlossaryTermReorderHandler)
	v1AuthAdmin.Get("/admin/external-glossaries/:libraryId/terms/export", ExternalGlossaryTermExportHandler)
	v1AuthAdmin.Patch("/admin/external-glossaries/:libraryId/terms/:termId", ExternalGlossaryTermUpdateHandler)
	v1AuthAdmin.Delete("/admin/external-glossaries/:libraryId/terms/:termId", ExternalGlossaryTermDeleteHandler)
	v1AuthAdmin.Post("/admin/external-glossaries/:libraryId/terms/bulk-delete", ExternalGlossaryTermBulkDeleteHandler)
	v1AuthAdmin.Get("/admin/external-glossaries/:libraryId/categories", ExternalGlossaryCategoryListHandler)
	v1AuthAdmin.Get("/admin/external-glossaries/:libraryId/categories/manage", ExternalGlossaryCategoryInfoListHandler)
	v1AuthAdmin.Post("/admin/external-glossaries/:libraryId/categories", ExternalGlossaryCategoryCreateHandler)
	v1AuthAdmin.Post("/admin/external-glossaries/:libraryId/categories/rename", ExternalGlossaryCategoryRenameHandler)
	v1AuthAdmin.Post("/admin/external-glossaries/:libraryId/categories/delete", ExternalGlossaryCategoryDeleteHandler)
	v1AuthAdmin.Post("/admin/external-glossaries/:libraryId/categories/priority", ExternalGlossaryCategoryPriorityUpdateHandler)
	v1AuthAdmin.Post("/admin/external-glossaries/:libraryId/categories/priority/bulk", ExternalGlossaryCategoryPriorityBulkUpdateHandler)
	v1AuthAdmin.Get("/admin/audio-assets", AdminAudioAssetList)
	v1AuthAdmin.Get("/admin/audio-assets/:id/usage", AdminAudioAssetUsageGet)
	v1AuthAdmin.Delete("/admin/audio-assets/:id", AdminAudioAssetDeleteSafe)
	v1AuthAdmin.Post("/admin/audio-assets/bulk-delete", AdminAudioAssetBulkDeleteSafe)
	v1AuthAdmin.Get("/admin/audio-assets/cleanup-preview", AdminAudioAssetCleanupPreview)
	v1AuthAdmin.Post("/admin/audio-assets/cleanup", AdminAudioAssetCleanupExecute)
	v1AuthAdmin.Get("/admin/audio-quotas", AdminAudioQuotaList)
	v1AuthAdmin.Get("/admin/audio-quotas/:userId", AdminAudioQuotaGet)
	v1AuthAdmin.Put("/admin/audio-quotas/:userId", AdminAudioQuotaUpsert)
	v1AuthAdmin.Delete("/admin/audio-quotas/:userId", AdminAudioQuotaDelete)
	v1AuthAdmin.Get("/admin/platform-fonts", AdminPlatformFontListHandler)
	v1AuthAdmin.Get("/admin/platform-fonts/split-runtime/*", AdminPlatformFontSplitRuntimeAssetHandler)
	v1AuthAdmin.Post("/admin/platform-fonts", AdminPlatformFontCreateHandler)
	v1AuthAdmin.Get("/admin/platform-fonts/:id", AdminPlatformFontGetHandler)
	v1AuthAdmin.Patch("/admin/platform-fonts/:id", AdminPlatformFontUpdateHandler)
	v1AuthAdmin.Delete("/admin/platform-fonts/:id", AdminPlatformFontDeleteHandler)
	v1AuthAdmin.Post("/admin/platform-fonts/:id/subset-package", AdminPlatformFontSubsetPackageHandler)

	// Image migration routes
	v1AuthAdmin.Get("/admin/image-migration/preview", ImageMigrationPreview)
	v1AuthAdmin.Post("/admin/image-migration/execute", ImageMigrationExecute)
	v1AuthAdmin.Get("/admin/s3-migration/preview", S3MigrationPreview)
	v1AuthAdmin.Post("/admin/s3-migration/execute", S3MigrationExecute)
	v1AuthAdmin.Get("/admin/audio-folder-migration/preview", AudioFolderMigrationPreview)
	v1AuthAdmin.Post("/admin/audio-folder-migration/execute", AudioFolderMigrationExecute)

	// Email notification admin test
	v1AuthAdmin.Post("/admin/email-test", AdminEmailTestSend)

	v1AuthAdmin.Put("/config", func(ctx *fiber.Ctx) error {
		configMutationMu.Lock()
		defer configMutationMu.Unlock()
		var rawConfigPayload map[string]json.RawMessage
		if err := json.Unmarshal(ctx.Body(), &rawConfigPayload); err == nil && rawConfigPayload != nil {
			if rawAI, exists := rawConfigPayload["ai"]; exists {
				var rawAIConfig map[string]json.RawMessage
				if err := json.Unmarshal(rawAI, &rawAIConfig); err == nil && rawAIConfig != nil {
					if rawSpeech, exists := rawAIConfig["speech"]; exists {
						if err := validateExplicitTTSFormatFromSpeechObject(rawSpeech); err != nil {
							return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
						}
					}
				}
			}
		}
		newConfig, err := mergeConfigPatchForWrite(appConfig, ctx.Body())
		if err != nil {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		}
		if err := newConfig.QoS.Validate(); err != nil {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		}
		newConfig.ConnectPublicURL, err = utils.NormalizeConnectPublicURL(newConfig.ConnectPublicURL)
		if err != nil {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		}
		// External PDF tool paths are owned by PUT /admin/export-pdf; the general
		// config form receives them sanitized and must not overwrite them.
		if appConfig != nil {
			newConfig.Export.PDF = appConfig.Export.PDF
		}
		if err := utils.ValidateSpeechConfig(newConfig.AI.Speech); err != nil {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		}
		newConfig.TheaterMedia.S3Library, err = service.NormalizeTheaterS3LibraryConfig(newConfig.TheaterMedia.S3Library, newConfig.Storage, newConfig.Backup)
		if err != nil {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		}
		newConfig.MCP = utils.NormalizeMCPConfig(newConfig.MCP)
		if err := utils.ValidateMCPConfig(newConfig.MCP); err != nil {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		}
		if err := normalizeAndValidateCertificateConfigForWrite(newConfig); err != nil {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		}

		var rawPayload struct {
			Audio *struct {
				AllowWorldAudioWorkbench *bool `json:"allowWorldAudioWorkbench"`
			} `json:"audio"`
			AllowWorldAudioWorkbench *bool `json:"allowWorldAudioWorkbench"`
		}
		if unmarshalErr := json.Unmarshal(ctx.Body(), &rawPayload); unmarshalErr != nil {
			return unmarshalErr
		}

		if rawPayload.Audio != nil && rawPayload.Audio.AllowWorldAudioWorkbench != nil {
			newConfig.Audio.AllowWorldAudioWorkbench = *rawPayload.Audio.AllowWorldAudioWorkbench
		} else if rawPayload.AllowWorldAudioWorkbench != nil {
			newConfig.Audio.AllowWorldAudioWorkbench = *rawPayload.AllowWorldAudioWorkbench
		}
		newConfig.ThemeManagement = utils.NormalizeThemeManagementConfig(newConfig.ThemeManagement)
		newConfig.UICustomization = utils.NormalizeUICustomizationPolicy(newConfig.UICustomization)
		if err := utils.ValidateUICustomizationPolicy(newConfig.UICustomization); err != nil {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		}
		if validateErr := utils.ValidateThemeManagementConfig(newConfig.ThemeManagement); validateErr != nil {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": validateErr.Error()})
		}
		normalizedDice3DStyles, validateErr := service.NormalizePlatformDice3DStyles(newConfig.ThemeManagement)
		if validateErr != nil {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": validateErr.Error()})
		}
		newConfig.ThemeManagement = normalizedDice3DStyles
		newConfig.CursorTheme = utils.NormalizeCursorThemeConfig(newConfig.CursorTheme, false)
		if validateErr := utils.ValidateCursorThemeConfig(newConfig.CursorTheme, false); validateErr != nil {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": validateErr.Error()})
		}
		if validateErr := service.ValidateCursorThemeAttachments(newConfig.CursorTheme, "", ""); validateErr != nil {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": validateErr.Error()})
		}
		newConfig.ActionRibbonLayout = utils.NormalizeActionRibbonLayoutConfig(newConfig.ActionRibbonLayout)
		newConfig.UITextReplace = utils.NormalizeUITextReplaceConfig(newConfig.UITextReplace)
		if validateErr := utils.ValidateUITextReplaceConfig(newConfig.UITextReplace); validateErr != nil {
			return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": validateErr.Error()})
		}

		newConfig.Storage = utils.NormalizeStorageConfig(newConfig.Storage)
		restartRequired := service.StorageReloadRequiresRestart(newConfig.Storage)
		storageChanged := appConfig == nil || !reflect.DeepEqual(appConfig.Storage, newConfig.Storage)
		var storageCandidate *storage.Manager
		if storageChanged && !restartRequired {
			candidate, err := service.PrepareStorageManager(newConfig.Storage)
			if err != nil {
				return ctx.Status(fiber.StatusBadRequest).JSON(fiber.Map{
					"message": "对象存储配置无法应用，已保留当前运行配置；请检查配置或先测试连接",
				})
			}
			storageCandidate = candidate
		}

		if err := utils.WriteConfigChecked(newConfig); err != nil {
			return ctx.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"message": "配置文件写入失败，运行配置未修改",
			})
		}
		appConfig = newConfig
		qos.configure(newConfig.QoS)
		if storageCandidate != nil {
			service.ActivateStorageManager(storageCandidate)
		}
		service.ConfirmCursorThemeAttachments(newConfig.CursorTheme)
		if manager := perfprofiler.Get(); manager != nil && appConfig != nil {
			_ = manager.Reconfigure(perfprofiler.ConfigFromApp(appConfig.PerformanceProfiler))
		}

		// 同步到数据库
		SyncConfigToDB(appConfig, "api")

		return ctx.JSON(fiber.Map{"storageRestartRequired": restartRequired})
	})

	oneBotHTTPWorks(app, config.WebUrl, uiStatic)

	indexHTML, indexErr := fs.ReadFile(uiStatic, "ui/dist/index.html")
	var renderIndex fiber.Handler
	if indexErr != nil {
		log.Printf("读取内置 index.html 失败: %v", indexErr)
	} else {
		indexHTMLCopy := append([]byte(nil), indexHTML...)
		renderIndex = func(c *fiber.Ctx) error {
			return renderIndexHTML(c, indexHTMLCopy, appConfig)
		}
	}

	registerFrontendStaticRoutes(app, config.WebUrl, uiStatic, renderIndex)

	websocketWorks(
		app,
		config.WebUrl,
		config.WebSocket.OutboundQueueSize,
		qos,
	)
	oneBotWSWorks(app, config.WebUrl)
	startOneBotReverseRuntimeForInit()

	return serveAppWithOptionalCertificateForInit(app, config)
}
