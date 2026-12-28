/**
 * 附件类型识别、大小格式化与在线预览能力判断。
 */

/** 预览器可识别的附件分类。 */
export type FileKind = 'pdf' | 'docx' | 'sheet' | 'text' | 'image' | 'legacy-office' | 'pptx' | 'other'

/** 附件元信息的最小字段集合。 */
export type AssetMeta = {
  id?: string
  filename: string
  content_type?: string
  size_bytes?: number
  url?: string
}

const TEXT_EXT = new Set(['.txt', '.md', '.json', '.yaml', '.yml', '.xml', '.log', '.csv'])
const IMAGE_EXT = new Set(['.png', '.jpg', '.jpeg', '.gif', '.webp'])
const LEGACY_EXT = new Set(['.doc', '.xls', '.ppt'])

/**
 * 从文件名提取小写扩展名。
 * @param filename 原始文件名
 */
export function fileExt(filename: string): string {
  const idx = filename.lastIndexOf('.')
  return idx >= 0 ? filename.slice(idx).toLowerCase() : ''
}

/**
 * 按 MIME 与扩展名归类附件。
 * @param filename 文件名
 * @param contentType 可选 MIME
 */
export function classifyFile(filename: string, contentType = ''): FileKind {
  const ext = fileExt(filename)
  const mime = contentType.toLowerCase()
  if (mime.startsWith('image/') || IMAGE_EXT.has(ext)) return 'image'
  if (mime.includes('pdf') || ext === '.pdf') return 'pdf'
  if (mime.includes('wordprocessingml') || ext === '.docx') return 'docx'
  if (mime.includes('spreadsheetml') || ext === '.xlsx' || ext === '.csv' || mime.includes('text/csv')) return 'sheet'
  if (mime.includes('presentationml') || ext === '.pptx') return 'pptx'
  if (LEGACY_EXT.has(ext) || mime === 'application/msword' || mime.includes('ms-excel') || mime.includes('ms-powerpoint')) return 'legacy-office'
  if (mime.startsWith('text/') || TEXT_EXT.has(ext)) return 'text'
  return 'other'
}

/**
 * 判断附件是否支持浏览器内在线预览。
 * @param filename 文件名
 * @param contentType 可选 MIME
 */
export function canPreview(filename: string, contentType = ''): boolean {
  const kind = classifyFile(filename, contentType)
  return kind === 'pdf' || kind === 'docx' || kind === 'sheet' || kind === 'text' || kind === 'image'
}

/**
 * 将字节数格式化为可读大小。
 * @param bytes 文件字节数
 */
export function formatFileSize(bytes?: number): string {
  if (!bytes || bytes < 0) return ''
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

/**
 * 从附件 URL 提取 UUID。
 * @param href 链接地址
 */
export function assetIdFromUrl(href: string): string {
  const match = href.match(/\/assets\/([0-9a-fA-F-]{36})/)
  return match?.[1] ?? ''
}

/**
 * 根据附件 URL 推导对应的 meta 接口地址。
 * @param href 附件访问地址
 */
export function metaUrlFromAssetUrl(href: string): string {
  const clean = href.split('?')[0]
  return `${clean}/meta`
}
