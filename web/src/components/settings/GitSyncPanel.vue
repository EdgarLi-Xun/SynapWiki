<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { Copy, GitBranch, Plus, Trash2 } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useSpaceStore } from '../../stores/space'
import { confirmDialog } from '../ui/dialog'

type GitSyncRepo = {
  id: string
  space_id: string
  provider: 'github' | 'gitlab' | 'gitea'
  repo_url: string
  branch: string
  docs_subpath: string
  sync_mode: string
  sync_status: string
  last_synced_at: string | null
}

type CreatedGitSync = GitSyncRepo & {
  webhook_secret: string
  webhook_url: string
}

const spaces = useSpaceStore()
const targetSpaceId = ref('')
const items = ref<GitSyncRepo[]>([])
const loading = ref(false)
const saving = ref(false)
const formOpen = ref(false)
const err = ref('')
const notice = ref('')

const provider = ref<'github' | 'gitlab' | 'gitea'>('github')
const repoURL = ref('')
const branch = ref('main')
const docsSubpath = ref('/')
const authToken = ref('')
const createdInfo = ref<{ webhook_url: string; webhook_secret: string } | null>(null)

const allSpaces = computed(() => [...spaces.personal, ...spaces.team])

async function load() {
  if (!targetSpaceId.value) {
    items.value = []
    return
  }
  loading.value = true
  err.value = ''
  try {
    items.value = await api<GitSyncRepo[]>(`/api/v1/spaces/${targetSpaceId.value}/git-sync`)
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载 Git 同步配置失败'
  } finally {
    loading.value = false
  }
}

async function createRepo() {
  if (!targetSpaceId.value || !repoURL.value.trim()) return
  saving.value = true
  err.value = ''
  notice.value = ''
  createdInfo.value = null
  try {
    const res = await api<CreatedGitSync>(`/api/v1/spaces/${targetSpaceId.value}/git-sync`, {
      method: 'POST',
      body: JSON.stringify({
        provider: provider.value,
        repo_url: repoURL.value.trim(),
        branch: branch.value.trim() || 'main',
        docs_subpath: docsSubpath.value.trim() || '/',
        auth_token: authToken.value.trim(),
      }),
    })
    createdInfo.value = {
      webhook_url: `${window.location.origin}${res.webhook_url}`,
      webhook_secret: res.webhook_secret,
    }
    repoURL.value = ''
    branch.value = 'main'
    docsSubpath.value = '/'
    authToken.value = ''
    formOpen.value = false
    notice.value = '已创建 Git 同步配置，请立即保存一次性 Webhook Secret。'
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '创建同步配置失败（需空间管理权限且仅支持公网 URL）'
  } finally {
    saving.value = false
  }
}

async function removeRepo(repo: GitSyncRepo) {
  const confirmed = await confirmDialog({
    title: '删除 Git 同步配置',
    message: `确认删除仓库「${repo.repo_url}」的自动同步配置？`,
    detail: '删除后关联 Webhook 将不再触发自动拉取与索引。',
    confirmText: '确认删除',
    tone: 'danger',
  })
  if (!confirmed) return
  err.value = ''
  try {
    await api(`/api/v1/git-sync/${repo.id}`, { method: 'DELETE' })
    notice.value = '已删除 Git 同步配置'
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '删除同步配置失败'
  }
}

function copy(text: string) {
  void navigator.clipboard?.writeText(text).then(() => {
    notice.value = '已复制到剪贴板'
  })
}

watch(targetSpaceId, () => {
  createdInfo.value = null
  void load()
})

onMounted(async () => {
  await spaces.load()
  targetSpaceId.value = spaces.currentId || allSpaces.value[0]?.id || ''
})
</script>

<template>
  <div class="panel">
    <div class="head-row">
      <div>
        <h1>Git 仓库自动同步</h1>
        <p class="muted">绑定公网 Git 仓库后，可通过 Webhook 自动浅克隆拉取文档并入队重建向量索引。Auth Token 加密入库且永不回显。</p>
      </div>
      <button type="button" class="primary" :disabled="!targetSpaceId" @click="formOpen = !formOpen">
        <Plus :size="15" />
        添加仓库
      </button>
    </div>

    <div class="toolbar">
      <label class="space-sel">
        目标空间
        <select v-model="targetSpaceId">
          <option v-for="sp in allSpaces" :key="sp.id" :value="sp.id">
            {{ sp.name }}（{{ sp.space_type === 'personal' ? '个人' : '团队' }}）
          </option>
        </select>
      </label>
    </div>

    <p v-if="err" class="err-banner">{{ err }}</p>
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <section v-if="createdInfo" class="secret-box">
      <strong>Webhook 接入凭证（Secret 仅展示这一次）</strong>
      <div class="secret-line">
        <span class="lbl">URL</span>
        <code>{{ createdInfo.webhook_url }}</code>
        <button type="button" class="ghost" @click="copy(createdInfo.webhook_url)"><Copy :size="13" />复制</button>
      </div>
      <div class="secret-line">
        <span class="lbl">Secret</span>
        <code>{{ createdInfo.webhook_secret }}</code>
        <button type="button" class="ghost" @click="copy(createdInfo.webhook_secret)"><Copy :size="13" />复制</button>
      </div>
      <p class="muted">请在仓库或 CI Webhook 请求头中携带 <code>X-Gitlab-Token</code> 或 <code>X-Webhook-Secret</code>（值等于上方 Secret）。</p>
    </section>

    <section v-if="formOpen" class="card">
      <form class="form" @submit.prevent="createRepo">
        <div class="grid2">
          <label>
            提供方
            <select v-model="provider">
              <option value="github">GitHub</option>
              <option value="gitlab">GitLab</option>
              <option value="gitea">Gitea</option>
            </select>
          </label>
          <label>
            分支
            <input v-model="branch" placeholder="main" />
          </label>
        </div>
        <label>
          仓库 URL（仅支持公网 HTTPS）
          <input v-model="repoURL" required type="url" placeholder="https://github.com/org/docs-repo.git" />
        </label>
        <div class="grid2">
          <label>
            文档子目录
            <input v-model="docsSubpath" placeholder="/" />
          </label>
          <label>
            访问令牌（私有仓库可选，加密存储）
            <input v-model="authToken" type="password" placeholder="ghp_... / glpat-..." />
          </label>
        </div>
        <div class="actions">
          <button type="button" class="ghost" @click="formOpen = false">取消</button>
          <button type="submit" class="primary" :disabled="saving">{{ saving ? '保存中…' : '保存配置' }}</button>
        </div>
      </form>
    </section>

    <div v-if="loading" class="muted">加载中…</div>
    <div v-else-if="!items.length" class="card muted">当前空间暂无 Git 自动同步配置。</div>
    <div v-else class="list">
      <article v-for="repo in items" :key="repo.id" class="card repo-row">
        <div class="repo-info">
          <div class="title-line">
            <GitBranch :size="14" />
            <strong>{{ repo.repo_url }}</strong>
            <span class="pill">{{ repo.provider }}</span>
            <span class="pill">{{ repo.sync_status }}</span>
          </div>
          <p class="muted">
            分支 <code>{{ repo.branch }}</code> · 目录 <code>{{ repo.docs_subpath }}</code>
            <template v-if="repo.last_synced_at"> · 上次同步 {{ new Date(repo.last_synced_at).toLocaleString() }}</template>
          </p>
          <p class="muted">Webhook：<code>/api/v1/webhooks/git/{{ repo.id }}</code>（请求头 <code>X-Gitlab-Token</code> / <code>X-Webhook-Secret</code>）</p>
        </div>
        <button type="button" class="ghost danger" @click="removeRepo(repo)">
          <Trash2 :size="14" />
          删除
        </button>
      </article>
    </div>
  </div>
</template>

<style scoped>
.panel { display: grid; gap: 16px; }
.head-row, .toolbar, .title-line, .secret-line, .actions { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.head-row { justify-content: space-between; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { margin: 0; font-size: 12px; color: var(--text-muted); }
.space-sel { display: inline-flex; align-items: center; gap: 8px; font-size: 13px; color: var(--text-muted); }
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; display: grid; gap: 10px; }
.secret-box { background: color-mix(in srgb, var(--accent-warning) 10%, var(--bg-surface)); border: 1px solid var(--accent-warning); border-radius: 12px; padding: 14px; display: grid; gap: 8px; }
.secret-line code { flex: 1; min-width: 180px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); padding: 5px 8px; border-radius: 6px; overflow: auto; }
.lbl { width: 46px; font-size: 12px; font-weight: 600; }
.form { display: grid; gap: 10px; }
.grid2 { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 10px; }
.form label { display: grid; gap: 4px; font-size: 12px; color: var(--text-muted); }
input, select { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
.list { display: grid; gap: 10px; }
.repo-row { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
.repo-info { display: grid; gap: 4px; min-width: 0; flex: 1; }
.pill { font-size: 11px; padding: 2px 7px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-muted); }
.primary, .ghost { display: inline-flex; align-items: center; gap: 5px; border-radius: 8px; padding: 6px 12px; cursor: pointer; font-size: 12px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.primary:disabled { opacity: 0.5; cursor: not-allowed; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost.danger { color: #f87171; }
.actions { justify-content: flex-end; }
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.err-banner { background: color-mix(in srgb, #f87171 14%, transparent); color: #f87171; border: 1px solid #f87171; }
.ok-banner { background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); border: 1px solid var(--accent-success); }
</style>
