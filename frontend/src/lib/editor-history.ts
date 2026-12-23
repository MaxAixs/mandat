// Undo history of the rich-text editor. The browser's own undo replays its commands on nodes it
// remembers, so any other DOM change (removing a <q>, for one) makes it corrupt the text.

const MAX_SNAPSHOTS = 200
// Typing without a longer pause or a move of the caret is undone as one step.
const TYPING_PAUSE_MS = 1000

/** A place in the editor: the top-level block and the characters before it there; a <br> is one. */
interface Position {
  block: number
  offset: number
}

interface Snapshot {
  html: string
  start: Position
  end: Position
}

export interface EditorHistory {
  /** The states up to the current one, which is last. */
  past: Snapshot[]
  /** The undone states, the nearest last. */
  future: Snapshot[]
  /** Kind and time of the last edit, to join typing into one step. */
  lastType: string
  lastTime: number
}

/** startHistory begins with the editor's current content as the only state. */
export function startHistory(editor: HTMLElement): EditorHistory {
  const start = { block: 0, offset: 0 }

  return { past: [{ html: editor.innerHTML, start, end: start }], future: [], lastType: '', lastTime: 0 }
}

/** refreshState takes over a change of the editor that is no edit, such as a new photo label. */
export function refreshState(history: EditorHistory, editor: HTMLElement) {
  history.past[history.past.length - 1].html = editor.innerHTML
}

/** mapHistory changes the HTML of every state, so that undo fits a change made around the text. */
export function mapHistory(history: EditorHistory, change: (html: string) => string) {
  for (const state of [...history.past, ...history.future]) state.html = change(state.html)
}

/** recordEdit stores the state after an edit; inputType is that of its input event, if any. */
export function recordEdit(history: EditorHistory, editor: HTMLElement, html: string, inputType = '') {
  const current = history.past[history.past.length - 1]
  if (current.html === html) return

  const now = Date.now()
  const typing = /^(?:insertText|insertCompositionText|deleteContent(?:Backward|Forward))$/.test(inputType)
  const joined = typing && inputType === history.lastType && now - history.lastTime < TYPING_PAUSE_MS
  if (joined) history.past.pop()
  history.past.push({ html, start: current.start, end: current.end })
  if (history.past.length > MAX_SNAPSHOTS) history.past.shift()
  history.future = []
  rememberSelection(history, editor)
  history.lastType = inputType
  history.lastTime = now
}

/**
 * rememberSelection keeps the selection of the current state, to return to after an undo. A moved
 * selection also ends the typing step: the next letters go elsewhere or replace text.
 */
export function rememberSelection(history: EditorHistory, editor: HTMLElement) {
  const selection = window.getSelection()
  if (!selection?.rangeCount) return
  const range = selection.getRangeAt(0)
  if (!editor.contains(range.commonAncestorContainer)) return
  const current = history.past[history.past.length - 1]
  const start = positionOf(editor, range.startContainer, range.startOffset)
  const end = range.collapsed ? start : positionOf(editor, range.endContainer, range.endOffset)
  if (!samePosition(start, current.start) || !samePosition(end, current.end)) history.lastType = ''
  current.start = start
  current.end = end
}

/** travel undoes or redoes one step in the editor; false when there is none. */
export function travel(history: EditorHistory, editor: HTMLElement, direction: 'undo' | 'redo'): boolean {
  if (direction === 'undo') {
    if (history.past.length < 2) return false
    history.future.push(history.past.pop() as Snapshot)
  } else {
    const next = history.future.pop()
    if (!next) return false
    history.past.push(next)
  }
  history.lastType = ''

  const { html, start, end } = history.past[history.past.length - 1]
  editor.innerHTML = html
  const range = document.createRange()
  placeBoundary(editor, start, (node, offset) => range.setStart(node, offset))
  placeBoundary(editor, end, (node, offset) => range.setEnd(node, offset))
  const selection = window.getSelection()
  selection?.removeAllRanges()
  selection?.addRange(range)

  return true
}

/** historyKey tells what a key press asks for; the Ukrainian layout has «я» on the Z key. */
export function historyKey(event: {
  key: string
  code: string
  ctrlKey: boolean
  metaKey: boolean
  altKey: boolean
  shiftKey: boolean
}): 'undo' | 'redo' | null {
  if (!(event.ctrlKey || event.metaKey) || event.altKey) return null
  const letter = /^[a-z]$/i.test(event.key) ? event.key.toLowerCase() : event.code.replace('Key', '').toLowerCase()
  if (letter === 'z') return event.shiftKey ? 'redo' : 'undo'

  return letter === 'y' && event.ctrlKey ? 'redo' : null
}

function samePosition(a: Position, b: Position): boolean {
  return a.block === b.block && a.offset === b.offset
}

function positionOf(editor: HTMLElement, container: Node, containerOffset: number): Position {
  if (container === editor) return { block: containerOffset, offset: 0 }
  let top = container
  while (top.parentNode && top.parentNode !== editor) top = top.parentNode
  const before = document.createRange()
  before.setStart(top, 0)
  before.setEnd(container, containerOffset)

  return {
    block: Array.from(editor.childNodes).indexOf(top as ChildNode),
    offset: before.toString().length + before.cloneContents().querySelectorAll('br').length,
  }
}

function placeBoundary(editor: HTMLElement, position: Position, set: (node: Node, offset: number) => void) {
  const top = editor.childNodes[position.block]
  if (!top) return set(editor, editor.childNodes.length)

  let rest = position.offset
  // Text and <br> nodes in document order.
  const visit = (node: Node): boolean => {
    if (node.nodeType === 3) {
      const length = node.textContent?.length ?? 0
      if (rest <= length) {
        set(node, rest)

        return true
      }
      rest -= length
    } else if (node.nodeName === 'BR') {
      if (rest === 0 && node.parentNode) {
        set(node.parentNode, Array.from(node.parentNode.childNodes).indexOf(node as ChildNode))

        return true
      }
      rest -= 1
    }

    return Array.from(node.childNodes).some(visit)
  }
  if (!visit(top)) set(top, top.childNodes.length)
}
