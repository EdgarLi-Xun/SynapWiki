<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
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
import { marked } from 'marked'
import { formatDate, formatDateTime } from '../../i18n'
import { api, ApiClientError } from '../../lib/api'
import { sanitizeHtml } from '../../lib/sanitize'
import { postSSE } from '../../lib/sse'
import { useSpaceStore } from '../../stores/space'
import TeamSyncModal, { type SyncSourceKind } from '../modals/TeamSyncModal.vue'
import RoadmapGraph from './RoadmapGraph.vue'
import RoadmapImportModal from './RoadmapImportModal.vue'
import RoadmapNotesModal from './RoadmapNotesModal.vue'
import RoadmapQuizModal, { type QuizRecordItem } from './RoadmapQuizModal.vue'
import { confirmDialog } from '../ui/dialog'

type RoadmapSummary = {
  id: string
  title: string
  description: string | null
  is_team_shared?: boolean
  default_view?: string
  node_count: number
  mastered_count: number
  updated_at?: string
}

type LinkedDocSummary = {
  id: string
  space_id: string
  title: string
  doc_type: 'rfc' | 'tech_doc' | 'faq' | 'blog'
  status: string
}

type NodeView = {
  id: string
  stage_id: string | null
  title: string
  goal_md?: string | null
  difficulty: 'required' | 'advanced' | 'project' | 'source_code'
  estimated_hours: number | null
  linked_doc_ids: string[]
  linked_docs?: LinkedDocSummary[]
  prerequisite_ids?: string[]
  graph_pos?: { x: number; y: number } | null
  external_resources: { title?: string; url?: string }[]
  progress_status: 'todo' | 'learning' | 'mastered' | 'review'
  quiz_count?: number
  note_count?: number
}

type NodeNoteSyncSummary = {
  id: string
  target_kind: 'document' | 'inbox'
  target_doc_type?: 'rfc' | 'tech_doc' | 'faq' | 'blog'
  target_title: string
  target_deleted: boolean
}

type NodeNoteSummary = {
  id: string
  node_id: string | null
  title: string
  content_md: string
  visibility: 'private' | 'roadmap'
  syncs?: NodeNoteSyncSummary[]
  updated_at: string
}

type StageView = {
  id: string
  title: string
  description?: string | null
  estimated_hours: number | null
  nodes: NodeView[]
}

type RoadmapDetail = {
  id: string
  title: string
  description: string | null
  is_team_shared?: boolean
  stages: StageView[]
  unstaged_nodes: NodeView[]
  total_nodes: number
  mastered_nodes: number
  note_count?: number
  updated_at?: string
}

type CheckinView = {
  id: string
  user_id?: string
  author_name?: string
  can_edit?: boolean
  visibility?: 'private' | 'roadmap'
  checkin_date: string
  duration_minutes: number
  reflection_md: string
  artifact_urls: string[]
  promoted_doc_id?: string | null
}

type TeamProgressItem = {
  user_id: string
  display_name: string
  mastered_count: number
  learning_count: number
  total_nodes: number
}

type RoadmapStatusKey = 'all' | 'todo' | 'learning' | 'done'

type NodeSectionGroup = {
  id: string
  title: string
  description?: string | null
  estimated_hours: number | null
  isUnstaged: boolean
  nodes: NodeView[]
}

const props = defineProps<{ spaceId: string }>()
const emit = defineEmits<{ openDoc: [id: string] }>()
const spaces = useSpaceStore()
const { t } = useI18n()

const currentSpace = computed(() =>
  [...spaces.personal, ...spaces.team].find((s) => s.id === props.spaceId) ?? null,
)
const isCurrentPersonalSpace = computed(() => currentSpace.value?.space_type === 'personal')
const isCurrentTeamSpace = computed(() => currentSpace.value?.space_type === 'team')
const canWriteCurrentTeamSpace = computed(() => isCurrentTeamSpace.value && currentSpace.value?.can_write !== false)

const checkinScope = ref<'mine' | 'roadmap'>('mine')
const checkinShareToRoadmap = ref(false)
const teamSyncOpen = ref(false)
const teamSyncKind = ref<SyncSourceKind>('roadmap')
const teamSyncSourceId = ref<string | undefined>(undefined)
const teamSyncTitle = ref('')

function openTeamSync(kind: SyncSourceKind, sourceId: string, title: string) {
  teamSyncKind.value = kind
  teamSyncSourceId.value = sourceId
  teamSyncTitle.value = title
  teamSyncOpen.value = true
}

function onTeamSynced(payload: { targetId: string; targetKind: string }) {
  notice.value = payload.targetKind === 'roadmap' ? t('roadmap.panel.syncedRoadmapNotice') : t('roadmap.panel.syncedNotice')
  if (teamSyncKind.value === 'checkin' && activeId.value) {
    void loadCheckins(activeId.value)
  }
}

async function loadCheckins(roadmapId: string) {
  try {
    const scope = isCurrentTeamSpace.value ? checkinScope.value : 'mine'
    checkins.value = await api<CheckinView[]>(`/api/v1/checkins?roadmap_id=${roadmapId}&scope=${scope}`)
  } catch {
    // preserve current list
  }
}

async function switchCheckinScope(scope: 'mine' | 'roadmap') {
  checkinScope.value = scope
  if (activeId.value) {
    await loadCheckins(activeId.value)
  }
}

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

const roadmaps = ref<RoadmapSummary[]>([])
const activeId = ref<string | null>(null)
const detail = ref<RoadmapDetail | null>(null)
const detailLoading = ref(false)
const listLoading = ref(false)
const checkins = ref<CheckinView[]>([])
const teamProgress = ref<TeamProgressItem[]>([])
const heatmap = ref<{ days: { date: string; minutes: number; count: number }[]; total_minutes: number; streak: number } | null>(null)
type DueReview = { roadmap_id: string; roadmap_title: string; node_id: string; node_title: string; difficulty: string; review_stage: number; next_review_at: string }
const dueReviews = ref<DueReview[]>([])
const reviewingId = ref('')
const displayMode = ref<'list' | 'graph' | 'timeline'>('list')
const weeklyGoalMin = ref<number>(Number(localStorage.getItem('roadmap_weekly_goal_min') || 180) || 180)
type HeatRangeWeeks = 12 | 26 | 52

type HeatCell = {
  date: string
  weekday: string
  level: 0 | 1 | 2 | 3 | 4
  minutes: number
  count: number
  isFuture: boolean
  isToday: boolean
}

type HeatWeek = {
  index: number
  monthLabel: string
  cells: HeatCell[]
}

const heatRangeOptions = computed<{ weeks: HeatRangeWeeks; label: string }[]>(() => [
  { weeks: 12, label: t('roadmap.heatmap.ranges.w12') },
  { weeks: 26, label: t('roadmap.heatmap.ranges.w26') },
  { weeks: 52, label: t('roadmap.heatmap.ranges.w52') },
])

const weekdayShortLabels = computed(() => [
  t('roadmap.heatmap.weekdayShort.mon'),
  '',
  t('roadmap.heatmap.weekdayShort.wed'),
  '',
  t('roadmap.heatmap.weekdayShort.fri'),
  '',
  '',
])
const weekdayNames = computed(() => [
  t('roadmap.heatmap.weekdayFull.mon'),
  t('roadmap.heatmap.weekdayFull.tue'),
  t('roadmap.heatmap.weekdayFull.wed'),
  t('roadmap.heatmap.weekdayFull.thu'),
  t('roadmap.heatmap.weekdayFull.fri'),
  t('roadmap.heatmap.weekdayFull.sat'),
  t('roadmap.heatmap.weekdayFull.sun'),
])
const heatLevelTitles = computed<Record<0 | 1 | 2 | 3 | 4, string>>(() => ({
  0: t('roadmap.heatmap.levels.l0'),
  1: t('roadmap.heatmap.levels.l1'),
  2: t('roadmap.heatmap.levels.l2'),
  3: t('roadmap.heatmap.levels.l3'),
  4: t('roadmap.heatmap.levels.l4'),
}))

function formatLocalDate(dt: Date): string {
  const y = dt.getFullYear()
  const m = String(dt.getMonth() + 1).padStart(2, '0')
  const d = String(dt.getDate()).padStart(2, '0')
  return `${y}-${m}-${d}`
}

const heatmapOpen = ref(false)
const heatmapWeeks = ref<HeatRangeWeeks>(52)
const hoveredHeatCell = ref<HeatCell | null>(null)
const searchQuery = ref('')
const statusFilter = ref<RoadmapStatusKey>('all')
const createOpen = ref(false)
const createInputRef = ref<HTMLInputElement | null>(null)
const stageFormOpen = ref(false)
const nodeFormOpen = ref(false)
const collapsedStages = ref<Record<string, boolean>>({})

const selectedNodeId = ref<string | null>(null)
const nodeNotes = ref<NodeNoteSummary[]>([])
const nodeNotesLoading = ref(false)
const nodeNotesError = ref('')
let nodeNotesToken = 0

const quizOpen = ref(false)
const quizExpanded = ref(false)
const quizNode = ref<NodeView | null>(null)
const quizRecords = ref<QuizRecordItem[]>([])
const quizSelectedId = ref<string | null>(null)
const quizDraft = ref('')
const quizError = ref('')
const quizBusy = ref(false)
const quizLoadingList = ref(false)
const quizCardRef = ref<HTMLElement | null>(null)
let quizAbort: AbortController | null = null
let quizListToken = 0

const activeQuizRecord = computed(() =>
  quizSelectedId.value && quizSelectedId.value !== 'draft'
    ? quizRecords.value.find((r) => r.id === quizSelectedId.value) ?? null
    : null,
)

const quizDisplayText = computed(() => {
  if (quizSelectedId.value === 'draft') return quizDraft.value
  return activeQuizRecord.value?.content_md ?? ''
})

const quizNodeMeta = computed(() => {
  const n = quizNode.value
  if (!n) return ''
  const parts = [diffLabels.value[n.difficulty] || n.difficulty]
  if (n.estimated_hours) parts.push(`${n.estimated_hours}h`)
  return parts.join(' · ')
})

const error = ref('')
const notice = ref('')
const importOpen = ref(false)

const newRMTitle = ref('')
const newStageTitle = ref('')
const newNodeTitle = ref('')
const newNodeStage = ref('')
const newNodeDiff = ref<'required' | 'advanced' | 'project' | 'source_code'>('required')
const newNodeHours = ref<number | undefined>(2)
const newNodeURL = ref('')

const checkinOpen = ref(false)
const checkinNodeId = ref<string | null>(null)
const checkinMinutes = ref(45)
const checkinArtifact = ref('')
const checkinReflection = ref('')
const checkinSaveNote = ref(false)
const checkinSyncDoc = ref(false)
const checkinSyncDocType = ref<'blog' | 'rfc' | 'tech_doc' | 'faq'>('tech_doc')

const notesModalOpen = ref(false)
const notesInitialNodeId = ref<string | null>(null)
const notesInitialNoteId = ref<string | null>(null)

const docTypeShortLabels = computed<Record<string, string>>(() => ({
  blog: t('roadmap.docTypes.blog.short'),
  rfc: t('roadmap.docTypes.rfc.short'),
  tech_doc: t('roadmap.docTypes.tech_doc.short'),
  faq: t('roadmap.docTypes.faq.short'),
}))

const diffLabels = computed<Record<string, string>>(() => ({
  required: t('roadmap.difficulty.required'),
  advanced: t('roadmap.difficulty.advanced'),
  project: t('roadmap.difficulty.project'),
  source_code: t('roadmap.difficulty.source_code'),
}))

const statusLabels = computed<Record<string, string>>(() => ({
  todo: t('roadmap.status.todo'),
  learning: t('roadmap.status.learning'),
  mastered: t('roadmap.status.mastered'),
  review: t('roadmap.status.review'),
}))

const filterOptions = computed<{ key: RoadmapStatusKey; label: string }[]>(() => [
  { key: 'all', label: t('common.actions.all') },
  { key: 'learning', label: t('roadmap.cardStatus.learning') },
  { key: 'todo', label: t('roadmap.cardStatus.todo') },
  { key: 'done', label: t('roadmap.cardStatus.done') },
])

function renderMarkdown(raw?: string | null): string {
  const src = (raw || '').trim()
  if (!src) return ''
  const parsed = marked.parse(src, { async: false, breaks: true, gfm: true })
  return sanitizeHtml(typeof parsed === 'string' ? parsed : '')
}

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

function cardPct(rm: RoadmapSummary): number {
  if (!rm.node_count) return 0
  return Math.round((rm.mastered_count / rm.node_count) * 100)
}

function cardStatus(rm: RoadmapSummary): { key: 'todo' | 'learning' | 'done'; label: string } {
  if (rm.node_count > 0 && rm.mastered_count >= rm.node_count) {
    return { key: 'done', label: t('roadmap.cardStatus.done') }
  }
  if (rm.mastered_count > 0) {
    return { key: 'learning', label: t('roadmap.cardStatus.learning') }
  }
  return { key: 'todo', label: t('roadmap.cardStatus.todo') }
}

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

function memberPct(m: TeamProgressItem): number {
  if (!m.total_nodes) return 0
  return Math.round((m.mastered_count / m.total_nodes) * 100)
}

function memberInitial(name: string): string {
  return (name.trim()[0] || '?').toUpperCase()
}

const thisWeekMinutes = computed(() => {
  const days = heatmap.value?.days ?? []
  const cutoff = new Date()
  cutoff.setDate(cutoff.getDate() - 6)
  const cutKey = formatLocalDate(cutoff)
  return days.filter((d) => d.date >= cutKey).reduce((acc, d) => acc + d.minutes, 0)
})

const weeklyPct = computed(() => {
  if (!weeklyGoalMin.value) return 0
  return Math.min(100, Math.round((thisWeekMinutes.value / weeklyGoalMin.value) * 100))
})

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

const allGraphNodes = computed(() => {
  if (!detail.value) return []
  return [...detail.value.stages.flatMap((s) => s.nodes), ...detail.value.unstaged_nodes]
})

const selectedNode = computed(() =>
  selectedNodeId.value
    ? allGraphNodes.value.find((n) => n.id === selectedNodeId.value) ?? null
    : null,
)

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

const progressPct = computed(() => {
  if (!detail.value || detail.value.total_nodes === 0) return 0
  return Math.round((detail.value.mastered_nodes / detail.value.total_nodes) * 100)
})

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

function sectionProgress(nodes: NodeView[]) {
  const total = nodes.length
  const done = nodes.filter((n) => n.progress_status === 'mastered').length
  const pct = total ? Math.round((done / total) * 100) : 0
  return { done, total, pct }
}

function toggleStageCollapse(stageId: string) {
  collapsedStages.value = {
    ...collapsedStages.value,
    [stageId]: !collapsedStages.value[stageId],
  }
}

function saveWeeklyGoal() {
  const val = Math.max(15, Math.min(2400, Number(weeklyGoalMin.value) || 180))
  weeklyGoalMin.value = val
  localStorage.setItem('roadmap_weekly_goal_min', String(val))
}

function resetFilters() {
  searchQuery.value = ''
  statusFilter.value = 'all'
}

async function openCreatePanel() {
  createOpen.value = true
  await nextTick()
  createInputRef.value?.focus()
}

function openNodeFormForStage(stageId: string) {
  newNodeStage.value = stageId === '__unstaged__' ? '' : stageId
  nodeFormOpen.value = true
  stageFormOpen.value = false
}

function toggleStageForm() {
  stageFormOpen.value = !stageFormOpen.value
  if (stageFormOpen.value) nodeFormOpen.value = false
}

function toggleNodeForm() {
  nodeFormOpen.value = !nodeFormOpen.value
  if (nodeFormOpen.value) stageFormOpen.value = false
}

function resetDetailState() {
  activeId.value = null
  detail.value = null
  detailLoading.value = false
  checkins.value = []
  teamProgress.value = []
  displayMode.value = 'list'
  stageFormOpen.value = false
  nodeFormOpen.value = false
  collapsedStages.value = {}
  closeNodePanel()
  notesModalOpen.value = false
  notesInitialNodeId.value = null
  notesInitialNoteId.value = null
  checkinOpen.value = false
  checkinNodeId.value = null
  checkinShareToRoadmap.value = false
}

async function backToOverview() {
  resetDetailState()
  await loadList()
}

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

async function onRoadmapImported(id: string, warning?: string) {
  notice.value = warning || ''
  createOpen.value = false
  await loadList()
  await openRoadmap(id)
}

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

function stopQuizGeneration() {
  quizAbort?.abort()
  quizAbort = null
  quizBusy.value = false
}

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

function closeNodePanel() {
  nodeNotesToken++
  selectedNodeId.value = null
  nodeNotes.value = []
  nodeNotesError.value = ''
  nodeNotesLoading.value = false
  closeQuiz()
}

onBeforeUnmount(() => {
  stopQuizGeneration()
})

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

function noteSyncLabel(sync: NodeNoteSyncSummary): string {
  if (sync.target_kind === 'inbox') return t('roadmap.docTypes.inbox')
  if (sync.target_doc_type && docTypeShortLabels.value[sync.target_doc_type]) {
    return docTypeShortLabels.value[sync.target_doc_type]
  }
  return t('roadmap.docTypes.doc')
}

function activeNoteSyncs(note: NodeNoteSummary): NodeNoteSyncSummary[] {
  return (note.syncs ?? []).filter((s) => !s.target_deleted)
}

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

function formatQuizTime(raw: string): string {
  return formatDateTime(raw, {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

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

function openCheckin(nodeId: string | null) {
  checkinNodeId.value = nodeId
  checkinOpen.value = true
}

function openNotesModal(nodeId: string | null = null, noteId: string | null = null) {
  notesInitialNodeId.value = nodeId
  notesInitialNoteId.value = noteId
  notesModalOpen.value = true
}

function openNotesModalForNode(node: NodeView) {
  void selectNode(node)
  openNotesModal(node.id)
}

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

function onOpenDocFromNotes(docId: string) {
  notesModalOpen.value = false
  emit('openDoc', docId)
}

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

watch(() => props.spaceId, () => {
  resetDetailState()
  checkinScope.value = 'mine'
  createOpen.value = false
  searchQuery.value = ''
  statusFilter.value = 'all'
  void loadList()
})
async function loadDueReviews() {
  try {
    const qs = props.spaceId ? `?space_id=${encodeURIComponent(props.spaceId)}` : ''
    dueReviews.value = await api<DueReview[]>(`/api/v1/roadmaps/reviews/due${qs}`)
  } catch {
    dueReviews.value = []
  }
}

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

onMounted(() => {
  void loadList()
  void loadDueReviews()
})
</script>

<template>
  <div class="rm-wrap">
    <p v-if="error" class="rm-err">{{ error }}</p>
    <p v-if="notice" class="rm-notice">
      <span>{{ notice }}</span>
      <button type="button" class="rm-icon-btn" :aria-label="t('roadmap.panel.closeNoticeAria')" @click="notice = ''"><X :size="13" /></button>
    </p>

    <!-- 总览卡片视图 -->
    <template v-if="!activeId">
      <header class="rm-overview-head">
        <div class="rm-title-group">
          <span class="rm-title-icon"><MapIcon :size="17" /></span>
          <div class="rm-title-text">
            <h2>{{ t('roadmap.panel.overviewTitle') }}</h2>
            <p class="rm-sub">{{ t('roadmap.panel.overviewSubtitle') }}</p>
          </div>
          <span v-if="roadmaps.length" class="rm-count-pill">{{ roadmaps.length }}</span>
        </div>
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

      <section v-if="dueReviews.length" class="rm-due-card">
        <div class="rm-due-head">
          <strong>{{ t('roadmap.dueReview.title', { count: dueReviews.length }) }}</strong>
          <span class="rm-stat-muted">{{ t('roadmap.dueReview.subtitle') }}</span>
        </div>
        <div class="rm-due-list">
          <div v-for="it in dueReviews" :key="it.node_id" class="rm-due-row">
            <div class="rm-due-info">
              <strong>{{ it.node_title }}</strong>
              <span class="rm-stat-muted">{{ t('roadmap.dueReview.meta', { roadmap: it.roadmap_title, stage: it.review_stage }) }}</span>
            </div>
            <div class="rm-due-btns">
              <button type="button" class="ghost" :disabled="reviewingId === it.node_id" @click="submitNodeReview(it, 'again')">{{ t('roadmap.dueReview.again') }}</button>
              <button type="button" class="ghost" :disabled="reviewingId === it.node_id" @click="submitNodeReview(it, 'hard')">{{ t('roadmap.dueReview.hard') }}</button>
              <button type="button" class="ghost" :disabled="reviewingId === it.node_id" @click="submitNodeReview(it, 'good')">{{ t('roadmap.dueReview.good') }}</button>
              <button type="button" class="primary" :disabled="reviewingId === it.node_id" @click="submitNodeReview(it, 'easy')">{{ t('roadmap.dueReview.easy') }}</button>
            </div>
          </div>
        </div>
      </section>

      <section v-if="heatmap" class="rm-stats-card">
        <div class="rm-stats-main">
          <div class="rm-stats-left">
            <span class="rm-streak-badge">
              <Flame :size="14" />
              {{ t('roadmap.heatmap.streakPrefix') }} <strong>{{ heatmap.streak }}</strong> {{ t('roadmap.heatmap.streakUnit') }}
            </span>
            <span class="rm-stat-sep" />
            <span class="rm-stat-muted">{{ t('roadmap.heatmap.totalPrefix') }} <strong>{{ heatmap.total_minutes }}</strong> {{ t('roadmap.heatmap.totalUnit') }}</span>
            <span class="rm-stat-sep" />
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
          <button type="button" class="rm-hm-toggle" @click="heatmapOpen = !heatmapOpen">
            <span>{{ heatmapOpen ? t('roadmap.heatmap.collapse') : t('roadmap.heatmap.expand', { weeks: heatmapWeeks }) }}</span>
            <ChevronDown :size="14" class="rm-hm-caret" :class="{ open: heatmapOpen }" />
          </button>
        </div>
        <div v-if="heatmapOpen" class="rm-hm-drawer">
          <div class="rm-hm-head">
            <div class="rm-hm-summary">
              <span>{{ t('roadmap.heatmap.summaryActive', { weeks: heatmapWeeks }) }} <strong>{{ heatmapStats.activeDays }}</strong> {{ t('roadmap.heatmap.summaryActiveUnit') }}</span>
              <span class="rm-stat-sep" />
              <span>{{ t('roadmap.heatmap.summaryTotal') }} <strong>{{ heatmapStats.totalMinutes }}</strong> {{ t('roadmap.heatmap.totalUnit') }}</span>
              <span class="rm-stat-sep" />
              <span>{{ t('roadmap.heatmap.summaryMax') }} <strong>{{ heatmapStats.maxMinutes }}</strong> {{ t('roadmap.heatmap.totalUnit') }}</span>
            </div>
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

      <div v-if="roadmaps.length > 1" class="rm-filter-bar">
        <div class="rm-search-box">
          <Search :size="14" />
          <input v-model="searchQuery" :placeholder="t('roadmap.panel.searchPlaceholder')" :aria-label="t('roadmap.panel.searchAria')" />
          <button v-if="searchQuery" type="button" class="rm-icon-btn" :aria-label="t('roadmap.panel.clearSearchAria')" @click="searchQuery = ''">
            <X :size="12" />
          </button>
        </div>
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

      <div v-if="listLoading && !roadmaps.length" class="rm-empty-card">
        <p class="rm-sub">{{ t('roadmap.panel.loadingList') }}</p>
      </div>

      <section v-else-if="!roadmaps.length" class="rm-empty-card">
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
        <h3>{{ t('roadmap.panel.filteredEmptyTitle') }}</h3>
        <p class="rm-sub">{{ t('roadmap.panel.filteredEmptyDesc') }}</p>
        <button type="button" class="ghost" @click="resetFilters">{{ t('roadmap.panel.resetFilters') }}</button>
      </section>

      <section v-else class="rm-card-grid">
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
            <div class="rm-card-top">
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

            <h3 class="rm-card-title">{{ rm.title }}</h3>
            <p class="rm-card-desc">
              {{ stripMarkdown(rm.description) || t('roadmap.panel.cardFallbackDesc') }}
            </p>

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

            <div class="rm-card-foot">
              <span class="rm-card-time">{{ formatUpdatedAt(rm.updated_at) }}</span>
              <span class="rm-card-enter">
                {{ t('roadmap.panel.enterLearning') }}
                <ArrowRight :size="13" class="rm-enter-arrow" />
              </span>
            </div>
          </div>
        </article>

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

    <!-- 详情学习视图 -->
    <template v-else>
      <header class="rm-detail-top">
        <button type="button" class="rm-back-btn" @click="backToOverview">
          <ArrowLeft :size="14" />
          {{ t('roadmap.panel.backToAll') }}
        </button>
        <div v-if="detail" class="rm-head-actions">
          <div class="rm-seg" role="tablist" :aria-label="t('roadmap.panel.viewModeAria')">
            <button type="button" role="tab" :aria-selected="displayMode === 'list'" :class="{ active: displayMode === 'list' }" @click="displayMode = 'list'">{{ t('roadmap.panel.views.list') }}</button>
            <button type="button" role="tab" :aria-selected="displayMode === 'graph'" :class="{ active: displayMode === 'graph' }" @click="displayMode = 'graph'">{{ t('roadmap.panel.views.graph') }}</button>
            <button type="button" role="tab" :aria-selected="displayMode === 'timeline'" :class="{ active: displayMode === 'timeline' }" @click="displayMode = 'timeline'">{{ t('roadmap.panel.views.timeline') }}</button>
          </div>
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

      <div v-if="detailLoading && !detail" class="rm-empty-card">
        <p class="rm-sub">{{ t('roadmap.panel.loadingDetail') }}</p>
      </div>

      <template v-else-if="detail">
        <section class="rm-hero">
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
            <div class="rm-hero-stats">
              <strong class="rm-hero-pct">{{ progressPct }}%</strong>
              <span>{{ t('roadmap.panel.heroMastered', { mastered: detail.mastered_nodes, total: detail.total_nodes }) }}</span>
            </div>
          </div>

          <div class="rm-progress-track">
            <div
              class="rm-progress-fill"
              :class="`is-${detailStatus.key}`"
              :style="{ width: `${progressPct}%` }"
            />
          </div>

          <div class="rm-hero-toolbar">
            <button type="button" class="ghost" :class="{ active: stageFormOpen }" @click="toggleStageForm">
              <Layers :size="14" />
              {{ stageFormOpen ? t('roadmap.panel.collapseStageForm') : t('roadmap.panel.addStage') }}
            </button>
            <button type="button" class="ghost" :class="{ active: nodeFormOpen }" @click="toggleNodeForm">
              <Plus :size="14" />
              {{ nodeFormOpen ? t('roadmap.panel.collapseNodeForm') : t('roadmap.panel.addNode') }}
            </button>
            <button type="button" class="ghost" @click="openNotesModal(null)">
              <FileText :size="14" />
              <span>{{ detail.note_count ? t('roadmap.panel.notesBtnCount', { count: detail.note_count }) : t('roadmap.panel.notesBtn') }}</span>
            </button>
          </div>
        </section>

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

        <section v-if="nodeFormOpen" class="rm-inline-form">
          <div class="rm-inline-form-head">
            <strong>{{ t('roadmap.panel.nodeFormTitle') }}</strong>
            <button type="button" class="rm-icon-btn" :aria-label="t('common.actions.close')" @click="nodeFormOpen = false"><X :size="14" /></button>
          </div>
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
          <div class="rm-form-actions">
            <button type="button" class="ghost" @click="nodeFormOpen = false">{{ t('common.actions.cancel') }}</button>
            <button type="button" class="primary" :disabled="!newNodeTitle.trim()" @click="createNode">{{ t('roadmap.panel.addNode') }}</button>
          </div>
        </section>

        <RoadmapGraph v-if="displayMode === 'graph'" :roadmap-id="detail.id" :nodes="allGraphNodes" />

        <section v-else-if="displayMode === 'timeline'" class="rm-timeline">
          <div v-for="(st, idx) in detail.stages" :key="st.id" class="rm-tl-item">
            <div class="rm-tl-rail">
              <span class="rm-tl-marker">{{ idx + 1 }}</span>
              <span v-if="idx < detail.stages.length - 1" class="rm-tl-line" />
            </div>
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
          <div v-if="!detail.stages.length" class="rm-empty-card rm-empty-compact">
            <p class="rm-sub">{{ t('roadmap.panel.timelineEmpty') }}</p>
          </div>
        </section>

        <div v-else class="rm-split">
          <div class="rm-split-main">
            <div v-if="!nodeSections.length" class="rm-empty-card rm-empty-compact">
              <h3>{{ t('roadmap.panel.splitEmptyTitle') }}</h3>
              <p class="rm-sub">{{ t('roadmap.panel.splitEmptyDesc') }}</p>
            </div>

            <section v-for="sec in nodeSections" :key="sec.id" class="rm-stage-card">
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
                </div>
              </div>

              <div v-if="!collapsedStages[sec.id]" class="rm-node-list">
                <p v-if="!sec.nodes.length" class="rm-stage-empty">{{ t('roadmap.node.stageEmpty') }}</p>
                <div
                  v-for="node in sec.nodes"
                  :key="node.id"
                  class="rm-node-item"
                  :class="[`st-${node.progress_status}`, { 'is-selected': selectedNodeId === node.id }]"
                  tabindex="0"
                  :aria-current="selectedNodeId === node.id ? 'true' : undefined"
                  @click="selectNode(node)"
                  @keydown.enter.self="selectNode(node)"
                  @keydown.space.prevent.self="selectNode(node)"
                >
                  <div class="rm-node-content">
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

                    <div
                      v-if="node.estimated_hours || node.external_resources.some((r) => safeExternalUrl(r.url)) || (node.linked_docs?.length || node.linked_doc_ids.length)"
                      class="rm-node-meta"
                    >
                      <span v-if="node.estimated_hours" class="rm-meta-chip">
                        <Clock :size="11" />
                        {{ node.estimated_hours }}h
                      </span>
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
                      class="rm-mini-btn icon danger"
                      :title="t('roadmap.node.deleteAria')"
                      :aria-label="t('roadmap.node.deleteAria')"
                      @click="deleteNode(node.id)"
                    >
                      <Trash2 :size="12" />
                    </button>
                  </div>
                </div>
              </div>
            </section>
          </div>

          <aside class="rm-split-side">
            <section v-if="selectedNode && quizOpen" ref="quizCardRef" class="rm-side-card rm-quiz-card">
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

              <p v-if="quizError" class="rm-err">{{ quizError }}</p>
              <!-- eslint-disable-next-line vue/no-v-html -->
              <div v-if="quizDisplayText" class="rm-md rm-quiz-out" v-html="renderMarkdown(quizDisplayText)" />
              <p v-else-if="quizBusy" class="rm-sub">{{ t('roadmap.quiz.aiGeneratingShort') }}</p>
              <p v-else-if="quizLoadingList" class="rm-sub">{{ t('roadmap.quiz.loadingHistory') }}</p>
              <p v-else-if="!quizError" class="rm-sub">{{ t('roadmap.quiz.emptySide') }}</p>
            </section>

            <section v-if="selectedNode" class="rm-side-card rm-side-notes-card">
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

              <p v-if="nodeNotesError" class="rm-err">{{ nodeNotesError }}</p>
              <p v-else-if="nodeNotesLoading && !nodeNotes.length" class="rm-sub">{{ t('roadmap.notes.loadingNodeList') }}</p>
              <p v-else-if="!nodeNotes.length" class="rm-sub">{{ t('roadmap.notes.emptyNodeList') }}</p>
              <div v-else class="rm-side-note-list">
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

            <section v-if="checkinOpen" class="rm-side-card">
              <div class="rm-side-head">
                <h3>{{ t('roadmap.checkin.formTitle') }}</h3>
                <button type="button" class="rm-icon-btn" :aria-label="t('roadmap.checkin.closeAria')" @click="checkinOpen = false"><X :size="13" /></button>
              </div>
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
                <div class="rm-form-actions">
                  <button type="button" class="ghost" @click="checkinOpen = false">{{ t('common.actions.cancel') }}</button>
                  <button type="button" class="primary" @click="submitCheckin">{{ t('roadmap.checkin.submit') }}</button>
                </div>
              </div>
            </section>

            <section v-if="teamProgress.length" class="rm-side-card">
              <div class="rm-side-head">
                <h3>{{ t('roadmap.panel.teamBoardTitle') }}</h3>
                <span class="rm-count-pill sm">{{ teamProgress.length }}</span>
              </div>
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

            <section class="rm-side-card">
              <div class="rm-side-head">
                <h3>{{ isCurrentTeamSpace && checkinScope === 'roadmap' ? t('roadmap.checkin.teamTitle') : t('roadmap.checkin.recentTitle') }}</h3>
                <div class="rm-checkin-head-right">
                  <div v-if="isCurrentTeamSpace" class="rm-seg sm" role="tablist" :aria-label="t('roadmap.checkin.scopeAria')">
                    <button type="button" :class="{ active: checkinScope === 'mine' }" @click="switchCheckinScope('mine')">{{ t('roadmap.scope.mine') }}</button>
                    <button type="button" :class="{ active: checkinScope === 'roadmap' }" @click="switchCheckinScope('roadmap')">{{ t('roadmap.scope.team') }}</button>
                  </div>
                  <span v-if="checkins.length" class="rm-count-pill sm">{{ checkins.length }}</span>
                </div>
              </div>
              <p v-if="!checkins.length" class="rm-sub">
                {{ isCurrentTeamSpace && checkinScope === 'roadmap' ? t('roadmap.checkin.emptyTeam') : t('roadmap.checkin.emptyMine') }}
              </p>
              <div v-else class="rm-checkin-list">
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

    <RoadmapImportModal
      :open="importOpen"
      :space-id="props.spaceId"
      @close="importOpen = false"
      @imported="onRoadmapImported"
    />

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
.rm-wrap {
  container-type: inline-size;
  max-width: 1160px;
  width: 100%;
  margin: 0 auto;
  min-width: 0;
  display: grid;
  gap: 16px;
}

.rm-err {
  margin: 0;
  padding: 9px 12px;
  border-radius: var(--radius-sm);
  border: 1px solid color-mix(in srgb, var(--accent-danger) 35%, transparent);
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
  font-size: 13px;
}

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

/* 总览头部 */
.rm-overview-head,
.rm-detail-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  min-width: 0;
}

.rm-title-group {
  display: flex;
  align-items: center;
  gap: 11px;
  min-width: 0;
}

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

.rm-title-text {
  display: grid;
  gap: 2px;
  min-width: 0;
}

.rm-title-text h2 {
  margin: 0;
  font-size: 19px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--text-primary);
}

.rm-sub {
  margin: 0;
  color: var(--text-muted);
  font-size: 12.5px;
  line-height: 1.5;
}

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

.rm-count-pill.sm {
  height: 18px;
  min-width: 18px;
  padding: 0 6px;
  font-size: 10.5px;
}

.rm-head-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

/* 新建栏 / 展开表单 */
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

.rm-inline-form-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 13px;
}

.rm-create-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.rm-create-row input {
  flex: 1;
  min-width: 220px;
}

.rm-node-form-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
}

.rm-field {
  display: grid;
  gap: 4px;
  font-size: 12px;
  color: var(--text-muted);
  min-width: 0;
}

.rm-field-wide {
  grid-column: span 2;
}

.rm-field-url {
  grid-column: span 3;
}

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

.rm-stats-main {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px 16px;
}

.rm-stats-left {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
  min-width: 0;
}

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

.rm-stat-sep {
  width: 1px;
  height: 14px;
  background: var(--border-subtle);
}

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

.rm-weekly-inline {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.rm-goal-input {
  width: 58px;
  padding: 3px 6px;
  font-size: 12px;
  text-align: center;
  font-variant-numeric: tabular-nums;
}

.rm-goal-track {
  width: 96px;
  height: 6px;
  border-radius: 999px;
  background: var(--bg-elevated);
  border: 1px solid var(--border-subtle);
  overflow: hidden;
}

.rm-goal-fill {
  height: 100%;
  background: var(--accent-primary);
  border-radius: 999px;
  transition: width 0.25s ease;
}

.rm-weekly-pct {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-secondary);
  font-variant-numeric: tabular-nums;
}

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

.rm-hm-caret {
  transition: transform 0.18s ease;
}

.rm-hm-caret.open {
  transform: rotate(180deg);
}

.rm-hm-drawer {
  padding-top: 14px;
  border-top: 1px solid var(--border-subtle);
  display: grid;
  gap: 12px;
  min-width: 0;
}

.rm-hm-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
}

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

.rm-hm-scroll {
  overflow-x: auto;
  padding: 2px 2px 4px;
}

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

.rm-hm-corner {
  grid-column: 1;
  grid-row: 1;
  height: 15px;
}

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

.rm-hm-cell.is-future {
  visibility: hidden;
  pointer-events: none;
}

.rm-hm-cell.is-today {
  outline: 1.5px solid var(--accent-primary);
  outline-offset: 0;
  z-index: 1;
}

.rm-hm-cell:not(.is-future):hover,
.rm-hm-cell:not(.is-future):focus-visible {
  transform: scale(1.16);
  z-index: 2;
  box-shadow: 0 0 0 1.5px var(--border-strong);
}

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

.rm-hm-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  font-size: 11.5px;
  color: var(--text-muted);
}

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

.rm-search-box input {
  border: 0;
  background: transparent;
  padding: 0;
  flex: 1;
  min-width: 0;
  outline: none;
  box-shadow: none;
}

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

/* 卡片网格 */
.rm-card-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(290px, 1fr));
  gap: 16px;
  align-items: stretch;
}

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

.rm-card-body {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 15px 16px 13px;
  min-width: 0;
}

.rm-card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.rm-card-badges {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
}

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

.rm-dot {
  display: inline-block;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
  flex-shrink: 0;
}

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

.rm-progress-fill {
  height: 100%;
  border-radius: 999px;
  background: var(--accent-primary);
  transition: width 0.25s ease;
}

.rm-progress-fill.is-done {
  background: var(--accent-success);
}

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

.rm-enter-arrow {
  transition: transform 0.16s ease;
}

.rm-card:hover .rm-enter-arrow {
  transform: translateX(3px);
}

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

/* 空态卡片 */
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

.rm-empty-card.rm-empty-compact {
  padding: 28px 20px;
}

.rm-empty-card h3 {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
  color: var(--text-primary);
}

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

/* 详情视图 */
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

.rm-hero-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding-top: 2px;
}

/* Markdown 内容安全排版 */
.rm-md {
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--text-muted);
  word-break: break-word;
}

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

.rm-md :deep(ul),
.rm-md :deep(ol) {
  margin: 4px 0;
  padding-left: 18px;
}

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

.rm-split-main,
.rm-split-side {
  display: grid;
  gap: 14px;
  min-width: 0;
}

.rm-split-side {
  position: sticky;
  top: 12px;
  align-content: start;
  max-height: calc(100vh - 114px);
  overflow-y: auto;
  padding: 0 2px 12px;
}

/* 阶段卡片 */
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

.rm-stage-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  min-width: 0;
}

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

.rm-stage-caret {
  margin-top: 3px;
  color: var(--text-muted);
  flex-shrink: 0;
}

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

.rm-stage-meta {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
  padding-top: 1px;
}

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

.rm-stage-empty {
  margin: 0;
  padding: 12px;
  border-radius: var(--radius-sm);
  background: var(--bg-canvas);
  color: var(--text-muted);
  font-size: 12.5px;
  text-align: center;
}

/* 节点行 */
.rm-node-list {
  display: grid;
  gap: 8px;
  min-width: 0;
}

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

.rm-node-item.is-selected {
  border-color: color-mix(in srgb, var(--accent-primary) 55%, var(--border-subtle));
  background: color-mix(in srgb, var(--accent-soft) 55%, var(--bg-surface));
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--accent-primary) 16%, transparent);
}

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

.rm-node-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
}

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

.rm-meta-chip {
  background: var(--bg-elevated);
  color: var(--text-muted);
  font-variant-numeric: tabular-nums;
}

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

.rm-note-chip {
  border: 1px solid color-mix(in srgb, var(--accent-purple) 30%, transparent);
  background: var(--accent-purple-soft);
  color: var(--accent-purple);
  cursor: pointer;
}

.rm-node-actions {
  display: flex;
  align-items: center;
  gap: 5px;
  flex-shrink: 0;
}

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

.rm-mini-btn.icon {
  width: 26px;
  padding: 0;
}

.rm-mini-btn.danger:hover {
  border-color: color-mix(in srgb, var(--accent-danger) 40%, transparent);
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
}

/* 右侧辅助卡片 */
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

.rm-spark {
  color: var(--accent-primary);
}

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

.rm-mini-btn.quiz-btn.has-count {
  border-color: color-mix(in srgb, var(--accent-primary) 35%, var(--border-subtle));
  background: var(--accent-soft);
  color: var(--accent-primary);
}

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

.rm-quiz-out {
  max-height: 520px;
  overflow: auto;
  color: var(--text-primary);
  font-size: 13px;
  line-height: 1.68;
  padding-right: 4px;
}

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

.rm-checkin-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 12.5px;
}

/* 时间轴视图 */
.rm-timeline {
  display: grid;
  gap: 12px;
}

.rm-tl-item {
  display: grid;
  grid-template-columns: 30px minmax(0, 1fr);
  gap: 12px;
}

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

/* 通用按钮与表单控件 */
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

/* 容器查询：跟随工作区主面板实际宽度自适应 */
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

@container (max-width: 600px) {
  .rm-node-form-grid {
    grid-template-columns: minmax(0, 1fr);
  }
  .rm-field-wide,
  .rm-field-url {
    grid-column: span 1;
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

.rm-seg.sm button {
  padding: 2px 7px;
  font-size: 11px;
}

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
