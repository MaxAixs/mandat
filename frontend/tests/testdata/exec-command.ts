// jsdom has no document.execCommand. This fake supports only the commands the
// rich-text editor needs, really edits the DOM through the current Selection and
// fires a bubbling "input" event after each edit, like a browser does. Like
// Chrome it produces <b>/<i> and ignores «unlink» at a collapsed caret.

type Format = 'bold' | 'italic'

interface Pending {
  node: Node
  offset: number
  state: Partial<Record<Format, boolean>>
}

const FORMAT_TAGS: Record<Format, string[]> = { bold: ['B', 'STRONG'], italic: ['I', 'EM'] }
const BLOCK_TAGS = ['P', 'H1', 'H2', 'H3', 'DIV']

function ancestor(node: Node, tags: string[], editor: Element): Element | null {
  let current: Node | null = node
  while (current && current !== editor) {
    if (current.nodeType === 1 && tags.includes((current as Element).tagName)) return current as Element
    current = current.parentNode
  }
  return null
}

// selectedElement is the single element a range such as selectNode(el) covers.
function selectedElement(range: Range, tags: string[]): Element | null {
  if (range.startContainer !== range.endContainer || range.endOffset - range.startOffset !== 1) return null
  const child = range.startContainer.childNodes[range.startOffset]
  return child?.nodeType === 1 && tags.includes((child as Element).tagName) ? (child as Element) : null
}

function unwrap(element: Element): void {
  element.replaceWith(...Array.from(element.childNodes))
}

export function installExecCommand(doc: Document): void {
  let pending: Pending | null = null

  const current = () => {
    const selection = doc.defaultView?.getSelection()
    if (!selection || selection.rangeCount === 0) return null
    const range = selection.getRangeAt(0)
    const start = range.commonAncestorContainer
    const element = start.nodeType === 1 ? (start as Element) : start.parentElement
    const editor = element?.closest('[contenteditable="true"]')
    return editor ? { selection, range, editor } : null
  }
  type Context = NonNullable<ReturnType<typeof current>>

  const select = (context: Context, startNode: Node, start: number, endNode: Node, end: number) => {
    const range = doc.createRange()
    range.setStart(startNode, start)
    range.setEnd(endNode, end)
    context.selection.removeAllRanges()
    context.selection.addRange(range)
  }
  const caret = (context: Context, node: Node, offset: number) => select(context, node, offset, node, offset)
  const caretAfter = (context: Context, node: Node) => {
    if (node.nodeType === 3) return caret(context, node, node.textContent?.length ?? 0)
    const parent = node.parentNode as Node
    caret(context, parent, Array.from(parent.childNodes).indexOf(node as ChildNode) + 1)
  }

  const validPending = (range: Range) =>
    pending && range.collapsed && pending.node === range.startContainer && pending.offset === range.startOffset
      ? pending
      : null

  const formatState = (context: Context, format: Format): boolean => {
    const { range, editor } = context
    const typed = validPending(range)?.state[format]
    if (typed !== undefined) return typed
    const tags = FORMAT_TAGS[format]
    return Boolean(ancestor(range.startContainer, tags, editor) ?? selectedElement(range, tags))
  }

  const toggle = (context: Context, format: Format): boolean => {
    const { range, editor } = context
    const tags = FORMAT_TAGS[format]
    if (range.collapsed) {
      const state = { ...validPending(range)?.state, [format]: !formatState(context, format) }
      pending = { node: range.startContainer, offset: range.startOffset, state }
      return false // nothing changed in the DOM yet
    }
    const whole = selectedElement(range, tags)
    const found = whole ?? ancestor(range.commonAncestorContainer, tags, editor)
    if (found) {
      const before = doc.createRange()
      before.selectNodeContents(found)
      const after = before.cloneRange()
      if (!whole) {
        before.setEnd(range.startContainer, range.startOffset)
        after.setStart(range.endContainer, range.endOffset)
      }
      const middle = whole ? before.cloneContents() : range.cloneContents()
      const nodes = Array.from(middle.childNodes)
      const keep = (part: Range): Node[] => {
        if (whole || part.toString() === '') return []
        const wrapper = found.cloneNode(false)
        wrapper.appendChild(part.cloneContents())
        return [wrapper]
      }
      found.replaceWith(...keep(before), ...nodes, ...keep(after))
      const last = nodes[nodes.length - 1]
      select(context, nodes[0], 0, last, last.nodeType === 3 ? (last.textContent?.length ?? 0) : last.childNodes.length)
      return true
    }
    const contents = range.extractContents()
    contents.querySelectorAll(tags.join(',')).forEach(unwrap)
    const wrapper = doc.createElement(format === 'bold' ? 'b' : 'i')
    wrapper.appendChild(contents)
    range.insertNode(wrapper)
    select(context, wrapper, 0, wrapper, wrapper.childNodes.length)
    return true
  }

  const topBlock = ({ range, editor }: Context): ChildNode | null => {
    let node: Node = range.startContainer
    if (node === editor) return editor.childNodes[range.startOffset] ?? editor.lastChild
    while (node.parentNode !== editor) node = node.parentNode as Node
    return node as ChildNode
  }

  const formatBlock = (context: Context, value: string): boolean => {
    const tag = value.replace(/[<>]/g, '').toLowerCase()
    if (!['p', 'h2', 'h3'].includes(tag)) return false
    const { range, editor } = context
    const block = doc.createElement(tag)
    const node = topBlock(context)
    if (!node) {
      block.appendChild(doc.createElement('br'))
      editor.appendChild(block)
      caret(context, block, 0)
      return true
    }
    const { startContainer, startOffset, endContainer, endOffset } = range
    if (node.nodeType === 1 && BLOCK_TAGS.includes((node as Element).tagName)) {
      block.append(...Array.from(node.childNodes))
      node.replaceWith(block)
    } else {
      const isInline = (sibling: Node | null): sibling is ChildNode =>
        sibling !== null && !(sibling.nodeType === 1 && BLOCK_TAGS.includes((sibling as Element).tagName))
      let first: ChildNode = node
      while (isInline(first.previousSibling)) first = first.previousSibling
      const run: ChildNode[] = []
      for (let item: ChildNode | null = first; isInline(item); item = item.nextSibling) run.push(item)
      first.before(block)
      block.append(...run)
    }
    if (block.contains(startContainer) && block.contains(endContainer)) {
      select(context, startContainer, startOffset, endContainer, endOffset)
    } else {
      caret(context, block, block.childNodes.length)
    }
    return true
  }

  const insertText = (context: Context, text: string): boolean => {
    const { range, editor } = context
    const typed = validPending(range)?.state ?? {}
    range.deleteContents()
    const nodes: Node[] = []
    text.split('\n').forEach((line, index) => {
      if (index > 0) nodes.push(doc.createElement('br'))
      if (line) nodes.push(doc.createTextNode(line))
    })
    if (nodes.length === 0) return true
    let inserted = nodes
    for (const format of ['italic', 'bold'] as const) {
      if (typed[format] && !ancestor(range.startContainer, FORMAT_TAGS[format], editor)) {
        const wrapper = doc.createElement(format === 'bold' ? 'b' : 'i')
        wrapper.append(...inserted)
        inserted = [wrapper]
      }
    }
    const fragment = doc.createDocumentFragment()
    fragment.append(...inserted)
    range.insertNode(fragment)
    caretAfter(context, nodes[nodes.length - 1])
    pending = null
    return true
  }

  const insertHTML = (context: Context, html: string): boolean => {
    const { range, editor } = context
    const template = doc.createElement('template')
    template.innerHTML = html
    const nodes = Array.from(template.content.childNodes)
    range.deleteContents()
    if (nodes.length === 0) return true
    const block = ancestor(range.startContainer, BLOCK_TAGS, editor)
    const hasBlocks = nodes.some((node) => node.nodeType === 1 && BLOCK_TAGS.includes((node as Element).tagName))
    if (block && hasBlocks) {
      const tail = doc.createRange()
      tail.selectNodeContents(block)
      tail.setStart(range.startContainer, range.startOffset)
      const rest = block.cloneNode(false) as Element
      rest.appendChild(tail.extractContents())
      block.after(...nodes, rest)
      if (!rest.textContent) rest.remove()
      if (!block.textContent) block.remove()
    } else {
      range.insertNode(template.content)
    }
    caretAfter(context, nodes[nodes.length - 1])
    return true
  }

  const createLink = (context: Context, href: string): boolean => {
    const { range, editor } = context
    const link = doc.createElement('a')
    link.setAttribute('href', href)
    if (range.collapsed) {
      link.textContent = href
      range.insertNode(link)
      caretAfter(context, link)
      return true
    }
    const existing = ancestor(range.commonAncestorContainer, ['A'], editor) ?? selectedElement(range, ['A'])
    if (existing) {
      existing.setAttribute('href', href)
      return true
    }
    const contents = range.extractContents()
    contents.querySelectorAll('a').forEach(unwrap)
    link.appendChild(contents)
    range.insertNode(link)
    select(context, link, 0, link, link.childNodes.length)
    return true
  }

  const unlink = ({ range, editor }: Context): boolean => {
    if (range.collapsed) return false
    const around = ancestor(range.commonAncestorContainer, ['A'], editor)
    const links = around ? [around] : Array.from(editor.querySelectorAll('a')).filter((a) => range.intersectsNode(a))
    links.forEach(unwrap)
    return links.length > 0
  }

  const run = (context: Context, command: string, value: string): boolean => {
    switch (command) {
      case 'bold':
      case 'italic':
        return toggle(context, command)
      case 'formatblock':
        return formatBlock(context, value)
      case 'inserttext':
        return insertText(context, value)
      case 'inserthtml':
        return insertHTML(context, value)
      case 'createlink':
        return createLink(context, value)
      case 'unlink':
        return unlink(context)
      default:
        return false
    }
  }

  Object.assign(doc, {
    execCommand(command: string, _showUI?: boolean, value?: string): boolean {
      const name = command.toLowerCase()
      if (name === 'defaultparagraphseparator' || name === 'stylewithcss') return true
      const context = current()
      if (!context) return false
      const changed = run(context, name, value ?? '')
      if (changed) {
        const view = doc.defaultView as unknown as { Event: typeof Event }
        context.editor.dispatchEvent(new view.Event('input', { bubbles: true }))
      }
      return true
    },
    queryCommandState(command: string): boolean {
      const context = current()
      const name = command.toLowerCase()
      if (!context || (name !== 'bold' && name !== 'italic')) return false
      return formatState(context, name)
    },
    queryCommandValue(command: string): string {
      const context = current()
      if (!context || command.toLowerCase() !== 'formatblock') return ''
      return ancestor(context.range.startContainer, BLOCK_TAGS, context.editor)?.tagName.toLowerCase() ?? ''
    },
  })
}
