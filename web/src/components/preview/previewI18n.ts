/**
 * 预览组件双语词典。公开站入口不加载完整 vue-i18n，因此在此按 html.lang 取值。
 */

type Dict = Record<string, string>

const zh: Dict = {
  preview: '预览',
  fullscreen: '全屏预览',
  download: '下载',
  close: '关闭',
  expand: '展开预览',
  collapse: '收起预览',
  loading: '正在加载预览…',
  loadFailed: '预览失败，请下载原文件查看',
  prev: '上一页',
  next: '下一页',
  zoomIn: '放大',
  zoomOut: '缩小',
  fitWidth: '适应宽度',
  page: '页码',
  copy: '复制',
  copied: '已复制',
  wrap: '换行',
  unwrap: '取消换行',
  sheetLimit: '表格较大，仅预览前 {rows} 行 / {cols} 列，请下载完整文件。',
  legacyHint: '旧版二进制 Office 格式暂不支持浏览器直接预览，建议转换为 .docx / .xlsx / .pdf 或点击下载查看。',
  pptxHint: '当前环境提供幻灯片文件卡片与下载，暂不支持浏览器内分页预览。',
  unsupported: '该文件暂不支持在线预览，请下载后查看。',
}

const en: Dict = {
  preview: 'Preview',
  fullscreen: 'Fullscreen',
  download: 'Download',
  close: 'Close',
  expand: 'Expand preview',
  collapse: 'Collapse preview',
  loading: 'Loading preview…',
  loadFailed: 'Preview failed. Please download the original file.',
  prev: 'Previous',
  next: 'Next',
  zoomIn: 'Zoom in',
  zoomOut: 'Zoom out',
  fitWidth: 'Fit width',
  page: 'Page',
  copy: 'Copy',
  copied: 'Copied',
  wrap: 'Wrap',
  unwrap: 'Unwrap',
  sheetLimit: 'Sheet is large. Showing first {rows} rows / {cols} columns. Download the full file.',
  legacyHint: 'Legacy binary Office files cannot be previewed in the browser. Convert to .docx / .xlsx / .pdf or download the file.',
  pptxHint: 'PowerPoint files currently show a file card and download action. Slide preview is not available.',
  unsupported: 'This file cannot be previewed online. Please download it.',
}

/**
 * 读取当前页面语言对应的预览文案。
 * @param key 文案键
 * @param params 可选插值
 */
export function pt(key: string, params?: Record<string, string | number>): string {
  const lang = (document.documentElement.lang || 'zh-CN').toLowerCase()
  const dict = lang.startsWith('en') ? en : zh
  let text = dict[key] || zh[key] || key
  if (params) {
    for (const [name, value] of Object.entries(params)) {
      text = text.replace(`{${name}}`, String(value))
    }
  }
  return text
}
