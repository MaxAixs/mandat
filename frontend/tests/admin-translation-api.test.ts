import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

// Admin translations live in the API module, which uses the '@/...' alias.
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

let newsApi: NewsApi | undefined

before(async () => {
  newsApi = await import('../src/api/news')
})

after(() => {
  moduleInternals._resolveFilename = originalResolveFilename
})

const ADMIN_URL = '/api/admin/news'
const originalFetch = globalThis.fetch

interface RequestRecord {
  url: string
  init?: RequestInit
}

let requested: RequestRecord[] = []

function mockJson(body: unknown, status = 200): void {
  globalThis.fetch = async (input, init) => {
    requested.push({ url: String(input), init })
    return new Response(JSON.stringify(body), { status })
  }
}

function requireApi(): NewsApi {
  assert.ok(newsApi, 'the news API module must be loaded')
  return newsApi
}

function article(overrides: Record<string, unknown> = {}) {
  return {
    id: 'news-1',
    slug: 'news-1',
    category: 'Політика',
    title: 'Оригінал',
    description: 'Опис',
    text: 'Текст',
    language: 'uk',
    status: 'published',
    main_event: false,
    cover_url: '',
    views: 1,
    published_at: null,
    created_at: '2026-10-24T09:00:00Z',
    updated_at: '2026-10-25T11:35:00Z',
    translations: {
      ru: { title: 'Переклад', description: 'Опис RU', text: 'Текст RU', status: 'done', manual: false, error: '', updated_at: '2026-10-25T11:35:00Z' },
    },
    ...overrides,
  }
}

afterEach(() => {
  requested = []
  globalThis.fetch = originalFetch
})

test('getAdminNews loads the encoded detail endpoint and returns its article', async () => {
  const body = article()
  mockJson(body)

  const result = await requireApi().getAdminNews('ринок/огляд 2026?x=1')

  assert.deepEqual(requested, [
    {
      url: `${ADMIN_URL}/${encodeURIComponent('ринок/огляд 2026?x=1')}`,
      init: { credentials: 'include' },
    },
  ])
  assert.deepEqual(result, body)
})

test('saveNewsTranslation PUTs the translation body to the language endpoint', async () => {
  const values = {
    title: 'Новий заголовок',
    tab_title: 'Нова вкладка',
    description: 'Новий опис',
    text: 'Новий текст',
    meta_description: 'Новий SEO опис',
    tags: ['Космос', 'NASA'],
    cover_caption: 'Нова обкладинка',
    image_captions: ['Перше фото', 'Друге фото'],
    video_caption: 'Новий підпис відео',
  }

  for (const lang of ['ru', 'en'] as const) {
    requested = []
    const body = article({ translations: { [lang]: { ...values, status: 'done', manual: true } } })
    mockJson(body)

    const result = await requireApi().saveNewsTranslation('news/1', lang, values)

    assert.equal(requested.length, 1)
    assert.equal(requested[0].url, `${ADMIN_URL}/${encodeURIComponent('news/1')}/translations/${lang}`)
    assert.equal(requested[0].init?.method, 'PUT')
    assert.equal(requested[0].init?.credentials, 'include')
    assert.equal(
      (requested[0].init?.headers as Record<string, string>)['Content-Type'],
      'application/json',
    )
    const sent = JSON.parse(String(requested[0].init?.body)) as { video_caption?: string }
    assert.equal(sent.video_caption, 'Новий підпис відео')
    assert.deepEqual(sent, values)
    assert.deepEqual(result, body)
  }
})

test('retranslateNews POSTs to the retranslate endpoint and returns the article', async () => {
  for (const lang of ['ru', 'en'] as const) {
    requested = []
    const body = article({ translations: { [lang]: { status: 'pending' } } })
    mockJson(body)

    const result = await requireApi().retranslateNews('news 1', lang)

    assert.equal(requested.length, 1)
    assert.equal(
      requested[0].url,
      `${ADMIN_URL}/${encodeURIComponent('news 1')}/translations/${lang}/retranslate`,
    )
    assert.equal(requested[0].init?.method, 'POST')
    assert.deepEqual(result, body)
  }
})

test('admin translation helpers surface the server error message', async () => {
  const calls: Array<{ name: string; call: () => Promise<unknown> }> = [
    { name: 'getAdminNews', call: () => requireApi().getAdminNews('missing') },
    {
      name: 'saveNewsTranslation',
      call: () =>
        requireApi().saveNewsTranslation('missing', 'ru', {
          title: 'Заголовок',
          tab_title: '',
          description: 'Опис',
          text: 'Текст',
          meta_description: 'SEO опис',
          tags: ['Космос'],
          cover_caption: 'Обкладинка',
          image_captions: ['Фото'],
          video_caption: 'Підпис відео',
        }),
    },
    { name: 'retranslateNews', call: () => requireApi().retranslateNews('missing', 'en') },
  ]

  for (const { name, call } of calls) {
    mockJson({ error: { message: `Помилка ${name}` } }, 400)
    await assert.rejects(call(), new RegExp(`Помилка ${name}`))

    globalThis.fetch = async () => new Response('internal failure', { status: 500 })
    await assert.rejects(call(), /Помилка сервера \(500\)\./)

    globalThis.fetch = async () => {
      throw new TypeError('fetch failed')
    }
    await assert.rejects(call(), /Не вдалося з’єднатися з сервером/)
  }
})
