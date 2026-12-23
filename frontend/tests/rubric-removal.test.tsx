import { after, afterEach, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import type { ComponentType, ReactNode } from 'react'

import { CATEGORIES, NAV_LINKS } from '../src/constants'
import { AuthContext } from '../src/context/auth-context'
import type { AdminNews, NewsFormValues } from '../src/types'

// Compiled src modules import through the '@/...' alias; Node needs it resolved
// at runtime, exactly like the other frontend suites do.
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

function PortalPassthrough({ children }: { children?: ReactNode }) {
  return <>{children}</>
}

const selectDistSuffix = path.join('@radix-ui', 'react-select', 'dist', 'index.js')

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

moduleInternals._load = function loadWithSelectOptions(request, parent, ...rest) {
  const loaded = originalLoad.call(moduleInternals, request, parent, ...rest) as Record<string, unknown>
  const parentFilename = (parent as { filename?: string } | undefined)?.filename ?? ''

  if (request === 'react-dom') {
    return { ...loaded, createPortal: (children: ReactNode) => children }
  }

  if (request === '@radix-ui/react-portal') {
    return { ...loaded, Portal: PortalPassthrough }
  }

  if (request === '@radix-ui/react-dialog') {
    return { ...loaded, Portal: PortalPassthrough }
  }

  if (request === 'react' && parentFilename.endsWith(selectDistSuffix)) {
    const selectUseState = loaded.useState as (initial?: unknown) => [unknown, (value: unknown) => void]

    return {
      ...loaded,
      // The closed-content branch keeps its DocumentFragment in a state
      // initialised without an argument; give it a value so the portal renders.
      useState: (initial?: unknown) =>
        initial === undefined ? [{}, () => undefined] : selectUseState(initial),
    }
  }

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

afterEach(() => {
  articlesForRender = []
})

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function visibleText(html: string): string {
  return html
    .replace(/<[^>]*>/g, ' ')
    .replace(/&nbsp;/g, ' ')
    .replace(/&#x27;/g, "'")
    .replace(/&#39;/g, "'")
    .replace(/&quot;/g, '"')
    .replace(/&amp;/g, '&')
    .replace(/\s+/g, ' ')
    .trim()
}

function selectOptionLabels(html: string): string[] {
  const native = Array.from(html.matchAll(/<option\b[^>]*>([\s\S]*?)<\/option>/g), (match) =>
    visibleText(match[1]),
  )
  const radix = Array.from(
    html.matchAll(/<div[^>]*\brole="option"[^>]*>([\s\S]*?)<\/div>/g),
    (match) => visibleText(match[1]),
  )

  return [...native, ...radix]
}

/** The option marked selected in the static Radix markup (`data-state="checked"`).
 * The closed trigger renders an empty `<span data-slot="select-value">` in SSR,
 * so the checked option is the only static signal of the selected value. */
function selectedOptionLabel(html: string): string | undefined {
  const matches = html.matchAll(/<div[^>]*\brole="option"[^>]*>([\s\S]*?)<\/div>/g)

  for (const match of matches) {
    if (match[0].includes('data-state="checked"')) {
      return visibleText(match[1])
    }
  }

  return undefined
}

/** Slice the admin markup to the category filter: the status Select renders before it. */
function adminCategoryFilterMarkup(html: string): string {
  const marker = 'aria-label="Фільтр за категорією"'
  const start = html.indexOf(marker)

  assert.ok(
    start >= 0,
    `expected the admin category filter marker «${marker}» in:\n${html}`,
  )
  const end = html.indexOf('<select', start)

  assert.ok(
    end > start,
    `expected a native <select> after the admin category filter in:\n${html}`,
  )
  return html.slice(start, end)
}

const authValue = {
  user: { id: 'staff-1', login: 'editor', role: 'admin' as const },
  loading: false,
  login: async () => {},
  logout: async () => {},
  clearUser: () => {},
}

interface NewsEditorDialogProps {
  article?: AdminNews
  busy?: boolean
  error?: string | null
  onClose: () => void
  onSave: (values: NewsFormValues) => void
}

let editorPromise: Promise<ComponentType<NewsEditorDialogProps>> | undefined
let adminPromise: Promise<ComponentType> | undefined

async function renderNewArticleEditor(): Promise<string> {
  editorPromise ??= import('../src/components/admin/NewsEditorDialog').then(
    (module) => module.default as ComponentType<NewsEditorDialogProps>,
  )
  const NewsEditorDialog = await editorPromise

  return renderToStaticMarkup(<NewsEditorDialog onClose={() => {}} onSave={() => {}} />)
}

function makeArticle(overrides: Partial<AdminNews> = {}): AdminNews {
  return {
    id: 'news-1',
    slug: 'news-1',
    category: 'Міжнародні новини',
    title: 'Тестова новина',
    description: 'Короткий опис новини',
    text: 'Повний текст новини',
    language: 'uk',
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

async function renderAdmin(): Promise<string> {
  adminPromise ??= import('../src/pages/Admin').then((module) => module.default as ComponentType)
  const Admin = await adminPromise
  articlesForRender = [makeArticle()]

  return renderToStaticMarkup(
    <MemoryRouter initialEntries={['/admin']}>
      <AuthContext.Provider value={authValue}>
        <Admin />
      </AuthContext.Provider>
    </MemoryRouter>,
  )
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

test('Rubric removal: CATEGORIES drops «Новини» and starts with «Міжнародні новини»', () => {
  const categories = CATEGORIES as string[]

  assert.equal(
    categories.includes('Новини'),
    false,
    `expected CATEGORIES to drop «Новини», got [${categories.join(', ')}]`,
  )
  assert.deepEqual(
    categories,
    ['Міжнародні новини', 'Спорт', 'Інтерв\'ю', 'Економіка', 'Політика', 'Регіональні новини'],
    `expected the six remaining rubrics in order, got [${categories.join(', ')}]`,
  )
  assert.equal(
    categories[0],
    'Міжнародні новини',
    `expected the first rubric to be «Міжнародні новини», got ${JSON.stringify(categories[0])}`,
  )
})

test('Rubric removal: NAV_LINKS starts with the «Головна» home link', () => {
  const labels = NAV_LINKS.map((link) => link.label)

  assert.deepEqual(
    NAV_LINKS[0],
    { label: 'Головна', href: '/' },
    `expected NAV_LINKS[0] to be the «Головна» home link, got ${JSON.stringify(NAV_LINKS[0])}`,
  )
  assert.equal(
    labels.includes('Новини'),
    false,
    `expected no «Новини» nav label, got [${labels.join(', ')}]`,
  )
})

test('Rubric removal: new-article editor defaults to «Міжнародні новини» without offering «Новини»', async () => {
  const html = await renderNewArticleEditor()
  const options = selectOptionLabels(html)

  assert.ok(
    options.length > 0,
    `expected the editor category select to render its options in:\n${html}`,
  )
  assert.equal(
    selectedOptionLabel(html),
    'Міжнародні новини',
    `expected a new article to default to «Міжнародні новини» in:\n${html}`,
  )
  assert.ok(
    options.includes('Міжнародні новини'),
    `expected the editor to offer «Міжнародні новини», got [${options.join(', ')}] in:\n${html}`,
  )
  assert.equal(
    options.includes('Новини'),
    false,
    `expected the editor to stop offering «Новини», got [${options.join(', ')}] in:\n${html}`,
  )
})

test('Rubric removal: admin category filter offers «Усі» and no «Новини»', async () => {
  const html = await renderAdmin()
  const categoryFilter = adminCategoryFilterMarkup(html)
  const options = selectOptionLabels(categoryFilter)

  assert.ok(
    options.length > 0,
    `expected the admin category filter to render its options in:\n${categoryFilter}`,
  )
  assert.ok(
    options.includes('Усі'),
    `expected the admin filter to offer «Усі», got [${options.join(', ')}] in:\n${categoryFilter}`,
  )
  assert.equal(
    options.includes('Новини'),
    false,
    `expected the admin filter to stop offering «Новини», got [${options.join(', ')}] in:\n${categoryFilter}`,
  )
  assert.equal(
    selectedOptionLabel(categoryFilter),
    'Усі',
    `expected the admin filter to default to «Усі» in:\n${categoryFilter}`,
  )
})
