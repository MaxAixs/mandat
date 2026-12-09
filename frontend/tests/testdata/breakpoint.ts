/**
 * jsdom applies no CSS, so tests stand in for a media query with class tokens:
 * `lg:hidden` hides an element on desktop, `max-lg:hidden` hides it on mobile.
 * Each helper drops the elements hidden at one breakpoint before reading text
 * or looking for an icon — what is left is what a reader sees there.
 */

export type Breakpoint = 'desktop' | 'mobile'

export const BREAKPOINTS: Breakpoint[] = ['desktop', 'mobile']

const HIDDEN_CLASS: Record<Breakpoint, string> = {
  desktop: 'lg:hidden',
  mobile: 'max-lg:hidden',
}

function dropHidden(root: Element, breakpoint: Breakpoint): void {
  const token = HIDDEN_CLASS[breakpoint]
  for (const element of Array.from(root.querySelectorAll('*'))) {
    if (element.classList.contains(token)) element.remove()
  }
}

/** Text left at one breakpoint, with the whitespace between text nodes collapsed. */
export function textAt(root: Element, breakpoint: Breakpoint): string {
  const clone = root.cloneNode(true) as Element
  dropHidden(clone, breakpoint)
  return (clone.textContent ?? '').replace(/\s+/g, ' ').trim()
}

/** First matching element left at one breakpoint. */
export function elementAt(
  root: Element,
  breakpoint: Breakpoint,
  selector: string,
): Element | null {
  const clone = root.cloneNode(true) as Element
  dropHidden(clone, breakpoint)
  return clone.querySelector(selector)
}

/**
 * Static markup with the elements hidden at one breakpoint removed. React emits
 * balanced tags, so skipping from a hidden opening tag to its closing tag is
 * enough; self-closing icon paths never open a scope.
 */
export function markupAt(html: string, breakpoint: Breakpoint): string {
  const token = HIDDEN_CLASS[breakpoint]
  const pattern = /<(\/?)([a-zA-Z][\w:-]*)([^>]*?)(\/?)>/g
  let result = ''
  let skipped = 0
  let cursor = 0

  for (const match of html.matchAll(pattern)) {
    const [markup, closing, , attributes, selfClosing] = match
    const start = match.index ?? 0
    if (skipped === 0) result += html.slice(cursor, start)
    cursor = start + markup.length

    if (closing) {
      if (skipped > 0) skipped--
      else result += markup
      continue
    }

    const classes = /\bclass="([^"]*)"/.exec(attributes)?.[1]?.split(/\s+/)
    if (skipped > 0 || classes?.includes(token)) {
      if (!selfClosing) skipped++
      continue
    }
    result += markup
  }
  if (skipped === 0) result += html.slice(cursor)
  return result
}
