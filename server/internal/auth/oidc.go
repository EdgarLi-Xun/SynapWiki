// Package auth 提供身份认证、会话管理及 OIDC/OAuth2 单点登录能力。
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
)

// SSO state Cookie 与有效期相关常量。
const (
	ssoStateCookieName = "sw_sso_state"   // 保存用于防 CSRF 校验的 SSO state Cookie 名称。
	ssoStateTTL        = 10 * time.Minute // 定义 SSO 授权 state 的有效时长（10 分钟）。
)

// SSO 模块对外暴露的哨兵错误。
var (
	ErrSSODisabled       = errors.New("sso not configured")   // 表示当前未完整配置单点登录参数。
	ErrSSOInvalidState   = errors.New("invalid sso state")    // 表示回调携带的 SSO state 校验未通过。
	ErrSSOUserNotAllowed = errors.New("sso user not allowed") // 表示该外部身份不允许绑定或自动创建本地账号。
)

// SSOStatus 描述对外公开的 SSO 配置摘要（不含任何密钥）。
type SSOStatus struct {
	Enabled      bool   `json:"enabled"`             // 标识当前实例是否已启用单点登录。
	ProviderName string `json:"provider_name"`       // 表示对外展示的单点登录提供方名称。
	LoginURL     string `json:"login_url,omitempty"` // 表示发起单点登录的后端重定向地址（未启用时省略）。
}

// SSOEnabled 判断当前配置是否已完整启用 OIDC / GitHub / GitLab 单点登录。
func SSOEnabled(cfg config.Config) bool {
	// 授权端点、令牌端点、用户信息端点、客户端凭据和回调地址均非空才视为已启用。
	return strings.TrimSpace(cfg.OIDCAuthURL) != "" &&
		strings.TrimSpace(cfg.OIDCTokenURL) != "" &&
		strings.TrimSpace(cfg.OIDCUserInfoURL) != "" &&
		strings.TrimSpace(cfg.OIDCClientID) != "" &&
		strings.TrimSpace(cfg.OIDCClientSecret) != "" &&
		strings.TrimSpace(cfg.OIDCRedirectURL) != ""
}

// SignSSOState 生成带时间戳的 HMAC-SHA256 防 CSRF state。
func SignSSOState(secret string, now time.Time) (string, error) {
	// 分配 16 字节缓冲区用于存放随机 nonce。
	nonce := make([]byte, 16)
	// 从密码学安全随机源读取 16 字节随机数据。
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		// 随机源读取失败时直接返回错误。
		return "", err
	}
	// 将当前时间转换为十进制 Unix 秒级时间戳字符串。
	ts := strconv.FormatInt(now.Unix(), 10)
	// 以十六进制 nonce 与时间戳拼接待签名载荷。
	payload := hex.EncodeToString(nonce) + "." + ts
	// 使用给定密钥初始化 HMAC-SHA256 计算器。
	mac := hmac.New(sha256.New, []byte(secret))
	// 写入载荷字节流参与签名计算。
	mac.Write([]byte(payload))
	// 输出小写十六进制格式的签名摘要。
	sig := hex.EncodeToString(mac.Sum(nil))
	// 返回“nonce.ts.sig”三段式 state 字符串。
	return payload + "." + sig, nil
}

// VerifySSOState 校验 state 签名与有效期（10 分钟）。
func VerifySSOState(secret, state string, now time.Time) bool {
	// 按点号拆分三段式 state 结构。
	parts := strings.Split(state, ".")
	// 段数不为 3 时判定为非法格式。
	if len(parts) != 3 {
		return false
	}
	// 重建前两段组成的签名载荷。
	payload := parts[0] + "." + parts[1]
	// 使用相同密钥初始化 HMAC-SHA256 计算器。
	mac := hmac.New(sha256.New, []byte(secret))
	// 写入待校验载荷字节。
	mac.Write([]byte(payload))
	// 计算预期的十六进制签名。
	expected := hex.EncodeToString(mac.Sum(nil))
	// 使用常量时间比较防止时序攻击（忽略输入签名大小写差异）。
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(parts[2])), []byte(expected)) != 1 {
		// 签名不匹配时拒绝。
		return false
	}
	// 解析第二段中的 Unix 秒级签发时间戳。
	ts, err := strconv.ParseInt(parts[1], 10, 64)
	// 时间戳解析失败时拒绝。
	if err != nil {
		return false
	}
	// 还原签发时间点。
	issued := time.Unix(ts, 0)
	// 允许最多 1 分钟时钟超前，且距签发时间不得超过 ssoStateTTL。
	return !issued.After(now.Add(time.Minute)) && now.Sub(issued) <= ssoStateTTL
}

// SSOConfig 返回当前单点登录开关与展示名称。
func (h *Handler) SSOConfig(w http.ResponseWriter, r *http.Request) {
	// 服务未初始化或配置未完整启用时返回禁用状态。
	if h.svc == nil || !SSOEnabled(h.svc.cfg) {
		httpx.Data(w, http.StatusOK, SSOStatus{Enabled: false})
		return
	}
	// 去除提供方展示名称首尾空白。
	name := strings.TrimSpace(h.svc.cfg.OIDCProviderName)
	// 未配置提供方名称时回退为默认名称 "OIDC"。
	if name == "" {
		name = "OIDC"
	}
	// 返回启用状态、提供方名称及登录入口路径。
	httpx.Data(w, http.StatusOK, SSOStatus{
		Enabled:      true,
		ProviderName: name,
		LoginURL:     "/api/v1/auth/sso/login",
	})
}

// SSOLogin 重定向浏览器至外部 OIDC / OAuth2 授权端点。
func (h *Handler) SSOLogin(w http.ResponseWriter, r *http.Request) {
	// 服务未就绪或 SSO 未启用时返回 404。
	if h.svc == nil || !SSOEnabled(h.svc.cfg) {
		httpx.Error(w, r, http.StatusNotFound, "SSO_DISABLED", "未配置单点登录")
		return
	}
	// 使用 JWT 密钥和当前时间签发防 CSRF state。
	state, err := SignSSOState(h.svc.cfg.JWTSecret, time.Now())
	// state 生成失败时返回 500 内部错误。
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "生成授权状态失败")
		return
	}
	// 将 state 写入 HttpOnly Cookie，便于回调时与查询参数比对。
	http.SetCookie(w, cookie(ssoStateCookieName, state, ssoStateTTL, h.cookieSecure))
	// 解析外部授权端点 URL。
	u, err := url.Parse(h.svc.cfg.OIDCAuthURL)
	// 授权地址格式非法时返回 500 配置错误。
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "INVALID_SSO_CONFIG", "SSO 授权地址无效")
		return
	}
	// 读取原有查询参数并附加 OAuth2/OIDC 必需字段。
	q := u.Query()
	// 固定使用授权码模式 response_type=code。
	q.Set("response_type", "code")
	// 写入客户端标识。
	q.Set("client_id", h.svc.cfg.OIDCClientID)
	// 写入授权完成后的回调地址。
	q.Set("redirect_uri", h.svc.cfg.OIDCRedirectURL)
	// 去除配置 scope 的首尾空白。
	scope := strings.TrimSpace(h.svc.cfg.OIDCScopes)
	// 未配置 scope 时采用标准 OIDC 默认值。
	if scope == "" {
		scope = "openid profile email"
	}
	// 写入授权范围参数。
	q.Set("scope", scope)
	// 写入防 CSRF state 参数。
	q.Set("state", state)
	// 重新编码查询字符串并写回目标 URL。
	u.RawQuery = q.Encode()
	// 以 302 跳转浏览器至外部授权页面。
	http.Redirect(w, r, u.String(), http.StatusFound)
}

// SSOCallback 校验 state、交换令牌、绑定或按配置自动创建账号并签发本地会话 Cookie。
func (h *Handler) SSOCallback(w http.ResponseWriter, r *http.Request) {
	// 服务未就绪或 SSO 未启用时返回 404。
	if h.svc == nil || !SSOEnabled(h.svc.cfg) {
		httpx.Error(w, r, http.StatusNotFound, "SSO_DISABLED", "未配置单点登录")
		return
	}
	// 从查询参数提取并裁剪 state。
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	// 从查询参数提取并裁剪授权码 code。
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	// 读取此前下发的 state Cookie。
	c, err := r.Cookie(ssoStateCookieName)
	// 无论校验是否通过都立即清除一次性 state Cookie。
	http.SetCookie(w, cookie(ssoStateCookieName, "", -time.Hour, h.cookieSecure))
	// 校验 Cookie 存在且非空、与参数 state 常量时间相等，且 HMAC 签名与有效期合法。
	if err != nil || c.Value == "" || subtle.ConstantTimeCompare([]byte(c.Value), []byte(state)) != 1 || !VerifySSOState(h.svc.cfg.JWTSecret, state, time.Now()) {
		// 记录 state 校验失败的拒绝审计事件。
		h.audit.RecordFromRequest(r, audit.Entry{
			Category:     "auth",
			Action:       "auth.sso_login",
			ResourceType: "session",
			Outcome:      audit.OutcomeDenied,
			Summary:      "SSO 回调 state 校验失败",
		})
		// 重定向回登录页并携带无效 state 错误码。
		http.Redirect(w, r, "/login?sso_error=invalid_state", http.StatusFound)
		return
	}
	// 缺少授权码时重定向回登录页并提示 missing_code。
	if code == "" {
		http.Redirect(w, r, "/login?sso_error=missing_code", http.StatusFound)
		return
	}
	// 使用授权码换取外部用户信息并签发本地会话。
	session, err := h.svc.LoginWithOIDCCode(httpx.WithLocale(r.Context(), httpx.ResolveLocale(r)), code)
	// 登录交换或用户解析失败时记录告警日志与审计记录并跳转登录页。
	if err != nil {
		slog.Warn("sso callback login failed", "request_id", httpx.RequestIDFrom(r), "err", err)
		h.audit.RecordFromRequest(r, audit.Entry{
			Category:     "auth",
			Action:       "auth.sso_login",
			ResourceType: "session",
			Outcome:      audit.OutcomeFailure,
			Summary:      "SSO 登录失败",
		})
		http.Redirect(w, r, "/login?sso_error=failed", http.StatusFound)
		return
	}
	// 取出登录用户 ID 供审计条目取址使用。
	uid := session.User.ID
	// 记录 SSO 登录成功审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		ActorID:      &uid,
		ActorName:    session.User.DisplayName,
		ActorRole:    session.User.GlobalRole,
		Category:     "auth",
		Action:       "auth.sso_login",
		ResourceType: "session",
		ResourceID:   uid.String(),
		ResourceName: session.User.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "通过 SSO 登录成功",
	})
	// 写入访问令牌 Cookie。
	http.SetCookie(w, cookie(middleware.CookieAccess, session.AccessToken, h.accessTTL, h.cookieSecure))
	// 写入刷新令牌 Cookie。
	http.SetCookie(w, cookie(middleware.CookieRefresh, session.RefreshToken, h.refreshTTL, h.cookieSecure))
	// 登录成功后跳转应用首页。
	http.Redirect(w, r, "/app", http.StatusFound)
}

// oidcProfile 表示从外部 OIDC/OAuth2 UserInfo 端点归一化后的用户档案。
type oidcProfile struct {
	Subject       string // 外部身份提供方的唯一用户标识（取自 sub 或 id）。
	Email         string // 外部返回的用户邮箱（可能为空）。
	EmailVerified bool   // 标识外部邮箱是否已验证（字段缺失时默认为 true）。
	DisplayName   string // 用户展示名（按 name、username、email、Subject 顺序回退）。
	Username      string // 外部登录名候选（按 preferred_username、login、username 顺序读取）。
}

// LoginWithOIDCCode 通过 OIDC 授权码完成令牌交换、档案拉取、账号绑定或自动开户并签发会话。
func (s *Service) LoginWithOIDCCode(ctx context.Context, code string) (Session, error) {
	// 检查服务依赖（如数据库连接池）是否就绪。
	if err := s.ensureReady(); err != nil {
		return Session{}, err
	}
	// 再次确认单点登录配置完整。
	if !SSOEnabled(s.cfg) {
		return Session{}, ErrSSODisabled
	}
	// 用授权码向令牌端点换取外部访问令牌。
	accessToken, err := s.exchangeOIDCToken(ctx, code)
	// 令牌交换失败时终止登录流程。
	if err != nil {
		return Session{}, err
	}
	// 携带访问令牌拉取外部用户档案。
	profile, err := s.fetchOIDCUserInfo(ctx, accessToken)
	// 用户档案拉取或解析失败时终止登录流程。
	if err != nil {
		return Session{}, err
	}
	// 归一化提供方标识为小写并去除空白。
	provider := strings.ToLower(strings.TrimSpace(s.cfg.OIDCProviderName))
	// 未配置提供方名称时回退为 "oidc"。
	if provider == "" {
		provider = "oidc"
	}
	// 查找已绑定用户、按已验证邮箱绑定或按配置自动创建本地用户。
	user, err := s.resolveOrProvisionSSOUser(ctx, provider, profile)
	// 用户解析或开户失败时返回错误。
	if err != nil {
		return Session{}, err
	}
	// 结合数据库当前 token 版本号签发本地登录会话。
	return s.issueSessionWithDBVersion(ctx, user)
}

// exchangeOIDCToken 调用外部令牌端点将授权码交换为 access_token。
func (s *Service) exchangeOIDCToken(ctx context.Context, code string) (string, error) {
	// 组装符合 OAuth2 authorization_code 规范的表单参数。
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {s.cfg.OIDCRedirectURL},
		"client_id":     {s.cfg.OIDCClientID},
		"client_secret": {s.cfg.OIDCClientSecret},
	}
	// 构造带上下文取消控制的 POST 请求。
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.OIDCTokenURL, strings.NewReader(form.Encode()))
	// 请求构造失败时直接返回错误。
	if err != nil {
		return "", err
	}
	// 设置表单编码请求头。
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// 优先请求提供方返回 JSON 响应。
	req.Header.Set("Accept", "application/json")
	// 创建 15 秒超时的 HTTP 客户端。
	cli := &http.Client{Timeout: 15 * time.Second}
	// 发起令牌交换请求。
	resp, err := cli.Do(req)
	// 网络或超时失败时返回错误。
	if err != nil {
		return "", err
	}
	// 确保响应体在函数返回时关闭。
	defer resp.Body.Close()
	// 限制最多读取 1 MiB 响应体以防异常大响应。
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	// 响应体读取失败时返回错误。
	if err != nil {
		return "", err
	}
	// 非 2xx 状态码视为令牌交换失败。
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("oidc token endpoint status %d", resp.StatusCode)
	}
	// 定义用于解析 JSON 响应中 access_token 的临时结构体。
	var parsed struct {
		// AccessToken 保存外部提供方返回的访问令牌。
		AccessToken string `json:"access_token"`
	}
	// 优先按 JSON 解析并提取非空 access_token。
	if err := json.Unmarshal(body, &parsed); err == nil && strings.TrimSpace(parsed.AccessToken) != "" {
		return strings.TrimSpace(parsed.AccessToken), nil
	}
	// 兼容 GitHub 等提供方可能返回的表单编码响应体。
	if vals, pErr := url.ParseQuery(string(body)); pErr == nil && strings.TrimSpace(vals.Get("access_token")) != "" {
		return strings.TrimSpace(vals.Get("access_token")), nil
	}
	// 两种格式均未解析出访问令牌时报错。
	return "", errors.New("missing access_token in oidc response")
}

// fetchOIDCUserInfo 使用外部 access_token 拉取并归一化用户档案。
func (s *Service) fetchOIDCUserInfo(ctx context.Context, accessToken string) (oidcProfile, error) {
	// 构造带上下文取消控制的 GET 请求。
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.OIDCUserInfoURL, nil)
	// 请求构造失败时返回错误。
	if err != nil {
		return oidcProfile{}, err
	}
	// 设置 Bearer 鉴权请求头。
	req.Header.Set("Authorization", "Bearer "+accessToken)
	// 声明接受 JSON 响应。
	req.Header.Set("Accept", "application/json")
	// 设置标识客户端的 User-Agent 请求头。
	req.Header.Set("User-Agent", "SynapWiki-SSO")
	// 创建 15 秒超时的 HTTP 客户端。
	cli := &http.Client{Timeout: 15 * time.Second}
	// 发起用户信息查询请求。
	resp, err := cli.Do(req)
	// 网络或超时失败时返回错误。
	if err != nil {
		return oidcProfile{}, err
	}
	// 确保响应体关闭避免连接泄漏。
	defer resp.Body.Close()
	// 限制最多读取 1 MiB 响应体。
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	// 响应体读取失败时返回错误。
	if err != nil {
		return oidcProfile{}, err
	}
	// 非 2xx 状态码视为拉取用户信息失败。
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return oidcProfile{}, fmt.Errorf("oidc userinfo endpoint status %d", resp.StatusCode)
	}
	// 将 JSON 响应反序列化为通用映射以便兼容不同提供方字段命名。
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return oidcProfile{}, err
	}
	// 优先读取标准 OIDC 字段 sub 作为外部用户主键。
	sub := stringifyID(raw["sub"])
	// sub 缺失时回退读取 id 字段（兼容 GitHub/GitLab 等）。
	if sub == "" {
		sub = stringifyID(raw["id"])
	}
	// 外部用户标识缺失时拒绝登录。
	if sub == "" {
		return oidcProfile{}, errors.New("missing subject in oidc userinfo")
	}
	// 提取并裁剪邮箱地址。
	email := strings.TrimSpace(stringifyID(raw["email"]))
	// 默认认为邮箱已验证，以兼容不返回 email_verified 的提供方。
	verified := true
	// 若响应显式提供布尔类型 email_verified，则以其取值覆盖。
	if ev, ok := raw["email_verified"].(bool); ok {
		verified = ev
	}
	// 提取并裁剪展示名称 name。
	display := strings.TrimSpace(stringifyID(raw["name"]))
	// 按首选顺序读取用户名候选：preferred_username -> login -> username。
	username := strings.TrimSpace(stringifyID(raw["preferred_username"]))
	if username == "" {
		username = strings.TrimSpace(stringifyID(raw["login"]))
	}
	if username == "" {
		username = strings.TrimSpace(stringifyID(raw["username"]))
	}
	// 展示名称为空时依次回退到 username、email、sub。
	if display == "" {
		display = username
	}
	if display == "" {
		display = email
	}
	if display == "" {
		display = sub
	}
	// 返回归一化后的外部用户档案。
	return oidcProfile{
		Subject:       sub,
		Email:         email,
		EmailVerified: verified,
		DisplayName:   display,
		Username:      username,
	}, nil
}

// stringifyID 将字符串或数值类型的 JSON 字段安全转换为字符串。
func stringifyID(v any) string {
	// 按动态类型分别转换，其余类型返回空串。
	switch t := v.(type) {
	case string:
		// 字符串直接原样返回。
		return t
	case float64:
		// JSON 数字解码为 float64 时按整数格式输出。
		return strconv.FormatInt(int64(t), 10)
	case json.Number:
		// json.Number 保留原始十进制字符串表示。
		return t.String()
	default:
		// 不支持的类型返回空串。
		return ""
	}
}

// sanitizeSSOUsername 清洗外部用户名，保证仅含合法字符且长度位于 3~48 之间。
func sanitizeSSOUsername(raw, fallback string) string {
	// 统一转为小写并去除首尾空白。
	candidate := strings.ToLower(strings.TrimSpace(raw))
	// 使用 Builder 仅保留小写字母、数字及 . _ - 字符。
	var b strings.Builder
	for _, r := range candidate {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	// 生成清洗后的用户名字符串。
	out := b.String()
	// 长度不足 3 时改用 “sso-” 加兜底片段。
	if len(out) < 3 {
		out = "sso-" + fallback
	}
	// 超过 48 字节时截断至 48 字节。
	if len(out) > 48 {
		out = out[:48]
	}
	// 返回规范化用户名。
	return out
}

// resolveOrProvisionSSOUser 按 SSO 绑定记录或已验证邮箱定位用户，或在允许自动开户时创建账号与个人空间。
func (s *Service) resolveOrProvisionSSOUser(ctx context.Context, provider string, p oidcProfile) (dbgen.User, error) {
	// 用于保存查询命中或绑定的本地用户 ID。
	var userID uuid.UUID
	// 先按 (sso_provider, sso_subject) 精确查找已绑定账号。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT id FROM users WHERE sso_provider = $1 AND sso_subject = $2 LIMIT 1
	`, provider, p.Subject).Scan(&userID)
	// 已存在绑定记录时直接加载并返回完整用户信息。
	if err == nil {
		return s.q().GetUserByID(ctx, userID)
	}
	// 除无记录外的所有数据库错误均直接返回。
	if !errors.Is(err, pgx.ErrNoRows) {
		return dbgen.User{}, err
	}

	// 外部邮箱存在且已验证时尝试按邮箱大小写不敏感匹配并绑定已有账号。
	if p.Email != "" && p.EmailVerified {
		// existingProvider 记录已有账号当前绑定的提供方（可能为 NULL）。
		var existingProvider *string
		// 按小写邮箱查询本地是否已有同名邮箱账号。
		err := s.rt.Pool().QueryRow(ctx, `
			SELECT id, sso_provider FROM users WHERE lower(email) = lower($1) LIMIT 1
		`, p.Email).Scan(&userID, &existingProvider)
		// 命中已有邮箱账号时校验提供方冲突并执行绑定。
		if err == nil {
			// 若该账号已绑定到其他 SSO 提供方则拒绝跨提供方覆盖绑定。
			if existingProvider != nil && *existingProvider != "" && *existingProvider != provider {
				return dbgen.User{}, ErrSSOUserNotAllowed
			}
			// 写入本次 SSO 提供方和外部 subject，忽略非阻断更新错误并继续返回该用户。
			_, _ = s.rt.Pool().Exec(ctx, `
				UPDATE users SET sso_provider = $2, sso_subject = $3, updated_at = now() WHERE id = $1
			`, userID, provider, p.Subject)
			// 重新查询并返回完整用户记录。
			return s.q().GetUserByID(ctx, userID)
		}
		// 非无记录的数据库异常直接上报。
		if !errors.Is(err, pgx.ErrNoRows) {
			return dbgen.User{}, err
		}
	}

	// 未命中现有账号且未开启自动开户时拒绝登录。
	if !s.cfg.OIDCAutoProvision {
		return dbgen.User{}, ErrSSOUserNotAllowed
	}
	// 读取配置的默认角色并规范化为小写。
	role := strings.ToLower(strings.TrimSpace(s.cfg.OIDCDefaultRole))
	// 仅允许 member，其余值一律收敛为 viewer。
	if role != "member" {
		// 严禁通过 SSO 自动开户直接授予 admin 权限。
		role = "viewer"
	}
	// 优先采用外部邮箱。
	email := p.Email
	// 外部未提供邮箱时生成本地占位邮箱保证唯一性约束。
	if email == "" {
		email = fmt.Sprintf("%s-%s@sso.local", provider, uuid.NewString()[:8])
	}
	// 清洗外部用户名，必要时使用随机 UUID 前 8 位兜底。
	username := sanitizeSSOUsername(p.Username, uuid.NewString()[:8])
	// 开启数据库事务以原子创建用户、写入 SSO 绑定和初始化个人空间。
	tx, err := s.rt.Pool().Begin(ctx)
	// 开启事务失败时返回错误。
	if err != nil {
		return dbgen.User{}, err
	}
	// 确保异常路径自动回滚（已提交时 Rollback 为无副作用操作）。
	defer tx.Rollback(ctx)
	// 基于当前事务构建 sqlc 查询器。
	q := s.q().WithTx(tx)

	// 保存最终创建成功的用户记录。
	var created dbgen.User
	// 用户名唯一冲突时最多重试 3 次，后续尝试追加随机 4 位后缀。
	for attempt := 0; attempt < 3; attempt++ {
		// 首次使用基础用户名。
		candidate := username
		// 重试时附加随机后缀降低冲突概率。
		if attempt > 0 {
			candidate = fmt.Sprintf("%s-%s", username, uuid.NewString()[:4])
		}
		// 插入 SSO 用户记录，密码哈希置为 NULL，初始化默认暗色主题偏好。
		u, cErr := q.CreateUser(ctx, dbgen.CreateUserParams{
			Email:        email,
			Username:     candidate,
			DisplayName:  p.DisplayName,
			PasswordHash: pgtype.Text{Valid: false},
			GlobalRole:   role,
			Preferences:  []byte(`{"theme":{"mode":"dark","preset":"midnight"}}`),
		})
		// 创建成功时保存结果并跳出重试循环。
		if cErr == nil {
			created = u
			break
		}
		// 非唯一约束冲突时立即终止并返回错误。
		if !isUniqueViolation(cErr) {
			return dbgen.User{}, cErr
		}
	}
	// 三次尝试后仍未成功创建则视为冲突错误。
	if created.ID == uuid.Nil {
		return dbgen.User{}, ErrConflict
	}
	// 为新建用户写入外部提供方及 subject 绑定字段。
	if _, err := tx.Exec(ctx, `UPDATE users SET sso_provider = $2, sso_subject = $3 WHERE id = $1`, created.ID, provider, p.Subject); err != nil {
		return dbgen.User{}, err
	}
	// 为新用户创建默认私有个人空间。
	if _, err := q.CreateSpace(ctx, dbgen.CreateSpaceParams{
		Slug:        "personal-" + created.Username,
		Name:        defaultPersonalSpaceName(ctx, created.DisplayName),
		SpaceType:   "personal",
		DefaultView: "tech_doc",
		Visibility:  "private",
		OwnerID:     created.ID,
		Settings:    []byte(`{}`),
	}); err != nil {
		return dbgen.User{}, err
	}
	// 提交事务持久化新用户和个人空间。
	if err := tx.Commit(ctx); err != nil {
		return dbgen.User{}, err
	}
	// 返回新建的本地用户记录。
	return created, nil
}
