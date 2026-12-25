<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { ArrowLeft, Copy, Plus, Search, Terminal, Trash2, Users } from 'lucide-vue-next'
import { api, ApiClientError } from '../lib/api'
import { useSpaceStore } from '../stores/space'
import TeamSyncModal from '../components/modals/TeamSyncModal.vue'
import { confirmDialog } from '../components/ui/dialog'

type Variable = { name: string; default: string }

type Snippet = {
  id: string
  space_id: string
  title: string
  description: string | null
  language: string
  category: string | null
  command_template: string
  variables_schema: Variable[]
  tags: string[]
  use_count: number
}

const spaces = useSpaceStore()
const items = ref<Snippet[]>([])
const query = ref('')
const category = ref('')
const language = ref('')
const err = ref('')
const notice = ref('')

const formOpen = ref(false)
const title = ref('')
const description = ref('')
const formLang = ref('bash')
const formCategory = ref('docker')
const cmdTemplate = ref('')
const targetSpaceId = ref('')
const varValues = ref<Record<string, Record<string, string>>>({})
const syncOpen = ref(false)
const syncSnippet = ref<Snippet | null>(null)

function openSnippetSync(sn: Snippet) {
  syncSnippet.value = sn
  syncOpen.value = true
}

function onSnippetSynced() {
  notice.value = '已同步片段到团队空间'
  void load()
}

const allSpaces = computed(() => [...spaces.personal, ...spaces.team])

async function load() {
  err.value = ''
  try {
    await spaces.load()
    if (!targetSpaceId.value) targetSpaceId.value = spaces.currentId || allSpaces.value[0]?.id || ''
    const qs = new URLSearchParams()
    if (query.value.trim()) qs.set('q', query.value.trim())
    if (category.value.trim()) qs.set('category', category.value.trim())
    if (language.value.trim()) qs.set('language', language.value.trim())
    items.value = await api<Snippet[]>(`/api/v1/snippets${qs.toString() ? `?${qs}` : ''}`)
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载代码片段失败'
  }
}

async function createSnippet() {
  if (!targetSpaceId.value || !title.value.trim() || !cmdTemplate.value.trim()) return
  err.value = ''
  try {
    await api('/api/v1/snippets', {
      method: 'POST',
      body: JSON.stringify({
        space_id: targetSpaceId.value,
        title: title.value.trim(),
        description: description.value.trim(),
        language: formLang.value.trim(),
        category: formCategory.value.trim(),
        command_template: cmdTemplate.value.trim(),
      }),
    })
    title.value = ''
    description.value = ''
    cmdTemplate.value = ''
    formOpen.value = false
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '创建片段失败'
  }
}

function rendered(sn: Snippet) {
  const vals = varValues.value[sn.id] || {}
  return sn.command_template.replace(/\{\{([a-zA-Z0-9_]+)(?::([^}]*))?\}\}/g, (_, k: string, def = '') => vals[k] ?? def)
}

function setVar(snId: string, key: string, value: string) {
  varValues.value = {
    ...varValues.value,
    [snId]: { ...(varValues.value[snId] || {}), [key]: value },
  }
}

async function copySnippet(sn: Snippet) {
  const text = rendered(sn)
  await navigator.clipboard?.writeText(text)
  notice.value = `已复制「${sn.title}」`
  try {
    await api(`/api/v1/snippets/${sn.id}/use`, { method: 'POST' })
    sn.use_count += 1
  } catch {
    // ignore counter update failure
  }
}

async function removeSnippet(id: string) {
  const target = items.value.find((s) => s.id === id)
  const confirmed = await confirmDialog({
    title: '删除代码片段',
    message: target?.title ? `确认删除代码片段「${target.title}」？` : '确认删除该代码片段？',
    confirmText: '确认删除',
    tone: 'danger',
  })
  if (!confirmed) return
  try {
    await api(`/api/v1/snippets/${id}`, { method: 'DELETE' })
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '删除失败'
  }
}

onMounted(() => void load())
</script>

<template>
  <div class="page">
    <header class="top">
      <RouterLink class="back" to="/app"><ArrowLeft :size="16" />返回工作台</RouterLink>
      <Terminal :size="16" />
      <strong>命令与代码片段库</strong>
      <button type="button" class="primary" style="margin-left:auto" @click="formOpen = !formOpen">
        <Plus :size="14" />
        新建片段
      </button>
    </header>

    <main class="main">
      <div class="filters">
        <div class="search-box">
          <Search :size="14" />
          <input v-model="query" placeholder="搜索标题或命令…" @keydown.enter="load" />
        </div>
        <input v-model="category" placeholder="分类（docker/k8s/git/sql）" @keydown.enter="load" />
        <input v-model="language" placeholder="语言（bash/sql/go）" @keydown.enter="load" />
        <button type="button" class="ghost" @click="load">检索</button>
      </div>

      <p v-if="err" class="err">{{ err }}</p>
      <p v-if="notice" class="ok">{{ notice }}</p>

      <section v-if="formOpen" class="card">
        <form class="form" @submit.prevent="createSnippet">
          <div class="row2">
            <label>所属空间
              <select v-model="targetSpaceId" required>
                <option v-for="sp in allSpaces" :key="sp.id" :value="sp.id">{{ sp.name }}</option>
              </select>
            </label>
            <label>标题<input v-model="title" required placeholder="例如：查看 Pod 日志" /></label>
            <label>语言<input v-model="formLang" placeholder="bash" /></label>
            <label>分类<input v-model="formCategory" placeholder="k8s" /></label>
          </div>
          <label>说明<input v-model="description" placeholder="可选备注" /></label>
          <label>命令模板（支持 <code v-pre>{{var:default}}</code> 变量占位）
            <textarea v-model="cmdTemplate" rows="3" required placeholder="kubectl logs -n default my-pod --tail=200" />
          </label>
          <div class="actions">
            <button type="button" class="ghost" @click="formOpen = false">取消</button>
            <button type="submit" class="primary">保存片段</button>
          </div>
        </form>
      </section>

      <div v-if="!items.length" class="card muted">暂无匹配的命令或代码片段。</div>
      <div v-else class="grid">
        <article v-for="sn in items" :key="sn.id" class="card">
          <div class="card-head">
            <div>
              <strong>{{ sn.title }}</strong>
              <span class="pill">{{ sn.language }}</span>
              <span v-if="sn.category" class="pill">{{ sn.category }}</span>
              <span class="muted"> · 复制 {{ sn.use_count }} 次</span>
            </div>
            <div class="card-actions">
              <button
                v-if="spaces.hasWritableTeam && spaces.isPersonalSpace(sn.space_id)"
                type="button"
                class="ghost"
                title="将个人片段同步到团队空间"
                @click="openSnippetSync(sn)"
              >
                <Users :size="13" />同步到团队
              </button>
              <button type="button" class="ghost" @click="copySnippet(sn)"><Copy :size="13" />复制</button>
              <button type="button" class="ghost danger" @click="removeSnippet(sn.id)"><Trash2 :size="13" /></button>
            </div>
          </div>
          <p v-if="sn.description" class="muted">{{ sn.description }}</p>
          <div v-if="sn.variables_schema.length" class="vars">
            <label v-for="v in sn.variables_schema" :key="v.name">
              {{ v.name }}
              <input :value="varValues[sn.id]?.[v.name] ?? v.default" @input="setVar(sn.id, v.name, ($event.target as HTMLInputElement).value)" />
            </label>
          </div>
          <div class="cmd-preview">
            <div class="cmd-preview-head">
              <span>实时拼装命令预览</span>
              <button type="button" class="cmd-copy" @click="copySnippet(sn)"><Copy :size="12" />一键复制</button>
            </div>
            <pre><code>{{ rendered(sn) }}</code></pre>
          </div>
        </article>
      </div>
    </main>
    <TeamSyncModal
      :open="syncOpen"
      source-kind="snippet"
      :source-id="syncSnippet?.id"
      :default-title="syncSnippet?.title"
      @close="syncOpen = false"
      @synced="onSnippetSynced"
    />
  </div>
</template>

<style scoped>
.page { min-height: 100vh; background: var(--bg-canvas); color: var(--text-primary); display: grid; grid-template-rows: 52px 1fr; }
.top { display: flex; align-items: center; gap: 12px; padding: 0 20px; background: var(--bg-surface); border-bottom: 1px solid var(--border-subtle); }
.back { display: inline-flex; align-items: center; gap: 6px; color: var(--accent-primary); text-decoration: none; font-size: 13px; }
.main { padding: 20px; max-width: 1040px; width: 100%; margin: 0 auto; display: grid; align-content: start; gap: 14px; }
.filters, .card-head, .card-actions, .actions, .vars { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
.card-head { justify-content: space-between; }
.search-box { display: flex; align-items: center; gap: 6px; border: 1px solid var(--border-subtle); background: var(--bg-surface); border-radius: 8px; padding: 0 10px; flex: 1; min-width: 200px; }
.search-box input { border: 0; background: transparent; padding: 7px 0; width: 100%; }
.row2 { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 10px; }
.form { display: grid; gap: 10px; }
.form label, .vars label { display: grid; gap: 4px; font-size: 12px; color: var(--text-muted); }
input, select, textarea { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; font-family: inherit; outline: none; }
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 14px; display: grid; gap: 8px; }
.grid { display: grid; gap: 12px; }
.pill { margin-left: 6px; font-size: 11px; padding: 2px 7px; border-radius: 999px; background: var(--bg-elevated); color: var(--text-muted); }
.cmd-preview { border: 1px solid color-mix(in srgb, var(--accent-primary) 35%, var(--border-subtle)); background: var(--bg-canvas); border-radius: 10px; overflow: hidden; }
.cmd-preview-head { display: flex; justify-content: space-between; align-items: center; padding: 6px 10px; border-bottom: 1px solid var(--border-subtle); background: color-mix(in srgb, var(--accent-primary) 8%, var(--bg-surface)); font-size: 11px; color: var(--text-muted); }
.cmd-copy { display: inline-flex; align-items: center; gap: 4px; border: 1px solid color-mix(in srgb, var(--accent-primary) 40%, transparent); background: transparent; color: var(--accent-primary); border-radius: 6px; padding: 2px 8px; font-size: 11px; cursor: pointer; }
.cmd-preview pre { margin: 0; border: 0; border-radius: 0; background: transparent; padding: 10px 12px; overflow: auto; font-size: 13px; }
.primary, .ghost { display: inline-flex; align-items: center; gap: 5px; border-radius: 8px; padding: 6px 12px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.ghost.danger { color: #f87171; }
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
.err { color: #f87171; font-size: 13px; margin: 0; }
.ok { color: var(--accent-success); font-size: 13px; margin: 0; }
</style>