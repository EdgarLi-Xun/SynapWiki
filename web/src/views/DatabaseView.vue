<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { ArrowLeft, Columns3, Download, FileText, Plus, Table2, Trash2, Users } from 'lucide-vue-next'
import { api, ApiClientError } from '../lib/api'
import { useAuthStore } from '../stores/auth'
import { useSpaceStore } from '../stores/space'
import SecretScanModal, { type SecretScanResult } from '../components/modals/SecretScanModal.vue'
import TeamSyncModal from '../components/modals/TeamSyncModal.vue'
import { confirmDialog } from '../components/ui/dialog'

type DatabaseRow = {
  id: string
  title: string
  slug: string
  doc_type: string
  status: string
  tags: string[]
  frontmatter: Record<string, unknown>
  updated_at: string
}

type TemplateItem = {
  id: string
  space_id: string | null
  owner_id?: string | null
  name: string
  doc_type: string
  content_md: string
  built_in: boolean
}

const auth = useAuthStore()
const spaces = useSpaceStore()
const router = useRouter()
const rows = ref<DatabaseRow[]>([])
const templates = ref<TemplateItem[]>([])
const mode = ref<'table' | 'kanban' | 'templates'>('table')
const statusFilter = ref('')
const docTypeFilter = ref('')
const tagFilter = ref('')
const err = ref('')
const draggingId = ref('')
const dragOverCol = ref('')
const tplFormOpen = ref(false)
const tplName = ref('')
const tplDocType = ref('tech_doc')
const tplContent = ref('')
const tplScope = ref<'space' | 'global'>('space')
const selectedIds = ref<string[]>([])
const batchBusy = ref(false)
const scanOpen = ref(false)
const scanResult = ref<SecretScanResult | null>(null)
const pendingBatchFormat = ref<'md' | 'docx' | 'html'>('md')
const tplSyncOpen = ref(false)
const tplSyncItem = ref<TemplateItem | null>(null)

function canSyncTemplate(tpl: TemplateItem) {
  if (tpl.built_in || !spaces.hasWritableTeam) return false
  const owned = !tpl.owner_id || tpl.owner_id === auth.user?.id
  const personalScope = !tpl.space_id || spaces.isPersonalSpace(tpl.space_id)
  return owned && personalScope
}

function openTemplateSync(tpl: TemplateItem) {
  tplSyncItem.value = tpl
  tplSyncOpen.value = true
}

const allSelected = computed(() => rows.value.length > 0 && selectedIds.value.length === rows.value.length)

function toggleSelectAll() {
  if (allSelected.value) selectedIds.value = []
  else selectedIds.value = rows.value.map((r) => r.id)
}

function toggleSelect(id: string) {
  if (selectedIds.value.includes(id)) selectedIds.value = selectedIds.value.filter((x) => x !== id)
  else selectedIds.value = [...selectedIds.value, id]
}

async function batchExport(format: 'md' | 'docx' | 'html', bypassSecretScan = false) {
  if (!spaces.currentId || !selectedIds.value.length) return
  batchBusy.value = true
  err.value = ''
  try {
    const res = await fetch(`/api/v1/spaces/${spaces.currentId}/export/batch`, {
      method: 'POST',
      credentials: 'include',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        document_ids: selectedIds.value,
        format,
        include_frontmatter: true,
        bypass_secret_scan: bypassSecretScan,
      }),
    })
    if (res.status === 409) {
      const payload = (await res.json().catch(() => null)) as { error?: { code?: string; details?: SecretScanResult } } | null
      if (payload?.error?.code === 'SECRET_DETECTED' && payload.error.details) {
        scanResult.value = payload.error.details
        pendingBatchFormat.value = format
        scanOpen.value = true
        return
      }
    }
    if (!res.ok) {
      err.value = `批量导出失败 (${res.status})`
      return
    }
    const blob = await res.blob()
    const href = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = href
    a.download = `synapwiki-batch-${format}.zip`
    document.body.appendChild(a)
    a.click()
    a.remove()
    URL.revokeObjectURL(href)
  } catch (e) {
    err.value = e instanceof Error ? e.message : '批量导出失败'
  } finally {
    batchBusy.value = false
  }
}

async function onBatchBypass() {
  scanOpen.value = false
  await batchExport(pendingBatchFormat.value, true)
}

const columns = ['draft', 'in_review', 'approved', 'published', 'deprecated']
const allSpaces = computed(() => [...spaces.personal, ...spaces.team])

async function onDragStart(id: string) {
  draggingId.value = id
}

async function onDropColumn(targetStatus: string) {
  const id = draggingId.value
  draggingId.value = ''
  dragOverCol.value = ''
  if (!id) return
  const target = rows.value.find((r) => r.id === id)
  if (!target || target.status === targetStatus) return
  const prevStatus = target.status
  const prevFM = { ...(target.frontmatter || {}) }
  target.status = targetStatus
  target.frontmatter = { ...prevFM, status: targetStatus }
  err.value = ''
  try {
    await api(`/api/v1/documents/${id}`, {
      method: 'PATCH',
      body: JSON.stringify({
        status: targetStatus,
        frontmatter: target.frontmatter,
      }),
    })
  } catch (e) {
    target.status = prevStatus
    target.frontmatter = prevFM
    err.value = e instanceof ApiClientError ? e.message : '状态写回失败'
  }
}

async function load() {
  if (!spaces.currentId) return
  err.value = ''
  try {
    const qs = new URLSearchParams()
    if (statusFilter.value) qs.set('status', statusFilter.value)
    if (docTypeFilter.value) qs.set('doc_type', docTypeFilter.value)
    if (tagFilter.value.trim()) qs.set('tag', tagFilter.value.trim())
    const [dbRows, tpls] = await Promise.all([
      api<DatabaseRow[]>(`/api/v1/spaces/${spaces.currentId}/database${qs.toString() ? `?${qs}` : ''}`),
      api<TemplateItem[]>(`/api/v1/templates?space_id=${spaces.currentId}`).catch(() => []),
    ])
    rows.value = dbRows
    templates.value = tpls
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载数据库视图失败'
  }
}

async function applyTemplate(tpl: TemplateItem) {
  if (!spaces.currentId) return
  err.value = ''
  try {
    const rendered = await api<{ content_md: string }>('/api/v1/templates/preview', {
      method: 'POST',
      body: JSON.stringify({
        content_md: tpl.content_md,
        author: auth.user?.display_name || auth.user?.username || 'author',
        space: spaces.current?.name || '',
        branch: 'main',
      }),
    })
    const created = await api<{ id: string }>(`/api/v1/spaces/${spaces.currentId}/documents`, {
      method: 'POST',
      body: JSON.stringify({
        is_folder: false,
        title: `${tpl.name} ${new Date().toISOString().slice(0, 10)}`,
        doc_type: tpl.doc_type || 'tech_doc',
        content_md: rendered.content_md,
      }),
    })
    openDoc(created.id)
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '套用模板失败'
  }
}

async function createTemplate() {
  if (!tplName.value.trim() || !tplContent.value.trim()) return
  err.value = ''
  try {
    await api('/api/v1/templates', {
      method: 'POST',
      body: JSON.stringify({
        space_id: tplScope.value === 'space' ? spaces.currentId || null : null,
        name: tplName.value.trim(),
        doc_type: tplDocType.value,
        content_md: tplContent.value,
      }),
    })
    tplName.value = ''
    tplContent.value = ''
    tplFormOpen.value = false
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '创建模板失败'
  }
}

async function deleteTemplate(tpl: TemplateItem) {
  if (tpl.built_in) return
  const confirmed = await confirmDialog({
    title: '删除模板',
    message: `确认删除模板「${tpl.name}」？`,
    confirmText: '确认删除',
    tone: 'danger',
  })
  if (!confirmed) return
  err.value = ''
  try {
    await api(`/api/v1/templates/${tpl.id}`, { method: 'DELETE' })
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '删除模板失败（仅创建者可删）'
  }
}

function grouped(status: string) {
  return rows.value.filter((r) => r.status === status)
}

function openDoc(id: string) {
  void router.push({ path: '/app', query: { doc: id } })
}

onMounted(async () => {
  await spaces.load()
  await load()
})
watch(() => spaces.currentId, () => void load())
watch([statusFilter, docTypeFilter], () => void load())
</script>

<template>
  <div class="page">
    <header class="top">
      <RouterLink class="back" to="/app"><ArrowLeft :size="16" />返回工作台</RouterLink>
      <strong>Frontmatter 结构化视图（Database View）</strong>
      <div class="toggle">
        <button type="button" :class="{ active: mode === 'table' }" @click="mode = 'table'"><Table2 :size="14" />表格</button>
        <button type="button" :class="{ active: mode === 'kanban' }" @click="mode = 'kanban'"><Columns3 :size="14" />看板</button>
        <button type="button" :class="{ active: mode === 'templates' }" @click="mode = 'templates'"><FileText :size="14" />模板库</button>
      </div>
    </header>

    <main class="main">
      <div class="filters">
        <select :value="spaces.currentId" @change="spaces.select(($event.target as HTMLSelectElement).value)">
          <option v-for="sp in allSpaces" :key="sp.id" :value="sp.id">{{ sp.name }}</option>
        </select>
        <select v-model="docTypeFilter">
          <option value="">全部类型</option>
          <option value="rfc">RFC / ADR</option>
          <option value="tech_doc">技术文档</option>
          <option value="faq">排障 FAQ</option>
          <option value="blog">技术博客</option>
        </select>
        <select v-model="statusFilter">
          <option value="">全部状态</option>
          <option v-for="c in columns" :key="c" :value="c">{{ c }}</option>
        </select>
        <input v-model="tagFilter" placeholder="标签筛选（回车）" @keydown.enter="load" />
      </div>

      <p v-if="err" class="err">{{ err }}</p>

      <div v-if="mode === 'table' && selectedIds.length" class="batch-bar">
        <span>已选 <strong>{{ selectedIds.length }}</strong> 篇文档</span>
        <button type="button" class="tpl-btn-ghost" :disabled="batchBusy" @click="batchExport('md')"><Download :size="13" />MD+附件 ZIP</button>
        <button type="button" class="tpl-btn-ghost" :disabled="batchBusy" @click="batchExport('docx')"><Download :size="13" />Word ZIP</button>
        <button type="button" class="tpl-btn-ghost" :disabled="batchBusy" @click="batchExport('html')"><Download :size="13" />HTML ZIP</button>
        <button type="button" class="tpl-btn-ghost" @click="selectedIds = []">清空</button>
      </div>

      <table v-if="mode === 'table'" class="tbl">
        <thead>
          <tr>
            <th style="width:36px"><input type="checkbox" :checked="allSelected" aria-label="全选" @change="toggleSelectAll" /></th>
            <th>标题</th><th>类型</th><th>状态</th><th>标签</th><th>更新时间</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!rows.length"><td colspan="6" class="muted">暂无匹配文档</td></tr>
          <tr v-for="r in rows" :key="r.id">
            <td><input type="checkbox" :checked="selectedIds.includes(r.id)" :aria-label="`选择 ${r.title}`" @change="toggleSelect(r.id)" /></td>
            <td><button type="button" class="link" @click="openDoc(r.id)">{{ r.title }}</button></td>
            <td>{{ r.doc_type }}</td>
            <td><span class="pill">{{ r.status }}</span></td>
            <td><span v-for="t in r.tags" :key="t" class="tag">#{{ t }}</span></td>
            <td class="muted">{{ new Date(r.updated_at).toLocaleString() }}</td>
          </tr>
        </tbody>
      </table>

      <div v-else-if="mode === 'templates'" class="tpl-wrap">
        <div class="tpl-bar">
          <span class="muted">支持 <code>&#123;&#123;date&#125;&#125;</code>、<code>&#123;&#123;author&#125;&#125;</code>、<code>&#123;&#123;space&#125;&#125;</code>、<code>&#123;&#123;branch&#125;&#125;</code> 动态变量。</span>
          <button type="button" class="tpl-btn-primary" @click="tplFormOpen = !tplFormOpen">
            <Plus :size="13" />
            新建模板
          </button>
        </div>
        <form v-if="tplFormOpen" class="tpl-form" @submit.prevent="createTemplate">
          <div class="tpl-form-row">
            <input v-model="tplName" required placeholder="模板名称，例如：压测报告模板" />
            <select v-model="tplDocType">
              <option value="tech_doc">技术文档</option>
              <option value="rfc">RFC / ADR</option>
              <option value="faq">排障 FAQ</option>
              <option value="blog">技术博客</option>
            </select>
            <select v-model="tplScope">
              <option value="space">仅当前空间</option>
              <option value="global">仅自己可见</option>
            </select>
          </div>
          <textarea v-model="tplContent" rows="5" required placeholder="# 标题（{{date}}）&#10;&#10;- 作者：{{author}}&#10;- 空间：{{space}}&#10;- 分支：{{branch}}" />
          <div class="tpl-form-actions">
            <button type="button" class="tpl-btn-ghost" @click="tplFormOpen = false">取消</button>
            <button type="submit" class="tpl-btn-primary">保存模板</button>
          </div>
        </form>
        <div class="tpl-grid">
          <article v-for="tpl in templates" :key="tpl.id" class="tpl-card">
            <div class="tpl-head">
              <strong>{{ tpl.name }}</strong>
              <span class="pill">{{ tpl.built_in ? '内置' : !tpl.space_id ? '仅自己' : tpl.doc_type }}</span>
            </div>
            <p class="muted">{{ tpl.content_md.slice(0, 110) }}…</p>
            <div class="tpl-card-actions">
              <button type="button" class="link" @click="applyTemplate(tpl)">套用新建文档 →</button>
              <button
                v-if="canSyncTemplate(tpl)"
                type="button"
                class="tpl-btn-ghost"
                title="同步此模板到团队空间"
                @click="openTemplateSync(tpl)"
              >
                <Users :size="12" />
                同步到团队
              </button>
              <button v-if="!tpl.built_in" type="button" class="tpl-del" title="删除自定义模板" @click="deleteTemplate(tpl)">
                <Trash2 :size="13" />
              </button>
            </div>
          </article>
          <p v-if="!templates.length" class="muted">暂无可用模板。</p>
        </div>
      </div>

      <div v-else class="kanban">
        <section
          v-for="col in columns"
          :key="col"
          class="col"
          :class="{ 'drop-active': dragOverCol === col }"
          @dragover.prevent="dragOverCol = col"
          @dragleave="dragOverCol === col && (dragOverCol = '')"
          @drop.prevent="onDropColumn(col)"
        >
          <h3>{{ col }} ({{ grouped(col).length }})</h3>
          <button
            v-for="r in grouped(col)"
            :key="r.id"
            type="button"
            class="kcard"
            draggable="true"
            @dragstart="onDragStart(r.id)"
            @dragend="draggingId = ''; dragOverCol = ''"
            @click="openDoc(r.id)"
          >
            <strong>{{ r.title }}</strong>
            <span class="muted">{{ r.doc_type }}</span>
          </button>
        </section>
      </div>
    </main>
    <SecretScanModal
      :open="scanOpen"
      title="批量导出检测到敏感凭证"
      :result="scanResult"
      :allow-bypass="true"
      @close="scanOpen = false"
      @bypass="onBatchBypass"
    />
    <TeamSyncModal
      :open="tplSyncOpen"
      source-kind="template"
      :source-id="tplSyncItem?.id"
      :default-title="tplSyncItem?.name"
      @close="tplSyncOpen = false"
      @synced="load"
    />
  </div>
</template>

<style scoped>
.page { min-height: 100vh; background: var(--bg-canvas); color: var(--text-primary); display: grid; grid-template-rows: 52px 1fr; }
.top { display: flex; align-items: center; gap: 14px; padding: 0 20px; background: var(--bg-surface); border-bottom: 1px solid var(--border-subtle); }
.back { display: inline-flex; align-items: center; gap: 6px; color: var(--accent-primary); text-decoration: none; font-size: 13px; }
.toggle { margin-left: auto; display: flex; gap: 6px; }
.toggle button { display: inline-flex; align-items: center; gap: 4px; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 5px 10px; font-size: 12px; cursor: pointer; }
.toggle button.active { border-color: var(--accent-primary); color: var(--accent-primary); }
.main { padding: 20px; display: grid; align-content: start; gap: 14px; }
.filters { display: flex; gap: 8px; flex-wrap: wrap; }
select, input { border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
.tbl { width: 100%; border-collapse: collapse; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; overflow: hidden; }
th, td { padding: 10px 12px; border-bottom: 1px solid var(--border-subtle); text-align: left; font-size: 13px; }
.link { border: 0; background: transparent; color: var(--accent-primary); cursor: pointer; font-weight: 600; padding: 0; }
.pill { background: var(--bg-elevated); padding: 2px 8px; border-radius: 999px; font-size: 11px; }
.tag { margin-right: 4px; font-size: 11px; color: var(--accent-primary); }
.kanban { display: grid; grid-template-columns: repeat(5, minmax(180px, 1fr)); gap: 10px; overflow: auto; }
.col { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 10px; display: grid; align-content: start; gap: 8px; min-height: 180px; }
.col.drop-active { border-color: var(--accent-primary); background: color-mix(in srgb, var(--accent-primary) 8%, var(--bg-surface)); }
.col h3 { margin: 0; font-size: 13px; text-transform: uppercase; color: var(--text-muted); }
.kcard { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; text-align: left; display: grid; gap: 4px; cursor: grab; font-size: 13px; }
.tpl-wrap { display: grid; gap: 12px; }
.tpl-bar { display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap; }
.tpl-form { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 14px; display: grid; gap: 10px; }
.tpl-form-row { display: flex; gap: 8px; flex-wrap: wrap; }
.tpl-form-row input { flex: 1; min-width: 180px; }
.tpl-form textarea { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; font-size: 13px; font-family: inherit; }
.tpl-form-actions, .tpl-card-actions { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
.tpl-form-actions { justify-content: flex-end; }
.tpl-btn-primary, .tpl-btn-ghost { display: inline-flex; align-items: center; gap: 4px; border-radius: 8px; padding: 6px 12px; font-size: 12px; cursor: pointer; }
.tpl-btn-primary { border: 0; background: var(--accent-primary); color: #fff; }
.tpl-btn-ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.tpl-del { border: 0; background: transparent; color: #f87171; cursor: pointer; padding: 2px; }
.batch-bar { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; background: color-mix(in srgb, var(--accent-primary) 10%, var(--bg-surface)); border: 1px solid color-mix(in srgb, var(--accent-primary) 35%, transparent); border-radius: 10px; padding: 8px 12px; font-size: 13px; }
.tpl-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 12px; }
.tpl-card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 14px; display: grid; gap: 8px; align-content: start; }
.tpl-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
.muted { color: var(--text-muted); font-size: 12px; }
.err { color: #f87171; font-size: 13px; margin: 0; }
</style>