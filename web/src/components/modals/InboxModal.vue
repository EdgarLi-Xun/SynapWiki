<script setup lang="ts">
import { ref, watch } from 'vue'
import { FolderOutput, ImagePlus, Inbox, Plus, Trash2, Users, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useSpaceStore } from '../../stores/space'
import TeamSyncModal from './TeamSyncModal.vue'
import { useEscapeLayer } from '../ui/dialog'

type InboxItem = {
  id: string
  content_md: string
  tags: string[]
  ocr_text: string | null
  created_at: string
}

const props = defineProps<{ open: boolean; spaceId?: string }>()
const emit = defineEmits<{ close: []; archivedDoc: [docId: string] }>()

const spaces = useSpaceStore()
const items = ref<InboxItem[]>([])
const tagFilter = ref('')
const content = ref('')
const tagsInput = ref('')
const selectedIds = ref<string[]>([])
const clusterTitle = ref('')
const useAI = ref(true)
const err = ref('')
const msg = ref('')
const busy = ref(false)
const ocrBusy = ref(false)
const ocrInputRef = ref<HTMLInputElement | null>(null)
const quickTags = ['oom', 'k8s', 'bug', 'sql', 'idea', 'todo']
const syncOpen = ref(false)
const syncKind = ref<'inbox' | 'inbox_batch'>('inbox')
const syncSourceId = ref<string | undefined>(undefined)
const syncSourceIds = ref<string[]>([])
const syncDefaultTitle = ref('')

function openItemTeamSync(it: InboxItem) {
  const first = it.content_md.trim().split('\n')[0]?.replace(/^#+\s*/, '').slice(0, 48) || '闪念同步'
  syncKind.value = 'inbox'
  syncSourceId.value = it.id
  syncSourceIds.value = []
  syncDefaultTitle.value = first
  syncOpen.value = true
}

function openBatchTeamSync() {
  if (!selectedIds.value.length) return
  syncKind.value = 'inbox_batch'
  syncSourceId.value = undefined
  syncSourceIds.value = [...selectedIds.value]
  syncDefaultTitle.value = clusterTitle.value.trim() || `闪念汇总 ${new Date().toISOString().slice(0, 10)}`
  syncOpen.value = true
}

function onInboxSynced() {
  msg.value = '已同步到团队空间（原闪念仍保留在收集箱）'
}

function toggleQuickTag(tag: string) {
  const tokens = tagsInput.value
    .split(/[,，\s]+/)
    .map((t) => t.replace(/^#/, '').trim())
    .filter(Boolean)
  if (tokens.includes(tag)) {
    tagsInput.value = tokens.filter((t) => t !== tag).join(' ')
  } else {
    tagsInput.value = [...tokens, tag].join(' ')
  }
}

async function onOCRUpload(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || !props.spaceId || ocrBusy.value) return
  ocrBusy.value = true
  err.value = ''
  msg.value = ''
  try {
    const form = new FormData()
    form.set('file', file)
    form.set('space_id', props.spaceId)
    const up = await api<{ id: string; url: string }>('/api/v1/assets', { method: 'POST', body: form })
    const ocr = await api<{ extracted_text: string }>(`/api/v1/assets/${up.id}/ocr`, { method: 'POST' })
    const prefix = content.value.trim() ? `${content.value.trim()}\n\n` : ''
    content.value = `${prefix}${ocr.extracted_text}`
    if (!tagsInput.value.includes('ocr')) {
      tagsInput.value = `${tagsInput.value.trim()} ocr`.trim()
    }
    msg.value = '截图 OCR 提取完成，确认后点击「记录」保存'
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '截图 OCR 识别失败（请确认已配置 VLM 视觉模型）'
  } finally {
    ocrBusy.value = false
  }
}

async function load() {
  err.value = ''
  try {
    const qs = tagFilter.value.trim() ? `?tag=${encodeURIComponent(tagFilter.value.trim())}` : ''
    items.value = await api<InboxItem[]>(`/api/v1/inbox${qs}`)
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载闪念失败'
  }
}

async function addItem() {
  if (!content.value.trim()) return
  err.value = ''
  msg.value = ''
  const tags = tagsInput.value
    .split(/[,，\s]+/)
    .map((t) => t.replace(/^#/, '').trim())
    .filter(Boolean)
  try {
    await api('/api/v1/inbox', {
      method: 'POST',
      body: JSON.stringify({ content_md: content.value.trim(), tags }),
    })
    content.value = ''
    tagsInput.value = ''
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '保存闪念失败'
  }
}

async function removeItem(id: string) {
  try {
    await api(`/api/v1/inbox/${id}`, { method: 'DELETE' })
    selectedIds.value = selectedIds.value.filter((x) => x !== id)
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '删除失败'
  }
}

function toggleSelect(id: string) {
  if (selectedIds.value.includes(id)) selectedIds.value = selectedIds.value.filter((x) => x !== id)
  else selectedIds.value = [...selectedIds.value, id]
}

async function clusterArchive() {
  if (!props.spaceId || !selectedIds.value.length) return
  busy.value = true
  err.value = ''
  msg.value = ''
  try {
    const doc = await api<{ id: string }>('/api/v1/inbox/cluster', {
      method: 'POST',
      body: JSON.stringify({
        space_id: props.spaceId,
        item_ids: selectedIds.value,
        title: clusterTitle.value.trim(),
        doc_type: 'faq',
        use_ai: useAI.value,
      }),
    })
    selectedIds.value = []
    clusterTitle.value = ''
    msg.value = '已归档为正式文档草稿'
    await load()
    emit('archivedDoc', doc.id)
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '聚类归档失败'
  } finally {
    busy.value = false
  }
}

useEscapeLayer(() => props.open && !syncOpen.value, () => emit('close'), 100)
watch(() => props.open, (v) => {
  if (v) {
    if (!spaces.team.length) void spaces.load().catch(() => {})
    void load()
  }
})
watch(tagFilter, () => { if (props.open) void load() })
</script>

<template>
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="mask" @click.self="emit('close')">
        <div class="modal" role="dialog" aria-modal="true" aria-label="闪念收集箱">
          <header>
            <div class="h-title"><Inbox :size="17" /><strong>闪念收集箱（Quick Inbox）</strong></div>
            <button type="button" class="icon" aria-label="关闭" @click="emit('close')"><X :size="16" /></button>
          </header>

          <form class="capture" @submit.prevent="addItem">
            <textarea v-model="content" rows="2" placeholder="极速记录报错碎片、灵感或命令… (Ctrl+Enter 保存)" @keydown.ctrl.enter.prevent="addItem" />
            <div class="quick-tags">
              <button
                v-for="qt in quickTags"
                :key="qt"
                type="button"
                class="qt-chip"
                :class="{ active: tagsInput.split(/[,，\s]+/).map((x) => x.replace(/^#/, '')).includes(qt) }"
                @click="toggleQuickTag(qt)"
              >
                #{{ qt }}
              </button>
            </div>
            <div class="capture-row">
              <input v-model="tagsInput" placeholder="标签（空格或逗号分隔，如 redis oom）" />
              <input ref="ocrInputRef" type="file" accept="image/png,image/jpeg,image/gif,image/webp" hidden @change="onOCRUpload" />
              <button type="button" class="ghost-btn" :disabled="!spaceId || ocrBusy" title="上传报错截图并 OCR 提取文字" @click="ocrInputRef?.click()">
                <ImagePlus :size="14" />
                {{ ocrBusy ? '识别中…' : '传图 OCR' }}
              </button>
              <button type="submit" class="primary"><Plus :size="14" />记录</button>
            </div>
          </form>

          <div class="toolbar">
            <input v-model="tagFilter" placeholder="按标签筛选…" />
            <template v-if="selectedIds.length && (spaceId || spaces.hasWritableTeam)">
              <input v-model="clusterTitle" placeholder="归档/同步文档标题（可选）" />
              <label v-if="spaceId" class="chk"><input v-model="useAI" type="checkbox" />AI 整理</label>
              <button v-if="spaces.hasWritableTeam" type="button" class="ghost-btn" :disabled="busy" @click="openBatchTeamSync">
                <Users :size="14" />
                同步 {{ selectedIds.length }} 条到团队
              </button>
              <button v-if="spaceId" type="button" class="primary" :disabled="busy" @click="clusterArchive">
                <FolderOutput :size="14" />
                归档 {{ selectedIds.length }} 条
              </button>
            </template>
          </div>

          <p v-if="err" class="err">{{ err }}</p>
          <p v-if="msg" class="ok">{{ msg }}</p>

          <div class="list">
            <p v-if="!items.length" class="muted">暂无未归档闪念。</p>
            <article v-for="it in items" :key="it.id" class="item">
              <input type="checkbox" :checked="selectedIds.includes(it.id)" @change="toggleSelect(it.id)" />
              <div class="body">
                <p class="content">{{ it.content_md }}</p>
                <div class="meta">
                  <span v-for="t in it.tags" :key="t" class="tag">#{{ t }}</span>
                  <span class="time">{{ new Date(it.created_at).toLocaleString() }}</span>
                </div>
              </div>
              <button
                v-if="spaces.hasWritableTeam"
                type="button"
                class="icon"
                title="同步到团队空间（保留原闪念）"
                aria-label="同步闪念到团队"
                @click="openItemTeamSync(it)"
              >
                <Users :size="14" />
              </button>
              <button type="button" class="icon danger" aria-label="删除闪念" @click="removeItem(it.id)"><Trash2 :size="14" /></button>
            </article>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
  <TeamSyncModal
    :open="syncOpen"
    :source-kind="syncKind"
    :source-id="syncSourceId"
    :source-ids="syncSourceIds"
    :default-title="syncDefaultTitle"
    default-doc-type="faq"
    @close="syncOpen = false"
    @synced="onInboxSynced"
    @open-doc="syncOpen = false; emit('archivedDoc', $event)"
  />
</template>

<style scoped>
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 100; display: grid; place-items: center; padding: 16px; }
.modal { width: min(640px, 100%); max-height: 82vh; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 18px 20px; display: grid; grid-template-rows: auto auto auto auto minmax(0, 1fr); gap: 10px; overflow: hidden; box-shadow: var(--shadow-lg); }
header, .h-title, .capture-row, .toolbar, .meta { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
header { justify-content: space-between; }
.capture { display: grid; gap: 8px; }
textarea, input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; font-family: inherit; }
.capture-row input, .toolbar input { flex: 1; min-width: 140px; }
.chk { display: inline-flex; align-items: center; gap: 4px; font-size: 12px; color: var(--text-muted); }
.list { overflow: auto; display: grid; gap: 8px; align-content: start; }
.item { display: flex; gap: 10px; align-items: flex-start; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 10px; }
.body { flex: 1; min-width: 0; display: grid; gap: 4px; }
.content { margin: 0; font-size: 13px; white-space: pre-wrap; word-break: break-word; }
.tag { font-size: 11px; color: var(--accent-primary); background: var(--bg-elevated); padding: 1px 6px; border-radius: 6px; }
.time { font-size: 11px; color: var(--text-muted); margin-left: auto; }
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; transition: background-color 0.14s ease, color 0.14s ease; }
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
.icon.danger { color: var(--accent-danger); }
.icon.danger:hover { background: var(--accent-danger-soft); color: var(--accent-danger); }
.primary { display: inline-flex; align-items: center; gap: 5px; border: 0; border-radius: 8px; background: var(--accent-primary); color: #fff; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.ghost-btn { display: inline-flex; align-items: center; gap: 5px; border: 1px solid var(--border-subtle); border-radius: 8px; background: var(--bg-canvas); color: var(--text-primary); padding: 6px 10px; cursor: pointer; font-size: 12px; }
.ghost-btn:hover { background: var(--bg-elevated); }
.ghost-btn:disabled { opacity: 0.45; cursor: not-allowed; }
.quick-tags { display: flex; gap: 6px; flex-wrap: wrap; }
.qt-chip { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-muted); border-radius: 999px; padding: 2px 8px; font-size: 11px; cursor: pointer; }
.qt-chip.active { border-color: var(--accent-primary); color: var(--accent-primary); background: var(--accent-soft); }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
.err { color: var(--accent-danger); font-size: 12px; margin: 0; }
.ok { color: var(--accent-success); font-size: 12px; margin: 0; }
</style>