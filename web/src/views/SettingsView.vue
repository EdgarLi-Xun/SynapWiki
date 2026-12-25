<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { Activity, Archive, ArrowLeft, CheckCircle2, Cpu, GitBranch, KeyRound, Loader2, Plus, ScrollText, ShieldCheck, Star, Trash2, User, UserCog, Users, XCircle, Zap } from 'lucide-vue-next'
import { api, ApiClientError } from '../lib/api'
import { useAuthStore } from '../stores/auth'
import TokensPanel from '../components/settings/TokensPanel.vue'
import BackupsPanel from '../components/settings/BackupsPanel.vue'
import SecurityPanel from '../components/settings/SecurityPanel.vue'
import AppearanceUsagePanel from '../components/settings/AppearanceUsagePanel.vue'
import GitSyncPanel from '../components/settings/GitSyncPanel.vue'
import TeamsPanel from '../components/settings/TeamsPanel.vue'
import UsersPanel from '../components/settings/UsersPanel.vue'
import ProfilePanel from '../components/settings/ProfilePanel.vue'
import AuditLogsPanel from '../components/settings/AuditLogsPanel.vue'
import ModelConfigForm, { type ModelFormInitial, type ModelPreset, type ModelType } from '../components/settings/ModelConfigForm.vue'
import { confirmDialog } from '../components/ui/dialog'

type PublicModel = {
  id: string
  name: string
  model_types: ModelType[]
  default_for: ModelType[]
  model_type?: ModelType
  provider: string
  base_url: string
  model_identifier: string
  has_api_key: boolean
  embedding_dim: number | null
  dim_warning?: string
  is_local: boolean
  is_default?: boolean
  extra_config?: Record<string, unknown> | null
}

type ProtocolTestResult = {
  ok: boolean
  latency_ms: number
  detected_dim?: number
  dim_warning?: string
  message?: string
}

type TestResult = ProtocolTestResult & {
  results?: Partial<Record<ModelType, ProtocolTestResult>>
}

const validSections = ['models', 'tokens', 'teams', 'users', 'backups', 'security', 'audit', 'gitsync', 'profile', 'usage'] as const
type SettingsSection = (typeof validSections)[number]

function parseSection(raw: unknown): SettingsSection {
  return typeof raw === 'string' && (validSections as readonly string[]).includes(raw)
    ? (raw as SettingsSection)
    : 'models'
}

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const section = ref<SettingsSection>(parseSection(route.query.section))

function selectSection(next: SettingsSection) {
  section.value = next
  if (route.query.section !== next) {
    void router.replace({ query: { ...route.query, section: next } })
  }
}

watch(
  () => route.query.section,
  (val) => {
    section.value = parseSection(val)
  },
)
const filterType = ref<'all' | ModelType>('all')
const models = ref<PublicModel[]>([])
const presets = ref<ModelPreset[]>([])
const loading = ref(false)
const error = ref('')
const notice = ref('')

const createOpen = ref(false)
const createInitial = ref<ModelFormInitial>({ model_types: ['chat'], default_for: ['chat'] })
const editingId = ref<string | null>(null)
const editingInitial = ref<ModelFormInitial>({ model_types: ['chat'], default_for: [] })
const saving = ref(false)
const togglingDefaultKey = ref<string | null>(null)

const testingId = ref<string | null>(null)
const testResults = ref<Record<string, TestResult>>({})

const typeMeta: { id: ModelType; label: string; short: string; desc: string }[] = [
  { id: 'chat', label: 'Chat 对话', short: 'Chat', desc: '流式问答与写作辅助' },
  { id: 'embedding', label: 'Embedding 向量', short: 'Embedding', desc: '文档分块向量化检索' },
  { id: 'rerank', label: 'Rerank 重排', short: 'Rerank', desc: '可选，混合检索精排' },
  { id: 'vlm', label: 'VLM 视觉', short: 'VLM', desc: '可选，截图 OCR 与架构识别' },
]

const typeOrder: ModelType[] = ['chat', 'embedding', 'rerank', 'vlm']
const typeLabelMap: Record<ModelType, string> = {
  chat: 'Chat',
  embedding: 'Embedding',
  rerank: 'Rerank',
  vlm: 'VLM',
}

function modelTypesOf(item: PublicModel): ModelType[] {
  if (Array.isArray(item.model_types) && item.model_types.length > 0) {
    return typeOrder.filter((t) => item.model_types.includes(t))
  }
  return item.model_type ? [item.model_type] : []
}

function defaultForOf(item: PublicModel): ModelType[] {
  if (Array.isArray(item.default_for)) {
    return typeOrder.filter((t) => item.default_for.includes(t))
  }
  return item.is_default && item.model_type ? [item.model_type] : []
}

function isDefaultFor(item: PublicModel, modelType: ModelType): boolean {
  return defaultForOf(item).includes(modelType)
}

function countByType(modelType: ModelType): number {
  return models.value.filter((item) => modelTypesOf(item).includes(modelType)).length
}

const slotSummaries = computed(() =>
  typeMeta.map((meta) => {
    const candidates = models.value.filter((m) => modelTypesOf(m).includes(meta.id))
    const explicit = candidates.find((m) => isDefaultFor(m, meta.id)) ?? null
    const active = explicit ?? candidates[0] ?? null
    return {
      ...meta,
      count: candidates.length,
      active,
      isExplicitDefault: Boolean(explicit),
    }
  }),
)

const filteredModels = computed(() => {
  const list =
    filterType.value === 'all'
      ? [...models.value]
      : models.value.filter((item) => modelTypesOf(item).includes(filterType.value as ModelType))

  return list.sort((a, b) => {
    if (filterType.value === 'all') {
      return Number(defaultForOf(b).length > 0) - Number(defaultForOf(a).length > 0)
    }
    const target = filterType.value
    return Number(isDefaultFor(b, target)) - Number(isDefaultFor(a, target))
  })
})

function probeEntries(item: PublicModel): { type: ModelType; result: ProtocolTestResult }[] {
  const res = testResults.value[item.id]
  if (!res) return []
  if (res.results && Object.keys(res.results).length > 0) {
    return typeOrder
      .filter((t) => res.results?.[t])
      .map((t) => ({ type: t, result: res.results![t]! }))
  }
  const fallbackType = modelTypesOf(item)[0] ?? 'chat'
  return [{ type: fallbackType, result: res }]
}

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

function toggleFilter(target: 'all' | ModelType) {
  filterType.value = filterType.value === target && target !== 'all' ? 'all' : target
}

function openCreate() {
  editingId.value = null
  const initType: ModelType = filterType.value === 'all' ? 'chat' : filterType.value
  const hasAny = countByType(initType) > 0
  createInitial.value = {
    name: '',
    model_types: [initType],
    default_for: hasAny ? [] : [initType],
    provider: 'ollama',
    base_url: 'http://127.0.0.1:11434',
    is_local: true,
  }
  createOpen.value = true
  error.value = ''
  notice.value = ''
}

function toggleEdit(item: PublicModel) {
  error.value = ''
  notice.value = ''
  if (editingId.value === item.id) {
    editingId.value = null
    return
  }
  createOpen.value = false
  editingInitial.value = {
    name: item.name,
    model_types: modelTypesOf(item),
    default_for: defaultForOf(item),
    provider: item.provider,
    base_url: item.base_url,
    model_identifier: item.model_identifier,
    embedding_dim: item.embedding_dim,
    is_local: item.is_local,
    extra_config: item.extra_config ?? {},
  }
  editingId.value = item.id
}

async function submitCreate(payload: Record<string, unknown>) {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    await api('/api/v1/models', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    createOpen.value = false
    notice.value = '模型配置已创建'
    await loadAll()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '保存模型配置失败'
  } finally {
    saving.value = false
  }
}

async function submitEdit(item: PublicModel, payload: Record<string, unknown>) {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    await api(`/api/v1/models/${item.id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    })
    editingId.value = null
    notice.value = '模型配置已更新'
    await loadAll()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '保存模型配置失败'
  } finally {
    saving.value = false
  }
}

async function toggleDefaultRole(item: PublicModel, modelType: ModelType) {
  if (!auth.isAdmin) return
  const key = `${item.id}:${modelType}`
  togglingDefaultKey.value = key
  error.value = ''
  notice.value = ''
  try {
    const nextState = !isDefaultFor(item, modelType)
    await api(`/api/v1/models/${item.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ default_type: modelType, is_default: nextState }),
    })
    notice.value = nextState
      ? `已将「${item.name}」设为 ${typeLabelMap[modelType]} 默认模型`
      : `已取消「${item.name}」的 ${typeLabelMap[modelType]} 默认标记`
    await loadAll()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '切换默认模型失败'
  } finally {
    togglingDefaultKey.value = null
  }
}

async function removeModel(item: PublicModel) {
  const types = modelTypesOf(item)
  const typeText = types.map((t) => typeLabelMap[t]).join(' / ')
  const confirmed = await confirmDialog({
    title: '删除模型配置',
    message:
      types.length > 1
        ? `确认删除模型「${item.name}」？该配置同时用于 ${typeText}，删除后将从所有关联类型移除。`
        : `确认删除模型「${item.name}」？`,
    confirmText: '确认删除',
    tone: 'danger',
  })
  if (!confirmed) return
  error.value = ''
  notice.value = ''
  try {
    await api(`/api/v1/models/${item.id}`, { method: 'DELETE' })
    if (editingId.value === item.id) editingId.value = null
    await loadAll()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '删除模型失败'
  }
}

async function testModel(item: PublicModel) {
  testingId.value = item.id
  error.value = ''
  try {
    // 不传 model_type，后端将逐项探测该模型已启用的全部协议并返回明细。
    const res = await api<TestResult>(`/api/v1/models/${item.id}/test`, { method: 'POST' })
    testResults.value = { ...testResults.value, [item.id]: res }
    if ((res.detected_dim || res.results?.embedding?.detected_dim) && !item.embedding_dim) {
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
      <span v-if="auth.appVersionLabel" class="settings-version">{{ auth.appVersionLabel }}</span>
    </header>

    <div class="settings-layout">
      <aside class="settings-nav">
        <p class="nav-group">AI 与接入</p>
        <button type="button" class="nav-item" :class="{ active: section === 'models' }" @click="selectSection('models')">
          <Cpu :size="15" />
          模型管理
        </button>
        <button type="button" class="nav-item" :class="{ active: section === 'tokens' }" @click="selectSection('tokens')">
          <KeyRound :size="15" />
          PAT 与 MCP
        </button>
        <p class="nav-group">空间与权限</p>
        <button type="button" class="nav-item" :class="{ active: section === 'teams' }" @click="selectSection('teams')">
          <Users :size="15" />
          团队与空间
        </button>
        <button v-if="auth.isAdmin" type="button" class="nav-item" :class="{ active: section === 'users' }" @click="selectSection('users')">
          <UserCog :size="15" />
          用户与邀请
        </button>
        <p class="nav-group">数据与治理</p>
        <button type="button" class="nav-item" :class="{ active: section === 'backups' }" @click="selectSection('backups')">
          <Archive :size="15" />
          系统备份与恢复
        </button>
        <button type="button" class="nav-item" :class="{ active: section === 'security' }" @click="selectSection('security')">
          <ShieldCheck :size="15" />
          安全与保鲜
        </button>
        <button v-if="auth.isAdmin" type="button" class="nav-item" :class="{ active: section === 'audit' }" @click="selectSection('audit')">
          <ScrollText :size="15" />
          操作日志
        </button>
        <button type="button" class="nav-item" :class="{ active: section === 'gitsync' }" @click="selectSection('gitsync')">
          <GitBranch :size="15" />
          Git 自动同步
        </button>
        <p class="nav-group">偏好与统计</p>
        <button type="button" class="nav-item" :class="{ active: section === 'profile' }" @click="selectSection('profile')">
          <User :size="15" />
          个人资料
        </button>
        <button type="button" class="nav-item" :class="{ active: section === 'usage' }" @click="selectSection('usage')">
          <Activity :size="15" />
          用量与外观
        </button>
      </aside>

      <main class="settings-main">
        <TokensPanel v-if="section === 'tokens'" />
        <TeamsPanel v-else-if="section === 'teams'" />
        <UsersPanel v-else-if="section === 'users'" />
        <BackupsPanel v-else-if="section === 'backups'" />
        <SecurityPanel v-else-if="section === 'security'" />
        <AuditLogsPanel v-else-if="section === 'audit'" />
        <GitSyncPanel v-else-if="section === 'gitsync'" />
        <ProfilePanel v-else-if="section === 'profile'" />
        <AppearanceUsagePanel v-else-if="section === 'usage'" />
        <template v-else>
          <div class="head-row">
            <div>
              <h1>模型管理</h1>
              <p class="muted">单条模型可同时启用 Chat / Embedding / Rerank / VLM，并按能力独立指定默认模型。API Key 使用 AES-256-GCM 加密存储且永不回显明文。</p>
            </div>
            <button v-if="auth.isAdmin" type="button" class="primary" @click="openCreate">
              <Plus :size="15" />
              新增模型
            </button>
          </div>

          <p v-if="!auth.isAdmin" class="info-banner">当前为只读视图，仅管理员可新增、编辑、删除或探活模型。</p>
          <p v-if="error" class="err-banner">{{ error }}</p>
          <p v-if="notice" class="ok-banner">{{ notice }}</p>

          <section class="slot-section" aria-label="默认能力槽位总览">
            <div class="slot-grid">
              <button
                v-for="slot in slotSummaries"
                :key="slot.id"
                type="button"
                class="slot-card"
                :class="{ active: filterType === slot.id, ready: Boolean(slot.active) }"
                @click="toggleFilter(slot.id)"
              >
                <div class="slot-head">
                  <strong>{{ slot.label }}</strong>
                  <span class="slot-count">{{ slot.count }} 个</span>
                </div>
                <p class="slot-current">
                  <span v-if="slot.active" class="dot ok" />
                  <span v-else class="dot empty" />
                  <span class="slot-name">{{ slot.active ? slot.active.name : '未配置' }}</span>
                  <span v-if="slot.active && !slot.isExplicitDefault" class="slot-tag">自动选用</span>
                </p>
                <span class="slot-desc">{{ slot.desc }}</span>
              </button>
            </div>
          </section>

          <ModelConfigForm
            v-if="createOpen && auth.isAdmin"
            :is-edit="false"
            :presets="presets"
            :initial="createInitial"
            :saving="saving"
            @submit="submitCreate"
            @cancel="createOpen = false"
          />

          <div class="filter-bar">
            <span class="muted">模型列表：</span>
            <button
              type="button"
              class="filter-pill"
              :class="{ active: filterType === 'all' }"
              @click="filterType = 'all'"
            >
              全部 ({{ models.length }})
            </button>
            <button
              v-for="meta in typeMeta"
              :key="meta.id"
              type="button"
              class="filter-pill"
              :class="{ active: filterType === meta.id }"
              @click="filterType = meta.id"
            >
              {{ meta.short }} ({{ countByType(meta.id) }})
            </button>
          </div>

          <div v-if="loading" class="muted">加载中…</div>
          <div v-else-if="!filteredModels.length" class="empty-card">
            <template v-if="filterType === 'all'">暂无模型配置。点击「新增模型」快速接入。</template>
            <template v-else>暂无支持 {{ typeLabelMap[filterType] }} 的模型。可点击「新增模型」添加，或在已有模型卡片点击「编辑」勾选启用。</template>
          </div>
          <div v-else class="model-list">
            <div v-for="item in filteredModels" :key="item.id" class="model-item" :class="{ editing: editingId === item.id }">
              <article class="model-card" :class="{ expanded: editingId === item.id }">
                <div class="card-head">
                  <div class="card-title-row">
                    <strong>{{ item.name }}</strong>
                    <span class="pill">{{ item.is_local ? '本地' : '云端' }}</span>
                    <span class="pill">{{ item.provider }}</span>
                  </div>
                  <div v-if="auth.isAdmin" class="card-actions">
                    <button type="button" class="ghost" :disabled="testingId === item.id" @click="testModel(item)">
                      <Loader2 v-if="testingId === item.id" :size="14" class="spin" />
                      <Zap v-else :size="14" />
                      测试连通
                    </button>
                    <button type="button" class="ghost" :class="{ active: editingId === item.id }" @click="toggleEdit(item)">
                      {{ editingId === item.id ? '收起' : '编辑' }}
                    </button>
                    <button type="button" class="ghost danger" @click="removeModel(item)">
                      <Trash2 :size="14" />
                    </button>
                  </div>
                </div>

                <p class="meta-line">
                  <code>{{ item.model_identifier }}</code> · <span>{{ item.base_url }}</span> ·
                  <span>{{ item.has_api_key ? '已存 API Key' : '无 API Key' }}</span>
                  <span v-if="item.embedding_dim && modelTypesOf(item).includes('embedding')"> · 维度 {{ item.embedding_dim }}</span>
                </p>

                <div class="cap-row">
                  <template v-for="t in modelTypesOf(item)" :key="t">
                    <button
                      v-if="auth.isAdmin"
                      type="button"
                      class="cap-badge"
                      :class="{ 'is-default': isDefaultFor(item, t) }"
                      :disabled="togglingDefaultKey === `${item.id}:${t}`"
                      :title="isDefaultFor(item, t) ? `点击取消 ${typeLabelMap[t]} 默认` : `点击设为 ${typeLabelMap[t]} 默认`"
                      @click="toggleDefaultRole(item, t)"
                    >
                      <Star :size="12" :fill="isDefaultFor(item, t) ? 'currentColor' : 'none'" />
                      {{ typeLabelMap[t] }}{{ isDefaultFor(item, t) ? ' · 默认' : '' }}
                    </button>
                    <span v-else class="cap-badge readonly" :class="{ 'is-default': isDefaultFor(item, t) }">
                      <Star v-if="isDefaultFor(item, t)" :size="12" fill="currentColor" />
                      {{ typeLabelMap[t] }}{{ isDefaultFor(item, t) ? ' · 默认' : '' }}
                    </span>
                  </template>
                  <span v-if="auth.isAdmin" class="cap-hint">点击能力徽章可切换默认</span>
                </div>

                <p v-if="item.dim_warning" class="warn-line">{{ item.dim_warning }}</p>

                <div v-if="probeEntries(item).length" class="probe-list">
                  <div
                    v-for="entry in probeEntries(item)"
                    :key="entry.type"
                    class="probe-line"
                    :class="entry.result.ok ? 'ok' : 'fail'"
                  >
                    <CheckCircle2 v-if="entry.result.ok" :size="14" />
                    <XCircle v-else :size="14" />
                    <strong>{{ typeLabelMap[entry.type] }}</strong>
                    <span v-if="entry.result.ok">
                      探活成功 · 延迟 {{ entry.result.latency_ms }} ms
                      <template v-if="entry.result.detected_dim"> · 实测维度 {{ entry.result.detected_dim }}</template>
                    </span>
                    <span v-else>{{ entry.result.message || '探活失败' }}</span>
                    <span v-if="entry.result.dim_warning" class="warn-inline">{{ entry.result.dim_warning }}</span>
                  </div>
                </div>
              </article>

              <ModelConfigForm
                v-if="editingId === item.id && auth.isAdmin"
                :key="item.id"
                :is-edit="true"
                :presets="presets"
                :initial="editingInitial"
                :saving="saving"
                @submit="submitEdit(item, $event)"
                @cancel="editingId = null"
              />
            </div>
          </div>
        </template>
      </main>
    </div>
  </div>
</template>

<style scoped>
.settings-page { min-height: 100vh; background: var(--bg-canvas); color: var(--text-primary); display: grid; grid-template-rows: 52px 1fr; }
.settings-top { display: flex; align-items: center; gap: 16px; padding: 0 20px; background: var(--bg-surface); border-bottom: 1px solid var(--border-subtle); }
.settings-version { margin-left: auto; font-size: 12px; color: var(--text-muted); font-variant-numeric: tabular-nums; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); border: 1px solid var(--border-subtle); }
.back { display: inline-flex; align-items: center; gap: 6px; color: var(--text-primary); text-decoration: none; font-size: 13px; }
.back:hover { color: var(--accent-primary); }
.settings-layout { display: grid; grid-template-columns: 220px minmax(0, 1fr); }
.settings-nav { background: var(--bg-surface); border-right: 1px solid var(--border-subtle); padding: 16px; display: grid; align-content: start; gap: 6px; }
.nav-group { margin: 10px 4px 2px; font-size: 11px; color: var(--text-muted); letter-spacing: 0.04em; text-transform: uppercase; }
.nav-group:first-child { margin-top: 0; }
.nav-item { display: flex; align-items: center; gap: 8px; border: 1px solid transparent; border-radius: 8px; padding: 8px 10px; background: transparent; color: var(--text-primary); cursor: pointer; font-size: 13px; text-align: left; }
.nav-item.active { background: var(--accent-soft); border-color: var(--border-strong); font-weight: 500; }
.settings-main { padding: 24px 32px; max-width: 1000px; display: grid; align-content: start; gap: 16px; }
.head-row { display: flex; justify-content: space-between; gap: 16px; align-items: flex-start; flex-wrap: wrap; }
h1 { margin: 0 0 6px; font-size: 22px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
.slot-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; }
.slot-card { display: grid; gap: 6px; text-align: left; border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 10px; padding: 12px; cursor: pointer; }
.slot-card:hover { border-color: var(--border-strong); }
.slot-card.active { border-color: var(--accent-primary); box-shadow: inset 0 0 0 1px var(--accent-primary); background: var(--accent-soft); }
.slot-head { display: flex; justify-content: space-between; align-items: center; gap: 6px; }
.slot-head strong { font-size: 13px; }
.slot-count { font-size: 11px; color: var(--text-muted); background: var(--bg-elevated); border-radius: 999px; padding: 1px 7px; white-space: nowrap; }
.slot-current { margin: 0; display: flex; align-items: center; gap: 6px; font-size: 12px; min-width: 0; }
.slot-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--text-primary); }
.slot-tag { font-size: 10px; color: var(--text-muted); border: 1px solid var(--border-subtle); border-radius: 4px; padding: 0 4px; white-space: nowrap; }
.slot-desc { color: var(--text-muted); font-size: 11px; line-height: 1.4; }
.dot { width: 7px; height: 7px; border-radius: 999px; flex: none; }
.dot.ok { background: var(--accent-success); }
.dot.empty { background: var(--border-strong); }
.filter-bar { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.filter-pill { border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-secondary); border-radius: 999px; padding: 4px 12px; font-size: 12px; cursor: pointer; white-space: nowrap; }
.filter-pill:hover { border-color: var(--border-strong); color: var(--text-primary); }
.filter-pill.active { border-color: var(--border-strong); background: var(--bg-elevated); color: var(--text-primary); font-weight: 600; }
.model-list { display: grid; gap: 10px; }
.model-item { border-radius: 12px; }
.model-item.editing { box-shadow: 0 0 0 1px var(--border-strong); }
.model-card, .empty-card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 16px; }
.model-card.expanded { border-bottom-left-radius: 0; border-bottom-right-radius: 0; border-color: var(--border-strong); }
.card-head { display: flex; justify-content: space-between; gap: 12px; align-items: center; flex-wrap: wrap; }
.card-title-row { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.card-actions { display: flex; gap: 6px; align-items: center; flex-wrap: wrap; }
.pill { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-secondary); }
.meta-line { margin: 8px 0 0; font-size: 12px; color: var(--text-muted); word-break: break-all; }
.meta-line code { color: var(--text-primary); background: var(--bg-canvas); border: 1px solid var(--border-subtle); padding: 1px 6px; border-radius: 4px; }
.cap-row { margin-top: 10px; display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.cap-badge { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-secondary); border-radius: 999px; padding: 3px 10px; font-size: 11px; cursor: pointer; }
.cap-badge:hover:not(:disabled) { border-color: var(--border-strong); color: var(--text-primary); }
.cap-badge.is-default { border-color: color-mix(in srgb, var(--accent-success) 55%, transparent); background: var(--accent-success-soft); color: var(--accent-success); font-weight: 600; }
.cap-badge.readonly { cursor: default; }
.cap-hint { font-size: 11px; color: var(--text-muted); margin-left: 4px; }
.warn-line { margin: 8px 0 0; color: var(--accent-warning); font-size: 12px; background: var(--accent-warning-soft); border: 1px solid color-mix(in srgb, var(--accent-warning) 35%, transparent); border-radius: 6px; padding: 6px 8px; }
.probe-list { margin-top: 10px; display: grid; gap: 6px; }
.probe-line { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; font-size: 12px; border-radius: 8px; padding: 6px 10px; }
.probe-line.ok { background: var(--accent-success-soft); color: var(--accent-success); }
.probe-line.fail { background: var(--accent-danger-soft); color: var(--accent-danger); }
.warn-inline { color: var(--accent-warning); margin-left: 4px; }
.info-banner, .err-banner, .ok-banner { margin: 0; border-radius: 8px; padding: 8px 12px; font-size: 13px; }
.info-banner { background: var(--bg-elevated); color: var(--text-muted); border: 1px solid var(--border-subtle); }
.err-banner { background: var(--accent-danger-soft); color: var(--accent-danger); border: 1px solid var(--accent-danger); }
.ok-banner { background: var(--accent-success-soft); color: var(--accent-success); border: 1px solid var(--accent-success); }
.primary, .ghost { display: inline-flex; align-items: center; gap: 6px; border-radius: 8px; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost.active { border-color: var(--border-strong); background: var(--bg-elevated); }
.ghost.danger { color: var(--accent-danger); }
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
@media (max-width: 900px) {
  .settings-layout { grid-template-columns: 1fr; }
  .settings-nav { border-right: 0; border-bottom: 1px solid var(--border-subtle); }
  .slot-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .settings-main { padding: 16px; }
}
@media (max-width: 520px) {
  .slot-grid { grid-template-columns: 1fr; }
}
</style>
