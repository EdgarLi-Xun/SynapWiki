<script setup lang="ts">
/**
 * 知识库智能问答面板组件
 * 同时支持抽屉紧凑模式（compact）与全屏独立工作台模式：
 * 1. 管理历史会话列表（新建、切换、删除、移动端侧栏展开/收起）；
 * 2. 发起基于 SSE 的流式 RAG 问答，支持按文档/空间/个人/全部范围检索与通用兜底开关；
 * 3. 展示回答依据标识、引用溯源卡片、无答案引导、点赞/点踩反馈及保存为 FAQ/发起文档补全需求；
 * 4. 提供检索追踪检查器（Inspector）查看向量/词法/重排分数与命中片段；
 * 5. 支持将整段会话或单条已落库回答同步到团队空间。
 */

// Vue 核心组合式 API
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
// 国际化文案函数
import { useI18n } from 'vue-i18n'
// 默认会话标题本地化显示映射
import { displayConvTitle } from '../../i18n'
// 路由链接组件（用于紧凑模式跳转到全屏问答页）
import { RouterLink } from 'vue-router'
// 界面图标集合
import { Bot, Download, ExternalLink, FilePlus2, FileQuestion, Maximize2, MessageSquare, PanelLeft, PanelLeftClose, PanelRightClose, Plus, SearchCheck, Send, Sparkles, Square, ThumbsDown, ThumbsUp, Trash2, Users, X } from 'lucide-vue-next'
// HTTP 请求封装与错误类型
import { api, ApiClientError } from '../../lib/api'
// RAG 路径与摘要展示清洗工具
import { formatHeadingPath, formatSnippet } from '../../lib/ragDisplay'
// SSE 流式 POST 工具
import { postSSE } from '../../lib/sse'
// 空间状态仓库
import { useSpaceStore } from '../../stores/space'
// Markdown 渲染预览组件
import MarkdownPreview from '../editor/MarkdownPreview.vue'
// 同步到团队空间弹窗组件
import TeamSyncModal from '../modals/TeamSyncModal.vue'

/** 问答检索范围模式：当前文档 / 当前空间 / 仅个人空间 / 全部可见范围 */
type ScopeMode = 'doc' | 'space' | 'personal' | 'all'

/** 历史会话列表项 */
type Conversation = {
  /** 会话唯一标识 */
  id: string
  /** 会话标题 */
  title: string
  /** 创建时间（ISO 字符串） */
  created_at: string
}

/** 回答引用溯源条目（导出供外部组件复用） */
export type Citation = {
  /** 引用序号（从 1 开始） */
  index: number
  /** 来源文档 ID */
  doc_id: string
  /** 来源空间短标识 */
  space_slug: string
  /** 来源文档标题 */
  title: string
  /** 命中片段所在标题路径 */
  heading_path: string
  /** 命中片段文本摘要 */
  snippet: string
  /** 综合相关性得分 */
  score: number
  /** 是否存在内容陈旧预警 */
  stale_warning: boolean
}

/** 检索检查器中的单个候选分块 */
type DebugCandidate = {
  /** 文本分块 ID */
  chunk_id: string
  /** 所属文档 ID */
  doc_id: string
  /** 所属文档标题 */
  title: string
  /** 所属标题路径 */
  heading_path: string
  /** 分块内容摘要 */
  snippet: string
  /** 向量检索得分 */
  vec_score: number
  /** 词法检索得分 */
  lex_score: number
  /** RRF 融合排序得分 */
  rrf_score: number
  /** 重排模型得分（未启用重排时为空） */
  rerank_score?: number
  /** 最终综合得分 */
  score: number
}

/** 单次问答的检索调试追踪信息 */
type DebugTrace = {
  /** 用户原始查询词 */
  raw_query: string
  /** 检索模式标识 */
  mode: string
  /** 是否发生检索降级 */
  degraded: boolean
  /** 降级原因说明（可选） */
  degrade_reason?: string
  /** 召回候选总数 */
  retrieved_count: number
  /** 过滤后保留候选数 */
  filtered_count: number
  /** 最低置信度阈值 */
  min_confidence: number
  /** 是否启用了重排器 */
  used_reranker: boolean
  /** 命中候选分块列表 */
  candidates: DebugCandidate[]
}

/** 聊天消息视图模型 */
type MessageItem = {
  /** 消息 ID（流式占位阶段为 u-/a- 前缀临时 ID） */
  id: string
  /** 消息角色：用户或助手 */
  role: 'user' | 'assistant'
  /** Markdown 格式的消息正文 */
  content_md: string
  /** 回答关联的引用列表 */
  citations: Citation[]
  /** 是否判定为知识库无答案 */
  is_no_answer: boolean
  /** 是否使用了通用大模型兜底回答 */
  used_general_fallback?: boolean
  /** 引用文档中是否包含陈旧内容 */
  has_stale?: boolean
  /** 回答中被脱敏处理的敏感信息数量 */
  redacted_count?: number
  /** 检索过程调试追踪数据 */
  debug_trace?: DebugTrace
  /** 用户反馈状态：点赞 / 点踩 / 未反馈 */
  feedback: 'up' | 'down' | null
  /** 回答降级原因文案 */
  degrade_reason?: string
}

/** 组件入参定义 */
const props = defineProps<{
  /** 是否为紧凑抽屉模式 */
  compact?: boolean
  /** 当前所在空间 ID */
  currentSpaceId?: string
  /** 当前所在空间名称 */
  spaceName?: string
  /** 当前打开的文档 ID */
  currentDocId?: string
  /** 当前视图类型（用于定制推荐提问） */
  currentView?: string
  /** 外部注入的初始提问内容（消费后自动发送） */
  initialQuestion?: string
  /** 外部指定的初始标签页 */
  initialTab?: 'chat' | 'inspector'
}>()

/** 组件对外事件定义 */
const emit = defineEmits<{
  /** 点击引用或检查器候选打开对应文档 */
  openDoc: [docId: string]
  /** 回答成功保存为 FAQ 文档后触发 */
  savedNote: [docId: string]
  /** 已消费 initialQuestion 入参后通知父组件清空 */
  consumedQuestion: []
  /** 紧凑模式下点击收起侧栏按钮 */
  collapse: []
  /** 紧凑模式下触发导出文档 */
  exportDoc: []
  /** 顶部标签页切换时通知父组件 */
  tabChange: [tab: 'chat' | 'inspector']
}>()

// 国际化翻译方法
const { t } = useI18n()
// 空间状态仓库（用于判断是否拥有可写团队空间）
const spaces = useSpaceStore()
// 历史会话列表
const conversations = ref<Conversation[]>([])
// 当前激活的会话 ID
const activeConvId = ref<string | null>(null)
// 当前会话的消息列表
const messages = ref<MessageItem[]>([])
// 团队同步弹窗开关状态
const syncOpen = ref(false)
// 团队同步来源类型：整段会话或单条消息
const syncKind = ref<'qa_conversation' | 'qa_message'>('qa_message')
// 团队同步来源资源 ID
const syncSourceId = ref<string | undefined>(undefined)
// 团队同步弹窗默认标题
const syncDefaultTitle = ref('')

/**
 * 打开整段会话的团队同步弹窗
 */
function openConvTeamSync() {
  // 无激活会话时直接跳过
  if (!activeConvId.value) return
  // 设置同步来源类型为会话
  syncKind.value = 'qa_conversation'
  // 绑定当前会话 ID 作为来源标识
  syncSourceId.value = activeConvId.value
  // 优先复用会话标题，缺失时回退到默认标题文案
  syncDefaultTitle.value = activeConvTitle.value || t('qa.sync.defaultConvTitle')
  // 打开团队同步弹窗
  syncOpen.value = true
}

/**
 * 打开单条助手回答的团队同步弹窗
 * @param item 目标助手消息
 * @param idx 该消息在列表中的下标
 */
function openMsgTeamSync(item: MessageItem, idx: number) {
  // 向前查找最近一条用户提问作为默认标题依据
  let q = ''
  for (let i = idx - 1; i >= 0; i--) {
    // 命中最近一条用户消息后提取并停止扫描
    if (messages.value[i].role === 'user') {
      q = messages.value[i].content_md.trim()
      break
    }
  }
  // 设置同步来源类型为单条消息
  syncKind.value = 'qa_message'
  // 绑定当前消息 ID 作为来源标识
  syncSourceId.value = item.id
  // 有提问时截取前 48 字作为标题，否则按当天日期生成默认标题
  syncDefaultTitle.value = q ? q.slice(0, 48) : t('qa.sync.defaultMsgTitle', { date: new Date().toISOString().slice(0, 10) })
  // 打开团队同步弹窗
  syncOpen.value = true
}

/**
 * 判断消息是否已由后端持久化（非本地临时占位 ID）
 * @param item 消息项
 */
function isPersistedMessage(item: MessageItem): boolean {
  // 临时助手消息以 a- 开头，临时用户消息以 u- 开头
  return !item.id.startsWith('a-') && !item.id.startsWith('u-')
}
// 当前右侧主面板激活的标签页（问答 / 检索检查器）
const rightTab = ref<'chat' | 'inspector'>(props.initialTab ?? 'chat')
// 紧凑模式下检查器是否放大为居中浮层
const inspectorExpanded = ref(false)
// 全屏模式下桌面端历史会话侧栏是否展开
const convSidebarOpen = ref(true)
// 全屏模式下移动端历史会话抽屉是否展开
const mobileConvOpen = ref(false)
// 消息滚动容器 DOM 引用
const msgListRef = ref<HTMLElement | null>(null)
// 消息内容容器 DOM 引用，用于监听异步渲染导致的高度变化
const msgInnerRef = ref<HTMLElement | null>(null)
// 是否保持贴底：切换会话或发送后为 true，用户向上回看时为 false
let stickToBottom = false
// 监听消息内容高度变化的观察器，在贴底状态下随内容增长滚到底部
const msgResizeObserver = typeof ResizeObserver === 'undefined'
  ? null
  : new ResizeObserver(() => {
    const el = msgListRef.value
    // 仅在贴底状态下跟随 Markdown、代码高亮、图表等异步渲染结果
    if (el && stickToBottom) el.scrollTop = el.scrollHeight
  })
// 当前激活会话的标题
const activeConvTitle = computed(() => {
  const raw = conversations.value.find((c) => c.id === activeConvId.value)?.title ?? ''
  return raw ? displayConvTitle(raw) : ''
})

/**
 * 切换主面板标签页并同步通知父组件
 * @param tab 目标标签页
 */
function setRightTab(tab: 'chat' | 'inspector') {
  // 更新本地标签状态
  rightTab.value = tab
  // 向父组件派发切换事件
  emit('tabChange', tab)
}

/**
 * 收起历史会话侧栏（移动端优先关闭浮层抽屉）
 */
function closeConvSidebar() {
  // 移动端抽屉打开时仅关闭抽屉，避免影响桌面端偏好状态
  if (mobileConvOpen.value) {
    mobileConvOpen.value = false
    return
  }
  // 桌面端折叠历史侧栏
  convSidebarOpen.value = false
}

/**
 * 将消息列表滚动到底部
 * @param force 为 true 时强制滚到底部；否则仅在接近底部时自动跟随
 */
function scrollToBottom(force = false) {
  // 强制滚动时进入贴底状态，后续异步渲染撑高内容时继续保持在底部
  if (force) stickToBottom = true
  // 等待本轮 DOM 更新完成后再读取滚动高度
  void nextTick(() => {
    const el = msgListRef.value
    // 容器未挂载时直接退出
    if (!el) return
    // 强制滚动或距底部不足 140px 时滚到底部，避免打断用户回看历史
    if (force || el.scrollHeight - el.scrollTop - el.clientHeight < 140) {
      el.scrollTop = el.scrollHeight
    }
  })
}
/**
 * 消息列表滚动时根据与底部的距离更新贴底状态
 */
function onMsgListScroll() {
  const el = msgListRef.value
  // 容器未挂载时直接退出
  if (!el) return
  // 距底部不足 140px 视为贴底，向上回看历史时退出贴底
  stickToBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 140
}
// 倒序查找当前会话中最近一条包含检索追踪数据的消息
const latestTrace = computed<DebugTrace | null>(() => {
  for (let i = messages.value.length - 1; i >= 0; i--) {
    const t = messages.value[i].debug_trace
    // 命中最近一次调试追踪即返回
    if (t) return t
  }
  // 无任何追踪信息时返回空
  return null
})
// 输入框当前提问文本
const question = ref('')
// 输入框 textarea DOM 引用
const textareaRef = ref<HTMLTextAreaElement | null>(null)
// 当前检索范围（存在当前空间时默认限定到空间，否则查全部）
const scope = ref<ScopeMode>(props.currentSpaceId ? 'space' : 'all')
// 用户是否手动切换过检索范围（避免空间切换时覆盖用户选择）
const userPickedScope = ref(false)
// 无答案时是否允许通用大模型兜底
const allowFallback = ref(false)

/**
 * 手动选择检索范围并锁定用户偏好
 * @param id 目标范围模式
 */
function selectScope(id: ScopeMode) {
  // 标记用户已主动选定范围
  userPickedScope.value = true
  // 更新当前检索范围
  scope.value = id
}
// 当前是否正在接收 SSE 流式回答
const streaming = ref(false)
// 顶部错误提示文案
const error = ref('')
// 顶部成功/状态提示文案
const notice = ref('')
// 当前流式请求的取消控制器
let abortCtrl: AbortController | null = null

// 会话中是否已存在非空助手回答
const hasAssistantMessage = computed(() =>
  messages.value.some((m) => m.role === 'assistant' && Boolean(m.content_md.trim())),
)
// 会话中是否已存在用户提问
const hasUserMessage = computed(() => messages.value.some((m) => m.role === 'user'))

// 根据当前业务视图生成空态推荐提问列表
const starterPrompts = computed<string[]>(() => {
  switch (props.currentView) {
    // FAQ 视图推荐提问
    case 'faq':
      return [t('qa.starters.faq.p1'), t('qa.starters.faq.p2'), t('qa.starters.faq.p3')]
    // RFC 视图推荐提问
    case 'rfc':
      return [t('qa.starters.rfc.p1'), t('qa.starters.rfc.p2'), t('qa.starters.rfc.p3')]
    // 技术文档视图推荐提问
    case 'tech_doc':
      return [t('qa.starters.tech_doc.p1'), t('qa.starters.tech_doc.p2'), t('qa.starters.tech_doc.p3')]
    // 博客视图推荐提问
    case 'blog':
      return [t('qa.starters.blog.p1'), t('qa.starters.blog.p2'), t('qa.starters.blog.p3')]
    // 路线图视图推荐提问
    case 'roadmap':
      return [t('qa.starters.roadmap.p1'), t('qa.starters.roadmap.p2'), t('qa.starters.roadmap.p3')]
    // 默认通用推荐提问
    default:
      return [
        t('qa.starters.default.p1'),
        t('qa.starters.default.p2'),
        t('qa.starters.default.p3'),
        t('qa.starters.default.p4'),
      ]
  }
})

/**
 * 将点击的推荐提问填入输入框并聚焦
 * @param prompt 推荐提问文案
 */
function applyStarter(prompt: string) {
  // 填充问题文本
  question.value = prompt
  // 聚焦输入框方便用户修改或直接发送
  textareaRef.value?.focus()
}

// 检索范围切换选项配置
const scopeOptions = computed<{ id: ScopeMode; label: string }[]>(() => [
  // 当前打开文档
  { id: 'doc', label: t('qa.scope.doc') },
  // 当前所在空间
  { id: 'space', label: t('qa.scope.space') },
  // 仅个人空间
  { id: 'personal', label: t('qa.scope.personal') },
  // 全部有权限范围
  { id: 'all', label: t('qa.scope.all') },
])

// 将界面范围枚举转换为后端接口所需的 scope_filter 参数对象
const effectiveScope = computed(() => {
  // 按当前文档限定
  if (scope.value === 'doc' && props.currentDocId) {
    return { document_id: props.currentDocId }
  }
  // 按当前空间限定
  if (scope.value === 'space' && props.currentSpaceId) {
    return { space_ids: [props.currentSpaceId] }
  }
  // 仅检索个人空间文档
  if (scope.value === 'personal') {
    return { personal_only: true }
  }
  // 全部范围不传过滤条件
  return {}
})

/**
 * 加载历史会话列表，并在无激活会话时自动选中首条
 */
async function loadConversations() {
  try {
    // 请求会话列表接口
    conversations.value = await api<Conversation[]>('/api/v1/qa/conversations')
    // 尚未选中会话且列表非空时自动加载最新一条
    if (!activeConvId.value && conversations.value.length) {
      await selectConversation(conversations.value[0].id)
    }
  } catch (err) {
    // 优先展示后端业务错误消息，否则回退到本地兜底提示
    error.value = err instanceof ApiClientError ? err.message : t('qa.errors.loadConvsFailed')
  }
}

/**
 * 切换并加载指定会话的历史消息
 * @param id 会话 ID
 */
async function selectConversation(id: string) {
  // 更新当前激活会话 ID
  activeConvId.value = id
  // 选中后关闭移动端抽屉
  mobileConvOpen.value = false
  // 清空旧错误提示
  error.value = ''
  try {
    // 拉取目标会话消息列表
    messages.value = await api<MessageItem[]>(`/api/v1/qa/conversations/${id}/messages`)
    // 切换会话后强制滚动到最新消息
    scrollToBottom(true)
  } catch (err) {
    // 记录加载消息失败提示
    error.value = err instanceof ApiClientError ? err.message : t('qa.errors.loadMsgsFailed')
  }
}

/**
 * 新建会话并设为当前激活会话
 * @returns 新建会话 ID，失败时返回 null
 */
async function newConversation() {
  // 清理旧错误并关闭移动端抽屉
  error.value = ''
  mobileConvOpen.value = false
  try {
    // 调用后端创建会话并携带当前检索范围
    const conv = await api<Conversation>('/api/v1/qa/conversations', {
      method: 'POST',
      body: JSON.stringify({ title: t('qa.newConversationTitle'), scope_filter: effectiveScope.value }),
    })
    // 将新会话置顶插入列表
    conversations.value = [conv, ...conversations.value]
    // 切换到新会话并清空消息区
    activeConvId.value = conv.id
    messages.value = []
    // DOM 更新后自动聚焦输入框
    void nextTick(() => textareaRef.value?.focus())
    // 返回新会话 ID 供发送流程复用
    return conv.id
  } catch (err) {
    // 写入创建失败提示并返回空值
    error.value = err instanceof ApiClientError ? err.message : t('qa.errors.createConvFailed')
    return null
  }
}

/**
 * 删除指定历史会话
 * @param id 待删除会话 ID
 */
async function deleteConversation(id: string) {
  try {
    // 调用删除会话接口
    await api(`/api/v1/qa/conversations/${id}`, { method: 'DELETE' })
    // 从本地列表中移除已删除会话
    conversations.value = conversations.value.filter((c) => c.id !== id)
    // 若删除的是当前激活会话，则清空消息并尝试切换到剩余首条
    if (activeConvId.value === id) {
      activeConvId.value = null
      messages.value = []
      if (conversations.value.length) await selectConversation(conversations.value[0].id)
    }
  } catch (err) {
    // 写入删除失败提示
    error.value = err instanceof ApiClientError ? err.message : t('qa.errors.deleteConvFailed')
  }
}

/**
 * 中止当前正在进行的 SSE 流式回答
 */
function stopStream() {
  // 触发 AbortController 中断请求
  abortCtrl?.abort()
  // 清理控制器引用与流式状态
  abortCtrl = null
  streaming.value = false
}

/**
 * 提交用户提问并通过 SSE 流式接收回答内容与元数据
 */
async function send() {
  // 去除首尾空白并校验非空与非流式生成中状态
  const q = question.value.trim()
  if (!q || streaming.value) return
  // 每次发送前清空旧提示
  error.value = ''
  notice.value = ''

  // 无激活会话时先自动创建会话
  let convId = activeConvId.value
  if (!convId) {
    convId = await newConversation()
    // 创建失败时中止发送
    if (!convId) return
  }

  // 清空输入框并乐观追加用户消息
  question.value = ''
  messages.value.push({
    id: `u-${Date.now()}`,
    role: 'user',
    content_md: q,
    citations: [],
    is_no_answer: false,
    feedback: null,
  })
  // 构造助手占位消息用于承接流式增量文本与元数据
  const assistant: MessageItem = {
    id: `a-${Date.now()}`,
    role: 'assistant',
    content_md: '',
    citations: [],
    is_no_answer: false,
    feedback: null,
  }
  // 推入消息列表并强制滚动到底部
  messages.value.push(assistant)
  scrollToBottom(true)

  // 创建本次请求的取消控制器并进入流式状态
  abortCtrl = new AbortController()
  streaming.value = true
  try {
    // 发起流式问答请求并逐事件更新助手消息
    await postSSE(
      `/api/v1/qa/conversations/${convId}/messages`,
      { question: q, allow_general_fallback: allowFallback.value, scope_filter: effectiveScope.value },
      ({ event, data }) => {
        // meta 事件：回填持久化消息 ID、回答标志位、脱敏计数与调试追踪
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
          // 替换本地临时 ID 为后端真实 ID
          if (meta.message_id) assistant.id = meta.message_id
          // 同步无答案、兜底与陈旧引用标记
          assistant.is_no_answer = Boolean(meta.is_no_answer)
          assistant.used_general_fallback = Boolean(meta.used_general_fallback)
          assistant.has_stale = Boolean(meta.has_stale)
          // 仅在存在脱敏或追踪数据时写入对应字段
          if (meta.redacted_count) assistant.redacted_count = meta.redacted_count
          if (meta.debug_trace) assistant.debug_trace = meta.debug_trace
          // 记录降级说明
          assistant.degrade_reason = meta.degrade_reason
        // citations 事件：更新引用溯源列表
        } else if (event === 'citations') {
          assistant.citations = Array.isArray(data) ? (data as Citation[]) : []
        // delta 事件：拼接增量 Markdown 内容并跟随滚动
        } else if (event === 'delta') {
          const payload = data as { content?: string }
          if (payload?.content) {
            assistant.content_md += payload.content
            scrollToBottom(false)
          }
        // error 事件：展示流内业务错误
        } else if (event === 'error') {
          const payload = data as { message?: string }
          error.value = payload?.message || t('qa.errors.generateFailed')
        }
      },
      abortCtrl.signal,
    )
    // 首轮提问完成后，将仍为默认标题的会话自动重命名为提问前 40 字
    const conv = conversations.value.find((c) => c.id === convId)
    if (conv && (conv.title === '新对话' || conv.title === 'New Chat' || conv.title === t('qa.newConversationTitle'))) {
      conv.title = q.slice(0, 40)
    }
  } catch (err) {
    // 忽略用户主动中止触发的 AbortError，其余错误正常提示
    if ((err as Error)?.name !== 'AbortError') {
      error.value = err instanceof ApiClientError ? err.message : t('qa.errors.requestFailed')
    }
  } finally {
    // 无论成功、失败或中止，最终都退出流式态并释放控制器
    streaming.value = false
    abortCtrl = null
  }
}

/**
 * 提交单条助手回答的点赞或点踩反馈
 * @param item 目标助手消息
 * @param feedback 反馈类型
 */
async function sendFeedback(item: MessageItem, feedback: 'up' | 'down') {
  try {
    // 调用反馈接口落库
    await api(`/api/v1/qa/messages/${item.id}/feedback`, {
      method: 'POST',
      body: JSON.stringify({ feedback }),
    })
    // 请求成功后同步更新本地反馈高亮状态
    item.feedback = feedback
  } catch (err) {
    // 展示反馈提交失败提示
    error.value = err instanceof ApiClientError ? err.message : t('qa.errors.feedbackFailed')
  }
}

/**
 * 将助手回答另存为当前空间下的 FAQ 文档
 * @param item 待保存的助手消息
 */
async function saveAsNote(item: MessageItem) {
  // 必须指定目标空间后才能创建文档
  if (!props.currentSpaceId) {
    error.value = t('qa.errors.selectSpaceForNote')
    return
  }
  try {
    // 调用空间文档创建接口写入 FAQ 内容
    const doc = await api<{ id: string }>(`/api/v1/spaces/${props.currentSpaceId}/documents`, {
      method: 'POST',
      body: JSON.stringify({
        is_folder: false,
        title: t('qa.sync.defaultMsgTitle', { date: new Date().toISOString().slice(0, 10) }),
        doc_type: 'faq',
        content_md: item.content_md,
      }),
    })
    // 提示保存成功并通知父组件刷新或跳转
    notice.value = t('qa.notice.savedFaq')
    emit('savedNote', doc.id)
  } catch (err) {
    // 展示保存失败提示
    error.value = err instanceof ApiClientError ? err.message : t('qa.errors.saveNoteFailed')
  }
}

/**
 * 基于对应提问向当前空间发起缺失文档补全需求
 * @param itemIndex 触发位置的参考消息下标
 */
async function requestMissingDoc(itemIndex: number) {
  // 缺失空间上下文时拦截并提示选择空间
  if (!props.currentSpaceId) {
    error.value = t('qa.errors.selectSpaceForRequest')
    return
  }
  // 向前查找最近一条用户提问作为需求标题与描述
  let q = ''
  for (let i = itemIndex - 1; i >= 0; i--) {
    if (messages.value[i].role === 'user') {
      q = messages.value[i].content_md.trim()
      break
    }
  }
  // 未找到历史提问时使用默认兜底标题
  if (!q) q = t('qa.sync.requestFallbackTitle')
  try {
    // 提交文档补全需求工单
    await api(`/api/v1/spaces/${props.currentSpaceId}/doc-requests`, {
      method: 'POST',
      body: JSON.stringify({ title: q.slice(0, 80), description: t('qa.sync.requestDesc', { query: q }) }),
    })
    // 提示创建成功
    notice.value = t('qa.notice.requestCreated')
  } catch (err) {
    // 展示创建需求失败提示
    error.value = err instanceof ApiClientError ? err.message : t('qa.errors.createRequestFailed')
  }
}

/**
 * 开启通用模型兜底开关并重发指定回答前的用户提问
 * @param itemIndex 当前无答案助手消息下标
 */
function retryWithFallback(itemIndex: number) {
  // 向前检索最近一条用户提问
  let q = ''
  for (let i = itemIndex - 1; i >= 0; i--) {
    if (messages.value[i].role === 'user') {
      q = messages.value[i].content_md.trim()
      break
    }
  }
  // 未找到对应提问时直接退出
  if (!q) return
  // 打开通用兜底开关、回填问题并重新发送
  allowFallback.value = true
  question.value = q
  void send()
}

// 监听外部传入的初始问题，非空时自动消费并触发提问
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

// 监听外部标签页变化并同步内部状态
watch(
  () => props.initialTab,
  (val) => {
    if (val && val !== rightTab.value) rightTab.value = val
  },
)

// 监听当前空间变化，在用户未手动锁定范围时自动切换默认检索范围
watch(
  () => props.currentSpaceId,
  (next) => {
    if (next && !userPickedScope.value && scope.value === 'all') {
      // 进入具体空间时默认切到空间范围
      scope.value = 'space'
    } else if (!next && scope.value === 'space') {
      // 离开空间时回退到全部范围
      scope.value = 'all'
    }
  },
)

// 监听消息内容容器挂载变化（如从检查器切回对话），重新绑定高度观察并滚到最新消息
watch(
  msgInnerRef,
  (el) => {
    msgResizeObserver?.disconnect()
    if (!el) return
    msgResizeObserver?.observe(el)
    scrollToBottom(true)
  },
  { flush: 'post' },
)

// 组件挂载后立即拉取历史会话列表
onMounted(() => void loadConversations())

// 组件卸载时断开高度观察器
onBeforeUnmount(() => msgResizeObserver?.disconnect())
</script>

<template>
  <!-- 问答面板外层容器：full 控制全屏布局，sidebar-hidden 控制桌面端隐藏历史侧栏 -->
  <div class="qa-shell" :class="{ full: !compact, 'sidebar-hidden': !compact && !convSidebarOpen }">
    <!-- 全屏移动端历史会话抽屉遮罩层 -->
    <div v-if="!compact && mobileConvOpen" class="conv-backdrop" @click="mobileConvOpen = false" />
    <!-- 全屏模式历史会话侧栏（支持桌面固定列与移动端抽屉态） -->
    <aside v-if="!compact && (convSidebarOpen || mobileConvOpen)" class="conv-list" :class="{ 'mobile-open': mobileConvOpen }">
      <!-- 侧栏头部：历史会话标题、数量角标与收起按钮 -->
      <div class="conv-head">
        <div class="conv-head-title">
          <span>{{ t('qa.sidebar.history') }}</span>
          <span v-if="conversations.length" class="conv-count">{{ conversations.length }}</span>
        </div>
        <!-- 移动端显示关闭图标，桌面端显示折叠图标 -->
        <button type="button" class="win-btn conv-collapse-btn" :title="t('qa.sidebar.collapse')" :aria-label="t('qa.sidebar.collapse')" @click="closeConvSidebar">
          <X v-if="mobileConvOpen" :size="14" />
          <PanelLeftClose v-else :size="14" />
        </button>
      </div>
      <!-- 新建会话主按钮 -->
      <button type="button" class="new-btn" @click="newConversation">
        <Plus :size="14" />
        {{ t('qa.sidebar.newConv') }}
      </button>
      <!-- 历史会话滚动列表 -->
      <div class="conv-scroll">
        <!-- 无历史会话空态提示 -->
        <div v-if="!conversations.length" class="conv-empty">
          <MessageSquare :size="18" />
          <span>{{ t('qa.sidebar.empty') }}</span>
          <small>{{ t('qa.sidebar.emptyHint') }}</small>
        </div>
        <!-- 会话列表项：点击切换，悬停或激活时显示删除按钮 -->
        <div
          v-for="conv in conversations"
          :key="conv.id"
          class="conv-item"
          :class="{ active: conv.id === activeConvId }"
          @click="selectConversation(conv.id)"
        >
          <MessageSquare :size="13" class="conv-icon" />
          <span class="conv-title">{{ displayConvTitle(conv.title) }}</span>
          <!-- 阻止冒泡，避免点击删除同时触发切换会话 -->
          <button type="button" class="del-btn" :title="t('qa.sidebar.deleteConv')" :aria-label="t('qa.sidebar.deleteConv')" @click.stop="deleteConversation(conv.id)">
            <Trash2 :size="13" />
          </button>
        </div>
      </div>
    </aside>

    <!-- 右侧主内容区：顶部工具栏 + 检查器视图或问答视图 -->
    <section class="qa-main">
      <!-- 顶部标签栏与快捷操作区 -->
      <div class="qa-tabs">
        <!-- 桌面端侧栏收起时显示展开按钮 -->
        <button
          v-if="!compact && !convSidebarOpen"
          type="button"
          class="win-btn sidebar-open-btn desktop-only-btn"
          :title="t('qa.sidebar.expand')"
          :aria-label="t('qa.sidebar.expand')"
          @click="convSidebarOpen = true"
        >
          <PanelLeft :size="15" />
        </button>
        <!-- 移动端历史抽屉切换按钮 -->
        <button
          v-if="!compact"
          type="button"
          class="win-btn sidebar-open-btn mobile-only-btn"
          :title="t('qa.sidebar.history')"
          :aria-label="t('qa.sidebar.history')"
          @click="mobileConvOpen = !mobileConvOpen"
        >
          <PanelLeft :size="15" />
        </button>
        <!-- 问答 / 检索检查器双标签切换组 -->
        <div class="qa-tab-group" role="tablist" :aria-label="t('qa.tabs.aria')">
          <button type="button" role="tab" :aria-selected="rightTab === 'chat'" class="qa-tab" :class="{ active: rightTab === 'chat' }" @click="setRightTab('chat')">
            <Sparkles :size="13" />
            {{ t('qa.tabs.chat') }}
          </button>
          <button type="button" role="tab" :aria-selected="rightTab === 'inspector'" class="qa-tab" :class="{ active: rightTab === 'inspector' }" @click="setRightTab('inspector')">
            <SearchCheck :size="13" />
            <span>{{ compact ? t('qa.tabs.inspectorCompact') : t('qa.tabs.inspector') }}</span>
          </button>
        </div>
        <!-- 全屏模式顶栏元信息与操作按钮组（当前会话标题、同步到团队、新建对话） -->
        <div v-if="!compact" class="qa-tabs-meta">
          <span v-if="activeConvTitle && rightTab === 'chat'" class="active-conv-pill" :title="activeConvTitle">{{ activeConvTitle }}</span>
          <button
            v-if="spaces.hasWritableTeam && activeConvId && messages.length && rightTab === 'chat'"
            type="button"
            class="tabs-new-btn"
            :title="t('qa.tabs.syncConvTitle')"
            @click="openConvTeamSync"
          >
            <Users :size="13" />
            <span>{{ t('qa.tabs.syncConv') }}</span>
          </button>
          <button v-if="!convSidebarOpen" type="button" class="tabs-new-btn" @click="newConversation">
            <Plus :size="13" />
            <span>{{ t('qa.tabs.newChat') }}</span>
          </button>
        </div>
        <!-- 紧凑抽屉模式窗口操作按钮组（同步会话、全屏打开、收起抽屉） -->
        <div v-if="compact" class="qa-win-actions">
          <button
            v-if="spaces.hasWritableTeam && activeConvId && messages.length && rightTab === 'chat'"
            type="button"
            class="win-btn"
            :title="t('qa.tabs.syncConvShortTitle')"
            @click="openConvTeamSync"
          >
            <Users :size="13" />
          </button>
          <RouterLink to="/app/qa" class="win-btn" :title="t('qa.tabs.fullscreenTitle')"><Maximize2 :size="13" /></RouterLink>
          <button type="button" class="win-btn" :title="t('qa.tabs.collapsePanelTitle')" @click="emit('collapse')"><PanelRightClose :size="14" /></button>
        </div>
      </div>

      <!-- 检索检查器面板 / 聊天视图分支（保持 v-if 与 v-else 紧邻） -->
      <div v-if="rightTab === 'inspector'" class="inspector" :class="{ 'inspector-wide': compact && inspectorExpanded }">
        <div class="inspector-inner">
          <!-- 检查器头部标题与紧凑模式放大/还原按钮 -->
          <div class="insp-head">
            <div class="insp-head-title">
              <strong>{{ t('qa.inspector.title') }}</strong>
              <span v-if="!compact" class="insp-sub">{{ t('qa.inspector.subtitle') }}</span>
            </div>
            <button v-if="compact" type="button" class="insp-toggle" @click="inspectorExpanded = !inspectorExpanded">
              <Maximize2 :size="12" />
              {{ inspectorExpanded ? t('qa.inspector.collapseWide') : t('qa.inspector.expandWide') }}
            </button>
          </div>
          <!-- 尚无检索追踪记录时的空态卡片 -->
          <div v-if="!latestTrace" class="insp-empty-card">
            <div class="qa-empty-icon">
              <SearchCheck :size="22" />
            </div>
            <strong>{{ t('qa.inspector.emptyTitle') }}</strong>
            <p>{{ t('qa.inspector.emptyDesc') }}</p>
            <button v-if="!compact" type="button" class="insp-back-btn" @click="setRightTab('chat')">
              <Sparkles :size="13" />
              {{ t('qa.inspector.backToChat') }}
            </button>
          </div>
          <template v-else>
            <!-- 检索元信息卡片：原始查询词、模式/重排/降级标识及统计指标 -->
            <div class="insp-meta">
              <div class="insp-query-row">
                <span class="insp-query-label">{{ t('qa.inspector.queryLabel') }}</span>
                <strong>{{ latestTrace.raw_query }}</strong>
              </div>
              <div class="insp-flag-row">
                <span class="flag info">{{ latestTrace.mode }}</span>
                <span v-if="latestTrace.used_reranker" class="flag ok">Reranker</span>
                <span v-if="latestTrace.degraded" class="flag warn">{{ t('qa.inspector.degraded') }}</span>
              </div>
              <!-- 三列统计摘要：召回数、过滤后数量、最低置信度阈值 -->
              <div class="insp-stats">
                <div class="insp-stat"><span>{{ t('qa.inspector.retrievedCount') }}</span><strong>{{ latestTrace.retrieved_count }}</strong></div>
                <div class="insp-stat"><span>{{ t('qa.inspector.filteredCount') }}</span><strong>{{ latestTrace.filtered_count }}</strong></div>
                <div class="insp-stat"><span>{{ t('qa.inspector.minConfidence') }}</span><strong>{{ latestTrace.min_confidence }}</strong></div>
              </div>
            </div>
            <!-- 无命中候选空态与候选分块网格（保持 v-if 与 v-else 紧邻） -->
            <div v-if="!latestTrace.candidates.length" class="insp-empty-card compact-empty">{{ t('qa.inspector.noCandidates') }}</div>
            <div v-else class="insp-grid">
              <!-- 单个候选分块评分卡片：标题跳转、路径、向量/词法/重排进度条与摘要 -->
              <div v-for="cand in latestTrace.candidates" :key="cand.chunk_id" class="insp-card">
                <button type="button" class="insp-link" @click="emit('openDoc', cand.doc_id)">
                  <span>{{ cand.title }}</span>
                  <ExternalLink :size="12" />
                </button>
                <div v-if="formatHeadingPath(cand.heading_path)" class="muted-small" :title="formatHeadingPath(cand.heading_path)">{{ formatHeadingPath(cand.heading_path) }}</div>
                <!-- 各路得分可视化条形图 -->
                <div class="score-bars">
                  <div class="sb"><span>Vec</span><div class="bar"><div :style="{ width: `${Math.min(100, Math.round(cand.vec_score * 100))}%` }" /></div><em>{{ cand.vec_score.toFixed(2) }}</em></div>
                  <div class="sb"><span>Lex</span><div class="bar"><div class="lex" :style="{ width: `${Math.min(100, Math.round(cand.lex_score * 100))}%` }" /></div><em>{{ cand.lex_score.toFixed(2) }}</em></div>
                  <div v-if="cand.rerank_score !== undefined" class="sb"><span>RRk</span><div class="bar"><div class="rrk" :style="{ width: `${Math.min(100, Math.round(cand.rerank_score * 100))}%` }" /></div><em>{{ cand.rerank_score.toFixed(2) }}</em></div>
                </div>
                <p class="insp-snip">{{ formatSnippet(cand.snippet, cand.heading_path) }}</p>
              </div>
            </div>
          </template>
        </div>
      </div>

      <template v-else>
      <!-- 紧凑模式检索范围切换工具栏与新建会话按钮 -->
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
        <button type="button" class="scope-new-btn" :title="t('qa.scope.newConvTitle')" :aria-label="t('qa.scope.newConvTitle')" @click="newConversation">
          <Plus :size="14" />
        </button>
      </div>

      <!-- 对话消息滚动列表容器 -->
      <div ref="msgListRef" class="msg-list" @scroll.passive="onMsgListScroll">
        <div ref="msgInnerRef" class="msg-inner">
          <!-- 无消息空态：品牌图标、空间徽标、欢迎文案与场景化推荐提问 -->
          <div v-if="!messages.length" class="qa-empty">
            <div class="qa-empty-icon">
              <Bot :size="compact ? 22 : 26" />
            </div>
            <span v-if="!compact && spaceName" class="qa-empty-eyebrow">{{ spaceName }}</span>
            <strong>{{ t('qa.empty.title') }}</strong>
            <p>{{ t('qa.empty.desc') }}</p>
            <!-- 推荐提问快捷芯片列表 -->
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
          <!-- 消息条目渲染：按角色区分用户气泡与助手卡片 -->
          <article v-for="(item, idx) in messages" :key="item.id" class="msg" :class="item.role">
            <template v-if="item.role === 'user'">
              <!-- 用户提问气泡 -->
              <div class="user-bubble">{{ item.content_md }}</div>
            </template>
            <template v-else>
              <!-- 助手头部与状态标签区（全屏带头像名称，紧凑仅展示标签；保持 v-if 与 v-else 紧邻） -->
              <div v-if="!compact" class="asst-head">
                <span class="asst-avatar"><Bot :size="13" /></span>
                <span class="asst-name">SynapWiki AI</span>
                <div class="asst-flags">
                  <span v-if="item.is_no_answer" class="flag warn">{{ t('qa.flags.noAnswer') }}</span>
                  <span v-else-if="item.used_general_fallback" class="flag info">{{ t('qa.flags.generalFallback') }}</span>
                  <span v-else class="flag ok">{{ t('qa.flags.kbGrounded') }}</span>
                  <span v-if="item.has_stale" class="flag warn">{{ t('qa.flags.hasStale') }}</span>
                  <span v-if="item.redacted_count" class="flag info">{{ t('qa.flags.redacted', { count: item.redacted_count }) }}</span>
                </div>
              </div>
              <div v-else class="asst-flags">
                <span v-if="item.is_no_answer" class="flag warn">{{ t('qa.flags.noAnswer') }}</span>
                <span v-else-if="item.used_general_fallback" class="flag info">{{ t('qa.flags.generalFallback') }}</span>
                <span v-else class="flag ok">{{ t('qa.flags.kbGrounded') }}</span>
                <span v-if="item.has_stale" class="flag warn">{{ t('qa.flags.hasStale') }}</span>
                <span v-if="item.redacted_count" class="flag info">{{ t('qa.flags.redacted', { count: item.redacted_count }) }}</span>
              </div>
              <!-- 检索降级提示说明 -->
              <p v-if="item.degrade_reason" class="degrade-note">{{ item.degrade_reason }}</p>
              <!-- 回答 Markdown 正文渲染，流式空内容阶段展示思考中占位文案 -->
              <MarkdownPreview :source="item.content_md || (streaming ? t('qa.messages.thinking') : '')" />
              <!-- 知识库无答案且流式结束后提供的兜底重问与补全需求引导 -->
              <div v-if="item.is_no_answer && !streaming" class="no-answer-guide">
                <button type="button" class="guide-btn" @click="retryWithFallback(idx)">{{ t('qa.messages.retryWithFallback') }}</button>
                <button v-if="currentSpaceId" type="button" class="guide-btn" @click="requestMissingDoc(idx)">
                  <FileQuestion :size="12" />
                  {{ t('qa.messages.requestMissingDoc') }}
                </button>
              </div>
              <!-- 回答关联的知识库引用溯源卡片列表 -->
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
                    <span v-if="cit.stale_warning" class="cit-stale">{{ t('qa.messages.staleShort') }}</span>
                    <ExternalLink :size="12" class="cit-ext" />
                  </div>
                  <div class="cit-meta">
                    <span class="cit-path" :title="formatHeadingPath(cit.heading_path) || cit.space_slug">{{ formatHeadingPath(cit.heading_path) || cit.space_slug }}</span>
                    <span class="cit-score">{{ cit.score.toFixed(2) }}</span>
                  </div>
                </button>
              </div>
              <!-- 助手消息底部操作栏：点赞/点踩、另存 FAQ、同步团队、发起补文档需求 -->
              <div v-if="item.content_md" class="msg-actions">
                <button type="button" :class="{ active: item.feedback === 'up' }" :title="t('qa.messages.helpful')" @click="sendFeedback(item, 'up')">
                  <ThumbsUp :size="13" />
                </button>
                <button type="button" :class="{ active: item.feedback === 'down' }" :title="t('qa.messages.unhelpful')" @click="sendFeedback(item, 'down')">
                  <ThumbsDown :size="13" />
                </button>
                <button v-if="currentSpaceId" type="button" :title="t('qa.messages.saveAsFaqTitle')" @click="saveAsNote(item)">
                  <FilePlus2 :size="13" />
                  {{ t('qa.messages.saveAsFaq') }}
                </button>
                <button
                  v-if="spaces.hasWritableTeam && isPersistedMessage(item) && !streaming"
                  type="button"
                  :title="t('qa.messages.syncToTeamTitle')"
                  @click="openMsgTeamSync(item, idx)"
                >
                  <Users :size="13" />
                  {{ t('qa.messages.syncToTeam') }}
                </button>
                <button v-if="currentSpaceId && item.feedback === 'down'" type="button" :title="t('qa.messages.requestDocTitle')" @click="requestMissingDoc(idx)">
                  <FileQuestion :size="13" />
                  {{ t('qa.messages.requestDoc') }}
                </button>
              </div>
            </template>
          </article>
        </div>
      </div>

      <!-- 错误提示与成功通知横幅 -->
      <p v-if="error" class="qa-error">{{ error }}</p>
      <p v-if="notice" class="qa-notice">{{ notice }}</p>

      <!-- 底部提问输入表单（按紧凑/全屏模式渲染两套布局） -->
      <form class="qa-input" @submit.prevent="send">
        <template v-if="compact">
          <!-- 紧凑模式输入元信息行：通用兜底开关与快捷键提示 -->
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
              <span>{{ t('qa.composer.allowFallbackCompact') }}</span>
            </button>
            <span class="input-hint">{{ t('qa.composer.hintCompact') }}</span>
          </div>
          <!-- 紧凑模式输入盒：文本域与停止/发送按钮 -->
          <div class="composer">
            <textarea
              ref="textareaRef"
              v-model="question"
              rows="2"
              :placeholder="t('qa.composer.placeholderCompact')"
              @keydown.enter.exact.prevent="send"
            />
            <button v-if="streaming" type="button" class="send-btn stop" :title="t('qa.composer.stopTitle')" @click="stopStream">
              <Square :size="13" />
            </button>
            <button v-else type="submit" class="send-btn" :disabled="!question.trim()" :title="t('qa.composer.sendTitle')">
              <Send :size="14" />
            </button>
          </div>
          <!-- 紧凑模式底部快捷动作条：存为 FAQ、补文档需求、导出 -->
          <div class="qa-quick-foot">
            <button
              type="button"
              class="quick-btn"
              :disabled="!currentSpaceId || !hasAssistantMessage"
              @click="messages.length && messages[messages.length - 1].role === 'assistant' ? saveAsNote(messages[messages.length - 1]) : undefined"
            >
              <FilePlus2 :size="12" />
              {{ t('qa.messages.saveAsFaqShort') }}
            </button>
            <button
              type="button"
              class="quick-btn"
              :disabled="!currentSpaceId || !hasUserMessage"
              @click="requestMissingDoc(messages.length)"
            >
              <FileQuestion :size="12" />
              {{ t('qa.messages.requestDocShort') }}
            </button>
            <button type="button" class="quick-btn" :disabled="!currentSpaceId && !currentDocId" @click="emit('exportDoc')">
              <Download :size="12" />
              {{ t('common.actions.export') }}
            </button>
          </div>
        </template>
        <div v-else class="qa-input-inner">
          <!-- 全屏模式输入区顶部：检索范围胶囊与当前空间名提示 -->
          <div class="full-composer-top">
            <div class="scope-pills">
              <button
                v-for="opt in scopeOptions"
                :key="opt.id"
                type="button"
                class="scope-chip"
                :class="{ active: scope === opt.id }"
                :disabled="(opt.id === 'doc' && !currentDocId) || (opt.id === 'space' && !currentSpaceId)"
                :title="opt.id === 'space' && spaceName ? t('qa.scope.currentSpaceTitle', { name: spaceName }) : undefined"
                @click="selectScope(opt.id)"
              >
                {{ opt.label }}
              </button>
            </div>
            <span v-if="scope === 'space' && spaceName" class="scope-space-hint">{{ spaceName }}</span>
          </div>
          <!-- 全屏模式多行输入卡片 -->
          <div class="composer full-composer">
            <textarea
              ref="textareaRef"
              v-model="question"
              rows="2"
              :placeholder="t('qa.composer.placeholderFull')"
              @keydown.enter.exact.prevent="send"
            />
            <!-- 输入卡片底部工具条：兜底开关、快捷键提示、停止/发送按钮 -->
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
                <span>{{ t('qa.composer.allowFallback') }}</span>
              </button>
              <div class="composer-actions">
                <span class="input-hint">{{ t('qa.composer.hintFull') }}</span>
                <button v-if="streaming" type="button" class="send-btn stop" :title="t('qa.composer.stopTitle')" @click="stopStream">
                  <Square :size="13" />
                </button>
                <button v-else type="submit" class="send-btn" :disabled="!question.trim()" :title="t('qa.composer.sendTitle')">
                  <Send :size="14" />
                </button>
              </div>
            </div>
          </div>
          <!-- 输入区底部说明脚注 -->
          <p class="composer-footnote">{{ t('qa.composer.footnote') }}</p>
        </div>
      </form>
      </template>
    </section>
    <!-- 同步会话或单条问答到团队空间弹窗 -->
    <TeamSyncModal
      :open="syncOpen"
      :source-kind="syncKind"
      :source-id="syncSourceId"
      :default-title="syncDefaultTitle"
      default-doc-type="faq"
      @close="syncOpen = false"
      @synced="notice = t('qa.notice.syncedToTeam')"
      @open-doc="syncOpen = false; emit('openDoc', $event)"
    />
  </div>
</template>

<style scoped>
/* ==================== 面板整体网格布局 ==================== */
.qa-shell { display: grid; grid-template-columns: minmax(0, 1fr); width: 100%; min-width: 0; height: 100%; min-height: 0; position: relative; overflow: hidden; }
/* 全屏模式：左侧固定 268px 会话栏 + 右侧自适应主区 */
.qa-shell.full { grid-template-columns: 268px minmax(0, 1fr); background: var(--bg-canvas); }
/* 桌面端收起会话栏后恢复单列满宽 */
.qa-shell.full.sidebar-hidden { grid-template-columns: minmax(0, 1fr); }
/* 移动端遮罩层默认隐藏，仅在小屏断点下启用 */
.conv-backdrop { display: none; }

/* ==================== 历史会话侧栏 ==================== */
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
/* 侧栏顶部标题与折叠按钮行 */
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
/* 会话数量等宽数字徽标 */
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
/* 新建会话主按钮 */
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
/* 会话列表纵向滚动容器 */
.conv-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 3px;
  padding-right: 2px;
}
/* 无历史会话空态 */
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
/* 单条会话列表项 */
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
/* 当前激活会话高亮 */
.conv-item.active {
  background: var(--accent-soft);
  border-color: color-mix(in srgb, var(--accent-primary) 28%, transparent);
  color: var(--accent-primary);
  font-weight: 600;
}
.conv-icon { flex-shrink: 0; opacity: 0.65; }
.conv-item.active .conv-icon { opacity: 1; }
/* 会话标题单行截断省略 */
.conv-title { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
/* 删除按钮默认隐藏，悬停/聚焦/激活态显现 */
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

/* ==================== 右侧主区与顶部标签栏 ==================== */
.qa-main { display: flex; flex-direction: column; min-width: 0; width: 100%; min-height: 0; height: 100%; overflow: hidden; }
/* 全屏模式画布底纹背景 */
.qa-shell.full .qa-main {
  background-color: var(--bg-canvas);
  background-image: var(--canvas-pattern);
  background-size: var(--canvas-pattern-size);
}
/* 顶部标签与操作栏 */
.qa-tabs { display: flex; align-items: center; gap: 6px; height: 46px; padding: 0 10px; min-width: 0; overflow: hidden; flex-shrink: 0; border-bottom: 1px solid var(--border-subtle); background: var(--bg-chrome); }
/* 全屏顶栏采用半透明毛玻璃背景 */
.qa-shell.full .qa-tabs {
  height: 48px;
  padding: 0 16px;
  background: color-mix(in srgb, var(--bg-surface) 88%, var(--bg-canvas));
  backdrop-filter: blur(8px);
  gap: 10px;
}
/* 双标签分段控制器容器 */
.qa-tab-group { flex: 1; min-width: 0; display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 3px; padding: 3px; border-radius: var(--radius-sm); background: var(--bg-elevated); border: 1px solid var(--border-subtle); }
.qa-shell.full .qa-tab-group {
  flex: 0 0 auto;
  width: fit-content;
  display: inline-flex;
  align-items: center;
}
/* 单个标签按钮 */
.qa-tab { display: inline-flex; align-items: center; justify-content: center; gap: 4px; min-width: 0; height: 26px; padding: 0 6px; border: 0; border-radius: var(--radius-xs); background: transparent; color: var(--text-muted); font-size: 11.5px; font-weight: 500; cursor: pointer; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; transition: background-color 0.14s ease, color 0.14s ease, box-shadow 0.14s ease; }
.qa-shell.full .qa-tab { height: 27px; padding: 0 13px; }
.qa-tab:hover { color: var(--text-primary); }
.qa-tab.active { color: var(--accent-primary); font-weight: 600; background: var(--bg-surface); box-shadow: var(--shadow-xs); }
/* 全屏顶栏右侧元信息与操作按钮组 */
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
/* 顶栏新建对话 / 同步会话描边按钮 */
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
/* 紧凑抽屉右上角窗口图标操作组 */
.qa-win-actions { display: inline-flex; align-items: center; gap: 2px; flex-shrink: 0; }
.win-btn { width: 26px; height: 26px; border: 0; border-radius: var(--radius-xs); background: transparent; color: var(--text-muted); display: inline-flex; align-items: center; justify-content: center; cursor: pointer; text-decoration: none; transition: background-color 0.12s ease, color 0.12s ease; }
.win-btn:hover { background: var(--bg-elevated); color: var(--text-primary); }
/* 仅移动端显示的侧栏展开按钮 */
.mobile-only-btn { display: none; }

/* ==================== 检索检查器（Inspector） ==================== */
.inspector { flex: 1; min-height: 0; overflow-y: auto; padding: 12px; }
.qa-shell.full .inspector { padding: 24px 24px 36px; }
.inspector-inner { display: flex; flex-direction: column; gap: 10px; width: 100%; }
/* 全屏检查器居中限宽 960px */
.qa-shell.full .inspector-inner { max-width: 960px; margin: 0 auto; gap: 16px; }
/* 紧凑模式检查器放大为固定浮层 */
.inspector.inspector-wide { position: fixed; inset: 48px 24px 24px 24px; z-index: 95; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 14px; box-shadow: 0 24px 64px rgba(0, 0, 0, 0.5); padding: 20px; }
.insp-head { display: flex; justify-content: space-between; align-items: center; gap: 12px; font-size: 12.5px; }
.insp-head-title { display: grid; gap: 2px; }
.qa-shell.full .insp-head strong { font-size: 17px; font-weight: 700; letter-spacing: -0.015em; }
.insp-sub { font-size: 12.5px; color: var(--text-muted); }
.insp-toggle { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 6px; padding: 3px 8px; font-size: 11px; cursor: pointer; }
/* 检查器空态卡片 */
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
/* 空态返回对话按钮 */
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
/* 检索元信息与候选卡片通用容器 */
.insp-meta, .insp-card { background: var(--bg-elevated); border: 1px solid var(--border-subtle); border-radius: var(--radius-md); padding: 12px; display: grid; gap: 8px; font-size: 12px; min-width: 0; overflow: hidden; }
.qa-shell.full .insp-meta,
.qa-shell.full .insp-card {
  background: var(--bg-surface);
  border-radius: var(--radius-lg);
  padding: 16px 18px;
  box-shadow: var(--shadow-xs);
}
.insp-query-row { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; min-width: 0; }
.insp-query-row strong { min-width: 0; overflow-wrap: anywhere; word-break: break-word; }
/* 原始查询标签徽章 */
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
/* 三列统计指标卡 */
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
/* 候选分块网格（全屏自动多列） */
.insp-grid { display: grid; gap: 9px; min-width: 0; }
.qa-shell.full .insp-grid { grid-template-columns: repeat(auto-fill, minmax(min(360px, 100%), 1fr)); gap: 12px; }
.insp-link {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
  max-width: 100%;
  border: 0;
  background: transparent;
  color: var(--accent-primary);
  text-align: left;
  padding: 0;
  font-weight: 600;
  cursor: pointer;
  font-size: 12.5px;
}
.insp-link span { min-width: 0; overflow-wrap: anywhere; word-break: break-word; }
.insp-link svg { flex-shrink: 0; }
.insp-link:hover { text-decoration: underline; }
.muted-small { font-size: 11px; color: var(--text-muted); min-width: 0; line-height: 1.45; overflow-wrap: anywhere; word-break: break-word; }
/* 向量/词法/重排三路得分进度条 */
.score-bars { display: grid; gap: 4px; min-width: 0; }
.sb { display: grid; grid-template-columns: 30px minmax(0, 1fr) 34px; align-items: center; gap: 6px; font-size: 10.5px; color: var(--text-muted); min-width: 0; }
.sb .bar { height: 7px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 99px; overflow: hidden; }
.sb .bar > div { height: 100%; background: var(--accent-primary); border-radius: 99px; }
.sb .bar > div.lex { background: var(--accent-success); }
.sb .bar > div.rrk { background: var(--accent-warning); }
.sb em { font-style: normal; text-align: right; font-variant-numeric: tabular-nums; }
.insp-snip { margin: 0; font-size: 11.5px; color: var(--text-secondary); line-height: 1.55; min-width: 0; overflow-wrap: anywhere; word-break: break-word; }

/* ==================== 检索范围切换栏 ==================== */
.scope-bar { display: flex; align-items: center; gap: 6px; padding: 9px 12px; min-width: 0; overflow: hidden; border-bottom: 1px solid var(--border-subtle); flex-shrink: 0; }
.scope-pills { display: flex; gap: 4px; flex-wrap: wrap; min-width: 0; flex: 1; }
/* 范围胶囊按钮 */
.scope-chip { border: 1px solid transparent; background: var(--bg-elevated); color: var(--text-muted); border-radius: 99px; padding: 3px 8px; font-size: 11px; white-space: nowrap; cursor: pointer; transition: all 0.12s ease; }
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

/* ==================== 消息列表与空态欢迎页 ==================== */
.msg-list { flex: 1; min-height: 0; overflow-y: auto; padding: 14px 12px; display: flex; flex-direction: column; }
.qa-shell.full .msg-list { padding: 28px 24px 20px; }
.msg-inner { display: flex; flex-direction: column; gap: 11px; flex: 1; width: 100%; }
/* 全屏阅读区居中限宽 820px */
.qa-shell.full .msg-inner { max-width: 820px; margin: 0 auto; gap: 20px; }
/* 无消息欢迎空态 */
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
/* 推荐提问网格（全屏双列） */
.starter-list { width: 100%; max-width: 280px; display: grid; gap: 6px; margin-top: 10px; }
.qa-shell.full .starter-list {
  max-width: 660px;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
  margin-top: 16px;
}
/* 单条推荐提问芯片 */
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

/* ==================== 用户气泡与助手消息卡片 ==================== */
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
/* 助手回答卡片 */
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
/* 助手头部头像、名称与状态徽章行 */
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
/* 语义状态标签：ok（知识库有据）/ warn（无答案或陈旧）/ info（兜底或脱敏） */
.flag { font-size: 10.5px; border-radius: 99px; padding: 1px 8px; border: 1px solid transparent; }
.flag.ok { background: var(--accent-success-soft); color: var(--accent-success); border-color: color-mix(in srgb, var(--accent-success) 30%, transparent); }
.flag.warn { background: var(--accent-warning-soft); color: var(--accent-warning); border-color: color-mix(in srgb, var(--accent-warning) 30%, transparent); }
.flag.info { background: var(--accent-soft); color: var(--accent-primary); border-color: color-mix(in srgb, var(--accent-primary) 30%, transparent); }
.degrade-note { margin: 0; font-size: 11.5px; color: var(--accent-warning); }

/* ==================== 引用溯源卡片与消息操作栏 ==================== */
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
  min-width: 0;
  overflow: hidden;
  transition: border-color 0.14s ease, background-color 0.14s ease, transform 0.12s ease;
}
.cit-card:hover { border-color: var(--accent-primary); background: var(--accent-soft); }
.cit-head { display: flex; align-items: center; gap: 6px; font-size: 11.5px; min-width: 0; }
/* 引用序号角标 */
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
.cit-meta { display: flex; align-items: center; gap: 6px; min-width: 0; }
.cit-path { flex: 1; min-width: 0; font-size: 10.5px; color: var(--text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.cit-score { flex-shrink: 0; margin-left: auto; font-size: 10.5px; color: var(--text-muted); font-variant-numeric: tabular-nums; }
/* 消息底部操作按钮栏 */
.msg-actions { display: flex; gap: 6px; flex-wrap: wrap; }
.qa-shell.full .msg-actions { padding-top: 10px; border-top: 1px solid var(--border-subtle); }
.msg-actions button { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-muted); border-radius: 6px; padding: 3px 8px; font-size: 11.5px; cursor: pointer; transition: all 0.12s ease; }
.msg-actions button:hover { color: var(--text-primary); border-color: var(--border-strong); background: var(--bg-elevated); }
.msg-actions button.active { color: var(--accent-primary); border-color: var(--accent-primary); background: var(--accent-soft); }
/* 无答案操作引导按钮组 */
.no-answer-guide { display: flex; gap: 6px; flex-wrap: wrap; }
.guide-btn { display: inline-flex; align-items: center; gap: 4px; border: 1px solid color-mix(in srgb, var(--accent-warning) 45%, transparent); background: var(--accent-warning-soft); color: var(--accent-warning); border-radius: 6px; padding: 4px 10px; font-size: 11.5px; cursor: pointer; }

/* ==================== 错误/成功横幅提示 ==================== */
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

/* ==================== 底部输入表单与兜底开关 ==================== */
.qa-input { flex-shrink: 0; display: grid; gap: 8px; min-width: 0; overflow: hidden; border-top: 1px solid var(--border-subtle); padding: 10px 12px 11px; background: var(--bg-chrome); }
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
.qa-input-meta { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 4px 8px; min-width: 0; }
/* 通用兜底滑动开关 */
.fallback-switch {
  display: inline-flex; align-items: center; gap: 7px; padding: 0; border: 0; min-width: 0; text-align: left;
  background: transparent; color: var(--text-muted); font-size: 11.5px; line-height: 1.3; cursor: pointer;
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
.input-hint { font-size: 10.5px; color: var(--text-muted); opacity: 0.85; white-space: nowrap; flex-shrink: 0; }
/* 输入框外框容器 */
.composer {
  position: relative; display: flex; align-items: flex-end; gap: 6px; min-width: 0;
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
/* 聚焦时高亮边框与柔和光环 */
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
/* 全屏输入卡片底栏 */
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
/* 发送 / 停止生成按钮 */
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
/* 紧凑模式底部三等分快捷动作栏 */
.qa-quick-foot { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 5px; min-width: 0; }
.quick-btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 4px; min-width: 0; overflow: hidden; text-overflow: ellipsis;
  border: 1px solid transparent; background: var(--bg-elevated); color: var(--text-secondary);
  border-radius: var(--radius-xs); padding: 5px 4px; font-size: 11px; cursor: pointer; white-space: nowrap;
  transition: border-color 0.12s ease, background-color 0.12s ease, color 0.12s ease;
}
.quick-btn:hover:not(:disabled) { border-color: color-mix(in srgb, var(--accent-primary) 30%, transparent); background: var(--accent-soft); color: var(--accent-primary); }
.quick-btn:disabled { opacity: 0.42; background: transparent; border-color: var(--border-subtle); color: var(--text-muted); cursor: not-allowed; }

/* ==================== 响应式布局断点 ==================== */
/* 平板及窄屏（<=860px）：历史侧栏切换为抽屉，推荐提问与检查器网格降为单列 */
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
/* 手机端（<=640px）：收紧消息卡片内边距，引用卡片改为单列 */
@media (max-width: 640px) {
  .qa-shell.full .msg.assistant { padding: 14px 15px; }
  .qa-shell.full .citations { grid-template-columns: minmax(0, 1fr); }
}
</style>
