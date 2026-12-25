<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { useMagicKeys, whenever } from '@vueuse/core'
import { BookOpen, Bot, Download, FileCode2, FileQuestion, FolderTree, HelpCircle, History, Inbox, ListTree, Maximize2, Map, Menu, Moon, RefreshCw, Search, Settings, Share2, ShieldAlert, Sun, Table2, Terminal, Upload, X } from 'lucide-vue-next'
import { useAuthStore } from '../stores/auth'
import { useSpaceStore } from '../stores/space'
import { useThemeStore, type ThemePreset } from '../stores/theme'
import { api, ApiClientError } from '../lib/api'
import { extractToc, splitFrontmatter } from '../lib/markdown'
import DocTree, { type MovePayload, type TreeNode } from '../components/tree/DocTree.vue'
import DocEditor from '../components/editor/DocEditor.vue'
import CommandPalette, { type SearchHit } from '../components/command-palette/CommandPalette.vue'
import QAPanel from '../components/qa-drawer/QAPanel.vue'
import RoadmapPanel from '../components/roadmap/RoadmapPanel.vue'
import ImportModal from '../components/modals/ImportModal.vue'
import ShareModal from '../components/modals/ShareModal.vue'
import SecretScanModal, { type SecretScanResult } from '../components/modals/SecretScanModal.vue'
import InboxModal from '../components/modals/InboxModal.vue'
import TemplatesModal from '../components/modals/TemplatesModal.vue'
import RevisionsModal from '../components/modals/RevisionsModal.vue'
import DocCollabSection from '../components/doc-collab/DocCollabSection.vue'

type DocumentDetail = {
  id: string
  space_id: string
  title: string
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
const exportMenuOpen = ref(false)
const scanModalOpen = ref(false)
const scanModalResult = ref<SecretScanResult | null>(null)
const scanModalTitle = ref('')
const scanBypassAction = ref<(() => Promise<void>) | null>(null)
const pendingQuestion = ref('')
const mobileSidebarOpen = ref(false)
const keys = useMagicKeys()
whenever(() => Boolean(keys.Ctrl_K?.value || keys.Meta_K?.value), () => {
  paletteOpen.value = true
})
const inviteUrl = ref('')
const view = ref('tech_doc')
const nodes = ref<TreeNode[]>([])
const current = ref<DocumentDetail | null>(null)
const draft = ref('')
const saveState = ref<'已保存' | '保存中' | '未保存'>('已保存')
const actionError = ref('')
const activeHeadingId = ref('')
const modelList = ref<ModelSummary[]>([])
const mainRef = ref<HTMLElement | null>(null)
const editorRef = ref<InstanceType<typeof DocEditor> | null>(null)
const presets: ThemePreset[] = ['midnight', 'emerald', 'slate', 'paper']

const views = [
  { id: 'rfc', label: '技术方案 RFC / ADR', icon: BookOpen },
  { id: 'tech_doc', label: '工程手册 Tech Docs', icon: FolderTree },
  { id: 'faq', label: '排障 FAQ / Troubleshooting', icon: HelpCircle },
  { id: 'blog', label: '技术博客 Blog', icon: BookOpen },
  { id: 'roadmap', label: '学习路线图 Roadmap & 打卡', icon: Map },
]

const currentName = computed(() => spaces.current?.name ?? '未选择空间')
const hasActiveDoc = computed(() => view.value !== 'roadmap' && Boolean(current.value && !current.value.is_folder))
const showToc = computed(() => tocOpen.value && hasActiveDoc.value && toc.value.length > 0)
const shareTargetId = computed(() => (shareTarget.value === 'document' ? current.value?.id : spaces.currentId))
const shareTargetVisibility = computed(() =>
  shareTarget.value === 'document' ? current.value?.visibility : spaces.current?.visibility,
)
const toc = computed(() => extractToc(splitFrontmatter(draft.value).body))
const modelBadge = computed(() => {
  const hasChat = modelList.value.some((m) => m.model_type === 'chat')
  const hasEmbed = modelList.value.some((m) => m.model_type === 'embedding')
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
  await loadTree()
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
  pendingQuestion.value = q
}

async function onSavedNote(docId: string) {
  await loadTree()
  await openDoc(docId)
}

function openShare(target: 'space' | 'document') {
  shareTarget.value = target
  shareOpen.value = true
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
  if (exportMenuOpen.value && target && !target.closest('.export-wrap')) {
    exportMenuOpen.value = false
  }
}
onMounted(() => window.addEventListener('click', onDocClick))
onUnmounted(() => {
  window.removeEventListener('keydown', onKey)
  window.removeEventListener('click', onDocClick)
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
    if (view.value === 'roadmap') view.value = 'tech_doc'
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
  const title = window.prompt('新标题')
  if (!title) return
  actionError.value = ''
  try {
    await api(`/api/v1/documents/${id}`, { method: 'PATCH', body: JSON.stringify({ title }) })
    await loadTree()
    if (current.value?.id === id) current.value.title = title
  } catch (err) {
    reportError(err, '重命名失败')
  }
}

async function removeNode(id: string) {
  if (!window.confirm('确认删除该节点及其子节点？')) return
  actionError.value = ''
  try {
    await api(`/api/v1/documents/${id}`, { method: 'DELETE' })
    if (current.value?.id === id) {
      current.value = null
      draft.value = ''
    }
    await loadTree()
  } catch (err) {
    reportError(err, '删除失败')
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
  if (!current.value) return
  actionError.value = ''
  saveState.value = '保存中'
  try {
    const parsed = splitFrontmatter(draft.value)
    const tags = Array.isArray(parsed.frontmatter.tags)
      ? parsed.frontmatter.tags.map(String).filter(Boolean)
      : current.value.tags
    const doc = await api<DocumentDetail>(`/api/v1/documents/${current.value.id}`, {
      method: 'PATCH',
      body: JSON.stringify({
        content_md: draft.value,
        title: current.value.title.trim() || '未命名文档',
        frontmatter: parsed.frontmatter,
        tags,
      }),
    })
    current.value = doc
    saveState.value = '已保存'
    await loadTree()
  } catch (err) {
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
  const raw = window.prompt('输入复审周期天数（0 表示关闭）', String(current.value.review_cycle_days ?? 90))
  if (raw === null) return
  const days = Number(raw)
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
  if (!current.value || !window.confirm('确认将此文档标记为已废弃（Deprecated）？')) return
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

async function createInvite() {
  actionError.value = ''
  try {
    const data = await api<{ invite_url: string }>('/api/v1/auth/invites', {
      method: 'POST',
      body: JSON.stringify({ role: 'member', expires_in: '168h' }),
    })
    inviteUrl.value = `${window.location.origin}${data.invite_url}`
  } catch (err) {
    reportError(err, '生成邀请链接失败')
  }
}
</script>

<template>
  <div class="shell" @paste="onPaste">
    <header class="topbar">
      <button type="button" class="icon mobile-menu" title="切换目录" @click="mobileSidebarOpen = !mobileSidebarOpen">
        <X v-if="mobileSidebarOpen" :size="16" />
        <Menu v-else :size="16" />
      </button>
      <strong class="logo">SynapWiki</strong>
      <button type="button" class="search" @click="paletteOpen = true">
        <Search :size="16" />
        <span class="search-placeholder">全局搜索与混合检索 (Ctrl + K)</span>
      </button>
      <div class="top-actions">
        <button type="button" class="icon" title="闪念收集箱" @click="inboxOpen = true">
          <Inbox :size="16" />
        </button>
        <RouterLink to="/app/snippets" class="icon" title="命令与代码片段库">
          <Terminal :size="16" />
        </RouterLink>
        <RouterLink to="/app/database" class="icon" title="Frontmatter 数据库与看板视图">
          <Table2 :size="16" />
        </RouterLink>
        <RouterLink to="/app/requests" class="icon" title="求补档与知识洞察">
          <FileQuestion :size="16" />
        </RouterLink>
        <RouterLink to="/app/settings" class="badge badge-link" :class="modelBadge.cls">{{ modelBadge.label }}</RouterLink>
        <RouterLink to="/app/settings" class="icon" title="系统设置与模型管理">
          <Settings :size="16" />
        </RouterLink>
        <button type="button" class="icon" title="切换亮/暗模式" @click="toggleMode">
          <Sun v-if="theme.resolvedMode === 'dark'" :size="16" />
          <Moon v-else :size="16" />
        </button>
        <div class="preset-group">
          <button
            v-for="preset in presets"
            :key="preset"
            type="button"
            :class="{ active: theme.preset === preset }"
            @click="changePreset(preset)"
          >
            {{ preset }}
          </button>
        </div>
        <span class="user-name">{{ auth.user?.display_name }}</span>
        <button type="button" class="ghost" @click="logout">退出</button>
      </div>
    </header>

    <div class="crumb">
      <span>{{ currentName }}</span>
      <span>›</span>
      <span>{{ view === 'roadmap' ? '学习路线图' : current?.title || '工作台' }}</span>
      <span class="spacer" />
      <span v-if="hasActiveDoc" class="muted">{{ saveState }}</span>
      <button v-if="spaces.currentId" type="button" class="ghost" @click="templatesOpen = true">
        <FileCode2 :size="14" />
        模板
      </button>
      <button v-if="hasActiveDoc" type="button" class="ghost" @click="revisionsOpen = true">
        <History :size="14" />
        版本
      </button>
      <button v-if="spaces.currentId" type="button" class="ghost" @click="importOpen = true">
        <Upload :size="14" />
        导入
      </button>
      <div v-if="spaces.currentId" class="export-wrap">
        <button type="button" class="ghost" @click.stop="exportMenuOpen = !exportMenuOpen">
          <Download :size="14" />
          导出
        </button>
        <div v-if="exportMenuOpen" class="export-menu">
          <template v-if="hasActiveDoc">
            <button type="button" @click="exportDoc('md')">Markdown (.md)</button>
            <button type="button" @click="exportDoc('md', true)">Markdown + 资源包 (.zip)</button>
            <button type="button" @click="exportDoc('docx')">Word 文档 (.docx)</button>
            <button type="button" @click="exportDoc('html')">HTML 页面 (.html)</button>
            <button type="button" @click="exportDoc('pdf')">PDF (.pdf / Typst)</button>
            <button type="button" @click="printDoc">浏览器打印 / 另存 PDF</button>
            <div class="export-divider" />
          </template>
          <button type="button" @click="exportSpace">导出整个空间 (.zip)</button>
        </div>
      </div>
      <button v-if="hasActiveDoc" type="button" class="ghost" @click="openShare('document')">
        <Share2 :size="14" />
        分享
      </button>
      <button v-else-if="spaces.currentId" type="button" class="ghost" @click="openShare('space')">
        <Share2 :size="14" />
        公开/分享
      </button>
      <button v-if="hasActiveDoc" type="button" class="ghost" @click="tocOpen = !tocOpen">
        <ListTree :size="14" />
        大纲
      </button>
      <button v-if="hasActiveDoc" type="button" class="ghost" @click="saveDraft">保存</button>
      <button v-if="hasActiveDoc" type="button" class="ghost" @click="publishDoc()">发布</button>
      <button v-if="auth.isAdmin" type="button" class="ghost" @click="createInvite">生成邀请链接</button>
      <span v-if="inviteUrl" class="invite">{{ inviteUrl }}</span>
    </div>

    <div class="body" :class="{ 'qa-collapsed': !qaOpen, 'toc-visible': showToc }">
      <aside class="sidebar" :class="{ 'mobile-open': mobileSidebarOpen }">
        <p class="section-label">空间</p>
        <button
          v-for="item in spaces.personal"
          :key="item.id"
          type="button"
          class="space"
          :class="{ active: item.id === spaces.currentId }"
          @click="spaces.select(item.id)"
        >
          {{ item.name }} · 个人
        </button>
        <button
          v-for="item in spaces.team"
          :key="item.id"
          type="button"
          class="space"
          :class="{ active: item.id === spaces.currentId }"
          @click="spaces.select(item.id)"
        >
          {{ item.name }} · 团队
        </button>
        <p class="section-label">知识视图</p>
        <button
          v-for="item in views"
          :key="item.id"
          type="button"
          class="view"
          :class="{ active: view === item.id }"
          @click="view = item.id"
        >
          <component :is="item.icon" :size="14" />
          {{ item.label }}
        </button>
        <div class="tree-actions">
          <button type="button" class="ghost" @click="createNode({ is_folder: true })">新建文件夹</button>
          <button type="button" class="ghost" @click="createNode({ is_folder: false })">新建文档</button>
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
        <div class="sidebar-foot">
          <div class="sf-row"><span>当前视图文档</span><strong>{{ spaceDocCount }} 篇</strong></div>
          <div v-if="auth.isAdmin" class="sf-row">
            <span>最近备份</span>
            <RouterLink class="sf-link" to="/app/settings">
              {{ latestBackup ? `${latestBackup.status === 'ready' ? '正常' : latestBackup.status} · ${new Date(latestBackup.created_at).toLocaleDateString()}` : '暂无' }}
            </RouterLink>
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
        <template v-else-if="current && !current.is_folder">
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
            <span class="muted">Owner {{ current.owner_id.slice(0, 8) }}</span>
            <span class="muted">{{ current.visibility || '继承空间' }}</span>
            <span v-for="tag in current.tags || []" :key="tag" class="tag">#{{ tag }}</span>
          </div>
          <div v-if="current.stale || current.status === 'deprecated'" class="freshness-banner">
            <span v-if="current.status === 'deprecated'">此文档已标记为废弃（Deprecated），AI 问答引用时会自动告警。</span>
            <span v-else>此文档已超过复审周期（应复审 {{ current.next_review_at ? new Date(current.next_review_at).toLocaleDateString() : '' }}），请核验内容。</span>
            <button type="button" class="meta-btn" @click="verifyFreshness">验证仍有效</button>
          </div>
          <p v-if="current.index_error" class="index-error">索引提示：{{ current.index_error }}</p>
          <DocEditor ref="editorRef" v-model="draft" :doc-id="current.id" :space-id="current.space_id" @wikilink="openWikiLink" />
          <DocCollabSection :doc-id="current.id" @open-doc="openDoc" />
        </template>
        <div v-else class="empty-workspace">
          <h2>选择或新建一篇文档</h2>
          <p class="muted">支持块级 Tiptap、源码分屏对照、Shiki 高亮/Diff/代码 Tab、Mermaid 图表与 LaTeX 公式。</p>
        </div>
      </main>

      <aside v-if="showToc" class="toc-panel">
        <strong class="section-label">大纲 (TOC)</strong>
        <a
          v-for="item in toc"
          :key="item.id"
          :href="`#${item.id}`"
          :class="{ active: activeHeadingId === item.id }"
          :style="{ paddingLeft: `${8 + (item.level - 1) * 12}px` }"
          @click.prevent="jumpToHeading(item.id)"
        >
          {{ item.text }}
        </a>
      </aside>

      <aside v-if="qaOpen" class="qa">
        <div class="qa-head">
          <Bot :size="16" />
          <strong>AI 问答</strong>
          <RouterLink to="/app/qa" class="qa-expand" title="打开独立问答页">
            <Maximize2 :size="14" />
          </RouterLink>
          <button type="button" class="ghost" @click="qaOpen = false">收起</button>
        </div>
        <QAPanel
          compact
          :current-space-id="spaces.currentId"
          :current-doc-id="current && !current.is_folder ? current.id : undefined"
          :initial-question="pendingQuestion"
          @open-doc="openDoc"
          @saved-note="onSavedNote"
          @consumed-question="pendingQuestion = ''"
        />
      </aside>
      <button v-else type="button" class="qa-toggle" @click="qaOpen = true">AI</button>
    </div>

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
      :current-visibility="shareTargetVisibility"
      @close="shareOpen = false"
      @updated-visibility="onVisibilityUpdated"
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
.shell { height: 100vh; display: grid; grid-template-rows: 56px 40px minmax(0, 1fr); background: var(--bg-canvas); color: var(--text-primary); }
.topbar, .crumb { display: flex; align-items: center; gap: 10px; padding: 0 16px; border-bottom: 1px solid var(--border-subtle); background: var(--bg-surface); min-width: 0; }
.logo { min-width: 104px; flex-shrink: 0; }
.search { flex: 1; max-width: 460px; display: flex; align-items: center; gap: 8px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); border-radius: 999px; padding: 6px 12px; min-width: 0; color: var(--text-muted); cursor: pointer; text-align: left; }
.search-placeholder { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 13px; }
.top-actions { margin-left: auto; display: flex; align-items: center; gap: 8px; }
.preset-group { display: flex; gap: 4px; }
.tree-actions, .meta { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.meta { margin-bottom: 12px; }
.badge { background: color-mix(in srgb, var(--accent-success) 20%, transparent); color: var(--accent-success); border-radius: 999px; padding: 3px 10px; font-size: 12px; white-space: nowrap; }
.badge-link { text-decoration: none; }
.badge-ok { background: color-mix(in srgb, var(--accent-success) 20%, transparent); color: var(--accent-success); }
.badge-warn { background: color-mix(in srgb, var(--accent-warning) 20%, transparent); color: var(--accent-warning); }
.badge-err { background: color-mix(in srgb, #f87171 20%, transparent); color: #f87171; }
.badge-muted { background: var(--bg-elevated); color: var(--text-muted); }
.meta-btn { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 999px; padding: 2px 8px; font-size: 12px; cursor: pointer; display: inline-flex; align-items: center; gap: 4px; }
.index-error { margin: 0 0 10px; font-size: 12px; color: var(--accent-warning); background: color-mix(in srgb, var(--accent-warning) 10%, transparent); border-radius: 6px; padding: 6px 10px; }
.freshness-banner { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; margin: 0 0 10px; font-size: 12px; color: var(--accent-warning); background: color-mix(in srgb, var(--accent-warning) 12%, transparent); border: 1px solid color-mix(in srgb, var(--accent-warning) 40%, transparent); border-radius: 8px; padding: 6px 12px; }
.tag { background: var(--bg-elevated); color: var(--accent-primary); border-radius: 6px; padding: 2px 8px; font-size: 12px; }
.body { display: grid; grid-template-columns: 272px minmax(0, 1fr) 300px; min-height: 0; position: relative; }
.body.toc-visible { grid-template-columns: 272px minmax(0, 1fr) 200px 300px; }
.body.qa-collapsed { grid-template-columns: 272px minmax(0, 1fr) 48px; }
.body.toc-visible.qa-collapsed { grid-template-columns: 272px minmax(0, 1fr) 200px 48px; }
.sidebar, .qa, .main, .toc-panel { padding: 16px; overflow: auto; min-width: 0; }
.sidebar, .qa, .toc-panel { background: var(--bg-surface); }
.sidebar { border-right: 1px solid var(--border-subtle); display: grid; align-content: start; gap: 6px; }
.toc-panel { border-left: 1px solid var(--border-subtle); display: grid; align-content: start; gap: 4px; }
.toc-panel a { color: var(--text-muted); text-decoration: none; font-size: 13px; padding: 4px 8px; border-radius: 6px; border-left: 2px solid transparent; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.toc-panel a.active { color: var(--text-primary); border-left-color: var(--accent-primary); background: color-mix(in srgb, var(--accent-primary) 12%, transparent); }
.qa { border-left: 1px solid var(--border-subtle); display: grid; grid-template-rows: auto minmax(0, 1fr); overflow: hidden; }
.qa-expand { margin-left: auto; color: var(--text-muted); display: inline-flex; align-items: center; }
.qa-head button { margin-left: 0; }
.section-label { color: var(--text-muted); font-size: 11px; letter-spacing: 0.06em; text-transform: uppercase; margin: 8px 0 2px; }
.space, .view, .ghost, .icon, .preset-group button, .qa-toggle {
  border: 1px solid var(--border-subtle);
  background: var(--bg-canvas);
  color: var(--text-primary);
  border-radius: 8px;
  padding: 6px 10px;
  cursor: pointer;
  text-align: left;
  font-size: 13px;
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.preset-group button { padding: 4px 8px; font-size: 12px; }
.space.active, .view.active, .preset-group button.active { border-color: var(--accent-primary); }
.doc-title-input {
  width: 100%;
  border: 0;
  background: transparent;
  color: var(--text-primary);
  font-size: 26px;
  font-weight: 700;
  padding: 0 0 8px;
  outline: none;
}
.muted { color: var(--text-muted); font-size: 13px; }
.empty-workspace { max-width: 560px; margin: 60px auto; text-align: center; }
.action-error { color: #f87171; background: color-mix(in srgb, #f87171 12%, transparent); border: 1px solid #f87171; border-radius: 8px; padding: 8px 12px; margin: 0 0 12px; }
.qa-head { display: flex; align-items: center; gap: 8px; margin-bottom: 12px; }
.qa-head button { margin-left: auto; }
.invite { font-size: 12px; color: var(--accent-primary); }
.export-wrap { position: relative; }
.export-menu {
  position: absolute;
  top: calc(100% + 4px);
  right: 0;
  min-width: 200px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: 10px;
  padding: 6px;
  display: grid;
  gap: 2px;
  z-index: 60;
  box-shadow: 0 12px 28px rgba(0, 0, 0, 0.35);
}
.export-menu button {
  border: 0;
  background: transparent;
  color: var(--text-primary);
  text-align: left;
  padding: 7px 10px;
  border-radius: 6px;
  font-size: 13px;
  cursor: pointer;
}
.export-menu button:hover { background: var(--bg-elevated); }
.export-divider { height: 1px; background: var(--border-subtle); margin: 4px 0; }
.spacer { flex: 1; }
.mobile-menu { display: none; }
.qa-toggle { border-radius: 0; border-right: 0; border-top: 0; border-bottom: 0; justify-content: center; writing-mode: vertical-rl; }

@media (max-width: 1180px) {
  .body.toc-visible { grid-template-columns: 248px minmax(0, 1fr) 260px; }
  .body.toc-visible.qa-collapsed { grid-template-columns: 248px minmax(0, 1fr) 48px; }
  .toc-panel { display: none; }
  .preset-group, .user-name { display: none; }
}
@media (max-width: 960px) {
  .mobile-menu { display: inline-flex; }
  .body, .body.qa-collapsed, .body.toc-visible, .body.toc-visible.qa-collapsed { grid-template-columns: minmax(0, 1fr); }
  .sidebar { display: none; position: fixed; top: 96px; left: 0; bottom: 0; width: min(290px, 85vw); z-index: 50; box-shadow: 8px 0 28px rgba(0, 0, 0, 0.4); }
  .sidebar.mobile-open { display: grid; }
  .qa, .qa-toggle, .toc-panel { display: none; }
}
.sidebar-foot { margin-top: auto; padding-top: 10px; border-top: 1px solid var(--border-subtle); display: grid; gap: 6px; font-size: 11px; color: var(--text-muted); }
.sf-row { display: flex; justify-content: space-between; align-items: center; gap: 6px; }
.sf-row strong { color: var(--text-primary); font-weight: 600; }
.sf-link { color: var(--accent-primary); text-decoration: none; }
</style>
