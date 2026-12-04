import { after, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import type { ComponentType, ReactElement } from 'react'

import { DICTIONARIES } from '../src/i18n/dictionaries'
import { LanguageContext } from '../src/i18n/language-context'
import { LANG_LABELS, type Lang } from '../src/i18n/langs'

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

after(() => {
  moduleInternals._resolveFilename = originalResolveFilename
})

let Header: ComponentType = () => null
let Footer: ComponentType = () => null
let LanguageSwitcher: ComponentType = () => null
let loadedChrome = false

async function loadChrome(): Promise<void> {
  if (loadedChrome) return
  loadedChrome = true
  Header = (await import('../src/sections/Header')).default
  Footer = (await import('../src/sections/Footer')).default
  LanguageSwitcher = (await import('../src/components/LanguageSwitcher')).default
}

function renderWithLanguage(
  element: ReactElement,
  lang: Lang,
  entry: string,
): Promise<string> {
  return loadChrome().then(() =>
    renderToStaticMarkup(
      <MemoryRouter initialEntries={[entry]}>
        <LanguageContext.Provider value={lang}>{element}</LanguageContext.Provider>
      </MemoryRouter>,
    ),
  )
}

interface Anchor {
  attributes: string
  content: string
}

function anchorsIn(html: string): Anchor[] {
  const anchors: Anchor[] = []
  const pattern = /<a\b([^>]*)>([\s\S]*?)<\/a>/g
  let match: RegExpExecArray | null = pattern.exec(html)

  while (match) {
    anchors.push({ attributes: match[1], content: match[2] })
    match = pattern.exec(html)
  }

  return anchors
}

function attribute(attributes: string, name: string): string | undefined {
  return attributes.match(new RegExp(`(?:^|\\s)${name}="([^"]*)"`))?.[1]
}

function visibleText(html: string): string {
  return html.replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim()
}

async function switcherHtml(lang: Lang, entry: string): Promise<string> {
  await loadChrome()
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={[entry]}>
      <LanguageContext.Provider value={lang}>
        <LanguageSwitcher />
      </LanguageContext.Provider>
    </MemoryRouter>,
  )
}

test('Header takes its navigation labels from the current language dictionary', async () => {
  assert.notEqual(
    DICTIONARIES.en.nav.links['/sport'].label,
    DICTIONARIES.uk.nav.links['/sport'].label,
    'the English dictionary must be a real translation',
  )

  for (const lang of ['ru', 'en'] as Lang[]) {
    const html = await renderWithLanguage(<Header />, lang, `/${lang}/news`)
    const dictionary = DICTIONARIES[lang]

    for (const [path, link] of Object.entries(dictionary.nav.links)) {
      const label = link.shortLabel ?? link.label
      assert.ok(
        html.includes(`>${label}<`),
        `${lang}: expected the translated label «${label}» for ${path} in:\n${html}`,
      )
    }
    assert.ok(
      html.includes(`aria-label="${dictionary.search.label}"`),
      `${lang}: expected the translated search label in:\n${html}`,
    )
  }
})

test('every header link is localized on a /ru page', async () => {
  const html = await renderWithLanguage(<Header />, 'ru', '/ru/news/x')
  const links = anchorsIn(html)

  const logo = links.find((link) => link.content.includes('aria-label="МАНДАТ"'))
  assert.ok(logo, `expected the logo link in:\n${html}`)
  assert.equal(attribute(logo.attributes, 'href'), '/ru')

  const politicsLabel = DICTIONARIES.ru.nav.links['/politics'].label
  const politics = links.find((link) => visibleText(link.content) === politicsLabel)
  assert.ok(politics, `expected the «${politicsLabel}» link in:\n${html}`)
  assert.equal(attribute(politics.attributes, 'href'), '/ru/politics')

  const search = links.find(
    (link) => attribute(link.attributes, 'aria-label') === DICTIONARIES.ru.search.label,
  )
  assert.ok(search, `expected the magnifier link in:\n${html}`)
  assert.equal(attribute(search.attributes, 'href'), '/ru/search')

  for (const link of links) {
    const href = attribute(link.attributes, 'href') ?? ''
    assert.ok(
      href === '/ru' || href.startsWith('/ru/') || !href.startsWith('/'),
      `expected every internal header link to carry /ru, got ${href}`,
    )
  }
})

test('Header includes the LanguageSwitcher at every breakpoint', async () => {
  for (const lang of ['uk', 'ru', 'en'] as Lang[]) {
    const html = await renderWithLanguage(<Header />, lang, '/news/x')

    assert.ok(
      html.includes(`<nav aria-label="${DICTIONARIES[lang].languageSwitcher}"`),
      `${lang}: expected the language switcher nav in the header:\n${html}`,
    )
    for (const label of Object.values(LANG_LABELS)) {
      assert.ok(html.includes(`>${label}<`), `${lang}: expected ${label} in the header:\n${html}`)
    }
  }
})

test('LanguageSwitcher links keep path, query and hash while swapping the prefix', async () => {
  assert.notEqual(
    DICTIONARIES.ru.languageSwitcher,
    DICTIONARIES.uk.languageSwitcher,
    'the Russian dictionary must be a real translation',
  )

  const cases: Array<{ lang: Lang; entry: string; expected: Record<Lang, string> }> = [
    {
      lang: 'ru',
      entry: '/ru/news/x?q=1#top',
      expected: { uk: '/news/x?q=1#top', ru: '/ru/news/x?q=1#top', en: '/en/news/x?q=1#top' },
    },
    {
      lang: 'uk',
      entry: '/news/x?q=1',
      expected: { uk: '/news/x?q=1', ru: '/ru/news/x?q=1', en: '/en/news/x?q=1' },
    },
  ]

  for (const { lang, entry, expected } of cases) {
    const html = await switcherHtml(lang, entry)
    assert.ok(
      html.includes(`<nav aria-label="${DICTIONARIES[lang].languageSwitcher}"`),
      `expected the translated switcher label in:\n${html}`,
    )

    const links = anchorsIn(html)
    assert.deepEqual(
      links.map((link) => visibleText(link.content)),
      ['УКР', 'РОС', 'ENG'],
      `expected exactly the three switcher links in:\n${html}`,
    )

    for (const target of ['uk', 'ru', 'en'] as Lang[]) {
      const link = links.find((candidate) => visibleText(candidate.content) === LANG_LABELS[target])
      assert.ok(link, `expected the ${target} switcher link in:\n${html}`)
      assert.equal(
        attribute(link.attributes, 'href'),
        expected[target],
        `${target} switcher link in ${entry}`,
      )

      const current = attribute(link.attributes, 'aria-current')
      if (target === lang) {
        assert.ok(
          current === 'true' || current === 'page',
          `expected aria-current on the active ${target} link in:\n${html}`,
        )
      } else {
        assert.equal(current, undefined, `no aria-current on the ${target} link in:\n${html}`)
      }
    }
  }
})

test('Footer column titles, links and copyright follow the page language', async () => {
  assert.notEqual(
    DICTIONARIES.en.footer.contacts,
    DICTIONARIES.uk.footer.contacts,
    'the English dictionary must be a real translation',
  )

  const lang: Lang = 'en'
  const html = await renderWithLanguage(<Footer />, lang, '/en/news')
  const dictionary = DICTIONARIES[lang]
  const year = new Date().getFullYear()

  for (const text of [
    dictionary.footer.aboutTitle,
    dictionary.footer.sectionsTitle,
    dictionary.footer.rules,
    dictionary.footer.editorialPolicy,
    dictionary.footer.advertising,
    dictionary.footer.about,
    dictionary.footer.contacts,
    dictionary.footer.copyright(year),
    dictionary.nav.links['/politics'].label,
  ]) {
    assert.ok(html.includes(text), `expected «${text}» in the /en footer:\n${html}`)
  }

  const links = anchorsIn(html)
  const hrefs = links.map((link) => attribute(link.attributes, 'href'))
  for (const path of ['/en/rules', '/en/contacts', '/en/politics']) {
    assert.ok(hrefs.includes(path), `expected ${path} in the /en footer:\n${html}`)
  }
  assert.ok(
    !hrefs.includes('/rules') && !hrefs.includes('/politics'),
    `footer links must be localized:\n${html}`,
  )
})
