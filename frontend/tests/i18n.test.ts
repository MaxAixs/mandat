import { test } from 'node:test'
import assert from 'node:assert/strict'

import type { Dictionary } from '../src/i18n/dictionary'
import { DICTIONARIES } from '../src/i18n/dictionaries'
import {
  DEFAULT_LANG,
  LANGS,
  LANG_LABELS,
  LANG_HTML,
  LANG_LOCALES,
  isLang,
  langFromPath,
  localizePath,
  stripLangPrefix,
  type Lang,
} from '../src/i18n/langs'
import { uk } from '../src/i18n/uk'

// The dictionaries and the language helpers are plain modules: no rendering or
// fetch mocking is needed here, so every assertion is on their observable values.

function valueAt(dictionary: Dictionary, dottedPath: string): unknown {
  return dottedPath.split('.').reduce<unknown>((current, key) => {
    assert.ok(current && typeof current === 'object', `missing object at ${dottedPath}`)
    return (current as Record<string, unknown>)[key]
  }, dictionary)
}

function pathsOf(value: unknown, prefix = ''): string[] {
  if (typeof value === 'function') return [prefix]
  if (!value || typeof value !== 'object') return [prefix]

  if (Array.isArray(value)) {
    return value.flatMap((entry, index) => pathsOf(entry, prefix ? `${prefix}.${index}` : String(index)))
  }

  return Object.entries(value as Record<string, unknown>).flatMap(([key, entry]) =>
    pathsOf(entry, prefix ? `${prefix}.${key}` : key),
  )
}

function functionPaths(dictionary: Dictionary): string[] {
  return pathsOf(dictionary).filter((path) => typeof valueAt(dictionary, path) === 'function')
}

test('site language constants describe УКР / РОС / ENG and their Intl locales', () => {
  assert.deepEqual(LANGS, ['ua', 'ru', 'en'])
  assert.equal(DEFAULT_LANG, 'ua')
  assert.deepEqual(LANG_LABELS, { ua: 'УКР', ru: 'РОС', en: 'ENG' })
  assert.deepEqual(LANG_LOCALES, { ua: 'uk-UA', ru: 'ru-RU', en: 'en-GB' })
  assert.deepEqual(LANG_HTML, { ua: 'uk', ru: 'ru', en: 'en' })
})

test('isLang accepts only the three site language codes', () => {
  const cases: Array<{ value: unknown; expected: boolean }> = [
    { value: 'ua', expected: true },
    { value: 'ru', expected: true },
    { value: 'en', expected: true },
    { value: 'uk', expected: false },
    { value: 'uk-UA', expected: false },
    { value: 'RU', expected: false },
    { value: '', expected: false },
    { value: null, expected: false },
    { value: undefined, expected: false },
    { value: 1, expected: false },
    { value: {}, expected: false },
  ]

  for (const { value, expected } of cases) {
    assert.equal(isLang(value), expected, `isLang(${JSON.stringify(value)})`)
  }
})

test('langFromPath reads only a whole /ru or /en path segment', () => {
  const cases: Array<{ path: string; expected: Lang }> = [
    { path: '/ru/news/x', expected: 'ru' },
    { path: '/ru', expected: 'ru' },
    { path: '/en', expected: 'en' },
    { path: '/en/search?q=a', expected: 'en' },
    { path: '/', expected: 'ua' },
    { path: '/news/x', expected: 'ua' },
    { path: '/russia', expected: 'ua' },
    { path: '/english', expected: 'ua' },
    { path: '/admin', expected: 'ua' },
    { path: '/admin/login', expected: 'ua' },
  ]

  for (const { path, expected } of cases) {
    assert.equal(langFromPath(path), expected, `langFromPath(${path})`)
  }
})

test('stripLangPrefix removes only a whole /ru or /en prefix', () => {
  const cases: Array<{ path: string; expected: string }> = [
    { path: '/ru/news/x', expected: '/news/x' },
    { path: '/ru', expected: '/' },
    { path: '/en/', expected: '/' },
    { path: '/en/news', expected: '/news' },
    { path: '/news', expected: '/news' },
    { path: '/russia', expected: '/russia' },
    { path: '/', expected: '/' },
  ]

  for (const { path, expected } of cases) {
    assert.equal(stripLangPrefix(path), expected, `stripLangPrefix(${path})`)
  }
})

test('localizePath prefixes paths for ru and en, keeps ua paths and preserves query and hash', () => {
  const cases: Array<{ path: string; lang: Lang; expected: string }> = [
    { path: '/news/x', lang: 'ru', expected: '/ru/news/x' },
    { path: '/', lang: 'en', expected: '/en' },
    { path: '/', lang: 'ru', expected: '/ru' },
    { path: '/news/x', lang: 'ua', expected: '/news/x' },
    { path: '/', lang: 'ua', expected: '/' },
    { path: '/search?q=a#top', lang: 'en', expected: '/en/search?q=a#top' },
    { path: '/news/x?utm=1#top', lang: 'ru', expected: '/ru/news/x?utm=1#top' },
  ]

  for (const { path, lang, expected } of cases) {
    assert.equal(localizePath(path, lang), expected, `localizePath(${path}, ${lang})`)
  }
})

test('ru and en dictionaries repeat every uk key at every level', () => {
  const ukPaths = pathsOf(uk).sort()

  for (const lang of ['ru', 'en'] as const) {
    assert.deepEqual(
      pathsOf(DICTIONARIES[lang]).sort(),
      ukPaths,
      `${lang} must provide exactly the uk dictionary keys`,
    )
  }

  for (const path of ['nav.links./.label', 'nav.links./politics.label', 'categories.Спорт', 'home.currencyNames.EUR', 'home.fuelNames.DIESEL']) {
    for (const lang of ['ru', 'en'] as const) {
      assert.notEqual(valueAt(DICTIONARIES[lang], path), undefined, `${lang}.${path}`)
    }
  }
})

test('function dictionary entries are functions in every language and return translated text', () => {
  const functionPathsUk = functionPaths(uk)
  assert.ok(functionPathsUk.length >= 4, 'expected the uk dictionary to contain function entries')

  for (const lang of ['ru', 'en'] as const) {
    assert.deepEqual(functionPaths(DICTIONARIES[lang]).sort(), functionPathsUk.sort())
    for (const path of functionPathsUk) {
      assert.equal(typeof valueAt(DICTIONARIES[lang], path), 'function', `${lang}.${path}`)
    }
  }

  const samples: Array<{ path: string; args: unknown[] }> = [
    { path: 'news.page', args: [2] },
    { path: 'news.readArticle', args: ['Тестова новина'] },
    { path: 'article.video', args: ['Тест'] },
    { path: 'footer.copyright', args: [2026] },
  ]

  for (const { path, args } of samples) {
    const ukResult = (valueAt(uk, path) as (...parameters: unknown[]) => string)(...args)
    for (const lang of ['ru', 'en'] as const) {
      const fn = valueAt(DICTIONARIES[lang], path) as (...parameters: unknown[]) => string
      const result = fn(...args)
      assert.equal(typeof result, 'string', `${lang}.${path} must return a string`)
      assert.notEqual(result, ukResult, `${lang}.${path} must be a real translation`)
    }
  }
})

test('ru and en are real translations of the interface strings', () => {
  const cases = [
    'nav.home',
    'nav.links./.label',
    'nav.links./politics.label',
    'search.placeholder',
    'news.loading',
    'news.empty',
    'news.allNews',
    'article.source',
    'footer.contacts',
    'categories.Економіка',
    'home.currencyNames.EUR',
  ]

  for (const path of cases) {
    const ukValue = valueAt(uk, path)
    assert.equal(typeof ukValue, 'string', `${path} must be a string`)
    for (const lang of ['ru', 'en'] as const) {
      const value = valueAt(DICTIONARIES[lang], path)
      assert.equal(typeof value, 'string', `${lang}.${path} must be a string`)
      assert.notEqual(value, ukValue, `${lang}.${path} must differ from uk`)
      assert.notEqual((value as string).trim(), '', `${lang}.${path} must not be empty`)
    }
  }
})

test('every English interface string is free of Cyrillic characters', () => {
  const cyrillic = /[\u0400-\u052F]/
  const values: Array<{ path: string; value: string }> = []

  const collect = (node: unknown, path: string): void => {
    if (typeof node === 'string') {
      values.push({ path, value: node })
      return
    }
    if (typeof node === 'function') {
      const result = (node as (...parameters: unknown[]) => unknown)(2, 'Тестова новина', 2026)
      values.push({ path, value: String(result) })
      return
    }
    if (node && typeof node === 'object') {
      for (const [key, entry] of Object.entries(node as Record<string, unknown>)) {
        collect(entry, path ? `${path}.${key}` : key)
      }
    }
  }

  collect(DICTIONARIES.en, '')
  assert.ok(values.length > 30, 'expected the English dictionary to be populated')
  for (const { path, value } of values) {
    assert.equal(cyrillic.test(value), false, `en.${path} contains Cyrillic: ${value}`)
  }
})
