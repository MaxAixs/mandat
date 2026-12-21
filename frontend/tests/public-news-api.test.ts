import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { listPublicNews } from '../src/api/news'
import type { PublicNews, PublicNewsListResponse } from '../src/api/news'
import type { Article } from '../src/types'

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
type NewsApi = typeof import('../src/api/news')

// The detail API is specified but not exported yet. Declaring the expected
// signatures locally keeps this suite compiling so the failure stays behavioral.
type PublicNewsDetailPayload = PublicNews & { text: string; tab_title?: string }
type ArticleDetailPayload = Article & { text: string; tabTitle?: string }

type ExpectedNewsApi = NewsApi & {
  getPublicNews?: (slug: string) => Promise<PublicNewsDetailPayload>
}

type ExpectedHomeApi = HomeApi & {
  getPublicNewsArticle?: (slug: string) => Promise<ArticleDetailPayload>
}

let getPublicNews: ExpectedNewsApi['getPublicNews']
let getPublicNewsArticle: ExpectedHomeApi['getPublicNewsArticle']

before(async () => {
  const api = (await import('../src/api')) as ExpectedHomeApi
  const newsApi = (await import('../src/api/news')) as ExpectedNewsApi
  getPublicNews = newsApi.getPublicNews
  getPublicNewsArticle = api.getPublicNewsArticle
})

after(() => {
  moduleInternals._resolveFilename = originalResolveFilename
})

const PUBLIC_NEWS_URL = '/api/news'
const originalFetch = globalThis.fetch

function makeItem(overrides: Partial<PublicNews> = {}): PublicNews {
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

function mockResponse(body: unknown, status = 200, statusText?: string): void {
  globalThis.fetch = async () => new Response(JSON.stringify(body), { status, statusText })
}

function makeDetail(overrides: Partial<PublicNewsDetailPayload> = {}): PublicNewsDetailPayload {
  return { ...makeItem(), text: 'Повний текст новини', ...overrides }
}

function requireFunction<T>(fn: T | undefined, name: string): T {
  assert.equal(typeof fn, 'function', `${name} must be exported and callable`)
  return fn as T
}

afterEach(() => {
  globalThis.fetch = originalFetch
})

test('listPublicNews uses the public endpoint with default pagination', async () => {
  const item = makeItem({
    slug: 'economy-1',
    category: 'Міжнародні новини',
    title: 'Заголовок',
    description: 'Опис',
    cover_url: 'https://cdn.example.com/1.jpg',
    views: 12400,
    published_at: localIsoDate(25, 14, 35),
  })
  const responseBody: PublicNewsListResponse = { items: [item], page: 1, limit: 20 }
  let requestedUrl = ''
  globalThis.fetch = async (input) => {
    requestedUrl = String(input)
    return new Response(JSON.stringify(responseBody), { status: 200 })
  }

  const result = await listPublicNews()

  assert.equal(requestedUrl, `${PUBLIC_NEWS_URL}?page=1&limit=20`)
  assert.deepEqual(result, responseBody)
})

test('listPublicNews forwards custom page and limit', async () => {
  let requestedUrl = ''
  globalThis.fetch = async (input) => {
    requestedUrl = String(input)
    return new Response(JSON.stringify({ items: [], page: 3, limit: 5 }), { status: 200 })
  }

  const result = await listPublicNews(3, 5)

  assert.equal(requestedUrl, `${PUBLIC_NEWS_URL}?page=3&limit=5`)
  assert.deepEqual(result, { items: [], page: 3, limit: 5 })
})

test('listPublicNews uses the backend error message', async () => {
  mockResponse({ error: { message: 'News article not found' } }, 404)

  await assert.rejects(listPublicNews(), /News article not found/)
})

test('listPublicNews falls back to a status message for non-JSON errors', async () => {
  globalThis.fetch = async () => new Response('internal failure', { status: 500 })

  await assert.rejects(listPublicNews(), /Помилка сервера \(500\)\./)
})

test('listPublicNews reports network failures', async () => {
  globalThis.fetch = async () => {
    throw new TypeError('fetch failed')
  }

  await assert.rejects(listPublicNews(), /Не вдалося з’єднатися з сервером/)
})

test('getPublicNews uses the detail endpoint and encodes the slug', async () => {
  const cases = [
    { slug: 'economy-1', expectedUrl: `${PUBLIC_NEWS_URL}/economy-1` },
    {
      slug: 'світ/економіка 2026?x=1&y=2',
      expectedUrl: `${PUBLIC_NEWS_URL}/${encodeURIComponent('світ/економіка 2026?x=1&y=2')}`,
    },
  ]

  for (const { slug, expectedUrl } of cases) {
    const detail = makeDetail({
      slug,
      category: 'Міжнародні новини',
      title: 'Заголовок деталі',
      description: 'Опис деталі',
      cover_url: 'https://cdn.example.com/detail.jpg',
      views: 321,
      published_at: localIsoDate(25, 14, 35),
      text: 'Перший абзац.\n\nДругий абзац.',
    })
    const requestedUrls: string[] = []
    globalThis.fetch = async (input) => {
      requestedUrls.push(String(input))
      return new Response(JSON.stringify(detail), { status: 200 })
    }

    const result = await requireFunction(getPublicNews, 'getPublicNews')(slug)

    assert.deepEqual(requestedUrls, [expectedUrl])
    assert.deepEqual(result, detail)
  }
})

test('getPublicNews reports request errors', async () => {
  const getDetail = requireFunction(getPublicNews, 'getPublicNews')

  mockResponse({ error: { message: 'News article not found' } }, 404)
  await assert.rejects(getDetail('missing-slug'), /News article not found/)

  globalThis.fetch = async () => new Response('internal failure', { status: 500 })
  await assert.rejects(getDetail('broken-slug'), /Помилка сервера \(500\)\./)

  globalThis.fetch = async () => {
    throw new TypeError('fetch failed')
  }
  await assert.rejects(getDetail('offline-slug'), /Не вдалося з’єднатися з сервером/)
})

test('getPublicNewsArticle maps a complete article', async () => {
  const text =
    'Перший абзац із <strong>розміткою</strong>.\r\n\r\nДругий абзац.\n  Рядок з відступами  \n\n'
  const detail = makeDetail({
    slug: 'analytics-complete',
    category: 'Міжнародні новини',
    title: 'Повний матеріал',
    description: 'Стислий опис матеріалу',
    cover_url: 'https://cdn.example.com/complete.jpg',
    views: 12400,
    published_at: localIsoDate(25, 14, 35),
    text,
  })
  let requestedUrl = ''
  globalThis.fetch = async (input) => {
    requestedUrl = String(input)
    return new Response(JSON.stringify(detail), { status: 200 })
  }

  const article = await requireFunction(getPublicNewsArticle, 'getPublicNewsArticle')(detail.slug)

  assert.equal(requestedUrl, `${PUBLIC_NEWS_URL}/analytics-complete`)
  assert.deepEqual(article, {
    id: 'analytics-complete',
    category: 'Міжнародні новини',
    title: 'Повний матеріал',
    excerpt: 'Стислий опис матеріалу',
    views: '12,4\u00A0тис.',
    publishedAt: '25.10.2026, 14:35',
    mainEvent: false,
    hero: false,
    coverUrl: 'https://cdn.example.com/complete.jpg',
    text,
  })
  assert.equal(article.text, text)
  assert.equal(article.text.length, text.length)
})

test('getPublicNewsArticle encodes the slug in the detail endpoint', async () => {
  const slug = 'ринок/огляд 2026?'
  let requestedUrl = ''
  globalThis.fetch = async (input) => {
    requestedUrl = String(input)
    return new Response(JSON.stringify(makeDetail({ slug })), { status: 200 })
  }

  const article = await requireFunction(getPublicNewsArticle, 'getPublicNewsArticle')(slug)

  assert.equal(requestedUrl, `${PUBLIC_NEWS_URL}/${encodeURIComponent(slug)}`)
  assert.equal(article.id, slug)
})

test('getPublicNewsArticle formats views compactly', async () => {
  const cases = [
    { views: 0, expected: '0' },
    { views: 999, expected: '999' },
    { views: 1000, expected: '1\u00A0тис.' },
    { views: 12400, expected: '12,4\u00A0тис.' },
    { views: 1200000, expected: '1,2\u00A0млн' },
  ]

  for (const { views, expected } of cases) {
    mockResponse(makeDetail({ views }))

    const article = await requireFunction(getPublicNewsArticle, 'getPublicNewsArticle')('views-slug')

    assert.equal(article.views, expected)
  }
})

test('getPublicNewsArticle handles missing images and dates', async () => {
  const getArticle = requireFunction(getPublicNewsArticle, 'getPublicNewsArticle')

  mockResponse(makeDetail({ cover_url: '', published_at: null, views: 0, text: '' }))
  let article = await getArticle('no-image')

  assert.equal('coverUrl' in article, true)
  assert.equal(article.coverUrl, undefined)
  assert.equal(article.publishedAt, '')
  assert.equal(article.text, '')

  mockResponse(makeDetail({ published_at: 'not-a-date' }))
  article = await getArticle('invalid-date')

  assert.equal(article.publishedAt, '')
})

test('getPublicNewsArticle reports request errors', async () => {
  const getArticle = requireFunction(getPublicNewsArticle, 'getPublicNewsArticle')

  mockResponse({ error: { message: 'News article not found' } }, 404)
  await assert.rejects(getArticle('missing-slug'), /News article not found/)

  globalThis.fetch = async () => {
    throw new TypeError('fetch failed')
  }
  await assert.rejects(getArticle('offline-slug'), /Не вдалося з’єднатися з сервером/)
})

test('getPublicNewsArticle exposes a non-empty tab_title as tabTitle', async () => {
  const detail = makeDetail({ slug: 'tab-title', tab_title: '  Своя вкладка  ' })
  mockResponse(detail)

  const article = await requireFunction(getPublicNewsArticle, 'getPublicNewsArticle')('tab-title')

  assert.equal(article.tabTitle, '  Своя вкладка  ')
})

test('getPublicNewsArticle leaves tabTitle absent when tab_title is empty or missing', async () => {
  for (const tab_title of [undefined, '', '   ']) {
    mockResponse(makeDetail({ slug: 'tab-fallback', tab_title }))

    const article = await requireFunction(getPublicNewsArticle, 'getPublicNewsArticle')('tab-fallback')

    assert.equal('tabTitle' in article, false, `tab_title ${JSON.stringify(tab_title)} must not set tabTitle`)
    assert.equal(article.tabTitle, undefined)
  }
})
