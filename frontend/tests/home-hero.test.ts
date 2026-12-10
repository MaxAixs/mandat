import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import type { PublicNews } from '../src/api/news'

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

// getPublicHero and getHomeFeedNews are specified but not exported yet.
// Declaring them locally keeps this suite compiling so the failures stay
// behavioral instead of type errors.
type ExpectedNewsApi = NewsApiModule & {
  getPublicHero?: () => Promise<PublicHeroResponse>
}

type ExpectedHomeApi = HomeApiModule & {
  getHomeFeedNews?: (page?: number, limit?: number) => Promise<unknown>
}

let getPublicHero: ExpectedNewsApi['getPublicHero']
let getHomeFeedNews: ExpectedHomeApi['getHomeFeedNews']
let getHomeNews: HomeApiModule['getHomeNews']

before(async () => {
  const newsApi = (await import('../src/api/news')) as ExpectedNewsApi
  const api = (await import('../src/api')) as ExpectedHomeApi
  getPublicHero = newsApi.getPublicHero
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

function mockHomeSelection(heroBody: unknown, listBody: unknown, status = 200): void {
  globalThis.fetch = async (input) => {
    const url = String(input)
    const body = url === '/api/news/hero' ? heroBody : listBody
    return new Response(JSON.stringify(body), { status })
  }
}

function requireFunction<T>(fn: T | undefined, name: string): T {
  assert.equal(typeof fn, 'function', `${name} must be exported and callable`)
  return fn as T
}

test('getHomeNews surfaces hero request errors', async () => {
  mockHomeSelection(
    { error: { message: 'Hero lookup failed' } },
    { items: [], page: 1, limit: 20 },
    404,
  )

  await assert.rejects(getHomeNews(), /Hero lookup failed/)
})

test('getHomeNews surfaces list request errors once the hero resolves', async () => {
  globalThis.fetch = async (input) => {
    if (String(input) === '/api/news/hero') {
      return new Response(JSON.stringify({ item: null }), { status: 200 })
    }
    return new Response('internal failure', { status: 500 })
  }

  await assert.rejects(getHomeNews(), /Помилка сервера \(500\)\./)
})

test('getHomeNews reports network failures', async () => {
  globalThis.fetch = async () => {
    throw new TypeError('fetch failed')
  }

  await assert.rejects(getHomeNews(), /Не вдалося з’єднатися з сервером/)
})

test('getPublicHero surfaces backend errors', async () => {
  mockResponse({ error: { message: 'Hero lookup failed' } }, 404)

  await assert.rejects(requireFunction(getPublicHero, 'getPublicHero')(), /Hero lookup failed/)
})

test('getPublicHero reports network failures', async () => {
  globalThis.fetch = async () => {
    throw new TypeError('fetch failed')
  }

  await assert.rejects(
    requireFunction(getPublicHero, 'getPublicHero')(),
    /Не вдалося з’єднатися з сервером/,
  )
})

test('getHomeFeedNews surfaces backend errors', async () => {
  mockResponse({ error: { message: 'Invalid input' } }, 400)

  await assert.rejects(requireFunction(getHomeFeedNews, 'getHomeFeedNews')(), /Invalid input/)
})

test('getHomeFeedNews formats missing or invalid publication dates as empty strings', async () => {
  const getFeed = requireFunction(getHomeFeedNews, 'getHomeFeedNews')
  mockResponse({
    items: [
      makeItem({ slug: 'null-date', published_at: null }),
      makeItem({ slug: 'invalid-date', published_at: 'not-a-date' }),
    ],
    page: 1,
    limit: 20,
  })

  const result = (await getFeed()) as { articles: Array<{ publishedAt: string }> }

  assert.deepEqual(
    result.articles.map((article) => article.publishedAt),
    ['', ''],
  )
})

test('getHomeNews keeps ticker headlines in newest-first publication order', async () => {
  const items = [
    makeItem({ slug: 'older', title: 'Старіша новина', published_at: localIsoDate(23, 8, 10) }),
    makeItem({ slug: 'newest', title: 'Найновіша новина', published_at: localIsoDate(25, 14, 35) }),
    makeItem({ slug: 'middle', title: 'Середня новина', published_at: localIsoDate(24, 12, 30) }),
    makeItem({ slug: 'undated', title: 'Новина без дати', published_at: null }),
    makeItem({ slug: 'invalid', title: 'Новина з битою датою', published_at: 'not-a-date' }),
  ]
  mockHomeSelection({ item: null }, { items, page: 1, limit: 20 })

  const result = await getHomeNews()

  assert.deepEqual(result.tickerItems, [
    'Найновіша новина',
    'Середня новина',
    'Старіша новина',
    'Новина без дати',
    'Новина з битою датою',
  ])
})
