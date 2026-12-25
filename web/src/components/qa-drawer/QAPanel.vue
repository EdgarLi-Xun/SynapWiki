<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { Bot, Download, ExternalLink, FilePlus2, FileQuestion, Maximize2, MessageSquare, PanelLeft, PanelLeftClose, PanelRightClose, Plus, SearchCheck, Send, Sparkles, Square, ThumbsDown, ThumbsUp, Trash2, Users, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { postSSE } from '../../lib/sse'
import { useSpaceStore } from '../../stores/space'
import MarkdownPreview from '../editor/MarkdownPreview.vue'
import TeamSyncModal from '../modals/TeamSyncModal.vue'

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
  spaceName?: string
  currentDocId?: string
  currentView?: string
  initialQuestion?: string
  initialTab?: 'chat' | 'inspector'
}>()

const emit = defineEmits<{
  openDoc: [docId: string]
  savedNote: [docId: string]
  consumedQuestion: []
  collapse: []
  exportDoc: []
  tabChange: [tab: 'chat' | 'inspector']
}>()

const spaces = useSpaceStore()
const conversations = ref<Conversation[]>([])
const activeConvId = ref<string | null>(null)
const messages = ref<MessageItem[]>([])
const syncOpen = ref(false)
const syncKind = ref<'qa_conversation' | 'qa_message'>('qa_message')
const syncSourceId = ref<string | undefined>(undefined)
const syncDefaultTitle = ref('')

function openConvTeamSync() {
  if (!activeConvId.value) return
  syncKind.value = 'qa_conversation'
  syncSourceId.value = activeConvId.value
  syncDefaultTitle.value = activeConvTitle.value || 'AI 问答会话沉淀'
  syncOpen.value = true
}

function openMsgTeamSync(item: MessageItem, idx: number) {
  let q = ''
  for (let i = idx - 1; i >= 0; i--) {
    if (messages.value[i].role === 'user') {
      q = messages.value[i].content_md.trim()
      break
    }
  }
  syncKind.value = 'qa_message'
  syncSourceId.value = item.id
  syncDefaultTitle.value = q ? q.slice(0, 48) : `AI 问答沉淀 ${new Date().toISOString().slice(0, 10)}`
  syncOpen.value = true
}

function isPersistedMessage(item: MessageItem): boolean {
  return !item.id.startsWith('a-') && !item.id.startsWith('u-')
}
const rightTab = ref<'chat' | 'inspector'>(props.initialTab ?? 'chat')
const inspectorExpanded = ref(false)
const convSidebarOpen = ref(true)
const mobileConvOpen = ref(false)
const msgListRef = ref<HTMLElement | null>(null)
const activeConvTitle = computed(() => conversations.value.find((c) => c.id === activeConvId.value)?.title ?? '')

function setRightTab(tab: 'chat' | 'inspector') {
  rightTab.value = tab
  emit('tabChange', tab)
}

function closeConvSidebar() {
  if (mobileConvOpen.value) {
    mobileConvOpen.value = false
    return
  }
  convSidebarOpen.value = false
}

function scrollToBottom(force = false) {
  void nextTick(() => {
    const el = msgListRef.value
    if (!el) return
    if (force || el.scrollHeight - el.scrollTop - el.clientHeight < 140) {
      el.scrollTop = el.scrollHeight
    }
  })
}
const latestTrace = computed<DebugTrace | null>(() => {
  for (let i = messages.value.length - 1; i >= 0; i--) {
    const t = messages.value[i].debug_trace
    if (t) return t
  }
  return null
})
const question = ref('')
const textareaRef = ref<HTMLTextAreaElement | null>(null)
const scope = ref<ScopeMode>(props.currentSpaceId ? 'space' : 'all')
const userPickedScope = ref(false)
const allowFallback = ref(false)

function selectScope(id: ScopeMode) {
  userPickedScope.value = true
  scope.value = id
}
const streaming = ref(false)
const error = ref('')
const notice = ref('')
let abortCtrl: AbortController | null = null

const hasAssistantMessage = computed(() =>
  messages.value.some((m) => m.role === 'assistant' && Boolean(m.content_md.trim())),
)
const hasUserMessage = computed(() => messages.value.some((m) => m.role === 'user'))

const starterPrompts = computed<string[]>(() => {
  switch (props.currentView) {
    case 'faq':
      return ['总结常见报错码的排查流程', '生成一条标准排障 FAQ 模板', '列出最近变更可能引发的故障']
    case 'rfc':
      return ['提炼关键架构方案与权衡', '梳理现有 RFC 中的核心风险', '生成一份技术方案评审清单']
    case 'tech_doc':
      return ['总结当前空间的核心部署步骤', '汇总环境配置与依赖说明', '查找接口鉴权相关规范']
    case 'blog':
      return ['汇总可供分享的技术主题', '提炼一篇实践复盘文章提纲', '检查内容中需要脱敏的敏感点']
    case 'roadmap':
      return ['概括当前路线图的关键阶段', '推荐优先掌握的核心前置知识', '生成本周学习打卡计划']
    default:
      return [
        '总结当前知识库的核心主题',
        '帮我快速检索报错或配置问题',
        '列出值得补档的高频盲区',
        '梳理文档中可能过期的配置或依赖',
      ]
  }
})

function applyStarter(prompt: string) {
  question.value = prompt
  textareaRef.value?.focus()
}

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
  mobileConvOpen.value = false
  error.value = ''
  try {
    messages.value = await api<MessageItem[]>(`/api/v1/qa/conversations/${id}/messages`)
    scrollToBottom(true)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '加载消息失败'
  }
}

async function newConversation() {
  error.value = ''
  mobileConvOpen.value = false
  try {
    const conv = await api<Conversation>('/api/v1/qa/conversations', {
      method: 'POST',
      body: JSON.stringify({ title: '新对话', scope_filter: effectiveScope.value }),
    })
    conversations.value = [conv, ...conversations.value]
    activeConvId.value = conv.id
    messages.value = []
    void nextTick(() => textareaRef.value?.focus())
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
  scrollToBottom(true)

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
          if (payload?.content) {
            assistant.content_md += payload.content
            scrollToBottom(false)
          }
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

watch(
  () => props.initialTab,
  (val) => {
    if (val && val !== rightTab.value) rightTab.value = val
  },
)

watch(
  () => props.currentSpaceId,
  (next) => {
    if (next && !userPickedScope.value && scope.value === 'all') {
      scope.value = 'space'
    } else if (!next && scope.value === 'space') {
      scope.value = 'all'
    }
  },
)

onMounted(() => void loadConversations())
</script>

<template>
  <div class="qa-shell" :class="{ full: !compact, 'sidebar-hidden': !compact && !convSidebarOpen }">
    <div v-if="!compact && mobileConvOpen" class="conv-backdrop" @click="mobileConvOpen = false" />
    <aside v-if="!compact && (convSidebarOpen || mobileConvOpen)" class="conv-list" :class="{ 'mobile-open': mobileConvOpen }">
      <div class="conv-head">
        <div class="conv-head-title">
          <span>历史会话</span>
          <span v-if="conversations.length" class="conv-count">{{ conversations.length }}</span>
        </div>
        <button type="button" class="win-btn conv-collapse-btn" title="收起会话栏" aria-label="收起会话栏" @click="closeConvSidebar">
          <X v-if="mobileConvOpen" :size="14" />
          <PanelLeftClose v-else :size="14" />
        </button>
      </div>
      <button type="button" class="new-btn" @click="newConversation">
        <Plus :size="14" />
        新建会话
      </button>
      <div class="conv-scroll">
        <div v-if="!conversations.length" class="conv-empty">
          <MessageSquare :size="18" />
          <span>暂无历史会话</span>
          <small>发起提问后将自动保存</small>
        </div>
        <div
          v-for="conv in conversations"
          :key="conv.id"
          class="conv-item"
          :class="{ active: conv.id === activeConvId }"
          @click="selectConversation(conv.id)"
        >
          <MessageSquare :size="13" class="conv-icon" />
          <span class="conv-title">{{ conv.title }}</span>
          <button type="button" class="del-btn" title="删除会话" aria-label="删除会话" @click.stop="deleteConversation(conv.id)">
            <Trash2 :size="13" />
          </button>
        </div>
      </div>
    </aside>

    <section class="qa-main">
      <div class="qa-tabs">
        <button
          v-if="!compact && !convSidebarOpen"
          type="button"
          class="win-btn sidebar-open-btn desktop-only-btn"
          title="展开会话栏"
          aria-label="展开会话栏"
          @click="convSidebarOpen = true"
        >
          <PanelLeft :size="15" />
        </button>
        <button
          v-if="!compact"
          type="button"
          class="win-btn sidebar-open-btn mobile-only-btn"
          title="历史会话"
          aria-label="历史会话"
          @click="mobileConvOpen = !mobileConvOpen"
        >
          <PanelLeft :size="15" />
        </button>
        <div class="qa-tab-group" role="tablist" aria-label="问答面板视图">
          <button type="button" role="tab" :aria-selected="rightTab === 'chat'" class="qa-tab" :class="{ active: rightTab === 'chat' }" @click="setRightTab('chat')">
            <Sparkles :size="13" />
            AI 问答
          </button>
          <button type="button" role="tab" :aria-selected="rightTab === 'inspector'" class="qa-tab" :class="{ active: rightTab === 'inspector' }" @click="setRightTab('inspector')">
            <SearchCheck :size="13" />
            RAG Inspector
          </button>
        </div>
        <div v-if="!compact" class="qa-tabs-meta">
          <span v-if="activeConvTitle && rightTab === 'chat'" class="active-conv-pill" :title="activeConvTitle">{{ activeConvTitle }}</span>
          <button
            v-if="spaces.hasWritableTeam && activeConvId && messages.length && rightTab === 'chat'"
            type="button"
            class="tabs-new-btn"
            title="将整段问答会话同步到团队空间"
            @click="openConvTeamSync"
          >
            <Users :size="13" />
            <span>同步会话到团队</span>
          </button>
          <button v-if="!convSidebarOpen" type="button" class="tabs-new-btn" @click="newConversation">
            <Plus :size="13" />
            <span>新对话</span>
          </button>
        </div>
        <div v-if="compact" class="qa-win-actions">
          <button
            v-if="spaces.hasWritableTeam && activeConvId && messages.length && rightTab === 'chat'"
            type="button"
            class="win-btn"
            title="同步整段会话到团队空间"
            @click="openConvTeamSync"
          >
            <Users :size="13" />
          </button>
          <RouterLink to="/app/qa" class="win-btn" title="独立全页问答"><Maximize2 :size="13" /></RouterLink>
          <button type="button" class="win-btn" title="收起侧栏" @click="emit('collapse')"><PanelRightClose :size="14" /></button>
        </div>
      </div>

      <div v-if="rightTab === 'inspector'" class="inspector" :class="{ 'inspector-wide': compact && inspectorExpanded }">
        <div class="inspector-inner">
          <div class="insp-head">
            <div class="insp-head-title">
              <strong>RAG 检索透视</strong>
              <span v-if="!compact" class="insp-sub">查看混合检索召回、阈值截断与各候选分块得分明细</span>
            </div>
            <button v-if="compact" type="button" class="insp-toggle" @click="inspectorExpanded = !inspectorExpanded">
              <Maximize2 :size="12" />
              {{ inspectorExpanded ? '收起全宽' : '展开全宽' }}
            </button>
          </div>
          <div v-if="!latestTrace" class="insp-empty-card">
            <div class="qa-empty-icon">
              <SearchCheck :size="22" />
            </div>
            <strong>等待检索轨迹</strong>
            <p>发起一次提问后，此处将展示 Query 召回模式、阈值截断统计与各候选分块的向量 / 词法 / RRF / Rerank 分数条。</p>
            <button v-if="!compact" type="button" class="insp-back-btn" @click="setRightTab('chat')">
              <Sparkles :size="13" />
              返回问答发起提问
            </button>
          </div>
          <template v-else>
            <div class="insp-meta">
              <div class="insp-query-row">
                <span class="insp-query-label">Query</span>
                <strong>{{ latestTrace.raw_query }}</strong>
              </div>
              <div class="insp-flag-row">
                <span class="flag info">{{ latestTrace.mode }}</span>
                <span v-if="latestTrace.used_reranker" class="flag ok">Reranker</span>
                <span v-if="latestTrace.degraded" class="flag warn">已降级</span>
              </div>
              <div class="insp-stats">
                <div class="insp-stat"><span>召回候选</span><strong>{{ latestTrace.retrieved_count }}</strong></div>
                <div class="insp-stat"><span>过滤截断</span><strong>{{ latestTrace.filtered_count }}</strong></div>
                <div class="insp-stat"><span>置信阈值</span><strong>{{ latestTrace.min_confidence }}</strong></div>
              </div>
            </div>
            <div v-if="!latestTrace.candidates.length" class="insp-empty-card compact-empty">未命中任何候选分块。</div>
            <div v-else class="insp-grid">
              <div v-for="cand in latestTrace.candidates" :key="cand.chunk_id" class="insp-card">
                <button type="button" class="insp-link" @click="emit('openDoc', cand.doc_id)">
                  <span>{{ cand.title }}</span>
                  <ExternalLink :size="12" />
                </button>
                <div class="muted-small">{{ cand.heading_path }}</div>
                <div class="score-bars">
                  <div class="sb"><span>Vec</span><div class="bar"><div :style="{ width: `${Math.min(100, Math.round(cand.vec_score * 100))}%` }" /></div><em>{{ cand.vec_score.toFixed(2) }}</em></div>
                  <div class="sb"><span>Lex</span><div class="bar"><div class="lex" :style="{ width: `${Math.min(100, Math.round(cand.lex_score * 100))}%` }" /></div><em>{{ cand.lex_score.toFixed(2) }}</em></div>
                  <div v-if="cand.rerank_score !== undefined" class="sb"><span>RRk</span><div class="bar"><div class="rrk" :style="{ width: `${Math.min(100, Math.round(cand.rerank_score * 100))}%` }" /></div><em>{{ cand.rerank_score.toFixed(2) }}</em></div>
                </div>
                <p class="insp-snip">{{ cand.snippet }}</p>
              </div>
            </div>
          </template>
        </div>
      </div>

      <template v-else>
      <div v-if="compact" class="scope-bar">
        <div class="scope-pills">
          <button
            v-for="opt in scopeOptions"
            :key="opt.id"
            type="button"
            class="scope-chip"
            :class="{ active: scope === opt.id }"
            :disabled="(opt.id === 'doc' && !currentDocId) || (opt.id === 'space' && !currentSpaceId)"
            @click="selectScope(opt.id)"
          >
            {{ opt.label }}
          </button>
        </div>
        <button type="button" class="scope-new-btn" title="新建会话" aria-label="新建会话" @click="newConversation">
          <Plus :size="14" />
        </button>
      </div>

      <div ref="msgListRef" class="msg-list">
        <div class="msg-inner">
          <div v-if="!messages.length" class="qa-empty">
            <div class="qa-empty-icon">
              <Bot :size="compact ? 22 : 26" />
            </div>
            <span v-if="!compact && spaceName" class="qa-empty-eyebrow">{{ spaceName }}</span>
            <strong>基于知识库的可信问答</strong>
            <p>严格基于有权限的文档作答，引用片段可一键溯源原文，无依据时诚实拒答。</p>
            <div class="starter-list">
              <button
                v-for="prompt in starterPrompts"
                :key="prompt"
                type="button"
                class="starter-chip"
                @click="applyStarter(prompt)"
              >
                <Sparkles :size="13" class="starter-icon" />
                <span>{{ prompt }}</span>
              </button>
            </div>
          </div>
          <article v-for="(item, idx) in messages" :key="item.id" class="msg" :class="item.role">
            <template v-if="item.role === 'user'">
              <div class="user-bubble">{{ item.content_md }}</div>
            </template>
            <template v-else>
              <div v-if="!compact" class="asst-head">
                <span class="asst-avatar"><Bot :size="13" /></span>
                <span class="asst-name">SynapWiki AI</span>
                <div class="asst-flags">
                  <span v-if="item.is_no_answer" class="flag warn">未检索到可靠依据</span>
                  <span v-else-if="item.used_general_fallback" class="flag info">通用技术知识补充</span>
                  <span v-else class="flag ok">库内依据</span>
                  <span v-if="item.has_stale" class="flag warn">含超期文档</span>
                  <span v-if="item.redacted_count" class="flag info">云端脱敏 {{ item.redacted_count }} 处</span>
                </div>
              </div>
              <div v-else class="asst-flags">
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
                    <span class="cit-index">{{ cit.index }}</span>
                    <strong>{{ cit.title }}</strong>
                    <span v-if="cit.stale_warning" class="cit-stale">过期</span>
                    <ExternalLink :size="12" class="cit-ext" />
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
                <button
                  v-if="spaces.hasWritableTeam && isPersistedMessage(item) && !streaming"
                  type="button"
                  title="同步此回答到团队空间"
                  @click="openMsgTeamSync(item, idx)"
                >
                  <Users :size="13" />
                  同步到团队
                </button>
                <button v-if="currentSpaceId && item.feedback === 'down'" type="button" title="针对此回答发起求补档" @click="requestMissingDoc(idx)">
                  <FileQuestion :size="13" />
                  求补档
                </button>
              </div>
            </template>
          </article>
        </div>
      </div>

      <p v-if="error" class="qa-error">{{ error }}</p>
      <p v-if="notice" class="qa-notice">{{ notice }}</p>

      <form class="qa-input" @submit.prevent="send">
        <template v-if="compact">
          <div class="qa-input-meta">
            <button
              type="button"
              class="fallback-switch"
              role="switch"
              :aria-checked="allowFallback"
              :class="{ on: allowFallback }"
              @click="allowFallback = !allowFallback"
            >
              <span class="switch-track"><span class="switch-thumb" /></span>
              <span>无依据时允许通用知识补充</span>
            </button>
            <span class="input-hint">Enter 发送</span>
          </div>
          <div class="composer">
            <textarea
              ref="textareaRef"
              v-model="question"
              rows="2"
              placeholder="提问报错码、接口或架构问题…"
              @keydown.enter.exact.prevent="send"
            />
            <button v-if="streaming" type="button" class="send-btn stop" title="停止生成" @click="stopStream">
              <Square :size="13" />
            </button>
            <button v-else type="submit" class="send-btn" :disabled="!question.trim()" title="发送">
              <Send :size="14" />
            </button>
          </div>
          <div class="qa-quick-foot">
            <button
              type="button"
              class="quick-btn"
              :disabled="!currentSpaceId || !hasAssistantMessage"
              @click="messages.length && messages[messages.length - 1].role === 'assistant' ? saveAsNote(messages[messages.length - 1]) : undefined"
            >
              <FilePlus2 :size="12" />
              保存为 FAQ
            </button>
            <button
              type="button"
              class="quick-btn"
              :disabled="!currentSpaceId || !hasUserMessage"
              @click="requestMissingDoc(messages.length)"
            >
              <FileQuestion :size="12" />
              求补档
            </button>
            <button type="button" class="quick-btn" :disabled="!currentSpaceId && !currentDocId" @click="emit('exportDoc')">
              <Download :size="12" />
              导出
            </button>
          </div>
        </template>
        <div v-else class="qa-input-inner">
          <div class="full-composer-top">
            <div class="scope-pills">
              <button
                v-for="opt in scopeOptions"
                :key="opt.id"
                type="button"
                class="scope-chip"
                :class="{ active: scope === opt.id }"
                :disabled="(opt.id === 'doc' && !currentDocId) || (opt.id === 'space' && !currentSpaceId)"
                :title="opt.id === 'space' && spaceName ? `当前空间：${spaceName}` : undefined"
                @click="selectScope(opt.id)"
              >
                {{ opt.label }}
              </button>
            </div>
            <span v-if="scope === 'space' && spaceName" class="scope-space-hint">{{ spaceName }}</span>
          </div>
          <div class="composer full-composer">
            <textarea
              ref="textareaRef"
              v-model="question"
              rows="2"
              placeholder="输入报错码、接口规范、配置细节或架构问题，支持多轮追问…"
              @keydown.enter.exact.prevent="send"
            />
            <div class="composer-bar">
              <button
                type="button"
                class="fallback-switch"
                role="switch"
                :aria-checked="allowFallback"
                :class="{ on: allowFallback }"
                @click="allowFallback = !allowFallback"
              >
                <span class="switch-track"><span class="switch-thumb" /></span>
                <span>无依据时允许通用知识补充</span>
              </button>
              <div class="composer-actions">
                <span class="input-hint">Enter 发送 · Shift+Enter 换行</span>
                <button v-if="streaming" type="button" class="send-btn stop" title="停止生成" @click="stopStream">
                  <Square :size="13" />
                </button>
                <button v-else type="submit" class="send-btn" :disabled="!question.trim()" title="发送">
                  <Send :size="14" />
                </button>
              </div>
            </div>
          </div>
          <p class="composer-footnote">回答严格基于有权限的文档生成，点击引用卡片可返回工作台定位原文。</p>
        </div>
      </form>
      </template>
    </section>
    <TeamSyncModal
      :open="syncOpen"
      :source-kind="syncKind"
      :source-id="syncSourceId"
      :default-title="syncDefaultTitle"
      default-doc-type="faq"
      @close="syncOpen = false"
      @synced="notice = '已同步到团队空间'"
      @open-doc="syncOpen = false; emit('openDoc', $event)"
    />
  </div>
</template>

<style scoped>
.qa-shell { display: grid; height: 100%; min-height: 0; position: relative; }
.qa-shell.full { grid-template-columns: 268px minmax(0, 1fr); background: var(--bg-canvas); }
.qa-shell.full.sidebar-hidden { grid-template-columns: minmax(0, 1fr); }
.conv-backdrop { display: none; }
.conv-list {
  border-right: 1px solid var(--border-subtle);
  background: var(--bg-chrome);
  padding: 12px 10px;
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-height: 0;
  overflow: hidden;
}
.conv-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 0 2px 0 4px;
}
.conv-head-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 600;
  color: var(--text-secondary);
}
.conv-count {
  font-size: 10.5px;
  font-weight: 600;
  color: var(--text-muted);
  background: var(--bg-elevated);
  border: 1px solid var(--border-subtle);
  border-radius: 99px;
  padding: 0 6px;
  line-height: 16px;
  font-variant-numeric: tabular-nums;
}
.new-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 34px;
  flex-shrink: 0;
  border: 1px solid color-mix(in srgb, var(--accent-primary) 35%, transparent);
  background: var(--accent-soft);
  color: var(--accent-primary);
  border-radius: var(--radius-sm);
  padding: 0 12px;
  cursor: pointer;
  font-size: 12.5px;
  font-weight: 600;
  transition: background-color 0.14s ease, border-color 0.14s ease, filter 0.14s ease;
}
.new-btn:hover { border-color: var(--accent-primary); filter: brightness(1.04); }
.conv-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 3px;
  padding-right: 2px;
}
.conv-empty {
  display: grid;
  justify-items: center;
  text-align: center;
  gap: 4px;
  padding: 32px 12px;
  color: var(--text-muted);
  font-size: 12px;
}
.conv-empty small { font-size: 11px; opacity: 0.8; }
.conv-item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 9px;
  border-radius: var(--radius-sm);
  cursor: pointer;
  font-size: 12.5px;
  border: 1px solid transparent;
  color: var(--text-secondary);
  transition: background-color 0.12s ease, border-color 0.12s ease, color 0.12s ease;
}
.conv-item:hover { background: var(--bg-elevated); color: var(--text-primary); }
.conv-item.active {
  background: var(--accent-soft);
  border-color: color-mix(in srgb, var(--accent-primary) 28%, transparent);
  color: var(--accent-primary);
  font-weight: 600;
}
.conv-icon { flex-shrink: 0; opacity: 0.65; }
.conv-item.active .conv-icon { opacity: 1; }
.conv-title { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.del-btn {
  border: 0;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  padding: 3px;
  border-radius: var(--radius-xs);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  opacity: 0;
  transition: opacity 0.12s ease, background-color 0.12s ease, color 0.12s ease;
}
.conv-item:hover .del-btn,
.conv-item:focus-within .del-btn,
.conv-item.active .del-btn { opacity: 0.8; }
.del-btn:hover { opacity: 1 !important; color: var(--accent-danger); background: var(--accent-danger-soft); }
.qa-main { display: flex; flex-direction: column; min-height: 0; height: 100%; overflow: hidden; }
.qa-shell.full .qa-main {
  background-color: var(--bg-canvas);
  background-image: var(--canvas-pattern);
  background-size: var(--canvas-pattern-size);
}
.qa-tabs { display: flex; align-items: center; gap: 8px; height: 46px; padding: 0 10px; flex-shrink: 0; border-bottom: 1px solid var(--border-subtle); background: var(--bg-chrome); }
.qa-shell.full .qa-tabs {
  height: 48px;
  padding: 0 16px;
  background: color-mix(in srgb, var(--bg-surface) 88%, var(--bg-canvas));
  backdrop-filter: blur(8px);
  gap: 10px;
}
.qa-tab-group { flex: 1; min-width: 0; display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 3px; padding: 3px; border-radius: var(--radius-sm); background: var(--bg-elevated); border: 1px solid var(--border-subtle); }
.qa-shell.full .qa-tab-group {
  flex: 0 0 auto;
  width: fit-content;
  display: inline-flex;
  align-items: center;
}
.qa-tab { display: inline-flex; align-items: center; justify-content: center; gap: 5px; height: 26px; border: 0; border-radius: var(--radius-xs); background: transparent; color: var(--text-muted); font-size: 12px; font-weight: 500; cursor: pointer; white-space: nowrap; transition: background-color 0.14s ease, color 0.14s ease, box-shadow 0.14s ease; }
.qa-shell.full .qa-tab { height: 27px; padding: 0 13px; }
.qa-tab:hover { color: var(--text-primary); }
.qa-tab.active { color: var(--accent-primary); font-weight: 600; background: var(--bg-surface); box-shadow: var(--shadow-xs); }
.qa-tabs-meta {
  margin-left: auto;
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.active-conv-pill {
  max-width: 280px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12px;
  color: var(--text-muted);
}
.tabs-new-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 28px;
  padding: 0 10px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  transition: border-color 0.12s ease, background-color 0.12s ease, color 0.12s ease;
}
.tabs-new-btn:hover { border-color: var(--accent-primary); background: var(--accent-soft); color: var(--accent-primary); }
.qa-win-actions { display: inline-flex; align-items: center; gap: 2px; flex-shrink: 0; }
.win-btn { width: 26px; height: 26px; border: 0; border-radius: var(--radius-xs); background: transparent; color: var(--text-muted); display: inline-flex; align-items: center; justify-content: center; cursor: pointer; text-decoration: none; transition: background-color 0.12s ease, color 0.12s ease; }
.win-btn:hover { background: var(--bg-elevated); color: var(--text-primary); }
.mobile-only-btn { display: none; }
.inspector { flex: 1; min-height: 0; overflow-y: auto; padding: 12px; }
.qa-shell.full .inspector { padding: 24px 24px 36px; }
.inspector-inner { display: flex; flex-direction: column; gap: 10px; width: 100%; }
.qa-shell.full .inspector-inner { max-width: 960px; margin: 0 auto; gap: 16px; }
.inspector.inspector-wide { position: fixed; inset: 48px 24px 24px 24px; z-index: 95; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 14px; box-shadow: 0 24px 64px rgba(0, 0, 0, 0.5); padding: 20px; }
.insp-head { display: flex; justify-content: space-between; align-items: center; gap: 12px; font-size: 12.5px; }
.insp-head-title { display: grid; gap: 2px; }
.qa-shell.full .insp-head strong { font-size: 17px; font-weight: 700; letter-spacing: -0.015em; }
.insp-sub { font-size: 12.5px; color: var(--text-muted); }
.insp-toggle { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 6px; padding: 3px 8px; font-size: 11px; cursor: pointer; }
.insp-empty-card {
  display: grid;
  justify-items: center;
  text-align: center;
  gap: 8px;
  padding: 28px 18px;
  background: var(--bg-elevated);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-md);
  color: var(--text-muted);
  font-size: 12.5px;
}
.qa-shell.full .insp-empty-card {
  padding: 52px 24px;
  background: var(--bg-surface);
  border-radius: var(--radius-lg);
  box-shadow: var(--shadow-xs);
}
.insp-empty-card.compact-empty { padding: 18px; }
.insp-empty-card strong { color: var(--text-primary); font-size: 14px; }
.insp-empty-card p { margin: 0; max-width: 420px; line-height: 1.6; }
.insp-back-btn {
  margin-top: 6px;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 32px;
  padding: 0 14px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--accent-primary);
  background: var(--accent-soft);
  color: var(--accent-primary);
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
}
.insp-meta, .insp-card { background: var(--bg-elevated); border: 1px solid var(--border-subtle); border-radius: var(--radius-md); padding: 12px; display: grid; gap: 8px; font-size: 12px; }
.qa-shell.full .insp-meta,
.qa-shell.full .insp-card {
  background: var(--bg-surface);
  border-radius: var(--radius-lg);
  padding: 16px 18px;
  box-shadow: var(--shadow-xs);
}
.insp-query-row { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; }
.insp-query-label {
  font-size: 10.5px;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--accent-primary);
  background: var(--accent-soft);
  padding: 2px 7px;
  border-radius: 99px;
}
.insp-flag-row { display: flex; gap: 6px; flex-wrap: wrap; }
.insp-stats { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 8px; }
.insp-stat {
  display: grid;
  gap: 2px;
  padding: 8px 10px;
  border-radius: var(--radius-sm);
  background: var(--bg-canvas);
  border: 1px solid var(--border-subtle);
}
.insp-stat span { font-size: 11px; color: var(--text-muted); }
.insp-stat strong { font-size: 15px; font-variant-numeric: tabular-nums; color: var(--text-primary); }
.insp-grid { display: grid; gap: 9px; }
.qa-shell.full .insp-grid { grid-template-columns: repeat(auto-fill, minmax(360px, 1fr)); gap: 12px; }
.insp-link {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  border: 0;
  background: transparent;
  color: var(--accent-primary);
  text-align: left;
  padding: 0;
  font-weight: 600;
  cursor: pointer;
  font-size: 12.5px;
}
.insp-link:hover { text-decoration: underline; }
.muted-small { font-size: 11px; color: var(--text-muted); }
.score-bars { display: grid; gap: 4px; }
.sb { display: grid; grid-template-columns: 30px minmax(0, 1fr) 34px; align-items: center; gap: 6px; font-size: 10.5px; color: var(--text-muted); }
.sb .bar { height: 7px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 99px; overflow: hidden; }
.sb .bar > div { height: 100%; background: var(--accent-primary); border-radius: 99px; }
.sb .bar > div.lex { background: var(--accent-success); }
.sb .bar > div.rrk { background: var(--accent-warning); }
.sb em { font-style: normal; text-align: right; font-variant-numeric: tabular-nums; }
.insp-snip { margin: 0; font-size: 11.5px; color: var(--text-secondary); line-height: 1.55; }
.scope-bar { display: flex; align-items: center; gap: 6px; padding: 9px 12px; border-bottom: 1px solid var(--border-subtle); flex-shrink: 0; }
.scope-pills { display: flex; gap: 4px; flex-wrap: wrap; min-width: 0; flex: 1; }
.scope-chip { border: 1px solid transparent; background: var(--bg-elevated); color: var(--text-muted); border-radius: 99px; padding: 3px 10px; font-size: 11.5px; cursor: pointer; transition: all 0.12s ease; }
.qa-shell.full .scope-chip { background: var(--bg-surface); border-color: var(--border-subtle); padding: 4px 12px; font-size: 12px; }
.scope-chip:hover:not(:disabled) { color: var(--text-primary); border-color: var(--border-strong); }
.scope-chip.active { background: var(--accent-soft); border-color: color-mix(in srgb, var(--accent-primary) 32%, transparent); color: var(--accent-primary); font-weight: 600; }
.scope-chip:disabled { opacity: 0.4; cursor: not-allowed; }
.scope-space-hint { font-size: 11.5px; color: var(--text-muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 220px; }
.scope-new-btn {
  width: 26px; height: 26px; flex-shrink: 0; border: 1px solid var(--border-subtle);
  background: var(--bg-surface); color: var(--text-muted); border-radius: var(--radius-xs);
  display: inline-flex; align-items: center; justify-content: center; cursor: pointer;
  transition: border-color 0.12s ease, background-color 0.12s ease, color 0.12s ease;
}
.scope-new-btn:hover { border-color: var(--accent-primary); color: var(--accent-primary); background: var(--accent-soft); }
.msg-list { flex: 1; min-height: 0; overflow-y: auto; padding: 14px 12px; display: flex; flex-direction: column; }
.qa-shell.full .msg-list { padding: 28px 24px 20px; }
.msg-inner { display: flex; flex-direction: column; gap: 11px; flex: 1; width: 100%; }
.qa-shell.full .msg-inner { max-width: 820px; margin: 0 auto; gap: 20px; }
.qa-empty {
  flex: 1; display: grid; align-content: center; justify-items: center; text-align: center;
  color: var(--text-muted); font-size: 12.5px; padding: 28px 16px; gap: 8px;
}
.qa-shell.full .qa-empty { padding: 48px 16px 32px; gap: 10px; }
.qa-empty-icon {
  width: 46px; height: 46px; border-radius: var(--radius-md);
  display: grid; place-items: center; margin-bottom: 4px;
  background: var(--accent-soft); color: var(--accent-primary);
  border: 1px solid color-mix(in srgb, var(--accent-primary) 22%, transparent);
}
.qa-shell.full .qa-empty-icon {
  width: 58px;
  height: 58px;
  border-radius: var(--radius-lg);
  box-shadow: var(--shadow-xs);
  margin-bottom: 2px;
}
.qa-empty-eyebrow {
  font-size: 11px;
  font-weight: 600;
  color: var(--accent-primary);
  background: var(--accent-soft);
  padding: 2px 10px;
  border-radius: 99px;
}
.qa-empty strong { font-size: 13.5px; font-weight: 600; color: var(--text-primary); }
.qa-shell.full .qa-empty strong { font-size: 21px; font-weight: 700; letter-spacing: -0.02em; }
.qa-empty p { margin: 0; max-width: 248px; line-height: 1.6; text-wrap: balance; }
.qa-shell.full .qa-empty p { max-width: 480px; font-size: 13.5px; }
.starter-list { width: 100%; max-width: 280px; display: grid; gap: 6px; margin-top: 10px; }
.qa-shell.full .starter-list {
  max-width: 660px;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
  margin-top: 16px;
}
.starter-chip {
  display: flex; align-items: center; gap: 7px; text-align: left;
  padding: 8px 11px; border-radius: var(--radius-sm);
  border: 1px solid var(--border-subtle); background: var(--bg-canvas);
  color: var(--text-secondary); font-size: 12px; cursor: pointer;
  transition: border-color 0.14s ease, background-color 0.14s ease, color 0.14s ease, transform 0.14s ease, box-shadow 0.14s ease;
}
.qa-shell.full .starter-chip {
  padding: 13px 15px;
  border-radius: var(--radius-md);
  background: var(--bg-surface);
  box-shadow: var(--shadow-xs);
  font-size: 13px;
  gap: 9px;
}
.starter-chip:hover {
  border-color: var(--accent-primary); background: var(--accent-soft);
  color: var(--accent-primary); transform: translateX(2px);
}
.qa-shell.full .starter-chip:hover {
  background: var(--bg-surface);
  box-shadow: var(--shadow-xs), 0 0 0 3px var(--accent-soft);
  transform: translateY(-1px);
}
.starter-icon { color: var(--accent-primary); flex-shrink: 0; opacity: 0.85; }
.msg.user { display: flex; justify-content: flex-end; }
.user-bubble { max-width: 88%; background: var(--accent-soft); border: 1px solid color-mix(in srgb, var(--accent-primary) 35%, transparent); border-radius: 10px 10px 2px 10px; padding: 8px 12px; font-size: 12.5px; color: var(--text-primary); white-space: pre-wrap; line-height: 1.55; }
.qa-shell.full .user-bubble {
  max-width: min(74%, 580px);
  padding: 11px 16px;
  border-radius: 14px 14px 4px 14px;
  font-size: 13.5px;
  line-height: 1.6;
  box-shadow: var(--shadow-xs);
}
.msg.assistant { background: var(--bg-elevated); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 11px 12px; display: grid; gap: 8px; min-width: 0; font-size: 12.2px; }
.qa-shell.full .msg.assistant {
  background: var(--bg-surface);
  border-radius: var(--radius-lg);
  padding: 18px 22px;
  gap: 12px;
  font-size: 13.5px;
  line-height: 1.72;
  box-shadow: var(--shadow-xs);
}
.asst-head {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.asst-avatar {
  width: 24px;
  height: 24px;
  border-radius: var(--radius-xs);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: var(--accent-soft);
  color: var(--accent-primary);
  border: 1px solid color-mix(in srgb, var(--accent-primary) 22%, transparent);
  flex-shrink: 0;
}
.asst-name { font-size: 12.5px; font-weight: 600; color: var(--text-primary); margin-right: 4px; }
.asst-flags { display: flex; gap: 5px; flex-wrap: wrap; align-items: center; }
.flag { font-size: 10.5px; border-radius: 99px; padding: 1px 8px; border: 1px solid transparent; }
.flag.ok { background: var(--accent-success-soft); color: var(--accent-success); border-color: color-mix(in srgb, var(--accent-success) 30%, transparent); }
.flag.warn { background: var(--accent-warning-soft); color: var(--accent-warning); border-color: color-mix(in srgb, var(--accent-warning) 30%, transparent); }
.flag.info { background: var(--accent-soft); color: var(--accent-primary); border-color: color-mix(in srgb, var(--accent-primary) 30%, transparent); }
.degrade-note { margin: 0; font-size: 11.5px; color: var(--accent-warning); }
.citations { display: grid; gap: 5px; }
.qa-shell.full .citations { grid-template-columns: repeat(auto-fill, minmax(240px, 1fr)); gap: 8px; }
.cit-card {
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  border-radius: var(--radius-sm);
  padding: 7px 10px;
  text-align: left;
  cursor: pointer;
  display: grid;
  gap: 3px;
  transition: border-color 0.14s ease, background-color 0.14s ease, transform 0.12s ease;
}
.cit-card:hover { border-color: var(--accent-primary); background: var(--accent-soft); }
.cit-head { display: flex; align-items: center; gap: 6px; font-size: 11.5px; }
.cit-index {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border-radius: 4px;
  background: var(--accent-soft);
  color: var(--accent-primary);
  font-size: 10.5px;
  font-weight: 700;
  flex-shrink: 0;
}
.cit-head strong { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.cit-ext { flex-shrink: 0; color: var(--text-muted); }
.cit-stale { color: var(--accent-warning); font-size: 10.5px; flex-shrink: 0; }
.cit-path { font-size: 10.5px; color: var(--text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.msg-actions { display: flex; gap: 6px; flex-wrap: wrap; }
.qa-shell.full .msg-actions { padding-top: 10px; border-top: 1px solid var(--border-subtle); }
.msg-actions button { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-muted); border-radius: 6px; padding: 3px 8px; font-size: 11.5px; cursor: pointer; transition: all 0.12s ease; }
.msg-actions button:hover { color: var(--text-primary); border-color: var(--border-strong); background: var(--bg-elevated); }
.msg-actions button.active { color: var(--accent-primary); border-color: var(--accent-primary); background: var(--accent-soft); }
.no-answer-guide { display: flex; gap: 6px; flex-wrap: wrap; }
.guide-btn { display: inline-flex; align-items: center; gap: 4px; border: 1px solid color-mix(in srgb, var(--accent-warning) 45%, transparent); background: var(--accent-warning-soft); color: var(--accent-warning); border-radius: 6px; padding: 4px 10px; font-size: 11.5px; cursor: pointer; }
.qa-error { margin: 0; padding: 4px 12px; color: var(--accent-danger); font-size: 11.5px; }
.qa-notice { margin: 0; padding: 4px 12px; color: var(--accent-success); font-size: 11.5px; }
.qa-shell.full .qa-error,
.qa-shell.full .qa-notice {
  width: 100%;
  max-width: 820px;
  margin: 0 auto 6px;
  padding: 6px 12px;
  border-radius: var(--radius-sm);
  font-size: 12px;
}
.qa-shell.full .qa-error { background: var(--accent-danger-soft); border: 1px solid color-mix(in srgb, var(--accent-danger) 35%, transparent); }
.qa-shell.full .qa-notice { background: var(--accent-success-soft); border: 1px solid color-mix(in srgb, var(--accent-success) 35%, transparent); }
.qa-input { flex-shrink: 0; display: grid; gap: 8px; border-top: 1px solid var(--border-subtle); padding: 10px 12px 11px; background: var(--bg-chrome); }
.qa-shell.full .qa-input {
  border-top: 0;
  background: transparent;
  padding: 8px 24px 16px;
}
.qa-input-inner {
  width: 100%;
  max-width: 820px;
  margin: 0 auto;
  display: grid;
  gap: 8px;
}
.full-composer-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 0 2px;
}
.qa-input-meta { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.fallback-switch {
  display: inline-flex; align-items: center; gap: 7px; padding: 0; border: 0;
  background: transparent; color: var(--text-muted); font-size: 11.5px; cursor: pointer;
}
.fallback-switch:hover { color: var(--text-secondary); }
.fallback-switch.on { color: var(--accent-primary); }
.switch-track {
  position: relative; width: 28px; height: 16px; border-radius: 999px;
  background: var(--border-strong); transition: background-color 0.16s ease; flex-shrink: 0;
}
.fallback-switch.on .switch-track { background: var(--accent-primary); }
.switch-thumb {
  position: absolute; top: 2px; left: 2px; width: 12px; height: 12px; border-radius: 50%;
  background: #fff; box-shadow: 0 1px 2px rgba(0, 0, 0, 0.25); transition: transform 0.16s ease;
}
.fallback-switch.on .switch-thumb { transform: translateX(12px); }
.input-hint { font-size: 10.5px; color: var(--text-muted); opacity: 0.85; white-space: nowrap; }
.composer {
  position: relative; display: flex; align-items: flex-end; gap: 6px;
  border: 1px solid var(--border-subtle); background: var(--bg-surface);
  border-radius: var(--radius-md); padding: 8px 8px 8px 11px;
  box-shadow: var(--shadow-xs);
  transition: border-color 0.14s ease, box-shadow 0.14s ease;
}
.composer.full-composer {
  flex-direction: column;
  align-items: stretch;
  gap: 8px;
  border-radius: var(--radius-lg);
  padding: 13px 14px 10px 16px;
  box-shadow: var(--shadow-sm);
}
.composer:focus-within { border-color: var(--accent-primary); box-shadow: 0 0 0 3px var(--accent-soft); }
.composer textarea {
  flex: 1; resize: none; border: 0; background: transparent; color: var(--text-primary);
  padding: 1px 0; font-size: 12.5px; line-height: 1.5; outline: none; font-family: inherit;
}
.composer.full-composer textarea {
  font-size: 13.5px;
  line-height: 1.6;
  min-height: 48px;
}
.composer textarea::placeholder { color: var(--text-muted); }
.composer-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
  padding-top: 6px;
  border-top: 1px solid color-mix(in srgb, var(--border-subtle) 65%, transparent);
}
.composer-actions {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  margin-left: auto;
}
.composer-footnote {
  margin: 0;
  text-align: center;
  font-size: 11px;
  color: var(--text-muted);
  opacity: 0.8;
}
.send-btn {
  width: 30px; height: 30px; border: 0; border-radius: var(--radius-sm);
  background: var(--accent-primary); color: #fff; cursor: pointer;
  display: grid; place-items: center; flex-shrink: 0;
  transition: filter 0.14s ease, opacity 0.14s ease;
}
.composer.full-composer .send-btn { width: 34px; height: 34px; border-radius: var(--radius-md); }
.send-btn:hover:not(:disabled) { filter: brightness(1.08); }
.send-btn.stop { background: var(--accent-danger); }
.send-btn:disabled { opacity: 0.35; cursor: not-allowed; }
.qa-quick-foot { display: grid; grid-template-columns: repeat(3, 1fr); gap: 5px; }
.quick-btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 4px;
  border: 1px solid transparent; background: var(--bg-elevated); color: var(--text-secondary);
  border-radius: var(--radius-xs); padding: 5px 4px; font-size: 11px; cursor: pointer; white-space: nowrap;
  transition: border-color 0.12s ease, background-color 0.12s ease, color 0.12s ease;
}
.quick-btn:hover:not(:disabled) { border-color: color-mix(in srgb, var(--accent-primary) 30%, transparent); background: var(--accent-soft); color: var(--accent-primary); }
.quick-btn:disabled { opacity: 0.42; background: transparent; border-color: var(--border-subtle); color: var(--text-muted); cursor: not-allowed; }
@media (max-width: 860px) {
  .qa-shell.full,
  .qa-shell.full.sidebar-hidden { grid-template-columns: minmax(0, 1fr); }
  .desktop-only-btn { display: none; }
  .mobile-only-btn { display: inline-flex; }
  .conv-backdrop {
    display: block;
    position: fixed;
    inset: 0;
    z-index: 50;
    background: var(--dialog-backdrop);
    backdrop-filter: blur(2px);
    -webkit-backdrop-filter: blur(2px);
  }
  .conv-list {
    display: none;
    position: fixed;
    top: 0;
    left: 0;
    bottom: 0;
    width: min(296px, 84vw);
    z-index: 55;
    box-shadow: var(--shadow-lg);
  }
  .conv-list.mobile-open { display: flex; }
  .del-btn { opacity: 0.7; }
  .active-conv-pill { display: none; }
  .qa-shell.full .msg-list { padding: 18px 14px 12px; }
  .qa-shell.full .inspector { padding: 16px 14px 28px; }
  .qa-shell.full .qa-input { padding: 8px 14px 14px; }
  .qa-shell.full .starter-list { grid-template-columns: minmax(0, 1fr); }
  .qa-shell.full .insp-grid { grid-template-columns: minmax(0, 1fr); }
  .composer-actions .input-hint { display: none; }
  .scope-space-hint { display: none; }
}
@media (max-width: 640px) {
  .qa-shell.full .msg.assistant { padding: 14px 15px; }
  .qa-shell.full .citations { grid-template-columns: minmax(0, 1fr); }
}
</style>
