/**
 * RAG 检索路径与摘要展示清洗工具
 * 兼容旧版索引写入的 ltree UUID 路径段与摘要头部残留的面包屑前缀，仅用于前端展示层兜底。
 */

/** 匹配 doc.LabelFromID 生成的单个或多段 ltree UUID 标签 */
const LTREE_UUID_PATH_RE = /^n[0-9a-f]{32}(\.n[0-9a-f]{32})*$/i

/** 匹配摘要开头由旧版 ltree UUID 残留构成的面包屑尾部（含被滑动窗口截断的情况） */
const LEGACY_UUID_SNIPPET_PREFIX_RE =
  /^(?:…|\.\.\.)?[0-9a-f.]*n[0-9a-f]{32}(?:\.n[0-9a-f]{32})*(?:\s*>[^\]]*)?\]\s*/i

/** 匹配摘要开头完整包裹且包含 ltree UUID 的方括号面包屑 */
const LEGACY_BRACKET_UUID_PREFIX_RE = /^\[[^\]]*\bn[0-9a-f]{32}\b[^\]]*\]\s*/i

/** 匹配摘要开头被滑动窗口截断的方括号面包屑尾部 */
const TRUNCATED_BRACKET_PREFIX_RE = /^(?:…|\.\.\.)([^\]]{1,220})\]\s*/

/**
 * 过滤标题路径中的内部 ltree UUID 段，返回适合展示的面包屑文本
 * @param raw 后端返回的原始 heading_path
 * @returns 清洗后的面包屑路径
 */
export function formatHeadingPath(raw: string | null | undefined): string {
  if (!raw) return ''
  return raw
    .split('>')
    .map((part) => part.trim())
    .filter((part) => part.length > 0 && !LTREE_UUID_PATH_RE.test(part))
    .join(' > ')
}

/**
 * 剥离摘要开头重复的面包屑前缀（兼容完整前缀与历史滑动窗口截断的旧 UUID 尾部）
 * @param snippet 后端返回的原始摘要
 * @param headingPath 对应条目的原始 heading_path
 * @returns 清洗后的正文摘要
 */
export function formatSnippet(snippet: string | null | undefined, headingPath?: string | null): string {
  if (!snippet) return ''
  const original = snippet.trimStart()
  let out = original
  const hp = headingPath?.trim() ?? ''

  if (hp && out.startsWith(`[${hp}]`)) {
    out = out.slice(hp.length + 2).trimStart()
  } else {
    const truncated = out.match(TRUNCATED_BRACKET_PREFIX_RE)
    if (truncated && hp && hp.endsWith(truncated[1])) {
      out = out.slice(truncated[0].length)
    } else if (LEGACY_BRACKET_UUID_PREFIX_RE.test(out)) {
      out = out.replace(LEGACY_BRACKET_UUID_PREFIX_RE, '')
    } else if (LEGACY_UUID_SNIPPET_PREFIX_RE.test(out)) {
      out = out.replace(LEGACY_UUID_SNIPPET_PREFIX_RE, '')
    }
  }

  return out.trim() ? out : original
}
