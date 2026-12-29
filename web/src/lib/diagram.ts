/**
 * 脑图（Mindmap）与流程图（Flowchart）共享数据模型、解析/序列化、自动排布与导出工具模块。
 */

/** 脑图树节点结构。 */
export type MindmapTreeNode = {
  id: string
  text: string
  children: MindmapTreeNode[]
}

/** 流程图节点语义类型。 */
export type FlowNodeKind = 'start' | 'process' | 'decision' | 'data' | 'note'

/** 流程图节点持久化结构（兼容 @vue-flow/core）。 */
export type FlowchartNode = {
  id: string
  type?: string
  position: { x: number; y: number }
  data: {
    label: string
    kind: FlowNodeKind
  }
}

/** 流程图连线持久化结构（兼容 @vue-flow/core）。 */
export type FlowchartEdge = {
  id: string
  source: string
  target: string
  sourceHandle?: string | null
  targetHandle?: string | null
  label?: string
  animated?: boolean
}

/** 流程图文档/代码块 JSON 根结构。 */
export type FlowchartData = {
  version: 1
  nodes: FlowchartNode[]
  edges: FlowchartEdge[]
}

/** 新建脑图时的默认 Markdown 模板。 */
export const DEFAULT_MINDMAP_MD = `# 中心主题

- 核心模块
  - 需求拆解
  - 架构设计
- 实施计划
  - 阶段一：基础能力
  - 阶段二：联调验证
- 风险与复盘
`

/** 新建流程图时的默认数据对象。 */
export function createDefaultFlowchartData(): FlowchartData {
  return {
    version: 1,
    nodes: [
      { id: 'n1', type: 'flow', position: { x: 240, y: 30 }, data: { label: '开始', kind: 'start' } },
      { id: 'n2', type: 'flow', position: { x: 220, y: 140 }, data: { label: '处理请求', kind: 'process' } },
      { id: 'n3', type: 'flow', position: { x: 225, y: 260 }, data: { label: '校验通过？', kind: 'decision' } },
      { id: 'n4', type: 'flow', position: { x: 80, y: 390 }, data: { label: '写入数据', kind: 'data' } },
      { id: 'n5', type: 'flow', position: { x: 370, y: 390 }, data: { label: '返回错误', kind: 'note' } },
      { id: 'n6', type: 'flow', position: { x: 240, y: 500 }, data: { label: '结束', kind: 'start' } },
    ],
    edges: [
      { id: 'e1', source: 'n1', target: 'n2', label: '' },
      { id: 'e2', source: 'n2', target: 'n3', label: '' },
      { id: 'e3', source: 'n3', target: 'n4', label: '是' },
      { id: 'e4', source: 'n3', target: 'n5', label: '否' },
      { id: 'e5', source: 'n4', target: 'n6', label: '' },
      { id: 'e6', source: 'n5', target: 'n6', label: '' },
    ],
  }
}

/** 新建流程图时的默认 JSON 字符串模板。 */
export const DEFAULT_FLOWCHART_JSON = JSON.stringify(createDefaultFlowchartData(), null, 2)

/**
 * 将 Markdown 标题/缩进列表解析为可编辑的脑图树。
 * 保证始终返回一个合法根节点，空内容时自动创建默认根节点。
 */
export function parseMindmapMarkdown(raw: string): MindmapTreeNode {
  const lines = (raw || '').replace(/\r\n/g, '\n').split('\n')
  let seq = 1
  const nextId = () => `m_${seq++}`

  type StackEntry = { depth: number; node: MindmapTreeNode }
  let root: MindmapTreeNode | null = null
  const stack: StackEntry[] = []

  for (const line of lines) {
    const trimmed = line.trim()
    if (!trimmed) continue

    const headingMatch = /^(#{1,6})\s+(.+)$/.exec(trimmed)
    if (headingMatch) {
      const level = headingMatch[1].length
      const text = headingMatch[2].trim()
      const node: MindmapTreeNode = { id: nextId(), text, children: [] }
      if (!root) {
        root = node
        stack.length = 0
        stack.push({ depth: level - 1, node })
        continue
      }
      const depth = Math.max(1, level - 1)
      while (stack.length > 1 && stack[stack.length - 1].depth >= depth) {
        stack.pop()
      }
      stack[stack.length - 1].node.children.push(node)
      stack.push({ depth, node })
      continue
    }

    const listMatch = /^(\s*)(?:[-*+]|\d+\.)\s+(.+)$/.exec(line)
    if (listMatch) {
      const indent = listMatch[1].replace(/\t/g, '  ').length
      const text = listMatch[2].trim()
      const node: MindmapTreeNode = { id: nextId(), text, children: [] }
      if (!root) {
        root = { id: nextId(), text: '中心主题', children: [] }
        stack.length = 0
        stack.push({ depth: 0, node: root })
      }
      // 列表层级从 10 起算，避免与标题深度冲突，并基于 2 空格缩进递增
      const depth = 10 + Math.floor(indent / 2)
      while (stack.length > 1 && stack[stack.length - 1].depth >= depth) {
        stack.pop()
      }
      stack[stack.length - 1].node.children.push(node)
      stack.push({ depth, node })
      continue
    }

    // 兜底普通文本行：尚无根节点时作为根节点，否则追加为根节点子节点
    const node: MindmapTreeNode = { id: nextId(), text: trimmed, children: [] }
    if (!root) {
      root = node
      stack.length = 0
      stack.push({ depth: 0, node })
    } else {
      stack[stack.length - 1].node.children.push(node)
    }
  }

  return root || { id: nextId(), text: '中心主题', children: [] }
}

/** 将脑图树序列化为整洁的标准 Markdown（一级标题 + 缩进无序列表）。 */
export function serializeMindmapTree(root: MindmapTreeNode): string {
  const lines: string[] = [`# ${root.text || '中心主题'}`]
  if (root.children.length > 0) {
    lines.push('')
  }
  const walk = (nodes: MindmapTreeNode[], depth: number) => {
    const pad = '  '.repeat(depth)
    for (const item of nodes) {
      lines.push(`${pad}- ${item.text || '未命名节点'}`)
      if (item.children.length > 0) {
        walk(item.children, depth + 1)
      }
    }
  }
  walk(root.children, 0)
  return `${lines.join('\n')}\n`
}

/** 深拷贝脑图树以执行不可变更新。 */
function cloneMindmap(node: MindmapTreeNode): MindmapTreeNode {
  return {
    id: node.id,
    text: node.text,
    children: node.children.map(cloneMindmap),
  }
}

/** 查找指定节点。 */
export function findMindmapNode(root: MindmapTreeNode, id: string): MindmapTreeNode | null {
  if (root.id === id) return root
  for (const child of root.children) {
    const found = findMindmapNode(child, id)
    if (found) return found
  }
  return null
}

/** 更新脑图节点文本。 */
export function updateMindmapNodeText(root: MindmapTreeNode, id: string, text: string): MindmapTreeNode {
  const next = cloneMindmap(root)
  const target = findMindmapNode(next, id)
  if (target) {
    target.text = text.trim() || target.text
  }
  return next
}

/** 为指定节点添加子节点，返回新树与新增节点 ID。 */
export function addMindmapChild(root: MindmapTreeNode, parentId: string, text = '新节点'): { tree: MindmapTreeNode; createdId: string } {
  const next = cloneMindmap(root)
  const target = findMindmapNode(next, parentId) || next
  const createdId = `m_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`
  target.children.push({ id: createdId, text, children: [] })
  return { tree: next, createdId }
}

/** 为指定节点添加同级节点（根节点则改为添加子节点）。 */
export function addMindmapSibling(root: MindmapTreeNode, targetId: string, text = '新节点'): { tree: MindmapTreeNode; createdId: string } {
  if (root.id === targetId) {
    return addMindmapChild(root, root.id, text)
  }
  const next = cloneMindmap(root)
  const createdId = `m_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`
  const insert = (parent: MindmapTreeNode): boolean => {
    const idx = parent.children.findIndex((c) => c.id === targetId)
    if (idx >= 0) {
      parent.children.splice(idx + 1, 0, { id: createdId, text, children: [] })
      return true
    }
    return parent.children.some(insert)
  }
  if (!insert(next)) {
    next.children.push({ id: createdId, text, children: [] })
  }
  return { tree: next, createdId }
}

/** 删除指定非根节点，并返回删除后应选中的回退节点 ID。 */
export function deleteMindmapNode(root: MindmapTreeNode, targetId: string): { tree: MindmapTreeNode; nextSelectedId: string } {
  if (root.id === targetId) {
    return { tree: root, nextSelectedId: root.id }
  }
  const next = cloneMindmap(root)
  let fallbackId = next.id
  const remove = (parent: MindmapTreeNode): boolean => {
    const idx = parent.children.findIndex((c) => c.id === targetId)
    if (idx >= 0) {
      parent.children.splice(idx, 1)
      fallbackId = parent.children[idx - 1]?.id || parent.children[idx]?.id || parent.id
      return true
    }
    return parent.children.some(remove)
  }
  remove(next)
  return { tree: next, nextSelectedId: fallbackId }
}

/** 解析并规范化流程图 JSON 字符串。 */
export function parseFlowchartJson(raw: string): { ok: true; data: FlowchartData } | { ok: false; error: string } {
  const trimmed = (raw || '').trim()
  if (!trimmed) {
    return { ok: true, data: { version: 1, nodes: [], edges: [] } }
  }
  try {
    const parsed = JSON.parse(trimmed) as {
      version?: number
      nodes?: Array<Record<string, unknown>>
      edges?: Array<Record<string, unknown>>
    }
    if (!parsed || typeof parsed !== 'object' || !Array.isArray(parsed.nodes)) {
      return { ok: false, error: 'Missing nodes array' }
    }
    const validKinds = new Set<FlowNodeKind>(['start', 'process', 'decision', 'data', 'note'])
    const nodes: FlowchartNode[] = parsed.nodes.map((item, idx) => {
      const id = typeof item.id === 'string' && item.id.trim() ? item.id.trim() : `n${idx + 1}`
      const pos = item.position as { x?: unknown; y?: unknown } | undefined
      const x = typeof pos?.x === 'number' && Number.isFinite(pos.x) ? pos.x : (idx % 3) * 220 + 60
      const y = typeof pos?.y === 'number' && Number.isFinite(pos.y) ? pos.y : Math.floor(idx / 3) * 120 + 40
      const dataObj = (item.data && typeof item.data === 'object' ? item.data : {}) as Record<string, unknown>
      const rawKind = typeof dataObj.kind === 'string' ? dataObj.kind : typeof item.type === 'string' ? item.type : 'process'
      const kind: FlowNodeKind = validKinds.has(rawKind as FlowNodeKind) ? (rawKind as FlowNodeKind) : 'process'
      const label =
        typeof dataObj.label === 'string'
          ? dataObj.label
          : typeof item.label === 'string'
            ? item.label
            : id
      return {
        id,
        type: 'flow',
        position: { x: Math.round(x), y: Math.round(y) },
        data: { label, kind },
      }
    })
    const nodeIds = new Set(nodes.map((n) => n.id))
    const edges: FlowchartEdge[] = Array.isArray(parsed.edges)
      ? parsed.edges
          .filter((e) => typeof e.source === 'string' && typeof e.target === 'string' && nodeIds.has(e.source) && nodeIds.has(e.target))
          .map((e, idx) => ({
            id: typeof e.id === 'string' && e.id.trim() ? e.id.trim() : `e${idx + 1}`,
            source: String(e.source),
            target: String(e.target),
            sourceHandle: typeof e.sourceHandle === 'string' ? e.sourceHandle : undefined,
            targetHandle: typeof e.targetHandle === 'string' ? e.targetHandle : undefined,
            label: typeof e.label === 'string' ? e.label : '',
            animated: Boolean(e.animated),
          }))
      : []
    return { ok: true, data: { version: 1, nodes, edges } }
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : 'Invalid JSON' }
  }
}

/** 序列化流程图数据为格式化 JSON 字符串。 */
export function serializeFlowchartJson(data: FlowchartData): string {
  return JSON.stringify(
    {
      version: 1,
      nodes: data.nodes.map((n) => ({
        id: n.id,
        type: 'flow',
        position: { x: Math.round(n.position.x), y: Math.round(n.position.y) },
        data: { label: n.data.label, kind: n.data.kind },
      })),
      edges: data.edges.map((e) => ({
        id: e.id,
        source: e.source,
        target: e.target,
        ...(e.sourceHandle ? { sourceHandle: e.sourceHandle } : {}),
        ...(e.targetHandle ? { targetHandle: e.targetHandle } : {}),
        ...(e.label ? { label: e.label } : {}),
        ...(e.animated ? { animated: true } : {}),
      })),
    },
    null,
    2,
  )
}

/** 对流程图执行轻量拓扑分层自动排布（自上而下）。 */
export function autoLayoutFlowchart(data: FlowchartData): FlowchartData {
  if (data.nodes.length === 0) return data
  const indegree = new Map<string, number>()
  const outgoing = new Map<string, string[]>()
  for (const n of data.nodes) {
    indegree.set(n.id, 0)
    outgoing.set(n.id, [])
  }
  for (const e of data.edges) {
    if (!indegree.has(e.source) || !indegree.has(e.target) || e.source === e.target) continue
    outgoing.get(e.source)!.push(e.target)
    indegree.set(e.target, (indegree.get(e.target) || 0) + 1)
  }

  const level = new Map<string, number>()
  const queue: string[] = []
  for (const n of data.nodes) {
    if ((indegree.get(n.id) || 0) === 0) {
      level.set(n.id, 0)
      queue.push(n.id)
    }
  }
  if (queue.length === 0) {
    level.set(data.nodes[0].id, 0)
    queue.push(data.nodes[0].id)
  }

  const visited = new Set<string>(queue)
  while (queue.length > 0) {
    const cur = queue.shift()!
    const curLv = level.get(cur) || 0
    for (const nxt of outgoing.get(cur) || []) {
      const nextLv = Math.max(level.get(nxt) ?? 0, curLv + 1)
      level.set(nxt, nextLv)
      if (!visited.has(nxt)) {
        visited.add(nxt)
        queue.push(nxt)
      }
    }
  }

  let maxLv = 0
  for (const lv of level.values()) maxLv = Math.max(maxLv, lv)
  for (const n of data.nodes) {
    if (!level.has(n.id)) {
      maxLv += 1
      level.set(n.id, maxLv)
    }
  }

  const buckets = new Map<number, FlowchartNode[]>()
  for (const n of data.nodes) {
    const lv = level.get(n.id) || 0
    if (!buckets.has(lv)) buckets.set(lv, [])
    buckets.get(lv)!.push(n)
  }

  const colGap = 230
  const rowGap = 130
  const maxWidth = Math.max(...Array.from(buckets.values()).map((b) => b.length)) * colGap
  const positions = new Map<string, { x: number; y: number }>()
  for (const [lv, list] of buckets.entries()) {
    const rowWidth = (list.length - 1) * colGap
    const startX = Math.max(40, Math.round((maxWidth - rowWidth) / 2))
    list.forEach((node, idx) => {
      positions.set(node.id, { x: startX + idx * colGap, y: 40 + lv * rowGap })
    })
  }

  return {
    version: 1,
    nodes: data.nodes.map((n) => ({ ...n, position: positions.get(n.id) || n.position })),
    edges: data.edges,
  }
}

function escapeXml(value: string): string {
  return value.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c] || c))
}

/** 将流程图数据导出为独立可查看的矢量 SVG 字符串。 */
export function buildFlowchartSvg(data: FlowchartData, dark: boolean): string {
  const nodeW = 160
  const nodeH = 56
  const pad = 48
  const bg = dark ? '#0f141e' : '#ffffff'
  const surface = dark ? '#182235' : '#f8fafc'
  const stroke = dark ? '#3b82f6' : '#2563eb'
  const text = dark ? '#e2e8f0' : '#0f172a'
  const edgeColor = dark ? '#64748b' : '#475569'

  if (data.nodes.length === 0) {
    return `<svg xmlns="http://www.w3.org/2000/svg" width="480" height="180" viewBox="0 0 480 180"><rect width="480" height="180" fill="${bg}"/><text x="240" y="95" text-anchor="middle" fill="${text}" font-family="sans-serif" font-size="14">Empty Flowchart</text></svg>`
  }

  let minX = Infinity
  let minY = Infinity
  let maxX = -Infinity
  let maxY = -Infinity
  const map = new Map<string, FlowchartNode>()
  for (const n of data.nodes) {
    map.set(n.id, n)
    minX = Math.min(minX, n.position.x)
    minY = Math.min(minY, n.position.y)
    maxX = Math.max(maxX, n.position.x + nodeW)
    maxY = Math.max(maxY, n.position.y + nodeH)
  }

  const width = Math.max(320, Math.round(maxX - minX + pad * 2))
  const height = Math.max(200, Math.round(maxY - minY + pad * 2))
  const ox = pad - minX
  const oy = pad - minY

  const edgeParts: string[] = []
  for (const e of data.edges) {
    const s = map.get(e.source)
    const t = map.get(e.target)
    if (!s || !t) continue
    const x1 = s.position.x + ox + nodeW / 2
    const y1 = s.position.y + oy + nodeH
    const x2 = t.position.x + ox + nodeW / 2
    const y2 = t.position.y + oy
    const midY = (y1 + y2) / 2
    edgeParts.push(
      `<path d="M ${x1} ${y1} C ${x1} ${midY}, ${x2} ${midY}, ${x2} ${y2}" fill="none" stroke="${edgeColor}" stroke-width="1.8" marker-end="url(#arrow)" />`,
    )
    if (e.label) {
      const lx = (x1 + x2) / 2
      const ly = midY - 6
      edgeParts.push(
        `<text x="${lx}" y="${ly}" text-anchor="middle" fill="${text}" font-family="sans-serif" font-size="11">${escapeXml(e.label)}</text>`,
      )
    }
  }

  const nodeParts: string[] = []
  for (const n of data.nodes) {
    const x = n.position.x + ox
    const y = n.position.y + oy
    const cx = x + nodeW / 2
    const cy = y + nodeH / 2
    if (n.data.kind === 'decision') {
      const pts = `${cx},${y} ${x + nodeW},${cy} ${cx},${y + nodeH} ${x},${cy}`
      nodeParts.push(`<polygon points="${pts}" fill="${surface}" stroke="#f59e0b" stroke-width="1.8" />`)
    } else if (n.data.kind === 'start') {
      nodeParts.push(`<rect x="${x}" y="${y}" width="${nodeW}" height="${nodeH}" rx="28" fill="${surface}" stroke="#10b981" stroke-width="1.8" />`)
    } else if (n.data.kind === 'data') {
      const pts = `${x + 14},${y} ${x + nodeW},${y} ${x + nodeW - 14},${y + nodeH} ${x},${y + nodeH}`
      nodeParts.push(`<polygon points="${pts}" fill="${surface}" stroke="#8b5cf6" stroke-width="1.8" />`)
    } else if (n.data.kind === 'note') {
      nodeParts.push(`<rect x="${x}" y="${y}" width="${nodeW}" height="${nodeH}" rx="6" fill="${surface}" stroke="${edgeColor}" stroke-dasharray="5 3" stroke-width="1.5" />`)
    } else {
      nodeParts.push(`<rect x="${x}" y="${y}" width="${nodeW}" height="${nodeH}" rx="10" fill="${surface}" stroke="${stroke}" stroke-width="1.8" />`)
    }
    nodeParts.push(
      `<text x="${cx}" y="${cy + 5}" text-anchor="middle" fill="${text}" font-family="sans-serif" font-size="13">${escapeXml(n.data.label)}</text>`,
    )
  }

  return [
    `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}">`,
    `<defs><marker id="arrow" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse"><path d="M 0 1 L 10 5 L 0 9 z" fill="${edgeColor}"/></marker></defs>`,
    `<rect width="${width}" height="${height}" fill="${bg}" />`,
    ...edgeParts,
    ...nodeParts,
    '</svg>',
  ].join('')
}

/** 触发浏览器下载 SVG 文件。 */
export function downloadSvgFile(svgMarkup: string, filename: string) {
  const blob = new Blob([svgMarkup], { type: 'image/svg+xml;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename.endsWith('.svg') ? filename : `${filename}.svg`
  a.click()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}

/** 将 SVG 字符串转为高分 PNG 并触发浏览器下载。 */
export async function downloadSvgAsPng(svgMarkup: string, filename: string, bgColor = '#ffffff') {
  const blob = new Blob([svgMarkup], { type: 'image/svg+xml;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  try {
    const img = new Image()
    await new Promise<void>((resolve, reject) => {
      img.onload = () => resolve()
      img.onerror = () => reject(new Error('Failed to render SVG'))
      img.src = url
    })
    const scale = 2
    const w = Math.max(320, img.naturalWidth || 800)
    const h = Math.max(200, img.naturalHeight || 500)
    const canvas = document.createElement('canvas')
    canvas.width = w * scale
    canvas.height = h * scale
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    ctx.fillStyle = bgColor
    ctx.fillRect(0, 0, canvas.width, canvas.height)
    ctx.scale(scale, scale)
    ctx.drawImage(img, 0, 0, w, h)
    const pngUrl = canvas.toDataURL('image/png')
    const a = document.createElement('a')
    a.href = pngUrl
    a.download = filename.endsWith('.png') ? filename : `${filename}.png`
    a.click()
  } finally {
    URL.revokeObjectURL(url)
  }
}

/**
 * 替换 Markdown 正文中第 targetIndex 个指定语言（mindmap / flowchart）的围栏代码块内容。
 */
export function replaceFencedDiagramBlock(
  markdown: string,
  lang: 'mindmap' | 'flowchart',
  targetIndex: number,
  nextContent: string,
): string {
  const re = new RegExp(`(\`\`\`${lang}[^\\n]*\\n)([\\s\\S]*?)(\\n\`\`\`)`, 'g')
  let count = 0
  return markdown.replace(re, (full, open: string, _body: string, close: string) => {
    if (count++ !== targetIndex) return full
    return `${open}${nextContent.replace(/\n+$/, '')}${close}`
  })
}
