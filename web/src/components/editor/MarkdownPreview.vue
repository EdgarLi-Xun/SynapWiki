<script setup lang="ts">
import { nextTick, onMounted, ref, watch } from 'vue'
import { marked } from 'marked'
import mermaid from 'mermaid'
import katex from 'katex'
import { codeToHtml } from 'shiki'
import { parseCodeInfo, slugify } from '../../lib/markdown'
import { sanitizeHtml } from '../../lib/sanitize'
import { useThemeStore } from '../../stores/theme'
import 'katex/dist/katex.min.css'

const props = defineProps<{ source: string }>()
const emit = defineEmits<{ wikilink: [target: string] }>()
const theme = useThemeStore()
const articleRef = ref<HTMLElement | null>(null)
const html = ref('')
let renderSeq = 0

function escapeHtml(value: string) {
  return value.replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[char] || char))
}

function preprocessCodeGroups(source: string) {
  return source.replace(/:::\s*code-group\s*\n([\s\S]*?)\n:::/g, (_, inner: string) => {
    return `\n<div class="code-group">\n\n${inner.trim()}\n\n</div>\n`
  })
}

async function render() {
  const seq = ++renderSeq
  const mathTokens: string[] = []
  const stashMath = (rendered: string) => {
    const key = `@@SW_MATH_${mathTokens.length}@@`
    mathTokens.push(rendered)
    return key
  }

  const renderer = new marked.Renderer()
  renderer.heading = ({ text, depth }) => `<h${depth} id="${escapeHtml(slugify(text))}">${escapeHtml(text)}</h${depth}>`
  renderer.code = ({ text, lang }) => {
    const info = parseCodeInfo(lang || 'text')
    if (info.lang === 'mermaid') {
      return `<pre class="mermaid">${escapeHtml(text)}</pre>`
    }
    const hlAttr = info.highlightLines.length ? ` data-hl="${escapeHtml(info.highlightLines.join(','))}"` : ''
    const titleAttr = info.title ? ` data-title="${escapeHtml(info.title)}"` : ''
    return `<pre class="code-pending" data-lang="${escapeHtml(info.lang)}"${titleAttr}${hlAttr}><code>${escapeHtml(text)}</code></pre>`
  }

  const withGroups = preprocessCodeGroups(props.source || '')
  const prepared = withGroups
    .replace(/^>\s*\[!(NOTE|TIP|WARNING|DANGER)\]\s*$/gim, '<aside class="callout" data-callout="$1">')
    .replace(/(<aside class="callout"[^>]*>)\n((?:>.*\n?)*)/g, (_, open, body) => `${open}${body.replace(/^>\s?/gm, '')}</aside>\n`)
    .replace(/\$\$([\s\S]+?)\$\$/g, (_, expr) => stashMath(katex.renderToString(expr, { throwOnError: false, displayMode: true, trust: false })))
    .replace(/\$([^$\n]+?)\$/g, (_, expr) => stashMath(katex.renderToString(expr, { throwOnError: false, trust: false })))

  let output = sanitizeHtml(await marked.parse(prepared, { renderer }))
  if (seq !== renderSeq) return
  mathTokens.forEach((token, idx) => {
    output = output.replace(`@@SW_MATH_${idx}@@`, token)
  })
  const sameHtml = html.value === output
  html.value = output
  await nextTick()
  if (seq !== renderSeq) return
  if (sameHtml && articleRef.value) {
    articleRef.value.innerHTML = output
  }
  await enhanceCodeBlocks()
  if (seq !== renderSeq) return
  enhanceCodeGroups()
  enhanceWikiLinks()
  const mermaidNodes = articleRef.value?.querySelectorAll('.mermaid')
  if (mermaidNodes && mermaidNodes.length > 0) {
    mermaid.initialize({ startOnLoad: false, theme: theme.resolvedMode === 'light' ? 'default' : 'dark' })
    await mermaid.run({ nodes: Array.from(mermaidNodes) as HTMLElement[] }).catch(() => undefined)
  }
}

async function enhanceCodeBlocks() {
  const blocks = articleRef.value?.querySelectorAll('pre.code-pending')
  if (!blocks) return
  for (const block of blocks) {
    const lang = block.getAttribute('data-lang') || 'text'
    const title = block.getAttribute('data-title') || ''
    const hlRaw = block.getAttribute('data-hl') || ''
    const hlSet = new Set(hlRaw ? hlRaw.split(',').map((n) => Number(n)).filter((n) => n > 0) : [])
    const code = block.textContent || ''

    const wrapper = document.createElement('div')
    wrapper.className = 'code-card'
    wrapper.setAttribute('data-tab-label', title || lang)

    const head = document.createElement('div')
    head.className = 'code-card-head'
    const label = document.createElement('span')
    label.className = 'code-card-label'
    label.textContent = title ? `${title} · ${lang}` : lang
    const copyBtn = document.createElement('button')
    copyBtn.type = 'button'
    copyBtn.className = 'code-copy-btn'
    copyBtn.textContent = '复制'
    copyBtn.addEventListener('click', () => {
      void navigator.clipboard?.writeText(code).then(() => {
        copyBtn.textContent = '已复制'
        window.setTimeout(() => { copyBtn.textContent = '复制' }, 1500)
      })
    })
    head.appendChild(label)
    head.appendChild(copyBtn)

    const body = document.createElement('div')
    body.className = 'code-card-body'
    try {
      const rendered = await codeToHtml(code, {
        lang,
        themes: { light: theme.shikiLight || 'github-light', dark: theme.shikiDark || 'tokyo-night' },
        transformers: [
          {
            line(node, lineNo) {
              if (hlSet.has(lineNo)) {
                this.addClassToHast(node, 'highlighted')
              }
              if (lang === 'diff') {
                const rawLine = code.split('\n')[lineNo - 1] ?? ''
                if (rawLine.startsWith('+') && !rawLine.startsWith('+++')) this.addClassToHast(node, 'diff-add')
                if (rawLine.startsWith('-') && !rawLine.startsWith('---')) this.addClassToHast(node, 'diff-del')
              }
            },
          },
        ],
      })
      body.innerHTML = rendered
    } catch {
      const pre = document.createElement('pre')
      const codeEl = document.createElement('code')
      codeEl.textContent = code
      pre.appendChild(codeEl)
      body.appendChild(pre)
    }
    wrapper.appendChild(head)
    wrapper.appendChild(body)
    block.replaceWith(wrapper)
  }
}

function enhanceCodeGroups() {
  const groups = articleRef.value?.querySelectorAll('.code-group')
  if (!groups) return
  for (const group of groups) {
    const cards = Array.from(group.querySelectorAll(':scope > .code-card')) as HTMLElement[]
    if (cards.length < 2) continue
    const bar = document.createElement('div')
    bar.className = 'code-group-tabs'
    cards.forEach((card, index) => {
      const btn = document.createElement('button')
      btn.type = 'button'
      btn.className = index === 0 ? 'tab-btn active' : 'tab-btn'
      btn.textContent = card.getAttribute('data-tab-label') || `Tab ${index + 1}`
      card.style.display = index === 0 ? '' : 'none'
      btn.addEventListener('click', () => {
        bar.querySelectorAll('.tab-btn').forEach((el, i) => el.classList.toggle('active', i === index))
        cards.forEach((el, i) => { el.style.display = i === index ? '' : 'none' })
      })
      bar.appendChild(btn)
    })
    group.insertBefore(bar, group.firstChild)
  }
}

function enhanceWikiLinks() {
  const root = articleRef.value
  if (!root) return
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  const nodes: Text[] = []
  let current = walker.nextNode()
  while (current) {
    const parent = current.parentElement
    if (
      parent &&
      !parent.closest('pre, code, a, button, .katex, .code-card') &&
      current.nodeValue &&
      /\[\[[^\[\]\n|]+(?:\|[^\[\]\n]+)?\]\]/.test(current.nodeValue)
    ) {
      nodes.push(current as Text)
    }
    current = walker.nextNode()
  }
  const re = /\[\[([^\[\]\n|]+)(?:\|([^\[\]\n]+))?\]\]/g
  for (const textNode of nodes) {
    const raw = textNode.nodeValue || ''
    const frag = document.createDocumentFragment()
    let lastIdx = 0
    re.lastIndex = 0
    let m: RegExpExecArray | null
    while ((m = re.exec(raw)) !== null) {
      if (m.index > lastIdx) {
        frag.appendChild(document.createTextNode(raw.slice(lastIdx, m.index)))
      }
      const target = m[1].trim()
      const label = (m[2] || m[1]).trim()
      const btn = document.createElement('button')
      btn.type = 'button'
      btn.className = 'wikilink-btn'
      btn.textContent = label
      btn.title = `跳转到：${target}`
      btn.addEventListener('click', () => emit('wikilink', target))
      frag.appendChild(btn)
      lastIdx = m.index + m[0].length
    }
    if (lastIdx < raw.length) {
      frag.appendChild(document.createTextNode(raw.slice(lastIdx)))
    }
    textNode.replaceWith(frag)
  }
}

onMounted(() => {
  mermaid.initialize({ startOnLoad: false, theme: theme.resolvedMode === 'light' ? 'default' : 'dark' })
  void render()
})
watch(() => props.source, () => void render())
watch(() => theme.resolvedMode, () => void render())
watch([() => theme.shikiLight, () => theme.shikiDark], () => void render())
</script>

<template>
  <article ref="articleRef" class="markdown-body" v-html="html" />
</template>

<style scoped>
.markdown-body { line-height: 1.7; min-width: 0; overflow-wrap: break-word; }
.markdown-body :deep(pre),
.markdown-body :deep(table) { overflow-x: auto; max-width: 100%; }
.markdown-body :deep(table) { display: block; border-collapse: collapse; }
.markdown-body :deep(th), .markdown-body :deep(td) { border: 1px solid var(--border-subtle); padding: 6px 10px; }
.markdown-body :deep(.callout) { border-left: 4px solid var(--accent-primary); background: var(--bg-elevated); padding: 10px 14px; border-radius: 8px; margin: 12px 0; }
.markdown-body :deep(.callout[data-callout='WARNING']), .markdown-body :deep(.callout[data-callout='DANGER']) { border-left-color: var(--accent-warning); }
.markdown-body :deep(details) { border: 1px solid var(--border-subtle); border-radius: 8px; padding: 8px 12px; margin: 12px 0; }
.markdown-body :deep(img) { max-width: 100%; border-radius: 8px; }

.markdown-body :deep(.code-card) { border: 1px solid var(--border-subtle); border-radius: 9px; overflow: hidden; margin: 12px 0; background: var(--bg-code); }
.markdown-body :deep(.code-card-head) { display: flex; justify-content: space-between; align-items: center; padding: 6px 12px; background: color-mix(in srgb, var(--bg-elevated) 65%, var(--bg-code)); border-bottom: 1px solid var(--border-subtle); font-size: 11px; color: var(--text-muted); }
.markdown-body :deep(.code-copy-btn) { border: 1px solid var(--border-subtle); background: var(--bg-canvas); color: var(--text-primary); border-radius: 6px; padding: 2px 8px; font-size: 12px; cursor: pointer; }
.markdown-body :deep(.code-card-body pre) { margin: 0; padding: 12px 0; overflow-x: auto; font-family: var(--font-mono); font-size: 13px; }
.markdown-body :deep(.code-card-body code) { counter-reset: line; display: grid; }
.markdown-body :deep(.code-card-body .line) { padding: 0 14px 0 0; }
.markdown-body :deep(.code-card-body .line::before) { counter-increment: line; content: counter(line); display: inline-block; width: 34px; padding-right: 10px; text-align: right; color: var(--text-muted); opacity: 0.65; user-select: none; }
.markdown-body :deep(.code-card-body .line.highlighted) { background: color-mix(in srgb, var(--accent-primary) 16%, transparent); }
.markdown-body :deep(.code-card-body .line.diff-add) { background: color-mix(in srgb, var(--accent-success) 18%, transparent); }
.markdown-body :deep(.code-card-body .line.diff-del) { background: color-mix(in srgb, #ef4444 18%, transparent); }

.markdown-body :deep(.code-group) { border: 1px solid var(--border-subtle); border-radius: 10px; overflow: hidden; margin: 14px 0; }
.markdown-body :deep(.code-group .code-card) { border: 0; border-radius: 0; margin: 0; }
.markdown-body :deep(.code-group-tabs) { display: flex; gap: 2px; padding: 6px 8px 0; background: var(--bg-surface); border-bottom: 1px solid var(--border-subtle); overflow-x: auto; }
.markdown-body :deep(.code-group-tabs .tab-btn) { border: 0; border-bottom: 2px solid transparent; background: transparent; color: var(--text-muted); padding: 6px 10px; cursor: pointer; font-size: 12px; white-space: nowrap; }
.markdown-body :deep(.code-group-tabs .tab-btn.active) { color: var(--text-primary); border-bottom-color: var(--accent-primary); }
.markdown-body :deep(.wikilink-btn) { border: 0; padding: 0 3px; border-radius: 4px; background: color-mix(in srgb, var(--accent-primary) 14%, transparent); color: var(--accent-primary); font: inherit; cursor: pointer; text-decoration: underline dotted; }
</style>
