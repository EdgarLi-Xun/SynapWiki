# SynapWiki

[简体中文](./README.md)

SynapWiki is an open-source knowledge base built for developers and engineering teams. It bundles Markdown/Tiptap editing, 4-level space permissions, permission-aware hybrid RAG Q&A, learning roadmaps & check-ins, public SSR / `/llms.txt`, a Streamable HTTP MCP Server, and streaming backup/restore inside a single Go binary.

## Architecture

Self-hosting defaults to **2 containers** with zero Node.js runtime in production:

- `app` (`mem_limit: 256m`): Single Go binary serving the embedded Vue 3 SPA, REST API, SSE RAG Q&A, `/mcp` Streamable HTTP server (PAT auth), public read-only SSR (`/p/{slug}`, `/s/{token}`, `/p/{slug}/llms.txt`, `/p/{slug}/llms-full.txt`), and River background workers (`WORKER_CONCURRENCY=2`).
- `db` (`mem_limit: 768m`): PostgreSQL 17 + `pgvector`, `pgcrypto`, `pg_trgm`, `ltree`.

## Quick Start

### Pull Image Directly (Frontend + Backend in One Container)

The Vue 3 frontend is embedded inside the single Go binary and published to GitHub Container Registry (`linux/amd64` and `linux/arm64`):

```bash
docker pull ghcr.io/edgarli-xun/synapwiki:latest
```

> Anonymous pull works once the first `v*` tag is pushed and the `synapwiki` package visibility is set to **Public** in GitHub Packages.

Run the single app container (connect to PostgreSQL 17 + pgvector via `DATABASE_URL`, or leave it unset to configure via `/setup`):

```bash
docker run -d --name synapwiki \
  -p 8080:8080 \
  -v synapwiki_data:/data \
  -e JWT_SECRET="replace-with-at-least-32-characters" \
  -e ENCRYPTION_KEY="replace-with-64-hex-characters" \
  ghcr.io/edgarli-xun/synapwiki:latest
```

### Option A: Docker Compose (2 Containers)

```bash
cp deploy/.env.example deploy/.env
# Edit deploy/.env with strong random values (never commit .env)
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d
```

Open `http://localhost:8080` to complete the `/setup` wizard.

### Option B: External PostgreSQL 17 + pgvector

Use [deploy/docker-compose.external-db.example.yml](./deploy/docker-compose.external-db.example.yml). Leave `DATABASE_URL` empty to start in bootstrap mode, read the one-time `setup_token` from container logs, and configure PostgreSQL in `/setup` (persisted to `DATA_DIR/config.json` with `0600`).

### Option C: From Source

```bash
docker compose -f deploy/docker-compose.dev.yml up -d
cd web && npm install && npm run build
cd ../server && go run ./cmd/server
```

Optional demo seed (runs only when `users` is empty):

```bash
cd server
DATABASE_URL="postgres://synapwiki:CHANGE_ME@127.0.0.1:5432/synapwiki?sslmode=disable" go run ./cmd/seed
```

Health check: `GET /healthz`.

## MCP Server Integration

Create a Personal Access Token (`sw_pat_...`) under **Settings → PAT Access Tokens** and configure Cursor or Claude Code (replace placeholders):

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

Tools exposed: 3 read-only tools (`kb_search`, `kb_read_document`, `kb_ask`) and 3 scope-gated write tools (`kb_create_doc` requiring `write`, `kb_inbox_add` requiring `inbox`, `kb_checkin` requiring `checkin`). All calls enforce user permissions and optional PAT `allowed_spaces`.

## Backup & Restore

- Admins can enqueue streaming `.sw-backup.tar.gz` backups under **Settings → System Backups** (NDJSON tables + `assets/` + `manifest.json` with per-file SHA-256; excludes vectors and `river_job` by default).
- On a fresh, uninitialized instance, open `/setup` → **Restore from Backup** to verify checksums, restore data, and automatically enqueue background re-indexing.

## Export & PDF Notes

- Built-in exporters cover Markdown, Markdown + assets ZIP, native OOXML `.docx`, optional `.html`, full-space ZIP, and `@media print` browser fallback.
- Server-side `.pdf` export requires installing the optional `typst` binary (omitted from the default slim Docker image).

## Contributing & Security

Review the leak-prevention checklist in [CONTRIBUTING.md](./CONTRIBUTING.md) before opening PRs or publishing releases.

## License

This project is licensed under the [GNU Affero General Public License v3.0 (AGPL-3.0)](./LICENSE).
