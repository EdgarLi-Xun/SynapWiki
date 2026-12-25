<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { useMagicKeys, whenever } from '@vueuse/core'
import { Activity, Bot, ChevronDown, Cpu, Download, FileCode2, FilePlus2, FileQuestion, FolderPlus, FolderTree, HelpCircle, History, Inbox, KeyRound, ListTree, LogOut, Map, Menu, Moon, MoreVertical, Newspaper, PanelRightClose, Plus, RefreshCw, Search, SearchCheck, Settings, Share2, ShieldAlert, Sparkles, Sun, Table2, Terminal, Trash2, Upload, User, UserCog, Users, X } from 'lucide-vue-next'
import { useAuthStore } from '../stores/auth'
import { useSpaceStore } from '../stores/space'
import { PRESET_ACCENT, useThemeStore, type ThemePreset } from '../stores/theme'
import { api, ApiClientError } from '../lib/api'
import { extractToc, splitFrontmatter } from '../lib/markdown'
import DocTree, { type MovePayload, type TreeNode } from '../components/tree/DocTree.vue'
import DocEditor from '../components/editor/DocEditor.vue'
import CommandPalette, { type SearchHit } from '../components/command-palette/CommandPalette.vue'
import QAPanel from '../components/qa-drawer/QAPanel.vue'
import RoadmapPanel from '../components/roadmap/RoadmapPanel.vue'
import ImportModal from '../components/modals/ImportModal.vue'
import ShareModal from '../components/modals/ShareModal.vue'
import TeamSyncModal from '../components/modals/TeamSyncModal.vue'
import SecretScanModal, { type SecretScanResult } from '../components/modals/SecretScanModal.vue'
import InboxModal from '../components/modals/InboxModal.vue'
import TemplatesModal from '../components/modals/TemplatesModal.vue'
import RevisionsModal from '../components/modals/RevisionsModal.vue'
import DocCollabSection from '../components/doc-collab/DocCollabSection.vue'
import { confirmDialog, promptDialog, useEscapeLayer } from '../components/ui/dialog'

type DocumentDetail = {
  id: string
  space_id: string
  title: string
  doc_type: 'rfc' | 'tech_doc' | 'faq' | 'blog'
  content_md: string
  status: string
  tags: string[]
  visibility: string | null
  owner_id: string
  is_folder: boolean
  exclude_from_ai: boolean
  index_status: 'pending' | 'indexing' | 'ready' | 'failed' | 'excluded'
  index_error: string | null
  review_cycle_days: number | null
  last_verified_at: string | null
  next_review_at: string | null
  secret_scan_state: 'unchecked' | 'clean' | 'warning' | 'bypassed'
  stale: boolean
}

type ModelSummary = {
  id: string
  model_types?: string[]
  default_for?: string[]
  model_type: string
  is_default: boolean
}

const auth = useAuthStore()
const spaces = useSpaceStore()
const theme = useThemeStore()
const route = useRoute()
const router = useRouter()

const qaOpen = ref(true)
const tocOpen = ref(true)
const paletteOpen = ref(false)
const inboxOpen = ref(false)
const templatesOpen = ref(false)
const revisionsOpen = ref(false)
const importOpen = ref(false)
const shareOpen = ref(false)
const shareTarget = ref<'space' | 'document'>('space')
const teamSyncOpen = ref(false)
const exportMenuOpen = ref(false)
const exportBtnRef = ref<HTMLButtonElement | null>(null)
const exportMenuStyle = ref<{ top: string; left: string }>({ top: '0px', left: '0px' })
const mobileMoreOpen = ref(false)
const mobileMoreBtnRef = ref<HTMLButtonElement | null>(null)
const mobileMoreStyle = ref<{ top: string; left: string }>({ top: '0px', left: '0px' })
const userMenuOpen = ref(false)
const userMenuBtnRef = ref<HTMLButtonElement | null>(null)
const userMenuStyle = ref<{ top: string; left: string }>({ top: '0px', left: '0px' })
const aiMenuOpen = ref(false)
const aiMenuBtnRef = ref<HTMLButtonElement | null>(null)
const aiMenuStyle = ref<{ top: string; left: string }>({ top: '0px', left: '0px' })
const scanModalOpen = ref(false)
const scanModalResult = ref<SecretScanResult | null>(null)
const scanModalTitle = ref('')
const scanBypassAction = ref<(() => Promise<void>) | null>(null)
const pendingQuestion = ref('')
const mobileSidebarOpen = ref(false)
const mobileQaOpen = ref(false)
const keys = useMagicKeys()
whenever(() => Boolean(keys.Ctrl_K?.value || keys.Meta_K?.value), () => {
  paletteOpen.value = true
})
const view = ref('tech_doc')
const nodes = ref<TreeNode[]>([])
const current = ref<DocumentDetail | null>(null)
const draft = ref('')
const saveState = ref<'已保存' | '保存中' | '未保存'>('已保存')
const actionError = ref('')
const activeHeadingId = ref('')
const modelList = ref<ModelSummary[]>([])
const storageUsage = ref<{ used_bytes: number; file_count: number; quota_bytes: number } | null>(null)

async function loadStorageUsage() {
  if (!spaces.currentId) {
    storageUsage.value = null
    return
  }
  try {
    storageUsage.value = await api<{ used_bytes: number; file_count: number; quota_bytes: number }>(`/api/v1/spaces/${spaces.currentId}/storage-usage`)
  } catch {
    storageUsage.value = null
  }
}

const storagePct = computed(() => {
  if (!storageUsage.value || !storageUsage.value.quota_bytes) return 0
  return Math.min(100, Math.round((storageUsage.value.used_bytes / storageUsage.value.quota_bytes) * 100))
})

function formatStorageBytes(bytes: number) {
  if (!bytes) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  let i = 0
  let v = bytes
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}
const mainRef = ref<HTMLElement | null>(null)
const editorRef = ref<InstanceType<typeof DocEditor> | null>(null)
const presets: ThemePreset[] = ['midnight', 'emerald', 'slate', 'paper']

const views = [
  { id: 'rfc', label: '技术方案 RFC / ADR', short: '技术方案', icon: FileCode2 },
  { id: 'tech_doc', label: '工程手册 Tech Docs', short: '工程手册', icon: FolderTree },
  { id: 'faq', label: '排障 FAQ / Troubleshooting', short: '排障 FAQ', icon: HelpCircle },
  { id: 'blog', label: '技术博客 Blog', short: '技术博客', icon: Newspaper },
  { id: 'roadmap', label: '学习路线图 Roadmap', short: '学习路线图', icon: Map },
]

const currentViewMeta = computed(() => views.find((item) => item.id === view.value) ?? views[1])

const currentName = computed(() => spaces.current?.name ?? '未选择空间')
const hasActiveDoc = computed(() => view.value !== 'roadmap' && Boolean(current.value && !current.value.is_folder))
const showToc = computed(() => tocOpen.value && hasActiveDoc.value && toc.value.length > 0)
const shareTargetId = computed(() => (shareTarget.value === 'document' ? current.value?.id : spaces.currentId))
const shareTargetVisibility = computed(() =>
  shareTarget.value === 'document' ? current.value?.visibility : spaces.current?.visibility,
)
const toc = computed(() => extractToc(splitFrontmatter(draft.value).body))
const fmEntries = computed(() => {
  const fm = splitFrontmatter(draft.value).frontmatter
  return Object.entries(fm)
    .filter(([, v]) => v !== undefined && v !== null && String(v).trim() !== '' && !(Array.isArray(v) && v.length === 0))
    .map(([k, v]) => [k, Array.isArray(v) ? v.join(', ') : String(v)] as [string, string])
})
const modelBadge = computed(() => {
  const hasType = (t: string) =>
    modelList.value.some((m) => (Array.isArray(m.model_types) && m.model_types.length > 0 ? m.model_types : [m.model_type]).includes(t))
  const hasChat = hasType('chat')
  const hasEmbed = hasType('embedding')
  if (hasChat && hasEmbed) return { label: 'Chat + Embedding 已配置', cls: 'badge-ok' }
  if (hasChat) return { label: '待配置 Embedding', cls: 'badge-warn' }
  if (hasEmbed) return { label: '待配置 Chat', cls: 'badge-warn' }
  return { label: '模型待配置', cls: 'badge-muted' }
})

const indexStatusMap: Record<string, { label: string; cls: string }> = {
  ready: { label: '已索引', cls: 'badge-ok' },
  indexing: { label: '索引中', cls: 'badge-warn' },
  pending: { label: '待索引', cls: 'badge-muted' },
  failed: { label: '索引失败', cls: 'badge-err' },
  excluded: { label: '已排除 AI', cls: 'badge-muted' },
}

async function loadModelSummary() {
  try {
    modelList.value = await api<ModelSummary[]>('/api/v1/models')
  } catch {
    modelList.value = []
  }
}

onMounted(async () => {
  await Promise.all([spaces.load(), loadModelSummary(), loadLatestBackup()])
  await Promise.all([loadTree(), loadStorageUsage()])
  if (typeof route.query.doc === 'string' && route.query.doc) {
    await openDoc(route.query.doc)
  }
  window.addEventListener('keydown', onKey)
})

async function onSearchSelect(hit: SearchHit) {
  if (hit.space_id && hit.space_id !== spaces.currentId) {
    spaces.select(hit.space_id)
    await loadTree()
  }
  await openDoc(hit.doc_id)
}

function askFromPalette(q: string) {
  qaOpen.value = true
  if (window.innerWidth <= 960) {
    mobileSidebarOpen.value = false
    mobileMoreOpen.value = false
    mobileQaOpen.value = true
  }
  pendingQuestion.value = q
}

function toggleMobileSidebar() {
  const next = !mobileSidebarOpen.value
  mobileSidebarOpen.value = next
  if (next) {
    mobileQaOpen.value = false
    mobileMoreOpen.value = false
    exportMenuOpen.value = false
  }
}

function toggleMobileQa() {
  const next = !mobileQaOpen.value
  mobileQaOpen.value = next
  if (next) {
    mobileSidebarOpen.value = false
    mobileMoreOpen.value = false
    exportMenuOpen.value = false
  }
}

function closeMobileDrawers() {
  mobileSidebarOpen.value = false
  mobileQaOpen.value = false
}

function onQaCollapse() {
  if (mobileQaOpen.value) {
    mobileQaOpen.value = false
    return
  }
  qaOpen.value = false
}

function computePopoverPosition(anchor: HTMLElement | null, menuWidth: number, estHeight: number) {
  const margin = 8
  if (!anchor) return { top: '56px', left: `${margin}px` }
  const rect = anchor.getBoundingClientRect()
  const maxLeft = Math.max(margin, window.innerWidth - menuWidth - margin)
  const left = Math.min(Math.max(margin, rect.right - menuWidth), maxLeft)
  const maxTop = Math.max(margin, window.innerHeight - estHeight - margin)
  const top = Math.min(Math.max(margin, rect.bottom + 6), maxTop)
  return { top: `${top}px`, left: `${left}px` }
}

function toggleExportMenu() {
  const next = !exportMenuOpen.value
  mobileMoreOpen.value = false
  userMenuOpen.value = false
  aiMenuOpen.value = false
  if (next) {
    exportMenuStyle.value = computePopoverPosition(exportBtnRef.value, 220, hasActiveDoc.value ? 260 : 60)
  }
  exportMenuOpen.value = next
}

function toggleMobileMore() {
  const next = !mobileMoreOpen.value
  exportMenuOpen.value = false
  userMenuOpen.value = false
  aiMenuOpen.value = false
  if (next) {
    mobileMoreStyle.value = computePopoverPosition(mobileMoreBtnRef.value, 236, 460)
  }
  mobileMoreOpen.value = next
}

function toggleUserMenu() {
  const next = !userMenuOpen.value
  exportMenuOpen.value = false
  mobileMoreOpen.value = false
  aiMenuOpen.value = false
  if (next) {
    userMenuStyle.value = computePopoverPosition(userMenuBtnRef.value, 232, 240)
  }
  userMenuOpen.value = next
}

function toggleAiMenu() {
  const next = !aiMenuOpen.value
  exportMenuOpen.value = false
  mobileMoreOpen.value = false
  userMenuOpen.value = false
  if (next) {
    aiMenuStyle.value = computePopoverPosition(aiMenuBtnRef.value, 276, 370)
  }
  aiMenuOpen.value = next
}

function toggleQaDrawerFromMenu() {
  aiMenuOpen.value = false
  if (window.innerWidth <= 960) {
    toggleMobileQa()
    return
  }
  qaOpen.value = !qaOpen.value
}

function openMobileAction(action: () => void) {
  mobileMoreOpen.value = false
  action()
}

useEscapeLayer(() => exportMenuOpen.value, () => { exportMenuOpen.value = false }, 65)
useEscapeLayer(() => mobileMoreOpen.value, () => { mobileMoreOpen.value = false }, 65)
useEscapeLayer(() => userMenuOpen.value, () => { userMenuOpen.value = false }, 65)
useEscapeLayer(() => aiMenuOpen.value, () => { aiMenuOpen.value = false }, 65)
useEscapeLayer(() => mobileSidebarOpen.value || mobileQaOpen.value, closeMobileDrawers, 55)

async function onSavedNote(docId: string) {
  await loadTree()
  await openDoc(docId)
}

function openShare(target: 'space' | 'document') {
  shareTarget.value = target
  shareOpen.value = true
}

function openDocTeamSync() {
  if (!current.value || current.value.is_folder) return
  shareOpen.value = false
  teamSyncOpen.value = true
}

async function onDocTeamSynced(payload: { targetId: string; targetKind: string }) {
  if (payload.targetKind === 'document') {
    actionError.value = ''
  }
}

async function onVisibilityUpdated(vis: string) {
  if (shareTarget.value === 'space') {
    await spaces.load()
  } else if (current.value) {
    current.value.visibility = vis
  }
}

function parseFilename(disposition: string | null, fallback: string) {
  if (!disposition) return fallback
  const match = disposition.match(/filename="([^"]+)"/)
  return match?.[1] || fallback
}

async function downloadExport(url: string, init: RequestInit, fallbackName: string, retry = true) {
  exportMenuOpen.value = false
  actionError.value = ''
  try {
    const response = await fetch(url, { ...init, credentials: 'include' })
    if (response.status === 401 && retry) {
      const refreshed = await fetch('/api/v1/auth/refresh', { method: 'POST', credentials: 'include' })
      if (refreshed.ok) {
        await downloadExport(url, init, fallbackName, false)
        return
      }
    }
    if (!response.ok) {
      const text = await response.text()
      let message = `导出失败 (${response.status})`
      if (text) {
        try {
          const parsed = JSON.parse(text)
          if (parsed?.error?.code === 'SECRET_DETECTED' && parsed?.error?.details) {
            scanModalTitle.value = '导出前检测到敏感凭证'
            scanModalResult.value = parsed.error.details as SecretScanResult
            scanBypassAction.value = async () => {
              const sep = url.includes('?') ? '&' : '?'
              await downloadExport(`${url}${sep}bypass_secret_scan=true`, init, fallbackName)
            }
            scanModalOpen.value = true
            return
          }
          message = parsed?.error?.message || message
        } catch {
          // ignore non-JSON error body
        }
      }
      actionError.value = message
      return
    }
    const blob = await response.blob()
    const href = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = href
    a.download = parseFilename(response.headers.get('Content-Disposition'), fallbackName)
    document.body.appendChild(a)
    a.click()
    a.remove()
    URL.revokeObjectURL(href)
  } catch (err) {
    reportError(err, '导出失败')
  }
}

function exportDoc(format: string, bundle = false) {
  if (!current.value) return
  const params = new URLSearchParams({ format })
  if (bundle) params.set('bundle_assets', 'true')
  const ext = bundle ? 'zip' : format
  void downloadExport(`/api/v1/documents/${current.value.id}/export?${params.toString()}`, { method: 'GET' }, `document.${ext}`)
}

function exportSpace() {
  if (!spaces.currentId) return
  void downloadExport(`/api/v1/spaces/${spaces.currentId}/export`, { method: 'POST' }, `${spaces.current?.slug || 'space'}.zip`)
}

function printDoc() {
  exportMenuOpen.value = false
  window.print()
}

function onDocClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  if (exportMenuOpen.value && target && !target.closest('.export-wrap') && !target.closest('.export-menu')) {
    exportMenuOpen.value = false
  }
  if (mobileMoreOpen.value && target && !target.closest('.mobile-more-wrap') && !target.closest('.mobile-more-menu')) {
    mobileMoreOpen.value = false
  }
  if (userMenuOpen.value && target && !target.closest('.user-menu-wrap') && !target.closest('.user-menu')) {
    userMenuOpen.value = false
  }
  if (aiMenuOpen.value && target && !target.closest('.ai-menu-wrap') && !target.closest('.ai-menu')) {
    aiMenuOpen.value = false
  }
}

function onViewportChange() {
  exportMenuOpen.value = false
  mobileMoreOpen.value = false
  userMenuOpen.value = false
  aiMenuOpen.value = false
  if (window.innerWidth > 960) {
    mobileSidebarOpen.value = false
    mobileQaOpen.value = false
  }
}

onMounted(() => {
  window.addEventListener('click', onDocClick)
  window.addEventListener('resize', onViewportChange)
})
onUnmounted(() => {
  window.removeEventListener('keydown', onKey)
  window.removeEventListener('click', onDocClick)
  window.removeEventListener('resize', onViewportChange)
})

watch(() => spaces.currentId, () => {
  current.value = null
  draft.value = ''
  activeHeadingId.value = ''
  const sp = spaces.current as (typeof spaces.current & { settings?: Record<string, unknown> }) | null
  const brand = typeof sp?.settings?.brand_accent === 'string' ? sp.settings.brand_accent : ''
  if (brand) {
    document.documentElement.style.setProperty('--accent-primary', brand)
  } else {
    theme.apply()
  }
  void loadTree()
  void loadStorageUsage()
})
watch(view, () => void loadTree())
watch(draft, (value) => {
  if (current.value && value !== current.value.content_md) {
    saveState.value = '未保存'
  }
})

function reportError(err: unknown, fallback: string) {
  actionError.value = err instanceof ApiClientError ? err.message : fallback
}

async function loadTree() {
  if (!spaces.currentId) {
    nodes.value = []
    return
  }
  actionError.value = ''
  try {
    const query = view.value === 'roadmap' ? '' : `?doc_type=${view.value}`
    nodes.value = await api<TreeNode[]>(`/api/v1/spaces/${spaces.currentId}/tree${query}`)
  } catch (err) {
    reportError(err, '加载目录树失败')
  }
}

const latestBackup = ref<{ status: string; created_at: string } | null>(null)
const spaceDocCount = computed(() => nodes.value.filter((n) => !n.is_folder).length)
const userInitial = computed(() => (auth.user?.display_name || auth.user?.username || 'U').slice(0, 1).toUpperCase())
const avatarFailed = ref(false)
const hasAvatar = computed(() => Boolean(auth.user?.avatar_url) && !avatarFailed.value)
watch(
  () => auth.user?.avatar_url,
  () => { avatarFailed.value = false },
)
const presetColors: Record<ThemePreset, string> = PRESET_ACCENT
const presetLabels: Record<ThemePreset, string> = {
  midnight: '午夜蓝',
  emerald: '翡翠绿',
  slate: '岩灰',
  paper: '暖纸',
}

async function loadLatestBackup() {
  if (!auth.isAdmin) return
  try {
    const list = await api<Array<{ status: string; created_at: string }>>('/api/v1/backups')
    latestBackup.value = list[0] ?? null
  } catch {
    latestBackup.value = null
  }
}

async function openWikiLink(target: string) {
  const key = target.trim().toLowerCase()
  if (!key || !current.value) return
  let match = nodes.value.find((n) => !n.is_folder && (n.title.toLowerCase() === key || (n.slug || '').toLowerCase() === key))
  if (!match) {
    try {
      const fullTree = await api<TreeNode[]>(`/api/v1/spaces/${current.value.space_id}/tree`)
      match = fullTree.find((n) => !n.is_folder && (n.title.toLowerCase() === key || (n.slug || '').toLowerCase() === key))
    } catch {
      match = undefined
    }
  }
  if (match) {
    await openDoc(match.id)
  } else {
    actionError.value = `未找到双链目标文档「${target}」`
  }
}

async function openDoc(id: string) {
  actionError.value = ''
  try {
    const doc = await api<DocumentDetail>(`/api/v1/documents/${id}`)
    if (doc.space_id && doc.space_id !== spaces.currentId) {
      spaces.select(doc.space_id)
      // 等待空间切换 watcher 清空旧状态后再写入新文档，避免跨空间打开时被清空
      await nextTick()
    }
    if (doc.doc_type && views.some((v) => v.id === doc.doc_type)) {
      view.value = doc.doc_type
    } else if (view.value === 'roadmap') {
      view.value = 'tech_doc'
    }
    current.value = doc
    draft.value = doc.content_md
    saveState.value = '已保存'
    activeHeadingId.value = ''
    mobileSidebarOpen.value = false
  } catch (err) {
    reportError(err, '加载文档失败')
  }
}

async function createNode(payload: { parent_id?: string; is_folder: boolean }) {
  if (!spaces.currentId) return
  actionError.value = ''
  try {
    const title = payload.is_folder ? '新建文件夹' : '未命名文档'
    const doc = await api<DocumentDetail>(`/api/v1/spaces/${spaces.currentId}/documents`, {
      method: 'POST',
      body: JSON.stringify({
        parent_id: payload.parent_id,
        is_folder: payload.is_folder,
        title,
        doc_type: view.value === 'roadmap' ? 'tech_doc' : view.value,
        content_md: payload.is_folder ? '' : `# ${title}\n`,
      }),
    })
    await loadTree()
    if (!payload.is_folder) await openDoc(doc.id)
  } catch (err) {
    reportError(err, '创建失败')
  }
}

async function renameNode(id: string) {
  const target = nodes.value.find((n) => n.id === id)
  const fallbackTitle = target?.title ?? (current.value?.id === id ? current.value.title : '')
  const input = await promptDialog({
    title: target?.is_folder ? '重命名文件夹' : '重命名文档',
    label: '新名称',
    defaultValue: fallbackTitle,
    placeholder: '请输入名称',
    confirmText: '保存',
    validate: (value) => (value.trim() ? null : '名称不能为空'),
  })
  const title = input?.trim()
  if (!title || title === fallbackTitle) return
  actionError.value = ''
  try {
    await api(`/api/v1/documents/${id}`, { method: 'PATCH', body: JSON.stringify({ title }) })
    await loadTree()
    if (current.value?.id === id) current.value.title = title
  } catch (err) {
    reportError(err, '重命名失败')
  }
}

const deletingDocIds = new Set<string>()

async function removeNode(id: string) {
  const target = nodes.value.find((n) => n.id === id)
  const isFolder = target?.is_folder ?? (current.value?.id === id ? current.value.is_folder : false)
  const title = target?.title ?? (current.value?.id === id ? current.value.title : '')
  const confirmed = await confirmDialog({
    title: isFolder ? '删除文件夹' : '删除文档',
    message: title
      ? isFolder
        ? `确认删除文件夹「${title}」及其子节点？`
        : `确认删除文档「${title}」及其子节点？`
      : '确认删除该节点及其子节点？',
    detail: isFolder ? '该文件夹下的子文档与子文件夹将一并移除。' : '移除后该节点将从当前目录树中删除。',
    confirmText: '确认删除',
    tone: 'danger',
  })
  if (!confirmed) return
  deletingDocIds.add(id)
  actionError.value = ''
  try {
    await api(`/api/v1/documents/${id}`, { method: 'DELETE' })
    if (current.value?.id === id) {
      current.value = null
      draft.value = ''
      saveState.value = '已保存'
      activeHeadingId.value = ''
    }
    await loadTree()
  } catch (err) {
    reportError(err, '删除失败')
  } finally {
    deletingDocIds.delete(id)
  }
}

async function moveNode(payload: MovePayload) {
  actionError.value = ''
  try {
    await api(`/api/v1/documents/${payload.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ move: true, parent_id: payload.parent_id, sort_order: payload.sort_order }),
    })
    await loadTree()
  } catch (err) {
    reportError(err, '移动失败')
  }
}

async function saveDraft() {
  const active = current.value
  if (!active || deletingDocIds.has(active.id)) return
  const docId = active.id
  actionError.value = ''
  saveState.value = '保存中'
  try {
    const parsed = splitFrontmatter(draft.value)
    const tags = Array.isArray(parsed.frontmatter.tags)
      ? parsed.frontmatter.tags.map(String).filter(Boolean)
      : active.tags
    const doc = await api<DocumentDetail>(`/api/v1/documents/${docId}`, {
      method: 'PATCH',
      body: JSON.stringify({
        content_md: draft.value,
        title: active.title.trim() || '未命名文档',
        frontmatter: parsed.frontmatter,
        tags,
      }),
    })
    if (deletingDocIds.has(docId) || current.value?.id !== docId) return
    current.value = doc
    saveState.value = '已保存'
    await loadTree()
  } catch (err) {
    if (deletingDocIds.has(docId) || current.value?.id !== docId) return
    saveState.value = '未保存'
    reportError(err, '保存草稿失败')
  }
}

async function publishDoc(bypassSecretScan = false) {
  if (!current.value) return
  actionError.value = ''
  try {
    await saveDraft()
    if (actionError.value) return
    current.value = await api<DocumentDetail>(`/api/v1/documents/${current.value.id}/publish`, {
      method: 'POST',
      body: JSON.stringify({ bypass_secret_scan: bypassSecretScan }),
    })
    void api(`/api/v1/documents/${current.value.id}/revisions`, { method: 'POST', body: JSON.stringify({ note: '发布快照' }) }).catch(() => {})
    void api(`/api/v1/documents/${current.value.id}/links/sync`, { method: 'POST' }).catch(() => {})
    await loadTree()
  } catch (err) {
    if (err instanceof ApiClientError && err.code === 'SECRET_DETECTED' && err.details) {
      scanModalTitle.value = '发布前检测到敏感凭证'
      scanModalResult.value = err.details as SecretScanResult
      scanBypassAction.value = async () => {
        await publishDoc(true)
      }
      scanModalOpen.value = true
      return
    }
    reportError(err, '发布文档失败')
  }
}

async function runSecretScan() {
  if (!current.value) return
  actionError.value = ''
  try {
    const res = await api<SecretScanResult>(`/api/v1/documents/${current.value.id}/scan`, { method: 'POST' })
    scanModalTitle.value = res.findings.length ? '敏感凭证扫描结果' : '扫描通过（未发现敏感凭证）'
    scanModalResult.value = res
    scanBypassAction.value = null
    scanModalOpen.value = true
    current.value.secret_scan_state = res.state
  } catch (err) {
    reportError(err, '密钥扫描失败')
  }
}

async function verifyFreshness() {
  if (!current.value) return
  actionError.value = ''
  try {
    current.value = await api<DocumentDetail>(`/api/v1/documents/${current.value.id}/verify`, {
      method: 'POST',
      body: JSON.stringify({}),
    })
  } catch (err) {
    reportError(err, '续期复审失败')
  }
}

async function setReviewCycle() {
  if (!current.value) return
  const raw = await promptDialog({
    title: '设置复审周期',
    message: `为「${current.value.title}」配置定期复审提醒周期。`,
    label: '复审周期（天）',
    defaultValue: String(current.value.review_cycle_days ?? 90),
    inputType: 'number',
    min: 0,
    step: 1,
    hint: '填写 0 表示关闭复审提醒。',
    confirmText: '保存',
    validate: (value) => {
      const trimmed = value.trim()
      if (!trimmed) return '请输入复审周期天数'
      const num = Number(trimmed)
      if (!Number.isFinite(num) || !Number.isInteger(num) || num < 0) return '请输入大于或等于 0 的整数'
      return null
    },
  })
  if (raw === null) return
  const days = Number(raw.trim())
  if (!Number.isFinite(days) || days < 0) return
  actionError.value = ''
  try {
    current.value = await api<DocumentDetail>(`/api/v1/documents/${current.value.id}/verify`, {
      method: 'POST',
      body: JSON.stringify({ review_cycle_days: Math.round(days) }),
    })
  } catch (err) {
    reportError(err, '更新复审周期失败')
  }
}

async function deprecateDoc() {
  if (!current.value) return
  const confirmed = await confirmDialog({
    title: '标记为已废弃',
    message: `确认将「${current.value.title}」标记为已废弃（Deprecated）？`,
    detail: '标记后该文档在阅读与检索中将显示废弃提示。',
    confirmText: '确认标记',
    tone: 'warning',
  })
  if (!confirmed) return
  actionError.value = ''
  try {
    current.value = await api<DocumentDetail>(`/api/v1/documents/${current.value.id}/deprecate`, { method: 'POST' })
    await loadTree()
  } catch (err) {
    reportError(err, '标记废弃失败')
  }
}

async function onSecretBypass() {
  const fn = scanBypassAction.value
  scanModalOpen.value = false
  scanBypassAction.value = null
  if (fn) await fn()
}

async function reindexDoc() {
  if (!current.value) return
  actionError.value = ''
  try {
    current.value = await api<DocumentDetail>(`/api/v1/documents/${current.value.id}/reindex`, { method: 'POST' })
  } catch (err) {
    reportError(err, '重试索引失败')
  }
}

async function toggleExcludeAI() {
  if (!current.value) return
  actionError.value = ''
  try {
    current.value = await api<DocumentDetail>(`/api/v1/documents/${current.value.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ exclude_from_ai: !current.value.exclude_from_ai }),
    })
  } catch (err) {
    reportError(err, '更新 AI 索引策略失败')
  }
}

async function onPaste(event: ClipboardEvent) {
  const target = event.target as HTMLElement | null
  if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA')) return
  const file = Array.from(event.clipboardData?.files ?? []).find((item) => item.type.startsWith('image/'))
  if (!file || !spaces.currentId || !current.value || current.value.is_folder || !editorRef.value) return
  event.preventDefault()
  actionError.value = ''
  try {
    const url = await editorRef.value.uploadImage(file, spaces.currentId, current.value.id)
    editorRef.value.insertImage(url)
  } catch (err) {
    reportError(err, '上传图片失败')
  }
}

function isPlainInputTarget(target: EventTarget | null) {
  const el = target as HTMLElement | null
  return !!el && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA')
}

function onKey(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    exportMenuOpen.value = false
  }
  const meta = event.ctrlKey || event.metaKey
  if (meta && event.key.toLowerCase() === 'k') {
    event.preventDefault()
    paletteOpen.value = !paletteOpen.value
    return
  }
  if (meta && event.key.toLowerCase() === 's') {
    event.preventDefault()
    void saveDraft()
    return
  }
  if (meta && event.shiftKey && event.key.toLowerCase() === 'm') {
    event.preventDefault()
    editorRef.value?.toggleMode()
    return
  }
  if (isPlainInputTarget(event.target)) return
  if (meta && event.key.toLowerCase() === 'b') {
    event.preventDefault()
    editorRef.value?.wrap('**')
  }
  if (meta && event.key.toLowerCase() === 'i') {
    event.preventDefault()
    editorRef.value?.wrap('*')
  }
}

function onMainScroll() {
  const container = mainRef.value
  if (!container) return
  const headings = Array.from(container.querySelectorAll('h1[id], h2[id], h3[id]')) as HTMLElement[]
  if (!headings.length) return
  const containerTop = container.getBoundingClientRect().top + 96
  let matched = headings[0].id
  for (const h of headings) {
    if (h.getBoundingClientRect().top <= containerTop) matched = h.id
    else break
  }
  activeHeadingId.value = matched
}

function jumpToHeading(id: string) {
  activeHeadingId.value = id
  const target = mainRef.value?.querySelector(`[id="${CSS.escape(id)}"]`) as HTMLElement | null
  target?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

async function toggleMode() {
  theme.mode = theme.resolvedMode === 'dark' ? 'light' : 'dark'
  if (auth.isAuthenticated) {
    try {
      await theme.syncToServer()
    } catch (err) {
      reportError(err, '同步主题偏好失败')
    }
  }
}

async function logout() {
  try {
    await auth.logout()
    await router.push('/login')
  } catch (err) {
    reportError(err, '退出失败')
  }
}

async function changePreset(preset: ThemePreset) {
  theme.setPreset(preset)
  if (auth.isAuthenticated) {
    try {
      await theme.syncToServer()
    } catch (err) {
      reportError(err, '同步预设配色失败')
    }
  }
}
</script>

<template>
  <div class="shell" @paste="onPaste">
    <header class="topbar">
      <button type="button" class="icon-ghost mobile-menu" title="切换目录" aria-label="切换目录" @click="toggleMobileSidebar">
        <X v-if="mobileSidebarOpen" :size="16" />
        <Menu v-else :size="16" />
      </button>
      <div class="brand">
        <img class="brand-mark" src="/synapwiki-icon.png" alt="SynapWiki" width="26" height="26" />
        <strong class="logo">SynapWiki</strong>
      </div>
      <button type="button" class="search" @click="paletteOpen = true">
        <Search :size="15" class="search-icon" />
        <span class="search-placeholder">全局搜索与混合检索</span>
        <kbd class="kbd">⌘K</kbd>
      </button>
      <div class="top-actions">
        <div class="nav-group desktop-nav-item" role="navigation" aria-label="快捷工具">
          <button type="button" class="icon-ghost" title="闪念收集箱" @click="inboxOpen = true">
            <Inbox :size="15" />
          </button>
          <RouterLink to="/app/snippets" class="icon-ghost" title="命令与代码片段库">
            <Terminal :size="15" />
          </RouterLink>
          <RouterLink to="/app/database" class="icon-ghost" title="Frontmatter 数据库与看板视图">
            <Table2 :size="15" />
          </RouterLink>
          <RouterLink to="/app/requests" class="icon-ghost" title="求补档与知识洞察">
            <FileQuestion :size="15" />
          </RouterLink>
        </div>
        <div class="ai-menu-wrap desktop-nav-item">
          <button
            ref="aiMenuBtnRef"
            type="button"
            class="ai-menu-btn"
            :class="[modelBadge.cls, { active: aiMenuOpen }]"
            :aria-expanded="aiMenuOpen"
            aria-haspopup="menu"
            :title="`AI 功能菜单 · ${modelBadge.label}`"
            @click.stop="toggleAiMenu"
          >
            <Sparkles :size="14" class="ai-menu-icon" />
            <span class="ai-menu-label">AI 中心</span>
            <span class="status-dot" />
            <ChevronDown :size="12" class="user-chevron" />
          </button>
        </div>
        <button type="button" class="icon-ghost mobile-qa-btn" :class="{ active: mobileQaOpen }" title="AI 问答" aria-label="AI 问答" @click="toggleMobileQa">
          <Bot :size="15" />
        </button>
        <button type="button" class="icon-ghost" title="切换亮/暗模式" aria-label="切换亮/暗模式" @click="toggleMode">
          <Sun v-if="theme.resolvedMode === 'dark'" :size="15" />
          <Moon v-else :size="15" />
        </button>
        <RouterLink to="/app/settings" class="icon-ghost desktop-nav-item" title="系统设置">
          <Settings :size="15" />
        </RouterLink>
        <div class="user-menu-wrap desktop-nav-item">
          <button
            ref="userMenuBtnRef"
            type="button"
            class="user-menu-btn"
            :class="{ active: userMenuOpen }"
            :aria-expanded="userMenuOpen"
            aria-haspopup="menu"
            :title="auth.user?.display_name || '账户与主题'"
            @click.stop="toggleUserMenu"
          >
            <span class="app-avatar">
              <img v-if="hasAvatar" class="app-avatar-img" :src="auth.user!.avatar_url!" :alt="auth.user?.display_name || auth.user?.username || '头像'" @error="avatarFailed = true" />
              <template v-else>{{ userInitial }}</template>
            </span>
            <span class="user-name">{{ auth.user?.display_name }}</span>
            <ChevronDown :size="13" class="user-chevron" />
          </button>
        </div>
        <div class="mobile-more-wrap">
          <button ref="mobileMoreBtnRef" type="button" class="icon-ghost" title="更多菜单" aria-label="更多菜单" @click.stop="toggleMobileMore">
            <MoreVertical :size="16" />
          </button>
        </div>
      </div>
    </header>

    <div class="crumb">
      <div class="crumb-path">
        <span class="muted crumb-space">{{ currentName }}</span>
        <span class="crumb-sep">›</span>
        <strong class="crumb-current">{{ view === 'roadmap' ? '学习路线图' : current?.title || '工作台' }}</strong>
      </div>
      <div class="crumb-actions">
        <span v-if="hasActiveDoc" class="save-pill">{{ saveState }}</span>
        <button v-if="spaces.currentId" type="button" class="ghost-btn" @click="templatesOpen = true">
          <FileCode2 :size="13" />
          模板
        </button>
        <button v-if="hasActiveDoc" type="button" class="ghost-btn" @click="revisionsOpen = true">
          <History :size="13" />
          版本
        </button>
        <span v-if="spaces.currentId" class="crumb-divider" aria-hidden="true" />
        <button v-if="spaces.currentId" type="button" class="ghost-btn" @click="importOpen = true">
          <Upload :size="13" />
          导入
        </button>
        <div v-if="spaces.currentId" class="export-wrap">
          <button ref="exportBtnRef" type="button" class="ghost-btn" @click.stop="toggleExportMenu">
            <Download :size="13" />
            导出
          </button>
        </div>
        <span v-if="spaces.currentId" class="crumb-divider" aria-hidden="true" />
        <button
          v-if="hasActiveDoc && spaces.current?.space_type === 'personal' && spaces.hasWritableTeam"
          type="button"
          class="ghost-btn"
          title="将当前个人文档同步到团队空间可见"
          @click="openDocTeamSync"
        >
          <Users :size="13" />
          同步到团队
        </button>
        <button v-if="hasActiveDoc" type="button" class="ghost-btn" @click="openShare('document')">
          <Share2 :size="13" />
          分享
        </button>
        <button v-else-if="spaces.currentId" type="button" class="ghost-btn" @click="openShare('space')">
          <Share2 :size="13" />
          公开/分享
        </button>
        <button v-if="hasActiveDoc" type="button" class="ghost-btn" @click="tocOpen = !tocOpen">
          <ListTree :size="13" />
          大纲
        </button>
        <RouterLink v-if="auth.isAdmin" to="/app/settings?section=users" class="ghost-btn">
          <UserCog :size="13" />
          用户与邀请
        </RouterLink>
        <span v-if="hasActiveDoc" class="crumb-divider" aria-hidden="true" />
        <button v-if="hasActiveDoc" type="button" class="ghost-btn" @click="saveDraft">保存</button>
        <button v-if="hasActiveDoc" type="button" class="btn-primary-sm" @click="publishDoc()">发布</button>
      </div>
    </div>

    <div class="body" :class="{ 'qa-collapsed': !qaOpen }">
      <div v-if="mobileSidebarOpen || mobileQaOpen" class="mobile-backdrop" @click="closeMobileDrawers" />
      <aside class="sidebar" :class="{ 'mobile-open': mobileSidebarOpen }">
        <div class="sidebar-mobile-head">
          <div class="brand">
            <img class="brand-mark" src="/synapwiki-icon.png" alt="SynapWiki" width="22" height="22" />
            <strong>知识目录</strong>
          </div>
          <button type="button" class="icon-ghost" aria-label="关闭目录" @click="mobileSidebarOpen = false">
            <X :size="16" />
          </button>
        </div>
        <div class="sidebar-scroll">
          <div class="space-picker-row">
            <div class="space-picker-wrap">
              <select
                class="space-picker"
                :value="spaces.currentId"
                aria-label="切换知识空间"
                @change="spaces.select(($event.target as HTMLSelectElement).value)"
              >
                <optgroup v-if="spaces.personal.length" label="个人私有空间">
                  <option v-for="item in spaces.personal" :key="item.id" :value="item.id">{{ item.name }}（个人）</option>
                </optgroup>
                <optgroup v-if="spaces.team.length" label="团队共享空间">
                  <option v-for="item in spaces.team" :key="item.id" :value="item.id">{{ item.name }}（团队）</option>
                </optgroup>
              </select>
              <ChevronDown :size="14" class="space-picker-caret" aria-hidden="true" />
            </div>
            <RouterLink
              to="/app/settings?section=teams"
              class="space-manage-btn"
              title="管理团队空间与成员"
              aria-label="管理团队空间与成员"
            >
              <Users :size="15" />
            </RouterLink>
          </div>
          <p class="section-label">知识视图</p>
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
          <div class="tree-header">
            <p class="section-label">目录树</p>
            <div class="tree-mini-actions">
              <button type="button" class="icon-mini" title="新建文件夹" @click="createNode({ is_folder: true })"><FolderPlus :size="13" /></button>
              <button type="button" class="icon-mini" title="新建文档" @click="createNode({ is_folder: false })"><Plus :size="13" /></button>
            </div>
          </div>
          <DocTree
            :nodes="nodes"
            :current-id="current?.id"
            @select="openDoc"
            @create="createNode"
            @rename="renameNode"
            @remove="removeNode"
            @move="moveNode"
          />
        </div>
        <div class="sidebar-foot">
          <div class="sf-row"><span>当前视图文档</span><strong>{{ spaceDocCount }} 篇</strong></div>
          <div v-if="storageUsage" class="sf-storage">
            <div class="sf-row">
              <span>空间附件存储</span>
              <strong>{{ formatStorageBytes(storageUsage.used_bytes) }} / {{ formatStorageBytes(storageUsage.quota_bytes) }}</strong>
            </div>
            <div class="sf-track"><div class="sf-fill" :style="{ width: `${storagePct}%` }" /></div>
          </div>
          <div v-if="auth.isAdmin" class="sf-row">
            <span>最近备份</span>
            <RouterLink class="sf-link" to="/app/settings">
              {{ latestBackup ? `${latestBackup.status === 'ready' ? '已就绪' : latestBackup.status} · ${new Date(latestBackup.created_at).toLocaleDateString()}` : '暂无' }}
            </RouterLink>
          </div>
          <div v-if="auth.appVersionLabel" class="sf-row">
            <span>版本</span>
            <span class="sf-version">{{ auth.appVersionLabel }}</span>
          </div>
        </div>
      </aside>

      <main ref="mainRef" class="main" @scroll="onMainScroll">
        <p v-if="actionError" class="action-error">{{ actionError }}</p>
        <RoadmapPanel
          v-if="view === 'roadmap' && spaces.currentId"
          :space-id="spaces.currentId"
          @open-doc="openDoc"
        />
        <div v-else-if="current && !current.is_folder" class="ws-doc-scroll" :class="{ 'no-toc': !showToc }">
          <article class="doc-article">
            <input
              v-model="current.title"
              class="doc-title-input"
              placeholder="输入文档标题"
              @blur="saveDraft"
            />
            <div class="meta">
              <span class="badge badge-ok">{{ current.status }}</span>
              <span class="badge" :class="indexStatusMap[current.index_status]?.cls || 'badge-muted'" :title="current.index_error || ''">
                AI: {{ indexStatusMap[current.index_status]?.label || current.index_status }}
              </span>
              <span class="muted-meta">Owner {{ current.owner_id.slice(0, 8) }}</span>
              <span class="muted-meta">{{ current.visibility || '继承空间' }}</span>
              <span v-for="tag in current.tags || []" :key="tag" class="tag">#{{ tag }}</span>
            </div>
            <div class="meta-ops">
              <button
                v-if="!current.exclude_from_ai && (current.index_status === 'failed' || current.index_status === 'pending')"
                type="button"
                class="meta-btn"
                @click="reindexDoc"
              >
                <RefreshCw :size="12" />
                重试索引
              </button>
              <button type="button" class="meta-btn" @click="toggleExcludeAI">
                {{ current.exclude_from_ai ? '恢复 AI 索引' : '排除 AI' }}
              </button>
              <button type="button" class="meta-btn" @click="runSecretScan">
                <ShieldAlert :size="12" />
                密钥扫描
              </button>
              <button type="button" class="meta-btn" @click="setReviewCycle">
                {{ current.review_cycle_days ? `复审 ${current.review_cycle_days} 天` : '设复审周期' }}
              </button>
              <button v-if="current.status !== 'deprecated'" type="button" class="meta-btn" @click="deprecateDoc">
                标为废弃
              </button>
              <button type="button" class="meta-btn danger" @click="removeNode(current.id)">
                <Trash2 :size="12" />
                删除
              </button>
            </div>
            <div v-if="current.stale || current.status === 'deprecated'" class="freshness-banner">
              <span v-if="current.status === 'deprecated'">此文档已标记为废弃（Deprecated），AI 问答引用时会自动告警。</span>
              <span v-else>此文档已超过复审周期（应复审 {{ current.next_review_at ? new Date(current.next_review_at).toLocaleDateString() : '' }}），请核验内容。</span>
              <button type="button" class="meta-btn" @click="verifyFreshness">验证仍有效</button>
            </div>
            <details v-if="fmEntries.length" class="fm-preview">
              <summary>YAML Frontmatter 属性（{{ fmEntries.length }} 项）</summary>
              <dl class="fm-grid">
                <template v-for="[k, v] in fmEntries" :key="k">
                  <dt>{{ k }}</dt>
                  <dd>{{ v }}</dd>
                </template>
              </dl>
            </details>
            <p v-if="current.index_error" class="index-error">索引提示：{{ current.index_error }}</p>
            <DocEditor ref="editorRef" v-model="draft" :doc-id="current.id" :space-id="current.space_id" @wikilink="openWikiLink" />
            <DocCollabSection :doc-id="current.id" @open-doc="openDoc" />
          </article>
          <aside v-if="showToc" class="doc-toc">
            <div class="doc-toc-title">本页大纲</div>
            <a
              v-for="item in toc"
              :key="item.id"
              :href="`#${item.id}`"
              :class="{ active: activeHeadingId === item.id, sub: item.level > 2 }"
              @click.prevent="jumpToHeading(item.id)"
            >
              {{ item.text }}
            </a>
          </aside>
        </div>
        <div v-else class="empty-workspace">
          <div class="welcome-card">
            <div class="welcome-badge">
              <img src="/synapwiki-icon.png" alt="SynapWiki" width="28" height="28" />
            </div>
            <span class="welcome-eyebrow">{{ currentName }} · {{ currentViewMeta.short }}</span>
            <h2>选择或新建一篇文档</h2>
            <p class="welcome-desc">支持块级 Tiptap、源码分屏对照、Shiki 高亮与 Diff、Mermaid 图表与 LaTeX 公式。</p>
            <div class="welcome-actions">
              <button
                type="button"
                class="wa-card primary"
                :disabled="!spaces.currentId"
                @click="createNode({ is_folder: false })"
              >
                <span class="wa-icon"><FilePlus2 :size="17" /></span>
                <span class="wa-text">
                  <strong>新建文档</strong>
                  <small>在「{{ currentViewMeta.short }}」下开始写作</small>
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
                  <strong>从模板创建</strong>
                  <small>RFC、排障 FAQ、Runbook 模板</small>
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
                  <strong>导入 Markdown</strong>
                  <small>批量迁入本地文档与资源</small>
                </span>
              </button>
              <button type="button" class="wa-card" @click="paletteOpen = true">
                <span class="wa-icon"><Search :size="17" /></span>
                <span class="wa-text">
                  <strong>全局混合检索</strong>
                  <small>语义与词法联合定位</small>
                </span>
                <kbd class="kbd">⌘K</kbd>
              </button>
            </div>
            <div class="welcome-hints">
              <span><kbd class="kbd">⌘K</kbd> 全局搜索</span>
              <span><kbd class="kbd">⌘S</kbd> 保存草稿</span>
              <span><kbd class="kbd">⌘⇧M</kbd> 源码分屏</span>
              <span><kbd class="kbd">[[...]]</kbd> 双链引用</span>
            </div>
          </div>
        </div>
      </main>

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
      <button v-else type="button" class="qa-toggle" title="展开 AI 问答" @click="qaOpen = true">
        <Bot :size="15" />
      </button>
    </div>

    <Teleport to="body">
      <div v-if="exportMenuOpen" class="export-menu" :style="exportMenuStyle" role="menu" @click.stop>
        <template v-if="hasActiveDoc">
          <button type="button" role="menuitem" @click="exportDoc('md')">Markdown (.md)</button>
          <button type="button" role="menuitem" @click="exportDoc('md', true)">Markdown + 资源包 (.zip)</button>
          <button type="button" role="menuitem" @click="exportDoc('docx')">Word 文档 (.docx)</button>
          <button type="button" role="menuitem" @click="exportDoc('html')">HTML 页面 (.html)</button>
          <button type="button" role="menuitem" @click="exportDoc('pdf')">PDF (.pdf / Typst)</button>
          <button type="button" role="menuitem" @click="printDoc">浏览器打印 / 另存 PDF</button>
          <div class="export-divider" />
        </template>
        <button type="button" role="menuitem" @click="exportSpace">导出整个空间 (.zip)</button>
      </div>
    </Teleport>

    <Teleport to="body">
      <div v-if="aiMenuOpen" class="ai-menu" :style="aiMenuStyle" role="menu" @click.stop>
        <div class="ai-menu-head">
          <div class="ai-menu-title">
            <Sparkles :size="14" />
            <strong>AI 中心</strong>
          </div>
          <span class="ai-status-pill" :class="modelBadge.cls">
            <span class="status-dot" />
            {{ modelBadge.label }}
          </span>
        </div>
        <div class="export-divider" />
        <div class="um-section-title">对话与检索</div>
        <RouterLink to="/app/qa" role="menuitem" class="ai-menu-item" @click="aiMenuOpen = false">
          <span class="ai-item-icon"><Bot :size="15" /></span>
          <span class="ai-item-text">
            <strong>AI 知识库问答</strong>
            <small>独立全屏对话与引用溯源</small>
          </span>
        </RouterLink>
        <RouterLink to="/app/qa?tab=inspector" role="menuitem" class="ai-menu-item" @click="aiMenuOpen = false">
          <span class="ai-item-icon"><SearchCheck :size="15" /></span>
          <span class="ai-item-text">
            <strong>RAG 检索透视</strong>
            <small>查看召回、RRF 与重排分数</small>
          </span>
        </RouterLink>
        <button type="button" role="menuitem" class="ai-menu-item" @click="toggleQaDrawerFromMenu">
          <span class="ai-item-icon"><PanelRightClose :size="15" /></span>
          <span class="ai-item-text">
            <strong>{{ qaOpen ? '收起右侧 AI 栏' : '展开右侧 AI 栏' }}</strong>
            <small>在当前文档旁快速问答</small>
          </span>
        </button>
        <div class="export-divider" />
        <div class="um-section-title">配置与接入</div>
        <RouterLink to="/app/settings?section=models" role="menuitem" class="ai-menu-item" @click="aiMenuOpen = false">
          <span class="ai-item-icon"><Cpu :size="15" /></span>
          <span class="ai-item-text">
            <strong>模型管理</strong>
            <small>Chat / Embedding / Rerank / VLM</small>
          </span>
        </RouterLink>
        <RouterLink to="/app/settings?section=usage" role="menuitem" class="ai-menu-item" @click="aiMenuOpen = false">
          <span class="ai-item-icon"><Activity :size="15" /></span>
          <span class="ai-item-text">
            <strong>AI 调用指标</strong>
            <small>Token 用量、延迟与拒答统计</small>
          </span>
        </RouterLink>
        <RouterLink to="/app/settings?section=tokens" role="menuitem" class="ai-menu-item" @click="aiMenuOpen = false">
          <span class="ai-item-icon"><KeyRound :size="15" /></span>
          <span class="ai-item-text">
            <strong>PAT 与 MCP 接入</strong>
            <small>访问令牌与外部 AI 客户端</small>
          </span>
        </RouterLink>
      </div>
    </Teleport>

    <Teleport to="body">
      <div v-if="userMenuOpen" class="user-menu" :style="userMenuStyle" role="menu" @click.stop>
        <div class="mm-user">
          <span class="app-avatar">
            <img v-if="hasAvatar" class="app-avatar-img" :src="auth.user!.avatar_url!" :alt="auth.user?.display_name || auth.user?.username || '头像'" @error="avatarFailed = true" />
            <template v-else>{{ userInitial }}</template>
          </span>
          <div class="mm-user-meta">
            <strong>{{ auth.user?.display_name || auth.user?.username }}</strong>
            <span class="um-sub">{{ auth.isAdmin ? '管理员' : '成员' }}{{ auth.user?.username ? ` · @${auth.user.username}` : '' }}</span>
          </div>
        </div>
        <div class="export-divider" />
        <div class="um-section-title">主题配色</div>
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
        <div class="export-divider" />
        <RouterLink to="/app/settings?section=profile" role="menuitem" @click="userMenuOpen = false">
          <User :size="15" />
          个人资料与密码
        </RouterLink>
        <RouterLink to="/app/settings?section=teams" role="menuitem" @click="userMenuOpen = false">
          <Users :size="15" />
          团队与空间管理
        </RouterLink>
        <RouterLink v-if="auth.isAdmin" to="/app/settings?section=users" role="menuitem" @click="userMenuOpen = false">
          <UserCog :size="15" />
          用户与邀请管理
        </RouterLink>
        <RouterLink to="/app/settings" role="menuitem" @click="userMenuOpen = false">
          <Settings :size="15" />
          外观与系统设置
        </RouterLink>
        <button type="button" role="menuitem" class="mm-logout" @click="userMenuOpen = false; logout()">
          <LogOut :size="15" />
          退出登录
        </button>
        <div v-if="auth.appVersionLabel" class="export-divider" />
        <div v-if="auth.appVersionLabel" class="um-version">SynapWiki {{ auth.appVersionLabel }}</div>
      </div>
    </Teleport>

    <Teleport to="body">
      <div v-if="mobileMoreOpen" class="mobile-more-menu" :style="mobileMoreStyle" role="menu" @click.stop>
        <div class="mm-user">
          <span class="app-avatar">
            <img v-if="hasAvatar" class="app-avatar-img" :src="auth.user!.avatar_url!" :alt="auth.user?.display_name || auth.user?.username || '头像'" @error="avatarFailed = true" />
            <template v-else>{{ userInitial }}</template>
          </span>
          <div class="mm-user-meta">
            <strong>{{ auth.user?.display_name || auth.user?.username }}</strong>
            <span class="mm-model" :class="modelBadge.cls"><span class="status-dot" />{{ modelBadge.label }}</span>
          </div>
        </div>
        <div class="export-divider" />
        <div class="um-section-title">AI 中心</div>
        <RouterLink to="/app/qa" role="menuitem" @click="mobileMoreOpen = false">
          <Bot :size="15" />
          AI 知识库问答（全屏）
        </RouterLink>
        <RouterLink to="/app/qa?tab=inspector" role="menuitem" @click="mobileMoreOpen = false">
          <SearchCheck :size="15" />
          RAG 检索透视
        </RouterLink>
        <RouterLink to="/app/settings?section=models" role="menuitem" @click="mobileMoreOpen = false">
          <Cpu :size="15" />
          模型管理
        </RouterLink>
        <RouterLink to="/app/settings?section=usage" role="menuitem" @click="mobileMoreOpen = false">
          <Activity :size="15" />
          AI 调用指标
        </RouterLink>
        <RouterLink to="/app/settings?section=tokens" role="menuitem" @click="mobileMoreOpen = false">
          <KeyRound :size="15" />
          PAT 与 MCP 接入
        </RouterLink>
        <div class="export-divider" />
        <button type="button" role="menuitem" @click="openMobileAction(() => { inboxOpen = true })">
          <Inbox :size="15" />
          闪念收集箱
        </button>
        <RouterLink to="/app/snippets" role="menuitem" @click="mobileMoreOpen = false">
          <Terminal :size="15" />
          命令与代码片段库
        </RouterLink>
        <RouterLink to="/app/database" role="menuitem" @click="mobileMoreOpen = false">
          <Table2 :size="15" />
          数据库与看板视图
        </RouterLink>
        <RouterLink to="/app/requests" role="menuitem" @click="mobileMoreOpen = false">
          <FileQuestion :size="15" />
          求补档与知识洞察
        </RouterLink>
        <RouterLink to="/app/settings?section=profile" role="menuitem" @click="mobileMoreOpen = false">
          <User :size="15" />
          个人资料与密码
        </RouterLink>
        <RouterLink to="/app/settings?section=teams" role="menuitem" @click="mobileMoreOpen = false">
          <Users :size="15" />
          团队与空间管理
        </RouterLink>
        <RouterLink v-if="auth.isAdmin" to="/app/settings?section=users" role="menuitem" @click="mobileMoreOpen = false">
          <UserCog :size="15" />
          用户与邀请管理
        </RouterLink>
        <RouterLink to="/app/settings" role="menuitem" @click="mobileMoreOpen = false">
          <Settings :size="15" />
          系统设置
        </RouterLink>
        <div class="export-divider" />
        <div class="mm-presets">
          <span>主题色</span>
          <div class="preset-dots mm-dots">
            <button
              v-for="preset in presets"
              :key="preset"
              type="button"
              class="preset-dot"
              :class="{ active: theme.preset === preset }"
              :style="{ background: presetColors[preset] }"
              :title="preset"
              @click="changePreset(preset)"
            />
          </div>
        </div>
        <div class="export-divider" />
        <button type="button" role="menuitem" class="mm-logout" @click="openMobileAction(logout)">
          <LogOut :size="15" />
          退出登录
        </button>
        <div v-if="auth.appVersionLabel" class="export-divider" />
        <div v-if="auth.appVersionLabel" class="um-version">SynapWiki {{ auth.appVersionLabel }}</div>
      </div>
    </Teleport>
    <CommandPalette
      :open="paletteOpen"
      :current-space-id="spaces.currentId"
      @close="paletteOpen = false"
      @select="onSearchSelect"
      @ask="askFromPalette"
    />
    <ImportModal
      :open="importOpen"
      :space-id="spaces.currentId"
      @close="importOpen = false"
      @imported="loadTree"
    />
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
    <TeamSyncModal
      :open="teamSyncOpen"
      source-kind="document"
      :source-id="current?.id"
      :default-title="current?.title"
      :default-doc-type="current?.doc_type"
      @close="teamSyncOpen = false"
      @synced="onDocTeamSynced"
      @open-doc="teamSyncOpen = false; openDoc($event)"
    />
    <SecretScanModal
      :open="scanModalOpen"
      :title="scanModalTitle"
      :result="scanModalResult"
      :allow-bypass="Boolean(scanBypassAction)"
      @close="scanModalOpen = false"
      @bypass="onSecretBypass"
    />
    <InboxModal
      :open="inboxOpen"
      :space-id="spaces.currentId"
      @close="inboxOpen = false"
      @archived-doc="onSavedNote"
    />
    <TemplatesModal
      :open="templatesOpen"
      :space-id="spaces.currentId"
      :space-name="currentName"
      @close="templatesOpen = false"
      @created="onSavedNote"
    />
    <RevisionsModal
      :open="revisionsOpen"
      :doc-id="current?.id"
      @close="revisionsOpen = false"
      @rolled-back="current && openDoc(current.id)"
    />
  </div>
</template>

<style scoped>
.shell { height: 100vh; display: grid; grid-template-rows: 52px 38px minmax(0, 1fr); background: var(--bg-canvas); color: var(--text-primary); }
.topbar { display: flex; align-items: center; gap: 12px; padding: 0 16px; border-bottom: 1px solid var(--border-subtle); background: var(--bg-chrome); min-width: 0; }
.crumb { display: flex; align-items: center; gap: 10px; padding: 0 16px; border-bottom: 1px solid var(--border-subtle); background: color-mix(in srgb, var(--bg-surface) 82%, var(--bg-canvas)); font-size: 12px; min-width: 0; min-height: 38px; }
.crumb-path { display: flex; align-items: center; gap: 6px; min-width: 0; flex-shrink: 0; white-space: nowrap; max-width: 42%; overflow: hidden; }
.crumb-space { flex-shrink: 0; }
.crumb-sep { color: var(--border-strong); font-size: 13px; }
.crumb-current { color: var(--text-primary); font-weight: 600; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.crumb-actions { margin-left: auto; display: flex; align-items: center; gap: 3px; min-width: 0; overflow-x: auto; scrollbar-width: none; }
.crumb-actions::-webkit-scrollbar { display: none; }
.crumb-actions > * { flex-shrink: 0; }
.crumb-divider { width: 1px; height: 14px; background: var(--border-subtle); margin: 0 5px; }
.brand { display: inline-flex; align-items: center; gap: 8px; flex-shrink: 0; }
.brand-mark { width: 26px; height: 26px; display: block; object-fit: contain; flex-shrink: 0; border-radius: var(--radius-xs); }
.logo { font-size: 15px; font-weight: 700; letter-spacing: -0.02em; }
.search { flex: 1; max-width: 420px; height: 32px; display: flex; align-items: center; gap: 8px; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: var(--radius-sm); padding: 0 8px 0 11px; min-width: 0; overflow: hidden; color: var(--text-muted); cursor: pointer; text-align: left; box-shadow: var(--shadow-xs); transition: border-color 0.14s ease, color 0.14s ease, box-shadow 0.14s ease; }
.search:hover { border-color: var(--accent-primary); color: var(--text-secondary); box-shadow: 0 0 0 3px var(--accent-soft); }
.search-icon { flex-shrink: 0; }
.search-placeholder { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 12.5px; }
.kbd { flex-shrink: 0; padding: 1px 5px; border-radius: var(--radius-xs); font-size: 10px; font-family: var(--font-mono); background: var(--bg-code); border: 1px solid var(--border-subtle); color: var(--text-muted); }
.top-actions { margin-left: auto; display: flex; align-items: center; gap: 6px; flex-shrink: 0; }
.nav-group { display: inline-flex; align-items: center; gap: 1px; padding: 2px; border-radius: var(--radius-sm); background: var(--bg-elevated); border: 1px solid var(--border-subtle); }
.nav-group .icon-ghost { width: 26px; height: 24px; border-radius: var(--radius-xs); }
.nav-group .icon-ghost:hover { background: var(--bg-surface); border-color: transparent; box-shadow: var(--shadow-xs); }
.icon-ghost, .ghost-btn {
  display: inline-flex; align-items: center; justify-content: center; gap: 5px;
  height: 28px; padding: 0 8px; border-radius: var(--radius-sm); border: 1px solid transparent;
  background: transparent; color: var(--text-muted); cursor: pointer; font-size: 12px;
  text-decoration: none; white-space: nowrap; flex-shrink: 0; transition: all 0.14s ease;
}
.icon-ghost { width: 28px; padding: 0; }
.icon-ghost:hover, .ghost-btn:hover, .icon-ghost.active { background: var(--bg-elevated); border-color: var(--border-subtle); color: var(--text-primary); }
.btn-primary-sm {
  height: 26px; padding: 0 10px; border-radius: var(--radius-xs); border: 1px solid var(--accent-primary);
  background: var(--accent-primary); color: #fff; font-size: 12px; font-weight: 500; cursor: pointer; white-space: nowrap;
}
.btn-primary-sm:hover { filter: brightness(1.08); }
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
.preset-dots { display: inline-flex; align-items: center; gap: 5px; padding: 4px 7px; border-radius: 99px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); margin: 0 2px; }
.preset-dot { width: 12px; height: 12px; border-radius: 50%; border: 2px solid transparent; padding: 0; cursor: pointer; transition: transform 0.12s ease; }
.preset-dot:hover { transform: scale(1.18); }
.preset-dot.active { border-color: var(--text-primary); box-shadow: 0 0 0 1px var(--bg-canvas); }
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
.save-pill { font-size: 11px; color: var(--accent-success); margin-right: 4px; white-space: nowrap; font-variant-numeric: tabular-nums; }
.badge { display: inline-flex; align-items: center; border-radius: 99px; padding: 2px 8px; font-size: 11px; font-weight: 500; white-space: nowrap; border: 1px solid transparent; }
.badge-ok { background: var(--accent-success-soft); color: var(--accent-success); border-color: color-mix(in srgb, var(--accent-success) 35%, transparent); }
.badge-warn { background: var(--accent-warning-soft); color: var(--accent-warning); border-color: color-mix(in srgb, var(--accent-warning) 35%, transparent); }
.badge-err { background: var(--accent-danger-soft); color: var(--accent-danger); border-color: color-mix(in srgb, var(--accent-danger) 35%, transparent); }
.badge-muted { background: var(--bg-elevated); color: var(--text-muted); border-color: var(--border-subtle); }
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
.fm-preview { margin-bottom: 10px; border: 1px solid var(--border-subtle); background: var(--bg-surface); border-radius: 8px; padding: 8px 12px; font-size: 12px; }
.fm-preview summary { cursor: pointer; color: var(--text-muted); font-weight: 500; user-select: none; }
.fm-grid { margin: 8px 0 0; display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 4px 14px; }
.fm-grid dt { color: var(--text-muted); font-family: monospace; }
.fm-grid dd { margin: 0; color: var(--text-primary); word-break: break-word; }

.body { display: grid; grid-template-columns: 256px minmax(0, 1fr) 364px; min-height: 0; position: relative; }
.body.qa-collapsed { grid-template-columns: 256px minmax(0, 1fr) 40px; }
.sidebar { background: var(--bg-chrome); border-right: 1px solid var(--border-subtle); display: flex; flex-direction: column; min-height: 0; overflow: hidden; }
.sidebar-scroll { flex: 1; min-height: 0; overflow-y: auto; padding: 12px 10px; display: flex; flex-direction: column; gap: 2px; }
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
.section-label { color: var(--text-muted); font-size: 11px; font-weight: 600; letter-spacing: 0.02em; margin: 12px 8px 5px; }
.view {
  position: relative; width: 100%; display: flex; align-items: center; gap: 8px;
  padding: 6px 10px; border-radius: var(--radius-sm); border: 0;
  background: transparent; color: var(--text-secondary); font-size: 12.5px;
  cursor: pointer; text-align: left; transition: background-color 0.12s ease, color 0.12s ease;
}
.view:hover { background: var(--bg-elevated); color: var(--text-primary); }
.view.active { background: var(--accent-soft); color: var(--accent-primary); font-weight: 600; }
.view.active::before {
  content: ''; position: absolute; left: 0; top: 6px; bottom: 6px; width: 3px;
  border-radius: 0 3px 3px 0; background: var(--accent-primary);
}
.view-icon { flex-shrink: 0; opacity: 0.85; }
.view.active .view-icon { opacity: 1; }
.view-label { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.tree-header { display: flex; align-items: center; justify-content: space-between; margin-top: 8px; padding-right: 2px; }
.tree-header .section-label { margin: 4px 8px; }
.tree-mini-actions { display: inline-flex; gap: 2px; }
.icon-mini { width: 22px; height: 22px; border: 0; border-radius: var(--radius-xs); background: transparent; color: var(--text-muted); display: inline-flex; align-items: center; justify-content: center; cursor: pointer; transition: background-color 0.12s ease, color 0.12s ease; }
.icon-mini:hover { background: var(--bg-elevated); color: var(--text-primary); }
.sidebar-foot { flex-shrink: 0; padding: 12px 14px; border-top: 1px solid var(--border-subtle); background: color-mix(in srgb, var(--bg-code) 72%, var(--bg-chrome)); display: grid; gap: 7px; font-size: 11px; color: var(--text-muted); font-variant-numeric: tabular-nums; }
.sf-row { display: flex; justify-content: space-between; align-items: center; gap: 6px; }
.sf-row strong { color: var(--text-secondary); font-weight: 600; }
.sf-link { color: var(--accent-primary); text-decoration: none; font-weight: 500; }
.sf-link:hover { text-decoration: underline; }
.sf-version { color: var(--text-secondary); font-weight: 500; }
.sf-storage { display: grid; gap: 5px; }
.sf-track { height: 5px; border-radius: 999px; background: var(--bg-elevated); border: 1px solid var(--border-subtle); overflow: hidden; }
.sf-fill { height: 100%; background: var(--accent-primary); transition: width 0.2s; border-radius: 999px; }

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
.doc-toc { position: sticky; top: 0; border-left: 1px solid var(--border-subtle); padding-left: 12px; display: grid; gap: 2px; font-size: 11.5px; }
.doc-toc-title { font-weight: 700; font-size: 10.5px; color: var(--text-muted); margin-bottom: 6px; text-transform: uppercase; letter-spacing: 0.04em; }
.doc-toc a { display: block; color: var(--text-muted); padding: 3px 0; text-decoration: none; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.doc-toc a:hover { color: var(--text-primary); }
.doc-toc a.active { color: var(--accent-primary); font-weight: 600; }
.doc-toc a.sub { padding-left: 10px; font-size: 11px; }

.qa { background: var(--bg-surface); border-left: 1px solid var(--border-subtle); display: flex; flex-direction: column; min-height: 0; overflow: hidden; }
.qa-toggle { border: 0; border-left: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-muted); cursor: pointer; display: flex; align-items: flex-start; justify-content: center; padding-top: 14px; }
.qa-toggle:hover { color: var(--accent-primary); background: var(--accent-soft); }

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
.action-error { color: var(--accent-danger); background: var(--accent-danger-soft); border: 1px solid color-mix(in srgb, var(--accent-danger) 40%, transparent); border-radius: 8px; padding: 8px 12px; margin: 0 0 12px; }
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
.mobile-more-menu .mm-logout, .user-menu .mm-logout { color: var(--accent-danger); }
.mobile-more-menu .mm-logout:hover, .user-menu .mm-logout:hover { background: var(--accent-danger-soft); color: var(--accent-danger); }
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
.mobile-menu, .mobile-qa-btn, .mobile-more-wrap, .sidebar-mobile-head, .mobile-backdrop { display: none; }

@media (max-width: 1240px) {
  .ws-doc-scroll { grid-template-columns: minmax(0, 1fr); }
  .doc-toc { display: none; }
  .preset-dots:not(.mm-dots), .user-name { display: none; }
  .body { grid-template-columns: 240px minmax(0, 1fr) 320px; }
}
@media (max-width: 960px) {
  .mobile-menu, .mobile-qa-btn { display: inline-flex; }
  .topbar { padding: 0 12px; gap: 8px; }
  .crumb { padding: 0 12px; gap: 8px; }
  .kbd { display: none; }
  .ai-menu-btn { padding: 0 7px; gap: 5px; }
  .ai-menu-label { display: none; }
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
</style>
