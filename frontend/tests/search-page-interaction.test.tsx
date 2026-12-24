import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import type { ReactElement, ReactNode } from 'react'

import type NewsCardComponent from '../src/components/NewsCard'
import type { PublicNews } from '../src/api/news'
import { DICTIONARIES } from '../src/i18n/dictionaries'
import type { Lang } from '../src/i18n/langs'
import type { Article } from '../src/types'

// Compiled src modules import through the '@/...' alias; Node needs it resolved
// at runtime, exactly like the other frontend tests do.
interface ModuleInternals {
  _resolveFilename: (
    request: string,
    parent?: unknown,
    isMain?: boolean,
    options?: unknown,
  ) => string
}

const moduleInternals = Module as unknown as ModuleInternals
const originalResolveFilename = moduleInternals._resolveFilename
const compiledSrcRoot = path.resolve(__dirname, '..', 'src')

moduleInternals._resolveFilename = function resolveAlias(request, ...rest) {
  const target = request.startsWith('@/') ? path.join(compiledSrcRoot, request.slice(2)) : request

  return originalResolveFilename.call(moduleInternals, target, ...rest)
}

// ---------------------------------------------------------------------------
// Minimal component driver (same approach as tests/category-news-hook.test.ts).
//
// The repository has no DOM renderer (no jsdom, no react-test-renderer), so the
// real Search component is executed against React-compatible hook slots served
// by a local `react` module and a router whose `useSearchParams` is driven from
// here. The component itself, the API client and all collaborators are the real
// compiled sources; only the dispatcher and the URL are local. The returned
// element tree is inspected, and real NewsCards are statically rendered when a
// result link must be checked.
// ---------------------------------------------------------------------------

type SetState<S> = (next: S | ((previous: S) => S)) => void

// The site's default language; useContext falls back to it outside a driver
// render (for example when a card is rendered to static markup).
const DEFAULT_LANG: Lang = 'ua'

interface StateSlot {
  kind: 'state'
  value: unknown
  setter: (next: unknown) => void
}

interface EffectSlot {
  kind: 'effect'
  effect: () => void | (() => void)
  deps?: readonly unknown[]
  cleanup?: () => void
}

type Slot = StateSlot | EffectSlot

function sameDeps(
  previous: readonly unknown[] | undefined,
  next: readonly unknown[] | undefined,
): boolean {
  if (!previous || !next) return false

  return (
    previous.length === next.length && previous.every((value, index) => Object.is(value, next[index]))
  )
}

let activeDriver: Driver | null = null

function setActiveDriver(driver: Driver | null): void {
  activeDriver = driver
}

function requireDriver(): Driver {
  assert.ok(activeDriver, 'a hook was called outside of the component driver render')
  return activeDriver
}

class Driver {
  private readonly slots: Slot[] = []
  private cursor = 0
  private pendingEffects: number[] = []
  dirty = true
  result: ReactElement | null = null
  params: URLSearchParams
  lang: Lang = DEFAULT_LANG
  replaceCalls: Array<{ params: URLSearchParams; replace: boolean | undefined }> = []

  constructor(
    private readonly component: () => ReactElement,
    initialQuery: string,
  ) {
    this.params = new URLSearchParams(initialQuery === '' ? {} : { q: initialQuery })
  }

  get hasPendingEffects(): boolean {
    return this.pendingEffects.length > 0
  }

  /** Simulates a different LanguageLayout value without a DOM renderer. */
  setLang(lang: Lang): void {
    this.lang = lang
    this.dirty = true
  }

  useContext(): Lang {
    return this.lang
  }

  render(): void {
    this.cursor = 0
    this.pendingEffects = []
    this.dirty = false
    setActiveDriver(this)
    try {
      this.result = this.component()
    } finally {
      setActiveDriver(null)
    }
  }

  commitEffects(): void {
    const indexes = this.pendingEffects
    this.pendingEffects = []

    for (const index of indexes) {
      const slot = this.slots[index] as EffectSlot
      if (slot.cleanup) slot.cleanup()

      const cleanup = slot.effect()
      slot.cleanup = typeof cleanup === 'function' ? cleanup : undefined
    }
  }

  useState<S>(initial: S | (() => S)): [S, SetState<S>] {
    const index = this.cursor
    this.cursor += 1
    let slot = this.slots[index]

    if (!slot || slot.kind !== 'state') {
      const value = typeof initial === 'function' ? (initial as () => S)() : initial
      const created: StateSlot = {
        kind: 'state',
        value,
        setter: (next) => {
          created.value =
            typeof next === 'function' ? (next as (previous: unknown) => unknown)(created.value) : next
          this.dirty = true
        },
      }
      this.slots[index] = created
      slot = created
    }

    const stateSlot = slot as StateSlot

    return [stateSlot.value as S, stateSlot.setter as SetState<S>]
  }

  useEffect(effect: () => void | (() => void), deps?: readonly unknown[]): void {
    const index = this.cursor
    this.cursor += 1
    const existing = this.slots[index]

    if (existing && existing.kind === 'effect' && sameDeps(existing.deps, deps)) return

    const slot: EffectSlot = {
      kind: 'effect',
      effect,
      deps: deps ? [...deps] : undefined,
      cleanup: existing && existing.kind === 'effect' ? existing.cleanup : undefined,
    }
    this.slots[index] = slot
    this.pendingEffects.push(index)
  }

  useSearchParams(): [URLSearchParams, (next: Record<string, string>, opts?: { replace?: boolean }) => void] {
    const current = this.params
    const setParams = (next: Record<string, string>, opts?: { replace?: boolean }) => {
      this.params = new URLSearchParams(next)
      this.replaceCalls.push({ params: this.params, replace: opts?.replace })
      this.dirty = true
    }

    return [current, setParams]
  }
}

interface ModuleLoader {
  _load: (request: string, parent?: unknown, isMain?: boolean) => unknown
}

const moduleLoader = Module as unknown as ModuleLoader
const originalLoad = moduleLoader._load

moduleLoader._load = function loadIntercepted(request, parent, isMain) {
  if (request !== 'react' && request !== 'react-router') {
    return originalLoad.call(moduleLoader, request, parent, isMain)
  }

  const real = originalLoad.call(moduleLoader, request, parent, isMain) as Record<string, unknown>
  const runtime = { ...real }

  if (request === 'react') {
    runtime.createContext = <T,>(defaultValue: T): { _currentValue: T } => ({
      _currentValue: defaultValue,
    })
    runtime.useState = <S,>(initial: S | (() => S)): [S, SetState<S>] =>
      requireDriver().useState(initial)
    runtime.useEffect = (effect: () => void | (() => void), deps?: readonly unknown[]) =>
      requireDriver().useEffect(effect, deps)
    runtime.useContext = () => activeDriver?.useContext() ?? DEFAULT_LANG
  } else {
    runtime.useSearchParams = () => requireDriver().useSearchParams()
  }

  return runtime
}

type SearchComponent = () => ReactElement
let Search: SearchComponent | undefined
let NewsCard: typeof NewsCardComponent

const originalWindowDescriptor = Object.getOwnPropertyDescriptor(globalThis, 'window')
const originalDocumentDescriptor = Object.getOwnPropertyDescriptor(globalThis, 'document')

before(() => {
  Object.defineProperty(globalThis, 'window', {
    value: { scrollTo: () => undefined },
    configurable: true,
    writable: true,
  })
  Object.defineProperty(globalThis, 'document', {
    value: { title: '' },
    configurable: true,
    writable: true,
  })
})

before(async () => {
  // Loaded dynamically so the alias and loader hooks are installed first.
  // NewsCard reaches src/i18n/hooks, so it must bind to the stubbed useContext.
  const cardModule = (await import('../src/components/NewsCard')) as {
    default: typeof NewsCardComponent
  }
  NewsCard = cardModule.default
  const pageModule = (await import('../src/pages/Search')) as { default: SearchComponent }
  Search = pageModule.default
})

after(() => {
  moduleInternals._resolveFilename = originalResolveFilename
  moduleLoader._load = originalLoad

  for (const [name, descriptor] of [
    ['window', originalWindowDescriptor],
    ['document', originalDocumentDescriptor],
  ] as const) {
    if (descriptor) Object.defineProperty(globalThis, name, descriptor)
    else delete (globalThis as Record<string, unknown>)[name]
  }
})

async function settle(driver: Driver): Promise<void> {
  let idleTurns = 0

  for (let turn = 0; turn < 300; turn += 1) {
    if (driver.dirty) {
      driver.render()
      idleTurns = 0
      continue
    }

    if (driver.hasPendingEffects) {
      driver.commitEffects()
      idleTurns = 0
      continue
    }

    await new Promise<void>((resolve) => {
      setImmediate(resolve)
    })
    idleTurns += 1
    if (idleTurns >= 3) return
  }

  assert.fail('the Search component never settled')
}

async function mount(initialQuery = ''): Promise<Driver> {
  assert.ok(Search, 'src/pages/Search must have a default export')
  const driver = new Driver(Search, initialQuery)
  await settle(driver)

  return driver
}

function propsOf(element: ReactElement): Record<string, unknown> {
  return element.props as Record<string, unknown>
}

function isElement(node: unknown): node is ReactElement {
  return typeof node === 'object' && node !== null && '$$typeof' in node
}

function findAll(node: ReactNode, predicate: (element: ReactElement) => boolean): ReactElement[] {
  const found: ReactElement[] = []
  const visit = (current: ReactNode): void => {
    if (Array.isArray(current)) {
      current.forEach(visit)
      return
    }
    if (!isElement(current)) return
    if (predicate(current)) found.push(current)
    visit(propsOf(current).children as ReactNode)
  }

  visit(node)
  return found
}

function textOf(node: ReactNode): string {
  if (node === null || node === undefined || typeof node === 'boolean') return ''
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(textOf).filter(Boolean).join(' ')
  if (isElement(node)) return textOf(propsOf(node).children as ReactNode)

  return ''
}

function searchInput(driver: Driver): ReactElement {
  const inputs = findAll(
    driver.result as ReactNode,
    (element) => element.type === 'input' && propsOf(element).type === 'search',
  )
  assert.equal(inputs.length, 1, 'expected exactly one search input on the page')

  return inputs[0]
}

function resultsText(driver: Driver): string {
  const regions = findAll(
    driver.result as ReactNode,
    (element) => propsOf(element)['aria-live'] === 'polite',
  )
  assert.equal(regions.length, 1, 'expected one live results region')

  return textOf(propsOf(regions[0]).children as ReactNode)
}

function typeQuery(driver: Driver, value: string): void {
  const onChange = propsOf(searchInput(driver)).onChange as (event: { target: { value: string } }) => void
  onChange({ target: { value } })
}

function makeItem(overrides: Partial<PublicNews> = {}): PublicNews {
  return {
    slug: 'test-slug',
    category: 'Міжнародні новини',
    title: 'Тестова новина',
    description: 'Короткий опис',
    cover_url: '',
    main_event: false,
    views: 0,
    published_at: null,
    ...overrides,
  }
}

function listResponse(items: PublicNews[]): { items: PublicNews[]; page: number; limit: number } {
  return { items, page: 1, limit: 20 }
}

interface PendingRequest {
  url: string
  init?: RequestInit
  respond: (body: unknown, status?: number) => void
  fail: (error: unknown) => void
}

const originalFetch = globalThis.fetch
let requests: PendingRequest[] = []

function installFetch(): void {
  requests = []
  globalThis.fetch = (input, init) =>
    new Promise<Response>((resolve, reject) => {
      requests.push({
        url: String(input),
        init,
        respond: (body, status = 200) => resolve(new Response(JSON.stringify(body), { status })),
        fail: reject,
      })
      init?.signal?.addEventListener('abort', () => reject(new Error('AbortError')))
    })
}

async function waitFor(predicate: () => boolean, label: string, timeoutMs = 2000): Promise<void> {
  const deadline = Date.now() + timeoutMs

  while (!predicate()) {
    assert.ok(Date.now() < deadline, `timed out waiting for ${label}`)
    await new Promise<void>((resolve) => {
      setTimeout(resolve, 10)
    })
  }
}

afterEach(() => {
  for (const request of requests) request.fail(new Error('test finished'))
  requests = []
  globalThis.fetch = originalFetch
  Object.defineProperty(globalThis, 'document', {
    value: { title: '' },
    configurable: true,
    writable: true,
  })
})

test('Search sets the document title and never searches for an empty query', async () => {
  installFetch()
  const driver = await mount()

  assert.equal(document.title, 'Пошук — МАНДАТ')
  assert.equal(findAll(driver.result as ReactNode, (element) => propsOf(element).role === 'status').length, 0)
  await new Promise<void>((resolve) => {
    setTimeout(resolve, 400)
  })

  assert.equal(requests.length, 0, 'an empty query must not start a request')
  assert.equal(resultsText(driver), '')
})

test('Search loads the ?q= query after a debounce and renders linked NewsCards with categories', async () => {
  installFetch()
  const driver = await mount('Київ')
  const startedAt = Date.now()

  assert.equal(requests.length, 0, 'the request must wait for the debounce')
  await waitFor(() => requests.length === 1, 'the debounced search request')
  assert.ok(Date.now() - startedAt >= 200, 'expected a roughly 250 ms debounce')

  assert.ok(
    requests[0].url.endsWith('/api/news/search?q=%D0%9A%D0%B8%D1%97%D0%B2&limit=20'),
    `expected the encoded query and limit 20, got ${requests[0].url}`,
  )
  assert.equal(requests[0].init?.credentials, 'include')
  assert.equal(
    findAll(driver.result as ReactNode, (element) => propsOf(element).role === 'status').length,
    1,
    'expected a loading indicator while the request is in flight',
  )

  requests[0].respond(
    listResponse([
      makeItem({
        slug: 'київ-1',
        title: 'Новини Києва',
        category: 'Міжнародні новини',
      }),
    ]),
  )
  await settle(driver)

  const cards = findAll(driver.result as ReactNode, (element) => element.type === NewsCard)
  assert.equal(cards.length, 1, `expected one NewsCard for one result, got: ${resultsText(driver)}`)
  assert.equal(propsOf(cards[0]).showCategory, true)

  const article = propsOf(cards[0]).article as Article
  assert.equal(article.id, 'київ-1')
  assert.equal(article.category, 'Міжнародні новини')

  const cardHtml = renderToStaticMarkup(
    <MemoryRouter>
      <NewsCard article={article} showCategory />
    </MemoryRouter>,
  )
  assert.ok(
    cardHtml.includes('href="/news/%D0%BA%D0%B8%D1%97%D0%B2-1"'),
    `expected the card to link to the encoded slug:\n${cardHtml}`,
  )
  assert.ok(cardHtml.includes('Міжнародні новини'), `expected the category on the card:\n${cardHtml}`)
})

test('Typing replaces ?q= without pushing history, trims the query and debounces one request', async () => {
  installFetch()
  const driver = await mount()

  assert.equal(driver.replaceCalls.length, 0)
  typeQuery(driver, '  Київ  ')
  await settle(driver)

  assert.equal(driver.replaceCalls.length, 1)
  assert.equal(driver.replaceCalls[0].replace, true, 'expected setSearchParams({ replace: true })')
  assert.equal(driver.params.get('q'), '  Київ  ')
  assert.equal(requests.length, 0, 'no request before the debounce elapses')

  await waitFor(() => requests.length === 1, 'the search request after typing')
  assert.ok(
    requests[0].url.endsWith('/api/news/search?q=%D0%9A%D0%B8%D1%97%D0%B2&limit=20'),
    `expected the trimmed query in the request, got ${requests[0].url}`,
  )
})

test('Clearing the query to whitespace cancels the search and shows no message', async () => {
  installFetch()
  const driver = await mount()

  typeQuery(driver, 'Київ')
  await settle(driver)
  await waitFor(() => requests.length === 1, 'the first search request')
  requests[0].respond(listResponse([makeItem()]))
  await settle(driver)
  const cards = findAll(driver.result as ReactNode, (element) => element.type === NewsCard)
  assert.equal(cards.length, 1)
  assert.equal((propsOf(cards[0]).article as Article).title, 'Тестова новина')

  typeQuery(driver, '   ')
  await settle(driver)

  assert.equal(driver.params.get('q'), '   ')
  assert.equal(findAll(driver.result as ReactNode, (element) => element.type === NewsCard).length, 0)
  assert.ok(!resultsText(driver).includes('Нічого не знайдено'))
  assert.ok(!resultsText(driver).includes('Не вдалося виконати пошук'))
  assert.equal(requests.length, 1)
  await new Promise<void>((resolve) => {
    setTimeout(resolve, 400)
  })
  assert.equal(requests.length, 1, 'a whitespace-only query must not start a request')
})

test('A successful search with no items shows Нічого не знайдено', async () => {
  installFetch()
  const driver = await mount('відсутнє')

  await waitFor(() => requests.length === 1, 'the search request')
  requests[0].respond(listResponse([]))
  await settle(driver)

  assert.ok(
    resultsText(driver).includes('Нічого не знайдено'),
    `expected the empty-state text, got: ${resultsText(driver)}`,
  )
})

test('A failed search shows Не вдалося виконати пошук', async () => {
  installFetch()
  const driver = await mount('помилка')

  await waitFor(() => requests.length === 1, 'the search request')
  requests[0].respond({ error: { message: 'Помилка сервера' } }, 500)
  await settle(driver)

  assert.ok(
    resultsText(driver).includes('Не вдалося виконати пошук'),
    `expected the failure text, got: ${resultsText(driver)}`,
  )
})

test('Search sends lang for a translated page and uses its dictionary messages', async () => {
  installFetch()
  assert.notEqual(
    DICTIONARIES.ru.search.nothingFound,
    DICTIONARIES.ua.search.nothingFound,
    'the Russian dictionary must be a real translation',
  )
  const driver = await mount('Київ')
  await waitFor(() => requests.length === 1, 'the initial search request')

  driver.setLang('ru')
  await settle(driver)
  await waitFor(() => requests.length >= 2, 'the search request after the language change')

  const localized = requests.find((request) => request.url.includes('lang=ru'))
  assert.ok(
    localized,
    `expected a lang=ru search request, got ${requests.map((request) => request.url)}`,
  )
  assert.ok(localized.url.includes('/api/news/search?q='), localized.url)

  localized.respond(listResponse([]))
  await settle(driver)
  assert.ok(
    resultsText(driver).includes(DICTIONARIES.ru.search.nothingFound),
    `expected the Russian empty-state message, got: ${resultsText(driver)}`,
  )
})

// The same titles the server writes into the page, so the tab does not change after render.
for (const { lang, title } of [
  { lang: 'ru', title: 'Поиск — МАНДАТ' },
  { lang: 'en', title: 'Search — Mandat' },
] as const) {
  test(`Search sets the ${lang} document title the server sends`, async () => {
    installFetch()
    const driver = await mount()

    driver.setLang(lang)
    await settle(driver)

    assert.equal(document.title, title)
  })
}

test('A newer query aborts the previous request and ignores its late response', async () => {
  installFetch()
  const driver = await mount('перше')

  await waitFor(() => requests.length === 1, 'the first search request')
  typeQuery(driver, 'друге')
  await settle(driver)
  await waitFor(() => requests.length === 2, 'the second search request')

  assert.ok(requests[0].init?.signal?.aborted, 'expected the first request to be aborted')
  requests[1].respond(listResponse([makeItem({ slug: 'друге-1', title: 'Друга новина' })]))
  await settle(driver)
  requests[0].respond(listResponse([makeItem({ slug: 'перше-1', title: 'Перша новина' })]))
  await settle(driver)

  const titles = findAll(driver.result as ReactNode, (element) => element.type === NewsCard).map(
    (card) => (propsOf(card).article as Article).title,
  )
  assert.deepEqual(titles, ['Друга новина'])
})
