import { after, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import { existsSync } from 'node:fs'
import path from 'node:path'

import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import type { ComponentType, ReactNode } from 'react'

import { AuthContext } from '../src/context/auth-context'
import { DICTIONARIES } from '../src/i18n/dictionaries'
import type { Lang } from '../src/i18n/langs'

// Compiled src modules use the '@/...' alias.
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

// tsc emits no binary assets; give the compiled asset imports a module path and
// let a require extension return the filename instead of the file contents.
const assetExtensions = new Set(['.jpg', '.jpeg', '.png', '.svg', '.webp'])

moduleInternals._resolveFilename = function resolveAlias(request, ...rest) {
  const target = request.startsWith('@/') ? path.join(compiledSrcRoot, request.slice(2)) : request

  if (assetExtensions.has(path.extname(target)) && !existsSync(target)) return target
  return originalResolveFilename.call(moduleInternals, target, ...rest)
}

const originalJpgLoader = require.extensions['.jpg']
require.extensions['.jpg'] = (module, filename) => {
  module.exports = filename
}

// AuthProvider starts in a loading state, which hides both the admin page and the
// login form from a static render. Replace only that provider with a test value.
let authUser: { id: string; login: string; role: 'admin' | 'moderator' } | null = {
  id: 'staff-1',
  login: 'editor',
  role: 'admin',
}

function TestAuthProvider({ children }: { children?: ReactNode }) {
  const value = {
    user: authUser,
    loading: false,
    login: async () => undefined,
    logout: async () => undefined,
    clearUser: () => undefined,
  }

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

moduleInternals._load = function loadWithAuthProvider(request, ...rest) {
  if (request === '@/components/auth/AuthProvider') {
    return { __esModule: true, default: TestAuthProvider }
  }
  return originalLoad.call(moduleInternals, request, ...rest)
}

after(() => {
  moduleInternals._resolveFilename = originalResolveFilename
  moduleInternals._load = originalLoad
  if (originalJpgLoader) require.extensions['.jpg'] = originalJpgLoader
  else delete require.extensions['.jpg']
})

let App: ComponentType | undefined

async function renderApp(entry: string): Promise<string> {
  App ??= (await import('../src/App')).default

  return renderToStaticMarkup(
    <MemoryRouter initialEntries={[entry]}>
      <App />
    </MemoryRouter>,
  )
}

const PUBLIC_PATHS = [
  '/',
  '/economics',
  '/sport',
  '/international',
  '/politics',
  '/regional',
  '/interview',
  '/news',
  '/search',
  '/rules',
  '/advertising',
  '/advertising/banners',
  '/advertising/longreads',
  '/advertising/partner-materials',
  '/advertising/client-projects',
  '/contacts',
  '/about',
  '/editorial-policy',
  '/news/test-slug',
]

function prefixFor(lang: Lang): string {
  return lang === 'ua' ? '' : `/${lang}`
}

test('every public route renders unprefixed and under /ru and /en', async () => {
  for (const lang of ['ua', 'ru', 'en'] as Lang[]) {
    for (const sitePath of PUBLIC_PATHS) {
      const entry = `${prefixFor(lang)}${sitePath === '/' && lang !== 'ua' ? '' : sitePath}`
      const html = await renderApp(entry)

      assert.ok(html.includes('<header'), `${entry}: expected the public header in:\n${html}`)
      assert.ok(html.includes('<footer'), `${entry}: expected the public footer in:\n${html}`)
      assert.ok(
        !html.includes('Перевірка авторизації…'),
        `${entry}: a public route must not render an admin guard`,
      )
    }
  }
})

test('a prefixed news page renders its navigation labels in that language', async () => {
  const ukEconomy = DICTIONARIES.ua.nav.links['/economics'].label
  const ruEconomy = DICTIONARIES.ru.nav.links['/economics'].label
  const enEconomy = DICTIONARIES.en.nav.links['/economics'].label

  assert.notEqual(ruEconomy, ukEconomy, 'the Russian dictionary must be a real translation')
  assert.notEqual(enEconomy, ukEconomy, 'the English dictionary must be a real translation')

  const ruHtml = await renderApp('/ru/news')
  const enHtml = await renderApp('/en/news')

  assert.ok(ruHtml.includes(ruEconomy), `expected «${ruEconomy}» in the /ru header:\n${ruHtml}`)
  assert.ok(enHtml.includes(enEconomy), `expected «${enEconomy}» in the /en header:\n${enHtml}`)
  assert.ok(!enHtml.includes(ukEconomy), `the /en header must not use Ukrainian labels:\n${enHtml}`)
})

test('admin routes exist only unprefixed and stay Ukrainian', async () => {
  authUser = { id: 'staff-1', login: 'editor', role: 'admin' }
  const adminHtml = await renderApp('/admin')
  assert.ok(adminHtml.includes('Статистика'), `expected the admin panel at /admin:\n${adminHtml}`)

  authUser = null
  const loginHtml = await renderApp('/admin/login')
  assert.ok(
    loginHtml.includes('type="password"'),
    `expected the login form at /admin/login:\n${loginHtml}`,
  )

  authUser = { id: 'staff-1', login: 'editor', role: 'admin' }
  for (const entry of ['/ru/admin', '/en/admin', '/ru/admin/login', '/en/admin/login']) {
    const html = await renderApp(entry)
    assert.ok(!html.includes('Статистика'), `${entry}: admin must not be localized`)
    assert.ok(!html.includes('type="password"'), `${entry}: admin login must not be localized`)
    assert.ok(!html.includes('<header'), `${entry}: no public page should be rendered`)
  }
})

test('an unknown path renders a Ukrainian not-found message with a link home', async () => {
  const html = await renderApp('/mandat-404-test-dec22')

  const match = /не знайдено|не існує|сторінку не/i.exec(html)
  assert.ok(match, `expected a Ukrainian not-found message in:\n${html}`)
  assert.ok(
    html.slice(match.index).includes('href="/"'),
    `expected a link to the home page after the not-found message in:\n${html}`,
  )
  assert.ok(html.includes('<header'), 'the public header stays on the not-found page')
})
