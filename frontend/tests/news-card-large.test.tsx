import { after, test } from 'node:test'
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
}

const moduleInternals = Module as unknown as ModuleInternals
const originalResolveFilename = moduleInternals._resolveFilename
const compiledSrcRoot = path.resolve(__dirname, '..', 'src')

moduleInternals._resolveFilename = function resolveAlias(request, ...rest) {
  const target = request.startsWith('@/') ? path.join(compiledSrcRoot, request.slice(2)) : request

  return originalResolveFilename.call(moduleInternals, target, ...rest)
}

after(() => {
  moduleInternals._resolveFilename = originalResolveFilename
})

// The props these tests pass to NewsCard.
type NewsCardProps = { article: Article; large?: boolean }

async function loadNewsCard(): Promise<ComponentType<NewsCardProps>> {
  const newsCardModule = await import('../src/components/NewsCard')

  return newsCardModule.default as unknown as ComponentType<NewsCardProps>
}

function makeArticle(overrides: Partial<Article> = {}): Article {
  return {
    id: 'test-slug',
    category: 'Міжнародні новини',
    title: 'Тестовий заголовок новини',
    excerpt: 'Короткий опис новини для картки',
    views: '12,4\u00A0тис.',
    publishedAt: '25.10.2026, 14:35',
    coverUrl: 'https://cdn.example.com/news-card.jpg',
    ...overrides,
  }
}

function attribute(attributes: string, name: string): string | undefined {
  const match = attributes.match(new RegExp(`(?:^|\\s)${name}="([^"]*)"`))

  return match?.[1]
}

function openingAttributes(html: string, tag: string): string {
  const match = html.match(new RegExp(`<${tag}\\b([^>]*)>`))
  assert.ok(match, `expected a <${tag}> element in:\n${html}`)

  return match[1]
}

function classTokens(attributes: string): string[] {
  return (attribute(attributes, 'class') ?? '').split(/\s+/).filter(Boolean)
}

// The content block is the <div> that wraps the heading.
function contentClassTokens(html: string): string[] {
  const match = html.match(/<div\b([^>]*)><h3\b/)
  assert.ok(match, `expected a <div> wrapping the <h3> in:\n${html}`)

  return classTokens(match[1])
}

// The meta (date) row is the <div> right after the excerpt.
function metaRowClassTokens(html: string): string[] {
  const match = html.match(/<\/p><div\b([^>]*)>/)
  assert.ok(match, `expected a <div> right after the excerpt in:\n${html}`)

  return classTokens(match[1])
}

function renderCard(NewsCard: ComponentType<NewsCardProps>, props: NewsCardProps): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <NewsCard {...props} />
    </MemoryRouter>,
  )
}

test('NewsCard renders the large-block classes for the large prop', async () => {
  const NewsCard = await loadNewsCard()
  const html = renderCard(NewsCard, {
    article: makeArticle({ id: 'large-card' }),
    large: true,
  })

  const linkClasses = classTokens(openingAttributes(html, 'a'))
  const titleClasses = classTokens(openingAttributes(html, 'h3'))
  const excerptClasses = classTokens(openingAttributes(html, 'p'))

  assert.ok(
    linkClasses.includes('lg:col-span-2'),
    `expected the large outer link to include lg:col-span-2 in:\n${html}`,
  )
  assert.ok(
    linkClasses.includes('lg:row-span-2'),
    `expected the large outer link to include lg:row-span-2 in:\n${html}`,
  )
  assert.ok(
    titleClasses.includes('text-[18px]'),
    `expected the large card title to use text-[18px] in:\n${html}`,
  )
  // The first <div> of the card is the image block: at least 3:2, growing down to the heading.
  const imageClasses = classTokens(openingAttributes(html, 'div'))

  for (const className of ['relative', 'aspect-[3/2]', 'shrink-0', 'grow', 'overflow-hidden']) {
    assert.ok(
      imageClasses.includes(className),
      `expected the large card image block to include ${className} in:\n${html}`,
    )
  }
  for (const className of ['aspect-video', 'aspect-[70/41]', 'aspect-[30/11]', 'lg:min-h-[216px]', 'lg:aspect-auto']) {
    assert.ok(
      !imageClasses.includes(className),
      `expected the large card image block not to include ${className} in:\n${html}`,
    )
  }
  // Tight spacing: the heading follows the picture and the excerpt sits on the divider line.
  const contentClasses = contentClassTokens(html)

  for (const className of ['px-[18px]', 'pt-1', 'pb-[14px]']) {
    assert.ok(
      contentClasses.includes(className),
      `expected the large card content to include ${className} in:\n${html}`,
    )
  }
  for (const className of ['p-[18px]', 'flex-1']) {
    assert.ok(
      !contentClasses.includes(className),
      `expected the large card content not to include ${className} in:\n${html}`,
    )
  }
  assert.ok(
    excerptClasses.includes('text-[13px]'),
    `expected the large card excerpt to use text-[13px] in:\n${html}`,
  )
  const metaClasses = metaRowClassTokens(html)

  for (const className of ['mt-1', 'pt-[10px]', 'text-[11px]']) {
    assert.ok(
      metaClasses.includes(className),
      `expected the large card meta row to include ${className} in:\n${html}`,
    )
  }
  assert.ok(
    !metaClasses.includes('mt-4'),
    `expected the large card meta row not to include mt-4 in:\n${html}`,
  )
})

test('NewsCard keeps the regular classes without the large prop', async () => {
  const NewsCard = await loadNewsCard()
  const html = renderCard(NewsCard, {
    article: makeArticle({ id: 'regular' }),
  })

  const linkClasses = classTokens(openingAttributes(html, 'a'))
  const titleClasses = classTokens(openingAttributes(html, 'h3'))

  for (const className of ['lg:col-span-2', 'lg:row-span-2']) {
    assert.ok(
      !linkClasses.includes(className),
      `expected the regular outer link not to include ${className} in:\n${html}`,
    )
  }
  assert.ok(
    titleClasses.includes('text-[15px]'),
    `expected the regular card title to keep text-[15px] in:\n${html}`,
  )
  // Tight spacing: the heading follows the picture and the excerpt sits on the divider line.
  const contentClasses = contentClassTokens(html)

  for (const className of ['px-[18px]', 'pt-1', 'pb-[14px]']) {
    assert.ok(
      contentClasses.includes(className),
      `expected the regular card content to include ${className} in:\n${html}`,
    )
  }
  for (const className of ['p-[18px]', 'flex-1']) {
    assert.ok(
      !contentClasses.includes(className),
      `expected the regular card content not to include ${className} in:\n${html}`,
    )
  }
  const metaClasses = metaRowClassTokens(html)

  for (const className of ['mt-1', 'pt-[13px]', 'text-[11px]']) {
    assert.ok(
      metaClasses.includes(className),
      `expected the regular card meta row to include ${className} in:\n${html}`,
    )
  }
  assert.ok(
    !metaClasses.includes('mt-[22px]'),
    `expected the regular card meta row not to include mt-[22px] in:\n${html}`,
  )
  // The picture grows on the regular card too, so no empty space is left above the heading.
  const imageClasses = classTokens(openingAttributes(html, 'div'))

  for (const className of ['relative', 'aspect-[70/41]', 'shrink-0', 'grow', 'overflow-hidden']) {
    assert.ok(
      imageClasses.includes(className),
      `expected the regular card image block to include ${className} in:\n${html}`,
    )
  }
  for (const className of ['aspect-video', 'aspect-[3/2]']) {
    assert.ok(
      !imageClasses.includes(className),
      `expected the regular card image block not to include ${className} in:\n${html}`,
    )
  }
})
