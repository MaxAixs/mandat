import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import type { PublicNews, PublicNewsListResponse } from '../src/api/news'
import type { CategoryNewsData, HomeNewsData } from '../src/api'

// src/api/index.ts imports '@/api/news'; Node needs the alias resolved at runtime.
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

type NewsApiModule = typeof import('../src/api/news')
type HomeApiModule = typeof import('../src/api')

// SelectionNews mirrors PublicNews without the removed `featured` flag, so
// these fixtures compile both before and after the flag is dropped.
type SelectionNews = Omit<PublicNews, 'featured'>

type PublicHeroResponse = { item: SelectionNews | null }

// getPublicHero, listHomeNews and getHomeFeedNews are specified but not
// exported yet. Declaring them locally keeps this suite compiling so the
// failures stay behavioral instead of type errors.
type ExpectedNewsApi = NewsApiModule & {
  getPublicHero?: () => Promise<PublicHeroResponse>
  listHomeNews?: (page?: number, limit?: number) => Promise<PublicNewsListResponse>
}

type ExpectedHomeApi = HomeApiModule & {
  getHomeFeedNews?: (page?: number, limit?: number) => Promise<CategoryNewsData>
}

let getPublicHero: ExpectedNewsApi['getPublicHero']
let listHomeNews: ExpectedNewsApi['listHomeNews']
let getHomeFeedNews: ExpectedHomeApi['getHomeFeedNews']
let getHomeNews: HomeApiModule['getHomeNews']

before(async () => {
  const newsApi = (await import('../src/api/news')) as ExpectedNewsApi
  const api = (await import('../src/api')) as ExpectedHomeApi
  getPublicHero = newsApi.getPublicHero
  listHomeNews = newsApi.listHomeNews
  getHomeFeedNews = api.getHomeFeedNews
  getHomeNews = api.getHomeNews
})

after(() => {
  moduleInternals._resolveFilename = originalResolveFilename
})

const originalFetch = globalThis.fetch

afterEach(() => {
  globalThis.fetch = originalFetch
})

function makeItem(overrides: Partial<SelectionNews> = {}): SelectionNews {
  return {
    slug: 'test-slug',
    category: 'Міжнародні новини',
    title: 'Тестова новина',
    description: 'Короткий опис',
    cover_url: '',
    main_event: false,
    views: 0,
    published_at: null,
    ...overrides,
  }
}

function localIsoDate(day: number, hour: number, minute: number): string {
  return new Date(2026, 9, day, hour, minute).toISOString()
}

function mockResponse(body: unknown, status = 200): void {
  globalThis.fetch = async () => new Response(JSON.stringify(body), { status })
}

function mockHomeSelection(
  heroBody: unknown,
  listBody: unknown,
  requestedUrls: string[],
): void {
  globalThis.fetch = async (input) => {
    const url = String(input)
    requestedUrls.push(url)
    const body = url === '/api/news/hero' ? heroBody : listBody
    return new Response(JSON.stringify(body), { status: 200 })
  }
}

function requireFunction<T>(fn: T | undefined, name: string): T {
  assert.equal(typeof fn, 'function', `${name} must be exported and callable`)
  return fn as T
}

function assertNoFeatured(value: object, label: string): void {
  assert.equal(
    'featured' in value,
    false,
    `expected ${label} to carry no featured key in:\n${JSON.stringify(value)}`,
  )
}

// ---------------------------------------------------------------------------
// getPublicHero: GET /api/news/hero
// ---------------------------------------------------------------------------

test('getPublicHero requests the hero endpoint and passes the item through', async () => {
  const hero = makeItem({
    slug: 'hero-assigned',
    title: 'Призначена головна подія',
    hero: true,
    main_event: false,
    published_at: localIsoDate(20, 9, 0),
  })
  let requestedUrl = ''
  globalThis.fetch = async (input) => {
    requestedUrl = String(input)
    return new Response(JSON.stringify({ item: hero }), { status: 200 })
  }

  const result = await requireFunction(getPublicHero, 'getPublicHero')()

  assert.equal(requestedUrl, '/api/news/hero')
  assert.deepEqual(result, { item: hero })
})

test('getPublicHero maps a null item', async () => {
  let requestedUrl = ''
  globalThis.fetch = async (input) => {
    requestedUrl = String(input)
    return new Response(JSON.stringify({ item: null }), { status: 200 })
  }

  const result = await requireFunction(getPublicHero, 'getPublicHero')()

  assert.equal(requestedUrl, '/api/news/hero')
  assert.deepEqual(result, { item: null })
})

test('getPublicHero surfaces backend errors', async () => {
  mockResponse({ error: { message: 'Hero lookup failed' } }, 404)

  await assert.rejects(requireFunction(getPublicHero, 'getPublicHero')(), /Hero lookup failed/)
})

// ---------------------------------------------------------------------------
// listHomeNews: GET /api/news/home?page&limit
// ---------------------------------------------------------------------------

test('listHomeNews requests the home feed with page and limit', async () => {
  const cases = [
    {
      name: 'uses the default first page with 20 items',
      page: undefined,
      limit: undefined,
      expectedUrl: '/api/news/home?page=1&limit=20',
    },
    {
      name: 'forwards a custom page and limit',
      page: 3,
      limit: 10,
      expectedUrl: '/api/news/home?page=3&limit=10',
    },
  ]

  for (const { name, page, limit, expectedUrl } of cases) {
    let requestedUrl = ''
    globalThis.fetch = async (input) => {
      requestedUrl = String(input)
      return new Response(JSON.stringify({ items: [], page: 1, limit: 20 }), { status: 200 })
    }

    const result = await requireFunction(listHomeNews, 'listHomeNews')(page, limit)

    assert.equal(requestedUrl, expectedUrl, `${name}: unexpected home feed URL`)
    assert.deepEqual(result, { items: [], page: 1, limit: 20 })
  }
})

test('listHomeNews passes the backend payload through', async () => {
  const items = [
    makeItem({ slug: 'hero-in-list', title: 'Головна подія', hero: true, published_at: localIsoDate(25, 9, 0) }),
    makeItem({ slug: 'regular', title: 'Звичайна новина', published_at: localIsoDate(24, 9, 0) }),
  ]
  let requestedUrl = ''
  globalThis.fetch = async (input) => {
    requestedUrl = String(input)
    return new Response(JSON.stringify({ items, page: 2, limit: 2 }), { status: 200 })
  }

  const result = await requireFunction(listHomeNews, 'listHomeNews')(2, 2)

  assert.equal(requestedUrl, '/api/news/home?page=2&limit=2')
  assert.deepEqual(result, { items, page: 2, limit: 2 })
})

// ---------------------------------------------------------------------------
// getHomeNews: hero endpoint plus chronological latestNews and ticker
// ---------------------------------------------------------------------------

test('getHomeNews requests both the hero and the public list endpoints', async () => {
  const hero = makeItem({
    slug: 'hero-assigned',
    title: 'Призначена головна подія',
    hero: true,
    published_at: localIsoDate(20, 9, 0),
  })
  const requestedUrls: string[] = []
  mockHomeSelection(
    { item: hero },
    { items: [makeItem({ slug: 'regular', published_at: localIsoDate(25, 9, 0) })], page: 1, limit: 20 },
    requestedUrls,
  )

  const result: HomeNewsData = await getHomeNews()

  assert.deepEqual(
    [...requestedUrls].sort(),
    ['/api/news/hero', '/api/news?page=1&limit=20'],
    'expected the home page to load the hero and the public list',
  )
  assert.ok(result.mainEvent, 'expected mainEvent to be mapped from the hero item')
  assert.equal(result.mainEvent.id, 'hero-assigned')
})

test('getHomeNews maps mainEvent from the hero item with newest-first secondary feeds', async () => {
  const hero = makeItem({
    slug: 'hero-assigned',
    category: 'Міжнародні новини',
    title: 'Призначена головна подія',
    description: 'Стислий опис головної події',
    cover_url: 'https://cdn.example.com/hero.jpg',
    hero: true,
    main_event: false,
    views: 12400,
    published_at: localIsoDate(20, 9, 0),
  })
  const items = [
    makeItem({ slug: 'regular-older', title: 'Старіша новина', published_at: localIsoDate(23, 8, 10) }),
    makeItem({ slug: 'regular-newest', title: 'Найновіша новина', published_at: localIsoDate(25, 14, 35) }),
    makeItem({ slug: 'regular-middle', title: 'Середня новина', published_at: localIsoDate(24, 12, 30) }),
  ]
  const requestedUrls: string[] = []
  mockHomeSelection({ item: hero }, { items, page: 1, limit: 20 }, requestedUrls)

  const result: HomeNewsData = await getHomeNews()

  assert.ok(result.mainEvent, 'expected mainEvent to be mapped from the hero item')
  assert.deepEqual(result.mainEvent, {
    id: 'hero-assigned',
    category: 'Міжнародні новини',
    title: 'Призначена головна подія',
    excerpt: 'Стислий опис головної події',
    views: '12,4\u00a0тис.',
    publishedAt: '20.10.2026, 09:00',
    mainEvent: false,
    hero: true,
    coverUrl: 'https://cdn.example.com/hero.jpg',
  })
  assertNoFeatured(result.mainEvent, 'mainEvent')
  assert.deepEqual(
    result.latestNews.map((item) => item.id),
    ['regular-newest', 'regular-middle', 'regular-older'],
    'expected latestNews newest first regardless of response order',
  )
  assert.deepEqual(result.latestNews[0], {
    id: 'regular-newest',
    time: '14:35',
    source: 'Міжнародні новини',
    title: 'Найновіша новина',
  })
  assert.deepEqual(result.tickerItems, ['Найновіша новина', 'Середня новина', 'Старіша новина'])
})

test('getHomeNews returns null mainEvent when the hero item is null', async () => {
  const items = [
    makeItem({ slug: 'news-newer', title: 'Новіша новина', published_at: localIsoDate(25, 9, 0) }),
    makeItem({ slug: 'news-older', title: 'Старіша новина', published_at: localIsoDate(24, 9, 0) }),
  ]
  const requestedUrls: string[] = []
  mockHomeSelection({ item: null }, { items, page: 1, limit: 20 }, requestedUrls)

  const result: HomeNewsData = await getHomeNews()

  assert.equal(result.mainEvent, null, 'expected mainEvent to be null without a hero item')
  assert.deepEqual(
    result.latestNews.map((item) => item.id),
    ['news-newer', 'news-older'],
  )
  assert.deepEqual(result.tickerItems, ['Новіша новина', 'Старіша новина'])
})

test('getHomeNews exposes no articles list', async () => {
  const requestedUrls: string[] = []
  mockHomeSelection({ item: null }, { items: [], page: 1, limit: 20 }, requestedUrls)

  const result: HomeNewsData = await getHomeNews()

  assert.equal(
    'articles' in result,
    false,
    'expected getHomeNews to expose no articles field once the mosaic moves to the home feed',
  )
  assert.deepEqual(result, { latestNews: [], tickerItems: [], mainEvent: null })
})

// ---------------------------------------------------------------------------
// getHomeFeedNews: GET /api/news/home mapped into CategoryNewsData
// ---------------------------------------------------------------------------

test('getHomeFeedNews maps home items into Article cards and preserves pagination', async () => {
  const withImage = makeItem({
    slug: 'home-lead',
    category: 'Спорт',
    title: 'Головна новина дня',
    description: 'Короткий опис головної новини',
    cover_url: 'https://cdn.example.com/lead.jpg',
    main_event: true,
    views: 12400,
    published_at: localIsoDate(25, 14, 35),
  })
  const withoutImage = makeItem({
    slug: 'home-regular',
    category: 'Міжнародні новини',
    title: 'Звичайна новина',
    description: 'Опис звичайної новини',
    cover_url: '',
    main_event: false,
    views: 0,
    published_at: localIsoDate(24, 9, 5),
  })
  let requestedUrl = ''
  globalThis.fetch = async (input) => {
    requestedUrl = String(input)
    return new Response(JSON.stringify({ items: [withImage, withoutImage], page: 2, limit: 2 }), {
      status: 200,
    })
  }

  const result = await requireFunction(getHomeFeedNews, 'getHomeFeedNews')(2, 2)

  assert.equal(requestedUrl, '/api/news/home?page=2&limit=2')
  assert.deepEqual(result, {
    articles: [
      {
        id: 'home-lead',
        category: 'Спорт',
        title: 'Головна новина дня',
        excerpt: 'Короткий опис головної новини',
        views: '12,4\u00a0тис.',
        publishedAt: '25.10.2026, 14:35',
        mainEvent: true,
        hero: false,
        coverUrl: 'https://cdn.example.com/lead.jpg',
      },
      {
        id: 'home-regular',
        category: 'Міжнародні новини',
        title: 'Звичайна новина',
        excerpt: 'Опис звичайної новини',
        views: '0',
        publishedAt: '24.10.2026, 09:05',
        mainEvent: false,
        hero: false,
        coverUrl: undefined,
      },
    ],
    page: 2,
    limit: 2,
  })
  for (const article of result.articles) assertNoFeatured(article, `article ${article.id}`)
})

test('getHomeFeedNews defaults to the first page with 20 items', async () => {
  let requestedUrl = ''
  globalThis.fetch = async (input) => {
    requestedUrl = String(input)
    return new Response(JSON.stringify({ items: [], page: 1, limit: 20 }), { status: 200 })
  }

  const result = await requireFunction(getHomeFeedNews, 'getHomeFeedNews')()

  assert.equal(requestedUrl, '/api/news/home?page=1&limit=20')
  assert.deepEqual(result, { articles: [], page: 1, limit: 20 })
})

test('getHomeFeedNews surfaces backend errors', async () => {
  mockResponse({ error: { message: 'Invalid input' } }, 400)

  await assert.rejects(requireFunction(getHomeFeedNews, 'getHomeFeedNews')(), /Invalid input/)
})
