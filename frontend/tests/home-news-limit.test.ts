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

type HomeApi = typeof import('../src/api')

// SelectionNews mirrors PublicNews without the removed `featured` flag, so
// these fixtures compile both before and after the flag is dropped.
type SelectionNews = Omit<PublicNews, 'featured'>

let getHomeNews: HomeApi['getHomeNews']

before(async () => {
  const api = (await import('../src/api')) as HomeApi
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

// Eight public news items; published_at descends from item 1 to item 8, so
// chronological order is 1..8.
const items: SelectionNews[] = [
  makeItem({
    slug: 'news-01',
    category: 'Міжнародні новини',
    title: 'Новина 1',
    description: 'Опис новини 1',
    views: 101,
    published_at: '2026-10-30T09:00:00Z',
  }),
  makeItem({
    slug: 'news-02',
    category: 'Міжнародні новини',
    title: 'Новина 2',
    description: 'Опис новини 2',
    views: 102,
    published_at: '2026-10-29T09:00:00Z',
  }),
  makeItem({
    slug: 'news-03',
    category: 'Спорт',
    title: 'Новина 3',
    description: 'Опис новини 3',
    views: 103,
    published_at: '2026-10-28T09:00:00Z',
  }),
  makeItem({
    slug: 'news-04',
    category: "Інтерв'ю",
    title: 'Новина 4',
    description: 'Опис новини 4',
    views: 104,
    published_at: '2026-10-27T09:00:00Z',
  }),
  makeItem({
    slug: 'news-05',
    category: 'Міжнародні новини',
    title: 'Новина 5',
    description: 'Опис новини 5',
    views: 105,
    published_at: '2026-10-26T09:00:00Z',
  }),
  makeItem({
    slug: 'news-06',
    category: 'Міжнародні новини',
    title: 'Новина 6',
    description: 'Опис новини 6',
    views: 106,
    published_at: '2026-10-25T09:00:00Z',
  }),
  makeItem({
    slug: 'news-07',
    category: 'Спорт',
    title: 'Новина 7',
    description: 'Опис новини 7',
    views: 107,
    published_at: '2026-10-24T09:00:00Z',
  }),
  makeItem({
    slug: 'news-08',
    category: 'Міжнародні новини',
    title: 'Новина 8',
    description: 'Опис новини 8',
    views: 108,
    published_at: '2026-10-23T09:00:00Z',
  }),
]

// Chronological order used by «Останні новини» and the ticker.
const CHRONOLOGICAL_ORDER = [
  'news-01',
  'news-02',
  'news-03',
  'news-04',
  'news-05',
  'news-06',
  'news-07',
  'news-08',
]

test('getHomeNews keeps the full chronological latestNews and five ticker headlines', async () => {
  const requestedUrls: string[] = []
  globalThis.fetch = async (input) => {
    const url = String(input)
    requestedUrls.push(url)
    const body = url === '/api/news/hero' ? { item: null } : { items, page: 1, limit: 20 }
    return new Response(JSON.stringify(body), { status: 200 })
  }

  const result = await getHomeNews()

  assert.deepEqual(
    [...requestedUrls].sort(),
    ['/api/news/hero', '/api/news?page=1&limit=20'],
    'expected the home page to load the hero and the public list',
  )
  assert.equal(result.mainEvent, null, 'expected mainEvent to be null without a hero item')

  // Only «Головна новина» cards moved to the home endpoint with pagination:
  // the secondary feeds keep every fetched item.
  assert.equal(
    result.latestNews.length,
    8,
    `expected latestNews to keep all 8 fetched items, got ${result.latestNews.length}`,
  )
  assert.deepEqual(
    result.latestNews.map((item) => item.id),
    CHRONOLOGICAL_ORDER,
    'expected latestNews to stay chronological over the full fetched page',
  )

  // The ticker keeps its own five-newest-headlines behavior.
  assert.equal(
    result.tickerItems.length,
    5,
    `expected tickerItems to keep its own limit of 5, got ${result.tickerItems.length}`,
  )
  assert.deepEqual(
    result.tickerItems,
    items.slice(0, 5).map((item) => item.title),
    'expected the ticker to keep the five newest headlines from the full page',
  )
})
