import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { act } from 'react'
import type { ComponentType, ReactNode } from 'react'
import type { Root } from 'react-dom/client'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'

import { AuthContext } from '../src/context/auth-context'
import type { AdminNews, NewsFormValues } from '../src/types'
import { exposeEditorGlobals, setEditorHtml } from './testdata/editor-dom'

// Compiled src modules import through the '@/...' alias; Node needs it resolved
// at runtime, exactly like the other frontend suites do.
interface ModuleInternals {
  _resolveFilename: (
    request: string,
    parent?: unknown,
    isMain?: boolean,
    options?: unknown,
  ) => string
  _load: (request: string, parent?: unknown, isMain?: boolean) => unknown
}

const moduleInternals = Module as unknown as ModuleInternals
const originalResolveFilename = moduleInternals._resolveFilename
const originalLoad = moduleInternals._load
const compiledSrcRoot = path.resolve(__dirname, '..', 'src')

moduleInternals._resolveFilename = function resolveAlias(request, ...rest) {
  const target = request.startsWith('@/') ? path.join(compiledSrcRoot, request.slice(2)) : request

  return originalResolveFilename.call(moduleInternals, target, ...rest)
}

// The server renderer drops Radix portals; a passthrough keeps the real dialog
// tree observable in static markup. Admin loads rows in useEffect, which SSR
// never runs, so its own initial state is injected the same way the other admin
// suites do. Only those two modules are patched.
function PortalPassthrough({ children }: { children?: ReactNode }) {
  return <>{children}</>
}

let realUseState: ((initial: unknown) => unknown) | undefined
let articlesForRender: ScheduleArticle[] = []

function adminUseState(initial: unknown) {
  if (Array.isArray(initial)) {
    return [articlesForRender, () => {}]
  }
  if (initial === true) {
    return [false, () => {}]
  }
  if (!realUseState) throw new Error('react useState was not captured for Admin')

  return realUseState(initial)
}

moduleInternals._load = function loadWithTestDoubles(request, parent, ...rest) {
  const loaded = originalLoad.call(moduleInternals, request, parent, ...rest) as Record<string, unknown>
  const parentFilename = (parent as { filename?: string } | undefined)?.filename ?? ''

  if (request === '@radix-ui/react-dialog') {
    return { ...loaded, Portal: PortalPassthrough }
  }
  if (request === 'react' && parentFilename.endsWith(path.join('pages', 'Admin.js'))) {
    realUseState = loaded.useState as typeof realUseState
    return { ...loaded, useState: adminUseState }
  }

  return loaded
}

// ---------------------------------------------------------------------------
// Minimal DOM for the interaction tests, installed before any component mounts.
// ---------------------------------------------------------------------------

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

// Radix dialog/select need a few browser globals beyond the basic DOM ones.
const DOM_GLOBALS = [
  'window',
  'document',
  'navigator',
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

async function createDom(): Promise<DomWindow> {
  // jsdom has no bundled types in this project; a variable specifier keeps tsc
  // from demanding @types/jsdom while still loading the real package at runtime.
  const jsdomSpecifier = 'jsdom'
  const jsdom = (await import(jsdomSpecifier)) as {
    JSDOM: new (html?: string, options?: { url?: string }) => { window: DomWindow }
  }
  return new jsdom.JSDOM('<!doctype html><html><body></body></html>', {
    url: 'http://localhost/',
  }).window
}

let savedGlobals: Array<[string, PropertyDescriptor | undefined]> = []

function installDom(win: DomWindow): void {
  savedGlobals = DOM_GLOBALS.map((name) => [
    name,
    Object.getOwnPropertyDescriptor(globalThis, name),
  ])
  // Radix Select focuses the selected option after opening, which calls
  // scrollIntoView; jsdom does not implement it.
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

// react-dom/client captures its DOM environment at import time, so it must be
// loaded only after the jsdom globals are installed in the before hook.
let createRoot: (container: Element | DocumentFragment) => Root
let domWindow: DomWindow | undefined
let root: Root | undefined
let container: HTMLElement | undefined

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

// Radix FocusScope (Dialog/Select) schedules setTimeout(0) callbacks while
// unmounting that dispatch a CustomEvent on their container. Those callbacks
// must run while the jsdom globals are still installed: on Node 22 a native
// global CustomEvent shadows jsdom's after restoreDom(), so a late callback
// dispatches an event from the wrong realm and throws
// "parameter 1 is not of type 'Event'". Flush a couple of macrotask ticks
// before the window closes / globals are restored or the hook returns.
async function flushPendingTimers(): Promise<void> {
  await new Promise<void>((resolve) => setTimeout(resolve, 0))
  await new Promise<void>((resolve) => setTimeout(resolve, 0))
}

before(async () => {
  domWindow = await createDom()
  installDom(domWindow)
  exposeEditorGlobals(domWindow)
  createRoot = (await import('react-dom/client')).createRoot
})

after(async () => {
  await flushPendingTimers()
  domWindow?.close()
  restoreDom()
  moduleInternals._resolveFilename = originalResolveFilename
  moduleInternals._load = originalLoad
})

afterEach(async () => {
  cleanup()
  articlesForRender = []
  await flushPendingTimers()
})

// ---------------------------------------------------------------------------
// Modules, fixtures and helpers
// ---------------------------------------------------------------------------

interface FieldProps {
  value: string | null
  error?: string
  onChange: (value: string | null) => void
}

interface EditorProps {
  article?: ScheduleArticle
  busy?: boolean
  error?: string | null
  onClose: () => void
  onSave: (values: NewsFormValues) => void
}

// The optional field keeps fixtures compiling before and after AdminNews gains
// publish_at from NewsFormValues.
type ScheduleArticle = Omit<AdminNews, 'publish_at'> & { publish_at?: string | null }

async function loadField(): Promise<ComponentType<FieldProps>> {
  // Missing module: keep the path a variable so RED is a runtime failure.
  const modulePath: string = '../src/components/admin/NewsScheduleField'
  const mod = (await import(modulePath)) as { default?: ComponentType<FieldProps> }

  assert.equal(typeof mod.default, 'function', 'NewsScheduleField must default-export a component')
  return mod.default as ComponentType<FieldProps>
}

async function loadEditor(): Promise<ComponentType<EditorProps>> {
  const editorModule = await import('../src/components/admin/NewsEditorDialog')

  return editorModule.default as unknown as ComponentType<EditorProps>
}

async function loadAdmin(): Promise<ComponentType> {
  const adminModule = await import('../src/pages/Admin')

  return adminModule.default as ComponentType
}

function makeArticle(overrides: Partial<ScheduleArticle> = {}): ScheduleArticle {
  return {
    id: 'news-1',
    slug: 'news-1',
    category: 'Міжнародні новини',
    title: 'Тестова новина',
    description: 'Короткий опис новини',
    text: 'Повний текст новини',
    // Publishing and scheduling need an SEO description.
    meta_description: 'Тестова новина: головне',
    language: 'ua',
    status: 'published',
    main_event: false,
    hero: false,
    cover_url: '',
    video: null,
    views: 10,
    published_at: '2026-10-25T11:35:00Z',
    created_at: '2026-10-24T09:00:00Z',
    updated_at: '2026-10-25T11:35:00Z',
    ...overrides,
  }
}

const planned = '2099-06-15T09:00:00.000Z'
const scheduleError = 'Оберіть дату й час у майбутньому.'

function localInput(date: Date): string {
  const pad = (value: number) => String(value).padStart(2, '0')

  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}

function localDate(date: Date): string {
  return localInput(date).slice(0, 10)
}

function localTime(date: Date): string {
  return localInput(date).slice(11)
}

function visibleText(html: string): string {
  return html
    .replace(/<[^>]*>/g, ' ')
    .replace(/&nbsp;/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
}

async function renderEditor(article?: ScheduleArticle): Promise<string> {
  const Editor = await loadEditor()

  return renderToStaticMarkup(
    <Editor article={article} onClose={() => {}} onSave={() => {}} />,
  )
}

const authValue = {
  user: { id: 'staff-1', login: 'editor', role: 'admin' as const },
  loading: false,
  login: async () => {},
  logout: async () => {},
  clearUser: () => {},
}

async function renderAdmin(articles: ScheduleArticle[]): Promise<string> {
  const Admin = await loadAdmin()
  articlesForRender = articles

  return renderToStaticMarkup(
    <MemoryRouter initialEntries={['/admin']}>
      <AuthContext.Provider value={authValue}>
        <Admin />
      </AuthContext.Provider>
    </MemoryRouter>,
  )
}

function tableRows(html: string): string[] {
  return Array.from(html.matchAll(/<tr\b[^>]*>([\s\S]*?)<\/tr>/g), (match) => match[1])
}

function rowForTitle(html: string, title: string): string {
  const row = tableRows(html).find((candidate) => candidate.includes(title))

  assert.ok(row, `expected a table row for «${title}» in:\n${html}`)
  return row
}

function scheduleSwitch(): HTMLButtonElement {
  const element = document.querySelector('#news-scheduled')

  assert.ok(element, `expected #news-scheduled in:\n${document.body.innerHTML}`)
  assert.equal(element.getAttribute('role'), 'switch', 'expected #news-scheduled to be a switch')
  return element as HTMLButtonElement
}

function publishDateInput(): HTMLInputElement {
  const element = document.querySelector('#news-publish-date')

  assert.ok(element, `expected #news-publish-date in:\n${document.body.innerHTML}`)
  assert.equal(
    (element as HTMLInputElement).type,
    'date',
    'expected #news-publish-date to be a date input',
  )
  return element as HTMLInputElement
}

function publishTimeTrigger(): HTMLElement {
  const element = document.querySelector('#news-publish-time')

  assert.ok(element, `expected #news-publish-time in:\n${document.body.innerHTML}`)
  return element as HTMLElement
}

function click(element: Element): void {
  act(() => {
    element.dispatchEvent(
      new window.MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }),
    )
  })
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

function inputById(id: string): HTMLInputElement | HTMLTextAreaElement {
  const element = document.getElementById(id)

  assert.ok(element, `expected #${id} in:\n${document.body.innerHTML}`)
  return element as HTMLInputElement | HTMLTextAreaElement
}

function submitEditor(): void {
  const form = document.querySelector('form')

  assert.ok(form, `expected the editor form in:\n${document.body.innerHTML}`)
  act(() => {
    form.dispatchEvent(new window.Event('submit', { bubbles: true, cancelable: true }))
  })
}

function submitLabel(html: string): string {
  const buttons = Array.from(html.matchAll(/<button\b([^>]*)>([\s\S]*?)<\/button>/g))

  for (const [, attributes, content] of buttons) {
    if (attributes.includes('type="submit"')) return visibleText(content)
  }
  assert.fail(`expected a submit button in:\n${html}`)
}

function submitButtonText(): string {
  const button = document.querySelector('button[type="submit"]')

  assert.ok(button, 'expected the editor submit button')
  return visibleText(button.innerHTML)
}

function selectTrigger(id: string): HTMLElement {
  const element = document.getElementById(id)

  assert.ok(element, `expected the select trigger #${id}`)
  return element as HTMLElement
}

// Radix Select opens with the keyboard and closes when an option is clicked:
// opening with the keyboard leaves pointerType unset, so click triggers handleSelect.
function openSelect(trigger: HTMLElement): void {
  act(() => {
    trigger.focus()
    trigger.dispatchEvent(
      new window.KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }),
    )
  })
}

function optionByText(text: string): HTMLElement {
  const option = Array.from(document.querySelectorAll('[role="option"]')).find(
    (candidate) => (candidate.textContent ?? '').trim() === text,
  )

  assert.ok(option, `expected the «${text}» option`)
  return option as HTMLElement
}

function selectStatus(text: 'Чернетка' | 'Опубліковано'): void {
  openSelect(selectTrigger('news-status'))
  click(optionByText(text))
}

// ---------------------------------------------------------------------------
// NewsScheduleField
// ---------------------------------------------------------------------------

test('NewsScheduleField with null shows an off switch and no date or time controls', async () => {
  const Field = await loadField()
  mount(<Field value={null} onChange={() => {}} />)

  const button = scheduleSwitch()
  assert.equal(button.getAttribute('aria-checked'), 'false', 'expected the switch to be off')
  assert.equal(button.getAttribute('data-state'), 'unchecked', 'expected the unchecked state')
  assert.equal(document.querySelector('#news-publish-date'), null, 'expected no date input')
  assert.equal(document.querySelector('#news-publish-time'), null, 'expected no time select')

  const label = document.querySelector('label[for="news-scheduled"]')
  assert.ok(label, `expected a label for #news-scheduled in:\n${document.body.innerHTML}`)
  assert.ok(label.textContent?.includes('Відкласти публікацію'), 'expected the Ukrainian switch label')
})

test('NewsScheduleField with a value shows an on switch and the local date and time', async () => {
  const Field = await loadField()
  const cases = [
    { name: 'a whole hour', date: new Date(2030, 2, 4, 9, 0, 0, 0) },
    { name: 'a minute-precision time', date: new Date(2030, 2, 4, 7, 5, 0, 0) },
  ]

  for (const { name, date } of cases) {
    cleanup()
    mount(<Field value={date.toISOString()} onChange={() => {}} />)

    const button = scheduleSwitch()
    assert.equal(button.getAttribute('aria-checked'), 'true', `${name}: expected the switch to be on`)
    assert.equal(button.getAttribute('data-state'), 'checked', `${name}: expected the checked state`)
    assert.equal(
      publishDateInput().value,
      localDate(date),
      `${name}: expected the local date in #news-publish-date`,
    )
    assert.ok(
      publishTimeTrigger().textContent?.includes(localTime(date)),
      `${name}: expected ${localTime(date)} in #news-publish-time, got:\n${document.body.innerHTML}`,
    )
  }
})

test('NewsScheduleField shows the validation error text', async () => {
  const Field = await loadField()
  mount(<Field value={null} error={scheduleError} onChange={() => {}} />)

  assert.ok(
    document.body.textContent?.includes(scheduleError),
    `expected «${scheduleError}» in:\n${document.body.innerHTML}`,
  )
})

test('turning the NewsScheduleField switch on calls onChange with tomorrow 07:00', async () => {
  const Field = await loadField()
  const changes: Array<string | null> = []
  mount(<Field value={null} onChange={(value) => changes.push(value)} />)

  const before = new Date()
  click(scheduleSwitch())
  const after = new Date()

  assert.equal(changes.length, 1, `expected one onChange call, got ${JSON.stringify(changes)}`)
  const value = changes[0]
  assert.equal(typeof value, 'string', `expected an ISO time, got ${JSON.stringify(value)}`)
  const received = new Date(value as string)
  assert.ok(!Number.isNaN(received.getTime()), `expected a valid ISO time, got «${value}»`)

  // Accept tomorrow as computed just before or just after the click, so the
  // suite stays stable if the clock rolls over midnight during the test.
  const tomorrow = (day: Date) =>
    new Date(day.getFullYear(), day.getMonth(), day.getDate() + 1, 7, 0, 0, 0).getTime()

  assert.ok(
    received.getTime() === tomorrow(before) || received.getTime() === tomorrow(after),
    `expected tomorrow 07:00 local time, got «${value}»`,
  )
})

test('turning the NewsScheduleField switch off calls onChange(null)', async () => {
  const Field = await loadField()
  const changes: Array<string | null> = []
  const date = new Date(2030, 2, 4, 7, 5, 0, 0)
  mount(<Field value={date.toISOString()} onChange={(value) => changes.push(value)} />)

  click(scheduleSwitch())

  assert.deepEqual(changes, [null], 'expected the schedule to be cleared')
})

test('changing the NewsScheduleField date input calls onChange with the ISO time for that date and the current hour', async () => {
  const Field = await loadField()
  const changes: Array<string | null> = []
  const initial = new Date(2030, 2, 4, 7, 5, 0, 0)
  mount(<Field value={initial.toISOString()} onChange={(value) => changes.push(value)} />)

  const picked = new Date(2031, 7, 9, 12, 30, 0, 0)
  changeInput(publishDateInput(), localDate(picked))

  assert.equal(changes.length, 1, `expected one onChange call, got ${JSON.stringify(changes)}`)
  const value = changes[0]
  assert.equal(typeof value, 'string', `expected an ISO time, got ${JSON.stringify(value)}`)
  // Only the date changes: the component keeps the hour already shown in the select.
  const expected = new Date(
    picked.getFullYear(),
    picked.getMonth(),
    picked.getDate(),
    initial.getHours(),
    initial.getMinutes(),
  )

  assert.equal(
    new Date(value as string).getTime(),
    expected.getTime(),
    'expected the picked date with the current hour',
  )
})

// ---------------------------------------------------------------------------
// NewsEditorDialog
// ---------------------------------------------------------------------------

test('NewsEditorDialog shows the schedule field for new and draft articles only', async () => {
  // The switch is shown for unscheduled new and draft articles; the date and
  // time controls appear only once a planned time has been picked.
  const cases = [
    { name: 'a new article', article: undefined, expectSwitch: true, expectDate: false },
    {
      name: 'a plain draft',
      article: makeArticle({ status: 'draft' }),
      expectSwitch: true,
      expectDate: false,
    },
    {
      name: 'a scheduled draft',
      article: makeArticle({ status: 'draft', publish_at: planned }),
      expectSwitch: true,
      expectDate: true,
    },
    {
      name: 'a published article',
      article: makeArticle({ status: 'published' }),
      expectSwitch: false,
      expectDate: false,
    },
  ]

  for (const { name, article, expectSwitch, expectDate } of cases) {
    const html = await renderEditor(article)

    assert.equal(
      html.includes('id="news-scheduled"'),
      expectSwitch,
      `${name}: unexpected #news-scheduled switch in:\n${html}`,
    )
    assert.equal(
      html.includes('id="news-publish-date"'),
      expectDate,
      `${name}: unexpected #news-publish-date input in:\n${html}`,
    )
    assert.equal(
      html.includes('id="news-publish-time"'),
      expectDate,
      `${name}: unexpected #news-publish-time select in:\n${html}`,
    )
  }
})

test('NewsEditorDialog shows «Запланувати» on the submit button for a scheduled article', async () => {
  const scheduled = await renderEditor(makeArticle({ status: 'draft', publish_at: planned }))
  const fresh = await renderEditor()

  assert.ok(
    submitLabel(scheduled).includes('Запланувати'),
    `expected the scheduled submit button in:\n${scheduled}`,
  )
  assert.ok(
    !submitLabel(fresh).includes('Запланувати'),
    `expected no scheduling label for a new article in:\n${fresh}`,
  )
})

test('saving a scheduled article calls onSave with status draft and its publish_at', async () => {
  const Editor = await loadEditor()
  const saved: NewsFormValues[] = []
  const article = makeArticle({ status: 'draft', publish_at: planned })

  mount(<Editor article={article} onClose={() => {}} onSave={(values) => saved.push(values)} />)
  submitEditor()

  assert.equal(saved.length, 1, `expected one onSave call, got ${saved.length}`)
  const payload = saved[0] as { status?: string; publish_at?: string | null }

  assert.equal(payload.status, 'draft', 'expected a scheduled article to stay a draft')
  assert.equal(payload.publish_at, planned, 'expected the planned time in the saved payload')
})

test('NewsEditorDialog renders a «СТАТУС» select with draft and published options', async () => {
  const Editor = await loadEditor()
  mount(<Editor onClose={() => {}} onSave={() => {}} />)

  const label = document.querySelector('label[for="news-status"]')
  assert.ok(label, `expected a label for #news-status in:\n${document.body.innerHTML}`)
  assert.equal(label.textContent?.trim(), 'СТАТУС', 'expected the «СТАТУС» label')
  assert.equal(selectTrigger('news-status').getAttribute('role'), 'combobox')

  openSelect(selectTrigger('news-status'))
  const draft = optionByText('Чернетка')
  const published = optionByText('Опубліковано')

  assert.equal(draft.getAttribute('data-state'), 'checked', 'a new article must default to draft')
  assert.equal(published.getAttribute('data-state'), 'unchecked')
  click(draft)
})

test('NewsEditorDialog prefills the status select from the edited article', async () => {
  const Editor = await loadEditor()
  const cases = [
    { status: 'published' as const, checked: 'Опубліковано', unchecked: 'Чернетка' },
    { status: 'draft' as const, checked: 'Чернетка', unchecked: 'Опубліковано' },
  ]

  for (const { status, checked, unchecked } of cases) {
    cleanup()
    mount(<Editor article={makeArticle({ status })} onClose={() => {}} onSave={() => {}} />)
    openSelect(selectTrigger('news-status'))

    assert.equal(
      optionByText(checked).getAttribute('data-state'),
      'checked',
      `${status}: expected «${checked}» to be selected`,
    )
    assert.equal(
      optionByText(unchecked).getAttribute('data-state'),
      'unchecked',
      `${status}: expected «${unchecked}» not to be selected`,
    )
    click(optionByText(checked))
    await flushPendingTimers()
  }
})

test('saving a default new article without a schedule calls onSave with status draft and publish_at null', async () => {
  const Editor = await loadEditor()
  const saved: NewsFormValues[] = []

  mount(<Editor onClose={() => {}} onSave={(values) => saved.push(values)} />)
  changeInput(inputById('news-title'), 'Нова новина')
  setEditorHtml(inputById('news-text'), '<p>Текст новини</p>')
  changeInput(inputById('news-meta-description'), 'Нова новина: головне')
  submitEditor()

  assert.equal(saved.length, 1, `expected one onSave call, got ${saved.length}`)
  const payload = saved[0] as { status?: string; publish_at?: string | null }

  assert.equal(payload.status, 'draft', 'expected a new article to default to draft')
  assert.equal(payload.publish_at, null, 'expected an explicit null publish_at')
})

test('selecting «Опубліковано» saves a new article as published and requires text and SEO description', async () => {
  const Editor = await loadEditor()
  const saved: NewsFormValues[] = []

  mount(<Editor onClose={() => {}} onSave={(values) => saved.push(values)} />)
  selectStatus('Опубліковано')
  submitEditor()

  assert.equal(saved.length, 0, 'a published article needs text and an SEO description')
  assert.match(document.body.textContent ?? '', /Додайте текст перед публікацією/)
  assert.match(document.body.textContent ?? '', /Заповніть SEO-опис перед публікацією/)

  changeInput(inputById('news-title'), 'Нова новина')
  setEditorHtml(inputById('news-text'), '<p>Текст новини</p>')
  changeInput(inputById('news-meta-description'), 'Нова новина: головне')
  submitEditor()

  assert.equal(saved.length, 1, `expected one onSave call, got ${saved.length}`)
  assert.equal(saved[0].status, 'published', 'expected the selected published status in the payload')
  assert.equal(saved[0].publish_at, null)
})

test('selecting «Опубліковано» clears the schedule and hides the schedule field', async () => {
  const Editor = await loadEditor()
  const saved: NewsFormValues[] = []

  mount(
    <Editor
      article={makeArticle({ status: 'draft', publish_at: planned })}
      onClose={() => {}}
      onSave={(values) => saved.push(values)}
    />,
  )
  assert.ok(document.querySelector('#news-scheduled'), 'expected the schedule field for a scheduled draft')
  assert.match(submitButtonText(), /Запланувати/)

  selectStatus('Опубліковано')

  assert.equal(
    document.querySelector('#news-scheduled'),
    null,
    'a published article must not show the schedule field',
  )
  assert.doesNotMatch(submitButtonText(), /Запланувати/)

  submitEditor()

  assert.equal(saved.length, 1, `expected one onSave call, got ${saved.length}`)
  assert.equal(saved[0].status, 'published')
  assert.equal(saved[0].publish_at, null, 'publishing must clear publish_at')
})

test('a draft with empty text and empty SEO description can be saved', async () => {
  const Editor = await loadEditor()
  const saved: NewsFormValues[] = []

  mount(
    <Editor
      article={makeArticle({ status: 'draft' })}
      onClose={() => {}}
      onSave={(values) => saved.push(values)}
    />,
  )
  assert.ok(document.querySelector('#news-scheduled'), 'a draft shows the schedule field')

  setEditorHtml(inputById('news-text'), '')
  changeInput(inputById('news-meta-description'), '')
  submitEditor()

  assert.equal(saved.length, 1, `expected one onSave call, got ${saved.length}`)
  assert.equal(saved[0].status, 'draft')
  assert.equal(saved[0].publish_at, null)
  assert.equal(saved[0].text, '', 'a draft may have empty text')
  assert.equal(saved[0].meta_description, '', 'a draft may have an empty SEO description')
})

test('switching on the schedule keeps a new article a draft with the planned ISO time', async () => {
  const Editor = await loadEditor()
  const saved: NewsFormValues[] = []

  mount(<Editor onClose={() => {}} onSave={(values) => saved.push(values)} />)
  changeInput(inputById('news-title'), 'Запланована новина')
  setEditorHtml(inputById('news-text'), '<p>Текст новини</p>')
  changeInput(inputById('news-meta-description'), 'Запланована новина: головне')
  click(scheduleSwitch())

  assert.match(submitButtonText(), /Запланувати/, 'a scheduled article keeps the schedule label')

  submitEditor()

  assert.equal(saved.length, 1, `expected one onSave call, got ${saved.length}`)
  assert.equal(saved[0].status, 'draft')
  assert.equal(typeof saved[0].publish_at, 'string', 'expected an ISO time in publish_at')
  assert.ok(
    Date.parse(saved[0].publish_at ?? '') > Date.now(),
    `expected a future publish_at, got ${saved[0].publish_at}`,
  )
})

// ---------------------------------------------------------------------------
// Admin list
// ---------------------------------------------------------------------------

test('Admin list marks a draft with publish_at as «Заплановано» and shows its planned time', async () => {
  const html = await renderAdmin([
    makeArticle({
      id: 'scheduled',
      slug: 'scheduled',
      title: 'Запланована новина',
      status: 'draft',
      publish_at: planned,
      published_at: null,
      updated_at: '2026-10-25T11:35:00Z',
    }),
  ])
  const row = rowForTitle(html, 'Запланована новина')
  const formatter = new Intl.DateTimeFormat('uk-UA', {
    day: '2-digit',
    month: 'short',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })

  assert.ok(row.includes('Заплановано'), `expected the «Заплановано» status in:\n${row}`)
  assert.ok(
    visibleText(row).includes(visibleText(formatter.format(new Date(planned)))),
    `expected the planned time in local time in:\n${row}`,
  )
  assert.ok(!row.includes('Чернетка'), `expected no plain-draft status in:\n${row}`)
})

test('Admin list still marks a plain draft as «Чернетка»', async () => {
  const html = await renderAdmin([
    makeArticle({
      id: 'plain',
      slug: 'plain',
      title: 'Звичайна чернетка',
      status: 'draft',
      published_at: null,
    }),
  ])
  const row = rowForTitle(html, 'Звичайна чернетка')

  assert.ok(row.includes('Чернетка'), `expected the «Чернетка» status in:\n${row}`)
  assert.ok(!row.includes('Заплановано'), `expected no «Заплановано» status in:\n${row}`)
})

