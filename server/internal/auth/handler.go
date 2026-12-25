package auth

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/db"
	rt "github.com/synapwiki/synapwiki/server/internal/platform/runtime"
)

// Handler 暴露初始化与认证 HTTP 接口。
type Handler struct {
	svc          *Service
	rt           *rt.Runtime
	cookieSecure bool
	accessTTL    time.Duration
	refreshTTL   time.Duration
}

// NewHandler 创建认证处理器。
func NewHandler(svc *Service, runtime *rt.Runtime, cookieSecure bool, accessTTL, refreshTTL time.Duration) *Handler {
	return &Handler{svc: svc, rt: runtime, cookieSecure: cookieSecure, accessTTL: accessTTL, refreshTTL: refreshTTL}
}

// SetupStatus 返回数据库与系统初始化状态。
func (h *Handler) SetupStatus(w http.ResponseWriter, r *http.Request) {
	initialized := false
	if h.rt != nil && h.rt.IsReady() && h.svc != nil {
		value, err := h.svc.Initialized(r.Context())
		if err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "无法读取初始化状态")
			return
		}
		initialized = value
	}
	source := "none"
	configured := false
	tokenRequired := true
	if h.rt != nil {
		source = h.rt.DatabaseSource()
		configured = h.rt.IsReady()
		tokenRequired = h.rt.SetupTokenRequired()
	}
	httpx.Data(w, http.StatusOK, map[string]any{
		"db_configured":        configured,
		"db_source":            source,
		"initialized":          initialized,
		"setup_token_required": tokenRequired,
	})
}

// SetupDBTest 探测数据库连接与扩展，不落盘。
func (h *Handler) SetupDBTest(w http.ResponseWriter, r *http.Request) {
	input, token, err := decodeDBSetup(r)
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	dsn, err := db.BuildDSN(input)
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_DSN", "数据库连接信息不完整")
		return
	}
	result, err := h.rt.TestDatabase(r.Context(), token, dsn)
	if err != nil {
		writeSetupDBError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, result)
}

// SetupDBSave 保存数据库配置并激活运行时。
func (h *Handler) SetupDBSave(w http.ResponseWriter, r *http.Request) {
	input, token, err := decodeDBSetup(r)
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	dsn, err := db.BuildDSN(input)
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_DSN", "数据库连接信息不完整")
		return
	}
	if err := h.rt.SaveAndActivate(r.Context(), token, dsn); err != nil {
		writeSetupDBError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, map[string]any{"db_configured": true, "db_source": h.rt.DatabaseSource()})
}

func decodeDBSetup(r *http.Request) (db.ProbeInput, string, error) {
	var payload struct {
		db.ProbeInput
		SetupToken string `json:"setup_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		return db.ProbeInput{}, "", err
	}
	token := payload.SetupToken
	if token == "" {
		token = r.Header.Get("X-Setup-Token")
	}
	return payload.ProbeInput, token, nil
}

func writeSetupDBError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, rt.ErrInvalidSetupToken):
		httpx.Error(w, r, http.StatusForbidden, "SETUP_TOKEN_INVALID", "Setup Token 无效")
	case errors.Is(err, rt.ErrAlreadyConfigured):
		httpx.Error(w, r, http.StatusConflict, "DB_ALREADY_CONFIGURED", "数据库已配置")
	case errors.Is(err, rt.ErrSaveInProgress):
		httpx.Error(w, r, http.StatusConflict, "DB_SAVE_IN_PROGRESS", "数据库配置正在保存")
	default:
		slog.Error("setup db error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "DB_TEST_FAILED", "数据库连接或扩展检测失败")
	}
}

// SetupInit 执行首次初始化。
func (h *Handler) SetupInit(w http.ResponseWriter, r *http.Request) {
	var input SetupInitInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	session, err := h.svc.SetupInit(r.Context(), input)
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	h.writeSession(w, session)
}

// Login 处理账号密码登录。
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Login    string `json:"login"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	login := input.Login
	if login == "" {
		login = input.Username
	}
	session, err := h.svc.Login(r.Context(), login, input.Password)
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	h.writeSession(w, session)
}

// Logout 清除登录 Cookie。
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	h.clearCookies(w)
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// Refresh 使用刷新 Cookie 续期会话。
func (h *Handler) Refresh(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(middleware.CookieRefresh)
	if err != nil || cookie.Value == "" {
		httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效")
		return
	}
	session, err := h.svc.Refresh(r.Context(), cookie.Value)
	if err != nil {
		h.clearCookies(w)
		httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效")
		return
	}
	h.writeSession(w, session)
}

// CreateInvite 生成邀请链接令牌。
func (h *Handler) CreateInvite(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	var input struct {
		Role      string `json:"role"`
		ExpiresIn string `json:"expires_in"`
	}
	_ = json.NewDecoder(r.Body).Decode(&input)
	ttl := 7 * 24 * time.Hour
	if input.ExpiresIn != "" {
		if parsed, err := time.ParseDuration(input.ExpiresIn); err == nil {
			ttl = parsed
		}
	}
	raw, invite, err := h.svc.CreateInvite(r.Context(), user.ID, input.Role, ttl)
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "无法创建邀请")
		return
	}
	httpx.Data(w, http.StatusCreated, map[string]any{
		"token":      raw,
		"role":       invite.Role,
		"expires_at": invite.ExpiresAt.Time,
		"invite_url": "/register?invite=" + raw,
	})
}

// Register 凭邀请码注册。
func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	var input RegisterInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	session, err := h.svc.Register(r.Context(), input)
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	h.writeSession(w, session)
}

// Me 返回当前用户。
func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	profile, err := h.svc.Me(r.Context(), user.ID)
	if err != nil {
		httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效")
		return
	}
	httpx.Data(w, http.StatusOK, profile)
}

// UpdatePreferences 更新当前用户偏好。
func (h *Handler) UpdatePreferences(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	var payload json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	profile, err := h.svc.UpdatePreferences(r.Context(), user.ID, payload)
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_PREFERENCES", "偏好设置无效")
		return
	}
	httpx.Data(w, http.StatusOK, profile)
}

func (h *Handler) writeSession(w http.ResponseWriter, session Session) {
	http.SetCookie(w, cookie(middleware.CookieAccess, session.AccessToken, h.accessTTL, h.cookieSecure))
	http.SetCookie(w, cookie(middleware.CookieRefresh, session.RefreshToken, h.refreshTTL, h.cookieSecure))
	httpx.Data(w, http.StatusOK, map[string]any{"user": session.User})
}

func (h *Handler) clearCookies(w http.ResponseWriter) {
	http.SetCookie(w, cookie(middleware.CookieAccess, "", -time.Hour, h.cookieSecure))
	http.SetCookie(w, cookie(middleware.CookieRefresh, "", -time.Hour, h.cookieSecure))
}

func cookie(name, value string, ttl time.Duration, secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		Expires:  time.Now().Add(ttl),
		MaxAge:   int(ttl.Seconds()),
	}
}

func writeAuthError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrAlreadyInitialized):
		httpx.Error(w, r, http.StatusConflict, "ALREADY_INITIALIZED", "系统已完成初始化")
	case errors.Is(err, ErrNotInitialized):
		httpx.Error(w, r, http.StatusConflict, "NOT_INITIALIZED", "请先完成初始化")
	case errors.Is(err, ErrInvalidCredentials):
		httpx.Error(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "用户名或密码错误")
	case errors.Is(err, ErrInviteInvalid):
		httpx.Error(w, r, http.StatusBadRequest, "INVITE_INVALID", "邀请码无效或已过期")
	case errors.Is(err, ErrRuntimeNotReady):
		httpx.Error(w, r, http.StatusServiceUnavailable, "RUNTIME_NOT_READY", "请先完成数据库配置")
	case errors.Is(err, ErrConflict):
		httpx.Error(w, r, http.StatusConflict, "CONFLICT", "用户名或邮箱已存在")
	default:
		slog.Error("auth request error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "请求参数无效或操作失败")
	}
}
