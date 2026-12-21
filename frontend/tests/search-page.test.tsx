import { test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import type { ComponentType } from 'react'

// Compiled src modules import through the '@/...' alias; Node needs it resolved
// at runtime, exactly like the other frontend tests do.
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

async function loadSearchPage(): Promise<ComponentType> {
  // Loaded dynamically so the alias hook above is installed before Node
  // resolves Search's '@/api', '@/components/NewsCard' and '@/sections' imports.
  const pageModule = (await import('../src/pages/Search')) as {
    default: ComponentType
  }

  return pageModule.default
}

function renderSearch(entry: string): Promise<string> {
  return loadSearchPage().then((Search) =>
    renderToStaticMarkup(
      <MemoryRouter initialEntries={[entry]}>
        <Search />
      </MemoryRouter>,
    ),
  )
}

function inputTag(html: string): string {
  const match = html.match(/<input\b[^>]*>/)
  assert.ok(match, `expected one search input in:\n${html}`)

  return match[0]
}

test('SEARCH_PATH and SEARCH_TITLE describe the /search page and its document title', async () => {
  const constants = (await import('../src/constants/search')) as {
    SEARCH_PATH: string
    SEARCH_TITLE: string
  }

  // Other pages set document.title from their own page-specific constants and
  // do not compose it from SITE_NAME, so the literal title is asserted here.
  assert.equal(constants.SEARCH_PATH, '/search')
  assert.equal(constants.SEARCH_TITLE, 'Пошук — Мандат')
})

test('Search page renders the site header and footer around a centred search input', async () => {
  const html = await renderSearch('/search')

  assert.ok(html.includes('<header'), `expected the site header in:\n${html}`)
  assert.ok(html.includes('<footer'), `expected the site footer in:\n${html}`)
  assert.ok(
    html.includes('mx-auto max-w-[680px]'),
    `expected the input to be centred on the page in:\n${html}`,
  )
  assert.ok(
    html.includes('max-w-[1116px]'),
    `expected the page content to use the compact max-w-[1116px] wrapper in:\n${html}`,
  )

  const input = inputTag(html)
  for (const attribute of [
    'type="search"',
    'aria-label="Пошук новин"',
    'placeholder="Пошук новин…"',
    'maxLength="40"', // tags are up to 40 characters, and a tag click searches for it
    'autofocus',
    'value=""',
  ]) {
    assert.ok(input.includes(attribute), `expected ${attribute} in the search input: ${input}`)
  }

  assert.ok(
    !html.includes('Нічого не знайдено') && !html.includes('Не вдалося виконати пошук'),
    `expected no result or error text before anything was searched:\n${html}`,
  )
})

test('Search page takes its initial input value from the ?q= URL parameter', async () => {
  const html = await renderSearch('/search?q=%D0%9A%D0%B8%D1%97%D0%B2')
  const input = inputTag(html)

  assert.ok(
    input.includes('value="Київ"'),
    `expected the initial input value to come from ?q=, got: ${input}`,
  )
})

test('Search page with a whitespace-only ?q= shows no results and no "nothing found" text', async () => {
  const html = await renderSearch('/search?q=%20%20')
  const input = inputTag(html)

  assert.ok(input.includes('value="  "'), `expected the raw whitespace query in the input: ${input}`)
  assert.ok(
    !html.includes('Нічого не знайдено') && !html.includes('Не вдалося виконати пошук'),
    `expected no results message for a whitespace-only query:\n${html}`,
  )
})
