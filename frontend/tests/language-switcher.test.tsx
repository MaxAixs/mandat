import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'

import { act } from 'react'
import type { ComponentType } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { MemoryRouter } from 'react-router'

import { DICTIONARIES } from '../src/i18n/dictionaries'
import { LanguageContext } from '../src/i18n/language-context'
import { LANG_LABELS, type Lang } from '../src/i18n/langs'

import { textAt } from './testdata/breakpoint'

// The tests mount the real component in a real DOM; only the environment is local.
interface DomWindow {
  document: Document
  navigator: Navigator
  HTMLElement: typeof HTMLElement
  Node: typeof Node
  Event: typeof Event
  MouseEvent: typeof MouseEvent
  KeyboardEvent: typeof KeyboardEvent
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
  'KeyboardEvent',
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
  const values: Record<string, unknown> = {
    window: win,
    document: win.document,
    navigator: win.navigator,
    HTMLElement: win.HTMLElement,
    Node: win.Node,
    Event: win.Event,
    MouseEvent: win.MouseEvent,
    KeyboardEvent: win.KeyboardEvent,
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

let Switcher: ComponentType<{ className?: string }> = () => null
let root: Root | undefined
let container: HTMLElement | undefined
let currentLang: Lang = 'ua'

before(async () => {
  const win = await createDom()
  installDom(win)
  Switcher = (await import('../src/components/LanguageSwitcher')).default
})

after(() => restoreDom())

function cleanup(): void {
  if (root) act(() => root!.unmount())
  container?.remove()
  document.body.replaceChildren()
  root = undefined
  container = undefined
}

afterEach(() => cleanup())

function mount(lang: Lang, entry = '/news/x?q=1#top'): void {
  currentLang = lang
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
  act(() => {
    root!.render(
      <MemoryRouter initialEntries={[entry]}>
        <LanguageContext.Provider value={lang}>
          <Switcher />
        </LanguageContext.Provider>
      </MemoryRouter>,
    )
  })
}

function nav(): HTMLElement {
  const element = document.querySelector(
    `nav[aria-label="${DICTIONARIES[currentLang].languageSwitcher}"]`,
  )
  assert.ok(element, `expected the translated language nav:\n${document.body.innerHTML}`)
  return element as HTMLElement
}

function button(): HTMLButtonElement {
  const buttons = nav().querySelectorAll('button')
  assert.equal(buttons.length, 1, `expected one disclosure button:\n${nav().innerHTML}`)
  const element = buttons[0]
  assert.equal(element.type, 'button', 'expected a type="button" disclosure button')
  return element
}

function controlledList(): HTMLElement {
  const id = button().getAttribute('aria-controls')
  assert.ok(id, 'expected the disclosure button to declare aria-controls')
  const element = document.getElementById(id)
  assert.ok(element, `expected the list with id="${id}"`)
  return element
}

function links(): HTMLAnchorElement[] {
  return Array.from(controlledList().querySelectorAll('a'))
}

function click(element: Element): void {
  act(() => {
    element.dispatchEvent(
      new window.MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }),
    )
  })
}

test('LanguageSwitcher button names the switcher in text and changes label with the breakpoint', () => {
  for (const lang of ['ua', 'ru', 'en'] as Lang[]) {
    mount(lang)
    try {
      const trigger = button()
      const prefix = DICTIONARIES[lang].languageSwitcher

      assert.equal(
        trigger.getAttribute('aria-label'),
        null,
        `${lang}: the button must have no aria-label; its name comes from its text`,
      )
      const srOnly = trigger.querySelector('.sr-only')
      assert.ok(srOnly, `${lang}: expected the sr-only switcher name in the button`)
      assert.equal(srOnly?.textContent?.trim(), `${prefix}:`, `${lang}: sr-only names the switcher`)

      assert.equal(
        textAt(trigger, 'desktop'),
        `${prefix}: ${LANG_LABELS[lang]}`,
        `${lang}: desktop reads the full language label`,
      )
      assert.equal(
        textAt(trigger, 'mobile'),
        `${prefix}: ${lang.toUpperCase()}`,
        `${lang}: mobile reads the upper-case language code`,
      )
      assert.equal(trigger.getAttribute('aria-expanded'), 'false', `${lang}: initially collapsed`)
    } finally {
      cleanup()
    }
  }
})

test('LanguageSwitcher keeps three crawlable links with unsuffixed hrefs in a hidden closed list', () => {
  mount('ru', '/ru/news/x?q=1#top')

  assert.ok(controlledList().hasAttribute('hidden'), 'expected the closed list to be hidden')
  const anchors = links()
  assert.deepEqual(
    anchors.map((anchor) => textAt(anchor, 'desktop')),
    ['УКР', 'РОС', 'ENG'],
    'expected all three language links to show their full labels on desktop',
  )
  assert.deepEqual(
    anchors.map((anchor) => textAt(anchor, 'mobile')),
    ['UA', 'RU', 'EN'],
    'expected all three language links to show upper-case codes on mobile',
  )
  assert.deepEqual(
    anchors.map((anchor) => anchor.getAttribute('href')),
    ['/news/x?q=1#top', '/ru/news/x?q=1#top', '/en/news/x?q=1#top'],
    'expected hrefs to keep path, query and hash while changing the prefix',
  )
})

test('LanguageSwitcher marks only the current link with aria-current and a check icon', () => {
  mount('en', '/en/news/x?q=1')

  for (const anchor of links()) {
    const current = textAt(anchor, 'desktop') === LANG_LABELS.en
    assert.equal(
      textAt(anchor, 'mobile') === 'EN',
      current,
      'both breakpoints must mark the same link as current',
    )
    assert.equal(
      anchor.getAttribute('aria-current'),
      current ? 'true' : null,
      `expected aria-current="true" only on the ENG link`,
    )
    assert.equal(
      anchor.querySelector('.lucide-check') !== null,
      current,
      'expected a lucide check icon only on the current language link',
    )
  }
})

test('clicking the language button toggles aria-expanded and the list hidden state', () => {
  mount('ua')
  const trigger = button()
  const list = controlledList()

  assert.equal(trigger.getAttribute('aria-expanded'), 'false')
  assert.ok(list.hasAttribute('hidden'))

  click(trigger)
  assert.equal(trigger.getAttribute('aria-expanded'), 'true', 'expected the first click to open')
  assert.ok(!list.hasAttribute('hidden'), 'expected an open list without the hidden attribute')

  click(trigger)
  assert.equal(trigger.getAttribute('aria-expanded'), 'false', 'expected the second click to close')
  assert.ok(list.hasAttribute('hidden'), 'expected a closed hidden list')
})

test('Escape closes the language list and returns focus to the button', () => {
  mount('ua')
  const trigger = button()
  click(trigger)
  assert.equal(trigger.getAttribute('aria-expanded'), 'true')

  act(() => trigger.focus())
  assert.equal(document.activeElement, trigger, 'expected the button to be focused first')

  act(() => {
    trigger.dispatchEvent(
      new window.KeyboardEvent('keydown', {
        key: 'Escape',
        bubbles: true,
        cancelable: true,
      }),
    )
  })

  assert.equal(trigger.getAttribute('aria-expanded'), 'false', 'expected Escape to close the list')
  assert.ok(controlledList().hasAttribute('hidden'))
  assert.equal(document.activeElement, trigger, 'expected focus to stay on the button')
})

test('a pointerdown outside the language nav closes the list', () => {
  mount('ua')
  const trigger = button()
  click(trigger)
  assert.equal(trigger.getAttribute('aria-expanded'), 'true')

  const outside = document.createElement('button')
  outside.type = 'button'
  outside.textContent = 'outside'
  document.body.appendChild(outside)
  act(() => outside.dispatchEvent(new window.Event('pointerdown', { bubbles: true })))

  assert.equal(trigger.getAttribute('aria-expanded'), 'false', 'expected an outside pointerdown to close')
  assert.ok(controlledList().hasAttribute('hidden'))
})

test('focusing a button outside the language nav closes the list', () => {
  mount('ua')
  const trigger = button()
  click(trigger)
  assert.equal(trigger.getAttribute('aria-expanded'), 'true')

  const outside = document.createElement('button')
  outside.type = 'button'
  outside.textContent = 'outside'
  document.body.appendChild(outside)
  act(() => outside.dispatchEvent(new window.Event('focusin', { bubbles: true })))

  assert.equal(trigger.getAttribute('aria-expanded'), 'false', 'expected an outside focusin to close')
  assert.ok(controlledList().hasAttribute('hidden'))
})

test('choosing a language link closes the list', () => {
  mount('ua', '/news/x?q=1#top')
  const trigger = button()
  click(trigger)
  assert.equal(trigger.getAttribute('aria-expanded'), 'true')

  const english = links().find((anchor) => textAt(anchor, 'desktop') === LANG_LABELS.en)
  assert.ok(english, 'expected the ENG link')
  click(english)

  assert.equal(trigger.getAttribute('aria-expanded'), 'false', 'expected a language choice to close')
  assert.ok(controlledList().hasAttribute('hidden'))
})
