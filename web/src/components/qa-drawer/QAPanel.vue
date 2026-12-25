<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { Bot, ExternalLink, FilePlus2, FileQuestion, Plus, Send, Square, ThumbsDown, ThumbsUp, Trash2 } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { postSSE } from '../../lib/sse'
import MarkdownPreview from '../editor/MarkdownPreview.vue'

type ScopeMode = 'doc' | 'space' | 'personal' | 'all'

type Conversation = {
  id: string
  title: string
  created_at: string
}

export type Citation = {
  index: number
  doc_id: string
  space_slug: string
  title: string
  heading_path: string
  snippet: string
  score: number
  stale_warning: boolean
}

type DebugCandidate = {
  chunk_id: string
  doc_id: string
  title: string
  heading_path: string
  snippet: string
  vec_score: number
  lex_score: number
  rrf_score: number
  rerank_score?: number
  score: number
}

type DebugTrace = {
  raw_query: string
  mode: string
  degraded: boolean
  degrade_reason?: string
  retrieved_count: number
  filtered_count: number
  min_confidence: number
  used_reranker: boolean
  candidates: DebugCandidate[]
}

type MessageItem = {
  id: string
  role: 'user' | 'assistant'
  content_md: string
  citations: Citation[]
  is_no_answer: boolean
  used_general_fallback?: boolean
  has_stale?: boolean
  redacted_count?: number
  debug_trace?: DebugTrace
  feedback: 'up' | 'down' | null
  degrade_reason?: string
}

const props = defineProps<{
  compact?: boolean
  currentSpaceId?: string
  currentDocId?: string
  initialQuestion?: string
}>()

const emit = defineEmits<{
  openDoc: [docId: string]
  savedNote: [docId: string]
  consumedQuestion: []
}>()

const conversations = ref<Conversation[]>([])
const activeConvId = ref<string | null>(null)
const messages = ref<MessageItem[]>([])
const rightTab = ref<'chat' | 'inspector'>('chat')
const latestTrace = computed<DebugTrace | null>(() => {
  for (let i = messages.value.length - 1; i >= 0; i--) {
    const t = messages.value[i].debug_trace
    if (t) return t
  }
  return null
})
const question = ref('')
const scope = ref<ScopeMode>(props.currentSpaceId ? 'space' : 'all')
const allowFallback = ref(false)
const streaming = ref(false)
const error = ref('')
const notice = ref('')
let abortCtrl: AbortController | null = null

const scopeOptions: { id: ScopeMode; label: string }[] = [
  { id: 'doc', label: '本篇文档' },
  { id: 'space', label: '当前空间' },
  { id: 'personal', label: '个人库' },
  { id: 'all', label: '全库' },
]

const effectiveScope = computed(() => {
  if (scope.value === 'doc' && props.currentDocId) {
    return { document_id: props.currentDocId }
  }
  if (scope.value === 'space' && props.currentSpaceId) {
    return { space_ids: [props.currentSpaceId] }
  }
  if (scope.value === 'personal') {
    return { personal_only: true }
  }
  return {}
})

async function loadConversations() {
  try {
    conversations.value = await api<Conversation[]>('/api/v1/qa/conversations')
    if (!activeConvId.value && conversations.value.length) {
      await selectConversation(conversations.value[0].id)
    }
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '加载会话失败'
  }
}

async function selectConversation(id: string) {
  activeConvId.value = id
  error.value = ''
  try {
    messages.value = await api<MessageItem[]>(`/api/v1/qa/conversations/${id}/messages`)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '加载消息失败'
  }
}

async function newConversation() {
  error.value = ''
  try {
    const conv = await api<Conversation>('/api/v1/qa/conversations', {
      method: 'POST',
      body: JSON.stringify({ title: '新对话', scope_filter: effectiveScope.value }),
    })
    conversations.value = [conv, ...conversations.value]
    activeConvId.value = conv.id
    messages.value = []
    return conv.id
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '创建会话失败'
    return null
  }
}

async function deleteConversation(id: string) {
  try {
    await api(`/api/v1/qa/conversations/${id}`, { method: 'DELETE' })
    conversations.value = conversations.value.filter((c) => c.id !== id)
    if (activeConvId.value === id) {
      activeConvId.value = null
      messages.value = []
      if (conversations.value.length) await selectConversation(conversations.value[0].id)
    }
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '删除会话失败'
  }
}

function stopStream() {
  abortCtrl?.abort()
  abortCtrl = null
  streaming.value = false
}

async function send() {
  const q = question.value.trim()
  if (!q || streaming.value) return
  error.value = ''
  notice.value = ''

  let convId = activeConvId.value
  if (!convId) {
    convId = await newConversation()
    if (!convId) return
  }

  question.value = ''
  messages.value.push({
    id: `u-${Date.now()}`,
    role: 'user',
    content_md: q,
    citations: [],
    is_no_answer: false,
    feedback: null,
  })
  const assistant: MessageItem = {
    id: `a-${Date.now()}`,
    role: 'assistant',
    content_md: '',
    citations: [],
    is_no_answer: false,
    feedback: null,
  }
  messages.value.push(assistant)

  abortCtrl = new AbortController()
  streaming.value = true
  try {
    await postSSE(
      `/api/v1/qa/conversations/${convId}/messages`,
      { question: q, allow_general_fallback: allowFallback.value, scope_filter: effectiveScope.value },
      ({ event, data }) => {
        if (event === 'meta') {
          const meta = data as {
            message_id?: string
            is_no_answer?: boolean
            used_general_fallback?: boolean
            has_stale?: boolean
            redacted_count?: number
            debug_trace?: DebugTrace
            degrade_reason?: string
          }
          if (meta.message_id) assistant.id = meta.message_id
          assistant.is_no_answer = Boolean(meta.is_no_answer)
          assistant.used_general_fallback = Boolean(meta.used_general_fallback)
          assistant.has_stale = Boolean(meta.has_stale)
          if (meta.redacted_count) assistant.redacted_count = meta.redacted_count
          if (meta.debug_trace) assistant.debug_trace = meta.debug_trace
          assistant.degrade_reason = meta.degrade_reason
        } else if (event === 'citations') {
          assistant.citations = Array.isArray(data) ? (data as Citation[]) : []
        } else if (event === 'delta') {
          const payload = data as { content?: string }
          if (payload?.content) assistant.content_md += payload.content
        } else if (event === 'error') {
          const payload = data as { message?: string }
          error.value = payload?.message || '生成失败'
        }
      },
      abortCtrl.signal,
    )
    const conv = conversations.value.find((c) => c.id === convId)
    if (conv && conv.title === '新对话') {
      conv.title = q.slice(0, 40)
    }
  } catch (err) {
    if ((err as Error)?.name !== 'AbortError') {
      error.value = err instanceof ApiClientError ? err.message : '问答请求失败'
    }
  } finally {
    streaming.value = false
    abortCtrl = null
  }
}

async function sendFeedback(item: MessageItem, feedback: 'up' | 'down') {
  try {
    await api(`/api/v1/qa/messages/${item.id}/feedback`, {
      method: 'POST',
      body: JSON.stringify({ feedback }),
    })
    item.feedback = feedback
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '提交反馈失败'
  }
}

async function saveAsNote(item: MessageItem) {
  if (!props.currentSpaceId) {
    error.value = '请先进入某个空间后再另存为笔记'
    return
  }
  try {
    const doc = await api<{ id: string }>(`/api/v1/spaces/${props.currentSpaceId}/documents`, {
      method: 'POST',
      body: JSON.stringify({
        is_folder: false,
        title: `AI 问答沉淀 ${new Date().toISOString().slice(0, 10)}`,
        doc_type: 'faq',
        content_md: item.content_md,
      }),
    })
    notice.value = '已保存为新 FAQ 草稿'
    emit('savedNote', doc.id)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '另存为笔记失败'
  }
}

async function requestMissingDoc(itemIndex: number) {
  if (!props.currentSpaceId) {
    error.value = '请先进入某个空间后再发起求补档'
    return
  }
  let q = ''
  for (let i = itemIndex - 1; i >= 0; i--) {
    if (messages.value[i].role === 'user') {
      q = messages.value[i].content_md.trim()
      break
    }
  }
  if (!q) q = 'AI 未命中问题补档'
  try {
    await api(`/api/v1/spaces/${props.currentSpaceId}/doc-requests`, {
      method: 'POST',
      body: JSON.stringify({ title: q.slice(0, 80), description: `来自 AI 问答无依据拒答：${q}` }),
    })
    notice.value = '已一键发起求补档需求'
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '发起求补档失败'
  }
}

function retryWithFallback(itemIndex: number) {
  let q = ''
  for (let i = itemIndex - 1; i >= 0; i--) {
    if (messages.value[i].role === 'user') {
      q = messages.value[i].content_md.trim()
      break
    }
  }
  if (!q) return
  allowFallback.value = true
  question.value = q
  void send()
}

watch(
  () => props.initialQuestion,
  (val) => {
    if (val && val.trim()) {
      question.value = val.trim()
      emit('consumedQuestion')
      void send()
    }
  },
)

onMounted(() => void loadConversations())
</script>

<template>
  <div class="qa-shell" :class="{ full: !compact }">
    <aside v-if="!compact" class="conv-list">
      <button type="button" class="new-btn" @click="newConversation">
        <Plus :size="14" />
        新建会话
      </button>
      <div
        v-for="conv in conversations"
        :key="conv.id"
        class="conv-item"
        :class="{ active: conv.id === activeConvId }"
        @click="selectConversation(conv.id)"
      >
        <span class="conv-title">{{ conv.title }}</span>
        <button type="button" class="del-btn" title="删除会话" @click.stop="deleteConversation(conv.id)">
          <Trash2 :size="13" />
        </button>
      </div>
    </aside>

    <section class="qa-main">
      <div class="qa-tabs">
        <button type="button" :class="{ active: rightTab === 'chat' }" @click="rightTab = 'chat'">AI 问答</button>
        <button type="button" :class="{ active: rightTab === 'inspector' }" @click="rightTab = 'inspector'">RAG Inspector</button>
      </div>

      <div v-if="rightTab === 'inspector'" class="inspector">
        <p v-if="!latestTrace" class="qa-empty">发起一次提问后，此处将展示 Query 召回模式、阈值截断统计与各候选分块的向量 / 词法 / RRF / Rerank 分数条。</p>
        <template v-else>
          <div class="insp-meta">
            <div><strong>Query：</strong>{{ latestTrace.raw_query }}</div>
            <div>
              <span class="flag info">{{ latestTrace.mode }}</span>
              <span v-if="latestTrace.used_reranker" class="flag ok">Reranker</span>
              <span v-if="latestTrace.degraded" class="flag warn">已降级</span>
            </div>
            <div class="muted-small">
              召回 {{ latestTrace.retrieved_count }} · 过滤截断 {{ latestTrace.filtered_count }} · 阈值 {{ latestTrace.min_confidence }}
            </div>
          </div>
          <div v-if="!latestTrace.candidates.length" class="muted-small">未命中任何候选分块。</div>
          <div v-for="cand in latestTrace.candidates" :key="cand.chunk_id" class="insp-card">
            <button type="button" class="insp-link" @click="emit('openDoc', cand.doc_id)">{{ cand.title }}</button>
            <div class="muted-small">{{ cand.heading_path }}</div>
            <div class="score-bars">
              <div class="sb"><span>Vec</span><div class="bar"><div :style="{ width: `${Math.min(100, Math.round(cand.vec_score * 100))}%` }" /></div><em>{{ cand.vec_score.toFixed(2) }}</em></div>
              <div class="sb"><span>Lex</span><div class="bar"><div class="lex" :style="{ width: `${Math.min(100, Math.round(cand.lex_score * 100))}%` }" /></div><em>{{ cand.lex_score.toFixed(2) }}</em></div>
              <div v-if="cand.rerank_score !== undefined" class="sb"><span>RRk</span><div class="bar"><div class="rrk" :style="{ width: `${Math.min(100, Math.round(cand.rerank_score * 100))}%` }" /></div><em>{{ cand.rerank_score.toFixed(2) }}</em></div>
            </div>
            <p class="insp-snip">{{ cand.snippet }}</p>
          </div>
        </template>
      </div>

      <template v-else>
      <div class="scope-bar">
        <button
          v-for="opt in scopeOptions"
          :key="opt.id"
          type="button"
          class="scope-chip"
          :class="{ active: scope === opt.id }"
          :disabled="(opt.id === 'doc' && !currentDocId) || (opt.id === 'space' && !currentSpaceId)"
          @click="scope = opt.id"
        >
          {{ opt.label }}
        </button>
        <button v-if="compact" type="button" class="scope-chip" title="新建会话" @click="newConversation">
          <Plus :size="12" />
        </button>
      </div>

      <div class="msg-list">
        <div v-if="!messages.length" class="qa-empty">
          <Bot :size="24" />
          <p>严格基于有权限的知识库文档作答，无依据时诚实拒答。</p>
        </div>
        <article v-for="(item, idx) in messages" :key="item.id" class="msg" :class="item.role">
          <template v-if="item.role === 'user'">
            <div class="user-bubble">{{ item.content_md }}</div>
          </template>
          <template v-else>
            <div class="asst-flags">
              <span v-if="item.is_no_answer" class="flag warn">未检索到可靠依据</span>
              <span v-else-if="item.used_general_fallback" class="flag info">通用技术知识补充</span>
              <span v-else class="flag ok">库内依据</span>
              <span v-if="item.has_stale" class="flag warn">含超期文档</span>
              <span v-if="item.redacted_count" class="flag info">云端脱敏 {{ item.redacted_count }} 处</span>
            </div>
            <p v-if="item.degrade_reason" class="degrade-note">{{ item.degrade_reason }}</p>
            <MarkdownPreview :source="item.content_md || (streaming ? '思考中…' : '')" />
            <div v-if="item.is_no_answer && !streaming" class="no-answer-guide">
              <button type="button" class="guide-btn" @click="retryWithFallback(idx)">开启通用知识补充并重试</button>
              <button v-if="currentSpaceId" type="button" class="guide-btn" @click="requestMissingDoc(idx)">
                <FileQuestion :size="12" />
                一键发起求补档
              </button>
            </div>
            <div v-if="item.citations.length" class="citations">
              <button
                v-for="cit in item.citations"
                :key="cit.index"
                type="button"
                class="cit-card"
                @click="emit('openDoc', cit.doc_id)"
              >
                <div class="cit-head">
                  <strong>[{{ cit.index }}] {{ cit.title }}</strong>
                  <span v-if="cit.stale_warning" class="cit-stale">过期</span>
                  <ExternalLink :size="12" />
                </div>
                <span class="cit-path">{{ cit.heading_path }} · {{ cit.score.toFixed(2) }}</span>
              </button>
            </div>
            <div v-if="item.content_md" class="msg-actions">
              <button type="button" :class="{ active: item.feedback === 'up' }" title="有帮助" @click="sendFeedback(item, 'up')">
                <ThumbsUp :size="13" />
              </button>
              <button type="button" :class="{ active: item.feedback === 'down' }" title="无帮助" @click="sendFeedback(item, 'down')">
                <ThumbsDown :size="13" />
              </button>
              <button v-if="currentSpaceId" type="button" title="另存为 FAQ 草稿" @click="saveAsNote(item)">
                <FilePlus2 :size="13" />
                另存为 FAQ
              </button>
              <button v-if="currentSpaceId && item.feedback === 'down'" type="button" title="针对此回答发起求补档" @click="requestMissingDoc(idx)">
                <FileQuestion :size="13" />
                求补档
              </button>
            </div>
          </template>
        </article>
      </div>

      <p v-if="error" class="qa-error">{{ error }}</p>
      <p v-if="notice" class="qa-notice">{{ notice }}</p>

      <form class="qa-input" @submit.prevent="send">
        <label class="fallback-toggle">
          <input v-model="allowFallback" type="checkbox" />
          无依据时允许通用知识补充
        </label>
        <div class="input-row">
          <textarea
            v-model="question"
            rows="2"
            placeholder="提问报错码、接口或架构问题… (Enter 发送)"
            @keydown.enter.exact.prevent="send"
          />
          <button v-if="streaming" type="button" class="send-btn stop" title="停止生成" @click="stopStream">
            <Square :size="14" />
          </button>
          <button v-else type="submit" class="send-btn" :disabled="!question.trim()" title="发送">
            <Send :size="14" />
          </button>
        </div>
      </form>
      </template>
    </section>
  </div>
</template>

<style scoped>
.qa-shell { display: grid; height: 100%; min-height: 0; }
.qa-shell.full { grid-template-columns: 240px minmax(0, 1fr); }
.conv-list { border-right: 1px solid var(--border-subtle); background: var(--bg-surface); padding: 12px; display: grid; align-content: start; gap: 6px; overflow: auto; }
.new-btn { display: inline-flex; align-items: center; justify-content: center; gap: 6px; border: 1px solid var(--accent-primary); background: color-mix(in srgb, var(--accent-primary) 14%, transparent); color: var(--accent-primary); border-radius: 8px; padding: 7px 10px; cursor: pointer; font-size: 13px; }
.conv-item { display: flex; align-items: center; gap: 6px; padding: 7px 8px; border-radius: 8px; cursor: pointer; font-size: 13px; border: 1px solid transparent; }
.conv-item:hover { background: var(--bg-elevated); }
.conv-item.active { background: var(--bg-elevated); border-color: color-mix(in srgb, var(--accent-primary) 35%, transparent); }
.conv-title { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.del-btn { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; padding: 2px; }
.qa-main { display: grid; grid-template-rows: auto auto minmax(0, 1fr) auto auto auto; min-height: 0; gap: 8px; }
.qa-tabs { display: grid; grid-template-columns: 1fr 1fr; gap: 4px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 2px; }
.qa-tabs button { border: 0; background: transparent; color: var(--text-muted); border-radius: 6px; padding: 4px 8px; font-size: 12px; cursor: pointer; }
.qa-tabs button.active { background: var(--bg-surface); color: var(--text-primary); font-weight: 600; }
.inspector { grid-row: 2 / -1; overflow: auto; display: grid; align-content: start; gap: 8px; padding-right: 4px; }
.insp-meta, .insp-card { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 8px 10px; display: grid; gap: 5px; font-size: 12px; }
.insp-link { border: 0; background: transparent; color: var(--accent-primary); text-align: left; padding: 0; font-weight: 600; cursor: pointer; font-size: 12px; }
.muted-small { font-size: 11px; color: var(--text-muted); }
.score-bars { display: grid; gap: 3px; }
.sb { display: grid; grid-template-columns: 28px minmax(0, 1fr) 34px; align-items: center; gap: 6px; font-size: 10px; color: var(--text-muted); }
.sb .bar { height: 6px; background: var(--bg-elevated); border-radius: 999px; overflow: hidden; }
.sb .bar > div { height: 100%; background: var(--accent-primary); }
.sb .bar > div.lex { background: var(--accent-success); }
.sb .bar > div.rrk { background: var(--accent-warning); }
.sb em { font-style: normal; text-align: right; }
.insp-snip { margin: 0; font-size: 11px; color: var(--text-muted); line-height: 1.4; }
.scope-bar { display: flex; gap: 4px; flex-wrap: wrap; }
.scope-chip { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-muted); border-radius: 999px; padding: 3px 9px; font-size: 12px; cursor: pointer; }
.scope-chip.active { border-color: var(--accent-primary); color: var(--accent-primary); }
.scope-chip:disabled { opacity: 0.45; cursor: not-allowed; }
.msg-list { overflow: auto; display: grid; gap: 12px; align-content: start; padding-right: 4px; }
.qa-empty { text-align: center; color: var(--text-muted); font-size: 13px; padding: 36px 12px; display: grid; gap: 8px; justify-items: center; }
.user-bubble { background: color-mix(in srgb, var(--accent-primary) 18%, transparent); border: 1px solid color-mix(in srgb, var(--accent-primary) 35%, transparent); border-radius: 10px; padding: 8px 12px; font-size: 13px; white-space: pre-wrap; }
.msg.assistant { background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 10px 12px; display: grid; gap: 8px; min-width: 0; }
.asst-flags { display: flex; gap: 6px; flex-wrap: wrap; }
.flag { font-size: 11px; border-radius: 999px; padding: 1px 8px; }
.flag.ok { background: color-mix(in srgb, var(--accent-success) 18%, transparent); color: var(--accent-success); }
.flag.warn { background: color-mix(in srgb, var(--accent-warning) 18%, transparent); color: var(--accent-warning); }
.flag.info { background: color-mix(in srgb, var(--accent-primary) 18%, transparent); color: var(--accent-primary); }
.degrade-note { margin: 0; font-size: 11px; color: var(--accent-warning); }
.citations { display: grid; gap: 6px; }
.cit-card { border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 8px; padding: 6px 10px; text-align: left; cursor: pointer; display: grid; gap: 2px; }
.cit-card:hover { border-color: var(--accent-primary); }
.cit-head { display: flex; align-items: center; gap: 6px; font-size: 12px; }
.cit-head strong { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.cit-stale { color: var(--accent-warning); font-size: 11px; }
.cit-path { font-size: 11px; color: var(--text-muted); }
.msg-actions { display: flex; gap: 6px; flex-wrap: wrap; }
.no-answer-guide { display: flex; gap: 6px; flex-wrap: wrap; }
.guide-btn { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--accent-warning); background: color-mix(in srgb, var(--accent-warning) 12%, transparent); color: var(--accent-warning); border-radius: 6px; padding: 4px 8px; font-size: 11px; cursor: pointer; }
.msg-actions button { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-muted); border-radius: 6px; padding: 3px 7px; font-size: 11px; cursor: pointer; }
.msg-actions button.active { color: var(--accent-primary); border-color: var(--accent-primary); }
.qa-error { margin: 0; color: #f87171; font-size: 12px; }
.qa-notice { margin: 0; color: var(--accent-success); font-size: 12px; }
.qa-input { display: grid; gap: 6px; border-top: 1px solid var(--border-subtle); padding-top: 8px; }
.fallback-toggle { display: flex; align-items: center; gap: 6px; font-size: 12px; color: var(--text-muted); }
.input-row { display: flex; gap: 6px; align-items: flex-end; }
.input-row textarea { flex: 1; resize: none; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; font-size: 13px; outline: none; font-family: inherit; }
.send-btn { width: 36px; height: 36px; border: 0; border-radius: 8px; background: var(--accent-primary); color: #fff; cursor: pointer; display: grid; place-items: center; flex-shrink: 0; }
.send-btn.stop { background: #ef4444; }
.send-btn:disabled { opacity: 0.45; cursor: not-allowed; }
@media (max-width: 820px) {
  .qa-shell.full { grid-template-columns: 1fr; }
  .conv-list { max-height: 160px; border-right: 0; border-bottom: 1px solid var(--border-subtle); }
}
</style>
