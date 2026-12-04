import { after, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'

import { renderToStaticMarkup } from 'react-dom/server'
import type { ReactElement } from 'react'

import LanguageLayout from '../src/i18n/LanguageLayout'
import { DICTIONARIES } from '../src/i18n/dictionaries'
import { useLang, useLocalizedPath, useT } from '../src/i18n/hooks'
import { LanguageContext } from '../src/i18n/language-context'
import type { Lang } from '../src/i18n/langs'

// The repository has no DOM renderer. Real hooks are exercised through
// react-dom/server; only useEffect is captured so the LanguageLayout side
// effect can be run explicitly and observed on a minimal document object.
interface ModuleLoader {
  _load: (request: string, parent?: unknown, isMain?: boolean) => unknown
}

const moduleLoader = Module as unknown as ModuleLoader
const originalLoad = moduleLoader._load
const capturedEffects: Array<() => void | (() => void)> = []

moduleLoader._load = function loadWithCapturedEffects(request, parent, isMain) {
  const loaded = originalLoad.call(moduleLoader, request, parent, isMain)

  if (request === 'react') {
    return {
      ...(loaded as Record<string, unknown>),
      useEffect: (effect: () => void | (() => void)) => {
        capturedEffects.push(effect)
      },
    }
  }

  return loaded
}

function Probe() {
  const lang = useLang()
  const dictionary = useT()
  const localize = useLocalizedPath()

  return <span>{`${lang}|${dictionary.nav.home}|${localize('/news/x')}`}</span>
}

function probeText(element: ReactElement): string {
  const html = renderToStaticMarkup(element)
  const match = html.match(/<span>([\s\S]*?)<\/span>/)
  assert.ok(match, `expected the probe output in:\n${html}`)
  return match[1].replace(/&quot;/g, '"').replace(/&#x27;/g, "'")
}

const originalDocumentDescriptor = Object.getOwnPropertyDescriptor(globalThis, 'document')

function withDocument(run: () => void): void {
  Object.defineProperty(globalThis, 'document', {
    value: { documentElement: { lang: '' } },
    configurable: true,
    writable: true,
  })
  try {
    run()
  } finally {
    if (originalDocumentDescriptor) Object.defineProperty(globalThis, 'document', originalDocumentDescriptor)
    else delete (globalThis as Record<string, unknown>).document
  }
}

function runCapturedEffects(): void {
  const effects = capturedEffects.splice(0)
  for (const effect of effects) effect()
}

after(() => {
  moduleLoader._load = originalLoad
})

test('hooks outside a LanguageLayout use the default Ukrainian language', () => {
  const [lang, home, path] = probeText(<Probe />).split('|')

  assert.equal(lang, 'uk')
  assert.equal(home, DICTIONARIES.uk.nav.home)
  assert.equal(path, '/news/x')
})

test('useLang, useT and useLocalizedPath follow the language provided by LanguageContext', () => {
  for (const lang of ['ru', 'en'] as Lang[]) {
    const [actualLang, home, path] = probeText(
      <LanguageContext.Provider value={lang}>
        <Probe />
      </LanguageContext.Provider>,
    ).split('|')

    assert.equal(actualLang, lang)
    assert.equal(home, DICTIONARIES[lang].nav.home, `${lang} dictionary must be used by useT`)
    assert.equal(path, lang === 'ru' ? '/ru/news/x' : '/en/news/x')
  }
})

test('LanguageLayout provides its lang prop to the child route outlet', () => {
  for (const lang of ['uk', 'ru', 'en'] as Lang[]) {
    const tree = LanguageLayout({ lang }) as ReactElement
    const provider = tree.props as { value?: unknown; children?: unknown }

    assert.equal(provider.value, lang, `LanguageLayout must provide ${lang} to child routes`)
    assert.ok(provider.children, 'LanguageLayout must render an outlet for child routes')
  }
})

test('LanguageLayout writes the language to document.documentElement.lang', () => {
  withDocument(() => {
    for (const lang of ['ru', 'en', 'uk'] as Lang[]) {
      LanguageLayout({ lang })
      runCapturedEffects()
      assert.equal(
        (document.documentElement as { lang?: string }).lang,
        lang,
        `document.documentElement.lang must follow the ${lang} layout`,
      )
    }
  })
})

test('LanguageLayout does not fail when there is no document (server rendering)', () => {
  delete (globalThis as Record<string, unknown>).document
  assert.doesNotThrow(() => {
    LanguageLayout({ lang: 'en' })
    runCapturedEffects()
  })
})
