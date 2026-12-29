<script setup lang="ts">
/**
 * 路线图面板组件。
 * 负责路线图总览、详情学习（列表/拓扑/时间轴）、阶段与节点维护、学习打卡与热力图、
 * 节点笔记、AI 自测、间隔复习、导入复制以及团队同步。
 */
// 引入 Vue 计算属性、生命周期、响应式引用与侦听器
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
// 引入国际化文案钩子
import { useI18n } from 'vue-i18n'
// 引入路线图面板图标
import {
  ArrowLeft,
  ArrowRight,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Clock,
  ExternalLink,
  FileText,
  Flame,
  GitFork,
  Layers,
  Lock,
  Map as MapIcon,
  Maximize2,
  Pencil,
  Plus,
  RotateCw,
  Search,
  Sparkles,
  Square,
  Trash2,
  Upload,
  Users,
  X,
} from 'lucide-vue-next'
// 引入 Markdown 解析器
import { marked } from 'marked'
// 引入日期时间格式化工具
import { formatDate, formatDateTime } from '../../i18n'
// 引入统一 HTTP 客户端与错误类型
import { api, ApiClientError } from '../../lib/api'
// 引入 HTML 消毒工具
import { sanitizeHtml } from '../../lib/sanitize'
// 引入 SSE 流式请求工具
import { postSSE } from '../../lib/sse'
// 引入空间状态仓库
import { useSpaceStore } from '../../stores/space'
// 引入团队同步弹窗及来源类型
import TeamSyncModal, { type SyncSourceKind } from '../modals/TeamSyncModal.vue'
// 引入路线图拓扑图组件
import RoadmapGraph from './RoadmapGraph.vue'
// 引入路线图导入弹窗
import RoadmapImportModal from './RoadmapImportModal.vue'
// 引入路线图笔记弹窗
import RoadmapNotesModal from './RoadmapNotesModal.vue'
// 引入路线图自测弹窗及记录类型
import RoadmapQuizModal, { type QuizRecordItem } from './RoadmapQuizModal.vue'
// 引入统一确认框工具
import { confirmDialog } from '../ui/dialog'

/** 路线图总览卡片数据结构 */
type RoadmapSummary = {
  /** 唯一标识 */
  id: string
  /** 标题 */
  title: string
  /** 描述，可为空 */
  description: string | null
  /** 是否团队共享 */
  is_team_shared?: boolean
  /** 默认展示视图 */
  default_view?: string
  /** 节点总数 */
  node_count: number
  /** 已掌握节点数 */
  mastered_count: number
  /** 最近更新时间 */
  updated_at?: string
}

/** 节点关联文档摘要 */
type LinkedDocSummary = {
  /** 唯一标识 */
  id: string
  /** 所属空间 ID */
  space_id: string
  /** 标题 */
  title: string
  /** 文档类型 */
  doc_type: 'rfc' | 'tech_doc' | 'faq' | 'blog'
  /** 文档状态 */
  status: string
}

/** 路线图节点详情数据结构 */
type NodeView = {
  /** 唯一标识 */
  id: string
  /** 所属阶段 ID，未分阶段时为空 */
  stage_id: string | null
  /** 标题 */
  title: string
  /** 学习目标 Markdown */
  goal_md?: string | null
  /** 难度：必学 / 进阶 / 实战 / 源码精读 */
  difficulty: 'required' | 'advanced' | 'project' | 'source_code'
  /** 预估学时 */
  estimated_hours: number | null
  /** 关联文档 ID 列表 */
  linked_doc_ids: string[]
  /** 关联文档摘要列表 */
  linked_docs?: LinkedDocSummary[]
  /** 前置节点 ID 列表 */
  prerequisite_ids?: string[]
  /** 拓扑图坐标 */
  graph_pos?: { x: number; y: number } | null
  /** 外部参考资源 */
  external_resources: { title?: string; url?: string }[]
  /** 学习进度：未开始 / 学习中 / 已掌握 / 需复习 */
  progress_status: 'todo' | 'learning' | 'mastered' | 'review'
  /** 自测记录数量 */
  quiz_count?: number
  /** 笔记数量 */
  note_count?: number
}

/** 节点笔记同步目标摘要 */
type NodeNoteSyncSummary = {
  /** 唯一标识 */
  id: string
  /** 同步目标类型：文档或收集箱 */
  target_kind: 'document' | 'inbox'
  /** 同步目标文档类型 */
  target_doc_type?: 'rfc' | 'tech_doc' | 'faq' | 'blog'
  /** 同步目标标题 */
  target_title: string
  /** 同步目标是否已删除 */
  target_deleted: boolean
}

/** 节点笔记摘要 */
type NodeNoteSummary = {
  /** 唯一标识 */
  id: string
  /** 关联节点 ID，路线图级笔记可为空 */
  node_id: string | null
  /** 标题 */
  title: string
  /** Markdown 正文 */
  content_md: string
  /** 可见性：私有或路线图共享 */
  visibility: 'private' | 'roadmap'
  /** 同步记录列表 */
  syncs?: NodeNoteSyncSummary[]
  /** 最近更新时间 */
  updated_at: string
}

/** 路线图阶段及其节点列表 */
type StageView = {
  /** 唯一标识 */
  id: string
  /** 标题 */
  title: string
  /** 描述，可为空 */
  description?: string | null
  /** 预估学时 */
  estimated_hours: number | null
  /** 阶段内节点列表 */
  nodes: NodeView[]
}

/** 当前打开的路线图详情 */
type RoadmapDetail = {
  /** 唯一标识 */
  id: string
  /** 标题 */
  title: string
  /** 描述，可为空 */
  description: string | null
  /** 是否团队共享 */
  is_team_shared?: boolean
  /** 阶段列表 */
  stages: StageView[]
  /** 未分阶段节点列表 */
  unstaged_nodes: NodeView[]
  /** 节点总数 */
  total_nodes: number
  /** 已掌握节点数 */
  mastered_nodes: number
  /** 笔记数量 */
  note_count?: number
  /** 最近更新时间 */
  updated_at?: string
}

/** 学习打卡记录 */
type CheckinView = {
  /** 唯一标识 */
  id: string
  /** 用户 ID */
  user_id?: string
  /** 作者展示名 */
  author_name?: string
  /** 当前用户是否可编辑 */
  can_edit?: boolean
  /** 可见性：私有或路线图共享 */
  visibility?: 'private' | 'roadmap'
  /** 打卡日期 */
  checkin_date: string
  /** 学习时长（分钟） */
  duration_minutes: number
  /** 打卡反思 Markdown */
  reflection_md: string
  /** 产出链接列表 */
  artifact_urls: string[]
  /** 打卡提升生成的文档 ID */
  promoted_doc_id?: string | null
}

/** 团队成员学习进度 */
type TeamProgressItem = {
  /** 用户 ID */
  user_id: string
  /** 成员展示名 */
  display_name: string
  /** 已掌握节点数 */
  mastered_count: number
  /** 学习中节点数 */
  learning_count: number
  /** 节点总数 */
  total_nodes: number
}

/** 总览筛选状态：全部 / 未开始 / 学习中 / 已完成 */
type RoadmapStatusKey = 'all' | 'todo' | 'learning' | 'done'

/** 详情页按阶段分组后的节点区块 */
type NodeSectionGroup = {
  /** 唯一标识 */
  id: string
  /** 标题 */
  title: string
  /** 描述，可为空 */
  description?: string | null
  /** 预估学时 */
  estimated_hours: number | null
  /** 是否为未分阶段虚拟分组 */
  isUnstaged: boolean
  /** 阶段内节点列表 */
  nodes: NodeView[]
}

// 当前知识空间 ID
const props = defineProps<{ spaceId: string }>()
// 从笔记打开文档时向工作台抛出文档 ID
const emit = defineEmits<{ openDoc: [id: string] }>()
// 空间状态仓库
const spaces = useSpaceStore()
// 国际化翻译函数
const { t } = useI18n()

// 当前空间对象
const currentSpace = computed(() =>
  [...spaces.personal, ...spaces.team].find((s) => s.id === props.spaceId) ?? null,
)
// 当前是否为个人空间
const isCurrentPersonalSpace = computed(() => currentSpace.value?.space_type === 'personal')
// 当前是否为团队空间
const isCurrentTeamSpace = computed(() => currentSpace.value?.space_type === 'team')
// 当前用户是否可写当前团队空间
const canWriteCurrentTeamSpace = computed(() => isCurrentTeamSpace.value && currentSpace.value?.can_write !== false)

// 团队空间打卡列表范围：仅自己或整条路线图
const checkinScope = ref<'mine' | 'roadmap'>('mine')
// 提交打卡时是否共享到路线图
const checkinShareToRoadmap = ref(false)
// 团队同步弹窗开关
const teamSyncOpen = ref(false)
// 当前团队同步来源类型
const teamSyncKind = ref<SyncSourceKind>('roadmap')
// 当前团队同步来源 ID
const teamSyncSourceId = ref<string | undefined>(undefined)
// 当前团队同步来源标题
const teamSyncTitle = ref('')

/**
 * 打开团队同步弹窗并记录同步来源
 * @param kind 同步来源类型
 * @param sourceId 来源对象 ID
 * @param title 来源标题
 * @returns void
 */
function openTeamSync(kind: SyncSourceKind, sourceId: string, title: string) {
  teamSyncKind.value = kind
  teamSyncSourceId.value = sourceId
  teamSyncTitle.value = title
  teamSyncOpen.value = true
}

/**
 * 团队同步完成后刷新提示，并在打卡同步后重载打卡列表
 * @param payload 同步结果，含目标 ID 与类型
 * @returns void
 */
function onTeamSynced(payload: { targetId: string; targetKind: string }) {
  notice.value = payload.targetKind === 'roadmap' ? t('roadmap.panel.syncedRoadmapNotice') : t('roadmap.panel.syncedNotice')
  if (teamSyncKind.value === 'checkin' && activeId.value) {
    void loadCheckins(activeId.value)
  }
}

/**
 * 按当前范围加载指定路线图的打卡记录
 * @param roadmapId 路线图 ID
 * @returns Promise<void>
 */
async function loadCheckins(roadmapId: string) {
  try {
    const scope = isCurrentTeamSpace.value ? checkinScope.value : 'mine'
    checkins.value = await api<CheckinView[]>(`/api/v1/checkins?roadmap_id=${roadmapId}&scope=${scope}`)
  } catch {
    // preserve current list
  }
}

/**
 * 切换打卡列表范围并重新加载
 * @param scope mine 仅自己，roadmap 整条路线图
 * @returns Promise<void>
 */
async function switchCheckinScope(scope: 'mine' | 'roadmap') {
  checkinScope.value = scope
  if (activeId.value) {
    await loadCheckins(activeId.value)
  }
}

/**
 * 切换单条打卡在私有与路线图共享之间的可见性
 * @param c 目标打卡记录
 * @returns Promise<void>
 */
async function toggleCheckinVisibility(c: CheckinView) {
  const next = c.visibility === 'roadmap' ? 'private' : 'roadmap'
  error.value = ''
  try {
    await api(`/api/v1/checkins/${c.id}/visibility`, {
      method: 'PATCH',
      body: JSON.stringify({ visibility: next }),
    })
    if (activeId.value) await loadCheckins(activeId.value)
    notice.value = next === 'roadmap' ? t('roadmap.checkin.visibilityChangedTeam') : t('roadmap.checkin.visibilityChangedPrivate')
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.checkin.visibilityError')
  }
}

/**
 * 切换单条自测记录在私有与路线图共享之间的可见性
 * @param rec 目标自测记录
 * @returns Promise<void>
 */
async function toggleQuizVisibility(rec: QuizRecordItem) {
  if (!activeId.value || !selectedNode.value) return
  const next = rec.visibility === 'roadmap' ? 'private' : 'roadmap'
  error.value = ''
  try {
    const updated = await api<QuizRecordItem>(
      `/api/v1/roadmaps/${activeId.value}/nodes/${selectedNode.value.id}/quizzes/${rec.id}/visibility`,
      {
        method: 'PATCH',
        body: JSON.stringify({ visibility: next }),
      },
    )
    const idx = quizRecords.value.findIndex((item) => item.id === rec.id)
    if (idx >= 0) {
      quizRecords.value.splice(idx, 1, { ...quizRecords.value[idx], ...updated })
    }
    notice.value = next === 'roadmap' ? t('roadmap.quiz.visibilityChangedTeam') : t('roadmap.quiz.visibilityChangedPrivate')
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.quiz.visibilityError')
  }
}

// 当前空间下的路线图总览列表
const roadmaps = ref<RoadmapSummary[]>([])
// 当前打开的路线图 ID，空表示总览
const activeId = ref<string | null>(null)
// 当前路线图详情
const detail = ref<RoadmapDetail | null>(null)
// 详情加载中
const detailLoading = ref(false)
// 总览列表加载中
const listLoading = ref(false)
// 当前路线图打卡列表
const checkins = ref<CheckinView[]>([])
// 团队共学进度列表
const teamProgress = ref<TeamProgressItem[]>([])
// 个人学习热力图原始数据
const heatmap = ref<{ days: { date: string; minutes: number; count: number }[]; total_minutes: number; streak: number } | null>(null)
/** 到期待复习节点 */
type DueReview = {
  /** 所属路线图 ID */
  roadmap_id: string
  /** 所属路线图标题 */
  roadmap_title: string
  /** 节点 ID */
  node_id: string
  /** 节点标题 */
  node_title: string
  /** 难度：必学 / 进阶 / 实战 / 源码精读 */
  difficulty: string
  /** 间隔复习阶段 */
  review_stage: number
  /** 下次复习时间 */
  next_review_at: string
}
// 到期待复习节点列表
const dueReviews = ref<DueReview[]>([])
// 正在提交复习评分的节点 ID
const reviewingId = ref('')
// 详情展示模式：列表 / 拓扑图 / 时间轴
const displayMode = ref<'list' | 'graph' | 'timeline'>('list')
// 每周学习目标分钟数，默认读取本地存储
const weeklyGoalMin = ref<number>(Number(localStorage.getItem('roadmap_weekly_goal_min') || 180) || 180)
/** 热力图可选周数范围 */
type HeatRangeWeeks = 12 | 26 | 52

/** 热力图单日格子 */
type HeatCell = {
  /** 日期 YYYY-MM-DD */
  date: string
  /** 星期名称 */
  weekday: string
  /** 热力强度等级 0-4 */
  level: 0 | 1 | 2 | 3 | 4
  /** 当日学习分钟数 */
  minutes: number
  /** 当日打卡次数 */
  count: number
  /** 是否为未来日期 */
  isFuture: boolean
  /** 是否为今天 */
  isToday: boolean
}

/** 热力图单周数据 */
type HeatWeek = {
  /** 周序号 */
  index: number
  /** 该周展示的月份标签，空表示不显示 */
  monthLabel: string
  /** 该周 7 天格子 */
  cells: HeatCell[]
}

// 热力图周数选项
const heatRangeOptions = computed<{ weeks: HeatRangeWeeks; label: string }[]>(() => [
  { weeks: 12, label: t('roadmap.heatmap.ranges.w12') },
  { weeks: 26, label: t('roadmap.heatmap.ranges.w26') },
  { weeks: 52, label: t('roadmap.heatmap.ranges.w52') },
])

// 热力图左侧短星期标签，空串用于对齐占位
const weekdayShortLabels = computed(() => [
  t('roadmap.heatmap.weekdayShort.mon'),
  '',
  t('roadmap.heatmap.weekdayShort.wed'),
  '',
  t('roadmap.heatmap.weekdayShort.fri'),
  '',
  '',
])
// 热力图完整星期名称
const weekdayNames = computed(() => [
  t('roadmap.heatmap.weekdayFull.mon'),
  t('roadmap.heatmap.weekdayFull.tue'),
  t('roadmap.heatmap.weekdayFull.wed'),
  t('roadmap.heatmap.weekdayFull.thu'),
  t('roadmap.heatmap.weekdayFull.fri'),
  t('roadmap.heatmap.weekdayFull.sat'),
  t('roadmap.heatmap.weekdayFull.sun'),
])
// 热力图强度等级对应提示文案
const heatLevelTitles = computed<Record<0 | 1 | 2 | 3 | 4, string>>(() => ({
  0: t('roadmap.heatmap.levels.l0'),
  1: t('roadmap.heatmap.levels.l1'),
  2: t('roadmap.heatmap.levels.l2'),
  3: t('roadmap.heatmap.levels.l3'),
  4: t('roadmap.heatmap.levels.l4'),
}))

/**
 * 将日期格式化为本地 YYYY-MM-DD
 * @param dt 日期对象
 * @returns 本地日期字符串
 */
function formatLocalDate(dt: Date): string {
  const y = dt.getFullYear()
  const m = String(dt.getMonth() + 1).padStart(2, '0')
  const d = String(dt.getDate()).padStart(2, '0')
  return `${y}-${m}-${d}`
}

// 热力图详情展开开关
const heatmapOpen = ref(false)
// 当前热力图展示周数
const heatmapWeeks = ref<HeatRangeWeeks>(52)
// 当前悬停的热力图格子
const hoveredHeatCell = ref<HeatCell | null>(null)
// 总览搜索关键词
const searchQuery = ref('')
// 总览状态筛选
const statusFilter = ref<RoadmapStatusKey>('all')
// 新建路线图输入栏开关
const createOpen = ref(false)
// 新建路线图输入框引用
const createInputRef = ref<HTMLInputElement | null>(null)
// 新建阶段表单开关
const stageFormOpen = ref(false)
// 新建节点表单开关
const nodeFormOpen = ref(false)
// 编辑路线图信息表单开关
const roadmapEditOpen = ref(false)
// 路线图信息保存中
const roadmapEditSaving = ref(false)
// 编辑中的路线图标题
const editRoadmapTitle = ref('')
// 编辑中的路线图简介
const editRoadmapDesc = ref('')
// 当前正在编辑的阶段 ID
const editingStageId = ref<string | null>(null)
// 阶段编辑保存中
const stageEditSaving = ref(false)
// 编辑中的阶段标题
const editStageTitle = ref('')
// 编辑中的阶段说明
const editStageDesc = ref('')
// 编辑中的阶段预估学时
const editStageHours = ref<number | string>('')
// 当前正在编辑的节点 ID
const editingNodeId = ref<string | null>(null)
// 节点编辑保存中
const nodeEditSaving = ref(false)
// 编辑中的节点标题
const editNodeTitle = ref('')
// 编辑中的节点所属阶段 ID（空表示未分阶段）
const editNodeStage = ref('')
// 编辑中的节点难度
const editNodeDiff = ref<'required' | 'advanced' | 'project' | 'source_code'>('required')
// 编辑中的节点预估学时
const editNodeHours = ref<number | string>('')
// 编辑中的节点学习目标 Markdown
const editNodeGoal = ref('')
// 编辑中的节点外部参考链接列表
const editNodeResources = ref<{ title: string; url: string }[]>([])
// 各阶段折叠状态
const collapsedStages = ref<Record<string, boolean>>({})

// 当前选中节点 ID
const selectedNodeId = ref<string | null>(null)
// 当前选中节点的笔记列表
const nodeNotes = ref<NodeNoteSummary[]>([])
// 节点笔记加载中
const nodeNotesLoading = ref(false)
// 节点笔记加载错误
const nodeNotesError = ref('')
// 节点笔记请求序号，用于丢弃过期响应
let nodeNotesToken = 0

// 自测卡片开关
const quizOpen = ref(false)
// 自测卡片是否放大
const quizExpanded = ref(false)
// 当前自测对应节点
const quizNode = ref<NodeView | null>(null)
// 当前节点自测历史
const quizRecords = ref<QuizRecordItem[]>([])
// 当前选中的自测记录 ID，draft 表示生成中草稿
const quizSelectedId = ref<string | null>(null)
// 正在流式生成的自测草稿
const quizDraft = ref('')
// 自测错误提示
const quizError = ref('')
// 自测生成中
const quizBusy = ref(false)
// 自测历史加载中
const quizLoadingList = ref(false)
// 自测卡片 DOM 引用
const quizCardRef = ref<HTMLElement | null>(null)
// 自测流式请求中止控制器
let quizAbort: AbortController | null = null
// 自测历史请求序号，用于丢弃过期响应
let quizListToken = 0

// 当前选中的已保存自测记录
const activeQuizRecord = computed(() =>
  quizSelectedId.value && quizSelectedId.value !== 'draft'
    ? quizRecords.value.find((r) => r.id === quizSelectedId.value) ?? null
    : null,
)

// 自测卡片当前展示文本
const quizDisplayText = computed(() => {
  if (quizSelectedId.value === 'draft') return quizDraft.value
  return activeQuizRecord.value?.content_md ?? ''
})

// 自测节点难度与预估学时摘要
const quizNodeMeta = computed(() => {
  const n = quizNode.value
  if (!n) return ''
  const parts = [diffLabels.value[n.difficulty] || n.difficulty]
  if (n.estimated_hours) parts.push(`${n.estimated_hours}h`)
  return parts.join(' · ')
})

// 页面级错误提示
const error = ref('')
// 页面级成功或同步提示
const notice = ref('')
// 导入路线图弹窗开关
const importOpen = ref(false)

// 新建路线图标题
const newRMTitle = ref('')
// 新建阶段标题
const newStageTitle = ref('')
// 新建节点标题
const newNodeTitle = ref('')
// 新建节点所属阶段 ID，空表示未分阶段
const newNodeStage = ref('')
// 新建节点难度
const newNodeDiff = ref<'required' | 'advanced' | 'project' | 'source_code'>('required')
// 新建节点预估学时
const newNodeHours = ref<number | undefined>(2)
// 新建节点外部参考链接
const newNodeURL = ref('')

// 打卡表单开关
const checkinOpen = ref(false)
// 本次打卡关联节点 ID，空表示路线图级打卡
const checkinNodeId = ref<string | null>(null)
// 本次打卡学习分钟数
const checkinMinutes = ref(45)
// 本次打卡产出链接
const checkinArtifact = ref('')
// 本次打卡反思 Markdown
const checkinReflection = ref('')
// 打卡后是否同时保存为笔记
const checkinSaveNote = ref(false)
// 保存笔记后是否同步为文档
const checkinSyncDoc = ref(false)
// 打卡同步文档类型
const checkinSyncDocType = ref<'blog' | 'rfc' | 'tech_doc' | 'faq'>('tech_doc')

// 笔记弹窗开关
const notesModalOpen = ref(false)
// 打开笔记弹窗时预选节点
const notesInitialNodeId = ref<string | null>(null)
// 打开笔记弹窗时预选笔记
const notesInitialNoteId = ref<string | null>(null)

// 文档类型短标签
const docTypeShortLabels = computed<Record<string, string>>(() => ({
  blog: t('roadmap.docTypes.blog.short'),
  rfc: t('roadmap.docTypes.rfc.short'),
  tech_doc: t('roadmap.docTypes.tech_doc.short'),
  faq: t('roadmap.docTypes.faq.short'),
}))

// 节点难度文案
const diffLabels = computed<Record<string, string>>(() => ({
  required: t('roadmap.difficulty.required'),
  advanced: t('roadmap.difficulty.advanced'),
  project: t('roadmap.difficulty.project'),
  source_code: t('roadmap.difficulty.source_code'),
}))

// 节点进度状态文案
const statusLabels = computed<Record<string, string>>(() => ({
  todo: t('roadmap.status.todo'),
  learning: t('roadmap.status.learning'),
  mastered: t('roadmap.status.mastered'),
  review: t('roadmap.status.review'),
}))

// 总览筛选选项
const filterOptions = computed<{ key: RoadmapStatusKey; label: string }[]>(() => [
  { key: 'all', label: t('common.actions.all') },
  { key: 'learning', label: t('roadmap.cardStatus.learning') },
  { key: 'todo', label: t('roadmap.cardStatus.todo') },
  { key: 'done', label: t('roadmap.cardStatus.done') },
])

/**
 * 将 Markdown 渲染为消毒后的 HTML
 * @param raw 原始 Markdown
 * @returns 可安全插入的 HTML
 */
function renderMarkdown(raw?: string | null): string {
  const src = (raw || '').trim()
  if (!src) return ''
  const parsed = marked.parse(src, { async: false, breaks: true, gfm: true })
  return sanitizeHtml(typeof parsed === 'string' ? parsed : '')
}

/**
 * 去掉 Markdown 标记，得到纯文本摘要
 * @param raw 原始 Markdown
 * @returns 纯文本
 */
function stripMarkdown(raw?: string | null): string {
  const src = (raw || '').trim()
  if (!src) return ''
  return src
    .replace(/\[([^\]]+)\]\((?:[^)]+)\)/g, '$1')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/\*\*([^*]+)\*\*/g, '$1')
    .replace(/__([^_]+)__/g, '$1')
    .replace(/~~([^~]+)~~/g, '$1')
    .replace(/\*([^*]+)\*/g, '$1')
    .replace(/^\s*(?:#+|>|[-+*])\s+/gm, '')
    .replace(/\s+/g, ' ')
    .trim()
}

/**
 * 仅允许 http/https 外链，非法地址返回 null
 * @param raw 原始 URL
 * @returns 安全 URL 或 null
 */
function safeExternalUrl(raw?: string): string | null {
  if (!raw) return null
  try {
    const u = new URL(raw)
    if (u.protocol === 'http:' || u.protocol === 'https:') return u.toString()
  } catch {
    return null
  }
  return null
}

/**
 * 计算路线图卡片掌握百分比
 * @param rm 路线图摘要
 * @returns 0-100 的整数百分比
 */
function cardPct(rm: RoadmapSummary): number {
  if (!rm.node_count) return 0
  return Math.round((rm.mastered_count / rm.node_count) * 100)
}

/**
 * 根据掌握进度计算总览卡片状态
 * @param rm 路线图摘要
 * @returns 状态键与展示文案
 */
function cardStatus(rm: RoadmapSummary): { key: 'todo' | 'learning' | 'done'; label: string } {
  if (rm.node_count > 0 && rm.mastered_count >= rm.node_count) {
    return { key: 'done', label: t('roadmap.cardStatus.done') }
  }
  if (rm.mastered_count > 0) {
    return { key: 'learning', label: t('roadmap.cardStatus.learning') }
  }
  return { key: 'todo', label: t('roadmap.cardStatus.todo') }
}

/**
 * 将更新时间格式化为相对时间或日期
 * @param iso ISO 时间字符串
 * @returns 本地化时间文案
 */
function formatUpdatedAt(iso?: string): string {
  if (!iso) return ''
  const dt = new Date(iso)
  if (Number.isNaN(dt.getTime())) return ''
  const diffMin = Math.floor((Date.now() - dt.getTime()) / 60000)
  if (diffMin >= 0 && diffMin < 1) return t('roadmap.time.justNow')
  if (diffMin >= 1 && diffMin < 60) return t('roadmap.time.minutesAgo', { count: diffMin })
  const diffHour = Math.floor(diffMin / 60)
  if (diffHour >= 1 && diffHour < 24) return t('roadmap.time.hoursAgo', { count: diffHour })
  const diffDay = Math.floor(diffHour / 24)
  if (diffDay >= 1 && diffDay < 7) return t('roadmap.time.daysAgo', { count: diffDay })
  return formatDate(dt, { year: 'numeric', month: '2-digit', day: '2-digit' })
}

/**
 * 计算团队成员掌握百分比
 * @param m 成员进度
 * @returns 0-100 的整数百分比
 */
function memberPct(m: TeamProgressItem): number {
  if (!m.total_nodes) return 0
  return Math.round((m.mastered_count / m.total_nodes) * 100)
}

/**
 * 取成员展示名首字母作为头像占位
 * @param name 展示名
 * @returns 大写首字母，空名时返回 ?
 */
function memberInitial(name: string): string {
  return (name.trim()[0] || '?').toUpperCase()
}

// 最近 7 天累计学习分钟数
const thisWeekMinutes = computed(() => {
  const days = heatmap.value?.days ?? []
  const cutoff = new Date()
  cutoff.setDate(cutoff.getDate() - 6)
  const cutKey = formatLocalDate(cutoff)
  return days.filter((d) => d.date >= cutKey).reduce((acc, d) => acc + d.minutes, 0)
})

// 本周学习时长相对周目标的完成百分比
const weeklyPct = computed(() => {
  if (!weeklyGoalMin.value) return 0
  return Math.min(100, Math.round((thisWeekMinutes.value / weeklyGoalMin.value) * 100))
})

// 按搜索词和状态过滤后的路线图列表
const filteredRoadmaps = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  return roadmaps.value.filter((rm) => {
    const st = cardStatus(rm).key
    if (statusFilter.value !== 'all' && st !== statusFilter.value) return false
    if (!q) return true
    const inTitle = rm.title.toLowerCase().includes(q)
    const inDesc = stripMarkdown(rm.description).toLowerCase().includes(q)
    return inTitle || inDesc
  })
})

// 当前路线图全部节点（含未分阶段）
const allGraphNodes = computed(() => {
  if (!detail.value) return []
  return [...detail.value.stages.flatMap((s) => s.nodes), ...detail.value.unstaged_nodes]
})

// 当前选中节点对象
const selectedNode = computed(() =>
  selectedNodeId.value
    ? allGraphNodes.value.find((n) => n.id === selectedNodeId.value) ?? null
    : null,
)

// 笔记弹窗可选节点列表
const noteNodeOptions = computed(() => {
  if (!detail.value) return []
  const out: { id: string; title: string; stageTitle?: string }[] = []
  for (const st of detail.value.stages) {
    for (const n of st.nodes) {
      out.push({ id: n.id, title: n.title, stageTitle: st.title })
    }
  }
  for (const n of detail.value.unstaged_nodes) {
    out.push({ id: n.id, title: n.title })
  }
  return out
})

// 当前路线图整体掌握百分比
const progressPct = computed(() => {
  if (!detail.value || detail.value.total_nodes === 0) return 0
  return Math.round((detail.value.mastered_nodes / detail.value.total_nodes) * 100)
})

// 当前路线图详情
const detailStatus = computed(() => {
  if (!detail.value) return { key: 'todo' as const, label: t('roadmap.cardStatus.todo') }
  if (detail.value.total_nodes > 0 && detail.value.mastered_nodes >= detail.value.total_nodes) {
    return { key: 'done' as const, label: t('roadmap.cardStatus.done') }
  }
  if (detail.value.mastered_nodes > 0) {
    return { key: 'learning' as const, label: t('roadmap.cardStatus.learning') }
  }
  return { key: 'todo' as const, label: t('roadmap.cardStatus.todo') }
})

// 详情页阶段分组，末尾可附加未分阶段区块
const nodeSections = computed<NodeSectionGroup[]>(() => {
  if (!detail.value) return []
  const list: NodeSectionGroup[] = detail.value.stages.map((st) => ({
    id: st.id,
    title: st.title,
    description: st.description,
    estimated_hours: st.estimated_hours,
    isUnstaged: false,
    nodes: st.nodes,
  }))
  if (detail.value.unstaged_nodes.length) {
    list.push({
      id: '__unstaged__',
      title: t('roadmap.node.unstagedTitle'),
      description: null,
      estimated_hours: null,
      isUnstaged: true,
      nodes: detail.value.unstaged_nodes,
    })
  }
  return list
})

// 按周展开的热力图格子
const heatWeekGrid = computed<HeatWeek[]>(() => {
  const map = new Map((heatmap.value?.days ?? []).map((d) => [d.date, d]))
  const now = new Date()
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate())
  const todayKey = formatLocalDate(today)
  const offsetFromMonday = (today.getDay() + 6) % 7
  const currentMonday = new Date(today)
  currentMonday.setDate(today.getDate() - offsetFromMonday)

  const totalWeeks = heatmapWeeks.value
  const startMonday = new Date(currentMonday)
  startMonday.setDate(currentMonday.getDate() - (totalWeeks - 1) * 7)

  const weeks: HeatWeek[] = []
  let prevMonth = -1
  let lastLabeledIdx = -99

  for (let w = 0; w < totalWeeks; w++) {
    const weekMonday = new Date(startMonday)
    weekMonday.setDate(startMonday.getDate() + w * 7)
    const month = weekMonday.getMonth()
    let monthLabel = ''
    if (month !== prevMonth) {
      const nextMonday = new Date(weekMonday)
      nextMonday.setDate(weekMonday.getDate() + 7)
      const isEdgeOverlap = w === 0 && nextMonday.getMonth() !== month
      if (!isEdgeOverlap && w - lastLabeledIdx >= 2) {
        monthLabel = formatDate(weekMonday, { month: 'short' })
        lastLabeledIdx = w
      }
      prevMonth = month
    }

    const cells: HeatCell[] = []
    for (let d = 0; d < 7; d++) {
      const dt = new Date(weekMonday)
      dt.setDate(weekMonday.getDate() + d)
      const key = formatLocalDate(dt)
      const entry = map.get(key)
      const minutes = entry?.minutes || 0
      const count = entry?.count || 0
      const level: 0 | 1 | 2 | 3 | 4 = minutes === 0 ? 0 : minutes < 30 ? 1 : minutes < 60 ? 2 : minutes < 120 ? 3 : 4
      cells.push({
        date: key,
        weekday: weekdayNames.value[d],
        level,
        minutes,
        count,
        isFuture: dt > today,
        isToday: key === todayKey,
      })
    }
    weeks.push({ index: w, monthLabel, cells })
  }
  return weeks
})

// 个人学习热力图原始数据
const heatmapStats = computed(() => {
  let totalMinutes = 0
  let activeDays = 0
  let maxMinutes = 0
  for (const w of heatWeekGrid.value) {
    for (const c of w.cells) {
      if (c.isFuture) continue
      totalMinutes += c.minutes
      if (c.minutes > 0 || c.count > 0) activeDays++
      if (c.minutes > maxMinutes) maxMinutes = c.minutes
    }
  }
  return { totalMinutes, activeDays, maxMinutes }
})

/**
 * 统计一组节点的掌握进度
 * @param nodes 节点列表
 * @returns 已掌握数、总数与百分比
 */
function sectionProgress(nodes: NodeView[]) {
  const total = nodes.length
  const done = nodes.filter((n) => n.progress_status === 'mastered').length
  const pct = total ? Math.round((done / total) * 100) : 0
  return { done, total, pct }
}

/**
 * 切换指定阶段的折叠状态
 * @param stageId 阶段 ID
 * @returns void
 */
function toggleStageCollapse(stageId: string) {
  collapsedStages.value = {
    ...collapsedStages.value,
    [stageId]: !collapsedStages.value[stageId],
  }
}

/**
 * 将每周学习目标钳制到合法范围并写入本地存储
 * @returns void
 */
function saveWeeklyGoal() {
  const val = Math.max(15, Math.min(2400, Number(weeklyGoalMin.value) || 180))
  weeklyGoalMin.value = val
  localStorage.setItem('roadmap_weekly_goal_min', String(val))
}

/**
 * 清空总览搜索词并恢复全部状态筛选
 * @returns void
 */
function resetFilters() {
  searchQuery.value = ''
  statusFilter.value = 'all'
}

/**
 * 展开新建路线图输入栏并聚焦输入框
 * @returns Promise<void>
 */
async function openCreatePanel() {
  createOpen.value = true
  await nextTick()
  createInputRef.value?.focus()
}

/**
 * 打开新建节点表单，并预填所属阶段
 * @param stageId 阶段 ID，未分阶段时为 __unstaged__
 * @returns void
 */
function openNodeFormForStage(stageId: string) {
  newNodeStage.value = stageId === '__unstaged__' ? '' : stageId
  nodeFormOpen.value = true
  stageFormOpen.value = false
  roadmapEditOpen.value = false
}

/**
 * 切换新建阶段表单，打开时关闭节点与路线图编辑表单
 * @returns void
 */
function toggleStageForm() {
  stageFormOpen.value = !stageFormOpen.value
  if (stageFormOpen.value) {
    nodeFormOpen.value = false
    roadmapEditOpen.value = false
  }
}

/**
 * 切换新建节点表单，打开时关闭阶段与路线图编辑表单
 * @returns void
 */
function toggleNodeForm() {
  nodeFormOpen.value = !nodeFormOpen.value
  if (nodeFormOpen.value) {
    stageFormOpen.value = false
    roadmapEditOpen.value = false
  }
}

/**
 * 切换路线图信息编辑表单，打开时回填当前标题与简介
 * @returns void
 */
function toggleRoadmapEdit() {
  if (!detail.value) return
  if (roadmapEditOpen.value) {
    roadmapEditOpen.value = false
    return
  }
  editRoadmapTitle.value = detail.value.title
  editRoadmapDesc.value = detail.value.description ?? ''
  roadmapEditOpen.value = true
  stageFormOpen.value = false
  nodeFormOpen.value = false
}

/**
 * 打开指定阶段的内联编辑表单
 * @param sec 阶段分组数据
 * @returns void
 */
function openStageEdit(sec: NodeSectionGroup) {
  if (sec.isUnstaged) return
  if (editingStageId.value === sec.id) {
    closeStageEdit()
    return
  }
  editingStageId.value = sec.id
  editStageTitle.value = sec.title
  editStageDesc.value = sec.description ?? ''
  editStageHours.value = sec.estimated_hours ?? ''
  editingNodeId.value = null
}

/**
 * 关闭阶段编辑表单
 * @returns void
 */
function closeStageEdit() {
  editingStageId.value = null
  editStageTitle.value = ''
  editStageDesc.value = ''
  editStageHours.value = ''
}

/**
 * 打开指定节点的内联编辑表单
 * @param node 节点数据
 * @returns void
 */
function openNodeEdit(node: NodeView) {
  if (editingNodeId.value === node.id) {
    closeNodeEdit()
    return
  }
  editingNodeId.value = node.id
  editNodeTitle.value = node.title
  editNodeStage.value = node.stage_id ?? ''
  editNodeDiff.value = node.difficulty
  editNodeHours.value = node.estimated_hours ?? ''
  editNodeGoal.value = node.goal_md ?? ''
  editNodeResources.value = (node.external_resources ?? []).map((r) => ({
    title: r.title ?? '',
    url: r.url ?? '',
  }))
  editingStageId.value = null
}

/**
 * 关闭节点编辑表单
 * @returns void
 */
function closeNodeEdit() {
  editingNodeId.value = null
  editNodeTitle.value = ''
  editNodeStage.value = ''
  editNodeDiff.value = 'required'
  editNodeHours.value = ''
  editNodeGoal.value = ''
  editNodeResources.value = []
}

/**
 * 在节点编辑表单中新增一条空外部链接输入行
 * @returns void
 */
function addEditNodeResource() {
  editNodeResources.value.push({ title: '', url: '' })
}

/**
 * 从节点编辑表单中移除指定索引的外部链接行
 * @param index 链接行索引
 * @returns void
 */
function removeEditNodeResource(index: number) {
  editNodeResources.value.splice(index, 1)
}

/**
 * 清空详情页状态并关闭相关浮层，回到总览前调用
 * @returns void
 */
function resetDetailState() {
  activeId.value = null
  detail.value = null
  detailLoading.value = false
  checkins.value = []
  teamProgress.value = []
  displayMode.value = 'list'
  stageFormOpen.value = false
  nodeFormOpen.value = false
  roadmapEditOpen.value = false
  closeStageEdit()
  closeNodeEdit()
  collapsedStages.value = {}
  closeNodePanel()
  notesModalOpen.value = false
  notesInitialNodeId.value = null
  notesInitialNoteId.value = null
  checkinOpen.value = false
  checkinNodeId.value = null
  checkinShareToRoadmap.value = false
}

/**
 * 返回总览并重新加载列表
 * @returns Promise<void>
 */
async function backToOverview() {
  resetDetailState()
  await loadList()
}

/**
 * 加载当前空间路线图列表与个人热力图
 * @returns Promise<void>
 */
async function loadList() {
  if (!props.spaceId) return
  listLoading.value = true
  error.value = ''
  try {
    const [rms, hm] = await Promise.all([
      api<RoadmapSummary[]>(`/api/v1/spaces/${props.spaceId}/roadmaps`),
      api<{ days: { date: string; minutes: number; count: number }[]; total_minutes: number; streak: number }>('/api/v1/checkins/heatmap'),
    ])
    roadmaps.value = rms
    heatmap.value = hm
    if (activeId.value && !roadmaps.value.some((r) => r.id === activeId.value)) {
      resetDetailState()
    }
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.panel.errors.loadList')
  } finally {
    listLoading.value = false
  }
}

/**
 * 打开指定路线图详情，并并行加载打卡与团队进度
 * @param id 路线图 ID
 * @returns Promise<void>
 */
async function openRoadmap(id: string) {
  const switching = activeId.value !== id
  activeId.value = id
  error.value = ''
  if (switching) {
    detail.value = null
    detailLoading.value = true
    displayMode.value = 'list'
    stageFormOpen.value = false
    nodeFormOpen.value = false
    roadmapEditOpen.value = false
    closeStageEdit()
    closeNodeEdit()
    collapsedStages.value = {}
    closeNodePanel()
    checkinOpen.value = false
  }
  try {
    const scope = isCurrentTeamSpace.value ? checkinScope.value : 'mine'
    const [d, c, tp] = await Promise.all([
      api<RoadmapDetail>(`/api/v1/roadmaps/${id}`),
      api<CheckinView[]>(`/api/v1/checkins?roadmap_id=${id}&scope=${scope}`),
      api<TeamProgressItem[]>(`/api/v1/roadmaps/${id}/team-progress`).catch(() => []),
    ])
    if (activeId.value !== id) return
    detail.value = d
    checkins.value = c
    teamProgress.value = tp
    if (selectedNodeId.value && !allGraphNodes.value.some((n) => n.id === selectedNodeId.value)) {
      closeNodePanel()
    }
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.panel.errors.loadDetail')
  } finally {
    detailLoading.value = false
  }
}

/**
 * 导入完成后刷新列表并打开新路线图
 * @param id 新路线图 ID
 * @param warning 可选警告文案
 * @returns Promise<void>
 */
async function onRoadmapImported(id: string, warning?: string) {
  notice.value = warning || ''
  createOpen.value = false
  await loadList()
  await openRoadmap(id)
}

/**
 * 将路线图复制到当前空间并打开副本
 * @param id 源路线图 ID
 * @returns Promise<void>
 */
async function forkRoadmap(id: string) {
  error.value = ''
  try {
    const res = await api<{ id: string }>(`/api/v1/roadmaps/${id}/fork`, {
      method: 'POST',
      body: JSON.stringify({ space_id: props.spaceId }),
    })
    await loadList()
    await openRoadmap(res.id)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.panel.errors.fork')
  }
}

/**
 * 按标题创建路线图并进入详情
 * @returns Promise<void>
 */
async function createRoadmap() {
  const title = newRMTitle.value.trim()
  if (!title) return
  error.value = ''
  try {
    const created = await api<RoadmapSummary>(`/api/v1/spaces/${props.spaceId}/roadmaps`, {
      method: 'POST',
      body: JSON.stringify({ title }),
    })
    newRMTitle.value = ''
    createOpen.value = false
    await loadList()
    await openRoadmap(created.id)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.panel.errors.create')
  }
}

/**
 * 确认后删除路线图，若正在查看则回到总览
 * @param id 路线图 ID
 * @returns Promise<void>
 */
async function deleteRoadmap(id: string) {
  const title = detail.value?.id === id ? detail.value.title : roadmaps.value.find((r) => r.id === id)?.title
  const confirmed = await confirmDialog({
    title: t('roadmap.panel.deleteDialogTitle'),
    message: title
      ? t('roadmap.panel.deleteDialogMessage', { title })
      : t('roadmap.panel.deleteDialogMessageFallback'),
    detail: t('roadmap.panel.deleteDialogDetail'),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  if (!confirmed) return
  error.value = ''
  try {
    await api(`/api/v1/roadmaps/${id}`, { method: 'DELETE' })
    if (activeId.value === id) {
      resetDetailState()
    }
    await loadList()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.panel.errors.delete')
  }
}

/**
 * 保存当前路线图标题与简介修改
 * @returns Promise<void>
 */
async function saveRoadmapEdit() {
  if (!activeId.value || !editRoadmapTitle.value.trim() || roadmapEditSaving.value) return
  roadmapEditSaving.value = true
  error.value = ''
  try {
    await api(`/api/v1/roadmaps/${activeId.value}`, {
      method: 'PATCH',
      body: JSON.stringify({
        title: editRoadmapTitle.value.trim(),
        description: editRoadmapDesc.value.trim(),
      }),
    })
    roadmapEditOpen.value = false
    await openRoadmap(activeId.value)
    await loadList()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.panel.errors.update')
  } finally {
    roadmapEditSaving.value = false
  }
}

/**
 * 在当前路线图下新建阶段
 * @returns Promise<void>
 */
async function createStage() {
  if (!activeId.value || !newStageTitle.value.trim()) return
  error.value = ''
  try {
    await api(`/api/v1/roadmaps/${activeId.value}/stages`, {
      method: 'POST',
      body: JSON.stringify({ title: newStageTitle.value.trim(), sort_order: (detail.value?.stages.length ?? 0) * 10 }),
    })
    newStageTitle.value = ''
    stageFormOpen.value = false
    await openRoadmap(activeId.value)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.panel.errors.createStage')
  }
}

/**
 * 保存阶段标题、说明与预估学时修改
 * @returns Promise<void>
 */
async function saveStageEdit() {
  if (!activeId.value || !editingStageId.value || !editStageTitle.value.trim() || stageEditSaving.value) return
  stageEditSaving.value = true
  error.value = ''
  try {
    const payload: Record<string, unknown> = {
      title: editStageTitle.value.trim(),
      description: editStageDesc.value.trim(),
    }
    const parsedHours = Number(editStageHours.value)
    if (editStageHours.value !== '' && Number.isFinite(parsedHours) && parsedHours >= 0) {
      payload.estimated_hours = parsedHours
    }
    await api(`/api/v1/roadmaps/${activeId.value}/stages/${editingStageId.value}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    })
    closeStageEdit()
    await openRoadmap(activeId.value)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.panel.errors.updateStage')
  } finally {
    stageEditSaving.value = false
  }
}

/**
 * 确认后删除指定阶段，阶段下节点将保留并移入未分阶段
 * @param sec 阶段分组数据
 * @returns Promise<void>
 */
async function deleteStage(sec: NodeSectionGroup) {
  if (!activeId.value || sec.isUnstaged) return
  const confirmed = await confirmDialog({
    title: t('roadmap.node.deleteStageDialogTitle'),
    message: t('roadmap.node.deleteStageDialogMessage', { title: sec.title }),
    detail: t('roadmap.node.deleteStageDialogDetail'),
    confirmText: t('common.actions.confirmDelete'),
    tone: 'danger',
  })
  if (!confirmed) return
  error.value = ''
  try {
    await api(`/api/v1/roadmaps/${activeId.value}/stages/${sec.id}`, { method: 'DELETE' })
    if (editingStageId.value === sec.id) closeStageEdit()
    await openRoadmap(activeId.value)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.panel.errors.deleteStage')
  }
}

/**
 * 在当前路线图下新建节点
 * @returns Promise<void>
 */
async function createNode() {
  if (!activeId.value || !newNodeTitle.value.trim()) return
  error.value = ''
  try {
    const ext = newNodeURL.value.trim() ? [{ title: t('roadmap.node.refLinkDefault'), url: newNodeURL.value.trim() }] : []
    await api(`/api/v1/roadmaps/${activeId.value}/nodes`, {
      method: 'POST',
      body: JSON.stringify({
        stage_id: newNodeStage.value || null,
        title: newNodeTitle.value.trim(),
        difficulty: newNodeDiff.value,
        estimated_hours: newNodeHours.value ?? null,
        external_resources: ext,
      }),
    })
    newNodeTitle.value = ''
    newNodeURL.value = ''
    nodeFormOpen.value = false
    await openRoadmap(activeId.value)
    await loadList()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.panel.errors.createNode')
  }
}

/**
 * 保存节点标题、所属阶段、难度、预估学时、学习目标与外部链接修改
 * @returns Promise<void>
 */
async function saveNodeEdit() {
  if (!activeId.value || !editingNodeId.value || !editNodeTitle.value.trim() || nodeEditSaving.value) return
  nodeEditSaving.value = true
  error.value = ''
  try {
    const ext = editNodeResources.value
      .map((r) => ({ title: r.title.trim(), url: r.url.trim() }))
      .filter((r) => r.url.length > 0)
      .map((r) => ({ title: r.title || t('roadmap.node.refLinkDefault'), url: r.url }))
    const payload: Record<string, unknown> = {
      title: editNodeTitle.value.trim(),
      goal_md: editNodeGoal.value.trim(),
      difficulty: editNodeDiff.value,
      external_resources: ext,
    }
    if (editNodeStage.value) {
      payload.stage_id = editNodeStage.value
    } else {
      payload.clear_stage_id = true
    }
    const parsedHours = Number(editNodeHours.value)
    if (editNodeHours.value !== '' && Number.isFinite(parsedHours) && parsedHours >= 0) {
      payload.estimated_hours = parsedHours
    }
    await api(`/api/v1/roadmaps/${activeId.value}/nodes/${editingNodeId.value}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    })
    closeNodeEdit()
    await openRoadmap(activeId.value)
    await loadList()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.panel.errors.updateNode')
  } finally {
    nodeEditSaving.value = false
  }
}

/**
 * 更新节点学习进度并刷新详情与列表
 * @param nodeId 节点 ID
 * @param status 目标进度状态
 * @returns Promise<void>
 */
async function updateProgress(nodeId: string, status: string) {
  if (!activeId.value) return
  error.value = ''
  try {
    await api(`/api/v1/roadmaps/${activeId.value}/nodes/${nodeId}/progress`, {
      method: 'PUT',
      body: JSON.stringify({ status }),
    })
    await openRoadmap(activeId.value)
    await loadList()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.panel.errors.updateProgress')
  }
}

/**
 * 删除节点，若当前选中该节点则关闭侧栏
 * @param nodeId 节点 ID
 * @returns Promise<void>
 */
async function deleteNode(nodeId: string) {
  if (!activeId.value) return
  error.value = ''
  try {
    await api(`/api/v1/roadmaps/${activeId.value}/nodes/${nodeId}`, { method: 'DELETE' })
    if (selectedNodeId.value === nodeId || quizNode.value?.id === nodeId) closeNodePanel()
    await openRoadmap(activeId.value)
    await loadList()
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.panel.errors.deleteNode')
  }
}

/**
 * 中止正在进行的自测流式生成
 * @returns void
 */
function stopQuizGeneration() {
  quizAbort?.abort()
  quizAbort = null
  quizBusy.value = false
}

/**
 * 关闭自测卡片并清空自测状态
 * @returns void
 */
function closeQuiz() {
  stopQuizGeneration()
  quizListToken++
  quizOpen.value = false
  quizExpanded.value = false
  quizNode.value = null
  quizRecords.value = []
  quizSelectedId.value = null
  quizDraft.value = ''
  quizError.value = ''
  quizLoadingList.value = false
}

/**
 * 关闭节点侧栏、笔记与自测面板
 * @returns void
 */
function closeNodePanel() {
  nodeNotesToken++
  selectedNodeId.value = null
  nodeNotes.value = []
  nodeNotesError.value = ''
  nodeNotesLoading.value = false
  closeQuiz()
}

// 组件卸载前中止未完成的自测生成
onBeforeUnmount(() => {
  stopQuizGeneration()
})

/**
 * 回写节点笔记数量，保证列表徽章即时更新
 * @param nodeId 节点 ID
 * @param value 最新笔记数
 * @returns void
 */
function setNodeNoteCount(nodeId: string, value: number) {
  if (!detail.value) return
  const allNodes = [
    ...detail.value.unstaged_nodes,
    ...detail.value.stages.flatMap((s) => s.nodes),
  ]
  const found = allNodes.find((n) => n.id === nodeId)
  if (found) {
    found.note_count = Math.max(0, value)
  }
}

/**
 * 生成笔记同步目标的短标签
 * @param sync 同步摘要
 * @returns 展示文案
 */
function noteSyncLabel(sync: NodeNoteSyncSummary): string {
  if (sync.target_kind === 'inbox') return t('roadmap.docTypes.inbox')
  if (sync.target_doc_type && docTypeShortLabels.value[sync.target_doc_type]) {
    return docTypeShortLabels.value[sync.target_doc_type]
  }
  return t('roadmap.docTypes.doc')
}

/**
 * 过滤掉目标已删除的同步记录
 * @param note 笔记摘要
 * @returns 仍有效的同步列表
 */
function activeNoteSyncs(note: NodeNoteSummary): NodeNoteSyncSummary[] {
  return (note.syncs ?? []).filter((s) => !s.target_deleted)
}

/**
 * 拉取指定节点笔记，并用请求序号丢弃过期响应
 * @param roadmapId 路线图 ID
 * @param nodeId 节点 ID
 * @returns Promise<void>
 */
async function fetchNodeNotes(roadmapId: string, nodeId: string) {
  const token = ++nodeNotesToken
  nodeNotesLoading.value = true
  nodeNotesError.value = ''
  try {
    const items = await api<NodeNoteSummary[]>(
      `/api/v1/roadmaps/${roadmapId}/notes?node_id=${encodeURIComponent(nodeId)}`,
    )
    if (token !== nodeNotesToken || activeId.value !== roadmapId || selectedNodeId.value !== nodeId) return
    nodeNotes.value = items
    setNodeNoteCount(nodeId, items.length)
  } catch (err) {
    if (token !== nodeNotesToken) return
    nodeNotesError.value = err instanceof ApiClientError ? err.message : t('roadmap.notes.errors.loadNodeFailed')
  } finally {
    if (token === nodeNotesToken) {
      nodeNotesLoading.value = false
    }
  }
}

/**
 * 选中节点并按需加载笔记与自测历史
 * @param node 目标节点
 * @param options.loadQuiz 是否同时打开自测历史，默认 true
 * @returns Promise<void>
 */
async function selectNode(node: NodeView, options?: { loadQuiz?: boolean }) {
  if (!activeId.value) return
  const roadmapId = activeId.value
  const loadQuiz = options?.loadQuiz !== false
  const switchingNode = selectedNodeId.value !== node.id
  selectedNodeId.value = node.id
  if (switchingNode) {
    nodeNotes.value = []
    nodeNotesError.value = ''
    void fetchNodeNotes(roadmapId, node.id)
  } else if (!nodeNotesLoading.value && !nodeNotes.value.length && (node.note_count ?? 0) > 0) {
    void fetchNodeNotes(roadmapId, node.id)
  }
  if (loadQuiz) {
    await openNodeQuizHistory(node)
  }
}

/**
 * 回写节点自测数量，支持直接赋值或增减
 * @param nodeId 节点 ID
 * @param deltaOrValue 增量或绝对值
 * @returns void
 */
function setNodeQuizCount(nodeId: string, deltaOrValue: { delta?: number; value?: number }) {
  if (!detail.value) return
  const allNodes = [
    ...detail.value.unstaged_nodes,
    ...detail.value.stages.flatMap((s) => s.nodes),
  ]
  const found = allNodes.find((n) => n.id === nodeId)
  if (!found) return
  if (typeof deltaOrValue.value === 'number') {
    found.quiz_count = Math.max(0, deltaOrValue.value)
  } else if (typeof deltaOrValue.delta === 'number') {
    found.quiz_count = Math.max(0, (found.quiz_count ?? 0) + deltaOrValue.delta)
  }
}

/**
 * 格式化自测记录时间
 * @param raw 原始时间字符串
 * @returns 本地化时间
 */
function formatQuizTime(raw: string): string {
  return formatDateTime(raw, {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

/**
 * 拉取节点自测历史并与本地草稿合并
 * @param roadmapId 路线图 ID
 * @param nodeId 节点 ID
 * @param selectLatestIfIdle 空闲时是否自动选中最新记录
 * @returns Promise<void>
 */
async function fetchQuizHistory(roadmapId: string, nodeId: string, selectLatestIfIdle: boolean) {
  const token = ++quizListToken
  quizLoadingList.value = true
  try {
    const items = await api<QuizRecordItem[]>(`/api/v1/roadmaps/${roadmapId}/nodes/${nodeId}/quizzes`)
    if (token !== quizListToken || activeId.value !== roadmapId || quizNode.value?.id !== nodeId) return
    const existingIds = new Set(items.map((x) => x.id))
    const merged = [
      ...quizRecords.value.filter((x) => !existingIds.has(x.id)),
      ...items,
    ].sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime())
    quizRecords.value = merged
    setNodeQuizCount(nodeId, { value: merged.length })
    if (selectLatestIfIdle && !quizSelectedId.value && merged.length) {
      quizSelectedId.value = merged[0].id
    }
  } catch (err) {
    if (token !== quizListToken) return
    if (!quizError.value) {
      quizError.value = err instanceof ApiClientError ? err.message : t('roadmap.quiz.loadHistoryError')
    }
  } finally {
    if (token === quizListToken) {
      quizLoadingList.value = false
    }
  }
}

/**
 * 打开节点自测历史卡片并加载记录
 * @param node 目标节点
 * @returns Promise<void>
 */
async function openNodeQuizHistory(node: NodeView) {
  if (!activeId.value) return
  const switching = quizNode.value?.id !== node.id
  if (switching) {
    stopQuizGeneration()
    quizRecords.value = []
    quizSelectedId.value = null
    quizDraft.value = ''
  }
  quizNode.value = node
  quizError.value = ''
  quizOpen.value = true
  await nextTick()
  if (!quizExpanded.value) {
    quizCardRef.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  }
  await fetchQuizHistory(activeId.value, node.id, true)
}

/**
 * 为节点发起 SSE 自测生成，并实时写入草稿
 * @param node 目标节点
 * @returns Promise<void>
 */
async function generateQuizForNode(node: NodeView) {
  if (!activeId.value) return
  const roadmapId = activeId.value
  const switching = quizNode.value?.id !== node.id
  stopQuizGeneration()
  const ctrl = new AbortController()
  quizAbort = ctrl
  if (switching) {
    quizRecords.value = []
  }
  quizNode.value = node
  quizOpen.value = true
  quizDraft.value = ''
  quizError.value = ''
  quizSelectedId.value = 'draft'
  quizBusy.value = true

  await nextTick()
  if (quizAbort !== ctrl || ctrl.signal.aborted) return
  if (!quizExpanded.value) {
    quizCardRef.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  }

  void fetchQuizHistory(roadmapId, node.id, false)

  try {
    let savedItem: QuizRecordItem | null = null
    await postSSE(
      `/api/v1/roadmaps/${roadmapId}/nodes/${node.id}/quizzes`,
      {},
      ({ event, data }) => {
        if (quizAbort !== ctrl) return
        if (event === 'delta') {
          const payload = data as { content?: string }
          if (payload?.content) quizDraft.value += payload.content
        } else if (event === 'error') {
          const payload = data as { message?: string }
          quizError.value = payload?.message || t('roadmap.quiz.generateError')
        } else if (event === 'done') {
          const payload = data as { quiz?: QuizRecordItem }
          if (payload?.quiz) {
            savedItem = payload.quiz
          }
        }
      },
      ctrl.signal,
    )
    if (quizAbort !== ctrl) return
    if (savedItem) {
      const saved: QuizRecordItem = savedItem
      const next = [saved, ...quizRecords.value.filter((x) => x.id !== saved.id)]
      quizRecords.value = next
      setNodeQuizCount(node.id, { value: next.length })
      if (quizSelectedId.value === 'draft') {
        quizSelectedId.value = saved.id
      }
      quizDraft.value = ''
    } else if (!quizDraft.value.trim() && !quizError.value) {
      quizError.value = t('roadmap.quiz.emptyResponseError')
    }
  } catch (err) {
    if (quizAbort !== ctrl || (err as Error)?.name === 'AbortError') return
    quizError.value = err instanceof ApiClientError ? err.message : t('roadmap.quiz.requestError')
  } finally {
    if (quizAbort === ctrl) {
      quizBusy.value = false
      quizAbort = null
    }
  }
}

/**
 * 确认后选中节点并开始生成自测
 * @param node 目标节点
 * @returns Promise<void>
 */
async function openNodeQuiz(node: NodeView) {
  const existingCount = node.quiz_count ?? 0
  const confirmed = await confirmDialog({
    title: t('roadmap.quiz.confirmGenerateTitle'),
    message: t('roadmap.quiz.confirmGenerateMessage', { title: node.title }),
    detail: existingCount > 0
      ? t('roadmap.quiz.confirmGenerateDetailExisting', { count: existingCount })
      : t('roadmap.quiz.confirmGenerateDetailNew'),
    confirmText: t('roadmap.quiz.confirmGenerateBtn'),
    cancelText: t('common.actions.cancel'),
  })
  if (!confirmed || !activeId.value) return
  if (!allGraphNodes.value.some((n) => n.id === node.id)) return
  await selectNode(node, { loadQuiz: false })
  await generateQuizForNode(node)
}

/**
 * 确认后删除一条自测记录并更新计数
 * @param quizId 自测记录 ID
 * @returns Promise<void>
 */
async function deleteQuizRecord(quizId: string) {
  if (!activeId.value || !quizNode.value) return
  const ok = await confirmDialog({
    title: t('roadmap.quiz.confirmDeleteTitle'),
    message: t('roadmap.quiz.confirmDeleteMessage'),
    confirmText: t('common.actions.delete'),
    tone: 'danger',
  })
  if (!ok) return
  const roadmapId = activeId.value
  const nodeId = quizNode.value.id
  try {
    await api(`/api/v1/roadmaps/${roadmapId}/nodes/${nodeId}/quizzes/${quizId}`, { method: 'DELETE' })
    const next = quizRecords.value.filter((r) => r.id !== quizId)
    quizRecords.value = next
    setNodeQuizCount(nodeId, { value: next.length })
    if (quizSelectedId.value === quizId) {
      quizSelectedId.value = next[0]?.id ?? (quizBusy.value ? 'draft' : null)
    }
  } catch (err) {
    quizError.value = err instanceof ApiClientError ? err.message : t('roadmap.quiz.deleteError')
  }
}

/**
 * 打开打卡表单，可关联到指定节点
 * @param nodeId 节点 ID，空表示路线图级打卡
 * @returns void
 */
function openCheckin(nodeId: string | null) {
  checkinNodeId.value = nodeId
  checkinOpen.value = true
}

/**
 * 打开笔记弹窗，可预选节点或笔记
 * @param nodeId 预选节点 ID
 * @param noteId 预选笔记 ID
 * @returns void
 */
function openNotesModal(nodeId: string | null = null, noteId: string | null = null) {
  notesInitialNodeId.value = nodeId
  notesInitialNoteId.value = noteId
  notesModalOpen.value = true
}

/**
 * 打开笔记弹窗，可预选节点或笔记
 * @param nodeId 预选节点 ID
 * @param noteId 预选笔记 ID
 * @returns void
 */
function openNotesModalForNode(node: NodeView) {
  void selectNode(node)
  openNotesModal(node.id)
}

/**
 * 笔记变更后刷新详情，并在仍选中同一节点时重载笔记
 * @returns Promise<void>
 */
async function onNotesChanged() {
  if (!activeId.value) return
  const roadmapId = activeId.value
  const currentNodeId = selectedNodeId.value
  try {
    detail.value = await api<RoadmapDetail>(`/api/v1/roadmaps/${roadmapId}`)
  } catch {
    // 保持当前视图状态，待下次手动刷新
  }
  if (activeId.value === roadmapId && currentNodeId && selectedNodeId.value === currentNodeId) {
    void fetchNodeNotes(roadmapId, currentNodeId)
  }
}

/**
 * 从笔记弹窗打开文档，并关闭弹窗
 * @param docId 文档 ID
 * @returns void
 */
function onOpenDocFromNotes(docId: string) {
  notesModalOpen.value = false
  emit('openDoc', docId)
}

/**
 * 将打卡转为笔记并打开笔记弹窗
 * @param checkinId 打卡 ID
 * @returns Promise<void>
 */
async function convertCheckinToNote(checkinId: string) {
  if (!activeId.value) return
  error.value = ''
  notice.value = ''
  try {
    const note = await api<{ id: string; node_id: string | null }>(
      `/api/v1/roadmaps/${activeId.value}/notes/from-checkin/${checkinId}`,
      { method: 'POST' },
    )
    await onNotesChanged()
    openNotesModal(note.node_id, note.id)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.checkin.convertError')
  }
}

/**
 * 提交学习打卡，并按选项保存笔记或同步文档
 * @returns Promise<void>
 */
async function submitCheckin() {
  if (!activeId.value) return
  error.value = ''
  notice.value = ''
  try {
    const urls = checkinArtifact.value.trim() ? [checkinArtifact.value.trim()] : []
    const createdCheckin = await api<CheckinView>('/api/v1/checkins', {
      method: 'POST',
      body: JSON.stringify({
        roadmap_id: activeId.value,
        node_id: checkinNodeId.value,
        duration_minutes: Number(checkinMinutes.value) || 0,
        artifact_urls: urls,
        reflection_md: checkinReflection.value,
        visibility: canWriteCurrentTeamSpace.value && checkinShareToRoadmap.value ? 'roadmap' : 'private',
        source_channel: 'web',
      }),
    })
    let createdNote: { id: string; node_id: string | null } | null = null
    if (checkinSaveNote.value) {
      createdNote = await api<{ id: string; node_id: string | null }>(
        `/api/v1/roadmaps/${activeId.value}/notes/from-checkin/${createdCheckin.id}`,
        { method: 'POST' },
      )
      if (checkinSyncDoc.value) {
        try {
          await api(`/api/v1/roadmaps/${activeId.value}/notes/${createdNote.id}/sync`, {
            method: 'POST',
            body: JSON.stringify({
              target_kind: 'document',
              target_space_id: props.spaceId,
              target_doc_type: checkinSyncDocType.value,
              checkin_id: createdCheckin.id,
            }),
          })
          notice.value = t('roadmap.checkin.noticeSynced', {
            docType: docTypeShortLabels.value[checkinSyncDocType.value],
          })
        } catch (syncErr) {
          notice.value = syncErr instanceof ApiClientError
            ? t('roadmap.checkin.noticeSyncFailed', { message: syncErr.message })
            : t('roadmap.checkin.noticeSyncManual')
        }
      } else {
        notice.value = t('roadmap.checkin.noticeSavedNote')
      }
    }
    checkinOpen.value = false
    checkinArtifact.value = ''
    checkinReflection.value = ''
    checkinSaveNote.value = false
    checkinSyncDoc.value = false
    checkinShareToRoadmap.value = false
    await openRoadmap(activeId.value)
    await loadList()
    if (createdNote && createdNote.node_id && selectedNodeId.value === createdNote.node_id && activeId.value) {
      void fetchNodeNotes(activeId.value, createdNote.node_id)
    }
    if (createdNote && !checkinSyncDoc.value) {
      openNotesModal(createdNote.node_id, createdNote.id)
    }
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : t('roadmap.checkin.submitError')
  }
}

// 空间切换时重置详情、筛选并重新加载列表与待复习项
watch(() => props.spaceId, () => {
  resetDetailState()
  checkinScope.value = 'mine'
  createOpen.value = false
  searchQuery.value = ''
  statusFilter.value = 'all'
  void loadList()
})
/**
 * 加载当前空间到期待复习节点
 * @returns Promise<void>
 */
async function loadDueReviews() {
  try {
    const qs = props.spaceId ? `?space_id=${encodeURIComponent(props.spaceId)}` : ''
    dueReviews.value = await api<DueReview[]>(`/api/v1/roadmaps/reviews/due${qs}`)
  } catch {
    dueReviews.value = []
  }
}

/**
 * 提交节点间隔复习评分并刷新待复习列表
 * @param it 待复习项
 * @param rating 复习评分
 * @returns Promise<void>
 */
async function submitNodeReview(it: DueReview, rating: 'again' | 'hard' | 'good' | 'easy') {
  reviewingId.value = it.node_id
  try {
    await api(`/api/v1/roadmaps/${it.roadmap_id}/nodes/${it.node_id}/review`, {
      method: 'POST',
      body: JSON.stringify({ rating }),
    })
    await loadDueReviews()
  } catch (e) {
    error.value = e instanceof ApiClientError ? e.message : t('roadmap.dueReview.submitError')
  } finally {
    reviewingId.value = ''
  }
}

// 挂载后加载路线图列表与待复习节点
onMounted(() => {
  void loadList()
  void loadDueReviews()
})
</script>

<template>
  <div class="rm-wrap">
    <!-- 页面错误提示 -->
    <p v-if="error" class="rm-err">{{ error }}</p>
    <!-- 页面成功或同步提示 -->
    <p v-if="notice" class="rm-notice">
      <span>{{ notice }}</span>
      <button type="button" class="rm-icon-btn" :aria-label="t('roadmap.panel.closeNoticeAria')" @click="notice = ''"><X :size="13" /></button>
    </p>

    <!-- 总览卡片视图 -->
    <template v-if="!activeId">
      <!-- 总览顶部标题与操作栏 -->
      <header class="rm-overview-head">
        <!-- 路线图总览标题与数量角标 -->
        <div class="rm-title-group">
          <span class="rm-title-icon"><MapIcon :size="17" /></span>
          <div class="rm-title-text">
            <h2>{{ t('roadmap.panel.overviewTitle') }}</h2>
            <p class="rm-sub">{{ t('roadmap.panel.overviewSubtitle') }}</p>
          </div>
          <span v-if="roadmaps.length" class="rm-count-pill">{{ roadmaps.length }}</span>
        </div>
        <!-- 顶部主操作按钮组：导入 Markdown 与新建路线 -->
        <div class="rm-head-actions">
          <button type="button" class="ghost" @click="importOpen = true">
            <Upload :size="14" />
            {{ t('roadmap.panel.importMd') }}
          </button>
          <button type="button" class="primary" @click="openCreatePanel">
            <Plus :size="14" />
            {{ t('roadmap.panel.newRoadmap') }}
          </button>
        </div>
      </header>

      <!-- 新建路线图快捷表单 -->
      <section v-if="createOpen" class="rm-create-panel">
        <div class="rm-create-row">
          <input
            ref="createInputRef"
            v-model="newRMTitle"
            :placeholder="t('roadmap.panel.newRoadmapPlaceholder')"
            @keydown.enter="createRoadmap"
            @keydown.escape="createOpen = false"
          />
          <button type="button" class="ghost" @click="createOpen = false">{{ t('common.actions.cancel') }}</button>
          <button type="button" class="primary" :disabled="!newRMTitle.trim()" @click="createRoadmap">{{ t('roadmap.panel.createAndOpen') }}</button>
        </div>
      </section>

      <!-- 到期复习节点提醒卡片 -->
      <section v-if="dueReviews.length" class="rm-due-card">
        <!-- 到期复习卡片头部标题 -->
        <div class="rm-due-head">
          <strong>{{ t('roadmap.dueReview.title', { count: dueReviews.length }) }}</strong>
          <span class="rm-stat-muted">{{ t('roadmap.dueReview.subtitle') }}</span>
        </div>
        <!-- 待复习节点列表与记忆反馈按钮组 -->
        <div class="rm-due-list">
          <div v-for="it in dueReviews" :key="it.node_id" class="rm-due-row">
            <div class="rm-due-info">
              <strong>{{ it.node_title }}</strong>
              <span class="rm-stat-muted">{{ t('roadmap.dueReview.meta', { roadmap: it.roadmap_title, stage: it.review_stage }) }}</span>
            </div>
            <!-- 间隔重复难度评分按钮组 -->
            <div class="rm-due-btns">
              <button type="button" class="ghost" :disabled="reviewingId === it.node_id" @click="submitNodeReview(it, 'again')">{{ t('roadmap.dueReview.again') }}</button>
              <button type="button" class="ghost" :disabled="reviewingId === it.node_id" @click="submitNodeReview(it, 'hard')">{{ t('roadmap.dueReview.hard') }}</button>
              <button type="button" class="ghost" :disabled="reviewingId === it.node_id" @click="submitNodeReview(it, 'good')">{{ t('roadmap.dueReview.good') }}</button>
              <button type="button" class="primary" :disabled="reviewingId === it.node_id" @click="submitNodeReview(it, 'easy')">{{ t('roadmap.dueReview.easy') }}</button>
            </div>
          </div>
        </div>
      </section>

      <!-- 学习统计与打卡热力图卡片 -->
      <section v-if="heatmap" class="rm-stats-card">
        <!-- 连续打卡、累计时长与本周目标摘要栏 -->
        <div class="rm-stats-main">
          <div class="rm-stats-left">
            <span class="rm-streak-badge">
              <Flame :size="14" />
              {{ t('roadmap.heatmap.streakPrefix') }} <strong>{{ heatmap.streak }}</strong> {{ t('roadmap.heatmap.streakUnit') }}
            </span>
            <span class="rm-stat-sep" />
            <span class="rm-stat-muted">{{ t('roadmap.heatmap.totalPrefix') }} <strong>{{ heatmap.total_minutes }}</strong> {{ t('roadmap.heatmap.totalUnit') }}</span>
            <span class="rm-stat-sep" />
            <!-- 本周学习目标内联编辑与进度条 -->
            <div class="rm-weekly-inline">
              <span class="rm-stat-muted">{{ t('roadmap.heatmap.weekPrefix', { minutes: thisWeekMinutes }) }}</span>
              <input
                v-model.number="weeklyGoalMin"
                type="number"
                min="15"
                max="2400"
                step="15"
                class="rm-goal-input"
                :aria-label="t('roadmap.heatmap.goalInputAria')"
                @blur="saveWeeklyGoal"
              />
              <span class="rm-stat-muted">{{ t('roadmap.heatmap.totalUnit') }}</span>
              <div class="rm-goal-track" :title="t('roadmap.heatmap.goalProgressTitle', { pct: weeklyPct })">
                <div class="rm-goal-fill" :style="{ width: `${weeklyPct}%` }" />
              </div>
              <span class="rm-weekly-pct">{{ weeklyPct }}%</span>
            </div>
          </div>
          <!-- 热力图抽屉展开与收起开关 -->
          <button type="button" class="rm-hm-toggle" @click="heatmapOpen = !heatmapOpen">
            <span>{{ heatmapOpen ? t('roadmap.heatmap.collapse') : t('roadmap.heatmap.expand', { weeks: heatmapWeeks }) }}</span>
            <ChevronDown :size="14" class="rm-hm-caret" :class="{ open: heatmapOpen }" />
          </button>
        </div>
        <!-- 打卡热力图可展开抽屉 -->
        <div v-if="heatmapOpen" class="rm-hm-drawer">
          <!-- 热力图周期统计摘要与时间跨度切换 -->
          <div class="rm-hm-head">
            <div class="rm-hm-summary">
              <span>{{ t('roadmap.heatmap.summaryActive', { weeks: heatmapWeeks }) }} <strong>{{ heatmapStats.activeDays }}</strong> {{ t('roadmap.heatmap.summaryActiveUnit') }}</span>
              <span class="rm-stat-sep" />
              <span>{{ t('roadmap.heatmap.summaryTotal') }} <strong>{{ heatmapStats.totalMinutes }}</strong> {{ t('roadmap.heatmap.totalUnit') }}</span>
              <span class="rm-stat-sep" />
              <span>{{ t('roadmap.heatmap.summaryMax') }} <strong>{{ heatmapStats.maxMinutes }}</strong> {{ t('roadmap.heatmap.totalUnit') }}</span>
            </div>
            <!-- 热力图展示周数分段切换器 -->
            <div class="rm-seg" role="tablist" :aria-label="t('roadmap.heatmap.rangeAria')">
              <button
                v-for="opt in heatRangeOptions"
                :key="opt.weeks"
                type="button"
                role="tab"
                :aria-selected="heatmapWeeks === opt.weeks"
                :class="{ active: heatmapWeeks === opt.weeks }"
                @click="heatmapWeeks = opt.weeks; hoveredHeatCell = null"
              >
                {{ opt.label }}
              </button>
            </div>
          </div>

          <!-- 热力图网格滚动区域（月份、星期与每日方格） -->
          <div class="rm-hm-scroll" @mouseleave="hoveredHeatCell = null">
            <div class="rm-hm-layout" :style="{ '--hm-weeks': heatmapWeeks }">
              <div class="rm-hm-corner" aria-hidden="true" />
              <div class="rm-hm-months" aria-hidden="true">
                <span v-for="w in heatWeekGrid" :key="`m-${w.index}`" class="rm-hm-month">
                  {{ w.monthLabel }}
                </span>
              </div>
              <div class="rm-hm-weekdays" aria-hidden="true">
                <span v-for="(lb, i) in weekdayShortLabels" :key="i">{{ lb }}</span>
              </div>
              <!-- 按周排列的每日打卡方格矩阵 -->
              <div class="rm-hm-weeks">
                <div v-for="w in heatWeekGrid" :key="`w-${w.index}`" class="rm-hm-week">
                  <button
                    v-for="c in w.cells"
                    :key="c.date"
                    type="button"
                    class="rm-hm-cell"
                    :class="[`lv-${c.level}`, { 'is-future': c.isFuture, 'is-today': c.isToday }]"
                    :tabindex="c.isFuture ? -1 : 0"
                    :aria-hidden="c.isFuture ? 'true' : undefined"
                    :aria-label="c.isFuture ? undefined : t('roadmap.heatmap.cellAria', { date: c.date, weekday: c.weekday, minutes: c.minutes })"
                    @mouseenter="!c.isFuture && (hoveredHeatCell = c)"
                    @focus="!c.isFuture && (hoveredHeatCell = c)"
                  />
                </div>
              </div>
            </div>
          </div>

          <!-- 热力图底部悬浮详情与强度图例 -->
          <div class="rm-hm-foot">
            <span class="rm-hm-hover" :class="{ active: Boolean(hoveredHeatCell) }">
              <template v-if="hoveredHeatCell">
                <strong>{{ hoveredHeatCell.date }}</strong> ({{ hoveredHeatCell.weekday }}) ·
                <template v-if="hoveredHeatCell.minutes > 0">
                  <span class="rm-hm-hover-val">{{ t('roadmap.time.minutes', { count: hoveredHeatCell.minutes }) }}</span>
                  <template v-if="hoveredHeatCell.count > 1"> · {{ t('roadmap.heatmap.hoverCheckins', { count: hoveredHeatCell.count }) }}</template>
                </template>
                <template v-else>{{ t('roadmap.heatmap.hoverNone') }}</template>
              </template>
              <template v-else>{{ t('roadmap.heatmap.hoverHint') }}</template>
            </span>
            <!-- 热力图打卡时长色阶图例 -->
            <div class="rm-hm-legend">
              <span>{{ t('roadmap.heatmap.legendLess') }}</span>
              <i
                v-for="lv in ([0, 1, 2, 3, 4] as const)"
                :key="lv"
                class="rm-hm-legend-cell"
                :class="`lv-${lv}`"
                :title="heatLevelTitles[lv]"
              />
              <span>{{ t('roadmap.heatmap.legendMore') }}</span>
            </div>
          </div>
        </div>
      </section>

      <!-- 路线图搜索框与状态筛选栏 -->
      <div v-if="roadmaps.length > 1" class="rm-filter-bar">
        <!-- 路线图关键词搜索输入框 -->
        <div class="rm-search-box">
          <Search :size="14" />
          <input v-model="searchQuery" :placeholder="t('roadmap.panel.searchPlaceholder')" :aria-label="t('roadmap.panel.searchAria')" />
          <button v-if="searchQuery" type="button" class="rm-icon-btn" :aria-label="t('roadmap.panel.clearSearchAria')" @click="searchQuery = ''">
            <X :size="12" />
          </button>
        </div>
        <!-- 路线图学习状态筛选分段控件 -->
        <div class="rm-seg" role="tablist" :aria-label="t('roadmap.panel.filterAria')">
          <button
            v-for="opt in filterOptions"
            :key="opt.key"
            type="button"
            role="tab"
            :aria-selected="statusFilter === opt.key"
            :class="{ active: statusFilter === opt.key }"
            @click="statusFilter = opt.key"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <!-- 路线图列表加载态、空态、筛选无结果态与卡片网格 -->
      <div v-if="listLoading && !roadmaps.length" class="rm-empty-card">
        <!-- 列表首次加载占位提示 -->
        <p class="rm-sub">{{ t('roadmap.panel.loadingList') }}</p>
      </div>

      <section v-else-if="!roadmaps.length" class="rm-empty-card">
        <!-- 无任何路线图时的引导空态 -->
        <div class="rm-empty-icon"><MapIcon :size="24" /></div>
        <h3>{{ t('roadmap.panel.emptyTitle') }}</h3>
        <p class="rm-sub">{{ t('roadmap.panel.emptyDesc') }}</p>
        <div class="rm-head-actions">
          <button type="button" class="primary" @click="openCreatePanel">
            <Plus :size="14" />
            {{ t('roadmap.panel.emptyCreateBtn') }}
          </button>
          <button type="button" class="ghost" @click="importOpen = true">
            <Upload :size="14" />
            {{ t('roadmap.panel.importMd') }}
          </button>
        </div>
      </section>

      <section v-else-if="!filteredRoadmaps.length" class="rm-empty-card rm-empty-compact">
        <!-- 搜索或筛选无匹配结果空态 -->
        <h3>{{ t('roadmap.panel.filteredEmptyTitle') }}</h3>
        <p class="rm-sub">{{ t('roadmap.panel.filteredEmptyDesc') }}</p>
        <button type="button" class="ghost" @click="resetFilters">{{ t('roadmap.panel.resetFilters') }}</button>
      </section>

      <section v-else class="rm-card-grid">
        <!-- 路线图总览卡片网格 -->
        <article
          v-for="rm in filteredRoadmaps"
          :key="rm.id"
          class="rm-card"
          :class="`is-${cardStatus(rm).key}`"
          role="button"
          tabindex="0"
          @click="openRoadmap(rm.id)"
          @keydown.enter.self="openRoadmap(rm.id)"
          @keydown.space.prevent.self="openRoadmap(rm.id)"
        >
          <div class="rm-card-strip" />
          <div class="rm-card-body">
            <!-- 卡片顶部状态徽章与快捷操作区 -->
            <div class="rm-card-top">
              <!-- 路线进度状态与空间归属标签 -->
              <div class="rm-card-badges">
                <span class="rm-status-pill" :class="`st-${cardStatus(rm).key}`">
                  <i class="rm-dot" />
                  {{ cardStatus(rm).label }}
                </span>
                <span v-if="rm.is_team_shared" class="rm-scope-pill">
                  <Users :size="11" />
                  {{ t('roadmap.scope.team') }}
                </span>
                <span v-else class="rm-scope-pill muted-scope">{{ t('roadmap.scope.personal') }}</span>
              </div>
              <!-- 卡片快捷按钮组：同步团队、复刻、删除 -->
              <div class="rm-card-quick" @click.stop>
                <button
                  v-if="isCurrentPersonalSpace && spaces.hasWritableTeam"
                  type="button"
                  class="rm-icon-btn"
                  :title="t('roadmap.panel.syncRoadmapTitle')"
                  :aria-label="t('roadmap.panel.syncRoadmapAria')"
                  @click="openTeamSync('roadmap', rm.id, rm.title)"
                >
                  <Users :size="13" />
                </button>
                <button
                  type="button"
                  class="rm-icon-btn"
                  :title="t('roadmap.panel.forkTitle')"
                  :aria-label="t('roadmap.panel.forkAria')"
                  @click="forkRoadmap(rm.id)"
                >
                  <GitFork :size="13" />
                </button>
                <button
                  type="button"
                  class="rm-icon-btn danger"
                  :title="t('roadmap.panel.deleteRoadmapTitle')"
                  :aria-label="t('roadmap.panel.deleteRoadmapTitle')"
                  @click="deleteRoadmap(rm.id)"
                >
                  <Trash2 :size="13" />
                </button>
              </div>
            </div>

            <!-- 卡片标题与纯文本简介 -->
            <h3 class="rm-card-title">{{ rm.title }}</h3>
            <p class="rm-card-desc">
              {{ stripMarkdown(rm.description) || t('roadmap.panel.cardFallbackDesc') }}
            </p>

            <!-- 卡片掌握节点数与进度条 -->
            <div class="rm-card-progress">
              <div class="rm-card-progress-meta">
                <span>{{ t('roadmap.panel.cardProgress', { mastered: rm.mastered_count, total: rm.node_count }) }}</span>
                <strong class="rm-card-pct">{{ cardPct(rm) }}%</strong>
              </div>
              <div class="rm-progress-track sm">
                <div
                  class="rm-progress-fill"
                  :class="`is-${cardStatus(rm).key}`"
                  :style="{ width: `${cardPct(rm)}%` }"
                />
              </div>
            </div>

            <!-- 卡片底部更新时间与进入提示 -->
            <div class="rm-card-foot">
              <span class="rm-card-time">{{ formatUpdatedAt(rm.updated_at) }}</span>
              <span class="rm-card-enter">
                {{ t('roadmap.panel.enterLearning') }}
                <ArrowRight :size="13" class="rm-enter-arrow" />
              </span>
            </div>
          </div>
        </article>

        <!-- 网格末尾新建路线图虚线入口卡片 -->
        <button
          v-if="!searchQuery && statusFilter === 'all'"
          type="button"
          class="rm-card-new"
          @click="openCreatePanel"
        >
          <span class="rm-new-icon"><Plus :size="18" /></span>
          <strong>{{ t('roadmap.panel.newCardTitle') }}</strong>
          <span>{{ t('roadmap.panel.newCardHint') }}</span>
        </button>
      </section>
    </template>

    <template v-else>
      <!-- 详情学习视图 -->
      <!-- 详情页顶部返回栏与视图操作区 -->
      <header class="rm-detail-top">
        <button type="button" class="rm-back-btn" @click="backToOverview">
          <ArrowLeft :size="14" />
          {{ t('roadmap.panel.backToAll') }}
        </button>
        <div v-if="detail" class="rm-head-actions">
          <!-- 详情视图模式切换：列表、图谱、时间轴 -->
          <div class="rm-seg" role="tablist" :aria-label="t('roadmap.panel.viewModeAria')">
            <button type="button" role="tab" :aria-selected="displayMode === 'list'" :class="{ active: displayMode === 'list' }" @click="displayMode = 'list'">{{ t('roadmap.panel.views.list') }}</button>
            <button type="button" role="tab" :aria-selected="displayMode === 'graph'" :class="{ active: displayMode === 'graph' }" @click="displayMode = 'graph'">{{ t('roadmap.panel.views.graph') }}</button>
            <button type="button" role="tab" :aria-selected="displayMode === 'timeline'" :class="{ active: displayMode === 'timeline' }" @click="displayMode = 'timeline'">{{ t('roadmap.panel.views.timeline') }}</button>
          </div>
          <!-- 详情页顶部打卡、团队同步、复刻与删除操作组 -->
          <button type="button" class="primary" @click="openCheckin(null)">
            <CheckCircle2 :size="14" />
            {{ t('roadmap.panel.studyCheckin') }}
          </button>
          <button
            v-if="isCurrentPersonalSpace && spaces.hasWritableTeam"
            type="button"
            class="ghost"
            :title="t('roadmap.panel.syncRoadmapDetailTitle')"
            @click="openTeamSync('roadmap', detail.id, detail.title)"
          >
            <Users :size="14" />
            {{ t('roadmap.scope.syncToTeam') }}
          </button>
          <button type="button" class="ghost" :title="t('roadmap.panel.forkTitle')" @click="forkRoadmap(detail.id)">
            <GitFork :size="14" />
            {{ t('roadmap.panel.forkLabel') }}
          </button>
          <button type="button" class="ghost danger icon-only" :title="t('roadmap.panel.deleteRoadmapTitle')" :aria-label="t('roadmap.panel.deleteRoadmapTitle')" @click="deleteRoadmap(detail.id)">
            <Trash2 :size="14" />
          </button>
        </div>
      </header>

      <!-- 详情数据加载态与主内容区 -->
      <div v-if="detailLoading && !detail" class="rm-empty-card">
        <!-- 路线图详情加载中占位 -->
        <p class="rm-sub">{{ t('roadmap.panel.loadingDetail') }}</p>
      </div>

      <template v-else-if="detail">
        <!-- 路线图详情主体内容 -->
        <!-- 路线图概览头部卡片（标题、进度与工具栏） -->
        <section class="rm-hero">
          <!-- 概览顶部标题信息与总体完成率统计 -->
          <div class="rm-hero-top">
            <div class="rm-hero-title-block">
              <div class="rm-card-badges">
                <span class="rm-status-pill" :class="`st-${detailStatus.key}`">
                  <i class="rm-dot" />
                  {{ detailStatus.label }}
                </span>
                <span v-if="detail.is_team_shared" class="rm-scope-pill">
                  <Users :size="11" />
                  {{ t('roadmap.scope.teamShared') }}
                </span>
                <span v-else class="rm-scope-pill muted-scope">{{ t('roadmap.scope.personalRoute') }}</span>
                <span v-if="detail.updated_at" class="rm-card-time">{{ formatUpdatedAt(detail.updated_at) }}</span>
              </div>
              <h2>{{ detail.title }}</h2>
              <!-- eslint-disable-next-line vue/no-v-html -->
              <div v-if="detail.description" class="rm-md rm-hero-desc" v-html="renderMarkdown(detail.description)" />
            </div>
            <!-- 总体掌握百分比与节点计数徽章 -->
            <div class="rm-hero-stats">
              <strong class="rm-hero-pct">{{ progressPct }}%</strong>
              <span>{{ t('roadmap.panel.heroMastered', { mastered: detail.mastered_nodes, total: detail.total_nodes }) }}</span>
            </div>
          </div>

          <!-- 路线图整体掌握进度条 -->
          <div class="rm-progress-track">
            <div
              class="rm-progress-fill"
              :class="`is-${detailStatus.key}`"
              :style="{ width: `${progressPct}%` }"
            />
          </div>

          <!-- 详情操作工具栏：新建阶段、新建节点、编辑路线图、查看笔记 -->
          <div class="rm-hero-toolbar">
            <button type="button" class="ghost" :class="{ active: stageFormOpen }" @click="toggleStageForm">
              <Layers :size="14" />
              {{ stageFormOpen ? t('roadmap.panel.collapseStageForm') : t('roadmap.panel.addStage') }}
            </button>
            <button type="button" class="ghost" :class="{ active: nodeFormOpen }" @click="toggleNodeForm">
              <Plus :size="14" />
              {{ nodeFormOpen ? t('roadmap.panel.collapseNodeForm') : t('roadmap.panel.addNode') }}
            </button>
            <button type="button" class="ghost" :class="{ active: roadmapEditOpen }" @click="toggleRoadmapEdit">
              <Pencil :size="14" />
              {{ roadmapEditOpen ? t('roadmap.panel.collapseEditRoadmapForm') : t('roadmap.panel.editRoadmapBtn') }}
            </button>
            <button type="button" class="ghost" @click="openNotesModal(null)">
              <FileText :size="14" />
              <span>{{ detail.note_count ? t('roadmap.panel.notesBtnCount', { count: detail.note_count }) : t('roadmap.panel.notesBtn') }}</span>
            </button>
          </div>
        </section>

        <!-- 内联编辑路线图标题与简介表单 -->
        <section v-if="roadmapEditOpen" class="rm-inline-form">
          <div class="rm-inline-form-head">
            <strong>{{ t('roadmap.panel.editRoadmapFormTitle') }}</strong>
            <button type="button" class="rm-icon-btn" :aria-label="t('common.actions.close')" @click="roadmapEditOpen = false"><X :size="14" /></button>
          </div>
          <label class="rm-field">
            <span>{{ t('roadmap.panel.roadmapTitleLabel') }}</span>
            <input
              v-model="editRoadmapTitle"
              :placeholder="t('roadmap.panel.roadmapTitlePlaceholder')"
              @keydown.enter="saveRoadmapEdit"
              @keydown.escape="roadmapEditOpen = false"
            />
          </label>
          <label class="rm-field">
            <span>{{ t('roadmap.panel.roadmapDescLabel') }}</span>
            <textarea
              v-model="editRoadmapDesc"
              rows="4"
              :placeholder="t('roadmap.panel.roadmapDescPlaceholder')"
              @keydown.escape="roadmapEditOpen = false"
            />
          </label>
          <div class="rm-form-actions">
            <button type="button" class="ghost" :disabled="roadmapEditSaving" @click="roadmapEditOpen = false">{{ t('common.actions.cancel') }}</button>
            <button type="button" class="primary" :disabled="!editRoadmapTitle.trim() || roadmapEditSaving" @click="saveRoadmapEdit">
              {{ roadmapEditSaving ? t('common.actions.saving') : t('common.actions.save') }}
            </button>
          </div>
        </section>

        <!-- 内联新增学习阶段表单 -->
        <section v-if="stageFormOpen" class="rm-inline-form">
          <div class="rm-inline-form-head">
            <strong>{{ t('roadmap.panel.stageFormTitle') }}</strong>
            <button type="button" class="rm-icon-btn" :aria-label="t('common.actions.close')" @click="stageFormOpen = false"><X :size="14" /></button>
          </div>
          <div class="rm-create-row">
            <input
              v-model="newStageTitle"
              :placeholder="t('roadmap.panel.stageTitlePlaceholder')"
              @keydown.enter="createStage"
              @keydown.escape="stageFormOpen = false"
            />
            <button type="button" class="ghost" @click="stageFormOpen = false">{{ t('common.actions.cancel') }}</button>
            <button type="button" class="primary" :disabled="!newStageTitle.trim()" @click="createStage">{{ t('roadmap.panel.addStage') }}</button>
          </div>
        </section>

        <!-- 内联新增学习节点表单 -->
        <section v-if="nodeFormOpen" class="rm-inline-form">
          <div class="rm-inline-form-head">
            <strong>{{ t('roadmap.panel.nodeFormTitle') }}</strong>
            <button type="button" class="rm-icon-btn" :aria-label="t('common.actions.close')" @click="nodeFormOpen = false"><X :size="14" /></button>
          </div>
          <!-- 新增节点字段网格：标题、阶段、难度、预估工时与链接 -->
          <div class="rm-node-form-grid">
            <label class="rm-field rm-field-wide">
              <span>{{ t('roadmap.panel.nodeTitleLabel') }}</span>
              <input v-model="newNodeTitle" :placeholder="t('roadmap.panel.nodeTitlePlaceholder')" @keydown.enter="createNode" />
            </label>
            <label class="rm-field">
              <span>{{ t('roadmap.panel.nodeStageLabel') }}</span>
              <select v-model="newNodeStage">
                <option value="">{{ t('roadmap.panel.nodeStageUnstaged') }}</option>
                <option v-for="st in detail.stages" :key="st.id" :value="st.id">{{ st.title }}</option>
              </select>
            </label>
            <label class="rm-field">
              <span>{{ t('roadmap.panel.nodeDiffLabel') }}</span>
              <select v-model="newNodeDiff">
                <option value="required">{{ t('roadmap.difficulty.required') }}</option>
                <option value="advanced">{{ t('roadmap.difficulty.advanced') }}</option>
                <option value="project">{{ t('roadmap.difficulty.project') }}</option>
                <option value="source_code">{{ t('roadmap.difficulty.source_code') }}</option>
              </select>
            </label>
            <label class="rm-field">
              <span>{{ t('roadmap.panel.nodeHoursLabel') }}</span>
              <input v-model.number="newNodeHours" type="number" min="0.5" step="0.5" placeholder="2" />
            </label>
            <label class="rm-field rm-field-url">
              <span>{{ t('roadmap.panel.nodeUrlLabel') }}</span>
              <input v-model="newNodeURL" placeholder="https://github.com/..." @keydown.enter="createNode" />
            </label>
          </div>
          <!-- 新增节点表单底部提交与取消按钮 -->
          <div class="rm-form-actions">
            <button type="button" class="ghost" @click="nodeFormOpen = false">{{ t('common.actions.cancel') }}</button>
            <button type="button" class="primary" :disabled="!newNodeTitle.trim()" @click="createNode">{{ t('roadmap.panel.addNode') }}</button>
          </div>
        </section>

        <!-- 路线图内容主视图：依赖图谱、时间轴或左右分栏列表 -->
        <RoadmapGraph v-if="displayMode === 'graph'" :roadmap-id="detail.id" :nodes="allGraphNodes" :status-labels="statusLabels" />

        <section v-else-if="displayMode === 'timeline'" class="rm-timeline">
          <!-- 阶段时间轴视图 -->
          <div v-for="(st, idx) in detail.stages" :key="st.id" class="rm-tl-item">
            <!-- 时间轴左侧序号圆点与竖向连接线 -->
            <div class="rm-tl-rail">
              <span class="rm-tl-marker">{{ idx + 1 }}</span>
              <span v-if="idx < detail.stages.length - 1" class="rm-tl-line" />
            </div>
            <!-- 时间轴右侧阶段标题、进度与节点标签列表 -->
            <div class="rm-tl-body">
              <div class="rm-stage-head">
                <div class="rm-stage-title-wrap">
                  <h3>{{ st.title }}</h3>
                  <!-- eslint-disable-next-line vue/no-v-html -->
                  <div v-if="st.description" class="rm-md rm-stage-desc" v-html="renderMarkdown(st.description)" />
                </div>
                <span class="rm-stage-pct" :class="{ done: sectionProgress(st.nodes).pct === 100 }">
                  {{ sectionProgress(st.nodes).done }}/{{ sectionProgress(st.nodes).total }} · {{ sectionProgress(st.nodes).pct }}%
                </span>
              </div>
              <div class="rm-tl-nodes">
                <span v-for="n in st.nodes" :key="n.id" class="rm-tl-chip" :class="`st-${n.progress_status}`">
                  <i class="rm-dot" />
                  <span>{{ n.title }}</span>
                  <small v-if="n.estimated_hours">{{ n.estimated_hours }}h</small>
                </span>
              </div>
            </div>
          </div>
          <!-- 时间轴无阶段数据空态 -->
          <div v-if="!detail.stages.length" class="rm-empty-card rm-empty-compact">
            <p class="rm-sub">{{ t('roadmap.panel.timelineEmpty') }}</p>
          </div>
        </section>

        <div v-else class="rm-split">
          <!-- 列表模式主侧双栏布局 -->
          <!-- 左侧主区：按阶段分组的学习节点列表 -->
          <div class="rm-split-main">
            <!-- 暂无任何阶段与节点时的空态提示 -->
            <div v-if="!nodeSections.length" class="rm-empty-card rm-empty-compact">
              <h3>{{ t('roadmap.panel.splitEmptyTitle') }}</h3>
              <p class="rm-sub">{{ t('roadmap.panel.splitEmptyDesc') }}</p>
            </div>

            <!-- 单个学习阶段可折叠卡片 -->
            <section v-for="sec in nodeSections" :key="sec.id" class="rm-stage-card">
              <!-- 阶段头部：折叠标题、进度条与快速添加节点按钮 -->
              <div class="rm-stage-head">
                <button
                  type="button"
                  class="rm-stage-toggle"
                  :aria-expanded="!collapsedStages[sec.id]"
                  @click="toggleStageCollapse(sec.id)"
                >
                  <component :is="collapsedStages[sec.id] ? ChevronRight : ChevronDown" :size="15" class="rm-stage-caret" />
                  <div class="rm-stage-title-wrap">
                    <h3>{{ sec.title }}</h3>
                    <!-- eslint-disable-next-line vue/no-v-html -->
                    <div v-if="sec.description" class="rm-md rm-stage-desc" v-html="renderMarkdown(sec.description)" />
                  </div>
                </button>
                <!-- 阶段完成进度条、百分比、添加节点及编辑/删除阶段入口 -->
                <div class="rm-stage-meta">
                  <div class="rm-stage-bar" :title="t('roadmap.node.stageProgressTitle', { pct: sectionProgress(sec.nodes).pct })">
                    <div class="rm-stage-bar-fill" :style="{ width: `${sectionProgress(sec.nodes).pct}%` }" />
                  </div>
                  <span class="rm-stage-pct" :class="{ done: sectionProgress(sec.nodes).pct === 100 && sec.nodes.length > 0 }">
                    {{ sectionProgress(sec.nodes).done }}/{{ sectionProgress(sec.nodes).total }} · {{ sectionProgress(sec.nodes).pct }}%
                  </span>
                  <button
                    type="button"
                    class="rm-icon-btn"
                    :title="t('roadmap.node.addToStageTitle')"
                    :aria-label="t('roadmap.node.addToStageTitle')"
                    @click="openNodeFormForStage(sec.id)"
                  >
                    <Plus :size="14" />
                  </button>
                  <button
                    v-if="!sec.isUnstaged"
                    type="button"
                    class="rm-icon-btn"
                    :class="{ active: editingStageId === sec.id }"
                    :title="t('roadmap.node.editStageTitle')"
                    :aria-label="t('roadmap.node.editStageTitle')"
                    @click="openStageEdit(sec)"
                  >
                    <Pencil :size="13" />
                  </button>
                  <button
                    v-if="!sec.isUnstaged"
                    type="button"
                    class="rm-icon-btn danger"
                    :title="t('roadmap.node.deleteStageTitle')"
                    :aria-label="t('roadmap.node.deleteStageTitle')"
                    @click="deleteStage(sec)"
                  >
                    <Trash2 :size="13" />
                  </button>
                </div>
              </div>

              <!-- 阶段内联编辑表单 -->
              <div v-if="!sec.isUnstaged && editingStageId === sec.id" class="rm-stage-edit-form">
                <div class="rm-inline-form-head">
                  <strong>{{ t('roadmap.panel.editStageFormTitle') }}</strong>
                  <button type="button" class="rm-icon-btn" :aria-label="t('common.actions.close')" @click="closeStageEdit"><X :size="14" /></button>
                </div>
                <div class="rm-node-form-grid">
                  <label class="rm-field rm-field-url">
                    <span>{{ t('roadmap.panel.stageTitleLabel') }}</span>
                    <input
                      v-model="editStageTitle"
                      :placeholder="t('roadmap.panel.stageTitlePlaceholder')"
                      @keydown.enter="saveStageEdit"
                      @keydown.escape="closeStageEdit"
                    />
                  </label>
                  <label class="rm-field">
                    <span>{{ t('roadmap.panel.stageHoursLabel') }}</span>
                    <input v-model="editStageHours" type="number" min="0" step="0.5" placeholder="20" />
                  </label>
                  <label class="rm-field rm-field-full">
                    <span>{{ t('roadmap.panel.stageDescLabel') }}</span>
                    <textarea
                      v-model="editStageDesc"
                      rows="2"
                      :placeholder="t('roadmap.panel.stageDescPlaceholder')"
                      @keydown.escape="closeStageEdit"
                    />
                  </label>
                </div>
                <div class="rm-form-actions">
                  <button type="button" class="ghost" :disabled="stageEditSaving" @click="closeStageEdit">{{ t('common.actions.cancel') }}</button>
                  <button type="button" class="primary" :disabled="!editStageTitle.trim() || stageEditSaving" @click="saveStageEdit">
                    {{ stageEditSaving ? t('common.actions.saving') : t('common.actions.save') }}
                  </button>
                </div>
              </div>

              <!-- 阶段下属节点展开列表 -->
              <div v-if="!collapsedStages[sec.id]" class="rm-node-list">
                <!-- 当前阶段暂无节点的空态提示 -->
                <p v-if="!sec.nodes.length" class="rm-stage-empty">{{ t('roadmap.node.stageEmpty') }}</p>
                <!-- 单个学习节点条目 -->
                <template v-for="node in sec.nodes" :key="node.id">
                  <div
                    v-if="editingNodeId === node.id"
                    class="rm-node-edit-form"
                    @click.stop
                  >
                    <div class="rm-inline-form-head">
                      <strong>{{ t('roadmap.panel.editNodeFormTitle') }}</strong>
                      <button type="button" class="rm-icon-btn" :aria-label="t('common.actions.close')" @click="closeNodeEdit"><X :size="14" /></button>
                    </div>
                    <div class="rm-node-form-grid">
                      <label class="rm-field rm-field-wide">
                        <span>{{ t('roadmap.panel.nodeTitleLabel') }}</span>
                        <input
                          v-model="editNodeTitle"
                          :placeholder="t('roadmap.panel.nodeTitlePlaceholder')"
                          @keydown.enter="saveNodeEdit"
                          @keydown.escape="closeNodeEdit"
                        />
                      </label>
                      <label class="rm-field">
                        <span>{{ t('roadmap.panel.nodeStageLabel') }}</span>
                        <select v-model="editNodeStage">
                          <option value="">{{ t('roadmap.panel.nodeStageUnstaged') }}</option>
                          <option v-for="st in detail.stages" :key="st.id" :value="st.id">{{ st.title }}</option>
                        </select>
                      </label>
                      <label class="rm-field">
                        <span>{{ t('roadmap.panel.nodeDiffLabel') }}</span>
                        <select v-model="editNodeDiff">
                          <option value="required">{{ t('roadmap.difficulty.required') }}</option>
                          <option value="advanced">{{ t('roadmap.difficulty.advanced') }}</option>
                          <option value="project">{{ t('roadmap.difficulty.project') }}</option>
                          <option value="source_code">{{ t('roadmap.difficulty.source_code') }}</option>
                        </select>
                      </label>
                      <label class="rm-field">
                        <span>{{ t('roadmap.panel.nodeHoursLabel') }}</span>
                        <input v-model="editNodeHours" type="number" min="0" step="0.5" placeholder="2" />
                      </label>
                      <label class="rm-field rm-field-full">
                        <span>{{ t('roadmap.panel.nodeGoalLabel') }}</span>
                        <textarea
                          v-model="editNodeGoal"
                          rows="3"
                          :placeholder="t('roadmap.panel.nodeGoalPlaceholder')"
                          @keydown.escape="closeNodeEdit"
                        />
                      </label>
                    </div>
                    <!-- 节点外部参考链接编辑列表 -->
                    <div class="rm-field">
                      <div class="rm-resource-head">
                        <span>{{ t('roadmap.panel.nodeResourcesLabel') }}</span>
                        <button type="button" class="rm-mini-btn" @click="addEditNodeResource">
                          <Plus :size="11" />
                          <span>{{ t('roadmap.panel.addResourceLink') }}</span>
                        </button>
                      </div>
                      <div v-if="editNodeResources.length" class="rm-resource-list">
                        <div v-for="(res, idx) in editNodeResources" :key="idx" class="rm-resource-row">
                          <input v-model="res.title" :placeholder="t('roadmap.panel.nodeResourceTitlePlaceholder')" />
                          <input v-model="res.url" :placeholder="t('roadmap.panel.nodeResourceUrlPlaceholder')" />
                          <button
                            type="button"
                            class="rm-icon-btn danger"
                            :aria-label="t('roadmap.panel.removeResourceLinkAria')"
                            @click="removeEditNodeResource(idx)"
                          >
                            <Trash2 :size="13" />
                          </button>
                        </div>
                      </div>
                    </div>
                    <div class="rm-form-actions">
                      <button type="button" class="ghost" :disabled="nodeEditSaving" @click="closeNodeEdit">{{ t('common.actions.cancel') }}</button>
                      <button type="button" class="primary" :disabled="!editNodeTitle.trim() || nodeEditSaving" @click="saveNodeEdit">
                        {{ nodeEditSaving ? t('common.actions.saving') : t('common.actions.save') }}
                      </button>
                    </div>
                  </div>

                  <div
                    v-else
                    class="rm-node-item"
                    :class="[`st-${node.progress_status}`, { 'is-selected': selectedNodeId === node.id }]"
                    tabindex="0"
                    :aria-current="selectedNodeId === node.id ? 'true' : undefined"
                    @click="selectNode(node)"
                    @keydown.enter.self="selectNode(node)"
                    @keydown.space.prevent.self="selectNode(node)"
                  >
                  <div class="rm-node-content">
                    <!-- 节点顶行：状态下拉框、难度徽章与节点标题 -->
                    <div class="rm-node-topline">
                      <select
                        class="rm-status-select"
                        :class="`st-${node.progress_status}`"
                        :value="node.progress_status"
                        :aria-label="t('roadmap.node.statusAria')"
                        @click.stop
                        @change="updateProgress(node.id, ($event.target as HTMLSelectElement).value)"
                      >
                        <option v-for="(label, key) in statusLabels" :key="key" :value="key">{{ label }}</option>
                      </select>
                      <span class="rm-diff-pill" :class="`df-${node.difficulty}`">{{ diffLabels[node.difficulty] || node.difficulty }}</span>
                      <strong class="rm-node-title">{{ node.title }}</strong>
                    </div>

                    <!-- eslint-disable-next-line vue/no-v-html -->
                    <div v-if="node.goal_md" class="rm-md rm-node-goal" v-html="renderMarkdown(node.goal_md)" />

                    <!-- 节点元信息标签：预估工时、外部资源链接与关联文档 -->
                    <div
                      v-if="node.estimated_hours || node.external_resources.some((r) => safeExternalUrl(r.url)) || (node.linked_docs?.length || node.linked_doc_ids.length)"
                      class="rm-node-meta"
                    >
                      <span v-if="node.estimated_hours" class="rm-meta-chip">
                        <Clock :size="11" />
                        {{ node.estimated_hours }}h
                      </span>
                      <!-- 外部学习资源链接标签 -->
                      <template v-for="(res, i) in node.external_resources" :key="i">
                        <a
                          v-if="safeExternalUrl(res.url)"
                          :href="safeExternalUrl(res.url)!"
                          target="_blank"
                          rel="noopener noreferrer"
                          class="rm-ext-chip"
                          :title="res.url"
                          @click.stop
                        >
                          <ExternalLink :size="11" />
                          <span>{{ res.title || t('roadmap.node.externalLinkFallback') }}</span>
                        </a>
                      </template>
                      <!-- 已关联文档或笔记标签列表 -->
                      <template v-if="node.linked_docs?.length">
                        <button
                          v-for="ld in node.linked_docs"
                          :key="ld.id"
                          type="button"
                          class="rm-note-chip"
                          :title="`${docTypeShortLabels[ld.doc_type] || ld.doc_type} · ${ld.title}`"
                          @click.stop="emit('openDoc', ld.id)"
                        >
                          <FileText :size="11" />
                          <span class="rm-doc-type-tag">{{ docTypeShortLabels[ld.doc_type] || ld.doc_type }}</span>
                          <span>{{ ld.title }}</span>
                        </button>
                      </template>
                      <template v-else>
                        <button
                          v-for="docId in node.linked_doc_ids"
                          :key="docId"
                          type="button"
                          class="rm-note-chip"
                          @click.stop="emit('openDoc', docId)"
                        >
                          <FileText :size="11" />
                          {{ t('roadmap.node.linkedNoteFallback') }}
                        </button>
                      </template>
                    </div>
                  </div>

                  <!-- 节点右侧操作按钮组：笔记、AI 测验、打卡与删除 -->
                  <div class="rm-node-actions" @click.stop>
                    <button
                      type="button"
                      class="rm-mini-btn note-btn"
                      :title="t('roadmap.node.noteBtnTitle')"
                      @click="openNotesModalForNode(node)"
                    >
                      <FileText :size="12" />
                      <span>{{ t('roadmap.node.noteBtn') }}{{ node.note_count ? ` ${node.note_count}` : '' }}</span>
                    </button>
                    <button
                      type="button"
                      class="rm-mini-btn quiz-btn"
                      :class="{ 'has-count': (node.quiz_count ?? 0) > 0 }"
                      :title="t('roadmap.node.quizBtnTitle')"
                      @click="openNodeQuiz(node)"
                    >
                      <Sparkles :size="12" />
                      <span>{{ t('roadmap.node.quizBtn') }}{{ node.quiz_count ? ` ${node.quiz_count}` : '' }}</span>
                    </button>
                    <button type="button" class="rm-mini-btn" @click="openCheckin(node.id)">{{ t('roadmap.node.checkinBtn') }}</button>
                    <button
                      type="button"
                      class="rm-mini-btn icon"
                      :title="t('roadmap.node.editAria')"
                      :aria-label="t('roadmap.node.editAria')"
                      @click="openNodeEdit(node)"
                    >
                      <Pencil :size="12" />
                    </button>
                    <button
                      type="button"
                      class="rm-mini-btn icon danger"
                      :title="t('roadmap.node.deleteAria')"
                      :aria-label="t('roadmap.node.deleteAria')"
                      @click="deleteNode(node.id)"
                    >
                      <Trash2 :size="12" />
                    </button>
                  </div>
                </div>
                </template>
              </div>
            </section>
          </div>

          <!-- 右侧辅助栏：测验、节点笔记、打卡表单、团队看板与打卡流 -->
          <aside class="rm-split-side">
            <!-- 当前选中节点的 AI 巩固测验卡片 -->
            <section v-if="selectedNode && quizOpen" ref="quizCardRef" class="rm-side-card rm-quiz-card">
              <!-- 测验卡片头部标题与展开/关闭按钮 -->
              <div class="rm-side-head">
                <h3>
                  <Sparkles :size="13" class="rm-spark" />
                  <span>{{ t('roadmap.quiz.listTitle') }}</span>
                  <span v-if="quizRecords.length" class="rm-count-pill sm">{{ quizRecords.length }}</span>
                </h3>
                <div class="rm-quiz-head-btns">
                  <button
                    type="button"
                    class="rm-icon-btn"
                    :title="t('roadmap.quiz.expandTitle')"
                    :aria-label="t('roadmap.quiz.expandAria')"
                    @click="quizExpanded = true"
                  >
                    <Maximize2 :size="13" />
                  </button>
                  <button type="button" class="rm-icon-btn" :aria-label="t('roadmap.panel.closeSideAria')" @click="closeNodePanel"><X :size="13" /></button>
                </div>
              </div>
              <p class="rm-quiz-target">{{ selectedNode.title }}</p>

              <!-- 测验操作工具栏：生成/停止、全屏、可见性与团队同步 -->
              <div class="rm-quiz-toolbar">
                <button
                  v-if="quizBusy"
                  type="button"
                  class="rm-mini-btn danger"
                  @click="stopQuizGeneration"
                >
                  <Square :size="11" />
                  <span>{{ t('roadmap.quiz.stop') }}</span>
                </button>
                <button
                  v-else
                  type="button"
                  class="rm-mini-btn"
                  :title="quizRecords.length ? t('roadmap.quiz.regenerateShortTitle') : t('roadmap.quiz.generateShortTitle')"
                  @click="generateQuizForNode(selectedNode)"
                >
                  <RotateCw :size="11" />
                  <span>{{ quizRecords.length ? t('roadmap.quiz.regenerate') : t('roadmap.quiz.generate') }}</span>
                </button>
                <button
                  type="button"
                  class="rm-mini-btn"
                  @click="quizExpanded = true"
                >
                  <Maximize2 :size="11" />
                  <span>{{ t('roadmap.quiz.expand') }}</span>
                </button>
                <button
                  v-if="activeQuizRecord && isCurrentTeamSpace && activeQuizRecord.can_edit !== false"
                  type="button"
                  class="rm-mini-btn"
                  :title="activeQuizRecord.visibility === 'roadmap' ? t('roadmap.scope.switchToPrivateTitle') : t('roadmap.scope.switchToTeamTitle')"
                  @click="toggleQuizVisibility(activeQuizRecord)"
                >
                  <Users v-if="activeQuizRecord.visibility === 'roadmap'" :size="11" />
                  <Lock v-else :size="11" />
                  <span>{{ activeQuizRecord.visibility === 'roadmap' ? t('roadmap.scope.teamVisible') : t('roadmap.scope.onlySelf') }}</span>
                </button>
                <button
                  v-if="activeQuizRecord && spaces.hasWritableTeam && activeQuizRecord.can_edit !== false"
                  type="button"
                  class="rm-mini-btn"
                  :title="t('roadmap.quiz.syncToTeamShortTitle')"
                  @click="openTeamSync('quiz', activeQuizRecord.id, t('roadmap.quiz.syncDefaultTitle', { name: selectedNode?.title || t('roadmap.node.fallbackName') }))"
                >
                  <Users :size="11" />
                  <span>{{ t('roadmap.scope.syncToTeam') }}</span>
                </button>
                <button
                  v-if="activeQuizRecord && activeQuizRecord.can_edit !== false"
                  type="button"
                  class="rm-mini-btn icon danger"
                  :title="t('roadmap.quiz.deleteCurrentTitle')"
                  :aria-label="t('roadmap.quiz.deleteCurrentTitle')"
                  @click="deleteQuizRecord(activeQuizRecord.id)"
                >
                  <Trash2 :size="12" />
                </button>
              </div>

              <!-- 历史测验记录与生成草稿切换标签 -->
              <div v-if="quizRecords.length || quizBusy" class="rm-quiz-history">
                <button
                  v-if="quizBusy || (quizSelectedId === 'draft' && quizDraft)"
                  type="button"
                  class="rm-quiz-chip"
                  :class="{ active: quizSelectedId === 'draft' }"
                  @click="quizSelectedId = 'draft'"
                >
                  {{ quizBusy ? t('roadmap.quiz.generatingShort') : t('roadmap.quiz.draftLabel') }}
                </button>
                <button
                  v-for="(rec, idx) in quizRecords"
                  :key="rec.id"
                  type="button"
                  class="rm-quiz-chip"
                  :class="{ active: quizSelectedId === rec.id }"
                  :title="`${rec.model_name ? rec.model_name + ' · ' : ''}${formatQuizTime(rec.created_at)}`"
                  @click="quizSelectedId = rec.id"
                >
                  #{{ quizRecords.length - idx }} · {{ formatQuizTime(rec.created_at) }}
                </button>
              </div>

              <!-- 测验错误提示与正文/加载/空态展示区 -->
              <p v-if="quizError" class="rm-err">{{ quizError }}</p>
              <!-- eslint-disable-next-line vue/no-v-html -->
              <div v-if="quizDisplayText" class="rm-md rm-quiz-out" v-html="renderMarkdown(quizDisplayText)" />
              <p v-else-if="quizBusy" class="rm-sub">{{ t('roadmap.quiz.aiGeneratingShort') }}</p>
              <p v-else-if="quizLoadingList" class="rm-sub">{{ t('roadmap.quiz.loadingHistory') }}</p>
              <p v-else-if="!quizError" class="rm-sub">{{ t('roadmap.quiz.emptySide') }}</p>
            </section>

            <!-- 当前选中节点的学习笔记列表卡片 -->
            <section v-if="selectedNode" class="rm-side-card rm-side-notes-card">
              <!-- 节点笔记卡片头部与新建/管理按钮 -->
              <div class="rm-side-head">
                <h3>
                  <FileText :size="13" class="rm-spark" />
                  <span>{{ t('roadmap.notes.listTitle') }}</span>
                  <span v-if="nodeNotes.length" class="rm-count-pill sm">{{ nodeNotes.length }}</span>
                </h3>
                <button
                  type="button"
                  class="rm-mini-btn note-btn"
                  @click="openNotesModal(selectedNode.id)"
                >
                  <Plus v-if="!nodeNotes.length" :size="11" />
                  <FileText v-else :size="11" />
                  <span>{{ nodeNotes.length ? t('roadmap.notes.manage') : t('common.actions.create') }}</span>
                </button>
              </div>

              <!-- 节点笔记错态、加载态、空态与列表展示 -->
              <p v-if="nodeNotesError" class="rm-err">{{ nodeNotesError }}</p>
              <p v-else-if="nodeNotesLoading && !nodeNotes.length" class="rm-sub">{{ t('roadmap.notes.loadingNodeList') }}</p>
              <p v-else-if="!nodeNotes.length" class="rm-sub">{{ t('roadmap.notes.emptyNodeList') }}</p>
              <div v-else class="rm-side-note-list">
                <!-- 节点笔记摘要条目列表 -->
                <button
                  v-for="note in nodeNotes"
                  :key="note.id"
                  type="button"
                  class="rm-side-note-item"
                  @click="openNotesModal(selectedNode.id, note.id)"
                >
                  <div class="rm-side-note-top">
                    <strong class="rm-side-note-title">{{ note.title }}</strong>
                    <span class="rm-scope-pill" :class="{ 'muted-scope': note.visibility !== 'roadmap' }">
                      {{ note.visibility === 'roadmap' ? t('roadmap.scope.team') : t('roadmap.scope.private') }}
                    </span>
                  </div>
                  <p v-if="stripMarkdown(note.content_md)" class="rm-side-note-snippet">
                    {{ stripMarkdown(note.content_md) }}
                  </p>
                  <div class="rm-side-note-meta">
                    <span>{{ formatQuizTime(note.updated_at) }}</span>
                    <span
                      v-for="sync in activeNoteSyncs(note)"
                      :key="sync.id"
                      class="rm-side-note-sync"
                      :title="sync.target_title"
                    >
                      {{ noteSyncLabel(sync) }}
                    </span>
                  </div>
                </button>
              </div>
            </section>

            <!-- 学习打卡录入表单卡片 -->
            <section v-if="checkinOpen" class="rm-side-card">
              <div class="rm-side-head">
                <h3>{{ t('roadmap.checkin.formTitle') }}</h3>
                <button type="button" class="rm-icon-btn" :aria-label="t('roadmap.checkin.closeAria')" @click="checkinOpen = false"><X :size="13" /></button>
              </div>
              <!-- 打卡时长、产出链接、心得及转存笔记选项表单 -->
              <div class="rm-checkin-form">
                <label class="rm-field">
                  <span>{{ t('roadmap.checkin.durationLabel') }}</span>
                  <input v-model.number="checkinMinutes" type="number" min="0" max="1440" />
                </label>
                <label class="rm-field">
                  <span>{{ t('roadmap.checkin.artifactLabel') }}</span>
                  <input v-model="checkinArtifact" placeholder="https://github.com/..." />
                </label>
                <label class="rm-field">
                  <span>{{ t('roadmap.checkin.reflectionLabel') }}</span>
                  <textarea v-model="checkinReflection" rows="3" :placeholder="t('roadmap.checkin.reflectionPlaceholder')" />
                </label>
                <label class="rm-save-chk">
                  <input v-model="checkinSaveNote" type="checkbox" />
                  <span>{{ t('roadmap.checkin.saveAsNote') }}</span>
                </label>
                <label v-if="canWriteCurrentTeamSpace" class="rm-save-chk">
                  <input v-model="checkinShareToRoadmap" type="checkbox" />
                  <span>{{ t('roadmap.checkin.shareToTeam') }}</span>
                </label>
                <!-- 打卡保存为笔记后同步发布为知识库文档选项 -->
                <div v-if="checkinSaveNote" class="rm-checkin-sync-row">
                  <label class="rm-save-chk">
                    <input v-model="checkinSyncDoc" type="checkbox" />
                    <span>{{ t('roadmap.checkin.alsoSyncAs') }}</span>
                  </label>
                  <select v-model="checkinSyncDocType" :disabled="!checkinSyncDoc" class="rm-sync-type-sel">
                    <option value="tech_doc">{{ t('roadmap.docTypes.tech_doc.option') }}</option>
                    <option value="blog">{{ t('roadmap.docTypes.blog.option') }}</option>
                    <option value="rfc">{{ t('roadmap.docTypes.rfc.option') }}</option>
                    <option value="faq">{{ t('roadmap.docTypes.faq.option') }}</option>
                  </select>
                </div>
                <!-- 打卡表单取消与提交按钮组 -->
                <div class="rm-form-actions">
                  <button type="button" class="ghost" @click="checkinOpen = false">{{ t('common.actions.cancel') }}</button>
                  <button type="button" class="primary" @click="submitCheckin">{{ t('roadmap.checkin.submit') }}</button>
                </div>
              </div>
            </section>

            <!-- 团队成员学习进度看板卡片 -->
            <section v-if="teamProgress.length" class="rm-side-card">
              <div class="rm-side-head">
                <h3>{{ t('roadmap.panel.teamBoardTitle') }}</h3>
                <span class="rm-count-pill sm">{{ teamProgress.length }}</span>
              </div>
              <!-- 团队成员掌握进度列表 -->
              <div class="rm-team-list">
                <div v-for="m in teamProgress" :key="m.user_id" class="rm-team-item">
                  <div class="rm-team-top">
                    <span class="rm-team-user">
                      <span class="rm-avatar">{{ memberInitial(m.display_name) }}</span>
                      <strong>{{ m.display_name }}</strong>
                    </span>
                    <span class="rm-team-nums" :title="t('roadmap.panel.teamBoardTooltip', { mastered: m.mastered_count, total: m.total_nodes, learning: m.learning_count })">
                      {{ m.mastered_count }}/{{ m.total_nodes }} · {{ memberPct(m) }}%
                    </span>
                  </div>
                  <div class="rm-team-track">
                    <div class="rm-team-fill" :style="{ width: `${memberPct(m)}%` }" />
                  </div>
                  <span v-if="m.learning_count" class="rm-team-sub">{{ t('roadmap.panel.teamBoardLearning', { count: m.learning_count }) }}</span>
                </div>
              </div>
            </section>

            <!-- 最近打卡动态卡片（支持个人与团队视角切换） -->
            <section class="rm-side-card">
              <div class="rm-side-head">
                <h3>{{ isCurrentTeamSpace && checkinScope === 'roadmap' ? t('roadmap.checkin.teamTitle') : t('roadmap.checkin.recentTitle') }}</h3>
                <!-- 打卡流视角切换器与记录计数 -->
                <div class="rm-checkin-head-right">
                  <div v-if="isCurrentTeamSpace" class="rm-seg sm" role="tablist" :aria-label="t('roadmap.checkin.scopeAria')">
                    <button type="button" :class="{ active: checkinScope === 'mine' }" @click="switchCheckinScope('mine')">{{ t('roadmap.scope.mine') }}</button>
                    <button type="button" :class="{ active: checkinScope === 'roadmap' }" @click="switchCheckinScope('roadmap')">{{ t('roadmap.scope.team') }}</button>
                  </div>
                  <span v-if="checkins.length" class="rm-count-pill sm">{{ checkins.length }}</span>
                </div>
              </div>
              <!-- 打卡流空态与历史打卡记录列表 -->
              <p v-if="!checkins.length" class="rm-sub">
                {{ isCurrentTeamSpace && checkinScope === 'roadmap' ? t('roadmap.checkin.emptyTeam') : t('roadmap.checkin.emptyMine') }}
              </p>
              <div v-else class="rm-checkin-list">
                <!-- 打卡历史条目与后续操作按钮组 -->
                <div v-for="c in checkins" :key="c.id" class="rm-checkin-item">
                  <div class="rm-checkin-top">
                    <span class="rm-checkin-title">
                      <strong>{{ c.checkin_date }}</strong>
                      <span v-if="isCurrentTeamSpace && c.author_name && c.can_edit === false" class="rm-scope-pill muted-scope">
                        {{ c.author_name }}
                      </span>
                      <span v-else-if="c.visibility === 'roadmap'" class="rm-scope-pill">{{ t('roadmap.scope.teamVisible') }}</span>
                    </span>
                    <span class="rm-meta-chip">{{ t('roadmap.time.minutes', { count: c.duration_minutes }) }}</span>
                  </div>
                  <!-- eslint-disable-next-line vue/no-v-html -->
                  <div v-if="c.reflection_md" class="rm-md rm-checkin-md" v-html="renderMarkdown(c.reflection_md)" />
                  <template v-for="(u, i) in c.artifact_urls" :key="i">
                    <a
                      v-if="safeExternalUrl(u)"
                      :href="safeExternalUrl(u)!"
                      target="_blank"
                      rel="noopener noreferrer"
                      class="rm-ext-chip"
                    >
                      <ExternalLink :size="11" />
                      <span>{{ u }}</span>
                    </a>
                  </template>
                  <!-- 单条打卡操作区：转笔记、切可见性、同步团队、查看文档 -->
                  <div class="rm-checkin-foot">
                    <button v-if="c.can_edit !== false" type="button" class="rm-mini-btn" @click="convertCheckinToNote(c.id)">
                      <FileText :size="11" />
                      <span>{{ t('roadmap.checkin.convertToNote') }}</span>
                    </button>
                    <button
                      v-if="canWriteCurrentTeamSpace && c.can_edit !== false"
                      type="button"
                      class="rm-mini-btn"
                      :title="c.visibility === 'roadmap' ? t('roadmap.scope.switchToPrivateTitle') : t('roadmap.scope.switchToTeamTitle')"
                      @click="toggleCheckinVisibility(c)"
                    >
                      <Users v-if="c.visibility === 'roadmap'" :size="11" />
                      <Lock v-else :size="11" />
                      <span>{{ c.visibility === 'roadmap' ? t('roadmap.scope.setPrivate') : t('roadmap.scope.teamVisible') }}</span>
                    </button>
                    <button
                      v-if="spaces.hasWritableTeam && c.can_edit !== false"
                      type="button"
                      class="rm-mini-btn"
                      :title="t('roadmap.checkin.syncToTeamTitle')"
                      @click="openTeamSync('checkin', c.id, t('roadmap.checkin.syncDefaultTitle', { title: detail?.title || t('roadmap.checkin.fallbackTitle'), date: c.checkin_date }))"
                    >
                      <Users :size="11" />
                      <span>{{ t('roadmap.scope.syncToTeam') }}</span>
                    </button>
                    <button
                      v-if="c.promoted_doc_id"
                      type="button"
                      class="rm-note-chip"
                      @click="emit('openDoc', c.promoted_doc_id)"
                    >
                      <FileText :size="11" />
                      <span>{{ t('roadmap.checkin.viewDoc') }}</span>
                    </button>
                  </div>
                </div>
              </div>
            </section>
          </aside>
        </div>
      </template>
    </template>

    <!-- Markdown 路线图导入弹窗 -->
    <RoadmapImportModal
      :open="importOpen"
      :space-id="props.spaceId"
      @close="importOpen = false"
      @imported="onRoadmapImported"
    />

    <!-- 路线图与节点学习笔记管理弹窗 -->
    <RoadmapNotesModal
      :open="notesModalOpen"
      :roadmap-id="detail?.id || activeId || ''"
      :roadmap-title="detail?.title || ''"
      :space-id="props.spaceId"
      :nodes="noteNodeOptions"
      :initial-node-id="notesInitialNodeId"
      :initial-note-id="notesInitialNoteId"
      @close="notesModalOpen = false"
      @changed="onNotesChanged"
      @open-doc="onOpenDocFromNotes"
    />

    <!-- AI 测验全屏沉浸式弹窗 -->
    <RoadmapQuizModal
      :open="quizExpanded && quizOpen"
      :node-title="quizNode?.title || ''"
      :node-meta="quizNodeMeta"
      :records="quizRecords"
      :selected-id="quizSelectedId"
      :draft-text="quizDraft"
      :busy="quizBusy"
      :loading-list="quizLoadingList"
      :error="quizError"
      :is-team-space="isCurrentTeamSpace"
      :can-sync-to-team="spaces.hasWritableTeam"
      @close="closeNodePanel"
      @restore="quizExpanded = false"
      @select="quizSelectedId = $event"
      @generate="quizNode && generateQuizForNode(quizNode)"
      @stop="stopQuizGeneration"
      @delete="deleteQuizRecord"
      @toggle-visibility="toggleQuizVisibility"
      @sync-to-team="openTeamSync('quiz', $event.id, t('roadmap.quiz.syncDefaultTitle', { name: quizNode?.title || t('roadmap.node.fallbackName') }))"
    />

    <!-- 路线图、测验与打卡同步至团队空间弹窗 -->
    <TeamSyncModal
      :open="teamSyncOpen"
      :source-kind="teamSyncKind"
      :source-id="teamSyncSourceId"
      :default-title="teamSyncTitle"
      @close="teamSyncOpen = false"
      @synced="onTeamSynced"
      @open-doc="teamSyncOpen = false; emit('openDoc', $event)"
    />
  </div>
</template>

<style scoped>
/* 面板根容器：启用容器查询并限制最大内容宽度 */
.rm-wrap {
  container-type: inline-size;
  max-width: 1160px;
  width: 100%;
  margin: 0 auto;
  min-width: 0;
  display: grid;
  gap: 16px;
}

/* 页面级错误横幅样式 */
.rm-err {
  margin: 0;
  padding: 9px 12px;
  border-radius: var(--radius-sm);
  border: 1px solid color-mix(in srgb, var(--accent-danger) 35%, transparent);
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
  font-size: 13px;
}

/* 页面级成功或同步提示横幅 */
.rm-notice {
  margin: 0;
  padding: 9px 12px;
  border-radius: var(--radius-sm);
  border: 1px solid color-mix(in srgb, var(--accent-warning) 35%, transparent);
  background: var(--accent-warning-soft);
  color: var(--accent-warning);
  font-size: 13px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

/* 总览头部与详情页顶部操作栏 */
.rm-overview-head,
.rm-detail-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  min-width: 0;
}

/* 顶部左侧图标与标题组合区 */
.rm-title-group {
  display: flex;
  align-items: center;
  gap: 11px;
  min-width: 0;
}

/* 标题左侧圆形/圆角图标底板 */
.rm-title-icon {
  width: 36px;
  height: 36px;
  border-radius: var(--radius-md);
  background: var(--accent-soft);
  border: 1px solid color-mix(in srgb, var(--accent-primary) 22%, transparent);
  color: var(--accent-primary);
  display: grid;
  place-items: center;
  flex-shrink: 0;
}

/* 标题与副标题垂直排布容器 */
.rm-title-text {
  display: grid;
  gap: 2px;
  min-width: 0;
}

/* 总览主标题排版 */
.rm-title-text h2 {
  margin: 0;
  font-size: 19px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--text-primary);
}

/* 次要说明与空态提示文本 */
.rm-sub {
  margin: 0;
  color: var(--text-muted);
  font-size: 12.5px;
  line-height: 1.5;
}

/* 通用数字统计胶囊角标 */
.rm-count-pill {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 22px;
  height: 20px;
  padding: 0 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  background: var(--bg-elevated);
  border: 1px solid var(--border-subtle);
  color: var(--text-secondary);
  font-variant-numeric: tabular-nums;
}

/* 小号计数胶囊（侧栏卡片标题用） */
.rm-count-pill.sm {
  height: 18px;
  min-width: 18px;
  padding: 0 6px;
  font-size: 10.5px;
}

/* 头部右侧按钮横向流式容器 */
.rm-head-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

/* 新建栏 / 展开内联表单容器 */
.rm-create-panel,
.rm-inline-form {
  background: var(--bg-surface);
  border: 1px solid color-mix(in srgb, var(--accent-primary) 35%, var(--border-subtle));
  border-radius: var(--radius-md);
  padding: 13px 15px;
  display: grid;
  gap: 10px;
  box-shadow: var(--shadow-xs);
}

/* 内联表单顶部标题与关闭按钮行 */
.rm-inline-form-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 13px;
}

/* 单行输入框与提交按钮排布 */
.rm-create-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

/* 单行创建输入框自适应撑满剩余宽度 */
.rm-create-row input {
  flex: 1;
  min-width: 220px;
}

/* 新增节点多字段四列网格 */
.rm-node-form-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
}

/* 单个表单字段标签与控件容器 */
.rm-field {
  display: grid;
  gap: 4px;
  font-size: 12px;
  color: var(--text-muted);
  min-width: 0;
}

/* 占两列的宽字段（如节点标题） */
.rm-field-wide {
  grid-column: span 2;
}

/* 占三列的链接字段（外部资料 URL） */
.rm-field-url {
  grid-column: span 3;
}

/* 占满整行的字段（如说明与学习目标） */
.rm-field-full {
  grid-column: 1 / -1;
}

/* 阶段卡片内部内联编辑表单 */
.rm-stage-edit-form {
  margin-top: 10px;
  padding: 12px 14px;
  border-radius: var(--radius-md);
  border: 1px solid color-mix(in srgb, var(--accent-primary) 35%, var(--border-subtle));
  background: var(--bg-canvas);
  display: grid;
  gap: 10px;
}

/* 节点卡片内联编辑表单 */
.rm-node-edit-form {
  padding: 13px 15px;
  border-radius: var(--radius-md);
  border: 1px solid color-mix(in srgb, var(--accent-primary) 45%, var(--border-subtle));
  background: var(--bg-surface);
  display: grid;
  gap: 10px;
  box-shadow: var(--shadow-xs);
}

/* 节点外部参考链接标题栏与列表 */
.rm-resource-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.rm-resource-list {
  display: grid;
  gap: 6px;
}

.rm-resource-row {
  display: grid;
  grid-template-columns: minmax(110px, 1fr) minmax(160px, 2fr) auto;
  gap: 6px;
  align-items: center;
}

/* 表单底部右对齐操作按钮组 */
.rm-form-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  flex-wrap: wrap;
}

/* 统计与热力图卡片 */
.rm-stats-card {
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-md);
  padding: 12px 15px;
  display: grid;
  gap: 12px;
  box-shadow: var(--shadow-xs);
  min-width: 0;
}

/* 统计摘要主行：左侧指标与右侧抽屉切换按钮 */
.rm-stats-main {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px 16px;
}

/* 统计摘要左侧指标流式容器 */
.rm-stats-left {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
  min-width: 0;
}

/* 连续学习天数火焰徽章 */
.rm-streak-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 10px;
  border-radius: 999px;
  background: var(--accent-warning-soft);
  border: 1px solid color-mix(in srgb, var(--accent-warning) 28%, transparent);
  color: var(--accent-warning);
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
}

/* 统计指标间竖向分隔线 */
.rm-stat-sep {
  width: 1px;
  height: 14px;
  background: var(--border-subtle);
}

/* 次要统计文字及高亮数字 */
.rm-stat-muted {
  color: var(--text-muted);
  font-size: 12.5px;
  white-space: nowrap;
}

.rm-stat-muted strong {
  color: var(--text-primary);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

/* 本周学习目标内联区域 */
.rm-weekly-inline {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

/* 本周目标分钟数紧凑输入框 */
.rm-goal-input {
  width: 58px;
  padding: 3px 6px;
  font-size: 12px;
  text-align: center;
  font-variant-numeric: tabular-nums;
}

/* 本周目标进度条底轨 */
.rm-goal-track {
  width: 96px;
  height: 6px;
  border-radius: 999px;
  background: var(--bg-elevated);
  border: 1px solid var(--border-subtle);
  overflow: hidden;
}

/* 本周目标进度条填充段 */
.rm-goal-fill {
  height: 100%;
  background: var(--accent-primary);
  border-radius: 999px;
  transition: width 0.25s ease;
}

/* 本周目标完成百分比文字 */
.rm-weekly-pct {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-secondary);
  font-variant-numeric: tabular-nums;
}

/* 热力图抽屉展开/收起触发按钮 */
.rm-hm-toggle {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 28px;
  padding: 0 10px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-secondary);
  font-size: 12px;
  cursor: pointer;
  white-space: nowrap;
  transition: border-color 0.14s ease, color 0.14s ease, background-color 0.14s ease;
}

.rm-hm-toggle:hover {
  border-color: var(--border-strong);
  color: var(--text-primary);
  background: var(--bg-elevated);
}

/* 热力图展开箭头旋转过渡 */
.rm-hm-caret {
  transition: transform 0.18s ease;
}

.rm-hm-caret.open {
  transform: rotate(180deg);
}

/* 热力图折叠抽屉内容区 */
.rm-hm-drawer {
  padding-top: 14px;
  border-top: 1px solid var(--border-subtle);
  display: grid;
  gap: 12px;
  min-width: 0;
}

/* 热力图抽屉头部：汇总数据与周数切换 */
.rm-hm-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
}

/* 热力图周期活跃天数与时长汇总 */
.rm-hm-summary {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 10px;
  font-size: 12px;
  color: var(--text-muted);
}

.rm-hm-summary strong {
  color: var(--text-primary);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

/* 热力图横向滚动容器（窄屏保护） */
.rm-hm-scroll {
  overflow-x: auto;
  padding: 2px 2px 4px;
}

/* 热力图整体二维网格布局（左星期列 + 上月份行 + 主日历区） */
.rm-hm-layout {
  display: grid;
  grid-template-columns: 20px minmax(0, 1fr);
  column-gap: 8px;
  row-gap: 6px;
  align-items: start;
  width: 100%;
  max-width: calc(var(--hm-weeks) * 23px + 28px);
  min-width: calc(var(--hm-weeks) * 13px + 28px);
}

/* 热力图左上角空白占位格 */
.rm-hm-corner {
  grid-column: 1;
  grid-row: 1;
  height: 15px;
}

/* 热力图顶部月份标注行 */
.rm-hm-months {
  grid-column: 2;
  grid-row: 1;
  display: grid;
  grid-template-columns: repeat(var(--hm-weeks), minmax(0, 1fr));
  column-gap: 3px;
  height: 15px;
  align-items: end;
}

.rm-hm-month {
  font-size: 10.5px;
  line-height: 1;
  color: var(--text-muted);
  white-space: nowrap;
  overflow: visible;
  font-variant-numeric: tabular-nums;
}

/* 热力图左侧星期缩写列（周一至周日） */
.rm-hm-weekdays {
  grid-column: 1;
  grid-row: 2;
  display: grid;
  grid-template-rows: repeat(7, 1fr);
  row-gap: 3px;
  align-self: stretch;
  align-items: center;
  justify-items: end;
  padding-right: 1px;
  font-size: 10.5px;
  line-height: 1;
  color: var(--text-muted);
}

/* 热力图周列集合与单周 7 天纵向网格 */
.rm-hm-weeks {
  grid-column: 2;
  grid-row: 2;
  display: grid;
  grid-template-columns: repeat(var(--hm-weeks), minmax(0, 1fr));
  column-gap: 3px;
}

.rm-hm-week {
  display: grid;
  grid-template-rows: repeat(7, auto);
  row-gap: 3px;
  min-width: 0;
}

/* 单个日期热力方格基础样式与交互态 */
.rm-hm-cell {
  position: relative;
  display: block;
  width: 100%;
  aspect-ratio: 1;
  padding: 0;
  border: 0;
  border-radius: 3px;
  background: var(--bg-elevated);
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--text-primary) 5%, transparent);
  cursor: pointer;
  outline: none;
  transition: transform 0.12s ease, box-shadow 0.12s ease;
}

/* 未来日期方格隐藏占位并禁用交互 */
.rm-hm-cell.is-future {
  visibility: hidden;
  pointer-events: none;
}

/* 当天日期外框高亮提示 */
.rm-hm-cell.is-today {
  outline: 1.5px solid var(--accent-primary);
  outline-offset: 0;
  z-index: 1;
}

/* 有效日期方格悬浮或键盘聚焦放大反馈 */
.rm-hm-cell:not(.is-future):hover,
.rm-hm-cell:not(.is-future):focus-visible {
  transform: scale(1.16);
  z-index: 2;
  box-shadow: 0 0 0 1.5px var(--border-strong);
}

/* 有打卡记录的方格聚焦时采用成功色描边 */
.rm-hm-cell.lv-1:not(.is-future):hover,
.rm-hm-cell.lv-2:not(.is-future):hover,
.rm-hm-cell.lv-3:not(.is-future):hover,
.rm-hm-cell.lv-4:not(.is-future):hover,
.rm-hm-cell.lv-1:not(.is-future):focus-visible,
.rm-hm-cell.lv-2:not(.is-future):focus-visible,
.rm-hm-cell.lv-3:not(.is-future):focus-visible,
.rm-hm-cell.lv-4:not(.is-future):focus-visible {
  box-shadow: 0 0 0 1.5px var(--accent-success);
}

/* 热力图 1 至 4 级打卡强度色阶（方格与图例共用） */
.rm-hm-cell.lv-1,
.rm-hm-legend-cell.lv-1 {
  background: color-mix(in srgb, var(--accent-success) 26%, var(--bg-elevated));
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--accent-success) 22%, transparent);
}

.rm-hm-cell.lv-2,
.rm-hm-legend-cell.lv-2 {
  background: color-mix(in srgb, var(--accent-success) 50%, var(--bg-elevated));
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--accent-success) 32%, transparent);
}

.rm-hm-cell.lv-3,
.rm-hm-legend-cell.lv-3 {
  background: color-mix(in srgb, var(--accent-success) 76%, var(--bg-elevated));
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--accent-success) 42%, transparent);
}

.rm-hm-cell.lv-4,
.rm-hm-legend-cell.lv-4 {
  background: var(--accent-success);
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--accent-success) 60%, transparent);
}

/* 热力图底部栏：悬浮日期详情与图例 */
.rm-hm-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  font-size: 11.5px;
  color: var(--text-muted);
}

/* 悬浮单日打卡详情提示文本 */
.rm-hm-hover {
  min-height: 18px;
  font-variant-numeric: tabular-nums;
}

.rm-hm-hover.active {
  color: var(--text-secondary);
}

.rm-hm-hover strong {
  color: var(--text-primary);
  font-weight: 600;
}

.rm-hm-hover-val {
  color: var(--accent-success);
  font-weight: 600;
}

/* 热力图少至多色阶图例组 */
.rm-hm-legend {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11px;
  color: var(--text-muted);
  white-space: nowrap;
}

.rm-hm-legend-cell {
  display: block;
  width: 11px;
  height: 11px;
  border-radius: 3px;
  background: var(--bg-elevated);
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--text-primary) 5%, transparent);
}

/* 筛选条与分段控件 */
.rm-filter-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
}

/* 搜索框容器及聚焦外环 */
.rm-search-box {
  display: flex;
  align-items: center;
  gap: 7px;
  height: 34px;
  padding: 0 8px 0 11px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-sm);
  color: var(--text-muted);
  flex: 1;
  min-width: 210px;
  max-width: 380px;
  box-shadow: var(--shadow-xs);
  transition: border-color 0.14s ease, box-shadow 0.14s ease;
}

.rm-search-box:focus-within {
  border-color: var(--accent-primary);
  box-shadow: 0 0 0 3px var(--accent-soft);
}

/* 搜索框内嵌裸输入框 */
.rm-search-box input {
  border: 0;
  background: transparent;
  padding: 0;
  flex: 1;
  min-width: 0;
  outline: none;
  box-shadow: none;
}

/* 通用分段选项卡容器 */
.rm-seg {
  display: inline-flex;
  align-items: center;
  padding: 3px;
  border-radius: var(--radius-sm);
  background: var(--bg-elevated);
  border: 1px solid var(--border-subtle);
  gap: 2px;
  flex-shrink: 0;
}

/* 分段选项卡单按钮及激活态 */
.rm-seg button {
  height: 26px;
  padding: 0 11px;
  border: 0;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--text-secondary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  transition: background-color 0.14s ease, color 0.14s ease, box-shadow 0.14s ease;
}

.rm-seg button:hover {
  color: var(--text-primary);
}

.rm-seg button.active {
  background: var(--bg-surface);
  color: var(--accent-primary);
  font-weight: 600;
  box-shadow: var(--shadow-xs);
}

/* 总览路线图自适应卡片网格 */
.rm-card-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(290px, 1fr));
  gap: 16px;
  align-items: stretch;
}

/* 单张路线图卡片容器与悬浮抬起效果 */
.rm-card {
  position: relative;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 208px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-lg);
  overflow: hidden;
  cursor: pointer;
  outline: none;
  box-shadow: var(--shadow-xs);
  transition: transform 0.16s ease, border-color 0.16s ease, box-shadow 0.16s ease;
}

.rm-card:hover,
.rm-card:focus-visible {
  transform: translateY(-2px);
  border-color: var(--accent-primary);
  box-shadow: var(--shadow-sm), 0 0 0 3px var(--accent-soft);
}

/* 卡片顶部状态装饰细条 */
.rm-card-strip {
  height: 3px;
  width: 100%;
  background: var(--border-subtle);
}

.rm-card.is-learning .rm-card-strip {
  background: var(--accent-primary);
}

.rm-card.is-done .rm-card-strip {
  background: var(--accent-success);
}

/* 卡片内部主体留白与纵向排版 */
.rm-card-body {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 15px 16px 13px;
  min-width: 0;
}

/* 卡片首行：徽章组与快捷按钮组 */
.rm-card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

/* 状态与空间归属徽章容器 */
.rm-card-badges {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
}

/* 学习状态胶囊徽章（未开始 / 进行中 / 已完成） */
.rm-status-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
  background: var(--bg-elevated);
  color: var(--text-muted);
  border: 1px solid var(--border-subtle);
}

.rm-status-pill.st-learning {
  background: var(--accent-soft);
  color: var(--accent-primary);
  border-color: color-mix(in srgb, var(--accent-primary) 26%, transparent);
}

.rm-status-pill.st-done {
  background: var(--accent-success-soft);
  color: var(--accent-success);
  border-color: color-mix(in srgb, var(--accent-success) 26%, transparent);
}

/* 状态指示小圆点 */
.rm-dot {
  display: inline-block;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
  flex-shrink: 0;
}

/* 空间可见性标签（团队共享 / 个人私有） */
.rm-scope-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 500;
  white-space: nowrap;
  background: var(--accent-purple-soft);
  color: var(--accent-purple);
}

.rm-scope-pill.muted-scope {
  background: var(--bg-elevated);
  color: var(--text-muted);
}

/* 卡片右上角快捷按钮组（悬浮时完全显色） */
.rm-card-quick {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  opacity: 0.65;
  transition: opacity 0.14s ease;
  flex-shrink: 0;
}

.rm-card:hover .rm-card-quick,
.rm-card:focus-within .rm-card-quick {
  opacity: 1;
}

/* 卡片标题最多两行截断 */
.rm-card-title {
  margin: 0;
  font-size: 15.5px;
  font-weight: 700;
  line-height: 1.4;
  letter-spacing: -0.01em;
  color: var(--text-primary);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  word-break: break-word;
}

/* 卡片简介最多两行截断 */
.rm-card-desc {
  margin: 0;
  font-size: 12.5px;
  line-height: 1.55;
  color: var(--text-muted);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  word-break: break-word;
}

/* 卡片底部掌握进度区域（自动推至卡片下方） */
.rm-card-progress {
  margin-top: auto;
  padding-top: 6px;
  display: grid;
  gap: 6px;
}

.rm-card-progress-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 12px;
  color: var(--text-muted);
  font-variant-numeric: tabular-nums;
}

.rm-card-pct {
  color: var(--text-primary);
  font-weight: 700;
}

/* 通用进度条底轨与小号变体 */
.rm-progress-track {
  height: 8px;
  border-radius: 999px;
  background: var(--bg-elevated);
  border: 1px solid var(--border-subtle);
  overflow: hidden;
}

.rm-progress-track.sm {
  height: 6px;
  border: 0;
}

/* 进度条填充与全部掌握成功色 */
.rm-progress-fill {
  height: 100%;
  border-radius: 999px;
  background: var(--accent-primary);
  transition: width 0.25s ease;
}

.rm-progress-fill.is-done {
  background: var(--accent-success);
}

/* 卡片页脚：更新时间与进入学习提示 */
.rm-card-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-top: 10px;
  border-top: 1px solid var(--border-subtle);
}

.rm-card-time {
  font-size: 11.5px;
  color: var(--text-muted);
  white-space: nowrap;
}

.rm-card-enter {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  font-weight: 600;
  color: var(--accent-primary);
  white-space: nowrap;
}

/* 悬浮卡片时向右轻移的进入箭头 */
.rm-enter-arrow {
  transition: transform 0.16s ease;
}

.rm-card:hover .rm-enter-arrow {
  transform: translateX(3px);
}

/* 网格末尾新建路线图虚线入口卡片 */
.rm-card-new {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 7px;
  min-height: 208px;
  padding: 20px;
  border: 1.5px dashed var(--border-strong);
  border-radius: var(--radius-lg);
  background: color-mix(in srgb, var(--bg-surface) 60%, transparent);
  color: var(--text-secondary);
  cursor: pointer;
  text-align: center;
  transition: border-color 0.15s ease, background-color 0.15s ease, color 0.15s ease;
}

.rm-card-new:hover {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
  color: var(--accent-primary);
}

/* 新建卡片圆形加号图标 */
.rm-new-icon {
  width: 38px;
  height: 38px;
  border-radius: 50%;
  background: var(--bg-elevated);
  display: grid;
  place-items: center;
  transition: background-color 0.15s ease;
}

.rm-card-new:hover .rm-new-icon {
  background: var(--bg-surface);
}

.rm-card-new strong {
  font-size: 13.5px;
}

.rm-card-new span {
  font-size: 11.5px;
  color: var(--text-muted);
}

/* 空态卡片（加载中 / 无数据 / 无匹配结果共用） */
.rm-empty-card {
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-lg);
  padding: 40px 24px;
  display: grid;
  justify-items: center;
  text-align: center;
  gap: 10px;
  box-shadow: var(--shadow-xs);
}

/* 紧凑内边距空态变体 */
.rm-empty-card.rm-empty-compact {
  padding: 28px 20px;
}

.rm-empty-card h3 {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  color: var(--text-primary);
}

/* 空态中心大图标容器 */
.rm-empty-icon {
  width: 52px;
  height: 52px;
  border-radius: var(--radius-md);
  background: var(--accent-soft);
  border: 1px solid color-mix(in srgb, var(--accent-primary) 22%, transparent);
  color: var(--accent-primary);
  display: grid;
  place-items: center;
  margin-bottom: 2px;
}

/* 详情视图顶部返回总览按钮 */
.rm-back-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 32px;
  padding: 0 11px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--text-secondary);
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  box-shadow: var(--shadow-xs);
  transition: border-color 0.14s ease, color 0.14s ease, background-color 0.14s ease;
}

.rm-back-btn:hover {
  border-color: var(--accent-primary);
  color: var(--accent-primary);
  background: var(--accent-soft);
}

/* 详情页概览主卡片 */
.rm-hero {
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-lg);
  padding: 20px 22px 16px;
  display: grid;
  gap: 14px;
  box-shadow: var(--shadow-xs);
  min-width: 0;
}

/* 概览顶部标题块与右侧百分比统计区 */
.rm-hero-top {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  flex-wrap: wrap;
  gap: 16px;
  min-width: 0;
}

.rm-hero-title-block {
  display: grid;
  gap: 8px;
  flex: 1;
  min-width: 240px;
}

.rm-hero-title-block h2 {
  margin: 0;
  font-size: 22px;
  font-weight: 700;
  letter-spacing: -0.02em;
  line-height: 1.3;
  color: var(--text-primary);
  word-break: break-word;
}

/* 概览右上角完成率统计框 */
.rm-hero-stats {
  display: grid;
  justify-items: end;
  gap: 2px;
  flex-shrink: 0;
  padding: 10px 14px;
  border-radius: var(--radius-md);
  background: var(--bg-canvas);
  border: 1px solid var(--border-subtle);
  font-variant-numeric: tabular-nums;
}

.rm-hero-pct {
  font-size: 24px;
  line-height: 1.1;
  font-weight: 700;
  color: var(--text-primary);
}

.rm-hero-stats span {
  font-size: 11.5px;
  color: var(--text-muted);
  white-space: nowrap;
}

/* 详情概览底部快捷工具栏 */
.rm-hero-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding-top: 2px;
}

/* Markdown 内容安全排版与基础正文容器 */
.rm-md {
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--text-muted);
  word-break: break-word;
}

/* Markdown 段落、加粗、行内代码与链接样式 */
.rm-md :deep(p) {
  margin: 0 0 4px;
}

.rm-md :deep(p:last-child) {
  margin-bottom: 0;
}

.rm-md :deep(strong) {
  color: var(--text-secondary);
  font-weight: 600;
}

.rm-md :deep(code) {
  font-family: var(--font-mono);
  font-size: 11.5px;
  padding: 1px 5px;
  border-radius: var(--radius-xs);
  background: var(--bg-elevated);
  color: var(--text-primary);
}

.rm-md :deep(a) {
  color: var(--accent-primary);
  text-decoration: none;
}

.rm-md :deep(a:hover) {
  text-decoration: underline;
}

/* Markdown 有序与无序列表缩进 */
.rm-md :deep(ul),
.rm-md :deep(ol) {
  margin: 4px 0;
  padding-left: 18px;
}

/* 不同区域的 Markdown 字号与色彩微调 */
.rm-hero-desc {
  font-size: 13px;
  color: var(--text-secondary);
}

.rm-stage-desc {
  font-size: 12px;
}

.rm-node-goal {
  font-size: 12px;
}

.rm-checkin-md {
  font-size: 12.5px;
  color: var(--text-secondary);
}

/* 详情主侧分栏（基于容器宽度自适应，避免右侧 AI 栏展开时挤爆） */
.rm-split {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 340px;
  gap: 16px;
  align-items: start;
  min-width: 0;
}

/* 主区与侧栏纵向卡片间距 */
.rm-split-main,
.rm-split-side {
  display: grid;
  gap: 14px;
  min-width: 0;
}

/* 右侧辅助栏吸顶滚动容器 */
.rm-split-side {
  position: sticky;
  top: 12px;
  align-content: start;
  max-height: calc(100vh - 114px);
  overflow-y: auto;
  padding: 0 2px 12px;
}

/* 阶段卡片容器 */
.rm-stage-card {
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-lg);
  padding: 14px 16px;
  display: grid;
  gap: 12px;
  min-width: 0;
  box-shadow: var(--shadow-xs);
}

/* 阶段头部：左侧折叠标题与右侧进度元信息 */
.rm-stage-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  min-width: 0;
}

/* 阶段折叠触发按钮 */
.rm-stage-toggle {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  flex: 1;
  min-width: 0;
  border: 0;
  background: transparent;
  padding: 0;
  text-align: left;
  cursor: pointer;
  color: inherit;
}

/* 阶段折叠展开指示箭头 */
.rm-stage-caret {
  margin-top: 3px;
  color: var(--text-muted);
  flex-shrink: 0;
}

/* 阶段标题与描述堆叠容器 */
.rm-stage-title-wrap {
  display: grid;
  gap: 3px;
  min-width: 0;
}

.rm-stage-title-wrap h3 {
  margin: 0;
  font-size: 15px;
  font-weight: 700;
  color: var(--text-primary);
  line-height: 1.4;
}

/* 阶段右侧进度条、百分比与快捷加号容器 */
.rm-stage-meta {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
  padding-top: 1px;
}

/* 阶段迷你进度条底轨与填充段 */
.rm-stage-bar {
  width: 56px;
  height: 5px;
  border-radius: 999px;
  background: var(--bg-elevated);
  overflow: hidden;
}

.rm-stage-bar-fill {
  height: 100%;
  background: var(--accent-success);
  border-radius: 999px;
  transition: width 0.25s ease;
}

/* 阶段完成度胶囊（全部完成时切换成功色） */
.rm-stage-pct {
  font-size: 11px;
  font-weight: 600;
  padding: 2px 8px;
  border-radius: 999px;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
  background: var(--bg-elevated);
  color: var(--text-secondary);
}

.rm-stage-pct.done {
  background: var(--accent-success-soft);
  color: var(--accent-success);
}

/* 阶段内无节点时的占位提示条 */
.rm-stage-empty {
  margin: 0;
  padding: 12px;
  border-radius: var(--radius-sm);
  background: var(--bg-canvas);
  color: var(--text-muted);
  font-size: 12.5px;
  text-align: center;
}

/* 阶段下属节点列表容器 */
.rm-node-list {
  display: grid;
  gap: 8px;
  min-width: 0;
}

/* 单个学习节点条目（左侧状态色条 + 选中高亮） */
.rm-node-item {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 11px 12px;
  background: var(--bg-canvas);
  border: 1px solid var(--border-subtle);
  border-left: 3px solid var(--border-strong);
  border-radius: var(--radius-md);
  min-width: 0;
  cursor: pointer;
  transition: border-color 0.14s ease, background-color 0.14s ease, box-shadow 0.14s ease;
}

.rm-node-item:hover {
  border-color: var(--border-strong);
  background: color-mix(in srgb, var(--bg-surface) 70%, var(--bg-canvas));
}

.rm-node-item:focus-visible {
  outline: 2px solid var(--accent-primary);
  outline-offset: 1px;
}

/* 节点当前被选中查看侧栏时的强调边框 */
.rm-node-item.is-selected {
  border-color: color-mix(in srgb, var(--accent-primary) 55%, var(--border-subtle));
  background: color-mix(in srgb, var(--accent-soft) 55%, var(--bg-surface));
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--accent-primary) 16%, transparent);
}

/* 节点不同掌握状态对应的左侧色条样式 */
.rm-node-item.st-learning {
  border-left-color: var(--accent-primary);
}

.rm-node-item.st-mastered {
  border-left-color: var(--accent-success);
  opacity: 0.88;
}

.rm-node-item.st-review {
  border-left-color: var(--accent-warning);
}

/* 节点主体内容与顶行排布 */
.rm-node-content {
  flex: 1;
  min-width: 0;
  display: grid;
  gap: 6px;
}

.rm-node-topline {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
}

/* 节点内联状态切换下拉框及状态配色 */
.rm-status-select {
  height: 26px;
  padding: 0 8px;
  font-size: 12px;
  font-weight: 500;
  border-radius: var(--radius-xs);
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--text-secondary);
  cursor: pointer;
  flex-shrink: 0;
}

.rm-status-select.st-learning {
  border-color: color-mix(in srgb, var(--accent-primary) 40%, transparent);
  background: var(--accent-soft);
  color: var(--accent-primary);
}

.rm-status-select.st-mastered {
  border-color: color-mix(in srgb, var(--accent-success) 40%, transparent);
  background: var(--accent-success-soft);
  color: var(--accent-success);
}

.rm-status-select.st-review {
  border-color: color-mix(in srgb, var(--accent-warning) 40%, transparent);
  background: var(--accent-warning-soft);
  color: var(--accent-warning);
}

/* 节点难度/类型分类标签（必修 / 进阶 / 实战 / 源码） */
.rm-diff-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 7px;
  border-radius: var(--radius-xs);
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
  flex-shrink: 0;
  background: var(--bg-elevated);
  color: var(--text-secondary);
}

.rm-diff-pill.df-required {
  background: var(--accent-soft);
  color: var(--accent-primary);
}

.rm-diff-pill.df-advanced {
  background: var(--accent-purple-soft);
  color: var(--accent-purple);
}

.rm-diff-pill.df-project {
  background: var(--accent-warning-soft);
  color: var(--accent-warning);
}

.rm-diff-pill.df-source_code {
  background: var(--accent-success-soft);
  color: var(--accent-success);
}

/* 节点标题排版（已掌握时追加删除线弱化） */
.rm-node-title {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--text-primary);
  line-height: 1.4;
  word-break: break-word;
}

.rm-node-item.st-mastered .rm-node-title {
  text-decoration: line-through;
  color: var(--text-muted);
}

/* 节点下方元信息标签流 */
.rm-node-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
}

/* 工时、外链、关联文档三类紧凑徽章共用尺寸 */
.rm-meta-chip,
.rm-ext-chip,
.rm-note-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 22px;
  padding: 0 7px;
  border-radius: var(--radius-xs);
  font-size: 11.5px;
  white-space: nowrap;
  max-width: 260px;
}

/* 预估时长 / 打卡时长灰色徽章 */
.rm-meta-chip {
  background: var(--bg-elevated);
  color: var(--text-muted);
  font-variant-numeric: tabular-nums;
}

/* 外部学习资源链接胶囊 */
.rm-ext-chip {
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  color: var(--accent-primary);
  text-decoration: none;
  overflow: hidden;
  transition: border-color 0.14s ease, background-color 0.14s ease;
}

.rm-ext-chip span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rm-ext-chip:hover {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
}

/* 关联知识库文档紫色跳转按钮 */
.rm-note-chip {
  border: 1px solid color-mix(in srgb, var(--accent-purple) 30%, transparent);
  background: var(--accent-purple-soft);
  color: var(--accent-purple);
  cursor: pointer;
}

/* 节点右侧操作按钮组 */
.rm-node-actions {
  display: flex;
  align-items: center;
  gap: 5px;
  flex-shrink: 0;
}

/* 紧凑型工具按钮（节点行与侧栏卡片共用） */
.rm-mini-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  height: 26px;
  padding: 0 9px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--text-secondary);
  border-radius: var(--radius-xs);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
  flex-shrink: 0;
  transition: border-color 0.14s ease, color 0.14s ease, background-color 0.14s ease;
}

.rm-mini-btn:hover {
  border-color: var(--border-strong);
  color: var(--text-primary);
  background: var(--bg-elevated);
}

/* 纯图标小按钮与危险操作悬浮态 */
.rm-mini-btn.icon {
  width: 26px;
  padding: 0;
}

.rm-mini-btn.danger:hover {
  border-color: color-mix(in srgb, var(--accent-danger) 40%, transparent);
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
}

/* 右侧辅助卡片基础外观 */
.rm-side-card {
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-lg);
  padding: 14px 15px;
  display: grid;
  gap: 10px;
  min-width: 0;
  box-shadow: var(--shadow-xs);
}

/* 辅助卡片头部标题行 */
.rm-side-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.rm-side-head h3 {
  margin: 0;
  font-size: 13.5px;
  font-weight: 700;
  color: var(--text-primary);
  display: inline-flex;
  align-items: center;
  gap: 5px;
}

/* 侧栏强调图标配色 */
.rm-spark {
  color: var(--accent-primary);
}

/* AI 测验侧栏卡片高亮描边与目标节点条 */
.rm-quiz-card {
  border-color: color-mix(in srgb, var(--accent-primary) 35%, var(--border-subtle));
}

.rm-quiz-target {
  margin: 0;
  font-size: 12px;
  font-weight: 600;
  color: var(--accent-primary);
  padding: 4px 8px;
  border-radius: var(--radius-xs);
  background: var(--accent-soft);
}

/* 测验卡片头部按钮与操作工具栏 */
.rm-quiz-head-btns {
  display: inline-flex;
  align-items: center;
  gap: 2px;
}

.rm-quiz-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

/* 历史测验记录切换标签列表 */
.rm-quiz-history {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  max-height: 76px;
  overflow: auto;
}

.rm-quiz-chip {
  height: 24px;
  padding: 0 8px;
  border-radius: 999px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-secondary);
  font-size: 11px;
  cursor: pointer;
}

.rm-quiz-chip:hover {
  border-color: var(--border-strong);
  color: var(--text-primary);
}

.rm-quiz-chip.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
  color: var(--accent-primary);
  font-weight: 600;
}

/* 已有测验记录时的节点测验按钮高亮 */
.rm-mini-btn.quiz-btn.has-count {
  border-color: color-mix(in srgb, var(--accent-primary) 35%, var(--border-subtle));
  background: var(--accent-soft);
  color: var(--accent-primary);
}

/* 节点笔记侧栏卡片与可滚动摘要列表 */
.rm-side-notes-card {
  border-color: color-mix(in srgb, var(--accent-primary) 22%, var(--border-subtle));
}

.rm-side-note-list {
  display: grid;
  gap: 8px;
  max-height: 360px;
  overflow: auto;
  padding-right: 2px;
}

/* 侧栏单条笔记摘要按钮 */
.rm-side-note-item {
  width: 100%;
  text-align: left;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  border-radius: var(--radius-sm);
  padding: 9px 10px;
  display: grid;
  gap: 5px;
  cursor: pointer;
  transition: border-color 0.14s ease, background-color 0.14s ease;
}

.rm-side-note-item:hover {
  border-color: color-mix(in srgb, var(--accent-primary) 45%, var(--border-subtle));
  background: var(--bg-elevated);
}

/* 笔记条目首行标题与可见性标签 */
.rm-side-note-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-width: 0;
}

.rm-side-note-title {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  min-width: 0;
}

/* 笔记内容两行预览摘要 */
.rm-side-note-snippet {
  margin: 0;
  font-size: 12px;
  line-height: 1.45;
  color: var(--text-muted);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  word-break: break-word;
}

/* 笔记底部更新时间与同步状态标签 */
.rm-side-note-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
  font-size: 11px;
  color: var(--text-muted);
}

.rm-side-note-sync {
  padding: 0 5px;
  border-radius: 4px;
  background: var(--accent-soft);
  color: var(--accent-primary);
  font-weight: 500;
}

/* AI 测验正文滚动容器与深层 Markdown 排版 */
.rm-quiz-out {
  max-height: 520px;
  overflow: auto;
  color: var(--text-primary);
  font-size: 13px;
  line-height: 1.68;
  padding-right: 4px;
}

/* 测验正文各级小标题间距 */
.rm-quiz-out :deep(h1),
.rm-quiz-out :deep(h2),
.rm-quiz-out :deep(h3),
.rm-quiz-out :deep(h4) {
  margin: 12px 0 6px;
  font-size: 13.5px;
  color: var(--text-primary);
  font-weight: 700;
}

.rm-quiz-out :deep(*:first-child) {
  margin-top: 0;
}

.rm-quiz-out :deep(p) {
  margin: 0 0 8px;
}

/* 测验正文代码块与引用块样式 */
.rm-quiz-out :deep(pre) {
  margin: 8px 0;
  padding: 8px 10px;
  border-radius: 8px;
  background: var(--bg-canvas);
  border: 1px solid var(--border-subtle);
  overflow: auto;
}

.rm-quiz-out :deep(pre code) {
  padding: 0;
  background: transparent;
}

.rm-quiz-out :deep(blockquote) {
  margin: 8px 0;
  padding: 6px 10px;
  border-left: 3px solid var(--accent-primary);
  background: var(--bg-canvas);
  color: var(--text-secondary);
}

/* 测验参考答案折叠面板样式 */
.rm-quiz-out :deep(details) {
  margin: 8px 0;
  padding: 7px 10px;
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  background: var(--bg-canvas);
}

.rm-quiz-out :deep(summary) {
  cursor: pointer;
  font-weight: 600;
  color: var(--accent-primary);
}

.rm-quiz-out :deep(details[open] summary) {
  margin-bottom: 6px;
}

/* 打卡表单与复选框行 */
.rm-checkin-form {
  display: grid;
  gap: 10px;
}

.rm-save-chk {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--text-secondary);
  cursor: pointer;
}

/* 团队成员进度看板列表与条目 */
.rm-team-list {
  display: grid;
  gap: 11px;
}

.rm-team-item {
  display: grid;
  gap: 5px;
  min-width: 0;
}

.rm-team-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-width: 0;
}

/* 成员姓名与首字头像 */
.rm-team-user {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}

.rm-team-user strong {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rm-avatar {
  width: 22px;
  height: 22px;
  border-radius: 50%;
  background: var(--accent-soft);
  color: var(--accent-primary);
  font-size: 11px;
  font-weight: 700;
  display: grid;
  place-items: center;
  flex-shrink: 0;
}

/* 成员掌握统计数字与进度条 */
.rm-team-nums {
  font-size: 11.5px;
  color: var(--text-muted);
  white-space: nowrap;
  flex-shrink: 0;
  font-variant-numeric: tabular-nums;
}

.rm-team-track {
  height: 6px;
  border-radius: 999px;
  background: var(--bg-elevated);
  overflow: hidden;
}

.rm-team-fill {
  height: 100%;
  background: var(--accent-primary);
  border-radius: 999px;
  transition: width 0.25s ease;
}

.rm-team-sub {
  font-size: 11px;
  color: var(--text-muted);
}

/* 最近打卡历史记录列表 */
.rm-checkin-list {
  display: grid;
  gap: 10px;
}

.rm-checkin-item {
  display: grid;
  gap: 6px;
  padding-top: 10px;
  border-top: 1px solid var(--border-subtle);
  min-width: 0;
}

.rm-checkin-item:first-child {
  padding-top: 0;
  border-top: 0;
}

/* 打卡条目顶部日期、作者与时长行 */
.rm-checkin-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 12.5px;
}

/* 时间轴视图外层列表与单行双列布局 */
.rm-timeline {
  display: grid;
  gap: 12px;
}

.rm-tl-item {
  display: grid;
  grid-template-columns: 30px minmax(0, 1fr);
  gap: 12px;
}

/* 时间轴左侧轨道：序号圆形徽章与纵向连线 */
.rm-tl-rail {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
}

.rm-tl-marker {
  width: 28px;
  height: 28px;
  border-radius: 50%;
  background: var(--accent-primary);
  color: #fff;
  font-size: 12px;
  font-weight: 700;
  display: grid;
  place-items: center;
  flex-shrink: 0;
}

.rm-tl-line {
  width: 2px;
  flex: 1;
  background: var(--border-subtle);
  border-radius: 99px;
}

/* 时间轴右侧阶段卡片与节点流式标签 */
.rm-tl-body {
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-lg);
  padding: 14px 16px;
  display: grid;
  gap: 10px;
  min-width: 0;
  box-shadow: var(--shadow-xs);
}

.rm-tl-nodes {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

/* 时间轴节点胶囊及各掌握状态配色 */
.rm-tl-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  padding: 4px 9px;
  border-radius: var(--radius-sm);
  background: var(--bg-canvas);
  border: 1px solid var(--border-subtle);
  color: var(--text-secondary);
}

.rm-tl-chip .rm-dot {
  color: var(--text-muted);
}

.rm-tl-chip small {
  color: var(--text-muted);
  font-size: 11px;
}

.rm-tl-chip.st-mastered {
  border-color: color-mix(in srgb, var(--accent-success) 38%, transparent);
  background: var(--accent-success-soft);
  color: var(--accent-success);
}

.rm-tl-chip.st-mastered .rm-dot {
  color: var(--accent-success);
}

.rm-tl-chip.st-learning {
  border-color: color-mix(in srgb, var(--accent-primary) 38%, transparent);
  background: var(--accent-soft);
  color: var(--accent-primary);
}

.rm-tl-chip.st-learning .rm-dot {
  color: var(--accent-primary);
}

.rm-tl-chip.st-review {
  border-color: color-mix(in srgb, var(--accent-warning) 38%, transparent);
  background: var(--accent-warning-soft);
  color: var(--accent-warning);
}

.rm-tl-chip.st-review .rm-dot {
  color: var(--accent-warning);
}

/* 通用输入框、下拉选择与多行文本域 */
input,
select,
textarea {
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  border-radius: var(--radius-sm);
  padding: 7px 10px;
  font-size: 13px;
  font-family: inherit;
  outline: none;
  min-width: 0;
  transition: border-color 0.14s ease, box-shadow 0.14s ease;
}

/* 表单控件聚焦蓝色高亮外环 */
input:focus,
select:focus,
textarea:focus {
  border-color: var(--accent-primary);
  box-shadow: 0 0 0 3px var(--accent-soft);
}

textarea {
  resize: vertical;
  line-height: 1.5;
}

/* 主按钮与描边次按钮共用尺寸与过渡 */
.primary,
.ghost {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 32px;
  padding: 0 12px;
  border-radius: var(--radius-sm);
  cursor: pointer;
  font-size: 12.5px;
  font-weight: 500;
  white-space: nowrap;
  flex-shrink: 0;
  transition: filter 0.14s ease, border-color 0.14s ease, background-color 0.14s ease, color 0.14s ease;
}

/* 主题色实心主按钮 */
.primary {
  border: 1px solid var(--accent-primary);
  background: var(--accent-primary);
  color: #fff;
}

.primary:hover:not(:disabled) {
  filter: brightness(1.07);
}

.primary:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

/* 次级描边按钮及激活/危险/纯图标变体 */
.ghost {
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--text-primary);
}

.ghost:hover {
  border-color: var(--border-strong);
  background: var(--bg-elevated);
}

.ghost.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
  color: var(--accent-primary);
}

.ghost.danger {
  color: var(--accent-danger);
}

.ghost.danger:hover {
  border-color: color-mix(in srgb, var(--accent-danger) 40%, transparent);
  background: var(--accent-danger-soft);
}

.ghost.icon-only {
  width: 32px;
  padding: 0;
}

/* 轻量化无边框图标按钮 */
.rm-icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  padding: 0;
  border: 0;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color 0.12s ease, color 0.12s ease;
}

.rm-icon-btn:hover {
  background: var(--bg-elevated);
  color: var(--text-primary);
}

.rm-icon-btn.danger:hover {
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
}

/* 容器查询（中等宽度 <= 860px）：取消双栏吸顶并收敛节点表单为两列 */
@container (max-width: 860px) {
  .rm-split {
    grid-template-columns: minmax(0, 1fr);
  }
  .rm-split-side {
    position: static;
    max-height: none;
    overflow-y: visible;
    padding: 0;
  }
  .rm-node-form-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .rm-field-wide,
  .rm-field-url {
    grid-column: span 2;
  }
}

/* 容器查询（窄容器 <= 600px）：单列表单、节点纵向堆叠与移动端操作常显 */
@container (max-width: 600px) {
  .rm-node-form-grid {
    grid-template-columns: minmax(0, 1fr);
  }
  .rm-field-wide,
  .rm-field-url {
    grid-column: span 1;
  }
  .rm-resource-row {
    grid-template-columns: minmax(0, 1fr);
  }
  .rm-node-item {
    flex-direction: column;
    align-items: stretch;
  }
  .rm-node-actions {
    justify-content: flex-end;
    padding-top: 6px;
    border-top: 1px solid var(--border-subtle);
  }
  .rm-stage-bar {
    display: none;
  }
  .rm-hero-stats {
    justify-items: start;
    width: 100%;
    grid-auto-flow: column;
    align-items: baseline;
    justify-content: space-between;
  }
  .rm-card-quick {
    opacity: 1;
  }
  .rm-stat-sep {
    display: none;
  }
}

/* 移动端视口兜底（<= 640px）：总览卡片与表单强制单列 */
@media (max-width: 640px) {
  .rm-card-grid {
    grid-template-columns: minmax(0, 1fr);
  }
  .rm-node-form-grid {
    grid-template-columns: minmax(0, 1fr);
  }
  .rm-field-wide,
  .rm-field-url {
    grid-column: span 1;
  }
  .rm-card-quick {
    opacity: 1;
  }
}

/* 关联文档类型前缀微标与节点笔记强调按钮 */
.rm-doc-type-tag {
  font-size: 10px;
  font-weight: 600;
  padding: 0 4px;
  border-radius: 3px;
  background: color-mix(in srgb, var(--accent-primary) 16%, transparent);
}

.rm-mini-btn.note-btn {
  color: var(--accent-primary);
  border-color: color-mix(in srgb, var(--accent-primary) 30%, var(--border-subtle));
}

/* 打卡转存后同步发布文档的子选项行与类型下拉框 */
.rm-checkin-sync-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding-left: 18px;
}

.rm-sync-type-sel {
  height: 26px;
  padding: 0 8px;
  font-size: 12px;
  border-radius: 6px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
}

/* 打卡条底部操作组、头部视角切换及标题组合 */
.rm-checkin-foot {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 2px;
}

.rm-checkin-head-right {
  display: flex;
  align-items: center;
  gap: 6px;
}

.rm-checkin-title {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

/* 小号分段控件按钮尺寸（侧栏个人/团队切换） */
.rm-seg.sm button {
  padding: 2px 7px;
  font-size: 11px;
}

/* 间隔重复到期复习提醒卡片与条目布局 */
.rm-due-card {
  display: grid;
  gap: 8px;
  padding: 12px 14px;
  border-radius: 12px;
  border: 1px solid color-mix(in srgb, var(--accent-warning) 45%, var(--border-subtle));
  background: color-mix(in srgb, var(--accent-warning) 8%, var(--bg-surface));
}

.rm-due-head, .rm-due-row, .rm-due-btns {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.rm-due-head, .rm-due-row {
  justify-content: space-between;
}

/* 待复习列表容器与单节点信息文本 */
.rm-due-list {
  display: grid;
  gap: 6px;
}

.rm-due-info {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 13px;
}
</style>
