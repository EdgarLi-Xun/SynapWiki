<script setup lang="ts">
import { ref, watch } from 'vue'
import { FolderOutput, Inbox, Plus, Trash2, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'

type InboxItem = {
  id: string
  content_md: string
  tags: string[]
  ocr_text: string | null
  created_at: string
}

const props = defineProps<{ open: boolean; spaceId?: string }>()
const emit = defineEmits<{ close: []; archivedDoc: [docId: string] }>()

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

watch(() => props.open, (v) => { if (v) void load() })
watch(tagFilter, () => { if (props.open) void load() })
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="mask" @click.self="emit('close')">
      <div class="modal">
        <header>
          <div class="h-title"><Inbox :size="17" /><strong>闪念收集箱（Quick Inbox）</strong></div>
          <button type="button" class="icon" @click="emit('close')"><X :size="16" /></button>
        </header>

        <form class="capture" @submit.prevent="addItem">
          <textarea v-model="content" rows="2" placeholder="极速记录报错碎片、灵感或命令… (Ctrl+Enter 保存)" @keydown.ctrl.enter.prevent="addItem" />
          <div class="capture-row">
            <input v-model="tagsInput" placeholder="标签（空格或逗号分隔，如 redis oom）" />
            <button type="submit" class="primary"><Plus :size="14" />记录</button>
          </div>
        </form>

        <div class="toolbar">
          <input v-model="tagFilter" placeholder="按标签筛选…" />
          <template v-if="selectedIds.length && spaceId">
            <input v-model="clusterTitle" placeholder="归档文档标题（可选）" />
            <label class="chk"><input v-model="useAI" type="checkbox" />AI 整理</label>
            <button type="button" class="primary" :disabled="busy" @click="clusterArchive">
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
            <button type="button" class="icon danger" @click="removeItem(it.id)"><Trash2 :size="14" /></button>
          </article>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.mask { position: fixed; inset: 0; background: rgba(0, 0, 0, 0.55); z-index: 100; display: grid; place-items: center; }
.modal { width: min(640px, 94vw); max-height: 82vh; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 14px; padding: 18px; display: grid; grid-template-rows: auto auto auto auto minmax(0, 1fr); gap: 10px; overflow: hidden; }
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
.icon { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; }
.icon.danger { color: #f87171; }
.primary { display: inline-flex; align-items: center; gap: 5px; border: 0; border-radius: 8px; background: var(--accent-primary); color: #fff; padding: 7px 12px; cursor: pointer; font-size: 13px; }
.muted { color: var(--text-muted); font-size: 13px; margin: 0; }
.err { color: #f87171; font-size: 12px; margin: 0; }
.ok { color: var(--accent-success); font-size: 12px; margin: 0; }
</style>