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

async function loadHeader(): Promise<ComponentType> {
  // Loaded dynamically so the alias hook above is installed before Node
  // resolves Header's '@/components/MandatLogo' and '@/constants' imports.
  const headerModule = (await import('../src/sections/Header')) as {
    default: ComponentType
  }

  return headerModule.default
}

interface Anchor {
  attributes: string
  content: string
}

function anchorsIn(html: string): Anchor[] {
  const anchors: Anchor[] = []
  const pattern = /<a\b([^>]*)>([\s\S]*?)<\/a>/g
  let match: RegExpExecArray | null = pattern.exec(html)

  while (match) {
    anchors.push({ attributes: match[1], content: match[2] })
    match = pattern.exec(html)
  }

  return anchors
}

test('Header shows only a magnifier link to /search, with no live search input or panel', async () => {
  const Header = await loadHeader()

  const html = renderToStaticMarkup(
    <MemoryRouter>
      <Header />
    </MemoryRouter>,
  )

  assert.ok(
    !html.includes('<input'),
    `expected no search input in the header at any breakpoint:\n${html}`,
  )
  assert.ok(
    !html.includes('placeholder="Пошук новин…"'),
    `expected the removed live-search placeholder not to be in the header:\n${html}`,
  )
  assert.ok(
    !html.includes('role="combobox"') &&
      !html.includes('role="listbox"') &&
      !html.includes('aria-expanded'),
    `expected no search panel or toggle left in the header:\n${html}`,
  )
  assert.ok(
    !html.includes('href="#news"'),
    `expected the header navigation to keep real routes, not the legacy #news anchor:\n${html}`,
  )

  const searchLinks = anchorsIn(html).filter((anchor) =>
    anchor.attributes.includes('href="/search"'),
  )

  assert.equal(
    searchLinks.length,
    1,
    `expected exactly one magnifier link to /search in the header:\n${html}`,
  )
  const link = searchLinks[0]
  assert.ok(
    link.attributes.includes('aria-label="Пошук новин"'),
    `expected the magnifier link to be labelled Пошук новин:\n${html}`,
  )
  assert.ok(
    link.content.includes('<svg') && link.content.includes('lucide-search'),
    `expected the lucide Search icon inside the magnifier link:\n${html}`,
  )

  const classMatch = link.attributes.match(/class="([^"]*)"/)
  assert.ok(classMatch, `expected classes on the magnifier link:\n${html}`)
  const classes = classMatch[1].split(/\s+/)
  assert.ok(
    !classes.some((name) => name === 'hidden' || name.endsWith(':hidden')),
    `expected the magnifier link to be visible at every breakpoint, got classes: ${classes.join(' ')}`,
  )
})
