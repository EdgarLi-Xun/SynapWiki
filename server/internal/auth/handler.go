package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/db"
	rt "github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/version"
)

// Handler 暴露初始化与认证 HTTP 接口。
type Handler struct {
	svc          *Service
	rt           *rt.Runtime
	store        storage.Store
	audit        *audit.Service
	cookieSecure bool
	accessTTL    time.Duration
	refreshTTL   time.Duration
}

// NewHandler 创建认证处理器。
func NewHandler(svc *Service, runtime *rt.Runtime, cookieSecure bool, accessTTL, refreshTTL time.Duration) *Handler {
	return &Handler{svc: svc, rt: runtime, cookieSecure: cookieSecure, accessTTL: accessTTL, refreshTTL: refreshTTL}
}

// SetStore 注入头像文件存储。
func (h *Handler) SetStore(store storage.Store) {
	h.store = store
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	h.audit = svc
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
	registrationMode := RegistrationModeInviteOnly
	registrationLocked := false
	if h.svc != nil {
		mode, locked, err := h.svc.GetRegistrationStatus(r.Context())
		if err != nil {
			httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "无法读取注册策略")
			return
		}
		registrationMode = mode
		registrationLocked = locked
	}
	httpx.Data(w, http.StatusOK, map[string]any{
		"db_configured":        configured,
		"db_source":            source,
		"initialized":          initialized,
		"setup_token_required": tokenRequired,
		"registration_mode":    registrationMode,
		"registration_locked":  registrationLocked,
		"app_version":          version.Current,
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
		h.audit.RecordFromRequest(r, audit.Entry{
			Category:     "auth",
			Action:       "setup.db_save",
			ResourceType: "database",
			Outcome:      audit.OutcomeFailure,
			Summary:      "保存数据库配置失败",
		})
		writeSetupDBError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "setup.db_save",
		ResourceType: "database",
		Outcome:      audit.OutcomeSuccess,
		Summary:      "保存数据库配置并激活运行时",
		Details:      map[string]any{"db_source": h.rt.DatabaseSource()},
	})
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
		h.audit.RecordFromRequest(r, audit.Entry{
			Category:     "auth",
			Action:       "setup.init",
			ResourceType: "system",
			Outcome:      audit.OutcomeFailure,
			Summary:      "系统首次初始化失败",
		})
		writeAuthError(w, r, err)
		return
	}
	uid := session.User.ID
	h.audit.RecordFromRequest(r, audit.Entry{
		ActorID:      &uid,
		ActorName:    session.User.DisplayName,
		ActorRole:    session.User.GlobalRole,
		Category:     "auth",
		Action:       "setup.init",
		ResourceType: "user",
		ResourceID:   uid.String(),
		ResourceName: session.User.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "完成系统初始化并创建管理员账号",
	})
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
		outcome := audit.OutcomeFailure
		if errors.Is(err, ErrInvalidCredentials) {
			outcome = audit.OutcomeDenied
		}
		h.audit.RecordFromRequest(r, audit.Entry{
			ActorName:    login,
			Category:     "auth",
			Action:       "auth.login",
			ResourceType: "session",
			Outcome:      outcome,
			Summary:      "账号登录失败",
			Details:      map[string]any{"login": login},
		})
		writeAuthError(w, r, err)
		return
	}
	uid := session.User.ID
	h.audit.RecordFromRequest(r, audit.Entry{
		ActorID:      &uid,
		ActorName:    session.User.DisplayName,
		ActorRole:    session.User.GlobalRole,
		Category:     "auth",
		Action:       "auth.login",
		ResourceType: "session",
		ResourceID:   uid.String(),
		ResourceName: session.User.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "账号登录成功",
	})
	h.writeSession(w, session)
}

// Logout 清除登录 Cookie。
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.logout",
		ResourceType: "session",
		Outcome:      audit.OutcomeSuccess,
		Summary:      "退出登录",
	})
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
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil && !errors.Is(err, io.EOF) {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
			return
		}
	}
	ttl := 7 * 24 * time.Hour
	if strings.TrimSpace(input.ExpiresIn) != "" {
		parsed, err := time.ParseDuration(strings.TrimSpace(input.ExpiresIn))
		if err != nil || ValidateInviteTTL(parsed) != nil {
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_INVITE", "邀请有效期格式无效（需大于 0 且不超过 720h）")
			return
		}
		ttl = parsed
	}
	raw, invite, err := h.svc.CreateInvite(r.Context(), user.ID, input.Role, ttl)
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.invite_create",
		ResourceType: "invite",
		ResourceID:   invite.ID.String(),
		ResourceName: invite.Role,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "创建邀请链接（角色: " + invite.Role + "）",
		Details: map[string]any{
			"role":       invite.Role,
			"expires_at": invite.ExpiresAt.Time.UTC().Format(time.RFC3339),
		},
	})
	httpx.Data(w, http.StatusCreated, map[string]any{
		"id":         invite.ID,
		"token":      raw,
		"role":       invite.Role,
		"expires_at": invite.ExpiresAt.Time,
		"invite_url": "/register?invite=" + raw,
	})
}

// ListInvites 返回邀请记录列表（管理员）。
func (h *Handler) ListInvites(w http.ResponseWriter, r *http.Request) {
	items, err := h.svc.ListInvites(r.Context())
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

// DeleteInvite 撤销未消费的邀请记录（管理员）。
func (h *Handler) DeleteInvite(w http.ResponseWriter, r *http.Request) {
	inviteID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "邀请标识无效")
		return
	}
	if err := h.svc.DeleteInvite(r.Context(), inviteID); err != nil {
		writeAuthError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.invite_delete",
		ResourceType: "invite",
		ResourceID:   inviteID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "撤销邀请链接",
	})
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// GetAuthSettings 返回注册策略配置（管理员）。
func (h *Handler) GetAuthSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := h.svc.GetAuthSettings(r.Context())
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, settings)
}

// UpdateAuthSettings 更新注册策略配置（管理员）。
func (h *Handler) UpdateAuthSettings(w http.ResponseWriter, r *http.Request) {
	var input struct {
		RegistrationMode string `json:"registration_mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	settings, err := h.svc.UpdateAuthSettings(r.Context(), input.RegistrationMode)
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.settings_update",
		ResourceType: "settings",
		ResourceID:   authSettingsKey,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新注册策略为 " + settings.RegistrationMode,
		Details:      map[string]any{"registration_mode": settings.RegistrationMode},
	})
	httpx.Data(w, http.StatusOK, settings)
}

// CreateUser 由管理员直接创建用户（含独立个人私有空间）。
func (h *Handler) CreateUser(w http.ResponseWriter, r *http.Request) {
	var input CreateUserInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	created, err := h.svc.CreateUserByAdmin(r.Context(), input)
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.user_create",
		ResourceType: "user",
		ResourceID:   created.ID.String(),
		ResourceName: created.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "管理员创建用户 " + created.Username,
		Details:      map[string]any{"role": created.GlobalRole, "display_name": created.DisplayName},
	})
	httpx.Data(w, http.StatusCreated, created)
}

// ListUsers 返回系统用户列表（管理员）。
func (h *Handler) ListUsers(w http.ResponseWriter, r *http.Request) {
	items, err := h.svc.ListUsers(r.Context())
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	httpx.Data(w, http.StatusOK, items)
}

// UpdateUser 更新用户显示名或全局角色（管理员）。
func (h *Handler) UpdateUser(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "用户标识无效")
		return
	}
	var input UpdateUserInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	updated, err := h.svc.UpdateUser(r.Context(), targetID, input)
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.user_update",
		ResourceType: "user",
		ResourceID:   updated.ID.String(),
		ResourceName: updated.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "管理员更新用户 " + updated.Username,
		Details:      map[string]any{"role": updated.GlobalRole, "display_name": updated.DisplayName},
	})
	httpx.Data(w, http.StatusOK, updated)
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
		h.audit.RecordFromRequest(r, audit.Entry{
			ActorName:    input.Username,
			Category:     "auth",
			Action:       "auth.register",
			ResourceType: "user",
			Outcome:      audit.OutcomeFailure,
			Summary:      "账号注册失败",
			Details:      map[string]any{"username": input.Username},
		})
		writeAuthError(w, r, err)
		return
	}
	uid := session.User.ID
	h.audit.RecordFromRequest(r, audit.Entry{
		ActorID:      &uid,
		ActorName:    session.User.DisplayName,
		ActorRole:    session.User.GlobalRole,
		Category:     "auth",
		Action:       "auth.register",
		ResourceType: "user",
		ResourceID:   uid.String(),
		ResourceName: session.User.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "新用户注册成功",
	})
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

// UpdateProfile 更新当前用户基础信息（显示名、用户名、邮箱）。
func (h *Handler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	var input UpdateProfileInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	profile, err := h.svc.UpdateProfile(r.Context(), user.ID, input)
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.profile_update",
		ResourceType: "user",
		ResourceID:   user.ID.String(),
		ResourceName: profile.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新个人基础信息",
	})
	httpx.Data(w, http.StatusOK, profile)
}

// ChangePassword 校验当前密码并修改为新密码，同时刷新会话 Cookie。
func (h *Handler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	var input ChangePasswordInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	session, err := h.svc.ChangePassword(r.Context(), user.ID, input)
	if err != nil {
		h.audit.RecordFromRequest(r, audit.Entry{
			Category:     "auth",
			Action:       "auth.password_change",
			ResourceType: "user",
			ResourceID:   user.ID.String(),
			Outcome:      audit.OutcomeFailure,
			Summary:      "修改密码失败",
		})
		writeAuthError(w, r, err)
		return
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.password_change",
		ResourceType: "user",
		ResourceID:   user.ID.String(),
		ResourceName: session.User.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "修改登录密码",
	})
	h.writeSession(w, session)
}

// UploadAvatar 上传当前用户头像（PNG/JPEG/GIF/WebP，不超过 2MB）。
func (h *Handler) UploadAvatar(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "头像存储未初始化")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, MaxAvatarBytes+(1<<20))
	if err := r.ParseMultipartForm(MaxAvatarBytes + (512 << 10)); err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "无法解析头像上传内容（大小不超过 2MB）")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "缺少头像文件")
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, MaxAvatarBytes+1))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "读取头像文件失败")
		return
	}
	if len(data) == 0 {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "头像文件不能为空")
		return
	}
	if len(data) > MaxAvatarBytes {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "头像图片不能超过 2MB")
		return
	}

	key, _, _, err := h.store.Save(r.Context(), bytes.NewReader(data), header.Filename, header.Header.Get("Content-Type"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "仅支持 PNG/JPEG/GIF/WebP 图片且不超过 2MB")
		return
	}
	profile, oldKey, err := h.svc.UpdateAvatar(r.Context(), user.ID, key)
	if err != nil {
		_ = h.store.Delete(key)
		writeAuthError(w, r, err)
		return
	}
	if oldKey != "" {
		if delErr := h.store.Delete(oldKey); delErr != nil {
			slog.Warn("delete old avatar failed", "user_id", user.ID, "key", oldKey, "err", delErr)
		}
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.avatar_update",
		ResourceType: "user",
		ResourceID:   user.ID.String(),
		ResourceName: profile.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新个人头像",
	})
	httpx.Data(w, http.StatusOK, profile)
}

// DeleteAvatar 移除当前用户头像并恢复默认首字母显示。
func (h *Handler) DeleteAvatar(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	profile, oldKey, err := h.svc.ClearAvatar(r.Context(), user.ID)
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	if oldKey != "" && h.store != nil {
		if delErr := h.store.Delete(oldKey); delErr != nil {
			slog.Warn("delete avatar file failed", "user_id", user.ID, "key", oldKey, "err", delErr)
		}
	}
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.avatar_delete",
		ResourceType: "user",
		ResourceID:   user.ID.String(),
		ResourceName: profile.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "移除个人头像",
	})
	httpx.Data(w, http.StatusOK, profile)
}

// GetAvatar 鉴权读取指定用户的本地头像文件。
func (h *Handler) GetAvatar(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		httpx.Error(w, r, http.StatusNotFound, "AVATAR_NOT_FOUND", "头像不存在")
		return
	}
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "用户标识无效")
		return
	}
	key, err := h.svc.GetAvatarKey(r.Context(), targetID)
	if err != nil {
		writeAuthError(w, r, err)
		return
	}
	file, contentType, err := h.store.Open(key)
	if err != nil {
		httpx.Error(w, r, http.StatusNotFound, "AVATAR_NOT_FOUND", "头像不存在")
		return
	}
	defer file.Close()
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Vary", "Cookie, Authorization")
	_, _ = io.Copy(w, file)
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
	case errors.Is(err, ErrInvalidInviteInput):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_INVITE", "邀请角色或有效期无效（角色仅支持 member/viewer，有效期不超过 30 天）")
	case errors.Is(err, ErrInviteNotFound):
		httpx.Error(w, r, http.StatusNotFound, "INVITE_NOT_FOUND", "邀请记录不存在")
	case errors.Is(err, ErrInviteAlreadyConsumed):
		httpx.Error(w, r, http.StatusConflict, "INVITE_CONSUMED", "已使用的邀请无法撤销")
	case errors.Is(err, ErrUserNotFound):
		httpx.Error(w, r, http.StatusNotFound, "USER_NOT_FOUND", "用户不存在")
	case errors.Is(err, ErrLastAdmin):
		httpx.Error(w, r, http.StatusConflict, "LAST_ADMIN", "系统至少需保留一名管理员")
	case errors.Is(err, ErrInvalidUserInput):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_USER", "显示名或角色取值无效")
	case errors.Is(err, ErrInvalidProfile):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_PROFILE", "基础信息格式无效（显示名 1~80 字，用户名 3~64 位字母/数字/._-，邮箱需合法）")
	case errors.Is(err, ErrInvalidPassword):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_PASSWORD", "密码输入无效（需填写当前密码，新密码 8~128 位且不同于当前密码）")
	case errors.Is(err, ErrWrongPassword):
		httpx.Error(w, r, http.StatusBadRequest, "WRONG_PASSWORD", "当前密码错误")
	case errors.Is(err, ErrPasswordNotSet):
		httpx.Error(w, r, http.StatusBadRequest, "PASSWORD_NOT_SET", "当前账号未设置本地密码")
	case errors.Is(err, ErrAvatarNotFound):
		httpx.Error(w, r, http.StatusNotFound, "AVATAR_NOT_FOUND", "头像不存在")
	case errors.Is(err, ErrInvalidAvatar):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "仅支持 PNG/JPEG/GIF/WebP 图片且不超过 2MB")
	case errors.Is(err, ErrRuntimeNotReady):
		httpx.Error(w, r, http.StatusServiceUnavailable, "RUNTIME_NOT_READY", "请先完成数据库配置")
	case errors.Is(err, ErrConflict):
		httpx.Error(w, r, http.StatusConflict, "CONFLICT", "用户名或邮箱已存在")
	case errors.Is(err, ErrPersonalSpaceConflict):
		httpx.Error(w, r, http.StatusConflict, "CONFLICT", "默认个人空间标识已被占用，请更换用户名")
	case errors.Is(err, ErrRegistrationDisabled):
		httpx.Error(w, r, http.StatusForbidden, "REGISTRATION_DISABLED", "当前系统已禁止注册，请联系管理员创建账号")
	case errors.Is(err, ErrRegistrationLocked):
		httpx.Error(w, r, http.StatusConflict, "REGISTRATION_LOCKED", "当前已通过环境变量 DISABLE_REGISTRATION 锁定为禁止注册，无法在界面修改")
	case errors.Is(err, ErrInvalidAuthSettings):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AUTH_SETTINGS", "注册模式取值无效（仅支持 disabled、invite_only 或 open）")
	case errors.Is(err, ErrInvalidCreateUser):
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_USER", "用户信息无效（显示名 1~80 字，用户名 3~64 位字母/数字/._-，邮箱需合法，密码 8~128 位，角色仅支持 admin/member/viewer）")
	default:
		slog.Error("auth request error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "请求参数无效或操作失败")
	}
}
