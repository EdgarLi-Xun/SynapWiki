/**
 * 公开站渐进增强入口：扫描 SSR 页面中的附件链接与附件区，按需挂载预览组件。
 * 不依赖主 SPA 的 Pinia / Router / 弹窗层。
 */
import { createApp } from 'vue'
import PublicAttachmentActions from './components/preview/PublicAttachmentActions.vue'
import { enhanceAssetLinks } from './components/preview/enhanceAssets'
import './public-preview.css'

function ensurePublicTokens() {
  const root = document.documentElement
  const dark = root.dataset.mode !== 'light'
  const set = (name: string, value: string) => {
    root.style.setProperty(name, value)
  }
  set('--bg-surface', dark ? '#161d2b' : '#ffffff')
  set('--bg-canvas', dark ? '#0f141e' : '#f8fafc')
  set('--bg-elevated', dark ? '#1e293b' : '#f1f5f9')
  set('--border-subtle', dark ? '#2a3548' : '#e2e8f0')
  set('--text-primary', dark ? '#e2e8f0' : '#0f172a')
  set('--text-muted', dark ? '#94a3b8' : '#64748b')
  set('--accent-primary', dark ? '#3b82f6' : '#2563eb')
}

function mountAttachmentList() {
  document.querySelectorAll<HTMLElement>('.pub-attachment').forEach((item) => {
    if (item.dataset.enhanced === '1') return
    item.dataset.enhanced = '1'
    const host = document.createElement('span')
    item.appendChild(host)
    createApp(PublicAttachmentActions, {
      url: item.dataset.url || '',
      filename: item.dataset.filename || 'file',
      contentType: item.dataset.contentType || '',
      sizeBytes: Number(item.dataset.sizeBytes || 0),
    }).mount(host)
  })
}

async function mountPublicDiagrams(root: HTMLElement) {
  const dark = document.documentElement.dataset.mode !== 'light'
  const mindmapBlocks = Array.from(root.querySelectorAll<HTMLElement>('pre > code.language-mindmap, pre.mindmap-pending'))
  const flowchartBlocks = Array.from(root.querySelectorAll<HTMLElement>('pre > code.language-flowchart, pre.flowchart-pending'))
  if (mindmapBlocks.length > 0) {
    const { default: MindmapCanvas } = await import('./components/diagram/MindmapCanvas.vue')
    for (const block of mindmapBlocks) {
      const target = block.tagName === 'CODE' && block.parentElement?.tagName === 'PRE' ? block.parentElement : block
      if (target.dataset.diagramEnhanced === '1') continue
      target.dataset.diagramEnhanced = '1'
      const raw = block.textContent || ''
      const host = document.createElement('div')
      host.style.margin = '14px 0'
      target.replaceWith(host)
      createApp(MindmapCanvas, { source: raw, dark, height: '380px' }).mount(host)
    }
  }
  if (flowchartBlocks.length > 0) {
    const { default: FlowchartCanvas } = await import('./components/diagram/FlowchartCanvas.vue')
    for (const block of flowchartBlocks) {
      const target = block.tagName === 'CODE' && block.parentElement?.tagName === 'PRE' ? block.parentElement : block
      if (target.dataset.diagramEnhanced === '1') continue
      target.dataset.diagramEnhanced = '1'
      const raw = block.textContent || ''
      const host = document.createElement('div')
      host.style.margin = '14px 0'
      target.replaceWith(host)
      createApp(FlowchartCanvas, { source: raw, dark, height: '420px' }).mount(host)
    }
  }
}

async function boot() {
  ensurePublicTokens()
  const article = document.querySelector('article') || document.querySelector('main')
  if (article instanceof HTMLElement) {
    await enhanceAssetLinks(article, true)
    await mountPublicDiagrams(article)
  }
  mountAttachmentList()
}

void boot()
new MutationObserver(() => ensurePublicTokens()).observe(document.documentElement, { attributes: true, attributeFilter: ['data-mode', 'lang'] })
