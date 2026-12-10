import { after, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import type { ComponentType, ReactElement, ReactNode } from 'react'

import { LANGS, LANG_LABELS, type Lang } from '../src/i18n/langs'
import { validateNewsPayload } from '../src/lib/news-validation'
import type { AdminNews, NewsFormValues } from '../src/types'

// There is no DOM renderer in the repository. The real editor component is
// executed against React-compatible hook slots; only the dispatcher is local.
// The returned element tree is inspected and its own handlers are invoked.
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

interface StateSlot {
  kind: 'state'
  value: unknown
  setter: (next: unknown) => void
}
interface RefSlot {
  kind: 'ref'
  value: { current: unknown }
}
interface MemoSlot {
  kind: 'memo'
  value: unknown
  deps?: readonly unknown[]
}
interface CallbackSlot {
  kind: 'callback'
  value: unknown
  deps?: readonly unknown[]
}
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
  assert.ok(activeDriver, 'a hook was called outside the editor driver')
  return activeDriver
}

class Driver {
  private readonly slots: Slot[] = []
  private cursor = 0
  private pendingEffects: number[] = []
  dirty = false
  result: ReactElement | null = null

  constructor(
    private readonly component: () => ReactElement,
    private readonly props: Record<string, unknown>,
  ) {}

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
  useReducer: <S, A>(reducer: (state: S, action: A) => S, initial: S) => {
    const pair = requireDriver().useState(initial)
    return [pair[0], (action: A) => pair[1]((current) => reducer(current, action))] as [S, (action: A) => void]
  },
  useContext: () => requireDriver().useContext(),
  createContext: (defaultValue: unknown) => ({ Provider: () => null, defaultValue }),
}

moduleInternals._load = function loadWithHookRuntime(request, ...rest) {
  const loaded = originalLoad.call(moduleInternals, request, ...rest)
  if (request === 'react') {
    return { ...(loaded as Record<string, unknown>), ...hookRuntime }
  }
  return loaded
}

after(() => {
  moduleInternals._resolveFilename = originalResolveFilename
  moduleInternals._load = originalLoad
})

interface EditorProps {
  article?: AdminNews
  busy?: boolean
  error?: string | null
  onClose: () => void
  onSave: (values: NewsFormValues) => void
}

let Editor: ComponentType<EditorProps> = () => null
let editorLoaded = false

async function mount(article?: AdminNews): Promise<Driver> {
  if (!editorLoaded) {
    editorLoaded = true
    Editor = (await import('../src/components/admin/NewsEditorDialog')).default as ComponentType<EditorProps>
  }
  const saved: Array<NewsFormValues> = []
  const renderEditor = Editor as unknown as (props: EditorProps) => ReactElement
  const driver = new Driver(
    () =>
      renderEditor({
        article,
        onClose: () => undefined,
        onSave: (values: NewsFormValues) => saved.push(values),
      }),
    { saved },
  )
  driver.render()
  driver.commitEffects()
  return driver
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

function allText(driver: Driver): string {
  return textOf(driver.result as ReactNode)
}

function makeArticle(overrides: Partial<AdminNews> = {}): AdminNews {
  return {
    id: 'news-1',
    slug: 'news-1',
    category: 'Політика',
    title: 'Тестова новина',
    description: 'Короткий опис',
    text: 'Повний текст новини',
    // Publishing needs an SEO description.
    meta_description: 'Тестова новина: головне',
    language: 'ua',
    status: 'published',
    main_event: false,
    cover_url: '',
    views: 10,
    published_at: '2026-10-25T11:35:00Z',
    created_at: '2026-10-24T09:00:00Z',
    updated_at: '2026-10-25T11:35:00Z',
    ...overrides,
  }
}

interface LanguageControl {
  lang: Lang
  checked: boolean
  select: () => void
}

function languageControls(driver: Driver): LanguageControl[] {
  const labels = new Map<string, string>()
  for (const label of findAll(driver.result as ReactNode, (element) => element.type === 'label')) {
    const target = propsOf(label).htmlFor
    if (typeof target === 'string') labels.set(target, textOf(propsOf(label).children as ReactNode))
  }

  const controls = findAll(driver.result as ReactNode, (element) => {
    const props = propsOf(element)
    return (
      (element.type === 'input' && props.type === 'checkbox') ||
      props.role === 'checkbox' ||
      typeof props.onCheckedChange === 'function'
    )
  })

  return controls.flatMap((element) => {
    const props = propsOf(element)
    const label =
      textOf(props.children as ReactNode) ||
      labels.get(String(props.id)) ||
      String(props['aria-label'] ?? '')
    const lang = LANGS.find((candidate) => label.includes(LANG_LABELS[candidate]))
    if (!lang) return []

    const checked =
      typeof props.checked === 'boolean'
        ? props.checked
        : props['aria-checked'] === true || props['data-state'] === 'checked'

    const select = (): void => {
      if (typeof props.onCheckedChange === 'function') {
        ;(props.onCheckedChange as (value: boolean) => void)(true)
      } else if (typeof props.onChange === 'function') {
        ;(props.onChange as (event: { target: { checked: boolean; value?: string } }) => void)({
          target: { checked: true, value: String(props.value ?? lang) },
        })
      } else {
        assert.fail(`the «${LANG_LABELS[lang]}» control has no change handler`)
      }
    }

    return [{ lang, checked, select }]
  })
}

function tabs(driver: Driver): ReactElement[] {
  return findAll(driver.result as ReactNode, (element) => propsOf(element).role === 'tab')
}

function isDisabled(element: ReactElement): boolean {
  const props = propsOf(element)
  return props.disabled === true || props['aria-disabled'] === true || props['data-disabled'] !== undefined
}

function savedValues(driver: Driver): NewsFormValues[] {
  return (driver as unknown as { props: { saved: NewsFormValues[] } }).props.saved
}

function submit(driver: Driver): void {
  const form = findAll(driver.result as ReactNode, (element) => element.type === 'form')
  assert.equal(form.length, 1, 'expected exactly one editor form')
  const onSubmit = propsOf(form[0]).onSubmit as (event: { preventDefault: () => void }) => void
  onSubmit({ preventDefault: () => undefined })
}

test('NewsEditorDialog replaces the language select with three «Мова оригіналу» checkboxes', async () => {
  for (const [article, expectedLang] of [
    [undefined, 'ua'],
    [makeArticle({ language: 'ru' }), 'ru'],
  ] as Array<[AdminNews | undefined, Lang]>) {
    const driver = await mount(article)

    assert.ok(allText(driver).includes('Мова оригіналу'), `expected the original-language group in:\n${allText(driver)}`)
    assert.equal(
      findAll(driver.result as ReactNode, (element) => propsOf(element).id === 'news-language').length,
      0,
      'the old «МОВА» select must be gone',
    )

    const controls = languageControls(driver)
    assert.deepEqual(
      controls.map((control) => control.lang),
      ['ua', 'ru', 'en'],
      `expected УКР / РОС / ENG checkboxes in:\n${allText(driver)}`,
    )
    assert.deepEqual(
      controls.filter((control) => control.checked).map((control) => control.lang),
      [expectedLang],
      'exactly the original language must be checked',
    )
    driver.unmount()
  }
})

test('choosing another original language unchecks the previous one and is saved', async () => {
  const driver = await mount(makeArticle({ language: 'ua' }))

  languageControls(driver).find((control) => control.lang === 'en')?.select()
  driver.render()
  driver.commitEffects()

  assert.deepEqual(
    languageControls(driver).filter((control) => control.checked).map((control) => control.lang),
    ['en'],
    'only the chosen language may remain checked',
  )

  submit(driver)
  assert.equal(savedValues(driver).length, 1, 'a valid form must be submitted')
  assert.equal(savedValues(driver)[0].language, 'en')

  languageControls(driver).find((control) => control.lang === 'ru')?.select()
  driver.render()
  submit(driver)
  assert.equal(savedValues(driver)[1].language, 'ru')
  driver.unmount()
})

test('translation tabs are disabled with a hint until the article is saved', async () => {
  const fresh = await mount()
  const freshTabs = tabs(fresh)

  assert.deepEqual(
    freshTabs.map((tab) => textOf(propsOf(tab).children as ReactNode)),
    ['УКР', 'РОС', 'ENG'],
    `expected three translation tabs in:\n${allText(fresh)}`,
  )
  assert.equal(isDisabled(freshTabs[0]), false, 'the original-language tab holds the form')
  assert.equal(isDisabled(freshTabs[1]), true, 'РОС must be disabled for an unsaved article')
  assert.equal(isDisabled(freshTabs[2]), true, 'ENG must be disabled for an unsaved article')
  assert.ok(
    allText(fresh).includes("Переклад з'явиться після збереження"),
    `expected the disabled-tabs hint in:\n${allText(fresh)}`,
  )
  fresh.unmount()

  const saved = await mount(makeArticle({ language: 'ua' }))
  const savedTabs = tabs(saved)
  assert.equal(savedTabs.length, 3)
  assert.ok(
    savedTabs.every((tab) => !isDisabled(tab)),
    `all tabs must be available for a saved article:\n${allText(saved)}`,
  )
  saved.unmount()
})

test('news validation accepts only the three original languages', () => {
  const base = makeArticle()
  const values: NewsFormValues = {
    category: base.category,
    title: base.title,
    description: base.description,
    text: base.text,
    language: base.language,
    status: base.status,
    main_event: base.main_event,
    cover_url: base.cover_url,
  }

  for (const lang of ['ua', 'ru', 'en']) {
    assert.equal(validateNewsPayload({ ...values, language: lang }).language, undefined)
  }
  for (const lang of ['fr', 'uk', '12345678901']) {
    assert.equal(
      validateNewsPayload({ ...values, language: lang }).language,
      'Оберіть мову оригіналу.',
    )
  }
})
