// Package main 提供 SynapWiki HTTP 服务端进程入口与依赖装配逻辑。
package main

import (
	"context"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"path/filepath"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/app"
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
	"github.com/synapwiki/synapwiki/server/internal/importer"
	"github.com/synapwiki/synapwiki/server/internal/inbox"
	"github.com/synapwiki/synapwiki/server/internal/logging"
	"github.com/synapwiki/synapwiki/server/internal/mcp"
	"github.com/synapwiki/synapwiki/server/internal/media"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/pat"
	rt "github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/publicsite"
	rageval "github.com/synapwiki/synapwiki/server/internal/rag/eval"
	ragqa "github.com/synapwiki/synapwiki/server/internal/rag/qa"
	ragretriever "github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	ragworker "github.com/synapwiki/synapwiki/server/internal/rag/worker"
	"github.com/synapwiki/synapwiki/server/internal/roadmap"
	"github.com/synapwiki/synapwiki/server/internal/rss"
	"github.com/synapwiki/synapwiki/server/internal/share"
	"github.com/synapwiki/synapwiki/server/internal/snippet"
	"github.com/synapwiki/synapwiki/server/internal/space"
	"github.com/synapwiki/synapwiki/server/internal/teamsync"
	"github.com/synapwiki/synapwiki/server/internal/template"
	"github.com/synapwiki/synapwiki/server/internal/version"
)

// main 负责加载配置、初始化日志与运行时、装配各业务模块服务与后台任务，并启动支持优雅停机的 HTTP 服务。
func main() {
	// 配置加载完成前先设置标准输出 JSON 日志处理器，保证启动阶段报错结构化输出
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	// 确保 pdf.worker 等 .mjs 静态资源以 JavaScript MIME 输出，避免浏览器拒绝执行模块脚本。
	_ = mime.AddExtensionType(".mjs", "text/javascript; charset=utf-8")

	// 加载应用配置
	cfg, err := config.Load()
	// 配置加载失败时记录错误并终止进程
	if err != nil {
		slog.Error("load config", "err", err)
		os.Exit(1)
	}
	// 按配置初始化日志级别、格式与文件轮转
	closeLogger, err := logging.Setup(logging.Options{
		Level:      cfg.LogLevel,
		Format:     cfg.LogFormat,
		FilePath:   cfg.LogFile,
		MaxSizeMB:  cfg.LogMaxSizeMB,
		MaxBackups: cfg.LogMaxBackups,
	})
	// 日志初始化失败时记录错误并退出
	if err != nil {
		slog.Error("init logger", "err", err)
		os.Exit(1)
	}
	// 进程退出前刷新并关闭日志文件句柄
	defer closeLogger()
	// 输出服务启动关键配置摘要（不含敏感信息）
	slog.Info("starting synapwiki server",
		"version", version.Current,
		"addr", cfg.HTTPAddr,
		"log_level", cfg.LogLevel,
		"log_format", cfg.LogFormat,
		"log_file_enabled", cfg.LogFile != "",
		"db_source", cfg.DatabaseSource,
		"migrate_on_start", cfg.MigrateOnStart,
		"worker_concurrency", cfg.WorkerConcurrency,
		"disable_registration", cfg.DisableRegistration,
		"audit_retention_days", cfg.AuditRetentionDays,
	)

	// 监听中断与终止信号，生成用于控制后台任务与 HTTP 服务的根上下文
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// 退出时解除信号监听
	defer stop()

	// 创建全局运行时实例（管理数据库连接、队列及引导状态）
	runtime := rt.New(cfg)
	// 退出时关闭运行时持有的底层资源
	defer runtime.Close()

	// 初始化模型配置服务
	modelSvc := modelcfg.NewService(runtime, cfg)
	// 初始化备份恢复服务
	backupSvc, err := backup.NewService(runtime, cfg)
	// 备份服务初始化失败时记录错误并退出
	if err != nil {
		slog.Error("init backup service", "err", err)
		os.Exit(1)
	}
	// 初始化文档 RAG 索引后台工作器
	indexWorker := ragworker.NewIndexDocWorker(runtime, modelSvc)
	// 向运行时注册文档索引任务处理器
	runtime.RegisterWorkers(indexWorker.Register)
	// 向运行时注册备份任务处理器
	runtime.RegisterWorkers(backupSvc.RegisterWorker)

	// 若已配置数据库，直接激活运行时；否则进入引导模式等待通过 /setup 配置 PostgreSQL
	if cfg.HasDatabaseConfig() {
		// 激活运行时数据库连接与后台队列
		if err := runtime.Activate(ctx, cfg.DatabaseURL); err != nil {
			slog.Error("activate runtime", "err", err)
			os.Exit(1)
		}
	} else {
		// 输出引导令牌，供管理员访问 /setup 页面完成首次数据库初始化
		slog.Info("bootstrap mode: open /setup to configure PostgreSQL", "setup_token", runtime.SetupToken())
	}

	// 启动定时备份调度器
	backupSvc.StartScheduler(ctx)
	// 启动备份校验调度器
	backupSvc.StartVerifyScheduler(ctx)
	// 初始化审计日志服务并传入保留天数
	auditSvc := audit.NewService(runtime, cfg.AuditRetentionDays)
	// 启动过期审计日志清理任务
	auditSvc.StartRetentionCleaner(ctx)

	// 初始化认证处理器（注入认证服务、运行时、Cookie 安全标记及令牌 TTL）
	authHandler := auth.NewHandler(auth.NewService(runtime, cfg), runtime, cfg.CookieSecure, cfg.AccessTokenTTL, cfg.RefreshTokenTTL)
	// 为认证处理器注入审计服务
	authHandler.SetAudit(auditSvc)
	// 初始化空间服务
	spaceSvc := space.NewService(runtime)
	// 初始化空间 HTTP 处理器
	spaceHandler := space.NewHandler(spaceSvc)
	// 为空间处理器注入审计服务
	spaceHandler.SetAudit(auditSvc)
	// 初始化文档服务
	docSvc := doc.NewService(runtime, spaceSvc)
	// 初始化索引任务投递器
	indexer := ragworker.NewIndexer(runtime)
	// 为文档服务绑定异步索引投递器
	docSvc.SetIndexer(indexer)
	// 为文档服务注入审计服务
	docSvc.SetAudit(auditSvc)
	// 启动文档新鲜度监控后台任务
	docSvc.StartFreshnessMonitor(ctx)
	// 初始化文档 HTTP 处理器
	docHandler := doc.NewHandler(docSvc)
	// 为文档处理器注入审计服务
	docHandler.SetAudit(auditSvc)
	// 初始化本地磁盘资源存储（位于数据目录下的 assets 子目录）
	store, err := storage.NewLocalDisk(filepath.Join(cfg.DataDir, "assets"))
	// 存储目录初始化失败时记录错误并退出
	if err != nil {
		slog.Error("init storage", "err", err)
		os.Exit(1)
	}
	// 为认证处理器注入存储（用于头像等文件处理）
	authHandler.SetStore(store)
	// 初始化资源文件处理器
	assetHandler := asset.NewHandler(runtime, spaceSvc, store)
	// 初始化混合检索服务
	retrieverSvc := ragretriever.NewService(runtime, modelSvc)
	// 初始化个人访问令牌（PAT）服务
	patSvc := pat.NewService(runtime, spaceSvc)
	// 初始化 PAT HTTP 处理器
	patHandler := pat.NewHandler(patSvc)
	// 为 PAT 处理器注入审计服务
	patHandler.SetAudit(auditSvc)
	// 初始化模型配置 HTTP 处理器
	modelHandler := modelcfg.NewHandler(modelSvc)
	// 为模型配置处理器注入审计服务
	modelHandler.SetAudit(auditSvc)
	// Embedding 模型变更后触发全量活跃文档重建索引
	modelHandler.SetOnEmbeddingChanged(indexer.ReindexAllActive)
	// 初始化导出服务
	exportSvc := exporter.NewService(runtime, spaceSvc, docSvc, store)
	// 为导出服务注入审计服务
	exportSvc.SetAudit(auditSvc)
	// 初始化导出 HTTP 处理器
	exportHandler := exporter.NewHandler(exportSvc)
	// 为导出处理器注入审计服务
	exportHandler.SetAudit(auditSvc)
	// 初始化分享链接服务
	shareSvc := share.NewService(runtime, spaceSvc, cfg)
	// 为分享服务注入审计服务
	shareSvc.SetAudit(auditSvc)
	// 初始化分享链接 HTTP 处理器
	shareHandler := share.NewHandler(shareSvc, cfg.CookieSecure)
	// 为分享处理器注入审计服务
	shareHandler.SetAudit(auditSvc)
	// 初始化备份 HTTP 处理器
	backupHandler := backup.NewHandler(backupSvc)
	// 为备份处理器注入审计服务
	backupHandler.SetAudit(auditSvc)
	// 初始化导入服务
	impSvc := importer.NewService(runtime, spaceSvc, docSvc)
	// 按配置控制是否允许导入私有网络 Git 仓库
	impSvc.SetAllowPrivateGit(cfg.AllowPrivateGitImport)
	// 初始化协作与双链服务
	collabSvc := collab.NewService(runtime, spaceSvc, docSvc)
	// 为 Vault 导入注入资源存储与文档双链同步回调
	impSvc.SetVaultDeps(store, collabSvc.SyncDocLinks)
	// 初始化导入 HTTP 处理器
	impHandler := importer.NewHandler(impSvc)
	// 为导入处理器注入审计服务
	impHandler.SetAudit(auditSvc)
	// 初始化收件箱服务
	inboxSvc := inbox.NewService(runtime, docSvc, modelSvc)
	// 初始化收件箱 HTTP 处理器
	inboxHandler := inbox.NewHandler(inboxSvc)
	// 初始化跨空间资源复制器（供团队同步与路线图使用）
	assetCopier := teamsync.NewAssetCopier(runtime, spaceSvc, store)
	// 初始化团队同步服务
	teamSyncSvc := teamsync.NewService(runtime, spaceSvc, docSvc, assetCopier, modelSvc)
	// 为团队同步服务注入审计服务
	teamSyncSvc.SetAudit(auditSvc)
	// 封装自动同步回调，变更后异步/尽力触发团队同步并忽略同步错误
	autoSyncFn := func(ctx context.Context, actor space.Actor, sourceKind string, sourceID uuid.UUID) {
		_ = teamSyncSvc.TriggerAutoSync(ctx, actor, sourceKind, sourceID)
	}
	// 为文档处理器注入自动同步回调
	docHandler.SetAutoSync(autoSyncFn)
	// 为收件箱处理器注入自动同步回调
	inboxHandler.SetAutoSync(autoSyncFn)
	// 初始化学习路线图服务
	roadmapSvc := roadmap.NewService(runtime, spaceSvc)
	// 为路线图服务注入笔记创建依赖（文档与收件箱服务）
	roadmapSvc.SetNoteDeps(docSvc, inboxSvc)
	// 为路线图服务注入资源复制器
	roadmapSvc.SetAssetCopier(assetCopier)
	// 初始化路线图 HTTP 处理器
	roadmapHandler := roadmap.NewHandler(roadmapSvc)
	// 为路线图处理器注入审计服务
	roadmapHandler.SetAudit(auditSvc)
	// 为路线图处理器注入测验生成所需的模型服务
	roadmapHandler.SetQuizDeps(modelSvc)
	// 为路线图处理器注入自动同步回调
	roadmapHandler.SetAutoSync(autoSyncFn)
	// 初始化 Git 同步 HTTP 处理器
	gitSyncHandler := gitsync.NewHandler(gitsync.NewService(runtime, spaceSvc, impSvc, cfg))
	// 为 Git 同步处理器注入审计服务
	gitSyncHandler.SetAudit(auditSvc)
	// 初始化 MCP 协议处理器（绑定 PAT、文档、检索与模型服务）
	mcpHandler := mcp.NewHandler(patSvc, docSvc, retrieverSvc, modelSvc)
	// 为 MCP 处理器注入写操作所需的收件箱与路线图服务
	mcpHandler.SetWriteServices(inboxSvc, roadmapSvc)
	// 初始化公开站点处理器
	publicSiteHandler := publicsite.NewHandler(runtime, cfg, store)
	// 为公开站点问答功能注入模型服务
	publicSiteHandler.SetAskDeps(modelSvc)
	// 公开内容变更时失效对应公开站点空间缓存
	docSvc.SetOnPublicChange(publicSiteHandler.InvalidateSpace)

	// 定义出站机器人文本通知函数，默认在未配置 Webhook 时为 nil
	var notifyFn func(text string)
	// 仅在配置了出站 Webhook 地址时启用通知回调
	if cfg.BotNotifyWebhookURL != "" {
		// 捕获不可变的 Webhook URL 副本供异步协程使用
		webhookURL := cfg.BotNotifyWebhookURL
		// 异步发送通知消息，避免阻塞主业务请求
		notifyFn = func(text string) {
			// 启动独立协程投递出站 Webhook
			go func() {
				// 为单次通知请求设置 10 秒超时
				nCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				// 请求结束后释放超时上下文
				defer cancel()
				// 发送出站 Webhook，失败仅记录警告日志
				if err := bot.SendOutboundWebhook(nCtx, webhookURL, text); err != nil {
					slog.Warn("outbound bot notify failed", "err", err)
				}
			}()
		}
	}
	// 初始化代码片段 HTTP 处理器
	snippetHandler := snippet.NewHandler(snippet.NewService(runtime, spaceSvc))
	// 为代码片段处理器注入审计服务
	snippetHandler.SetAudit(auditSvc)
	// 初始化文档模板 HTTP 处理器
	templateHandler := template.NewHandler(template.NewService(runtime, spaceSvc))
	// 为模板处理器注入审计服务
	templateHandler.SetAudit(auditSvc)
	// 初始化协作 HTTP 处理器
	collabHandler := collab.NewHandler(collabSvc)
	// 为协作处理器注入审计服务
	collabHandler.SetAudit(auditSvc)
	// 为协作处理器注入出站通知函数
	collabHandler.SetNotifier(notifyFn)
	// 初始化文档需求服务
	docRequestSvc := docrequest.NewService(runtime, spaceSvc)
	// 启动文档需求周报摘要调度器
	docRequestSvc.StartWeeklyDigestScheduler(ctx, notifyFn)
	// 启动学习路线图复习提醒任务
	roadmapSvc.StartReviewReminder(ctx, notifyFn)
	// 初始化文档需求 HTTP 处理器
	docRequestHandler := docrequest.NewHandler(docRequestSvc)
	// 为文档需求处理器注入审计服务
	docRequestHandler.SetAudit(auditSvc)
	// 为文档需求处理器注入出站通知函数
	docRequestHandler.SetNotifier(notifyFn)

	// 初始化 RAG 评测 HTTP 处理器
	ragEvalHandler := rageval.NewHandler(rageval.NewService(runtime, spaceSvc, retrieverSvc))
	// 为 RAG 评测处理器注入审计服务
	ragEvalHandler.SetAudit(auditSvc)
	// 初始化 RSS 订阅服务
	rssSvc := rss.NewService(runtime, spaceSvc, docSvc, inboxSvc)
	// 启动 RSS 定时轮询任务
	rssSvc.StartPoller(ctx)
	// 初始化 RSS HTTP 处理器
	rssHandler := rss.NewHandler(rssSvc)
	// 为 RSS 处理器注入审计服务
	rssHandler.SetAudit(auditSvc)

	// 组装 HTTP 服务并注册全部模块路由处理器
	server := &http.Server{
		// 监听地址
		Addr: cfg.HTTPAddr,
		// 构建主路由处理器
		Handler: app.NewRouter(cfg, runtime, app.Handlers{
			Auth:       authHandler,                                                              // 认证与会话路由
			Space:      spaceHandler,                                                             // 空间与成员管理路由
			Doc:        docHandler,                                                               // 文档 CRUD 与发布路由
			Asset:      assetHandler,                                                             // 附件与静态资源路由
			Model:      modelHandler,                                                             // 模型与向量配置路由
			Search:     ragretriever.NewHandler(retrieverSvc),                                    // 混合检索路由
			QA:         ragqa.NewHandler(ragqa.NewService(runtime, modelSvc, retrieverSvc)),      // RAG 问答路由
			Roadmap:    roadmapHandler,                                                           // 学习路线图路由
			Import:     impHandler,                                                               // 内容导入路由
			Export:     exportHandler,                                                            // 内容导出路由
			Share:      shareHandler,                                                             // 外部分享路由
			PublicSite: publicSiteHandler,                                                        // 公开站点路由
			PAT:        patHandler,                                                               // 个人访问令牌路由
			MCP:        mcpHandler,                                                               // MCP 协议路由
			Backup:     backupHandler,                                                            // 备份与恢复路由
			Inbox:      inboxHandler,                                                             // 收件箱路由
			Snippet:    snippetHandler,                                                           // 代码片段路由
			Media:      media.NewHandler(media.NewService(runtime, spaceSvc, store, modelSvc)),   // 音视频/媒体处理路由
			Template:   templateHandler,                                                          // 文档模板路由
			Collab:     collabHandler,                                                            // 协作评论与双链路由
			GitSync:    gitSyncHandler,                                                           // Git 仓库同步路由
			DocRequest: docRequestHandler,                                                        // 文档需求路由
			Bot:        bot.NewHandler(retrieverSvc, roadmapSvc, modelSvc),                       // 机器人回调路由
			Audit:      audit.NewHandler(auditSvc),                                               // 审计日志查询路由
			TeamSync:   teamsync.NewHandler(teamSyncSvc),                                         // 团队同步路由
			RAGEval:    ragEvalHandler,                                                           // RAG 评测路由
			RSS:        rssHandler,                                                               // RSS 订阅路由
		}),
		// 限制请求头读取超时，防范慢请求头攻击
		ReadHeaderTimeout: 10 * time.Second,
	}

	// 在独立协程中启动 HTTP 服务监听
	go func() {
		// 记录监听地址与当前版本号
		slog.Info("synapwiki server listening", "addr", cfg.HTTPAddr, "version", version.Current)
		// 启动监听，仅在非主动关闭错误时记录错误并退出进程
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("listen", "err", err)
			os.Exit(1)
		}
	}()

	// 阻塞等待系统停机信号
	<-ctx.Done()
	// 记录收到停机信号，准备优雅关闭
	slog.Info("shutdown signal received; stopping server")
	// 创建 10 秒优雅停机超时上下文
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	// 停机完成后释放超时上下文
	defer cancel()
	// 执行 HTTP 服务优雅停机并记录结果
	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.Error("server shutdown error", "err", err)
	} else {
		slog.Info("server shutdown completed")
	}
}
