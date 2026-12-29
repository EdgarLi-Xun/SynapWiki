// Package app 负责组装 HTTP 路由、全局中间件、公开站点、MCP 入口与内嵌前端 SPA。
package app

import (
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"runtime/debug"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/synapwiki/synapwiki/server/internal/asset"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/auth"
	"github.com/synapwiki/synapwiki/server/internal/backup"
	"github.com/synapwiki/synapwiki/server/internal/bot"
	"github.com/synapwiki/synapwiki/server/internal/collab"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/docrequest"
	"github.com/synapwiki/synapwiki/server/internal/exporter"
	"github.com/synapwiki/synapwiki/server/internal/gitsync"
	"github.com/synapwiki/synapwiki/server/internal/httpx"
	"github.com/synapwiki/synapwiki/server/internal/importer"
	"github.com/synapwiki/synapwiki/server/internal/inbox"
	"github.com/synapwiki/synapwiki/server/internal/logging"
	"github.com/synapwiki/synapwiki/server/internal/mcp"
	"github.com/synapwiki/synapwiki/server/internal/media"
	"github.com/synapwiki/synapwiki/server/internal/middleware"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/pat"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/publicsite"
	"github.com/synapwiki/synapwiki/server/internal/rag/eval"
	"github.com/synapwiki/synapwiki/server/internal/rag/qa"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	"github.com/synapwiki/synapwiki/server/internal/roadmap"
	"github.com/synapwiki/synapwiki/server/internal/rss"
	"github.com/synapwiki/synapwiki/server/internal/share"
	"github.com/synapwiki/synapwiki/server/internal/snippet"
	"github.com/synapwiki/synapwiki/server/internal/space"
	"github.com/synapwiki/synapwiki/server/internal/teamsync"
	"github.com/synapwiki/synapwiki/server/internal/template"
	"github.com/synapwiki/synapwiki/server/internal/version"
	"github.com/synapwiki/synapwiki/server/internal/webui"
)

// Handlers 聚合路由层各领域处理器。
// 除注释明确标注允许为空的可选模块外，其余处理器在路由注册时需由调用方完成初始化。
type Handlers struct {
	// Auth 处理安装初始化、登录/SSO、邀请、个人资料与用户管理接口。
	Auth *auth.Handler
	// Space 处理知识空间及空间成员管理接口。
	Space *space.Handler
	// Doc 处理文档树、回收站、读写、发布、扫描校验、翻译与在线状态接口。
	Doc *doc.Handler
	// Asset 处理资源上传、下载及空间存储用量查询接口。
	Asset *asset.Handler
	// Model 处理模型配置、预设列表、路由策略与连通性测试接口。
	Model *modelcfg.Handler
	// Search 处理混合检索接口。
	Search *retriever.Handler
	// QA 处理问答会话、消息反馈、深度综合、写作辅助与 AI 用量统计接口。
	QA *qa.Handler
	// Roadmap 处理学习路线、阶段/节点、进度复习、测验、笔记与打卡接口。
	Roadmap *roadmap.Handler
	// Import 处理文件、Obsidian、Confluence、URL 与 Git 导入接口。
	Import *importer.Handler
	// Export 处理单文档、空间与批量导出接口。
	Export *exporter.Handler
	// Share 处理分享链接管理及公开分享校验接口。
	Share *share.Handler
	// PublicSite 处理公开站点 SSR、自定义域名中间件与公开分享问答；为 nil 时不挂载自定义域名中间件。
	PublicSite *publicsite.Handler
	// PAT 处理个人访问令牌（Personal Access Token）查询、创建与删除接口。
	PAT *pat.Handler
	// MCP 处理 Model Context Protocol HTTP 入口。
	MCP *mcp.Handler
	// Backup 处理备份策略、全量/增量备份、校验、下载、空间备份导入与初始化恢复接口。
	Backup *backup.Handler
	// Inbox 处理收件箱条目管理与聚类接口。
	Inbox *inbox.Handler
	// Snippet 处理可复用片段增删改查与使用计数接口。
	Snippet *snippet.Handler
	// Media 处理附件 OCR 识别接口。
	Media *media.Handler
	// Template 处理文档模板管理与预览渲染接口。
	Template *template.Handler
	// Collab 处理多维数据库视图、双链同步/反链、修订历史与评论协作接口。
	Collab *collab.Handler
	// GitSync 处理 Git 仓库同步配置、手动同步、文档推送与 Webhook 接口。
	GitSync *gitsync.Handler
	// DocRequest 处理文档需求单、洞察指标与周报查询/推送接口。
	DocRequest *docrequest.Handler
	// Bot 处理群机器人 Webhook 接口。
	Bot *bot.Handler
	// Audit 处理管理员审计日志查询、元数据与导出；为 nil 时不注册相关路由。
	Audit *audit.Handler
	// TeamSync 处理团队同步关联与批量收件箱同步；为 nil 时不注册相关路由。
	TeamSync *teamsync.Handler
	// RAGEval 处理 RAG 评测用例与运行任务；为 nil 时不注册相关路由。
	RAGEval *eval.Handler
	// RSS 处理空间 RSS 订阅源管理与立即轮询；为 nil 时不注册相关路由。
	RSS *rss.Handler
}

// NewRouter 组装 API、公开站 SSR、MCP Server 与内嵌 SPA。
func NewRouter(cfg config.Config, rt *runtime.Runtime, h Handlers) http.Handler {
	// 创建 Chi 根路由器。
	r := chi.NewRouter()
	// 为每个请求生成或透传请求 ID，便于日志追踪。
	r.Use(middleware.RequestID)
	// 从反向代理头解析客户端真实 IP。
	r.Use(chimw.RealIP)
	// 注入安全响应头，并根据 CookieSecure 决定是否启用 HTTPS 相关安全策略。
	r.Use(middleware.SecurityHeaders(cfg.CookieSecure))
	// 基于受信任来源列表执行 CSRF 防护校验。
	r.Use(middleware.CSRFProtect(cfg.TrustedOrigins))
	// 记录请求耗时、状态码、字节数及元数据日志。
	r.Use(requestLogger)
	// 捕获未处理 panic 并返回统一的 500 JSON 响应。
	r.Use(recoverer)
	// 仅在公开站处理器存在时启用自定义域名识别中间件。
	if h.PublicSite != nil {
		// 将绑定到自定义域名的请求路由至对应公开站点。
		r.Use(h.PublicSite.CustomDomainMiddleware)
	}

	// 定义运行时就绪判定函数，用于保护依赖数据库的路由。
	ready := func() bool { return rt != nil && rt.IsReady() }
	// 通用 API 限流器：每分钟最多 300 次请求。
	apiLimiter := middleware.NewRateLimiter(300, time.Minute)
	// 认证、安装初始化与外部 Webhook 限流器：每分钟最多 30 次请求。
	authLimiter := middleware.NewRateLimiter(30, time.Minute)
	// 备份恢复相关限流器：每分钟最多 10 次请求。
	restoreLimiter := middleware.NewRateLimiter(10, time.Minute)

	// 注册免鉴权健康检查端点。
	r.Get("/healthz", handleHealthz)
	// 注册 /api/v1 版本化 API 路由树。
	r.Route("/api/v1", func(r chi.Router) {
		// 对全部 API 请求应用通用限流。
		r.Use(apiLimiter.Limit)
		// 获取系统安装与初始化状态。
		r.Get("/setup/status", h.Auth.SetupStatus)
		// 测试安装向导提交的数据库连接参数（应用认证级限流）。
		r.With(authLimiter.Limit).Post("/setup/db/test", h.Auth.SetupDBTest)
		// 保存安装向导提交的数据库配置（应用认证级限流）。
		r.With(authLimiter.Limit).Post("/setup/db/save", h.Auth.SetupDBSave)
		// 执行首次初始化建号等操作（需运行时就绪且受认证级限流保护）。
		r.With(middleware.RequireRuntimeReady(ready), authLimiter.Limit).Post("/setup/init", h.Auth.SetupInit)
		// 预览初始化阶段的备份恢复包（需运行时就绪且受恢复级限流保护）。
		r.With(middleware.RequireRuntimeReady(ready), restoreLimiter.Limit).Post("/setup/restore/preview", h.Backup.SetupRestorePreview)
		// 在初始化阶段从备份恢复数据（需运行时就绪且受恢复级限流保护）。
		r.With(middleware.RequireRuntimeReady(ready), restoreLimiter.Limit).Post("/setup/restore", h.Backup.SetupRestore)

		// 以下路由均要求运行时已完成初始化并就绪。
		r.Group(func(r chi.Router) {
			// 校验数据库及运行时已就绪，未就绪时提前拦截。
			r.Use(middleware.RequireRuntimeReady(ready))
			// 账号密码登录（认证级限流）。
			r.With(authLimiter.Limit).Post("/auth/login", h.Auth.Login)
			// 获取 SSO 登录配置信息。
			r.Get("/auth/sso/config", h.Auth.SSOConfig)
			// 发起 SSO 登录跳转（认证级限流）。
			r.With(authLimiter.Limit).Get("/auth/sso/login", h.Auth.SSOLogin)
			// 处理 SSO 身份提供商回调（认证级限流）。
			r.With(authLimiter.Limit).Get("/auth/sso/callback", h.Auth.SSOCallback)
			// 退出当前登录会话。
			r.Post("/auth/logout", h.Auth.Logout)
			// 刷新访问令牌。
			r.Post("/auth/refresh", h.Auth.Refresh)
			// 用户自助注册（认证级限流）。
			r.With(authLimiter.Limit).Post("/auth/register", h.Auth.Register)
			// 校验公开分享链接访问密码或有效性（认证级限流）。
			r.With(authLimiter.Limit).Post("/public/shares/{token}/verify", h.Share.VerifyPublic)
			// 向公开分享文档发起问答（认证级限流）。
			r.With(authLimiter.Limit).Post("/public/shares/{token}/ask", h.PublicSite.AskPublicShare)
			// 接收指定仓库的 Git 同步 Webhook 事件（认证级限流）。
			r.With(authLimiter.Limit).Post("/webhooks/git/{repoId}", h.GitSync.Webhook)
			// 接收指定渠道的群机器人 Webhook 事件（认证级限流）。
			r.With(authLimiter.Limit).Post("/bots/{provider}", h.Bot.Webhook)

			// 以下路由要求通过 JWT（及可选 TokenVersion）鉴权。
			r.Group(func(r chi.Router) {
				// 声明可选的令牌版本号校验函数，用于使旧 JWT 立即失效。
				var tvChecker middleware.TokenVersionChecker
				// 认证处理器存在时绑定令牌版本查询方法。
				if h.Auth != nil {
					tvChecker = h.Auth.TokenVersion
				}
				// 启用 JWT 与令牌版本联合鉴权中间件。
				r.Use(middleware.RequireJWTWithVersion(cfg.JWTSecret, tvChecker))
				// 创建邀请链接/邀请码（额外要求管理员权限）。
				r.With(middleware.RequireAdmin).Post("/auth/invites", h.Auth.CreateInvite)
				// 获取当前登录用户信息。
				r.Get("/users/me", h.Auth.Me)
				// 更新当前登录用户个人资料。
				r.Patch("/users/me", h.Auth.UpdateProfile)
				// 修改当前用户密码（认证级限流）。
				r.With(authLimiter.Limit).Post("/users/me/password", h.Auth.ChangePassword)
				// 上传当前用户头像。
				r.Post("/users/me/avatar", h.Auth.UploadAvatar)
				// 删除当前用户头像。
				r.Delete("/users/me/avatar", h.Auth.DeleteAvatar)
				// 更新当前用户偏好设置。
				r.Patch("/users/me/preferences", h.Auth.UpdatePreferences)
				// 获取指定用户头像。
				r.Get("/users/{id}/avatar", h.Auth.GetAvatar)
				// 列出当前用户的个人访问令牌。
				r.Get("/tokens", h.PAT.List)
				// 创建个人访问令牌。
				r.Post("/tokens", h.PAT.Create)
				// 删除指定个人访问令牌。
				r.Delete("/tokens/{id}", h.PAT.Delete)
				// 列出当前用户可访问的知识空间。
				r.Get("/spaces", h.Space.List)
				// 创建知识空间。
				r.Post("/spaces", h.Space.Create)
				// 更新指定知识空间属性。
				r.Patch("/spaces/{id}", h.Space.Update)
				// 删除指定知识空间。
				r.Delete("/spaces/{id}", h.Space.Delete)
				// 向知识空间添加成员。
				r.Post("/spaces/{id}/members", h.Space.AddMember)
				// 列出知识空间成员。
				r.Get("/spaces/{id}/members", h.Space.ListMembers)
				// 查询可加入知识空间的候选用户。
				r.Get("/spaces/{id}/candidate-users", h.Space.CandidateUsers)
				// 更新空间成员角色或权限。
				r.Patch("/spaces/{id}/members/{userId}", h.Space.UpdateMember)
				// 移除空间成员。
				r.Delete("/spaces/{id}/members/{userId}", h.Space.RemoveMember)
				// 获取空间文档树结构。
				r.Get("/spaces/{id}/tree", h.Doc.Tree)
				// 获取空间回收站文档列表。
				r.Get("/spaces/{id}/trash", h.Doc.ListTrash)
				// 查询空间多维数据库视图数据。
				r.Get("/spaces/{id}/database", h.Collab.DatabaseQuery)
				// 列出空间文档需求单。
				r.Get("/spaces/{id}/doc-requests", h.DocRequest.List)
				// 创建空间文档需求单。
				r.Post("/spaces/{id}/doc-requests", h.DocRequest.Create)
				// 获取空间知识运营洞察数据。
				r.Get("/spaces/{id}/insights", h.DocRequest.Insights)
				// 获取空间周报摘要。
				r.Get("/spaces/{id}/weekly-digest", h.DocRequest.WeeklyDigest)
				// 手动推送空间周报摘要。
				r.Post("/spaces/{id}/weekly-digest/push", h.DocRequest.PushWeeklyDigest)
				// 更新文档需求单。
				r.Patch("/doc-requests/{id}", h.DocRequest.Update)
				// 删除文档需求单。
				r.Delete("/doc-requests/{id}", h.DocRequest.Delete)
				// 为文档需求单点赞投票。
				r.Post("/doc-requests/{id}/upvote", h.DocRequest.Upvote)
				// 认领文档需求单。
				r.Post("/doc-requests/{id}/claim", h.DocRequest.Claim)
				// 标记文档需求单已解决。
				r.Post("/doc-requests/{id}/resolve", h.DocRequest.Resolve)
				// 列出空间的 Git 同步仓库配置。
				r.Get("/spaces/{id}/git-sync", h.GitSync.List)
				// 创建空间的 Git 同步仓库配置。
				r.Post("/spaces/{id}/git-sync", h.GitSync.Create)
				// 更新指定 Git 同步仓库配置。
				r.Patch("/git-sync/{repoId}", h.GitSync.Update)
				// 立即触发指定 Git 仓库同步。
				r.Post("/git-sync/{repoId}/sync", h.GitSync.SyncNow)
				// 删除指定 Git 同步仓库配置。
				r.Delete("/git-sync/{repoId}", h.GitSync.Delete)
				// 在空间下创建文档。
				r.Post("/spaces/{id}/documents", h.Doc.Create)
				// 批量导入本地文件到空间。
				r.Post("/spaces/{id}/import/files", h.Import.ImportFiles)
				// 导入 Obsidian 仓库包到空间。
				r.Post("/spaces/{id}/import/obsidian", h.Import.ImportObsidian)
				// 导入 Confluence 内容到空间。
				r.Post("/spaces/{id}/import/confluence", h.Import.ImportConfluence)
				// 从指定 URL 抓取并导入文档到空间。
				r.Post("/spaces/{id}/import/url", h.Import.ImportURL)
				// 从 Git 仓库导入文档到空间。
				r.Post("/spaces/{id}/import/git", h.Import.ImportGit)
				// 导出整个知识空间。
				r.Post("/spaces/{id}/export", h.Export.ExportSpace)
				// 批量导出空间下指定文档。
				r.Post("/spaces/{id}/export/batch", h.Export.ExportBatch)
				// 查询空间附件存储用量。
				r.Get("/spaces/{id}/storage-usage", h.Asset.StorageUsage)
				// 列出空间下的学习路线。
				r.Get("/spaces/{id}/roadmaps", h.Roadmap.ListBySpace)
				// 在空间下创建学习路线。
				r.Post("/spaces/{id}/roadmaps", h.Roadmap.Create)
				// 获取当前待复习的学习路线节点。
				r.Get("/roadmaps/reviews/due", h.Roadmap.DueReviews)
				// 预览从 Markdown 导入学习路线的解析结果。
				r.Post("/spaces/{id}/roadmaps/import/preview", h.Roadmap.PreviewImportMarkdown)
				// 执行从 Markdown 导入学习路线。
				r.Post("/spaces/{id}/roadmaps/import", h.Roadmap.ImportMarkdown)
				// 获取指定学习路线详情。
				r.Get("/roadmaps/{id}", h.Roadmap.Get)
				// 更新指定学习路线。
				r.Patch("/roadmaps/{id}", h.Roadmap.Update)
				// 删除指定学习路线。
				r.Delete("/roadmaps/{id}", h.Roadmap.Delete)
				// 在学习路线下创建阶段。
				r.Post("/roadmaps/{id}/stages", h.Roadmap.CreateStage)
				// 更新学习路线阶段。
				r.Patch("/roadmaps/{id}/stages/{stageId}", h.Roadmap.UpdateStage)
				// 删除学习路线阶段。
				r.Delete("/roadmaps/{id}/stages/{stageId}", h.Roadmap.DeleteStage)
				// 在学习路线下创建节点。
				r.Post("/roadmaps/{id}/nodes", h.Roadmap.CreateNode)
				// 更新学习路线节点。
				r.Patch("/roadmaps/{id}/nodes/{nodeId}", h.Roadmap.UpdateNode)
				// 复制（Fork）学习路线。
				r.Post("/roadmaps/{id}/fork", h.Roadmap.Fork)
				// 查询学习路线的团队进度。
				r.Get("/roadmaps/{id}/team-progress", h.Roadmap.TeamProgress)
				// 保存学习路线节点在画布上的位置。
				r.Put("/roadmaps/{id}/nodes/{nodeId}/pos", h.Roadmap.SaveNodePos)
				// 删除学习路线节点。
				r.Delete("/roadmaps/{id}/nodes/{nodeId}", h.Roadmap.DeleteNode)
				// 更新用户在该节点上的学习进度。
				r.Put("/roadmaps/{id}/nodes/{nodeId}/progress", h.Roadmap.SetProgress)
				// 提交学习节点复习记录。
				r.Post("/roadmaps/{id}/nodes/{nodeId}/review", h.Roadmap.ReviewNode)
				// 列出学习节点的测验题目。
				r.Get("/roadmaps/{id}/nodes/{nodeId}/quizzes", h.Roadmap.ListNodeQuizzes)
				// 为学习节点生成测验题目。
				r.Post("/roadmaps/{id}/nodes/{nodeId}/quizzes", h.Roadmap.GenerateNodeQuiz)
				// 修改学习节点测验的可见性。
				r.Patch("/roadmaps/{id}/nodes/{nodeId}/quizzes/{quizId}/visibility", h.Roadmap.UpdateNodeQuizVisibility)
				// 删除学习节点测验。
				r.Delete("/roadmaps/{id}/nodes/{nodeId}/quizzes/{quizId}", h.Roadmap.DeleteNodeQuiz)
				// 列出学习路线笔记。
				r.Get("/roadmaps/{id}/notes", h.Roadmap.ListNotes)
				// 创建学习路线笔记。
				r.Post("/roadmaps/{id}/notes", h.Roadmap.CreateNote)
				// 从指定打卡记录生成学习路线笔记。
				r.Post("/roadmaps/{id}/notes/from-checkin/{checkinId}", h.Roadmap.CreateNoteFromCheckin)
				// 更新学习路线笔记。
				r.Patch("/roadmaps/{id}/notes/{noteId}", h.Roadmap.UpdateNote)
				// 删除学习路线笔记。
				r.Delete("/roadmaps/{id}/notes/{noteId}", h.Roadmap.DeleteNote)
				// 同步学习路线笔记到目标位置。
				r.Post("/roadmaps/{id}/notes/{noteId}/sync", h.Roadmap.SyncNote)
				// 更新笔记同步记录。
				r.Patch("/roadmaps/{id}/notes/{noteId}/syncs/{syncId}", h.Roadmap.UpdateNoteSync)
				// 删除笔记同步记录。
				r.Delete("/roadmaps/{id}/notes/{noteId}/syncs/{syncId}", h.Roadmap.DeleteNoteSync)
				// 列出学习打卡记录。
				r.Get("/checkins", h.Roadmap.ListCheckins)
				// 获取学习打卡热力图数据。
				r.Get("/checkins/heatmap", h.Roadmap.Heatmap)
				// 创建学习打卡记录。
				r.Post("/checkins", h.Roadmap.CreateCheckin)
				// 更新打卡记录可见性。
				r.Patch("/checkins/{id}/visibility", h.Roadmap.UpdateCheckinVisibility)
				// 仅在启用团队同步处理器时注册团队同步路由。
				if h.TeamSync != nil {
					// 列出团队同步关联链接。
					r.Get("/team-sync/links", h.TeamSync.ListLinks)
					// 执行团队同步操作。
					r.Post("/team-sync/sync", h.TeamSync.Sync)
					// 批量同步收件箱内容到团队目标。
					r.Post("/team-sync/inbox-batch", h.TeamSync.SyncInboxBatch)
					// 更新团队同步关联配置。
					r.Patch("/team-sync/links/{id}", h.TeamSync.UpdateLink)
					// 删除团队同步关联。
					r.Delete("/team-sync/links/{id}", h.TeamSync.DeleteLink)
				}
				// 列出过期/待复核文档。
				r.Get("/documents/stale", h.Doc.ListStale)
				// 获取指定文档详情。
				r.Get("/documents/{id}", h.Doc.Get)
				// 更新指定文档内容或元数据。
				r.Patch("/documents/{id}", h.Doc.Update)
				// 软删除指定文档至回收站。
				r.Delete("/documents/{id}", h.Doc.Delete)
				// 从回收站恢复指定文档。
				r.Post("/documents/{id}/restore", h.Doc.Restore)
				// 彻底清除指定文档。
				r.Delete("/documents/{id}/purge", h.Doc.Purge)
				// 发布指定文档。
				r.Post("/documents/{id}/publish", h.Doc.Publish)
				// 重建指定文档的检索索引。
				r.Post("/documents/{id}/reindex", h.Doc.Reindex)
				// 扫描指定文档。
				r.Post("/documents/{id}/scan", h.Doc.Scan)
				// 标记指定文档已人工校验。
				r.Post("/documents/{id}/verify", h.Doc.Verify)
				// 标记指定文档已废弃。
				r.Post("/documents/{id}/deprecate", h.Doc.Deprecate)
				// 将指定文档推送至关联 Git 仓库。
				r.Post("/documents/{id}/git-push", h.GitSync.PushDocument)
				// 列出指定文档的多语言翻译版本。
				r.Get("/documents/{id}/translations", h.Doc.ListTranslations)
				// 为指定文档创建翻译版本。
				r.Post("/documents/{id}/translations", h.Doc.CreateTranslation)
				// 上报用户在指定文档中的在线状态。
				r.Post("/documents/{id}/presence", h.Doc.Presence)
				// 同步指定文档的双链关系。
				r.Post("/documents/{id}/links/sync", h.Collab.SyncLinks)
				// 查询引用指定文档的反向链接列表。
				r.Get("/documents/{id}/backlinks", h.Collab.Backlinks)
				// 列出指定文档的历史修订版本。
				r.Get("/documents/{id}/revisions", h.Collab.ListRevisions)
				// 为指定文档创建历史修订快照。
				r.Post("/documents/{id}/revisions", h.Collab.CreateRevision)
				// 对比指定修订版本的差异。
				r.Get("/documents/{id}/revisions/{revId}/diff", h.Collab.DiffRevision)
				// 将文档回滚到指定修订版本。
				r.Post("/documents/{id}/revisions/{revId}/rollback", h.Collab.RollbackRevision)
				// 列出指定文档的评论。
				r.Get("/documents/{id}/comments", h.Collab.ListComments)
				// 在指定文档下创建评论。
				r.Post("/documents/{id}/comments", h.Collab.CreateComment)
				// 更新指定评论内容。
				r.Patch("/comments/{id}", h.Collab.UpdateComment)
				// 删除指定评论。
				r.Delete("/comments/{id}", h.Collab.DeleteComment)
				// 将指定评论标记为已解决。
				r.Post("/comments/{id}/resolve", h.Collab.ResolveComment)
				// 重新打开已解决的评论。
				r.Post("/comments/{id}/reopen", h.Collab.ReopenComment)
				// 列出文档模板。
				r.Get("/templates", h.Template.List)
				// 创建文档模板。
				r.Post("/templates", h.Template.Create)
				// 更新指定文档模板。
				r.Patch("/templates/{id}", h.Template.Update)
				// 删除指定文档模板。
				r.Delete("/templates/{id}", h.Template.Delete)
				// 渲染预览文档模板输出。
				r.Post("/templates/preview", h.Template.RenderPreview)
				// 导出指定文档。
				r.Get("/documents/{id}/export", h.Export.ExportDocument)
				// 列出分享链接。
				r.Get("/share-links", h.Share.List)
				// 创建分享链接。
				r.Post("/share-links", h.Share.Create)
				// 删除指定分享链接。
				r.Delete("/share-links/{id}", h.Share.Delete)
				// 上传附件资源。
				r.Post("/assets", h.Asset.Upload)
				// 获取指定附件元信息（须注册在 /assets/{id} 之前，避免被当成普通下载）。
				r.Get("/assets/{id}/meta", h.Asset.Meta)
				// 获取指定附件资源。
				r.Get("/assets/{id}", h.Asset.Get)
				// 删除指定附件。
				r.Delete("/assets/{id}", h.Asset.Delete)
				// 列出指定文档关联的附件。
				r.Get("/documents/{id}/attachments", h.Asset.ListByDocument)
				// 对指定附件执行 OCR 文字识别。
				r.Post("/assets/{id}/ocr", h.Media.ExtractOCR)
				// 列出收件箱条目。
				r.Get("/inbox", h.Inbox.List)
				// 创建收件箱条目。
				r.Post("/inbox", h.Inbox.Create)
				// 更新收件箱条目。
				r.Patch("/inbox/{id}", h.Inbox.Update)
				// 删除收件箱条目。
				r.Delete("/inbox/{id}", h.Inbox.Delete)
				// 对收件箱条目执行聚类分析。
				r.Post("/inbox/cluster", h.Inbox.Cluster)
				// 列出片段条目。
				r.Get("/snippets", h.Snippet.List)
				// 创建片段条目。
				r.Post("/snippets", h.Snippet.Create)
				// 更新片段条目。
				r.Patch("/snippets/{id}", h.Snippet.Update)
				// 删除片段条目。
				r.Delete("/snippets/{id}", h.Snippet.Delete)
				// 记录一次片段使用。
				r.Post("/snippets/{id}/use", h.Snippet.Use)
				// 列出已配置模型。
				r.Get("/models", h.Model.List)
				// 获取模型提供商预设列表。
				r.Get("/models/presets", h.Model.Presets)
				// 列出模型路由策略。
				r.Get("/model-routes", h.Model.ListRoutes)
				// 执行知识库检索。
				r.Post("/search", h.Search.Search)
				// 列出问答会话。
				r.Get("/qa/conversations", h.QA.ListConversations)
				// 创建问答会话。
				r.Post("/qa/conversations", h.QA.CreateConversation)
				// 删除指定问答会话。
				r.Delete("/qa/conversations/{id}", h.QA.DeleteConversation)
				// 列出指定问答会话的消息历史。
				r.Get("/qa/conversations/{id}/messages", h.QA.ListMessages)
				// 向指定问答会话提问。
				r.Post("/qa/conversations/{id}/messages", h.QA.Ask)
				// 提交问答消息反馈。
				r.Post("/qa/messages/{id}/feedback", h.QA.Feedback)
				// 执行多文档深度综合分析。
				r.Post("/qa/deep-synthesis", h.QA.DeepSynthesis)
				// 调用 AI 写作辅助接口。
				r.Post("/ai/assist", h.QA.Assist)
				// 查询 AI 调用用量统计。
				r.Get("/ai/usage", h.QA.UsageStats)
				// 仅在启用 RSS 处理器时注册订阅管理路由。
				if h.RSS != nil {
					// 列出空间的 RSS 订阅源。
					r.Get("/spaces/{id}/rss", h.RSS.List)
					// 新增空间的 RSS 订阅源。
					r.Post("/spaces/{id}/rss", h.RSS.Create)
					// 更新指定 RSS 订阅源。
					r.Patch("/rss/{id}", h.RSS.Update)
					// 删除指定 RSS 订阅源。
					r.Delete("/rss/{id}", h.RSS.Delete)
					// 立即轮询指定 RSS 订阅源。
					r.Post("/rss/{id}/poll", h.RSS.PollNow)
				}
				// 仅在启用 RAG 评测处理器时向已登录用户开放评测用例列表查询。
				if h.RAGEval != nil {
					// 列出 RAG 评测用例。
					r.Get("/rag/eval/cases", h.RAGEval.List)
				}
				// 以下管理接口要求管理员权限。
				r.Group(func(r chi.Router) {
					// 校验当前登录用户为管理员角色。
					r.Use(middleware.RequireAdmin)
					// 获取认证策略设置。
					r.Get("/auth/settings", h.Auth.GetAuthSettings)
					// 更新认证策略设置。
					r.Patch("/auth/settings", h.Auth.UpdateAuthSettings)
					// 列出邀请记录。
					r.Get("/auth/invites", h.Auth.ListInvites)
					// 删除指定邀请记录。
					r.Delete("/auth/invites/{id}", h.Auth.DeleteInvite)
					// 列出系统用户。
					r.Get("/users", h.Auth.ListUsers)
					// 管理员创建用户。
					r.Post("/users", h.Auth.CreateUser)
					// 管理员更新用户信息或状态。
					r.Patch("/users/{id}", h.Auth.UpdateUser)
					// 管理员重置指定用户密码。
					r.Post("/users/{id}/reset-password", h.Auth.ResetUserPassword)
					// 创建模型配置。
					r.Post("/models", h.Model.Create)
					// 更新模型配置。
					r.Patch("/models/{id}", h.Model.Update)
					// 删除模型配置。
					r.Delete("/models/{id}", h.Model.Delete)
					// 测试指定模型连通性。
					r.Post("/models/{id}/test", h.Model.Test)
					// 手动触发全库有效文档向量索引重建。
					r.Post("/models/reindex", h.Model.ReindexAll)
					// 新增或更新模型路由策略。
					r.Put("/model-routes", h.Model.UpsertRoute)
					// 删除指定模型路由策略。
					r.Delete("/model-routes/{id}", h.Model.DeleteRoute)
					// 列出备份记录。
					r.Get("/backups", h.Backup.List)
					// 创建全量备份。
					r.Post("/backups", h.Backup.Create)
					// 创建增量备份。
					r.Post("/backups/incremental", h.Backup.CreateIncrementalHandler)
					// 校验指定备份完整性。
					r.Post("/backups/{id}/verify", h.Backup.VerifyHandler)
					// 获取自动备份策略。
					r.Get("/backups/policy", h.Backup.GetPolicy)
					// 更新自动备份策略。
					r.Put("/backups/policy", h.Backup.UpdatePolicy)
					// 导入空间级备份包。
					r.Post("/backups/import-space", h.Backup.ImportSpaceBackup)
					// 下载指定备份包。
					r.Get("/backups/{id}/download", h.Backup.Download)
					// 仅在启用审计处理器时注册审计日志管理路由。
					if h.Audit != nil {
						// 分页查询审计日志。
						r.Get("/audit-logs", h.Audit.List)
						// 获取审计日志筛选元数据。
						r.Get("/audit-logs/meta", h.Audit.Meta)
						// 导出审计日志。
						r.Get("/audit-logs/export", h.Audit.Export)
					}
					// 仅在启用 RAG 评测处理器时注册用例变更与评测执行路由。
					if h.RAGEval != nil {
						// 创建 RAG 评测用例。
						r.Post("/rag/eval/cases", h.RAGEval.Create)
						// 更新 RAG 评测用例。
						r.Patch("/rag/eval/cases/{id}", h.RAGEval.Update)
						// 删除 RAG 评测用例。
						r.Delete("/rag/eval/cases/{id}", h.RAGEval.Delete)
						// 触发运行 RAG 评测任务。
						r.Post("/rag/eval/run", h.RAGEval.Run)
					}
				})
			})
		})
	})

	// 挂载公开空间 SSR 路由（需运行时就绪）。
	r.With(middleware.RequireRuntimeReady(ready)).Mount("/p", h.PublicSite.SpaceRoutes())
	// 挂载公开分享 SSR 路由（需运行时就绪）。
	r.With(middleware.RequireRuntimeReady(ready)).Mount("/s", h.PublicSite.ShareRoutes())
	// 挂载 MCP Server 入口（需运行时就绪并应用通用 API 限流）。
	r.With(middleware.RequireRuntimeReady(ready), apiLimiter.Limit).Handle("/mcp", h.MCP)
	// 其余路径回退给内嵌前端 SPA 处理器。
	r.Handle("/*", spaHandler())
	// 返回组装完成的根 HTTP 处理器。
	return r
}

// handleHealthz 返回服务存活状态与当前版本号。
func handleHealthz(w http.ResponseWriter, r *http.Request) {
	// 以 JSON 响应 HTTP 200 及固定状态 ok 与版本信息。
	httpx.Data(w, http.StatusOK, map[string]any{"status": "ok", "version": version.Current})
}

// spaHandler 构造内嵌前端静态资源与 SPA 历史路由回退处理器。
func spaHandler() http.Handler {
	// 定位内嵌文件系统中的 dist 构建产物子目录。
	dist, err := fs.Sub(webui.DistFS, "dist")
	// 内嵌资源缺失属构建期致命错误，直接 panic 阻止带病启动。
	if err != nil {
		panic(err)
	}
	// 构建基于 dist 子目录的标准静态文件服务器。
	fileServer := http.FileServer(http.FS(dist))
	// 返回处理静态文件与 SPA 路由回退的 HandlerFunc。
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 对 API、MCP、健康检查及公开站前缀路径不回退到 SPA，直接返回 404。
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" || r.URL.Path == "/healthz" ||
			strings.HasPrefix(r.URL.Path, "/p/") || r.URL.Path == "/p" ||
			strings.HasPrefix(r.URL.Path, "/s/") || r.URL.Path == "/s" {
			http.NotFound(w, r)
			return
		}
		// 规范化请求路径并去除前导斜杠，以适配 fs.FS 路径规则。
		reqPath := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		// 根路径直接输出 index.html。
		if reqPath == "" || reqPath == "." {
			serveIndex(w, r, dist)
			return
		}
		// 尝试打开对应静态资源文件。
		f, err := dist.Open(reqPath)
		// 文件不存在或不可打开时回退返回 index.html 以支持前端路由。
		if err != nil {
			serveIndex(w, r, dist)
			return
		}
		// 仅用于探测存在性，探测完成后立即关闭句柄。
		_ = f.Close()
		// 交由标准文件服务器输出静态资源内容及缓存/MIME 头。
		fileServer.ServeHTTP(w, r)
	})
}

// serveIndex 将请求路径改写为根路径后从内嵌文件系统输出 index.html。
func serveIndex(w http.ResponseWriter, r *http.Request, dist fs.FS) {
	// 克隆请求对象，避免修改原始请求的 URL 字段影响外层中间件。
	r2 := r.Clone(r.Context())
	// 将路径重置为根路径，防止 ServeFileFS 按子路径解析失败。
	r2.URL.Path = "/"
	// 输出 dist 目录中的 index.html。
	http.ServeFileFS(w, r2, dist, "index.html")
}

// recoverer 构造 panic 恢复中间件，记录堆栈并在非升级连接上返回 500 JSON 错误。
func recoverer(next http.Handler) http.Handler {
	// 返回包装下游处理器的 HandlerFunc。
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 使用 defer 捕获下游执行过程中的 panic。
		defer func() {
			// 仅当确实发生 panic 时执行恢复与告警日志记录。
			if rec := recover(); rec != nil {
				// 保留 net/http 约定的静默中断信号，继续向外抛出交由标准库处理。
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				// 记录 panic 详情、请求上下文及完整调用栈。
				slog.Error("panic recovered",
					"method", r.Method,
					"path", r.URL.Path,
					"remote_ip", middleware.ClientIP(r),
					"request_id", httpx.RequestIDFrom(r),
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				// 非协议升级（如 WebSocket）请求才写入 JSON 错误响应，避免破坏已升级连接。
				if r.Header.Get("Connection") != "Upgrade" {
					httpx.Error(w, r, http.StatusInternalServerError, "INTERNAL", "服务内部异常，请稍后重试")
				}
			}
		}()
		// 执行下游处理器。
		next.ServeHTTP(w, r)
	})
}

// requestLogger 构造结构化请求日志中间件，并向请求上下文注入 RequestMeta 元数据。
func requestLogger(next http.Handler) http.Handler {
	// 返回包装下游处理器的 HandlerFunc。
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 记录请求开始时间用于计算耗时毫秒数。
		start := time.Now()
		// 初始化请求元数据，供后续鉴权与业务层补充用户标识和角色。
		meta := &httpx.RequestMeta{
			// 解析客户端真实 IP。
			ClientIP: middleware.ClientIP(r),
			// 截取 User-Agent 至最多 160 个字符，防止日志膨胀。
			Agent: logging.Truncate(r.UserAgent(), 160),
		}
		// 将请求元数据挂入请求上下文。
		r = httpx.WithRequestMeta(r, meta)
		// 使用 Chi 响应包装器采集最终状态码与输出字节数。
		ww := chimw.NewWrapResponseWriter(w, r.ProtoMajor)
		// 执行下游中间件与路由处理器。
		next.ServeHTTP(ww, r)

		// 读取响应状态码。
		status := ww.Status()
		// 若下游未显式调用 WriteHeader，按 HTTP 默认语义视为 200。
		if status == 0 {
			status = http.StatusOK
		}
		// 组装结构化日志基础字段。
		attrs := []any{
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"bytes", ww.BytesWritten(),
			"duration_ms", time.Since(start).Milliseconds(),
			"remote_ip", meta.ClientIP,
			"request_id", httpx.RequestIDFrom(r),
		}
		// 已识别登录用户时补充用户 ID 与角色字段。
		if meta.UserID != "" {
			attrs = append(attrs, "user_id", meta.UserID, "role", meta.UserRole)
		}
		// 存在非空 User-Agent 时补充该字段。
		if meta.Agent != "" {
			attrs = append(attrs, "user_agent", meta.Agent)
		}
		// 按响应状态码与路径噪音级别选择日志等级输出。
		switch {
		case status >= http.StatusInternalServerError:
			// 5xx 服务端错误记为 Error 级别。
			slog.Error("request", attrs...)
		case status >= http.StatusBadRequest:
			// 4xx 客户端错误记为 Warn 级别。
			slog.Warn("request", attrs...)
		case isNoisyRequest(r.URL.Path):
			// 健康检查、图标与静态资源请求降级为 Debug 级别。
			slog.Debug("request", attrs...)
		default:
			// 其余正常业务请求记为 Info 级别。
			slog.Info("request", attrs...)
		}
	})
}

// isNoisyRequest 判断路径是否属于高频低价值请求（如健康检查、favicon 与静态资源）。
func isNoisyRequest(urlPath string) bool {
	// 健康检查与浏览器站点图标直接归类为噪音请求。
	if urlPath == "/healthz" || urlPath == "/favicon.ico" {
		return true
	}
	// /assets/ 前缀下的构建静态资源归类为噪音请求。
	return strings.HasPrefix(urlPath, "/assets/")
}

// DecodeJSON 便于测试读取响应。
func DecodeJSON(raw []byte, dest any) error {
	// 调用标准库将 JSON 字节切片反序列化到目标指针。
	return json.Unmarshal(raw, dest)
}
