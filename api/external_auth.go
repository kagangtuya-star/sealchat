package api

import (
	"errors"
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v2"

	"sealchat/model"
	"sealchat/service"
)

// SealChat Connect：认可网站的外站登录与账号绑定。协议说明见 doc/sealchat-connect.md。

var externalAuthStore = service.NewExternalAuthStore()

func externalAuthNoStore(c *fiber.Ctx) {
	c.Set("Cache-Control", "no-store")
	c.Set("Pragma", "no-cache")
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Referrer-Policy", "no-referrer")
}

func externalAuthErrorCode(err error) string {
	var protocolError *service.ExternalAuthError
	if errors.As(err, &protocolError) {
		return protocolError.Code
	}
	return "server_error"
}

// externalAuthSessionUserID 读取浏览器顶层跳转携带的 SealChat 登录 Cookie。
// 只用于判断“当前浏览器是谁”，不会刷新或外发该 Token。
func externalAuthSessionUserID(c *fiber.Ctx) string {
	token := strings.TrimSpace(c.Cookies("Authorization"))
	if token == "" || len(token) == 32 {
		return ""
	}
	user, err := model.UserVerifyAccessToken(token)
	if err != nil || user == nil || user.Disabled || user.IsBot {
		return ""
	}
	return user.ID
}

func externalAuthConsentPath(query string) string {
	// 前端使用 hash 路由；部署前缀保留在 hash 之外。
	return strings.TrimSuffix(normalizeWebRoot(appConfig.WebUrl), "/") + "/#/connect/authorize?" + query
}

func ExternalAuthAuthorize(c *fiber.Ctx) error {
	externalAuthNoStore(c)
	in := service.ExternalAuthAuthorizeInput{
		ClientID: c.Query("client_id"), RedirectURI: c.Query("redirect_uri"), State: c.Query("state"),
		Intent: c.Query("intent"), Prompt: c.Query("prompt"),
	}
	result, err := externalAuthStore.Begin(in, externalAuthSessionUserID(c))
	if err != nil {
		// 客户端或回调地址未通过校验时不能跳转到 redirect_uri。
		return c.Redirect(externalAuthConsentPath("error="+url.QueryEscape(externalAuthErrorCode(err))), fiber.StatusFound)
	}
	if result.RedirectURL != "" {
		return c.Redirect(result.RedirectURL, fiber.StatusFound)
	}
	return c.Redirect(externalAuthConsentPath("request="+url.QueryEscape(result.RequestID)), fiber.StatusFound)
}

func ExternalAuthToken(c *fiber.Ctx) error {
	externalAuthNoStore(c)
	var in struct {
		ClientID     string `json:"client_id" form:"client_id"`
		ClientSecret string `json:"client_secret" form:"client_secret"`
		Code         string `json:"code" form:"code"`
		RedirectURI  string `json:"redirect_uri" form:"redirect_uri"`
	}
	if len(c.Body()) > 8192 || c.BodyParser(&in) != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid_request"})
	}
	publicOrigin, webURL := externalAuthIdentityBase()
	identity, err := externalAuthStore.Exchange(service.ExternalAuthTokenInput{
		ClientID: strings.TrimSpace(in.ClientID), ClientSecret: in.ClientSecret, Code: in.Code, RedirectURI: in.RedirectURI,
	}, publicOrigin, webURL)
	if err != nil {
		code := externalAuthErrorCode(err)
		status := fiber.StatusBadRequest
		switch code {
		case "invalid_client":
			status = fiber.StatusUnauthorized
		case "server_error":
			status = fiber.StatusInternalServerError
		}
		return c.Status(status).JSON(fiber.Map{"error": code})
	}
	return c.JSON(identity)
}

func externalAuthIdentityBase() (string, string) {
	configMutationMu.Lock()
	defer configMutationMu.Unlock()
	if appConfig != nil && appConfig.ConnectPublicURL != "" {
		if u, err := url.Parse(appConfig.ConnectPublicURL); err == nil && u.Host != "" {
			return u.Scheme + "://" + u.Host, u.EscapedPath()
		}
	}
	return currentAppPublicOrigin(), currentAppWebURL()
}

func ExternalAuthRequestGet(c *fiber.Ctx) error {
	externalAuthNoStore(c)
	view, err := externalAuthStore.Get(c.Params("requestId"), getCurUser(c).ID)
	if err != nil {
		return externalAuthRequestError(c, err)
	}
	return c.JSON(view)
}

func ExternalAuthRequestDecide(c *fiber.Ctx) error {
	externalAuthNoStore(c)
	var in service.ExternalAuthDecisionInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid_request"})
	}
	redirect, err := externalAuthStore.Decide(c.Params("requestId"), getCurUser(c).ID, in)
	if err != nil {
		return externalAuthRequestError(c, err)
	}
	return c.JSON(fiber.Map{"redirectUrl": redirect})
}

func externalAuthRequestError(c *fiber.Ctx, err error) error {
	if errors.Is(err, service.ErrExternalAuthExpired) {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "expired", "message": "登录请求已过期，请回到网站重新发起"})
	}
	if errors.Is(err, service.ErrPersonalKeyInvalid) {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "login_required"})
	}
	code := externalAuthErrorCode(err)
	switch code {
	case "account_changed":
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": code, "message": "SealChat 登录账号已变化，请核对当前账号后重新确认"})
	case "interaction_required":
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": code, "message": "网站登录策略已变化，请手动确认是否继续"})
	case "invalid_request":
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": code, "message": "确认参数无效，请重新加载确认页"})
	case "server_error":
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": code})
	default:
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": code, "message": "该网站已停用或回调地址已变更"})
	}
}

func ExternalAuthLaunchSites(c *fiber.Ctx) error {
	externalAuthNoStore(c)
	items, err := service.ListExternalAuthLaunchSites()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "读取网站列表失败"})
	}
	return c.JSON(fiber.Map{"items": items})
}

func ExternalAuthLaunch(c *fiber.Ctx) error {
	externalAuthNoStore(c)
	launch, err := service.ResolveExternalAuthLaunchURL(c.Params("siteId"))
	if errors.Is(err, service.ErrExternalAuthSiteNotFound) {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "网站不存在、已停用或未配置入口地址，请刷新菜单"})
	}
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "读取网站入口失败"})
	}
	return c.Redirect(launch, fiber.StatusFound)
}

func externalAuthAdminError(c *fiber.Ctx, err error) error {
	var inputError *service.ExternalAuthSiteInputError
	switch {
	case errors.As(err, &inputError):
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": inputError.Message})
	case errors.Is(err, service.ErrExternalAuthSiteNotFound):
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "网站不存在"})
	default:
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "保存失败"})
	}
}

func ExternalAuthAdminList(c *fiber.Ctx) error {
	externalAuthNoStore(c)
	items, err := service.ListExternalAuthSites()
	if err != nil {
		return externalAuthAdminError(c, err)
	}
	return c.JSON(fiber.Map{"items": items})
}

func ExternalAuthAdminCreate(c *fiber.Ctx) error {
	externalAuthNoStore(c)
	var in service.ExternalAuthSiteInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "请求格式错误"})
	}
	site, secret, err := service.CreateExternalAuthSite(in, getCurUser(c).ID)
	if err != nil {
		return externalAuthAdminError(c, err)
	}
	return c.JSON(fiber.Map{"item": site, "clientSecret": secret})
}

func ExternalAuthAdminUpdate(c *fiber.Ctx) error {
	var in service.ExternalAuthSiteInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "请求格式错误"})
	}
	site, err := service.UpdateExternalAuthSite(c.Params("siteId"), in)
	if err != nil {
		return externalAuthAdminError(c, err)
	}
	return c.JSON(fiber.Map{"item": site})
}

func ExternalAuthAdminRotateSecret(c *fiber.Ctx) error {
	externalAuthNoStore(c)
	site, secret, err := service.RotateExternalAuthSiteSecret(c.Params("siteId"))
	if err != nil {
		return externalAuthAdminError(c, err)
	}
	return c.JSON(fiber.Map{"item": site, "clientSecret": secret})
}

func ExternalAuthAdminDelete(c *fiber.Ctx) error {
	if err := service.DeleteExternalAuthSite(c.Params("siteId")); err != nil {
		return externalAuthAdminError(c, err)
	}
	return c.JSON(fiber.Map{"ok": true})
}

// bindExternalAuthPublicRoutes 必须在 v1Auth.Use(SignCheckMiddleware) 之前注册。
func bindExternalAuthPublicRoutes(v1 fiber.Router) {
	limiter := newMCPOAuthPublicLimiter()
	v1.Get("/connect/authorize", mcpOAuthPublicLimit(limiter, false), ExternalAuthAuthorize)
	v1.Post("/connect/token", mcpOAuthPublicLimit(limiter, true), ExternalAuthToken)
}

func bindExternalAuthUserRoutes(v1Auth fiber.Router) {
	v1Auth.Get("/connect/requests/:requestId", ExternalAuthRequestGet)
	v1Auth.Post("/connect/requests/:requestId", ExternalAuthRequestDecide)
	v1Auth.Get("/connect/sites", ExternalAuthLaunchSites)
	v1Auth.Get("/connect/sites/:siteId/launch", ExternalAuthLaunch)
}

func bindExternalAuthAdminRoutes(admin fiber.Router) {
	admin.Get("/admin/connect-sites", ExternalAuthAdminList)
	admin.Post("/admin/connect-sites", ExternalAuthAdminCreate)
	admin.Patch("/admin/connect-sites/:siteId", ExternalAuthAdminUpdate)
	admin.Post("/admin/connect-sites/:siteId/rotate-secret", ExternalAuthAdminRotateSecret)
	admin.Delete("/admin/connect-sites/:siteId", ExternalAuthAdminDelete)
}
