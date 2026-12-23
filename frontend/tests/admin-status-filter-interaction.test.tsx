import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'

import { act } from 'react'
import type { ReactNode } from 'react'
import type { Root } from 'react-dom/client'
import { MemoryRouter } from 'react-router'

import { AuthContext } from '../src/context/auth-context'
import type { AdminNews, NewsFormValues } from '../src/types'
import { exposeEditorGlobals, setEditorHtml } from './testdata/editor-dom'

// Minimal jsdom for the real Admin tree and its Radix Select filters.
interface DomWindow {
  close: () => void
  document: Document
  navigator: Navigator
  Element: typeof Element
  HTMLElement: typeof HTMLElement
  HTMLInputElement: typeof HTMLInputElement
  HTMLTextAreaElement: typeof HTMLTextAreaElement
  Node: typeof Node
  NodeFilter: typeof NodeFilter
  DocumentFragment: typeof DocumentFragment
  Event: typeof Event
  CustomEvent: typeof CustomEvent
  MouseEvent: typeof MouseEvent
  KeyboardEvent: typeof KeyboardEvent
  MutationObserver: typeof MutationObserver
  getComputedStyle: (element: Element) => CSSStyleDeclaration
  localStorage: Storage
}

const DOM_GLOBALS = [
  'window',
  'document',
  'navigator',
  'Element',
  'HTMLElement',
  'HTMLInputElement',
  'HTMLTextAreaElement',
  'Node',
  'NodeFilter',
  'DocumentFragment',
  'Event',
  'CustomEvent',
  'MouseEvent',
  'KeyboardEvent',
  'MutationObserver',
  'ResizeObserver',
  'requestAnimationFrame',
  'getComputedStyle',
  'localStorage',
] as const

const globals = globalThis as unknown as Record<string, unknown>
let savedGlobals: Array<[string, PropertyDescriptor | undefined]> = []

function installDom(win: DomWindow): void {
  savedGlobals = DOM_GLOBALS.map((name) => [
    name,
    Object.getOwnPropertyDescriptor(globalThis, name),
  ])
  win.Element.prototype.scrollIntoView = () => {}

  const values: Record<string, unknown> = {
    window: win,
    document: win.document,
    navigator: win.navigator,
    Element: win.Element,
    HTMLElement: win.HTMLElement,
    HTMLInputElement: win.HTMLInputElement,
    HTMLTextAreaElement: win.HTMLTextAreaElement,
    Node: win.Node,
    NodeFilter: win.NodeFilter,
    DocumentFragment: win.DocumentFragment,
    Event: win.Event,
    CustomEvent: win.CustomEvent,
    MouseEvent: win.MouseEvent,
    KeyboardEvent: win.KeyboardEvent,
    MutationObserver: win.MutationObserver,
    ResizeObserver: class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
    requestAnimationFrame: (callback: FrameRequestCallback) =>
      setTimeout(() => callback(Date.now()), 0) as unknown as number,
    getComputedStyle: win.getComputedStyle.bind(win),
    localStorage: win.localStorage,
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

let domWindow: DomWindow | undefined
let createRoot: (container: Element | DocumentFragment) => Root
let root: Root | undefined
let container: HTMLElement | undefined

async function flushPendingTimers(): Promise<void> {
  await new Promise<void>((resolve) => setTimeout(resolve, 0))
  await new Promise<void>((resolve) => setTimeout(resolve, 0))
}

function cleanup(): void {
  if (root) act(() => root!.unmount())
  container?.remove()
  document.body.replaceChildren()
  root = undefined
  container = undefined
}

function mount(node: ReactNode): void {
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
  act(() => {
    root!.render(node)
  })
}

async function settle(): Promise<void> {
  for (let turn = 0; turn < 12; turn += 1) {
    await act(async () => {
      await new Promise<void>((resolve) => setImmediate(resolve))
    })
  }
}

before(async () => {
  const jsdomSpecifier = 'jsdom'
  const jsdom = (await import(jsdomSpecifier)) as {
    JSDOM: new (html?: string, options?: { url?: string }) => { window: DomWindow }
  }
  domWindow = new jsdom.JSDOM('<!doctype html><html><body></body></html>', {
    url: 'http://localhost/',
  }).window
  installDom(domWindow)
  exposeEditorGlobals(domWindow)
  createRoot = (await import('react-dom/client')).createRoot
})

after(async () => {
  await flushPendingTimers()
  domWindow?.close()
  restoreDom()
})

const originalFetch = globalThis.fetch

afterEach(async () => {
  cleanup()
  globalThis.fetch = originalFetch
  await flushPendingTimers()
})

const authValue = {
  user: { id: 'staff-1', login: 'editor', role: 'admin' as const },
  loading: false,
  login: async () => {},
  logout: async () => {},
  clearUser: () => {},
}

function makeArticle(overrides: Partial<AdminNews> = {}): AdminNews {
  return {
    id: 'news-1',
    slug: 'news-1',
    category: 'Спорт',
    title: 'Тестова новина',
    description: 'Короткий опис новини',
    text: 'Повний текст новини',
    language: 'ua',
    status: 'draft',
    main_event: false,
    cover_url: '',
    views: 0,
    published_at: null,
    created_at: '2026-10-24T09:00:00Z',
    updated_at: '2026-10-25T11:35:00Z',
    ...overrides,
  }
}

interface ListCall {
  params: URLSearchParams
  url: string
}

const listCalls: ListCall[] = []
const createdPayloads: NewsFormValues[] = []

function mockNewsApi(items: AdminNews[]): void {
  listCalls.length = 0
  createdPayloads.length = 0
  globalThis.fetch = async (input, init) => {
    const url = String(input)
    if (url.startsWith('/api/admin/news/seo-check')) {
      return new Response(
        JSON.stringify({ title_taken: false, meta_description_taken: false, slug_taken: false }),
        { status: 200 },
      )
    }
    if (init?.method === 'POST' && url === '/api/admin/news') {
      const payload = JSON.parse(String(init.body)) as NewsFormValues
      createdPayloads.push(payload)
      return new Response(
        JSON.stringify(makeArticle({ ...payload, slug: payload.slug || 'nova-novyna', id: 'news-2' })),
        { status: 201 },
      )
    }
    if (url.startsWith('/api/admin/news?')) {
      const params = new URL(url, 'http://localhost/').searchParams
      listCalls.push({ params, url })
      return new Response(JSON.stringify({ items, page: 1, limit: 20 }), { status: 200 })
    }
    assert.fail(`unexpected request ${init?.method ?? 'GET'} ${url}`)
  }
}

async function mountAdmin(items: AdminNews[] = []): Promise<void> {
  mockNewsApi(items)
  const { default: Admin } = await import('../src/pages/Admin')
  mount(
    <MemoryRouter initialEntries={['/admin']}>
      <AuthContext.Provider value={authValue}>
        <Admin />
      </AuthContext.Provider>
    </MemoryRouter>,
  )
  await settle()
}

function click(element: Element): void {
  act(() => {
    element.dispatchEvent(
      new window.MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }),
    )
  })
}

function inputById(id: string): HTMLInputElement | HTMLTextAreaElement {
  const element = document.getElementById(id)

  assert.ok(element, `expected #${id}`)
  return element as HTMLInputElement | HTMLTextAreaElement
}

function changeInput(input: HTMLInputElement | HTMLTextAreaElement, value: string): void {
  act(() => {
    const prototype =
      input instanceof window.HTMLTextAreaElement
        ? window.HTMLTextAreaElement.prototype
        : window.HTMLInputElement.prototype
    const setter = Object.getOwnPropertyDescriptor(prototype, 'value')?.set

    assert.ok(setter, 'expected a native value setter')
    setter.call(input, value)
    input.dispatchEvent(new window.Event('input', { bubbles: true }))
  })
}

// Radix Select opens with the keyboard and closes when an option is clicked:
// opening with the keyboard leaves pointerType unset, so click triggers handleSelect.
function selectOption(trigger: HTMLElement, text: string): void {
  act(() => {
    trigger.focus()
    trigger.dispatchEvent(
      new window.KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }),
    )
  })
  const option = Array.from(document.querySelectorAll('[role="option"]')).find(
    (candidate) => (candidate.textContent ?? '').trim() === text,
  )

  assert.ok(option, `expected the «${text}» option`)
  click(option)
}

function statusFilter(): HTMLElement {
  const trigger = document.querySelector('[aria-label="Фільтр за статусом"]')

  assert.ok(trigger, 'expected the status filter trigger with aria-label «Фільтр за статусом»')
  return trigger as HTMLElement
}

function categoryFilter(): HTMLElement {
  const trigger = document.querySelector('[aria-label="Фільтр за категорією"]')

  assert.ok(trigger, 'expected the category filter trigger with aria-label «Фільтр за категорією»')
  return trigger as HTMLElement
}

function buttonByText(text: string): HTMLElement {
  const button = Array.from(document.querySelectorAll('button')).find((candidate) =>
    (candidate.textContent ?? '').includes(text),
  )

  assert.ok(button, `expected a «${text}» button`)
  return button
}

test('Admin sends the selected status to listNews after page and limit, defaulting to all', async () => {
  await mountAdmin()

  assert.ok(listCalls.length > 0, 'Admin must load the news list on mount')
  assert.equal(listCalls[0].params.get('page'), '1')
  assert.equal(listCalls[0].params.get('limit'), '20')
  assert.equal(listCalls[0].params.get('status'), null, 'the default status filter is all')
  assert.equal(listCalls[0].params.get('category'), null, 'the default category filter is all')
  assert.match(statusFilter().textContent ?? '', /Усі статуси/)

  selectOption(statusFilter(), 'Чернетки')
  await settle()
  assert.equal(listCalls.at(-1)?.params.get('status'), 'draft', 'draft filter must send status=draft')
  assert.equal(listCalls.at(-1)?.params.get('page'), '1')
  assert.equal(listCalls.at(-1)?.params.get('limit'), '20')
  assert.match(statusFilter().textContent ?? '', /Чернетки/)

  selectOption(statusFilter(), 'Опубліковано')
  await settle()
  assert.equal(
    listCalls.at(-1)?.params.get('status'),
    'published',
    'published filter must send status=published',
  )

  selectOption(statusFilter(), 'Усі статуси')
  await settle()
  assert.equal(listCalls.at(-1)?.params.get('status'), null, 'all filter must omit status')
})

test('Admin sends status and category filters together to listNews', async () => {
  await mountAdmin()

  selectOption(statusFilter(), 'Чернетки')
  await settle()
  selectOption(categoryFilter(), 'Спорт')
  await settle()

  const last = listCalls.at(-1)
  assert.equal(last?.params.get('status'), 'draft')
  assert.equal(last?.params.get('category'), 'Спорт')
  assert.equal(last?.params.get('page'), '1')
  assert.equal(last?.params.get('limit'), '20')
})

test('Creating a new article resets the status filter to all and follows the created category', async () => {
  await mountAdmin()

  selectOption(statusFilter(), 'Чернетки')
  await settle()
  selectOption(categoryFilter(), 'Спорт')
  await settle()

  click(buttonByText('Додати новину'))
  const categoryTrigger = document.getElementById('news-category')
  assert.ok(categoryTrigger, 'expected #news-category in the editor')
  selectOption(categoryTrigger as HTMLElement, 'Політика')

  changeInput(inputById('news-title'), 'Нова новина')
  setEditorHtml(inputById('news-text'), '<p>Текст новини</p>')
  changeInput(inputById('news-meta-description'), 'Опис новини')

  const form = document.querySelector('form')
  assert.ok(form, 'expected the editor form')
  act(() => {
    form.dispatchEvent(new window.Event('submit', { bubbles: true, cancelable: true }))
  })
  await settle()

  assert.equal(createdPayloads.length, 1, 'the new article must be submitted')
  assert.equal(createdPayloads[0].category, 'Політика')
  assert.equal(createdPayloads[0].status, 'draft', 'a new article defaults to draft')
  assert.match(statusFilter().textContent ?? '', /Усі статуси/, 'status filter resets to all on creation')
  assert.match(categoryFilter().textContent ?? '', /Політика/, 'category filter follows the created article')

  const last = listCalls.at(-1)
  assert.equal(last?.params.get('status'), null, 'the reload after creation must not keep status=draft')
  assert.equal(last?.params.get('category'), 'Політика')
})
