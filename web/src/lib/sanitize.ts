const ALLOWED_TAGS = new Set([
  'a', 'abbr', 'aside', 'b', 'blockquote', 'br', 'code', 'del', 'details', 'div',
  'em', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'hr', 'i', 'img', 'li', 'ol', 'p',
  'pre', 's', 'span', 'strong', 'sub', 'summary', 'sup', 'table', 'tbody', 'td',
  'th', 'thead', 'tr', 'ul',
])

const DROP_CONTENT_TAGS = new Set([
  'script', 'style', 'iframe', 'object', 'embed', 'noscript', 'template', 'form', 'input', 'button', 'textarea', 'select',
])

const ALLOWED_ATTRS = new Set([
  'href', 'src', 'alt', 'title', 'id', 'class', 'data-callout', 'data-lang',
  'open', 'colspan', 'rowspan', 'start', 'align', 'style', 'aria-hidden',
])

function isSafeUrl(raw: string): boolean {
  const value = raw.trim()
  if (!value) return true
  if (value.startsWith('#') || (value.startsWith('/') && !value.startsWith('//'))) {
    return true
  }
  try {
    const parsed = new URL(value, 'https://synapwiki.invalid')
    return parsed.protocol === 'http:' || parsed.protocol === 'https:' || parsed.protocol === 'mailto:'
  } catch {
    return false
  }
}

function isSafeStyle(raw: string): boolean {
  const lowered = raw.toLowerCase()
  return !lowered.includes('url(') && !lowered.includes('expression(') && !lowered.includes('javascript:') && !lowered.includes('@import')
}

function sanitizeNode(node: Node) {
  const children = Array.from(node.childNodes)
  for (const child of children) {
    if (child.nodeType === Node.COMMENT_NODE) {
      node.removeChild(child)
      continue
    }
    if (child.nodeType !== Node.ELEMENT_NODE) {
      continue
    }
    const el = child as Element
    const tag = el.tagName.toLowerCase()
    if (DROP_CONTENT_TAGS.has(tag)) {
      node.removeChild(el)
      continue
    }
    if (!ALLOWED_TAGS.has(tag)) {
      while (el.firstChild) {
        node.insertBefore(el.firstChild, el)
      }
      node.removeChild(el)
      sanitizeNode(node)
      continue
    }
    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase()
      if (name.startsWith('on') || !ALLOWED_ATTRS.has(name)) {
        el.removeAttribute(attr.name)
        continue
      }
      if ((name === 'href' || name === 'src') && !isSafeUrl(attr.value)) {
        el.removeAttribute(attr.name)
        continue
      }
      if (name === 'style' && !isSafeStyle(attr.value)) {
        el.removeAttribute(attr.name)
      }
    }
    if (tag === 'a' && el.hasAttribute('href')) {
      const href = el.getAttribute('href') || ''
      if (/^https?:\/\//i.test(href)) {
        el.setAttribute('rel', 'noopener noreferrer')
      }
    }
    sanitizeNode(el)
  }
}

export function sanitizeHtml(input: string): string {
  const doc = new DOMParser().parseFromString(input, 'text/html')
  sanitizeNode(doc.body)
  return doc.body.innerHTML
}
