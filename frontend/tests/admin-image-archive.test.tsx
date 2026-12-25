import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { act } from 'react'
import type { ComponentType, ReactNode } from 'react'
import type { Root } from 'react-dom/client'

import type { ArchiveImage } from '../src/types'
import { exposeEditorGlobals, setEditorHtml } from './testdata/editor-dom'

// Compiled src modules import through the '@/...' alias; Node needs it
// resolved at runtime, exactly like the other frontend suites do.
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

// Radix portals drop their content from static markup; a passthrough keeps the
// real dialog/field trees observable both in SSR markup and in jsdom.
function PortalPassthrough({ children }: { children?: ReactNode }) {
  return <>{children}</>
}

moduleInternals._load = function loadWithInlineDialogPortal(request, ...rest) {
  const loaded = originalLoad.call(moduleInternals, request, ...rest)

  if (request === '@radix-ui/react-dialog') {
    return { ...(loaded as Record<string, unknown>), Portal: PortalPassthrough }
  }

  return loaded
}

interface DomWindow {
  document: Document
  navigator: Navigator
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
  'getComputedStyle',
  'localStorage',
] as const

const globals = globalThis as unknown as Record<string, unknown>
type SavedGlobals = Array<[string, PropertyDescriptor | undefined]>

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

// --- Image archive: stored covers and photos to look at, copy or pick into an article ---

interface ArchiveProps {
  onPick?: (image: ArchiveImage) => void
}

interface EditorProps {
  article?: Record<string, unknown>
  onClose: () => void
  onSave: (values: Record<string, unknown>) => void
}

const CDN = 'https://cdn.example.com'

function archiveImage(overrides: Partial<ArchiveImage> = {}): ArchiveImage {
  return {
    url: `${CDN}/images/pro-kota-12345678.webp`,
    kind: 'image',
    caption: 'Кіт на даху',
    author: 'Олена',
    news_slug: 'pro-kota',
    news_title: 'Новина про кота',
    news_created_at: '2026-12-10T09:30:00Z',
    ...overrides,
  }
}

const COVER = archiveImage({
  url: `${CDN}/covers/pro-psa-abcdef12.webp`,
  kind: 'cover',
  caption: 'Пес у парку',
  author: 'Петро',
  news_slug: 'pro-psa',
  news_title: 'Новина про пса',
})

let ImageArchive: ComponentType<ArchiveProps> | undefined
let Editor: ComponentType<EditorProps> | undefined
let listArchiveImages:
  | ((params: { page: number; limit?: number; q?: string }) => Promise<{ items: ArchiveImage[]; has_more: boolean }>)
  | undefined
let createRoot: (container: Element | DocumentFragment) => Root
let root: Root | undefined
let container: HTMLElement | undefined
let archiveRequests: URL[] = []
let copied: string[] = []

before(async () => {
  const jsdomSpecifier = 'jsdom'
  const jsdom = (await import(jsdomSpecifier)) as {
    JSDOM: new (html?: string, options?: { url?: string }) => { window: DomWindow }
  }
  const win = new jsdom.JSDOM('<!doctype html><html><head></head><body></body></html>', {
    url: 'http://localhost/',
  }).window
  Object.defineProperty(win.navigator, 'clipboard', {
    configurable: true,
    value: {
      writeText: async (text: string) => {
        copied.push(text)
      },
    },
  })
  installDom(win)
  exposeEditorGlobals(win)
  createRoot = (await import('react-dom/client')).createRoot

  ImageArchive = (await import('../src/components/admin/ImageArchive')).default as ComponentType<ArchiveProps>
  Editor = (await import('../src/components/admin/NewsEditorDialog')).default as unknown as ComponentType<EditorProps>
  listArchiveImages = (await import('../src/api/news')).listArchiveImages
})

after(async () => {
  await new Promise<void>((resolve) => setTimeout(resolve, 0))
  if (root) act(() => root!.unmount())
  container?.remove()
  restoreDom()
  moduleInternals._resolveFilename = originalResolveFilename
  moduleInternals._load = originalLoad
})

const originalFetch = globalThis.fetch

afterEach(() => {
  if (root) act(() => root!.unmount())
  container?.remove()
  root = undefined
  container = undefined
  document.body.replaceChildren()
  globalThis.fetch = originalFetch
  archiveRequests = []
  copied = []
})

// mockArchive serves /api/admin/images from pages (by page number) and answers /seo-check.
function mockArchive(pages: Record<number, { items: ArchiveImage[]; has_more: boolean }>): void {
  globalThis.fetch = async (input) => {
    const url = new URL(String(input), 'http://localhost')
    if (url.pathname.endsWith('/seo-check')) {
      return new Response(JSON.stringify({ title_taken: false, meta_description_taken: false, slug_taken: false }))
    }
    assert.equal(url.pathname, '/api/admin/images', `unexpected request ${url}`)
    archiveRequests.push(url)
    const page = Number(url.searchParams.get('page') ?? '1')
    const query = url.searchParams.get('q') ?? ''
    const data = pages[page] ?? { items: [], has_more: false }
    const items = data.items.filter((image) =>
      [image.news_title, image.caption, image.author].some((text) => text.toLowerCase().includes(query.toLowerCase())),
    )

    return new Response(JSON.stringify({ items, page, limit: 24, has_more: data.has_more }), { status: 200 })
  }
}

function mount(node: ReactNode): void {
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
  act(() => {
    root!.render(node)
  })
}

async function settle(ms = 0): Promise<void> {
  if (ms > 0) {
    await act(async () => {
      await new Promise<void>((resolve) => setTimeout(resolve, ms))
    })
  }
  for (let turn = 0; turn < 20; turn += 1) {
    await act(async () => {
      await new Promise<void>((resolve) => setImmediate(resolve))
    })
  }
}

function buttons(label: string | RegExp, scope: ParentNode = document): HTMLButtonElement[] {
  return Array.from(scope.querySelectorAll('button')).filter((button) => {
    const text = `${button.getAttribute('aria-label') ?? ''} ${button.textContent ?? ''}`
    return typeof label === 'string' ? text.includes(label) : label.test(text)
  })
}

function button(label: string | RegExp, scope: ParentNode = document): HTMLButtonElement {
  const found = buttons(label, scope)
  assert.ok(found.length > 0, `expected a «${String(label)}» button in:\n${document.body.innerHTML}`)
  return found[0]
}

function click(element: Element): void {
  act(() => {
    element.dispatchEvent(new window.MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }))
  })
}

function changeInput(input: HTMLInputElement | HTMLTextAreaElement, value: string): void {
  act(() => {
    const prototype =
      input instanceof window.HTMLTextAreaElement ? window.HTMLTextAreaElement.prototype : window.HTMLInputElement.prototype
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

function archiveCards(): HTMLElement[] {
  const list = document.querySelector('[aria-label="Архів зображень"]')
  assert.ok(list, `expected the archive list in:\n${document.body.innerHTML}`)
  return Array.from(list.querySelectorAll('li'))
}

async function mountArchive(props: ArchiveProps = {}): Promise<void> {
  assert.ok(ImageArchive, 'src/components/admin/ImageArchive must default-export the archive')
  const Archive = ImageArchive
  mount(<Archive {...props} />)
  await settle()
}

test('listArchiveImages asks the admin images endpoint with page, limit and query', async () => {
  mockArchive({ 2: { items: [archiveImage()], has_more: true } })
  assert.ok(listArchiveImages, 'src/api/news must export listArchiveImages')

  const page = await listArchiveImages({ page: 2, limit: 12, q: 'кіт' })

  assert.equal(archiveRequests.length, 1)
  assert.equal(archiveRequests[0].searchParams.get('page'), '2')
  assert.equal(archiveRequests[0].searchParams.get('limit'), '12')
  assert.equal(archiveRequests[0].searchParams.get('q'), 'кіт')
  assert.equal(page.has_more, true)
  assert.deepEqual(page.items, [archiveImage()])
})

test('ImageArchive shows each photo with its caption, author and article', async () => {
  mockArchive({ 1: { items: [COVER, archiveImage()], has_more: false } })

  await mountArchive()

  const cards = archiveCards()
  assert.equal(cards.length, 2)
  const image = cards[1].querySelector('img')
  assert.equal(image?.getAttribute('src'), archiveImage().url)
  const text = cards[1].textContent ?? ''
  for (const part of ['Кіт на даху', 'Олена', 'Новина про кота', 'Фото']) {
    assert.ok(text.includes(part), `expected «${part}» in the card: ${text}`)
  }
  assert.ok((cards[0].textContent ?? '').includes('Обкладинка'), 'a cover is labelled as such')
})

test('ImageArchive searches after the editor stops typing', async () => {
  mockArchive({ 1: { items: [COVER, archiveImage()], has_more: false } })
  await mountArchive()

  changeInput(inputById('image-archive-search'), 'Олена')
  await settle(450)

  assert.equal(archiveRequests.at(-1)?.searchParams.get('q'), 'Олена')
  assert.equal(archiveCards().length, 1)
  assert.ok((archiveCards()[0].textContent ?? '').includes('Кіт на даху'))
})

test('ImageArchive says so when nothing is found', async () => {
  mockArchive({ 1: { items: [], has_more: false } })

  await mountArchive()

  assert.match(document.body.textContent ?? '', /Зображень не знайдено/)
})

test('ImageArchive loads the next page on «Показати ще»', async () => {
  mockArchive({
    1: { items: [COVER], has_more: true },
    2: { items: [archiveImage()], has_more: false },
  })
  await mountArchive()

  click(button('Показати ще'))
  await settle()

  assert.equal(archiveRequests.at(-1)?.searchParams.get('page'), '2')
  assert.equal(archiveCards().length, 2, 'the next page is appended')
  assert.equal(buttons('Показати ще').length, 0, 'the last page hides the button')
})

test('ImageArchive copies a photo link', async () => {
  mockArchive({ 1: { items: [archiveImage()], has_more: false } })
  await mountArchive()

  click(button('Копіювати посилання', archiveCards()[0]))
  await settle()

  assert.deepEqual(copied, [archiveImage().url])
  assert.match(archiveCards()[0].textContent ?? '', /Скопійовано/)
})

test('ImageArchive opens a photo large', async () => {
  mockArchive({ 1: { items: [archiveImage()], has_more: false } })
  await mountArchive()

  click(button('Переглянути', archiveCards()[0]))
  await settle()

  const dialog = document.querySelector('[role="dialog"]')
  assert.ok(dialog, `expected a preview dialog in:\n${document.body.innerHTML}`)
  assert.equal(dialog.querySelector('img')?.getAttribute('src'), archiveImage().url)
  assert.ok(buttons('Копіювати посилання', dialog).length > 0, 'the preview can copy the link too')
})

test('ImageArchive is view-only without a picker and picks with one', async () => {
  mockArchive({ 1: { items: [archiveImage()], has_more: false } })
  await mountArchive()
  assert.equal(buttons(/^\s*Вибрати\s*$/).length, 0, 'the admin section only shows and copies')
  assert.equal(buttons(/Видалити/).length, 0, 'an article photo cannot be deleted from the archive')
  act(() => root!.unmount())
  root = undefined

  const picked: ArchiveImage[] = []
  await mountArchive({ onPick: (image) => picked.push(image) })
  click(button(/^\s*Вибрати\s*$/, archiveCards()[0]))

  assert.deepEqual(picked, [archiveImage()])
})

async function mountEditorAndPick(trigger: string, image: ArchiveImage, saved: Record<string, unknown>[]): Promise<void> {
  mockArchive({ 1: { items: [image], has_more: false } })
  assert.ok(Editor, 'NewsEditorDialog must be loaded')
  const Dialog = Editor
  mount(<Dialog onClose={() => {}} onSave={(values) => saved.push(values)} />)

  click(button(trigger))
  await settle()
  click(button(/^\s*Вибрати\s*$/, archiveCards()[0]))
  await settle()
}

function fillRequiredFields(): void {
  changeInput(inputById('news-title'), 'Уряд ухвалив бюджет')
  setEditorHtml(inputById('news-text'), '<p>Повний текст про бюджет</p>')
  changeInput(inputById('news-meta-description'), 'Опис для пошуку')
}

function submitEditor(): void {
  const form = document.querySelector('form')
  assert.ok(form, `expected the editor form in:\n${document.body.innerHTML}`)
  act(() => {
    form.dispatchEvent(new window.Event('submit', { bubbles: true, cancelable: true }))
  })
}

test('NewsEditorDialog takes the cover from the archive with its credits', async () => {
  const saved: Record<string, unknown>[] = []
  await mountEditorAndPick('Вибрати обкладинку з архіву', COVER, saved)

  assert.equal(document.querySelector('[aria-label="Архів зображень"]'), null, 'the picker closes after a pick')
  assert.equal((inputById('news-image') as HTMLInputElement).value, COVER.url)
  assert.equal((inputById('news-image-caption') as HTMLInputElement).value, 'Пес у парку')
  assert.equal((inputById('news-image-author') as HTMLInputElement).value, 'Петро')

  fillRequiredFields()
  submitEditor()
  assert.equal(saved.length, 1, `a valid form must be saved:\n${document.body.innerHTML}`)
  assert.equal(saved[0].cover_url, COVER.url)
})

test('NewsEditorDialog keeps typed cover credits when a cover comes from the archive', async () => {
  const saved: Record<string, unknown>[] = []
  mockArchive({ 1: { items: [COVER], has_more: false } })
  assert.ok(Editor, 'NewsEditorDialog must be loaded')
  const Dialog = Editor
  mount(<Dialog onClose={() => {}} onSave={(values) => saved.push(values)} />)
  changeInput(inputById('news-image-caption'), 'Власний підпис')

  click(button('Вибрати обкладинку з архіву'))
  await settle()
  click(button(/^\s*Вибрати\s*$/, archiveCards()[0]))
  await settle()

  assert.equal((inputById('news-image-caption') as HTMLInputElement).value, 'Власний підпис')
  assert.equal((inputById('news-image-author') as HTMLInputElement).value, 'Петро', 'an empty author is filled')
})

test('NewsEditorDialog adds a photo from the archive with its caption and author', async () => {
  const saved: Record<string, unknown>[] = []
  await mountEditorAndPick('Додати фото з архіву', archiveImage(), saved)

  fillRequiredFields()
  submitEditor()

  assert.equal(saved.length, 1, `a valid form must be saved:\n${document.body.innerHTML}`)
  assert.deepEqual(saved[0].images, [{ url: archiveImage().url, caption: 'Кіт на даху', author: 'Олена' }])
})

// --- File names: the editor names the stored cover and photo files ---

const STORED_COVER = `${CDN}/covers/%D0%9A%D1%96%D1%82.webp`
const STORED_PHOTO = `${CDN}/images/pro-kota-12345678.webp`

function savedArticle(): Record<string, unknown> {
  return {
    id: 'news-1',
    slug: 'news-1',
    category: 'Міжнародні новини',
    title: 'Тестова новина',
    description: 'Короткий опис',
    text: 'Повний текст',
    language: 'ua',
    status: 'draft',
    main_event: false,
    cover_url: STORED_COVER,
    cover_caption: '',
    cover_author: '',
    video: null,
    views: 0,
    published_at: null,
    created_at: '2026-12-10T09:00:00Z',
    updated_at: '2026-12-10T09:00:00Z',
    meta_description: 'SEO опис',
    tags: [],
    images: [{ url: STORED_PHOTO, caption: 'Кіт', author: '' }],
  }
}

function mountEditor(saved: Record<string, unknown>[], article?: Record<string, unknown>): void {
  mockArchive({ 1: { items: [COVER], has_more: false } })
  assert.ok(Editor, 'NewsEditorDialog must be loaded')
  const Dialog = Editor
  mount(<Dialog article={article} onClose={() => {}} onSave={(values) => saved.push(values)} />)
}

function inputByLabel(label: string): HTMLInputElement {
  const input = document.querySelector(`input[aria-label="${label}"]`)
  assert.ok(input, `expected an input labelled «${label}» in:\n${document.body.innerHTML}`)
  return input as HTMLInputElement
}

test('NewsEditorDialog sends the cover file name and shows where it is stored', () => {
  const saved: Record<string, unknown>[] = []
  mountEditor(saved)

  changeInput(inputById('news-image'), 'https://elsewhere.example/cat.jpg')
  changeInput(inputById('news-cover-file-name'), 'Кіт на даху')
  assert.match(document.body.textContent ?? '', /covers\/Кіт на даху\.webp/)
  fillRequiredFields()
  submitEditor()

  assert.equal(saved.length, 1, `a valid form must be saved:\n${document.body.innerHTML}`)
  assert.equal(saved[0].cover_file_name, 'Кіт на даху')
})

test('NewsEditorDialog leaves the file names out when none is typed', () => {
  const saved: Record<string, unknown>[] = []
  mountEditor(saved)

  changeInput(inputById('news-image'), 'https://elsewhere.example/cat.jpg')
  fillRequiredFields()
  submitEditor()

  assert.equal(saved.length, 1)
  assert.equal('cover_file_name' in saved[0], false)
})

test('NewsEditorDialog rejects a file name the server would refuse', () => {
  const saved: Record<string, unknown>[] = []
  mountEditor(saved)

  changeInput(inputById('news-image'), 'https://elsewhere.example/cat.jpg')
  changeInput(inputById('news-cover-file-name'), 'кіт/пес')
  fillRequiredFields()
  submitEditor()

  assert.equal(saved.length, 0)
  assert.match(document.body.textContent ?? '', /Назва файлу не може містити/)
})

test('NewsEditorDialog shows the stored names and sends only a changed one', () => {
  const saved: Record<string, unknown>[] = []
  mountEditor(saved, savedArticle())

  assert.equal((inputById('news-cover-file-name') as HTMLInputElement).value, 'Кіт')
  assert.equal(inputByLabel('Назва файлу фото 1').value, 'pro-kota-12345678')

  submitEditor()
  assert.equal(saved.length, 1, `the unchanged article must be saved:\n${document.body.innerHTML}`)
  assert.equal('cover_file_name' in saved[0], false, 'an unchanged cover name is not sent')
  assert.deepEqual(saved[0].images, [{ url: STORED_PHOTO, caption: 'Кіт', author: '' }])

  changeInput(inputById('news-cover-file-name'), 'Рудий кіт')
  changeInput(inputByLabel('Назва файлу фото 1'), 'Кіт на даху')
  submitEditor()

  assert.equal(saved.length, 2)
  assert.equal(saved[1].cover_file_name, 'Рудий кіт')
  assert.deepEqual(saved[1].images, [{ url: STORED_PHOTO, caption: 'Кіт', author: '', file_name: 'Кіт на даху' }])
})

test('NewsEditorDialog rejects an invalid photo file name', () => {
  const saved: Record<string, unknown>[] = []
  mountEditor(saved, savedArticle())

  changeInput(inputByLabel('Назва файлу фото 1'), '.hidden')
  submitEditor()

  assert.equal(saved.length, 0)
  assert.match(document.body.textContent ?? '', /Назва файлу/)
})

test('NewsEditorDialog forgets the old cover name when another cover is picked', async () => {
  const saved: Record<string, unknown>[] = []
  mountEditor(saved, savedArticle())

  click(button('Вибрати обкладинку з архіву'))
  await settle()
  click(button(/^\s*Вибрати\s*$/, archiveCards()[0]))
  await settle()

  assert.equal((inputById('news-cover-file-name') as HTMLInputElement).value, '',
    'the new cover would otherwise take the old file name')
})
