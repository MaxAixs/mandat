import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'

import { act } from 'react'
import type { ComponentType, ReactElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { renderToStaticMarkup } from 'react-dom/server'

import { DICTIONARIES } from '../src/i18n/dictionaries'
import { LanguageContext } from '../src/i18n/language-context'
import type { Lang } from '../src/i18n/langs'

import { BREAKPOINTS, elementAt, type Breakpoint } from './testdata/breakpoint'

type Theme = 'dark' | 'light'
type UseTheme = () => { theme: Theme; toggleTheme: () => void }

interface ThemeStrings {
  theme: { toLight: string; toDark: string }
}

const EXPECTED_LABELS: Record<Lang, { toLight: string; toDark: string }> = {
  ua: { toLight: 'Увімкнути світлу тему', toDark: 'Увімкнути темну тему' },
  ru: { toLight: 'Включить светлую тему', toDark: 'Включить тёмную тему' },
  en: { toLight: 'Switch to light theme', toDark: 'Switch to dark theme' },
}

function themeStrings(lang: Lang): { toLight: string; toDark: string } {
  const theme = (DICTIONARIES[lang] as unknown as Partial<ThemeStrings>).theme
  assert.ok(theme, `expected the ${lang} dictionary to define theme strings`)
  return theme
}

// These modules do not exist in the RED state. Variable specifiers keep tsc
// quiet; a missing module is reported as an assertion failure, not a crash.
const USE_THEME_SPECIFIER = '../src/hooks/use-theme'
const THEME_TOGGLE_SPECIFIER = '../src/components/ThemeToggle'

async function freshImport<T>(specifier: string): Promise<T> {
  try {
    delete require.cache[require.resolve(specifier)]
    return (await import(specifier)) as T
  } catch (error) {
    assert.fail(`expected ${specifier} to exist: ${String(error)}`)
  }
}

interface DomWindow {
  document: Document
  navigator: Navigator
  HTMLElement: typeof HTMLElement
  Node: typeof Node
  Event: typeof Event
  MouseEvent: typeof MouseEvent
  localStorage: Storage
}

const DOM_GLOBALS = [
  'window',
  'document',
  'navigator',
  'HTMLElement',
  'Node',
  'Event',
  'MouseEvent',
  'localStorage',
] as const

const globals = globalThis as unknown as Record<string, unknown>
type SavedGlobals = Array<[string, PropertyDescriptor | undefined]>

async function createDom(): Promise<DomWindow> {
  const jsdomSpecifier = 'jsdom'
  const jsdom = (await import(jsdomSpecifier)) as {
    JSDOM: new (html?: string, options?: { url?: string }) => { window: DomWindow }
  }
  return new jsdom.JSDOM('<!doctype html><html><body></body></html>', {
    url: 'http://localhost/',
  }).window
}

function removeDomGlobals(): SavedGlobals {
  const saved: SavedGlobals = DOM_GLOBALS.map((name) => [
    name,
    Object.getOwnPropertyDescriptor(globalThis, name),
  ])
  for (const [name] of saved) delete globals[name]
  return saved
}

function restoreGlobals(saved: SavedGlobals): void {
  for (const [name, descriptor] of saved) {
    if (descriptor) Object.defineProperty(globalThis, name, descriptor)
    else delete globals[name]
  }
}

function installDom(win: DomWindow): void {
  removeDomGlobals()
  const values: Record<string, unknown> = {
    window: win,
    document: win.document,
    navigator: win.navigator,
    HTMLElement: win.HTMLElement,
    Node: win.Node,
    Event: win.Event,
    MouseEvent: win.MouseEvent,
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

let domWindow: DomWindow
let originalGlobals: SavedGlobals = []
let useTheme: UseTheme | undefined
let ThemeToggle: ComponentType<{ className?: string }> | undefined
let root: Root | undefined
let container: HTMLElement | undefined

before(async () => {
  domWindow = await createDom()
  originalGlobals = DOM_GLOBALS.map((name) => [
    name,
    Object.getOwnPropertyDescriptor(globalThis, name),
  ])
  installDom(domWindow)
})

async function requireUseTheme(): Promise<UseTheme> {
  if (!useTheme) {
    useTheme = (await freshImport<{ useTheme: UseTheme }>(USE_THEME_SPECIFIER)).useTheme
  }
  return useTheme
}

async function requireThemeToggle(): Promise<ComponentType<{ className?: string }>> {
  if (!ThemeToggle) {
    ThemeToggle = (
      await freshImport<{ default: ComponentType<{ className?: string }> }>(
        THEME_TOGGLE_SPECIFIER,
      )
    ).default
  }
  return ThemeToggle
}

after(() => {
  restoreGlobals(originalGlobals)
  delete globals.IS_REACT_ACT_ENVIRONMENT
})

function cleanup(): void {
  if (root) act(() => root!.unmount())
  container?.remove()
  root = undefined
  container = undefined
  document.documentElement.removeAttribute('data-theme')
  window.localStorage.clear()
}

afterEach(() => cleanup())

function mount(element: ReactElement): void {
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
  act(() => {
    root!.render(element)
  })
}

function click(element: Element): void {
  act(() => {
    element.dispatchEvent(
      new window.MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }),
    )
  })
}

function onlyButton(): HTMLButtonElement {
  assert.ok(container, 'expected a mounted container')
  const buttons = container.querySelectorAll('button')
  assert.equal(buttons.length, 1, `expected exactly one theme button:\n${container.innerHTML}`)
  const button = buttons[0]
  assert.equal(button.type, 'button', 'expected a type="button" toggle')
  return button
}

function ThemeProbe({ hook }: { hook: UseTheme }): ReactElement {
  const { theme } = hook()
  return <span>{theme}</span>
}

function ToggleProbe({ hook }: { hook: UseTheme }): ReactElement {
  const { theme, toggleTheme } = hook()
  return <button type="button" onClick={toggleTheme}>{theme}</button>
}

test('useTheme reports dark when static rendering has no document', async () => {
  const saved = removeDomGlobals()
  try {
    const serverHook = (await freshImport<{ useTheme: UseTheme }>(USE_THEME_SPECIFIER)).useTheme
    const html = renderToStaticMarkup(<ThemeProbe hook={serverHook} />)
    assert.equal(html, '<span>dark</span>', 'expected the server-rendered theme to be dark')
  } finally {
    restoreGlobals(saved)
  }
})

test('the dictionaries provide the exact translated theme labels', () => {
  for (const lang of ['ua', 'ru', 'en'] as Lang[]) {
    assert.deepEqual(themeStrings(lang), EXPECTED_LABELS[lang], `${lang} theme labels`)
  }
})

test('useTheme reads dataset.theme and treats every value except light as dark', async () => {
  const hook = await requireUseTheme()
  const cases: Array<{ value: string | null; want: Theme }> = [
    { value: null, want: 'dark' },
    { value: 'dark', want: 'dark' },
    { value: 'light', want: 'light' },
    { value: 'sepia', want: 'dark' },
    { value: 'LIGHT', want: 'dark' },
  ]

  for (const { value, want } of cases) {
    if (value === null) document.documentElement.removeAttribute('data-theme')
    else document.documentElement.dataset.theme = value

    mount(<ThemeProbe hook={hook} />)
    try {
      assert.equal(container?.textContent, want, `dataset.theme=${value ?? '(unset)'}`)
    } finally {
      cleanup()
    }
  }
})

test('toggleTheme flips the document theme and persists it under the theme key', async () => {
  const hook = await requireUseTheme()
  document.documentElement.dataset.theme = 'dark'
  window.localStorage.clear()
  mount(<ToggleProbe hook={hook} />)
  const button = onlyButton()
  assert.equal(button.textContent, 'dark')

  click(button)
  assert.equal(document.documentElement.dataset.theme, 'light', 'expected the page to switch to light')
  assert.equal(window.localStorage.getItem('theme'), 'light', 'expected the light theme to be stored')
  assert.equal(button.textContent, 'light')

  click(button)
  assert.equal(document.documentElement.dataset.theme, 'dark', 'expected the page to switch back')
  assert.equal(window.localStorage.getItem('theme'), 'dark', 'expected the dark theme to be stored')
})

test('toggleTheme switches the page theme even when localStorage throws', async () => {
  const hook = await requireUseTheme()
  document.documentElement.dataset.theme = 'dark'
  const winDescriptor = Object.getOwnPropertyDescriptor(domWindow, 'localStorage')
  const globalDescriptor = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  const blocked = {
    configurable: true,
    get: () => {
      throw new Error('localStorage is blocked')
    },
  }
  Object.defineProperty(domWindow, 'localStorage', blocked)
  Object.defineProperty(globalThis, 'localStorage', blocked)

  try {
    mount(<ToggleProbe hook={hook} />)
    click(onlyButton())
    assert.equal(
      document.documentElement.dataset.theme,
      'light',
      'expected a storage failure not to prevent the theme switch',
    )
  } finally {
    if (winDescriptor) Object.defineProperty(domWindow, 'localStorage', winDescriptor)
    else delete (domWindow as unknown as Record<string, unknown>).localStorage
    if (globalDescriptor) Object.defineProperty(globalThis, 'localStorage', globalDescriptor)
    else delete globals.localStorage
  }
})

function assertIconsAtBreakpoints(
  button: HTMLButtonElement,
  theme: Theme,
  expected: Record<Breakpoint, 'moon' | 'sun'>,
): void {
  assert.ok(button.querySelector('.lucide-moon'), `${theme}: the moon is always mounted`)
  assert.ok(button.querySelector('.lucide-sun'), `${theme}: the sun is always mounted`)
  for (const breakpoint of BREAKPOINTS) {
    const shown = expected[breakpoint]
    const hidden = shown === 'moon' ? 'sun' : 'moon'
    assert.ok(
      elementAt(button, breakpoint, `.lucide-${shown}`),
      `${theme}/${breakpoint}: expected the ${shown} icon`,
    )
    assert.equal(
      elementAt(button, breakpoint, `.lucide-${hidden}`),
      null,
      `${theme}/${breakpoint}: the ${hidden} icon must be hidden`,
    )
  }
}

test('ThemeToggle shows the current icon on desktop and the next theme icon on mobile', async () => {
  const Toggle = await requireThemeToggle()
  const cases: Array<{
    theme: Theme
    next: Theme
    icons: Record<Breakpoint, 'moon' | 'sun'>
    nextIcons: Record<Breakpoint, 'moon' | 'sun'>
    label: string
    nextLabel: string
  }> = [
    {
      theme: 'dark',
      next: 'light',
      icons: { desktop: 'moon', mobile: 'sun' },
      nextIcons: { desktop: 'sun', mobile: 'moon' },
      label: EXPECTED_LABELS.ua.toLight,
      nextLabel: EXPECTED_LABELS.ua.toDark,
    },
    {
      theme: 'light',
      next: 'dark',
      icons: { desktop: 'sun', mobile: 'moon' },
      nextIcons: { desktop: 'moon', mobile: 'sun' },
      label: EXPECTED_LABELS.ua.toDark,
      nextLabel: EXPECTED_LABELS.ua.toLight,
    },
  ]

  for (const { theme, next, icons, nextIcons, label, nextLabel } of cases) {
    document.documentElement.dataset.theme = theme
    mount(
      <LanguageContext.Provider value="ua">
        <Toggle />
      </LanguageContext.Provider>,
    )
    const button = onlyButton()

    assert.equal(button.getAttribute('aria-label'), label, `${theme}: aria-label is unchanged`)
    assertIconsAtBreakpoints(button, theme, icons)

    click(button)
    assert.equal(document.documentElement.dataset.theme, next, `${theme}: click flips the theme`)
    assert.equal(window.localStorage.getItem('theme'), next, `${theme}: click persists the theme`)
    assert.equal(button.getAttribute('aria-label'), nextLabel, `${theme}: aria-label follows the theme`)
    assertIconsAtBreakpoints(button, next, nextIcons)
  }
})

test('ThemeToggle labels its button with the current language dictionary', async () => {
  const Toggle = await requireThemeToggle()
  for (const lang of ['ua', 'ru', 'en'] as Lang[]) {
    document.documentElement.dataset.theme = 'dark'
    mount(
      <LanguageContext.Provider value={lang}>
        <Toggle />
      </LanguageContext.Provider>,
    )
    try {
      const button = onlyButton()
      assert.equal(button.getAttribute('aria-label'), EXPECTED_LABELS[lang].toLight, `${lang} dark`)
      click(button)
      assert.equal(button.getAttribute('aria-label'), EXPECTED_LABELS[lang].toDark, `${lang} light`)
    } finally {
      cleanup()
    }
  }
})

test('toggleTheme updates the theme-color meta in both directions', async () => {
  const hook = await requireUseTheme()
  document.documentElement.dataset.theme = 'dark'
  const meta = document.createElement('meta')
  meta.name = 'theme-color'
  meta.content = '#101114'
  document.head.appendChild(meta)

  try {
    mount(<ToggleProbe hook={hook} />)
    click(onlyButton())
    assert.equal(meta.getAttribute('content'), '#FFFFFF', 'expected the light browser-bar color')
    click(onlyButton())
    assert.equal(meta.getAttribute('content'), '#101114', 'expected the dark browser-bar color back')
  } finally {
    meta.remove()
  }
})

test('two mounted useTheme consumers both update after one toggle', async () => {
  const hook = await requireUseTheme()
  document.documentElement.dataset.theme = 'dark'
  mount(
    <>
      <ThemeProbe hook={hook} />
      <ThemeProbe hook={hook} />
      <ToggleProbe hook={hook} />
    </>,
  )

  const observed = () => Array.from(container!.querySelectorAll('span'), (span) => span.textContent)

  assert.deepEqual(observed(), ['dark', 'dark'], 'expected both consumers to start dark')
  click(onlyButton())
  assert.deepEqual(observed(), ['light', 'light'], 'expected both consumers to see the light theme')
  click(onlyButton())
  assert.deepEqual(observed(), ['dark', 'dark'], 'expected both consumers to see the dark theme again')
})
