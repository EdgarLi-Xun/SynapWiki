<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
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
import { marked } from 'marked'
import { api, ApiClientError } from '../../lib/api'
import { sanitizeHtml } from '../../lib/sanitize'
import { postSSE } from '../../lib/sse'
import { useSpaceStore } from '../../stores/space'
import SecretScanModal, { type SecretScanResult } from '../modals/SecretScanModal.vue'
import { confirmDialog, useEscapeLayer } from '../ui/dialog'

export type NoteSyncItem = {
  id: string
  note_id: string
  target_kind: 'document' | 'inbox'
  document_id?: string
  inbox_item_id?: string
  target_space_id?: string
  target_space_name?: string
  target_doc_type?: 'rfc' | 'tech_doc' | 'faq' | 'blog'
  target_parent_id?: string | null
  target_title: string
  target_status?: string
  target_deleted: boolean
  auto_sync: boolean
  last_synced_hash: string
  last_synced_at: string
  sync_state: 'synced' | 'out_of_date' | 'conflict' | 'target_deleted'
}

export type RoadmapNoteItem = {
  id: string
  roadmap_id: string
  node_id: string | null
  node_title?: string | null
  author_id: string
  author_name?: string
  can_edit: boolean
  title: string
  content_md: string
  tags: string[]
  visibility: 'private' | 'roadmap'
  content_hash: string
  syncs: NoteSyncItem[]
  created_at: string
  updated_at: string
}

type AutoSyncResult = {
  sync_id: string
  target_kind: string
  target_title: string
  ok: boolean
  status: string
  error?: string
}

type NoteNodeOption = {
  id: string
  title: string
  stageTitle?: string
}

type SpaceTreeItem = {
  id: string
  title: string
  doc_type: string
  is_folder: boolean
  parent_id: string | null
}

type DocTypeKey = 'blog' | 'rfc' | 'tech_doc' | 'faq'
type ScopeFilter = 'all' | 'node' | 'global'
type SyncMode = 'create_doc' | 'link_doc' | 'inbox'
type EditViewMode = 'edit' | 'split' | 'preview'
type AssistAction = 'polish' | 'to_blog' | 'to_runbook' | 'to_faq' | 'summarize'

const props = defineProps<{
  open: boolean
  roadmapId: string
  roadmapTitle: string
  spaceId: string
  nodes: NoteNodeOption[]
  initialNodeId?: string | null
  initialNoteId?: string | null
}>()

const emit = defineEmits<{
  close: []
  changed: []
  openDoc: [docId: string]
}>()

const spaces = useSpaceStore()

const notes = ref<RoadmapNoteItem[]>([])
const loading = ref(false)
const saving = ref(false)
const syncing = ref(false)
const error = ref('')
const notice = ref('')
const scopeFilter = ref<ScopeFilter>('all')
const searchQuery = ref('')
const selectedId = ref<string | null>(null)
const editMode = ref<EditViewMode>('split')

// 草稿字段
const draftTitle = ref('')
const draftContent = ref('')
const draftTags = ref('')
const draftNodeId = ref('')
const draftVisibility = ref<'private' | 'roadmap'>('private')
const dirty = ref(false)
let hydrating = false

// 同步目标表单
const syncFormOpen = ref(false)
const syncMode = ref<SyncMode>('create_doc')
const syncTargetType = ref<DocTypeKey>('blog')
const syncTargetSpaceId = ref('')
const syncTargetParentId = ref('')
const syncTargetTitle = ref('')
const syncPublish = ref(false)
const syncAutoSync = ref(true)
const syncExistingDocId = ref('')
const syncLinkOnly = ref(true)
const targetTree = ref<SpaceTreeItem[]>([])
const treeLoading = ref(false)

// AI 辅助整理
const aiBusy = ref(false)
const aiAction = ref<AssistAction | ''>('')
const aiPreview = ref('')
const aiError = ref('')
let aiAbort: AbortController | null = null

// Secret Scanning 阻断弹窗
const scanOpen = ref(false)
const scanResult = ref<SecretScanResult | null>(null)
const scanTitle = ref('')
let pendingBypassAction: (() => Promise<void>) | null = null

const docTypeMeta: Record<DocTypeKey, { label: string; short: string; icon: typeof Newspaper }> = {
  blog: { label: '技术博客 Blog', short: '博客', icon: Newspaper },
  rfc: { label: '技术方案 RFC / ADR', short: '方案', icon: FileCode2 },
  tech_doc: { label: '工程手册 Tech Docs', short: '手册', icon: FolderTree },
  faq: { label: '排障 FAQ', short: 'FAQ', icon: HelpCircle },
}

const syncStateLabel: Record<NoteSyncItem['sync_state'], string> = {
  synced: '已同步',
  out_of_date: '待同步',
  conflict: '目标有冲突',
  target_deleted: '目标已删除',
}

const aiActions: { key: AssistAction; label: string }[] = [
  { key: 'polish', label: '润色笔记' },
  { key: 'to_blog', label: '转博客稿' },
  { key: 'to_runbook', label: '转方案/手册' },
  { key: 'to_faq', label: '转排障 FAQ' },
  { key: 'summarize', label: '提炼摘要' },
]

useEscapeLayer(() => props.open && !scanOpen.value, () => {
  void handleClose()
}, 110)

const allSpaces = computed(() => [...spaces.personal, ...spaces.team].filter((s) => s.can_write !== false))
const writablePersonalSpaces = computed(() => spaces.personal.filter((s) => s.can_write !== false))
const writableTeamSpaces = computed(() => spaces.writableTeams)
const isCurrentPersonalRoadmap = computed(() => spaces.isPersonalSpace(props.spaceId))

const availableFolders = computed(() => targetTree.value.filter((item) => item.is_folder))
const availableDocs = computed(() => targetTree.value.filter((item) => !item.is_folder))

const activeNote = computed(() => notes.value.find((n) => n.id === selectedId.value) ?? null)

const filteredNotes = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  return notes.value.filter((n) => {
    if (scopeFilter.value === 'node' && props.initialNodeId && n.node_id !== props.initialNodeId) {
      return false
    }
    if (scopeFilter.value === 'global' && n.node_id !== null) {
      return false
    }
    if (!q) return true
    return (
      n.title.toLowerCase().includes(q) ||
      n.content_md.toLowerCase().includes(q) ||
      n.tags.some((t) => t.toLowerCase().includes(q)) ||
      (n.node_title || '').toLowerCase().includes(q)
    )
  })
})

const renderedPreview = computed(() => {
  const src = draftContent.value.trim()
  if (!src) return ''
  const parsed = marked.parse(src, { async: false, breaks: true, gfm: true })
  return sanitizeHtml(typeof parsed === 'string' ? parsed : '')
})

const renderedAiPreview = computed(() => {
  const src = aiPreview.value.trim()
  if (!src) return ''
  const parsed = marked.parse(src, { async: false, breaks: true, gfm: true })
  return sanitizeHtml(typeof parsed === 'string' ? parsed : '')
})

const initialNodeTitle = computed(() => {
  if (!props.initialNodeId) return ''
  return props.nodes.find((n) => n.id === props.initialNodeId)?.title ?? '当前节点'
})

function hydrateDraft(note: RoadmapNoteItem | null) {
  hydrating = true
  if (!note) {
    draftTitle.value = ''
    draftContent.value = ''
    draftTags.value = ''
    draftNodeId.value = ''
    draftVisibility.value = 'private'
  } else {
    draftTitle.value = note.title
    draftContent.value = note.content_md
    draftTags.value = (note.tags || []).join(' ')
    draftNodeId.value = note.node_id || ''
    draftVisibility.value = note.visibility
  }
  dirty.value = false
  hydrating = false
}

watch([draftTitle, draftContent, draftTags, draftNodeId, draftVisibility], () => {
  if (!hydrating && activeNote.value?.can_edit) {
    dirty.value = true
  }
})

watch(
  () => props.open,
  async (isOpen) => {
    if (!isOpen) {
      stopAI()
      return
    }
    error.value = ''
    notice.value = ''
    aiPreview.value = ''
    aiError.value = ''
    syncFormOpen.value = false
    scopeFilter.value = props.initialNodeId ? 'node' : 'all'
    syncTargetSpaceId.value = props.spaceId
    await Promise.all([loadNotes(props.initialNoteId || null), loadTargetTree(props.spaceId)])
    if (!allSpaces.value.length) {
      void spaces.load().catch(() => {})
    }
  },
)

watch(syncTargetSpaceId, (sid) => {
  syncTargetParentId.value = ''
  syncExistingDocId.value = ''
  if (sid && props.open) {
    void loadTargetTree(sid)
  }
})

onBeforeUnmount(() => {
  stopAI()
})

function parseTagsInput(raw: string): string[] {
  return raw
    .split(/[,，\s]+/)
    .map((item) => item.replace(/^#/, '').trim())
    .filter(Boolean)
}

function formatTime(iso: string): string {
  const dt = new Date(iso)
  if (Number.isNaN(dt.getTime())) return iso
  const m = String(dt.getMonth() + 1).padStart(2, '0')
  const d = String(dt.getDate()).padStart(2, '0')
  const hh = String(dt.getHours()).padStart(2, '0')
  const mm = String(dt.getMinutes()).padStart(2, '0')
  return `${m}/${d} ${hh}:${mm}`
}

function syncKindLabel(sync: NoteSyncItem): string {
  if (sync.target_kind === 'inbox') return '闪念'
  if (sync.target_doc_type && docTypeMeta[sync.target_doc_type]) {
    return docTypeMeta[sync.target_doc_type].short
  }
  return '文档'
}

function replaceNote(updated: RoadmapNoteItem) {
  const idx = notes.value.findIndex((n) => n.id === updated.id)
  if (idx >= 0) {
    notes.value.splice(idx, 1, updated)
  } else {
    notes.value.unshift(updated)
  }
  if (selectedId.value === updated.id) {
    hydrateDraft(updated)
  }
}

async function loadNotes(preferId?: string | null) {
  if (!props.roadmapId) return
  loading.value = true
  error.value = ''
  try {
    const list = await api<RoadmapNoteItem[]>(`/api/v1/roadmaps/${props.roadmapId}/notes`)
    notes.value = list
    let target: RoadmapNoteItem | undefined
    if (preferId) {
      target = list.find((n) => n.id === preferId)
    }
    if (!target && selectedId.value) {
      target = list.find((n) => n.id === selectedId.value)
    }
    if (!target) {
      const pool = filteredNotes.value
      target = pool[0] ?? list[0]
    }
    selectedId.value = target?.id ?? null
    hydrateDraft(target ?? null)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '加载路线图笔记失败'
  } finally {
    loading.value = false
  }
}

async function loadTargetTree(spaceId: string) {
  if (!spaceId) {
    targetTree.value = []
    return
  }
  treeLoading.value = true
  try {
    targetTree.value = await api<SpaceTreeItem[]>(`/api/v1/spaces/${spaceId}/tree`)
  } catch {
    targetTree.value = []
  } finally {
    treeLoading.value = false
  }
}

async function selectNote(note: RoadmapNoteItem) {
  if (note.id === selectedId.value) return
  if (dirty.value && activeNote.value?.can_edit) {
    const ok = await confirmDialog({
      title: '切换笔记',
      message: '当前笔记有未保存的修改，是否放弃并切换？',
      confirmText: '放弃并切换',
      tone: 'warning',
    })
    if (!ok) return
  }
  stopAI()
  aiPreview.value = ''
  aiError.value = ''
  error.value = ''
  notice.value = ''
  selectedId.value = note.id
  hydrateDraft(note)
}

async function createNote() {
  if (!props.roadmapId) return
  if (dirty.value && activeNote.value?.can_edit) {
    const saved = await saveNote(true)
    if (!saved) return
  }
  error.value = ''
  notice.value = ''
  const useNodeId = scopeFilter.value === 'node' ? props.initialNodeId || null : null
  const nodeLabel = useNodeId ? props.nodes.find((n) => n.id === useNodeId)?.title : ''
  const defaultTitle = nodeLabel ? `${nodeLabel} · 学习笔记` : `${props.roadmapTitle} · 学习笔记`
  try {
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
    notes.value.unshift(created)
    selectedId.value = created.id
    hydrateDraft(created)
    editMode.value = 'split'
    emit('changed')
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '创建笔记失败'
  }
}

async function saveNote(skipAutoSync = false): Promise<boolean> {
  const cur = activeNote.value
  if (!cur || !cur.can_edit) return false
  const title = draftTitle.value.trim()
  if (!title) {
    error.value = '笔记标题不能为空'
    return false
  }
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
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
    replaceNote(res.note)
    emit('changed')
    if (!skipAutoSync && res.auto_sync_results?.length) {
      const okCount = res.auto_sync_results.filter((r) => r.ok).length
      const fails = res.auto_sync_results.filter((r) => !r.ok)
      if (fails.length) {
        notice.value = `已保存（自动同步成功 ${okCount} 项，${fails.length} 项待处理：${fails.map((f) => f.error || f.status).join('；')}）`
      } else {
        notice.value = `已保存，并自动同步 ${okCount} 个目标`
      }
    } else if (!skipAutoSync) {
      notice.value = '笔记已保存'
    }
    return true
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '保存笔记失败'
    return false
  } finally {
    saving.value = false
  }
}

async function deleteNote(note: RoadmapNoteItem) {
  if (!note.can_edit) return
  const ok = await confirmDialog({
    title: '删除路线图笔记',
    message: `确认删除笔记「${note.title}」？`,
    detail: '已同步到博客、技术方案、工程手册、FAQ 或闪念的内容将被保留，仅移除本路线图笔记与同步关系。',
    confirmText: '确认删除',
    tone: 'danger',
  })
  if (!ok) return
  error.value = ''
  notice.value = ''
  try {
    await api(`/api/v1/roadmaps/${props.roadmapId}/notes/${note.id}`, { method: 'DELETE' })
    notes.value = notes.value.filter((n) => n.id !== note.id)
    if (selectedId.value === note.id) {
      const next = filteredNotes.value[0] ?? notes.value[0] ?? null
      selectedId.value = next?.id ?? null
      hydrateDraft(next)
    }
    emit('changed')
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '删除笔记失败'
  }
}

async function runSyncRequest(
  payload: Record<string, unknown>,
  onSuccess: (note: RoadmapNoteItem, sync: NoteSyncItem) => void,
) {
  const cur = activeNote.value
  if (!cur || !cur.can_edit) return
  if (dirty.value) {
    const saved = await saveNote(true)
    if (!saved) return
  }
  syncing.value = true
  error.value = ''
  notice.value = ''
  try {
    const res = await api<{ sync: NoteSyncItem; note: RoadmapNoteItem }>(
      `/api/v1/roadmaps/${props.roadmapId}/notes/${cur.id}/sync`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
      },
    )
    replaceNote(res.note)
    emit('changed')
    onSuccess(res.note, res.sync)
  } catch (err) {
    if (err instanceof ApiClientError && err.code === 'SYNC_CONFLICT') {
      const overwrite = await confirmDialog({
        title: '检测到目标内容冲突',
        message: '目标文档或闪念自上次同步后已被独立修改。',
        detail: '继续覆盖推送将用当前笔记替换目标正文，确认覆盖吗？',
        confirmText: '确认覆盖同步',
        tone: 'warning',
      })
      if (overwrite) {
        await runSyncRequest({ ...payload, force_overwrite: true }, onSuccess)
      }
      return
    }
    if (err instanceof ApiClientError && err.code === 'SECRET_DETECTED' && err.details) {
      scanTitle.value = '同步 / 发布前检测到敏感凭证'
      scanResult.value = err.details as SecretScanResult
      pendingBypassAction = async () => {
        await runSyncRequest({ ...payload, bypass_secret_scan: true }, onSuccess)
      }
      scanOpen.value = true
      return
    }
    error.value = err instanceof ApiClientError ? err.message : '同步失败'
  } finally {
    syncing.value = false
  }
}

async function submitAddSync() {
  if (syncMode.value === 'inbox') {
    await runSyncRequest(
      {
        target_kind: 'inbox',
        auto_sync: syncAutoSync.value,
      },
      () => {
        syncFormOpen.value = false
        notice.value = '已同步到个人闪念收集箱'
      },
    )
    return
  }
  if (syncMode.value === 'link_doc') {
    if (!syncExistingDocId.value) {
      error.value = '请先选择要关联的目标文档'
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
        syncFormOpen.value = false
        syncExistingDocId.value = ''
        notice.value = syncLinkOnly.value ? `已关联文档「${sync.target_title}」` : `已覆盖同步至「${sync.target_title}」`
      },
    )
    return
  }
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
      syncFormOpen.value = false
      syncTargetTitle.value = ''
      notice.value = `已同步至${syncKindLabel(sync)}「${sync.target_title}」`
      void loadTargetTree(syncTargetSpaceId.value || props.spaceId)
    },
  )
}

async function pushExistingSync(sync: NoteSyncItem) {
  await runSyncRequest(
    {
      sync_id: sync.id,
      target_kind: sync.target_kind,
      auto_sync: sync.auto_sync,
    },
    (_, updatedSync) => {
      notice.value = `已推送更新至「${updatedSync.target_title}」`
    },
  )
}

async function toggleAutoSync(sync: NoteSyncItem) {
  const cur = activeNote.value
  if (!cur || !cur.can_edit) return
  error.value = ''
  try {
    const updated = await api<RoadmapNoteItem>(
      `/api/v1/roadmaps/${props.roadmapId}/notes/${cur.id}/syncs/${sync.id}`,
      {
        method: 'PATCH',
        body: JSON.stringify({ auto_sync: !sync.auto_sync }),
      },
    )
    replaceNote(updated)
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '更新自动同步开关失败'
  }
}

async function removeSync(sync: NoteSyncItem) {
  const cur = activeNote.value
  if (!cur || !cur.can_edit) return
  const ok = await confirmDialog({
    title: '解除同步关联',
    message: `确认解除与「${sync.target_title}」的同步关系？`,
    detail: '目标文档或闪念本身将被保留，不会被删除。',
    confirmText: '解除关联',
    tone: 'warning',
  })
  if (!ok) return
  error.value = ''
  try {
    const updated = await api<RoadmapNoteItem>(
      `/api/v1/roadmaps/${props.roadmapId}/notes/${cur.id}/syncs/${sync.id}?unlink_node=true`,
      { method: 'DELETE' },
    )
    replaceNote(updated)
    emit('changed')
    notice.value = '已解除同步关联'
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '解除关联失败'
  }
}

async function onSecretBypass() {
  const fn = pendingBypassAction
  scanOpen.value = false
  pendingBypassAction = null
  if (fn) await fn()
}

function stopAI() {
  aiAbort?.abort()
  aiAbort = null
  aiBusy.value = false
}

async function runAIFormat(action: AssistAction) {
  const src = draftContent.value.trim()
  if (!src) {
    aiError.value = '请先输入笔记正文后再使用 AI 整理'
    return
  }
  stopAI()
  const ctrl = new AbortController()
  aiAbort = ctrl
  aiAction.value = action
  aiPreview.value = ''
  aiError.value = ''
  aiBusy.value = true
  try {
    await postSSE(
      '/api/v1/ai/assist',
      {
        action,
        selection_md: src,
        context_md: `路线图：${props.roadmapTitle}\n笔记标题：${draftTitle.value}`,
      },
      ({ event, data }) => {
        if (aiAbort !== ctrl) return
        if (event === 'delta') {
          const payload = data as { content?: string }
          if (payload?.content) aiPreview.value += payload.content
        } else if (event === 'error') {
          const payload = data as { message?: string }
          aiError.value = payload?.message || 'AI 整理失败'
        }
      },
      ctrl.signal,
    )
  } catch (err) {
    if (aiAbort !== ctrl || (err as Error)?.name === 'AbortError') return
    aiError.value = err instanceof ApiClientError ? err.message : 'AI 整理请求失败'
  } finally {
    if (aiAbort === ctrl) {
      aiBusy.value = false
      aiAbort = null
    }
  }
}

function applyAiPreview() {
  if (!aiPreview.value.trim()) return
  draftContent.value = aiPreview.value
  dirty.value = true
  aiPreview.value = ''
  aiError.value = ''
  notice.value = '已应用 AI 整理内容，请检查后点击「保存」'
}

function onEditorKeydown(event: KeyboardEvent) {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's') {
    event.preventDefault()
    void saveNote(false)
  }
}

async function handleClose() {
  if (dirty.value && activeNote.value?.can_edit) {
    const ok = await confirmDialog({
      title: '关闭笔记面板',
      message: '当前笔记尚有未保存的修改，确定放弃并关闭吗？',
      confirmText: '放弃并关闭',
      tone: 'warning',
    })
    if (!ok) return
  }
  stopAI()
  emit('close')
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="rn-mask"
      role="dialog"
      aria-modal="true"
      aria-label="路线图学习笔记与同步"
      @click.self="handleClose"
    >
      <section class="rn-dialog" @keydown="onEditorKeydown">
        <header class="rn-head">
          <div class="rn-head-title">
            <div class="rn-title-row">
              <FileText :size="16" class="rn-accent" />
              <h3>学习笔记与同步分发</h3>
              <span class="rn-rm-chip">{{ roadmapTitle }}</span>
            </div>
            <p class="rn-sub">支持为节点或整条路线图沉淀 Markdown 笔记，并同步至博客、方案、手册、FAQ 或闪念收集箱</p>
          </div>
          <div class="rn-head-actions">
            <button type="button" class="rn-btn primary" @click="createNote">
              <Plus :size="13" />
              <span>新建笔记</span>
            </button>
            <button type="button" class="rn-icon-btn" aria-label="关闭笔记弹窗" @click="handleClose">
              <X :size="16" />
            </button>
          </div>
        </header>

        <div class="rn-body">
          <!-- 左侧笔记列表 -->
          <aside class="rn-side">
            <div class="rn-side-tools">
              <div class="rn-search">
                <Search :size="13" />
                <input v-model="searchQuery" placeholder="搜索笔记标题/标签…" aria-label="搜索笔记" />
              </div>
              <div class="rn-scope-tabs" role="tablist">
                <button
                  type="button"
                  role="tab"
                  :aria-selected="scopeFilter === 'all'"
                  :class="{ active: scopeFilter === 'all' }"
                  @click="scopeFilter = 'all'"
                >
                  全部 ({{ notes.length }})
                </button>
                <button
                  v-if="initialNodeId"
                  type="button"
                  role="tab"
                  :aria-selected="scopeFilter === 'node'"
                  :class="{ active: scopeFilter === 'node' }"
                  :title="initialNodeTitle"
                  @click="scopeFilter = 'node'"
                >
                  此节点
                </button>
                <button
                  type="button"
                  role="tab"
                  :aria-selected="scopeFilter === 'global'"
                  :class="{ active: scopeFilter === 'global' }"
                  @click="scopeFilter = 'global'"
                >
                  全局
                </button>
              </div>
            </div>

            <div class="rn-note-list">
              <p v-if="loading && !notes.length" class="rn-list-empty">正在加载笔记…</p>
              <p v-else-if="!filteredNotes.length" class="rn-list-empty">
                {{ notes.length ? '无匹配笔记' : '暂无笔记，点击右上角「新建笔记」开始记录。' }}
              </p>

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
                <div class="rn-note-top">
                  <strong>{{ note.title }}</strong>
                  <button
                    v-if="note.can_edit"
                    type="button"
                    class="rn-mini-del"
                    title="删除笔记"
                    aria-label="删除笔记"
                    @click.stop="deleteNote(note)"
                  >
                    <Trash2 :size="12" />
                  </button>
                </div>
                <div class="rn-note-meta">
                  <span class="rn-meta-pill">{{ note.node_title || '全局' }}</span>
                  <span class="rn-vis-pill" :class="note.visibility">
                    <Lock v-if="note.visibility === 'private'" :size="10" />
                    <Users v-else :size="10" />
                    {{ note.visibility === 'private' ? '私密' : '共享' }}
                  </span>
                  <span class="rn-time">{{ formatTime(note.updated_at) }}</span>
                </div>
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

          <!-- 右侧编辑与同步区 -->
          <main class="rn-main">
            <p v-if="error" class="rn-alert err">{{ error }}</p>
            <p v-if="notice" class="rn-alert ok">
              <span>{{ notice }}</span>
              <button type="button" class="rn-icon-btn sm" @click="notice = ''"><X :size="12" /></button>
            </p>

            <div v-if="!activeNote" class="rn-empty">
              <FileText :size="28" />
              <p>选择左侧笔记查看编辑，或为当前路线图新建一条笔记。</p>
              <button type="button" class="rn-btn primary" @click="createNote">
                <Plus :size="14" />
                <span>新建第一条笔记</span>
              </button>
            </div>

            <template v-else>
              <!-- 标题与元信息 -->
              <div class="rn-editor-head">
                <input
                  v-model="draftTitle"
                  class="rn-title-input"
                  :readonly="!activeNote.can_edit"
                  placeholder="输入笔记标题…"
                />
                <div class="rn-editor-actions">
                  <span v-if="dirty" class="rn-dirty-dot" title="有未保存修改">未保存</span>
                  <button
                    v-if="activeNote.can_edit"
                    type="button"
                    class="rn-btn primary"
                    :disabled="saving"
                    @click="saveNote(false)"
                  >
                    <Save :size="13" />
                    <span>{{ saving ? '保存中…' : '保存' }}</span>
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

              <div class="rn-meta-bar">
                <label class="rn-inline-field">
                  <span>挂载节点</span>
                  <select v-model="draftNodeId" :disabled="!activeNote.can_edit">
                    <option value="">全局笔记（不绑定节点）</option>
                    <option v-for="n in nodes" :key="n.id" :value="n.id">
                      {{ n.stageTitle ? `[${n.stageTitle}] ` : '' }}{{ n.title }}
                    </option>
                  </select>
                </label>

                <label class="rn-inline-field">
                  <span>可见性</span>
                  <select v-model="draftVisibility" :disabled="!activeNote.can_edit">
                    <option value="private">仅自己可见</option>
                    <option value="roadmap">{{ isCurrentPersonalRoadmap ? '路线图内可见（当前为个人空间，仅自己）' : '团队路线图成员共享' }}</option>
                  </select>
                </label>

                <label class="rn-inline-field tags">
                  <span>标签</span>
                  <input
                    v-model="draftTags"
                    :readonly="!activeNote.can_edit"
                    placeholder="空格或逗号分隔"
                  />
                </label>

                <div class="rn-seg">
                  <button type="button" :class="{ active: editMode === 'edit' }" @click="editMode = 'edit'">编辑</button>
                  <button type="button" :class="{ active: editMode === 'split' }" @click="editMode = 'split'">分屏</button>
                  <button type="button" :class="{ active: editMode === 'preview' }" @click="editMode = 'preview'">预览</button>
                </div>
              </div>

              <!-- AI 整理快捷条 -->
              <div v-if="activeNote.can_edit" class="rn-ai-bar">
                <span class="rn-ai-label"><Sparkles :size="12" /> AI 整理</span>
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
                <button v-if="aiBusy" type="button" class="rn-ai-chip stop" @click="stopAI">
                  <Square :size="10" />
                  停止
                </button>
              </div>

              <div v-if="aiError || aiPreview" class="rn-ai-box">
                <div class="rn-ai-box-head">
                  <strong>{{ aiBusy ? 'AI 正在生成…' : 'AI 整理预览' }}</strong>
                  <div class="rn-ai-box-btns">
                    <button v-if="aiPreview && !aiBusy" type="button" class="rn-btn sm primary" @click="applyAiPreview">
                      <Check :size="12" />
                      应用到正文
                    </button>
                    <button type="button" class="rn-btn sm" @click="stopAI(); aiPreview = ''; aiError = ''">关闭</button>
                  </div>
                </div>
                <p v-if="aiError" class="rn-alert err">{{ aiError }}</p>
                <!-- eslint-disable-next-line vue/no-v-html -->
                <div v-if="renderedAiPreview" class="rn-md rn-ai-out" v-html="renderedAiPreview" />
              </div>

              <!-- 编辑/预览主体 -->
              <div class="rn-editor-grid" :class="`mode-${editMode}`">
                <textarea
                  v-if="editMode !== 'preview'"
                  v-model="draftContent"
                  class="rn-textarea"
                  :readonly="!activeNote.can_edit"
                  placeholder="在这里用 Markdown 记录核心知识点、踩坑日志、源码阅读笔记…"
                />
                <div v-if="editMode !== 'edit'" class="rn-preview-pane">
                  <!-- eslint-disable-next-line vue/no-v-html -->
                  <div v-if="renderedPreview" class="rn-md" v-html="renderedPreview" />
                  <p v-else class="rn-preview-empty">暂无正文内容</p>
                </div>
              </div>

              <!-- 同步分发管理面板 -->
              <section class="rn-sync-panel">
                <div class="rn-sync-head">
                  <div class="rn-sync-title">
                    <RefreshCw :size="13" />
                    <strong>同步分发目标（{{ activeNote.syncs.length }}）</strong>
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
                    <span>{{ syncFormOpen ? '收起表单' : '同步到博客 / 方案 / 手册 / 闪念' }}</span>
                  </button>
                </div>

                <!-- 新增同步目标表单 -->
                <div v-if="syncFormOpen && activeNote.can_edit" class="rn-sync-form">
                  <div class="rn-seg full">
                    <button type="button" :class="{ active: syncMode === 'create_doc' }" @click="syncMode = 'create_doc'">
                      <Plus :size="12" />
                      新建并同步
                    </button>
                    <button type="button" :class="{ active: syncMode === 'link_doc' }" @click="syncMode = 'link_doc'">
                      <Link2 :size="12" />
                      关联已有文档
                    </button>
                    <button type="button" :class="{ active: syncMode === 'inbox' }" @click="syncMode = 'inbox'">
                      <Inbox :size="12" />
                      闪念收集箱
                    </button>
                  </div>

                  <template v-if="syncMode === 'create_doc'">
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
                    <div class="rn-sync-grid">
                      <label class="rn-field">
                        <span>目标空间</span>
                        <select v-model="syncTargetSpaceId">
                          <optgroup v-if="writablePersonalSpaces.length" label="个人私有空间">
                            <option v-for="sp in writablePersonalSpaces" :key="sp.id" :value="sp.id">
                              {{ sp.name }}（个人）
                            </option>
                          </optgroup>
                          <optgroup v-if="writableTeamSpaces.length" label="团队共享空间">
                            <option v-for="sp in writableTeamSpaces" :key="sp.id" :value="sp.id">
                              {{ sp.name }}（团队）
                            </option>
                          </optgroup>
                        </select>
                      </label>
                      <label class="rn-field">
                        <span>目标文件夹（可选）</span>
                        <select v-model="syncTargetParentId" :disabled="treeLoading">
                          <option value="">根目录</option>
                          <option v-for="f in availableFolders" :key="f.id" :value="f.id">{{ f.title }}</option>
                        </select>
                      </label>
                      <label class="rn-field wide">
                        <span>目标文档标题（留空沿用笔记标题）</span>
                        <input v-model="syncTargetTitle" :placeholder="draftTitle" />
                      </label>
                    </div>
                    <div class="rn-sync-checks">
                      <label><input v-model="syncPublish" type="checkbox" /> 同步并直接发布（公开前自动密钥扫描）</label>
                      <label><input v-model="syncAutoSync" type="checkbox" /> 保存笔记时自动同步更新</label>
                    </div>
                  </template>

                  <template v-else-if="syncMode === 'link_doc'">
                    <div class="rn-sync-grid">
                      <label class="rn-field">
                        <span>目标空间</span>
                        <select v-model="syncTargetSpaceId">
                          <optgroup v-if="writablePersonalSpaces.length" label="个人私有空间">
                            <option v-for="sp in writablePersonalSpaces" :key="sp.id" :value="sp.id">
                              {{ sp.name }}（个人）
                            </option>
                          </optgroup>
                          <optgroup v-if="writableTeamSpaces.length" label="团队共享空间">
                            <option v-for="sp in writableTeamSpaces" :key="sp.id" :value="sp.id">
                              {{ sp.name }}（团队）
                            </option>
                          </optgroup>
                        </select>
                      </label>
                      <label class="rn-field">
                        <span>选择已有文档</span>
                        <select v-model="syncExistingDocId" :disabled="treeLoading">
                          <option value="">请选择文档…</option>
                          <option v-for="d in availableDocs" :key="d.id" :value="d.id">
                            [{{ docTypeMeta[d.doc_type as DocTypeKey]?.short || d.doc_type }}] {{ d.title }}
                          </option>
                        </select>
                      </label>
                    </div>
                    <div class="rn-sync-checks">
                      <label><input v-model="syncLinkOnly" type="checkbox" /> 仅建立关联（不覆盖原文档，稍后手动推送）</label>
                      <label><input v-model="syncAutoSync" type="checkbox" /> 保存笔记时自动同步更新</label>
                    </div>
                  </template>

                  <template v-else>
                    <p class="rn-inbox-hint">将当前笔记作为一条闪念同步到你的个人闪念收集箱，方便随手检索或后续聚类归档。</p>
                    <div class="rn-sync-checks">
                      <label><input v-model="syncAutoSync" type="checkbox" /> 保存笔记时自动更新该闪念</label>
                    </div>
                  </template>

                  <div class="rn-sync-form-foot">
                    <button type="button" class="rn-btn sm" @click="syncFormOpen = false">取消</button>
                    <button type="button" class="rn-btn sm primary" :disabled="syncing" @click="submitAddSync">
                      <RefreshCw :size="12" />
                      <span>{{ syncing ? '同步中…' : '确认同步' }}</span>
                    </button>
                  </div>
                </div>

                <!-- 已有同步列表 -->
                <div v-if="activeNote.syncs.length" class="rn-sync-list">
                  <div v-for="sy in activeNote.syncs" :key="sy.id" class="rn-sync-row">
                    <div class="rn-sync-info">
                      <span class="rn-kind-pill" :class="sy.target_kind === 'inbox' ? 'k-inbox' : `k-${sy.target_doc_type}`">
                        {{ syncKindLabel(sy) }}
                      </span>
                      <strong class="rn-sync-name" :title="sy.target_title">{{ sy.target_title }}</strong>
                      <span v-if="sy.target_space_name" class="rn-sync-space">{{ sy.target_space_name }}</span>
                      <span v-if="sy.target_status" class="rn-doc-status">
                        {{ sy.target_status === 'published' ? '已发布' : sy.target_status === 'draft' ? '草稿' : sy.target_status }}
                      </span>
                      <span class="rn-state-badge" :class="`st-${sy.sync_state}`">
                        <AlertTriangle v-if="sy.sync_state === 'conflict' || sy.sync_state === 'target_deleted'" :size="10" />
                        {{ syncStateLabel[sy.sync_state] }}
                      </span>
                    </div>
                    <div class="rn-sync-row-ops">
                      <label v-if="activeNote.can_edit && !sy.target_deleted" class="rn-auto-chk">
                        <input type="checkbox" :checked="sy.auto_sync" @change="toggleAutoSync(sy)" />
                        <span>自动同步</span>
                      </label>
                      <button
                        v-if="activeNote.can_edit && !sy.target_deleted"
                        type="button"
                        class="rn-btn sm"
                        :disabled="syncing"
                        @click="pushExistingSync(sy)"
                      >
                        <RefreshCw :size="11" />
                        <span>推送更新</span>
                      </button>
                      <button
                        v-if="sy.target_kind === 'document' && sy.document_id && !sy.target_deleted"
                        type="button"
                        class="rn-btn sm"
                        @click="emit('openDoc', sy.document_id)"
                      >
                        <ExternalLink :size="11" />
                        <span>打开</span>
                      </button>
                      <button
                        v-if="activeNote.can_edit"
                        type="button"
                        class="rn-icon-btn sm danger"
                        title="解除同步关联（保留目标文档）"
                        aria-label="解除同步关联"
                        @click="removeSync(sy)"
                      >
                        <Unlink :size="12" />
                      </button>
                    </div>
                  </div>
                </div>
                <p v-else-if="!syncFormOpen" class="rn-sync-empty">
                  暂未同步到外部视图。点击右上角可将此笔记同步到博客、技术方案、工程手册、排障 FAQ 或闪念收集箱。
                </p>
              </section>
            </template>
          </main>
        </div>
      </section>
    </div>
  </Teleport>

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

.rn-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
  padding: 14px 18px;
  border-bottom: 1px solid var(--border-subtle);
  flex-shrink: 0;
}

.rn-head-title {
  display: grid;
  gap: 3px;
  min-width: 0;
}

.rn-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.rn-title-row h3 {
  margin: 0;
  font-size: 15px;
  font-weight: 700;
}

.rn-accent {
  color: var(--accent-primary);
}

.rn-rm-chip {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--accent-primary);
  background: var(--accent-soft);
  padding: 2px 8px;
  border-radius: 999px;
}

.rn-sub {
  margin: 0;
  font-size: 12px;
  color: var(--text-muted);
}

.rn-head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.rn-body {
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: 264px minmax(0, 1fr);
}

.rn-side {
  border-right: 1px solid var(--border-subtle);
  background: color-mix(in srgb, var(--bg-canvas) 65%, var(--bg-surface));
  display: flex;
  flex-direction: column;
  min-height: 0;
}

.rn-side-tools {
  padding: 10px;
  border-bottom: 1px solid var(--border-subtle);
  display: grid;
  gap: 8px;
  flex-shrink: 0;
}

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

.rn-search input {
  border: 0;
  background: transparent;
  padding: 0;
  font-size: 12px;
  width: 100%;
  outline: none;
  box-shadow: none;
}

.rn-scope-tabs {
  display: flex;
  gap: 4px;
}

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

.rn-scope-tabs button.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
  color: var(--accent-primary);
  font-weight: 600;
}

.rn-note-list {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 10px;
  display: grid;
  align-content: start;
  gap: 7px;
}

.rn-list-empty {
  margin: 14px 4px;
  font-size: 12px;
  color: var(--text-muted);
  text-align: center;
  line-height: 1.5;
}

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

.rn-note-item:hover {
  border-color: var(--border-strong);
  background: var(--bg-elevated);
}

.rn-note-item.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
}

.rn-note-top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 6px;
  font-size: 12.5px;
}

.rn-note-top strong {
  font-weight: 600;
  line-height: 1.35;
  overflow: hidden;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
}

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

.rn-mini-del:hover {
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
}

.rn-note-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
  font-size: 10.5px;
  color: var(--text-muted);
}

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

.rn-vis-pill {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 1px 5px;
  border-radius: 4px;
  background: var(--bg-elevated);
}

.rn-vis-pill.roadmap {
  color: var(--accent-primary);
  background: var(--accent-soft);
}

.rn-note-sync-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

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

.rn-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--text-muted);
}

.rn-sync-mini.st-synced .rn-dot { background: var(--accent-success); }
.rn-sync-mini.st-out_of_date .rn-dot { background: var(--accent-warning); }
.rn-sync-mini.st-conflict .rn-dot,
.rn-sync-mini.st-target_deleted .rn-dot { background: var(--accent-danger); }

.rn-main {
  min-width: 0;
  min-height: 0;
  overflow: auto;
  padding: 14px 18px 18px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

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

.rn-alert.err {
  color: var(--accent-danger);
  background: var(--accent-danger-soft);
  border: 1px solid color-mix(in srgb, var(--accent-danger) 30%, transparent);
}

.rn-alert.ok {
  color: var(--accent-success);
  background: color-mix(in srgb, var(--accent-success) 10%, transparent);
  border: 1px solid color-mix(in srgb, var(--accent-success) 30%, transparent);
}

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

.rn-editor-head {
  display: flex;
  align-items: center;
  gap: 10px;
}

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

.rn-editor-actions {
  display: flex;
  align-items: center;
  gap: 7px;
  flex-shrink: 0;
}

.rn-dirty-dot {
  font-size: 11px;
  color: var(--accent-warning);
  padding: 2px 7px;
  border-radius: 999px;
  background: var(--accent-warning-soft);
}

.rn-meta-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
}

.rn-inline-field {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 11.5px;
  color: var(--text-muted);
}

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

.rn-inline-field.tags input {
  width: 150px;
}

.rn-seg {
  margin-left: auto;
  display: inline-flex;
  padding: 2px;
  border-radius: 7px;
  background: var(--bg-elevated);
  border: 1px solid var(--border-subtle);
  gap: 2px;
}

.rn-seg.full {
  margin-left: 0;
  width: fit-content;
}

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

.rn-seg button.active {
  background: var(--bg-surface);
  color: var(--accent-primary);
  font-weight: 600;
  box-shadow: var(--shadow-xs);
}

.rn-ai-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.rn-ai-label {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11.5px;
  font-weight: 600;
  color: var(--accent-primary);
}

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

.rn-ai-chip:hover:not(:disabled) {
  border-color: var(--accent-primary);
  color: var(--accent-primary);
}

.rn-ai-chip.stop {
  border-color: var(--accent-danger);
  color: var(--accent-danger);
}

.rn-ai-box {
  border: 1px solid color-mix(in srgb, var(--accent-primary) 38%, var(--border-subtle));
  background: var(--bg-canvas);
  border-radius: 10px;
  padding: 10px 12px;
  display: grid;
  gap: 8px;
}

.rn-ai-box-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 12px;
}

.rn-ai-box-btns {
  display: flex;
  gap: 6px;
}

.rn-ai-out {
  max-height: 180px;
  overflow: auto;
}

.rn-editor-grid {
  flex: 1;
  min-height: 260px;
  display: grid;
  gap: 10px;
}

.rn-editor-grid.mode-split {
  grid-template-columns: 1fr 1fr;
}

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

.rn-textarea {
  font-family: var(--font-mono);
  font-size: 13px;
  line-height: 1.6;
  resize: vertical;
}

.rn-preview-empty {
  margin: 0;
  color: var(--text-muted);
  font-size: 13px;
}

.rn-sync-panel {
  border: 1px solid var(--border-subtle);
  background: color-mix(in srgb, var(--bg-canvas) 65%, var(--bg-surface));
  border-radius: 11px;
  padding: 12px 14px;
  display: grid;
  gap: 10px;
}

.rn-sync-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
}

.rn-sync-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
}

.rn-sync-form {
  border: 1px solid color-mix(in srgb, var(--accent-primary) 35%, var(--border-subtle));
  background: var(--bg-surface);
  border-radius: 10px;
  padding: 12px;
  display: grid;
  gap: 10px;
}

.rn-sync-types {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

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

.rn-type-btn.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
  color: var(--accent-primary);
  font-weight: 600;
}

.rn-sync-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

.rn-field {
  display: grid;
  gap: 4px;
  font-size: 11.5px;
  color: var(--text-muted);
}

.rn-field.wide {
  grid-column: span 2;
}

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

.rn-sync-checks {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 16px;
  font-size: 12px;
  color: var(--text-secondary);
}

.rn-sync-checks label {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  cursor: pointer;
}

.rn-inbox-hint {
  margin: 0;
  font-size: 12px;
  color: var(--text-muted);
}

.rn-sync-form-foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}

.rn-sync-list {
  display: grid;
  gap: 7px;
}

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

.rn-sync-info {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
  font-size: 12px;
}

.rn-kind-pill {
  font-size: 10.5px;
  font-weight: 600;
  padding: 1px 6px;
  border-radius: 5px;
  background: var(--accent-soft);
  color: var(--accent-primary);
}

.rn-kind-pill.k-blog { background: color-mix(in srgb, #a855f7 15%, transparent); color: #a855f7; }
.rn-kind-pill.k-rfc { background: color-mix(in srgb, #3b82f6 15%, transparent); color: #3b82f6; }
.rn-kind-pill.k-tech_doc { background: color-mix(in srgb, #10b981 15%, transparent); color: #10b981; }
.rn-kind-pill.k-faq { background: color-mix(in srgb, #f59e0b 15%, transparent); color: #f59e0b; }
.rn-kind-pill.k-inbox { background: color-mix(in srgb, #06b6d4 15%, transparent); color: #06b6d4; }

.rn-sync-name {
  font-weight: 600;
  max-width: 240px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rn-sync-space,
.rn-doc-status {
  font-size: 11px;
  color: var(--text-muted);
}

.rn-state-badge {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 10.5px;
  padding: 1px 6px;
  border-radius: 999px;
}

.rn-state-badge.st-synced {
  color: var(--accent-success);
  background: color-mix(in srgb, var(--accent-success) 12%, transparent);
}

.rn-state-badge.st-out_of_date {
  color: var(--accent-warning);
  background: var(--accent-warning-soft);
}

.rn-state-badge.st-conflict,
.rn-state-badge.st-target_deleted {
  color: var(--accent-danger);
  background: var(--accent-danger-soft);
}

.rn-sync-row-ops {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.rn-auto-chk {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11.5px;
  color: var(--text-muted);
  cursor: pointer;
}

.rn-sync-empty {
  margin: 0;
  font-size: 12px;
  color: var(--text-muted);
}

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

.rn-btn:hover:not(:disabled) {
  background: var(--bg-elevated);
  border-color: var(--border-strong);
}

.rn-btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.rn-btn.primary {
  border-color: var(--accent-primary);
  background: var(--accent-primary);
  color: #fff;
}

.rn-btn.primary:hover:not(:disabled) {
  border-color: var(--accent-primary);
  background: var(--accent-primary);
  color: #fff;
  filter: brightness(1.07);
}

.rn-btn.danger-outline {
  color: var(--accent-danger);
}

.rn-btn.sm {
  height: 25px;
  padding: 0 8px;
  font-size: 11.5px;
}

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

.rn-icon-btn.sm {
  width: 24px;
  height: 24px;
}

.rn-icon-btn:hover {
  background: var(--bg-elevated);
  color: var(--text-primary);
}

.rn-icon-btn.danger:hover {
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
}

.rn-md {
  font-size: 13.5px;
  line-height: 1.7;
  word-break: break-word;
}

.rn-md :deep(h1),
.rn-md :deep(h2),
.rn-md :deep(h3) {
  margin: 12px 0 6px;
  line-height: 1.4;
}

.rn-md :deep(*:first-child) {
  margin-top: 0;
}

.rn-md :deep(pre) {
  padding: 10px 12px;
  border-radius: 8px;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  overflow: auto;
}

.rn-md :deep(code) {
  font-family: var(--font-mono);
  font-size: 12.5px;
}

@media (max-width: 860px) {
  .rn-mask {
    padding: 8px;
  }
  .rn-dialog {
    width: 100%;
    height: 94vh;
  }
  .rn-head {
    flex-direction: column;
  }
  .rn-body {
    grid-template-columns: 1fr;
    grid-template-rows: auto minmax(0, 1fr);
  }
  .rn-side {
    border-right: 0;
    border-bottom: 1px solid var(--border-subtle);
    max-height: 175px;
  }
  .rn-note-list {
    display: flex;
    overflow-x: auto;
    overflow-y: hidden;
  }
  .rn-note-item {
    min-width: 185px;
    flex-shrink: 0;
  }
  .rn-editor-grid.mode-split {
    grid-template-columns: 1fr;
  }
  .rn-sync-grid {
    grid-template-columns: 1fr;
  }
  .rn-field.wide {
    grid-column: span 1;
  }
  .rn-seg {
    margin-left: 0;
  }
}
</style>
