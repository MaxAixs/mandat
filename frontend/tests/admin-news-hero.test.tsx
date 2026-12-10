import { after, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import type { ComponentType, ReactNode } from 'react'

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

// Radix renders dialog content through a portal, and the server renderer drops
// portals. Replacing only the Portal with a passthrough keeps the real dialog
// behavior while making the editor form observable in static markup.
// Admin loads its rows from the API inside useEffect, which the server
// renderer never runs. Supplying the component's own initial state keeps the
// real Admin tree rendering while making its table observable; only Admin's
// `react` import is patched, so every other module keeps the real hooks.
function PortalPassthrough({ children }: { children?: ReactNode }) {
  return <>{children}</>
}

let realUseState: ((initial: unknown) => unknown) | undefined
let articlesForRender: HeroArticle[] = []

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

moduleInternals._load = function loadWithTestDoubles(request, parent, ...rest) {
  const loaded = originalLoad.call(moduleInternals, request, parent, ...rest) as Record<string, unknown>
  const parentFilename = (parent as { filename?: string } | undefined)?.filename ?? ''

  if (request === '@radix-ui/react-dialog') {
    return { ...(loaded as Record<string, unknown>), Portal: PortalPassthrough }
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

// HeroArticle mirrors AdminNews without the removed `featured` flag, so the
// fixtures compile both before and after the flag is dropped.
type HeroArticle = Omit<AdminNews, 'featured'>

interface NewsEditorDialogProps {
  article?: HeroArticle
  busy?: boolean
  error?: string | null
  onClose: () => void
  onSave: (values: NewsFormValues) => void
}

async function loadNewsEditorDialog(): Promise<ComponentType<NewsEditorDialogProps>> {
  const editorModule = await import('../src/components/admin/NewsEditorDialog')

  return editorModule.default as ComponentType<NewsEditorDialogProps>
}

async function loadAdmin(): Promise<ComponentType> {
  const adminModule = await import('../src/pages/Admin')

  return adminModule.default as ComponentType
}

function makeArticle(overrides: Partial<HeroArticle> = {}): HeroArticle {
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
    hero: false,
    cover_url: '',
    video: null,
    views: 10,
    published_at: '2026-10-25T11:35:00Z',
    created_at: '2026-10-24T09:00:00Z',
    updated_at: '2026-10-25T11:35:00Z',
    ...overrides,
  }
}

function attribute(attributes: string, name: string): string | undefined {
  const match = attributes.match(new RegExp(`(?:^|\\s)${name}="([^"]*)"`))

  return match?.[1]
}

function labelTarget(html: string, labelText: string): string | undefined {
  const labels = Array.from(html.matchAll(/<label\b([^>]*)>([\s\S]*?)<\/label>/g))

  for (const [, attributes, content] of labels) {
    if (content.includes(labelText)) {
      return attribute(attributes, 'for')
    }
  }

  return undefined
}

function switchAttributes(html: string, id: string): string | undefined {
  const buttons = Array.from(html.matchAll(/<button\b([^>]*)>/g), (match) => match[1])

  return buttons.find(
    (attributes) =>
      attribute(attributes, 'id') === id && attribute(attributes, 'role') === 'switch',
  )
}

function switchForLabel(
  html: string,
  labelText: string,
): { id: string; attributes: string } | undefined {
  const id = labelTarget(html, labelText)
  if (!id) return undefined

  const attributes = switchAttributes(html, id)
  if (!attributes) return undefined

  return { id, attributes }
}

let editorPromise: Promise<ComponentType<NewsEditorDialogProps>> | undefined

async function renderEditor(article?: HeroArticle): Promise<string> {
  editorPromise ??= loadNewsEditorDialog()
  const NewsEditorDialog = await editorPromise

  return renderToStaticMarkup(
    <NewsEditorDialog article={article} onClose={() => {}} onSave={() => {}} />,
  )
}

const authValue = {
  user: { id: 'staff-1', login: 'editor', role: 'admin' as const },
  loading: false,
  login: async () => {},
  logout: async () => {},
  clearUser: () => {},
}

let adminPromise: Promise<ComponentType> | undefined

async function renderAdmin(articles: HeroArticle[]): Promise<string> {
  adminPromise ??= loadAdmin()
  const Admin = await adminPromise
  articlesForRender = articles

  return renderToStaticMarkup(
    <MemoryRouter initialEntries={['/admin']}>
      <AuthContext.Provider value={authValue}>
        <Admin />
      </AuthContext.Provider>
    </MemoryRouter>,
  )
}

function tableRows(html: string): string[] {
  return Array.from(html.matchAll(/<tr\b[^>]*>([\s\S]*?)<\/tr>/g), (match) => match[1])
}

function rowForTitle(html: string, title: string): string | undefined {
  return tableRows(html).find((row) => row.includes(title))
}

function titleCellFor(html: string, title: string): string {
  const row = rowForTitle(html, title)
  assert.ok(row, `expected a table row for «${title}» in:\n${html}`)
  const match = row.match(/<td\b[^>]*>([\s\S]*?)<\/td>/)
  assert.ok(match, `expected a title cell in:\n${row}`)

  return match[1]
}

// The hero badge is an icon: an element with role="img" labelled «Головна подія».
function heroBadge(cell: string): string | undefined {
  const match = cell.match(
    /<[^>]*role="img"[^>]*aria-label="Головна подія"[^>]*>|<[^>]*aria-label="Головна подія"[^>]*role="img"[^>]*>/,
  )

  return match?.[0]
}

test('NewsEditorDialog renders an unchecked «Головна подія» switch for a new article', async () => {
  const html = await renderEditor()
  const heroSwitch = switchForLabel(html, 'Головна подія')

  assert.ok(heroSwitch, `expected a «Головна подія» switch in the editor markup:\n${html}`)
  assert.equal(heroSwitch.id, 'news-hero', `expected the hero switch to use id="news-hero" in:\n${html}`)
  assert.equal(attribute(heroSwitch.attributes, 'aria-checked'), 'false')
  assert.equal(attribute(heroSwitch.attributes, 'data-state'), 'unchecked')

  // The hero toggle joins the main-event toggle; «На головній» is gone.
  assert.ok(
    switchForLabel(html, 'Головна новина категорії'),
    `expected the existing «Головна новина категорії» switch to stay in:\n${html}`,
  )
  assert.equal(
    switchForLabel(html, 'На головній'),
    undefined,
    `expected no «На головній» switch in:\n${html}`,
  )
  assert.ok(
    !html.includes('news-featured'),
    `expected no #news-featured switch id in:\n${html}`,
  )
})

test('NewsEditorDialog mirrors article.hero in the «Головна подія» switch', async () => {
  const cases = [
    {
      name: 'checks the switch for an article assigned as the hero',
      article: makeArticle({ hero: true }),
      checked: 'true',
      state: 'checked',
    },
    {
      name: 'keeps the switch unchecked for an article that is not the hero',
      article: makeArticle({ hero: false }),
      checked: 'false',
      state: 'unchecked',
    },
  ]

  for (const { name, article, checked, state } of cases) {
    const html = await renderEditor(article)
    const heroSwitch = switchForLabel(html, 'Головна подія')

    assert.ok(heroSwitch, `${name}: expected the «Головна подія» switch in:\n${html}`)
    assert.equal(heroSwitch.id, 'news-hero', `${name}: expected id="news-hero" in:\n${html}`)
    assert.equal(
      attribute(heroSwitch.attributes, 'aria-checked'),
      checked,
      `${name}: unexpected hero switch state in:\n${html}`,
    )
    assert.equal(
      attribute(heroSwitch.attributes, 'data-state'),
      state,
      `${name}: unexpected hero switch data-state in:\n${html}`,
    )
  }
})

test('Admin shows a «Головна подія» badge by the title only for hero articles', async () => {
  const html = await renderAdmin([
    makeArticle({ id: 'hero', slug: 'hero', title: 'Призначена головна подія', hero: true }),
    makeArticle({ id: 'regular', slug: 'regular', title: 'Звичайна новина', hero: false }),
  ])
  const heroCell = titleCellFor(html, 'Призначена головна подія')
  const regularCell = titleCellFor(html, 'Звичайна новина')

  assert.ok(
    heroBadge(heroCell),
    `expected a «Головна подія» icon badge next to the hero title in:\n${heroCell}`,
  )
  assert.equal(
    heroBadge(regularCell),
    undefined,
    `expected no «Головна подія» badge next to a regular title in:\n${regularCell}`,
  )
})

test('Admin keeps the hero badge independent from the main-event marker', async () => {
  const cases: Array<{ name: string; article: HeroArticle; expectBadge: boolean }> = [
    {
      name: 'hero without other markers shows the badge',
      article: makeArticle({ title: 'Лише головна подія', hero: true }),
      expectBadge: true,
    },
    {
      name: 'hero that is also a main event shows the badge',
      article: makeArticle({ title: 'Головна подія категорії', hero: true, main_event: true }),
      expectBadge: true,
    },
    {
      name: 'main event without hero shows no badge',
      article: makeArticle({ title: 'Без головної події', hero: false, main_event: true }),
      expectBadge: false,
    },
  ]

  for (const { name, article, expectBadge } of cases) {
    const html = await renderAdmin([article])
    const cell = titleCellFor(html, article.title)

    assert.equal(
      heroBadge(cell) !== undefined,
      expectBadge,
      `${name}: unexpected hero badge state in:\n${cell}`,
    )
  }
})

test('Admin shows no featured star and no «Матеріалів на головній» counter', async () => {
  // `featured` is gone from HeroArticle, so the legacy flag is attached with a
  // cast: the fixture compiles before and after the removal while still
  // rendering a legacy featured article.
  const legacyFeatured = {
    ...makeArticle({ id: 'legacy', slug: 'legacy', title: 'Колись на головній' }),
    featured: true,
  } as HeroArticle
  const html = await renderAdmin([
    legacyFeatured,
    makeArticle({ id: 'regular', slug: 'regular', title: 'Звичайна новина' }),
  ])
  const cell = titleCellFor(html, 'Колись на головній')

  assert.ok(
    !cell.includes('lucide-star'),
    `expected no featured star next to a legacy featured title in:\n${cell}`,
  )
  assert.ok(
    !html.includes('Матеріалів на головній'),
    `expected no «Матеріалів на головній» counter in:\n${html}`,
  )
})
