<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { AlertTriangle, ExternalLink, RefreshCw, Unlink, Users, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useSpaceStore } from '../../stores/space'
import SecretScanModal, { type SecretScanResult } from './SecretScanModal.vue'
import { confirmDialog, useEscapeLayer } from '../ui/dialog'

export type SyncSourceKind =
  | 'document'
  | 'roadmap'
  | 'checkin'
  | 'quiz'
  | 'inbox'
  | 'inbox_batch'
  | 'snippet'
  | 'template'
  | 'qa_conversation'
  | 'qa_message'

export type SyncLinkItem = {
  id: string
  source_kind: string
  source_id: string
  target_kind: 'document' | 'roadmap' | 'snippet' | 'template'
  target_id: string
  target_space_id: string
  target_space_name: string
  target_title: string
  target_doc_type?: string
  target_status?: string
  target_deleted: boolean
  auto_sync: boolean
  last_synced_hash: string
  last_synced_at: string
  sync_state: 'synced' | 'out_of_date' | 'conflict' | 'target_deleted'
}

type SyncResponse = {
  link: SyncLinkItem
  copied_assets: number
  warnings?: string[]
  target_id: string
}

type DocTypeKey = 'rfc' | 'tech_doc' | 'faq' | 'blog'

const props = defineProps<{
  open: boolean
  sourceKind: SyncSourceKind
  sourceId?: string
  sourceIds?: string[]
  defaultTitle?: string
  defaultDocType?: DocTypeKey
}>()

const emit = defineEmits<{
  close: []
  synced: [payload: { targetId: string; targetSpaceId: string; targetKind: string }]
  openDoc: [docId: string]
}>()

const spaces = useSpaceStore()

const links = ref<SyncLinkItem[]>([])
const loadingLinks = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const warnings = ref<string[]>([])

const targetSpaceId = ref('')
const targetTitle = ref('')
const targetDocType = ref<DocTypeKey>('tech_doc')
const publish = ref(false)
const autoSync = ref(false)
const useAI = ref(true)

const scanOpen = ref(false)
const scanResult = ref<SecretScanResult | null>(null)
let pendingBypass: (() => Promise<void>) | null = null

const sourceKindLabel: Record<SyncSourceKind, string> = {
  document: '个人文档',
  roadmap: '学习路线图',
  checkin: '学习打卡',
  quiz: '节点自测题',
  inbox: '闪念记录',
  inbox_batch: '批量闪念',
  snippet: '代码片段',
  template: '文档模板',
  qa_conversation: 'AI 问答会话',
  qa_message: 'AI 问答回答',
}

const syncStateLabel: Record<SyncLinkItem['sync_state'], string> = {
  synced: '已同步',
  out_of_date: '待更新',
  conflict: '目标有冲突',
  target_deleted: '目标已删除',
}

const targetIsDoc = computed(() =>
  !['roadmap', 'snippet', 'template'].includes(props.sourceKind),
)

const supportsAutoSync = computed(() =>
  ['document', 'roadmap', 'inbox'].includes(props.sourceKind),
)

const writableTeams = computed(() => spaces.writableTeams)

const canLoadLinks = computed(() =>
  props.sourceKind !== 'inbox_batch' && Boolean(props.sourceId),
)

function defaultTypeForKind(kind: SyncSourceKind): DocTypeKey {
  if (props.defaultDocType) return props.defaultDocType
  if (kind === 'inbox' || kind === 'inbox_batch' || kind === 'quiz' || kind === 'qa_conversation' || kind === 'qa_message') {
    return 'faq'
  }
  return 'tech_doc'
}

async function loadLinks() {
  if (!canLoadLinks.value || !props.sourceId) {
    links.value = []
    return
  }
  loadingLinks.value = true
  try {
    links.value = await api<SyncLinkItem[]>(
      `/api/v1/team-sync/links?source_kind=${encodeURIComponent(props.sourceKind)}&source_id=${encodeURIComponent(props.sourceId)}`,
    )
  } catch {
    links.value = []
  } finally {
    loadingLinks.value = false
  }
}

watch(
  () => props.open,
  async (val) => {
    if (!val) return
    error.value = ''
    notice.value = ''
    warnings.value = []
    targetTitle.value = props.defaultTitle || ''
    targetDocType.value = defaultTypeForKind(props.sourceKind)
    publish.value = false
    autoSync.value = false
    useAI.value = true
    if (!spaces.team.length) {
      await spaces.load().catch(() => {})
    }
    targetSpaceId.value = writableTeams.value[0]?.id || ''
    await loadLinks()
  },
)

function formatSyncNotice(res: SyncResponse): string {
  const parts = [`已同步至团队空间「${res.link.target_space_name || '团队'}」`]
  if (res.copied_assets > 0) {
    parts.push(`并复制 ${res.copied_assets} 个附件`)
  }
  return parts.join('，')
}

async function executeSync(payload: Record<string, unknown>, isBatch = false) {
  busy.value = true
  error.value = ''
  notice.value = ''
  warnings.value = []
  try {
    const endpoint = isBatch ? '/api/v1/team-sync/inbox-batch' : '/api/v1/team-sync/sync'
    const res = await api<SyncResponse>(endpoint, {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    notice.value = formatSyncNotice(res)
    warnings.value = res.warnings ?? []
    await loadLinks()
    emit('synced', {
      targetId: res.target_id || res.link.target_id,
      targetSpaceId: res.link.target_space_id,
      targetKind: res.link.target_kind,
    })
  } catch (e) {
    if (e instanceof ApiClientError && e.code === 'SYNC_CONFLICT') {
      const overwrite = await confirmDialog({
        title: '检测到团队目标冲突',
        message: '团队空间中的目标内容自上次同步后已被独立修改。',
        detail: '继续覆盖将用当前个人内容替换团队副本，确定覆盖吗？',
        confirmText: '确认覆盖同步',
        tone: 'warning',
      })
      if (overwrite) {
        await executeSync({ ...payload, force_overwrite: true }, isBatch)
      }
      return
    }
    if (e instanceof ApiClientError && e.code === 'SECRET_DETECTED' && e.details) {
      scanResult.value = e.details as SecretScanResult
      pendingBypass = async () => {
        await executeSync({ ...payload, bypass_secret_scan: true }, isBatch)
      }
      scanOpen.value = true
      return
    }
    error.value = e instanceof ApiClientError ? e.message : '同步到团队空间失败'
  } finally {
    busy.value = false
  }
}

async function submitNewSync() {
  if (!targetSpaceId.value) {
    error.value = '请选择可写入的团队空间'
    return
  }
  if (props.sourceKind === 'inbox_batch') {
    if (!props.sourceIds?.length) return
    await executeSync(
      {
        target_space_id: targetSpaceId.value,
        item_ids: props.sourceIds,
        title: targetTitle.value.trim(),
        doc_type: targetDocType.value,
        publish: publish.value,
        use_ai: useAI.value,
      },
      true,
    )
    return
  }
  if (!props.sourceId) return
  await executeSync({
    source_kind: props.sourceKind,
    source_id: props.sourceId,
    target_space_id: targetSpaceId.value,
    target_title: targetTitle.value.trim(),
    target_doc_type: targetIsDoc.value ? targetDocType.value : undefined,
    publish: targetIsDoc.value ? publish.value : false,
    auto_sync: supportsAutoSync.value ? autoSync.value : false,
  })
}

async function pushLink(link: SyncLinkItem) {
  await executeSync({
    link_id: link.id,
    source_kind: link.source_kind,
    source_id: link.source_id,
    target_space_id: link.target_space_id,
    auto_sync: link.auto_sync,
  })
}

async function toggleAutoSync(link: SyncLinkItem) {
  error.value = ''
  try {
    const updated = await api<SyncLinkItem>(`/api/v1/team-sync/links/${link.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ auto_sync: !link.auto_sync }),
    })
    const idx = links.value.findIndex((item) => item.id === link.id)
    if (idx >= 0) links.value.splice(idx, 1, updated)
  } catch (e) {
    error.value = e instanceof ApiClientError ? e.message : '更新自动同步设置失败'
  }
}

async function unlink(link: SyncLinkItem) {
  const ok = await confirmDialog({
    title: '解除团队同步关联',
    message: `确认解除与「${link.target_space_name} · ${link.target_title}」的同步关系？`,
    detail: '团队空间中已同步的副本与附件将被保留，仅取消后续关联更新。',
    confirmText: '解除关联',
    tone: 'warning',
  })
  if (!ok) return
  error.value = ''
  try {
    await api(`/api/v1/team-sync/links/${link.id}`, { method: 'DELETE' })
    links.value = links.value.filter((item) => item.id !== link.id)
    notice.value = '已解除同步关联'
  } catch (e) {
    error.value = e instanceof ApiClientError ? e.message : '解除关联失败'
  }
}

async function onSecretBypass() {
  const fn = pendingBypass
  scanOpen.value = false
  pendingBypass = null
  if (fn) await fn()
}

useEscapeLayer(() => props.open && !scanOpen.value, () => emit('close'), 120)
</script>

<template>
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="ts-mask" role="dialog" aria-modal="true" aria-label="同步到团队空间" @click.self="emit('close')">
        <div class="ts-modal">
          <header class="ts-head">
            <div class="ts-title">
              <Users :size="16" class="ts-accent" />
              <strong>同步到团队空间</strong>
              <span class="ts-kind">{{ sourceKindLabel[sourceKind] }}</span>
            </div>
            <button type="button" class="ts-icon" aria-label="关闭" @click="emit('close')"><X :size="16" /></button>
          </header>

          <p class="ts-desc">
            个人空间仍保持绝对隔离；同步会在选定团队空间创建或更新可追踪副本，正文中引用的个人图片将自动复制到团队空间。
          </p>

          <p v-if="!writableTeams.length" class="ts-warn">
            当前没有可写入的团队空间，暂无法同步。请先在「团队与空间管理」创建或加入团队空间。
          </p>

          <template v-else>
            <div class="ts-form">
              <div class="ts-grid">
                <label class="ts-field">
                  <span>目标团队空间</span>
                  <select v-model="targetSpaceId">
                    <option v-for="sp in writableTeams" :key="sp.id" :value="sp.id">
                      {{ sp.name }}（{{ sp.visibility === 'public' ? '公开' : sp.visibility === 'internal' ? '团队内' : '受限' }}）
                    </option>
                  </select>
                </label>

                <label v-if="targetIsDoc" class="ts-field">
                  <span>文档类型</span>
                  <select v-model="targetDocType">
                    <option value="tech_doc">工程手册 Tech Docs</option>
                    <option value="faq">排障 FAQ</option>
                    <option value="rfc">技术方案 RFC / ADR</option>
                    <option value="blog">技术博客 Blog</option>
                  </select>
                </label>

                <label class="ts-field wide">
                  <span>团队侧标题（留空沿用原标题）</span>
                  <input v-model="targetTitle" :placeholder="defaultTitle || '留空沿用原标题'" />
                </label>
              </div>

              <div class="ts-checks">
                <label v-if="targetIsDoc">
                  <input v-model="publish" type="checkbox" />
                  <span>同步后直接发布（公开空间自动触发密钥扫描）</span>
                </label>
                <label v-if="sourceKind === 'inbox_batch'">
                  <input v-model="useAI" type="checkbox" />
                  <span>使用 AI 整理汇总（保留原闪念不归档）</span>
                </label>
                <label v-if="supportsAutoSync">
                  <input v-model="autoSync" type="checkbox" />
                  <span>源内容更新时自动同步到此团队目标</span>
                </label>
              </div>

              <div class="ts-actions">
                <button type="button" class="ts-btn" @click="emit('close')">取消</button>
                <button type="button" class="ts-btn primary" :disabled="busy || !targetSpaceId" @click="submitNewSync">
                  <RefreshCw :size="13" />
                  <span>{{ busy ? '同步中…' : '新建并同步到团队' }}</span>
                </button>
              </div>
            </div>

            <p v-if="error" class="ts-alert err">{{ error }}</p>
            <p v-if="notice" class="ts-alert ok">{{ notice }}</p>
            <ul v-if="warnings.length" class="ts-warn-list">
              <li v-for="(w, i) in warnings" :key="i">{{ w }}</li>
            </ul>

            <section v-if="canLoadLinks" class="ts-links">
              <div class="ts-links-head">
                <strong>已同步的团队目标（{{ links.length }}）</strong>
                <span v-if="loadingLinks" class="ts-muted">刷新中…</span>
              </div>
              <p v-if="!links.length && !loadingLinks" class="ts-muted">暂无已建立的团队同步记录。</p>
              <div v-else class="ts-link-list">
                <div v-for="link in links" :key="link.id" class="ts-link-row">
                  <div class="ts-link-info">
                    <div class="ts-link-top">
                      <strong>{{ link.target_title }}</strong>
                      <span class="ts-space-pill">{{ link.target_space_name || '团队空间' }}</span>
                      <span class="ts-state" :class="`st-${link.sync_state}`">
                        <AlertTriangle v-if="link.sync_state === 'conflict' || link.sync_state === 'target_deleted'" :size="10" />
                        {{ syncStateLabel[link.sync_state] }}
                      </span>
                    </div>
                    <span class="ts-meta">上次同步：{{ new Date(link.last_synced_at).toLocaleString() }}</span>
                  </div>
                  <div class="ts-link-ops">
                    <label v-if="supportsAutoSync && !link.target_deleted" class="ts-auto">
                      <input type="checkbox" :checked="link.auto_sync" @change="toggleAutoSync(link)" />
                      <span>自动同步</span>
                    </label>
                    <button v-if="!link.target_deleted" type="button" class="ts-btn sm" :disabled="busy" @click="pushLink(link)">
                      <RefreshCw :size="11" />
                      <span>推送更新</span>
                    </button>
                    <button
                      v-if="link.target_kind === 'document' && !link.target_deleted"
                      type="button"
                      class="ts-btn sm"
                      @click="emit('openDoc', link.target_id)"
                    >
                      <ExternalLink :size="11" />
                      <span>打开</span>
                    </button>
                    <button type="button" class="ts-icon sm danger" title="解除关联（保留团队副本）" aria-label="解除关联" @click="unlink(link)">
                      <Unlink :size="12" />
                    </button>
                  </div>
                </div>
              </div>
            </section>
          </template>
        </div>
      </div>
    </Transition>
  </Teleport>

  <SecretScanModal
    :open="scanOpen"
    title="同步到团队前检测到敏感凭证"
    :result="scanResult"
    :allow-bypass="true"
    @close="scanOpen = false"
    @bypass="onSecretBypass"
  />
</template>

<style scoped>
.ts-mask {
  position: fixed;
  inset: 0;
  z-index: 120;
  display: grid;
  place-items: center;
  padding: 16px;
  background: var(--dialog-backdrop);
  backdrop-filter: blur(4px);
  -webkit-backdrop-filter: blur(4px);
}
.ts-modal {
  width: min(600px, 100%);
  max-height: 86vh;
  overflow: auto;
  background: var(--bg-surface);
  color: var(--text-primary);
  border: 1px solid var(--border-subtle);
  border-radius: 14px;
  padding: 18px 20px;
  display: grid;
  gap: 12px;
  box-shadow: var(--shadow-lg);
}
.ts-head { display: flex; justify-content: space-between; align-items: center; gap: 10px; }
.ts-title { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.ts-accent { color: var(--accent-primary); }
.ts-kind { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--accent-soft); color: var(--accent-primary); font-weight: 600; }
.ts-desc { margin: 0; font-size: 12.5px; color: var(--text-muted); line-height: 1.5; }
.ts-warn { margin: 0; padding: 10px 12px; border-radius: 8px; font-size: 12.5px; background: var(--accent-warning-soft); color: var(--accent-warning); border: 1px solid color-mix(in srgb, var(--accent-warning) 35%, transparent); }
.ts-form { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px; display: grid; gap: 10px; }
.ts-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
.ts-field { display: grid; gap: 4px; font-size: 12px; color: var(--text-muted); }
.ts-field.wide { grid-column: 1 / -1; }
.ts-field input, .ts-field select {
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--text-primary);
  border-radius: 8px;
  padding: 7px 10px;
  font-size: 13px;
}
.ts-checks { display: grid; gap: 6px; font-size: 12px; color: var(--text-secondary); }
.ts-checks label { display: inline-flex; align-items: center; gap: 6px; }
.ts-actions { display: flex; justify-content: flex-end; gap: 8px; }
.ts-links { border-top: 1px solid var(--border-subtle); padding-top: 10px; display: grid; gap: 8px; }
.ts-links-head { display: flex; justify-content: space-between; align-items: center; font-size: 13px; }
.ts-link-list { display: grid; gap: 8px; }
.ts-link-row { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 9px; padding: 10px 12px; }
.ts-link-info { min-width: 0; flex: 1; display: grid; gap: 4px; }
.ts-link-top { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; font-size: 13px; }
.ts-space-pill { font-size: 11px; padding: 1px 6px; border-radius: 6px; background: var(--bg-elevated); color: var(--text-secondary); }
.ts-state { display: inline-flex; align-items: center; gap: 3px; font-size: 11px; padding: 1px 7px; border-radius: 999px; }
.ts-state.st-synced { background: var(--accent-success-soft); color: var(--accent-success); }
.ts-state.st-out_of_date { background: var(--accent-soft); color: var(--accent-primary); }
.ts-state.st-conflict, .ts-state.st-target_deleted { background: var(--accent-danger-soft); color: var(--accent-danger); }
.ts-meta { font-size: 11.5px; color: var(--text-muted); }
.ts-link-ops { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.ts-auto { display: inline-flex; align-items: center; gap: 4px; font-size: 11.5px; color: var(--text-muted); }
.ts-btn { display: inline-flex; align-items: center; gap: 5px; border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 8px; padding: 6px 12px; font-size: 12.5px; cursor: pointer; }
.ts-btn:hover { background: var(--bg-elevated); }
.ts-btn.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ts-btn.primary:hover { filter: brightness(1.06); }
.ts-btn.sm { padding: 4px 8px; font-size: 11.5px; border-radius: 7px; }
.ts-btn:disabled { opacity: 0.55; cursor: not-allowed; }
.ts-icon { width: 28px; height: 28px; border: 0; border-radius: 7px; background: transparent; color: var(--text-muted); display: inline-flex; align-items: center; justify-content: center; cursor: pointer; }
.ts-icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
.ts-icon.sm { width: 24px; height: 24px; }
.ts-icon.danger { color: var(--accent-danger); }
.ts-icon.danger:hover { background: var(--accent-danger-soft); }
.ts-alert { margin: 0; padding: 8px 10px; border-radius: 8px; font-size: 12.5px; }
.ts-alert.err { background: var(--accent-danger-soft); color: var(--accent-danger); }
.ts-alert.ok { background: var(--accent-success-soft); color: var(--accent-success); }
.ts-warn-list { margin: 0; padding-left: 18px; font-size: 12px; color: var(--accent-warning); }
.ts-muted { margin: 0; font-size: 12px; color: var(--text-muted); }
@media (max-width: 560px) {
  .ts-grid { grid-template-columns: 1fr; }
}
</style>
