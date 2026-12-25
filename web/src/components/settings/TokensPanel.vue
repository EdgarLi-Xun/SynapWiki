<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Copy, KeyRound, Plus, Trash2 } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useSpaceStore } from '../../stores/space'
import { confirmDialog } from '../ui/dialog'

type TokenView = {
  id: string
  name: string
  token_prefix: string
  scopes: string[]
  allowed_spaces: string[]
  last_used_at: string | null
  expires_at: string | null
  created_at: string
}

type CreatedToken = TokenView & { token: string }

const spaces = useSpaceStore()
const items = ref<TokenView[]>([])
const loading = ref(false)
const err = ref('')
const notice = ref('')
const createdPlaintext = ref('')

const formOpen = ref(false)
const name = ref('')
const scopes = ref<string[]>(['read', 'mcp'])
const selectedSpaces = ref<string[]>([])
const expiresInDays = ref<number | undefined>(90)
const saving = ref(false)

const allSpaces = computed(() => [...spaces.personal, ...spaces.team])
const mcpConfigSnippet = computed(() =>
  JSON.stringify(
    {
      mcpServers: {
        synapwiki: {
          url: `${window.location.origin}/mcp`,
          headers: {
            Authorization: `Bearer ${createdPlaintext.value || 'sw_pat_xxxxxxxx'}`,
          },
        },
      },
    },
    null,
    2,
  ),
)

async function load() {
  loading.value = true
  err.value = ''
  try {
    const [list] = await Promise.all([api<TokenView[]>('/api/v1/tokens'), spaces.load()])
    items.value = list
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载访问令牌失败'
  } finally {
    loading.value = false
  }
}

function toggleScope(s: string) {
  if (scopes.value.includes(s)) scopes.value = scopes.value.filter((x) => x !== s)
  else scopes.value = [...scopes.value, s]
}

function toggleSpace(id: string) {
  if (selectedSpaces.value.includes(id)) selectedSpaces.value = selectedSpaces.value.filter((x) => x !== id)
  else selectedSpaces.value = [...selectedSpaces.value, id]
}

async function createToken() {
  saving.value = true
  err.value = ''
  notice.value = ''
  createdPlaintext.value = ''
  try {
    const res = await api<CreatedToken>('/api/v1/tokens', {
      method: 'POST',
      body: JSON.stringify({
        name: name.value.trim(),
        scopes: scopes.value,
        allowed_spaces: selectedSpaces.value,
        expires_in_days: expiresInDays.value || null,
      }),
    })
    createdPlaintext.value = res.token
    name.value = ''
    selectedSpaces.value = []
    formOpen.value = false
    notice.value = '令牌已创建，请立即复制保存完整明文（关闭后将不再显示）。'
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '创建访问令牌失败'
  } finally {
    saving.value = false
  }
}

async function revoke(item: TokenView) {
  const confirmed = await confirmDialog({
    title: '吊销访问令牌',
    message: `确认吊销令牌「${item.name}」？`,
    detail: '吊销后关联 MCP 客户端将立即失效。',
    confirmText: '确认吊销',
    tone: 'danger',
  })
  if (!confirmed) return
  err.value = ''
  try {
    await api(`/api/v1/tokens/${item.id}`, { method: 'DELETE' })
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '吊销失败'
  }
}

function copy(text: string) {
  void navigator.clipboard?.writeText(text).then(() => {
    notice.value = '已复制到剪贴板'
  })
}

onMounted(() => void load())
</script>

<template>
  <div class="panel">
    <div class="head-row">
      <div>
        <h1>PAT 访问令牌</h1>
        <p class="muted">用于 Cursor、Claude Code 等客户端接入 Streamable HTTP <code>/mcp</code> 服务。库内仅存 SHA-256 哈希，明文仅创建时展示一次。</p>
      </div>
      <button type="button" class="primary" @click="formOpen = !formOpen">
        <Plus :size="15" />
        新建令牌
      </button>
    </div>

    <p v-if="err" class="err-banner">{{ err }}</p>
    <p v-if="notice" class="ok-banner">{{ notice }}</p>

    <section v-if="createdPlaintext" class="secret-box">
      <strong>请立即保存此令牌明文（仅显示一次）：</strong>
      <div class="secret-line">
        <code>{{ createdPlaintext }}</code>
        <button type="button" class="ghost" @click="copy(createdPlaintext)">
          <Copy :size="14" />
          复制
        </button>
      </div>
    </section>

    <section v-if="formOpen" class="card">
      <form class="form" @submit.prevent="createToken">
        <label>令牌名称<input v-model="name" required maxlength="80" placeholder="例如：Cursor 本机研发" /></label>
        <div class="field">
          <span>权限范围（Scopes）</span>
          <div class="checks">
            <label v-for="s in ['read', 'mcp', 'write', 'inbox', 'checkin']" :key="s" class="chk">
              <input type="checkbox" :checked="scopes.includes(s)" @change="toggleScope(s)" />
              {{ s }}
            </label>
          </div>
          <small class="muted">MCP 服务暴露 6 个工具：只读工具（<code>kb_search</code> / <code>kb_read_document</code> / <code>kb_ask</code>，需 <code>read</code> 或 <code>mcp</code>）与写模式工具（<code>kb_create_doc</code> 需 <code>write</code>、<code>kb_inbox_add</code> 需 <code>inbox</code>、<code>kb_checkin</code> 需 <code>checkin</code>）。</small>
        </div>
        <div class="field">
          <span>限定空间（留空表示继承账号全部可访问空间）</span>
          <div class="checks">
            <label v-for="sp in allSpaces" :key="sp.id" class="chk">
              <input type="checkbox" :checked="selectedSpaces.includes(sp.id)" @change="toggleSpace(sp.id)" />
              {{ sp.name }}（{{ sp.space_type === 'personal' ? '个人' : '团队' }}）
            </label>
          </div>
        </div>
        <label>有效天数（留空表示永不过期）<input v-model.number="expiresInDays" type="number" min="1" max="3650" /></label>
        <div class="actions">
          <button type="button" class="ghost" @click="formOpen = false">取消</button>
          <button type="submit" class="primary" :disabled="saving">{{ saving ? '生成中…' : '生成令牌' }}</button>
        </div>
      </form>
    </section>

    <div v-if="loading" class="muted">加载中…</div>
    <div v-else-if="!items.length" class="card muted">暂无访问令牌。</div>
    <div v-else class="list">
      <article v-for="item in items" :key="item.id" class="card row">
        <div>
          <div class="title-line">
            <KeyRound :size="14" />
            <strong>{{ item.name }}</strong>
            <code>{{ item.token_prefix }}…</code>
          </div>
          <p class="meta">
            Scopes: {{ item.scopes.join(', ') }} ·
            空间: {{ item.allowed_spaces.length ? `${item.allowed_spaces.length} 个限定空间` : '全部可访问空间' }} ·
            最近使用: {{ item.last_used_at ? new Date(item.last_used_at).toLocaleString() : '未使用' }}
            <template v-if="item.expires_at"> · 过期: {{ new Date(item.expires_at).toLocaleDateString() }}</template>
          </p>
        </div>
        <button type="button" class="ghost danger" @click="revoke(item)">
          <Trash2 :size="14" />
          吊销
        </button>
      </article>
    </div>

    <section class="card">
      <div class="snippet-head">
        <strong>Cursor / Claude Code MCP 配置示例</strong>
        <button type="button" class="ghost" @click="copy(mcpConfigSnippet)">
          <Copy :size="14" />
          复制 JSON
        </button>
      </div>
      <pre>{{ mcpConfigSnippet }}</pre>
    </section>
  </div>
</template>

<style scoped>
.panel { display: grid; gap: 16px; }
.head-row, .snippet-head, .secret-line { display: flex; justify-content: space-between; gap: 12px; align-items: center; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
.card, .secret-box { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; display: grid; gap: 10px; }
.secret-box { border-color: var(--accent-warning); background: color-mix(in srgb, var(--accent-warning) 10%, var(--bg-surface)); }
.secret-line code { flex: 1; background: var(--bg-canvas); padding: 8px 10px; border-radius: 8px; word-break: break-all; }
.form { display: grid; gap: 12px; }
.form label, .field { display: grid; gap: 5px; font-size: 12px; color: var(--text-muted); }
.checks { display: flex; flex-wrap: wrap; gap: 10px; color: var(--text-primary); font-size: 13px; }
.chk { display: inline-flex; align-items: center; gap: 6px; color: var(--text-primary); }
input[type='text'], input[type='number'], input:not([type]) { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; font-size: 13px; }
.actions { display: flex; justify-content: flex-end; gap: 8px; }
.list { display: grid; gap: 10px; }
.row { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
.title-line { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.title-line code { font-size: 12px; background: var(--bg-canvas); padding: 2px 6px; border-radius: 4px; }
.meta { margin: 6px 0 0; font-size: 12px; color: var(--text-muted); }
pre { margin: 0; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 12px; overflow: auto; font-size: 12px; }
.err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.err-banner { background: color-mix(in srgb, #f87171 14%, transparent); color: #f87171; border: 1px solid #f87171; }
.ok-banner { background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); border: 1px solid var(--accent-success); }
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost.danger { color: #f87171; }
</style>