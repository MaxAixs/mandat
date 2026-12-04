import { afterEach, before, test } from 'node:test'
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

const originalFetch = globalThis.fetch

// Loaded dynamically so the alias hook above is installed before Node resolves
// src/api/index.ts's '@/api/news' import.
type ApiModule = typeof import('../src/api')
let apiModule: ApiModule | undefined

before(async () => {
  apiModule = (await import('../src/api')) as ApiModule
})

function api(): ApiModule {
  assert.ok(apiModule, 'src/api must export the search helpers')
  return apiModule
}

function makeItem(overrides: Partial<PublicNews> = {}): PublicNews {
  return {
    slug: 'test-slug',
    category: 'Міжнародні новини',
    title: 'Тестова новина',
    description: 'Короткий опис',
    image_url: '',
    main_event: false,
    views: 0,
    published_at: null,
    ...overrides,
  }
}

function localIsoDate(day: number, hour: number, minute: number): string {
  return new Date(2026, 9, day, hour, minute).toISOString()
}

afterEach(() => {
  globalThis.fetch = originalFetch
})

test('searchNews requests the encoded query with limit 20 and maps items like the other public lists', async () => {
  let requestedUrl = ''
  let requestedInit: RequestInit | undefined
  globalThis.fetch = async (input, init) => {
    requestedUrl = String(input)
    requestedInit = init

    return new Response(
      JSON.stringify({
        items: [
          makeItem({
            slug: 'київ-1',
            title: 'Новини Києва',
            description: 'Опис київської новини',
            image_url: 'https://example.com/photo.jpg',
            main_event: true,
            views: 12345,
            published_at: localIsoDate(25, 12, 30),
          }),
        ],
        page: 1,
        limit: 20,
      }),
      { status: 200 },
    )
  }

  const articles = await api().searchNews('Київ')

  assert.ok(
    requestedUrl.endsWith('/api/news/search?q=%D0%9A%D0%B8%D1%97%D0%B2&limit=20'),
    `expected the search URL with the encoded query and limit 20, got ${requestedUrl}`,
  )
  assert.equal(requestedInit?.credentials, 'include')
  assert.deepEqual(articles, [
    {
      id: 'київ-1',
      category: 'Міжнародні новини',
      title: 'Новини Києва',
      excerpt: 'Опис київської новини',
      views: api().formatViews(12345),
      publishedAt: '25.10.2026, 12:30',
      mainEvent: true,
      hero: false,
      imageUrl: 'https://example.com/photo.jpg',
    },
  ])
})

test('searchNews maps an empty image_url to undefined and formats each item', async () => {
  globalThis.fetch = async () =>
    new Response(
      JSON.stringify({
        items: [
          makeItem({ slug: 'one', views: 1500, published_at: localIsoDate(1, 9, 5) }),
          makeItem({ slug: 'two', image_url: '', published_at: 'bogus-date' }),
        ],
        page: 1,
        limit: 20,
      }),
      { status: 200 },
    )

  const articles = await api().searchNews('тест')

  assert.equal(articles.length, 2)
  assert.equal(articles[0].imageUrl, undefined)
  assert.equal(articles[0].views, api().formatViews(1500))
  assert.equal(articles[0].publishedAt, '01.10.2026, 09:05')
  assert.equal(articles[1].imageUrl, undefined)
  assert.equal(articles[1].publishedAt, '')
})

test('searchNews rejects with the server error message', async () => {
  globalThis.fetch = async () =>
    new Response(JSON.stringify({ error: { message: 'Недійсний запит' } }), { status: 400 })

  await assert.rejects(api().searchNews('Київ'), (error: unknown) => {
    assert.ok(error instanceof Error, 'expected searchNews to reject with an Error')
    assert.equal(error.message, 'Недійсний запит')
    return true
  })
})

test('searchNews forwards an AbortSignal to the search request', async () => {
  const controller = new AbortController()
  let requestedSignal: AbortSignal | null | undefined
  globalThis.fetch = async (_input, init) => {
    requestedSignal = init?.signal
    requestedSignal?.addEventListener('abort', () => undefined)

    return new Response(JSON.stringify({ items: [], page: 1, limit: 20 }), { status: 200 })
  }

  await api().searchNews('тест', { signal: controller.signal })

  assert.equal(requestedSignal, controller.signal)
})
