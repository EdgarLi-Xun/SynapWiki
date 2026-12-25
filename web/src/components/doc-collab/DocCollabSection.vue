<script setup lang="ts">
import { ref, watch } from 'vue'
import { CheckCircle2, Link2, MessageSquare, RefreshCw } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'

type Backlink = { source_doc_id: string; title: string; slug: string; anchor_text: string }
type Comment = { id: string; quote_text: string | null; body_md: string; resolved_at: string | null; created_at: string }

const props = defineProps<{ docId: string }>()
const emit = defineEmits<{ openDoc: [docId: string] }>()

const backlinks = ref<Backlink[]>([])
const comments = ref<Comment[]>([])
const quote = ref('')
const body = ref('')
const err = ref('')

async function load() {
  if (!props.docId) return
  err.value = ''
  try {
    const [bl, cm] = await Promise.all([
      api<Backlink[]>(`/api/v1/documents/${props.docId}/backlinks`),
      api<Comment[]>(`/api/v1/documents/${props.docId}/comments`),
    ])
    backlinks.value = bl
    comments.value = cm
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载反向链接与评论失败'
  }
}

async function syncLinks() {
  try {
    await api(`/api/v1/documents/${props.docId}/links/sync`, { method: 'POST' })
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '同步双链失败'
  }
}

async function submitComment() {
  if (!body.value.trim()) return
  try {
    await api(`/api/v1/documents/${props.docId}/comments`, {
      method: 'POST',
      body: JSON.stringify({ quote_text: quote.value.trim(), body_md: body.value.trim() }),
    })
    quote.value = ''
    body.value = ''
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '发表批注失败'
  }
}

async function resolve(id: string) {
  try {
    await api(`/api/v1/comments/${id}/resolve`, { method: 'POST' })
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '标记解决失败'
  }
}

watch(() => props.docId, () => void load(), { immediate: true })
</script>

<template>
  <section class="collab-wrap">
    <p v-if="err" class="err">{{ err }}</p>
    <div class="box">
      <div class="head">
        <span class="title"><Link2 :size="14" />反向链接（[[WikiLink]]）</span>
        <button type="button" class="mini" @click="syncLinks"><RefreshCw :size="12" />刷新双链</button>
      </div>
      <div v-if="backlinks.length" class="chips">
        <button v-for="b in backlinks" :key="b.source_doc_id" type="button" class="chip" @click="emit('openDoc', b.source_doc_id)">
          {{ b.title }}
        </button>
      </div>
      <p v-else class="muted">暂无其他文档通过 <code>[[slug]]</code> 引用本文档。</p>
    </div>

    <div class="box">
      <div class="head"><span class="title"><MessageSquare :size="14" />评审批注（支持 @用户名）</span></div>
      <div v-for="c in comments" :key="c.id" class="comment" :class="{ resolved: Boolean(c.resolved_at) }">
        <blockquote v-if="c.quote_text">{{ c.quote_text }}</blockquote>
        <p>{{ c.body_md }}</p>
        <div class="meta">
          <span>{{ new Date(c.created_at).toLocaleString() }}</span>
          <span v-if="c.resolved_at" class="done">已解决</span>
          <button v-else type="button" class="mini" @click="resolve(c.id)"><CheckCircle2 :size="12" />解决</button>
        </div>
      </div>
      <form class="form" @submit.prevent="submitComment">
        <input v-model="quote" placeholder="可选：引用正文片段" />
        <div class="row">
          <input v-model="body" required placeholder="输入批注意见，可 @成员用户名…" />
          <button type="submit" class="primary">发送</button>
        </div>
      </form>
    </div>
  </section>
</template>

<style scoped>
.collab-wrap { margin-top: 24px; padding-top: 16px; border-top: 1px solid var(--border-subtle); display: grid; gap: 14px; }
.box { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px; display: grid; gap: 8px; }
.head, .title, .meta, .row, .chips { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.head { justify-content: space-between; font-size: 13px; font-weight: 600; }
.chip { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--accent-primary); border-radius: 999px; padding: 3px 10px; font-size: 12px; cursor: pointer; }
.comment { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 8px 10px; display: grid; gap: 4px; font-size: 13px; }
.comment.resolved { opacity: 0.6; }
.comment blockquote { margin: 0; padding-left: 8px; border-left: 2px solid var(--accent-primary); color: var(--text-muted); font-size: 12px; }
.comment p { margin: 0; white-space: pre-wrap; }
.meta { font-size: 11px; color: var(--text-muted); justify-content: space-between; }
.done { color: var(--accent-success); }
.form { display: grid; gap: 6px; }
.row input { flex: 1; }
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 6px 10px; font-size: 12px; }
.mini { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 6px; padding: 3px 8px; font-size: 11px; cursor: pointer; }
.primary { border: 0; border-radius: 8px; background: var(--accent-primary); color: #fff; padding: 6px 12px; cursor: pointer; font-size: 12px; }
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
.err { color: #f87171; font-size: 12px; margin: 0; }
</style>