import { after, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import { existsSync } from 'node:fs'
import path from 'node:path'

import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import type { ComponentType, ReactElement } from 'react'

import { DICTIONARIES } from '../src/i18n/dictionaries'
import { LanguageContext } from '../src/i18n/language-context'
import type { Lang } from '../src/i18n/langs'
import type { Article, ArticleDetail, Category, LatestNewsItem } from '../src/types'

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
const assetExtensions = new Set(['.jpg', '.jpeg', '.png', '.svg', '.webp'])

moduleInternals._resolveFilename = function resolveAlias(request, ...rest) {
  const target = request.startsWith('@/') ? path.join(compiledSrcRoot, request.slice(2)) : request
  if (assetExtensions.has(path.extname(target)) && !existsSync(target)) return target
  return originalResolveFilename.call(moduleInternals, target, ...rest)
}

const originalJpgLoader = require.extensions['.jpg']
require.extensions['.jpg'] = (module, filename) => {
  module.exports = filename
}

interface CategoryNewsState {
  articles: unknown[]
  loading: boolean
  error: string | null
  page: number
  hasNextPage: boolean
  retry: () => Promise<void>
  nextPage: () => void
  previousPage: () => void
}

// Static rendering cannot reach the hook's error branch through fetch; the hook
// is replaced with a controllable state so the error/retry markup is observable.
const categoryNewsState: CategoryNewsState = {
  articles: [],
  loading: true,
  error: null,
  page: 1,
  hasNextPage: false,
  retry: async () => undefined,
  nextPage: () => undefined,
  previousPage: () => undefined,
}

moduleInternals._load = function loadWithCategoryNews(request, ...rest) {
  if (request === '@/hooks/use-category-news') {
    return { __esModule: true, default: () => categoryNewsState }
  }
  return originalLoad.call(moduleInternals, request, ...rest)
}

after(() => {
  moduleInternals._resolveFilename = originalResolveFilename
  moduleInternals._load = originalLoad
  if (originalJpgLoader) require.extensions['.jpg'] = originalJpgLoader
  else delete require.extensions['.jpg']
})

// Components are loaded dynamically, after the alias and asset hooks are live.
type NewsCardComponent = ComponentType<{
  article: Article
  large?: boolean
  showCategory?: boolean
}>
type HeroComponent = ComponentType<{ mainEvent?: Article | null }>
type LatestNewsComponent = ComponentType<{ items: LatestNewsItem[] }>
type ArticleContentComponent = ComponentType<{ article: ArticleDetail }>

let NewsCard: NewsCardComponent | undefined
let Hero: HeroComponent | undefined
let LatestNews: LatestNewsComponent | undefined
let ArticleContent: ArticleContentComponent | undefined
let News: ComponentType | undefined
let Feed: ComponentType | undefined
let CategoryPage: ComponentType<{ category: Category }> | undefined
let Search: ComponentType | undefined

async function loadComponents(): Promise<void> {
  NewsCard ??= (await import('../src/components/NewsCard')).default
  Hero ??= (await import('../src/sections/Hero')).default
  LatestNews ??= (await import('../src/sections/LatestNews')).default
  ArticleContent ??= (await import('../src/pages/Article')).ArticleContent
  News ??= (await import('../src/sections/News')).default
  Feed ??= (await import('../src/pages/Feed')).default
  CategoryPage ??= (await import('../src/pages/Category')).default
  Search ??= (await import('../src/pages/Search')).default
}

function render(element: ReactElement, lang: Lang, entry = '/news/x'): string {
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={[entry]}>
      <LanguageContext.Provider value={lang}>{element}</LanguageContext.Provider>
    </MemoryRouter>,
  )
}

function textOf(html: string): string {
  return html.replace(/<[^>]*>/g, ' ').replace(/&#x27;/g, "'").replace(/\s+/g, ' ').trim()
}

/** Contents of elements that carry a lang attribute, to check fallback markup. */
function contentsWithLang(html: string, lang: string): string[] {
  const found: string[] = []
  const startTags = /<([a-z][a-z0-9]*)\b([^>]*)>/gi
  let match: RegExpExecArray | null = startTags.exec(html)

  while (match) {
    const tag = match[1]
    const attributes = match[2]
    if (new RegExp(`(?:^|\\s)lang="${lang}"(?:\\s|$)`).test(attributes)) {
      const rest = html.slice(startTags.lastIndex)
      const end = rest.search(new RegExp(`</${tag}>`, 'i'))
      if (end !== -1) found.push(textOf(rest.slice(0, end)))
    }
    match = startTags.exec(html)
  }

  return found
}

function makeArticle(overrides: Partial<Article> = {}): Article {
  return {
    id: 'news-slug',
    category: 'Політика',
    title: 'Заголовок новини',
    excerpt: 'Короткий опис',
    views: '10',
    publishedAt: '12:00',
    coverUrl: '',
    ...overrides,
  }
}

test('NewsCard uses the dictionary for labels and marks a fallback-language card', async () => {
  await loadComponents()
  assert.ok(NewsCard, 'NewsCard must be loaded')
  assert.notEqual(DICTIONARIES.ru.categories['Політика'], DICTIONARIES.ua.categories['Політика'])

  const Card = NewsCard
  const html = render(
    <Card article={makeArticle({ lang: 'ua' })} showCategory />,
    'ru',
  )
  const dictionary = DICTIONARIES.ru

  assert.ok(html.includes('href="/ru/news/news-slug"'), `expected a localized article link:\n${html}`)
  assert.ok(
    html.includes(`aria-label="${dictionary.news.readArticle('Заголовок новини')}"`),
    `expected the translated read-article label:\n${html}`,
  )
  assert.ok(
    html.includes(dictionary.categories['Політика']),
    `expected the translated category badge:\n${html}`,
  )

  const marked = contentsWithLang(html, 'uk')
  assert.ok(
    marked.some((content) => content.includes('Заголовок новини')),
    `expected lang="uk" on the fallback title:\n${html}`,
  )
  assert.ok(
    marked.some((content) => content.includes('Короткий опис')),
    `expected lang="uk" on the fallback excerpt:\n${html}`,
  )

  const sameLanguage = render(<Card article={makeArticle({ lang: 'ru' })} />, 'ru')
  assert.equal(
    sameLanguage.includes('lang="ru"'),
    false,
    `content in the page language needs no lang attribute:\n${sameLanguage}`,
  )
})

test('Hero shows dictionary text, a localized link and the fallback lang attribute', async () => {
  await loadComponents()
  assert.ok(Hero, 'Hero must be loaded')
  const HeroSection = Hero
  const dictionary = DICTIONARIES.en

  const fallback = render(<HeroSection />, 'en')
  for (const text of [dictionary.home.heroTitleStart, dictionary.home.heroTitleEnd, dictionary.home.heroDescription]) {
    assert.ok(fallback.includes(text), `expected «${text}» in the English hero:\n${fallback}`)
  }

  const withEvent = render(
    <HeroSection mainEvent={makeArticle({ title: 'Головна подія', excerpt: 'Анонс', lang: 'ua' })} />,
    'en',
  )
  assert.ok(
    withEvent.includes('href="/en/news/news-slug"'),
    `expected a localized hero link:\n${withEvent}`,
  )
  assert.ok(
    contentsWithLang(withEvent, 'uk').some((content) => content.includes('Головна подія')),
    `expected the fallback title to be marked lang="uk":\n${withEvent}`,
  )
})

test('LatestNews uses translated headings and localized links', async () => {
  await loadComponents()
  assert.ok(LatestNews, 'LatestNews must be loaded')
  const Strip = LatestNews
  const dictionary = DICTIONARIES.ru
  const items: LatestNewsItem[] = [{ id: 'item-1', title: 'Новина', time: '12:00', source: 'Політика' }]

  const html = render(<Strip items={items} />, 'ru')

  assert.ok(html.includes(dictionary.news.latestNews), `expected the translated heading:\n${html}`)
  assert.ok(html.includes(dictionary.news.allNewsLink), `expected «Всі новини»:\n${html}`)
  assert.ok(html.includes('href="/ru/news"'), `expected the localized all-news link:\n${html}`)
  assert.ok(html.includes('href="/ru/news/item-1"'), `expected a localized item link:\n${html}`)
})

test('News, Feed and Category show translated loading, filter and pagination strings', async () => {
  await loadComponents()
  assert.ok(News && Feed && CategoryPage, 'page components must be loaded')

  const dictionary = DICTIONARIES.en
  const NewsSection = News
  const FeedPage = Feed
  const Category = CategoryPage

  const newsHtml = render(<NewsSection />, 'en')
  assert.ok(newsHtml.includes(dictionary.news.mainNews), `expected the translated heading:\n${newsHtml}`)
  assert.ok(newsHtml.includes(dictionary.news.loading), `expected the translated loading text:\n${newsHtml}`)
  assert.ok(newsHtml.includes(dictionary.news.previous), `expected the translated «Назад»:\n${newsHtml}`)
  assert.ok(newsHtml.includes(dictionary.news.next), `expected the translated «Далі»:\n${newsHtml}`)
  assert.ok(newsHtml.includes(dictionary.news.page(1)), `expected the translated page label:\n${newsHtml}`)

  categoryNewsState.loading = false
  categoryNewsState.error = 'Не вдалося завантажити новини'
  const feedHtml = render(<FeedPage />, 'en', '/en/news')
  for (const label of [dictionary.news.allNews, dictionary.categories['Політика'], dictionary.categories['Політика']]) {
    assert.ok(feedHtml.includes(label), `expected the translated filter «${label}»:\n${feedHtml}`)
  }
  assert.ok(feedHtml.includes(dictionary.news.filterLabel), `expected the filter label:\n${feedHtml}`)
  assert.ok(feedHtml.includes(dictionary.news.retry), `expected the retry label:\n${feedHtml}`)
  categoryNewsState.loading = true
  categoryNewsState.error = null

  const categoryHtml = render(<Category category="Політика" />, 'en', '/en/politics')
  assert.ok(
    categoryHtml.includes(dictionary.categories['Політика']),
    `expected the translated rubric heading:\n${categoryHtml}`,
  )
  assert.ok(categoryHtml.includes(dictionary.news.loading), `expected the loading text:\n${categoryHtml}`)
})

test('Article shows the translated source label and marks fallback content', async () => {
  await loadComponents()
  assert.ok(ArticleContent, 'ArticleContent must be loaded')
  const Content = ArticleContent
  const dictionary = DICTIONARIES.en
  const article: ArticleDetail = {
    ...makeArticle({ title: 'Заголовок', excerpt: 'Опис', lang: 'ua' }),
    text: 'Повний текст',
    source: 'Reuters',
  }

  const html = render(<Content article={article} />, 'en')

  assert.ok(html.includes(dictionary.article.source), `expected the translated source label:\n${html}`)
  assert.ok(
    contentsWithLang(html, 'uk').some((part) => part.includes('Заголовок')),
    `expected the fallback title to be marked lang="uk":\n${html}`,
  )
  assert.ok(!html.includes('Джерело:'), `the Ukrainian source label must not leak:\n${html}`)
})

test('Search uses translated placeholder, label and messages', async () => {
  await loadComponents()
  assert.ok(Search, 'Search must be loaded')
  const SearchPage = Search
  const dictionary = DICTIONARIES.ru
  assert.notEqual(
    dictionary.search.placeholder,
    DICTIONARIES.ua.search.placeholder,
    'the Russian dictionary must be a real translation',
  )
  const html = render(<SearchPage />, 'ru', '/ru/search')

  assert.ok(
    html.includes(`placeholder="${dictionary.search.placeholder}"`),
    `expected the translated placeholder:\n${html}`,
  )
  assert.ok(
    html.includes(`aria-label="${dictionary.search.label}"`),
    `expected the translated search label:\n${html}`,
  )
  assert.ok(
    !html.includes(DICTIONARIES.ua.search.nothingFound),
    `no Ukrainian empty-state message before a search:\n${html}`,
  )
})
