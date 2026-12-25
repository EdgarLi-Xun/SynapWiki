<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { ArrowLeft, CheckCircle2, FilePlus2, FileQuestion, Hand, Plus, ThumbsUp } from 'lucide-vue-next'
import { useRouter } from 'vue-router'
import { api, ApiClientError } from '../lib/api'
import { useSpaceStore } from '../stores/space'

type DocRequest = {
  id: string
  title: string
  description: string | null
  status: 'open' | 'claimed' | 'resolved' | 'closed'
  upvote_count: number
  created_at: string
}

type Insights = {
  doc_count: number
  stale_doc_count: number
  open_request_count: number
  no_answer_count: number
  downvote_count: number
  top_tags: { tag: string; count: number }[]
  top_terms?: { tag: string; count: number }[]
}

const spaces = useSpaceStore()
const router = useRouter()
const items = ref<DocRequest[]>([])
const insights = ref<Insights | null>(null)
const title = ref('')
const description = ref('')
const err = ref('')

const allSpaces = computed(() => [...spaces.personal, ...spaces.team])

async function load() {
  if (!spaces.currentId) return
  err.value = ''
  try {
    const [reqs, ins] = await Promise.all([
      api<DocRequest[]>(`/api/v1/spaces/${spaces.currentId}/doc-requests`),
      api<Insights>(`/api/v1/spaces/${spaces.currentId}/insights`),
    ])
    items.value = reqs
    insights.value = ins
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '加载求补档与洞察失败'
  }
}

async function createReq() {
  if (!spaces.currentId || !title.value.trim()) return
  err.value = ''
  try {
    await api(`/api/v1/spaces/${spaces.currentId}/doc-requests`, {
      method: 'POST',
      body: JSON.stringify({ title: title.value.trim(), description: description.value.trim() }),
    })
    title.value = ''
    description.value = ''
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '提交求补档失败'
  }
}

async function act(id: string, action: 'upvote' | 'claim' | 'resolve') {
  err.value = ''
  try {
    await api(`/api/v1/doc-requests/${id}/${action}`, { method: 'POST', body: JSON.stringify({}) })
    await load()
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '操作失败'
  }
}

async function createFAQ(faqTitle: string, desc?: string | null) {
  if (!spaces.currentId) return
  err.value = ''
  try {
    const doc = await api<{ id: string }>(`/api/v1/spaces/${spaces.currentId}/documents`, {
      method: 'POST',
      body: JSON.stringify({
        is_folder: false,
        title: faqTitle,
        doc_type: 'faq',
        content_md: `# ${faqTitle}\n\n## 现象与报错关键词\n\n${desc || faqTitle}\n\n## 根因分析\n\n待补充\n\n## 解决方案\n\n待补充\n`,
      }),
    })
    void router.push({ path: '/app', query: { doc: doc.id } })
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '创建 FAQ 失败'
  }
}

onMounted(async () => {
  await spaces.load()
  await load()
})
watch(() => spaces.currentId, () => void load())
</script>

<template>
  <div class="page">
    <header class="top">
      <RouterLink class="back" to="/app"><ArrowLeft :size="16" />返回工作台</RouterLink>
      <FileQuestion :size="16" />
      <strong>求补档与知识洞察</strong>
      <select class="sp-sel" :value="spaces.currentId" @change="spaces.select(($event.target as HTMLSelectElement).value)">
        <option v-for="sp in allSpaces" :key="sp.id" :value="sp.id">{{ sp.name }}</option>
      </select>
    </header>

    <main class="main">
      <p v-if="err" class="err">{{ err }}</p>

      <section v-if="insights" class="kpi-grid">
        <div class="kpi"><span>文档总数</span><strong>{{ insights.doc_count }}</strong></div>
        <div class="kpi warn"><span>待复核过期</span><strong>{{ insights.stale_doc_count }}</strong></div>
        <div class="kpi"><span>待补档需求</span><strong>{{ insights.open_request_count }}</strong></div>
        <div class="kpi warn"><span>本人无答案</span><strong>{{ insights.no_answer_count }}</strong></div>
        <div class="kpi warn"><span>本人点踩</span><strong>{{ insights.downvote_count }}</strong></div>
      </section>

      <section v-if="insights?.top_tags.length || insights?.top_terms?.length" class="card">
        <template v-if="insights?.top_tags.length">
          <strong>热门标签</strong>
          <div class="tags">
            <span v-for="t in insights.top_tags" :key="t.tag" class="tag">#{{ t.tag }} ({{ t.count }})</span>
          </div>
        </template>
        <template v-if="insights?.top_terms?.length">
          <strong>高频未命中 / 点踩热词（点击一键沉淀 FAQ）</strong>
          <div class="tags">
            <button v-for="term in insights.top_terms" :key="term.tag" type="button" class="term-btn" @click="createFAQ(`FAQ: ${term.tag}`)">
              <FilePlus2 :size="11" />{{ term.tag }} ({{ term.count }})
            </button>
          </div>
        </template>
      </section>

      <section class="card">
        <strong>发起求补档（Doc Request）</strong>
        <form class="form" @submit.prevent="createReq">
          <input v-model="title" required placeholder="想补什么文档？例如：k8s OOMKilled 排查手册" />
          <div class="row">
            <input v-model="description" placeholder="可选补充背景、报错关键词或关联工单" />
            <button type="submit" class="primary"><Plus :size="14" />发起</button>
          </div>
        </form>
      </section>

      <div v-if="!items.length" class="card muted">当前空间暂无求补档条目。</div>
      <div v-else class="list">
        <article v-for="it in items" :key="it.id" class="card req">
          <div class="req-head">
            <strong>{{ it.title }}</strong>
            <span class="pill" :class="it.status">{{ it.status }}</span>
          </div>
          <p v-if="it.description" class="muted">{{ it.description }}</p>
          <div class="actions">
            <button type="button" class="ghost" @click="act(it.id, 'upvote')"><ThumbsUp :size="13" />催更 {{ it.upvote_count }}</button>
            <button v-if="it.status === 'open'" type="button" class="ghost" @click="act(it.id, 'claim')"><Hand :size="13" />认领</button>
            <button v-if="it.status !== 'resolved'" type="button" class="ghost" @click="act(it.id, 'resolve')"><CheckCircle2 :size="13" />标记已补齐</button>
            <button type="button" class="ghost" @click="createFAQ(it.title, it.description)"><FilePlus2 :size="13" />沉淀为 FAQ</button>
          </div>
        </article>
      </div>
    </main>
  </div>
</template>

<style scoped>
.page { min-height: 100vh; background: var(--bg-canvas); color: var(--text-primary); display: grid; grid-template-rows: 52px 1fr; }
.top { display: flex; align-items: center; gap: 12px; padding: 0 20px; background: var(--bg-surface); border-bottom: 1px solid var(--border-subtle); }
.back { display: inline-flex; align-items: center; gap: 6px; color: var(--accent-primary); text-decoration: none; font-size: 13px; }
.sp-sel { margin-left: auto; border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 5px 10px; font-size: 13px; }
.main { padding: 20px; max-width: 980px; width: 100%; margin: 0 auto; display: grid; align-content: start; gap: 14px; }
.kpi-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(140px, 1fr)); gap: 10px; }
.kpi { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px; display: grid; gap: 4px; }
.kpi span { font-size: 11px; color: var(--text-muted); }
.kpi strong { font-size: 22px; }
.kpi.warn strong { color: var(--accent-warning); }
.card { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 14px; display: grid; gap: 8px; }
.tags, .row, .actions, .req-head { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
.req-head { justify-content: space-between; }
.tag { background: var(--bg-elevated); color: var(--accent-primary); padding: 2px 8px; border-radius: 999px; font-size: 12px; }
.term-btn { display: inline-flex; align-items: center; gap: 4px; border: 1px solid color-mix(in srgb, var(--accent-warning) 45%, transparent); background: color-mix(in srgb, var(--accent-warning) 10%, transparent); color: var(--accent-warning); padding: 2px 8px; border-radius: 999px; font-size: 12px; cursor: pointer; }
.form { display: grid; gap: 8px; }
.row input { flex: 1; }
input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 7px 10px; font-size: 13px; }
.list { display: grid; gap: 10px; }
.pill { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--bg-elevated); }
.pill.resolved { color: var(--accent-success); }
.pill.claimed { color: var(--accent-warning); }
.primary, .ghost { display: inline-flex; align-items: center; gap: 5px; border-radius: 8px; padding: 6px 12px; cursor: pointer; font-size: 12px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
.err { color: #f87171; font-size: 13px; margin: 0; }
</style>