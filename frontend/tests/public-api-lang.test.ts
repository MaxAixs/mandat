import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { LANG_LOCALES, type Lang } from '../src/i18n/langs'
import type { PublicNews } from '../src/api/news'

// src/api/index.ts imports '@/api/news'; Node needs the alias at runtime.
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

type NewsApi = typeof import('../src/api/news')
type HomeApi = typeof import('../src/api')

let newsApi: NewsApi | undefined
let api: HomeApi | undefined

before(async () => {
  newsApi = await import('../src/api/news')
  api = await import('../src/api')
})

after(() => {
  moduleInternals._resolveFilename = originalResolveFilename
})

const PUBLIC_NEWS_URL = '/api/news'
const originalFetch = globalThis.fetch
const PUBLISHED_AT = '2026-10-25T14:35:00Z'

let requested: Array<{ url: string; init?: RequestInit }> = []

function respondWith(body: unknown): void {
  globalThis.fetch = async (input, init) => {
    requested.push({ url: String(input), init })
    return new Response(JSON.stringify(body), { status: 200 })
  }
}

function requireNewsApi(): NewsApi {
  assert.ok(newsApi, 'the news API module must be loaded')
  return newsApi
}

function requireApi(): HomeApi {
  assert.ok(api, 'the public API module must be loaded')
  return api
}

function paramsOf(url: string): URLSearchParams {
  return new URL(url, 'http://localhost').searchParams
}

function pathOf(url: string): string {
  return new URL(url, 'http://localhost').pathname
}

function makeItem(overrides: Partial<PublicNews> = {}): PublicNews {
  return {
    slug: 'news-1',
    category: 'Політика',
    title: 'Заголовок',
    description: 'Опис',
    cover_url: '',
    main_event: false,
    views: 12400,
    published_at: PUBLISHED_AT,
    lang: 'ua',
    ...overrides,
  }
}

function listBody(lang: Lang = 'ua') {
  return { items: [makeItem({ lang })], page: 1, limit: 20 }
}

function detailBody(lang: Lang = 'ua') {
  return {
    ...makeItem({ lang }),
    text: 'Текст новини',
    video: null,
    images: [],
  }
}

afterEach(() => {
  requested = []
  globalThis.fetch = originalFetch
})

test('listPublicNews sends lang only for translated languages', async () => {
  for (const [lang, expected] of [
    ['ru', 'ru'],
    ['en', 'en'],
  ] as Array<[Lang, string]>) {
    requested = []
    respondWith(listBody(lang))

    await requireNewsApi().listPublicNews(2, 5, 'Політика', lang)

    assert.equal(requested.length, 1)
    assert.equal(pathOf(requested[0].url), `${PUBLIC_NEWS_URL}`)
    assert.equal(paramsOf(requested[0].url).get('page'), '2')
    assert.equal(paramsOf(requested[0].url).get('limit'), '5')
    assert.equal(paramsOf(requested[0].url).get('category'), 'Політика')
    assert.equal(paramsOf(requested[0].url).get('lang'), expected)
  }

  for (const call of [
    () => requireNewsApi().listPublicNews(),
    () => requireNewsApi().listPublicNews(1, 20, undefined, 'ua'),
  ]) {
    requested = []
    respondWith(listBody('ua'))
    await call()
    assert.equal(paramsOf(requested[0].url).has('lang'), false, 'ua must stay the API default')
  }
})

test('listHomeNews, getPublicHero and getPublicNews carry the requested language', async () => {
  requested = []
  respondWith(listBody('ru'))
  await requireNewsApi().listHomeNews(1, 6, 'ru')
  assert.equal(pathOf(requested[0].url), `${PUBLIC_NEWS_URL}/home`)
  assert.equal(paramsOf(requested[0].url).get('lang'), 'ru')

  requested = []
  respondWith({ item: makeItem({ lang: 'en' }) })
  await requireNewsApi().getPublicHero('en')
  assert.equal(pathOf(requested[0].url), `${PUBLIC_NEWS_URL}/hero`)
  assert.equal(paramsOf(requested[0].url).get('lang'), 'en')

  requested = []
  respondWith({ item: makeItem() })
  await requireNewsApi().getPublicHero()
  assert.equal(paramsOf(requested[0].url).has('lang'), false)

  for (const [lang, expectedParam] of [
    ['ru', 'ru'],
    ['en', 'en'],
  ] as Array<[Lang, string]>) {
    requested = []
    respondWith(detailBody(lang))
    const slug = 'світ/огляд 2026'
    await requireNewsApi().getPublicNews(slug, lang)
    assert.equal(pathOf(requested[0].url), `${PUBLIC_NEWS_URL}/${encodeURIComponent(slug)}`)
    assert.equal(paramsOf(requested[0].url).get('lang'), expectedParam)
  }

  requested = []
  respondWith(detailBody())
  await requireNewsApi().getPublicNews('plain-slug')
  assert.equal(paramsOf(requested[0].url).has('lang'), false)
})

test('searchPublicNews carries language and forwards the abort signal', async () => {
  const controller = new AbortController()
  requested = []
  respondWith(listBody('en'))

  await requireNewsApi().searchPublicNews('Київ', 20, { signal: controller.signal, lang: 'en' })

  assert.equal(pathOf(requested[0].url), `${PUBLIC_NEWS_URL}/search`)
  assert.equal(paramsOf(requested[0].url).get('q'), 'Київ')
  assert.equal(paramsOf(requested[0].url).get('limit'), '20')
  assert.equal(paramsOf(requested[0].url).get('lang'), 'en')
  assert.equal(requested[0].init?.signal, controller.signal)

  requested = []
  respondWith(listBody())
  await requireNewsApi().searchPublicNews('Київ', 20)
  assert.equal(paramsOf(requested[0].url).has('lang'), false)
})

test('public mappers pass lang to every feed, article and search request', async () => {
  const cases: Array<{ name: string; call: (lang: Lang) => Promise<unknown>; path?: string }> = [
    {
      name: 'getFeedNews',
      call: (lang) => requireApi().getFeedNews(null, 1, 20, lang),
      path: PUBLIC_NEWS_URL,
    },
    {
      name: 'getCategoryNews',
      call: (lang) => requireApi().getCategoryNews('Політика', 1, 20, lang),
      path: PUBLIC_NEWS_URL,
    },
    {
      name: 'getCategoryLatestNews',
      call: (lang) => requireApi().getCategoryLatestNews('Політика', lang),
      path: PUBLIC_NEWS_URL,
    },
    {
      name: 'getHomeNews',
      call: (lang) => requireApi().getHomeNews(lang),
    },
    {
      name: 'getHomeFeedNews',
      call: (lang) => requireApi().getHomeFeedNews(1, 20, lang),
      path: `${PUBLIC_NEWS_URL}/home`,
    },
    {
      name: 'getPublicNewsArticle',
      call: (lang) => requireApi().getPublicNewsArticle('news-1', lang),
      path: `${PUBLIC_NEWS_URL}/news-1`,
    },
    {
      name: 'searchNews',
      call: (lang) => requireApi().searchNews('Київ', { lang }),
      path: `${PUBLIC_NEWS_URL}/search`,
    },
  ]

  for (const { name, call, path } of cases) {
    requested = []
    respondWith(path?.includes('/search') ? listBody('en') : path?.includes('/news-1') ? detailBody('en') : listBody('en'))

    await call('en')

    assert.ok(requested.length >= 1, `${name}: expected a request`)
    if (path) {
      assert.equal(pathOf(requested[0].url), path, `${name}: wrong endpoint`)
    }
    for (const request of requested) {
      assert.equal(
        paramsOf(request.url).get('lang'),
        'en',
        `${name}: every request must carry lang=en (${request.url})`,
      )
    }
  }
})

test('mapped articles keep the response language and format dates with the language locale', async () => {
  const expectedDate = new Intl.DateTimeFormat(LANG_LOCALES.en, {
    day: '2-digit',
    month: '2-digit',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  }).format(new Date(PUBLISHED_AT))
  const expectedTime = new Intl.DateTimeFormat(LANG_LOCALES.en, {
    hour: '2-digit',
    minute: '2-digit',
  }).format(new Date(PUBLISHED_AT))

  assert.notEqual(expectedDate, new Intl.DateTimeFormat(LANG_LOCALES.ua).format(new Date(PUBLISHED_AT)))

  requested = []
  respondWith({
    ...detailBody('en'),
    source: 'Reuters',
    source_url: 'https://example.com/source',
    author: 'Olena Petrenko',
  })
  const article = await requireApi().getPublicNewsArticle('news-1', 'en')

  assert.equal(article.lang, 'en', 'the API lang must be copied into the article')
  assert.equal(article.publishedAt, expectedDate)
  assert.equal(article.source, 'Reuters')
  assert.equal(article.sourceUrl, 'https://example.com/source')
  assert.equal(article.author, 'Olena Petrenko')

  requested = []
  respondWith(listBody('en'))
  const feed = await requireApi().getFeedNews(null, 1, 20, 'en')

  assert.equal(feed.articles[0].lang, 'en')
  assert.equal(feed.articles[0].publishedAt, expectedDate)

  requested = []
  respondWith(listBody('en'))
  const latest = await requireApi().getCategoryLatestNews('Політика', 'en')

  assert.equal(latest[0].time, expectedTime)
})
