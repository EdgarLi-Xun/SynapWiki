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

async function boot() {
  ensurePublicTokens()
  const article = document.querySelector('article') || document.querySelector('main')
  if (article instanceof HTMLElement) await enhanceAssetLinks(article, true)
  mountAttachmentList()
}

void boot()
new MutationObserver(() => ensurePublicTokens()).observe(document.documentElement, { attributes: true, attributeFilter: ['data-mode', 'lang'] })
