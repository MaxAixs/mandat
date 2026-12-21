import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'

import { act } from 'react'
import type { Root } from 'react-dom/client'

// The hook does not exist in the RED state. The path stays a plain string so
// the suite compiles and fails behaviorally instead of failing with TS2307.
const HOOK_SPECIFIER = '../src/hooks/use-document-meta'

type UseDocumentMeta = (title?: string, description?: string, tabTitle?: string) => void

interface DomWindow {
  document: Document
  navigator: Navigator
  HTMLElement: typeof HTMLElement
  Node: typeof Node
  Event: typeof Event
  window: unknown
}

const DOM_GLOBALS = ['window', 'document', 'navigator', 'HTMLElement', 'Node', 'Event'] as const
const globals = globalThis as unknown as Record<string, unknown>
type SavedGlobals = Array<[string, PropertyDescriptor | undefined]>

async function createDom(): Promise<DomWindow> {
  const jsdomSpecifier = 'jsdom'
  const jsdom = (await import(jsdomSpecifier)) as {
    JSDOM: new (html?: string, options?: { url?: string }) => { window: DomWindow }
  }
  return new jsdom.JSDOM('<!doctype html><html><head></head><body></body></html>', {
    url: 'http://localhost/',
  }).window
}

let savedGlobals: SavedGlobals = []

function installDom(win: DomWindow): void {
  savedGlobals = DOM_GLOBALS.map((name) => [
    name,
    Object.getOwnPropertyDescriptor(globalThis, name),
  ])
  const values: Record<string, unknown> = {
    window: win,
    document: win.document,
    navigator: win.navigator,
    HTMLElement: win.HTMLElement,
    Node: win.Node,
    Event: win.Event,
  }
  for (const [name, value] of Object.entries(values)) {
    Object.defineProperty(globalThis, name, { configurable: true, writable: true, value })
  }
  Object.defineProperty(globalThis, 'IS_REACT_ACT_ENVIRONMENT', {
    configurable: true,
    writable: true,
    value: true,
  })
}

function restoreDom(): void {
  for (const [name, descriptor] of savedGlobals) {
    if (descriptor) Object.defineProperty(globalThis, name, descriptor)
    else delete globals[name]
  }
  savedGlobals = []
  delete globals.IS_REACT_ACT_ENVIRONMENT
}

let useDocumentMeta: UseDocumentMeta | undefined
let createRoot: (container: Element | DocumentFragment) => Root
let root: Root | undefined
let container: HTMLElement | undefined

before(async () => {
  const win = await createDom()
  installDom(win)
  createRoot = (await import('react-dom/client')).createRoot

  let loaded: Record<string, unknown>
  try {
    loaded = (await import(HOOK_SPECIFIER)) as Record<string, unknown>
  } catch (error) {
    assert.fail(
      `expected ${HOOK_SPECIFIER} to exist and export useDocumentMeta, ` +
        `but importing it failed: ${String(error)}`,
    )
    return
  }
  const candidate = loaded.useDocumentMeta ?? loaded.default
  assert.equal(
    typeof candidate,
    'function',
    'src/hooks/use-document-meta must export useDocumentMeta (named or default)',
  )
  useDocumentMeta = candidate as UseDocumentMeta
})

after(() => {
  if (root) act(() => root!.unmount())
  container?.remove()
  restoreDom()
})

afterEach(() => {
  if (root) act(() => root!.unmount())
  container?.remove()
  root = undefined
  container = undefined
  // Keep an empty <head> and <body>: the hook and the probe need both.
  document.documentElement.replaceChildren(document.createElement('head'), document.createElement('body'))
  document.title = ''
})

interface ProbeProps {
  title?: string
  description?: string
  tabTitle?: string
}

function Probe({ title, description, tabTitle }: ProbeProps): null {
  const hook = useDocumentMeta
  assert.ok(hook, 'useDocumentMeta must be loaded before mounting the probe')
  hook(title, description, tabTitle)
  return null
}

function mount(props: ProbeProps): void {
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
  act(() => {
    root!.render(<Probe {...props} />)
  })
}

function rerender(props: ProbeProps): void {
  assert.ok(root, 'expected a mounted probe')
  act(() => {
    root!.render(<Probe {...props} />)
  })
}

function descriptionMeta(): HTMLMetaElement | null {
  return document.head.querySelector('meta[name="description"]')
}

function seed(title: string, description: string): void {
  document.title = title
  const meta = document.createElement('meta')
  meta.setAttribute('name', 'description')
  meta.setAttribute('content', description)
  document.head.appendChild(meta)
}

test('useDocumentMeta sets the tab title and creates a description meta tag', () => {
  document.title = 'Попередня сторінка — МАНДАТ'
  assert.equal(descriptionMeta(), null, 'the test must start without a description meta tag')

  mount({ title: 'Новина', description: 'Короткий опис новини' })

  assert.equal(document.title, 'Новина — МАНДАТ')
  assert.equal(descriptionMeta()?.getAttribute('content'), 'Короткий опис новини')
})

test('useDocumentMeta updates an existing description meta tag', () => {
  seed('Старий заголовок — МАНДАТ', 'Старий опис')

  mount({ title: 'Інша новина', description: 'Новий опис' })

  assert.equal(document.title, 'Інша новина — МАНДАТ')
  assert.equal(descriptionMeta()?.getAttribute('content'), 'Новий опис')
  assert.equal(document.head.querySelectorAll('meta[name="description"]').length, 1)
})

test('useDocumentMeta restores the previous title and description on unmount', () => {
  seed('Попередня сторінка — МАНДАТ', 'Попередній опис')

  mount({ title: 'Тимчасова новина', description: 'Тимчасовий опис' })
  assert.equal(document.title, 'Тимчасова новина — МАНДАТ')
  assert.equal(descriptionMeta()?.getAttribute('content'), 'Тимчасовий опис')

  assert.ok(root, 'expected a mounted probe')
  const mountedRoot = root
  act(() => mountedRoot.unmount())
  root = undefined

  assert.equal(document.title, 'Попередня сторінка — МАНДАТ')
  assert.equal(descriptionMeta()?.getAttribute('content'), 'Попередній опис')
})

test('useDocumentMeta removes a meta tag it created when the probe unmounts', () => {
  document.title = 'Головна — МАНДАТ'

  mount({ title: 'Новина', description: 'Опис' })
  assert.ok(descriptionMeta(), 'expected the created meta tag while mounted')

  assert.ok(root, 'expected a mounted probe')
  const mountedRoot = root
  act(() => mountedRoot.unmount())
  root = undefined

  assert.equal(descriptionMeta(), null, 'the created meta tag must not outlive the hook')
  assert.equal(document.title, 'Головна — МАНДАТ')
})

test('useDocumentMeta follows changed title and description arguments', () => {
  seed('Початкова — МАНДАТ', 'Початковий опис')

  mount({ title: 'Перша', description: 'Перший опис' })
  rerender({ title: 'Друга', description: 'Другий опис' })

  assert.equal(document.title, 'Друга — МАНДАТ')
  assert.equal(descriptionMeta()?.getAttribute('content'), 'Другий опис')
})

test('useDocumentMeta uses a non-empty tabTitle as-is without the site suffix', () => {
  seed('Попередня — МАНДАТ', 'Попередній опис')

  mount({ title: 'Новина', description: 'Опис новини', tabTitle: '  Вкладка новини  ' })

  assert.equal(document.title, 'Вкладка новини')
  assert.equal(descriptionMeta()?.getAttribute('content'), 'Опис новини')
})

test('useDocumentMeta falls back to the article title when tabTitle is empty or blank', () => {
  for (const tabTitle of [undefined, '', '   ']) {
    seed('Попередня — МАНДАТ', 'Попередній опис')

    mount({ title: 'Новина', description: 'Опис новини', tabTitle })

    assert.equal(document.title, 'Новина — МАНДАТ', `tabTitle ${JSON.stringify(tabTitle)} must fall back`)
  }
})

test('useDocumentMeta restores the previous title after a custom tabTitle unmounts', () => {
  seed('Попередня — МАНДАТ', 'Попередній опис')

  mount({ title: 'Новина', description: 'Опис новини', tabTitle: 'Своя вкладка' })
  assert.equal(document.title, 'Своя вкладка')

  assert.ok(root, 'expected a mounted probe')
  const mountedRoot = root
  act(() => mountedRoot.unmount())
  root = undefined

  assert.equal(document.title, 'Попередня — МАНДАТ')
})

test('useDocumentMeta follows a changed tabTitle argument', () => {
  seed('Попередня — МАНДАТ', 'Попередній опис')

  mount({ title: 'Новина', description: 'Опис', tabTitle: 'Перша вкладка' })
  rerender({ title: 'Новина', description: 'Опис', tabTitle: 'Друга вкладка' })
  assert.equal(document.title, 'Друга вкладка')

  rerender({ title: 'Новина', description: 'Опис', tabTitle: '' })
  assert.equal(document.title, 'Новина — МАНДАТ')
})
