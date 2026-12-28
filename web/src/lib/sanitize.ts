/**
 * HTML 安全消毒模块。
 * 基于浏览器 DOMParser 解析输入 HTML，按白名单保留安全标签与属性，
 * 移除脚本/表单等高危标签及子节点，并校验 URL 协议与内联样式以防范 XSS。
 */

/** 允许保留的安全 HTML 标签白名单（全部小写）。 */
const ALLOWED_TAGS = new Set([
  'a', 'abbr', 'aside', 'b', 'blockquote', 'br', 'code', 'del', 'details', 'div',
  'em', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'hr', 'i', 'img', 'li', 'ol', 'p',
  'pre', 's', 'span', 'strong', 'sub', 'summary', 'sup', 'table', 'tbody', 'td',
  'th', 'thead', 'tr', 'ul',
])

/** 需连同自身及其全部子节点一并丢弃的危险或交互标签集合（全部小写）。 */
const DROP_CONTENT_TAGS = new Set([
  'script', 'style', 'iframe', 'object', 'embed', 'noscript', 'template', 'form', 'input', 'button', 'textarea', 'select',
])

/** 允许保留在白名单元素上的属性名集合（全部小写）。 */
const ALLOWED_ATTRS = new Set([
  'href', 'src', 'alt', 'title', 'id', 'class', 'data-callout', 'data-lang',
  'data-title', 'data-hl', 'open', 'colspan', 'rowspan', 'start', 'align', 'style', 'aria-hidden',
])

/**
 * 校验 href/src 属性值是否为安全的链接协议（允许空串、页内锚点、站内相对路径及 http/https/mailto）。
 * @param raw 原始 URL 属性字符串
 */
function isSafeUrl(raw: string): boolean {
  // 去除首尾空白
  const value = raw.trim()
  // 空 URL 视为安全（不触发危险协议）
  if (!value) return true
  // 允许页内锚点及单斜杠开头的站内相对路径，排除 "//" 协议相对 URL
  if (value.startsWith('#') || (value.startsWith('/') && !value.startsWith('//'))) {
    return true
  }
  try {
    // 使用占位基准域名解析绝对或相对 URL，提取规范化协议
    const parsed = new URL(value, 'https://synapwiki.invalid')
    // 仅放行 http:、https: 与 mailto: 三种安全协议
    return parsed.protocol === 'http:' || parsed.protocol === 'https:' || parsed.protocol === 'mailto:'
  } catch {
    // URL 格式非法时视为不安全
    return false
  }
}

/**
 * 校验内联 style 属性值是否包含已知危险片段（url、expression、javascript:、@import）。
 * @param raw 原始 style 属性文本
 */
function isSafeStyle(raw: string): boolean {
  // 统一转为小写以防大小写绕过
  const lowered = raw.toLowerCase()
  // 拦截可发起外链请求或执行脚本的 CSS 关键词
  return !lowered.includes('url(') && !lowered.includes('expression(') && !lowered.includes('javascript:') && !lowered.includes('@import')
}

/**
 * 深度优先遍历并原地消毒指定 DOM 节点的所有子节点。
 * @param node 待处理的父 DOM 节点
 */
function sanitizeNode(node: Node) {
  // 先快照子节点列表，避免遍历期间增删节点导致索引错乱
  const children = Array.from(node.childNodes)
  for (const child of children) {
    // 移除所有 HTML 注释节点
    if (child.nodeType === Node.COMMENT_NODE) {
      node.removeChild(child)
      continue
    }
    // 跳过文本节点等非元素节点
    if (child.nodeType !== Node.ELEMENT_NODE) {
      continue
    }
    // 窄化为元素节点并规范化标签名为小写
    const el = child as Element
    const tag = el.tagName.toLowerCase()
    // 仅放行只读 GFM 任务列表复选框（强制剥离其他属性并设为 disabled）
    if (tag === 'input') {
      const inputType = (el.getAttribute('type') || '').toLowerCase()
      if (inputType !== 'checkbox') {
        node.removeChild(el)
        continue
      }
      const checked = el.hasAttribute('checked')
      for (const attr of Array.from(el.attributes)) {
        el.removeAttribute(attr.name)
      }
      el.setAttribute('type', 'checkbox')
      el.setAttribute('disabled', '')
      if (checked) {
        el.setAttribute('checked', '')
      }
      continue
    }
    // 命中危险标签集合时直接整棵移除
    if (DROP_CONTENT_TAGS.has(tag)) {
      node.removeChild(el)
      continue
    }
    // 未在白名单内的普通标签：保留其子节点提升到父级，仅剥离标签壳本身
    if (!ALLOWED_TAGS.has(tag)) {
      // 按顺序将子节点插回当前元素之前
      while (el.firstChild) {
        node.insertBefore(el.firstChild, el)
      }
      // 移除非白名单外层标签
      node.removeChild(el)
      // 递归重新消毒父节点，确保提升上来的子节点也被完整检查
      sanitizeNode(node)
      continue
    }
    // 快照并逐个校验当前元素上的属性
    for (const attr of Array.from(el.attributes)) {
      // 属性名转小写用于安全判定
      const name = attr.name.toLowerCase()
      // 移除所有事件处理器属性（on*）及白名单外属性
      if (name.startsWith('on') || !ALLOWED_ATTRS.has(name)) {
        el.removeAttribute(attr.name)
        continue
      }
      // 对 href 与 src 校验协议安全性，不合法则移除属性
      if ((name === 'href' || name === 'src') && !isSafeUrl(attr.value)) {
        el.removeAttribute(attr.name)
        continue
      }
      // 对内联 style 校验是否包含危险表达式，不合法则移除属性
      if (name === 'style' && !isSafeStyle(attr.value)) {
        el.removeAttribute(attr.name)
      }
    }
    // 为外链 a 标签强制补充 rel="noopener noreferrer"，防止新窗口反向访问 window.opener
    if (tag === 'a' && el.hasAttribute('href')) {
      // 读取当前的 href 值
      const href = el.getAttribute('href') || ''
      // 仅对 http/https 外链设置安全 rel 属性
      if (/^https?:\/\//i.test(href)) {
        el.setAttribute('rel', 'noopener noreferrer')
      }
    }
    // 递归消毒当前元素的子树
    sanitizeNode(el)
  }
}

/**
 * 将原始 HTML 字符串解析、消毒并返回安全可渲染的 HTML 字符串。
 * @param input 待消毒的原始 HTML 字符串
 */
export function sanitizeHtml(input: string): string {
  // 使用 DOMParser 在独立文档中解析 HTML，不执行其中脚本
  const doc = new DOMParser().parseFromString(input, 'text/html')
  // 对解析后的 body 子树执行原地白名单消毒
  sanitizeNode(doc.body)
  // 序列化消毒后的 HTML 内容返回
  return doc.body.innerHTML
}
