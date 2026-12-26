// Package share 提供空间、文档与路线图外链分享的管理、敏感信息扫描放行、密码校验及会话签发能力。
package share

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/platform/crypto"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/security"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

// 分享业务层通用哨兵错误，供 HTTP 层映射为对应状态码。
var (
	// ErrNotFound 表示分享链接或目标资源不存在、已撤销或已过期。
	ErrNotFound = errors.New("share link not found")
	// ErrForbidden 表示当前用户无权管理目标资源的分享链接。
	ErrForbidden = errors.New("forbidden")
	// ErrInvalid 表示分享目标类型等输入参数不合法。
	ErrInvalid = errors.New("invalid share link")
	// ErrBadPass 表示访问受密码保护的分享链接时密码不匹配。
	ErrBadPass = errors.New("invalid password")
)

// SecretScanError 表示分享目标文档命中敏感信息。
type SecretScanError struct {
	// Result 保存敏感信息扫描引擎返回的具体命中结果。
	Result security.ScanResult
}

// Error 返回敏感信息阻断分享时的错误文本。
func (e *SecretScanError) Error() string {
	// 返回固定英文错误描述，便于上层通过 errors.As 识别。
	return "secret detected in share target"
}

// ShareLinkView 对外展示分享链接（不含密码哈希）。
type ShareLinkView struct {
	// ID 为分享链接主键 UUID。
	ID uuid.UUID `json:"id"`
	// Token 为分享访问路径中的随机令牌字符串。
	Token string `json:"token"`
	// TargetType 为分享目标类型，取值 space、document 或 roadmap。
	TargetType string `json:"target_type"`
	// TargetID 为分享目标资源的主键 UUID。
	TargetID uuid.UUID `json:"target_id"`
	// HasPassword 标识该分享链接是否设置了访问密码。
	HasPassword bool `json:"has_password"`
	// AllowAIQA 标识访客是否被允许在分享页使用 AI 问答。
	AllowAIQA bool `json:"allow_ai_qa"`
	// ExpiresAt 为分享链接过期时间，nil 表示永不过期。
	ExpiresAt *time.Time `json:"expires_at"`
	// RevokedAt 为分享链接撤销时间，nil 表示尚未撤销。
	RevokedAt *time.Time `json:"revoked_at"`
	// CreatedAt 为分享链接创建时间。
	CreatedAt time.Time `json:"created_at"`
	// ShareURL 为拼接好的前端相对分享路径，格式为 /s/<token>。
	ShareURL string `json:"share_url"`
}

// Service 管理 share_links 表与密码会话令牌。
type Service struct {
	// rt 提供数据库连接池等运行时基础设施。
	rt *runtime.Runtime
	// spaces 用于解析目标所属空间及校验写入权限。
	spaces *space.Service
	// cfg 提供 JWT/HMAC 签名密钥等服务配置。
	cfg config.Config
	// audit 用于记录敏感信息扫描放行等安全审计事件，允许为 nil。
	audit *audit.Service
}

// NewService 创建分享服务。
func NewService(rt *runtime.Runtime, spaces *space.Service, cfg config.Config) *Service {
	// 组装运行时、空间服务与配置并返回 Service 实例。
	return &Service{rt: rt, spaces: spaces, cfg: cfg}
}

// SetAudit 注入审计日志服务。
func (s *Service) SetAudit(svc *audit.Service) {
	// 保存审计服务引用，供后续放行等操作记录审计日志。
	s.audit = svc
}

// List 查询指定目标资源下的全部外链分享记录（含已撤销或过期记录）。
func (s *Service) List(ctx context.Context, actor space.Actor, targetType string, targetID uuid.UUID) ([]ShareLinkView, error) {
	// 校验当前操作者对分享目标所属空间具备写权限。
	if err := s.requireTargetWrite(ctx, actor, targetType, targetID); err != nil {
		// 权限不足或目标不存在时直接返回错误。
		return nil, err
	}
	// 查询目标资源对应的分享链接列表，按创建时间倒序排列。
	rows, err := s.rt.Pool().Query(ctx, `
		SELECT id, token, target_type, target_id,
		       (password_hash IS NOT NULL AND password_hash <> ''),
		       allow_ai_qa, expires_at, revoked_at, created_at
		FROM share_links
		WHERE target_type = $1 AND target_id = $2
		ORDER BY created_at DESC
	`, targetType, targetID)
	// 数据库查询失败时立即返回。
	if err != nil {
		return nil, err
	}
	// 函数退出前关闭结果集，避免连接泄漏。
	defer rows.Close()

	// 初始化非 nil 切片，保证 JSON 序列化空结果时输出 []。
	out := []ShareLinkView{}
	// 逐行扫描查询结果并构造对外视图对象。
	for rows.Next() {
		// 声明单行分享视图结构体。
		var v ShareLinkView
		// 将当前行各列映射到 ShareLinkView 字段。
		if err := rows.Scan(&v.ID, &v.Token, &v.TargetType, &v.TargetID, &v.HasPassword, &v.AllowAIQA, &v.ExpiresAt, &v.RevokedAt, &v.CreatedAt); err != nil {
			// 行扫描失败时中止并返回错误。
			return nil, err
		}
		// 拼接前端访问使用的相对分享链接地址。
		v.ShareURL = "/s/" + v.Token
		// 追加当前记录到结果切片。
		out = append(out, v)
	}
	// 返回切片及迭代过程中可能发生的游标错误。
	return out, rows.Err()
}

// Create 校验权限与敏感信息后创建新的外链分享记录。
func (s *Service) Create(ctx context.Context, actor space.Actor, targetType string, targetID uuid.UUID, password string, expiresAt *time.Time, allowAIQA, bypassSecretScan bool) (ShareLinkView, error) {
	// 仅允许分享 space、document 或 roadmap 三类目标。
	if targetType != "space" && targetType != "document" && targetType != "roadmap" {
		// 非法目标类型返回参数无效错误。
		return ShareLinkView{}, ErrInvalid
	}
	// 校验当前操作者对目标资源所属空间具备写权限。
	if err := s.requireTargetWrite(ctx, actor, targetType, targetID); err != nil {
		// 权限校验失败时直接返回。
		return ShareLinkView{}, err
	}
	// 当分享目标为文档时，按所属空间策略执行敏感信息扫描。
	if targetType == "document" {
		// 声明文档标题与 Markdown 正文变量。
		var title, content string
		// 声明所属空间原始 JSON 设置字节切片。
		var rawSettings []byte
		// 读取未删除文档内容及所属空间策略，仅在查询成功且启用敏感扫描时继续检查。
		if err := s.rt.Pool().QueryRow(ctx, `
			SELECT d.title, d.content_md, sp.settings
			FROM documents d JOIN spaces sp ON sp.id = d.space_id
			WHERE d.id = $1 AND d.deleted_at IS NULL
		`, targetID).Scan(&title, &content, &rawSettings); err == nil && security.ParseSpacePolicy(rawSettings).SecretScanEnabled {
			// 将标题与正文拼接后执行敏感信息正则/规则扫描。
			res := security.Scan(title + "\n" + content)
			// 命中阻断级别敏感信息时进入放行或拦截分支。
			if res.HasBlockingFindings() {
				// 调用方显式要求审计放行时记录告警、审计日志并更新文档状态。
				if bypassSecretScan {
					// 输出结构化告警日志，便于安全排查。
					slog.Warn("share secret scan bypassed", "user_id", actor.ID, "doc_id", targetID, "finding_count", len(res.Findings))
					// 复制操作者 ID 以构造指针字段。
					aid := actor.ID
					// 写入敏感信息扫描放行的安全审计记录。
					s.audit.Record(ctx, audit.Entry{
						ActorID:      &aid,
						ActorRole:    actor.GlobalRole,
						Category:     "security",
						Action:       "security.secret_scan_bypass",
						ResourceType: "document",
						ResourceID:   targetID.String(),
						ResourceName: title,
						Outcome:      audit.OutcomeSuccess,
						Summary:      fmt.Sprintf("外链分享敏感信息扫描被审计放行（命中 %d 项）", len(res.Findings)),
						Details:      map[string]any{"finding_count": len(res.Findings), "source": "share"},
					})
					// 将文档的敏感扫描状态标记为 bypassed，忽略次要更新错误以免影响主流程。
					_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET secret_scan_state = 'bypassed' WHERE id = $1`, targetID)
				} else {
					// 未请求放行时将文档扫描状态标记为 warning。
					_, _ = s.rt.Pool().Exec(ctx, `UPDATE documents SET secret_scan_state = 'warning' WHERE id = $1`, targetID)
					// 返回包含命中详情的 SecretScanError 阻断本次创建。
					return ShareLinkView{}, &SecretScanError{Result: res}
				}
			}
		}
	}
	// 生成 16 字节随机分享访问令牌。
	token, err := crypto.RandomToken(16)
	// 随机令牌生成失败时返回错误。
	if err != nil {
		return ShareLinkView{}, err
	}
	// 声明可为空的密码哈希指针，nil 表示无密码分享。
	var passHash *string
	// 去除首尾空白后若密码非空，则计算安全密码哈希。
	if p := strings.TrimSpace(password); p != "" {
		// 对访客访问密码进行单向哈希处理。
		h, err := crypto.HashPassword(p)
		// 哈希计算失败时返回错误。
		if err != nil {
			return ShareLinkView{}, err
		}
		// 保存哈希字符串地址以写入数据库。
		passHash = &h
	}
	// 声明用于接收新建记录的分享视图。
	var v ShareLinkView
	// 插入新的分享链接记录并直接返回展示所需字段。
	err = s.rt.Pool().QueryRow(ctx, `
		INSERT INTO share_links (token, target_type, target_id, created_by, password_hash, allow_ai_qa, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, token, target_type, target_id,
		          (password_hash IS NOT NULL AND password_hash <> ''),
		          allow_ai_qa, expires_at, revoked_at, created_at
	`, token, targetType, targetID, actor.ID, passHash, allowAIQA, expiresAt).Scan(
		&v.ID, &v.Token, &v.TargetType, &v.TargetID, &v.HasPassword, &v.AllowAIQA, &v.ExpiresAt, &v.RevokedAt, &v.CreatedAt,
	)
	// 无论插入是否成功，按当前令牌拼接相对分享路径。
	v.ShareURL = "/s/" + v.Token
	// 返回新建视图及数据库写入错误。
	return v, err
}

// Revoke 撤销指定 ID 的分享链接，将其 revoked_at 更新为当前时间。
func (s *Service) Revoke(ctx context.Context, actor space.Actor, id uuid.UUID) error {
	// 声明目标资源类型变量。
	var targetType string
	// 声明目标资源 UUID 变量。
	var targetID uuid.UUID
	// 查询分享链接所关联的目标类型与目标 ID。
	err := s.rt.Pool().QueryRow(ctx, `SELECT target_type, target_id FROM share_links WHERE id = $1`, id).Scan(&targetType, &targetID)
	// 分享记录不存在时转换为 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	// 其他数据库错误直接上抛。
	if err != nil {
		return err
	}
	// 校验当前操作者对目标资源所属空间具备写权限。
	if err := s.requireTargetWrite(ctx, actor, targetType, targetID); err != nil {
		// 权限校验失败时直接返回。
		return err
	}
	// 将分享链接标记为已撤销。
	_, err = s.rt.Pool().Exec(ctx, `UPDATE share_links SET revoked_at = now() WHERE id = $1`, id)
	// 返回更新操作错误（成功时为 nil）。
	return err
}

// VerifyPassword 校验分享密码并返回短期 HMAC 会话令牌。
func (s *Service) VerifyPassword(ctx context.Context, token, password string) (string, error) {
	// 声明密码哈希、过期时间和撤销时间指针变量。
	var (
		passHash  *string
		expiresAt *time.Time
		revokedAt *time.Time
	)
	// 按分享令牌查询密码哈希与有效性时间字段。
	err := s.rt.Pool().QueryRow(ctx, `
		SELECT password_hash, expires_at, revoked_at
		FROM share_links WHERE token = $1
	`, token).Scan(&passHash, &expiresAt, &revokedAt)
	// 记录不存在、已撤销或已过期时统一返回 ErrNotFound。
	if errors.Is(err, pgx.ErrNoRows) || revokedAt != nil || (expiresAt != nil && expiresAt.Before(time.Now())) {
		return "", ErrNotFound
	}
	// 其他查询错误直接上抛。
	if err != nil {
		return "", err
	}
	// 若分享链接设置了非空密码哈希，则比对用户输入密码。
	if passHash != nil && *passHash != "" {
		// 密码校验不通过时返回 ErrBadPass。
		if !crypto.VerifyPassword(password, *passHash) {
			return "", ErrBadPass
		}
	}
	// 校验通过后签发有效期 2 小时的 HMAC 分享会话令牌。
	return SignShareSession(s.cfg.JWTSecret, token, time.Now().Add(2*time.Hour)), nil
}

// SignShareSession 生成绑定分享 token 的短期 HMAC 签名会话。
func SignShareSession(secret, shareToken string, exp time.Time) string {
	// 将分享令牌与过期 Unix 秒时间戳拼接为待签名载荷。
	payload := fmt.Sprintf("%s.%d", shareToken, exp.Unix())
	// 使用服务密钥初始化 HMAC-SHA256 哈希器。
	mac := hmac.New(sha256.New, []byte(secret))
	// 写入载荷字节参与 MAC 计算。
	mac.Write([]byte(payload))
	// 返回 "token.exp.hexSignature" 格式的会话令牌。
	return payload + "." + hex.EncodeToString(mac.Sum(nil))
}

// VerifyShareSession 校验分享会话签名与有效期。
func VerifyShareSession(secret, shareToken, session string) bool {
	// 按点号拆分会话令牌，期望结构为 token、过期时间戳、签名三段。
	parts := strings.Split(session, ".")
	// 段数不为 3 或绑定的分享令牌不一致时判定无效。
	if len(parts) != 3 || parts[0] != shareToken {
		return false
	}
	// 解析第二段为 Unix 秒级过期时间戳。
	var unix int64
	if _, err := fmt.Sscanf(parts[1], "%d", &unix); err != nil {
		// 时间戳解析失败时判定无效。
		return false
	}
	// 当前时间晚于过期时间时判定会话已失效。
	if time.Now().Unix() > unix {
		return false
	}
	// 重新组装原始载荷部分用于重算签名。
	payload := parts[0] + "." + parts[1]
	// 使用服务密钥初始化 HMAC-SHA256 计算器。
	mac := hmac.New(sha256.New, []byte(secret))
	// 写入载荷计算预期消息认证码。
	mac.Write([]byte(payload))
	// 将预期签名编码为十六进制字符串。
	want := hex.EncodeToString(mac.Sum(nil))
	// 使用恒定时间比较校验签名，防止时序攻击。
	return hmac.Equal([]byte(want), []byte(parts[2]))
}

// requireTargetWrite 定位分享目标所属空间并校验操作者具备写权限。
func (s *Service) requireTargetWrite(ctx context.Context, actor space.Actor, targetType string, targetID uuid.UUID) error {
	// 声明目标所属空间的 UUID。
	var spaceID uuid.UUID
	// 根据目标类型解析对应的 spaceID。
	switch targetType {
	case "space":
		// 空间目标本身即为 spaceID。
		spaceID = targetID
	case "document":
		// 查询未删除文档所属的空间 ID。
		if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM documents WHERE id = $1 AND deleted_at IS NULL`, targetID).Scan(&spaceID); err != nil {
			// 文档不存在或已删除时返回 ErrNotFound。
			return ErrNotFound
		}
	case "roadmap":
		// 查询路线图所属的空间 ID。
		if err := s.rt.Pool().QueryRow(ctx, `SELECT space_id FROM roadmaps WHERE id = $1`, targetID).Scan(&spaceID); err != nil {
			// 路线图不存在或查询失败时返回 ErrNotFound。
			return ErrNotFound
		}
	default:
		// 不支持的目标类型返回 ErrInvalid。
		return ErrInvalid
	}
	// 解析当前操作者在该空间下的访问信息与成员身份。
	sp, member, err := s.spaces.ResolveAccess(ctx, actor, spaceID)
	// 空间不存在或不可访问时统一返回 ErrNotFound。
	if err != nil {
		return ErrNotFound
	}
	// 校验当前操作者是否具备该空间的写入权限。
	if !space.CanWrite(actor, space.Space{ID: sp.ID, SpaceType: sp.SpaceType, Visibility: sp.Visibility, OwnerID: sp.OwnerID}, member) {
		// 无写权限时返回 ErrForbidden。
		return ErrForbidden
	}
	// 校验通过返回 nil。
	return nil
}

// Handler 暴露分享链接管理与公开校验接口。
type Handler struct {
	// svc 承载分享链接核心业务逻辑。
	svc *Service
	// audit 用于记录分享创建与撤销等审计日志，允许为 nil。
	audit *audit.Service
	// cookieSecure 控制分享会话 Cookie 是否设置 Secure 属性。
	cookieSecure bool
}

// NewHandler 创建处理器。
func NewHandler(svc *Service, cookieSecure bool) *Handler {
	// 保存业务服务与 Cookie 安全开关并返回 Handler 实例。
	return &Handler{svc: svc, cookieSecure: cookieSecure}
}

// SetAudit 注入审计日志服务。
func (h *Handler) SetAudit(svc *audit.Service) {
	// 保存审计服务引用，供 HTTP 接口记录操作审计。
	h.audit = svc
}

// actorFrom 从 HTTP 请求上下文中提取当前登录用户并转换为 space.Actor。
func actorFrom(r *http.Request) space.Actor {
	// 从认证中间件写入的上下文中读取用户信息。
	user, _ := middleware.UserFrom(r.Context())
	// 构造并返回包含用户 ID 与全局角色的操作者对象。
	return space.Actor{ID: user.ID, GlobalRole: user.Role}
}

// List 处理查询某目标资源分享链接列表的 HTTP 请求。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	// 读取查询参数中的目标类型。
	targetType := r.URL.Query().Get("target_type")
	// 解析查询参数中的目标 UUID。
	targetID, err := uuid.Parse(r.URL.Query().Get("target_id"))
	// UUID 解析失败时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "目标标识无效")
		return
	}
	// 调用业务服务获取分享链接列表。
	items, err := h.svc.List(r.Context(), actorFrom(r), targetType, targetID)
	// 服务层出错时映射为对应 HTTP 错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 返回 200 OK 及分享链接列表 JSON。
	httpx.Data(w, http.StatusOK, items)
}

// Create 处理创建外链分享的 HTTP 请求。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	// 定义创建分享请求体结构。
	var in struct {
		// TargetType 为分享目标类型（space、document 或 roadmap）。
		TargetType string `json:"target_type"`
		// TargetID 为分享目标主键 UUID。
		TargetID uuid.UUID `json:"target_id"`
		// Password 为可选访问密码，空字符串表示公开免密访问。
		Password string `json:"password"`
		// ExpiresAt 为可选过期时间，nil 表示永不过期。
		ExpiresAt *time.Time `json:"expires_at"`
		// AllowAIQA 表示是否允许分享页访客使用 AI 问答。
		AllowAIQA bool `json:"allow_ai_qa"`
		// BypassSecretScan 表示是否经审计放行敏感信息扫描阻断。
		BypassSecretScan bool `json:"bypass_secret_scan"`
	}
	// 将请求体 JSON 解码到输入结构体。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		// JSON 无效时返回 400 错误。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体无效")
		return
	}
	// 调用业务服务创建分享链接。
	item, err := h.svc.Create(r.Context(), actorFrom(r), in.TargetType, in.TargetID, in.Password, in.ExpiresAt, in.AllowAIQA, in.BypassSecretScan)
	// 服务层出错时映射为对应 HTTP 错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 记录创建外链分享的集成审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "share.create",
		ResourceType: "share_link",
		ResourceID:   item.ID.String(),
		ResourceName: item.TargetType + ":" + item.TargetID.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "创建外链分享",
		Details: map[string]any{
			"target_type":  item.TargetType,
			"target_id":    item.TargetID.String(),
			"has_password": item.HasPassword,
			"allow_ai_qa":  item.AllowAIQA,
		},
	})
	// 返回 201 Created 及新建的分享链接视图。
	httpx.Data(w, http.StatusCreated, item)
}

// Delete 处理撤销指定外链分享的 HTTP 请求。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	// 从路由参数中解析分享链接 UUID。
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	// UUID 解析失败时返回 400 错误。
	if err != nil {
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_ID", "分享链接标识无效")
		return
	}
	// 调用业务服务撤销分享链接。
	if err := h.svc.Revoke(r.Context(), actorFrom(r), id); err != nil {
		// 服务层出错时映射为对应 HTTP 错误响应。
		writeErr(w, r, err)
		return
	}
	// 记录撤销外链分享的集成审计日志。
	h.audit.RecordFromRequest(r, audit.Entry{
		Category:     "integration",
		Action:       "share.delete",
		ResourceType: "share_link",
		ResourceID:   id.String(),
		Outcome:      audit.OutcomeSuccess,
		Summary:      "撤销外链分享",
	})
	// 返回 200 OK 表示撤销成功。
	httpx.Data(w, http.StatusOK, map[string]any{"ok": true})
}

// VerifyPublic 处理公开分享链接的密码校验请求并下发会话 Cookie。
func (h *Handler) VerifyPublic(w http.ResponseWriter, r *http.Request) {
	// 从路由参数提取分享访问令牌。
	token := chi.URLParam(r, "token")
	// 定义密码校验请求体结构。
	var in struct {
		// Password 为访客输入的访问密码。
		Password string `json:"password"`
	}
	// 宽松解码请求体，免密分享或空请求体时忽略解码错误。
	_ = json.NewDecoder(r.Body).Decode(&in)
	// 调用业务服务验证密码并签发短期分享会话令牌。
	session, err := h.svc.VerifyPassword(r.Context(), token, in.Password)
	// 校验失败时映射为对应 HTTP 错误响应。
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// 写入 HttpOnly 会话 Cookie，作用域限定在对应分享路径，有效期 7200 秒（2 小时）。
	http.SetCookie(w, &http.Cookie{
		Name:     "sw_share_" + token[:min(len(token), 8)],
		Value:    session,
		Path:     "/s/" + token,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.cookieSecure,
		MaxAge:   7200,
	})
	// 在响应体中一并返回会话令牌，兼容非 Cookie 调用方。
	httpx.Data(w, http.StatusOK, map[string]any{"share_session": session})
}

// min 返回两个整数中的较小值（用于截断 Cookie 名称前缀）。
func min(a, b int) int {
	// 当 a 小于 b 时返回 a。
	if a < b {
		return a
	}
	// 否则返回 b。
	return b
}

// writeErr 将分享业务错误统一映射为 HTTP 状态码与错误响应 JSON。
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	// 声明用于捕获敏感信息扫描错误的指针变量。
	var scanErr *SecretScanError
	// 若命中敏感信息阻断错误，则返回 409 Conflict 并附带扫描详情。
	if errors.As(err, &scanErr) {
		httpx.ErrorWithDetails(w, r, http.StatusConflict, "SECRET_DETECTED", "目标文档检测到疑似敏感凭证，已暂缓生成分享链接", scanErr.Result)
		return
	}
	// 按哨兵错误类型分支映射 HTTP 响应。
	switch {
	case errors.Is(err, ErrNotFound):
		// 链接不存在、已过期或已撤销返回 404。
		httpx.Error(w, r, http.StatusNotFound, "SHARE_NOT_FOUND", "分享链接不存在或已失效")
	case errors.Is(err, ErrForbidden):
		// 无管理权限返回 403。
		httpx.Error(w, r, http.StatusForbidden, "FORBIDDEN", "无权管理该分享链接")
	case errors.Is(err, ErrBadPass):
		// 访问密码错误返回 401。
		httpx.Error(w, r, http.StatusUnauthorized, "INVALID_PASSWORD", "访问密码错误")
	case errors.Is(err, ErrInvalid):
		// 分享参数非法返回 400。
		httpx.Error(w, r, http.StatusBadRequest, "INVALID_SHARE", "分享参数无效")
	default:
		// 未预期内部错误记录日志并返回 500。
		slog.Error("share error", "request_id", httpx.RequestIDFrom(r), "err", err)
		httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "操作失败")
	}
}
