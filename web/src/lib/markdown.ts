/**
 * Markdown 文本解析与元数据处理工具模块。
 * 提供 YAML frontmatter 拆分与拼接、标题目录提取、锚点 slugify 以及围栏代码块信息与高亮行号解析。
 */
import { load as loadYaml, dump as dumpYaml } from 'js-yaml'

/** Markdown 文档头部 YAML frontmatter 元数据对象结构。 */
export type Frontmatter = {
  /** 可选的文档标题。 */
  title?: string
  /** 可选的标签列表。 */
  tags?: string[]
  /** 可选的文档状态标识。 */
  status?: string
  /** 可选的文档负责人或作者。 */
  owner?: string
  /** 可选的技术栈关键词列表。 */
  tech_stack?: string[]
  /** 允许保留其他自定义扩展元数据字段。 */
  [key: string]: unknown
}

/**
 * 将 Markdown 文本拆分为 YAML frontmatter 对象、正文与原始 YAML 字符串。
 * @param markdown 原始 Markdown 全文
 */
export function splitFrontmatter(markdown: string): { frontmatter: Frontmatter; body: string; raw: string } {
  // 不以 "---\n" 开头时视为不包含 frontmatter，直接返回全文作为正文
  if (!markdown.startsWith('---\n')) {
    return { frontmatter: {}, body: markdown, raw: '' }
  }
  // 从第 4 个字符之后查找闭合分隔符 "\n---"
  const end = markdown.indexOf('\n---', 4)
  // 未找到闭合分隔符时按无 frontmatter 处理
  if (end < 0) {
    return { frontmatter: {}, body: markdown, raw: '' }
  }
  // 提取起止分隔符之间的原始 YAML 内容
  const raw = markdown.slice(4, end)
  // 提取闭合分隔符之后的正文，并移除紧随其后的单个换行符
  const body = markdown.slice(end + 4).replace(/^\n/, '')
  try {
    // 尝试将原始 YAML 解析为 Frontmatter 对象；解析结果为空值时回退为空对象
    return { frontmatter: (loadYaml(raw) as Frontmatter) || {}, body, raw }
  } catch {
    // YAML 语法非法时保留原始全文作为 body 并返回空元数据对象
    return { frontmatter: {}, body: markdown, raw }
  }
}

/**
 * 将 frontmatter 对象与正文重新拼接为完整的 Markdown 文本。
 * @param frontmatter 文档元数据对象
 * @param body Markdown 正文
 */
export function joinFrontmatter(frontmatter: Frontmatter, body: string) {
  // 序列化元数据并去除首尾空白
  const raw = dumpYaml(frontmatter).trim()
  // 元数据为空或为空对象字符串时直接返回正文，避免生成空头部
  if (!raw || raw === '{}') {
    return body
  }
  // 使用标准 YAML 分隔符包裹并空一行拼接正文
  return `---\n${raw}\n---\n\n${body}`
}

/**
 * 从 Markdown 正文中提取一至三级标题生成目录项列表。
 * @param markdown Markdown 正文
 */
export function extractToc(markdown: string) {
  return markdown
    // 按换行符拆分为逐行数组
    .split('\n')
    .map((line) => {
      // 匹配行首 1~3 个 # 号加空白后的标题文本
      const match = /^(#{1,3})\s+(.+)$/.exec(line)
      // 非目标标题行返回 null 以便后续过滤
      if (!match) {
        return null
      }
      // 去除标题文本首尾空白
      const text = match[2].trim()
      // 返回标题层级、文本以及对应的锚点 id
      return { level: match[1].length, text, id: slugify(text) }
    })
    // 过滤掉非标题行，并收敛为非空类型
    .filter((item): item is { level: number; text: string; id: string } => item !== null)
}

/**
 * 将标题文本转换为适合用作 HTML 锚点 ID 的 slug 字符串（保留字母、数字、下划线与中文字符）。
 * @param text 原始标题文本
 */
export function slugify(text: string) {
  return text
    // 统一转为小写
    .toLowerCase()
    // 将连续的非单词/非中文字符替换为单个连字符
    .replace(/[^\w\u4e00-\u9fa5]+/g, '-')
    // 去除首尾多余的连字符
    .replace(/^-|-$/g, '')
}

/** 解析后的围栏代码块 info string 结构。 */
export type CodeInfo = {
  /** 代码语言标识（缺省时为 "text"）。 */
  lang: string
  /** 可选的代码块标题。 */
  title?: string
  /** 需要高亮显示的 1-based 行号数组（升序去重）。 */
  highlightLines: number[]
}

/**
 * 解析代码块高亮行号规格字符串（如 "1,3-5,8"），返回升序去重后的正整数行号列表。
 * 单个区间跨度上限为 500 行，避免异常输入占用过多内存。
 * @param spec 逗号分隔的行号或行号区间字符串
 */
export function parseHighlightLines(spec: string): number[] {
  // 使用 Set 自动去重解析出的行号
  const lines = new Set<number>()
  // 按逗号拆分各个行号片段
  for (const part of spec.split(',')) {
    // 去除片段两端空白
    const trimmed = part.trim()
    // 跳过空片段
    if (!trimmed) continue
    // 尝试匹配 "起始-结束" 区间格式
    const range = /^(\d+)\s*-\s*(\d+)$/.exec(trimmed)
    if (range) {
      // 解析区间起止数值
      const start = Number(range[1])
      const end = Number(range[2])
      // 仅接受正整数、结束不小于起始且跨度不超过 500 行的合法区间
      if (start > 0 && end >= start && end - start <= 500) {
        // 将区间内每一行号加入集合
        for (let i = start; i <= end; i += 1) lines.add(i)
      }
      // 区间分支处理完毕，进入下一片段
      continue
    }
    // 尝试匹配单个行号格式
    const single = /^(\d+)$/.exec(trimmed)
    if (single) {
      // 解析单行数值
      const n = Number(single[1])
      // 仅保留大于 0 的有效行号
      if (n > 0) lines.add(n)
    }
  }
  // 将集合转为数组并按数字升序排列返回
  return Array.from(lines).sort((a, b) => a - b)
}

/**
 * 解析 Markdown 围栏代码块的原始 info 字符串，提取语言名、可选标题与高亮行列表。
 * @param rawInfo 代码块围栏首行 ``` 后的信息字符串，默认为空字符串
 */
export function parseCodeInfo(rawInfo = ''): CodeInfo {
  // 去除首尾空白
  const info = rawInfo.trim()
  // 空信息串时返回默认纯文本语言与空高亮列表
  if (!info) return { lang: 'text', highlightLines: [] }
  // 匹配开头的语言标识（遇到空白或左花括号即终止）
  const langMatch = /^([^\s{]+)/.exec(info)
  // 未匹配到时回退为 "text"
  const lang = langMatch ? langMatch[1] : 'text'
  // 匹配 title="..." / title='...' / title=... 三种标题写法
  const titleMatch = /\btitle=(?:"([^"]+)"|'([^']+)'|([^\s}]+))/.exec(info)
  // 提取任一命中分组作为标题，否则为 undefined
  const title = titleMatch ? (titleMatch[1] || titleMatch[2] || titleMatch[3]) : undefined
  // 匹配花括号包裹的高亮行号规格，如 {1,3-5}
  const hlMatch = /\{([0-9,\s-]+)\}/.exec(info)
  // 命中时调用 parseHighlightLines 展开行号数组，否则为空数组
  const highlightLines = hlMatch ? parseHighlightLines(hlMatch[1]) : []
  // 返回结构化代码块信息
  return { lang, title, highlightLines }
}
