import { after, afterEach, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import type { ReactElement, ReactNode } from 'react'

import type { AdminNews, NewsTranslation } from '../src/types'
import type { Lang } from '../src/i18n/langs'

// No DOM renderer: the real panel is called against local React hook slots.
// Timers and fetch are controlled here so the 5 s polling loop is observable.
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

type SetState<S> = (next: S | ((previous: S) => S)) => void

interface StateSlot { kind: 'state'; value: unknown; setter: (next: unknown) => void }
interface RefSlot { kind: 'ref'; value: { current: unknown } }
interface MemoSlot { kind: 'memo'; value: unknown; deps?: readonly unknown[] }
interface CallbackSlot { kind: 'callback'; value: unknown; deps?: readonly unknown[] }
interface EffectSlot {
  kind: 'effect'
  effect: () => void | (() => void)
  deps?: readonly unknown[]
  cleanup?: () => void
}
type Slot = StateSlot | RefSlot | MemoSlot | CallbackSlot | EffectSlot

function sameDeps(a: readonly unknown[] | undefined, b: readonly unknown[] | undefined): boolean {
  if (!a || !b) return false
  return a.length === b.length && a.every((value, index) => Object.is(value, b[index]))
}

let activeDriver: Driver | null = null

function runWithDriver<T>(driver: Driver, run: () => T): T {
  activeDriver = driver
  try {
    return run()
  } finally {
    activeDriver = null
  }
}

function requireDriver(): Driver {
  assert.ok(activeDriver, 'a hook was called outside the panel driver')
  return activeDriver
}

class Driver {
  private readonly slots: Slot[] = []
  private cursor = 0
  private pendingEffects: number[] = []
  dirty = false
  result: ReactNode = null

  constructor(private readonly component: () => ReactNode) {}

  render(): void {
    this.cursor = 0
    this.pendingEffects = []
    this.dirty = false
    runWithDriver(this, () => {
      this.result = this.component()
    })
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

  unmount(): void {
    for (const slot of this.slots) {
      if (slot.kind === 'effect' && slot.cleanup) slot.cleanup()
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
          created.value = typeof next === 'function' ? (next as (previous: unknown) => unknown)(created.value) : next
          this.dirty = true
        },
      }
      this.slots[index] = created
      slot = created
    }
    const state = slot as StateSlot
    return [state.value as S, state.setter as SetState<S>]
  }

  useRef<S>(initial: S): { current: S } {
    const index = this.cursor
    this.cursor += 1
    let slot = this.slots[index]
    if (!slot || slot.kind !== 'ref') {
      slot = { kind: 'ref', value: { current: initial } }
      this.slots[index] = slot
    }
    return (slot as RefSlot).value as { current: S }
  }

  useMemo<T>(factory: () => T, deps?: readonly unknown[]): T {
    const index = this.cursor
    this.cursor += 1
    const existing = this.slots[index]
    if (!existing || existing.kind !== 'memo' || !sameDeps(existing.deps, deps)) {
      const slot: MemoSlot = { kind: 'memo', value: factory(), deps: deps ? [...deps] : undefined }
      this.slots[index] = slot
      return slot.value as T
    }
    return (existing as MemoSlot).value as T
  }

  useCallback<T extends (...args: never[]) => unknown>(callback: T, deps?: readonly unknown[]): T {
    const index = this.cursor
    this.cursor += 1
    const existing = this.slots[index]
    if (!existing || existing.kind !== 'callback' || !sameDeps(existing.deps, deps)) {
      this.slots[index] = { kind: 'callback', value: callback, deps: deps ? [...deps] : undefined }
      return callback
    }
    return (existing as CallbackSlot).value as T
  }

  useEffect(effect: () => void | (() => void), deps?: readonly unknown[]): void {
    const index = this.cursor
    this.cursor += 1
    const existing = this.slots[index]
    if (existing && existing.kind === 'effect' && sameDeps(existing.deps, deps)) return
    this.slots[index] = {
      kind: 'effect',
      effect,
      deps: deps ? [...deps] : undefined,
      cleanup: existing && existing.kind === 'effect' ? existing.cleanup : undefined,
    }
    this.pendingEffects.push(index)
  }

  useContext(): Lang {
    return 'ua'
  }
}

const hookRuntime = {
  useState: <S,>(initial: S | (() => S)) => requireDriver().useState(initial),
  useRef: <S,>(initial: S) => requireDriver().useRef(initial),
  useMemo: <T,>(factory: () => T, deps?: readonly unknown[]) => requireDriver().useMemo(factory, deps),
  useCallback: <T extends (...args: never[]) => unknown>(callback: T, deps?: readonly unknown[]) =>
    requireDriver().useCallback(callback, deps),
  useEffect: (effect: () => void | (() => void), deps?: readonly unknown[]) =>
    requireDriver().useEffect(effect, deps),
  useLayoutEffect: (effect: () => void | (() => void), deps?: readonly unknown[]) =>
    requireDriver().useEffect(effect, deps),
  useContext: () => requireDriver().useContext(),
  createContext: (defaultValue: unknown) => ({ Provider: () => null, defaultValue }),
}

moduleInternals._load = function loadWithHookRuntime(request, ...rest) {
  const loaded = originalLoad.call(moduleInternals, request, ...rest)
  if (request === 'react') return { ...(loaded as Record<string, unknown>), ...hookRuntime }
  return loaded
}

interface Interval {
  callback: () => void
  ms: number
  cleared: boolean
}
const intervals: Interval[] = []
const originalSetInterval = globalThis.setInterval
const originalClearInterval = globalThis.clearInterval

globalThis.setInterval = ((callback: () => void, ms?: number) => {
  const interval: Interval = { callback, ms: ms ?? 0, cleared: false }
  intervals.push(interval)
  return intervals.length as unknown as NodeJS.Timeout
}) as typeof setInterval

globalThis.clearInterval = ((id: NodeJS.Timeout) => {
  const interval = intervals[Number(id) - 1]
  if (interval) interval.cleared = true
}) as typeof clearInterval

function advanceIntervals(): void {
  for (const interval of intervals.slice()) {
    if (!interval.cleared) interval.callback()
  }
}

after(() => {
  moduleInternals._resolveFilename = originalResolveFilename
  moduleInternals._load = originalLoad
  globalThis.setInterval = originalSetInterval
  globalThis.clearInterval = originalClearInterval
})

const originalFetch = globalThis.fetch
let requests: Array<{ url: string; init?: RequestInit }> = []
let responseBody: unknown = {}

function mockFetch(body: unknown): void {
  responseBody = body
  globalThis.fetch = async (input, init) => {
    requests.push({ url: String(input), init })
    return new Response(JSON.stringify(responseBody), { status: 200 })
  }
}

function isElement(node: unknown): node is ReactElement {
  return typeof node === 'object' && node !== null && '$$typeof' in node
}

function propsOf(element: ReactElement): Record<string, unknown> {
  return element.props as Record<string, unknown>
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

interface PanelProps {
  article: AdminNews
  lang: Lang
  onArticleChange: (article: AdminNews) => void
}

let Panel: (props: PanelProps) => ReactNode = () => null
let panelLoaded = false

// The SEO fields are not on NewsTranslation in the RED state; the local fixture
// type accepts both shapes while keeping the suite type-correct.
type TranslationFixture = NewsTranslation & {
  tab_title?: string
  meta_description?: string
  tags?: string[]
  cover_caption?: string
  image_captions?: string[]
}

function makeTranslation(overrides: Partial<TranslationFixture> = {}): TranslationFixture {
  return {
    title: 'Перекладений заголовок',
    tab_title: 'Вкладка перекладу',
    description: 'Перекладений опис',
    text: 'Перекладений текст',
    meta_description: 'Перекладений SEO опис',
    tags: ['Космос', 'NASA'],
    cover_caption: 'Перекладена обкладинка',
    video_caption: '',
    image_captions: ['Перше фото', 'Друге фото'],
    status: 'done',
    manual: false,
    error: '',
    updated_at: '2026-10-25T11:35:00Z',
    ...overrides,
  }
}

function makeArticle(lang: Lang, translation: TranslationFixture): AdminNews {
  return {
    id: 'news-1',
    slug: 'news-1',
    category: 'Політика',
    title: 'Оригінальний заголовок',
    description: 'Оригінальний опис',
    text: 'Оригінальний текст',
    language: 'ua',
    status: 'published',
    main_event: false,
    cover_url: '',
    views: 1,
    published_at: null,
    created_at: '2026-10-24T09:00:00Z',
    updated_at: '2026-10-25T11:35:00Z',
    // One translated caption per article photo: the fixture translation has two.
    images: [
      { url: 'https://cdn.example.com/images/first.webp', caption: 'Перше фото UA', author: '' },
      { url: 'https://cdn.example.com/images/second.webp', caption: 'Друге фото UA', author: '' },
    ],
    translations: { [lang]: translation },
  }
}

let current: { article: AdminNews; lang: Lang; changed: AdminNews[] }

async function mount(lang: Lang, translation: TranslationFixture): Promise<Driver> {
  if (!panelLoaded) {
    panelLoaded = true
    Panel = (await import('../src/components/admin/NewsTranslationPanel')).default
  }
  current = { article: makeArticle(lang, translation), lang, changed: [] }
  const driver = new Driver(() =>
    Panel({
      article: current.article,
      lang: current.lang,
      onArticleChange: (article) => current.changed.push(article),
    }),
  )
  driver.render()
  driver.commitEffects()
  return driver
}

function text(driver: Driver): string {
  return textOf(driver.result as ReactNode)
}

function button(driver: Driver, label: string): ReactElement {
  const matches = findAll(driver.result as ReactNode, (element) => {
    const props = propsOf(element)
    return (
      typeof props.onClick === 'function' &&
      textOf(props.children as ReactNode).includes(label)
    )
  })
  assert.ok(matches.length >= 1, `expected a «${label}» button in:\n${text(driver)}`)
  return matches[0]
}

function click(element: ReactElement): void {
  const onClick = propsOf(element).onClick as (event: { preventDefault: () => void }) => void
  onClick({ preventDefault: () => undefined })
}

function fieldValue(driver: Driver, label: string): string | undefined {
  const labels = findAll(driver.result as ReactNode, (element) =>
    element.type === 'label' && textOf(propsOf(element).children as ReactNode).includes(label),
  )
  assert.ok(labels.length >= 1, `expected a «${label}» field label in:\n${text(driver)}`)
  const id = propsOf(labels[0]).htmlFor
  assert.equal(typeof id, 'string', `the «${label}» label must be associated with its field`)

  const fields = findAll(
    driver.result as ReactNode,
    (element) => propsOf(element).id === id && typeof propsOf(element).value === 'string',
  )
  assert.ok(fields.length >= 1, `expected a field for «${label}» in:\n${text(driver)}`)
  return propsOf(fields[0]).value as string
}

async function settle(driver: Driver): Promise<void> {
  for (let turn = 0; turn < 50; turn += 1) {
    if (driver.dirty) {
      driver.render()
      driver.commitEffects()
    }
    // fetch() and its .then callbacks need a macrotask, not a single microtask.
    await new Promise<void>((resolve) => setImmediate(resolve))
    if (!driver.dirty) break
  }
}

afterEach(() => {
  requests = []
  intervals.length = 0
  globalThis.fetch = originalFetch
})

test('NewsTranslationPanel shows the status and prefilled fields for one translation', async () => {
  const cases: Array<{ translation: NewsTranslation; status: string }> = [
    {
      translation: makeTranslation({ status: 'pending', title: '', description: '', text: '' }),
      status: 'Перекладається…',
    },
    { translation: makeTranslation({ status: 'done' }), status: 'Готово' },
    {
      translation: makeTranslation({ status: 'done', manual: true }),
      status: 'Відредаговано вручну',
    },
    {
      translation: makeTranslation({ status: 'failed', error: 'Сервіс недоступний' }),
      status: 'Помилка: Сервіс недоступний',
    },
  ]

  for (const { translation, status } of cases) {
    const driver = await mount('ru', translation)

    assert.ok(text(driver).includes(status), `expected «${status}» in:\n${text(driver)}`)
    for (const label of ['ЗАГОЛОВОК', 'ЗАГОЛОВОК ВКЛАДКИ', 'ОПИС', 'ТЕКСТ']) {
      assert.ok(text(driver).includes(label), `expected the «${label}» label in:\n${text(driver)}`)
    }
    assert.equal(fieldValue(driver, 'ЗАГОЛОВОК'), translation.title)
    assert.equal(fieldValue(driver, 'ЗАГОЛОВОК ВКЛАДКИ'), translation.tab_title ?? '')
    assert.equal(fieldValue(driver, 'ОПИС'), translation.description)
    // The body is the rich-text editor component, which this driver does not expand.
    const [body] = findAll(driver.result as ReactNode, (element) => propsOf(element).id === 'translation-ru-text')
    assert.ok(body, 'expected the translation body field')
    assert.equal(propsOf(body).value, translation.text)
    assert.equal(typeof propsOf(body).labelledBy, 'string', 'the body must be the rich-text editor')
    driver.unmount()
  }
})

test('«Зберегти переклад» saves the edited translation and reports the new article', async () => {
  const driver = await mount('ru', makeTranslation())
  const updated = makeArticle('ru', makeTranslation({ title: 'Нове', manual: true }))
  mockFetch(updated)

  click(button(driver, 'Зберегти переклад'))
  await settle(driver)

  assert.equal(requests.length, 1)
  assert.equal(requests[0].url, '/api/admin/news/news-1/translations/ru')
  assert.equal(requests[0].init?.method, 'PUT')
  assert.deepEqual(JSON.parse(String(requests[0].init?.body)), {
    title: 'Перекладений заголовок',
    tab_title: 'Вкладка перекладу',
    description: 'Перекладений опис',
    text: 'Перекладений текст',
    meta_description: 'Перекладений SEO опис',
    tags: ['Космос', 'NASA'],
    cover_caption: 'Перекладена обкладинка',
    image_captions: ['Перше фото', 'Друге фото'],
    video_caption: '',
  })
  assert.deepEqual(current.changed, [updated])
  driver.unmount()
})

test('«Перекласти знову» retranslates and reports the new article', async () => {
  const driver = await mount('en', makeTranslation({ status: 'failed', error: 'Помилка' }))
  const updated = makeArticle('en', makeTranslation({ status: 'pending', error: '' }))
  mockFetch(updated)

  click(button(driver, 'Перекласти знову'))
  await settle(driver)

  assert.equal(requests.length, 1)
  assert.equal(requests[0].url, '/api/admin/news/news-1/translations/en/retranslate')
  assert.equal(requests[0].init?.method, 'POST')
  assert.deepEqual(current.changed, [updated])
  driver.unmount()
})

test('a pending translation is polled every five seconds and polling stops when it ends', async () => {
  const driver = await mount('ru', makeTranslation({ status: 'pending', title: '', description: '', text: '' }))
  const updated = makeArticle('ru', makeTranslation({ status: 'done' }))
  mockFetch(updated)

  assert.ok(
    intervals.some((interval) => !interval.cleared && interval.ms === 5000),
    `expected a 5000 ms poll while pending, got ${JSON.stringify(intervals)}`,
  )

  advanceIntervals()
  await settle(driver)

  assert.equal(requests.length, 1)
  assert.equal(requests[0].url, '/api/admin/news/news-1')
  assert.deepEqual(current.changed, [updated])

  current.article = updated
  driver.render()
  driver.commitEffects()
  advanceIntervals()
  await settle(driver)

  assert.equal(
    requests.length,
    1,
    'a completed translation must not be polled any more',
  )

  const pendingAgain = makeArticle('ru', makeTranslation({ status: 'pending' }))
  current.article = pendingAgain
  driver.render()
  driver.commitEffects()
  advanceIntervals()
  await settle(driver)
  assert.equal(requests.length, 2, 'a pending translation must be polled again')

  driver.unmount()
  advanceIntervals()
  await settle(driver)
  assert.equal(requests.length, 2, 'an unmounted panel must not poll')
})
