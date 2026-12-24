import { afterEach, test } from 'node:test'
import assert from 'node:assert/strict'

import {
  createNews,
  deleteNews,
  getNewsErrorMessage,
  listNews,
  listPublicNews,
  updateNews,
} from '../src/api/news'
import type { PublicNews, PublicNewsListResponse } from '../src/api/news'
import { MAX_TAB_TITLE_LENGTH, validateNewsPayload } from '../src/lib/news-validation'
import type { NewsFormValues } from '../src/types'

const SPORT_CATEGORY_ENCODED = '%D0%A1%D0%BF%D0%BE%D1%80%D1%82'

const originalFetch = globalThis.fetch

const payload: NewsFormValues = {
  category: 'Міжнародні новини',
  title: 'Тестова новина',
  description: 'Короткий опис',
  text: 'Повний текст',
  language: 'ua',
  status: 'draft',
  main_event: true,
  cover_url: '',
}

const publicNewsItem: PublicNews = {
  slug: 'main-event-news',
  category: 'Міжнародні новини',
  title: 'Головна подія дня',
  description: 'Короткий опис головної події',
  cover_url: 'https://cdn.example.com/main-event.jpg',
  main_event: true,
  views: 120,
  published_at: '2026-10-25T11:35:00Z',
}

afterEach(() => {
  globalThis.fetch = originalFetch
})

test('listNews builds pagination and status query', async () => {
  let requestedUrl = ''
  globalThis.fetch = async (input) => {
    requestedUrl = String(input)
    return new Response(JSON.stringify({ items: [], page: 2, limit: 20 }), { status: 200 })
  }

  const result = await listNews(2, 20, 'published')

  assert.equal(
    requestedUrl,
    '/api/admin/news?page=2&limit=20&status=published',
  )
  assert.deepEqual(result, { items: [], page: 2, limit: 20 })
})

test('listNews omits an empty status filter', async () => {
  let requestedUrl = ''
  globalThis.fetch = async (input) => {
    requestedUrl = String(input)
    return new Response(JSON.stringify({ items: [], page: 1, limit: 20 }), { status: 200 })
  }

  await listNews(1, 20)

  assert.equal(requestedUrl, '/api/admin/news?page=1&limit=20')
})

test('listNews sends the category filter after the status filter', async () => {
  let requestedUrl = ''
  globalThis.fetch = async (input) => {
    requestedUrl = String(input)
    return new Response(JSON.stringify({ items: [], page: 1, limit: 20 }), { status: 200 })
  }

  await listNews(1, 20, 'published', 'Спорт')

  assert.equal(
    requestedUrl,
    `/api/admin/news?page=1&limit=20&status=published&category=${SPORT_CATEGORY_ENCODED}`,
  )
  assert.equal(new URL(requestedUrl, 'http://localhost').searchParams.get('category'), 'Спорт')
})

test('listNews sends the category without a status filter', async () => {
  let requestedUrl = ''
  globalThis.fetch = async (input) => {
    requestedUrl = String(input)
    return new Response(JSON.stringify({ items: [], page: 2, limit: 20 }), { status: 200 })
  }

  await listNews(2, 20, undefined, 'Спорт')

  assert.equal(
    requestedUrl,
    `/api/admin/news?page=2&limit=20&category=${SPORT_CATEGORY_ENCODED}`,
  )
  assert.equal(
    new URL(requestedUrl, 'http://localhost').searchParams.has('status'),
    false,
    'an absent status must not be serialised',
  )
})

test('createNews sends a POST JSON payload', async () => {
  let request: { url: string; init?: RequestInit } | undefined
  globalThis.fetch = async (input, init) => {
    request = { url: String(input), init }
    return new Response(JSON.stringify({ id: '1', ...payload }), { status: 201 })
  }

  await createNews(payload)

  assert.equal(request?.url, '/api/admin/news')
  assert.equal(request?.init?.method, 'POST')
  assert.deepEqual(request?.init?.headers, { 'Content-Type': 'application/json' })
  assert.equal(request?.init?.body, JSON.stringify(payload))

  const body = JSON.parse(String(request?.init?.body)) as Record<string, unknown>
  const mainEvent: boolean = payload.main_event
  assert.equal(mainEvent, true, 'NewsFormValues must require main_event')
  assert.equal(body.main_event, true, 'the create payload must serialise main_event')
  assert.ok('main_event' in body, 'the create payload must contain the main_event key')
})

test('updateNews encodes the slug and sends PUT', async () => {
  let request: { url: string; init?: RequestInit } | undefined
  globalThis.fetch = async (input, init) => {
    request = { url: String(input), init }
    return new Response(JSON.stringify({ id: '1', ...payload }), { status: 200 })
  }

  await updateNews('новина/1', payload)

  assert.equal(
    request?.url,
    '/api/admin/news/%D0%BD%D0%BE%D0%B2%D0%B8%D0%BD%D0%B0%2F1',
  )
  assert.equal(request?.init?.method, 'PUT')

  const body = JSON.parse(String(request?.init?.body)) as Record<string, unknown>
  assert.equal(body.main_event, true, 'the update payload must serialise main_event')
  assert.ok('main_event' in body, 'the update payload must contain the main_event key')
})

test('listPublicNews preserves the required main_event flag', async () => {
  const responseBody: PublicNewsListResponse = { items: [publicNewsItem], page: 1, limit: 20 }
  globalThis.fetch = async () =>
    new Response(JSON.stringify(responseBody), { status: 200 })

  const result = await listPublicNews()

  const mainEvent: boolean = publicNewsItem.main_event
  assert.equal(mainEvent, true, 'PublicNews must require main_event')
  assert.equal(result.items[0].main_event, true)
  assert.ok('main_event' in result.items[0], 'the public contract must expose main_event')
})

test('deleteNews sends DELETE and accepts an empty response', async () => {
  let request: { url: string; init?: RequestInit } | undefined
  globalThis.fetch = async (input, init) => {
    request = { url: String(input), init }
    return new Response(null, { status: 200 })
  }

  await deleteNews('test-slug')

  assert.equal(request?.url, '/api/admin/news/test-slug')
  assert.equal(request?.init?.method, 'DELETE')
})

test('API errors use the backend message', async () => {
  globalThis.fetch = async () =>
    new Response(JSON.stringify({ error: { message: 'News article not found' } }), { status: 404 })

  await assert.rejects(listNews(), /News article not found/)
})

test('network failures have a useful Ukrainian message', async () => {
  globalThis.fetch = async () => {
    throw new TypeError('fetch failed')
  }

  await assert.rejects(listNews(), /Не вдалося з’єднатися з сервером/)
})

test('getNewsErrorMessage handles unknown values', () => {
  assert.equal(getNewsErrorMessage(null), 'Сталася невідома помилка. Спробуйте ще раз.')
  assert.equal(getNewsErrorMessage(new Error('Помилка')), 'Помилка')
})

test('validation rejects a blank title', () => {
  const errors = validateNewsPayload({ ...payload, title: '   ' })

  assert.equal(errors.title, 'Введіть заголовок новини.')
})

test('validation limits the optional author to 100 characters', () => {
  const longest = 'ж'.repeat(100)

  for (const values of [{ author: '' }, { author: '', source: 'Reuters' }, { author: `  ${longest}  ` }]) {
    assert.deepEqual(validateNewsPayload({ ...payload, ...values }), {})
  }
  assert.equal(
    validateNewsPayload({ ...payload, author: `${longest}ж` }).author,
    "Ім'я автора має бути не довшим за 100 символів.",
  )
})

test('validation accepts a draft without text', () => {
  assert.deepEqual(validateNewsPayload({ ...payload, text: '' }), {})
})

test('validation requires text for published news', () => {
  const errors = validateNewsPayload({ ...payload, status: 'published', text: '  ' })

  assert.equal(errors.text, 'Додайте текст перед публікацією.')
})

test('validation accepts only the three original-language codes', () => {
  for (const language of ['ua', 'ru', 'en']) {
    assert.equal(
      validateNewsPayload({ ...payload, language }).language,
      undefined,
      `${language} must be accepted`,
    )
  }

  for (const language of ['fr', 'uk', '12345678901']) {
    assert.equal(
      validateNewsPayload({ ...payload, language }).language,
      'Оберіть мову оригіналу.',
      `${language} must be rejected`,
    )
  }
})

test('validation rejects an invalid cover URL', () => {
  const errors = validateNewsPayload({ ...payload, cover_url: 'not-a-url' })

  assert.equal(errors.cover_url, 'Введіть коректне посилання, яке починається з http:// або https://.')
})

test('validation limits the tab title to 120 trimmed characters', () => {
  assert.equal(MAX_TAB_TITLE_LENGTH, 120)
  assert.deepEqual(validateNewsPayload({ ...payload, tab_title: strings120('ж') }), {})
  assert.deepEqual(validateNewsPayload({ ...payload, tab_title: `  ${strings120('a')}  ` }), {})
  assert.ok(
    validateNewsPayload({ ...payload, tab_title: strings120('ж') + 'ж' }).tab_title,
    'a tab title longer than 120 characters must be rejected',
  )
})

test('validation counts tab title characters by code point, not UTF-16 units', () => {
  assert.deepEqual(validateNewsPayload({ ...payload, tab_title: '😀'.repeat(120) }), {})
  assert.ok(
    validateNewsPayload({ ...payload, tab_title: '😀'.repeat(121) }).tab_title,
    'a tab title of 121 non-BMP characters must be rejected',
  )
})

function strings120(rune: string): string {
  return rune.repeat(120)
}
