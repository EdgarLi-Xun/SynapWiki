<script setup lang="ts">
import { computed, ref } from 'vue'
import { Check, Copy, History, Lock, Minimize2, RotateCw, Sparkles, Square, Trash2, Users, X } from 'lucide-vue-next'
import { marked } from 'marked'
import { sanitizeHtml } from '../../lib/sanitize'
import { useEscapeLayer } from '../ui/dialog'

export type QuizRecordItem = {
  id: string
  roadmap_id: string
  node_id: string
  user_id: string
  author_name?: string
  can_edit?: boolean
  visibility?: 'private' | 'roadmap'
  content_md: string
  model_name: string
  prompt_tokens: number
  completion_tokens: number
  created_at: string
}

const props = defineProps<{
  open: boolean
  nodeTitle: string
  nodeMeta: string
  records: QuizRecordItem[]
  selectedId: string | null
  draftText: string
  busy: boolean
  loadingList: boolean
  error: string
  isTeamSpace?: boolean
  canSyncToTeam?: boolean
}>()

const emit = defineEmits<{
  close: []
  restore: []
  select: [id: string]
  generate: []
  stop: []
  delete: [id: string]
  toggleVisibility: [rec: QuizRecordItem]
  syncToTeam: [rec: QuizRecordItem]
}>()

const copied = ref(false)
let copyTimer: number | null = null

useEscapeLayer(() => props.open, () => emit('close'))

const activeRecord = computed(() =>
  props.selectedId && props.selectedId !== 'draft'
    ? props.records.find((r) => r.id === props.selectedId) ?? null
    : null,
)

const activeContent = computed(() => {
  if (props.selectedId === 'draft') return props.draftText
  return activeRecord.value?.content_md ?? ''
})

const renderedHtml = computed(() => {
  const src = activeContent.value.trim()
  if (!src) return ''
  const parsed = marked.parse(src, { async: false, breaks: true, gfm: true })
  return sanitizeHtml(typeof parsed === 'string' ? parsed : '')
})

function formatTime(raw: string): string {
  const dt = new Date(raw)
  if (Number.isNaN(dt.getTime())) return raw
  const m = String(dt.getMonth() + 1).padStart(2, '0')
  const d = String(dt.getDate()).padStart(2, '0')
  const hh = String(dt.getHours()).padStart(2, '0')
  const mm = String(dt.getMinutes()).padStart(2, '0')
  return `${m}/${d} ${hh}:${mm}`
}

function versionLabel(idx: number): string {
  const num = props.records.length - idx
  return idx === 0 ? `第 ${num} 次 · 最新` : `第 ${num} 次`
}

async function copyContent() {
  const text = activeContent.value.trim()
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    copied.value = true
    if (copyTimer) window.clearTimeout(copyTimer)
    copyTimer = window.setTimeout(() => {
      copied.value = false
    }, 1500)
  } catch {
    copied.value = false
  }
}
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="qz-mask" role="dialog" aria-modal="true" aria-label="节点自测详情" @click.self="emit('close')">
      <section class="qz-dialog">
        <header class="qz-head">
          <div class="qz-title-wrap">
            <h3>
              <Sparkles :size="15" class="qz-spark" />
              <span>节点自测</span>
            </h3>
            <div class="qz-target-row">
              <strong class="qz-target">{{ nodeTitle }}</strong>
              <span v-if="nodeMeta" class="qz-meta">{{ nodeMeta }}</span>
            </div>
          </div>
          <div class="qz-head-actions">
            <button
              v-if="busy"
              type="button"
              class="qz-btn danger"
              title="停止当前生成"
              @click="emit('stop')"
            >
              <Square :size="12" />
              <span>停止</span>
            </button>
            <button
              v-else
              type="button"
              class="qz-btn primary"
              title="再生成一份新的自测题并保存"
              @click="emit('generate')"
            >
              <RotateCw :size="13" />
              <span>再次生成</span>
            </button>
            <button type="button" class="qz-btn" title="还原到右侧栏" @click="emit('restore')">
              <Minimize2 :size="13" />
              <span>还原</span>
            </button>
            <button type="button" class="qz-icon-btn" aria-label="关闭弹窗" @click="emit('close')">
              <X :size="16" />
            </button>
          </div>
        </header>

        <div class="qz-body">
          <aside class="qz-sidebar">
            <div class="qz-side-head">
              <History :size="13" />
              <span>历史记录（{{ records.length }}）</span>
            </div>

            <div class="qz-history-list">
              <button
                v-if="busy || (selectedId === 'draft' && draftText)"
                type="button"
                class="qz-hist-item draft"
                :class="{ active: selectedId === 'draft' }"
                @click="emit('select', 'draft')"
              >
                <div class="qz-hist-top">
                  <strong>{{ busy ? '正在生成…' : '未保存草稿' }}</strong>
                  <span v-if="busy" class="qz-pill live">生成中</span>
                </div>
                <span class="qz-hist-sub">完成后自动保存到记录列表</span>
              </button>

              <p v-if="loadingList && !records.length" class="qz-hist-empty">正在加载历史记录…</p>
              <p v-else-if="!records.length && !busy" class="qz-hist-empty">暂无历史自测题记录</p>

              <div
                v-for="(rec, idx) in records"
                :key="rec.id"
                class="qz-hist-item"
                :class="{ active: selectedId === rec.id }"
                role="button"
                tabindex="0"
                @click="emit('select', rec.id)"
                @keydown.enter.prevent="emit('select', rec.id)"
                @keydown.space.prevent="emit('select', rec.id)"
              >
                <div class="qz-hist-top">
                  <strong>{{ versionLabel(idx) }}</strong>
                  <button
                    v-if="rec.can_edit !== false"
                    type="button"
                    class="qz-del-btn"
                    title="删除此条记录"
                    aria-label="删除此条记录"
                    @click.stop="emit('delete', rec.id)"
                  >
                    <Trash2 :size="12" />
                  </button>
                </div>
                <span class="qz-hist-sub">
                  {{ formatTime(rec.created_at) }}
                  <template v-if="rec.author_name && rec.can_edit === false"> · {{ rec.author_name }}</template>
                  <template v-else-if="rec.visibility === 'roadmap'"> · 团队共享</template>
                </span>
                <span v-if="rec.model_name" class="qz-hist-model" :title="rec.model_name">{{ rec.model_name }}</span>
              </div>
            </div>
          </aside>

          <main class="qz-reader">
            <div v-if="activeRecord || activeContent" class="qz-reader-bar">
              <div class="qz-reader-meta">
                <template v-if="activeRecord">
                  <span>{{ formatTime(activeRecord.created_at) }}</span>
                  <span v-if="activeRecord.model_name" class="qz-dot">·</span>
                  <span v-if="activeRecord.model_name">{{ activeRecord.model_name }}</span>
                  <span v-if="activeRecord.completion_tokens" class="qz-dot">·</span>
                  <span v-if="activeRecord.completion_tokens">
                    Tokens: {{ activeRecord.prompt_tokens }} / {{ activeRecord.completion_tokens }}
                  </span>
                </template>
                <span v-else-if="busy">AI 正在生成新的自测题…</span>
              </div>
              <div class="qz-reader-actions">
                <button
                  v-if="activeRecord && isTeamSpace && activeRecord.can_edit !== false"
                  type="button"
                  class="qz-btn sm"
                  :title="activeRecord.visibility === 'roadmap' ? '改为仅自己可见' : '设为团队路线图成员可见'"
                  @click="emit('toggleVisibility', activeRecord)"
                >
                  <Users v-if="activeRecord.visibility === 'roadmap'" :size="12" />
                  <Lock v-else :size="12" />
                  <span>{{ activeRecord.visibility === 'roadmap' ? '团队可见' : '仅自己' }}</span>
                </button>
                <button
                  v-if="activeRecord && canSyncToTeam && activeRecord.can_edit !== false"
                  type="button"
                  class="qz-btn sm"
                  title="将此自测题同步为团队空间文档"
                  @click="emit('syncToTeam', activeRecord)"
                >
                  <Users :size="12" />
                  <span>同步到团队</span>
                </button>
                <button v-if="activeContent" type="button" class="qz-btn sm" @click="copyContent">
                  <Check v-if="copied" :size="12" />
                  <Copy v-else :size="12" />
                  <span>{{ copied ? '已复制' : '复制 Markdown' }}</span>
                </button>
                <button
                  v-if="activeRecord && activeRecord.can_edit !== false"
                  type="button"
                  class="qz-btn sm danger-outline"
                  @click="emit('delete', activeRecord.id)"
                >
                  <Trash2 :size="12" />
                  <span>删除</span>
                </button>
              </div>
            </div>

            <p v-if="error" class="qz-err">{{ error }}</p>

            <!-- eslint-disable-next-line vue/no-v-html -->
            <div v-if="renderedHtml" class="qz-md" v-html="renderedHtml" />
            <div v-else-if="busy" class="qz-empty">
              <Sparkles :size="20" class="qz-spark" />
              <p>AI 正在生成自测题，请稍候…</p>
            </div>
            <div v-else-if="!error" class="qz-empty">
              <History :size="22" />
              <p>当前节点还没有已保存的自测题记录。</p>
              <button type="button" class="qz-btn primary" @click="emit('generate')">
                <Sparkles :size="13" />
                <span>立即生成一份</span>
              </button>
            </div>
          </main>
        </div>
      </section>
    </div>
  </Teleport>
</template>

<style scoped>
.qz-mask {
  position: fixed;
  inset: 0;
  z-index: 130;
  display: grid;
  place-items: center;
  padding: 20px;
  background: var(--dialog-backdrop);
  backdrop-filter: blur(4px);
  -webkit-backdrop-filter: blur(4px);
}

.qz-dialog {
  width: min(1040px, 94vw);
  height: min(86vh, 880px);
  background: var(--bg-surface);
  color: var(--text-primary);
  border: 1px solid var(--border-subtle);
  border-radius: 14px;
  box-shadow: var(--shadow-lg);
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.qz-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
  padding: 14px 18px;
  border-bottom: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  flex-shrink: 0;
}

.qz-title-wrap {
  min-width: 0;
  display: grid;
  gap: 4px;
}

.qz-title-wrap h3 {
  margin: 0;
  font-size: 15px;
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.qz-spark {
  color: var(--accent-primary);
}

.qz-target-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.qz-target {
  font-size: 13px;
  font-weight: 600;
  color: var(--accent-primary);
  padding: 2px 8px;
  border-radius: var(--radius-xs);
  background: var(--accent-soft);
}

.qz-meta {
  font-size: 12px;
  color: var(--text-muted);
}

.qz-head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.qz-btn {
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
}

.qz-btn:hover {
  background: var(--bg-elevated);
  border-color: var(--border-strong);
}

.qz-btn.primary {
  border-color: var(--accent-primary);
  background: var(--accent-primary);
  color: #fff;
}

.qz-btn.primary:hover {
  filter: brightness(1.06);
}

.qz-btn.danger {
  border-color: color-mix(in srgb, var(--accent-danger) 45%, transparent);
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
}

.qz-btn.danger-outline {
  color: var(--accent-danger);
}

.qz-btn.danger-outline:hover {
  border-color: color-mix(in srgb, var(--accent-danger) 45%, transparent);
  background: var(--accent-danger-soft);
}

.qz-btn.sm {
  height: 26px;
  padding: 0 9px;
  font-size: 11.5px;
}

.qz-icon-btn {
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

.qz-icon-btn:hover {
  background: var(--bg-elevated);
  color: var(--text-primary);
}

.qz-body {
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: 240px minmax(0, 1fr);
}

.qz-sidebar {
  border-right: 1px solid var(--border-subtle);
  background: color-mix(in srgb, var(--bg-canvas) 65%, var(--bg-surface));
  display: flex;
  flex-direction: column;
  min-height: 0;
}

.qz-side-head {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 12px 14px;
  font-size: 12px;
  font-weight: 600;
  color: var(--text-secondary);
  border-bottom: 1px solid var(--border-subtle);
  flex-shrink: 0;
}

.qz-history-list {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 10px;
  display: grid;
  align-content: start;
  gap: 6px;
}

.qz-hist-item {
  width: 100%;
  text-align: left;
  border: 1px solid var(--border-subtle);
  background: var(--bg-surface);
  color: var(--text-primary);
  border-radius: 9px;
  padding: 9px 10px;
  display: grid;
  gap: 3px;
  cursor: pointer;
  transition: border-color 0.14s ease, background-color 0.14s ease;
}

.qz-hist-item:hover {
  border-color: var(--border-strong);
  background: var(--bg-elevated);
}

.qz-hist-item.active {
  border-color: var(--accent-primary);
  background: var(--accent-soft);
}

.qz-hist-item.draft {
  border-style: dashed;
}

.qz-hist-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  font-size: 12.5px;
}

.qz-hist-top strong {
  font-weight: 600;
}

.qz-hist-sub {
  font-size: 11.5px;
  color: var(--text-muted);
}

.qz-hist-model {
  font-size: 11px;
  color: var(--text-secondary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.qz-pill.live {
  font-size: 10.5px;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent-primary);
}

.qz-del-btn {
  width: 22px;
  height: 22px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
}

.qz-del-btn:hover {
  background: var(--accent-danger-soft);
  color: var(--accent-danger);
}

.qz-hist-empty {
  margin: 12px 4px;
  font-size: 12px;
  color: var(--text-muted);
  text-align: center;
}

.qz-reader {
  min-width: 0;
  min-height: 0;
  overflow: auto;
  padding: 18px 24px 26px;
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.qz-reader-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding-bottom: 10px;
  border-bottom: 1px solid var(--border-subtle);
}

.qz-reader-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--text-muted);
}

.qz-dot {
  opacity: 0.6;
}

.qz-reader-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

.qz-err {
  margin: 0;
  padding: 10px 12px;
  border-radius: 9px;
  font-size: 13px;
  color: var(--accent-danger);
  background: var(--accent-danger-soft);
  border: 1px solid color-mix(in srgb, var(--accent-danger) 30%, transparent);
}

.qz-empty {
  flex: 1;
  min-height: 220px;
  display: grid;
  place-items: center;
  align-content: center;
  gap: 10px;
  color: var(--text-muted);
  font-size: 13px;
  text-align: center;
}

.qz-empty p {
  margin: 0;
}

.qz-md {
  font-size: 14.5px;
  line-height: 1.75;
  color: var(--text-primary);
  word-break: break-word;
}

.qz-md :deep(h1),
.qz-md :deep(h2),
.qz-md :deep(h3),
.qz-md :deep(h4) {
  margin: 18px 0 8px;
  line-height: 1.4;
  color: var(--text-primary);
  font-weight: 700;
}

.qz-md :deep(h1) { font-size: 19px; }
.qz-md :deep(h2) { font-size: 16.5px; padding-bottom: 4px; border-bottom: 1px solid var(--border-subtle); }
.qz-md :deep(h3) { font-size: 15px; }
.qz-md :deep(h4) { font-size: 14px; }
.qz-md :deep(*:first-child) { margin-top: 0; }

.qz-md :deep(p) {
  margin: 0 0 10px;
}

.qz-md :deep(ul),
.qz-md :deep(ol) {
  margin: 6px 0 12px;
  padding-left: 22px;
}

.qz-md :deep(li) {
  margin-bottom: 5px;
}

.qz-md :deep(blockquote) {
  margin: 10px 0;
  padding: 8px 14px;
  border-left: 3px solid var(--accent-primary);
  background: var(--bg-canvas);
  color: var(--text-secondary);
  border-radius: 0 8px 8px 0;
}

.qz-md :deep(code) {
  font-family: var(--font-mono);
  font-size: 13px;
  padding: 1px 6px;
  border-radius: 5px;
  background: var(--bg-elevated);
  color: var(--text-primary);
}

.qz-md :deep(pre) {
  margin: 10px 0 14px;
  padding: 12px 14px;
  border-radius: 10px;
  background: var(--bg-canvas);
  border: 1px solid var(--border-subtle);
  overflow: auto;
}

.qz-md :deep(pre code) {
  padding: 0;
  background: transparent;
  font-size: 12.5px;
  line-height: 1.6;
}

.qz-md :deep(details) {
  margin: 12px 0;
  border: 1px solid var(--border-subtle);
  border-radius: 10px;
  background: var(--bg-canvas);
  padding: 10px 14px;
}

.qz-md :deep(summary) {
  cursor: pointer;
  font-weight: 600;
  color: var(--accent-primary);
  user-select: none;
}

.qz-md :deep(details[open] summary) {
  margin-bottom: 10px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--border-subtle);
}

.qz-md :deep(table) {
  width: 100%;
  border-collapse: collapse;
  margin: 10px 0 14px;
  font-size: 13.5px;
}

.qz-md :deep(th),
.qz-md :deep(td) {
  border: 1px solid var(--border-subtle);
  padding: 6px 10px;
  text-align: left;
}

.qz-md :deep(th) {
  background: var(--bg-canvas);
  font-weight: 600;
}

.qz-md :deep(hr) {
  border: 0;
  border-top: 1px solid var(--border-subtle);
  margin: 14px 0;
}

@media (max-width: 760px) {
  .qz-mask {
    padding: 8px;
  }
  .qz-dialog {
    width: 100%;
    height: 92vh;
  }
  .qz-head {
    flex-direction: column;
  }
  .qz-head-actions {
    width: 100%;
    justify-content: flex-end;
    flex-wrap: wrap;
  }
  .qz-body {
    grid-template-columns: 1fr;
    grid-template-rows: auto minmax(0, 1fr);
  }
  .qz-sidebar {
    border-right: 0;
    border-bottom: 1px solid var(--border-subtle);
    max-height: 150px;
  }
  .qz-history-list {
    display: flex;
    overflow-x: auto;
    overflow-y: hidden;
  }
  .qz-hist-item {
    min-width: 160px;
    flex-shrink: 0;
  }
  .qz-reader {
    padding: 14px 16px 20px;
  }
}
</style>
