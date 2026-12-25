<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { EditorContent, useEditor } from '@tiptap/vue-3'
import StarterKit from '@tiptap/starter-kit'
import { TableKit } from '@tiptap/extension-table'
import TaskList from '@tiptap/extension-task-list'
import TaskItem from '@tiptap/extension-task-item'
import Image from '@tiptap/extension-image'
import { Markdown } from 'tiptap-markdown'
import { Callout, DetailsBlock, type CalloutKind } from './extensions'
import { basicSetup } from 'codemirror'
import { Compartment } from '@codemirror/state'
import { EditorView, keymap } from '@codemirror/view'
import { markdown } from '@codemirror/lang-markdown'
import { defaultKeymap } from '@codemirror/commands'
import { oneDark } from '@codemirror/theme-one-dark'
import MarkdownPreview from './MarkdownPreview.vue'
import { api, ApiClientError } from '../../lib/api'
import { postSSE } from '../../lib/sse'
import { joinFrontmatter, splitFrontmatter, type Frontmatter } from '../../lib/markdown'
import { useThemeStore } from '../../stores/theme'

const props = defineProps<{ modelValue: string; docId?: string; spaceId?: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: string]; save: []; wikilink: [target: string] }>()

const theme = useThemeStore()
const mode = ref<'visual' | 'split' | 'source'>('visual')
const fmOpen = ref(false)
const sourceHost = ref<HTMLDivElement | null>(null)
const slashOpen = ref(false)
const slashQuery = ref('')
const wikiOpen = ref(false)
const wikiQuery = ref('')
const wikiDocs = ref<Array<{ id: string; title: string; slug: string; is_folder: boolean }>>([])
let wikiLoadedSpace = ''
let wikiSourceRange: { from: number; to: number } | null = null
const aiOpen = ref(false)
const aiStreaming = ref(false)
const aiResult = ref('')
const aiError = ref('')
const aiSelection = ref('')
const aiActionChoice = ref('')
const ocrInputRef = ref<HTMLInputElement | null>(null)
const ocrBusy = ref(false)
let aiRange: { from: number; to: number } | null = null
let aiAbort: AbortController | null = null

type AssistAction =
  | 'polish'
  | 'explain_code'
  | 'summarize'
  | 'to_faq'
  | 'to_runbook'
  | 'translate_en'
  | 'translate_zh'
  | 'gen_code'
  | 'to_blog'
  | 'gen_roadmap'
  | 'quiz'
  | 'review_report'

const extraAIActions: { id: AssistAction; label: string }[] = [
  { id: 'to_faq', label: '转排障 FAQ' },
  { id: 'to_runbook', label: '转 Runbook 手册' },
  { id: 'translate_en', label: '译为英文' },
  { id: 'translate_zh', label: '译为中文' },
  { id: 'gen_code', label: '生成示例代码' },
  { id: 'to_blog', label: '脱敏转博客' },
  { id: 'gen_roadmap', label: '生成学习路线图' },
  { id: 'quiz', label: '出技术自测题' },
  { id: 'review_report', label: '生成复盘报告' },
]
let sourceView: EditorView | null = null
let syncing = false
const themeCompartment = new Compartment()

const slashItems = [
  { id: 'h1', label: '一级标题' },
  { id: 'bullet', label: '无序列表' },
  { id: 'task', label: '任务列表' },
  { id: 'table', label: '表格' },
  { id: 'note', label: 'Callout Note' },
  { id: 'tip', label: 'Callout Tip' },
  { id: 'warning', label: 'Callout Warning' },
  { id: 'danger', label: 'Callout Danger' },
  { id: 'details', label: '折叠详情' },
  { id: 'code', label: '代码块' },
]

const initial = splitFrontmatter(props.modelValue)
const frontmatter = ref<Frontmatter>({ ...initial.frontmatter })
const body = ref(initial.body)

const editor = useEditor({
  extensions: [
    StarterKit,
    TableKit,
    TaskList,
    TaskItem.configure({ nested: true }),
    Image,
    Callout,
    DetailsBlock,
    Markdown.configure({ html: true }),
  ],
  content: body.value,
  onUpdate: ({ editor: current }) => {
    if (syncing) return
    const md = (current.storage as unknown as { markdown: { getMarkdown: () => string } }).markdown.getMarkdown()
    body.value = md
    updateSlash(current)
    emitValue()
  },
})

const filteredSlash = computed(() =>
  slashItems.filter(
    (item) =>
      item.label.toLowerCase().includes(slashQuery.value.toLowerCase()) ||
      item.id.includes(slashQuery.value.toLowerCase()),
  ),
)

const filteredWikiDocs = computed(() => {
  const q = wikiQuery.value.trim().toLowerCase()
  return wikiDocs.value
    .filter((d) => !d.is_folder && d.id !== props.docId)
    .filter((d) => !q || d.title.toLowerCase().includes(q) || d.slug.toLowerCase().includes(q))
    .slice(0, 8)
})

async function ensureWikiDocs() {
  if (!props.spaceId || wikiLoadedSpace === props.spaceId) return
  try {
    wikiDocs.value = await api<Array<{ id: string; title: string; slug: string; is_folder: boolean }>>(`/api/v1/spaces/${props.spaceId}/tree`)
    wikiLoadedSpace = props.spaceId
  } catch {
    wikiDocs.value = []
  }
}

function updateWikiVisual(current: { state: { selection: { from: number; $from: { parentOffset: number; parent: { textContent: string } } } } }) {
  const sel = current.state.selection
  const before = sel.$from.parent.textContent.slice(0, sel.$from.parentOffset)
  const m = before.match(/\[\[([^\[\]\n]{0,60})$/)
  if (m) {
    wikiOpen.value = true
    wikiQuery.value = m[1]
    wikiSourceRange = { from: sel.from - m[1].length - 2, to: sel.from }
    void ensureWikiDocs()
    return
  }
  wikiOpen.value = false
  wikiQuery.value = ''
  wikiSourceRange = null
}

function updateWikiSource(view: EditorView) {
  const pos = view.state.selection.main.head
  const line = view.state.doc.lineAt(pos)
  const before = line.text.slice(0, pos - line.from)
  const m = before.match(/\[\[([^\[\]\n]{0,60})$/)
  if (m) {
    wikiOpen.value = true
    wikiQuery.value = m[1]
    wikiSourceRange = { from: pos - m[1].length - 2, to: pos }
    void ensureWikiDocs()
    return
  }
  wikiOpen.value = false
  wikiQuery.value = ''
  wikiSourceRange = null
}

function applyWikiDoc(title: string) {
  const insertText = `[[${title}]]`
  if (mode.value === 'visual' && editor.value && wikiSourceRange) {
    editor.value.chain().focus().insertContentAt(wikiSourceRange, insertText).run()
  } else if (sourceView && wikiSourceRange) {
    sourceView.dispatch({
      changes: { from: wikiSourceRange.from, to: wikiSourceRange.to, insert: insertText },
      selection: { anchor: wikiSourceRange.from + insertText.length },
    })
    sourceView.focus()
  }
  wikiOpen.value = false
  wikiQuery.value = ''
  wikiSourceRange = null
}

function updateSlash(current: { state: { selection: { from: number; $from: { parentOffset: number; parent: { textContent: string } } } } }) {
  updateWikiVisual(current)
  const text = current.state.selection.$from.parent.textContent
  if (text.startsWith('/')) {
    slashOpen.value = true
    slashQuery.value = text.slice(1)
    return
  }
  slashOpen.value = false
  slashQuery.value = ''
}

function applySlash(id: string) {
  const current = editor.value
  if (!current) return
  current
    .chain()
    .focus()
    .clearNodes()
    .deleteRange({ from: current.state.selection.$from.start(), to: current.state.selection.$from.end() })
    .run()
  if (id === 'h1') current.chain().focus().toggleHeading({ level: 1 }).run()
  if (id === 'bullet') current.chain().focus().toggleBulletList().run()
  if (id === 'task') current.chain().focus().toggleTaskList().run()
  if (id === 'table') current.chain().focus().insertTable({ rows: 3, cols: 3, withHeaderRow: true }).run()
  if (id === 'code') current.chain().focus().toggleCodeBlock().run()
  if (id === 'details') current.chain().focus().setDetails().run()
  if (id === 'note' || id === 'tip' || id === 'warning' || id === 'danger') {
    current.chain().focus().setCallout(id as CalloutKind).run()
  }
  slashOpen.value = false
}

function emitValue() {
  emit('update:modelValue', joinFrontmatter(frontmatter.value, body.value))
}

function syncVisualFromBody() {
  if (!editor.value) return
  syncing = true
  try {
    editor.value.commands.setContent(body.value)
  } finally {
    syncing = false
  }
}

function syncSourceFromBody() {
  if (!sourceView) return
  if (sourceView.state.doc.toString() === body.value) return
  syncing = true
  try {
    sourceView.dispatch({ changes: { from: 0, to: sourceView.state.doc.length, insert: body.value } })
  } finally {
    syncing = false
  }
}

function setBody(next: string) {
  body.value = next
  syncVisualFromBody()
  syncSourceFromBody()
  emitValue()
}

function themeExt() {
  return theme.resolvedMode === 'dark' ? oneDark : []
}

function destroySource() {
  sourceView?.destroy()
  sourceView = null
}

function mountSource() {
  if (!sourceHost.value) return
  if (sourceView && sourceView.dom.parentElement === sourceHost.value) {
    syncSourceFromBody()
    return
  }
  destroySource()
  sourceView = new EditorView({
    doc: body.value,
    extensions: [
      basicSetup,
      markdown(),
      EditorView.lineWrapping,
      themeCompartment.of(themeExt()),
      keymap.of(defaultKeymap),
      EditorView.updateListener.of((update) => {
        if (update.docChanged && !syncing) {
          body.value = update.state.doc.toString()
          emitValue()
          updateWikiSource(update.view)
        } else if (update.selectionSet && !syncing) {
          updateWikiSource(update.view)
        }
      }),
    ],
    parent: sourceHost.value,
  })
}

async function switchMode(next: 'visual' | 'split' | 'source') {
  if (mode.value === next) return
  mode.value = next
  if (next === 'visual') {
    destroySource()
    slashOpen.value = false
    await nextTick()
    syncVisualFromBody()
    return
  }
  await nextTick()
  mountSource()
}

function toggleMode() {
  if (mode.value === 'visual') void switchMode('split')
  else if (mode.value === 'split') void switchMode('source')
  else void switchMode('visual')
}

function wrap(before: string, after = before) {
  if (mode.value === 'visual' && editor.value) {
    if (before === '**') editor.value.chain().focus().toggleBold().run()
    if (before === '*') editor.value.chain().focus().toggleItalic().run()
    return
  }
  if (!sourceView) return
  const { from, to } = sourceView.state.selection.main
  const selected = sourceView.state.sliceDoc(from, to)
  const insert = `${before}${selected}${after}`
  sourceView.dispatch({
    changes: { from, to, insert },
    selection: { anchor: from + before.length, head: from + before.length + selected.length },
  })
  sourceView.focus()
}

async function uploadImage(file: File, spaceId: string, documentId?: string) {
  const form = new FormData()
  form.set('file', file)
  form.set('space_id', spaceId)
  if (documentId) form.set('document_id', documentId)
  const data = await api<{ url: string }>('/api/v1/assets', { method: 'POST', body: form })
  return data.url
}

function insertImage(url: string) {
  setBody(`${body.value}\n\n![image](${url})\n`)
}

function captureSelection(): string {
  if (mode.value === 'visual' && editor.value) {
    const { from, to } = editor.value.state.selection
    if (to <= from) return ''
    aiRange = { from, to }
    return editor.value.state.doc.textBetween(from, to, '\n')
  }
  if (sourceView) {
    const { from, to } = sourceView.state.selection.main
    if (to <= from) return ''
    aiRange = { from, to }
    return sourceView.state.sliceDoc(from, to)
  }
  return ''
}

async function runAssist(action: AssistAction) {
  const selected = captureSelection()
  if (!selected.trim()) {
    aiError.value = '请先在编辑器中选中需要处理的文字或代码块'
    aiOpen.value = true
    return
  }
  aiAbort?.abort()
  aiAbort = new AbortController()
  aiSelection.value = selected
  aiResult.value = ''
  aiError.value = ''
  aiOpen.value = true
  aiStreaming.value = true
  try {
    await postSSE(
      '/api/v1/ai/assist',
      { action, selection_md: selected, context_md: body.value.slice(0, 1500) },
      ({ event, data }) => {
        if (event === 'delta') {
          const payload = data as { content?: string }
          if (payload?.content) aiResult.value += payload.content
        } else if (event === 'error') {
          const payload = data as { message?: string }
          aiError.value = payload?.message || 'AI 辅助失败'
        }
      },
      aiAbort.signal,
    )
  } catch (err) {
    if ((err as Error)?.name !== 'AbortError') {
      aiError.value = err instanceof ApiClientError ? err.message : 'AI 辅助请求失败'
    }
  } finally {
    aiStreaming.value = false
    aiAbort = null
  }
}

function onExtraAIChange() {
  const act = aiActionChoice.value as AssistAction | ''
  aiActionChoice.value = ''
  if (act) void runAssist(act)
}

async function onOCRFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || !props.spaceId || ocrBusy.value) return
  ocrBusy.value = true
  aiOpen.value = true
  aiError.value = ''
  aiResult.value = ''
  try {
    const form = new FormData()
    form.set('file', file)
    form.set('space_id', props.spaceId)
    if (props.docId) form.set('document_id', props.docId)
    const uploaded = await api<{ id: string; url: string }>('/api/v1/assets', { method: 'POST', body: form })
    insertImage(uploaded.url)
    const ocr = await api<{ extracted_text: string; indexed: boolean }>(`/api/v1/assets/${uploaded.id}/ocr`, { method: 'POST' })
    const note = ocr.indexed ? '（已写入文档向量检索）' : '（识别完成）'
    const block = `> **截图 OCR 提取**${note}\n>\n> ${ocr.extracted_text.split('\n').join('\n> ')}`
    setBody(`${body.value}\n\n${block}\n`)
    aiResult.value = ocr.extracted_text
  } catch (err) {
    aiError.value = err instanceof ApiClientError ? err.message : '图片上传或 VLM OCR 识别失败'
  } finally {
    ocrBusy.value = false
  }
}

function applyAIReplace() {
  if (!aiResult.value) return
  if (mode.value === 'visual' && editor.value && aiRange) {
    editor.value.chain().focus().insertContentAt(aiRange, aiResult.value).run()
  } else if (sourceView && aiRange) {
    sourceView.dispatch({ changes: { from: aiRange.from, to: aiRange.to, insert: aiResult.value } })
    sourceView.focus()
  }
  closeAI()
}

function applyAIInsertBelow() {
  if (!aiResult.value) return
  if (mode.value === 'visual' && editor.value && aiRange) {
    editor.value.chain().focus().insertContentAt(aiRange.to, `\n\n${aiResult.value}\n`).run()
  } else if (sourceView && aiRange) {
    sourceView.dispatch({ changes: { from: aiRange.to, to: aiRange.to, insert: `\n\n${aiResult.value}\n` } })
    sourceView.focus()
  }
  closeAI()
}

function closeAI() {
  aiAbort?.abort()
  aiAbort = null
  aiStreaming.value = false
  aiOpen.value = false
  aiResult.value = ''
  aiError.value = ''
  aiRange = null
}

defineExpose({ toggleMode, switchMode, wrap, uploadImage, insertImage })

watch(
  () => props.docId,
  () => {
    const next = splitFrontmatter(props.modelValue)
    frontmatter.value = { ...next.frontmatter }
    body.value = next.body
    syncVisualFromBody()
    syncSourceFromBody()
  },
)

watch(
  () => props.modelValue,
  (value) => {
    const next = splitFrontmatter(value)
    frontmatter.value = { ...next.frontmatter }
    if (next.body !== body.value) {
      body.value = next.body
      syncVisualFromBody()
      syncSourceFromBody()
    }
  },
)

watch(
  () => theme.resolvedMode,
  () => {
    if (sourceView) {
      sourceView.dispatch({ effects: themeCompartment.reconfigure(themeExt()) })
    }
  },
)

onMounted(() => {
  if (mode.value !== 'visual') mountSource()
})
onBeforeUnmount(() => {
  destroySource()
  editor.value?.destroy()
})
</script>

<template>
  <div class="editor">
    <div class="toolbar">
      <div class="mode-group">
        <button type="button" :class="{ active: mode === 'visual' }" @click="switchMode('visual')">块级 Tiptap</button>
        <button type="button" :class="{ active: mode === 'split' }" @click="switchMode('split')">分屏对照</button>
        <button type="button" :class="{ active: mode === 'source' }" @click="switchMode('source')">Markdown 源码</button>
      </div>
      <button type="button" class="ghost" @click="fmOpen = !fmOpen">
        {{ fmOpen ? '收起属性' : 'YAML 属性' }}
      </button>
      <div class="ai-bar">
        <button type="button" class="ghost" title="选中内容后润色" @click="runAssist('polish')">AI 润色</button>
        <button type="button" class="ghost" title="选中代码或报错后解释" @click="runAssist('explain_code')">解释代码</button>
        <button type="button" class="ghost" title="选中内容后提炼摘要" @click="runAssist('summarize')">摘要</button>
        <select v-model="aiActionChoice" class="ai-more" title="更多 AI 创作与伴学动作" @change="onExtraAIChange">
          <option value="">更多 AI ▾</option>
          <option v-for="a in extraAIActions" :key="a.id" :value="a.id">{{ a.label }}</option>
        </select>
        <input ref="ocrInputRef" type="file" accept="image/png,image/jpeg,image/gif,image/webp" hidden @change="onOCRFileChange" />
        <button
          type="button"
          class="ghost"
          :disabled="!spaceId || ocrBusy"
          title="上传截图并调用 VLM 识别文字"
          @click="ocrInputRef?.click()"
        >
          {{ ocrBusy ? 'OCR 中…' : '传图 OCR' }}
        </button>
      </div>
      <span class="hint">Ctrl/Cmd+S 保存 · Ctrl/Cmd+Shift+M 切模式</span>
    </div>

    <div v-if="aiOpen" class="ai-popover">
      <div class="ai-popover-head">
        <strong>AI 辅助结果{{ aiStreaming ? '（生成中…）' : '' }}</strong>
        <button type="button" class="ghost" @click="closeAI">关闭</button>
      </div>
      <p v-if="aiError" class="ai-err">{{ aiError }}</p>
      <div v-if="aiResult" class="ai-body">
        <MarkdownPreview :source="aiResult" />
      </div>
      <div v-if="aiResult && !aiStreaming" class="ai-actions">
        <button type="button" class="ghost" @click="applyAIReplace">替换选区</button>
        <button type="button" class="ghost" @click="applyAIInsertBelow">插入下方</button>
      </div>
    </div>

    <div v-if="fmOpen" class="frontmatter">
      <label>标题<input v-model="frontmatter.title" @input="emitValue" /></label>
      <label>状态<input v-model="frontmatter.status" placeholder="draft / in_review / approved" @input="emitValue" /></label>
      <label>Owner<input v-model="frontmatter.owner" @input="emitValue" /></label>
      <label>
        标签
        <input
          :value="(Array.isArray(frontmatter.tags) ? frontmatter.tags : []).join(', ')"
          placeholder="go, redis, k8s"
          @input="frontmatter.tags = ($event.target as HTMLInputElement).value.split(',').map((item) => item.trim()).filter(Boolean); emitValue()"
        />
      </label>
      <label>
        技术栈
        <input
          :value="(Array.isArray(frontmatter.tech_stack) ? frontmatter.tech_stack : []).join(', ')"
          placeholder="Go, PostgreSQL"
          @input="frontmatter.tech_stack = ($event.target as HTMLInputElement).value.split(',').map((item) => item.trim()).filter(Boolean); emitValue()"
        />
      </label>
    </div>

    <div v-if="mode === 'visual'" class="visual-wrap">
      <EditorContent :editor="editor" class="visual" />
      <div v-if="slashOpen" class="slash">
        <button v-for="item in filteredSlash" :key="item.id" type="button" @click="applySlash(item.id)">{{ item.label }}</button>
      </div>
      <div v-if="wikiOpen && filteredWikiDocs.length" class="slash wiki-pop">
        <button v-for="d in filteredWikiDocs" :key="d.id" type="button" @click="applyWikiDoc(d.title)">[[{{ d.title }}]]</button>
      </div>
    </div>

    <div v-else-if="mode === 'split'" class="split">
      <div class="source-wrap">
        <div ref="sourceHost" class="source" />
        <div v-if="wikiOpen && filteredWikiDocs.length" class="slash wiki-pop">
          <button v-for="d in filteredWikiDocs" :key="d.id" type="button" @click="applyWikiDoc(d.title)">[[{{ d.title }}]]</button>
        </div>
      </div>
      <div class="preview-pane">
        <MarkdownPreview :source="body" @wikilink="emit('wikilink', $event)" />
      </div>
    </div>

    <div v-else class="source-wrap">
      <div ref="sourceHost" class="source source-only" />
      <div v-if="wikiOpen && filteredWikiDocs.length" class="slash wiki-pop">
        <button v-for="d in filteredWikiDocs" :key="d.id" type="button" @click="applyWikiDoc(d.title)">[[{{ d.title }}]]</button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.editor { display: grid; gap: 12px; }
.toolbar { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; padding: 8px 0; border-top: 1px solid var(--border-subtle); border-bottom: 1px solid var(--border-subtle); }
.mode-group { display: inline-flex; padding: 2px; gap: 2px; border: 1px solid var(--border-subtle); border-radius: 8px; background: var(--bg-surface); }
.mode-group button {
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-muted);
  padding: 4px 10px;
  cursor: pointer;
  font-size: 11.5px;
  font-weight: 500;
}
.mode-group button:hover { color: var(--text-primary); }
.mode-group button.active { background: var(--accent-soft); color: var(--accent-primary); font-weight: 600; }
.ghost { border: 1px solid transparent; background: transparent; color: var(--text-muted); border-radius: 6px; padding: 4px 8px; cursor: pointer; font-size: 11.5px; }
.ghost:hover { background: var(--bg-elevated); border-color: var(--border-subtle); color: var(--text-primary); }
.frontmatter {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 8px;
  background: var(--bg-surface);
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  padding: 12px;
}
.frontmatter label { display: grid; gap: 4px; color: var(--text-muted); font-size: 12px; }
.frontmatter input { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 6px; padding: 6px 8px; font-size: 13px; }
.hint { color: var(--text-muted); font-size: 12px; margin-left: auto; }
.visual-wrap { position: relative; border: 1px solid var(--border-subtle); border-radius: 10px; background: var(--bg-surface); padding: 16px; }
.visual :deep(.ProseMirror) { min-height: 460px; outline: none; line-height: 1.7; }
.visual :deep(.callout) { border-left: 4px solid var(--accent-primary); background: var(--bg-elevated); padding: 8px 12px; border-radius: 8px; }
.visual :deep(.callout-warning), .visual :deep(.callout-danger) { border-left-color: var(--accent-warning); }
.split { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 12px; min-height: 460px; }
.source-wrap { position: relative; min-height: 460px; }
.source { border: 1px solid var(--border-subtle); border-radius: 10px; overflow: hidden; background: var(--bg-surface); min-height: 460px; }
.source :deep(.cm-editor) { height: 100%; min-height: 460px; font-family: 'JetBrains Mono', 'Fira Code', Consolas, monospace; font-size: 13px; }
.preview-pane { border: 1px solid var(--border-subtle); border-radius: 10px; background: var(--bg-surface); padding: 16px; overflow: auto; min-height: 460px; }
.slash { position: absolute; left: 16px; bottom: 16px; z-index: 5; display: grid; gap: 4px; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 6px; box-shadow: 0 10px 24px rgba(0, 0, 0, 0.3); }
.slash button { border: 0; background: transparent; color: var(--text-primary); text-align: left; padding: 5px 10px; border-radius: 6px; cursor: pointer; font-size: 13px; }
.slash button:hover { background: var(--bg-elevated); }
.ai-bar { display: inline-flex; gap: 4px; align-items: center; flex-wrap: wrap; }
.ai-more { border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-muted); border-radius: 6px; padding: 3px 6px; font-size: 11.5px; cursor: pointer; }
.ai-popover { border: 1px solid color-mix(in srgb, var(--accent-primary) 45%, transparent); background: var(--bg-surface); border-radius: 10px; padding: 12px; display: grid; gap: 8px; }
.ai-popover-head { display: flex; justify-content: space-between; align-items: center; font-size: 13px; }
.ai-body { max-height: 260px; overflow: auto; }
.ai-actions { display: flex; gap: 8px; justify-content: flex-end; }
.ai-err { margin: 0; color: #f87171; font-size: 12px; }
@media (max-width: 960px) {
  .split { grid-template-columns: 1fr; }
  .hint { display: none; }
}
</style>
