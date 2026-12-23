# 贡献指南

感谢关注 SynapWiki。提交 Issue 或 Pull Request 前，请先阅读本文。

## 开发环境

- Git
- Go 1.24+
- Node.js 20+ 与 npm
- Docker 与 Docker Compose（本地 PostgreSQL）
- 可选：sqlc、templ

本地数据库：

```powershell
docker compose -f deploy/docker-compose.dev.yml up -d
```

前端：

```powershell
cd web
npm install
npm run dev
```

后端：

```powershell
cd server
go test ./...
go run ./cmd/server
```

## 公开前防泄露自检清单

把代码推到公开仓库、发 Release 或附日志之前，逐项确认：

- [ ] 工作区与提交中没有 `docs-private/`、PRD、Tech Spec、Mobile PRD、原型图或内部设计笔记
- [ ] 没有提交 `.docx`、`.pdf`、`.env`、备份包 `*.sw-backup.tar.gz*`
- [ ] 没有硬编码数据库口令、JWT 密钥、API Key、PAT（`sw_pat_`）、OAuth Secret 或个人邮箱
- [ ] `git status` 与 `git diff --cached` 中看不到私有文档路径或密钥文件
- [ ] `git log -p` 抽查近期提交，确认历史里也没有误加入的密钥或内部文档
- [ ] README、Issue、截图、示例配置只使用占位符（如 `${POSTGRES_PASSWORD}`、`https://kb.example.com`）
- [ ] 示例 MCP / CLI 配置使用假 Token，例如 `sw_pat_xxxxxxxx`
- [ ] 构建产物 `web/dist/`、`server/internal/webui/dist/`、`web/node_modules/` 未被提交
- [ ] 日志、报错栈、测试夹具不含真实连接串或用户数据

任一项未通过时，先从提交和历史中清除，再公开。

## Pull Request

1. 从 `main` 拉出功能分支。
2. 保持改动聚焦，补充必要说明。
3. 确认后端测试与前端构建可以通过。
4. 再次执行上方防泄露自检清单。
