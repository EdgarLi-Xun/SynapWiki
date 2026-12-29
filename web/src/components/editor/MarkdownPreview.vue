<script setup lang="ts">
/**
 * Markdown 增强预览组件。
 * 将 Markdown 原文渲染为经过安全消毒的 HTML，并按需增强 Shiki 代码高亮卡片、
 * 代码组标签页、Mermaid 图表、KaTeX 数学公式、OpenAPI 接口概览、SVG 白板及双链按钮。
 */
import { createApp, nextTick, onBeforeUnmount, onMounted, ref, watch, type App } from 'vue'
import { useI18n } from 'vue-i18n'
import { marked } from 'marked'
import mermaid from 'mermaid'
import katex from 'katex'
import { codeToHtml } from 'shiki'
import { parseCodeInfo, slugify } from '../../lib/markdown'
import { sanitizeHtml } from '../../lib/sanitize'
import { useThemeStore } from '../../stores/theme'
import MindmapCanvas from '../diagram/MindmapCanvas.vue'
import FlowchartCanvas from '../diagram/FlowchartCanvas.vue'
import 'katex/dist/katex.min.css'

/** 组件入参：待渲染的 Markdown 源文本与是否允许点击编辑图表。 */
const props = withDefaults(defineProps<{ source: string; editable?: boolean }>(), { editable: false })
/** 组件事件：双链点击与图表块编辑请求。 */
const emit = defineEmits<{
  wikilink: [target: string]
  editDiagram: [payload: { kind: 'mindmap' | 'flowchart'; index: number; content: string }]
}>()
// 国际化翻译函数与当前语言响应式引用
const { t, locale } = useI18n()
// 主题仓库，用于读取当前明暗模式与 Shiki 高亮主题
const theme = useThemeStore()
// 预览正文根容器 DOM 引用，用于后续 DOM 增强扫描
const articleRef = ref<HTMLElement | null>(null)
// 经过消毒后的预览 HTML 字符串
const html = ref('')
// 异步渲染递增序号，用于丢弃过期的并发渲染结果
let renderSeq = 0

/**
 * 对文本执行 HTML 特殊字符转义，防止注入或破坏标记结构。
 * @param value 原始文本
 * @returns 转义后的安全字符串
 */
function escapeHtml(value: string) {
  // 将常见 HTML 元字符替换为对应实体编码
  return value.replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[char] || char))
}

/**
 * 预处理自定义 `::: code-group ... :::` 容器语法，转换为带 `.code-group` 类名的包裹 div。
 * @param source Markdown 源文本
 * @returns 替换容器标记后的文本
 */
function preprocessCodeGroups(source: string) {
  // 匹配多行代码组块并在内部前后保留空行，确保 marked 继续解析其中的代码块
  return source.replace(/:::\s*code-group\s*\n([\s\S]*?)\n:::/g, (_, inner: string) => {
    return `\n<div class="code-group">\n\n${inner.trim()}\n\n</div>\n`
  })
}

/**
 * 执行完整的 Markdown 解析、安全消毒与 DOM 后处理增强流程。
 * 通过递增序号防止多次异步渲染乱序覆盖最终画面。
 */
let previewCleanup: (() => void) | null = null
let diagramApps: App[] = []

function unmountDiagramApps() {
  for (const app of diagramApps) {
    try { app.unmount() } catch { /* ignore */ }
  }
  diagramApps = []
}

async function render() {
  // 分配本次渲染序号，用于后续异步节点后校验是否已被新渲染抢占
  const seq = ++renderSeq
  // 重渲染前先卸载当前预览根节点上的附件子应用与图表子应用，避免泄漏
  previewCleanup?.()
  previewCleanup = null
  unmountDiagramApps()
  const preview = await import('../preview/enhanceAssets')
  if (seq !== renderSeq) return
  // 暂存 KaTeX 渲染结果，避免 sanitizeHtml 误删数学公式标签
  const mathTokens: string[] = []
  /**
   * 保存单段 KaTeX HTML 并返回占位令牌。
   * @param rendered KaTeX 生成的 HTML 字符串
   * @returns 用于在 Markdown 解析与消毒阶段占位的唯一标记
   */
  const stashMath = (rendered: string) => {
    // 构造基于数组索引的占位符
    const key = `@@SW_MATH_${mathTokens.length}@@`
    // 按序存入暂存表
    mathTokens.push(rendered)
    // 返回占位符供后续回填
    return key
  }

  // 创建自定义 marked 渲染器以接管标题锚点与特殊代码块
  const renderer = new marked.Renderer()
  // 为标题生成基于 slugify 的锚点 id，并通过 parseInline 保留标题内的加粗、行内代码等格式（后续由 sanitizeHtml 统一消毒）
  renderer.heading = function ({ tokens, text, depth }) {
    return `<h${depth} id="${escapeHtml(slugify(text))}">${this.parser.parseInline(tokens)}</h${depth}>`
  }
  // 根据代码块语言信息分流为 mermaid / openapi / whiteboard 或待 Shiki 高亮占位节点
  renderer.code = ({ text, lang }) => {
    // 解析代码块信息串中的语言名、标题与高亮行号
    const info = parseCodeInfo(lang || 'text')
    // Mermaid 语法保留原始文本等待客户端图表渲染
    if (info.lang === 'mermaid') {
      return `<pre class="mermaid">${escapeHtml(text)}</pre>`
    }
    // OpenAPI 代码块输出占位节点等待后续解析为接口概览卡
    if (info.lang === 'openapi') {
      return `<pre class="openapi-pending">${escapeHtml(text)}</pre>`
    }
    // Whiteboard 代码块输出占位节点等待后续解析为 SVG 白板
    if (info.lang === 'whiteboard') {
      return `<pre class="whiteboard-pending">${escapeHtml(text)}</pre>`
    }
    // Mindmap 代码块输出占位节点等待挂载交互式脑图画布
    if (info.lang === 'mindmap') {
      return `<pre class="mindmap-pending">${escapeHtml(text)}</pre>`
    }
    // Flowchart 代码块输出占位节点等待挂载交互式流程图画布
    if (info.lang === 'flowchart') {
      return `<pre class="flowchart-pending">${escapeHtml(text)}</pre>`
    }
    // 若配置了高亮行号则拼装 data-hl 属性
    const hlAttr = info.highlightLines.length ? ` data-hl="${escapeHtml(info.highlightLines.join(','))}"` : ''
    // 若配置了代码标题则拼装 data-title 属性
    const titleAttr = info.title ? ` data-title="${escapeHtml(info.title)}"` : ''
    // 其余代码语言输出待增强的占位代码块，保留语言、标题与高亮元数据
    return `<pre class="code-pending" data-lang="${escapeHtml(info.lang)}"${titleAttr}${hlAttr}><code>${escapeHtml(text)}</code></pre>`
  }

  // 先预处理代码组容器语法
  const withGroups = preprocessCodeGroups(props.source || '')
  // 依次转换 GitHub 风格 Callout 提示框以及块级/行内 KaTeX 数学公式
  const prepared = withGroups
    .replace(/^>\s*\[!(NOTE|TIP|WARNING|DANGER)\]\s*$/gim, '<aside class="callout" data-callout="$1">')
    .replace(/(<aside class="callout"[^>]*>)\n((?:>.*\n?)*)/g, (_, open, body) => `${open}${body.replace(/^>\s?/gm, '')}</aside>\n`)
    .replace(/\$\$([\s\S]+?)\$\$/g, (_, expr) => stashMath(katex.renderToString(expr, { throwOnError: false, displayMode: true, trust: false })))
    .replace(/\$([^$\n]+?)\$/g, (_, expr) => stashMath(katex.renderToString(expr, { throwOnError: false, trust: false })))

  // 解析 Markdown 并经过 HTML 安全消毒（禁用危险标签与脚本）
  let output = sanitizeHtml(await marked.parse(prepared, { renderer }))
  // 若已有更新的渲染任务启动，则立即丢弃本次过期结果
  if (seq !== renderSeq) return
  // 将暂存的 KaTeX 公式 HTML 逐一还原到对应占位符位置
  mathTokens.forEach((token, idx) => {
    output = output.replace(`@@SW_MATH_${idx}@@`, token)
  })
  // 记录此次输出是否与当前绑定字符串完全一致（如主题或语言切换导致正文未变）
  const sameHtml = html.value === output
  // 更新响应式的 HTML 内容以触发模板渲染
  html.value = output
  // 等待 Vue 将最新 HTML 刷新到真实 DOM
  await nextTick()
  // 再次校验渲染序号，避免过期任务修改新 DOM
  if (seq !== renderSeq) return
  // 若 HTML 字符串未变，Vue 不会重设 innerHTML，此处显式回写以确保后处理可重新增强
  if (sameHtml && articleRef.value) {
    articleRef.value.innerHTML = output
  }
  // 异步执行 Shiki 代码块语法高亮与复制按钮增强
  await enhanceCodeBlocks()
  // 再次校验渲染序号
  if (seq !== renderSeq) return
  // 将 OpenAPI 占位块增强为接口清单卡片
  enhanceOpenAPIBlocks()
  // 将 Whiteboard 占位块增强为 SVG 矢量图形
  enhanceWhiteboardBlocks()
  // 将 Mindmap 与 Flowchart 占位块增强为交互式图表画布
  enhanceDiagramBlocks()
  // 为多卡片代码组注入切换标签栏
  enhanceCodeGroups()
  // 将正文中的 `[[目标|别名]]` 双链语法替换为可点击按钮
  enhanceWikiLinks()
  // 将附件链接增强为预览卡片或行内预览按钮
  if (articleRef.value) {
    const cleanup = await preview.enhanceAssetLinks(articleRef.value)
    if (seq !== renderSeq) {
      cleanup()
      return
    }
    previewCleanup = cleanup
  }
  // 查找所有待渲染的 Mermaid 图表容器
  const mermaidNodes = articleRef.value?.querySelectorAll('.mermaid')
  // 若存在 Mermaid 图表则按当前明暗主题初始化并批量渲染，吞掉单图语法异常
  if (mermaidNodes && mermaidNodes.length > 0) {
    mermaid.initialize({ startOnLoad: false, theme: theme.resolvedMode === 'light' ? 'default' : 'dark' })
    await mermaid.run({ nodes: Array.from(mermaidNodes) as HTMLElement[] }).catch(() => undefined)
  }
}

/**
 * 扫描 `pre.code-pending` 节点，将其替换为带头部标题、复制按钮、Shiki 高亮与 diff 标记的代码卡片。
 */
async function enhanceCodeBlocks() {
  // 查询当前预览容器内所有待高亮的代码块
  const blocks = articleRef.value?.querySelectorAll('pre.code-pending')
  // 若容器未挂载或无匹配节点则直接返回
  if (!blocks) return
  // 逐个异步构建增强卡片并替换原占位节点
  for (const block of blocks) {
    // 读取代码语言属性，缺省回退为 text
    const lang = block.getAttribute('data-lang') || 'text'
    // 读取可选的代码块标题
    const title = block.getAttribute('data-title') || ''
    // 读取逗号分隔的高亮行号原始串
    const hlRaw = block.getAttribute('data-hl') || ''
    // 解析为大于 0 的高亮行号集合以便 O(1) 查询
    const hlSet = new Set(hlRaw ? hlRaw.split(',').map((n) => Number(n)).filter((n) => n > 0) : [])
    // 提取原始纯文本代码内容
    const code = block.textContent || ''

    // 创建外层代码卡片容器
    const wrapper = document.createElement('div')
    wrapper.className = 'code-card'
    // 为代码组标签页提供展示文案（优先使用标题，其次使用语言名）
    wrapper.setAttribute('data-tab-label', title || lang)

    // 创建卡片头部工具栏
    const head = document.createElement('div')
    head.className = 'code-card-head'
    // 头部左侧展示标题与语言组合标签
    const label = document.createElement('span')
    label.className = 'code-card-label'
    label.textContent = title ? `${title} · ${lang}` : lang
    // 头部右侧创建复制按钮
    const copyBtn = document.createElement('button')
    copyBtn.type = 'button'
    copyBtn.className = 'code-copy-btn'
    copyBtn.textContent = t('common.actions.copy')
    // 点击时写入系统剪贴板并在 1.5 秒内显示“已复制”反馈
    copyBtn.addEventListener('click', () => {
      void navigator.clipboard?.writeText(code).then(() => {
        copyBtn.textContent = t('common.actions.copied')
        window.setTimeout(() => { copyBtn.textContent = t('common.actions.copy') }, 1500)
      })
    })
    // 组装头部工具栏节点
    head.appendChild(label)
    head.appendChild(copyBtn)

    // 创建代码正文容器
    const body = document.createElement('div')
    body.className = 'code-card-body'
    // 尝试调用 Shiki 按双主题执行语法高亮
    try {
      const rendered = await codeToHtml(code, {
        lang,
        // 分别映射亮色与暗色主题名，缺失时使用内置默认主题
        themes: { light: theme.shikiLight || 'github-light', dark: theme.shikiDark || 'tokyo-night' },
        // 自定义行级转换器，用于注入高亮行与 diff 增删行样式类
        transformers: [
          {
            /** 在 Shiki 输出每一行 HAST 节点时追加辅助类名。 */
            line(node, lineNo) {
              // 若行号命中指定高亮集合则添加 highlighted 类
              if (hlSet.has(lineNo)) {
                this.addClassToHast(node, 'highlighted')
              }
              // diff 语言模式下识别以单 `+` 或单 `-` 开头的增删行
              if (lang === 'diff') {
                // 取出当前 1-based 行号对应的原始源码行
                const rawLine = code.split('\n')[lineNo - 1] ?? ''
                // 排除文件头 `+++` 后标记新增行
                if (rawLine.startsWith('+') && !rawLine.startsWith('+++')) this.addClassToHast(node, 'diff-add')
                // 排除文件头 `---` 后标记删除行
                if (rawLine.startsWith('-') && !rawLine.startsWith('---')) this.addClassToHast(node, 'diff-del')
              }
            },
          },
        ],
      })
      // 写入 Shiki 生成的高亮 HTML
      body.innerHTML = rendered
    } catch {
      // 不支持的语言或高亮异常时降级渲染为纯文本代码块
      const pre = document.createElement('pre')
      const codeEl = document.createElement('code')
      codeEl.textContent = code
      pre.appendChild(codeEl)
      body.appendChild(pre)
    }
    // 组装卡片头部与正文并原地替换原占位节点
    wrapper.appendChild(head)
    wrapper.appendChild(body)
    block.replaceWith(wrapper)
  }
}

/**
 * 扫描 `pre.openapi-pending` 节点，解析 JSON 规范或简写接口行并渲染为接口清单卡片。
 */
function enhanceOpenAPIBlocks() {
  // 查询所有 OpenAPI 占位代码块
  const nodes = articleRef.value?.querySelectorAll('pre.openapi-pending')
  // 无匹配节点时直接返回
  if (!nodes) return
  // 逐个解析并替换为结构化卡片
  for (const node of nodes) {
    // 提取去除首尾空白后的原始规范文本
    const raw = (node.textContent || '').trim()
    // 创建 OpenAPI 卡片容器
    const card = document.createElement('div')
    card.className = 'openapi-card'
    // 创建卡片标题栏并填入默认国际化标题
    const header = document.createElement('div')
    header.className = 'openapi-head'
    const titleEl = document.createElement('strong')
    titleEl.textContent = t('workspace.preview.openapiOverview')
    header.appendChild(titleEl)
    // 存放解析出的接口行条目（方法、路径、摘要）
    const rows: Array<{ method: string; path: string; summary: string }> = []
    // 优先按标准 OpenAPI JSON 结构解析
    try {
      const spec = JSON.parse(raw) as { info?: { title?: string; version?: string }; paths?: Record<string, Record<string, { summary?: string; description?: string }>> }
      // 若包含 info.title，则覆盖卡片标题并可选附带版本号
      if (spec.info?.title) titleEl.textContent = `${spec.info.title}${spec.info.version ? ` (${spec.info.version})` : ''}`
      // 遍历所有路径及对应的 HTTP 方法定义
      for (const [p, ops] of Object.entries(spec.paths || {})) {
        for (const [method, meta] of Object.entries(ops || {})) {
          // 仅收录标准 HTTP 方法键，忽略 parameters 等非操作字段
          if (!/^(get|post|put|patch|delete|head|options)$/i.test(method)) continue
          // 将标准化大写方法、路径及摘要/描述加入结果列表
          rows.push({ method: method.toUpperCase(), path: p, summary: meta?.summary || meta?.description || '' })
        }
      }
    } catch {
      // JSON 解析失败时降级按“方法 路径 摘要”简写逐行正则提取
      for (const line of raw.split('\n')) {
        const m = line.trim().match(/^(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\s+(\S+)(?:\s+[-:#]?\s*(.*))?$/i)
        if (m) rows.push({ method: m[1].toUpperCase(), path: m[2], summary: (m[3] || '').trim() })
      }
    }
    // 将标题栏加入卡片
    card.appendChild(header)
    // 未解析出任何接口条目时保留原始文本展示
    if (!rows.length) {
      const pre = document.createElement('pre')
      pre.textContent = raw
      card.appendChild(pre)
    } else {
      // 创建接口条目列表容器
      const list = document.createElement('div')
      list.className = 'openapi-list'
      // 逐条构建包含方法徽标、路径与摘要的行元素
      for (const row of rows) {
        const item = document.createElement('div')
        item.className = 'openapi-row'
        const badge = document.createElement('span')
        badge.className = `openapi-method m-${row.method.toLowerCase()}`
        badge.textContent = row.method
        const pathEl = document.createElement('code')
        pathEl.className = 'openapi-path'
        pathEl.textContent = row.path
        const sumEl = document.createElement('span')
        sumEl.className = 'openapi-sum'
        sumEl.textContent = row.summary
        item.append(badge, pathEl, sumEl)
        list.appendChild(item)
      }
      card.appendChild(list)
    }
    // 用生成的卡片替换原占位节点
    node.replaceWith(card)
  }
}

/**
 * 扫描 `pre.whiteboard-pending` 节点，将 JSON 图形描述安全渲染为只读 SVG 白板卡片。
 */
function enhanceWhiteboardBlocks() {
  // 查询所有白板占位代码块
  const nodes = articleRef.value?.querySelectorAll('pre.whiteboard-pending')
  // 无匹配节点时直接返回
  if (!nodes) return
  // SVG XML 命名空间常量
  const ns = 'http://www.w3.org/2000/svg'
  // 逐个解析 JSON 图元定义并构建 SVG
  for (const node of nodes) {
    // 提取去除首尾空白后的原始文本
    const raw = (node.textContent || '').trim()
    try {
      // 将文本解析为带宽高和图元数组的数据结构
      const data = JSON.parse(raw) as {
        width?: number
        height?: number
        items?: Array<{
          type: 'rect' | 'circle' | 'line' | 'text'
          x?: number; y?: number; w?: number; h?: number; r?: number
          x1?: number; y1?: number; x2?: number; y2?: number
          text?: string; fill?: string; stroke?: string
        }>
      }
      // 画布宽度钳制在 [120, 1600]，默认 640
      const w = Math.min(1600, Math.max(120, Number(data.width) || 640))
      // 画布高度钳制在 [80, 1200]，默认 260
      const h = Math.min(1200, Math.max(80, Number(data.height) || 260))
      // 创建外层白板卡片容器
      const wrap = document.createElement('div')
      wrap.className = 'whiteboard-card'
      // 创建 SVG 根元素并配置无障碍描述与自适应视口
      const svg = document.createElementNS(ns, 'svg')
      svg.setAttribute('viewBox', `0 0 ${w} ${h}`)
      svg.setAttribute('width', '100%')
      svg.setAttribute('role', 'img')
      svg.setAttribute('aria-label', t('workspace.preview.whiteboardAria'))
      /** 将任意值安全转换为有限数字字符串，非法值使用默认值。 */
      const num = (v: unknown, d = 0) => (typeof v === 'number' && Number.isFinite(v) ? String(v) : String(d))
      /** 仅放行十六进制色值、颜色关键词与 CSS 变量，防止样式属性注入。 */
      const safeColor = (v: unknown, fallback: string) =>
        typeof v === 'string' && /^(#[0-9a-fA-F]{3,8}|[a-zA-Z]{3,20}|var\(--[a-zA-Z0-9-]+\))$/.test(v.trim()) ? v.trim() : fallback
      // 最多绘制前 120 个图元以控制渲染开销
      for (const it of Array.isArray(data.items) ? data.items.slice(0, 120) : []) {
        // 绘制圆角矩形及可选的居中文字标签
        if (it.type === 'rect') {
          const el = document.createElementNS(ns, 'rect')
          el.setAttribute('x', num(it.x))
          el.setAttribute('y', num(it.y))
          el.setAttribute('width', num(it.w, 120))
          el.setAttribute('height', num(it.h, 54))
          el.setAttribute('rx', '8')
          el.setAttribute('fill', safeColor(it.fill, 'var(--bg-elevated)'))
          el.setAttribute('stroke', safeColor(it.stroke, 'var(--accent-primary)'))
          el.setAttribute('stroke-width', '1.5')
          svg.appendChild(el)
          // 若矩形带有文案则在中心点叠加 SVG 文本节点
          if (it.text) {
            const t = document.createElementNS(ns, 'text')
            t.setAttribute('x', String((Number(it.x) || 0) + (Number(it.w) || 120) / 2))
            t.setAttribute('y', String((Number(it.y) || 0) + (Number(it.h) || 54) / 2 + 4))
            t.setAttribute('text-anchor', 'middle')
            t.setAttribute('fill', 'var(--text-primary)')
            t.setAttribute('font-size', '13')
            t.textContent = String(it.text)
            svg.appendChild(t)
          }
        // 绘制圆形图元
        } else if (it.type === 'circle') {
          const el = document.createElementNS(ns, 'circle')
          el.setAttribute('cx', num(it.x))
          el.setAttribute('cy', num(it.y))
          el.setAttribute('r', num(it.r, 28))
          el.setAttribute('fill', safeColor(it.fill, 'var(--bg-elevated)'))
          el.setAttribute('stroke', safeColor(it.stroke, 'var(--accent-primary)'))
          el.setAttribute('stroke-width', '1.5')
          svg.appendChild(el)
        // 绘制直线段图元
        } else if (it.type === 'line') {
          const el = document.createElementNS(ns, 'line')
          el.setAttribute('x1', num(it.x1))
          el.setAttribute('y1', num(it.y1))
          el.setAttribute('x2', num(it.x2))
          el.setAttribute('y2', num(it.y2))
          el.setAttribute('stroke', safeColor(it.stroke, 'var(--text-muted)'))
          el.setAttribute('stroke-width', '1.8')
          svg.appendChild(el)
        // 绘制独立文本图元（仅在 text 非空时输出）
        } else if (it.type === 'text' && it.text) {
          const t = document.createElementNS(ns, 'text')
          t.setAttribute('x', num(it.x))
          t.setAttribute('y', num(it.y))
          t.setAttribute('fill', safeColor(it.fill, 'var(--text-primary)'))
          t.setAttribute('font-size', '13')
          t.textContent = String(it.text)
          svg.appendChild(t)
        }
      }
      // 将 SVG 挂载进容器并原地替换原占位节点
      wrap.appendChild(svg)
      node.replaceWith(wrap)
    } catch {
      // JSON 非法时降级展示纯文本原文
      const pre = document.createElement('pre')
      pre.textContent = raw
      node.replaceWith(pre)
    }
  }
}

/**
 * 扫描 `pre.mindmap-pending` 与 `pre.flowchart-pending` 节点，动态挂载交互式脑图/流程图卡片。
 */
function enhanceDiagramBlocks() {
  const root = articleRef.value
  if (!root) return
  const dark = theme.resolvedMode !== 'light'

  const mountKind = (selector: string, kind: 'mindmap' | 'flowchart') => {
    const nodes = root.querySelectorAll(selector)
    nodes.forEach((node, idx) => {
      const raw = node.textContent || ''
      const card = document.createElement('div')
      card.className = 'diagram-card'

      const head = document.createElement('div')
      head.className = 'diagram-card-head'
      const title = document.createElement('span')
      title.className = 'diagram-card-title'
      title.textContent = kind === 'mindmap' ? t('workspace.diagram.mindmapBadge') : t('workspace.diagram.flowchartBadge')
      head.appendChild(title)

      if (props.editable) {
        const editBtn = document.createElement('button')
        editBtn.type = 'button'
        editBtn.className = 'diagram-edit-btn'
        editBtn.textContent = t('workspace.diagram.editDiagram')
        editBtn.addEventListener('click', () => {
          emit('editDiagram', { kind, index: idx, content: raw })
        })
        head.appendChild(editBtn)
      }

      const host = document.createElement('div')
      host.className = 'diagram-card-host'
      card.append(head, host)
      node.replaceWith(card)

      const app = createApp(kind === 'mindmap' ? MindmapCanvas : FlowchartCanvas, {
        source: raw,
        dark,
        height: kind === 'mindmap' ? '380px' : '420px',
      })
      app.mount(host)
      diagramApps.push(app)
    })
  }

  mountKind('pre.mindmap-pending', 'mindmap')
  mountKind('pre.flowchart-pending', 'flowchart')
}

/**
 * 为包含两张及以上代码卡片的 `.code-group` 容器构建顶部标签页栏并绑定显隐切换逻辑。
 */
function enhanceCodeGroups() {
  // 查询所有代码组容器
  const groups = articleRef.value?.querySelectorAll('.code-group')
  // 无代码组时直接返回
  if (!groups) return
  // 逐个代码组初始化标签页
  for (const group of groups) {
    // 仅选取直属的代码卡片子节点，避免干扰嵌套结构
    const cards = Array.from(group.querySelectorAll(':scope > .code-card')) as HTMLElement[]
    // 卡片数少于 2 张时无需标签页切换栏
    if (cards.length < 2) continue
    // 创建标签栏容器
    const bar = document.createElement('div')
    bar.className = 'code-group-tabs'
    // 为每张代码卡片生成对应切换按钮
    cards.forEach((card, index) => {
      const btn = document.createElement('button')
      btn.type = 'button'
      // 默认激活第一张标签页
      btn.className = index === 0 ? 'tab-btn active' : 'tab-btn'
      // 优先读取卡片 data-tab-label，否则回退为序号标题
      btn.textContent = card.getAttribute('data-tab-label') || `Tab ${index + 1}`
      // 默认仅显示第一张代码卡片
      card.style.display = index === 0 ? '' : 'none'
      // 点击标签按钮时切换所有按钮激活态与卡片显隐状态
      btn.addEventListener('click', () => {
        bar.querySelectorAll('.tab-btn').forEach((el, i) => el.classList.toggle('active', i === index))
        cards.forEach((el, i) => { el.style.display = i === index ? '' : 'none' })
      })
      bar.appendChild(btn)
    })
    // 将标签栏插入代码组最顶部
    group.insertBefore(bar, group.firstChild)
  }
}

/**
 * 遍历正文纯文本节点，将 `[[目标]]` 或 `[[目标|展示文案]]` 双链语法替换为可点击按钮。
 * 自动跳过代码块、链接、按钮与 KaTeX 公式内部文本。
 */
function enhanceWikiLinks() {
  // 读取预览正文根元素
  const root = articleRef.value
  // 未挂载时直接返回
  if (!root) return
  // 创建文本节点遍历器
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  // 预先收集命中的文本节点，避免遍历期间修改 DOM 结构导致游标错位
  const nodes: Text[] = []
  let current = walker.nextNode()
  while (current) {
    // 检查父级元素是否位于受保护区域之外且文本包含双链模式
    const parent = current.parentElement
    if (
      parent &&
      !parent.closest('pre, code, a, button, .katex, .code-card') &&
      current.nodeValue &&
      /\[\[[^\[\]\n|]+(?:\|[^\[\]\n]+)?\]\]/.test(current.nodeValue)
    ) {
      nodes.push(current as Text)
    }
    // 推进至下一个文本节点
    current = walker.nextNode()
  }
  // 全局匹配双链目标与可选别名文案
  const re = /\[\[([^\[\]\n|]+)(?:\|([^\[\]\n]+))?\]\]/g
  // 逐个拆解命中的文本节点并用 DocumentFragment 替换
  for (const textNode of nodes) {
    const raw = textNode.nodeValue || ''
    const frag = document.createDocumentFragment()
    // 记录上一处匹配结束下标
    let lastIdx = 0
    // 重置全局正则游标
    re.lastIndex = 0
    let m: RegExpExecArray | null
    // 循环提取文本中出现的每一处双链
    while ((m = re.exec(raw)) !== null) {
      // 追加匹配前的普通文本片段
      if (m.index > lastIdx) {
        frag.appendChild(document.createTextNode(raw.slice(lastIdx, m.index)))
      }
      // 去除首尾空白得到链接目标与展示文案（无别名时使用目标名）
      const target = m[1].trim()
      const label = (m[2] || m[1]).trim()
      // 构造双链交互按钮并绑定 wikilink 事件派发
      const btn = document.createElement('button')
      btn.type = 'button'
      btn.className = 'wikilink-btn'
      btn.textContent = label
      btn.title = t('workspace.preview.wikilinkTitle', { target })
      btn.addEventListener('click', () => emit('wikilink', target))
      frag.appendChild(btn)
      // 推进游标至当前匹配末尾
      lastIdx = m.index + m[0].length
    }
    // 追加最后一个匹配之后的尾部普通文本
    if (lastIdx < raw.length) {
      frag.appendChild(document.createTextNode(raw.slice(lastIdx)))
    }
    // 用组装完成的文档片段原地替换原文本节点
    textNode.replaceWith(frag)
  }
}

// 挂载后按当前主题初始化 Mermaid 并触发首次全文渲染
onMounted(() => {
  mermaid.initialize({ startOnLoad: false, theme: theme.resolvedMode === 'light' ? 'default' : 'dark' })
  void render()
})
// 监听 Markdown 源文本变化并重新渲染
watch(() => props.source, () => void render())
// 监听全局明暗模式变化以重绘 Mermaid 与代码块主题
watch(() => theme.resolvedMode, () => void render())
// 监听 Shiki 亮/暗配色主题切换并重新渲染代码块
watch([() => theme.shikiLight, () => theme.shikiDark], () => void render())
// 监听界面语言切换以刷新复制按钮与卡片文案
watch(locale, () => void render())
// 卸载时清理动态挂载的附件与图表预览组件
onBeforeUnmount(() => {
  previewCleanup?.()
  previewCleanup = null
  unmountDiagramApps()
})
</script>

<template>
  <!-- Markdown 渲染与 DOM 后处理增强的根容器 -->
  <article ref="articleRef" class="markdown-body" v-html="html" />
</template>

<style scoped>
/* 正文基础排版与横向溢出保护 */
.markdown-body { line-height: 1.7; min-width: 0; overflow-wrap: break-word; }
.markdown-body :deep(pre),
.markdown-body :deep(table) { overflow-x: auto; max-width: 100%; }
.markdown-body :deep(table) { display: block; border-collapse: collapse; }
.markdown-body :deep(th), .markdown-body :deep(td) { border: 1px solid var(--border-subtle); padding: 6px 10px; }
/* 提示框与警告/危险变体样式 */
.markdown-body :deep(.callout) { border-left: 4px solid var(--accent-primary); background: var(--bg-elevated); padding: 10px 14px; border-radius: 8px; margin: 12px 0; }
.markdown-body :deep(.callout[data-callout='WARNING']), .markdown-body :deep(.callout[data-callout='DANGER']) { border-left-color: var(--accent-warning); }
/* 可折叠详情块与自适应图片样式 */
.markdown-body :deep(details) { border: 1px solid var(--border-subtle); border-radius: 8px; padding: 8px 12px; margin: 12px 0; }
.markdown-body :deep(img) { max-width: 100%; border-radius: 8px; }

/* 代码块卡片、头部操作栏与 CSS 计数器行号 */
.markdown-body :deep(.code-card) { border: 1px solid var(--border-subtle); border-radius: 9px; overflow: hidden; margin: 12px 0; background: var(--bg-code); }
.markdown-body :deep(.code-card-head) { display: flex; justify-content: space-between; align-items: center; padding: 6px 12px; background: color-mix(in srgb, var(--bg-elevated) 65%, var(--bg-code)); border-bottom: 1px solid var(--border-subtle); font-size: 11px; color: var(--text-muted); }
.markdown-body :deep(.code-copy-btn) { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 6px; padding: 2px 8px; font-size: 12px; cursor: pointer; }
.markdown-body :deep(.code-card-body pre) { margin: 0; padding: 12px 0; overflow-x: auto; font-family: var(--font-mono); font-size: 13px; }
.markdown-body :deep(.code-card-body code) { counter-reset: line; display: grid; }
.markdown-body :deep(.code-card-body .line) { padding: 0 14px 0 0; }
.markdown-body :deep(.code-card-body .line::before) { counter-increment: line; content: counter(line); display: inline-block; width: 34px; padding-right: 10px; text-align: right; color: var(--text-muted); opacity: 0.65; user-select: none; }
/* 指定高亮行与 diff 增删行底色 */
.markdown-body :deep(.code-card-body .line.highlighted) { background: color-mix(in srgb, var(--accent-primary) 16%, transparent); }
.markdown-body :deep(.code-card-body .line.diff-add) { background: color-mix(in srgb, var(--accent-success) 18%, transparent); }
.markdown-body :deep(.code-card-body .line.diff-del) { background: color-mix(in srgb, #ef4444 18%, transparent); }

/* 多卡片代码组与顶部标签页切换栏 */
.markdown-body :deep(.code-group) { border: 1px solid var(--border-subtle); border-radius: 10px; overflow: hidden; margin: 14px 0; }
.markdown-body :deep(.code-group .code-card) { border: 0; border-radius: 0; margin: 0; }
.markdown-body :deep(.code-group-tabs) { display: flex; gap: 2px; padding: 6px 8px 0; background: var(--bg-surface); border-bottom: 1px solid var(--border-subtle); overflow-x: auto; }
.markdown-body :deep(.code-group-tabs .tab-btn) { border: 0; border-bottom: 2px solid transparent; background: transparent; color: var(--text-muted); padding: 6px 10px; cursor: pointer; font-size: 12px; white-space: nowrap; }
.markdown-body :deep(.code-group-tabs .tab-btn.active) { color: var(--text-primary); border-bottom-color: var(--accent-primary); }
/* 双链按钮行内样式 */
.markdown-body :deep(.wikilink-btn) { border: 0; padding: 0 3px; border-radius: 4px; background: color-mix(in srgb, var(--accent-primary) 14%, transparent); color: var(--accent-primary); font: inherit; cursor: pointer; text-decoration: underline dotted; }
/* OpenAPI 接口概览卡与 SVG 白板卡共用容器样式 */
.markdown-body :deep(.openapi-card), .markdown-body :deep(.whiteboard-card) { border: 1px solid var(--border-subtle); border-radius: 10px; padding: 12px; margin: 12px 0; background: var(--bg-surface); }
.markdown-body :deep(.openapi-head) { font-size: 13px; margin-bottom: 8px; }
.markdown-body :deep(.openapi-list) { display: grid; gap: 6px; }
.markdown-body :deep(.openapi-row) { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; padding: 6px 8px; border-radius: 6px; background: var(--bg-canvas); border: 1px solid var(--border-subtle); font-size: 12.5px; }
/* HTTP 方法语义徽标色值 */
.markdown-body :deep(.openapi-method) { font-size: 10.5px; font-weight: 700; padding: 2px 6px; border-radius: 4px; background: var(--bg-elevated); color: var(--text-primary); }
.markdown-body :deep(.openapi-method.m-get) { color: #10b981; }
.markdown-body :deep(.openapi-method.m-post) { color: #3b82f6; }
.markdown-body :deep(.openapi-method.m-put), .markdown-body :deep(.openapi-method.m-patch) { color: #f59e0b; }
.markdown-body :deep(.openapi-method.m-delete) { color: #ef4444; }
.markdown-body :deep(.openapi-path) { font-family: var(--font-mono); font-size: 12px; }
.markdown-body :deep(.openapi-sum) { color: var(--text-muted); }
/* SVG 白板最大高度约束与底色 */
.markdown-body :deep(.whiteboard-card svg) { display: block; max-height: 420px; background: var(--bg-canvas); border-radius: 6px; }
/* 嵌入式脑图/流程图卡片容器 */
.markdown-body :deep(.diagram-card) { border: 1px solid var(--border-subtle); border-radius: 10px; overflow: hidden; margin: 14px 0; background: var(--bg-surface); }
.markdown-body :deep(.diagram-card-head) { display: flex; justify-content: space-between; align-items: center; padding: 6px 12px; border-bottom: 1px solid var(--border-subtle); background: var(--bg-elevated); font-size: 12px; color: var(--text-muted); }
.markdown-body :deep(.diagram-card-title) { font-weight: 600; color: var(--text-primary); }
.markdown-body :deep(.diagram-edit-btn) { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 6px; padding: 2px 10px; font-size: 12px; cursor: pointer; }
.markdown-body :deep(.diagram-edit-btn:hover) { border-color: var(--accent-primary); color: var(--accent-primary); }
.markdown-body :deep(.diagram-card-host) { padding: 8px; }
</style>
