// A relative import keeps this module loadable by the node:test suites without the alias.
import { hasVisibleText } from './rich-text'

export type MediaSegment =
  | { type: 'text'; html: string }
  | { type: 'video' }
  | { type: 'image'; index: number }
  | { type: 'telegram'; post: string }

const MARKER = /<figure data-(photo|telegram)="([^"]+)"><\/figure>/

// splitTopLevelBlocks cuts sanitized article HTML into its p, h2 and h3 blocks, which never
// nest. Text outside a block is kept as a block of its own; blocks without text are dropped.
export function splitTopLevelBlocks(html: string): string[] {
  return html.split(/(<(p|h2|h3)>[\s\S]*?<\/\2>)/).filter((part, index) => index % 3 !== 2 && hasVisibleText(part))
}

// Line is a place for media: a line of a block with the <br>s that follow it.
interface Line {
  block: number
  tag: string
  html: string
  breaks: string
}

// placeMedia lays the article HTML out with its media: a marked image or Telegram post where the
// author put its marker, the video after the middle line, and the k unmarked images evenly, the
// i-th after line round(i * n / (k + 1)). At one gap marked media come first, then the video.
// Lines are the blocks and the parts of a <p> between <br>s: older articles have one <br> per
// paragraph. Media inside such a <p> splits it in two; media never parts a heading from its text.
export function placeMedia(html: string, media: { hasVideo: boolean; imageCount: number }): MediaSegment[] {
  const lines: Line[] = []
  const mediaAtGap = new Map<number, MediaSegment[]>()
  const addAt = (gap: number, segment: MediaSegment) => {
    mediaAtGap.set(gap, [...(mediaAtGap.get(gap) ?? []), segment])
  }

  // Splitting by the marker gives a text, the kind and the value of the next marker, a text, and so on.
  const unmarked = new Set(Array.from({ length: media.imageCount }, (_, index) => index))
  let blocks = 0
  html.split(MARKER).forEach((part, position, parts) => {
    if (position % 3 === 0) {
      const texts = splitTopLevelBlocks(part)
      lines.push(...texts.flatMap((text, index) => splitLines(text, blocks + index)))
      blocks += texts.length
    } else if (position % 3 === 1) {
      return
    } else if (parts[position - 1] === 'telegram') {
      addAt(lines.length, { type: 'telegram', post: part })
    } else if (unmarked.delete(Number(part) - 1)) {
      addAt(lines.length, { type: 'image', index: Number(part) - 1 })
    }
  })

  if (media.hasVideo) addAt(beforeHeading(lines, Math.ceil(lines.length / 2)), { type: 'video' })
  Array.from(unmarked).forEach((index, order) => {
    const gap = Math.round(((order + 1) * lines.length) / (unmarked.size + 1))
    addAt(beforeHeading(lines, Math.min(Math.max(gap, 1), lines.length)), { type: 'image', index })
  })

  const segments: MediaSegment[] = []
  let start = 0
  for (const [gap, gapMedia] of [...mediaAtGap].sort(([a], [b]) => a - b)) {
    if (gap > start) segments.push({ type: 'text', html: joinLines(lines.slice(start, gap)) })
    segments.push(...gapMedia)
    start = gap
  }
  if (start < lines.length) segments.push({ type: 'text', html: joinLines(lines.slice(start)) })

  return segments
}

// beforeHeading moves a gap right after a heading to the place before it, unless the text
// starts there.
function beforeHeading(lines: Line[], gap: number): number {
  let place = gap
  while (place > 0 && /^h[23]$/.test(lines[place - 1].tag)) place--

  return place || gap
}

function splitLines(blockHtml: string, block: number): Line[] {
  const [, tag, content] = /^<(p|h2|h3)>([\s\S]*)<\/\1>$/.exec(blockHtml) ?? ['', '', blockHtml]
  const whole = [{ block, tag, html: content, breaks: '' }]
  if (tag !== 'p') return whole

  const parts = content.split(/((?:\s*<br>)+)/)
  const lines: Line[] = []
  let line = ''
  for (let index = 0; index < parts.length; index += 2) {
    const breaks = parts[index + 1] ?? ''
    line += parts[index]
    // A <br> inside <strong> or a link, or before any text, is no place for media.
    if (breaks && !(isBalanced(line) && hasVisibleText(line))) {
      line += breaks
    } else {
      lines.push({ block, tag, html: line, breaks })
      line = ''
    }
  }

  return lines.every((item) => hasVisibleText(item.html)) ? lines : whole
}

// isBalanced reports whether every inline tag opened in the fragment is closed in it.
function isBalanced(html: string): boolean {
  return (html.match(/<(?!\/|br>)/g)?.length ?? 0) === (html.match(/<\//g)?.length ?? 0)
}

function joinLines(lines: Line[]): string {
  return lines
    .map((line, index) => {
      const open = line.tag && lines[index - 1]?.block !== line.block ? `<${line.tag}>` : ''
      const last = lines[index + 1]?.block !== line.block

      return open + line.html + (last ? line.tag && `</${line.tag}>` : line.breaks)
    })
    .join('')
}
