// Photo and Telegram markers inside the rich-text editor: <figure data-photo="N"> and
// <figure data-telegram="channel/id"> blocks the author puts between the lines of the text. Only
// the marker is saved; its thumbnail and label are added here.

export interface EditorPhoto {
  preview: string
  caption: string
}

/** What a marker stands for: a photo by its number, or a Telegram post by its channel/id. */
export interface MarkerKey {
  kind: 'photo' | 'telegram'
  value: string
}

/** A place for a marker: before a block (null is the end), or at a <br> that then splits its block. */
export interface MarkerPlace {
  before: Element | null
  br?: Element
}

/** findMarker returns the block of the marker in the editor. */
export function findMarker(editor: Element, { kind, value }: MarkerKey): HTMLElement | null {
  return editor.querySelector<HTMLElement>(`figure[data-${kind}="${value}"]`)
}

/** markerKey tells what a block of the editor stands for; null for a block that is no marker. */
export function markerKey(figure: HTMLElement | null): MarkerKey | null {
  const { photo, telegram } = figure?.dataset ?? {}
  if (photo) return { kind: 'photo', value: photo }

  return telegram ? { kind: 'telegram', value: telegram } : null
}

/**
 * decorateMarkers shows every marker as its photo or post with a label. A marker at an edge of the text gets
 * an empty paragraph beyond it, because the caret cannot stand next to it otherwise.
 */
export function decorateMarkers(editor: Element, photos: EditorPhoto[]) {
  const figures = Array.from(editor.querySelectorAll<HTMLElement>('figure[data-photo],figure[data-telegram]'))
  for (const figure of figures) {
    const { telegram } = figure.dataset
    const number = Number(figure.dataset.photo)
    const photo = photos[number - 1] as EditorPhoto | undefined
    const label = document.createElement('figcaption')
    label.textContent = telegram
      ? `Telegram · t.me/${telegram}`
      : `Фото ${number}${photo ? photo.caption && ` · ${photo.caption}` : ' — немає у списку'}`
    const content: Element[] = [label]
    if (photo) {
      const image = document.createElement('img')
      image.src = photo.preview
      image.alt = ''
      image.draggable = false
      content.unshift(image)
    }

    figure.setAttribute('contenteditable', 'false')
    figure.setAttribute('draggable', 'true')
    // An unchanged marker is left alone, so its thumbnail does not blink.
    if (figure.innerHTML !== content.map((element) => element.outerHTML).join('')) figure.replaceChildren(...content)
  }

  if (editor.firstElementChild?.matches('figure')) editor.prepend(emptyParagraph())
  if (editor.lastElementChild?.matches('figure')) editor.append(emptyParagraph())
}

/** insertMarker puts the marker at the place; one already in the text moves. */
export function insertMarker(editor: Element, key: MarkerKey, place: MarkerPlace) {
  let figure = findMarker(editor, key)
  const stays = figure && !place.br && (place.before === figure || place.before === figure.nextElementSibling)
  if (!stays) {
    if (figure) takeOut(figure)
    figure ??= document.createElement('figure')
    figure.dataset[key.kind] = key.value
    editor.insertBefore(figure, place.br ? splitBlock(place.br) : place.before)
  }
  trimEdges(editor)
}

/** moveMarker swaps the marker with the block above or below it. */
export function moveMarker(editor: Element, key: MarkerKey, direction: 'up' | 'down') {
  const figure = findMarker(editor, key)
  const next = (element: Element) => (direction === 'up' ? element.previousElementSibling : element.nextElementSibling)
  let neighbour = figure && next(figure)
  while (neighbour && isEmptyBlock(neighbour)) neighbour = next(neighbour)
  if (!figure || !neighbour) return
  const previous = figure.previousElementSibling
  takeOut(figure)
  // The neighbour is gone when it was the second part of a paragraph split for this marker.
  if (!neighbour.isConnected && previous) neighbour = previous
  if (direction === 'up') neighbour.before(figure)
  else neighbour.after(figure)
  trimEdges(editor)
}

/** removeMarker takes the marker out of the text. */
export function removeMarker(editor: Element, key: MarkerKey) {
  const figure = findMarker(editor, key)
  if (figure) takeOut(figure)
  trimEdges(editor)
}

/**
 * takeOut removes a marker, and joins the paragraph that was split to let it in. So a marker
 * tried at several places leaves the text, and with it the translations, as they were.
 */
export function takeOut(figure: Element) {
  const { previousElementSibling: first, nextElementSibling: second } = figure
  figure.remove()
  if (!first?.matches('p') || !second?.matches('p[data-split]')) return
  for (let count = Number(second.getAttribute('data-split')); count > 0; count--) first.append(document.createElement('br'))
  first.append(...Array.from(second.childNodes))
  second.remove()
}

/**
 * forgetSplits makes the paragraphs split for a marker ordinary ones. It is due before the author
 * breaks a paragraph: the browser copies the attribute, and takeOut would join the wrong parts.
 */
export function forgetSplits(editor: Element) {
  editor.querySelectorAll('[data-split]').forEach((block) => block.removeAttribute('data-split'))
}

/** photosChange tells the next number of every photo after a reorder or removal; null when none moved. */
export function photosChange(previous: EditorPhoto[], next: EditorPhoto[]): ((photo: number) => number | null) | null {
  if (previous.every((photo, index) => next[index]?.preview === photo.preview)) return null

  return (photo) => next.findIndex((item) => item.preview === previous[photo - 1]?.preview) + 1 || null
}

/**
 * placeAtCaret is the place after the line with the caret, or before it when the caret stands at
 * the start of the line.
 */
export function placeAtCaret(editor: Element, range: Range): MarkerPlace {
  const { endContainer: node, endOffset: offset } = range
  if (node === editor) return { before: editor.children[offset] ?? null }
  let block = node as Node
  while (block.parentNode && block.parentNode !== editor) block = block.parentNode
  if (!(block instanceof Element)) return { before: block.nextSibling as Element | null }
  if (isEmptyBlock(block)) return { before: block }

  const textFrom = (start: (line: Range) => void) => {
    const line = document.createRange()
    start(line)
    line.setEnd(node, offset)

    return line.toString()
  }
  const breaks = lineBreaks(block)
  const passed = breaks.filter((br) => range.comparePoint(br.parentNode as Node, childIndex(br)) < 0)
  const previous = passed.at(-1)
  if (previous) {
    if (textFrom((line) => line.setStartAfter(previous)) === '') return { before: block, br: previous }
  } else if (textFrom((line) => line.setStart(block, 0)) === '') {
    return { before: block }
  }
  const following = breaks[passed.length] as Element | undefined

  return following ? { before: block, br: following } : { before: block.nextElementSibling }
}

/** selectedMarker returns the marker that alone is selected, as after a click on it. */
export function selectedMarker(editor: Element, range: Range): Element | null {
  const { startContainer, startOffset, endContainer, endOffset } = range
  const node = editor.childNodes[startOffset]
  if (startContainer !== editor || endContainer !== editor || endOffset !== startOffset + 1) return null

  return node instanceof Element && node.matches('figure') ? node : null
}

/**
 * blockBeside returns what a Backspace or Delete at the caret takes away next to a marker: the
 * empty line with the caret, or else the marker itself. Browsers would remove the marker and join
 * the two paragraphs around it. Null when the key works as usual.
 */
export function blockBeside(editor: Element, range: Range, side: 'before' | 'after'): Element | null {
  if (!range.collapsed) return null
  if (range.startContainer === editor) {
    const node = editor.childNodes[side === 'before' ? range.startOffset - 1 : range.startOffset]

    return node instanceof Element && node.matches('figure') ? node : null
  }
  let block = range.startContainer
  while (block.parentNode && block.parentNode !== editor) block = block.parentNode
  const beside = side === 'before' ? block.previousSibling : block.nextSibling
  if (!(block instanceof Element) || !(beside instanceof Element) || !beside.matches('figure')) return null

  // The empty line at an edge of the text stays: it holds the caret.
  if (isEmptyBlock(block)) return block.previousSibling && block.nextSibling ? block : beside
  const rest = document.createRange()
  rest.selectNodeContents(block)
  if (side === 'before') rest.setEnd(range.startContainer, range.startOffset)
  else rest.setStart(range.startContainer, range.startOffset)

  // One <br> at the very end of a paragraph is only the browser's placeholder.
  const breaks = rest.cloneContents().querySelectorAll('br').length

  return rest.toString() || breaks > (side === 'after' ? 1 : 0) ? null : beside
}

/** caretNextTo puts the range into the text after the block, or at the end of the text before it. */
export function caretNextTo(block: Element, range: Range) {
  const after = block.nextElementSibling
  const target = after && !after.matches('figure') ? after : block.previousElementSibling
  if (!target || target.matches('figure')) {
    range.setStartAfter(block)
    range.collapse(true)

    return
  }
  const walker = document.createTreeWalker(target, 4) // NodeFilter.SHOW_TEXT
  let node: Node = walker.nextNode() ?? target
  if (target !== after) while (walker.nextNode()) node = walker.currentNode
  range.selectNodeContents(node)
  range.collapse(target === after)
}

/** placeAtHeight is the place between two lines nearest to the pointer, with its height. */
export function placeAtHeight(editor: Element, y: number): { place: MarkerPlace; top: number } {
  const places = Array.from(editor.children).flatMap((block) => [
    { place: { before: block } as MarkerPlace, top: block.getBoundingClientRect().top },
    ...lineBreaks(block).map((br) => ({ place: { before: block, br }, top: br.getBoundingClientRect().bottom })),
  ])
  const bottom = editor.lastElementChild?.getBoundingClientRect().bottom ?? editor.getBoundingClientRect().top
  places.push({ place: { before: null }, top: bottom })

  return places.reduce((best, item) => (Math.abs(item.top - y) < Math.abs(best.top - y) ? item : best))
}

// lineBreaks are the <br>s where a paragraph can be cut: between two lines, outside inline tags.
function lineBreaks(block: Element): Element[] {
  if (!block.matches('p')) return []

  return Array.from(block.children).filter((child) => {
    if (child.tagName !== 'BR') return false
    const rest = document.createRange()
    rest.setStartAfter(child)
    rest.setEnd(block, block.childNodes.length)

    return rest.toString().trim() !== ''
  })
}

// splitBlock cuts the paragraph at the <br> and returns the second part, which remembers the
// number of <br>s dropped at the cut; the attribute stays in the editor.
function splitBlock(br: Element): Element {
  const block = br.parentElement as Element
  const rest = block.cloneNode(false) as Element
  while (br.nextSibling) rest.append(br.nextSibling)
  br.remove()
  block.after(rest)
  let dropped = 1
  for (; block.lastChild?.nodeName === 'BR'; dropped++) block.lastChild.remove()
  for (; rest.firstChild?.nodeName === 'BR'; dropped++) rest.firstChild.remove()
  rest.setAttribute('data-split', String(dropped))

  return rest
}

// trimEdges drops the empty paragraphs around the text and next to its markers.
function trimEdges(editor: Element) {
  for (const block of Array.from(editor.children)) {
    const { previousElementSibling: previous, nextElementSibling: next } = block
    const useless = !previous || !next || previous.matches('figure') || next.matches('figure')
    if (useless && isEmptyBlock(block) && editor.children.length > 1) block.remove()
  }
}

function isEmptyBlock(block: Element): boolean {
  return !block.matches('figure') && !block.textContent?.trim()
}

function emptyParagraph(): Element {
  const paragraph = document.createElement('p')
  paragraph.append(document.createElement('br'))

  return paragraph
}

function childIndex(node: Node): number {
  return Array.from(node.parentNode?.childNodes ?? []).indexOf(node as ChildNode)
}
