<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { Bot, FilePlus2, FileText, Loader2, Search, Sparkles, Terminal, X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { postSSE } from '../../lib/sse'
import { useEscapeLayer } from '../ui/dialog'

type SnippetHit = { id: string; title: string; language: string; command_template: string }

export type SearchHit = {
  chunk_id: string
  doc_id: string
  space_id: string
  space_slug: string
  space_name: string
  title: string
  doc_type: string
  heading_path: string
  snippet: string
  score: number
  stale_warning: boolean
}

type SearchResult = {
  items: SearchHit[]
  mode: 'hybrid' | 'lexical'
  degraded: boolean
  degrade_reason?: string
}

const props = defineProps<{ open: boolean; currentSpaceId?: string }>()
const emit = defineEmits<{
  close: []
  select: [hit: SearchHit]
  ask: [query: string]
}>()

const inputRef = ref<HTMLInputElement | null>(null)
const query = ref('')
const mode = ref<'hybrid' | 'lexical'>('hybrid')
const docTypeFilter = ref('')
const onlyCurrentSpace = ref(false)
const loading = ref(false)
const error = ref('')
const requestNotice = ref('')
const requestBusy = ref(false)
const result = ref<SearchResult | null>(null)
const snippetHits = ref<SnippetHit[]>([])
const activeIndex = ref(0)
const aiOverview = ref('')
const aiOverviewBusy = ref(false)
let aiOverviewAbort: AbortController | null = null
let debounceTimer: number | null = null

async function runAIOverview() {
  const hits = result.value?.items ?? []
  if (!hits.length || aiOverviewBusy.value) return
  aiOverviewAbort?.abort()
  aiOverviewAbort = new AbortController()
  aiOverview.value = ''
  aiOverviewBusy.value = true
  try {
    const contextText = hits
      .slice(0, 6)
      .map((h, i) => `[${i + 1}] ${h.title} (${h.heading_path}): ${h.snippet}`)
      .join('\n')
    await postSSE(
      '/api/v1/ai/assist',
      { action: 'summarize', selection_md: `用户检索：${query.value.trim()}\n\n命中片段：\n${contextText}` },
      ({ event, data }) => {
        if (event === 'delta') {
          const payload = data as { content?: string }
          if (payload?.content) aiOverview.value += payload.content
        }
      },
      aiOverviewAbort.signal,
    )
  } catch (err) {
    if ((err as Error)?.name !== 'AbortError') {
      error.value = err instanceof ApiClientError ? err.message : '生成 AI 速览失败'
    }
  } finally {
    aiOverviewBusy.value = false
    aiOverviewAbort = null
  }
}

function escapeHtml(text: string) {
  return text.replace(/[&<>"']/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch] || ch))
}

function highlightSnippet(snippet: string, q: string) {
  const safe = escapeHtml(snippet)
  const terms = q
    .trim()
    .split(/\s+/)
    .filter((t) => t.length >= 2)
    .slice(0, 6)
  if (!terms.length) return safe
  const pattern = terms.map((t) => escapeHtml(t).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|')
  return safe.replace(new RegExp(`(${pattern})`, 'gi'), '<mark>$1</mark>')
}

async function runSearch() {
  const trimmed = query.value.trim()
  if (!trimmed) {
    result.value = null
    snippetHits.value = []
    error.value = ''
    requestNotice.value = ''
    return
  }
  loading.value = true
  error.value = ''
  requestNotice.value = ''
  aiOverview.value = ''
  aiOverviewAbort?.abort()
  try {
    const [res, snips] = await Promise.all([
      api<SearchResult>('/api/v1/search', {
        method: 'POST',
        body: JSON.stringify({
          query: trimmed,
          mode: mode.value,
          space_ids: onlyCurrentSpace.value && props.currentSpaceId ? [props.currentSpaceId] : undefined,
          doc_types: docTypeFilter.value ? [docTypeFilter.value] : undefined,
          limit: 15,
        }),
      }),
      api<SnippetHit[]>(`/api/v1/snippets?q=${encodeURIComponent(trimmed)}`).catch(() => []),
    ])
    result.value = res
    snippetHits.value = snips.slice(0, 5)
    activeIndex.value = 0
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '搜索失败'
  } finally {
    loading.value = false
  }
}

watch(
  () => props.open,
  async (val) => {
    if (val) {
      await nextTick()
      inputRef.value?.focus()
    }
  },
)

watch([query, mode, docTypeFilter, onlyCurrentSpace], () => {
  if (debounceTimer) window.clearTimeout(debounceTimer)
  debounceTimer = window.setTimeout(() => void runSearch(), 220)
})

useEscapeLayer(() => props.open, () => emit('close'), 100)

function onKeydown(event: KeyboardEvent) {
  const items = result.value?.items ?? []
  if (event.key === 'ArrowDown' && items.length) {
    event.preventDefault()
    activeIndex.value = (activeIndex.value + 1) % items.length
  } else if (event.key === 'ArrowUp' && items.length) {
    event.preventDefault()
    activeIndex.value = (activeIndex.value - 1 + items.length) % items.length
  } else if (event.key === 'Enter' && items[activeIndex.value]) {
    event.preventDefault()
    emit('select', items[activeIndex.value])
    emit('close')
  }
}

function askWithAI() {
  const q = query.value.trim()
  if (!q) return
  emit('ask', q)
  emit('close')
}

async function createDocRequest() {
  const q = query.value.trim()
  if (!q || !props.currentSpaceId || requestBusy.value) return
  requestBusy.value = true
  error.value = ''
  requestNotice.value = ''
  try {
    await api(`/api/v1/spaces/${props.currentSpaceId}/doc-requests`, {
      method: 'POST',
      body: JSON.stringify({ title: q, description: `检索无果时从 Cmd+K 发起：${q}` }),
    })
    requestNotice.value = `已发起求补档「${q}」，可在「求补档」页面查看或催更。`
  } catch (err) {
    error.value = err instanceof ApiClientError ? err.message : '发起求补档失败'
  } finally {
    requestBusy.value = false
  }
}

function copySnippetHit(s: SnippetHit) {
  void navigator.clipboard?.writeText(s.command_template)
  void api(`/api/v1/snippets/${s.id}/use`, { method: 'POST' }).catch(() => {})
  emit('close')
}
</script>

<template>
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="palette-mask" @click.self="emit('close')" @keydown="onKeydown">
        <div class="palette" role="dialog" aria-modal="true" aria-label="全局混合搜索">
          <div class="palette-head">
            <Search :size="17" class="muted-icon" />
            <input
              ref="inputRef"
              v-model="query"
              placeholder="搜索文档、错误码（如 ERR_CONN_RESET）、函数名或自然语言…"
            />
            <Loader2 v-if="loading" :size="15" class="spin muted-icon" />
            <button type="button" class="icon-btn" title="关闭 (Esc)" aria-label="关闭" @click="emit('close')">
              <X :size="15" />
            </button>
          </div>

        <div class="palette-filters">
          <button type="button" :class="{ active: mode === 'hybrid' }" @click="mode = 'hybrid'">混合检索</button>
          <button type="button" :class="{ active: mode === 'lexical' }" @click="mode = 'lexical'">词法精确</button>
          <button type="button" :class="{ active: onlyCurrentSpace }" :disabled="!currentSpaceId" @click="onlyCurrentSpace = !onlyCurrentSpace">仅当前空间</button>
          <select v-model="docTypeFilter">
            <option value="">全部类型</option>
            <option value="rfc">RFC / ADR</option>
            <option value="tech_doc">技术文档</option>
            <option value="faq">排障 FAQ</option>
            <option value="blog">技术博客</option>
          </select>
          <button
            v-if="result?.items.length"
            type="button"
            class="ai-overview-btn"
            :disabled="aiOverviewBusy"
            @click="runAIOverview"
          >
            <Sparkles :size="12" />
            {{ aiOverviewBusy ? '速览生成中…' : 'AI 速览' }}
          </button>
        </div>

        <p v-if="result?.degraded" class="degrade-tip">{{ result.degrade_reason }}</p>
        <p v-if="error" class="err-tip">{{ error }}</p>

        <div class="palette-body">
          <section v-if="aiOverview || aiOverviewBusy" class="ai-overview-card">
            <div class="ai-ov-head"><Sparkles :size="12" /><strong>AI 搜索速览</strong></div>
            <p>{{ aiOverview || '正在提炼命中片段要点…' }}</p>
          </section>
          <div v-if="!query.trim()" class="hint-empty">
            输入关键词、错误码或问题开始检索。支持方向键选择，Enter 直达文档。
          </div>
          <div v-else-if="result && !result.items.length && !loading" class="hint-empty">
            <p>未检索到匹配内容。</p>
            <div style="display:flex;gap:8px;flex-wrap:wrap;justify-content:center">
              <button type="button" class="ask-btn" @click="askWithAI">
                <Bot :size="14" />
                向 AI 助手提问「{{ query.trim() }}」
              </button>
              <button v-if="currentSpaceId" type="button" class="ask-btn" :disabled="requestBusy" @click="createDocRequest">
                <FilePlus2 :size="14" />
                {{ requestBusy ? '提交中…' : `求补档「${query.trim()}」` }}
              </button>
            </div>
            <p v-if="requestNotice" style="color:var(--accent-success);margin:0">{{ requestNotice }}</p>
          </div>
          <button
            v-for="(item, idx) in result?.items ?? []"
            :key="item.chunk_id"
            type="button"
            class="hit-row"
            :class="{ active: idx === activeIndex }"
            @mouseenter="activeIndex = idx"
            @click="emit('select', item); emit('close')"
          >
            <div class="hit-head">
              <FileText :size="14" />
              <strong>{{ item.title }}</strong>
              <span class="hit-space">{{ item.space_name }}</span>
              <span v-if="item.stale_warning" class="hit-stale">可能过期</span>
              <span class="hit-score">{{ item.score.toFixed(2) }}</span>
            </div>
            <p class="hit-path">{{ item.heading_path }}</p>
            <p class="hit-snippet" v-html="highlightSnippet(item.snippet, query)" />
          </button>
          <template v-if="snippetHits.length">
            <div class="hit-path" style="padding:6px 12px 2px">命令 / 代码片段（点击复制）</div>
            <button
              v-for="sn in snippetHits"
              :key="sn.id"
              type="button"
              class="hit-row"
              @click="copySnippetHit(sn)"
            >
              <div class="hit-head">
                <Terminal :size="13" />
                <strong>{{ sn.title }}</strong>
                <span class="hit-space">{{ sn.language }}</span>
              </div>
              <p class="hit-path">{{ sn.command_template }}</p>
            </button>
          </template>
        </div>

        <div v-if="query.trim()" class="palette-foot">
          <span>↑↓ 选择 · Enter 打开 · Esc 关闭</span>
          <button type="button" class="ask-link" @click="askWithAI">
            <Bot :size="13" />
            用 AI 总结回答
          </button>
        </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.palette-mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 100; display: grid; place-items: start center; padding: 10vh 16px 16px; }
.palette { width: min(680px, 100%); max-height: 76vh; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; display: grid; grid-template-rows: auto auto auto minmax(0, 1fr) auto; overflow: hidden; box-shadow: var(--shadow-lg); }
.palette-head { display: flex; align-items: center; gap: 10px; padding: 12px 14px; border-bottom: 1px solid var(--border-subtle); }
.palette-head input { flex: 1; border: 0; background: transparent; color: var(--text-primary); font-size: 15px; outline: none; }
.muted-icon { color: var(--text-muted); flex-shrink: 0; }
.icon-btn { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; padding: 4px; border-radius: 7px; transition: background-color 0.14s ease, color 0.14s ease; }
.icon-btn:hover { background: var(--bg-elevated); color: var(--text-primary); }
.palette-filters { display: flex; gap: 6px; align-items: center; padding: 8px 14px; border-bottom: 1px solid var(--border-subtle); flex-wrap: wrap; }
.palette-filters button, .palette-filters select { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 999px; padding: 3px 10px; font-size: 12px; cursor: pointer; }
.palette-filters button.active { border-color: var(--accent-primary); color: var(--accent-primary); background: var(--accent-soft); }
.ai-overview-btn { margin-left: auto; display: inline-flex; align-items: center; gap: 4px; border-color: color-mix(in srgb, var(--accent-primary) 45%, transparent) !important; color: var(--accent-primary) !important; }
.ai-overview-card { margin: 4px 4px 8px; padding: 10px 12px; border-radius: 10px; border: 1px solid color-mix(in srgb, var(--accent-primary) 35%, transparent); background: var(--accent-soft); display: grid; gap: 4px; font-size: 12px; }
.ai-ov-head { display: flex; align-items: center; gap: 5px; color: var(--accent-primary); }
.ai-overview-card p { margin: 0; white-space: pre-wrap; line-height: 1.5; color: var(--text-primary); }
.degrade-tip { margin: 0; padding: 6px 14px; font-size: 12px; color: var(--accent-warning); background: var(--accent-warning-soft); }
.err-tip { margin: 0; padding: 6px 14px; font-size: 12px; color: var(--accent-danger); }
.palette-body { overflow: auto; padding: 8px; display: grid; gap: 4px; align-content: start; }
.hint-empty { padding: 28px 16px; text-align: center; color: var(--text-muted); font-size: 13px; display: grid; gap: 10px; justify-items: center; }
.hit-row { width: 100%; border: 1px solid transparent; background: transparent; color: var(--text-primary); text-align: left; padding: 10px 12px; border-radius: 8px; cursor: pointer; display: grid; gap: 3px; }
.hit-row.active { background: var(--bg-elevated); border-color: color-mix(in srgb, var(--accent-primary) 40%, transparent); }
.hit-head { display: flex; align-items: center; gap: 6px; font-size: 13px; }
.hit-space { font-size: 11px; color: var(--text-muted); background: var(--bg-canvas); padding: 1px 6px; border-radius: 999px; }
.hit-stale { font-size: 11px; color: var(--accent-warning); }
.hit-score { margin-left: auto; font-size: 11px; color: var(--text-muted); font-family: monospace; }
.hit-path { margin: 0; font-size: 11px; color: var(--text-muted); }
.hit-snippet { margin: 0; font-size: 12px; color: var(--text-primary); opacity: 0.88; line-height: 1.5; }
.hit-snippet :deep(mark) { background: color-mix(in srgb, var(--accent-primary) 30%, transparent); color: var(--text-primary); border-radius: 3px; padding: 0 2px; }
.palette-foot { display: flex; justify-content: space-between; align-items: center; padding: 8px 14px; border-top: 1px solid var(--border-subtle); font-size: 12px; color: var(--text-muted); }
.ask-btn, .ask-link { display: inline-flex; align-items: center; gap: 6px; border: 1px solid var(--accent-primary); background: color-mix(in srgb, var(--accent-primary) 15%, transparent); color: var(--accent-primary); border-radius: 8px; padding: 4px 10px; font-size: 12px; cursor: pointer; }
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
</style>
