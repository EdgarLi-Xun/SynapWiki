/**
 * 将 Markdown / 公开页中的附件链接增强为预览卡片或行内预览按钮，并按根节点隔离卸载。
 */
import { createApp, type App } from 'vue'
import AttachmentCard from './AttachmentCard.vue'
import InlinePreview from './InlinePreview.vue'
import { assetIdFromUrl, classifyFile, metaUrlFromAssetUrl, type AssetMeta } from './fileTypes'

const metaCache = new Map<string, AssetMeta>()
const mountedByRoot = new WeakMap<HTMLElement, App[]>()

/** 卸载指定根节点上挂载的预览子应用。 */
export function unmountPreviewApps(root?: HTMLElement) {
  if (!root) return
  const apps = mountedByRoot.get(root) ?? []
  for (const app of apps) app.unmount()
  mountedByRoot.delete(root)
}

async function loadMeta(url: string, fallbackName: string): Promise<AssetMeta> {
  const cached = metaCache.get(url)
  if (cached) return cached
  try {
    const res = await fetch(metaUrlFromAssetUrl(url), { credentials: 'include' })
    if (res.ok) {
      const payload = await res.json() as { data?: AssetMeta }
      const meta = payload.data ?? { filename: fallbackName, url }
      metaCache.set(url, meta)
      return meta
    }
  } catch {
    // 元信息失败时回退到链接文本
  }
  const fallback = { filename: fallbackName, url }
  metaCache.set(url, fallback)
  return fallback
}

function isAssetHref(href: string): boolean {
  return /\/(?:api\/v1|p\/[^/]+|s\/[^/]+)\/assets\/[0-9a-fA-F-]{36}/.test(href)
}

/**
 * 扫描容器内附件链接并挂载预览 UI。
 * @param root 预览根节点
 * @param nativeEscape 公开站使用原生 Esc
 * @returns 卸载该根节点预览实例的清理函数
 */
export async function enhanceAssetLinks(root: HTMLElement, nativeEscape = false): Promise<() => void> {
  unmountPreviewApps(root)
  const apps: App[] = []
  const links = Array.from(root.querySelectorAll('a[href*="/assets/"]')) as HTMLAnchorElement[]
  for (const link of links) {
    const href = link.getAttribute('href') || ''
    if (!isAssetHref(href) || !assetIdFromUrl(href)) continue
    if (href.includes('download=1') || link.closest('.pub-attachments') || link.closest('.attach-card') || link.closest('.inline-preview')) continue
    if (link.querySelector('img')) continue
    const meta = await loadMeta(href.split('?')[0], link.textContent?.trim() || 'file')
    const kind = classifyFile(meta.filename, meta.content_type || '')
    if (kind === 'image') continue
    const parent = link.parentElement
    const standalone = parent?.tagName === 'P' && parent.childNodes.length === 1
    const host = document.createElement(standalone ? 'div' : 'span')
    if (standalone && parent) parent.replaceWith(host)
    else link.after(host)
    const app = createApp(standalone ? AttachmentCard : InlinePreview, {
      url: href.split('?')[0],
      filename: meta.filename || link.textContent || 'file',
      contentType: meta.content_type,
      sizeBytes: meta.size_bytes,
      nativeEscape,
    })
    app.mount(host)
    apps.push(app)
  }
  mountedByRoot.set(root, apps)
  return () => unmountPreviewApps(root)
}
