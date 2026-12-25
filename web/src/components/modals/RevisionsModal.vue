<script setup lang="ts">
import { ref, watch } from 'vue'
import { History, RotateCcw, Save, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { confirmDialog, useEscapeLayer } from '../ui/dialog'

type Revision = {
  id: string
  version_no: number
  title: string
  change_note: string | null
  created_at: string
}

type DiffLine = { type: 'same' | 'add' | 'del'; text: string }

const props = defineProps<{ open: boolean; docId?: string }>()
const emit = defineEmits<{ close: []; rolledBack: [] }>()

const revs = ref<Revision[]>([])
const activeRevId = ref('')
const diffLines = ref<DiffLine[]>([])
const note = ref('')
const err = ref('')

async function load() {
  if (!props.docId) return
  err.value = ''
  try {
    revs.value = await api<Revision[]>(`/api/v1/documents/${props.docId}/revisions`)
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载版本历史失败'
  }
}

async function saveSnapshot() {
  if (!props.docId) return
  err.value = ''
  try {
    await api(`/api/v1/documents/${props.docId}/revisions`, {
      method: 'POST',
      body: JSON.stringify({ note: note.value.trim() }),
    })
    note.value = ''
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '保存快照失败'
  }
}

async function viewDiff(revId: string) {
  if (!props.docId) return
  activeRevId.value = revId
  try {
    diffLines.value = await api<DiffLine[]>(`/api/v1/documents/${props.docId}/revisions/${revId}/diff`)
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '读取 Diff 失败'
  }
}

async function rollback(revId: string) {
  if (!props.docId) return
  const target = revs.value.find((r) => r.id === revId)
  const confirmed = await confirmDialog({
    title: '回滚历史版本',
    message: target
      ? `确认将当前文档回滚至 v${target.version_no}（${target.title}）？`
      : '确认回滚当前文档至该历史版本？',
    detail: '当前正文内容将被替换为该历史版本内容。',
    confirmText: '确认回滚',
    tone: 'warning',
  })
  if (!confirmed) return
  try {
    await api(`/api/v1/documents/${props.docId}/revisions/${revId}/rollback`, { method: 'POST' })
    emit('rolledBack')
    emit('close')
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '回滚失败'
  }
}

useEscapeLayer(() => props.open, () => emit('close'), 105)
watch(() => props.open, (v) => { if (v) { diffLines.value = []; activeRevId.value = ''; void load() } })
</script>

<template>
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="mask" @click.self="emit('close')">
        <div class="modal" role="dialog" aria-modal="true" aria-label="版本历史与逐行 Diff">
          <header>
            <div class="h-title"><History :size="17" /><strong>版本历史与逐行 Diff</strong></div>
            <button type="button" class="icon" aria-label="关闭" @click="emit('close')"><X :size="16" /></button>
          </header>
          <div class="row">
            <input v-model="note" placeholder="快照说明（可选）" />
            <button type="button" class="primary" @click="saveSnapshot"><Save :size="13" />存快照</button>
          </div>
          <p v-if="err" class="err">{{ err }}</p>
          <div class="split">
            <div class="list">
              <p v-if="!revs.length" class="muted">暂无快照。</p>
              <article v-for="r in revs" :key="r.id" class="rev" :class="{ active: r.id === activeRevId }">
                <div>
                  <strong>v{{ r.version_no }} · {{ r.title }}</strong>
                  <div class="muted">{{ new Date(r.created_at).toLocaleString() }} {{ r.change_note || '' }}</div>
                </div>
                <div class="btns">
                  <button type="button" class="mini" @click="viewDiff(r.id)">Diff</button>
                  <button type="button" class="mini" @click="rollback(r.id)"><RotateCcw :size="12" />回滚</button>
                </div>
              </article>
            </div>
            <pre v-if="diffLines.length" class="diff"><div v-for="(l, i) in diffLines" :key="i" :class="l.type">{{ l.type === 'add' ? '+ ' : l.type === 'del' ? '- ' : '  ' }}{{ l.text }}</div></pre>
            <div v-else class="diff empty muted">点击左侧任意版本查看与当前正文的逐行差异。</div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 105; display: grid; place-items: center; padding: 16px; }
.modal { width: min(860px, 100%); max-height: 84vh; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 18px 20px; display: grid; grid-template-rows: auto auto auto minmax(0, 1fr); gap: 10px; overflow: hidden; box-shadow: var(--shadow-lg); }
header, .h-title, .row, .btns { display: flex; align-items: center; gap: 8px; }
header { justify-content: space-between; }
.row input { flex: 1; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
.split { display: grid; grid-template-columns: 280px minmax(0, 1fr); gap: 12px; min-height: 0; }
.list { overflow: auto; display: grid; gap: 6px; align-content: start; }
.rev { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 8px 10px; display: grid; gap: 6px; font-size: 12px; }
.rev.active { border-color: var(--accent-primary); }
.diff { margin: 0; overflow: auto; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 10px; font-size: 12px; line-height: 1.5; }
.diff.empty { display: grid; place-items: center; }
.diff .add { background: var(--accent-success-soft); color: var(--accent-success); }
.diff .del { background: var(--accent-danger-soft); color: var(--accent-danger); }
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; transition: background-color 0.14s ease, color 0.14s ease; }
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
.primary, .mini { display: inline-flex; align-items: center; gap: 4px; border-radius: 7px; cursor: pointer; font-size: 12px; padding: 5px 10px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.mini { border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); }
.mini:hover { background: var(--bg-elevated); }
.muted { color: var(--text-muted); font-size: 11px; margin: 0; }
.err { color: var(--accent-danger); font-size: 12px; margin: 0; }
@media (max-width: 720px) { .split { grid-template-columns: 1fr; } }
</style>