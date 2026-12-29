<script setup lang="ts">
/**
 * 工作台主视图组件（WorkspaceView）
 * 职责：承载知识库三栏工作台布局（左侧目录树与知识视图、中间文档编辑区/路线图/欢迎页、右侧 AI 问答抽屉），
 * 并集中协调空间切换、文档增删改查与发布、敏感信息扫描、时效校验、多语言翻译、导入导出、分享与团队同步、
 * 实时协作在线状态、全局命令面板及各顶部/移动端浮层菜单。
 */
// 引入 Vue 核心响应式与生命周期 API
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
// 引入国际化文案钩子
import { useI18n } from 'vue-i18n'
// 引入路由链接与路由实例钩子
import { RouterLink, useRoute, useRouter } from 'vue-router'
// 引入 VueUse 快捷键监听工具
import { useMagicKeys, whenever } from '@vueuse/core'
// 引入 Lucide 图标组件集合
import { Activity, Bot, ChevronDown, Cpu, Download, FileCode2, FilePlus2, FileQuestion, FolderPlus, FolderTree, HelpCircle, History, Inbox, KeyRound, ListTree, LogOut, Map, Menu, Moon, MoreVertical, Network, Newspaper, PanelRightClose, Plus, RefreshCw, Search, SearchCheck, Settings, Share2, ShieldAlert, Sparkles, Sun, Table2, Terminal, Trash2, Upload, User, UserCog, Users, Workflow, X } from 'lucide-vue-next'
// 引入名称/日期本地化格式化工具
import { displayNodeTitle, displaySpaceName, formatDate } from '../i18n'
// 引入鉴权状态仓库
import { useAuthStore } from '../stores/auth'
// 引入知识空间状态仓库
import { useSpaceStore } from '../stores/space'
// 引入主题预设与模式状态仓库
import { PRESET_ACCENT, useThemeStore, type ThemePreset } from '../stores/theme'
// 引入统一 HTTP 客户端与错误类型
import { api, ApiClientError } from '../lib/api'
// 引入 Markdown 目录提取与 frontmatter 拆分工具
import { extractToc, slugify, splitFrontmatter } from '../lib/markdown'
// 引入文档树组件及其类型定义
import DocTree, { type MovePayload, type TreeNode } from '../components/tree/DocTree.vue'
// 引入文档编辑器组件
import DocEditor from '../components/editor/DocEditor.vue'
import MindmapEditor from '../components/diagram/MindmapEditor.vue'
import FlowchartEditor from '../components/diagram/FlowchartEditor.vue'
import { DEFAULT_FLOWCHART_JSON, DEFAULT_MINDMAP_MD } from '../lib/diagram'
import DocAttachmentBar from '../components/preview/DocAttachmentBar.vue'
// 引入命令面板组件及搜索命中类型
import CommandPalette, { type SearchHit } from '../components/command-palette/CommandPalette.vue'
// 引入右侧/移动端 AI 问答面板组件
import QAPanel from '../components/qa-drawer/QAPanel.vue'
// 引入路线图视图面板组件
import RoadmapPanel from '../components/roadmap/RoadmapPanel.vue'
// 引入各类业务弹窗组件
import ImportModal from '../components/modals/ImportModal.vue'
import ShareModal from '../components/modals/ShareModal.vue'
import TeamSyncModal from '../components/modals/TeamSyncModal.vue'
import SecretScanModal, { type SecretScanResult } from '../components/modals/SecretScanModal.vue'
import InboxModal from '../components/modals/InboxModal.vue'
import TemplatesModal from '../components/modals/TemplatesModal.vue'
import RevisionsModal from '../components/modals/RevisionsModal.vue'
import TrashModal from '../components/modals/TrashModal.vue'
// 引入文档底部协作与反链区块组件
import DocCollabSection from '../components/doc-collab/DocCollabSection.vue'
// 引入语言切换控件
import LocaleToggle from '../components/ui/LocaleToggle.vue'
// 引入统一确认框、输入框及 Escape 关闭层管理工具
import { confirmDialog, promptDialog, useEscapeLayer } from '../components/ui/dialog'

/** 文档详情数据结构 */
type DocumentDetail = {
  /** 文档唯一标识 */
  id: string
  /** 所属知识空间标识 */
  space_id: string
  /** 文档标题 */
  title: string
  /** 文档所属知识视图类型 */
  doc_type: 'rfc' | 'tech_doc' | 'faq' | 'blog' | 'mindmap' | 'flowchart'
  /** Markdown 正文内容（含可选 frontmatter） */
  content_md: string
  /** 发布状态（如 draft/published/deprecated） */
  status: string
  /** 文档标签列表 */
  tags: string[]
  /** 文档可见性（为空表示继承所属空间设置） */
  visibility: string | null
  /** 文档所有者用户标识 */
  owner_id: string
  /** 是否为文件夹节点 */
  is_folder: boolean
  /** 是否排除在 AI 检索索引之外 */
  exclude_from_ai: boolean
  /** AI 向量索引状态 */
  index_status: 'pending' | 'indexing' | 'ready' | 'failed' | 'excluded'
  /** AI 索引失败或异常时的错误说明 */
  index_error: string | null
  /** 文档复审周期（天），为空表示未设置 */
  review_cycle_days: number | null
  /** 最近一次人工确认时效的时间 */
  last_verified_at: string | null
  /** 下次计划复审时间 */
  next_review_at: string | null
  /** 敏感信息扫描状态 */
  secret_scan_state: 'unchecked' | 'clean' | 'warning' | 'bypassed'
  /** 是否已过期需要复审 */
  stale: boolean
  /** 乐观锁编辑版本号 */
  edit_version?: number
  /** 文档语言区域代码 */
  locale?: string
}

/** 正在协同编辑同一文档的在线用户记录 */
type ActiveEditor = {
  /** 在线用户标识 */
  user_id: string
  /** 在线用户展示名称 */
  name: string
  /** 最近一次心跳上报时间 */
  last_seen: string
}

/** 文档多语言翻译条目 */
type TranslationItem = {
  /** 对应译文文档标识 */
  id: string
  /** 译文语言代码 */
  locale: string
  /** 译文标题 */
  title: string
  /** 译文路径别名 */
  slug: string
  /** 译文状态 */
  status: string
}

/** AI 模型配置摘要（用于顶部 AI 状态徽章） */
type ModelSummary = {
  /** 模型配置唯一标识 */
  id: string
  /** 模型支持的用途列表（多用途场景） */
  model_types?: string[]
  /** 作为默认模型启用的用途列表 */
  default_for?: string[]
  /** 兼容旧版字段的单用途类型 */
  model_type: string
  /** 是否为默认模型 */
  is_default: boolean
}

// 初始化国际化文案函数
const { t } = useI18n()
// 获取鉴权、空间、主题状态仓库实例
const auth = useAuthStore()
const spaces = useSpaceStore()
const theme = useThemeStore()
// 获取当前路由与路由导航实例
const route = useRoute()
const router = useRouter()

// 桌面端右侧 AI 问答抽屉开关
const qaOpen = ref(true)
// 文档右侧大纲目录显示开关
const tocOpen = ref(true)
// 全局命令面板开关
const paletteOpen = ref(false)
// 收集箱弹窗开关
const inboxOpen = ref(false)
// 模板库弹窗开关
const templatesOpen = ref(false)
// 历史版本弹窗开关
const revisionsOpen = ref(false)
// 回收站弹窗开关
const trashOpen = ref(false)
// 导入弹窗开关
const importOpen = ref(false)
// 分享弹窗开关
const shareOpen = ref(false)
// 当前分享弹窗目标类型（整个空间或单篇文档）
const shareTarget = ref<'space' | 'document'>('space')
// 团队同步弹窗开关
const teamSyncOpen = ref(false)
// 导出下拉菜单展开状态、触发按钮引用及浮层固定定位样式
const exportMenuOpen = ref(false)
const exportBtnRef = ref<HTMLButtonElement | null>(null)
const exportMenuStyle = ref<{ top: string; left: string }>({ top: '0px', left: '0px' })
// 移动端更多菜单展开状态、触发按钮引用及浮层定位样式
const mobileMoreOpen = ref(false)
const mobileMoreBtnRef = ref<HTMLButtonElement | null>(null)
const mobileMoreStyle = ref<{ top: string; left: string }>({ top: '0px', left: '0px' })
// 顶部用户菜单展开状态、触发按钮引用及浮层定位样式
const userMenuOpen = ref(false)
const userMenuBtnRef = ref<HTMLButtonElement | null>(null)
const userMenuStyle = ref<{ top: string; left: string }>({ top: '0px', left: '0px' })
// 顶部 AI 中心菜单展开状态、触发按钮引用及浮层定位样式
const aiMenuOpen = ref(false)
const aiMenuBtnRef = ref<HTMLButtonElement | null>(null)
const aiMenuStyle = ref<{ top: string; left: string }>({ top: '0px', left: '0px' })
// 敏感信息扫描弹窗开关、结果载荷、标题与忽略风险继续执行回调
const scanModalOpen = ref(false)
const scanModalResult = ref<SecretScanResult | null>(null)
const scanModalTitle = ref('')
const scanBypassAction = ref<(() => Promise<void>) | null>(null)
// 从命令面板透传给 AI 问答面板的待发送问题
const pendingQuestion = ref('')
// 移动端左侧目录抽屉开关
const mobileSidebarOpen = ref(false)
// 移动端右侧 AI 问答抽屉开关
const mobileQaOpen = ref(false)
// 使用 VueUse 监听全局 Ctrl/Cmd+K 打开命令面板
const keys = useMagicKeys()
whenever(() => Boolean(keys.Ctrl_K?.value || keys.Meta_K?.value), () => {
  // 命中快捷键时弹出命令面板
  paletteOpen.value = true
})
// 当前激活的知识视图类型（默认技术文档）
const view = ref('tech_doc')
// 当前空间与视图下的目录树节点列表
const nodes = ref<TreeNode[]>([])
// 当前打开的文档详情
const current = ref<DocumentDetail | null>(null)
// 编辑器双向绑定的 Markdown 草稿文本
const draft = ref('')
// 文档保存状态（已保存/保存中/未保存）
const saveState = ref<'saved' | 'saving' | 'unsaved'>('saved')
// 保存状态的本地化文案
const saveStateLabel = computed(() => t(`workspace.saveState.${saveState.value}`))
// 工作台顶部操作错误提示信息
const actionError = ref('')
// 当前滚动位置高亮的大纲标题 id
const activeHeadingId = ref('')
// 当前文档在线协同编辑用户列表
const activeEditors = ref<ActiveEditor[]>([])
// 当前文档的多语言翻译列表
const translations = ref<TranslationItem[]>([])
// 文档在线状态心跳定时器句柄
let presenceTimer: number | null = null
// 已配置 AI 模型摘要列表
const modelList = ref<ModelSummary[]>([])
// 当前空间附件存储用量与配额
const storageUsage = ref<{ used_bytes: number; file_count: number; quota_bytes: number } | null>(null)

// 拉取当前知识空间的存储空间占用情况
async function loadStorageUsage() {
  // 未选中空间时清空用量展示
  if (!spaces.currentId) {
    storageUsage.value = null
    return
  }
  try {
    // 请求当前空间的已用字节数、文件数与配额上限
    storageUsage.value = await api<{ used_bytes: number; file_count: number; quota_bytes: number }>(`/api/v1/spaces/${spaces.currentId}/storage-usage`)
  } catch {
    // 请求失败时静默降级为不展示用量条
    storageUsage.value = null
  }
}

// 计算附件存储占用百分比（上限钳制为 100）
const storagePct = computed(() => {
  // 无数据或无配额上限时返回 0%
  if (!storageUsage.value || !storageUsage.value.quota_bytes) return 0
  // 按已用/配额四舍五入并限制最大值不超过 100
  return Math.min(100, Math.round((storageUsage.value.used_bytes / storageUsage.value.quota_bytes) * 100))
})

// 将字节数格式化为可读单位（B/KB/MB/GB）
function formatStorageBytes(bytes: number) {
  // 零字节直接返回固定格式
  if (!bytes) return '0 B'
  // 定义存储单位阶梯
  const units = ['B', 'KB', 'MB', 'GB']
  // 当前单位索引与缩放后数值
  let i = 0
  let v = bytes
  // 按 1024 进制逐级换算到合适单位
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  // 字节单位保留整数，其余单位保留一位小数
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}
// 主内容滚动容器引用
const mainRef = ref<HTMLElement | null>(null)
// 右侧文档大纲滚动容器引用
const tocRef = ref<HTMLElement | null>(null)
// 文档编辑器组件实例引用
const editorRef = ref<InstanceType<typeof DocEditor> | null>(null)
const attachBarRef = ref<InstanceType<typeof DocAttachmentBar> | null>(null)
// 可选主题预设列表
const presets: ThemePreset[] = ['midnight', 'emerald', 'slate', 'paper']

// 侧栏知识视图切换项定义（含国际化名称与对应图标）
const views = computed(() => [
  { id: 'rfc', label: t('workspace.views.rfc'), short: t('workspace.views.rfcShort'), icon: FileCode2 },
  { id: 'tech_doc', label: t('workspace.views.tech_doc'), short: t('workspace.views.tech_docShort'), icon: FolderTree },
  { id: 'faq', label: t('workspace.views.faq'), short: t('workspace.views.faqShort'), icon: HelpCircle },
  { id: 'blog', label: t('workspace.views.blog'), short: t('workspace.views.blogShort'), icon: Newspaper },
  { id: 'diagram', label: t('workspace.views.diagram'), short: t('workspace.views.diagramShort'), icon: Workflow },
  { id: 'roadmap', label: t('workspace.views.roadmap'), short: t('workspace.views.roadmapShort'), icon: Map },
])

// 当前激活视图的元数据（找不到时回退到技术文档）
const currentViewMeta = computed(() => views.value.find((item) => item.id === view.value) ?? views.value[1])

// 当前选中空间的展示名称
const currentName = computed(() => spaces.current ? displaySpaceName(spaces.current) : t('workspace.space.noneSelected'))
// 是否存在正在编辑的普通文档（非路线图且非文件夹）
const hasActiveDoc = computed(() => view.value !== 'roadmap' && Boolean(current.value && !current.value.is_folder))
// 是否显示右侧文档大纲目录
const isDiagramDoc = computed(() => current.value?.doc_type === 'mindmap' || current.value?.doc_type === 'flowchart')
const showToc = computed(() => tocOpen.value && hasActiveDoc.value && !isDiagramDoc.value && toc.value.length > 0)
// 图表视图下仅保留脑图/流程图及其祖先文件夹，避免其他视图的大量空文件夹遮挡图表节点
const displayNodes = computed(() => {
  if (view.value !== 'diagram') return nodes.value
  const byId = new globalThis.Map(nodes.value.map((n) => [n.id, n]))
  const keep = new Set<string>()
  for (const n of nodes.value) {
    if (!n.is_folder) {
      keep.add(n.id)
      let pid = n.parent_id
      while (pid && !keep.has(pid)) {
        keep.add(pid)
        pid = byId.get(pid)?.parent_id ?? null
      }
    }
  }
  return nodes.value.filter((n) => keep.has(n.id))
})
// 分享弹窗当前操作对象 id（文档或空间）
const shareTargetId = computed(() => (shareTarget.value === 'document' ? current.value?.id : spaces.currentId))
// 分享弹窗当前操作对象的可见性
const shareTargetVisibility = computed(() =>
  shareTarget.value === 'document' ? current.value?.visibility : spaces.current?.visibility,
)
// 从草稿正文解析出的标题大纲目录项（为重名标题补充出现序号与唯一 key）
const toc = computed(() => {
  const counts: Record<string, number> = {}
  return extractToc(splitFrontmatter(draft.value).body).map((item) => {
    const occurrence = counts[item.id] ?? 0
    counts[item.id] = occurrence + 1
    const key = occurrence === 0 ? item.id : `${item.id}--${occurrence}`
    return { ...item, occurrence, key }
  })
})
// 从草稿 frontmatter 提取并过滤空值后的展示键值对
const fmEntries = computed(() => {
  // 拆分出 frontmatter 对象
  const fm = splitFrontmatter(draft.value).frontmatter
  // 过滤 undefined、null、空字符串和空数组，并将数组拼为逗号分隔字符串
  return Object.entries(fm)
    .filter(([, v]) => v !== undefined && v !== null && String(v).trim() !== '' && !(Array.isArray(v) && v.length === 0))
    .map(([k, v]) => [k, Array.isArray(v) ? v.join(', ') : String(v)] as [string, string])
})
// 计算顶部 AI 中心按钮与菜单状态徽章文案及样式类
const modelBadge = computed(() => {
  // 判断是否存在指定用途类型的模型（兼容 model_types 与旧版 model_type）
  const hasType = (t: string) =>
    modelList.value.some((m) => (Array.isArray(m.model_types) && m.model_types.length > 0 ? m.model_types : [m.model_type]).includes(t))
  // 检查对话模型与向量嵌入模型是否就绪
  const hasChat = hasType('chat')
  const hasEmbed = hasType('embedding')
  // 按就绪组合返回对应状态徽章
  if (hasChat && hasEmbed) return { label: t('workspace.modelBadge.both'), cls: 'badge-ok' }
  if (hasChat) return { label: t('workspace.modelBadge.needEmbed'), cls: 'badge-warn' }
  if (hasEmbed) return { label: t('workspace.modelBadge.needChat'), cls: 'badge-warn' }
  return { label: t('workspace.modelBadge.unconfigured'), cls: 'badge-muted' }
})

// 文档 AI 索引状态到文案与徽章样式类的映射表
const indexStatusMap = computed<Record<string, { label: string; cls: string }>>(() => ({
  ready: { label: t('workspace.indexStatus.ready'), cls: 'badge-ok' },
  indexing: { label: t('workspace.indexStatus.indexing'), cls: 'badge-warn' },
  pending: { label: t('workspace.indexStatus.pending'), cls: 'badge-muted' },
  failed: { label: t('workspace.indexStatus.failed'), cls: 'badge-err' },
  excluded: { label: t('workspace.indexStatus.excluded'), cls: 'badge-muted' },
}))

// 拉取已配置模型列表摘要
async function loadModelSummary() {
  try {
    // 调用模型列表接口
    modelList.value = await api<ModelSummary[]>('/api/v1/models')
  } catch {
    // 拉取失败时置空，状态徽章自动回退为未配置
    modelList.value = []
  }
}

// 挂载时并发初始化空间、模型摘要、最近备份，再加载目录树与存储用量
onMounted(async () => {
  // 第一阶段并发加载基础上下文数据
  await Promise.all([spaces.load(), loadModelSummary(), loadLatestBackup()])
  // 第二阶段并发加载当前空间的目录树与存储占用
  await Promise.all([loadTree(), loadStorageUsage()])
  // 若 URL 查询参数带 doc，则自动打开对应文档
  if (typeof route.query.doc === 'string' && route.query.doc) {
    await openDoc(route.query.doc)
  }
  // 注册全局键盘快捷键监听
  window.addEventListener('keydown', onKey)
})

// 响应命令面板选中搜索结果，必要时先切换空间再打开文档
async function onSearchSelect(hit: SearchHit) {
  // 命中文档位于其他空间时先切换空间并重载目录树
  if (hit.space_id && hit.space_id !== spaces.currentId) {
    spaces.select(hit.space_id)
    await loadTree()
  }
  // 打开目标文档详情
  await openDoc(hit.doc_id)
}

// 从命令面板发起 AI 提问并确保问答面板处于展开状态
function askFromPalette(q: string) {
  // 打开桌面端问答抽屉
  qaOpen.value = true
  // 移动端视口下收起侧栏和更多菜单并展开移动端问答抽屉
  if (window.innerWidth <= 960) {
    mobileSidebarOpen.value = false
    mobileMoreOpen.value = false
    mobileQaOpen.value = true
  }
  // 将问题写入待消费状态交由 QAPanel 自动发起对话
  pendingQuestion.value = q
}

// 切换移动端左侧目录抽屉开关
function toggleMobileSidebar() {
  // 计算目标展开状态
  const next = !mobileSidebarOpen.value
  mobileSidebarOpen.value = next
  // 展开侧栏时互斥关闭其他移动端抽屉与浮层菜单
  if (next) {
    mobileQaOpen.value = false
    mobileMoreOpen.value = false
    exportMenuOpen.value = false
  }
}

// 切换移动端右侧 AI 问答抽屉开关
function toggleMobileQa() {
  // 计算目标展开状态
  const next = !mobileQaOpen.value
  mobileQaOpen.value = next
  // 展开问答抽屉时互斥关闭侧栏与浮层菜单
  if (next) {
    mobileSidebarOpen.value = false
    mobileMoreOpen.value = false
    exportMenuOpen.value = false
  }
}

// 同时关闭移动端侧栏与问答抽屉
function closeMobileDrawers() {
  mobileSidebarOpen.value = false
  mobileQaOpen.value = false
}

// 响应 AI 问答面板收起事件，区分移动端抽屉与桌面端侧栏
function onQaCollapse() {
  // 若移动端问答抽屉正在打开，仅关闭移动端抽屉
  if (mobileQaOpen.value) {
    mobileQaOpen.value = false
    return
  }
  // 桌面端收起右侧问答面板
  qaOpen.value = false
}

// 基于触发元素矩形计算视口内安全的固定定位浮层坐标
function computePopoverPosition(anchor: HTMLElement | null, menuWidth: number, estHeight: number) {
  // 距视口四边的最小安全间距（像素）
  const margin = 8
  // 无触发节点引用时回退到顶部安全位置
  if (!anchor) return { top: '56px', left: `${margin}px` }
  // 读取触发按钮当前视口坐标
  const rect = anchor.getBoundingClientRect()
  // 计算左坐标上限避免右侧溢出，并使菜单尽量与按钮右对齐
  const maxLeft = Math.max(margin, window.innerWidth - menuWidth - margin)
  const left = Math.min(Math.max(margin, rect.right - menuWidth), maxLeft)
  // 计算顶坐标上限避免底部溢出，默认位于按钮下方 6px
  const maxTop = Math.max(margin, window.innerHeight - estHeight - margin)
  const top = Math.min(Math.max(margin, rect.bottom + 6), maxTop)
  // 返回可直接绑定至 :style 的 CSS 像素字符串
  return { top: `${top}px`, left: `${left}px` }
}

// 切换导出下拉菜单并互斥关闭其余浮层
function toggleExportMenu() {
  // 取反目标状态并收起其他菜单
  const next = !exportMenuOpen.value
  mobileMoreOpen.value = false
  userMenuOpen.value = false
  aiMenuOpen.value = false
  // 展开前根据是否打开单篇文档估算浮层高度并计算位置
  if (next) {
    exportMenuStyle.value = computePopoverPosition(exportBtnRef.value, 220, hasActiveDoc.value ? 260 : 60)
  }
  exportMenuOpen.value = next
}

// 切换移动端更多操作菜单并互斥关闭其余浮层
function toggleMobileMore() {
  // 取反目标状态并收起其他菜单
  const next = !mobileMoreOpen.value
  exportMenuOpen.value = false
  userMenuOpen.value = false
  aiMenuOpen.value = false
  // 展开前重新计算菜单定位
  if (next) {
    mobileMoreStyle.value = computePopoverPosition(mobileMoreBtnRef.value, 236, 460)
  }
  mobileMoreOpen.value = next
}

// 切换顶部用户与主题菜单并互斥关闭其余浮层
function toggleUserMenu() {
  // 取反目标状态并收起其他菜单
  const next = !userMenuOpen.value
  exportMenuOpen.value = false
  mobileMoreOpen.value = false
  aiMenuOpen.value = false
  // 展开前重新计算菜单定位
  if (next) {
    userMenuStyle.value = computePopoverPosition(userMenuBtnRef.value, 232, 240)
  }
  userMenuOpen.value = next
}

// 切换顶部 AI 中心菜单并互斥关闭其余浮层
function toggleAiMenu() {
  // 取反目标状态并收起其他菜单
  const next = !aiMenuOpen.value
  exportMenuOpen.value = false
  mobileMoreOpen.value = false
  userMenuOpen.value = false
  // 展开前重新计算菜单定位
  if (next) {
    aiMenuStyle.value = computePopoverPosition(aiMenuBtnRef.value, 276, 370)
  }
  aiMenuOpen.value = next
}

// 从 AI 中心菜单项切换右侧或移动端问答抽屉
function toggleQaDrawerFromMenu() {
  // 先关闭 AI 中心下拉菜单
  aiMenuOpen.value = false
  // 移动端走独立抽屉切换逻辑
  if (window.innerWidth <= 960) {
    toggleMobileQa()
    return
  }
  // 桌面端切换问答侧栏折叠状态
  qaOpen.value = !qaOpen.value
}

// 在移动端更多菜单中执行动作并先收起菜单
function openMobileAction(action: () => void) {
  mobileMoreOpen.value = false
  action()
}

// 注册各浮层菜单与移动端抽屉的 Escape 键盘关闭层级（优先级越高越先消费 Esc）
useEscapeLayer(() => exportMenuOpen.value, () => { exportMenuOpen.value = false }, 65)
useEscapeLayer(() => mobileMoreOpen.value, () => { mobileMoreOpen.value = false }, 65)
useEscapeLayer(() => userMenuOpen.value, () => { userMenuOpen.value = false }, 65)
useEscapeLayer(() => aiMenuOpen.value, () => { aiMenuOpen.value = false }, 65)
useEscapeLayer(() => mobileSidebarOpen.value || mobileQaOpen.value, closeMobileDrawers, 55)

// 处理问答/收集箱/模板等新建或归档文档后的刷新并打开回调
async function onSavedNote(docId: string) {
  // 重新拉取目录树后打开新生成的文档
  await loadTree()
  await openDoc(docId)
}

// 打开分享弹窗并指定目标为空间或当前文档
function openShare(target: 'space' | 'document') {
  shareTarget.value = target
  shareOpen.value = true
}

// 从面包屑或分享弹窗跳转到当前文档的团队同步弹窗
function openDocTeamSync() {
  // 无有效文档或当前为文件夹时直接忽略
  if (!current.value || current.value.is_folder) return
  shareOpen.value = false
  teamSyncOpen.value = true
}

// 团队同步完成后的回调，文档同步成功时清理错误横幅
async function onDocTeamSynced(payload: { targetId: string; targetKind: string }) {
  if (payload.targetKind === 'document') {
    actionError.value = ''
  }
}

// 可见性更新回调，按分享目标同步空间列表或当前文档状态
async function onVisibilityUpdated(vis: string) {
  if (shareTarget.value === 'space') {
    // 空间可见性变化时重新拉取空间列表
    await spaces.load()
  } else if (current.value) {
    // 文档可见性变化时直接回写本地当前文档对象
    current.value.visibility = vis
  }
}

// 从 Content-Disposition 响应头解析导出文件名
function parseFilename(disposition: string | null, fallback: string) {
  // 缺少响应头时直接返回兜底文件名
  if (!disposition) return fallback
  // 提取 filename="..." 中的名称片段
  const match = disposition.match(/filename="([^"]+)"/)
  return match?.[1] || fallback
}

// 统一执行文档或空间导出下载，支持 401 自动续期与敏感信息拦截弹窗
async function downloadExport(url: string, init: RequestInit, fallbackName: string, retry = true) {
  // 关闭导出菜单并清空历史错误提示
  exportMenuOpen.value = false
  actionError.value = ''
  try {
    // 携带 Cookie 凭据请求导出接口
    const response = await fetch(url, { ...init, credentials: 'include' })
    // 首次遭遇 401 时尝试刷新会话后重放一次请求
    if (response.status === 401 && retry) {
      const refreshed = await fetch('/api/v1/auth/refresh', { method: 'POST', credentials: 'include' })
      if (refreshed.ok) {
        await downloadExport(url, init, fallbackName, false)
        return
      }
    }
    // 非成功状态码时解析错误详情并处理敏感信息检测拦截
    if (!response.ok) {
      const text = await response.text()
      let message = t('workspace.errors.exportStatus', { status: response.status })
      if (text) {
        try {
          // 尝试将错误响应解析为标准 JSON 错误体
          const parsed = JSON.parse(text)
          // 命中敏感信息检测时弹出扫描弹窗，并提供忽略风险继续导出回调
          if (parsed?.error?.code === 'SECRET_DETECTED' && parsed?.error?.details) {
            scanModalTitle.value = t('workspace.scan.exportTitle')
            scanModalResult.value = parsed.error.details as SecretScanResult
            scanBypassAction.value = async () => {
              // 根据原 URL 是否已有查询参数选择分隔符并附加 bypass 标记
              const sep = url.includes('?') ? '&' : '?'
              await downloadExport(`${url}${sep}bypass_secret_scan=true`, init, fallbackName)
            }
            scanModalOpen.value = true
            return
          }
          // 优先使用后端返回的具体错误文案
          message = parsed?.error?.message || message
        } catch {
          // 忽略非 JSON 格式的错误响应体
        }
      }
      actionError.value = message
      return
    }
    // 读取二进制流并生成临时对象 URL 触发浏览器下载
    const blob = await response.blob()
    const href = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = href
    a.download = parseFilename(response.headers.get('Content-Disposition'), fallbackName)
    // 插入文档节点点击下载后立即移除并释放内存 URL
    document.body.appendChild(a)
    a.click()
    a.remove()
    URL.revokeObjectURL(href)
  } catch (err) {
    reportError(err, t('workspace.errors.exportFailed'))
  }
}

// 导出当前文档为指定格式（可选打包附件为 zip）
function exportDoc(format: string, bundle = false) {
  // 未打开文档时忽略
  if (!current.value) return
  // 构造导出查询参数
  const params = new URLSearchParams({ format })
  if (bundle) params.set('bundle_assets', 'true')
  // 计算兜底文件扩展名
  const ext = bundle ? 'zip' : format
  void downloadExport(`/api/v1/documents/${current.value.id}/export?${params.toString()}`, { method: 'GET' }, `document.${ext}`)
}

// 将当前整个知识空间导出为 zip 压缩包
function exportSpace() {
  if (!spaces.currentId) return
  void downloadExport(`/api/v1/spaces/${spaces.currentId}/export`, { method: 'POST' }, `${spaces.current?.slug || 'space'}.zip`)
}

// 收起导出菜单后调用浏览器打印当前文档
function printDoc() {
  exportMenuOpen.value = false
  window.print()
}

// 全局点击事件代理：点击浮层及触发按钮外部时关闭对应下拉菜单
function onDocClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  // 判断点击目标是否落在导出菜单外部
  if (exportMenuOpen.value && target && !target.closest('.export-wrap') && !target.closest('.export-menu')) {
    exportMenuOpen.value = false
  }
  // 判断点击目标是否落在移动端更多菜单外部
  if (mobileMoreOpen.value && target && !target.closest('.mobile-more-wrap') && !target.closest('.mobile-more-menu')) {
    mobileMoreOpen.value = false
  }
  // 判断点击目标是否落在用户菜单外部
  if (userMenuOpen.value && target && !target.closest('.user-menu-wrap') && !target.closest('.user-menu')) {
    userMenuOpen.value = false
  }
  // 判断点击目标是否落在 AI 中心菜单外部
  if (aiMenuOpen.value && target && !target.closest('.ai-menu-wrap') && !target.closest('.ai-menu')) {
    aiMenuOpen.value = false
  }
}

// 视口尺寸变化时关闭各浮层菜单，宽屏下自动收起移动端抽屉
function onViewportChange() {
  exportMenuOpen.value = false
  mobileMoreOpen.value = false
  userMenuOpen.value = false
  aiMenuOpen.value = false
  // 超过移动端断点时重置移动端抽屉开关
  if (window.innerWidth > 960) {
    mobileSidebarOpen.value = false
    mobileQaOpen.value = false
  }
}

// 挂载阶段注册全局点击与窗口尺寸变化监听
onMounted(() => {
  window.addEventListener('click', onDocClick)
  window.addEventListener('resize', onViewportChange)
})
// 卸载阶段清理协同在线心跳定时器及全局事件监听
onUnmounted(() => {
  // 停止存在性心跳轮询
  if (presenceTimer) {
    window.clearInterval(presenceTimer)
    presenceTimer = null
  }
  // 解绑快捷键、点击及尺寸变化监听器
  window.removeEventListener('keydown', onKey)
  window.removeEventListener('click', onDocClick)
  window.removeEventListener('resize', onViewportChange)
})

// 监听当前知识空间变化：清空当前文档草稿、应用品牌主题色并重载目录树与存储用量
watch(() => spaces.currentId, () => {
  // 清空旧空间的文档上下文与标题高亮
  current.value = null
  draft.value = ''
  activeHeadingId.value = ''
  // 若空间配置了自定义品牌强调色则覆写 CSS 变量，否则恢复用户主题预设
  const sp = spaces.current as (typeof spaces.current & { settings?: Record<string, unknown> }) | null
  const brand = typeof sp?.settings?.brand_accent === 'string' ? sp.settings.brand_accent : ''
  if (brand) {
    document.documentElement.style.setProperty('--accent-primary', brand)
  } else {
    theme.apply()
  }
  // 异步刷新新空间的目录树和附件用量
  void loadTree()
  void loadStorageUsage()
})
// 监听知识视图切换并重载对应分类的文档树
watch(view, () => void loadTree())
// 监听草稿正文变化，与服务端基线不一致时标记为未保存状态
watch(draft, (value) => {
  if (current.value && value !== current.value.content_md) {
    saveState.value = 'unsaved'
  }
})

// 统一将捕获到的异常格式化到顶部错误提示条
function reportError(err: unknown, fallback: string) {
  actionError.value = err instanceof ApiClientError ? err.message : fallback
}

// 加载当前空间和当前知识视图下的文档树节点
async function loadTree() {
  // 未选中空间时清空树数据
  if (!spaces.currentId) {
    nodes.value = []
    return
  }
  actionError.value = ''
  try {
    // 路线图视图请求全量节点，其余视图按 doc_type 过滤
    const query = view.value === 'roadmap' ? '' : `?doc_type=${view.value}`
    nodes.value = await api<TreeNode[]>(`/api/v1/spaces/${spaces.currentId}/tree${query}`)
  } catch (err) {
    reportError(err, t('workspace.errors.loadTreeFailed'))
  }
}

// 管理员可见的最近一次备份摘要记录
const latestBackup = ref<{ status: string; created_at: string } | null>(null)
// 当前视图下非文件夹文档的总数统计
const spaceDocCount = computed(() => nodes.value.filter((n) => !n.is_folder).length)
// 用户头像兜底首字母（大写）
const userInitial = computed(() => (auth.user?.display_name || auth.user?.username || 'U').slice(0, 1).toUpperCase())
// 头像图片加载失败标记
const avatarFailed = ref(false)
// 是否满足显示图片头像的条件
const hasAvatar = computed(() => Boolean(auth.user?.avatar_url) && !avatarFailed.value)
// 切换或更新头像 URL 时重置失败状态以重新尝试加载
watch(
  () => auth.user?.avatar_url,
  () => { avatarFailed.value = false },
)
// 主题预设色板圆点颜色映射
const presetColors: Record<ThemePreset, string> = PRESET_ACCENT
// 主题预设的本地化展示名称映射
const presetLabels = computed<Record<ThemePreset, string>>(() => ({
  midnight: t('common.theme.presets.midnight'),
  emerald: t('common.theme.presets.emerald'),
  slate: t('common.theme.presets.slate'),
  paper: t('common.theme.presets.paper'),
}))

// 仅管理员加载最近一次系统备份状态
async function loadLatestBackup() {
  if (!auth.isAdmin) return
  try {
    const list = await api<Array<{ status: string; created_at: string }>>('/api/v1/backups')
    // 取最新一条记录（接口按时间倒序返回）
    latestBackup.value = list[0] ?? null
  } catch {
    // 失败时清空备份状态避免误导
    latestBackup.value = null
  }
}

// 解析并跳转双链目标 [[target]]（先在当前树查找，未命中再查全空间树）
async function openWikiLink(target: string) {
  // 归一化检索键（去空白并转小写）
  const key = target.trim().toLowerCase()
  if (!key || !current.value) return
  // 优先匹配当前视图目录树中同名或同 slug 的文档
  let match = nodes.value.find((n) => !n.is_folder && (n.title.toLowerCase() === key || (n.slug || '').toLowerCase() === key))
  // 若当前视图未命中，拉取当前空间全量文档树二次匹配
  if (!match) {
    try {
      const fullTree = await api<TreeNode[]>(`/api/v1/spaces/${current.value.space_id}/tree`)
      match = fullTree.find((n) => !n.is_folder && (n.title.toLowerCase() === key || (n.slug || '').toLowerCase() === key))
    } catch {
      match = undefined
    }
  }
  // 命中则打开对应文档，否则在顶部提示未找到目标
  if (match) {
    await openDoc(match.id)
  } else {
    actionError.value = t('workspace.errors.wikilinkNotFound', { target })
  }
}

// 根据文档 id 加载详情并初始化编辑器、译文列表及协同在线心跳
async function openDoc(id: string) {
  actionError.value = ''
  try {
    // 请求文档详情数据
    const doc = await api<DocumentDetail>(`/api/v1/documents/${id}`)
    // 若文档属于其他空间则先切换空间
    if (doc.space_id && doc.space_id !== spaces.currentId) {
      spaces.select(doc.space_id)
      // 等待空间切换 watcher 清空旧状态后再写入新文档，避免跨空间打开时被清空
      await nextTick()
    }
    // 同步左侧知识视图到目标文档所属类型（图表类型归入 diagram 视图，从路线图打开时回退到 tech_doc）
    if (doc.doc_type === 'mindmap' || doc.doc_type === 'flowchart') {
      view.value = 'diagram'
    } else if (doc.doc_type && views.value.some((v) => v.id === doc.doc_type)) {
      view.value = doc.doc_type
    } else if (view.value === 'roadmap') {
      view.value = 'tech_doc'
    }
    // 写入文档详情、编辑器草稿并重置保存状态与大纲高亮
    current.value = doc
    draft.value = doc.content_md
    saveState.value = 'saved'
    activeHeadingId.value = ''
    // 打开文档后自动收起移动端目录抽屉
    mobileSidebarOpen.value = false
    // 清空上一篇文档的在线协作与译文列表
    activeEditors.value = []
    translations.value = []
    // 销毁上一篇文档的心跳定时器
    if (presenceTimer) {
      window.clearInterval(presenceTimer)
      presenceTimer = null
    }
    // 仅普通文档加载多语言版本并启动 20s 一次的在线状态心跳
    if (!doc.is_folder) {
      void loadTranslations(doc.id)
      void sendPresence(doc.id)
      presenceTimer = window.setInterval(() => {
        if (current.value && !current.value.is_folder) void sendPresence(current.value.id)
      }, 20000)
    }
  } catch (err) {
    reportError(err, t('workspace.errors.loadDocFailed'))
  }
}

// 上报当前用户正在编辑指定文档的心跳并更新在线协作者列表
async function sendPresence(docId: string) {
  try {
    const res = await api<{ active_editors: ActiveEditor[] }>(`/api/v1/documents/${docId}/presence`, { method: 'POST' })
    // 仅当当前激活文档未切换时更新状态，避免异步串台
    if (current.value?.id === docId) activeEditors.value = res.active_editors || []
  } catch {
    // 忽略瞬时心跳失败
  }
}

// 拉取指定文档的关联多语言译文列表
async function loadTranslations(docId: string) {
  try {
    const res = await api<{ items: TranslationItem[] }>(`/api/v1/documents/${docId}/translations`)
    // 仅在文档未切换时回写译文列表
    if (current.value?.id === docId) translations.value = res.items || []
  } catch {
    if (current.value?.id === docId) translations.value = []
  }
}

// 为当前文档创建指定语言版本的译文副本并自动切换打开
async function createTranslation() {
  if (!current.value || current.value.is_folder) return
  // 弹窗收集目标语言代码（默认与当前文档中英互换）
  const loc = await promptDialog({
    title: t('workspace.dialogs.createTranslationTitle'),
    label: t('workspace.dialogs.createTranslationLabel'),
    defaultValue: current.value.locale === 'en-US' ? 'zh-CN' : 'en-US',
    placeholder: t('workspace.dialogs.createTranslationPlaceholder'),
    confirmText: t('workspace.dialogs.createTranslationConfirm'),
    validate: (v) => (v.trim() ? null : t('workspace.dialogs.createTranslationRequired')),
  })
  // 取消或输入为空白时中止
  if (!loc?.trim()) return
  try {
    // 请求创建译文接口
    const res = await api<{ document: DocumentDetail }>(`/api/v1/documents/${current.value.id}/translations`, {
      method: 'POST',
      body: JSON.stringify({ locale: loc.trim() }),
    })
    // 刷新目录树并打开新建译文文档
    await loadTree()
    await openDoc(res.document.id)
  } catch (err) {
    reportError(err, t('workspace.errors.createTranslationFailed'))
  }
}

// 在当前空间与视图下新建文件夹、空白文档、独立脑图或独立流程图
async function createNode(payload: { parent_id?: string; is_folder: boolean; doc_type?: 'mindmap' | 'flowchart' }) {
  if (!spaces.currentId) return
  actionError.value = ''
  try {
    const resolvedDocType = payload.doc_type
      ? payload.doc_type
      : view.value === 'diagram'
        ? 'mindmap'
        : view.value === 'roadmap'
          ? 'tech_doc'
          : view.value
    // 根据节点类型选取默认标题与初始内容
    const title = payload.is_folder
      ? t('workspace.defaults.newFolder')
      : resolvedDocType === 'mindmap'
        ? t('workspace.defaults.untitledMindmap')
        : resolvedDocType === 'flowchart'
          ? t('workspace.defaults.untitledFlowchart')
          : t('workspace.defaults.untitledDoc')
    const initialContent = payload.is_folder
      ? ''
      : resolvedDocType === 'mindmap'
        ? DEFAULT_MINDMAP_MD
        : resolvedDocType === 'flowchart'
          ? DEFAULT_FLOWCHART_JSON
          : `# ${title}\n`
    const doc = await api<DocumentDetail>(`/api/v1/spaces/${spaces.currentId}/documents`, {
      method: 'POST',
      body: JSON.stringify({
        parent_id: payload.parent_id,
        is_folder: payload.is_folder,
        title,
        doc_type: resolvedDocType,
        content_md: initialContent,
      }),
    })
    // 重载目录树；若为文档则自动打开编辑
    await loadTree()
    if (!payload.is_folder) await openDoc(doc.id)
  } catch (err) {
    reportError(err, t('workspace.errors.createFailed'))
  }
}

// 弹窗重命名指定文件夹或文档节点
async function renameNode(id: string) {
  // 查找目标节点并回退读取当前打开文档标题
  const target = nodes.value.find((n) => n.id === id)
  const fallbackTitle = target?.title ?? (current.value?.id === id ? current.value.title : '')
  // 弹出输入框收集新标题并校验非空
  const input = await promptDialog({
    title: target?.is_folder ? t('workspace.dialogs.renameFolderTitle') : t('workspace.dialogs.renameDocTitle'),
    label: t('workspace.dialogs.renameLabel'),
    defaultValue: fallbackTitle,
    placeholder: t('workspace.dialogs.renamePlaceholder'),
    confirmText: t('common.actions.save'),
    validate: (value) => (value.trim() ? null : t('workspace.dialogs.renameRequired')),
  })
  const title = input?.trim()
  // 取消、空值或未变化时直接返回
  if (!title || title === fallbackTitle) return
  actionError.value = ''
  try {
    // 提交标题更新请求
    await api(`/api/v1/documents/${id}`, { method: 'PATCH', body: JSON.stringify({ title }) })
    // 刷新目录树并在当前打开该文档时同步本地标题
    await loadTree()
    if (current.value?.id === id) current.value.title = title
  } catch (err) {
    reportError(err, t('workspace.errors.renameFailed'))
  }
}

// 正在执行删除中的文档 id 集合，防止失焦/保存请求与删除竞态覆盖
const deletingDocIds = new Set<string>()

// 二次确认后删除指定文件夹或文档节点
async function removeNode(id: string) {
  // 确定目标节点的文件夹属性与标题用于弹窗提示文案
  const target = nodes.value.find((n) => n.id === id)
  const isFolder = target?.is_folder ?? (current.value?.id === id ? current.value.is_folder : false)
  const title = target?.title ?? (current.value?.id === id ? current.value.title : '')
  // 弹出危险级别确认框
  const confirmed = await confirmDialog({
    title: isFolder ? t('workspace.dialogs.deleteFolderTitle') : t('workspace.dialogs.deleteDocTitle'),
    message: title
      ? isFolder
        ? t('workspace.dialogs.deleteFolderMsg', { title })
        : t('workspace.dialogs.deleteDocMsg', { title })
      : t('workspace.dialogs.deleteNodeFallbackMsg'),
    detail: isFolder ? t('workspace.dialogs.deleteFolderDetail') : t('workspace.dialogs.deleteDocDetail'),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  if (!confirmed) return
  // 登记删除中标记以拦截并发保存回调
  deletingDocIds.add(id)
  actionError.value = ''
  try {
    // 调用软删除接口将节点移入回收站
    await api(`/api/v1/documents/${id}`, { method: 'DELETE' })
    // 若被删节点正是当前打开文档则清空编辑态
    if (current.value?.id === id) {
      current.value = null
      draft.value = ''
      saveState.value = 'saved'
      activeHeadingId.value = ''
    }
    // 重新加载目录树
    await loadTree()
  } catch (err) {
    reportError(err, t('workspace.errors.deleteFailed'))
  } finally {
    // 无论成功与否都清除删除中标记
    deletingDocIds.delete(id)
  }
}

// 处理文档树拖拽移动节点后的服务端排序与父级变更
async function moveNode(payload: MovePayload) {
  actionError.value = ''
  try {
    // 提交移动参数（含目标父节点 id 与排序值）
    await api(`/api/v1/documents/${payload.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ move: true, parent_id: payload.parent_id, sort_order: payload.sort_order }),
    })
    // 重载目录树以反映服务端最新顺序
    await loadTree()
  } catch (err) {
    reportError(err, t('workspace.errors.moveFailed'))
  }
}

// 保存当前编辑文档草稿及 frontmatter/tags（带乐观锁版本号防覆盖）
async function saveDraft() {
  const active = current.value
  // 无活跃文档或该文档正在删除中时直接忽略
  if (!active || deletingDocIds.has(active.id)) return
  const docId = active.id
  actionError.value = ''
  saveState.value = 'saving'
  try {
    // 拆分 frontmatter 并提取标签数组
    const parsed = splitFrontmatter(draft.value)
    const tags = Array.isArray(parsed.frontmatter.tags)
      ? parsed.frontmatter.tags.map(String).filter(Boolean)
      : active.tags
    // 携带正文、标题、元数据、标签与期望版本号提交更新
    const doc = await api<DocumentDetail>(`/api/v1/documents/${docId}`, {
      method: 'PATCH',
      body: JSON.stringify({
        content_md: draft.value,
        title: active.title.trim() || t('workspace.defaults.untitledDoc'),
        frontmatter: parsed.frontmatter,
        tags,
        expected_version: active.edit_version,
      }),
    })
    // 若保存期间文档被删除或已切换其他文档，则丢弃旧响应
    if (deletingDocIds.has(docId) || current.value?.id !== docId) return
    current.value = doc
    saveState.value = 'saved'
    // 刷新目录树同步最新标题与状态
    await loadTree()
  } catch (err) {
    // 若请求返回前文档已删除或切换，忽略过期异常
    if (deletingDocIds.has(docId) || current.value?.id !== docId) return
    saveState.value = 'unsaved'
    // 命中编辑版本冲突时展示专用冲突提示
    if (err instanceof ApiClientError && err.code === 'DOC_VERSION_CONFLICT') {
      actionError.value = t('workspace.errors.saveConflict')
      return
    }
    reportError(err, t('workspace.errors.saveDraftFailed'))
  }
}

// 发布当前文档（先保存草稿，再执行发布、生成快照及同步双链）
async function publishDoc(bypassSecretScan = false) {
  if (!current.value) return
  actionError.value = ''
  try {
    // 发布前先保存当前草稿，保存失败则中止发布
    await saveDraft()
    if (actionError.value) return
    // 调用发布接口（支持用户确认后跳过敏感信息扫描）
    current.value = await api<DocumentDetail>(`/api/v1/documents/${current.value.id}/publish`, {
      method: 'POST',
      body: JSON.stringify({ bypass_secret_scan: bypassSecretScan }),
    })
    // 异步创建发布历史快照并同步双链索引，失败不阻断发布流程
    void api(`/api/v1/documents/${current.value.id}/revisions`, { method: 'POST', body: JSON.stringify({ note: t('workspace.defaults.publishSnapshotNote') }) }).catch(() => {})
    void api(`/api/v1/documents/${current.value.id}/links/sync`, { method: 'POST' }).catch(() => {})
    // 刷新目录树更新文档发布状态
    await loadTree()
  } catch (err) {
    // 发布时触发敏感信息拦截，弹出扫描结果弹窗并允许确认忽略后重试发布
    if (err instanceof ApiClientError && err.code === 'SECRET_DETECTED' && err.details) {
      scanModalTitle.value = t('workspace.scan.publishTitle')
      scanModalResult.value = err.details as SecretScanResult
      scanBypassAction.value = async () => {
        await publishDoc(true)
      }
      scanModalOpen.value = true
      return
    }
    reportError(err, t('workspace.errors.publishFailed'))
  }
}

// 手动对当前文档触发敏感信息扫描
async function runSecretScan() {
  if (!current.value) return
  actionError.value = ''
  try {
    // 请求扫描接口并按命中结果展示弹窗（手动扫描不提供绕过按钮）
    const res = await api<SecretScanResult>(`/api/v1/documents/${current.value.id}/scan`, { method: 'POST' })
    scanModalTitle.value = res.findings.length ? t('workspace.scan.resultFoundTitle') : t('workspace.scan.resultCleanTitle')
    scanModalResult.value = res
    scanBypassAction.value = null
    scanModalOpen.value = true
    // 同步文档上的敏感信息扫描状态
    current.value.secret_scan_state = res.state
  } catch (err) {
    reportError(err, t('workspace.errors.secretScanFailed'))
  }
}

// 标记当前文档已复核以刷新时效状态
async function verifyFreshness() {
  if (!current.value) return
  actionError.value = ''
  try {
    current.value = await api<DocumentDetail>(`/api/v1/documents/${current.value.id}/verify`, {
      method: 'POST',
      body: JSON.stringify({}),
    })
  } catch (err) {
    reportError(err, t('workspace.errors.verifyFailed'))
  }
}

// 弹窗设置当前文档的复审周期（天数，0 表示取消周期）
async function setReviewCycle() {
  if (!current.value) return
  // 收集并校验非负整数天数
  const raw = await promptDialog({
    title: t('workspace.dialogs.reviewCycleTitle'),
    message: t('workspace.dialogs.reviewCycleMsg', { title: current.value.title }),
    label: t('workspace.dialogs.reviewCycleLabel'),
    defaultValue: String(current.value.review_cycle_days ?? 90),
    inputType: 'number',
    min: 0,
    step: 1,
    hint: t('workspace.dialogs.reviewCycleHint'),
    confirmText: t('common.actions.save'),
    validate: (value) => {
      const trimmed = value.trim()
      if (!trimmed) return t('workspace.dialogs.reviewCycleRequired')
      const num = Number(trimmed)
      if (!Number.isFinite(num) || !Number.isInteger(num) || num < 0) return t('workspace.dialogs.reviewCycleInvalid')
      return null
    },
  })
  // 用户取消弹窗时退出
  if (raw === null) return
  const days = Number(raw.trim())
  // 防御性校验数值有效性
  if (!Number.isFinite(days) || days < 0) return
  actionError.value = ''
  try {
    // 提交取整后的复审周期天数
    current.value = await api<DocumentDetail>(`/api/v1/documents/${current.value.id}/verify`, {
      method: 'POST',
      body: JSON.stringify({ review_cycle_days: Math.round(days) }),
    })
  } catch (err) {
    reportError(err, t('workspace.errors.updateReviewCycleFailed'))
  }
}

// 二次确认后将当前文档标记为已废弃
async function deprecateDoc() {
  if (!current.value) return
  // 弹出警告级别确认对话框
  const confirmed = await confirmDialog({
    title: t('workspace.dialogs.deprecateTitle'),
    message: t('workspace.dialogs.deprecateMsg', { title: current.value.title }),
    detail: t('workspace.dialogs.deprecateDetail'),
    confirmText: t('workspace.dialogs.deprecateConfirm'),
    tone: 'warning',
  })
  if (!confirmed) return
  actionError.value = ''
  try {
    // 调用废弃接口并刷新目录树状态
    current.value = await api<DocumentDetail>(`/api/v1/documents/${current.value.id}/deprecate`, { method: 'POST' })
    await loadTree()
  } catch (err) {
    reportError(err, t('workspace.errors.deprecateFailed'))
  }
}

// 执行敏感信息扫描弹窗中用户确认的“忽略并继续”动作
async function onSecretBypass() {
  // 先取出并清空回调防止重复触发
  const fn = scanBypassAction.value
  scanModalOpen.value = false
  scanBypassAction.value = null
  if (fn) await fn()
}

// 触发当前文档的 AI 向量索引重建
async function reindexDoc() {
  if (!current.value) return
  actionError.value = ''
  try {
    current.value = await api<DocumentDetail>(`/api/v1/documents/${current.value.id}/reindex`, { method: 'POST' })
  } catch (err) {
    reportError(err, t('workspace.errors.reindexFailed'))
  }
}

// 切换当前文档是否排除在 AI 检索索引之外
async function toggleExcludeAI() {
  if (!current.value) return
  actionError.value = ''
  try {
    current.value = await api<DocumentDetail>(`/api/v1/documents/${current.value.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ exclude_from_ai: !current.value.exclude_from_ai }),
    })
  } catch (err) {
    reportError(err, t('workspace.errors.updateAiPolicyFailed'))
  }
}

async function onAttachmentsChanged() {
  await attachBarRef.value?.reload()
  void loadStorageUsage()
}

function insertAttachmentMarkdown(markdown: string) {
  draft.value = `${draft.value}\n\n${markdown}\n`
}

// 监听工作台粘贴事件，支持直接粘贴剪贴板图片并插入编辑器
async function onPaste(event: ClipboardEvent) {
  const target = event.target as HTMLElement | null
  // 在普通输入框或文本域内粘贴时保持浏览器默认行为
  if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA')) return
  // 查找剪贴板中的首个图片文件
  const files = Array.from(event.clipboardData?.files ?? [])
  const image = files.find((item) => item.type.startsWith('image/'))
  const other = files.find((item) => !item.type.startsWith('image/'))
  if ((!image && !other) || !spaces.currentId || !current.value || current.value.is_folder || !editorRef.value) return
  event.preventDefault()
  actionError.value = ''
  try {
    if (image) {
      const url = await editorRef.value.uploadImage(image, spaces.currentId, current.value.id)
      editorRef.value.insertImage(url)
    } else if (other) {
      await editorRef.value.uploadAttachment(other)
      await attachBarRef.value?.reload()
      void loadStorageUsage()
    }
  } catch (err) {
    reportError(err, t('workspace.errors.uploadImageFailed'))
  }
}

// 判断事件目标是否为普通表单文本输入控件
function isPlainInputTarget(target: EventTarget | null) {
  const el = target as HTMLElement | null
  return !!el && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA')
}

// 全局键盘快捷键分发（Esc/⌘K/⌘S/⌘⇧M/⌘B/⌘I）
function onKey(event: KeyboardEvent) {
  // 按 Escape 时兜底收起导出菜单
  if (event.key === 'Escape') {
    exportMenuOpen.value = false
  }
  const meta = event.ctrlKey || event.metaKey
  // Ctrl/Cmd+K 切换命令面板开关
  if (meta && event.key.toLowerCase() === 'k') {
    event.preventDefault()
    paletteOpen.value = !paletteOpen.value
    return
  }
  // Ctrl/Cmd+S 保存当前文档草稿
  if (meta && event.key.toLowerCase() === 's') {
    event.preventDefault()
    void saveDraft()
    return
  }
  // Ctrl/Cmd+Shift+M 切换编辑器分栏/编辑/预览模式
  if (meta && event.shiftKey && event.key.toLowerCase() === 'm') {
    event.preventDefault()
    editorRef.value?.toggleMode()
    return
  }
  // 普通输入控件内不拦截加粗/斜体快捷键
  if (isPlainInputTarget(event.target)) return
  // Ctrl/Cmd+B 包裹加粗标记
  if (meta && event.key.toLowerCase() === 'b') {
    event.preventDefault()
    editorRef.value?.wrap('**')
  }
  // Ctrl/Cmd+I 包裹斜体标记
  if (meta && event.key.toLowerCase() === 'i') {
    event.preventDefault()
    editorRef.value?.wrap('*')
  }
}

// 收集当前正文编辑/预览区内的一至三级标题元素，兼容块级 Tiptap（无 id）与分屏预览（有 id）
function collectArticleHeadings() {
  const container = mainRef.value
  if (!container) return []
  const root =
    container.querySelector('.doc-article .ProseMirror') ??
    container.querySelector('.doc-article .preview-pane .markdown-body') ??
    container.querySelector('.doc-article .markdown-body')
  if (!root) return []
  const counts: Record<string, number> = {}
  const elements = Array.from(root.querySelectorAll('h1, h2, h3')) as HTMLElement[]
  return elements.map((el) => {
    const id = el.id || slugify((el.textContent || '').trim())
    const occurrence = counts[id] ?? 0
    counts[id] = occurrence + 1
    const key = occurrence === 0 ? id : `${id}--${occurrence}`
    return { el, id, occurrence, key }
  })
}

// 监听主编辑区滚动位置，联动高亮右侧大纲当前所在标题
function onMainScroll() {
  const container = mainRef.value
  if (!container) return
  const headings = collectArticleHeadings()
  if (!headings.length) return
  // 以容器顶部下移 96px 作为阅读锚点阈值
  const containerTop = container.getBoundingClientRect().top + 96
  let matched = headings[0].key
  // 顺序查找最后一个滚过阈值的标题
  for (const h of headings) {
    if (h.el.getBoundingClientRect().top <= containerTop) matched = h.key
    else break
  }
  activeHeadingId.value = matched
}

// 当前高亮标题变化时，让右侧大纲自身滚动使高亮项保持可见（仅滚动大纲容器，不影响正文）
watch(activeHeadingId, async () => {
  await nextTick()
  const toc = tocRef.value
  if (!toc || toc.scrollHeight <= toc.clientHeight) return
  const link = toc.querySelector('a.active') as HTMLElement | null
  if (!link) return
  const tocRect = toc.getBoundingClientRect()
  const linkRect = link.getBoundingClientRect()
  // 高亮项已完整处于可见区内则不滚动
  if (linkRect.top >= tocRect.top && linkRect.bottom <= tocRect.bottom) return
  // 将高亮项滚动到大纲可见区中部
  const offset = linkRect.top - tocRect.top - (toc.clientHeight - link.offsetHeight) / 2
  // 使用瞬时滚动，避免与正文平滑滚动并发导致 Chrome 中断跳转
  toc.scrollTop = toc.scrollTop + offset
})

// 点击右侧大纲项后平滑滚动至对应标题位置（兼容 Tiptap / 分屏预览 / 纯源码模式）
function jumpToHeading(item: { id: string; key: string; occurrence: number }) {
  activeHeadingId.value = item.key
  const headings = collectArticleHeadings()
  const matched = headings.find((h) => h.key === item.key) ?? headings.find((h) => h.id === item.id)
  if (matched) {
    matched.el.scrollIntoView({ behavior: 'smooth', block: 'start' })
    return
  }
  editorRef.value?.scrollToHeading(item.id, item.occurrence)
}

// 切换明暗主题模式并在已登录时同步到服务端偏好
async function toggleMode() {
  theme.mode = theme.resolvedMode === 'dark' ? 'light' : 'dark'
  if (auth.isAuthenticated) {
    try {
      await theme.syncToServer()
    } catch (err) {
      reportError(err, t('workspace.errors.syncThemeFailed'))
    }
  }
}

// 退出登录并跳转回登录页
async function logout() {
  try {
    await auth.logout()
    await router.push('/login')
  } catch (err) {
    reportError(err, t('workspace.errors.logoutFailed'))
  }
}

// 切换主题配色预设并在已登录时同步到服务端偏好
async function changePreset(preset: ThemePreset) {
  theme.setPreset(preset)
  if (auth.isAuthenticated) {
    try {
      await theme.syncToServer()
    } catch (err) {
      reportError(err, t('workspace.errors.syncPresetFailed'))
    }
  }
}
</script>

<template>
  <!-- 工作台全屏三栏外壳，全局监听图片粘贴 -->
  <div class="shell" @paste="onPaste">
    <!-- 顶部主导航栏：移动端菜单、品牌标识、全局搜索触发器、快捷工具、AI 中心与用户操作 -->
    <header class="topbar">
      <!-- 移动端左侧目录抽屉开关按钮 -->
      <button type="button" class="icon-ghost mobile-menu" :title="t('workspace.topbar.toggleSidebar')" :aria-label="t('workspace.topbar.toggleSidebar')" @click="toggleMobileSidebar">
        <X v-if="mobileSidebarOpen" :size="16" />
        <Menu v-else :size="16" />
      </button>
      <!-- 品牌图标与产品名称 -->
      <div class="brand">
        <img class="brand-mark" src="/synapwiki-icon.png" alt="SynapWiki" width="26" height="26" />
        <strong class="logo">SynapWiki</strong>
      </div>
      <!-- 全局命令面板搜索触发按钮 -->
      <button type="button" class="search" @click="paletteOpen = true">
        <Search :size="15" class="search-icon" />
        <span class="search-placeholder">{{ t('workspace.topbar.searchPlaceholder') }}</span>
        <kbd class="kbd">⌘K</kbd>
      </button>
      <!-- 右侧操作按钮组 -->
      <div class="top-actions">
        <!-- 桌面端高频工具图标组：收集箱、代码片段、数据库、问答请求 -->
        <div class="nav-group desktop-nav-item" role="navigation" :aria-label="t('workspace.topbar.quickToolsAria')">
          <!-- 打开收集箱弹窗 -->
          <button type="button" class="icon-ghost" :title="t('workspace.topbar.inboxTitle')" @click="inboxOpen = true">
            <Inbox :size="15" />
          </button>
          <!-- 跳转代码片段页面 -->
          <RouterLink to="/app/snippets" class="icon-ghost" :title="t('workspace.topbar.snippetsTitle')">
            <Terminal :size="15" />
          </RouterLink>
          <!-- 跳转结构化数据库页面 -->
          <RouterLink to="/app/database" class="icon-ghost" :title="t('workspace.topbar.databaseTitle')">
            <Table2 :size="15" />
          </RouterLink>
          <!-- 跳转知识需求/提问页面 -->
          <RouterLink to="/app/requests" class="icon-ghost" :title="t('workspace.topbar.requestsTitle')">
            <FileQuestion :size="15" />
          </RouterLink>
        </div>
        <!-- 桌面端 AI 中心下拉菜单触发器（含模型状态指示点） -->
        <div class="ai-menu-wrap desktop-nav-item">
          <button
            ref="aiMenuBtnRef"
            type="button"
            class="ai-menu-btn"
            :class="[modelBadge.cls, { active: aiMenuOpen }]"
            :aria-expanded="aiMenuOpen"
            aria-haspopup="menu"
            :title="t('workspace.topbar.aiMenuTitle', { status: modelBadge.label })"
            @click.stop="toggleAiMenu"
          >
            <Sparkles :size="14" class="ai-menu-icon" />
            <span class="ai-menu-label">{{ t('workspace.topbar.aiCenter') }}</span>
            <span class="status-dot" />
            <ChevronDown :size="12" class="user-chevron" />
          </button>
        </div>
        <!-- 移动端 AI 问答抽屉快捷按钮 -->
        <button type="button" class="icon-ghost mobile-qa-btn" :class="{ active: mobileQaOpen }" :title="t('workspace.topbar.mobileQa')" :aria-label="t('workspace.topbar.mobileQa')" @click="toggleMobileQa">
          <Bot :size="15" />
        </button>
        <!-- 界面语言切换控件 -->
        <LocaleToggle />
        <!-- 明暗主题模式切换按钮 -->
        <button type="button" class="icon-ghost" :title="t('common.theme.toggleMode')" :aria-label="t('common.theme.toggleMode')" @click="toggleMode">
          <Sun v-if="theme.resolvedMode === 'dark'" :size="15" />
          <Moon v-else :size="15" />
        </button>
        <!-- 桌面端系统设置入口 -->
        <RouterLink to="/app/settings" class="icon-ghost desktop-nav-item" :title="t('workspace.topbar.settingsTitle')">
          <Settings :size="15" />
        </RouterLink>
        <!-- 桌面端用户头像与主题/账号下拉菜单触发器 -->
        <div class="user-menu-wrap desktop-nav-item">
          <button
            ref="userMenuBtnRef"
            type="button"
            class="user-menu-btn"
            :class="{ active: userMenuOpen }"
            :aria-expanded="userMenuOpen"
            aria-haspopup="menu"
            :title="auth.user?.display_name || t('workspace.topbar.accountAndTheme')"
            @click.stop="toggleUserMenu"
          >
            <!-- 用户头像图片或首字母占位 -->
            <span class="app-avatar">
              <img v-if="hasAvatar" class="app-avatar-img" :src="auth.user!.avatar_url!" :alt="auth.user?.display_name || auth.user?.username || t('workspace.topbar.avatarAlt')" @error="avatarFailed = true" />
              <template v-else>{{ userInitial }}</template>
            </span>
            <span class="user-name">{{ auth.user?.display_name }}</span>
            <ChevronDown :size="13" class="user-chevron" />
          </button>
        </div>
        <!-- 移动端更多操作菜单触发器 -->
        <div class="mobile-more-wrap">
          <button ref="mobileMoreBtnRef" type="button" class="icon-ghost" :title="t('workspace.topbar.moreMenu')" :aria-label="t('workspace.topbar.moreMenu')" @click.stop="toggleMobileMore">
            <MoreVertical :size="16" />
          </button>
        </div>
      </div>
    </header>

    <!-- 二级面包屑与当前文档/空间操作工具栏 -->
    <div class="crumb">
      <!-- 左侧路径面包屑：空间名与当前文档标题/视图名称 -->
      <div class="crumb-path">
        <span class="muted crumb-space">{{ currentName }}</span>
        <span class="crumb-sep">›</span>
        <strong class="crumb-current">{{ view === 'roadmap' ? t('workspace.views.roadmapShort') : (current?.title ? displayNodeTitle(current.title) : t('workspace.crumb.workbench')) }}</strong>
      </div>
      <!-- 右侧文档操作按钮组（横向可滚动防止小屏换行拥挤） -->
      <div class="crumb-actions">
        <!-- 文档保存状态标签 -->
        <span v-if="hasActiveDoc" class="save-pill">{{ saveStateLabel }}</span>
        <!-- 打开模板库弹窗按钮 -->
        <button v-if="spaces.currentId" type="button" class="ghost-btn" @click="templatesOpen = true">
          <FileCode2 :size="13" />
          {{ t('workspace.crumb.templates') }}
        </button>
        <!-- 打开历史版本弹窗按钮 -->
        <button v-if="hasActiveDoc" type="button" class="ghost-btn" @click="revisionsOpen = true">
          <History :size="13" />
          {{ t('workspace.crumb.revisions') }}
        </button>
        <!-- 导入导出组分隔线 -->
        <span v-if="spaces.currentId" class="crumb-divider" aria-hidden="true" />
        <!-- 打开 Markdown/文件导入弹窗 -->
        <button v-if="spaces.currentId" type="button" class="ghost-btn" @click="importOpen = true">
          <Upload :size="13" />
          {{ t('common.actions.import') }}
        </button>
        <!-- 导出下拉菜单触发按钮容器 -->
        <div v-if="spaces.currentId" class="export-wrap">
          <button ref="exportBtnRef" type="button" class="ghost-btn" @click.stop="toggleExportMenu">
            <Download :size="13" />
            {{ t('common.actions.export') }}
          </button>
        </div>
        <!-- 协作与分享组分隔线 -->
        <span v-if="spaces.currentId" class="crumb-divider" aria-hidden="true" />
        <!-- 个人空间文档同步到可写团队空间按钮 -->
        <button
          v-if="hasActiveDoc && spaces.current?.space_type === 'personal' && spaces.hasWritableTeam"
          type="button"
          class="ghost-btn"
          :title="t('workspace.crumb.syncToTeamTitle')"
          @click="openDocTeamSync"
        >
          <Users :size="13" />
          {{ t('workspace.crumb.syncToTeam') }}
        </button>
        <!-- 文档分享按钮或空间公开/分享按钮 -->
        <button v-if="hasActiveDoc" type="button" class="ghost-btn" @click="openShare('document')">
          <Share2 :size="13" />
          {{ t('workspace.crumb.share') }}
        </button>
        <button v-else-if="spaces.currentId" type="button" class="ghost-btn" @click="openShare('space')">
          <Share2 :size="13" />
          {{ t('workspace.crumb.publicOrShare') }}
        </button>
        <!-- 切换右侧文档大纲显隐按钮 -->
        <button
          v-if="hasActiveDoc"
          type="button"
          class="ghost-btn"
          :class="{ active: tocOpen }"
          :aria-pressed="tocOpen"
          @click="tocOpen = !tocOpen"
        >
          <ListTree :size="13" />
          {{ t('workspace.crumb.outline') }}
        </button>
        <!-- 管理员用户与邀请管理快捷入口 -->
        <RouterLink v-if="auth.isAdmin" to="/app/settings?section=users" class="ghost-btn">
          <UserCog :size="13" />
          {{ t('workspace.crumb.usersAndInvites') }}
        </RouterLink>
        <!-- 保存发布组分隔线 -->
        <span v-if="hasActiveDoc" class="crumb-divider" aria-hidden="true" />
        <!-- 手动保存草稿按钮 -->
        <button v-if="hasActiveDoc" type="button" class="ghost-btn" @click="saveDraft">{{ t('common.actions.save') }}</button>
        <!-- 发布文档主操作按钮 -->
        <button v-if="hasActiveDoc" type="button" class="btn-primary-sm" @click="publishDoc()">{{ t('workspace.crumb.publish') }}</button>
      </div>
    </div>

    <!-- 主体三栏布局：左侧目录栏、中间主工作区、右侧 AI 问答栏 -->
    <div class="body" :class="{ 'qa-collapsed': !qaOpen }">
      <!-- 移动端抽屉遮罩层 -->
      <div v-if="mobileSidebarOpen || mobileQaOpen" class="mobile-backdrop" @click="closeMobileDrawers" />
      <!-- 左侧知识空间切换、视图导航与文档树侧栏 -->
      <aside class="sidebar" :class="{ 'mobile-open': mobileSidebarOpen }">
        <!-- 移动端抽屉顶部标题与关闭按钮 -->
        <div class="sidebar-mobile-head">
          <div class="brand">
            <img class="brand-mark" src="/synapwiki-icon.png" alt="SynapWiki" width="22" height="22" />
            <strong>{{ t('workspace.sidebar.knowledgeDir') }}</strong>
          </div>
          <button type="button" class="icon-ghost" :aria-label="t('workspace.sidebar.closeDir')" @click="mobileSidebarOpen = false">
            <X :size="16" />
          </button>
        </div>
        <!-- 侧栏主滚动区域 -->
        <div class="sidebar-scroll">
          <!-- 知识空间选择器与空间管理快捷入口 -->
          <div class="space-picker-row">
            <div class="space-picker-wrap">
              <select
                class="space-picker"
                :value="spaces.currentId"
                :aria-label="t('workspace.space.switchAria')"
                @change="spaces.select(($event.target as HTMLSelectElement).value)"
              >
                <optgroup v-if="spaces.personal.length" :label="t('workspace.space.personalGroup')">
                  <option v-for="item in spaces.personal" :key="item.id" :value="item.id">{{ t('workspace.space.personalSuffix', { name: displaySpaceName(item) }) }}</option>
                </optgroup>
                <optgroup v-if="spaces.team.length" :label="t('workspace.space.teamGroup')">
                  <option v-for="item in spaces.team" :key="item.id" :value="item.id">{{ t('workspace.space.teamSuffix', { name: displaySpaceName(item) }) }}</option>
                </optgroup>
              </select>
              <ChevronDown :size="14" class="space-picker-caret" aria-hidden="true" />
            </div>
            <!-- 跳转团队与空间设置按钮 -->
            <RouterLink
              to="/app/settings?section=teams"
              class="space-manage-btn"
              :title="t('workspace.space.manageTitle')"
              :aria-label="t('workspace.space.manageTitle')"
            >
              <Users :size="15" />
            </RouterLink>
          </div>
          <!-- 知识视图分类导航（RFC/技术文档/FAQ/博客/路线图） -->
          <p class="section-label">{{ t('workspace.sidebar.knowledgeViews') }}</p>
          <button
            v-for="item in views"
            :key="item.id"
            type="button"
            class="view"
            :class="{ active: view === item.id }"
            @click="view = item.id"
          >
            <component :is="item.icon" :size="14" class="view-icon" />
            <span class="view-label">{{ item.label }}</span>
          </button>
          <!-- 文档目录树标题与迷你工具按钮（回收站/新建文件夹/新建文档） -->
          <div class="tree-header">
            <p class="section-label">{{ t('workspace.sidebar.docTree') }}</p>
            <div class="tree-mini-actions">
              <button type="button" class="icon-mini" :title="t('workspace.sidebar.trash')" :aria-label="t('workspace.sidebar.trash')" @click="trashOpen = true"><Trash2 :size="13" /></button>
              <button type="button" class="icon-mini" :title="t('workspace.sidebar.newMindmap')" @click="createNode({ is_folder: false, doc_type: 'mindmap' })"><Network :size="13" /></button>
              <button type="button" class="icon-mini" :title="t('workspace.sidebar.newFlowchart')" @click="createNode({ is_folder: false, doc_type: 'flowchart' })"><Workflow :size="13" /></button>
              <button type="button" class="icon-mini" :title="t('workspace.sidebar.newFolder')" @click="createNode({ is_folder: true })"><FolderPlus :size="13" /></button>
              <button type="button" class="icon-mini" :title="t('workspace.sidebar.newDoc')" @click="createNode({ is_folder: false })"><Plus :size="13" /></button>
            </div>
          </div>
          <!-- 图表视图专属显眼双按钮：直接新建脑图 / 新建流程图 -->
          <div v-if="view === 'diagram'" class="diagram-quick-create">
            <button type="button" class="dqc-btn" :disabled="!spaces.currentId" @click="createNode({ is_folder: false, doc_type: 'mindmap' })">
              <Network :size="14" />
              <span>{{ t('workspace.sidebar.newMindmap') }}</span>
            </button>
            <button type="button" class="dqc-btn" :disabled="!spaces.currentId" @click="createNode({ is_folder: false, doc_type: 'flowchart' })">
              <Workflow :size="14" />
              <span>{{ t('workspace.sidebar.newFlowchart') }}</span>
            </button>
          </div>
          <!-- 递归文档目录树组件 -->
          <DocTree
            :nodes="displayNodes"
            :current-id="current?.id"
            @select="openDoc"
            @create="createNode"
            @rename="renameNode"
            @remove="removeNode"
            @move="moveNode"
          />
        </div>
        <!-- 侧栏底部状态摘要区：文档计数、存储配额进度条、最近备份与版本号 -->
        <div class="sidebar-foot">
          <!-- 当前视图文档数 -->
          <div class="sf-row"><span>{{ t('workspace.sidebar.currentViewDocs') }}</span><strong>{{ t('common.units.docs', { count: spaceDocCount }) }}</strong></div>
          <!-- 附件存储占用进度条 -->
          <div v-if="storageUsage" class="sf-storage">
            <div class="sf-row">
              <span>{{ t('workspace.sidebar.storageUsage') }}</span>
              <strong>{{ formatStorageBytes(storageUsage.used_bytes) }} / {{ formatStorageBytes(storageUsage.quota_bytes) }}</strong>
            </div>
            <div class="sf-track"><div class="sf-fill" :style="{ width: `${storagePct}%` }" /></div>
          </div>
          <!-- 管理员可见的最近备份状态链接 -->
          <div v-if="auth.isAdmin" class="sf-row">
            <span>{{ t('workspace.sidebar.latestBackup') }}</span>
            <RouterLink class="sf-link" to="/app/settings">
              {{ latestBackup ? `${latestBackup.status === 'ready' ? t('workspace.sidebar.backupReady') : latestBackup.status} · ${formatDate(latestBackup.created_at)}` : t('common.actions.none') }}
            </RouterLink>
          </div>
          <!-- 应用版本号展示 -->
          <div v-if="auth.appVersionLabel" class="sf-row">
            <span>{{ t('workspace.sidebar.version') }}</span>
            <span class="sf-version">{{ auth.appVersionLabel }}</span>
          </div>
        </div>
      </aside>

      <!-- 中间主内容区：错误提示、路线图面板、文档编辑区或空态欢迎页 -->
      <main ref="mainRef" class="main" @scroll="onMainScroll">
        <!-- 操作错误提示横幅（错态） -->
        <p v-if="actionError" class="action-error">{{ actionError }}</p>
        <!-- 条件分支：路线图视图 / 单篇文档编辑态 / 空态欢迎卡片 -->
        <RoadmapPanel
          v-if="view === 'roadmap' && spaces.currentId"
          :space-id="spaces.currentId"
          @open-doc="openDoc"
        />
        <div v-else-if="current && !current.is_folder" class="ws-doc-scroll" :class="{ 'no-toc': !showToc }">
          <!-- 文档编辑卡片 -->
          <article class="doc-article">
            <!-- 文档标题内联输入框（失焦自动触发保存） -->
            <input
              v-model="current.title"
              class="doc-title-input"
              :placeholder="t('workspace.doc.titlePlaceholder')"
              @blur="saveDraft"
            />
            <!-- 文档元数据徽章行：发布状态、AI 索引状态、所有者、可见性、语言版本、在线协作者及标签 -->
            <div class="meta">
              <span class="badge badge-ok">{{ current.status }}</span>
              <span class="badge" :class="indexStatusMap[current.index_status]?.cls || 'badge-muted'" :title="current.index_error || ''">
                AI: {{ indexStatusMap[current.index_status]?.label || current.index_status }}
              </span>
              <span class="muted-meta">Owner {{ current.owner_id.slice(0, 8) }}</span>
              <span class="muted-meta">{{ current.visibility || t('workspace.doc.inheritSpace') }}</span>
              <span class="muted-meta">{{ current.locale || 'zh-CN' }} · v{{ current.edit_version || 1 }}</span>
              <span v-if="activeEditors.length" class="badge badge-warn" :title="activeEditors.map((e) => e.name).join(t('workspace.doc.listSep'))">
                {{ t('workspace.doc.onlineEditing', { names: activeEditors.map((e) => e.name).join(t('workspace.doc.listSep')) }) }}
              </span>
              <span v-for="tag in current.tags || []" :key="tag" class="tag">#{{ tag }}</span>
            </div>
            <!-- 文档治理操作按钮栏：重建索引、AI 排除切换、敏感扫描、复审周期、翻译、废弃与删除 -->
            <div class="meta-ops">
              <!-- 索引失败或待处理且未被排除时展示重试索引按钮 -->
              <button
                v-if="!current.exclude_from_ai && (current.index_status === 'failed' || current.index_status === 'pending')"
                type="button"
                class="meta-btn"
                @click="reindexDoc"
              >
                <RefreshCw :size="12" />
                {{ t('workspace.doc.retryIndex') }}
              </button>
              <!-- 切换是否参与 AI 索引 -->
              <button type="button" class="meta-btn" @click="toggleExcludeAI">
                {{ current.exclude_from_ai ? t('workspace.doc.restoreAi') : t('workspace.doc.excludeAi') }}
              </button>
              <!-- 手动触发敏感信息扫描 -->
              <button type="button" class="meta-btn" @click="runSecretScan">
                <ShieldAlert :size="12" />
                {{ t('workspace.doc.secretScan') }}
              </button>
              <!-- 设置或更新复审周期 -->
              <button type="button" class="meta-btn" @click="setReviewCycle">
                {{ current.review_cycle_days ? t('workspace.doc.reviewCycleDays', { days: current.review_cycle_days }) : t('workspace.doc.setReviewCycle') }}
              </button>
              <!-- 创建新语言译文副本 -->
              <button type="button" class="meta-btn" @click="createTranslation">{{ t('workspace.doc.createTranslation') }}</button>
              <!-- 存在多语言版本时展示切换下拉框 -->
              <select
                v-if="translations.length > 1"
                class="meta-btn"
                :aria-label="t('workspace.doc.switchLocaleAria')"
                :value="current.id"
                @change="openDoc(($event.target as HTMLSelectElement).value)"
              >
                <option v-for="tr in translations" :key="tr.id" :value="tr.id">{{ tr.locale }} · {{ tr.title }}</option>
              </select>
              <!-- 废弃文档按钮 -->
              <button v-if="current.status !== 'deprecated'" type="button" class="meta-btn" @click="deprecateDoc">
                {{ t('workspace.doc.deprecate') }}
              </button>
              <!-- 删除文档按钮 -->
              <button type="button" class="meta-btn danger" @click="removeNode(current.id)">
                <Trash2 :size="12" />
                {{ t('common.actions.delete') }}
              </button>
            </div>
            <!-- 过期或已废弃文档提醒横幅与一键复核按钮 -->
            <div v-if="current.stale || current.status === 'deprecated'" class="freshness-banner">
              <span v-if="current.status === 'deprecated'">{{ t('workspace.doc.deprecatedBanner') }}</span>
              <span v-else>{{ t('workspace.doc.staleBanner', { date: current.next_review_at ? formatDate(current.next_review_at) : '' }) }}</span>
              <button type="button" class="meta-btn" @click="verifyFreshness">{{ t('workspace.doc.verifyFreshness') }}</button>
            </div>
            <!-- 可折叠的 Frontmatter 元数据键值对预览 -->
            <details v-if="fmEntries.length" class="fm-preview">
              <summary>{{ t('workspace.doc.frontmatterSummary', { count: fmEntries.length }) }}</summary>
              <dl class="fm-grid">
                <template v-for="[k, v] in fmEntries" :key="k">
                  <dt>{{ k }}</dt>
                  <dd>{{ v }}</dd>
                </template>
              </dl>
            </details>
            <!-- AI 向量索引错误详情提示 -->
            <p v-if="current.index_error" class="index-error">{{ t('workspace.doc.indexHint', { error: current.index_error }) }}</p>
            <!-- 独立脑图 / 独立流程图 / Markdown 编辑器按 doc_type 自动分流 -->
            <MindmapEditor
              v-if="current.doc_type === 'mindmap'"
              v-model="draft"
              preserve-frontmatter
              height="calc(100vh - 240px)"
            />
            <FlowchartEditor
              v-else-if="current.doc_type === 'flowchart'"
              v-model="draft"
              preserve-frontmatter
              height="calc(100vh - 240px)"
            />
            <DocEditor v-else ref="editorRef" v-model="draft" :doc-id="current.id" :space-id="current.space_id" @wikilink="openWikiLink" @attachments-changed="onAttachmentsChanged" />
            <DocAttachmentBar
              v-if="!current.is_folder"
              ref="attachBarRef"
              :doc-id="current.id"
              :space-id="current.space_id"
              :can-write="spaces.current?.can_write !== false"
              @insert="insertAttachmentMarkdown"
              @changed="onAttachmentsChanged"
            />
            <!-- 文档底部协作、评论与反向链接区块 -->
            <DocCollabSection :doc-id="current.id" @open-doc="openDoc" />
          </article>
          <!-- 右侧吸顶文档大纲目录 -->
          <aside v-if="showToc" ref="tocRef" class="doc-toc">
            <div class="doc-toc-title">{{ t('workspace.doc.tocTitle') }}</div>
            <a
              v-for="item in toc"
              :key="item.key"
              :href="`#${item.id}`"
              :class="{ active: activeHeadingId === item.key, sub: item.level > 2 }"
              @click.prevent="jumpToHeading(item)"
            >
              {{ item.text }}
            </a>
          </aside>
        </div>
        <div v-else class="empty-workspace">
          <!-- 空态欢迎卡片：未选中具体文档时提供快捷起步入口与快捷键提示 -->
          <div class="welcome-card">
            <div class="welcome-badge">
              <img src="/synapwiki-icon.png" alt="SynapWiki" width="28" height="28" />
            </div>
            <span class="welcome-eyebrow">{{ currentName }} · {{ currentViewMeta.short }}</span>
            <h2>{{ t('workspace.welcome.title') }}</h2>
            <p class="welcome-desc">{{ t('workspace.welcome.desc') }}</p>
            <!-- 快捷起步卡片按钮：图表视图显示新建脑图与新建流程图，其余视图显示新建文档 -->
            <div class="welcome-actions">
              <template v-if="view === 'diagram'">
                <button
                  type="button"
                  class="wa-card primary"
                  :disabled="!spaces.currentId"
                  @click="createNode({ is_folder: false, doc_type: 'mindmap' })"
                >
                  <span class="wa-icon"><Network :size="17" /></span>
                  <span class="wa-text">
                    <strong>{{ t('workspace.sidebar.newMindmap') }}</strong>
                    <small>{{ t('workspace.diagram.mindmapBadge') }}</small>
                  </span>
                </button>
                <button
                  type="button"
                  class="wa-card primary"
                  :disabled="!spaces.currentId"
                  @click="createNode({ is_folder: false, doc_type: 'flowchart' })"
                >
                  <span class="wa-icon"><Workflow :size="17" /></span>
                  <span class="wa-text">
                    <strong>{{ t('workspace.sidebar.newFlowchart') }}</strong>
                    <small>{{ t('workspace.diagram.flowchartBadge') }}</small>
                  </span>
                </button>
              </template>
              <button
                v-else
                type="button"
                class="wa-card primary"
                :disabled="!spaces.currentId"
                @click="createNode({ is_folder: false })"
              >
                <span class="wa-icon"><FilePlus2 :size="17" /></span>
                <span class="wa-text">
                  <strong>{{ t('workspace.welcome.newDoc') }}</strong>
                  <small>{{ t('workspace.welcome.newDocDesc', { view: currentViewMeta.short }) }}</small>
                </span>
              </button>
              <button
                type="button"
                class="wa-card"
                :disabled="!spaces.currentId"
                @click="templatesOpen = true"
              >
                <span class="wa-icon"><FileCode2 :size="17" /></span>
                <span class="wa-text">
                  <strong>{{ t('workspace.welcome.fromTemplate') }}</strong>
                  <small>{{ t('workspace.welcome.fromTemplateDesc') }}</small>
                </span>
              </button>
              <button
                type="button"
                class="wa-card"
                :disabled="!spaces.currentId"
                @click="importOpen = true"
              >
                <span class="wa-icon"><Upload :size="17" /></span>
                <span class="wa-text">
                  <strong>{{ t('workspace.welcome.importMd') }}</strong>
                  <small>{{ t('workspace.welcome.importMdDesc') }}</small>
                </span>
              </button>
              <button type="button" class="wa-card" @click="paletteOpen = true">
                <span class="wa-icon"><Search :size="17" /></span>
                <span class="wa-text">
                  <strong>{{ t('workspace.welcome.hybridSearch') }}</strong>
                  <small>{{ t('workspace.welcome.hybridSearchDesc') }}</small>
                </span>
                <kbd class="kbd">⌘K</kbd>
              </button>
            </div>
            <!-- 常用快捷键与双链语法提示条 -->
            <div class="welcome-hints">
              <span><kbd class="kbd">⌘K</kbd> {{ t('workspace.welcome.hintSearch') }}</span>
              <span><kbd class="kbd">⌘S</kbd> {{ t('workspace.welcome.hintSave') }}</span>
              <span><kbd class="kbd">⌘⇧M</kbd> {{ t('workspace.welcome.hintSplit') }}</span>
              <span><kbd class="kbd">[[...]]</kbd> {{ t('workspace.welcome.hintWikilink') }}</span>
            </div>
          </div>
        </div>
      </main>

      <!-- 右侧 AI 问答抽屉面板或收起后的窄条展开按钮 -->
      <aside v-if="qaOpen || mobileQaOpen" class="qa" :class="{ 'mobile-open': mobileQaOpen }">
        <QAPanel
          compact
          :current-space-id="spaces.currentId"
          :current-doc-id="current && !current.is_folder ? current.id : undefined"
          :current-view="view"
          :initial-question="pendingQuestion"
          @open-doc="openDoc"
          @saved-note="onSavedNote"
          @consumed-question="pendingQuestion = ''"
          @collapse="onQaCollapse"
          @export-doc="toggleExportMenu"
        />
      </aside>
      <button v-else type="button" class="qa-toggle" :title="t('workspace.doc.expandQaTitle')" @click="qaOpen = true">
        <Bot :size="15" />
      </button>
    </div>

    <!-- 传送到 body 的导出格式下拉菜单 -->
    <Teleport to="body">
      <div v-if="exportMenuOpen" class="export-menu" :style="exportMenuStyle" role="menu" @click.stop>
        <!-- 单篇文档导出选项（仅活跃文档可见） -->
        <template v-if="hasActiveDoc">
          <button type="button" role="menuitem" @click="exportDoc('md')">{{ t('workspace.exportMenu.md') }}</button>
          <button type="button" role="menuitem" @click="exportDoc('md', true)">{{ t('workspace.exportMenu.mdBundle') }}</button>
          <button type="button" role="menuitem" @click="exportDoc('docx')">{{ t('workspace.exportMenu.docx') }}</button>
          <button type="button" role="menuitem" @click="exportDoc('html')">{{ t('workspace.exportMenu.html') }}</button>
          <button type="button" role="menuitem" @click="exportDoc('pdf')">{{ t('workspace.exportMenu.pdf') }}</button>
          <button type="button" role="menuitem" @click="printDoc">{{ t('workspace.exportMenu.print') }}</button>
          <div class="export-divider" />
        </template>
        <!-- 整空间 zip 导出按钮 -->
        <button type="button" role="menuitem" @click="exportSpace">{{ t('workspace.exportMenu.spaceZip') }}</button>
      </div>
    </Teleport>

    <!-- 传送到 body 的 AI 中心下拉菜单 -->
    <Teleport to="body">
      <div v-if="aiMenuOpen" class="ai-menu" :style="aiMenuStyle" role="menu" @click.stop>
        <!-- AI 菜单头部：标题与当前模型配置状态胶囊 -->
        <div class="ai-menu-head">
          <div class="ai-menu-title">
            <Sparkles :size="14" />
            <strong>{{ t('workspace.topbar.aiCenter') }}</strong>
          </div>
          <span class="ai-status-pill" :class="modelBadge.cls">
            <span class="status-dot" />
            {{ modelBadge.label }}
          </span>
        </div>
        <div class="export-divider" />
        <!-- 问答与检索分组 -->
        <div class="um-section-title">{{ t('workspace.aiMenu.sectionChat') }}</div>
        <RouterLink to="/app/qa" role="menuitem" class="ai-menu-item" @click="aiMenuOpen = false">
          <span class="ai-item-icon"><Bot :size="15" /></span>
          <span class="ai-item-text">
            <strong>{{ t('workspace.aiMenu.qaTitle') }}</strong>
            <small>{{ t('workspace.aiMenu.qaDesc') }}</small>
          </span>
        </RouterLink>
        <RouterLink to="/app/qa?tab=inspector" role="menuitem" class="ai-menu-item" @click="aiMenuOpen = false">
          <span class="ai-item-icon"><SearchCheck :size="15" /></span>
          <span class="ai-item-text">
            <strong>{{ t('workspace.aiMenu.inspectorTitle') }}</strong>
            <small>{{ t('workspace.aiMenu.inspectorDesc') }}</small>
          </span>
        </RouterLink>
        <button type="button" role="menuitem" class="ai-menu-item" @click="toggleQaDrawerFromMenu">
          <span class="ai-item-icon"><PanelRightClose :size="15" /></span>
          <span class="ai-item-text">
            <strong>{{ qaOpen ? t('workspace.aiMenu.collapseRightQa') : t('workspace.aiMenu.expandRightQa') }}</strong>
            <small>{{ t('workspace.aiMenu.rightQaDesc') }}</small>
          </span>
        </button>
        <div class="export-divider" />
        <!-- 模型与集成配置分组 -->
        <div class="um-section-title">{{ t('workspace.aiMenu.sectionConfig') }}</div>
        <RouterLink to="/app/settings?section=models" role="menuitem" class="ai-menu-item" @click="aiMenuOpen = false">
          <span class="ai-item-icon"><Cpu :size="15" /></span>
          <span class="ai-item-text">
            <strong>{{ t('workspace.aiMenu.modelsTitle') }}</strong>
            <small>{{ t('workspace.aiMenu.modelsDesc') }}</small>
          </span>
        </RouterLink>
        <RouterLink to="/app/settings?section=usage" role="menuitem" class="ai-menu-item" @click="aiMenuOpen = false">
          <span class="ai-item-icon"><Activity :size="15" /></span>
          <span class="ai-item-text">
            <strong>{{ t('workspace.aiMenu.usageTitle') }}</strong>
            <small>{{ t('workspace.aiMenu.usageDesc') }}</small>
          </span>
        </RouterLink>
        <RouterLink to="/app/settings?section=tokens" role="menuitem" class="ai-menu-item" @click="aiMenuOpen = false">
          <span class="ai-item-icon"><KeyRound :size="15" /></span>
          <span class="ai-item-text">
            <strong>{{ t('workspace.aiMenu.mcpTitle') }}</strong>
            <small>{{ t('workspace.aiMenu.mcpDesc') }}</small>
          </span>
        </RouterLink>
      </div>
    </Teleport>

    <!-- 传送到 body 的桌面端用户与主题设置下拉菜单 -->
    <Teleport to="body">
      <div v-if="userMenuOpen" class="user-menu" :style="userMenuStyle" role="menu" @click.stop>
        <!-- 当前用户头像、名称与角色信息头部 -->
        <div class="mm-user">
          <span class="app-avatar">
            <img v-if="hasAvatar" class="app-avatar-img" :src="auth.user!.avatar_url!" :alt="auth.user?.display_name || auth.user?.username || t('workspace.topbar.avatarAlt')" @error="avatarFailed = true" />
            <template v-else>{{ userInitial }}</template>
          </span>
          <div class="mm-user-meta">
            <strong>{{ auth.user?.display_name || auth.user?.username }}</strong>
            <span class="um-sub">{{ auth.isAdmin ? t('common.auth.admin') : t('common.auth.member') }}{{ auth.user?.username ? ` · @${auth.user.username}` : '' }}</span>
          </div>
        </div>
        <div class="export-divider" />
        <!-- 主题配色预设网格切换器 -->
        <div class="um-section-title">{{ t('workspace.userMenu.themePresets') }}</div>
        <div class="um-presets">
          <button
            v-for="preset in presets"
            :key="preset"
            type="button"
            class="um-preset-btn"
            :class="{ active: theme.preset === preset }"
            @click="changePreset(preset)"
          >
            <span class="um-swatch" :style="{ background: presetColors[preset] }" />
            <span>{{ presetLabels[preset] }}</span>
          </button>
        </div>
        <!-- 菜单内嵌语言切换项 -->
        <LocaleToggle variant="menu" />
        <div class="export-divider" />
        <!-- 账号设置导航链接与退出登录按钮 -->
        <RouterLink to="/app/settings?section=profile" role="menuitem" @click="userMenuOpen = false">
          <User :size="15" />
          {{ t('workspace.userMenu.profile') }}
        </RouterLink>
        <RouterLink to="/app/settings?section=teams" role="menuitem" @click="userMenuOpen = false">
          <Users :size="15" />
          {{ t('workspace.userMenu.teams') }}
        </RouterLink>
        <RouterLink v-if="auth.isAdmin" to="/app/settings?section=users" role="menuitem" @click="userMenuOpen = false">
          <UserCog :size="15" />
          {{ t('workspace.userMenu.users') }}
        </RouterLink>
        <RouterLink to="/app/settings" role="menuitem" @click="userMenuOpen = false">
          <Settings :size="15" />
          {{ t('workspace.userMenu.appearanceSettings') }}
        </RouterLink>
        <button type="button" role="menuitem" class="mm-logout" @click="userMenuOpen = false; logout()">
          <LogOut :size="15" />
          {{ t('workspace.userMenu.logout') }}
        </button>
        <!-- 应用版本号底注 -->
        <div v-if="auth.appVersionLabel" class="export-divider" />
        <div v-if="auth.appVersionLabel" class="um-version">SynapWiki {{ auth.appVersionLabel }}</div>
      </div>
    </Teleport>

    <!-- 传送到 body 的移动端聚合更多操作菜单 -->
    <Teleport to="body">
      <div v-if="mobileMoreOpen" class="mobile-more-menu" :style="mobileMoreStyle" role="menu" @click.stop>
        <!-- 移动端用户信息与模型状态 -->
        <div class="mm-user">
          <span class="app-avatar">
            <img v-if="hasAvatar" class="app-avatar-img" :src="auth.user!.avatar_url!" :alt="auth.user?.display_name || auth.user?.username || t('workspace.topbar.avatarAlt')" @error="avatarFailed = true" />
            <template v-else>{{ userInitial }}</template>
          </span>
          <div class="mm-user-meta">
            <strong>{{ auth.user?.display_name || auth.user?.username }}</strong>
            <span class="mm-model" :class="modelBadge.cls"><span class="status-dot" />{{ modelBadge.label }}</span>
          </div>
        </div>
        <div class="export-divider" />
        <!-- 移动端 AI 中心快捷入口 -->
        <div class="um-section-title">{{ t('workspace.topbar.aiCenter') }}</div>
        <RouterLink to="/app/qa" role="menuitem" @click="mobileMoreOpen = false">
          <Bot :size="15" />
          {{ t('workspace.aiMenu.qaFullscreen') }}
        </RouterLink>
        <RouterLink to="/app/qa?tab=inspector" role="menuitem" @click="mobileMoreOpen = false">
          <SearchCheck :size="15" />
          {{ t('workspace.aiMenu.inspectorTitle') }}
        </RouterLink>
        <RouterLink to="/app/settings?section=models" role="menuitem" @click="mobileMoreOpen = false">
          <Cpu :size="15" />
          {{ t('workspace.aiMenu.modelsTitle') }}
        </RouterLink>
        <RouterLink to="/app/settings?section=usage" role="menuitem" @click="mobileMoreOpen = false">
          <Activity :size="15" />
          {{ t('workspace.aiMenu.usageTitle') }}
        </RouterLink>
        <RouterLink to="/app/settings?section=tokens" role="menuitem" @click="mobileMoreOpen = false">
          <KeyRound :size="15" />
          {{ t('workspace.aiMenu.mcpTitle') }}
        </RouterLink>
        <div class="export-divider" />
        <!-- 移动端工具与设置导航项 -->
        <button type="button" role="menuitem" @click="openMobileAction(() => { inboxOpen = true })">
          <Inbox :size="15" />
          {{ t('workspace.userMenu.inbox') }}
        </button>
        <RouterLink to="/app/snippets" role="menuitem" @click="mobileMoreOpen = false">
          <Terminal :size="15" />
          {{ t('workspace.userMenu.snippets') }}
        </RouterLink>
        <RouterLink to="/app/database" role="menuitem" @click="mobileMoreOpen = false">
          <Table2 :size="15" />
          {{ t('workspace.userMenu.database') }}
        </RouterLink>
        <RouterLink to="/app/requests" role="menuitem" @click="mobileMoreOpen = false">
          <FileQuestion :size="15" />
          {{ t('workspace.userMenu.requests') }}
        </RouterLink>
        <RouterLink to="/app/settings?section=profile" role="menuitem" @click="mobileMoreOpen = false">
          <User :size="15" />
          {{ t('workspace.userMenu.profile') }}
        </RouterLink>
        <RouterLink to="/app/settings?section=teams" role="menuitem" @click="mobileMoreOpen = false">
          <Users :size="15" />
          {{ t('workspace.userMenu.teams') }}
        </RouterLink>
        <RouterLink v-if="auth.isAdmin" to="/app/settings?section=users" role="menuitem" @click="mobileMoreOpen = false">
          <UserCog :size="15" />
          {{ t('workspace.userMenu.users') }}
        </RouterLink>
        <RouterLink to="/app/settings" role="menuitem" @click="mobileMoreOpen = false">
          <Settings :size="15" />
          {{ t('workspace.userMenu.settings') }}
        </RouterLink>
        <div class="export-divider" />
        <!-- 移动端主题色圆点选择器与语言切换 -->
        <div class="mm-presets">
          <span>{{ t('workspace.userMenu.themeColor') }}</span>
          <div class="preset-dots mm-dots">
            <button
              v-for="preset in presets"
              :key="preset"
              type="button"
              class="preset-dot"
              :class="{ active: theme.preset === preset }"
              :style="{ background: presetColors[preset] }"
              :title="presetLabels[preset]"
              @click="changePreset(preset)"
            />
          </div>
        </div>
        <LocaleToggle variant="menu" />
        <div class="export-divider" />
        <!-- 移动端退出登录按钮与版本号 -->
        <button type="button" role="menuitem" class="mm-logout" @click="openMobileAction(logout)">
          <LogOut :size="15" />
          {{ t('workspace.userMenu.logout') }}
        </button>
        <div v-if="auth.appVersionLabel" class="export-divider" />
        <div v-if="auth.appVersionLabel" class="um-version">SynapWiki {{ auth.appVersionLabel }}</div>
      </div>
    </Teleport>
    <!-- 全局命令面板（搜索/跳转/AI 提问） -->
    <CommandPalette
      :open="paletteOpen"
      :current-space-id="spaces.currentId"
      @close="paletteOpen = false"
      @select="onSearchSelect"
      @ask="askFromPalette"
    />
    <!-- 文档批量导入弹窗 -->
    <ImportModal
      :open="importOpen"
      :space-id="spaces.currentId"
      @close="importOpen = false"
      @imported="loadTree"
    />
    <!-- 空间/文档分享与公开权限弹窗 -->
    <ShareModal
      :open="shareOpen"
      :target-type="shareTarget"
      :target-id="shareTargetId"
      :space-slug="spaces.current?.slug"
      :space-type="spaces.current?.space_type"
      :current-visibility="shareTargetVisibility"
      @close="shareOpen = false"
      @updated-visibility="onVisibilityUpdated"
      @sync-to-team="openDocTeamSync"
    />
    <!-- 个人文档同步至团队空间弹窗 -->
    <TeamSyncModal
      :open="teamSyncOpen"
      source-kind="document"
      :source-id="current?.id"
      :default-title="current?.title"
      :default-doc-type="current?.doc_type === 'mindmap' || current?.doc_type === 'flowchart' ? 'tech_doc' : current?.doc_type"
      @close="teamSyncOpen = false"
      @synced="onDocTeamSynced"
      @open-doc="teamSyncOpen = false; openDoc($event)"
    />
    <!-- 敏感信息扫描结果与风险绕过确认弹窗 -->
    <SecretScanModal
      :open="scanModalOpen"
      :title="scanModalTitle"
      :result="scanModalResult"
      :allow-bypass="Boolean(scanBypassAction)"
      @close="scanModalOpen = false"
      @bypass="onSecretBypass"
    />
    <!-- 收集箱弹窗 -->
    <InboxModal
      :open="inboxOpen"
      :space-id="spaces.currentId"
      @close="inboxOpen = false"
      @archived-doc="onSavedNote"
    />
    <!-- 文档模板库选择弹窗 -->
    <TemplatesModal
      :open="templatesOpen"
      :space-id="spaces.currentId"
      :space-name="currentName"
      @close="templatesOpen = false"
      @created="onSavedNote"
    />
    <!-- 文档历史版本对比与回滚弹窗 -->
    <RevisionsModal
      :open="revisionsOpen"
      :doc-id="current?.id"
      @close="revisionsOpen = false"
      @rolled-back="current && openDoc(current.id)"
    />
    <!-- 空间回收站还原与彻底删除弹窗 -->
    <TrashModal
      :open="trashOpen"
      :space-id="spaces.currentId || ''"
      @close="trashOpen = false"
      @changed="loadTree"
    />
  </div>
</template>

<style scoped>
/* 工作台整体三栏外壳与顶部主栏/面包屑栏布局 */
.shell { height: 100vh; display: grid; grid-template-rows: 52px 38px minmax(0, 1fr); background: var(--bg-canvas); color: var(--text-primary); overflow-x: hidden; }
.topbar { display: flex; align-items: center; gap: 12px; padding: 0 16px; border-bottom: 1px solid var(--border-subtle); background: var(--bg-chrome); min-width: 0; }
.crumb { display: flex; align-items: center; gap: 10px; padding: 0 16px; border-bottom: 1px solid var(--border-subtle); background: color-mix(in srgb, var(--bg-surface) 82%, var(--bg-canvas)); font-size: 12px; min-width: 0; min-height: 38px; }
/* 面包屑左侧路径区域与截断控制 */
.crumb-path { display: flex; align-items: center; gap: 6px; min-width: 0; flex-shrink: 0; white-space: nowrap; max-width: 42%; overflow: hidden; }
.crumb-space { flex-shrink: 0; }
.crumb-sep { color: var(--border-strong); font-size: 13px; }
.crumb-current { color: var(--text-primary); font-weight: 600; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
/* 面包屑右侧操作按钮组（横向溢出可隐藏滚动条滑动） */
.crumb-actions { margin-left: auto; display: flex; align-items: center; gap: 3px; min-width: 0; overflow-x: auto; scrollbar-width: none; }
.crumb-actions::-webkit-scrollbar { display: none; }
.crumb-actions > * { flex-shrink: 0; }
.crumb-divider { width: 1px; height: 14px; background: var(--border-subtle); margin: 0 5px; }
/* 品牌图标、标题与命令面板搜索触发条 */
.brand { display: inline-flex; align-items: center; gap: 8px; flex-shrink: 0; }
.brand-mark { width: 26px; height: 26px; display: block; object-fit: contain; flex-shrink: 0; border-radius: var(--radius-xs); }
.logo { font-size: 15px; font-weight: 700; letter-spacing: -0.02em; }
.search { flex: 1; max-width: 420px; height: 32px; display: flex; align-items: center; gap: 8px; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: var(--radius-sm); padding: 0 8px 0 11px; min-width: 0; overflow: hidden; color: var(--text-muted); cursor: pointer; text-align: left; box-shadow: var(--shadow-xs); transition: border-color 0.14s ease, color 0.14s ease, box-shadow 0.14s ease; }
.search:hover { border-color: var(--accent-primary); color: var(--text-secondary); box-shadow: 0 0 0 3px var(--accent-soft); }
.search-icon { flex-shrink: 0; }
.search-placeholder { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 12.5px; }
/* 快捷键徽章样式 */
.kbd { flex-shrink: 0; padding: 1px 5px; border-radius: var(--radius-xs); font-size: 10px; font-family: var(--font-mono); background: var(--bg-code); border: 1px solid var(--border-subtle); color: var(--text-muted); }
/* 顶部右侧操作区与工具图标胶囊组 */
.top-actions { margin-left: auto; display: flex; align-items: center; gap: 6px; flex-shrink: 0; }
.nav-group { display: inline-flex; align-items: center; gap: 1px; padding: 2px; border-radius: var(--radius-sm); background: var(--bg-elevated); border: 1px solid var(--border-subtle); }
.nav-group .icon-ghost { width: 26px; height: 24px; border-radius: var(--radius-xs); }
.nav-group .icon-ghost:hover { background: var(--bg-surface); border-color: transparent; box-shadow: var(--shadow-xs); }
/* 通用幽灵图标按钮与文字按钮 */
.icon-ghost, .ghost-btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 5px;
  height: 28px; padding: 0 8px; border-radius: var(--radius-sm); border: 1px solid transparent;
  background: transparent; color: var(--text-muted); cursor: pointer; font-size: 12px;
  text-decoration: none; white-space: nowrap; flex-shrink: 0; transition: all 0.14s ease;
}
.icon-ghost { width: 28px; padding: 0; }
.icon-ghost:hover, .ghost-btn:hover, .icon-ghost.active { background: var(--bg-elevated); border-color: var(--border-subtle); color: var(--text-primary); }
.ghost-btn.active { background: var(--accent-soft); border-color: color-mix(in srgb, var(--accent-primary) 35%, transparent); color: var(--accent-primary); font-weight: 500; }
/* 紧凑主操作按钮（发布） */
.btn-primary-sm {
  height: 26px; padding: 0 10px; border-radius: var(--radius-xs); border: 1px solid var(--accent-primary);
  background: var(--accent-primary); color: #fff; font-size: 12px; font-weight: 500; cursor: pointer; white-space: nowrap;
}
.btn-primary-sm:hover { filter: brightness(1.08); }
/* 顶部 AI 中心胶囊按钮及其模型状态发光圆点 */
.ai-menu-wrap { position: relative; display: inline-flex; }
.ai-menu-btn {
  display: inline-flex; align-items: center; gap: 6px; height: 28px; padding: 0 9px;
  border-radius: 99px; font-size: 12px; font-weight: 600; white-space: nowrap;
  border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary);
  margin: 0 2px; cursor: pointer;
  transition: border-color 0.14s ease, background-color 0.14s ease, box-shadow 0.14s ease;
}
.ai-menu-btn:hover, .ai-menu-btn.active {
  border-color: var(--accent-primary);
  box-shadow: 0 0 0 3px var(--accent-soft);
}
.ai-menu-btn .ai-menu-icon { color: var(--accent-primary); flex-shrink: 0; }
.ai-menu-btn.badge-ok .status-dot { color: var(--accent-success); }
.ai-menu-btn.badge-warn .status-dot { color: var(--accent-warning); }
.ai-menu-btn.badge-muted .status-dot { color: var(--text-muted); }
.ai-menu-btn.badge-ok, .ai-menu-btn.badge-warn, .ai-menu-btn.badge-muted {
  background: var(--bg-surface);
  color: var(--text-primary);
  border-color: var(--border-subtle);
}
.status-dot { width: 6px; height: 6px; border-radius: 50%; background: currentColor; box-shadow: 0 0 6px currentColor; flex-shrink: 0; }
/* 主题配色预设圆点组 */
.preset-dots { display: inline-flex; align-items: center; gap: 5px; padding: 4px 7px; border-radius: 99px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); margin: 0 2px; }
.preset-dot { width: 12px; height: 12px; border-radius: 50%; border: 2px solid transparent; padding: 0; cursor: pointer; transition: transform 0.12s ease; }
.preset-dot:hover { transform: scale(1.18); }
.preset-dot.active { border-color: var(--text-primary); box-shadow: 0 0 0 1px var(--bg-canvas); }
/* 顶部用户菜单按钮与圆形头像 */
.user-menu-wrap { position: relative; display: inline-flex; }
.user-menu-btn {
  display: inline-flex; align-items: center; gap: 6px; height: 30px; padding: 2px 8px 2px 3px;
  border-radius: 99px; border: 1px solid transparent; background: transparent; color: var(--text-secondary);
  cursor: pointer; transition: background-color 0.14s ease, border-color 0.14s ease;
}
.user-menu-btn:hover, .user-menu-btn.active { background: var(--bg-elevated); border-color: var(--border-subtle); color: var(--text-primary); }
.user-chevron { color: var(--text-muted); flex-shrink: 0; }
.app-avatar { width: 24px; height: 24px; border-radius: 50%; overflow: hidden; background: linear-gradient(135deg, var(--accent-primary), color-mix(in srgb, var(--accent-primary) 72%, #0f172a)); color: #fff; display: inline-flex; align-items: center; justify-content: center; font-size: 11px; font-weight: 700; flex-shrink: 0; }
.app-avatar-img { width: 100%; height: 100%; object-fit: cover; display: block; }
.user-name { font-size: 12px; color: var(--text-secondary); max-width: 96px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
/* 保存状态与通用状态徽章体系 */
.save-pill { font-size: 11px; color: var(--accent-success); margin-right: 4px; white-space: nowrap; font-variant-numeric: tabular-nums; }
.badge { display: inline-flex; align-items: center; border-radius: 99px; padding: 2px 8px; font-size: 11px; font-weight: 500; white-space: nowrap; border: 1px solid transparent; }
.badge-ok { background: var(--accent-success-soft); color: var(--accent-success); border-color: color-mix(in srgb, var(--accent-success) 35%, transparent); }
.badge-warn { background: var(--accent-warning-soft); color: var(--accent-warning); border-color: color-mix(in srgb, var(--accent-warning) 35%, transparent); }
.badge-err { background: var(--accent-danger-soft); color: var(--accent-danger); border-color: color-mix(in srgb, var(--accent-danger) 35%, transparent); }
.badge-muted { background: var(--bg-elevated); color: var(--text-muted); border-color: var(--border-subtle); }
/* 文档元信息行、治理按钮、索引错误与过期提醒横幅 */
.muted-meta { font-size: 11.5px; color: var(--text-muted); }
.meta { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-bottom: 6px; }
.meta-ops { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; margin-bottom: 10px; }
.meta-btn { border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-secondary); border-radius: 6px; padding: 2px 8px; font-size: 11.5px; cursor: pointer; display: inline-flex; align-items: center; gap: 4px; }
.meta-btn:hover { border-color: var(--border-strong); color: var(--text-primary); }
.meta-btn.danger { color: var(--accent-danger); }
.meta-btn.danger:hover { border-color: color-mix(in srgb, var(--accent-danger) 45%, transparent); background: var(--accent-danger-soft); color: var(--accent-danger); }
.index-error { margin: 0 0 10px; font-size: 12px; color: var(--accent-warning); background: var(--accent-warning-soft); border-radius: 7px; padding: 6px 10px; }
.freshness-banner { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; margin: 0 0 10px; font-size: 12px; color: var(--text-primary); background: var(--accent-warning-soft); border: 1px solid color-mix(in srgb, var(--accent-warning) 35%, transparent); border-left: 3px solid var(--accent-warning); border-radius: 8px; padding: 8px 12px; }
.tag { background: var(--bg-elevated); border: 1px solid var(--border-subtle); color: var(--accent-primary); border-radius: 5px; padding: 1px 7px; font-size: 11px; }
/* 可折叠 Frontmatter 键值网格预览 */
.fm-preview { margin-bottom: 10px; border: 1px solid var(--border-subtle); background: var(--bg-surface); border-radius: 8px; padding: 8px 12px; font-size: 12px; }
.fm-preview summary { cursor: pointer; color: var(--text-muted); font-weight: 500; user-select: none; }
.fm-grid { margin: 8px 0 0; display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 4px 14px; }
.fm-grid dt { color: var(--text-muted); font-family: monospace; }
.fm-grid dd { margin: 0; color: var(--text-primary); word-break: break-word; }

/* 主体三栏网格（收起 QA 面板时右侧缩为 40px 展开条） */
.body { display: grid; grid-template-columns: 256px minmax(0, 1fr) 364px; min-height: 0; position: relative; }
.body.qa-collapsed { grid-template-columns: 256px minmax(0, 1fr) 40px; }
/* 左侧目录侧栏容器与内部滚动区 */
.sidebar { background: var(--bg-chrome); border-right: 1px solid var(--border-subtle); display: flex; flex-direction: column; min-height: 0; overflow: hidden; }
.sidebar-scroll { flex: 1; min-height: 0; overflow-y: auto; padding: 12px 10px; display: flex; flex-direction: column; gap: 2px; }
/* 知识空间选择下拉框与空间管理入口 */
.space-picker-row { display: flex; align-items: center; gap: 6px; margin-bottom: 10px; }
.space-picker-wrap { position: relative; flex: 1; min-width: 0; }
.space-picker {
  width: 100%; height: 36px; padding: 0 30px 0 11px; border-radius: var(--radius-sm);
  border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary);
  font-size: 12.5px; font-weight: 600; cursor: pointer; outline: none;
  appearance: none; -webkit-appearance: none; box-shadow: var(--shadow-xs);
  transition: border-color 0.14s ease, box-shadow 0.14s ease;
}
.space-picker:hover { border-color: var(--border-strong); }
.space-picker:focus { border-color: var(--accent-primary); box-shadow: 0 0 0 3px var(--accent-soft); }
.space-picker-caret { position: absolute; right: 10px; top: 50%; transform: translateY(-50%); color: var(--text-muted); pointer-events: none; }
.space-manage-btn {
  width: 36px; height: 36px; flex-shrink: 0;
  display: inline-flex; align-items: center; justify-content: center;
  border-radius: var(--radius-sm); border: 1px solid var(--border-subtle);
  background: var(--bg-surface); color: var(--text-secondary);
  box-shadow: var(--shadow-xs); text-decoration: none;
  transition: border-color 0.14s ease, color 0.14s ease, background-color 0.14s ease;
}
.space-manage-btn:hover { border-color: var(--border-strong); color: var(--accent-primary); background: var(--bg-elevated); }
/* 侧栏分组标题与知识视图切换项 */
.section-label { color: var(--text-muted); font-size: 11px; font-weight: 600; letter-spacing: 0.02em; margin: 12px 8px 5px; }
.view {
  position: relative; width: 100%; display: flex; align-items: center; gap: 8px;
  padding: 6px 10px; border-radius: var(--radius-sm); border: 0;
  background: transparent; color: var(--text-secondary); font-size: 12.5px;
  cursor: pointer; text-align: left; transition: background-color 0.12s ease, color 0.12s ease;
}
.view:hover { background: var(--bg-elevated); color: var(--text-primary); }
.view.active { background: var(--accent-soft); color: var(--accent-primary); font-weight: 600; }
/* 选中视图左侧强调色竖条 */
.view.active::before {
  content: ''; position: absolute; left: 0; top: 6px; bottom: 6px; width: 3px;
  border-radius: 0 3px 3px 0; background: var(--accent-primary);
}
.view-icon { flex-shrink: 0; opacity: 0.85; }
.view.active .view-icon { opacity: 1; }
.view-label { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
/* 文档树标题栏与迷你操作按钮 */
.tree-header { display: flex; align-items: center; justify-content: space-between; margin-top: 8px; padding-right: 2px; }
.tree-header .section-label { margin: 4px 8px; }
.tree-mini-actions { display: inline-flex; gap: 2px; }
.icon-mini { width: 22px; height: 22px; border: 0; border-radius: var(--radius-xs); background: transparent; color: var(--text-muted); display: inline-flex; align-items: center; justify-content: center; cursor: pointer; transition: background-color 0.12s ease, color 0.12s ease; }
.icon-mini:hover { background: var(--bg-elevated); color: var(--text-primary); }
/* 侧栏底部状态摘要与存储进度条 */
.sidebar-foot { flex-shrink: 0; padding: 12px 14px; border-top: 1px solid var(--border-subtle); background: color-mix(in srgb, var(--bg-code) 72%, var(--bg-chrome)); display: grid; gap: 7px; font-size: 11px; color: var(--text-muted); font-variant-numeric: tabular-nums; }
.sf-row { display: flex; justify-content: space-between; align-items: center; gap: 6px; }
.sf-row strong { color: var(--text-secondary); font-weight: 600; }
.sf-link { color: var(--accent-primary); text-decoration: none; font-weight: 500; }
.sf-link:hover { text-decoration: underline; }
.sf-version { color: var(--text-secondary); font-weight: 500; }
.sf-storage { display: grid; gap: 5px; }
.sf-track { height: 5px; border-radius: 999px; background: var(--bg-elevated); border: 1px solid var(--border-subtle); overflow: hidden; }
.sf-fill { height: 100%; background: var(--accent-primary); transition: width 0.2s; border-radius: 999px; }

/* 中间主滚动区与文档卡片/右侧大纲布局 */
.main {
  overflow-y: auto; padding: 24px 32px 48px; min-width: 0;
  background-color: var(--bg-canvas);
  background-image: var(--canvas-pattern);
  background-size: var(--canvas-pattern-size);
}
.ws-doc-scroll { display: grid; grid-template-columns: minmax(0, 1fr) 172px; gap: 24px; align-items: start; max-width: 1080px; margin: 0 auto; }
.ws-doc-scroll.no-toc { grid-template-columns: minmax(0, 1fr); max-width: 860px; }
.doc-article {
  min-width: 0; max-width: 860px; width: 100%;
  background: var(--article-bg);
  border: 1px solid var(--article-border);
  border-radius: var(--article-radius);
  padding: var(--article-pad);
  box-shadow: var(--article-shadow);
}
.doc-title-input { width: 100%; border: 0; background: transparent; color: var(--text-primary); font-size: 24px; font-weight: 700; letter-spacing: -0.02em; padding: 0 0 8px; outline: none; }
/* 吸顶文档大纲导航 */
.doc-toc { position: sticky; top: 0; border-left: 1px solid var(--border-subtle); padding-left: 12px; display: grid; gap: 2px; font-size: 11.5px; max-height: calc(100vh - 120px); overflow-y: auto; overscroll-behavior: contain; align-content: start; }
.doc-toc-title { font-weight: 700; font-size: 10.5px; color: var(--text-muted); margin-bottom: 6px; text-transform: uppercase; letter-spacing: 0.04em; }
.doc-toc a { display: block; color: var(--text-muted); padding: 3px 0; text-decoration: none; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.doc-toc a:hover { color: var(--text-primary); }
.doc-toc a.active { color: var(--accent-primary); font-weight: 600; }
.doc-toc a.sub { padding-left: 10px; font-size: 11px; }

/* 右侧 AI 问答面板与收起后的展开窄条 */
.qa { background: var(--bg-surface); border-left: 1px solid var(--border-subtle); display: flex; flex-direction: column; min-width: 0; min-height: 0; overflow: hidden; }
.qa-toggle { border: 0; border-left: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-muted); cursor: pointer; display: flex; align-items: flex-start; justify-content: center; padding-top: 14px; }
.qa-toggle:hover { color: var(--accent-primary); background: var(--accent-soft); }

/* 空工作台欢迎卡片与快捷操作网格 */
.muted { color: var(--text-muted); font-size: 12.5px; }
.empty-workspace {
  min-height: 100%; display: grid; place-items: center;
  padding: 20px 0 40px;
}
.welcome-card {
  width: 100%; max-width: 640px; display: grid; justify-items: center; text-align: center; gap: 10px;
  padding: 36px 32px 28px;
  background: color-mix(in srgb, var(--bg-surface) 92%, transparent);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-lg);
  box-shadow: var(--shadow-sm);
  backdrop-filter: blur(6px);
}
.welcome-badge {
  width: 52px; height: 52px; border-radius: var(--radius-md);
  display: grid; place-items: center;
  background: var(--accent-soft);
  border: 1px solid color-mix(in srgb, var(--accent-primary) 22%, transparent);
  box-shadow: var(--shadow-xs);
  margin-bottom: 4px;
}
.welcome-badge img { width: 28px; height: 28px; object-fit: contain; border-radius: var(--radius-xs); }
.welcome-eyebrow {
  font-size: 11px; font-weight: 600; letter-spacing: 0.03em; color: var(--accent-primary);
  background: var(--accent-soft); padding: 3px 10px; border-radius: 99px;
}
.welcome-card h2 { margin: 2px 0 0; font-size: 20px; font-weight: 700; letter-spacing: -0.02em; color: var(--text-primary); }
.welcome-desc { margin: 0 0 8px; max-width: 440px; color: var(--text-muted); font-size: 13px; line-height: 1.6; text-wrap: balance; }
.welcome-actions { width: 100%; display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; margin-top: 6px; }
/* 欢迎页单个快捷操作卡片按钮 */
.wa-card {
  display: flex; align-items: center; gap: 12px; text-align: left;
  padding: 13px 14px; border-radius: var(--radius-md);
  border: 1px solid var(--border-subtle); background: var(--bg-canvas);
  color: var(--text-primary); cursor: pointer;
  transition: transform 0.14s ease, border-color 0.14s ease, box-shadow 0.14s ease, background-color 0.14s ease;
}
.wa-card:hover:not(:disabled) {
  background: var(--bg-surface);
  border-color: var(--accent-primary);
  box-shadow: var(--shadow-xs), 0 0 0 3px var(--accent-soft);
  transform: translateY(-1px);
}
.wa-card:disabled { opacity: 0.45; cursor: not-allowed; }
.wa-icon {
  width: 34px; height: 34px; border-radius: var(--radius-sm); flex-shrink: 0;
  display: grid; place-items: center;
  background: var(--bg-elevated); color: var(--text-secondary);
  transition: background-color 0.14s ease, color 0.14s ease;
}
.wa-card.primary .wa-icon { background: var(--accent-soft); color: var(--accent-primary); }
.wa-card:hover:not(:disabled) .wa-icon { background: var(--accent-soft); color: var(--accent-primary); }
.wa-text { flex: 1; min-width: 0; display: grid; gap: 2px; }
.wa-text strong { font-size: 13px; font-weight: 600; color: var(--text-primary); }
.wa-text small { font-size: 11.5px; color: var(--text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.welcome-hints {
  margin-top: 10px; padding-top: 14px; width: 100%;
  border-top: 1px solid var(--border-subtle);
  display: flex; flex-wrap: wrap; justify-content: center; gap: 8px 16px;
  font-size: 11.5px; color: var(--text-muted);
}
.welcome-hints span { display: inline-flex; align-items: center; gap: 5px; }
/* 顶部操作错误提示条 */
.action-error { color: var(--accent-danger); background: var(--accent-danger-soft); border: 1px solid color-mix(in srgb, var(--accent-danger) 40%, transparent); border-radius: 8px; padding: 8px 12px; margin: 0 0 12px; }
/* 传送至 body 的固定定位下拉菜单公共样式 */
.export-wrap { position: relative; }
.export-menu, .mobile-more-menu, .user-menu, .ai-menu {
  position: fixed;
  width: 220px;
  max-width: calc(100vw - 16px);
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-md);
  padding: 6px;
  display: grid;
  gap: 2px;
  z-index: 70;
  box-shadow: var(--shadow-md);
}
.mobile-more-menu { width: 236px; max-height: calc(100vh - 72px); overflow-y: auto; }
.user-menu { width: 232px; }
.ai-menu { width: 276px; }
/* AI 中心菜单头部与状态胶囊 */
.ai-menu-head {
  display: flex; align-items: center; justify-content: space-between; gap: 8px;
  padding: 6px 8px 4px;
}
.ai-menu-title { display: inline-flex; align-items: center; gap: 6px; font-size: 12.5px; color: var(--text-primary); }
.ai-menu-title svg { color: var(--accent-primary); }
.ai-status-pill {
  display: inline-flex; align-items: center; gap: 5px;
  padding: 2px 7px; border-radius: 99px; font-size: 10.5px; font-weight: 500;
  border: 1px solid transparent; white-space: nowrap; max-width: 165px;
  overflow: hidden; text-overflow: ellipsis;
}
/* 浮层菜单项统一交互样式 */
.export-menu button,
.mobile-more-menu button,
.mobile-more-menu a,
.user-menu > button,
.user-menu > a,
.ai-menu > button,
.ai-menu > a {
  display: flex;
  align-items: center;
  gap: 8px;
  border: 0;
  background: transparent;
  color: var(--text-primary);
  text-align: left;
  padding: 8px 10px;
  border-radius: var(--radius-sm);
  font-size: 13px;
  text-decoration: none;
  cursor: pointer;
}
/* AI 中心菜单双行图文项 */
.ai-menu > .ai-menu-item { gap: 10px; padding: 7px 9px; }
.ai-item-icon {
  width: 28px; height: 28px; border-radius: var(--radius-xs); flex-shrink: 0;
  display: grid; place-items: center;
  background: var(--bg-elevated); color: var(--text-secondary);
  transition: background-color 0.12s ease, color 0.12s ease;
}
.ai-menu-item:hover .ai-item-icon { background: var(--accent-soft); color: var(--accent-primary); }
.ai-item-text { flex: 1; min-width: 0; display: grid; gap: 1px; }
.ai-item-text strong { font-size: 12.5px; font-weight: 600; color: var(--text-primary); line-height: 1.3; }
.ai-item-text small { font-size: 11px; color: var(--text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.export-menu button:hover,
.mobile-more-menu button:hover,
.mobile-more-menu a:hover,
.user-menu > button:hover,
.user-menu > a:hover,
.ai-menu > button:hover,
.ai-menu > a:hover { background: var(--bg-elevated); }
/* 退出登录危险项样式 */
.mobile-more-menu .mm-logout, .user-menu .mm-logout { color: var(--accent-danger); }
.mobile-more-menu .mm-logout:hover, .user-menu .mm-logout:hover { background: var(--accent-danger-soft); color: var(--accent-danger); }
/* 用户菜单与移动端菜单的辅助文本、预设按钮网格及分隔线 */
.um-sub { font-size: 11px; color: var(--text-muted); }
.um-version { padding: 4px 10px 6px; font-size: 11px; color: var(--text-muted); text-align: center; font-variant-numeric: tabular-nums; }
.um-section-title { padding: 4px 10px 2px; font-size: 11px; font-weight: 600; color: var(--text-muted); }
.um-presets { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 4px; padding: 2px 6px 4px; }
.um-preset-btn {
  display: inline-flex; align-items: center; gap: 6px; padding: 6px 8px;
  border: 1px solid var(--border-subtle); border-radius: var(--radius-sm);
  background: var(--bg-canvas); color: var(--text-secondary); font-size: 12px;
  cursor: pointer; transition: border-color 0.12s ease, background-color 0.12s ease, color 0.12s ease;
}
.um-preset-btn:hover { background: var(--bg-elevated); color: var(--text-primary); }
.um-preset-btn.active { border-color: var(--accent-primary); background: var(--accent-soft); color: var(--accent-primary); font-weight: 600; }
.um-swatch { width: 10px; height: 10px; border-radius: 50%; flex-shrink: 0; border: 1px solid rgba(0, 0, 0, 0.12); }
.mm-user { display: flex; align-items: center; gap: 10px; padding: 6px 8px; }
.mm-user-meta { min-width: 0; display: grid; gap: 2px; font-size: 12.5px; }
.mm-user-meta strong { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.mm-model { display: inline-flex; align-items: center; gap: 5px; font-size: 11px; border: 0; padding: 0; background: transparent; }
.mm-presets { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 6px 10px; font-size: 12px; color: var(--text-muted); }
.mm-dots { margin: 0; }
.export-divider { height: 1px; background: var(--border-subtle); margin: 4px 0; }
/* 桌面端默认隐藏移动端专属控件 */
.mobile-menu, .mobile-qa-btn, .mobile-more-wrap, .sidebar-mobile-head, .mobile-backdrop { display: none; }

/* 中等宽度断点（<=1240px）：隐藏右侧大纲、收窄侧栏与 QA 栏 */
@media (max-width: 1240px) {
  .ws-doc-scroll { grid-template-columns: minmax(0, 1fr); }
  .doc-toc { display: none; }
  .preset-dots:not(.mm-dots), .user-name { display: none; }
  .body { grid-template-columns: 240px minmax(0, 1fr) 320px; }
}
/* 平板/移动端断点（<=960px）：改为单列主体，左右侧栏转为固定定位滑出抽屉 */
@media (max-width: 960px) {
  .mobile-menu, .mobile-qa-btn { display: inline-flex; }
  .topbar { padding: 0 12px; gap: 8px; }
  .crumb { padding: 0 12px; gap: 8px; }
  .kbd { display: none; }
  .ai-menu-btn { padding: 0 7px; gap: 5px; }
  .ai-menu-label { display: none; }
  /* 抽屉打开时的毛玻璃遮罩层 */
  .mobile-backdrop {
    display: block;
    position: fixed;
    inset: 0;
    z-index: 50;
    background: var(--dialog-backdrop);
    backdrop-filter: blur(2px);
    -webkit-backdrop-filter: blur(2px);
  }
  .body, .body.qa-collapsed { grid-template-columns: minmax(0, 1fr); }
  /* 左侧目录抽屉 */
  .sidebar {
    display: none;
    position: fixed;
    top: 0;
    left: 0;
    bottom: 0;
    width: min(300px, 86vw);
    z-index: 55;
    box-shadow: var(--shadow-lg);
  }
  .sidebar.mobile-open { display: flex; }
  .sidebar-mobile-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    height: 52px;
    padding: 0 12px;
    border-bottom: 1px solid var(--border-subtle);
    flex-shrink: 0;
    font-size: 13.5px;
  }
  /* 右侧 AI 问答抽屉 */
  .qa, .qa-toggle { display: none; }
  .qa.mobile-open {
    display: flex;
    position: fixed;
    top: 0;
    right: 0;
    bottom: 0;
    width: min(360px, 92vw);
    z-index: 55;
    box-shadow: var(--shadow-lg);
  }
  .main { padding: 16px; }
}
/* 手机竖屏断点（<=640px）：折叠桌面端导航进更多菜单，面包屑改为双行排版 */
@media (max-width: 640px) {
  .shell { grid-template-rows: 52px auto minmax(0, 1fr); }
  .topbar { padding: 0 10px; gap: 6px; }
  .logo { display: none; }
  .search { max-width: none; padding: 0 10px; }
  .top-actions { gap: 2px; }
  .desktop-nav-item { display: none; }
  .mobile-more-wrap { display: inline-flex; }
  .icon-ghost { width: 32px; height: 32px; }
  .crumb {
    flex-wrap: wrap;
    padding: 6px 12px 7px;
    gap: 5px 8px;
    min-height: 0;
  }
  .crumb-path {
    flex: 1 1 100%;
    max-width: none;
    font-size: 12px;
  }
  .crumb-actions {
    margin-left: 0;
    flex: 1 1 100%;
    gap: 4px;
    padding-bottom: 1px;
  }
  .crumb-actions .ghost-btn { height: 28px; padding: 0 8px; font-size: 12px; }
  .main { padding: 14px 12px 36px; }
  .doc-title-input { font-size: 20px; }
  .empty-workspace { min-height: auto; padding: 12px 0 24px; }
  .welcome-card { padding: 24px 18px 20px; }
  .welcome-actions { grid-template-columns: minmax(0, 1fr); }
}
/* 图表视图目录树顶部显眼双新建按钮 */
.diagram-quick-create {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px;
  margin-bottom: 6px;
}
.dqc-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  padding: 6px 8px;
  border-radius: 8px;
  border: 1px solid color-mix(in srgb, var(--accent-primary) 30%, var(--border-subtle));
  background: var(--accent-soft);
  color: var(--accent-primary);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition: background-color 0.12s ease, color 0.12s ease, border-color 0.12s ease;
}
.dqc-btn:hover:not(:disabled) {
  background: var(--accent-primary);
  border-color: var(--accent-primary);
  color: #ffffff;
}
.dqc-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
/* 超窄屏断点（<=420px）：继续压缩顶栏内边距与间距 */
@media (max-width: 420px) {
  .topbar { padding: 0 8px; gap: 4px; }
  .search { padding: 0 8px; gap: 6px; }
}
</style>
