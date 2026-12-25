<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { Activity, Archive, ArrowLeft, CheckCircle2, Cpu, GitBranch, KeyRound, Loader2, Plus, ShieldCheck, Star, Trash2, XCircle, Zap } from 'lucide-vue-next'
import { api, ApiClientError } from '../lib/api'
import { useAuthStore } from '../stores/auth'
import TokensPanel from '../components/settings/TokensPanel.vue'
import BackupsPanel from '../components/settings/BackupsPanel.vue'
import SecurityPanel from '../components/settings/SecurityPanel.vue'
import AppearanceUsagePanel from '../components/settings/AppearanceUsagePanel.vue'
import GitSyncPanel from '../components/settings/GitSyncPanel.vue'
import { confirmDialog } from '../components/ui/dialog'

type ModelType = 'chat' | 'embedding' | 'rerank' | 'vlm'

type PublicModel = {
  id: string
  name: string
  model_type: ModelType
  provider: string
  base_url: string
  model_identifier: string
  has_api_key: boolean
  embedding_dim: number | null
  dim_warning?: string
  is_local: boolean
  is_default: boolean
}

type ModelPreset = {
  id: string
  label: string
  provider: string
  base_url: string
  is_local: boolean
  default_chat: string
  default_embed: string
  default_embed_dim?: number
  default_rerank?: string
}

type TestResult = {
  ok: boolean
  latency_ms: number
  detected_dim?: number
  dim_warning?: string
  message?: string
}

const auth = useAuthStore()
const section = ref<'models' | 'tokens' | 'backups' | 'security' | 'gitsync' | 'usage'>('models')
const activeType = ref<ModelType>('chat')
const models = ref<PublicModel[]>([])
const presets = ref<ModelPreset[]>([])
const loading = ref(false)
const error = ref('')
const notice = ref('')

const editingId = ref<string | null>(null)
const formOpen = ref(false)
const saving = ref(false)
const formName = ref('')
const formProvider = ref('ollama')
const formBaseURL = ref('http://127.0.0.1:11434')
const formIdentifier = ref('')
const formAPIKey = ref('')
const formEmbedDim = ref<number | undefined>(undefined)
const formIsLocal = ref(true)
const formIsDefault = ref(true)

const testingId = ref<string | null>(null)
const testResults = ref<Record<string, TestResult>>({})

const tabs: { id: ModelType; label: string; desc: string }[] = [
  { id: 'chat', label: 'Chat 对话模型', desc: '用于流式问答与写作辅助' },
  { id: 'embedding', label: 'Embedding 向量模型', desc: '用于文档 AST 分块向量化与语义检索' },
  { id: 'rerank', label: 'Rerank 重排模型', desc: '可选，用于混合检索精排提升准确率' },
  { id: 'vlm', label: 'VLM 视觉模型', desc: '可选，用于截图 OCR 与白板架构识别' },
]

const filteredModels = computed(() => models.value.filter((item) => item.model_type === activeType.value))

async function loadAll() {
  loading.value = true
  error.value = ''
  try {
    const [m, p] = await Promise.all([
      api<PublicModel[]>('/api/v1/models'),
      api<ModelPreset[]>('/api/v1/models/presets'),
    ])
    models.value = m
    presets.value = p
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '加载模型配置失败'
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editingId.value = null
  formOpen.value = true
  formName.value = ''
  formProvider.value = 'ollama'
  formBaseURL.value = 'http://127.0.0.1:11434'
  formIdentifier.value = activeType.value === 'embedding' ? 'bge-m3' : activeType.value === 'rerank' ? 'bge-reranker-v2-m3' : 'qwen2.5-coder:7b'
  formAPIKey.value = ''
  formEmbedDim.value = activeType.value === 'embedding' ? 1024 : undefined
  formIsLocal.value = true
  formIsDefault.value = filteredModels.value.length === 0
  error.value = ''
  notice.value = ''
}

function openEdit(item: PublicModel) {
  editingId.value = item.id
  formOpen.value = true
  formName.value = item.name
  formProvider.value = item.provider
  formBaseURL.value = item.base_url
  formIdentifier.value = item.model_identifier
  formAPIKey.value = ''
  formEmbedDim.value = item.embedding_dim ?? undefined
  formIsLocal.value = item.is_local
  formIsDefault.value = item.is_default
  error.value = ''
  notice.value = ''
}

function applyPreset(preset: ModelPreset) {
  formProvider.value = preset.provider
  formBaseURL.value = preset.base_url
  formIsLocal.value = preset.is_local
  if (activeType.value === 'chat' && preset.default_chat) {
    formIdentifier.value = preset.default_chat
    if (!formName.value) formName.value = `${preset.label} Chat`
  } else if (activeType.value === 'embedding' && preset.default_embed) {
    formIdentifier.value = preset.default_embed
    formEmbedDim.value = preset.default_embed_dim
    if (!formName.value) formName.value = `${preset.label} Embedding`
  } else if (activeType.value === 'rerank' && preset.default_rerank) {
    formIdentifier.value = preset.default_rerank
    if (!formName.value) formName.value = `${preset.label} Rerank`
  }
}

async function submitForm() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const basePayload: Record<string, unknown> = {
      name: formName.value.trim(),
      model_type: activeType.value,
      provider: formProvider.value.trim(),
      base_url: formBaseURL.value.trim(),
      model_identifier: formIdentifier.value.trim(),
      is_local: formIsLocal.value,
      is_default: formIsDefault.value,
    }
    if (activeType.value === 'embedding' && formEmbedDim.value) {
      basePayload.embedding_dim = Number(formEmbedDim.value)
    }
    if (editingId.value) {
      if (formAPIKey.value.trim()) {
        basePayload.api_key = formAPIKey.value.trim()
      }
      await api(`/api/v1/models/${editingId.value}`, {
        method: 'PATCH',
        body: JSON.stringify(basePayload),
      })
      notice.value = '模型配置已更新'
    } else {
      basePayload.api_key = formAPIKey.value.trim()
      await api('/api/v1/models', {
        method: 'POST',
        body: JSON.stringify(basePayload),
      })
      notice.value = '模型配置已创建'
    }
    formOpen.value = false
    await loadAll()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '保存模型配置失败'
  } finally {
    saving.value = false
  }
}

async function setDefault(item: PublicModel) {
  error.value = ''
  try {
    await api(`/api/v1/models/${item.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ is_default: true }),
    })
    await loadAll()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '设置默认模型失败'
  }
}

async function removeModel(item: PublicModel) {
  const confirmed = await confirmDialog({
    title: '删除模型配置',
    message: `确认删除模型「${item.name}」？`,
    confirmText: '确认删除',
    tone: 'danger',
  })
  if (!confirmed) return
  error.value = ''
  try {
    await api(`/api/v1/models/${item.id}`, { method: 'DELETE' })
    await loadAll()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '删除模型失败'
  }
}

async function testModel(item: PublicModel) {
  testingId.value = item.id
  error.value = ''
  try {
    const res = await api<TestResult>(`/api/v1/models/${item.id}/test`, { method: 'POST' })
    testResults.value = { ...testResults.value, [item.id]: res }
    if (res.detected_dim && !item.embedding_dim) {
      await loadAll()
    }
  } catch (err) {
    testResults.value = {
      ...testResults.value,
      [item.id]: { ok: false, latency_ms: 0, message: err instanceof ApiClientError ? err.message : '探活失败' },
    }
  } finally {
    testingId.value = null
  }
}

onMounted(() => void loadAll())
</script>

<template>
  <div class="settings-page">
    <header class="settings-top">
      <RouterLink class="back" to="/app">
        <ArrowLeft :size="16" />
        返回工作台
      </RouterLink>
      <strong>系统设置</strong>
    </header>

    <div class="settings-layout">
      <aside class="settings-nav">
        <p class="nav-group">AI 与接入</p>
        <button type="button" class="nav-item" :class="{ active: section === 'models' }" @click="section = 'models'">
          <Cpu :size="15" />
          模型管理
        </button>
        <button type="button" class="nav-item" :class="{ active: section === 'tokens' }" @click="section = 'tokens'">
          <KeyRound :size="15" />
          PAT 与 MCP
        </button>
        <p class="nav-group">数据与治理</p>
        <button type="button" class="nav-item" :class="{ active: section === 'backups' }" @click="section = 'backups'">
          <Archive :size="15" />
          系统备份与恢复
        </button>
        <button type="button" class="nav-item" :class="{ active: section === 'security' }" @click="section = 'security'">
          <ShieldCheck :size="15" />
          安全与保鲜
        </button>
        <button type="button" class="nav-item" :class="{ active: section === 'gitsync' }" @click="section = 'gitsync'">
          <GitBranch :size="15" />
          Git 自动同步
        </button>
        <p class="nav-group">偏好与统计</p>
        <button type="button" class="nav-item" :class="{ active: section === 'usage' }" @click="section = 'usage'">
          <Activity :size="15" />
          用量与外观
        </button>
      </aside>

      <main class="settings-main">
        <TokensPanel v-if="section === 'tokens'" />
        <BackupsPanel v-else-if="section === 'backups'" />
        <SecurityPanel v-else-if="section === 'security'" />
        <GitSyncPanel v-else-if="section === 'gitsync'" />
        <AppearanceUsagePanel v-else-if="section === 'usage'" />
        <template v-else>
        <div class="head-row">
          <div>
            <h1>模型管理</h1>
            <p class="muted">解耦配置 Chat / Embedding / Rerank，兼容 OpenAI 协议与本地 Ollama / LM Studio / vLLM。API Key 使用 AES-256-GCM 加密存储且永不回显明文。</p>
          </div>
          <button v-if="auth.isAdmin" type="button" class="primary" @click="openCreate">
            <Plus :size="15" />
            新增模型
          </button>
        </div>

        <p v-if="!auth.isAdmin" class="info-banner">当前为只读视图，仅管理员可新增、编辑、删除或探活模型。</p>
        <p v-if="error" class="err-banner">{{ error }}</p>
        <p v-if="notice" class="ok-banner">{{ notice }}</p>

        <div class="type-tabs">
          <button
            v-for="tab in tabs"
            :key="tab.id"
            type="button"
            :class="{ active: activeType === tab.id }"
            @click="activeType = tab.id; formOpen = false"
          >
            <strong>{{ tab.label }}</strong>
            <span>{{ tab.desc }}</span>
          </button>
        </div>

        <section v-if="formOpen && auth.isAdmin" class="form-card">
          <h3>{{ editingId ? '编辑模型' : '新增模型' }}</h3>
          <div class="presets">
            <span class="muted">快速预设：</span>
            <button v-for="p in presets" :key="p.id" type="button" class="chip" @click="applyPreset(p)">
              {{ p.label }}
            </button>
          </div>
          <form class="grid-form" @submit.prevent="submitForm">
            <label>显示名称<input v-model="formName" required placeholder="例如：本地 Ollama bge-m3" /></label>
            <label>提供方标识<input v-model="formProvider" required placeholder="ollama / openai / deepseek" /></label>
            <label class="full">Base URL<input v-model="formBaseURL" required placeholder="http://127.0.0.1:11434 或 https://api.openai.com/v1" /></label>
            <label>模型标识<input v-model="formIdentifier" required placeholder="bge-m3 / qwen2.5-coder:7b" /></label>
            <label v-if="activeType === 'embedding'">向量维度（可选，探活自动检测）<input v-model.number="formEmbedDim" type="number" min="1" placeholder="768 / 1024 / 1536" /></label>
            <label class="full">
              API Key {{ editingId ? '（留空保留原密钥）' : '（本地 Ollama 可留空）' }}
              <input v-model="formAPIKey" type="password" autocomplete="new-password" placeholder="sk-..." />
            </label>
            <label class="checkbox"><input v-model="formIsLocal" type="checkbox" /> 本地/内网私有模型（如 Ollama / vLLM）</label>
            <label class="checkbox"><input v-model="formIsDefault" type="checkbox" /> 设为当前类型默认模型</label>
            <div class="form-actions full">
              <button type="button" class="ghost" @click="formOpen = false">取消</button>
              <button type="submit" class="primary" :disabled="saving">{{ saving ? '保存中…' : '保存配置' }}</button>
            </div>
          </form>
        </section>

        <div v-if="loading" class="muted">加载中…</div>
        <div v-else-if="!filteredModels.length" class="empty-card">
          暂无 {{ activeType }} 模型配置。点击右上角「新增模型」并选择预设模板快速接入。
        </div>
        <div v-else class="model-list">
          <article v-for="item in filteredModels" :key="item.id" class="model-card">
            <div class="card-head">
              <div>
                <strong>{{ item.name }}</strong>
                <span v-if="item.is_default" class="pill pill-default">默认</span>
                <span class="pill">{{ item.is_local ? '本地' : '云端' }}</span>
                <span class="pill">{{ item.provider }}</span>
              </div>
              <div v-if="auth.isAdmin" class="card-actions">
                <button type="button" class="ghost" :disabled="testingId === item.id" @click="testModel(item)">
                  <Loader2 v-if="testingId === item.id" :size="14" class="spin" />
                  <Zap v-else :size="14" />
                  测试连通
                </button>
                <button v-if="!item.is_default" type="button" class="ghost" @click="setDefault(item)">
                  <Star :size="14" />
                  设为默认
                </button>
                <button type="button" class="ghost" @click="openEdit(item)">编辑</button>
                <button type="button" class="ghost danger" @click="removeModel(item)">
                  <Trash2 :size="14" />
                </button>
              </div>
            </div>
            <p class="meta-line">
              <code>{{ item.model_identifier }}</code> · <span>{{ item.base_url }}</span> ·
              <span>{{ item.has_api_key ? '已存 API Key' : '无 API Key' }}</span>
              <span v-if="item.embedding_dim"> · 维度 {{ item.embedding_dim }}</span>
            </p>
            <p v-if="item.dim_warning" class="warn-line">{{ item.dim_warning }}</p>
            <div v-if="testResults[item.id]" class="probe-line" :class="testResults[item.id].ok ? 'ok' : 'fail'">
              <CheckCircle2 v-if="testResults[item.id].ok" :size="15" />
              <XCircle v-else :size="15" />
              <span v-if="testResults[item.id].ok">
                探活成功 · 延迟 {{ testResults[item.id].latency_ms }} ms
                <template v-if="testResults[item.id].detected_dim"> · 实测维度 {{ testResults[item.id].detected_dim }}</template>
              </span>
              <span v-else>{{ testResults[item.id].message || '探活失败' }}</span>
              <span v-if="testResults[item.id].dim_warning" class="warn-inline">{{ testResults[item.id].dim_warning }}</span>
            </div>
          </article>
        </div>
        </template>
      </main>
    </div>
  </div>
</template>

<style scoped>
.settings-page { min-height: 100vh; background: var(--bg-canvas); color: var(--text-primary); display: grid; grid-template-rows: 52px 1fr; }
.settings-top { display: flex; align-items: center; gap: 16px; padding: 0 20px; background: var(--bg-surface); border-bottom: 1px solid var(--border-subtle); }
.back { display: inline-flex; align-items: center; gap: 6px; color: var(--accent-primary); text-decoration: none; font-size: 13px; }
.settings-layout { display: grid; grid-template-columns: 220px minmax(0, 1fr); }
.settings-nav { background: var(--bg-surface); border-right: 1px solid var(--border-subtle); padding: 16px; display: grid; align-content: start; gap: 6px; }
.nav-group { margin: 10px 4px 2px; font-size: 11px; color: var(--text-muted); letter-spacing: 0.04em; text-transform: uppercase; }
.nav-group:first-child { margin-top: 0; }
.nav-item { display: flex; align-items: center; gap: 8px; border: 1px solid transparent; border-radius: 8px; padding: 8px 10px; background: transparent; color: var(--text-primary); cursor: pointer; font-size: 13px; text-align: left; }
.nav-item.active { background: color-mix(in srgb, var(--accent-primary) 16%, transparent); border-color: color-mix(in srgb, var(--accent-primary) 40%, transparent); }
.nav-hint { color: var(--text-muted); font-size: 12px; margin: 8px 0 0; line-height: 1.5; }
.settings-main { padding: 24px 32px; max-width: 980px; display: grid; align-content: start; gap: 16px; }
.head-row { display: flex; justify-content: space-between; gap: 16px; align-items: flex-start; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
.type-tabs { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; }
.type-tabs button { display: grid; gap: 4px; text-align: left; border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 10px; padding: 12px; cursor: pointer; }
.type-tabs button span { color: var(--text-muted); font-size: 12px; }
.type-tabs button.active { border-color: var(--accent-primary); background: color-mix(in srgb, var(--accent-primary) 10%, var(--bg-surface)); }
.form-card, .model-card, .empty-card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; }
.form-card h3 { margin: 0 0 10px; }
.presets { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; margin-bottom: 12px; }
.chip { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 999px; padding: 4px 10px; font-size: 12px; cursor: pointer; }
.chip:hover { border-color: var(--accent-primary); }
.grid-form { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.grid-form label { display: grid; gap: 5px; font-size: 12px; color: var(--text-muted); }
.grid-form label.full, .form-actions.full { grid-column: 1 / -1; }
.grid-form label.checkbox { display: flex; align-items: center; gap: 8px; color: var(--text-primary); }
.grid-form input[type='text'], .grid-form input[type='password'], .grid-form input[type='number'], .grid-form input:not([type]) { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; font-size: 13px; }
.form-actions { display: flex; justify-content: flex-end; gap: 8px; }
.model-list { display: grid; gap: 10px; }
.card-head { display: flex; justify-content: space-between; gap: 12px; align-items: center; flex-wrap: wrap; }
.card-actions { display: flex; gap: 6px; align-items: center; }
.pill { margin-left: 6px; font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-muted); }
.pill-default { background: color-mix(in srgb, var(--accent-success) 20%, transparent); color: var(--accent-success); }
.meta-line { margin: 8px 0 0; font-size: 12px; color: var(--text-muted); word-break: break-all; }
.meta-line code { color: var(--text-primary); background: var(--bg-canvas); padding: 1px 6px; border-radius: 4px; }
.warn-line { margin: 8px 0 0; color: var(--accent-warning); font-size: 12px; background: color-mix(in srgb, var(--accent-warning) 12%, transparent); border: 1px solid color-mix(in srgb, var(--accent-warning) 35%, transparent); border-radius: 6px; padding: 6px 8px; }
.probe-line { margin-top: 10px; display: flex; flex-wrap: wrap; align-items: center; gap: 6px; font-size: 12px; border-radius: 8px; padding: 6px 10px; }
.probe-line.ok { background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); }
.probe-line.fail { background: color-mix(in srgb, #f87171 14%, transparent); color: #f87171; }
.warn-inline { color: var(--accent-warning); margin-left: 4px; }
.info-banner, .err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.info-banner { background: var(--bg-elevated); color: var(--text-muted); border: 1px solid var(--border-subtle); }
.err-banner { background: color-mix(in srgb, #f87171 14%, transparent); color: #f87171; border: 1px solid #f87171; }
.ok-banner { background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); border: 1px solid var(--accent-success); }
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost.danger { color: #f87171; }
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
@media (max-width: 900px) {
  .settings-layout { grid-template-columns: 1fr; }
  .settings-nav { border-right: 0; border-bottom: 1px solid var(--border-subtle); }
  .type-tabs, .grid-form { grid-template-columns: 1fr; }
  .settings-main { padding: 16px; }
}
</style>
