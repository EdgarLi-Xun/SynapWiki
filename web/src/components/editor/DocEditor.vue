<script setup lang="ts">
/**
 * 文档编辑核心组件
 * 集成 TipTap 所见即所得视图、CodeMirror 源码/分屏视图（支持 Vim 键位与主题动态切换）、
 * YAML Frontmatter 编辑、斜杠命令、[[双链]] 自动补全、图片上传/OCR 与 AI 写作辅助
 */
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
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
import DiagramModal from '../diagram/DiagramModal.vue'
import { createVimKeymap, type VimMode } from './vimKeymap'
import { api, ApiClientError } from '../../lib/api'
import { postSSE } from '../../lib/sse'
import { DEFAULT_FLOWCHART_JSON, DEFAULT_MINDMAP_MD, replaceFencedDiagramBlock } from '../../lib/diagram'
import { joinFrontmatter, slugify, splitFrontmatter, type Frontmatter } from '../../lib/markdown'
import { useThemeStore } from '../../stores/theme'

/** 组件入参定义 */
const props = defineProps<{
  /** 含可选 YAML Frontmatter 的完整 Markdown 文本（v-model） */
  modelValue: string
  /** 当前文档 ID；变更时会强制重载 frontmatter 与正文 */
  docId?: string
  /** 当前空间 ID；用于双链文档列表拉取、图片上传与 OCR */
  spaceId?: string
}>()
/** 组件事件定义 */
const emit = defineEmits<{
  /** 内容变更时回传拼接后的完整 Markdown */
  'update:modelValue': [value: string]
  /** 在 Vim 模式下触发保存指令 */
  save: []
  /** 预览区点击内部双链时上抛目标名称 */
  wikilink: [target: string]
  /** 附件上传成功后通知父级刷新附件栏与存储用量 */
  attachmentsChanged: []
}>()

// 国际化翻译函数与主题状态仓库
const { t } = useI18n()
const theme = useThemeStore()
// 当前编辑模式：可视化 / 分屏 / 纯源码
const mode = ref<'visual' | 'split' | 'source'>('visual')
// 源码模式是否启用 Vim 键位
const vimEnabled = ref(false)
// 当前 Vim 模式指示（normal / insert 等）
const vimMode = ref<VimMode>('normal')
// YAML Frontmatter 属性面板展开状态
const fmOpen = ref(false)
// CodeMirror 源码编辑器挂载容器引用
const sourceHost = ref<HTMLDivElement | null>(null)
// 斜杠命令浮层开关与过滤关键词
const slashOpen = ref(false)
const slashQuery = ref('')
// 双链补全浮层开关、过滤关键词与缓存文档列表
const wikiOpen = ref(false)
const wikiQuery = ref('')
const wikiDocs = ref<Array<{ id: string; title: string; slug: string; is_folder: boolean }>>([])
// 已加载双链列表对应的空间 ID，避免重复请求
let wikiLoadedSpace = ''
// 触发 [[ 双链补全时的选区起止位置
let wikiSourceRange: { from: number; to: number } | null = null
// AI 辅助浮层显隐、流式状态、输出内容与错误文案
const aiOpen = ref(false)
const aiStreaming = ref(false)
const aiResult = ref('')
const aiError = ref('')
// 当前送入 AI 辅助的原始选中文本
const aiSelection = ref('')
// “更多 AI”下拉框当前选中值（触发后立即重置）
const aiActionChoice = ref('')
// 隐藏的图片 OCR 文件选择输入框引用及执行中状态
const ocrInputRef = ref<HTMLInputElement | null>(null)
const ocrBusy = ref(false)
// 隐藏的文档附件选择框
const attachInputRef = ref<HTMLInputElement | null>(null)
const attachBusy = ref(false)
const attachError = ref('')
const attachAccept = '.pdf,.docx,.xlsx,.csv,.pptx,.doc,.xls,.ppt,.txt,.md,.json,.yaml,.yml,.xml,.log'
// 发起 AI 辅助时的选区范围，用于替换或下方插入
let aiRange: { from: number; to: number } | null = null
// 当前进行中的 AI 流式请求中止控制器
let aiAbort: AbortController | null = null

/** AI 写作辅助支持的动作枚举类型 */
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

// “更多 AI”下拉菜单项列表（随语言切换响应式更新）
const extraAIActions = computed<{ id: AssistAction; label: string }[]>(() => [
  { id: 'to_faq', label: t('workspace.editor.extraActions.to_faq') },
  { id: 'to_runbook', label: t('workspace.editor.extraActions.to_runbook') },
  { id: 'translate_en', label: t('workspace.editor.extraActions.translate_en') },
  { id: 'translate_zh', label: t('workspace.editor.extraActions.translate_zh') },
  { id: 'gen_code', label: t('workspace.editor.extraActions.gen_code') },
  { id: 'to_blog', label: t('workspace.editor.extraActions.to_blog') },
  { id: 'gen_roadmap', label: t('workspace.editor.extraActions.gen_roadmap') },
  { id: 'quiz', label: t('workspace.editor.extraActions.quiz') },
  { id: 'review_report', label: t('workspace.editor.extraActions.review_report') },
])
// 当前活跃的 CodeMirror 视图实例
let sourceView: EditorView | null = null
// 内部同步锁，防止双向更新时触发死循环
let syncing = false
// 动态切换主题与 Vim 键位使用的 CodeMirror Compartment
const themeCompartment = new Compartment()
const vimCompartment = new Compartment()

// 可视化模式斜杠命令菜单定义
const slashItems = computed(() => [
  { id: 'h1', label: t('workspace.editor.slash.h1') },
  { id: 'bullet', label: t('workspace.editor.slash.bullet') },
  { id: 'task', label: t('workspace.editor.slash.task') },
  { id: 'table', label: t('workspace.editor.slash.table') },
  { id: 'note', label: t('workspace.editor.slash.note') },
  { id: 'tip', label: t('workspace.editor.slash.tip') },
  { id: 'warning', label: t('workspace.editor.slash.warning') },
  { id: 'danger', label: t('workspace.editor.slash.danger') },
  { id: 'details', label: t('workspace.editor.slash.details') },
  { id: 'code', label: t('workspace.editor.slash.code') },
  { id: 'mindmap', label: t('workspace.editor.slash.mindmap') },
  { id: 'flowchart', label: t('workspace.editor.slash.flowchart') },
  { id: 'attach', label: t('workspace.editor.slash.attach') },
])

// 嵌入式脑图/流程图可视化编辑弹窗状态
const diagramModalOpen = ref(false)
const diagramModalKind = ref<'mindmap' | 'flowchart'>('mindmap')
const diagramModalIndex = ref<number>(-1)
const diagramModalSource = ref('')

function insertDiagramBlock(kind: 'mindmap' | 'flowchart') {
  const sample = kind === 'mindmap' ? DEFAULT_MINDMAP_MD.trim() : DEFAULT_FLOWCHART_JSON
  const block = `\n\n\`\`\`${kind}\n${sample}\n\`\`\`\n\n`
  if (mode.value === 'visual' && editor.value) {
    editor.value.chain().focus().insertContent({
      type: 'codeBlock',
      attrs: { language: kind },
      content: [{ type: 'text', text: sample }],
    }).run()
  } else if (sourceView) {
    const pos = sourceView.state.selection.main.to
    sourceView.dispatch({ changes: { from: pos, to: pos, insert: block } })
  } else {
    body.value = `${body.value}${block}`
    emitValue()
  }
  if (mode.value === 'visual') {
    switchMode('split')
  }
}

function openDiagramModal(payload: { kind: 'mindmap' | 'flowchart'; index: number; content: string }) {
  diagramModalKind.value = payload.kind
  diagramModalIndex.value = payload.index
  diagramModalSource.value = payload.content
  diagramModalOpen.value = true
}

function saveDiagramModal(nextContent: string) {
  const updated = replaceFencedDiagramBlock(body.value, diagramModalKind.value, diagramModalIndex.value, nextContent)
  body.value = updated
  syncVisualFromBody()
  syncSourceFromBody()
  emitValue()
}

// 初始化时拆分传入文档的 Frontmatter 与正文
const initial = splitFrontmatter(props.modelValue)
const frontmatter = ref<Frontmatter>({ ...initial.frontmatter })
const body = ref(initial.body)

// 创建 TipTap 富文本编辑器实例并挂载扩展
const editor = useEditor({
  extensions: [
    StarterKit,
    TableKit,
    TaskList,
    TaskItem.configure({ nested: true }),
    Image,
    Callout,
    DetailsBlock,
    // 允许解析内嵌 HTML 以保留折叠块/提示框等扩展语法
    Markdown.configure({ html: true }),
  ],
  content: body.value,
  onUpdate: ({ editor: current }) => {
    // 程序同步期间跳过回写，避免递归触发
    if (syncing) return
    // 从 tiptap-markdown 存储导出最新 Markdown 正文
    const md = (current.storage as unknown as { markdown: { getMarkdown: () => string } }).markdown.getMarkdown()
    body.value = md
    // 检查当前段是否触发斜杠菜单或双链补全
    updateSlash(current)
    // 合并 frontmatter 后向上派发变更
    emitValue()
  },
})

// 按输入关键词过滤后的斜杠命令列表
const filteredSlash = computed(() =>
  slashItems.value.filter(
    (item) =>
      item.label.toLowerCase().includes(slashQuery.value.toLowerCase()) ||
      item.id.includes(slashQuery.value.toLowerCase()),
  ),
)

// 按关键词过滤后的双链候选文档（排除文件夹与当前文档自身，最多 8 条）
const filteredWikiDocs = computed(() => {
  const q = wikiQuery.value.trim().toLowerCase()
  return wikiDocs.value
    .filter((d) => !d.is_folder && d.id !== props.docId)
    .filter((d) => !q || d.title.toLowerCase().includes(q) || d.slug.toLowerCase().includes(q))
    .slice(0, 8)
})

/**
 * 按空间懒加载文档树，供 [[ 双链自动补全使用
 */
async function ensureWikiDocs() {
  // 无空间或当前空间已缓存时直接返回
  if (!props.spaceId || wikiLoadedSpace === props.spaceId) return
  try {
    // 请求当前空间文档树并记录已缓存空间 ID
    wikiDocs.value = await api<Array<{ id: string; title: string; slug: string; is_folder: boolean }>>(`/api/v1/spaces/${props.spaceId}/tree`)
    wikiLoadedSpace = props.spaceId
  } catch {
    // 加载失败时置空候选列表，不影响正常编辑
    wikiDocs.value = []
  }
}

/**
 * 在可视化编辑器中检测光标前的 [[ 触发串并维护双链浮层状态
 */
function updateWikiVisual(current: { state: { selection: { from: number; $from: { parentOffset: number; parent: { textContent: string } } } } }) {
  // 读取光标所在节点中光标前的文本
  const sel = current.state.selection
  const before = sel.$from.parent.textContent.slice(0, sel.$from.parentOffset)
  // 匹配末尾尚未闭合的双链前缀（最多 60 字符）
  const m = before.match(/\[\[([^\[\]\n]{0,60})$/)
  if (m) {
    // 打开补全浮层、记录过滤词与替换范围，并异步确保候选列表就绪
    wikiOpen.value = true
    wikiQuery.value = m[1]
    wikiSourceRange = { from: sel.from - m[1].length - 2, to: sel.from }
    void ensureWikiDocs()
    return
  }
  // 未匹配时关闭双链浮层并清空范围
  wikiOpen.value = false
  wikiQuery.value = ''
  wikiSourceRange = null
}

/**
 * 在 CodeMirror 源码编辑器中检测光标前的 [[ 触发串并维护双链浮层状态
 */
function updateWikiSource(view: EditorView) {
  // 获取主选区光标位置及当前行光标前文本
  const pos = view.state.selection.main.head
  const line = view.state.doc.lineAt(pos)
  const before = line.text.slice(0, pos - line.from)
  // 匹配末尾尚未闭合的双链前缀
  const m = before.match(/\[\[([^\[\]\n]{0,60})$/)
  if (m) {
    // 打开浮层、记录替换区间并懒加载文档列表
    wikiOpen.value = true
    wikiQuery.value = m[1]
    wikiSourceRange = { from: pos - m[1].length - 2, to: pos }
    void ensureWikiDocs()
    return
  }
  // 未匹配时复位状态
  wikiOpen.value = false
  wikiQuery.value = ''
  wikiSourceRange = null
}

/**
 * 将选中的双链文档标题以 [[标题]] 形式插入当前活跃编辑器
 */
function applyWikiDoc(title: string) {
  const insertText = `[[${title}]]`
  if (mode.value === 'visual' && editor.value && wikiSourceRange) {
    // 可视化模式下替换 TipTap 选区范围
    editor.value.chain().focus().insertContentAt(wikiSourceRange, insertText).run()
  } else if (sourceView && wikiSourceRange) {
    // 源码/分屏模式下直接派发 CodeMirror 文档变更并将光标移至末尾
    sourceView.dispatch({
      changes: { from: wikiSourceRange.from, to: wikiSourceRange.to, insert: insertText },
      selection: { anchor: wikiSourceRange.from + insertText.length },
    })
    sourceView.focus()
  }
  // 插入完毕后关闭浮层并清理状态
  wikiOpen.value = false
  wikiQuery.value = ''
  wikiSourceRange = null
}

/**
 * 检查可视化编辑器当前段落文本，同步双链与斜杠命令浮层
 */
function updateSlash(current: { state: { selection: { from: number; $from: { parentOffset: number; parent: { textContent: string } } } } }) {
  // 先更新双链补全检测
  updateWikiVisual(current)
  // 若当前段落以 / 开头则开启斜杠菜单
  const text = current.state.selection.$from.parent.textContent
  if (text.startsWith('/')) {
    slashOpen.value = true
    slashQuery.value = text.slice(1)
    return
  }
  // 否则关闭斜杠菜单
  slashOpen.value = false
  slashQuery.value = ''
}

/**
 * 执行选中的斜杠命令并替换为对应块级节点
 */
function applySlash(id: string) {
  const current = editor.value
  if (!current) return
  // 清空当前节点内容与斜杠指令文本
  current
    .chain()
    .focus()
    .clearNodes()
    .deleteRange({ from: current.state.selection.$from.start(), to: current.state.selection.$from.end() })
    .run()
  // 按命令标识插入相应 Markdown 块
  if (id === 'h1') current.chain().focus().toggleHeading({ level: 1 }).run()
  if (id === 'bullet') current.chain().focus().toggleBulletList().run()
  if (id === 'task') current.chain().focus().toggleTaskList().run()
  if (id === 'table') current.chain().focus().insertTable({ rows: 3, cols: 3, withHeaderRow: true }).run()
  if (id === 'code') current.chain().focus().toggleCodeBlock().run()
  if (id === 'mindmap') insertDiagramBlock('mindmap')
  if (id === 'flowchart') insertDiagramBlock('flowchart')
  if (id === 'details') current.chain().focus().setDetails().run()
  if (id === 'note' || id === 'tip' || id === 'warning' || id === 'danger') {
    current.chain().focus().setCallout(id as CalloutKind).run()
  }
  if (id === 'attach') attachInputRef.value?.click()
  // 关闭斜杠浮层
  slashOpen.value = false
}

/**
 * 拼接 Frontmatter 与正文并向父组件 emit update:modelValue
 */
function emitValue() {
  emit('update:modelValue', joinFrontmatter(frontmatter.value, body.value))
}

/**
 * 将 body 状态同步至 TipTap 可视化编辑器（带防递归锁）
 */
function syncVisualFromBody() {
  if (!editor.value) return
  syncing = true
  try {
    editor.value.commands.setContent(body.value)
  } finally {
    syncing = false
  }
}

/**
 * 将 body 状态同步至 CodeMirror 源码编辑器（带相等判断与防递归锁）
 */
function syncSourceFromBody() {
  if (!sourceView) return
  // 内容一致时跳过派发，避免重置光标位置
  if (sourceView.state.doc.toString() === body.value) return
  syncing = true
  try {
    sourceView.dispatch({ changes: { from: 0, to: sourceView.state.doc.length, insert: body.value } })
  } finally {
    syncing = false
  }
}

/**
 * 统一更新正文并同步两个视图与外部 v-model
 */
function setBody(next: string) {
  body.value = next
  syncVisualFromBody()
  syncSourceFromBody()
  emitValue()
}

/**
 * 根据当前系统/用户主题返回 CodeMirror 主题扩展
 */
function themeExt() {
  return theme.resolvedMode === 'dark' ? oneDark : []
}

/**
 * 根据 Vim 开关状态返回键位映射扩展
 */
function vimExt() {
  if (!vimEnabled.value) return []
  // 注入保存回调与 Vim 模式状态同步回调
  return createVimKeymap(
    () => emit('save'),
    (m) => { vimMode.value = m },
  )
}

/**
 * 切换 Vim 键位模式并动态重配置 CodeMirror Compartment
 */
function toggleVim() {
  vimEnabled.value = !vimEnabled.value
  vimMode.value = 'normal'
  if (sourceView) {
    sourceView.dispatch({ effects: vimCompartment.reconfigure(vimExt()) })
    sourceView.focus()
  }
}

/**
 * 销毁源码编辑器实例并释放引用
 */
function destroySource() {
  sourceView?.destroy()
  sourceView = null
}

/**
 * 在 sourceHost 容器上挂载 CodeMirror 源码编辑器实例
 */
function mountSource() {
  if (!sourceHost.value) return
  // 若已挂载到同一 DOM 容器，仅同步正文避免重建
  if (sourceView && sourceView.dom.parentElement === sourceHost.value) {
    syncSourceFromBody()
    return
  }
  // 先销毁旧实例防止重复挂载
  destroySource()
  sourceView = new EditorView({
    doc: body.value,
    extensions: [
      basicSetup,
      markdown(),
      EditorView.lineWrapping,
      // 使用 Compartment 支持主题与 Vim 键位运行时热切换
      themeCompartment.of(themeExt()),
      vimCompartment.of(vimExt()),
      keymap.of(defaultKeymap),
      EditorView.updateListener.of((update) => {
        // 文档变化且非程序同步时回写 body 并刷新双链提示
        if (update.docChanged && !syncing) {
          body.value = update.state.doc.toString()
          emitValue()
          updateWikiSource(update.view)
        } else if (update.selectionSet && !syncing) {
          // 仅移动光标时也更新双链检测状态
          updateWikiSource(update.view)
        }
      }),
    ],
    parent: sourceHost.value,
  })
}

/**
 * 在可视化、分屏与纯源码模式间切换并同步对应编辑器实例
 */
async function switchMode(next: 'visual' | 'split' | 'source') {
  if (mode.value === next) return
  mode.value = next
  if (next === 'visual') {
    // 切回可视化时销毁源码编辑器、关闭斜杠浮层并在 DOM 更新后同步内容
    destroySource()
    slashOpen.value = false
    await nextTick()
    syncVisualFromBody()
    return
  }
  // 切入分屏或源码时等待宿主节点渲染完毕后挂载 CodeMirror
  await nextTick()
  mountSource()
}

/**
 * 按 可视化 -> 分屏 -> 源码 顺序循环切换编辑模式
 */
function toggleMode() {
  if (mode.value === 'visual') void switchMode('split')
  else if (mode.value === 'split') void switchMode('source')
  else void switchMode('visual')
}

/**
 * 对当前选中内容包裹 Markdown 标记或切换可视化加粗/斜体
 */
function wrap(before: string, after = before) {
  if (mode.value === 'visual' && editor.value) {
    // 可视化模式仅映射常用加粗与斜体命令
    if (before === '**') editor.value.chain().focus().toggleBold().run()
    if (before === '*') editor.value.chain().focus().toggleItalic().run()
    return
  }
  if (!sourceView) return
  // 源码模式直接用前后缀包裹选区文本并保持内部文本选中
  const { from, to } = sourceView.state.selection.main
  const selected = sourceView.state.sliceDoc(from, to)
  const insert = `${before}${selected}${after}`
  sourceView.dispatch({
    changes: { from, to, insert },
    selection: { anchor: from + before.length, head: from + before.length + selected.length },
  })
  sourceView.focus()
}

/**
 * 上传图片资源至后端并返还访问 URL
 */
async function uploadImage(file: File, spaceId: string, documentId?: string) {
  const form = new FormData()
  form.set('file', file)
  form.set('space_id', spaceId)
  // 若关联了具体文档则附带 document_id
  if (documentId) form.set('document_id', documentId)
  const data = await api<{ url: string }>('/api/v1/assets', { method: 'POST', body: form })
  return data.url
}

/**
 * 在正文末尾追加 Markdown 图片语法
 */
function insertImage(url: string) {
  setBody(`${body.value}\n\n![image](${url})\n`)
}

/** 判断文件是否为图片，图片继续走原有插入逻辑。 */
function isImageFile(file: File) {
  return file.type.startsWith('image/') || /\.(png|jpe?g|gif|webp)$/i.test(file.name)
}

/**
 * 上传文档附件并在正文插入 Markdown 链接。
 */
async function uploadAttachment(file: File) {
  if (!props.spaceId || attachBusy.value) return
  attachBusy.value = true
  attachError.value = ''
  try {
    const form = new FormData()
    form.set('file', file)
    form.set('space_id', props.spaceId)
    if (props.docId) form.set('document_id', props.docId)
    const data = await api<{ id: string; url: string; filename: string }>('/api/v1/assets', { method: 'POST', body: form })
    setBody(`${body.value}\n\n[${data.filename || file.name}](${data.url})\n`)
    emit('attachmentsChanged')
  } catch (err) {
    attachError.value = err instanceof ApiClientError ? err.message : t('workspace.editor.attachFailed')
  } finally {
    attachBusy.value = false
  }
}

async function onAttachFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (file) await uploadAttachment(file)
}

async function onEditorDrop(event: DragEvent) {
  const files = Array.from(event.dataTransfer?.files ?? [])
  if (!files.length || !props.spaceId) return
  event.preventDefault()
  for (const file of files) {
    try {
      if (isImageFile(file)) {
        const url = await uploadImage(file, props.spaceId, props.docId)
        insertImage(url)
      } else {
        await uploadAttachment(file)
      }
    } catch (err) {
      attachError.value = err instanceof ApiClientError ? err.message : t('workspace.editor.attachFailed')
    }
  }
}

/**
 * 读取当前活跃编辑器中的选中文本并缓存替换范围 aiRange
 */
function captureSelection(): string {
  if (mode.value === 'visual' && editor.value) {
    const { from, to } = editor.value.state.selection
    // 无有效选区时返回空串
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

/**
 * 针对当前选中文本发起流式 AI 写作辅助请求
 */
async function runAssist(action: AssistAction) {
  const selected = captureSelection()
  // 未选中内容时打开浮层提示用户先选中文本
  if (!selected.trim()) {
    aiError.value = t('workspace.editor.selectFirstError')
    aiOpen.value = true
    return
  }
  // 中止上一轮未完成请求并重置浮层状态
  aiAbort?.abort()
  aiAbort = new AbortController()
  aiSelection.value = selected
  aiResult.value = ''
  aiError.value = ''
  aiOpen.value = true
  aiStreaming.value = true
  try {
    // 携带前 1500 字正文作为上下文发起 SSE 请求
    await postSSE(
      '/api/v1/ai/assist',
      { action, selection_md: selected, context_md: body.value.slice(0, 1500) },
      ({ event, data }) => {
        if (event === 'delta') {
          // 增量拼接流式生成内容
          const payload = data as { content?: string }
          if (payload?.content) aiResult.value += payload.content
        } else if (event === 'error') {
          // 捕获服务端通过 SSE 推送的错误事件
          const payload = data as { message?: string }
          aiError.value = payload?.message || t('workspace.editor.aiFailed')
        }
      },
      aiAbort.signal,
    )
  } catch (err) {
    // 忽略主动中止异常，其余异常写入错误区
    if ((err as Error)?.name !== 'AbortError') {
      aiError.value = err instanceof ApiClientError ? err.message : t('workspace.editor.aiRequestFailed')
    }
  } finally {
    // 结束流式状态并清理中止控制器
    aiStreaming.value = false
    aiAbort = null
  }
}

/**
 * 响应“更多 AI”下拉框选择并立即触发对应动作
 */
function onExtraAIChange() {
  const act = aiActionChoice.value as AssistAction | ''
  // 重置下拉框值，允许重复触发同一动作
  aiActionChoice.value = ''
  if (act) void runAssist(act)
}

/**
 * 上传图片并调用 OCR 接口，将图片与识别出的引用块追加进文档正文
 */
async function onOCRFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  // 立即清空 input.value 以支持重复选取同一文件
  input.value = ''
  if (!file || !props.spaceId || ocrBusy.value) return
  // 锁定按钮并打开 AI 结果浮层展示识别内容
  ocrBusy.value = true
  aiOpen.value = true
  aiError.value = ''
  aiResult.value = ''
  try {
    // 第一步：上传图片资源
    const form = new FormData()
    form.set('file', file)
    form.set('space_id', props.spaceId)
    if (props.docId) form.set('document_id', props.docId)
    const uploaded = await api<{ id: string; url: string }>('/api/v1/assets', { method: 'POST', body: form })
    // 将上传图片插入正文末尾
    insertImage(uploaded.url)
    // 第二步：对该资源执行 OCR 文本识别
    const ocr = await api<{ extracted_text: string; indexed: boolean }>(`/api/v1/assets/${uploaded.id}/ocr`, { method: 'POST' })
    const note = ocr.indexed ? t('workspace.editor.ocrIndexedNote') : t('workspace.editor.ocrDoneNote')
    // 拼装引用块并将多行识别结果每行加上 "> " 前缀
    const block = `> **${t('workspace.editor.ocrBlockTitle')}**${note}\n>\n> ${ocr.extracted_text.split('\n').join('\n> ')}`
    setBody(`${body.value}\n\n${block}\n`)
    // 同时把纯文本结果展示在浮层内
    aiResult.value = ocr.extracted_text
  } catch (err) {
    // 识别失败时写入错误提示
    aiError.value = err instanceof ApiClientError ? err.message : t('workspace.editor.ocrFailed')
  } finally {
    // 恢复 OCR 按钮可用态
    ocrBusy.value = false
  }
}

/**
 * 用 AI 生成结果替换此前记录的原选区内容
 */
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

/**
 * 将 AI 生成结果另起段落插入到原选区下方
 */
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

/**
 * 关闭 AI 结果浮层、中止流式请求并重置全部临时状态
 */
function closeAI() {
  aiAbort?.abort()
  aiAbort = null
  aiStreaming.value = false
  aiOpen.value = false
  aiResult.value = ''
  aiError.value = ''
  aiRange = null
}

// 向父组件暴露编辑器控制与图片上传接口
/**
 * 在源码/分屏模式下将 CodeMirror 滚动到指定标题行（按 slug 与出现序号匹配）
 */
function scrollToHeading(id: string, occurrence = 0): boolean {
  if (!sourceView) return false
  const doc = sourceView.state.doc
  let seen = 0
  for (let i = 1; i <= doc.lines; i += 1) {
    const line = doc.line(i)
    const match = /^(#{1,3})\s+(.+)$/.exec(line.text)
    if (!match) continue
    if (slugify(match[2].trim()) !== id) continue
    if (seen === occurrence) {
      sourceView.dispatch({
        effects: EditorView.scrollIntoView(line.from, { y: 'start', yMargin: 24 }),
      })
      return true
    }
    seen += 1
  }
  return false
}

defineExpose({ toggleMode, switchMode, wrap, uploadImage, insertImage, uploadAttachment, scrollToHeading })

// 切换文档 ID 时重新拆分 frontmatter 与正文并强制同步双编辑器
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

// 监听外部 v-model 变化；仅正文实际不同时刷新编辑器以免破坏光标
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

// 监听主题切换并热更新 CodeMirror 配色主题
watch(
  () => theme.resolvedMode,
  () => {
    if (sourceView) {
      sourceView.dispatch({ effects: themeCompartment.reconfigure(themeExt()) })
    }
  },
)

// 组件挂载时若默认非可视化模式则立即初始化源码编辑器
onMounted(() => {
  if (mode.value !== 'visual') mountSource()
})
// 组件卸载前销毁源码与可视化编辑器实例释放资源
onBeforeUnmount(() => {
  destroySource()
  editor.value?.destroy()
})
</script>

<template>
  <!-- 文档编辑器根节点 -->
  <div class="editor" @dragover.prevent @drop="onEditorDrop">
    <!-- 顶部工具栏：编辑模式切换、Vim 开关、Frontmatter 开关、AI 辅助与 OCR -->
    <div class="toolbar">
      <!-- 可视化 / 分屏 / 源码模式切换按钮组 -->
      <div class="mode-group">
        <button type="button" :class="{ active: mode === 'visual' }" @click="switchMode('visual')">{{ t('workspace.editor.modeVisual') }}</button>
        <button type="button" :class="{ active: mode === 'split' }" @click="switchMode('split')">{{ t('workspace.editor.modeSplit') }}</button>
        <button type="button" :class="{ active: mode === 'source' }" @click="switchMode('source')">{{ t('workspace.editor.modeSource') }}</button>
      </div>
      <!-- 非可视化模式显示的 Vim 键位切换按钮 -->
      <button v-if="mode !== 'visual'" type="button" class="ghost" :class="{ active: vimEnabled }" :title="t('workspace.editor.vimTitle')" @click="toggleVim">
        {{ vimEnabled ? `Vim: ${vimMode.toUpperCase()}` : t('workspace.editor.vimToggle') }}
      </button>
      <!-- YAML 属性面板展开/收起按钮 -->
      <button type="button" class="ghost" @click="fmOpen = !fmOpen">
        {{ fmOpen ? t('workspace.editor.collapseProps') : t('workspace.editor.yamlProps') }}
      </button>
      <!-- 快捷插入嵌入式脑图与流程图 -->
      <button type="button" class="ghost" :title="t('workspace.editor.insertMindmapTitle')" @click="insertDiagramBlock('mindmap')">
        {{ t('workspace.editor.insertMindmap') }}
      </button>
      <button type="button" class="ghost" :title="t('workspace.editor.insertFlowchartTitle')" @click="insertDiagramBlock('flowchart')">
        {{ t('workspace.editor.insertFlowchart') }}
      </button>
      <!-- AI 写作辅助动作按钮组与图片 OCR 入口 -->
      <div class="ai-bar">
        <button type="button" class="ghost" :title="t('workspace.editor.polishTitle')" @click="runAssist('polish')">{{ t('workspace.editor.polish') }}</button>
        <button type="button" class="ghost" :title="t('workspace.editor.explainCodeTitle')" @click="runAssist('explain_code')">{{ t('workspace.editor.explainCode') }}</button>
        <button type="button" class="ghost" :title="t('workspace.editor.summarizeTitle')" @click="runAssist('summarize')">{{ t('workspace.editor.summarize') }}</button>
        <!-- 扩展 AI 动作下拉选择器 -->
        <select v-model="aiActionChoice" class="ai-more" :title="t('workspace.editor.moreAiTitle')" @change="onExtraAIChange">
          <option value="">{{ t('workspace.editor.moreAi') }}</option>
          <option v-for="a in extraAIActions" :key="a.id" :value="a.id">{{ a.label }}</option>
        </select>
        <!-- 隐藏图片选择框与 OCR 触发按钮 -->
        <input ref="ocrInputRef" type="file" accept="image/png,image/jpeg,image/gif,image/webp" hidden @change="onOCRFileChange" />
        <button
          type="button"
          class="ghost"
          :disabled="!spaceId || ocrBusy"
          :title="t('workspace.editor.ocrTitle')"
          @click="ocrInputRef?.click()"
        >
          {{ ocrBusy ? t('workspace.editor.ocrBusy') : t('workspace.editor.ocrBtn') }}
        </button>
        <input ref="attachInputRef" type="file" :accept="attachAccept" hidden @change="onAttachFileChange" />
        <button type="button" class="ghost" :disabled="!spaceId || attachBusy" :title="t('workspace.editor.attachTitle')" @click="attachInputRef?.click()">
          {{ attachBusy ? t('workspace.editor.attachBusy') : t('workspace.editor.attachBtn') }}
        </button>
      </div>
      <!-- 右侧快捷键说明提示 -->
      <span class="hint">{{ t('workspace.editor.shortcutHint') }}</span>
    </div>
    <p v-if="attachError" class="attach-error">{{ attachError }}</p>

    <!-- AI 辅助与 OCR 结果浮层面板 -->
    <div v-if="aiOpen" class="ai-popover">
      <div class="ai-popover-head">
        <strong>{{ t('workspace.editor.aiResultTitle') }}{{ aiStreaming ? t('workspace.editor.aiStreamingSuffix') : '' }}</strong>
        <button type="button" class="ghost" @click="closeAI">{{ t('common.actions.close') }}</button>
      </div>
      <!-- 错误提示与流式 Markdown 预览结果 -->
      <p v-if="aiError" class="ai-err">{{ aiError }}</p>
      <div v-if="aiResult" class="ai-body">
        <MarkdownPreview :source="aiResult" />
      </div>
      <!-- 生成完成后的写回操作按钮组 -->
      <div v-if="aiResult && !aiStreaming" class="ai-actions">
        <button type="button" class="ghost" @click="applyAIReplace">{{ t('workspace.editor.replaceSelection') }}</button>
        <button type="button" class="ghost" @click="applyAIInsertBelow">{{ t('workspace.editor.insertBelow') }}</button>
      </div>
    </div>

    <!-- YAML Frontmatter 属性编辑表单 -->
    <div v-if="fmOpen" class="frontmatter">
      <label>{{ t('workspace.editor.fmTitle') }}<input v-model="frontmatter.title" @input="emitValue" /></label>
      <label>{{ t('workspace.editor.fmStatus') }}<input v-model="frontmatter.status" placeholder="draft / in_review / approved" @input="emitValue" /></label>
      <label>{{ t('workspace.editor.fmOwner') }}<input v-model="frontmatter.owner" @input="emitValue" /></label>
      <!-- 标签数组输入：以逗号分隔解析 -->
      <label>
        {{ t('workspace.editor.fmTags') }}
        <input
          :value="(Array.isArray(frontmatter.tags) ? frontmatter.tags : []).join(', ')"
          placeholder="go, redis, k8s"
          @input="frontmatter.tags = ($event.target as HTMLInputElement).value.split(',').map((item) => item.trim()).filter(Boolean); emitValue()"
        />
      </label>
      <!-- 技术栈数组输入：以逗号分隔解析 -->
      <label>
        {{ t('workspace.editor.fmTechStack') }}
        <input
          :value="(Array.isArray(frontmatter.tech_stack) ? frontmatter.tech_stack : []).join(', ')"
          placeholder="Go, PostgreSQL"
          @input="frontmatter.tech_stack = ($event.target as HTMLInputElement).value.split(',').map((item) => item.trim()).filter(Boolean); emitValue()"
        />
      </label>
    </div>

    <!-- 编辑主体：按模式切换可视化、分屏与纯源码视图 -->
    <div v-if="mode === 'visual'" class="visual-wrap">
      <!-- TipTap 可视化富文本内容区 -->
      <EditorContent :editor="editor" class="visual" />
      <!-- 斜杠命令候选菜单 -->
      <div v-if="slashOpen" class="slash">
        <button v-for="item in filteredSlash" :key="item.id" type="button" @click="applySlash(item.id)">{{ item.label }}</button>
      </div>
      <!-- [[双链]] 自动补全候选菜单 -->
      <div v-if="wikiOpen && filteredWikiDocs.length" class="slash wiki-pop">
        <button v-for="d in filteredWikiDocs" :key="d.id" type="button" @click="applyWikiDoc(d.title)">[[{{ d.title }}]]</button>
      </div>
    </div>

    <div v-else-if="mode === 'split'" class="split">
      <!-- 左侧源码编辑区与双链浮层 -->
      <div class="source-wrap">
        <div ref="sourceHost" class="source" />
        <div v-if="wikiOpen && filteredWikiDocs.length" class="slash wiki-pop">
          <button v-for="d in filteredWikiDocs" :key="d.id" type="button" @click="applyWikiDoc(d.title)">[[{{ d.title }}]]</button>
        </div>
      </div>
      <!-- 右侧实时 Markdown 预览区 -->
      <div class="preview-pane">
        <MarkdownPreview :source="body" editable @wikilink="emit('wikilink', $event)" @edit-diagram="openDiagramModal" />
      </div>
    </div>

    <div v-else class="source-wrap">
      <!-- 纯源码编辑区与双链浮层 -->
      <div ref="sourceHost" class="source source-only" />
      <div v-if="wikiOpen && filteredWikiDocs.length" class="slash wiki-pop">
        <button v-for="d in filteredWikiDocs" :key="d.id" type="button" @click="applyWikiDoc(d.title)">[[{{ d.title }}]]</button>
      </div>
    </div>

    <DiagramModal
      :open="diagramModalOpen"
      :kind="diagramModalKind"
      :source="diagramModalSource"
      @close="diagramModalOpen = false"
      @save="saveDiagramModal"
    />
  </div>
</template>

<style scoped>
/* 编辑器整体纵向布局（minmax(0, 1fr) 防止宽代码块撑破父容器盖住右侧大纲） */
.editor { display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; min-width: 0; }
.attach-error { margin: 0; color: #f87171; font-size: 12px; }
/* 顶部工具栏与分段模式切换按钮组 */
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
/* 工具栏次级幽灵按钮 */
.ghost { border: 1px solid transparent; background: transparent; color: var(--text-muted); border-radius: 6px; padding: 4px 8px; cursor: pointer; font-size: 11.5px; }
.ghost:hover { background: var(--bg-elevated); border-color: var(--border-subtle); color: var(--text-primary); }
/* YAML Frontmatter 属性编辑表单 */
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
/* 工具栏右侧快捷键提示 */
.hint { color: var(--text-muted); font-size: 12px; margin-left: auto; }
/* TipTap 可视化编辑区与自定义 Callout 块样式 */
.visual-wrap { position: relative; min-width: 0; overflow-x: auto; border: 1px solid var(--border-subtle); border-radius: 10px; background: var(--bg-surface); padding: 16px; }
.visual :deep(.ProseMirror) { min-height: 460px; outline: none; line-height: 1.7; }
.visual :deep(.callout) { border-left: 4px solid var(--accent-primary); background: var(--bg-elevated); padding: 8px 12px; border-radius: 8px; }
.visual :deep(.callout-warning), .visual :deep(.callout-danger) { border-left-color: var(--accent-warning); }
/* 分屏双栏容器与 CodeMirror 源码/预览面板 */
.split { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 12px; min-height: 460px; min-width: 0; }
.source-wrap { position: relative; min-height: 460px; min-width: 0; }
.source { border: 1px solid var(--border-subtle); border-radius: 10px; overflow: hidden; background: var(--bg-surface); min-height: 460px; }
.source :deep(.cm-editor) { height: 100%; min-height: 460px; font-family: var(--font-mono); font-size: 13px; }
.preview-pane { border: 1px solid var(--border-subtle); border-radius: 10px; background: var(--bg-surface); padding: 16px; overflow: auto; min-height: 460px; min-width: 0; }
/* 斜杠命令与双链补全浮层 */
.slash { position: absolute; left: 16px; bottom: 16px; z-index: 5; display: grid; gap: 4px; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 8px; padding: 6px; box-shadow: 0 10px 24px rgba(0, 0, 0, 0.3); }
.slash button { border: 0; background: transparent; color: var(--text-primary); text-align: left; padding: 5px 10px; border-radius: 6px; cursor: pointer; font-size: 13px; }
.slash button:hover { background: var(--bg-elevated); }
/* AI 操作栏与结果浮层卡片 */
.ai-bar { display: inline-flex; gap: 4px; align-items: center; flex-wrap: wrap; }
.ai-more { border: 1px solid var(--border-subtle); background: var(--bg-surface); color: var(--text-muted); border-radius: 6px; padding: 3px 6px; font-size: 11.5px; cursor: pointer; }
.ai-popover { border: 1px solid color-mix(in srgb, var(--accent-primary) 45%, transparent); background: var(--bg-surface); border-radius: 10px; padding: 12px; display: grid; gap: 8px; }
.ai-popover-head { display: flex; justify-content: space-between; align-items: center; font-size: 13px; }
.ai-body { max-height: 260px; overflow: auto; }
.ai-actions { display: flex; gap: 8px; justify-content: flex-end; }
.ai-err { margin: 0; color: #f87171; font-size: 12px; }
/* 窄屏响应：分屏改为单列并隐藏快捷键提示 */
@media (max-width: 960px) {
  .split { grid-template-columns: 1fr; }
  .hint { display: none; }
}
</style>
