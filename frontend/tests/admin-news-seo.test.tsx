import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { act } from 'react'
import type { ComponentType, ReactNode } from 'react'
import type { Root } from 'react-dom/client'
import { renderToStaticMarkup } from 'react-dom/server'

import type { Lang } from '../src/i18n/langs'
import type { AdminNews, NewsTranslation } from '../src/types'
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
  'requestAnimationFrame',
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

// New fields are not in the shipped types during RED. Local fixture types keep
// the suite compiling in both states and cast only at the component boundary.
interface ImageFixture {
  url: string
  caption?: string
  author?: string
}

interface TranslationFixture
  extends Omit<NewsTranslation, 'tab_title' | 'meta_description' | 'tags' | 'cover_caption' | 'image_captions'> {
  tab_title?: string
  meta_description?: string
  tags?: string[]
  cover_caption?: string
  image_captions?: string[]
}

type SeoArticle = Omit<AdminNews, 'images' | 'translations'> & {
  images?: ImageFixture[]
  translations?: Partial<Record<Lang, TranslationFixture>>
  meta_description?: string
  tags?: string[]
  cover_caption?: string
  cover_author?: string
  author?: string
}

interface ImageItemFixture {
  id: string
  value: string
  preview: string
  status: 'ready' | 'uploading' | 'error'
  progress: number
  error: string | null
  caption?: string
  author?: string
  fileName?: string
  storedName?: string
}

interface ImagesFieldProps {
  items: ImageItemFixture[]
  error?: string
  onAddFiles: (files: File[]) => void
  onAddLink: (url: string) => boolean | void
  onMove: (id: string, direction: 'up' | 'down') => void
  onRemove: (id: string) => void
  onCaptionChange?: (id: string, value: string) => void
  onAuthorChange?: (id: string, value: string) => void
}

interface TagsFieldProps {
  value: string[]
  onChange: (tags: string[]) => void
  error?: string
}

interface EditorProps {
  article?: SeoArticle
  busy?: boolean
  error?: string | null
  onClose: () => void
  onSave: (values: Record<string, unknown>) => void
}

interface TranslationPanelProps {
  article: SeoArticle
  lang: Lang
  onArticleChange: (article: unknown) => void
}

const TAGS_FIELD_SPECIFIER = '../src/components/admin/NewsTagsField'

const IMAGE_A = 'https://cdn.example.com/images/a-11111111.jpg'
const IMAGE_B = 'https://cdn.example.com/images/a-22222222.png'

let ImagesField: ComponentType<ImagesFieldProps> | undefined
let Editor: ComponentType<EditorProps> | undefined
let TranslationPanel: ComponentType<TranslationPanelProps> | undefined
let createRoot: (container: Element | DocumentFragment) => Root
let root: Root | undefined
let container: HTMLElement | undefined

before(async () => {
  const jsdomSpecifier = 'jsdom'
  const jsdom = (await import(jsdomSpecifier)) as {
    JSDOM: new (html?: string, options?: { url?: string }) => { window: DomWindow }
  }
  installDom(
    new jsdom.JSDOM('<!doctype html><html><head></head><body></body></html>', {
      url: 'http://localhost/',
    }).window,
  )
  exposeEditorGlobals(window)
  createRoot = (await import('react-dom/client')).createRoot

  ImagesField = (await import('../src/components/admin/NewsImagesField')).default as ComponentType<ImagesFieldProps>
  Editor = (await import('../src/components/admin/NewsEditorDialog')).default as unknown as ComponentType<EditorProps>
  TranslationPanel = (await import('../src/components/admin/NewsTranslationPanel')).default as ComponentType<TranslationPanelProps>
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
})

function makeArticle(overrides: Partial<SeoArticle> = {}): SeoArticle {
  return {
    id: 'news-1',
    slug: 'news-1',
    category: 'Міжнародні новини',
    title: 'Тестова новина',
    description: 'Короткий опис новини',
    text: 'Повний текст новини',
    language: 'ua',
    status: 'published',
    main_event: false,
    cover_url: '',
    video: null,
    views: 10,
    published_at: '2026-10-25T11:35:00Z',
    created_at: '2026-10-24T09:00:00Z',
    updated_at: '2026-10-25T11:35:00Z',
    meta_description: 'SEO опис новини',
    tags: ['Космос', 'NASA'],
    cover_caption: 'Обкладинка новини',
    cover_author: 'Автор обкладинки',
    images: [
      { url: IMAGE_A, caption: 'Фото 1', author: 'Автор 1' },
      { url: IMAGE_B, caption: '', author: '' },
    ],
    ...overrides,
  }
}

function makeTranslation(overrides: Partial<TranslationFixture> = {}): TranslationFixture {
  return {
    title: 'Перекладений заголовок',
    tab_title: 'Вкладка RU',
    description: 'Перекладений опис',
    text: 'Перекладений текст',
    meta_description: 'Перекладений SEO опис',
    tags: ['Космос', 'NASA'],
    cover_caption: 'Обкладинка RU',
    video_caption: '',
    image_captions: ['Фото 1 RU', 'Фото 2 RU'],
    status: 'done',
    manual: false,
    error: '',
    updated_at: '2026-10-25T11:35:00Z',
    ...overrides,
  }
}

function attribute(attributes: string, name: string): string | undefined {
  const match = attributes.match(new RegExp(`(?:^|\\s)${name}="([^"]*)"`))

  return match?.[1]
}

function decodeHtml(value: string): string {
  return value
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#x27;/g, "'")
    .replace(/&#39;/g, "'")
    .replace(/&amp;/g, '&')
}

function fields(html: string, tag: 'input' | 'textarea'): string[] {
  return Array.from(html.matchAll(new RegExp(`<${tag}\\b([^>]*)>`, 'g')), (match) => match[1])
}

function fieldById(html: string, id: string): string | undefined {
  return [...fields(html, 'input'), ...fields(html, 'textarea')].find(
    (attributes) => attribute(attributes, 'id') === id,
  )
}

function imageItem(overrides: Partial<ImageItemFixture> = {}): ImageItemFixture {
  return {
    id: 'image-1',
    value: IMAGE_A,
    preview: IMAGE_A,
    status: 'ready',
    progress: 1,
    error: null,
    caption: 'Підпис першого фото',
    author: 'Автор першого фото',
    fileName: '',
    storedName: '',
    ...overrides,
  }
}

function imagesFieldProps(overrides: Partial<ImagesFieldProps> = {}): ImagesFieldProps {
  return {
    items: [],
    onAddFiles: () => {},
    onAddLink: () => true,
    onMove: () => {},
    onRemove: () => {},
    ...overrides,
  }
}

async function renderImagesField(props: ImagesFieldProps): Promise<string> {
  assert.ok(ImagesField, 'NewsImagesField must be loaded')
  const Field = ImagesField
  return renderToStaticMarkup(<Field {...props} />)
}

async function renderEditor(article?: SeoArticle): Promise<string> {
  assert.ok(Editor, 'NewsEditorDialog must be loaded')
  const Dialog = Editor
  return renderToStaticMarkup(
    <Dialog article={article} onClose={() => {}} onSave={() => {}} />,
  )
}

async function loadTagsField(): Promise<ComponentType<TagsFieldProps>> {
  let loaded: Record<string, unknown>
  try {
    loaded = (await import(TAGS_FIELD_SPECIFIER)) as Record<string, unknown>
  } catch (error) {
    assert.fail(
      `expected ${TAGS_FIELD_SPECIFIER} to exist and default-export NewsTagsField, ` +
        `but importing it failed: ${String(error)}`,
    )
    return () => null
  }
  const candidate = loaded.default ?? loaded.NewsTagsField
  assert.equal(
    typeof candidate,
    'function',
    'NewsTagsField must default-export a component from src/components/admin/NewsTagsField',
  )
  return candidate as ComponentType<TagsFieldProps>
}

function mount(node: ReactNode): void {
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
  act(() => {
    root!.render(node)
  })
}

function inputById(id: string): HTMLInputElement | HTMLTextAreaElement {
  const element = document.getElementById(id)

  assert.ok(element, `expected #${id} in:\n${document.body.innerHTML}`)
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

function pressKey(input: Element, key: string): void {
  act(() => {
    input.dispatchEvent(new window.KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }))
  })
}

function click(element: Element): void {
  act(() => {
    element.dispatchEvent(
      new window.MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }),
    )
  })
}

async function settle(): Promise<void> {
  for (let turn = 0; turn < 20; turn += 1) {
    await act(async () => {
      await new Promise<void>((resolve) => setImmediate(resolve))
    })
  }
}

test('NewsEditorDialog renders the SEO description with a counter and the required hint', async () => {
  const html = await renderEditor(makeArticle())
  // A textarea renders its value as content, not as an attribute.
  const meta = html.match(/<textarea\b[^>]*id="news-meta-description"[^>]*>([\s\S]*?)<\/textarea>/)

  assert.ok(meta, `expected a textarea#news-meta-description in:\n${html}`)
  assert.equal(decodeHtml(meta[1]), 'SEO опис новини')
  assert.ok(html.includes('Обов&#x27;язковий для публікації'), `expected the required hint in:\n${html}`)
  assert.match(html, /\d+\s*\/\s*\d+/, `expected a character counter in:\n${html}`)
})

test('NewsEditorDialog renders the cover caption and photo author under the cover URL', async () => {
  const html = await renderEditor(makeArticle())
  const caption = fieldById(html, 'news-image-caption')
  const author = fieldById(html, 'news-image-author')

  assert.ok(caption, `expected #news-image-caption in:\n${html}`)
  assert.ok(author, `expected #news-image-author in:\n${html}`)
  assert.equal(decodeHtml(attribute(caption, 'value') ?? ''), 'Обкладинка новини')
  assert.equal(decodeHtml(attribute(author, 'value') ?? ''), 'Автор обкладинки')
})

test('NewsImagesField renders caption and author inputs for each image', async () => {
  const html = await renderImagesField(
    imagesFieldProps({
      items: [
        imageItem({ id: 'image-1' }),
        imageItem({
          id: 'image-2',
          value: IMAGE_B,
          preview: IMAGE_B,
          caption: 'Підпис другого фото',
          author: 'Автор другого фото',
        }),
      ],
    }),
  )
  const values = [...fields(html, 'input'), ...fields(html, 'textarea')]
    .map((attributes) => decodeHtml(attribute(attributes, 'value') ?? ''))
    .filter(Boolean)

  for (const expected of [
    'Підпис першого фото',
    'Автор першого фото',
    'Підпис другого фото',
    'Автор другого фото',
  ]) {
    assert.ok(values.includes(expected), `expected an input with value «${expected}» in:\n${html}`)
  }
  assert.ok(html.includes('Підпис'), `expected the «Підпис» label in:\n${html}`)
  assert.ok(html.includes('Автор'), `expected the «Автор» label in:\n${html}`)
})

test('NewsTagsField shows the current tags and an #news-tags input', async () => {
  const TagsField = await loadTagsField()
  const html = renderToStaticMarkup(
    <TagsField value={['Космос', 'NASA']} onChange={() => {}} />,
  )

  assert.ok(fieldById(html, 'news-tags'), `expected an input#news-tags in:\n${html}`)
  for (const tag of ['Космос', 'NASA']) {
    assert.ok(html.includes(tag), `expected the tag «${tag}» as a chip in:\n${html}`)
  }
})

test('NewsTagsField adds a tag on Enter and on comma', async () => {
  const TagsField = await loadTagsField()
  const changes: string[][] = []
  mount(<TagsField value={[]} onChange={(tags) => changes.push(tags)} />)

  changeInput(inputById('news-tags'), 'Космос')
  pressKey(inputById('news-tags'), 'Enter')
  assert.deepEqual(changes.at(-1), ['Космос'], 'Enter must add the typed tag')

  changeInput(inputById('news-tags'), 'NASA')
  pressKey(inputById('news-tags'), ',')
  assert.deepEqual(changes.at(-1), ['NASA'], 'a comma must add the typed tag')
})

test('NewsTagsField removes a chip', async () => {
  const TagsField = await loadTagsField()
  const changes: string[][] = []
  mount(
    <TagsField
      value={['Космос', 'NASA']}
      onChange={(tags) => changes.push(tags)}
    />,
  )

  const buttons = Array.from(container?.querySelectorAll('button') ?? [])
  const labelled = buttons.filter((button) =>
    /Видалити|Remove|×|✕/.test(`${button.getAttribute('aria-label') ?? ''}${button.textContent ?? ''}`),
  )
  const removeButtons = labelled.length > 0 ? labelled : buttons

  assert.ok(removeButtons.length > 0, `expected a remove button per tag in:\n${document.body.innerHTML}`)
  click(removeButtons[0])
  assert.deepEqual(changes.at(-1), ['NASA'], 'clicking a chip must remove that tag')
})

test('NewsEditorDialog saves SEO fields and images as objects with captions and authors', async () => {
  assert.ok(Editor, 'NewsEditorDialog must be loaded')
  const Dialog = Editor
  const saved: Record<string, unknown>[] = []
  mount(
    <Dialog
      article={makeArticle()}
      onClose={() => {}}
      onSave={(values) => saved.push(values)}
    />,
  )

  changeInput(inputById('news-meta-description'), 'Новий SEO опис')
  changeInput(inputById('news-image-caption'), 'Нова обкладинка')

  const form = document.querySelector('form')
  assert.ok(form, `expected the editor form in:\n${document.body.innerHTML}`)
  act(() => {
    form.dispatchEvent(new window.Event('submit', { bubbles: true, cancelable: true }))
  })

  assert.equal(saved.length, 1, 'a valid form must call onSave exactly once')
  const payload = saved[0]
  assert.equal(payload.meta_description, 'Новий SEO опис')
  assert.deepEqual(payload.tags, ['Космос', 'NASA'])
  assert.equal(payload.cover_caption, 'Нова обкладинка')
  assert.equal(payload.cover_author, 'Автор обкладинки')
  assert.deepEqual(payload.images, [
    { url: IMAGE_A, caption: 'Фото 1', author: 'Автор 1' },
    { url: IMAGE_B, caption: '', author: '' },
  ])
})

test('NewsEditorDialog edits the optional author after the source link', () => {
  const saved: Record<string, unknown>[] = []
  mountEditor(makeArticle({ author: 'Олена Петренко' }), saved)

  const author = inputById('news-author') as HTMLInputElement
  assert.equal(author.value, 'Олена Петренко')
  assert.equal(author.required, false)
  assert.equal(author.placeholder, "Ім'я автора (необов'язково)")
  assert.equal(document.querySelector('label[for="news-author"]')?.textContent, 'АВТОР')
  assert.equal(inputById('news-source').getAttribute('placeholder'), 'Назва видання')
  assert.ok(
    inputById('news-source-url').compareDocumentPosition(author) & window.Node.DOCUMENT_POSITION_FOLLOWING,
    'expected the author after the source link',
  )

  changeInput(author, 'Іван Франко')
  submitEditor()
  assert.equal(saved.at(-1)?.author, 'Іван Франко')

  changeInput(author, '')
  submitEditor()
  assert.equal(saved.length, 2, 'the author is optional')
  assert.equal(saved.at(-1)?.author, '')

  changeInput(author, 'ж'.repeat(101))
  submitEditor()
  assert.equal(saved.length, 2, 'a too long author must not be saved')
  assert.ok(document.body.textContent?.includes("Ім'я автора має бути не довшим за 100 символів."))
})

test('NewsTranslationPanel shows and saves the translated SEO fields and captions', async () => {
  assert.ok(TranslationPanel, 'NewsTranslationPanel must be loaded')
  const Panel = TranslationPanel
  const translation = makeTranslation()
  const article = makeArticle({ translations: { ru: translation } })
  const changed: unknown[] = []
  let requestBody: Record<string, unknown> | undefined

  globalThis.fetch = async (input, init) => {
    assert.equal(String(input), '/api/admin/news/news-1/translations/ru')
    requestBody = JSON.parse(String(init?.body)) as Record<string, unknown>
    return new Response(JSON.stringify(article), { status: 200 })
  }

  mount(<Panel article={article} lang="ru" onArticleChange={(next) => changed.push(next)} />)

  const description = document.querySelector('[id*="meta-description"]')
  const tags = document.querySelector('[id*="tags"]')
  const cover = document.querySelector('[id*="image-caption"]')
  const captions = document.querySelectorAll('[id*="image-captions"], [id*="image-caption-"]')

  assert.ok(description, `expected the translated SEO description field in:\n${document.body.innerHTML}`)
  assert.ok(tags, `expected the translated tags field in:\n${document.body.innerHTML}`)
  assert.ok(cover, `expected the translated cover caption field in:\n${document.body.innerHTML}`)
  assert.ok(captions.length > 0, `expected translated caption fields in:\n${document.body.innerHTML}`)
  assert.ok(
    (description as HTMLInputElement).value.includes(translation.meta_description ?? ''),
    'the translated SEO description must be prefilled',
  )

  changeInput(description as HTMLInputElement, 'Новий перекладений SEO опис')
  const save = Array.from(document.querySelectorAll('button')).find((button) =>
    (button.textContent ?? '').includes('Зберегти переклад'),
  )
  assert.ok(save, `expected the save button in:\n${document.body.innerHTML}`)
  click(save)
  await settle()

  assert.ok(requestBody, 'saving a translation must send a PUT request')
  assert.equal(requestBody.meta_description, 'Новий перекладений SEO опис')
  assert.deepEqual(requestBody.tags, ['Космос', 'NASA'])
  assert.equal(requestBody.cover_caption, 'Обкладинка RU')
  assert.deepEqual(requestBody.image_captions, ['Фото 1 RU', 'Фото 2 RU'])
  assert.equal(changed.length, 1, 'the panel must report the updated article')
})

// --- Article link (slug): set by the editor, derived from the title by default ---

const SEO_CHECK_DELAY_MS = 450

interface SeoCheckRequest {
  title?: string
  slug?: string
  new_slug?: string
}

// mockSeoCheck answers the editor's /seo-check requests and records their bodies.
function mockSeoCheck(
  slugTaken: (newSlug: string) => boolean,
  duplicates: { title?: boolean; meta?: boolean } = {},
): SeoCheckRequest[] {
  const requests: SeoCheckRequest[] = []
  globalThis.fetch = async (input, init) => {
    assert.ok(String(input).endsWith('/seo-check'), `unexpected request ${String(input)}`)
    const body = JSON.parse(String(init?.body)) as SeoCheckRequest
    requests.push(body)
    return new Response(
      JSON.stringify({
        title_taken: Boolean(duplicates.title),
        meta_description_taken: Boolean(duplicates.meta),
        slug_taken: slugTaken(body.new_slug ?? ''),
      }),
      { status: 200 },
    )
  }

  return requests
}

async function waitForSeoCheck(): Promise<void> {
  await act(async () => {
    await new Promise<void>((resolve) => setTimeout(resolve, SEO_CHECK_DELAY_MS))
  })
  await settle()
}

function submitEditor(): void {
  const form = document.querySelector('form')
  assert.ok(form, `expected the editor form in:\n${document.body.innerHTML}`)
  act(() => {
    form.dispatchEvent(new window.Event('submit', { bubbles: true, cancelable: true }))
  })
}

function mountEditor(article: SeoArticle | undefined, saved: Record<string, unknown>[]): void {
  assert.ok(Editor, 'NewsEditorDialog must be loaded')
  const Dialog = Editor
  mount(<Dialog article={article} onClose={() => {}} onSave={(values) => saved.push(values)} />)
}

// Radix Select opens with the keyboard and closes when an option is clicked:
// opening with the keyboard leaves pointerType unset, so click triggers handleSelect.
function selectStatus(text: 'Чернетка' | 'Опубліковано'): void {
  const trigger = document.getElementById('news-status')

  assert.ok(trigger, 'expected the status select #news-status')
  act(() => {
    trigger.focus()
    trigger.dispatchEvent(
      new window.KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }),
    )
  })
  const option = Array.from(document.querySelectorAll('[role="option"]')).find(
    (candidate) => (candidate.textContent ?? '').trim() === text,
  )

  assert.ok(option, `expected the «${text}» status option`)
  click(option)
}

function seoChecklist(): string {
  const section = document.querySelector('section[aria-label="SEO-перевірка"]')

  assert.ok(section, 'expected the «SEO-перевірка» section')
  return section.textContent ?? ''
}

test('NewsEditorDialog shows the slug derived from the title as the placeholder of an empty field', async () => {
  mockSeoCheck(() => false)
  mountEditor(undefined, [])

  const slug = inputById('news-slug') as HTMLInputElement
  assert.equal(slug.value, '', 'a new article starts with an empty link')

  changeInput(inputById('news-title'), 'Бюджет 2026 ухвалено')

  assert.equal(slug.placeholder, 'biudzhet-ukhvaleno', 'the placeholder previews the link the server derives')
})

test('NewsEditorDialog prefills the current slug of an edited article', async () => {
  mockSeoCheck(() => false)
  mountEditor(makeArticle({ slug: 'testova-novyna' }), [])

  assert.equal((inputById('news-slug') as HTMLInputElement).value, 'testova-novyna')
})

test('NewsEditorDialog saves the typed slug, or an empty one to derive it from the title', async () => {
  mockSeoCheck(() => false)
  const saved: Record<string, unknown>[] = []
  mountEditor(undefined, saved)
  changeInput(inputById('news-title'), 'Уряд ухвалив бюджет')
  setEditorHtml(inputById('news-text'), '<p>Повний текст про бюджет</p>')
  changeInput(inputById('news-meta-description'), 'Опис для пошуку')

  submitEditor()
  assert.equal(saved.length, 1, `a valid form must be saved:\n${document.body.innerHTML}`)
  assert.equal(saved[0].slug, '', 'an empty field lets the server derive the link')

  changeInput(inputById('news-slug'), '  biudzhet-uriadu  ')
  submitEditor()
  assert.equal(saved.length, 2)
  assert.equal(saved[1].slug, 'biudzhet-uriadu')
})

test('NewsEditorDialog rejects a slug with digits or symbols before saving', async () => {
  mockSeoCheck(() => false)
  const saved: Record<string, unknown>[] = []
  mountEditor(makeArticle(), saved)

  changeInput(inputById('news-slug'), 'biudzhet-2026?a=b')
  submitEditor()

  assert.equal(saved.length, 0, 'an invalid link must not be saved')
  const slug = inputById('news-slug')
  assert.equal(slug.getAttribute('aria-invalid'), 'true')
  assert.match(
    document.body.textContent ?? '',
    /Лише малі латинські літери a-z.*без цифр/,
    'the error must explain that only letters and dashes are allowed',
  )
})

test('NewsEditorDialog keeps an unchanged legacy slug with digits', async () => {
  mockSeoCheck(() => false)
  const saved: Record<string, unknown>[] = []
  mountEditor(makeArticle({ slug: 'biudzhet-2026' }), saved)

  submitEditor()

  assert.equal(saved.length, 1, `an untouched old link must not block saving:\n${document.body.innerHTML}`)
  assert.equal(saved[0].slug, 'biudzhet-2026')
})

test('NewsEditorDialog asks the server about the slug and blocks a taken one', async () => {
  const requests = mockSeoCheck((newSlug) => newSlug === 'zainiatyi')
  const saved: Record<string, unknown>[] = []
  mountEditor(makeArticle({ slug: 'testova-novyna' }), saved)

  changeInput(inputById('news-slug'), 'zainiatyi')
  await waitForSeoCheck()

  const last = requests.at(-1)
  assert.ok(last, 'the editor must ask the server about the link')
  assert.equal(last.slug, 'testova-novyna', 'the edited article is not compared with itself')
  assert.equal(last.new_slug, 'zainiatyi')
  assert.match(document.body.textContent ?? '', /Таке посилання вже є/)

  submitEditor()
  assert.equal(saved.length, 0, 'a taken link must block saving')
})

test('NewsEditorDialog checks the derived slug of a new article', async () => {
  const requests = mockSeoCheck(() => false)
  mountEditor(undefined, [])

  changeInput(inputById('news-title'), 'Уряд ухвалив бюджет')
  await waitForSeoCheck()

  assert.equal(requests.at(-1)?.new_slug, 'uriad-ukhvalyv-biudzhet', 'an empty field is checked as the derived link')
})

test('NewsEditorDialog warns when the slug has no keyword from the start of the page', async () => {
  mockSeoCheck(() => false)
  const saved: Record<string, unknown>[] = []
  mountEditor(makeArticle({ title: 'Уряд ухвалив бюджет', slug: 'biudzhet-uriadu' }), saved)
  const warning = /ключов/i

  assert.doesNotMatch(document.body.textContent ?? '', warning, 'a slug word from the title needs no warning')

  changeInput(inputById('news-slug'), 'sportyvni-podii')
  assert.match(document.body.textContent ?? '', warning)

  submitEditor()
  assert.equal(saved.length, 1, 'the keyword rule is advice and must not block saving')
})

test('NewsEditorDialog saves the tab title field', async () => {
  assert.ok(Editor, 'NewsEditorDialog must be loaded')
  const Dialog = Editor
  const saved: Record<string, unknown>[] = []
  mount(
    <Dialog
      article={makeArticle()}
      onClose={() => {}}
      onSave={(values) => saved.push(values)}
    />,
  )

  changeInput(inputById('news-tab-title'), 'Своя вкладка статті')
  const form = document.querySelector('form')
  assert.ok(form, `expected the editor form in:\n${document.body.innerHTML}`)
  act(() => {
    form.dispatchEvent(new window.Event('submit', { bubbles: true, cancelable: true }))
  })

  assert.equal(saved.length, 1, 'a valid form must call onSave exactly once')
  assert.equal(saved[0].tab_title, 'Своя вкладка статті')
})

test('NewsTranslationPanel shows and saves the translated tab title', async () => {
  assert.ok(TranslationPanel, 'NewsTranslationPanel must be loaded')
  const Panel = TranslationPanel
  const translation = makeTranslation()
  const article = makeArticle({ translations: { ru: translation } })
  let requestBody: Record<string, unknown> | undefined

  globalThis.fetch = async (input, init) => {
    assert.equal(String(input), '/api/admin/news/news-1/translations/ru')
    requestBody = JSON.parse(String(init?.body)) as Record<string, unknown>
    return new Response(JSON.stringify(article), { status: 200 })
  }

  mount(<Panel article={article} lang="ru" onArticleChange={() => {}} />)

  const tabTitle = document.querySelector('[id$="tab-title"]') as HTMLInputElement | null
  assert.ok(tabTitle, `expected the translated tab title field in:\n${document.body.innerHTML}`)
  assert.equal(tabTitle.value, 'Вкладка RU')
  assert.equal(tabTitle.maxLength, 240, 'HTML maxLength counts UTF-16 units, not runes')

  changeInput(tabTitle, 'Нова вкладка RU')
  const save = Array.from(document.querySelectorAll('button')).find((button) =>
    (button.textContent ?? '').includes('Зберегти переклад'),
  )
  assert.ok(save, `expected the save button in:\n${document.body.innerHTML}`)
  click(save)
  await settle()

  assert.ok(requestBody, 'saving a translation must send a PUT request')
  assert.equal(requestBody.tab_title, 'Нова вкладка RU')
})

// --- Draft and published SEO eligibility ---

test('NewsEditorDialog saves a draft with duplicate SEO title and description', async () => {
  mockSeoCheck(() => false, { title: true, meta: true })
  const saved: Record<string, unknown>[] = []
  mountEditor(undefined, saved)

  changeInput(inputById('news-title'), 'Дублюючий заголовок')
  changeInput(inputById('news-meta-description'), 'Дублюючий SEO опис')
  await waitForSeoCheck()

  const checklist = seoChecklist()
  assert.match(checklist, /Такий заголовок уже є в іншій новині/, 'the duplicate title must still be reported')
  assert.match(checklist, /Такий SEO-опис уже є в іншій новині/, 'the duplicate description must still be reported')
  assert.doesNotMatch(checklist, /Публікацію заблоковано/, 'duplicates must not block a draft')

  submitEditor()

  assert.equal(saved.length, 1, `a draft with duplicate SEO must still be saved:\n${document.body.innerHTML}`)
  assert.equal(saved[0].status, 'draft')
  assert.equal(saved[0].meta_description, 'Дублюючий SEO опис')
})

test('NewsEditorDialog blocks a published article with duplicate SEO title and description', async () => {
  mockSeoCheck(() => false, { title: true, meta: true })
  const saved: Record<string, unknown>[] = []
  mountEditor(makeArticle({ status: 'published' }), saved)

  changeInput(inputById('news-title'), 'Дублюючий заголовок')
  changeInput(inputById('news-meta-description'), 'Дублюючий SEO опис')
  await waitForSeoCheck()

  assert.match(
    seoChecklist(),
    /Публікацію заблоковано/,
    'duplicate SEO must block a published article',
  )
  assert.equal(
    (document.querySelector('button[type="submit"]') as HTMLButtonElement | null)?.disabled,
    true,
    'the submit button must be disabled while SEO duplicates block publishing',
  )

  submitEditor()
  assert.equal(saved.length, 0, 'a published article with duplicate SEO must not be saved')
})

test('NewsEditorDialog toggles the SEO blocking message when switching between draft and published', async () => {
  mockSeoCheck(() => false, { title: true })
  const saved: Record<string, unknown>[] = []
  mountEditor(undefined, saved)

  changeInput(inputById('news-title'), 'Дублюючий заголовок')
  await waitForSeoCheck()
  assert.doesNotMatch(seoChecklist(), /Публікацію заблоковано/, 'a draft is not blocked by a taken title')

  selectStatus('Опубліковано')
  assert.match(seoChecklist(), /Публікацію заблоковано/, 'publishing must be blocked by a taken title')
  submitEditor()
  assert.equal(saved.length, 0, 'a taken title must block publishing')

  selectStatus('Чернетка')
  assert.doesNotMatch(seoChecklist(), /Публікацію заблоковано/, 'returning to draft clears the block')
  submitEditor()
  assert.equal(saved.length, 1, `a draft must still save:\n${document.body.innerHTML}`)
  assert.equal(saved[0].status, 'draft')
})

test('NewsEditorDialog still blocks a taken slug for a draft', async () => {
  const requests = mockSeoCheck((newSlug) => newSlug === 'zainiatyi')
  const saved: Record<string, unknown>[] = []
  mountEditor(undefined, saved)

  changeInput(inputById('news-title'), 'Нова новина')
  changeInput(inputById('news-slug'), 'zainiatyi')
  await waitForSeoCheck()

  assert.ok(requests.some((request) => request.new_slug === 'zainiatyi'), 'the slug must be checked')
  assert.match(document.body.textContent ?? '', /Таке посилання вже є/)
  submitEditor()
  assert.equal(saved.length, 0, 'a taken link must block saving for a draft too')
})
