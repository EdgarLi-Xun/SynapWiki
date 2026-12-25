# SynapWiki

[English](./README.en.md)

SynapWiki 是面向开发者与技术团队的开源知识库。它将 Markdown/Tiptap 混合编辑、空间四级权限、混合 RAG 问答、学习路线图与打卡、公开站 SSR / `/llms.txt`、MCP Server 及流式备份恢复集成在单个 Go 二进制进程中。

## 架构

自托管默认仅需 **2 个容器**（生产环境零 Node.js 运行时）：

```text
Browser / Cursor / Claude Code / Public Reader
                    │
                    ▼
   ┌─────────────────────────────────┐
   │  app (Go single binary, 256MB)  │
   │  • Embedded Vue 3 SPA           │
   │  • REST API & SSE RAG QA        │
   │  • Streamable HTTP /mcp (PAT)   │
   │  • Public SSR /p/{slug} & /s    │
   │  • /p/{slug}/llms(-full).txt    │
   │  • River workers (concurrency=2)│
   └────────────────┬────────────────┘
                    │ pgx + pgvector
                    ▼
   ┌─────────────────────────────────┐
   │  db (PostgreSQL 17, 768MB)      │
   │  pgcrypto / vector / pg_trgm /  │
   │  ltree                          │
   └─────────────────────────────────┘
```

## 快速启动

### 直接拉取镜像（前后端一体）

镜像已将 Vue 3 前端嵌入单个 Go 二进制，发布在 GitHub Container Registry（支持 `linux/amd64` 与 `linux/arm64`）：

```bash
docker pull ghcr.io/edgarli-xun/synapwiki:latest
```

> 首个 `v*` tag 发布并在 GitHub Packages 将 `synapwiki` 可见性设为 Public 后，即可免登录拉取。

单独运行应用容器（外接 PostgreSQL 17 + pgvector，未传 `DATABASE_URL` 时进入 `/setup` 引导配置）：

```bash
docker run -d --name synapwiki \
  -p 8080:8080 \
  -v synapwiki_data:/data \
  -e JWT_SECRET="replace-with-at-least-32-characters" \
  -e ENCRYPTION_KEY="replace-with-64-hex-characters" \
  ghcr.io/edgarli-xun/synapwiki:latest
```

### 方式 A：Docker Compose（2 容器开箱即用）

1. 在 `deploy/` 复制 `.env.example` 为 `.env`，填写占位符对应的随机值（切勿提交 `.env`）。
2. 启动服务：

```bash
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d
```

访问 `http://localhost:8080` 完成管理员与空间初始化。

### 方式 B：外接已有 PostgreSQL 17 + pgvector

使用 [deploy/docker-compose.external-db.example.yml](./deploy/docker-compose.external-db.example.yml)。不设置 `DATABASE_URL` 时服务会进入 Bootstrap 模式并在日志打印一次性 `setup_token`，打开 `/setup` 即可填写数据库连接、检测扩展并写入 `DATA_DIR/config.json`（`0600`）。

### 方式 C：本地源码运行

```powershell
# 1. 启动本地开发数据库
docker compose -f deploy/docker-compose.dev.yml up -d

# 2. 构建前端至 server/internal/webui/dist/
cd web
npm install
npm run build

# 3. 启动后端
cd ../server
go run ./cmd/server
```

可选示例种子数据（仅在 `users` 为空时执行）：

```powershell
cd server
$env:DATABASE_URL="postgres://synapwiki:CHANGE_ME@127.0.0.1:5432/synapwiki?sslmode=disable"
go run ./cmd/seed
```

健康检查：`GET /healthz`。

## 接入 AI IDE（MCP Server）

在「系统设置 → PAT 访问令牌」创建令牌（`sw_pat_...`），并在 Cursor / Claude Code 配置 Streamable HTTP 入口（示例仅使用占位符）：

```json
{
  "mcpServers": {
    "synapwiki": {
      "url": "https://kb.example.com/mcp",
      "headers": {
        "Authorization": "Bearer sw_pat_xxxxxxxx"
      }
    }
  }
}
```

当前暴露 6 个工具：3 个只读工具（`kb_search`、`kb_read_document`、`kb_ask`）以及 3 个受 PAT `scopes` 管控的写模式工具（`kb_create_doc` 需 `write`、`kb_inbox_add` 需 `inbox`、`kb_checkin` 需 `checkin`），严格遵守用户权限与 PAT `allowed_spaces` 边界。

## 备份与恢复

- 管理员可在「系统设置 → 系统备份与恢复」触发流式 `.sw-backup.tar.gz` 备份（含 `manifest.json` 逐文件 SHA-256 与附件 `assets/`，默认跳过向量列与 `river_job`）。
- 新实例在未初始化状态下访问 `/setup` →「从备份恢复」，校验通过后自动导入并入队后台低并发重建向量索引。

## 导出与 PDF 说明

- 原生支持 Markdown / 资源包 ZIP / OOXML `.docx` / 可选 `.html` / 整空间 ZIP 与前端 `@media print` 打印兜底。
- `.pdf` 导出需服务端额外安装 `typst` 可执行文件；基础 Docker 镜像默认不预装 `typst` 以保持体积精简。

## 1C2G 压测建议

在 `deploy/docker-compose.yml` 默认内存限制（`db: 768m` / `app: 256m`、`WORKER_CONCURRENCY=2`）下导入代表性文档集后，可使用 `hey` 或 `k6` 验证：

- 无 OOM（`docker stats` 监控峰值）。
- 混合检索 P95 < 500ms、SSE 首字 TTFT < 2s、文档页面加载 < 1s。

## 开源防泄露约定

提交 PR 或发布前请按 [CONTRIBUTING.md](./CONTRIBUTING.md) 执行检查清单。

## 许可证

本项目采用 [GNU Affero General Public License v3.0 (AGPL-3.0)](./LICENSE) 许可证开源。
