package service

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"sealchat/model"
)

// SealChat Connect：让平台认可的独立网站用 SealChat 登录态完成登录或账号绑定。
// 流程是简化的授权码模式：浏览器跳转到 SealChat 取得一次性 code，外站后端用
// client_secret 兑换用户身份。外站只拿到身份摘要，不会获得 SealChat 登录 Token。

const (
	ExternalAuthIntentLogin = "login"
	ExternalAuthIntentBind  = "bind"

	externalAuthRequestTTL      = 10 * time.Minute // 含未登录时先登录的时间
	externalAuthCodeTTL         = time.Minute
	externalAuthStoreLimit      = 4096
	externalAuthMaxRedirectURIs = 10
	externalAuthMaxURLLength    = 2048
	externalAuthMaxStateLength  = 1024
)

var (
	ErrExternalAuthSiteNotFound = errors.New("external auth site not found")
	ErrExternalAuthExpired      = errors.New("external auth request expired or consumed")
)

// ExternalAuthError 只承载可公开给浏览器或外站后端的协议错误码。
type ExternalAuthError struct{ Code string }

func (e *ExternalAuthError) Error() string { return e.Code }

func externalAuthError(code string) error { return &ExternalAuthError{Code: code} }

// ExternalAuthSiteInputError 是管理员配置站点时的校验错误，消息可直接展示。
type ExternalAuthSiteInputError struct{ Message string }

func (e *ExternalAuthSiteInputError) Error() string { return e.Message }

type ExternalAuthSiteInput struct {
	Name         string   `json:"name"`
	RedirectURIs []string `json:"redirectUris"`
	LaunchURL    string   `json:"launchUrl"`
	AutoApprove  bool     `json:"autoApprove"`
	Enabled      bool     `json:"enabled"`
}

// normalizeExternalAuthURL 接受 HTTP/HTTPS 绝对地址，包括域名和局域网 IP。
func normalizeExternalAuthURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > externalAuthMaxURLLength {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || strings.Contains(raw, "#") {
		return "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return "", false
	}
	return raw, true
}

func normalizeExternalAuthSiteInput(in ExternalAuthSiteInput) (ExternalAuthSiteInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 64 {
		return in, &ExternalAuthSiteInputError{Message: "网站名称必填，且不超过 64 个字符"}
	}
	uris := make([]string, 0, len(in.RedirectURIs))
	seen := map[string]bool{}
	for _, raw := range in.RedirectURIs {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		normalized, ok := normalizeExternalAuthURL(raw)
		if !ok {
			return in, &ExternalAuthSiteInputError{Message: "回调地址无效：需为 http 或 https 绝对地址，且不能包含 #"}
		}
		if !seen[normalized] {
			seen[normalized] = true
			uris = append(uris, normalized)
		}
	}
	if len(uris) == 0 || len(uris) > externalAuthMaxRedirectURIs {
		return in, &ExternalAuthSiteInputError{Message: "回调地址需填写 1 至 10 个"}
	}
	in.RedirectURIs = uris
	if strings.TrimSpace(in.LaunchURL) != "" {
		launch, ok := normalizeExternalAuthURL(in.LaunchURL)
		if !ok {
			return in, &ExternalAuthSiteInputError{Message: "入口地址无效：需为 http 或 https 绝对地址，且不能包含 #"}
		}
		in.LaunchURL = launch
	} else {
		in.LaunchURL = ""
	}
	return in, nil
}

func newExternalAuthSecret() (secret, hint string, err error) {
	raw, err := randomPersonalKey(32)
	if err != nil {
		return "", "", err
	}
	secret = "scs_" + raw
	return secret, secret[len(secret)-4:], nil
}

func ListExternalAuthSites() ([]model.ExternalAuthSiteModel, error) {
	items := []model.ExternalAuthSiteModel{}
	err := personalKeyDB().Order("created_at ASC, id ASC").Find(&items).Error
	return items, err
}

func getExternalAuthSite(id string) (*model.ExternalAuthSiteModel, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrExternalAuthSiteNotFound
	}
	var site model.ExternalAuthSiteModel
	if err := personalKeyDB().Where("id = ?", id).Limit(1).Find(&site).Error; err != nil {
		return nil, err
	}
	if site.ID == "" {
		return nil, ErrExternalAuthSiteNotFound
	}
	return &site, nil
}

// CreateExternalAuthSite 返回的 secret 只在此时以明文出现一次。
func CreateExternalAuthSite(in ExternalAuthSiteInput, creatorID string) (*model.ExternalAuthSiteModel, string, error) {
	in, err := normalizeExternalAuthSiteInput(in)
	if err != nil {
		return nil, "", err
	}
	rawID, err := randomPersonalKey(12)
	if err != nil {
		return nil, "", err
	}
	secret, hint, err := newExternalAuthSecret()
	if err != nil {
		return nil, "", err
	}
	site := &model.ExternalAuthSiteModel{
		ID: "scc_" + rawID, Name: in.Name, RedirectURIs: in.RedirectURIs, LaunchURL: in.LaunchURL,
		AutoApprove: in.AutoApprove, Enabled: in.Enabled, SecretHash: personalKeyHash(secret), SecretHint: hint, CreatedBy: creatorID,
	}
	if err := personalKeyDB().Create(site).Error; err != nil {
		return nil, "", err
	}
	return site, secret, nil
}

func UpdateExternalAuthSite(id string, in ExternalAuthSiteInput) (*model.ExternalAuthSiteModel, error) {
	in, err := normalizeExternalAuthSiteInput(in)
	if err != nil {
		return nil, err
	}
	site, err := getExternalAuthSite(id)
	if err != nil {
		return nil, err
	}
	redirectURIs, err := json.Marshal(in.RedirectURIs)
	if err != nil {
		return nil, err
	}
	res := personalKeyDB().Model(&model.ExternalAuthSiteModel{}).Where("id = ?", site.ID).Updates(map[string]any{
		"name": in.Name, "redirect_uris": string(redirectURIs), "launch_url": in.LaunchURL,
		"auto_approve": in.AutoApprove, "enabled": in.Enabled, "updated_at": time.Now(),
	})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrExternalAuthSiteNotFound
	}
	return getExternalAuthSite(site.ID)
}

// RotateExternalAuthSiteSecret 使旧密钥立即失效，并返回只展示一次的新密钥。
func RotateExternalAuthSiteSecret(id string) (*model.ExternalAuthSiteModel, string, error) {
	secret, hint, err := newExternalAuthSecret()
	if err != nil {
		return nil, "", err
	}
	res := personalKeyDB().Model(&model.ExternalAuthSiteModel{}).Where("id = ?", strings.TrimSpace(id)).Updates(map[string]any{
		"secret_hash": personalKeyHash(secret), "secret_hint": hint, "updated_at": time.Now(),
	})
	if res.Error != nil {
		return nil, "", res.Error
	}
	if res.RowsAffected == 0 {
		return nil, "", ErrExternalAuthSiteNotFound
	}
	site, err := getExternalAuthSite(id)
	return site, secret, err
}

func DeleteExternalAuthSite(id string) error {
	res := personalKeyDB().Where("id = ?", strings.TrimSpace(id)).Delete(&model.ExternalAuthSiteModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrExternalAuthSiteNotFound
	}
	return nil
}

type ExternalAuthLaunchSite struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	LaunchURL string `json:"launchUrl"`
}

// ResolveExternalAuthLaunchURL 每次点击均读取当前配置，拒绝旧菜单中的已停用/删除站点。
func ResolveExternalAuthLaunchURL(id string) (string, error) {
	site, err := getExternalAuthSite(id)
	if err != nil {
		return "", err
	}
	if !site.Enabled || site.LaunchURL == "" {
		return "", ErrExternalAuthSiteNotFound
	}
	launch, ok := normalizeExternalAuthURL(site.LaunchURL)
	if !ok {
		return "", ErrExternalAuthSiteNotFound
	}
	return launch, nil
}

// ListExternalAuthLaunchSites 供 SealChat 内部入口展示已启用且配置了入口地址的网站。
func ListExternalAuthLaunchSites() ([]ExternalAuthLaunchSite, error) {
	sites := []model.ExternalAuthSiteModel{}
	if err := personalKeyDB().Where("enabled = ? AND launch_url <> ''", true).Order("created_at ASC, id ASC").Find(&sites).Error; err != nil {
		return nil, err
	}
	items := make([]ExternalAuthLaunchSite, 0, len(sites))
	for _, site := range sites {
		items = append(items, ExternalAuthLaunchSite{ID: site.ID, Name: site.Name, LaunchURL: site.LaunchURL})
	}
	return items, nil
}

type ExternalAuthAuthorizeInput struct {
	ClientID, RedirectURI, State, Intent, Prompt string
}

type externalAuthRequest struct {
	SiteID, SiteName, RedirectURI, State, Intent, UserID string
	AutoApprove                                          bool
	ExpiresAt                                            time.Time
}

// ExternalAuthBeginResult 二选一：RedirectURL 直接返回外站，RequestID 交给前端确认页。
type ExternalAuthBeginResult struct {
	RedirectURL string
	RequestID   string
}

type ExternalAuthRequestView struct {
	SiteName       string                  `json:"siteName"`
	RedirectOrigin string                  `json:"redirectOrigin"`
	Intent         string                  `json:"intent"`
	AutoApprove    bool                    `json:"autoApprove"`
	ExpiresAt      time.Time               `json:"expiresAt"`
	User           ExternalAuthConfirmUser `json:"user"`
}

// 确认页展示和提交同一份账号快照，避免其他标签页切换账号后误绑定。
type ExternalAuthConfirmUser struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
}

type ExternalAuthDecisionInput struct {
	ExpectedUserID string `json:"expectedUserId"`
	Decision       string `json:"decision"`
	Automatic      bool   `json:"automatic"`
}

type ExternalAuthTokenInput struct {
	ClientID, ClientSecret, Code, RedirectURI string
}

// ExternalAuthIdentity 是外站可获得的全部信息；不含邮箱、Token 或任何频道数据。
type ExternalAuthIdentity struct {
	Sub      string `json:"sub"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
	Intent   string `json:"intent"`
	ClientID string `json:"clientId"`
	AuthTime int64  `json:"authTime"`
}

// ExternalAuthStore 的请求与 code 只存在于当前进程，重启即失效。
type ExternalAuthStore struct {
	mu      sync.Mutex
	pending map[string]externalAuthRequest
	codes   map[string]externalAuthRequest
	now     func() time.Time
}

func NewExternalAuthStore() *ExternalAuthStore {
	return &ExternalAuthStore{pending: map[string]externalAuthRequest{}, codes: map[string]externalAuthRequest{}, now: time.Now}
}

func (s *ExternalAuthStore) cleanupLocked() {
	now := s.now()
	for id, r := range s.pending {
		if !r.ExpiresAt.After(now) {
			delete(s.pending, id)
		}
	}
	for code, r := range s.codes {
		if !r.ExpiresAt.After(now) {
			delete(s.codes, code)
		}
	}
}

func externalAuthRedirect(r externalAuthRequest, code, errorCode string) string {
	u, _ := url.Parse(r.RedirectURI)
	q := u.Query()
	if code != "" {
		q.Set("code", code)
	} else {
		q.Set("error", errorCode)
	}
	if r.State != "" {
		q.Set("state", r.State)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func externalAuthUser(userID string) (*model.UserModel, error) {
	var user model.UserModel
	if strings.TrimSpace(userID) == "" {
		return nil, ErrPersonalKeyInvalid
	}
	if err := personalKeyDB().Where("id = ? AND disabled = ? AND deleted_at IS NULL", userID, false).Limit(1).Find(&user).Error; err != nil {
		return nil, err
	}
	if user.ID == "" || user.IsBot {
		return nil, ErrPersonalKeyInvalid
	}
	return &user, nil
}

// activeExternalAuthSite 校验客户端与回调地址。失败时调用方不得跳转到 redirect_uri。
func activeExternalAuthSite(clientID, redirectURI string) (*model.ExternalAuthSiteModel, error) {
	site, err := getExternalAuthSite(clientID)
	if errors.Is(err, ErrExternalAuthSiteNotFound) || (err == nil && !site.Enabled) {
		return nil, externalAuthError("invalid_client")
	}
	if err != nil {
		return nil, err
	}
	for _, uri := range site.RedirectURIs {
		if uri == redirectURI {
			return site, nil
		}
	}
	return nil, externalAuthError("invalid_redirect_uri")
}

func (s *ExternalAuthStore) issueCodeLocked(r externalAuthRequest, userID string) (string, error) {
	if len(s.pending)+len(s.codes) >= externalAuthStoreLimit {
		return "", externalAuthError("temporarily_unavailable")
	}
	code, err := randomPersonalKey(32)
	if err != nil {
		return "", err
	}
	r.UserID = userID
	r.ExpiresAt = s.now().Add(externalAuthCodeTTL)
	s.codes[code] = r
	return externalAuthRedirect(r, code, ""), nil
}

// Begin 处理外站发起的授权。sessionUserID 来自 SealChat 登录 Cookie，可为空。
// 已登录 + 登录意图 + 站点允许自动认证时直接签发 code；绑定意图总是需要用户确认。
func (s *ExternalAuthStore) Begin(in ExternalAuthAuthorizeInput, sessionUserID string) (ExternalAuthBeginResult, error) {
	site, err := activeExternalAuthSite(strings.TrimSpace(in.ClientID), in.RedirectURI)
	if err != nil {
		return ExternalAuthBeginResult{}, err
	}
	if len(in.State) > externalAuthMaxStateLength {
		return ExternalAuthBeginResult{}, externalAuthError("invalid_request")
	}
	// HTTP 层的参数可能引用 Fiber 复用的请求缓冲区；待确认请求和 code 跨请求存活，必须拥有自己的字符串。
	r := externalAuthRequest{
		SiteID: site.ID, SiteName: site.Name,
		RedirectURI: strings.Clone(in.RedirectURI), State: strings.Clone(in.State), Intent: strings.Clone(in.Intent),
		AutoApprove: site.AutoApprove,
	}
	if r.Intent == "" {
		r.Intent = ExternalAuthIntentLogin
	}
	if (r.Intent != ExternalAuthIntentLogin && r.Intent != ExternalAuthIntentBind) || (in.Prompt != "" && in.Prompt != "none" && in.Prompt != "consent") {
		return ExternalAuthBeginResult{RedirectURL: externalAuthRedirect(r, "", "invalid_request")}, nil
	}
	if sessionUserID != "" {
		if _, err := externalAuthUser(sessionUserID); err != nil {
			sessionUserID = ""
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()
	if sessionUserID != "" && r.Intent == ExternalAuthIntentLogin && site.AutoApprove && in.Prompt != "consent" {
		redirect, err := s.issueCodeLocked(r, sessionUserID)
		return ExternalAuthBeginResult{RedirectURL: redirect}, err
	}
	if in.Prompt == "none" {
		code := "interaction_required"
		if sessionUserID == "" {
			code = "login_required"
		}
		return ExternalAuthBeginResult{RedirectURL: externalAuthRedirect(r, "", code)}, nil
	}
	if len(s.pending)+len(s.codes) >= externalAuthStoreLimit {
		return ExternalAuthBeginResult{}, externalAuthError("temporarily_unavailable")
	}
	id, err := randomPersonalKey(32)
	if err != nil {
		return ExternalAuthBeginResult{}, err
	}
	if in.Prompt == "consent" {
		r.AutoApprove = false
	}
	r.ExpiresAt = s.now().Add(externalAuthRequestTTL)
	s.pending[id] = r
	return ExternalAuthBeginResult{RequestID: id}, nil
}

func (s *ExternalAuthStore) Get(id, userID string) (ExternalAuthRequestView, error) {
	user, err := externalAuthUser(userID)
	if err != nil {
		return ExternalAuthRequestView{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()
	r, ok := s.pending[id]
	if !ok {
		return ExternalAuthRequestView{}, ErrExternalAuthExpired
	}
	site, err := activeExternalAuthSite(r.SiteID, r.RedirectURI)
	if err != nil {
		return ExternalAuthRequestView{}, err
	}
	origin := r.RedirectURI
	if u, err := url.Parse(r.RedirectURI); err == nil {
		origin = u.Scheme + "://" + u.Host
	}
	return ExternalAuthRequestView{
		SiteName: site.Name, RedirectOrigin: origin, Intent: r.Intent,
		AutoApprove: r.AutoApprove && site.AutoApprove && r.Intent == ExternalAuthIntentLogin, ExpiresAt: r.ExpiresAt,
		User: ExternalAuthConfirmUser{ID: user.ID, Username: user.Username, Nickname: user.Nickname},
	}, nil
}

// Decide 原子消费待确认请求。userID 只能来自当前登录会话。
func (s *ExternalAuthStore) Decide(id, userID string, in ExternalAuthDecisionInput) (string, error) {
	if (in.Decision != "allow" && in.Decision != "deny") || in.ExpectedUserID == "" {
		return "", externalAuthError("invalid_request")
	}
	if _, err := externalAuthUser(userID); err != nil {
		return "", err
	}
	if in.ExpectedUserID != userID {
		return "", externalAuthError("account_changed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()
	r, ok := s.pending[id]
	if !ok {
		return "", ErrExternalAuthExpired
	}
	if in.Decision == "deny" {
		delete(s.pending, id)
		return externalAuthRedirect(r, "", "access_denied"), nil
	}
	// 管理员可能在用户确认期间停用站点或移除回调地址。
	site, err := activeExternalAuthSite(r.SiteID, r.RedirectURI)
	if err != nil {
		delete(s.pending, id)
		return "", err
	}
	// 读取确认页后策略仍可能变化；自动提交不能沿用旧的免确认授权。
	if in.Automatic && (!r.AutoApprove || !site.AutoApprove || r.Intent != ExternalAuthIntentLogin) {
		return "", externalAuthError("interaction_required")
	}
	delete(s.pending, id)
	return s.issueCodeLocked(r, userID)
}

func (s *ExternalAuthStore) authenticateClient(clientID, secret string) (*model.ExternalAuthSiteModel, error) {
	site, err := getExternalAuthSite(clientID)
	if errors.Is(err, ErrExternalAuthSiteNotFound) {
		return nil, externalAuthError("invalid_client")
	}
	if err != nil {
		return nil, err
	}
	if !site.Enabled || subtle.ConstantTimeCompare([]byte(personalKeyHash(secret)), []byte(site.SecretHash)) != 1 {
		return nil, externalAuthError("invalid_client")
	}
	return site, nil
}

// Exchange 由外站后端调用。正确客户端认证后消费自己的 code，后续校验失败也不能重放。
func (s *ExternalAuthStore) Exchange(in ExternalAuthTokenInput, publicOrigin, webURL string) (*ExternalAuthIdentity, error) {
	if in.ClientID == "" || in.ClientSecret == "" || in.Code == "" || in.RedirectURI == "" {
		return nil, externalAuthError("invalid_request")
	}
	site, err := s.authenticateClient(in.ClientID, in.ClientSecret)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cleanupLocked()
	r, ok := s.codes[in.Code]
	if ok && r.SiteID == site.ID {
		delete(s.codes, in.Code)
	}
	s.mu.Unlock()
	if !ok || r.SiteID != site.ID || r.RedirectURI != in.RedirectURI {
		return nil, externalAuthError("invalid_grant")
	}
	user, err := externalAuthUser(r.UserID)
	if err != nil {
		return nil, externalAuthError("invalid_grant")
	}
	return &ExternalAuthIdentity{
		Sub: user.ID, Username: user.Username, Nickname: user.Nickname,
		Avatar: appNotificationAvatarURL(publicOrigin, webURL, user.Avatar),
		Intent: r.Intent, ClientID: site.ID, AuthTime: s.now().Unix(),
	}, nil
}
