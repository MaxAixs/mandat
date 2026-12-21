import { after, afterEach, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import type { ComponentType } from 'react'

import type { Article } from '../src/types'

// Compiled src modules import through the '@/...' alias; Node needs it resolved
// at runtime, exactly like the other frontend tests do.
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

// ---------------------------------------------------------------------------
// «Головні новини» loads its own page through useHomeFeed. The server
// renderer never runs effects, so the tests inject the hook state a browser
// would obtain, while the section markup and NewsCard stay the real code.
// ---------------------------------------------------------------------------

interface HomeNewsHookState {
  articles: Article[]
  loading: boolean
  error: string | null
  page: number
  limit: number
  hasNextPage: boolean
  retry: () => unknown
  nextPage: () => unknown
  previousPage: () => unknown
}

interface HomeNewsHookCall {
  limit: number | undefined
}

type HomeNewsHook = (limit?: number) => HomeNewsHookState

function unavailableHook(limit: number | undefined): HomeNewsHookState {
  throw new Error(
    `News rendered the home feed without a configured useHomeFeed test state (limit ${String(limit)})`,
  )
}

let currentHook: HomeNewsHook = unavailableHook
const hookCalls: HomeNewsHookCall[] = []

// A stable proxy, so switching the state between renders keeps working after
// News.js has already been loaded and cached.
const hookProxy: HomeNewsHook = (limit) => {
  hookCalls.push({ limit })

  return currentHook(limit)
}

moduleInternals._load = function loadWithHomeNewsHook(request, parent, ...rest) {
  const parentFilename = (parent as { filename?: string } | undefined)?.filename ?? ''
  const importsHomeNewsHook =
    request === '@/hooks/use-home-feed' ||
    (parentFilename.endsWith(path.join('sections', 'News.js')) &&
      request.endsWith('use-home-feed'))

  if (importsHomeNewsHook) {
    return { __esModule: true, default: hookProxy, useHomeFeed: hookProxy }
  }

  return originalLoad.call(moduleInternals, request, parent, ...rest)
}

after(() => {
  moduleInternals._resolveFilename = originalResolveFilename
  moduleInternals._load = originalLoad
})

afterEach(() => {
  currentHook = unavailableHook
  hookCalls.length = 0
})

// ---------------------------------------------------------------------------
// Fixtures and helpers
// ---------------------------------------------------------------------------

interface FakeHookOptions extends Partial<HomeNewsHookState> {
  onRetry?: () => void
  onNextPage?: () => void
  onPreviousPage?: () => void
}

function installFakeHook(options: FakeHookOptions = {}): void {
  const {
    onRetry = () => undefined,
    onNextPage = () => undefined,
    onPreviousPage = () => undefined,
    ...overrides
  } = options
  const state: HomeNewsHookState = {
    articles: [],
    loading: false,
    error: null,
    page: 1,
    limit: 6,
    hasNextPage: false,
    retry: onRetry,
    nextPage: onNextPage,
    previousPage: onPreviousPage,
    ...overrides,
  }

  hookCalls.length = 0
  currentHook = () => state
}

let newsPromise: Promise<ComponentType> | undefined

async function loadNews(): Promise<ComponentType> {
  newsPromise ??= import('../src/sections/News').then((module) => {
    assert.equal(
      typeof module.default,
      'function',
      'src/sections/News.tsx must default-export the news section',
    )

    return module.default
  })

  try {
    return await newsPromise
  } catch (error) {
    const reason = error instanceof Error ? error.message : String(error)
    assert.fail(`src/sections/News.tsx must render the home news section, but it failed: ${reason}`)
  }
}

async function renderNews(): Promise<string> {
  const News = await loadNews()

  return renderToStaticMarkup(
    <MemoryRouter>
      <News />
    </MemoryRouter>,
  )
}

function makeArticle(overrides: Partial<Article> = {}): Article {
  return {
    id: 'test-slug',
    category: 'Міжнародні новини',
    title: 'Тестовий заголовок новини',
    excerpt: 'Короткий опис новини для картки',
    views: '12,4\u00a0тис.',
    publishedAt: '25.10.2026, 14:35',
    coverUrl: 'https://cdn.example.com/news-card.jpg',
    ...overrides,
  }
}

function attribute(attributes: string, name: string): string | undefined {
  const match = attributes.match(new RegExp(`(?:^|\\s)${name}="([^"]*)"`))

  return match?.[1]
}

function classTokens(attributes: string): string[] {
  return (attribute(attributes, 'class') ?? '').split(/\s+/).filter(Boolean)
}

interface AnchorElement {
  attributes: string
  content: string
}

function anchors(html: string): AnchorElement[] {
  return Array.from(html.matchAll(/<a\b([^>]*)>([\s\S]*?)<\/a>/g), (match) => ({
    attributes: match[1],
    content: match[2],
  }))
}

function cardClasses(html: string, id: string): string[] | undefined {
  const anchor = anchors(html).find(
    (candidate) => attribute(candidate.attributes, 'href') === `/news/${encodeURIComponent(id)}`,
  )

  return anchor ? classTokens(anchor.attributes) : undefined
}

// A large NewsCard marks its outer link with lg:col-span-2 lg:row-span-2.
function largeCardCount(html: string): number {
  return html.split('lg:col-span-2').length - 1
}

function visibleText(html: string): string {
  return decodeHtml(html.replace(/<[^>]*>/g, ' '))
    .replace(/&nbsp;/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
}

function decodeHtml(value: string): string {
  return value
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#x27;/g, "'")
    .replace(/&#39;/g, "'")
    .replace(/&amp;/g, '&')
}

interface ButtonElement {
  attributes: string
  content: string
}

function buttons(html: string): ButtonElement[] {
  return Array.from(html.matchAll(/<button\b([^>]*)>([\s\S]*?)<\/button>/g), (match) => ({
    attributes: match[1],
    content: match[2],
  }))
}

function buttonByLabel(html: string, label: string): ButtonElement {
  const button = buttons(html).find((candidate) => visibleText(candidate.content).includes(label))
  assert.ok(button, `expected a «${label}» button in:\n${html}`)

  return button
}

function isDisabled(button: ButtonElement): boolean {
  return attribute(button.attributes, 'disabled') !== undefined
}

// The section must keep the «Назад / Сторінка N / Далі» pagination and disable
// the directions the hook reports as unavailable.
function assertPagination(html: string, page: number, backDisabled: boolean, nextDisabled: boolean): void {
  assert.ok(
    visibleText(html).includes(`Сторінка ${page}`),
    `expected the pagination to show «Сторінка ${page}» in:\n${html}`,
  )
  assert.equal(
    isDisabled(buttonByLabel(html, 'Назад')),
    backDisabled,
    `unexpected «Назад» state on page ${page}:\n${html}`,
  )
  assert.equal(
    isDisabled(buttonByLabel(html, 'Далі')),
    nextDisabled,
    `unexpected «Далі» state on page ${page}:\n${html}`,
  )
}

// ---------------------------------------------------------------------------
// Home feed loading and the large first card
// ---------------------------------------------------------------------------

test('News loads the home feed page of six through useHomeFeed', async () => {
  const articles = [makeArticle({ id: 'first' }), makeArticle({ id: 'second' })]
  installFakeHook({ articles, page: 1, hasNextPage: true })

  const html = await renderNews()

  // The section loads the unfiltered home feed itself: six articles per page.
  assert.deepEqual(
    hookCalls,
    [{ limit: 6 }],
    'expected «Головні новини» to load the home feed page of six through useHomeFeed',
  )
  for (const article of articles) {
    assert.ok(
      cardClasses(html, article.id),
      `expected a card for ${article.id} in:\n${html}`,
    )
  }
  assertPagination(html, 1, true, false)
})

test('News renders the first card large on page 1 when it is a main event', async () => {
  const leader = makeArticle({ id: 'home-leader', mainEvent: true })
  const secondMain = makeArticle({ id: 'second-main', mainEvent: true })
  const regular = makeArticle({ id: 'regular' })
  installFakeHook({ articles: [leader, secondMain, regular], page: 1, hasNextPage: true })

  const html = await renderNews()

  assert.equal(
    largeCardCount(html),
    1,
    `expected exactly one large mosaic card, got ${largeCardCount(html)} in:\n${html}`,
  )

  const leaderClasses = cardClasses(html, leader.id)
  assert.ok(leaderClasses, `expected a card for ${leader.id} in:\n${html}`)
  for (const className of ['lg:col-span-2', 'lg:row-span-2']) {
    assert.ok(
      leaderClasses.includes(className),
      `expected the main-event first card to render large with ${className} in:\n${html}`,
    )
  }

  for (const later of [secondMain, regular]) {
    const laterClasses = cardClasses(html, later.id)
    assert.ok(laterClasses, `expected a card for ${later.id} in:\n${html}`)
    assert.ok(
      !laterClasses.includes('lg:col-span-2'),
      `expected ${later.id} at index > 0 not to render large in:\n${html}`,
    )
  }

  assertPagination(html, 1, true, false)
})

test('News keeps every card regular on page 1 when the first card is not a main event', async () => {
  const leader = makeArticle({ id: 'plain-leader' })
  const mainEventLater = makeArticle({ id: 'main-event-later', mainEvent: true })
  const regular = makeArticle({ id: 'regular' })
  installFakeHook({ articles: [leader, mainEventLater, regular], page: 1, hasNextPage: false })

  const html = await renderNews()

  assert.equal(
    largeCardCount(html),
    0,
    `expected no large mosaic card when the first card is plain, got ${largeCardCount(html)} in:\n${html}`,
  )
  assertPagination(html, 1, true, true)
})

test('News keeps every card regular beyond page 1 even when the first card is a main event', async () => {
  const leader = makeArticle({ id: 'page-two-leader', mainEvent: true })
  const regular = makeArticle({ id: 'regular' })
  installFakeHook({ articles: [leader, regular], page: 2, hasNextPage: false })

  const html = await renderNews()

  assert.equal(
    largeCardCount(html),
    0,
    `expected no large mosaic card beyond page 1, got ${largeCardCount(html)} in:\n${html}`,
  )
  const leaderClasses = cardClasses(html, leader.id)
  assert.ok(leaderClasses, `expected a card for ${leader.id} in:\n${html}`)
  assert.ok(
    !leaderClasses.includes('lg:col-span-2'),
    `expected the page 2 main-event leader not to render large in:\n${html}`,
  )
  assertPagination(html, 2, false, true)
})

test('News uses a compact 90% content wrapper and a gap-[22px] card grid', async () => {
  installFakeHook({
    articles: [makeArticle({ id: 'compact-one' }), makeArticle({ id: 'compact-two' })],
  })

  const html = await renderNews()
  const wrapper = (html.match(/<div\b[^>]*>/g) ?? []).find((tag) =>
    tag.includes('max-w-[1116px]'),
  )

  assert.ok(wrapper, `expected a max-w-[1116px] content wrapper in:\n${html}`)
  for (const className of ['w-[90%]', 'max-w-[1116px]']) {
    assert.ok(
      classTokens(wrapper).includes(className),
      `expected the content wrapper to include ${className} in:\n${html}`,
    )
  }
  assert.ok(
    html.includes('gap-[22px]'),
    `expected the card grid to use the compact gap-[22px] in:\n${html}`,
  )
})
