# SynapWiki

SynapWiki 是面向开发者与技术团队的开源知识库。它把 Markdown 文档、空间权限、检索问答和自托管部署放在同一套系统里，适合个人笔记，也适合小团队内部 Wiki。

命令行工具提供别名 `sw`（完整命令名 `synapwiki`）。

## 架构

自托管默认只跑 **2 个容器**：

| 容器 | 作用 |
| :---- | :---- |
| `db` | PostgreSQL 17 + pgvector，保存业务数据与检索索引 |
| `app` | 单个 Go 服务进程，托管 API、工作台静态资源和 MCP 入口 |

生产运行时不需要 Node.js。前端只在构建期编译为静态文件，再嵌入 Go 服务。

## 启动

### 本地开发数据库

需要 Docker 与 Docker Compose。

```powershell
docker compose -f deploy/docker-compose.dev.yml up -d
```

默认把 PostgreSQL 映射到本机 `5432`。请通过环境变量提供数据库口令，不要把真实密码写进仓库。也可复制 `deploy/.env.example` 为本地 `.env`，把 `DATABASE_URL` 指向实际数据库。

### 自托管

```powershell
docker compose -f deploy/docker-compose.yml up -d
```

启动后访问 `http://localhost:8080`。首次打开会进入初始化向导。

### 从源码运行

1. 启动开发数据库（见上）。
2. 构建前端：

```powershell
cd web
npm install
npm run build
```

3. 启动后端（需提供 `JWT_SECRET`、`ENCRYPTION_KEY`；`DATABASE_URL` 可选，未配置时进入 `/setup` 配库）：

```powershell
cd server
go run ./cmd/server
```

健康检查：`GET /healthz`。

## 许可证

许可证文件将在首次公开发布时一并提供。
