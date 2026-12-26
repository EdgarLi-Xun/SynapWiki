# SynapWiki Sync GitHub Action

将仓库文档同步触发与变更文件过期检测集成到 GitHub Actions 工作流中（可发布到独立仓库，或直接通过本地路径 `./actions/synapwiki-sync` 引用）。

## 使用示例

```yaml
name: Sync Docs to SynapWiki
on:
  push:
    branches: [main]

jobs:
  sync:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 2
      - uses: ./actions/synapwiki-sync
        with:
          server_url: ${{ vars.SYNAPWIKI_URL }}
          repo_id: ${{ vars.SYNAPWIKI_REPO_ID }}
          webhook_secret: ${{ secrets.SYNAPWIKI_WEBHOOK_SECRET }}
          branch: refs/heads/main
```

## 说明

- 使用 `X-Hub-Signature-256`（HMAC-SHA256）对 Webhook Payload 签名。
- 自动将 `git diff-tree` 中的变更路径放入 `commits[0].modified`，联动 SynapWiki 的 `frontmatter.code_paths` 代码变更过期检测。
- 如需独立发布到 GitHub Marketplace，可将本目录内容推送到独立的公开仓库（例如 `synapwiki/synapwiki-sync-action`）并打 Tag `v1`。
