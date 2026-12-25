<script setup lang="ts">
import { ref, watch } from 'vue'
import { X } from 'lucide-vue-next'
import { api, ApiClientError } from '../../lib/api'
import { useEscapeLayer } from '../ui/dialog'

type ParsedExternalResource = {
  title: string
  url: string
}

type ParsedNode = {
  title: string
  goal_md?: string
  difficulty: 'required' | 'advanced' | 'project' | 'source_code'
  estimated_hours?: number | null
  external_resources: ParsedExternalResource[]
  initial_status: 'todo' | 'mastered'
}

type ParsedStage = {
  title: string
  description?: string
  estimated_hours?: number | null
  nodes: ParsedNode[]
}

type ParsedRoadmap = {
  title: string
  description?: string
  stages: ParsedStage[]
  unstaged_nodes: ParsedNode[]
  extra_sections: string[]
  total_stages: number
  total_nodes: number
  range_mode: 'min' | 'mid' | 'max'
}

const props = defineProps<{ open: boolean; spaceId: string }>()
const emit = defineEmits<{ close: []; imported: [roadmapId: string, warning?: string] }>()

const tab = ref<'paste' | 'file'>('paste')
const contentMd = ref('')
const file = ref<File | null>(null)
const titleOverride = ref('')
const rangeMode = ref<'min' | 'mid' | 'max'>('mid')
const saveSourceDoc = ref(false)
const dragging = ref(false)
const busy = ref(false)
const err = ref('')
const preview = ref<ParsedRoadmap | null>(null)

const diffLabels: Record<string, string> = {
  required: '必学',
  advanced: '进阶/选修',
  project: '实战',
  source_code: '源码精读',
}

function resetPreview() {
  preview.value = null
  err.value = ''
}

watch([tab, contentMd, file, titleOverride, rangeMode], resetPreview)

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      err.value = ''
    }
  },
)

function onFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  file.value = input.files?.[0] ?? null
}

function onDropFiles(e: DragEvent) {
  dragging.value = false
  file.value = e.dataTransfer?.files?.[0] ?? null
}

function buildRequestInit(): RequestInit | null {
  if (tab.value === 'file') {
    if (!file.value) {
      err.value = '请先选择一个 .md / .markdown / .txt 文件'
      return null
    }
    const form = new FormData()
    form.append('file', file.value)
    if (titleOverride.value.trim()) form.append('title', titleOverride.value.trim())
    form.append('range_mode', rangeMode.value)
    return { method: 'POST', body: form }
  }
  if (!contentMd.value.trim()) {
    err.value = '请粘贴 Markdown 学习路线内容'
    return null
  }
  return {
    method: 'POST',
    body: JSON.stringify({
      content_md: contentMd.value,
      title: titleOverride.value.trim(),
      range_mode: rangeMode.value,
    }),
  }
}

async function handlePreview() {
  if (!props.spaceId) return
  const init = buildRequestInit()
  if (!init) return
  busy.value = true
  err.value = ''
  try {
    const res = await api<ParsedRoadmap>(`/api/v1/spaces/${props.spaceId}/roadmaps/import/preview`, init)
    preview.value = res
    saveSourceDoc.value = res.extra_sections.length > 0
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '解析失败'
  } finally {
    busy.value = false
  }
}

async function handleImport() {
  if (!props.spaceId || !preview.value) return
  const init = buildRequestInit()
  if (!init) return
  busy.value = true
  err.value = ''
  try {
    const created = await api<{ id: string; title: string }>(`/api/v1/spaces/${props.spaceId}/roadmaps/import`, init)
    let warning: string | undefined
    if (saveSourceDoc.value) {
      try {
        const rawText = tab.value === 'file' && file.value ? await file.value.text() : contentMd.value
        await api(`/api/v1/spaces/${props.spaceId}/documents`, {
          method: 'POST',
          body: JSON.stringify({
            title: `${created.title}（原文清单）`,
            doc_type: 'tech_doc',
            content_md: rawText,
          }),
        })
      } catch (docErr) {
        warning = docErr instanceof ApiClientError
          ? `路线图已导入，但保存原文文档失败：${docErr.message}`
          : '路线图已导入，但保存原文文档失败'
      }
    }
    emit('imported', created.id, warning)
    contentMd.value = ''
    file.value = null
    titleOverride.value = ''
    preview.value = null
    saveSourceDoc.value = false
    emit('close')
  } catch (e) {
    err.value = e instanceof ApiClientError ? e.message : '导入失败'
  } finally {
    busy.value = false
  }
}

useEscapeLayer(() => props.open, () => emit('close'), 90)
</script>

<template>
  <Teleport to="body">
    <Transition name="sw-modal">
      <div v-if="open" class="mask" @click.self="emit('close')">
        <div class="modal" role="dialog" aria-modal="true" aria-label="从 Markdown 导入路线图">
          <header>
            <strong>从 Markdown 导入路线图</strong>
            <button type="button" class="icon" aria-label="关闭" @click="emit('close')"><X :size="16" /></button>
          </header>

          <div class="tabs">
            <button type="button" :class="{ active: tab === 'paste' }" @click="tab = 'paste'">粘贴 Markdown</button>
            <button type="button" :class="{ active: tab === 'file' }" @click="tab = 'file'">上传 .md 文件</button>
          </div>

          <div class="meta-row">
            <input v-model="titleOverride" placeholder="可选：覆盖路线图标题（留空取 # 标题或文件名）" />
            <select v-model="rangeMode" aria-label="预计学时区间策略">
              <option value="mid">区间学时取中值</option>
              <option value="min">区间学时取下限</option>
              <option value="max">区间学时取上限</option>
            </select>
          </div>

          <template v-if="tab === 'paste'">
            <textarea
              v-model="contentMd"
              rows="8"
              placeholder="# 路线图标题&#10;> 核心原则说明&#10;&#10;## 阶段一：入门（预计 10–12 小时）&#10;- [ ] **示例节点** · 预计耗时：2–3 小时&#10;  - 简介：节点说明&#10;  - 仓库：[repo](https://github.com/org/repo)"
            />
          </template>
          <template v-else>
            <label
              class="drop-zone"
              :class="{ active: dragging }"
              @dragover.prevent="dragging = true"
              @dragleave="dragging = false"
              @drop.prevent="onDropFiles"
            >
              <strong>{{ file ? file.name : '拖拽 .md / .markdown / .txt 到此处，或点击选择' }}</strong>
              <span class="muted">单次上限 2 MB，最多 50 个阶段 / 500 个节点。</span>
              <input type="file" accept=".md,.markdown,.txt" @change="onFileChange" />
            </label>
          </template>

          <p v-if="err" class="err">{{ err }}</p>

          <section v-if="preview" class="preview-box">
            <div class="preview-head">
              <strong>{{ preview.title }}</strong>
              <span class="pill">{{ preview.total_stages }} 阶段 · {{ preview.total_nodes }} 节点</span>
            </div>
            <p v-if="preview.description" class="preview-desc">{{ preview.description }}</p>

            <div v-if="preview.extra_sections.length" class="extra-tip">
              <span>以下章节不含任务列表，将跳过以免生成空阶段：</span>
              <strong>{{ preview.extra_sections.join('、') }}</strong>
            </div>

            <div class="preview-list">
              <div v-for="(st, idx) in preview.stages" :key="idx" class="pv-stage">
                <div class="pv-stage-head">
                  <strong>{{ st.title }}</strong>
                  <span class="muted">
                    {{ st.nodes.length }} 项<template v-if="st.estimated_hours"> · {{ st.estimated_hours }}h</template>
                  </span>
                </div>
                <div v-for="(n, nIdx) in st.nodes" :key="nIdx" class="pv-node">
                  <span class="pv-diff">{{ diffLabels[n.difficulty] || n.difficulty }}</span>
                  <span class="pv-title">{{ n.title }}</span>
                  <span v-if="n.initial_status === 'mastered'" class="pv-done">已完成</span>
                  <span v-if="n.estimated_hours" class="muted">{{ n.estimated_hours }}h</span>
                  <span v-if="n.external_resources.length" class="muted">{{ n.external_resources.length }} 链接</span>
                </div>
              </div>

              <div v-if="preview.unstaged_nodes.length" class="pv-stage">
                <div class="pv-stage-head">
                  <strong>未分阶段节点</strong>
                  <span class="muted">{{ preview.unstaged_nodes.length }} 项</span>
                </div>
                <div v-for="(n, nIdx) in preview.unstaged_nodes" :key="nIdx" class="pv-node">
                  <span class="pv-diff">{{ diffLabels[n.difficulty] || n.difficulty }}</span>
                  <span class="pv-title">{{ n.title }}</span>
                  <span v-if="n.estimated_hours" class="muted">{{ n.estimated_hours }}h</span>
                </div>
              </div>
            </div>

            <label class="chk">
              <input v-model="saveSourceDoc" type="checkbox" />
              <span>同时保存原文为技术文档（保留核心原则、打卡表等完整内容）</span>
            </label>
          </section>

          <div class="actions">
            <button type="button" class="ghost" @click="emit('close')">取消</button>
            <button type="button" class="ghost" :disabled="busy" @click="handlePreview">
              {{ busy && !preview ? '解析中…' : '解析预览' }}
            </button>
            <button v-if="preview" type="button" class="primary" :disabled="busy" @click="handleImport">
              {{ busy ? '导入中…' : '确认导入' }}
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.mask { position: fixed; inset: 0; background: var(--dialog-backdrop); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); z-index: 90; display: grid; place-items: center; padding: 16px; }
.modal { width: min(680px, 100%); max-height: 88vh; overflow: auto; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 16px; padding: 18px 20px; display: grid; gap: 12px; box-shadow: var(--shadow-lg); }
header { display: flex; justify-content: space-between; align-items: center; }
.icon { width: 28px; height: 28px; display: inline-flex; align-items: center; justify-content: center; border-radius: 7px; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; }
.icon:hover { background: var(--bg-elevated); color: var(--text-primary); }
.tabs { display: flex; gap: 6px; flex-wrap: wrap; }
.tabs button { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 5px 10px; cursor: pointer; font-size: 13px; }
.tabs button.active { border-color: var(--accent-primary); color: var(--accent-primary); background: var(--accent-soft); }
.meta-row { display: flex; gap: 8px; flex-wrap: wrap; }
.meta-row input { flex: 1; min-width: 220px; }
input, select, textarea { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 8px; padding: 8px 10px; font-size: 13px; font-family: inherit; }
textarea { width: 100%; resize: vertical; line-height: 1.5; }
.drop-zone { display: grid; gap: 6px; justify-items: center; text-align: center; padding: 20px 14px; border: 1.5px dashed var(--border-subtle); border-radius: 10px; background: var(--bg-canvas); cursor: pointer; font-size: 13px; }
.drop-zone.active { border-color: var(--accent-primary); background: var(--accent-soft); }
.drop-zone input { display: none; }
.muted { color: var(--text-muted); font-size: 12px; margin: 0; }
.err { color: var(--accent-danger); font-size: 12px; margin: 0; }
.preview-box { border: 1px solid var(--border-subtle); border-radius: 10px; background: var(--bg-canvas); padding: 12px; display: grid; gap: 10px; }
.preview-head, .pv-stage-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap; }
.pill { font-size: 11px; padding: 2px 8px; border-radius: 999px; background: var(--accent-soft); color: var(--accent-primary); }
.preview-desc { margin: 0; font-size: 12px; color: var(--text-muted); white-space: pre-line; line-height: 1.5; }
.extra-tip { font-size: 12px; padding: 8px 10px; border-radius: 8px; background: color-mix(in srgb, var(--accent-warning) 12%, transparent); color: var(--text-primary); }
.preview-list { max-height: 240px; overflow: auto; display: grid; gap: 8px; }
.pv-stage { display: grid; gap: 4px; padding-top: 6px; border-top: 1px solid var(--border-subtle); font-size: 12px; }
.pv-stage:first-child { border-top: 0; padding-top: 0; }
.pv-node { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; padding: 2px 0; }
.pv-diff { font-size: 11px; padding: 1px 6px; border-radius: 4px; background: var(--bg-elevated); color: var(--accent-primary); }
.pv-done { font-size: 11px; padding: 1px 6px; border-radius: 4px; background: color-mix(in srgb, var(--accent-success) 14%, transparent); color: var(--accent-success); }
.pv-title { flex: 1; min-width: 140px; }
.chk { display: flex; align-items: center; gap: 6px; font-size: 12px; cursor: pointer; }
.actions { display: flex; justify-content: flex-end; gap: 8px; flex-wrap: wrap; }
.primary, .ghost { border-radius: 8px; padding: 7px 14px; cursor: pointer; font-size: 13px; }
.primary { border: 0; background: var(--accent-primary); color: #fff; }
.ghost { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); }
.primary:disabled, .ghost:disabled { opacity: 0.6; cursor: not-allowed; }
.ghost:hover:not(:disabled) { background: var(--bg-elevated); }
</style>
