// The article body is HTML with a small allowlist: p, h2, h3 blocks holding strong, em, q, a
// and br. A <figure data-photo="N"></figure> block marks the place of the article's photo N,
// counted from 1, and <figure data-telegram="channel/id"></figure> a Telegram post. The backend
// (internal/richtext) sanitizes every save and stays authoritative.

/** Attributes of a link that leaves the site; they mirror the backend. */
const EXTERNAL_ATTRIBUTES = ' target="_blank" rel="noopener noreferrer"'

const ENTITIES: Record<string, string> = { amp: '&', lt: '<', gt: '>', quot: '"', apos: "'", nbsp: '\u00a0' }

/** htmlToText returns the text of sanitized HTML; blocks and line breaks become spaces apart. */
export function htmlToText(html: string): string {
  return html
    .replace(/<br\s*\/?>|<\/(?:p|h2|h3)>/gi, '\n')
    .replace(/<[^>]*>/g, '')
    .replace(/&(?:#(\d+)|#x([\da-f]+)|([a-z]+));/gi, (entity, decimal?: string, hex?: string, name?: string) => {
      if (name) return ENTITIES[name.toLowerCase()] ?? entity
      const code = decimal ? Number.parseInt(decimal, 10) : Number.parseInt(hex ?? '', 16)
      return code <= 0x10ffff ? String.fromCodePoint(code) : entity
    })
    .trim()
}

/** photoMarker is the block that marks the place of an article photo. */
export function photoMarker(photo: number): string {
  return `<figure data-photo="${photo}"></figure>`
}

const TELEGRAM_POST = /^[a-z][a-z\d_]{3,31}\/[1-9]\d{0,9}$/i

/** telegramMarker is the block that marks the place of a Telegram post, named channel/id. */
export function telegramMarker(post: string): string {
  return `<figure data-telegram="${post}"></figure>`
}

/** telegramPosts lists the posts marked in the article text, in order. */
export function telegramPosts(html: string): string[] {
  return Array.from(html.matchAll(/<figure data-telegram="([^"]+)"><\/figure>/g), (match) => match[1])
}

/**
 * parseTelegramPost returns channel/id of a link to a post of a public channel; anything else is
 * null. Telegram ignores the case of channel names, so they are kept in lower case.
 */
export function parseTelegramPost(raw: string): string | null {
  const path = /^(?:https?:\/\/)?(?:www\.)?(?:t|telegram)\.me\/(?:s\/)?([^?#]*?)\/?(?:[?#].*)?$/i.exec(raw.trim())?.[1]

  return path && TELEGRAM_POST.test(path) ? path.toLowerCase() : null
}

/** markerHtml returns the clean marker of a photo or Telegram block, or '' for any other element. */
export function markerHtml(element: Element): string {
  if (element.tagName !== 'FIGURE') return ''
  const photo = element.getAttribute('data-photo') ?? ''
  const post = element.getAttribute('data-telegram') ?? ''
  if (PHOTO_NUMBER.test(photo)) return photoMarker(Number(photo))

  return TELEGRAM_POST.test(post) ? telegramMarker(post.toLowerCase()) : ''
}

/**
 * renumberPhotos gives every photo marker its next number; null drops the marker. It also takes
 * the markers as the editor shows them, with a thumbnail and a label.
 */
export function renumberPhotos(html: string, next: (photo: number) => number | null): string {
  return html.replace(
    /<figure data-photo="(\d+)"([^>]*)>([\s\S]*?)<\/figure>/g,
    (_, photo: string, attributes: string, content: string) => {
      const number = next(Number(photo))

      return number === null ? '' : `<figure data-photo="${number}"${attributes}>${content}</figure>`
    },
  )
}

/** hasVisibleText reports whether the HTML shows any text; spaces do not count. */
export function hasVisibleText(html: string): boolean {
  return htmlToText(html) !== ''
}

/**
 * normalizeLinkUrl accepts http(s), mailto and root-relative links and completes a bare domain
 * with https://; anything else is null.
 */
export function normalizeLinkUrl(raw: string): string | null {
  const link = raw.trim()
  // eslint-disable-next-line no-control-regex -- control characters can hide a javascript: scheme
  if (!link || /[\s\\\u0000-\u001f\u007f-\u009f]/.test(link) || link.startsWith('//')) return null
  if (link.startsWith('/')) return link
  if (/^mailto:/i.test(link)) return link.length > 'mailto:'.length ? link : null
  if (/^https?:\/\//i.test(link)) return hostname(link) ? link : null
  // «example.com:8080» has a port, «tel:123» has a scheme.
  if (/^[a-z][a-z\d+-]*:/i.test(link)) return null

  const completed = `https://${link}`

  return hostname(completed).includes('.') ? completed : null
}

const INLINE_TAGS: Record<string, string> = { STRONG: 'strong', B: 'strong', EM: 'em', I: 'em', Q: 'q' }
const HEADING_TAGS: Record<string, string> = { H1: 'h2', H2: 'h2', H3: 'h3', H4: 'h3', H5: 'h3', H6: 'h3' }
const BLOCK_SELECTOR =
  'p,div,h1,h2,h3,h4,h5,h6,ul,ol,li,blockquote,pre,section,article,header,footer,table,tbody,thead,tr,td,th,figure'
const PHOTO_NUMBER = /^[1-9]\d?$/
const DROPPED_SELECTOR = 'script,style,iframe,object,embed,svg,math,noscript,template'

/** sanitizeEditorHtml turns what the browser left in the editable element into allowlisted HTML. */
export function sanitizeEditorHtml(html: string): string {
  const template = document.createElement('template')
  template.innerHTML = html

  let result = ''
  let inline = ''
  const markers = new Set<string>()
  const flush = (tag: string) => {
    // A browser keeps a trailing <br> as the caret placeholder of a block.
    const content = inline.replace(/(?:\s*<br>)+\s*$/, '')
    if (hasVisibleText(content)) result += `<${tag}>${content}</${tag}>`
    inline = ''
  }
  const visit = (parent: Node, tag: string) => {
    for (const node of Array.from(parent.childNodes)) {
      if (!isElement(node) || (!node.matches(BLOCK_SELECTOR) && !node.querySelector(BLOCK_SELECTOR))) {
        inline += renderInline(node)
      } else if (markerHtml(node)) {
        const marker = markerHtml(node)
        flush(tag)
        if (!markers.has(marker)) result += marker
        markers.add(marker)
      } else if (node.matches(BLOCK_SELECTOR)) {
        flush(tag)
        const blockTag = HEADING_TAGS[node.tagName] ?? 'p'
        visit(node, blockTag)
        flush(blockTag)
      } else {
        visit(node, tag)
      }
    }
  }
  visit(template.content, 'p')
  flush('p')

  return result
}

export function escapeHtml(text: string): string {
  return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
}

function renderInline(node: Node): string {
  if (node.nodeType === 3) {
    return (node.textContent ?? '').replace(/[\u200b\ufeff]/g, '').replace(/[&<>]/g, escapeHtml)
  }
  if (!isElement(node) || node.matches(DROPPED_SELECTOR)) return ''
  if (node.tagName === 'BR') return '<br>'

  const content = Array.from(node.childNodes, renderInline).join('')
  if (node.tagName === 'A') {
    const href = normalizeLinkUrl(node.getAttribute('href') ?? '')
    if (!href || !content) return content

    return `<a href="${escapeHtml(href)}"${/^https?:/i.test(href) ? EXTERNAL_ATTRIBUTES : ''}>${content}</a>`
  }
  const tag = INLINE_TAGS[node.tagName]

  return tag && content ? `<${tag}>${content}</${tag}>` : content
}

function isElement(node: Node): node is Element {
  return node.nodeType === 1
}

function hostname(url: string): string {
  try {
    return new URL(url).hostname
  } catch {
    return ''
  }
}
