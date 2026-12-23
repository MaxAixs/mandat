import { after, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import type { ComponentType } from 'react'

import { AuthContext } from '../src/context/auth-context'
import type { AdminNews, NewsTranslation, TranslationStatus } from '../src/types'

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

moduleInternals._resolveFilename = function resolveAlias(request, ...rest) {
  const target = request.startsWith('@/') ? path.join(compiledSrcRoot, request.slice(2)) : request

  return originalResolveFilename.call(moduleInternals, target, ...rest)
}

// Admin loads its rows from the API inside useEffect, which the server renderer
// never runs. Supplying the component's own initial state keeps the real Admin
// tree rendering while making its table observable; only Admin's `react`
// import is patched, so every other module keeps the real hooks.
let realUseState: ((initial: unknown) => unknown) | undefined
let articlesForRender: AdminNews[] = []

function adminUseState(initial: unknown) {
  if (Array.isArray(initial)) {
    return [articlesForRender, () => {}]
  }
  if (initial === true) {
    return [false, () => {}]
  }
  if (!realUseState) throw new Error('react useState was not captured for Admin')

  return realUseState(initial)
}

moduleInternals._load = function loadWithAdminInitialState(request, parent, ...rest) {
  const loaded = originalLoad.call(moduleInternals, request, parent, ...rest) as Record<string, unknown>
  const parentFilename = (parent as { filename?: string } | undefined)?.filename ?? ''

  if (request === 'react' && parentFilename.endsWith(path.join('pages', 'Admin.js'))) {
    realUseState = loaded.useState as typeof realUseState
    return { ...loaded, useState: adminUseState }
  }

  return loaded
}

after(() => {
  moduleInternals._resolveFilename = originalResolveFilename
  moduleInternals._load = originalLoad
})

const authValue = {
  user: { id: 'staff-1', login: 'editor', role: 'admin' as const },
  loading: false,
  login: async () => {},
  logout: async () => {},
  clearUser: () => {},
}

function makeArticle(overrides: Partial<AdminNews> = {}): AdminNews {
  return {
    id: 'news-1',
    slug: 'news-1',
    category: 'Міжнародні новини',
    title: 'Тестова новина',
    description: 'Короткий опис новини',
    text: 'Повний текст новини',
    language: 'ua',
    status: 'published',
    main_event: false,
    cover_url: '',
    views: 10,
    published_at: '2026-10-25T11:35:00Z',
    created_at: '2026-10-24T09:00:00Z',
    updated_at: '2026-10-25T11:35:00Z',
    ...overrides,
  }
}

let adminPromise: Promise<ComponentType> | undefined

async function loadAdmin(): Promise<ComponentType> {
  adminPromise ??= import('../src/pages/Admin').then((module) => module.default)
  return adminPromise
}

async function renderAdmin(articles: AdminNews[]): Promise<string> {
  const Admin = await loadAdmin()
  articlesForRender = articles

  return renderToStaticMarkup(
    <MemoryRouter initialEntries={['/admin']}>
      <AuthContext.Provider value={authValue}>
        <Admin />
      </AuthContext.Provider>
    </MemoryRouter>,
  )
}

function sectionByLabel(html: string, label: string): string | undefined {
  const pattern = new RegExp(`<section\\b[^>]*aria-label="${label}"[^>]*>([\\s\\S]*?)</section>`)
  return html.match(pattern)?.[1]
}

function tableRows(html: string): string[] {
  return Array.from(html.matchAll(/<tr\b[^>]*>([\s\S]*?)<\/tr>/g), (match) => match[1])
}

function rowForTitle(html: string, title: string): string | undefined {
  return tableRows(html).find((row) => row.includes(title))
}

function firstCell(row: string): string {
  const match = row.match(/<td\b[^>]*>([\s\S]*?)<\/td>/)
  assert.ok(match, `expected a title cell in:\n${row}`)
  return match[1]
}

function titleCellFor(html: string, title: string): string {
  const row = rowForTitle(html, title)
  assert.ok(row, `expected a table row for «${title}» in:\n${html}`)

  return firstCell(row)
}

function visibleText(html: string): string {
  return html
    .replace(/<[^>]*>/g, ' ')
    .replace(/&nbsp;/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
}

function statCardValue(stats: string, label: string): string | undefined {
  const card = stats.split('class="relative overflow-hidden').find((entry) => entry.includes(label))
  if (!card) return undefined
  const afterLabel = card.slice(card.indexOf(label) + label.length)

  return /<div[^>]*>\s*(\d+)\s*<\/div>/.exec(afterLabel)?.[1]
}

test('Admin renders a «Чернетки на сторінці» card counting non-published articles', async () => {
  const html = await renderAdmin([
    makeArticle({ id: 'published', slug: 'published', title: 'Опублікована', status: 'published' }),
    makeArticle({ id: 'draft', slug: 'draft', title: 'Чернетка', status: 'draft' }),
    makeArticle({
      id: 'scheduled',
      slug: 'scheduled',
      title: 'Запланована',
      status: 'draft',
      publish_at: '2099-06-15T09:00:00.000Z',
    }),
  ])
  const stats = sectionByLabel(html, 'Статистика')

  assert.ok(stats, `expected the stats section in:\n${html}`)
  assert.equal(statCardValue(stats, 'Новин на сторінці'), '3', `expected all 3 articles in:\n${stats}`)
  assert.equal(statCardValue(stats, 'Опубліковано на сторінці'), '1', `expected 1 published article in:\n${stats}`)
  assert.equal(
    statCardValue(stats, 'Чернетки на сторінці'),
    '2',
    `expected 2 drafts (plain and scheduled) in:\n${stats}`,
  )
})

test('Admin marks the main event with a category icon only for main_event articles', async () => {
  const html = await renderAdmin([
    makeArticle({ id: 'main', slug: 'main', title: 'Головна подія', main_event: true }),
    makeArticle({ id: 'regular', slug: 'regular', title: 'Звичайна новина', main_event: false }),
  ])
  const mainCell = titleCellFor(html, 'Головна подія')
  const regularCell = titleCellFor(html, 'Звичайна новина')

  assert.ok(
    mainCell.includes('title="Головна новина категорії"'),
    `expected the category-icon marker next to the main-event title in:\n${mainCell}`,
  )
  assert.ok(
    mainCell.includes('aria-label="Головна новина категорії"'),
    `expected the accessible category-icon marker next to the main-event title in:\n${mainCell}`,
  )
  assert.ok(
    !regularCell.includes('Головна новина категорії'),
    `expected no category-icon marker next to a regular title in:\n${regularCell}`,
  )
})

test('Admin keeps the main-event marker visible for a draft article', async () => {
  const html = await renderAdmin([
    makeArticle({
      title: 'Чернетка події дня',
      status: 'draft',
      main_event: true,
    }),
  ])
  const cell = titleCellFor(html, 'Чернетка події дня')

  assert.ok(
    cell.includes('aria-label="Головна новина категорії"'),
    `expected the category-icon marker to follow main_event regardless of status in:\n${cell}`,
  )
})

test('Admin marks the site hero with a crown only for hero articles', async () => {
  const html = await renderAdmin([
    makeArticle({ id: 'hero', slug: 'hero', title: 'Головна на сайті', hero: true }),
    makeArticle({ id: 'regular', slug: 'regular', title: 'Звичайна новина', hero: false }),
  ])
  const heroCell = titleCellFor(html, 'Головна на сайті')
  const regularCell = titleCellFor(html, 'Звичайна новина')

  assert.ok(
    heroCell.includes('title="Головна подія"'),
    `expected the crown marker next to the hero title in:\n${heroCell}`,
  )
  assert.ok(
    heroCell.includes('aria-label="Головна подія"'),
    `expected the accessible crown marker next to the hero title in:\n${heroCell}`,
  )
  assert.ok(
    !regularCell.includes('Головна подія'),
    `expected no crown marker next to a regular title in:\n${regularCell}`,
  )
})

function translation(
  status: TranslationStatus,
  overrides: Partial<NewsTranslation> = {},
): NewsTranslation {
  return {
    title: 'Переклад',
    tab_title: '',
    description: 'Опис',
    text: 'Текст',
    meta_description: '',
    tags: [],
    cover_caption: '',
    video_caption: '',
    image_captions: [],
    status,
    manual: false,
    error: '',
    updated_at: '2026-10-25T11:35:00Z',
    ...overrides,
  }
}

test('Admin shows a status badge for every translated language of a row', async () => {
  const html = await renderAdmin([
    makeArticle({
      title: 'Новина з перекладами',
      translations: {
        ru: translation('done'),
        en: translation('pending'),
      },
    }),
  ])
  const cell = titleCellFor(html, 'Новина з перекладами')

  for (const label of ['РОС', 'ENG']) {
    assert.ok(visibleText(cell).includes(label), `expected the ${label} badge in:\n${cell}`)
  }
  assert.ok(cell.includes('aria-label="РОС: Готово"'), `expected the Russian status badge in:\n${cell}`)
  assert.ok(
    cell.includes('aria-label="ENG: Перекладається…"'),
    `expected the English pending badge in:\n${cell}`,
  )
})

test('Admin badges distinguish failed, manual and single-language translations', async () => {
  const html = await renderAdmin([
    makeArticle({
      title: 'Помилка перекладу',
      translations: { ru: translation('failed', { error: 'Сервіс недоступний' }) },
    }),
    makeArticle({
      title: 'Вручну виправлений',
      translations: { en: translation('done', { manual: true }) },
    }),
    makeArticle({ title: 'Без перекладів' }),
  ])

  const failed = titleCellFor(html, 'Помилка перекладу')
  const manual = titleCellFor(html, 'Вручну виправлений')
  const none = titleCellFor(html, 'Без перекладів')

  assert.ok(failed.includes('aria-label="РОС: Помилка"'), `expected the failure badge in:\n${failed}`)
  assert.ok(
    failed.includes('Сервіс недоступний'),
    `expected the failure reason on the badge in:\n${failed}`,
  )
  assert.ok(
    manual.includes('aria-label="ENG: Відредаговано вручну"'),
    `expected the manual badge in:\n${manual}`,
  )
  assert.ok(
    !visibleText(none).includes('РОС') && !visibleText(none).includes('ENG'),
    `an article without translations needs no badges:\n${none}`,
  )
})

test('Admin offers the image archive section in its navigation', async () => {
  const html = await renderAdmin([makeArticle()])

  assert.ok(visibleText(html).includes('Архів зображень'), `expected the archive section in:\n${visibleText(html)}`)
})
