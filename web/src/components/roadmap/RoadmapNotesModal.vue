<!--
  路线图笔记弹窗组件（RoadmapNotesModal）
  职责：
  1. 管理当前路线图下的个人私密笔记与路线图共享笔记（列表检索、范围筛选、新建、编辑、保存、删除）。
  2. 提供 Markdown 编辑、分栏与安全预览能力，并集成 AI 辅助整理（润色、转博客、转手册、转 FAQ、摘要）。
  3. 管理笔记到知识库文档（新建/关联）及收件箱的同步分发、自动同步、冲突覆盖与敏感信息扫描阻断放行。
-->
<script setup lang="ts">
// 引入 Vue 响应式、计算属性、侦听器与卸载前生命周期钩子
import { computed, onBeforeUnmount, ref, watch } from 'vue'
// 引入国际化翻译方法
import { useI18n } from 'vue-i18n'
// 引入界面图标组件
import {
  AlertTriangle,
  Check,
  ExternalLink,
  FileCode2,
  FileText,
  FolderTree,
  HelpCircle,
  Inbox,
  Link2,
  Lock,
  Newspaper,
  Plus,
  RefreshCw,
  Save,
  Search,
  Sparkles,
  Square,
  Trash2,
  Unlink,
  Users,
  X,
} from 'lucide-vue-next'
// 引入 Markdown 解析器
import { marked } from 'marked'
// 引入统一日期时间格式化工具
import { formatDateTime } from '../../i18n'
// 引入后端 API 请求封装与错误类型
import { api, ApiClientError } from '../../lib/api'
// 引入 HTML 安全清洗工具，防止 XSS 注入
import { sanitizeHtml } from '../../lib/sanitize'
// 引入流式 SSE POST 请求工具，用于 AI 辅助整理
import { postSSE } from '../../lib/sse'
// 引入空间状态仓库
import { useSpaceStore } from '../../stores/space'
// 引入敏感信息扫描阻断弹窗及其结果类型
import SecretScanModal, { type SecretScanResult } from '../modals/SecretScanModal.vue'
// 引入全局确认弹窗与 Escape 键分层关闭管理器
import { confirmDialog, useEscapeLayer } from '../ui/dialog'

/**
 * 笔记同步目标记录类型
 * 描述单条路线图笔记与知识库文档或收件箱条目之间的同步绑定关系与状态。
 */
export type NoteSyncItem = {
  /** 同步关系记录 ID */
  id: string
  /** 所属路线图笔记 ID */
  note_id: string
  /** 同步目标类型：document 为知识库文档，inbox 为收件箱 */
  target_kind: 'document' | 'inbox'
  /** 目标知识库文档 ID（仅 document 类型有值） */
  document_id?: string
  /** 目标收件箱条目 ID（仅 inbox 类型有值） */
  inbox_item_id?: string
  /** 目标所属空间 ID */
  target_space_id?: string
  /** 目标所属空间名称 */
  target_space_name?: string
  /** 目标知识库文档分类 */
  target_doc_type?: 'rfc' | 'tech_doc' | 'faq' | 'blog'
  /** 目标父级目录节点 ID，null 表示根目录 */
  target_parent_id?: string | null
  /** 目标标题 */
  target_title: string
  /** 目标文档状态（如 draft / published） */
  target_status?: string
  /** 目标是否已被删除 */
  target_deleted: boolean
  /** 保存笔记时是否自动推送更新 */
  auto_sync: boolean
  /** 最近一次成功同步时的内容哈希 */
  last_synced_hash: string
  /** 最近一次成功同步时间（ISO 字符串） */
  last_synced_at: string
  /** 当前同步状态：已同步 / 待更新 / 冲突 / 目标已删除 */
  sync_state: 'synced' | 'out_of_date' | 'conflict' | 'target_deleted'
}

/**
 * 路线图笔记条目类型
 * 描述单条笔记的正文、归属节点、可见范围、编辑权限及全部同步目标。
 */
export type RoadmapNoteItem = {
  /** 笔记 ID */
  id: string
  /** 所属路线图 ID */
  roadmap_id: string
  /** 关联的路线图节点 ID，null 表示路线图全局笔记 */
  node_id: string | null
  /** 关联节点标题（展示用） */
  node_title?: string | null
  /** 作者用户 ID */
  author_id: string
  /** 作者显示名称 */
  author_name?: string
  /** 当前用户是否具备编辑权限 */
  can_edit: boolean
  /** 笔记标题 */
  title: string
  /** 笔记 Markdown 正文 */
  content_md: string
  /** 笔记标签列表 */
  tags: string[]
  /** 可见范围：private 仅作者可见，roadmap 路线图成员可见 */
  visibility: 'private' | 'roadmap'
  /** 当前正文内容哈希 */
  content_hash: string
  /** 关联的同步目标列表 */
  syncs: NoteSyncItem[]
  /** 创建时间（ISO 字符串） */
  created_at: string
  /** 最近更新时间（ISO 字符串） */
  updated_at: string
}

/**
 * 保存笔记后触发自动同步的单条执行结果
 */
type AutoSyncResult = {
  /** 同步记录 ID */
  sync_id: string
  /** 目标类型（document / inbox） */
  target_kind: string
  /** 目标标题 */
  target_title: string
  /** 是否同步成功 */
  ok: boolean
  /** 同步状态文本或错误码 */
  status: string
  /** 失败时的详细错误信息 */
  error?: string
}

/**
 * 路线图节点下拉选项类型
 */
type NoteNodeOption = {
  /** 节点 ID */
  id: string
  /** 节点标题 */
  title: string
  /** 所属阶段标题（可选，用于前缀展示） */
  stageTitle?: string
}

/**
 * 目标空间目录树节点类型
 */
type SpaceTreeItem = {
  /** 目录或文档 ID */
  id: string
  /** 目录或文档标题 */
  title: string
  /** 文档分类标识 */
  doc_type: string
  /** 是否为文件夹节点 */
  is_folder: boolean
  /** 父节点 ID，null 表示根目录 */
  parent_id: string | null
}

/** 可同步新建的知识库文档分类键 */
type DocTypeKey = 'blog' | 'rfc' | 'tech_doc' | 'faq'
/** 左侧笔记列表范围筛选键：全部 / 当前节点 / 全局 */
type ScopeFilter = 'all' | 'node' | 'global'
/** 新增同步目标模式：新建文档 / 关联已有文档 / 同步到收件箱 */
type SyncMode = 'create_doc' | 'link_doc' | 'inbox'
/** 编辑器视图模式：纯编辑 / 分栏 / 纯预览 */
type EditViewMode = 'edit' | 'split' | 'preview'
/** AI 辅助整理动作键 */
type AssistAction = 'polish' | 'to_blog' | 'to_runbook' | 'to_faq' | 'summarize'

/** 组件入参定义 */
const props = defineProps<{
  /** 控制弹窗是否打开 */
  open: boolean
  /** 当前路线图 ID */
  roadmapId: string
  /** 当前路线图标题 */
  roadmapTitle: string
  /** 当前路线图所属空间 ID */
  spaceId: string
  /** 可关联的路线图节点选项列表 */
  nodes: NoteNodeOption[]
  /** 打开弹窗时预设筛选或关联的节点 ID */
  initialNodeId?: string | null
  /** 打开弹窗时优先选中的笔记 ID */
  initialNoteId?: string | null
}>()

/** 组件对外派发事件定义 */
const emit = defineEmits<{
  /** 请求关闭弹窗 */
  close: []
  /** 笔记新增、保存、删除或同步状态变化后通知父组件刷新 */
  changed: []
  /** 请求打开同步后的知识库文档 */
  openDoc: [docId: string]
}>()

// 获取空间状态仓库实例
const spaces = useSpaceStore()
// 获取国际化翻译函数
const { t, locale } = useI18n()

// 当前路线图的全部笔记列表
const notes = ref<RoadmapNoteItem[]>([])
// 笔记列表加载中标志
const loading = ref(false)
// 当前笔记保存中标志
const saving = ref(false)
// 同步请求执行中标志
const syncing = ref(false)
// 全局错误提示文案
const error = ref('')
// 成功或结果提示文案
const notice = ref('')
// 左侧列表范围筛选状态
const scopeFilter = ref<ScopeFilter>('all')
// 左侧列表搜索关键词
const searchQuery = ref('')
// 当前选中的笔记 ID
const selectedId = ref<string | null>(null)
// 右侧编辑器视图模式
const editMode = ref<EditViewMode>('split')

// 草稿字段
// 草稿标题
const draftTitle = ref('')
// 草稿 Markdown 正文
const draftContent = ref('')
// 草稿标签输入文本（支持逗号或空格分隔）
const draftTags = ref('')
// 草稿关联的节点 ID（空串表示全局）
const draftNodeId = ref('')
// 草稿可见范围
const draftVisibility = ref<'private' | 'roadmap'>('private')
// 草稿是否存在未保存修改
const dirty = ref(false)
// 回填草稿期间的保护锁，防止触发脏状态标记
let hydrating = false

// 同步目标表单
// 新增同步目标表单是否展开
const syncFormOpen = ref(false)
// 当前选中的同步创建模式
const syncMode = ref<SyncMode>('create_doc')
// 新建文档模式下的目标文档类型
const syncTargetType = ref<DocTypeKey>('blog')
// 目标知识库空间 ID
const syncTargetSpaceId = ref('')
// 新建文档模式下的目标目录 ID
const syncTargetParentId = ref('')
// 新建文档模式下的自定义标题
const syncTargetTitle = ref('')
// 新建文档后是否直接发布并触发敏感信息扫描
const syncPublish = ref(false)
// 保存笔记时是否开启自动同步
const syncAutoSync = ref(true)
// 关联已有文档模式下选中的文档 ID
const syncExistingDocId = ref('')
// 关联已有文档模式下是否仅建立关联而不覆盖内容
const syncLinkOnly = ref(true)
// 当前目标空间的目录与文档树数据
const targetTree = ref<SpaceTreeItem[]>([])
// 目标空间目录树加载状态
const treeLoading = ref(false)

// AI 辅助整理
// AI 流式生成进行中标志
const aiBusy = ref(false)
// 当前正在执行的 AI 动作键
const aiAction = ref<AssistAction | ''>('')
// AI 生成的预览 Markdown 文本
const aiPreview = ref('')
// AI 生成失败时的错误文案
const aiError = ref('')
// AI 流式请求的取消控制器
let aiAbort: AbortController | null = null

// Secret Scanning 阻断弹窗
// 敏感信息扫描阻断弹窗显隐状态
const scanOpen = ref(false)
// 敏感信息扫描详情结果
const scanResult = ref<SecretScanResult | null>(null)
// 敏感信息扫描弹窗标题
const scanTitle = ref('')
// 用户确认放行后待重试执行的同步回调
let pendingBypassAction: (() => Promise<void>) | null = null

/** 文档类型元数据映射：提供多语言全称、简称及对应图标 */
const docTypeMeta = computed<Record<DocTypeKey, { label: string; short: string; icon: typeof Newspaper }>>(() => ({
  // 博客文章配置
  blog: { label: t('roadmap.docTypes.blog.label'), short: t('roadmap.docTypes.blog.short'), icon: Newspaper },
  // RFC 方案配置
  rfc: { label: t('roadmap.docTypes.rfc.label'), short: t('roadmap.docTypes.rfc.short'), icon: FileCode2 },
  // 技术文档配置
  tech_doc: { label: t('roadmap.docTypes.tech_doc.label'), short: t('roadmap.docTypes.tech_doc.short'), icon: FolderTree },
  // FAQ 问答配置
  faq: { label: t('roadmap.docTypes.faq.label'), short: t('roadmap.docTypes.faq.short'), icon: HelpCircle },
}))

/** 同步状态展示文案映射 */
const syncStateLabel = computed<Record<NoteSyncItem['sync_state'], string>>(() => ({
  // 已同步
  synced: t('roadmap.notes.syncState.synced'),
  // 待更新（源笔记已变更）
  out_of_date: t('roadmap.notes.syncState.out_of_date'),
  // 同步冲突（目标已被修改）
  conflict: t('roadmap.notes.syncState.conflict'),
  // 目标已删除
  target_deleted: t('roadmap.notes.syncState.target_deleted'),
}))

/** AI 辅助整理快捷按钮列表 */
const aiActions = computed<{ key: AssistAction; label: string }[]>(() => [
  // 润色表达
  { key: 'polish', label: t('roadmap.notes.aiActions.polish') },
  // 整理为博客
  { key: 'to_blog', label: t('roadmap.notes.aiActions.to_blog') },
  // 整理为运维手册
  { key: 'to_runbook', label: t('roadmap.notes.aiActions.to_runbook') },
  // 提炼为 FAQ
  { key: 'to_faq', label: t('roadmap.notes.aiActions.to_faq') },
  // 生成摘要
  { key: 'summarize', label: t('roadmap.notes.aiActions.summarize') },
])

// 注册 Escape 键关闭层：仅在弹窗打开且未显示敏感信息扫描子弹窗时响应
useEscapeLayer(() => props.open && !scanOpen.value, () => {
  // 异步执行带未保存提示的关闭流程
  void handleClose()
}, 110)

/** 全部可写空间列表（合并个人与团队空间并过滤只读空间） */
const allSpaces = computed(() => [...spaces.personal, ...spaces.team].filter((s) => s.can_write !== false))
/** 可写的个人空间列表 */
const writablePersonalSpaces = computed(() => spaces.personal.filter((s) => s.can_write !== false))
/** 可写的团队空间列表 */
const writableTeamSpaces = computed(() => spaces.writableTeams)
/** 当前路线图是否位于个人空间 */
const isCurrentPersonalRoadmap = computed(() => spaces.isPersonalSpace(props.spaceId))

/** 目标空间树中的文件夹选项列表 */
const availableFolders = computed(() => targetTree.value.filter((item) => item.is_folder))
/** 目标空间树中的非文件夹文档选项列表 */
const availableDocs = computed(() => targetTree.value.filter((item) => !item.is_folder))

/** 当前选中的笔记对象，未选中或不存在时返回 null */
const activeNote = computed(() => notes.value.find((n) => n.id === selectedId.value) ?? null)

/** 结合范围筛选与关键词检索后的左侧笔记列表 */
const filteredNotes = computed(() => {
  // 规范化搜索关键词（去首尾空白并转小写）
  const q = searchQuery.value.trim().toLowerCase()
  // 按范围条件与关键词匹配过滤笔记
  return notes.value.filter((n) => {
    // 筛选当前节点时，排除不归属于 initialNodeId 的笔记
    if (scopeFilter.value === 'node' && props.initialNodeId && n.node_id !== props.initialNodeId) {
      return false
    }
    // 筛选全局笔记时，排除已绑定节点的笔记
    if (scopeFilter.value === 'global' && n.node_id !== null) {
      return false
    }
    // 无搜索关键词时直接保留
    if (!q) return true
    // 匹配标题、正文、标签或关联节点标题
    return (
      n.title.toLowerCase().includes(q) ||
      n.content_md.toLowerCase().includes(q) ||
      n.tags.some((t) => t.toLowerCase().includes(q)) ||
      (n.node_title || '').toLowerCase().includes(q)
    )
  })
})

/** 编辑器草稿正文的安全 HTML 预览结果 */
const renderedPreview = computed(() => {
  // 去除草稿正文首尾空白
  const src = draftContent.value.trim()
  // 内容为空时返回空串
  if (!src) return ''
  // 同步解析 Markdown（开启换行与 GFM 语法）
  const parsed = marked.parse(src, { async: false, breaks: true, gfm: true })
  // 对解析结果执行 HTML 安全清洗
  return sanitizeHtml(typeof parsed === 'string' ? parsed : '')
})

/** AI 生成预览内容的安全 HTML 渲染结果 */
const renderedAiPreview = computed(() => {
  // 去除 AI 输出首尾空白
  const src = aiPreview.value.trim()
  // 内容为空时返回空串
  if (!src) return ''
  // 同步解析 Markdown（开启换行与 GFM 语法）
  const parsed = marked.parse(src, { async: false, breaks: true, gfm: true })
  // 对解析结果执行 HTML 安全清洗
  return sanitizeHtml(typeof parsed === 'string' ? parsed : '')
})

/** 初始关联节点的显示标题，用于范围 Tab 的悬浮提示 */
const initialNodeTitle = computed(() => {
  // 未传入初始节点 ID 时返回空串
  if (!props.initialNodeId) return ''
  // 从节点列表中查找标题，未命中时使用默认兜底文案
  return props.nodes.find((n) => n.id === props.initialNodeId)?.title ?? t('roadmap.notes.currentNodeFallback')
})

/**
 * 将指定笔记的数据回填到右侧草稿表单字段
 * 回填期间开启 hydrating 保护锁，避免 watcher 误标记为未保存。
 */
function hydrateDraft(note: RoadmapNoteItem | null) {
  // 开启回填保护锁
  hydrating = true
  // 未提供笔记时清空所有草稿字段并重置可见性为私密
  if (!note) {
    draftTitle.value = ''
    draftContent.value = ''
    draftTags.value = ''
    draftNodeId.value = ''
    draftVisibility.value = 'private'
  } else {
    // 将笔记标题写入草稿
    draftTitle.value = note.title
    // 将笔记 Markdown 正文写入草稿
    draftContent.value = note.content_md
    // 将标签数组拼接为空格分隔字符串供输入框编辑
    draftTags.value = (note.tags || []).join(' ')
    // 将关联节点 ID 写入草稿（null 转为空串）
    draftNodeId.value = note.node_id || ''
    // 将笔记可见范围写入草稿
    draftVisibility.value = note.visibility
  }
  // 重置脏状态为已保存
  dirty.value = false
  // 关闭回填保护锁
  hydrating = false
}

// 侦听所有草稿字段变动，非回填阶段且当前笔记可编辑时标记为未保存
watch([draftTitle, draftContent, draftTags, draftNodeId, draftVisibility], () => {
  if (!hydrating && activeNote.value?.can_edit) {
    dirty.value = true
  }
})

// 侦听弹窗开关状态，打开时重置提示并并行拉取笔记列表与空间目录树
watch(
  () => props.open,
  async (isOpen) => {
    // 关闭弹窗时中止可能仍在进行的 AI 生成流
    if (!isOpen) {
      stopAI()
      return
    }
    // 清空上次打开遗留的错误与提示信息
    error.value = ''
    notice.value = ''
    // 清空 AI 预览输出与错误信息
    aiPreview.value = ''
    aiError.value = ''
    // 默认收起新增同步目标表单
    syncFormOpen.value = false
    // 存在初始节点时默认筛选当前节点笔记，否则展示全部
    scopeFilter.value = props.initialNodeId ? 'node' : 'all'
    // 默认将同步目标空间指向当前路线图所在空间
    syncTargetSpaceId.value = props.spaceId
    // 并行加载路线图笔记列表和目标空间目录树
    await Promise.all([loadNotes(props.initialNoteId || null), loadTargetTree(props.spaceId)])
    // 若空间列表尚未缓存，则后台补拉一次空间数据
    if (!allSpaces.value.length) {
      void spaces.load().catch(() => {})
    }
  },
)

// 侦听同步目标空间切换，清空已选目录与已有文档并重新加载目录树
watch(syncTargetSpaceId, (sid) => {
  // 清空旧空间下选中的目标目录
  syncTargetParentId.value = ''
  // 清空旧空间下选中的已有文档
  syncExistingDocId.value = ''
  // 弹窗打开且存在有效空间 ID 时异步刷新目录树
  if (sid && props.open) {
    void loadTargetTree(sid)
  }
})

// 组件卸载前确保中止未完成的 AI SSE 请求
onBeforeUnmount(() => {
  stopAI()
})

/**
 * 解析标签输入框文本为去重前的纯净标签数组
 * 支持英文逗号、中文逗号或空白分隔，并自动移除前导 `#`。
 */
function parseTagsInput(raw: string): string[] {
  return raw
    // 按中英文逗号及任意空白切分
    .split(/[,，\s]+/)
    // 去掉前导 # 并裁剪首尾空白
    .map((item) => item.replace(/^#/, '').trim())
    // 过滤空字符串
    .filter(Boolean)
}

/**
 * 格式化 ISO 时间字符串为列表展示用的月-日 时:分格式
 */
function formatTime(iso: string): string {
  // 调用全局日期时间格式化工具（24 小时制）
  return formatDateTime(iso, {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

/**
 * 获取同步目标的简称标签（收件箱、文档子类型简称或通用文档）
 */
function syncKindLabel(sync: NoteSyncItem): string {
  // 目标为收件箱时返回收件箱文案
  if (sync.target_kind === 'inbox') return t('roadmap.docTypes.inbox')
  // 目标存在对应文档类型元数据时返回其简称
  if (sync.target_doc_type && docTypeMeta.value[sync.target_doc_type]) {
    return docTypeMeta.value[sync.target_doc_type].short
  }
  // 其他情况兜底返回通用文档简称
  return t('roadmap.docTypes.doc')
}

/**
 * 用服务端返回的最新笔记对象更新本地列表，必要时同步刷新当前草稿
 */
function replaceNote(updated: RoadmapNoteItem) {
  // 在当前列表中查找同 ID 记录索引
  const idx = notes.value.findIndex((n) => n.id === updated.id)
  // 已存在则原地替换，否则插入列表顶部
  if (idx >= 0) {
    notes.value.splice(idx, 1, updated)
  } else {
    notes.value.unshift(updated)
  }
  // 若更新的是当前选中笔记，则重新回填草稿以保持内容与同步状态最新
  if (selectedId.value === updated.id) {
    hydrateDraft(updated)
  }
}

/**
 * 拉取当前路线图下的全部笔记列表，并按优先级自动选中目标笔记
 */
async function loadNotes(preferId?: string | null) {
  // 缺少路线图 ID 时直接跳过
  if (!props.roadmapId) return
  // 开启加载态并清除旧错误
  loading.value = true
  error.value = ''
  try {
    // 调用后端接口获取笔记列表
    const list = await api<RoadmapNoteItem[]>(`/api/v1/roadmaps/${props.roadmapId}/notes`)
    // 更新本地列表状态
    notes.value = list
    // 初始化待选中的目标笔记变量
    let target: RoadmapNoteItem | undefined
    // 第一优先级：使用调用方指定的高优笔记 ID
    if (preferId) {
      target = list.find((n) => n.id === preferId)
    }
    // 第二优先级：保留当前已选中的笔记 ID
    if (!target && selectedId.value) {
      target = list.find((n) => n.id === selectedId.value)
    }
    // 第三优先级：取筛选结果首条，若筛选为空则兜底取全量首条
    if (!target) {
      const pool = filteredNotes.value
      target = pool[0] ?? list[0]
    }
    // 更新当前选中笔记 ID 并回填草稿表单
    selectedId.value = target?.id ?? null
    hydrateDraft(target ?? null)
  } catch (err) {
    // 展示后端返回错误或通用加载失败文案
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.notes.errors.loadFailed')
  } finally {
    // 无论成败均关闭加载态
    loading.value = false
  }
}

/**
 * 拉取指定知识库空间的目录与文档树，供新建目录选择和关联已有文档使用
 */
async function loadTargetTree(spaceId: string) {
  // 空间 ID 为空时清空目录树并返回
  if (!spaceId) {
    targetTree.value = []
    return
  }
  // 开启目录树加载中状态
  treeLoading.value = true
  try {
    // 请求目标空间目录树接口
    targetTree.value = await api<SpaceTreeItem[]>(`/api/v1/spaces/${spaceId}/tree`)
  } catch {
    // 拉取失败时静默降级为空数组
    targetTree.value = []
  } finally {
    // 结束目录树加载态
    treeLoading.value = false
  }
}

/**
 * 切换左侧选中的笔记；存在未保存草稿时先弹确认框避免丢失编辑内容
 */
async function selectNote(note: RoadmapNoteItem) {
  // 点击当前已选中笔记时直接忽略
  if (note.id === selectedId.value) return
  // 当前笔记可编辑且存在脏改动时提示用户确认放弃未保存内容
  if (dirty.value && activeNote.value?.can_edit) {
    const ok = await confirmDialog({
      title: t('roadmap.notes.dialogs.switchTitle'),
      message: t('roadmap.notes.dialogs.switchMessage'),
      confirmText: t('roadmap.notes.dialogs.switchConfirm'),
      tone: 'warning',
    })
    // 用户取消切换时中止
    if (!ok) return
  }
  // 停止旧笔记可能仍在运行的 AI 生成任务
  stopAI()
  // 清空 AI 输出、错误与顶部状态提示
  aiPreview.value = ''
  aiError.value = ''
  error.value = ''
  notice.value = ''
  // 切换选中 ID 并回填新笔记草稿
  selectedId.value = note.id
  hydrateDraft(note)
}

/**
 * 在当前路线图下新建一条笔记；若当前笔记有未保存更改则先静默保存
 */
async function createNote() {
  // 缺少路线图 ID 时不执行创建
  if (!props.roadmapId) return
  // 当前可编辑笔记存在脏改动时先跳过自动同步保存一次，失败则终止新建
  if (dirty.value && activeNote.value?.can_edit) {
    const saved = await saveNote(true)
    if (!saved) return
  }
  // 清空旧错误与提示文案
  error.value = ''
  notice.value = ''
  // 当前处于节点筛选视图时自动将新笔记绑定到该初始节点
  const useNodeId = scopeFilter.value === 'node' ? props.initialNodeId || null : null
  // 查找绑定节点标题用于生成默认笔记标题
  const nodeLabel = useNodeId ? props.nodes.find((n) => n.id === useNodeId)?.title : ''
  // 组合多语言默认笔记标题
  const defaultTitle = t('roadmap.notes.defaultNoteTitle', { name: nodeLabel || props.roadmapTitle })
  try {
    // 调用创建接口写入私密默认笔记
    const created = await api<RoadmapNoteItem>(`/api/v1/roadmaps/${props.roadmapId}/notes`, {
      method: 'POST',
      body: JSON.stringify({
        node_id: useNodeId,
        title: defaultTitle,
        content_md: `# ${defaultTitle}\n\n`,
        tags: [],
        visibility: 'private',
      }),
    })
    // 将新建笔记插入列表顶部并设为当前编辑项
    notes.value.unshift(created)
    selectedId.value = created.id
    // 回填草稿并切换到分栏编辑模式
    hydrateDraft(created)
    editMode.value = 'split'
    // 通知父组件路线图笔记数据已变化
    emit('changed')
  } catch (err) {
    // 显示服务端或通用创建失败错误提示
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.notes.errors.createFailed')
  }
}

/**
 * 保存当前选中笔记的草稿改动，并按需反馈自动同步结果
 */
async function saveNote(skipAutoSync = false): Promise<boolean> {
  // 获取当前选中笔记
  const cur = activeNote.value
  // 无选中笔记或无编辑权限时直接返回 false
  if (!cur || !cur.can_edit) return false
  // 裁剪标题并校验非空
  const title = draftTitle.value.trim()
  if (!title) {
    error.value = t('roadmap.notes.errors.titleRequired')
    return false
  }
  // 开启保存状态并清空旧提示
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    // 提交 PATCH 请求保存笔记正文、标签、关联节点与可见范围
    const res = await api<{ note: RoadmapNoteItem; auto_sync_results: AutoSyncResult[] }>(
      `/api/v1/roadmaps/${props.roadmapId}/notes/${cur.id}`,
      {
        method: 'PATCH',
        body: JSON.stringify({
          title,
          content_md: draftContent.value,
          tags: parseTagsInput(draftTags.value),
          node_id: draftNodeId.value || null,
          clear_node_id: !draftNodeId.value,
          visibility: draftVisibility.value,
          skip_auto_sync: skipAutoSync,
        }),
      },
    )
    // 用最新响应替换本地记录并通知父组件刷新
    replaceNote(res.note)
    emit('changed')
    // 未跳过自动同步且存在自动同步结果时，汇总成功与失败数提示用户
    if (!skipAutoSync && res.auto_sync_results?.length) {
      // 统计自动同步成功数量
      const okCount = res.auto_sync_results.filter((r) => r.ok).length
      // 收集自动同步失败记录
      const fails = res.auto_sync_results.filter((r) => !r.ok)
      // 有失败项时展示部分成功与错误详情，否则展示全部同步成功
      if (fails.length) {
        notice.value = t('roadmap.notes.notices.savedWithPartialSync', {
          ok: okCount,
          fail: fails.length,
          details: fails.map((f) => f.error || f.status).join(t('roadmap.notes.errorJoiner')),
        })
      } else {
        notice.value = t('roadmap.notes.notices.savedWithSync', { count: okCount })
      }
    } else if (!skipAutoSync) {
      // 无自动同步目标且非静默保存时展示基础保存成功提示
      notice.value = t('roadmap.notes.notices.saved')
    }
    return true
  } catch (err) {
    // 记录保存失败原因并返回 false
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.notes.errors.saveFailed')
    return false
  } finally {
    // 结束保存中状态
    saving.value = false
  }
}

/**
 * 经用户危险操作确认后删除指定笔记，并自动回退选中下一条可见笔记
 */
async function deleteNote(note: RoadmapNoteItem) {
  // 无编辑权限时直接忽略
  if (!note.can_edit) return
  // 弹出删除确认框
  const ok = await confirmDialog({
    title: t('roadmap.notes.dialogs.deleteTitle'),
    message: t('roadmap.notes.dialogs.deleteMessage', { title: note.title }),
    detail: t('roadmap.notes.dialogs.deleteDetail'),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  // 用户取消删除时直接返回
  if (!ok) return
  // 清空旧错误与提示信息
  error.value = ''
  notice.value = ''
  try {
    // 请求后端删除笔记接口
    await api(`/api/v1/roadmaps/${props.roadmapId}/notes/${note.id}`, { method: 'DELETE' })
    // 从本地列表中移除已删除条目
    notes.value = notes.value.filter((n) => n.id !== note.id)
    // 若删除的正是当前选中笔记，则切换到筛选或全量列表的首条笔记
    if (selectedId.value === note.id) {
      const next = filteredNotes.value[0] ?? notes.value[0] ?? null
      selectedId.value = next?.id ?? null
      hydrateDraft(next)
    }
    // 通知父组件同步更新外部统计
    emit('changed')
  } catch (err) {
    // 展示删除失败错误信息
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.notes.errors.deleteFailed')
  }
}

/**
 * 统一执行笔记同步请求；支持保存前自动落盘、冲突确认覆盖及敏感信息扫描放行重试
 */
async function runSyncRequest(
  payload: Record<string, unknown>,
  onSuccess: (note: RoadmapNoteItem, sync: NoteSyncItem) => void,
) {
  // 获取当前选中笔记
  const cur = activeNote.value
  // 无笔记或无编辑权限时终止同步
  if (!cur || !cur.can_edit) return
  // 存在未保存草稿时先跳过自动同步执行一次保存，保存失败则取消推送
  if (dirty.value) {
    const saved = await saveNote(true)
    if (!saved) return
  }
  // 开启同步中标志并清空旧提示
  syncing.value = true
  error.value = ''
  notice.value = ''
  try {
    // 调用笔记同步接口创建或更新同步目标
    const res = await api<{ sync: NoteSyncItem; note: RoadmapNoteItem }>(
      `/api/v1/roadmaps/${props.roadmapId}/notes/${cur.id}/sync`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
      },
    )
    // 更新本地笔记数据并通知父组件
    replaceNote(res.note)
    emit('changed')
    // 执行调用方提供的成功回调
    onSuccess(res.note, res.sync)
  } catch (err) {
    // 命中同步冲突错误时弹确认框，用户同意后携带 force_overwrite 重试
    if (err instanceof ApiClientError && err.code === 'SYNC_CONFLICT') {
      const overwrite = await confirmDialog({
        title: t('roadmap.notes.dialogs.conflictTitle'),
        message: t('roadmap.notes.dialogs.conflictMessage'),
        detail: t('roadmap.notes.dialogs.conflictDetail'),
        confirmText: t('roadmap.notes.dialogs.conflictConfirm'),
        tone: 'warning',
      })
      if (overwrite) {
        await runSyncRequest({ ...payload, force_overwrite: true }, onSuccess)
      }
      return
    }
    // 命中敏感信息扫描阻断时弹出 SecretScanModal 并保存放行重试闭包
    if (err instanceof ApiClientError && err.code === 'SECRET_DETECTED' && err.details) {
      scanTitle.value = t('roadmap.notes.dialogs.secretScanTitle')
      scanResult.value = err.details as SecretScanResult
      pendingBypassAction = async () => {
        await runSyncRequest({ ...payload, bypass_secret_scan: true }, onSuccess)
      }
      scanOpen.value = true
      return
    }
    // 其他异常统一写入错误提示栏
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.notes.errors.syncFailed')
  } finally {
    // 关闭同步中状态
    syncing.value = false
  }
}

/**
 * 提交新增同步目标表单，根据 syncMode 分发为同步收件箱、关联已有文档或新建文档
 */
async function submitAddSync() {
  // 模式一：同步至收件箱
  if (syncMode.value === 'inbox') {
    await runSyncRequest(
      {
        target_kind: 'inbox',
        auto_sync: syncAutoSync.value,
      },
      () => {
        // 成功后收起表单并展示收件箱同步提示
        syncFormOpen.value = false
        notice.value = t('roadmap.notes.notices.syncedInbox')
      },
    )
    return
  }
  // 模式二：关联或覆盖已有知识库文档
  if (syncMode.value === 'link_doc') {
    // 校验是否已选中目标文档
    if (!syncExistingDocId.value) {
      error.value = t('roadmap.notes.errors.selectDocRequired')
      return
    }
    await runSyncRequest(
      {
        target_kind: 'document',
        existing_document_id: syncExistingDocId.value,
        link_only: syncLinkOnly.value,
        auto_sync: syncAutoSync.value,
      },
      (_, sync) => {
        // 成功后收起表单、重置所选文档并按模式展示关联或覆盖提示
        syncFormOpen.value = false
        syncExistingDocId.value = ''
        notice.value = syncLinkOnly.value
          ? t('roadmap.notes.notices.linkedDoc', { title: sync.target_title })
          : t('roadmap.notes.notices.overwrittenDoc', { title: sync.target_title })
      },
    )
    return
  }
  // 模式三：在指定空间与目录下新建文档并同步
  await runSyncRequest(
    {
      target_kind: 'document',
      target_space_id: syncTargetSpaceId.value || props.spaceId,
      target_doc_type: syncTargetType.value,
      target_parent_id: syncTargetParentId.value || null,
      target_title: syncTargetTitle.value.trim(),
      publish: syncPublish.value,
      auto_sync: syncAutoSync.value,
    },
    (_, sync) => {
      // 成功后收起表单、清空标题输入并提示结果
      syncFormOpen.value = false
      syncTargetTitle.value = ''
      notice.value = t('roadmap.notes.notices.syncedTarget', {
        kind: syncKindLabel(sync),
        title: sync.target_title,
      })
      // 刷新目标空间目录树以反映新建文档
      void loadTargetTree(syncTargetSpaceId.value || props.spaceId)
    },
  )
}

/**
 * 手动将当前笔记最新内容推送到已存在的同步目标
 */
async function pushExistingSync(sync: NoteSyncItem) {
  await runSyncRequest(
    {
      sync_id: sync.id,
      target_kind: sync.target_kind,
      auto_sync: sync.auto_sync,
    },
    (_, updatedSync) => {
      // 推送成功后展示目标标题更新提示
      notice.value = t('roadmap.notes.notices.pushedUpdate', { title: updatedSync.target_title })
    },
  )
}

/**
 * 切换指定同步关系的“保存时自动同步”开关
 */
async function toggleAutoSync(sync: NoteSyncItem) {
  // 获取当前笔记并校验编辑权限
  const cur = activeNote.value
  if (!cur || !cur.can_edit) return
  // 清空旧错误提示
  error.value = ''
  try {
    // 调用 PATCH 接口反转 auto_sync 状态
    const updated = await api<RoadmapNoteItem>(
      `/api/v1/roadmaps/${props.roadmapId}/notes/${cur.id}/syncs/${sync.id}`,
      {
        method: 'PATCH',
        body: JSON.stringify({ auto_sync: !sync.auto_sync }),
      },
    )
    // 更新本地笔记记录
    replaceNote(updated)
  } catch (err) {
    // 展示切换自动同步失败提示
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.notes.errors.toggleAutoSyncFailed')
  }
}

/**
 * 经用户确认后解除笔记与指定目标之间的同步绑定关系
 */
async function removeSync(sync: NoteSyncItem) {
  // 获取当前笔记并校验编辑权限
  const cur = activeNote.value
  if (!cur || !cur.can_edit) return
  // 弹出解除关联确认弹窗
  const ok = await confirmDialog({
    title: t('roadmap.notes.dialogs.unlinkTitle'),
    message: t('roadmap.notes.dialogs.unlinkMessage', { title: sync.target_title }),
    detail: t('roadmap.notes.dialogs.unlinkDetail'),
    confirmText: t('roadmap.notes.dialogs.unlinkConfirm'),
    tone: 'warning',
  })
  // 用户取消时退出
  if (!ok) return
  // 清空旧错误
  error.value = ''
  try {
    // 调用 DELETE 接口移除同步绑定并同时解除节点关联
    const updated = await api<RoadmapNoteItem>(
      `/api/v1/roadmaps/${props.roadmapId}/notes/${cur.id}/syncs/${sync.id}?unlink_node=true`,
      { method: 'DELETE' },
    )
    // 刷新本地笔记、通知父组件并显示解绑成功提示
    replaceNote(updated)
    emit('changed')
    notice.value = t('roadmap.notes.notices.unlinked')
  } catch (err) {
    // 展示解除关联失败提示
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.notes.errors.unlinkFailed')
  }
}

/**
 * 敏感信息扫描弹窗确认忽略风险放行后，重试挂起的同步操作
 */
async function onSecretBypass() {
  // 暂存待执行回调，防止关闭弹窗时丢失引用
  const fn = pendingBypassAction
  // 关闭敏感信息弹窗并清空挂起引用
  scanOpen.value = false
  pendingBypassAction = null
  // 执行带 bypass_secret_scan 标记的重试请求
  if (fn) await fn()
}

/**
 * 中止当前正在进行的 AI 辅助整理流式请求并重置忙碌状态
 */
function stopAI() {
  // 通知 fetch/SSE AbortController 取消连接
  aiAbort?.abort()
  // 清理控制器引用与生成中标记
  aiAbort = null
  aiBusy.value = false
}

/**
 * 发起指定动作的 AI 辅助整理 SSE 请求，并将增量内容流式拼接到预览区
 */
async function runAIFormat(action: AssistAction) {
  // 提取并裁剪草稿正文
  const src = draftContent.value.trim()
  // 正文为空时直接提示无法执行 AI 整理
  if (!src) {
    aiError.value = t('roadmap.notes.aiEmptyError')
    return
  }
  // 中止可能存在的上一次 AI 请求
  stopAI()
  // 创建新的请求取消控制器并保存为当前活跃控制器
  const ctrl = new AbortController()
  aiAbort = ctrl
  // 记录动作类型、清空预览与错误并进入忙碌态
  aiAction.value = action
  aiPreview.value = ''
  aiError.value = ''
  aiBusy.value = true
  try {
    // 调用后端 AI 辅助接口接收 SSE 增量事件
    await postSSE(
      '/api/v1/ai/assist',
      {
        action,
        selection_md: src,
        context_md:
          locale.value === 'en-US'
            ? `Roadmap: ${props.roadmapTitle}\nNote title: ${draftTitle.value}`
            : `路线图：${props.roadmapTitle}\n笔记标题：${draftTitle.value}`,
      },
      ({ event, data }) => {
        // 丢弃已被新请求或 stopAI 取代的过期回调
        if (aiAbort !== ctrl) return
        // delta 事件累加生成的 Markdown 文本
        if (event === 'delta') {
          const payload = data as { content?: string }
          if (payload?.content) aiPreview.value += payload.content
        } else if (event === 'error') {
          // error 事件显示后端返回的 AI 错误文案
          const payload = data as { message?: string }
          aiError.value = payload?.message || t('roadmap.notes.aiFailed')
        }
      },
      ctrl.signal,
    )
  } catch (err) {
    // 忽略过期请求及主动 Abort 引发的中断异常
    if (aiAbort !== ctrl || (err as Error)?.name === 'AbortError') return
    // 其他网络或业务错误写入 AI 错误提示
    aiError.value = err instanceof ApiClientError ? err.message : t('roadmap.notes.aiRequestFailed')
  } finally {
    // 仅在仍为当前活跃请求时复位忙碌态与控制器
    if (aiAbort === ctrl) {
      aiBusy.value = false
      aiAbort = null
    }
  }
}

/**
 * 将 AI 生成的预览内容应用到当前草稿正文并标记为待保存
 */
function applyAiPreview() {
  // 无有效预览内容时直接忽略
  if (!aiPreview.value.trim()) return
  // 覆盖草稿正文并标记存在未保存修改
  draftContent.value = aiPreview.value
  dirty.value = true
  // 清空预览区与 AI 错误并展示应用成功提示
  aiPreview.value = ''
  aiError.value = ''
  notice.value = t('roadmap.notes.aiAppliedNotice')
}

/**
 * 处理弹窗内快捷键：监听 Ctrl/Cmd + S 快速保存当前笔记
 */
function onEditorKeydown(event: KeyboardEvent) {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's') {
    // 阻止浏览器默认保存网页行为
    event.preventDefault()
    // 触发包含自动同步的保存流程
    void saveNote(false)
  }
}

/**
 * 关闭笔记弹窗；若当前可编辑笔记有未保存修改则先二次确认
 */
async function handleClose() {
  // 存在脏改动且有编辑权限时询问是否放弃未保存修改
  if (dirty.value && activeNote.value?.can_edit) {
    const ok = await confirmDialog({
      title: t('roadmap.notes.dialogs.closeTitle'),
      message: t('roadmap.notes.dialogs.closeMessage'),
      confirmText: t('roadmap.notes.dialogs.closeConfirm'),
      tone: 'warning',
    })
    // 用户取消关闭时留在弹窗
    if (!ok) return
  }
  // 停止 AI 流并通知父组件关闭弹窗
  stopAI()
  emit('close')
}
</script>

<template>
  <!-- 将路线图笔记弹窗挂载到 body，避免受父容器层叠上下文或溢出裁剪影响 -->
  <Teleport to="body">
    <!-- 弹窗遮罩层：点击空白遮罩触发关闭 -->
    <div
      v-if="open"
      class="rn-mask"
      role="dialog"
      aria-modal="true"
      :aria-label="t('roadmap.notes.dialogAria')"
      @click.self="handleClose"
    >
      <!-- 弹窗主容器：统一监听 Ctrl/Cmd+S 保存快捷键 -->
      <section class="rn-dialog" @keydown="onEditorKeydown">
        <!-- 弹窗顶部栏：展示标题、当前路线图徽标与新建/关闭按钮组 -->
        <header class="rn-head">
          <!-- 顶部左侧标题与副标题 -->
          <div class="rn-head-title">
            <div class="rn-title-row">
              <FileText :size="16" class="rn-accent" />
              <h3>{{ t('roadmap.notes.title') }}</h3>
              <span class="rn-rm-chip">{{ roadmapTitle }}</span>
            </div>
            <p class="rn-sub">{{ t('roadmap.notes.subtitle') }}</p>
          </div>
          <!-- 顶部右侧操作按钮组：新建笔记与关闭弹窗 -->
          <div class="rn-head-actions">
            <button type="button" class="rn-btn primary" @click="createNote">
              <Plus :size="13" />
              <span>{{ t('roadmap.notes.newNote') }}</span>
            </button>
            <button type="button" class="rn-icon-btn" :aria-label="t('roadmap.notes.closeModalAria')" @click="handleClose">
              <X :size="16" />
            </button>
          </div>
        </header>

        <!-- 弹窗主体：左侧笔记导航栏 + 右侧编辑与同步工作区 -->
        <div class="rn-body">
          <!-- 左侧笔记列表栏 -->
          <aside class="rn-side">
            <!-- 侧栏顶部工具区：搜索框与范围筛选选项卡 -->
            <div class="rn-side-tools">
              <!-- 关键词检索输入框 -->
              <div class="rn-search">
                <Search :size="13" />
                <input v-model="searchQuery" :placeholder="t('roadmap.notes.searchPlaceholder')" :aria-label="t('roadmap.notes.searchAria')" />
              </div>
              <!-- 范围筛选选项卡组：全部 / 当前节点 / 全局 -->
              <div class="rn-scope-tabs" role="tablist">
                <!-- 全部笔记标签 -->
                <button
                  type="button"
                  role="tab"
                  :aria-selected="scopeFilter === 'all'"
                  :class="{ active: scopeFilter === 'all' }"
                  @click="scopeFilter = 'all'"
                >
                  {{ t('roadmap.notes.scopeAll', { count: notes.length }) }}
                </button>
                <!-- 仅在存在初始节点上下文时显示当前节点筛选标签 -->
                <button
                  v-if="initialNodeId"
                  type="button"
                  role="tab"
                  :aria-selected="scopeFilter === 'node'"
                  :class="{ active: scopeFilter === 'node' }"
                  :title="initialNodeTitle"
                  @click="scopeFilter = 'node'"
                >
                  {{ t('roadmap.notes.scopeNode') }}
                </button>
                <!-- 路线图全局笔记筛选标签 -->
                <button
                  type="button"
                  role="tab"
                  :aria-selected="scopeFilter === 'global'"
                  :class="{ active: scopeFilter === 'global' }"
                  @click="scopeFilter = 'global'"
                >
                  {{ t('roadmap.notes.scopeGlobal') }}
                </button>
              </div>
            </div>

            <!-- 笔记条目滚动列表区 -->
            <div class="rn-note-list">
              <!-- 列表加载态与空态提示（未命中筛选或尚无笔记） -->
              <p v-if="loading && !notes.length" class="rn-list-empty">{{ t('roadmap.notes.loadingList') }}</p>
              <p v-else-if="!filteredNotes.length" class="rn-list-empty">
                {{ notes.length ? t('roadmap.notes.emptyFiltered') : t('roadmap.notes.emptyList') }}
              </p>

              <!-- 单条笔记列表卡片：支持点击与回车键切换选中 -->
              <div
                v-for="note in filteredNotes"
                :key="note.id"
                class="rn-note-item"
                :class="{ active: selectedId === note.id }"
                role="button"
                tabindex="0"
                @click="selectNote(note)"
                @keydown.enter.prevent="selectNote(note)"
              >
                <!-- 卡片首行：笔记标题与可编辑态快捷删除按钮 -->
                <div class="rn-note-top">
                  <strong>{{ note.title }}</strong>
                  <button
                    v-if="note.can_edit"
                    type="button"
                    class="rn-mini-del"
                    :title="t('roadmap.notes.deleteNoteTitle')"
                    :aria-label="t('roadmap.notes.deleteNoteTitle')"
                    @click.stop="deleteNote(note)"
                  >
                    <Trash2 :size="12" />
                  </button>
                </div>
                <!-- 卡片元信息行：所属节点、可见性图标与更新时间 -->
                <div class="rn-note-meta">
                  <span class="rn-meta-pill">{{ note.node_title || t('roadmap.notes.scopeGlobal') }}</span>
                  <span class="rn-vis-pill" :class="note.visibility">
                    <Lock v-if="note.visibility === 'private'" :size="10" />
                    <Users v-else :size="10" />
                    {{ note.visibility === 'private' ? t('roadmap.scope.private') : t('roadmap.scope.shared') }}
                  </span>
                  <span class="rn-time">{{ formatTime(note.updated_at) }}</span>
                </div>
                <!-- 卡片底部同步目标状态微徽标列表 -->
                <div v-if="note.syncs.length" class="rn-note-sync-pills">
                  <span
                    v-for="sy in note.syncs"
                    :key="sy.id"
                    class="rn-sync-mini"
                    :class="`st-${sy.sync_state}`"
                    :title="`${sy.target_title} · ${syncStateLabel[sy.sync_state]}`"
                  >
                    <i class="rn-dot" />
                    {{ syncKindLabel(sy) }}
                  </span>
                </div>
              </div>
            </div>
          </aside>

          <!-- 右侧编辑与同步分发主工作区 -->
          <main class="rn-main">
            <!-- 全局错误提示条 -->
            <p v-if="error" class="rn-alert err">{{ error }}</p>
            <!-- 操作成功/同步结果提示条，支持手动关闭 -->
            <p v-if="notice" class="rn-alert ok">
              <span>{{ notice }}</span>
              <button type="button" class="rn-icon-btn sm" @click="notice = ''"><X :size="12" /></button>
            </p>

            <!-- 未选中笔记时的空态引导视图，否则渲染完整编辑器与同步面板 -->
            <div v-if="!activeNote" class="rn-empty">
              <FileText :size="28" />
              <p>{{ t('roadmap.notes.emptyDetail') }}</p>
              <button type="button" class="rn-btn primary" @click="createNote">
                <Plus :size="14" />
                <span>{{ t('roadmap.notes.newFirstNote') }}</span>
              </button>
            </div>

            <template v-else>
              <!-- 编辑器顶部标题与保存/删除操作栏 -->
              <div class="rn-editor-head">
                <input
                  v-model="draftTitle"
                  class="rn-title-input"
                  :readonly="!activeNote.can_edit"
                  :placeholder="t('roadmap.notes.titlePlaceholder')"
                />
                <!-- 编辑器右侧操作按钮组：未保存徽标、保存与删除 -->
                <div class="rn-editor-actions">
                  <span v-if="dirty" class="rn-dirty-dot" :title="t('roadmap.notes.dirtyTitle')">{{ t('roadmap.notes.unsaved') }}</span>
                  <button
                    v-if="activeNote.can_edit"
                    type="button"
                    class="rn-btn primary"
                    :disabled="saving"
                    @click="saveNote(false)"
                  >
                    <Save :size="13" />
                    <span>{{ saving ? t('common.actions.saving') : t('common.actions.save') }}</span>
                  </button>
                  <button
                    v-if="activeNote.can_edit"
                    type="button"
                    class="rn-btn danger-outline"
                    @click="deleteNote(activeNote)"
                  >
                    <Trash2 :size="13" />
                  </button>
                </div>
              </div>

              <!-- 笔记属性工具栏：关联节点、可见范围、标签与编辑视图模式切换 -->
              <div class="rn-meta-bar">
                <!-- 关联节点下拉选择器 -->
                <label class="rn-inline-field">
                  <span>{{ t('roadmap.notes.nodeField') }}</span>
                  <select v-model="draftNodeId" :disabled="!activeNote.can_edit">
                    <option value="">{{ t('roadmap.notes.globalNodeOption') }}</option>
                    <option v-for="n in nodes" :key="n.id" :value="n.id">
                      {{ n.stageTitle ? `[${n.stageTitle}] ` : '' }}{{ n.title }}
                    </option>
                  </select>
                </label>

                <!-- 可见范围下拉选择器 -->
                <label class="rn-inline-field">
                  <span>{{ t('roadmap.notes.visibilityField') }}</span>
                  <select v-model="draftVisibility" :disabled="!activeNote.can_edit">
                    <option value="private">{{ t('roadmap.notes.visibilityPrivate') }}</option>
                    <option value="roadmap">{{ isCurrentPersonalRoadmap ? t('roadmap.notes.visibilityRoadmapPersonal') : t('roadmap.notes.visibilityRoadmapTeam') }}</option>
                  </select>
                </label>

                <!-- 空格或逗号分隔标签输入项 -->
                <label class="rn-inline-field tags">
                  <span>{{ t('roadmap.notes.tagsField') }}</span>
                  <input
                    v-model="draftTags"
                    :readonly="!activeNote.can_edit"
                    :placeholder="t('roadmap.notes.tagsPlaceholder')"
                  />
                </label>

                <!-- 视图模式分段按钮组：编辑 / 分栏 / 预览 -->
                <div class="rn-seg">
                  <button type="button" :class="{ active: editMode === 'edit' }" @click="editMode = 'edit'">{{ t('common.actions.edit') }}</button>
                  <button type="button" :class="{ active: editMode === 'split' }" @click="editMode = 'split'">{{ t('roadmap.notes.modeSplit') }}</button>
                  <button type="button" :class="{ active: editMode === 'preview' }" @click="editMode = 'preview'">{{ t('common.actions.preview') }}</button>
                </div>
              </div>

              <!-- AI 辅助整理快捷操作条（仅可编辑态展示） -->
              <div v-if="activeNote.can_edit" class="rn-ai-bar">
                <span class="rn-ai-label"><Sparkles :size="12" /> {{ t('roadmap.notes.aiBarLabel') }}</span>
                <!-- 逐项渲染 AI 转换快捷按钮 -->
                <button
                  v-for="act in aiActions"
                  :key="act.key"
                  type="button"
                  class="rn-ai-chip"
                  :class="{ active: aiBusy && aiAction === act.key }"
                  :disabled="aiBusy"
                  @click="runAIFormat(act.key)"
                >
                  {{ act.label }}
                </button>
                <!-- 流式生成期间展示停止按钮 -->
                <button v-if="aiBusy" type="button" class="rn-ai-chip stop" @click="stopAI">
                  <Square :size="10" />
                  {{ t('roadmap.notes.aiStop') }}
                </button>
              </div>

              <!-- AI 辅助整理输出预览与错误卡片 -->
              <div v-if="aiError || aiPreview" class="rn-ai-box">
                <!-- AI 预览卡片头部：生成状态标题与应用/关闭按钮组 -->
                <div class="rn-ai-box-head">
                  <strong>{{ aiBusy ? t('roadmap.notes.aiGenerating') : t('roadmap.notes.aiPreviewTitle') }}</strong>
                  <div class="rn-ai-box-btns">
                    <button v-if="aiPreview && !aiBusy" type="button" class="rn-btn sm primary" @click="applyAiPreview">
                      <Check :size="12" />
                      {{ t('roadmap.notes.aiApply') }}
                    </button>
                    <button type="button" class="rn-btn sm" @click="stopAI(); aiPreview = ''; aiError = ''">{{ t('common.actions.close') }}</button>
                  </div>
                </div>
                <!-- AI 生成错态提示 -->
                <p v-if="aiError" class="rn-alert err">{{ aiError }}</p>
                <!-- 安全清洗后的 AI Markdown 预览输出区 -->
                <!-- eslint-disable-next-line vue/no-v-html -->
                <div v-if="renderedAiPreview" class="rn-md rn-ai-out" v-html="renderedAiPreview" />
              </div>

              <!-- Markdown 编辑与预览双栏主体区 -->
              <div class="rn-editor-grid" :class="`mode-${editMode}`">
                <!-- Markdown 文本输入编辑器 -->
                <textarea
                  v-if="editMode !== 'preview'"
                  v-model="draftContent"
                  class="rn-textarea"
                  :readonly="!activeNote.can_edit"
                  :placeholder="t('roadmap.notes.contentPlaceholder')"
                />
                <!-- Markdown 实时安全预览窗格 -->
                <div v-if="editMode !== 'edit'" class="rn-preview-pane">
                  <!-- 有内容时渲染安全 HTML，否则展示预览空态文案 -->
                  <!-- eslint-disable-next-line vue/no-v-html -->
                  <div v-if="renderedPreview" class="rn-md" v-html="renderedPreview" />
                  <p v-else class="rn-preview-empty">{{ t('roadmap.notes.previewEmpty') }}</p>
                </div>
              </div>

              <!-- 同步分发管理面板 -->
              <section class="rn-sync-panel">
                <!-- 同步面板头部：同步目标计数与展开/收起新增表单按钮 -->
                <div class="rn-sync-head">
                  <div class="rn-sync-title">
                    <RefreshCw :size="13" />
                    <strong>{{ t('roadmap.notes.syncPanelTitle', { count: activeNote.syncs.length }) }}</strong>
                  </div>
                  <button
                    v-if="activeNote.can_edit"
                    type="button"
                    class="rn-btn sm"
                    :class="{ primary: !syncFormOpen }"
                    @click="syncFormOpen = !syncFormOpen"
                  >
                    <Plus v-if="!syncFormOpen" :size="12" />
                    <X v-else :size="12" />
                    <span>{{ syncFormOpen ? t('roadmap.notes.collapseForm') : t('roadmap.notes.addSyncBtn') }}</span>
                  </button>
                </div>

                <!-- 新增同步目标配置表单 -->
                <div v-if="syncFormOpen && activeNote.can_edit" class="rn-sync-form">
                  <!-- 同步模式分段选择器：新建文档 / 关联已有文档 / 收件箱 -->
                  <div class="rn-seg full">
                    <button type="button" :class="{ active: syncMode === 'create_doc' }" @click="syncMode = 'create_doc'">
                      <Plus :size="12" />
                      {{ t('roadmap.notes.syncModes.createDoc') }}
                    </button>
                    <button type="button" :class="{ active: syncMode === 'link_doc' }" @click="syncMode = 'link_doc'">
                      <Link2 :size="12" />
                      {{ t('roadmap.notes.syncModes.linkDoc') }}
                    </button>
                    <button type="button" :class="{ active: syncMode === 'inbox' }" @click="syncMode = 'inbox'">
                      <Inbox :size="12" />
                      {{ t('roadmap.notes.syncModes.inbox') }}
                    </button>
                  </div>

                  <!-- 按同步模式切换表单字段：新建文档 / 关联已有文档 / 同步到收件箱 -->
                  <template v-if="syncMode === 'create_doc'">
                    <!-- 新建文档目标分类选择按钮组 -->
                    <div class="rn-sync-types">
                      <button
                        v-for="(meta, key) in docTypeMeta"
                        :key="key"
                        type="button"
                        class="rn-type-btn"
                        :class="{ active: syncTargetType === key }"
                        @click="syncTargetType = key"
                      >
                        <component :is="meta.icon" :size="13" />
                        <span>{{ meta.label }}</span>
                      </button>
                    </div>
                    <!-- 新建文档目标空间、目录与自定义标题表单网格 -->
                    <div class="rn-sync-grid">
                      <label class="rn-field">
                        <span>{{ t('roadmap.notes.targetSpace') }}</span>
                        <select v-model="syncTargetSpaceId">
                          <optgroup v-if="writablePersonalSpaces.length" :label="t('roadmap.notes.personalSpacesGroup')">
                            <option v-for="sp in writablePersonalSpaces" :key="sp.id" :value="sp.id">
                              {{ t('roadmap.notes.personalSpaceSuffix', { name: sp.name }) }}
                            </option>
                          </optgroup>
                          <optgroup v-if="writableTeamSpaces.length" :label="t('roadmap.notes.teamSpacesGroup')">
                            <option v-for="sp in writableTeamSpaces" :key="sp.id" :value="sp.id">
                              {{ t('roadmap.notes.teamSpaceSuffix', { name: sp.name }) }}
                            </option>
                          </optgroup>
                        </select>
                      </label>
                      <label class="rn-field">
                        <span>{{ t('roadmap.notes.targetFolder') }}</span>
                        <select v-model="syncTargetParentId" :disabled="treeLoading">
                          <option value="">{{ t('roadmap.notes.rootFolder') }}</option>
                          <option v-for="f in availableFolders" :key="f.id" :value="f.id">{{ f.title }}</option>
                        </select>
                      </label>
                      <label class="rn-field wide">
                        <span>{{ t('roadmap.notes.targetTitle') }}</span>
                        <input v-model="syncTargetTitle" :placeholder="draftTitle" />
                      </label>
                    </div>
                    <!-- 新建文档勾选项：直接发布扫描与自动同步 -->
                    <div class="rn-sync-checks">
                      <label><input v-model="syncPublish" type="checkbox" /> {{ t('roadmap.notes.publishAndScan') }}</label>
                      <label><input v-model="syncAutoSync" type="checkbox" /> {{ t('roadmap.notes.autoSyncOnSave') }}</label>
                    </div>
                  </template>

                  <template v-else-if="syncMode === 'link_doc'">
                    <!-- 关联已有文档的目标空间与文档选择网格 -->
                    <div class="rn-sync-grid">
                      <label class="rn-field">
                        <span>{{ t('roadmap.notes.targetSpace') }}</span>
                        <select v-model="syncTargetSpaceId">
                          <optgroup v-if="writablePersonalSpaces.length" :label="t('roadmap.notes.personalSpacesGroup')">
                            <option v-for="sp in writablePersonalSpaces" :key="sp.id" :value="sp.id">
                              {{ t('roadmap.notes.personalSpaceSuffix', { name: sp.name }) }}
                            </option>
                          </optgroup>
                          <optgroup v-if="writableTeamSpaces.length" :label="t('roadmap.notes.teamSpacesGroup')">
                            <option v-for="sp in writableTeamSpaces" :key="sp.id" :value="sp.id">
                              {{ t('roadmap.notes.teamSpaceSuffix', { name: sp.name }) }}
                            </option>
                          </optgroup>
                        </select>
                      </label>
                      <label class="rn-field">
                        <span>{{ t('roadmap.notes.selectExistingDoc') }}</span>
                        <select v-model="syncExistingDocId" :disabled="treeLoading">
                          <option value="">{{ t('roadmap.notes.selectDocPlaceholder') }}</option>
                          <option v-for="d in availableDocs" :key="d.id" :value="d.id">
                            [{{ docTypeMeta[d.doc_type as DocTypeKey]?.short || d.doc_type }}] {{ d.title }}
                          </option>
                        </select>
                      </label>
                    </div>
                    <!-- 关联模式勾选项：仅关联不覆盖与自动同步 -->
                    <div class="rn-sync-checks">
                      <label><input v-model="syncLinkOnly" type="checkbox" /> {{ t('roadmap.notes.linkOnlyOption') }}</label>
                      <label><input v-model="syncAutoSync" type="checkbox" /> {{ t('roadmap.notes.autoSyncOnSave') }}</label>
                    </div>
                  </template>

                  <template v-else>
                    <!-- 收件箱模式说明提示与自动同步勾选 -->
                    <p class="rn-inbox-hint">{{ t('roadmap.notes.inboxHint') }}</p>
                    <div class="rn-sync-checks">
                      <label><input v-model="syncAutoSync" type="checkbox" /> {{ t('roadmap.notes.autoSyncInbox') }}</label>
                    </div>
                  </template>

                  <!-- 同步表单底部取消与确认提交按钮组 -->
                  <div class="rn-sync-form-foot">
                    <button type="button" class="rn-btn sm" @click="syncFormOpen = false">{{ t('common.actions.cancel') }}</button>
                    <button type="button" class="rn-btn sm primary" :disabled="syncing" @click="submitAddSync">
                      <RefreshCw :size="12" />
                      <span>{{ syncing ? t('roadmap.notes.syncing') : t('roadmap.notes.confirmSync') }}</span>
                    </button>
                  </div>
                </div>

                <!-- 已有同步目标列表，为空且表单未展开时展示同步空态说明 -->
                <div v-if="activeNote.syncs.length" class="rn-sync-list">
                  <!-- 单条同步目标记录行 -->
                  <div v-for="sy in activeNote.syncs" :key="sy.id" class="rn-sync-row">
                    <!-- 左侧同步目标信息：类型徽标、标题、所属空间、文档状态与同步状态 -->
                    <div class="rn-sync-info">
                      <span class="rn-kind-pill" :class="sy.target_kind === 'inbox' ? 'k-inbox' : `k-${sy.target_doc_type}`">
                        {{ syncKindLabel(sy) }}
                      </span>
                      <strong class="rn-sync-name" :title="sy.target_title">{{ sy.target_title }}</strong>
                      <span v-if="sy.target_space_name" class="rn-sync-space">{{ sy.target_space_name }}</span>
                      <span v-if="sy.target_status" class="rn-doc-status">
                        {{ sy.target_status === 'published' ? t('roadmap.notes.docStatus.published') : sy.target_status === 'draft' ? t('roadmap.notes.docStatus.draft') : sy.target_status }}
                      </span>
                      <span class="rn-state-badge" :class="`st-${sy.sync_state}`">
                        <AlertTriangle v-if="sy.sync_state === 'conflict' || sy.sync_state === 'target_deleted'" :size="10" />
                        {{ syncStateLabel[sy.sync_state] }}
                      </span>
                    </div>
                    <!-- 右侧行内操作按钮组：自动同步开关、推送更新、打开文档与解除关联 -->
                    <div class="rn-sync-row-ops">
                      <label v-if="activeNote.can_edit && !sy.target_deleted" class="rn-auto-chk">
                        <input type="checkbox" :checked="sy.auto_sync" @change="toggleAutoSync(sy)" />
                        <span>{{ t('roadmap.notes.autoSyncLabel') }}</span>
                      </label>
                      <button
                        v-if="activeNote.can_edit && !sy.target_deleted"
                        type="button"
                        class="rn-btn sm"
                        :disabled="syncing"
                        @click="pushExistingSync(sy)"
                      >
                        <RefreshCw :size="11" />
                        <span>{{ t('roadmap.notes.pushUpdate') }}</span>
                      </button>
                      <button
                        v-if="sy.target_kind === 'document' && sy.document_id && !sy.target_deleted"
                        type="button"
                        class="rn-btn sm"
                        @click="emit('openDoc', sy.document_id)"
                      >
                        <ExternalLink :size="11" />
                        <span>{{ t('roadmap.notes.openDoc') }}</span>
                      </button>
                      <button
                        v-if="activeNote.can_edit"
                        type="button"
                        class="rn-icon-btn sm danger"
                        :title="t('roadmap.notes.unlinkTitle')"
                        :aria-label="t('roadmap.notes.unlinkAria')"
                        @click="removeSync(sy)"
                      >
                        <Unlink :size="12" />
                      </button>
                    </div>
                  </div>
                </div>
                <p v-else-if="!syncFormOpen" class="rn-sync-empty">
                  {{ t('roadmap.notes.syncEmpty') }}
                </p>
              </section>
            </template>
          </main>
        </div>
      </section>
    </div>
  </Teleport>

  <!-- 敏感信息扫描阻断弹窗：发布或同步命中密钥风险时允许审阅后放行重试 -->
  <SecretScanModal
    :open="scanOpen"
    :title="scanTitle"
    :result="scanResult"
    allow-bypass
    @close="scanOpen = false"
    @bypass="onSecretBypass"
  />
</template>

<style scoped>
/* ==================== 弹窗遮罩与外框容器 ==================== */
/* 全屏毛玻璃遮罩层：居中承载弹窗并维持高层级 */
.rn-mask {
  position: fixed;
  inset: 0;
  z-index: 110;
  display: grid;
  place-items: center;
  padding: 16px;
  background: var(--dialog-backdrop);
  backdrop-filter: blur(4px);
  -webkit-backdrop-filter: blur(4px);
}

/* 弹窗主卡片：采用纵向 Flex 布局，限制最大宽高并裁剪圆角溢出 */
.rn-dialog {
  width: min(1180px, 96vw);
  height: min(90vh, 920px);
  background: var(--bg-surface);
  color: var(--text-primary);
  border: 1px solid var(--border-subtle);
  border-radius: 14px;
  box-shadow: var(--shadow-lg);
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

/* ==================== 弹窗顶部栏 ==================== */
/* 头部容器：左侧标题与右侧操作区水平两端对齐 */
.rn-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
  padding: 14px 18px;
  border-bottom: 1px solid var(--border-subtle);
  flex-shrink: 0;
}

/* 顶部标题块：网格纵排主标题行与副标题说明 */
.rn-head-title {
  display: grid;
  gap: 3px;
  min-width: 0;
}

/* 标题与路线图徽标水平排列，窄屏支持换行 */
.rn-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

/* 主标题字号与字重 */
.rn-title-row h3 {
  margin: 0;
  font-size: 15px;
  font-weight: 700;
}

/* 头部图标主强调色 */
.rn-accent {
  color: var(--accent-primary);
}

/* 路线图名称胶囊徽标 */
.rn-rm-chip {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--accent-primary);
  background: var(--accent-soft);
  padding: 2px 8px;
  border-radius: 999px;
}

/* 头部副标题说明文本 */
.rn-sub {
  margin: 0;
  font-size: 12px;
  color: var(--text-muted);
}

/* 头部右侧新建与关闭按钮组 */
.rn-head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

/* ==================== 主体双栏布局与左侧笔记栏 ==================== */
/* 主体网格：固定 264px 侧栏与自适应主编辑区 */
.rn-body {
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: 264px minmax(0, 1fr);
}

/* 左侧笔记列表侧栏容器 */
.rn-side {
  border-right: 1px solid var(--border-subtle);
  background: color-mix(in srgb, var(--bg-canvas) 65%, var(--bg-surface));
  display: flex;
  flex-direction: column;
  min-height: 0;
}

/* 侧栏顶部搜索与范围筛选工具区 */
.rn-side-tools {
  padding: 10px;
  border-bottom: 1px solid var(--border-subtle);
  display: grid;
  gap: 8px;
  flex-shrink: 0;
}

/* 搜索输入框外层容器 */
.rn-search {
  display: flex;
  align-items: center;
  gap: 6px;
  height: 30px;
  padding: 0 9px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--text-muted);
}

/* 搜索原生输入框：重置边框与阴影，与外框融合 */
.rn-search input {
  border: 0;
  background: transparent;
  padding: 0;
  font-size: 12px;
  width: 100%;
  outline: none;
  box-shadow: none;
}

/* 范围筛选 Tab 容器 */
.rn-scope-tabs {
  display: flex;
  gap: 4px;
}

/* 范围筛选单个按钮：均分宽度并禁止文本换行 */
.rn-scope-tabs button {
  flex: 1;
  height: 25px;
  padding: 0 6px;
  border: 1px solid var(--border-subtle);
  border-radius: 6px;
  background: var(--bg-surface);
  color: var(--text-secondary);
  font-size: 11px;
  cursor: pointer;
  white-space: nowrap;
}

/* 范围筛选激活态高亮样式 */
.rn-scope-tabs button.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
  color: var(--accent-primary);
  font-weight: 600;
}

/* 笔记滚动列表容器 */
.rn-note-list {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 10px;
  display: grid;
  align-content: start;
  gap: 7px;
}

/* 列表加载态与空态居中提示文本 */
.rn-list-empty {
  margin: 14px 4px;
  font-size: 12px;
  color: var(--text-muted);
  text-align: center;
  line-height: 1.5;
}

/* 单条笔记卡片容器及边框/背景过渡 */
.rn-note-item {
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  border-radius: 9px;
  padding: 9px 10px;
  display: grid;
  gap: 5px;
  cursor: pointer;
  transition: border-color 0.14s ease, background-color 0.14s ease;
}

/* 笔记卡片悬停态 */
.rn-note-item:hover {
  border-color: var(--border-strong);
  background: var(--bg-elevated);
}

/* 笔记卡片选中态 */
.rn-note-item.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
}

/* 笔记卡片首行：标题与快捷删除按钮两端对齐 */
.rn-note-top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 6px;
  font-size: 12.5px;
}

/* 卡片标题最多展示两行，超出省略 */
.rn-note-top strong {
  font-weight: 600;
  line-height: 1.35;
  overflow: hidden;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
}

/* 卡片内快捷删除图标按钮 */
.rn-mini-del {
  width: 22px;
  height: 22px;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--text-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
}

/* 快捷删除按钮悬停危险色高亮 */
.rn-mini-del:hover {
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
}

/* 卡片元信息行：节点徽标、可见性与时间 */
.rn-note-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
  font-size: 10.5px;
  color: var(--text-muted);
}

/* 所属节点微徽标：超长截断省略 */
.rn-meta-pill {
  max-width: 118px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  padding: 1px 6px;
  border-radius: 4px;
  background: var(--bg-elevated);
  color: var(--text-secondary);
}

/* 可见性图标徽标 */
.rn-vis-pill {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 1px 5px;
  border-radius: 4px;
  background: var(--bg-elevated);
}

/* 路线图共享可见性高亮 */
.rn-vis-pill.roadmap {
  color: var(--accent-primary);
  background: var(--accent-soft);
}

/* 列表卡片同步状态徽标组 */
.rn-note-sync-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

/* 单个同步类型微徽标 */
.rn-sync-mini {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 10px;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--bg-elevated);
  color: var(--text-secondary);
}

/* 同步状态色点基础样式 */
.rn-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--text-muted);
}

/* 各同步状态圆点语义色：成功 / 过期 / 冲突或目标已删除 */
.rn-sync-mini.st-synced .rn-dot { background: var(--accent-success); }
.rn-sync-mini.st-out_of_date .rn-dot { background: var(--accent-warning); }
.rn-sync-mini.st-conflict .rn-dot,
.rn-sync-mini.st-target_deleted .rn-dot { background: var(--accent-danger); }

/* ==================== 右侧工作区、提示条与空态 ==================== */
/* 右侧编辑与同步主滚动区域 */
.rn-main {
  min-width: 0;
  min-height: 0;
  overflow: auto;
  padding: 14px 18px 18px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

/* 错误与成功提示横幅基础样式 */
.rn-alert {
  margin: 0;
  padding: 8px 11px;
  border-radius: 8px;
  font-size: 12.5px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

/* 错误提示横幅配色 */
.rn-alert.err {
  color: var(--accent-danger);
  background: var(--accent-danger-soft);
  border: 1px solid color-mix(in srgb, var(--accent-danger) 30%, transparent);
}

/* 成功提示横幅配色 */
.rn-alert.ok {
  color: var(--accent-success);
  background: color-mix(in srgb, var(--accent-success) 10%, transparent);
  border: 1px solid color-mix(in srgb, var(--accent-success) 30%, transparent);
}

/* 未选中笔记时的居中空态容器 */
.rn-empty {
  flex: 1;
  min-height: 280px;
  display: grid;
  place-items: center;
  align-content: center;
  gap: 10px;
  color: var(--text-muted);
  text-align: center;
}

/* ==================== 编辑器头部、属性栏与 AI 辅助区 ==================== */
/* 笔记标题输入与操作按钮同行布局 */
.rn-editor-head {
  display: flex;
  align-items: center;
  gap: 10px;
}

/* 笔记主标题输入框 */
.rn-title-input {
  flex: 1;
  min-width: 0;
  font-size: 16px;
  font-weight: 700;
  padding: 6px 10px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
}

/* 编辑器右侧未保存状态与保存/删除按钮组 */
.rn-editor-actions {
  display: flex;
  align-items: center;
  gap: 7px;
  flex-shrink: 0;
}

/* 未保存草稿警示徽标 */
.rn-dirty-dot {
  font-size: 11px;
  color: var(--accent-warning);
  padding: 2px 7px;
  border-radius: 999px;
  background: var(--accent-warning-soft);
}

/* 节点、可见性、标签与模式切换工具栏 */
.rn-meta-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
}

/* 工具栏行内表单标签与控件组合 */
.rn-inline-field {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 11.5px;
  color: var(--text-muted);
}

/* 工具栏下拉框与输入框统一高度和边框 */
.rn-inline-field select,
.rn-inline-field input {
  height: 28px;
  padding: 0 8px;
  font-size: 12px;
  border-radius: 7px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
}

/* 标签输入框固定舒适宽度 */
.rn-inline-field.tags input {
  width: 150px;
}

/* 分段切换控件容器（靠右对齐） */
.rn-seg {
  margin-left: auto;
  display: inline-flex;
  padding: 2px;
  border-radius: 7px;
  background: var(--bg-elevated);
  border: 1px solid var(--border-subtle);
  gap: 2px;
}

/* 同步表单内的分段控件改为左对齐自适应内容宽度 */
.rn-seg.full {
  margin-left: 0;
  width: fit-content;
}

/* 分段控件内部按钮基础样式 */
.rn-seg button {
  height: 24px;
  padding: 0 10px;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--text-secondary);
  font-size: 11.5px;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
}

/* 分段控件激活按钮高亮 */
.rn-seg button.active {
  background: var(--bg-surface);
  color: var(--accent-primary);
  font-weight: 600;
  box-shadow: var(--shadow-xs);
}

/* AI 辅助整理快捷按钮栏 */
.rn-ai-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

/* AI 快捷栏前置标签 */
.rn-ai-label {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11.5px;
  font-weight: 600;
  color: var(--accent-primary);
}

/* AI 动作胶囊按钮 */
.rn-ai-chip {
  height: 24px;
  padding: 0 9px;
  border-radius: 999px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-secondary);
  font-size: 11.5px;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
}

/* AI 动作按钮可用态悬停描边 */
.rn-ai-chip:hover:not(:disabled) {
  border-color: var(--accent-primary);
  color: var(--accent-primary);
}

/* AI 停止生成按钮危险配色 */
.rn-ai-chip.stop {
  border-color: var(--accent-danger);
  color: var(--accent-danger);
}

/* AI 预览结果外框卡片 */
.rn-ai-box {
  border: 1px solid color-mix(in srgb, var(--accent-primary) 38%, var(--border-subtle));
  background: var(--bg-canvas);
  border-radius: 10px;
  padding: 10px 12px;
  display: grid;
  gap: 8px;
}

/* AI 预览卡片头部 */
.rn-ai-box-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 12px;
}

/* AI 预览头部应用/关闭按钮组 */
.rn-ai-box-btns {
  display: flex;
  gap: 6px;
}

/* AI 生成内容滚动容器限高 */
.rn-ai-out {
  max-height: 180px;
  overflow: auto;
}

/* ==================== Markdown 编辑与预览区 ==================== */
/* 编辑/预览网格容器 */
.rn-editor-grid {
  flex: 1;
  min-height: 260px;
  display: grid;
  gap: 10px;
}

/* 分栏模式：编辑器与预览区等宽并列 */
.rn-editor-grid.mode-split {
  grid-template-columns: 1fr 1fr;
}

/* 文本编辑器与预览窗格共享外观与滚动约束 */
.rn-textarea,
.rn-preview-pane {
  width: 100%;
  min-height: 260px;
  max-height: 440px;
  border-radius: 10px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  padding: 12px;
  box-sizing: border-box;
  overflow: auto;
}

/* Markdown 编辑框等宽字体与行高设置，仅允许纵向拖拽缩放 */
.rn-textarea {
  font-family: var(--font-mono);
  font-size: 13px;
  line-height: 1.6;
  resize: vertical;
}

/* 预览空态占位文字 */
.rn-preview-empty {
  margin: 0;
  color: var(--text-muted);
  font-size: 13px;
}

/* ==================== 同步分发管理面板 ==================== */
/* 同步管理外框面板 */
.rn-sync-panel {
  border: 1px solid var(--border-subtle);
  background: color-mix(in srgb, var(--bg-canvas) 65%, var(--bg-surface));
  border-radius: 11px;
  padding: 12px 14px;
  display: grid;
  gap: 10px;
}

/* 同步面板标题与展开按钮行 */
.rn-sync-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}

/* 同步面板图标与标题文本组合 */
.rn-sync-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
}

/* 新增同步目标表单卡片 */
.rn-sync-form {
  border: 1px solid color-mix(in srgb, var(--accent-primary) 35%, var(--border-subtle));
  background: var(--bg-surface);
  border-radius: 10px;
  padding: 12px;
  display: grid;
  gap: 10px;
}

/* 目标文档分类选择按钮行 */
.rn-sync-types {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

/* 单个文档类型选择按钮 */
.rn-type-btn {
  height: 30px;
  padding: 0 11px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-secondary);
  font-size: 12px;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
}

/* 选中文档类型高亮态 */
.rn-type-btn.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
  color: var(--accent-primary);
  font-weight: 600;
}

/* 同步表单双列输入网格 */
.rn-sync-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

/* 表单字段纵排标签与输入控件 */
.rn-field {
  display: grid;
  gap: 4px;
  font-size: 11.5px;
  color: var(--text-muted);
}

/* 通栏表单字段（占满两列） */
.rn-field.wide {
  grid-column: span 2;
}

/* 同步表单下拉框与文本框统一样式 */
.rn-field select,
.rn-field input {
  height: 30px;
  padding: 0 9px;
  border-radius: 7px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  font-size: 12.5px;
}

/* 同步勾选项集合行 */
.rn-sync-checks {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 16px;
  font-size: 12px;
  color: var(--text-secondary);
}

/* 单个复选框标签与输入框对齐 */
.rn-sync-checks label {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
}

/* 收件箱同步说明提示文本 */
.rn-inbox-hint {
  margin: 0;
  font-size: 12px;
  color: var(--text-muted);
}

/* 同步表单底部右对齐操作按钮区 */
.rn-sync-form-foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}

/* 已绑定同步目标列表容器 */
.rn-sync-list {
  display: grid;
  gap: 7px;
}

/* 单条同步记录行布局 */
.rn-sync-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding: 8px 10px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
}

/* 同步行左侧元信息集群 */
.rn-sync-info {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
  font-size: 12px;
}

/* 同步目标类型徽标基础样式 */
.rn-kind-pill {
  font-size: 10.5px;
  font-weight: 600;
  padding: 1px 6px;
  border-radius: 5px;
  background: var(--accent-soft);
  color: var(--accent-primary);
}

/* 各目标分类徽标专属配色：博客 / RFC / 技术文档 / FAQ / 收件箱 */
.rn-kind-pill.k-blog { background: color-mix(in srgb, #a855f7 15%, transparent); color: #a855f7; }
.rn-kind-pill.k-rfc { background: color-mix(in srgb, #3b82f6 15%, transparent); color: #3b82f6; }
.rn-kind-pill.k-tech_doc { background: color-mix(in srgb, #10b981 15%, transparent); color: #10b981; }
.rn-kind-pill.k-faq { background: color-mix(in srgb, #f59e0b 15%, transparent); color: #f59e0b; }
.rn-kind-pill.k-inbox { background: color-mix(in srgb, #06b6d4 15%, transparent); color: #06b6d4; }

/* 同步目标标题超长单行省略 */
.rn-sync-name {
  font-weight: 600;
  max-width: 240px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* 所属空间名称与文档发布状态辅文本 */
.rn-sync-space,
.rn-doc-status {
  font-size: 11px;
  color: var(--text-muted);
}

/* 同步状态标签基础样式 */
.rn-state-badge {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 10.5px;
  padding: 1px 6px;
  border-radius: 999px;
}

/* 已同步状态标签配色 */
.rn-state-badge.st-synced {
  color: var(--accent-success);
  background: color-mix(in srgb, var(--accent-success) 12%, transparent);
}

/* 待更新状态标签配色 */
.rn-state-badge.st-out_of_date {
  color: var(--accent-warning);
  background: var(--accent-warning-soft);
}

/* 冲突与目标已删除状态标签警示配色 */
.rn-state-badge.st-conflict,
.rn-state-badge.st-target_deleted {
  color: var(--accent-danger);
  background: var(--accent-danger-soft);
}

/* 同步行右侧操作区 */
.rn-sync-row-ops {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

/* 自动同步勾选标签 */
.rn-auto-chk {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11.5px;
  color: var(--text-muted);
  cursor: pointer;
}

/* 无同步记录时的空态说明文本 */
.rn-sync-empty {
  margin: 0;
  font-size: 12px;
  color: var(--text-muted);
}

/* ==================== 通用按钮与图标按钮 ==================== */
/* 弹窗内标准文字按钮 */
.rn-btn {
  height: 30px;
  padding: 0 11px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  font-size: 12px;
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
  white-space: nowrap;
}

/* 标准按钮可用态悬停样式 */
.rn-btn:hover:not(:disabled) {
  background: var(--bg-elevated);
  border-color: var(--border-strong);
}

/* 按钮禁用态降透明度与指针提示 */
.rn-btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

/* 主操作按钮强调色填充 */
.rn-btn.primary {
  border-color: var(--accent-primary);
  background: var(--accent-primary);
  color: #fff;
}

/* 主按钮悬停微亮反馈 */
.rn-btn.primary:hover:not(:disabled) {
  border-color: var(--accent-primary);
  background: var(--accent-primary);
  color: #fff;
  filter: brightness(1.07);
}

/* 危险描边按钮前景色 */
.rn-btn.danger-outline {
  color: var(--accent-danger);
}

/* 小号紧凑按钮尺寸 */
.rn-btn.sm {
  height: 25px;
  padding: 0 8px;
  font-size: 11.5px;
}

/* 方形纯图标按钮 */
.rn-icon-btn {
  width: 30px;
  height: 30px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--text-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

/* 小号纯图标按钮尺寸 */
.rn-icon-btn.sm {
  width: 24px;
  height: 24px;
}

/* 图标按钮悬停态背景与前景色 */
.rn-icon-btn:hover {
  background: var(--bg-elevated);
  color: var(--text-primary);
}

/* 危险图标按钮悬停警示配色 */
.rn-icon-btn.danger:hover {
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
}

/* ==================== Markdown 预览排版 ==================== */
/* 预览容器正文基础字号、行高与长词换行 */
.rn-md {
  font-size: 13.5px;
  line-height: 1.7;
  word-break: break-word;
}

/* 标题层级上下间距与行高 */
.rn-md :deep(h1),
.rn-md :deep(h2),
.rn-md :deep(h3) {
  margin: 12px 0 6px;
  line-height: 1.4;
}

/* 预览区首元素清除顶边距以贴齐容器内边距 */
.rn-md :deep(*:first-child) {
  margin-top: 0;
}

/* 代码块容器卡片样式与横向滚动 */
.rn-md :deep(pre) {
  padding: 10px 12px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  overflow: auto;
}

/* 行内与块级代码等宽字体 */
.rn-md :deep(code) {
  font-family: var(--font-mono);
  font-size: 12.5px;
}

/* ==================== 响应式布局（窄屏 <= 860px） ==================== */
@media (max-width: 860px) {
  /* 缩小遮罩四周留白 */
  .rn-mask {
    padding: 8px;
  }
  /* 弹窗铺满可用宽度并增高视口占比 */
  .rn-dialog {
    width: 100%;
    height: 94vh;
  }
  /* 顶部标题与操作按钮改为纵排 */
  .rn-head {
    flex-direction: column;
  }
  /* 双栏主体切换为上下单列布局 */
  .rn-body {
    grid-template-columns: 1fr;
    grid-template-rows: auto minmax(0, 1fr);
  }
  /* 侧栏转为顶部横向区域并限制最大高度 */
  .rn-side {
    border-right: 0;
    border-bottom: 1px solid var(--border-subtle);
    max-height: 175px;
  }
  /* 笔记列表改为横向滑动卡片条 */
  .rn-note-list {
    display: flex;
    overflow-x: auto;
    overflow-y: hidden;
  }
  /* 单张笔记卡片固定最小宽度且不压缩 */
  .rn-note-item {
    min-width: 185px;
    flex-shrink: 0;
  }
  /* 编辑与预览分栏堆叠为单列 */
  .rn-editor-grid.mode-split {
    grid-template-columns: 1fr;
  }
  /* 同步表单字段改为单列展示 */
  .rn-sync-grid {
    grid-template-columns: 1fr;
  }
  /* 通栏字段恢复占 1 列 */
  .rn-field.wide {
    grid-column: span 1;
  }
  /* 视图切换分段控件取消自动左外边距 */
  .rn-seg {
    margin-left: 0;
  }
}
</style>
