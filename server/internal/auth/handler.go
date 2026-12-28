// Package auth 提供系统初始化、本地与扩展身份认证、会话令牌、邀请码及用户管理 HTTP 与业务能力。
package auth

import (
	"bytes"
	"context"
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
	// svc 提供初始化、登录、注册、会话、邀请与用户管理等核心认证业务逻辑。
	svc *Service
	// rt 管理运行时数据库配置探测、落盘保存与连接池激活状态。
	rt *rt.Runtime
	// store 负责持久化并读取用户头像文件；为 nil 时表示未启用头像存储。
	store storage.Store
	// audit 记录认证、初始化、用户及策略变更等安全审计日志。
	audit *audit.Service
	// cookieSecure 控制下发的会话 Cookie 是否仅通过 HTTPS 传输。
	cookieSecure bool
	// accessTTL 控制访问令牌 Cookie 的有效期时长。
	accessTTL time.Duration
	// refreshTTL 控制刷新令牌 Cookie 的有效期时长。
	refreshTTL time.Duration
}

// NewHandler 创建认证处理器。
func NewHandler(svc *Service, runtime *rt.Runtime, cookieSecure bool, accessTTL, refreshTTL time.Duration) *Handler {
	// 组装核心依赖与 Cookie 安全参数并返回处理器实例。
	return &Handler{svc: svc, rt: runtime, cookieSecure: cookieSecure, accessTTL: accessTTL, refreshTTL: refreshTTL}
}

// SetStore 注入头像文件存储。
func (h *Handler) SetStore(store storage.Store) {
	// 绑定用于保存、读取与删除用户头像的存储实现。
	h.store = store
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	// 绑定用于记录关键认证操作轨迹的审计服务实例。
	h.audit = svc
}

// SetupStatus 返回数据库与系统初始化状态。
func (h *Handler) SetupStatus(w http.ResponseWriter, r *http.Request) {
	// 初始化状态默认置为 false，仅在运行时就绪且业务服务可用时查询数据库。
	initialized := false
	if h.rt != nil && h.rt.IsReady() && h.svc != nil {
		// 查询系统是否已完成首次管理员初始化。
		value, err := h.svc.Initialized(r.Context())
		if err != nil {
			// 数据库读取失败时返回 500 内部错误响应。
			httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "无法读取初始化状态")
			return
		}
		// 写入查询到的初始化完成标记。
		initialized = value
	}
	// 无运行时对象时采用保守默认值：未配置数据源且默认需要 Setup Token。
	source := "none"
	configured := false
	tokenRequired := true
	if h.rt != nil {
		// 从运行时读取当前数据库配置来源、就绪状态与 Setup Token 校验要求。
		source = h.rt.DatabaseSource()
		configured = h.rt.IsReady()
		tokenRequired = h.rt.SetupTokenRequired()
	}
	// 注册策略默认回退为仅邀请注册且未锁定，仅在服务可用时读取实际策略。
	registrationMode := RegistrationModeInviteOnly
	registrationLocked := false
	if h.svc != nil {
		// 读取当前生效的注册模式以及是否被环境变量强制锁定。
		mode, locked, err := h.svc.GetRegistrationStatus(r.Context())
		if err != nil {
			// 策略读取失败时返回 500 内部错误响应。
			httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "无法读取注册策略")
			return
		}
		// 记录实际注册模式与锁定状态。
		registrationMode = mode
		registrationLocked = locked
	}
	// 返回初始化向导与前端登录页所需的系统状态快照。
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
	// 从请求体与请求头解析数据库连接参数及可选的 Setup Token。
	input, token, err := decodeDBSetup(r)
	if err != nil {
		// JSON 解析失败时返回 400 无效请求体错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 根据探测参数拼装 PostgreSQL DSN 连接字符串并校验必填项。
	dsn, err := db.BuildDSN(input)
	if err != nil {
		// 连接信息不完整或非法时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_DSN", "数据库连接信息不完整")
		return
	}
	// 委派运行时校验 Setup Token 并探测目标数据库连通性与必需扩展。
	result, err := h.rt.TestDatabase(r.Context(), token, dsn)
	if err != nil {
		// 将运行时探测错误映射为对应 HTTP 状态码与业务错误码。
		writeSetupDBError(w, r, err)
		return
	}
	// 探测成功，原样返回数据库版本与扩展检测结果。
	httpx.Data(w, http.StatusOK, result)
}

// SetupDBSave 保存数据库配置并激活运行时。
func (h *Handler) SetupDBSave(w http.ResponseWriter, r *http.Request) {
	// 从请求体与请求头解析数据库连接参数及可选的 Setup Token。
	input, token, err := decodeDBSetup(r)
	if err != nil {
		// JSON 解码失败时返回 400 无效请求体错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 根据输入参数构建 PostgreSQL DSN 连接字符串。
	dsn, err := db.BuildDSN(input)
	if err != nil {
		// 参数缺失导致 DSN 构建失败时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_DSN", "数据库连接信息不完整")
		return
	}
	// 校验 Setup Token、持久化数据库配置并激活运行时连接池与迁移。
	if err := h.rt.SaveAndActivate(r.Context(), token, dsn); err != nil {
		// 保存或激活失败时记录失败审计事件（不写入敏感 DSN 或密码）。
		h.audit.RecordFromRequest(r, audit.Entry{
			Category:     "auth",
			Action:       "setup.db_save",
			ResourceType: "database",
			Outcome:      audit.OutcomeFailure,
			Summary:      "保存数据库配置失败",
		})
		// 返回映射后的数据库初始化错误响应。
		writeSetupDBError(w, r, err)
		return
	}
	// 保存并激活成功，记录审计事件及当前配置来源。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "setup.db_save",
		ResourceType: "database",
		Outcome:      audit.OutcomeSuccess,
		Summary:      "保存数据库配置并激活运行时",
		Details:      map[string]any{"db_source": h.rt.DatabaseSource()},
	})
	// 返回配置已完成标志与数据库配置来源。
	httpx.Data(w, http.StatusOK, map[string]any{"db_configured": true, "db_source": h.rt.DatabaseSource()})
}

// decodeDBSetup 解析数据库初始化请求体，并支持从请求头 X-Setup-Token 兜底读取安装令牌。
func decodeDBSetup(r *http.Request) (db.ProbeInput, string, error) {
	// 匿名载荷结构体同时接收数据库连接字段与安装令牌字段。
	var payload struct {
		// 嵌入数据库探测输入参数（主机、端口、库名、账号等）。
		db.ProbeInput
		// SetupToken 为可选的初始化安装令牌（JSON 字段）。
		SetupToken string `json:"setup_token"`
	}
	// 从 HTTP 请求体反序列化 JSON 载荷。
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		// 解码失败时返回零值与原始错误。
		return db.ProbeInput{}, "", err
	}
	// 优先使用请求体中的 SetupToken，若为空则回退读取 X-Setup-Token 请求头。
	token := payload.SetupToken
	if token == "" {
		// 从请求头提取安装令牌。
		token = r.Header.Get("X-Setup-Token")
	}
	// 返回解析得到的连接探测参数与最终安装令牌。
	return payload.ProbeInput, token, nil
}

// writeSetupDBError 将运行时数据库探测或保存错误转换为统一的 HTTP 错误响应。
func writeSetupDBError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, rt.ErrInvalidSetupToken):
		// 安装令牌校验失败时返回 403 禁止访问。
		httpx.Error(w, r, http.StatusForbidden, "SETUP_TOKEN_INVALID", "Setup Token 无效")
	case errors.Is(err, rt.ErrAlreadyConfigured):
		// 数据库已完成配置时返回 409 冲突，禁止重复覆盖。
		httpx.Error(w, r, http.StatusConflict, "DB_ALREADY_CONFIGURED", "数据库已配置")
	case errors.Is(err, rt.ErrSaveInProgress):
		// 并发保存配置进行中时返回 409 冲突提示稍后重试。
		httpx.Error(w, r, http.StatusConflict, "DB_SAVE_IN_PROGRESS", "数据库配置正在保存")
	default:
		// 其余错误记录服务端结构化日志（附请求 ID），并对外返回脱敏的 400 提示。
		slog.Error("setup db error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "DB_TEST_FAILED", "数据库连接或扩展检测失败")
	}
}

// SetupInit 执行首次初始化。
func (h *Handler) SetupInit(w http.ResponseWriter, r *http.Request) {
	// 解码首次初始化参数（管理员账号与系统基础信息）。
	var input SetupInitInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// 请求体不是合法 JSON 时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 执行初始化事务，创建首个管理员及默认空间并签发登录会话。
	if strings.TrimSpace(input.Space.Name) == "" && httpx.IsEnglish(r) {
		input.Space.Name = "Personal Space"
	}
	session, err := h.svc.SetupInit(r.Context(), input)
	if err != nil {
		// 初始化失败时记录审计失败事件。
		h.audit.RecordFromRequest(r, audit.Entry{
			Category:     "auth",
			Action:       "setup.init",
			ResourceType: "system",
			Outcome:      audit.OutcomeFailure,
			Summary:      "系统首次初始化失败",
		})
		// 将认证业务错误映射为对应 HTTP 响应。
		writeAuthError(w, r, err)
		return
	}
	// 取出新建管理员 ID 指针供审计日志记录操作者身份。
	uid := session.User.ID
	// 记录首次初始化成功审计事件。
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
	// 写入访问与刷新 Cookie 并返回管理员用户信息。
	h.writeSession(w, session)
}

// Login 处理账号密码登录。
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	// 匿名结构体兼容 login 与 username 两种登录账号字段名。
	var input struct {
		// Login 支持填写用户名或邮箱。
		Login string `json:"login"`
		// Username 为历史/兼容字段，在 Login 为空时作为登录名兜底。
		Username string `json:"username"`
		// Password 为用户提交的明文登录密码。
		Password string `json:"password"`
	}
	// 从请求体解码登录凭据。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// JSON 无效时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 优先读取 login 字段，若为空则回退使用 username 字段。
	login := input.Login
	if login == "" {
		// 回退采用 username 字段作为登录账号。
		login = input.Username
	}
	// 调用业务层校验凭据并签发新会话令牌。
	session, err := h.svc.Login(r.Context(), login, input.Password)
	if err != nil {
		// 默认将异常视为普通失败，仅当凭据错误时标记为拒绝访问（denied）。
		outcome := audit.OutcomeFailure
		if errors.Is(err, ErrInvalidCredentials) {
			// 用户名或密码不匹配时记为拒绝结果。
			outcome = audit.OutcomeDenied
		}
		// 记录登录失败审计日志（只记录登录名，绝不记录密码）。
		h.audit.RecordFromRequest(r, audit.Entry{
			ActorName:    login,
			Category:     "auth",
			Action:       "auth.login",
			ResourceType: "session",
			Outcome:      outcome,
			Summary:      "账号登录失败",
			Details:      map[string]any{"login": login},
		})
		// 将登录错误映射为对应 HTTP 响应。
		writeAuthError(w, r, err)
		return
	}
	// 取出登录用户 ID 指针供审计日志归属操作者。
	uid := session.User.ID
	// 记录账号登录成功审计事件。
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
	// 写入登录会话 Cookie 并返回用户信息。
	h.writeSession(w, session)
}

// TokenVersion 供 RequireJWTWithVersion 校验令牌版本号。
func (h *Handler) TokenVersion(ctx context.Context, userID uuid.UUID) (int, error) {
	// 透传查询指定用户当前在服务端保存的 token_version。
	return h.svc.TokenVersion(ctx, userID)
}

// Logout 递增当前用户 token_version 令旧会话失效，并清除登录 Cookie。
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	// 尝试从请求头或 Cookie 中提取待登出用户 ID；解析不到时保持为 nil。
	var actorID *uuid.UUID
	if uid := h.resolveLogoutUserID(r); uid != uuid.Nil {
		// 递增该用户服务端令牌版本号，使所有已签发的旧 JWT 立即失效；忽略递增错误确保仍能清理 Cookie。
		_, _ = h.svc.BumpTokenVersion(r.Context(), uid)
		// 拷贝到独立变量并取地址供审计记录使用。
		id := uid
		actorID = &id
	}
	// 记录退出登录审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		ActorID:      actorID,
		Category:     "auth",
		Action:       "auth.logout",
		ResourceType: "session",
		Outcome:      audit.OutcomeSuccess,
		Summary:      "退出登录",
	})
	// 下发过期 Cookie 以清除浏览器端访问令牌与刷新令牌。
	h.clearCookies(w)
	// 返回退出成功确认。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// resolveLogoutUserID 按 Authorization Bearer、访问 Cookie、刷新 Cookie 的顺序尽量解析当前用户 ID。
func (h *Handler) resolveLogoutUserID(r *http.Request) uuid.UUID {
	// 获取用于校验 JWT 签名的服务端密钥。
	secret := h.svc.cfg.JWTSecret
	// 优先尝试从 Authorization 请求头解析 Bearer 访问令牌。
	if hdr := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(hdr, "Bearer ") {
		// 去除 Bearer 前缀并清理空白字符。
		raw := strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
		// 仅当访问令牌签名有效且类型匹配时提取 Subject 用户 ID。
		if claims, err := ParseToken(secret, raw, TokenTypeAccess); err == nil {
			if uid, err := uuid.Parse(claims.Subject); err == nil {
				// 成功解析则返回该用户 UUID。
				return uid
			}
		}
	}
	// 其次尝试从访问令牌 Cookie 中解析用户 ID。
	if c, err := r.Cookie(middleware.CookieAccess); err == nil && c.Value != "" {
		// 校验访问令牌签名及令牌类型。
		if claims, err := ParseToken(secret, c.Value, TokenTypeAccess); err == nil {
			if uid, err := uuid.Parse(claims.Subject); err == nil {
				// 成功解析则返回该用户 UUID。
				return uid
			}
		}
	}
	// 最后回退尝试从刷新令牌 Cookie 中解析用户 ID（兼容访问令牌已过期但仍持有效刷新令牌的场景）。
	if c, err := r.Cookie(middleware.CookieRefresh); err == nil && c.Value != "" {
		// 校验刷新令牌签名及令牌类型。
		if claims, err := ParseToken(secret, c.Value, TokenTypeRefresh); err == nil {
			if uid, err := uuid.Parse(claims.Subject); err == nil {
				// 成功解析则返回该用户 UUID。
				return uid
			}
		}
	}
	// 均未能解析出有效用户 ID 时返回零值 UUID。
	return uuid.Nil
}

// Refresh 使用刷新 Cookie 续期会话。
func (h *Handler) Refresh(w http.ResponseWriter, r *http.Request) {
	// 读取请求携带的刷新令牌 Cookie。
	cookie, err := r.Cookie(middleware.CookieRefresh)
	if err != nil || cookie.Value == "" {
		// 缺少刷新 Cookie 或值为空时返回 401 未授权。
		httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效")
		return
	}
	// 调用业务层校验刷新令牌有效性并签发新的访问/刷新令牌对。
	session, err := h.svc.Refresh(r.Context(), cookie.Value)
	if err != nil {
		// 续期失败时同步清除客户端残留的无效 Cookie 并返回 401。
		h.clearCookies(w)
		httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效")
		return
	}
	// 下发续期后的新会话 Cookie 并返回当前用户信息。
	h.writeSession(w, session)
}

// CreateInvite 生成邀请链接令牌。
func (h *Handler) CreateInvite(w http.ResponseWriter, r *http.Request) {
	// 从鉴权上下文提取当前管理员用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 定义邀请创建请求载荷。
	var input struct {
		// Role 指定被邀请用户注册后获得的全局角色（member 或 viewer）。
		Role string `json:"role"`
		// ExpiresIn 为 Go Duration 格式的有效期字符串（例如 "24h"、"168h"）。
		ExpiresIn string `json:"expires_in"`
	}
	// 允许请求体为空（使用默认角色与默认有效期）；仅在非空且非 EOF 错误时返回 400。
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil && !errors.Is(err, io.EOF) {
			// 非空请求体 JSON 格式错误时拒绝请求。
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
			return
		}
	}
	// 默认邀请有效期为 7 天（168 小时）。
	ttl := 7 * 24 * time.Hour
	// 若调用方显式指定了有效期字符串，则解析并校验其范围（大于 0 且不超过 720h）。
	if strings.TrimSpace(input.ExpiresIn) != "" {
		// 去除首尾空白后按 Go 时间段语法解析。
		parsed, err := time.ParseDuration(strings.TrimSpace(input.ExpiresIn))
		if err != nil || ValidateInviteTTL(parsed) != nil {
			// 格式非法或超出允许时长范围时返回 400 错误。
			httpx.Error(w, r, http.StatusBadRequest, "INVALID_INVITE", "邀请有效期格式无效（需大于 0 且不超过 720h）")
			return
		}
		// 采用校验通过的有效期覆盖默认值。
		ttl = parsed
	}
	// 生成明文邀请令牌并将哈希后的记录写入数据库。
	raw, invite, err := h.svc.CreateInvite(r.Context(), user.ID, input.Role, ttl)
	if err != nil {
		// 将创建错误映射为对应 HTTP 响应。
		writeAuthError(w, r, err)
		return
	}
	// 记录邀请创建成功审计事件（不记录明文邀请令牌，仅记 ID、角色与过期时间）。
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
	// 返回 201 及明文令牌与可分享的相对注册链接（明文令牌仅本次响应返回）。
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
	// 查询全部邀请记录视图列表。
	items, err := h.svc.ListInvites(r.Context())
	if err != nil {
		// 查询失败时返回映射后的认证错误响应。
		writeAuthError(w, r, err)
		return
	}
	// 返回 200 与邀请记录列表。
	httpx.Data(w, http.StatusOK, items)
}

// DeleteInvite 撤销未消费的邀请记录（管理员）。
func (h *Handler) DeleteInvite(w http.ResponseWriter, r *http.Request) {
	// 从路由参数提取并校验邀请记录 UUID。
	inviteID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 标识不是合法 UUID 时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "邀请标识无效")
		return
	}
	// 调用业务层删除尚未被消费的邀请记录。
	if err := h.svc.DeleteInvite(r.Context(), inviteID); err != nil {
		// 不存在或已消费等错误映射为对应 HTTP 响应。
		writeAuthError(w, r, err)
		return
	}
	// 记录邀请撤销成功审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.invite_delete",
		ResourceType: "invite",
		ResourceID:   inviteID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "撤销邀请链接",
	})
	// 返回撤销成功结果。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// GetAuthSettings 返回注册策略配置（管理员）。
func (h *Handler) GetAuthSettings(w http.ResponseWriter, r *http.Request) {
	// 读取当前认证与注册策略配置。
	settings, err := h.svc.GetAuthSettings(r.Context())
	if err != nil {
		// 查询失败时返回映射后的错误响应。
		writeAuthError(w, r, err)
		return
	}
	// 返回 200 与策略配置对象。
	httpx.Data(w, http.StatusOK, settings)
}

// UpdateAuthSettings 更新注册策略配置（管理员）。
func (h *Handler) UpdateAuthSettings(w http.ResponseWriter, r *http.Request) {
	// 定义注册策略更新请求体结构。
	var input struct {
		// RegistrationMode 为目标注册模式（disabled、invite_only 或 open）。
		RegistrationMode string `json:"registration_mode"`
	}
	// 解析 JSON 请求体。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// JSON 解析失败时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 校验锁定状态与模式取值并持久化新策略。
	settings, err := h.svc.UpdateAuthSettings(r.Context(), input.RegistrationMode)
	if err != nil {
		// 将锁定或非法取值等错误映射为对应 HTTP 响应。
		writeAuthError(w, r, err)
		return
	}
	// 记录注册策略更新成功审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.settings_update",
		ResourceType: "settings",
		ResourceID:   authSettingsKey,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新注册策略为 " + settings.RegistrationMode,
		Details:      map[string]any{"registration_mode": settings.RegistrationMode},
	})
	// 返回更新后的策略配置。
	httpx.Data(w, http.StatusOK, settings)
}

// CreateUser 由管理员直接创建用户（含独立个人私有空间）。
func (h *Handler) CreateUser(w http.ResponseWriter, r *http.Request) {
	// 解码管理员创建用户所需的请求参数。
	var input CreateUserInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// 请求体不是合法 JSON 时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用业务层校验字段、创建用户及其个人私有空间。
	created, err := h.svc.CreateUserByAdmin(httpx.WithLocale(r.Context(), httpx.ResolveLocale(r)), input)
	if err != nil {
		// 将创建失败错误（如重名、角色非法等）映射为对应 HTTP 响应。
		writeAuthError(w, r, err)
		return
	}
	// 记录管理员创建用户成功审计事件（不写入明文密码）。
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
	// 返回 201 状态码及新建用户信息。
	httpx.Data(w, http.StatusCreated, created)
}

// ListUsers 返回系统用户列表（管理员）。
func (h *Handler) ListUsers(w http.ResponseWriter, r *http.Request) {
	// 读取系统全部用户列表。
	items, err := h.svc.ListUsers(r.Context())
	if err != nil {
		// 查询失败时返回映射后的认证错误响应。
		writeAuthError(w, r, err)
		return
	}
	// 返回 200 与用户列表。
	httpx.Data(w, http.StatusOK, items)
}

// UpdateUser 更新用户显示名或全局角色（管理员）。
func (h *Handler) UpdateUser(w http.ResponseWriter, r *http.Request) {
	// 解析路由路径中的目标用户 UUID。
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// UUID 非法时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "用户标识无效")
		return
	}
	// 解码待更新的显示名或角色字段。
	var input UpdateUserInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// JSON 解析失败时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 执行用户信息更新（业务层会保护最后一名管理员不可降权）。
	updated, err := h.svc.UpdateUser(r.Context(), targetID, input)
	if err != nil {
		// 将更新失败错误映射为对应 HTTP 响应。
		writeAuthError(w, r, err)
		return
	}
	// 记录管理员更新用户信息审计事件。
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
	// 返回更新后的用户资料。
	httpx.Data(w, http.StatusOK, updated)
}

// ResetUserPassword 管理员直接重置指定用户密码并踢下线其全部旧会话。
func (h *Handler) ResetUserPassword(w http.ResponseWriter, r *http.Request) {
	// 解析路由参数中的目标用户 UUID。
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// 用户标识非法时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "用户标识无效")
		return
	}
	// 匿名载荷结构体仅接收管理员指定的新密码。
	var input struct {
		// NewPassword 为要重置的目标新密码明文。
		NewPassword string `json:"new_password"`
	}
	// 解析请求体 JSON。
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// JSON 无效时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 重置目标用户密码哈希并递增其 token_version 以吊销所有旧会话。
	updated, err := h.svc.AdminResetPassword(r.Context(), targetID, input.NewPassword)
	if err != nil {
		// 将业务错误映射为对应 HTTP 响应。
		writeAuthError(w, r, err)
		return
	}
	// 记录密码重置审计事件（不写入新密码）。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.user_password_reset",
		ResourceType: "user",
		ResourceID:   updated.ID.String(),
		ResourceName: updated.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "管理员重置用户密码 " + updated.Username,
	})
	// 返回操作成功标记及更新后的用户摘要。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true, "user": updated})
}

// Register 凭邀请码注册。
func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	// 解码用户注册载荷（含可选邀请码及账号信息）。
	var input RegisterInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// 请求体 JSON 解析失败时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 校验当前注册策略及邀请码有效性，创建用户与默认个人空间并签发会话。
	session, err := h.svc.Register(httpx.WithLocale(r.Context(), httpx.ResolveLocale(r)), input)
	if err != nil {
		// 注册失败时记录审计失败事件（仅记录用户名，不记录密码与邀请码明文）。
		h.audit.RecordFromRequest(r, audit.Entry{
			ActorName:    input.Username,
			Category:     "auth",
			Action:       "auth.register",
			ResourceType: "user",
			Outcome:      audit.OutcomeFailure,
			Summary:      "账号注册失败",
			Details:      map[string]any{"username": input.Username},
		})
		// 将注册错误映射为对应 HTTP 响应。
		writeAuthError(w, r, err)
		return
	}
	// 提取新注册用户 ID 指针供审计日志记录操作者信息。
	uid := session.User.ID
	// 记录新用户注册成功审计事件。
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
	// 写入登录会话 Cookie 并返回新用户信息。
	h.writeSession(w, session)
}

// Me 返回当前用户。
func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	// 从鉴权上下文提取当前登录用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 查询当前用户最新的完整资料。
	profile, err := h.svc.Me(r.Context(), user.ID)
	if err != nil {
		// 用户不存在或查询失败时视为会话失效，返回 401。
		httpx.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效")
		return
	}
	// 返回 200 与用户资料对象。
	httpx.Data(w, http.StatusOK, profile)
}

// UpdatePreferences 更新当前用户偏好。
func (h *Handler) UpdatePreferences(w http.ResponseWriter, r *http.Request) {
	// 从鉴权上下文提取当前登录用户。
	user, _ := middleware.UserFrom(r.Context())
	// 以原始 JSON 片段接收前端偏好配置，交由业务层校验与合并。
	var payload json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		// 请求体不是合法 JSON 时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 校验并持久化用户偏好设置。
	profile, err := h.svc.UpdatePreferences(r.Context(), user.ID, payload)
	if err != nil {
		// 偏好格式或内容非法时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_PREFERENCES", "偏好设置无效")
		return
	}
	// 返回更新后的用户完整资料。
	httpx.Data(w, http.StatusOK, profile)
}

// UpdateProfile 更新当前用户基础信息（显示名、用户名、邮箱）。
func (h *Handler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	// 从鉴权上下文提取当前登录用户。
	user, _ := middleware.UserFrom(r.Context())
	// 解码待更新的个人基础信息。
	var input UpdateProfileInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// JSON 解析失败时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 校验字段规则与唯一性并更新数据库记录。
	profile, err := h.svc.UpdateProfile(r.Context(), user.ID, input)
	if err != nil {
		// 将格式错误或重名冲突映射为对应 HTTP 响应。
		writeAuthError(w, r, err)
		return
	}
	// 记录更新个人基础信息成功审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.profile_update",
		ResourceType: "user",
		ResourceID:   user.ID.String(),
		ResourceName: profile.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新个人基础信息",
	})
	// 返回更新后的用户资料。
	httpx.Data(w, http.StatusOK, profile)
}

// ChangePassword 校验当前密码并修改为新密码，同时刷新会话 Cookie。
func (h *Handler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	// 从鉴权上下文提取当前登录用户。
	user, _ := middleware.UserFrom(r.Context())
	// 解码当前密码与新密码载荷。
	var input ChangePasswordInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		// JSON 解码失败时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 验证旧密码、更新密码哈希、递增 token_version 并签发新会话令牌。
	session, err := h.svc.ChangePassword(r.Context(), user.ID, input)
	if err != nil {
		// 改密失败时记录审计失败事件。
		h.audit.RecordFromRequest(r, audit.Entry{
			Category:     "auth",
			Action:       "auth.password_change",
			ResourceType: "user",
			ResourceID:   user.ID.String(),
			Outcome:      audit.OutcomeFailure,
			Summary:      "修改密码失败",
		})
		// 将密码校验失败等业务错误映射为对应 HTTP 响应。
		writeAuthError(w, r, err)
		return
	}
	// 改密成功，记录审计事件（绝不记录密码内容）。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.password_change",
		ResourceType: "user",
		ResourceID:   user.ID.String(),
		ResourceName: session.User.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "修改登录密码",
	})
	// 用新签发的会话 Cookie 替换当前浏览器端旧令牌并返回用户信息。
	h.writeSession(w, session)
}

// UploadAvatar 上传当前用户头像（PNG/JPEG/GIF/WebP，不超过 2MB）。
func (h *Handler) UploadAvatar(w http.ResponseWriter, r *http.Request) {
	// 存储后端未注入时返回 503 服务不可用。
	if h.store == nil {
		httpx.Error(w, r, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "头像存储未初始化")
		return
	}
	// 从鉴权上下文提取当前登录用户。
	user, _ := middleware.UserFrom(r.Context())
	// 限制整个请求体大小（头像上限加 1MB multipart 表单开销），防止超大请求耗尽内存。
	r.Body = http.MaxBytesReader(w, r.Body, MaxAvatarBytes+(1<<20))
	// 解析 multipart 表单数据，内存中最多缓冲头像上限加 512KB。
	if err := r.ParseMultipartForm(MaxAvatarBytes + (512 << 10)); err != nil {
		// 表单解析失败或超出体积上限时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "无法解析头像上传内容（大小不超过 2MB）")
		return
	}
	// 获取表单字段名为 "file" 的上传文件与元信息头。
	file, header, err := r.FormFile("file")
	if err != nil {
		// 未携带 file 字段时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "缺少头像文件")
		return
	}
	// 函数退出前关闭上传文件流，避免句柄泄露。
	defer file.Close()

	// 多读取 1 字节用于准确判断是否超过 MaxAvatarBytes 上限。
	data, err := io.ReadAll(io.LimitReader(file, MaxAvatarBytes+1))
	if err != nil {
		// 流读取异常时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "读取头像文件失败")
		return
	}
	// 拒绝空文件上传。
	if len(data) == 0 {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "头像文件不能为空")
		return
	}
	// 文件字节数超出 2MB 上限时拒绝保存。
	if len(data) > MaxAvatarBytes {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "头像图片不能超过 2MB")
		return
	}

	// 将文件写入存储后端，由存储层校验真实类型并返回存储键 key。
	key, _, detected, err := h.store.Save(r.Context(), bytes.NewReader(data), header.Filename, header.Header.Get("Content-Type"))
	if err != nil {
		// 格式不支持或存储校验失败时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "仅支持 PNG/JPEG/GIF/WebP 图片且不超过 2MB")
		return
	}
	// 附件存储已扩展到文档类型，头像仍必须是图片，防止 PDF 等被登记为头像。
	if !storage.IsImageMIME(detected) {
		_ = h.store.Delete(key)
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "仅支持 PNG/JPEG/GIF/WebP 图片且不超过 2MB")
		return
	}
	// 更新数据库中的用户头像存储键，并拿回旧头像存储键用于后续清理。
	profile, oldKey, err := h.svc.UpdateAvatar(r.Context(), user.ID, key)
	if err != nil {
		// 数据库更新失败时尽力删除刚才写入的新文件，避免产生孤儿文件。
		_ = h.store.Delete(key)
		writeAuthError(w, r, err)
		return
	}
	// 若用户此前存在旧头像，尽力删除旧文件；删除失败仅记告警日志不影响主流程。
	if oldKey != "" {
		if delErr := h.store.Delete(oldKey); delErr != nil {
			slog.Warn("delete old avatar failed", "user_id", user.ID, "key", oldKey, "err", delErr)
		}
	}
	// 记录更新个人头像成功审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.avatar_update",
		ResourceType: "user",
		ResourceID:   user.ID.String(),
		ResourceName: profile.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "更新个人头像",
	})
	// 返回更新后的用户资料。
	httpx.Data(w, http.StatusOK, profile)
}

// DeleteAvatar 移除当前用户头像并恢复默认首字母显示。
func (h *Handler) DeleteAvatar(w http.ResponseWriter, r *http.Request) {
	// 从鉴权上下文提取当前登录用户。
	user, _ := middleware.UserFrom(r.Context())
	// 清空数据库中的头像存储键，并取回原头像键以便清理文件。
	profile, oldKey, err := h.svc.ClearAvatar(r.Context(), user.ID)
	if err != nil {
		// 业务错误映射为对应 HTTP 响应。
		writeAuthError(w, r, err)
		return
	}
	// 若原先有头像且存储服务可用，尝试删除底层文件；失败仅记录告警。
	if oldKey != "" && h.store != nil {
		if delErr := h.store.Delete(oldKey); delErr != nil {
			slog.Warn("delete avatar file failed", "user_id", user.ID, "key", oldKey, "err", delErr)
		}
	}
	// 记录移除个人头像成功审计事件。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "auth",
		Action:       "auth.avatar_delete",
		ResourceType: "user",
		ResourceID:   user.ID.String(),
		ResourceName: profile.Username,
		Outcome:      audit.OutcomeSuccess,
		Summary:      "移除个人头像",
	})
	// 返回清理头像后的用户资料。
	httpx.Data(w, http.StatusOK, profile)
}

// GetAvatar 鉴权读取指定用户的本地头像文件。
func (h *Handler) GetAvatar(w http.ResponseWriter, r *http.Request) {
	// 未配置头像存储时直接返回 404。
	if h.store == nil {
		httpx.Error(w, r, http.StatusNotFound, "AVATAR_NOT_FOUND", "头像不存在")
		return
	}
	// 解析路径参数中的目标用户 UUID。
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		// UUID 非法时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "用户标识无效")
		return
	}
	// 查询目标用户关联的头像存储键。
	key, err := h.svc.GetAvatarKey(r.Context(), targetID)
	if err != nil {
		// 用户不存在或未设置头像时映射对应 HTTP 错误。
		writeAuthError(w, r, err)
		return
	}
	// 从本地存储打开头像文件流及探测到的 MIME 类型。
	file, contentType, err := h.store.Open(key)
	if err != nil {
		// 底层文件缺失或不可读时返回 404。
		httpx.Error(w, r, http.StatusNotFound, "AVATAR_NOT_FOUND", "头像不存在")
		return
	}
	// 确保响应完成后关闭文件句柄。
	defer file.Close()
	// 缺少 MIME 类型时回退为通用二进制流类型。
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	// 设置内容类型响应头。
	w.Header().Set("Content-Type", contentType)
	// 指定以内联方式展示头像图片。
	w.Header().Set("Content-Disposition", "inline")
	// 禁用浏览器 MIME 嗅探，降低内容伪造风险。
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// 仅允许浏览器私有缓存 1 小时，避免共享代理缓存受鉴权保护的头像。
	w.Header().Set("Cache-Control", "private, max-age=3600")
	// 声明响应随认证凭据（Cookie/Authorization）变化。
	w.Header().Set("Vary", "Cookie, Authorization")
	// 将头像文件流直接输出至响应体，忽略客户端中途断开等写错误。
	_, _ = io.Copy(w, file)
}

// writeSession 下发访问令牌与刷新令牌 HttpOnly Cookie，并返回当前用户信息。
func (h *Handler) writeSession(w http.ResponseWriter, session Session) {
	// 写入访问令牌 Cookie。
	http.SetCookie(w, cookie(middleware.CookieAccess, session.AccessToken, h.accessTTL, h.cookieSecure))
	// 写入刷新令牌 Cookie。
	http.SetCookie(w, cookie(middleware.CookieRefresh, session.RefreshToken, h.refreshTTL, h.cookieSecure))
	// 返回 200 及会话用户信息（令牌仅通过 HttpOnly Cookie 下发）。
	httpx.Data(w, http.StatusOK, map[string]any{"user": session.User})
}

// clearCookies 通过写入已过期空值 Cookie 清除客户端保存的访问与刷新令牌。
func (h *Handler) clearCookies(w http.ResponseWriter) {
	// 清除访问令牌 Cookie（TTL 设为负 1 小时以立即过期）。
	http.SetCookie(w, cookie(middleware.CookieAccess, "", -time.Hour, h.cookieSecure))
	// 清除刷新令牌 Cookie（TTL 设为负 1 小时以立即过期）。
	http.SetCookie(w, cookie(middleware.CookieRefresh, "", -time.Hour, h.cookieSecure))
}

// cookie 构造带统一安全属性的会话 Cookie（HttpOnly、SameSite=Lax、全站根路径）。
func cookie(name, value string, ttl time.Duration, secure bool) *http.Cookie {
	// 返回按传入名称、值、有效期和 HTTPS 标记构造的 Cookie 对象。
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

// writeAuthError 将认证业务层哨兵错误统一映射为 HTTP 状态码、错误码与中文提示。
func writeAuthError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrAlreadyInitialized):
		// 系统已初始化时返回 409 冲突。
		httpx.Error(w, r, http.StatusConflict, "ALREADY_INITIALIZED", "系统已完成初始化")
	case errors.Is(err, ErrNotInitialized):
		// 系统尚未初始化时返回 409 冲突提示先执行初始化。
		httpx.Error(w, r, http.StatusConflict, "NOT_INITIALIZED", "请先完成初始化")
	case errors.Is(err, ErrInvalidCredentials):
		// 用户名或密码错误时返回 401 未授权。
		httpx.Error(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "用户名或密码错误")
	case errors.Is(err, ErrInviteInvalid):
		// 邀请码无效、已使用或过期时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVITE_INVALID", "邀请码无效或已过期")
	case errors.Is(err, ErrInvalidInviteInput):
		// 创建邀请参数非法（角色或 TTL 越界）时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_INVITE", "邀请角色或有效期无效（角色仅支持 member/viewer，有效期不超过 30 天）")
	case errors.Is(err, ErrInviteNotFound):
		// 邀请记录不存在时返回 404。
		httpx.Error(w, r, http.StatusNotFound, "INVITE_NOT_FOUND", "邀请记录不存在")
	case errors.Is(err, ErrInviteAlreadyConsumed):
		// 已兑换邀请禁止撤销，返回 409 冲突。
		httpx.Error(w, r, http.StatusConflict, "INVITE_CONSUMED", "已使用的邀请无法撤销")
	case errors.Is(err, ErrUserNotFound):
		// 目标用户不存在时返回 404。
		httpx.Error(w, r, http.StatusNotFound, "USER_NOT_FOUND", "用户不存在")
	case errors.Is(err, ErrLastAdmin):
		// 尝试降级系统最后一名管理员时返回 409 冲突。
		httpx.Error(w, r, http.StatusConflict, "LAST_ADMIN", "系统至少需保留一名管理员")
	case errors.Is(err, ErrInvalidUserInput):
		// 管理员更新用户的显示名或角色非法时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_USER", "显示名或角色取值无效")
	case errors.Is(err, ErrInvalidProfile):
		// 个人资料格式不满足约束时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_PROFILE", "基础信息格式无效（显示名 1~80 字，用户名 3~64 位字母/数字/._-，邮箱需合法）")
	case errors.Is(err, ErrInvalidPassword):
		// 新密码长度或新旧密码对比校验失败时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_PASSWORD", "密码输入无效（需填写当前密码，新密码 8~128 位且不同于当前密码）")
	case errors.Is(err, ErrWrongPassword):
		// 当前密码校验不匹配时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "WRONG_PASSWORD", "当前密码错误")
	case errors.Is(err, ErrPasswordNotSet):
		// 外部身份（如 OIDC）账号未设置本地密码时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "PASSWORD_NOT_SET", "当前账号未设置本地密码")
	case errors.Is(err, ErrAvatarNotFound):
		// 头像记录或存储键不存在时返回 404。
		httpx.Error(w, r, http.StatusNotFound, "AVATAR_NOT_FOUND", "头像不存在")
	case errors.Is(err, ErrInvalidAvatar):
		// 头像格式或体积不合规时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AVATAR", "仅支持 PNG/JPEG/GIF/WebP 图片且不超过 2MB")
	case errors.Is(err, ErrRuntimeNotReady):
		// 数据库尚未配置或连接池未就绪时返回 503 服务不可用。
		httpx.Error(w, r, http.StatusServiceUnavailable, "RUNTIME_NOT_READY", "请先完成数据库配置")
	case errors.Is(err, ErrConflict):
		// 用户名或邮箱唯一约束冲突时返回 409。
		httpx.Error(w, r, http.StatusConflict, "CONFLICT", "用户名或邮箱已存在")
	case errors.Is(err, ErrPersonalSpaceConflict):
		// 默认个人空间 slug 冲突时返回 409。
		httpx.Error(w, r, http.StatusConflict, "CONFLICT", "默认个人空间标识已被占用，请更换用户名")
	case errors.Is(err, ErrRegistrationDisabled):
		// 当前系统禁止自助注册时返回 403。
		httpx.Error(w, r, http.StatusForbidden, "REGISTRATION_DISABLED", "当前系统已禁止注册，请联系管理员创建账号")
	case errors.Is(err, ErrRegistrationLocked):
		// 环境变量锁定注册策略时禁止通过界面修改，返回 409。
		httpx.Error(w, r, http.StatusConflict, "REGISTRATION_LOCKED", "当前已通过环境变量 DISABLE_REGISTRATION 锁定为禁止注册，无法在界面修改")
	case errors.Is(err, ErrInvalidAuthSettings):
		// 注册模式不在允许枚举内时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_AUTH_SETTINGS", "注册模式取值无效（仅支持 disabled、invite_only 或 open）")
	case errors.Is(err, ErrInvalidCreateUser):
		// 管理员创建用户的参数不合规时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_USER", "用户信息无效（显示名 1~80 字，用户名 3~64 位字母/数字/._-，邮箱需合法，密码 8~128 位，角色仅支持 admin/member/viewer）")
	default:
		// 未识别错误记录服务端日志（携带请求 ID）并对外返回通用 400 提示。
		slog.Error("auth request error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_REQUEST", "请求参数无效或操作失败")
	}
}
