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

import { BREAKPOINTS, markupAt, type Breakpoint } from './testdata/breakpoint'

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
  getElement: () => ReactElement,
  lang: Lang,
  entry: string,
): Promise<string> {
  // The element must be created after loadChrome() has replaced the stub components.
  return loadChrome().then(() =>
    renderToStaticMarkup(
      <MemoryRouter initialEntries={[entry]}>
        <LanguageContext.Provider value={lang}>{getElement()}</LanguageContext.Provider>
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

function textAtBreakpoint(html: string, breakpoint: Breakpoint): string {
  return visibleText(markupAt(html, breakpoint))
}

function buttons(html: string): string[] {
  const contents: string[] = []
  const pattern = /<button\b[^>]*>([\s\S]*?)<\/button>/g
  let match: RegExpExecArray | null = pattern.exec(html)

  while (match) {
    contents.push(match[1])
    match = pattern.exec(html)
  }
  return contents
}

interface ThemeStrings {
  theme: { toLight: string; toDark: string }
}

function themeStrings(lang: Lang): { toLight: string; toDark: string } {
  const theme = (DICTIONARIES[lang] as unknown as Partial<ThemeStrings>).theme
  assert.ok(theme, `expected the ${lang} dictionary to define theme strings`)
  return theme
}

function labelledTags(
  html: string,
  tag: 'nav' | 'a' | 'button',
  label: string,
): Array<{ index: number; markup: string }> {
  const found: Array<{ index: number; markup: string }> = []
  const pattern = new RegExp(`<${tag}\\b[^>]*>`, 'g')
  let match: RegExpExecArray | null = pattern.exec(html)

  while (match) {
    if (match[0].includes(`aria-label="${label}"`)) {
      found.push({ index: match.index, markup: match[0] })
    }
    match = pattern.exec(html)
  }
  return found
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
    DICTIONARIES.ua.nav.links['/sport'].label,
    'the English dictionary must be a real translation',
  )

  for (const lang of ['ru', 'en'] as Lang[]) {
    const html = await renderWithLanguage(() => <Header />, lang, `/${lang}/news`)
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
  const html = await renderWithLanguage(() => <Header />, 'ru', '/ru/news/x')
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
    // The language switcher deliberately points at the same path under other prefixes.
    if (
      Object.values(LANG_LABELS).includes(textAtBreakpoint(link.content, 'desktop')) ||
      ['UA', 'RU', 'EN'].includes(textAtBreakpoint(link.content, 'mobile'))
    ) continue
    const href = attribute(link.attributes, 'href') ?? ''
    assert.ok(
      href === '/ru' || href.startsWith('/ru/') || !href.startsWith('/'),
      `expected every internal header link to carry /ru, got ${href}`,
    )
  }
})

test('Header includes the LanguageSwitcher at every breakpoint', async () => {
  for (const lang of ['ua', 'ru', 'en'] as Lang[]) {
    const html = await renderWithLanguage(() => <Header />, lang, '/news/x')

    assert.ok(
      html.includes(`<nav aria-label="${DICTIONARIES[lang].languageSwitcher}"`),
      `${lang}: expected the language switcher nav in the header:\n${html}`,
    )

    const switcher = await switcherHtml(lang, '/news/x')
    const prefix = `${DICTIONARIES[lang].languageSwitcher}: `
    for (const breakpoint of BREAKPOINTS) {
      const shown = markupAt(switcher, breakpoint)
      assert.deepEqual(
        buttons(shown).map(visibleText),
        [`${prefix}${breakpoint === 'desktop' ? LANG_LABELS[lang] : lang.toUpperCase()}`],
        `${lang}/${breakpoint}: unexpected switcher button text in:\n${shown}`,
      )
      assert.deepEqual(
        anchorsIn(shown).map((link) => visibleText(link.content)),
        breakpoint === 'desktop' ? ['УКР', 'РОС', 'ENG'] : ['UA', 'RU', 'EN'],
        `${lang}/${breakpoint}: unexpected switcher link text in:\n${shown}`,
      )
    }
  }
})

test('Header holds one language switcher, one search link and one theme toggle in that order', async () => {
  const lang: Lang = 'en'
  const dictionary = DICTIONARIES[lang]
  const theme = themeStrings(lang)
  assert.notEqual(theme.toLight, theme.toDark, 'expected two different theme labels')

  const html = await renderWithLanguage(() => <Header />, lang, '/en/news')

  const switchers = labelledTags(html, 'nav', dictionary.languageSwitcher)
  const searches = labelledTags(html, 'a', dictionary.search.label)
  const toggles = [
    ...labelledTags(html, 'button', theme.toLight),
    ...labelledTags(html, 'button', theme.toDark),
  ]

  assert.equal(switchers.length, 1, `expected exactly one language switcher:\n${html}`)
  assert.equal(searches.length, 1, `expected exactly one search link:\n${html}`)
  assert.equal(toggles.length, 1, `expected exactly one theme toggle:\n${html}`)
  assert.ok(
    switchers[0].index < searches[0].index && searches[0].index < toggles[0].index,
    `expected switcher, search link, then theme toggle in the header DOM:\n${html}`,
  )
})

test('LanguageSwitcher links keep path, query and hash while swapping the prefix', async () => {
  assert.notEqual(
    DICTIONARIES.ru.languageSwitcher,
    DICTIONARIES.ua.languageSwitcher,
    'the Russian dictionary must be a real translation',
  )

  const cases: Array<{ lang: Lang; entry: string; expected: Record<Lang, string> }> = [
    {
      lang: 'ru',
      entry: '/ru/news/x?q=1#top',
      expected: { ua: '/news/x?q=1#top', ru: '/ru/news/x?q=1#top', en: '/en/news/x?q=1#top' },
    },
    {
      lang: 'ua',
      entry: '/news/x?q=1',
      expected: { ua: '/news/x?q=1', ru: '/ru/news/x?q=1', en: '/en/news/x?q=1' },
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
      links.map((link) => textAtBreakpoint(link.content, 'desktop')),
      ['УКР', 'РОС', 'ENG'],
      `expected exactly the three switcher links on desktop in:\n${html}`,
    )
    assert.deepEqual(
      links.map((link) => textAtBreakpoint(link.content, 'mobile')),
      ['UA', 'RU', 'EN'],
      `expected exactly the three switcher links on mobile in:\n${html}`,
    )

    for (const target of ['ua', 'ru', 'en'] as Lang[]) {
      const link = links.find(
        (candidate) => textAtBreakpoint(candidate.content, 'desktop') === LANG_LABELS[target],
      )
      assert.ok(link, `expected the ${target} switcher link in:\n${html}`)
      const mobileLink = links.find(
        (candidate) => textAtBreakpoint(candidate.content, 'mobile') === target.toUpperCase(),
      )
      assert.equal(mobileLink, link, `${target}: both breakpoints must pick the same link`)
      assert.equal(
        attribute(link.attributes, 'href'),
        expected[target],
        `${target} switcher link in ${entry}`,
      )

      const current = attribute(link.attributes, 'aria-current')
      if (target === lang) {
        assert.equal(
          current,
          'true',
          `expected aria-current="true" on the active ${target} link in:\n${html}`,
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
    DICTIONARIES.ua.footer.contacts,
    'the English dictionary must be a real translation',
  )

  const lang: Lang = 'en'
  const html = await renderWithLanguage(() => <Footer />, lang, '/en/news')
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
