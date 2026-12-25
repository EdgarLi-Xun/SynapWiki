import { load as loadYaml, dump as dumpYaml } from 'js-yaml'

export type Frontmatter = {
  title?: string
  tags?: string[]
  status?: string
  owner?: string
  tech_stack?: string[]
  [key: string]: unknown
}

export function splitFrontmatter(markdown: string): { frontmatter: Frontmatter; body: string; raw: string } {
  if (!markdown.startsWith('---\n')) {
    return { frontmatter: {}, body: markdown, raw: '' }
  }
  const end = markdown.indexOf('\n---', 4)
  if (end < 0) {
    return { frontmatter: {}, body: markdown, raw: '' }
  }
  const raw = markdown.slice(4, end)
  const body = markdown.slice(end + 4).replace(/^\n/, '')
  try {
    return { frontmatter: (loadYaml(raw) as Frontmatter) || {}, body, raw }
  } catch {
    return { frontmatter: {}, body: markdown, raw }
  }
}

export function joinFrontmatter(frontmatter: Frontmatter, body: string) {
  const raw = dumpYaml(frontmatter).trim()
  if (!raw || raw === '{}') {
    return body
  }
  return `---\n${raw}\n---\n\n${body}`
}

export function extractToc(markdown: string) {
  return markdown
    .split('\n')
    .map((line) => {
      const match = /^(#{1,3})\s+(.+)$/.exec(line)
      if (!match) {
        return null
      }
      const text = match[2].trim()
      return { level: match[1].length, text, id: slugify(text) }
    })
    .filter((item): item is { level: number; text: string; id: string } => item !== null)
}

export function slugify(text: string) {
  return text
    .toLowerCase()
    .replace(/[^\w\u4e00-\u9fa5]+/g, '-')
    .replace(/^-|-$/g, '')
}

export type CodeInfo = {
  lang: string
  title?: string
  highlightLines: number[]
}

export function parseHighlightLines(spec: string): number[] {
  const lines = new Set<number>()
  for (const part of spec.split(',')) {
    const trimmed = part.trim()
    if (!trimmed) continue
    const range = /^(\d+)\s*-\s*(\d+)$/.exec(trimmed)
    if (range) {
      const start = Number(range[1])
      const end = Number(range[2])
      if (start > 0 && end >= start && end - start <= 500) {
        for (let i = start; i <= end; i += 1) lines.add(i)
      }
      continue
    }
    const single = /^(\d+)$/.exec(trimmed)
    if (single) {
      const n = Number(single[1])
      if (n > 0) lines.add(n)
    }
  }
  return Array.from(lines).sort((a, b) => a - b)
}

export function parseCodeInfo(rawInfo = ''): CodeInfo {
  const info = rawInfo.trim()
  if (!info) return { lang: 'text', highlightLines: [] }
  const langMatch = /^([^\s{]+)/.exec(info)
  const lang = langMatch ? langMatch[1] : 'text'
  const titleMatch = /\btitle=(?:"([^"]+)"|'([^']+)'|([^\s}]+))/.exec(info)
  const title = titleMatch ? (titleMatch[1] || titleMatch[2] || titleMatch[3]) : undefined
  const hlMatch = /\{([0-9,\s-]+)\}/.exec(info)
  const highlightLines = hlMatch ? parseHighlightLines(hlMatch[1]) : []
  return { lang, title, highlightLines }
}
