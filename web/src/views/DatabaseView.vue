<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { ArrowLeft, Columns3, FileText, Table2 } from 'lucide-vue-next'
import { api, ApiClientError } from '../lib/api'
import { useSpaceStore } from '../stores/space'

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
  name: string
  doc_type: string
  content_md: string
  is_builtin?: boolean
}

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
      body: JSON.stringify({ content_md: tpl.content_md, space_name: spaces.current?.name || '', branch: 'main' }),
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

      <table v-if="mode === 'table'" class="tbl">
        <thead>
          <tr><th>标题</th><th>类型</th><th>状态</th><th>标签</th><th>更新时间</th></tr>
        </thead>
        <tbody>
          <tr v-if="!rows.length"><td colspan="5" class="muted">暂无匹配文档</td></tr>
          <tr v-for="r in rows" :key="r.id">
            <td><button type="button" class="link" @click="openDoc(r.id)">{{ r.title }}</button></td>
            <td>{{ r.doc_type }}</td>
            <td><span class="pill">{{ r.status }}</span></td>
            <td><span v-for="t in r.tags" :key="t" class="tag">#{{ t }}</span></td>
            <td class="muted">{{ new Date(r.updated_at).toLocaleString() }}</td>
          </tr>
        </tbody>
      </table>

      <div v-else-if="mode === 'templates'" class="tpl-grid">
        <article v-for="tpl in templates" :key="tpl.id" class="tpl-card">
          <div class="tpl-head">
            <strong>{{ tpl.name }}</strong>
            <span class="pill">{{ tpl.is_builtin ? '内置' : tpl.doc_type }}</span>
          </div>
          <p class="muted">{{ tpl.content_md.slice(0, 110) }}…</p>
          <button type="button" class="link" @click="applyTemplate(tpl)">套用新建文档 →</button>
        </article>
        <p v-if="!templates.length" class="muted">暂无可用模板。</p>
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
.tpl-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 12px; }
.tpl-card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 14px; display: grid; gap: 8px; align-content: start; }
.tpl-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
.muted { color: var(--text-muted); font-size: 12px; }
.err { color: #f87171; font-size: 13px; margin: 0; }
</style>