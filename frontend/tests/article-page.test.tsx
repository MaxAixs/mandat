import { test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter, Route, Routes } from 'react-router'
import type { ComponentType } from 'react'

import { NAV_LINKS, SITE_NAME } from '../src/constants'
import type { Article, ArticleDetail } from '../src/types'

// Compiled src modules import through the '@/...' alias; Node needs it resolved
// at runtime, exactly like the existing API tests do.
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

interface ArticlePageModule {
  default: ComponentType
  ArticleContent: ComponentType<{ article: ArticleDetail }>
}

async function loadArticlePage(): Promise<ArticlePageModule> {
  // A literal specifier makes tsc compile src/pages/Article.tsx into the test
  // output tree, so the runtime import finds the real page module.
  return (await import('../src/pages/Article')) as ArticlePageModule
}

async function loadNewsCard(): Promise<ComponentType<{ article: Article }>> {
  const newsCardModule = await import('../src/components/NewsCard')

  return newsCardModule.default
}

async function loadHeader(): Promise<ComponentType> {
  const headerModule = await import('../src/sections/Header')

  return headerModule.default
}

function makeArticle(overrides: Partial<Article> = {}): Article {
  return {
    id: 'test-slug',
    category: 'Міжнародні новини',
    title: 'Тестовий заголовок новини',
    excerpt: 'Короткий опис новини для картки',
    views: '12,4\u00A0тис.',
    publishedAt: '25.10.2026, 14:35',
    comments: '32 коментарі',
    coverUrl: 'https://cdn.example.com/news-card.jpg',
    ...overrides,
  }
}

function makeArticleDetail(overrides: Partial<ArticleDetail> = {}): ArticleDetail {
  return {
    ...makeArticle({
      id: 'test-slug',
      category: 'Міжнародні новини',
      title: 'Повний заголовок статті',
      excerpt: 'Стислий опис статті',
      coverUrl: 'https://cdn.example.com/article-cover.jpg',
    }),
    // Legacy plain text as the backend delivers it: escaped, with its line breaks kept.
    text:
      '<p>Перший абзац із &lt;strong&gt;розміткою&lt;/strong&gt;.</p>' +
      '<p>Другий абзац.<br>Рядок з відступами</p>' +
      '<p>&lt;script&gt;alert(&quot;xss&quot;)&lt;/script&gt;</p>',
    ...overrides,
  }
}

function attribute(attributes: string, name: string): string | undefined {
  const match = attributes.match(new RegExp(`(?:^|\\s)${name}="([^"]*)"`))

  return match?.[1]
}

function anchors(html: string): { attributes: string; content: string }[] {
  return Array.from(html.matchAll(/<a\b([^>]*)>([\s\S]*?)<\/a>/g), (match) => ({
    attributes: match[1],
    content: match[2],
  }))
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

function visibleText(html: string): string {
  return decodeHtml(html.replace(/<[^>]*>/g, ' '))
}

/** The header shows the short dictionary label where the rubric defines one. */
function renderedNavLabels(): string[] {
  return NAV_LINKS.map((link) => link.shortLabel ?? link.label)
}

function elementsWithClass(html: string, className: string): string[] {
  const pattern = new RegExp(
    `<([a-z][a-z0-9]*)\\b[^>]*\\bclass="[^"]*\\b${className}\\b[^"]*"[^>]*>([\\s\\S]*?)<\\/\\1>`,
    'gi',
  )

  return Array.from(html.matchAll(pattern), (match) => match[2])
}

test('NewsCard wraps the whole card in an encoded article link', async () => {
  const NewsCard = await loadNewsCard()
  const slug = 'світ/економіка 2026?x=1&y=2'
  const article = makeArticle({
    id: slug,
    category: 'Міжнародні новини',
    title: 'Картка зі складним слагом',
    excerpt: 'Опис картки зі складним слагом',
  })
  const expectedHref = `/news/${encodeURIComponent(slug)}`

  const html = renderToStaticMarkup(
    <MemoryRouter>
      <NewsCard article={article} />
    </MemoryRouter>,
  )

  const link = anchors(html).find(
    (candidate) => attribute(candidate.attributes, 'href') === expectedHref,
  )

  assert.ok(link, `expected a link to ${expectedHref} in:\n${html}`)

  const cardText = visibleText(link.content)
  for (const value of [article.title, article.excerpt, article.category, article.publishedAt]) {
    assert.ok(
      cardText.includes(value),
      `expected the whole card, including ${JSON.stringify(value)}, inside the article link`,
    )
  }
  assert.ok(
    !cardText.includes(article.views),
    `view counts are hidden, but found ${JSON.stringify(article.views)} in:\n${cardText}`,
  )
})

test('Header logo links home while keeping navigation and search', async () => {
  const Header = await loadHeader()

  const html = renderToStaticMarkup(
    <MemoryRouter>
      <Header />
    </MemoryRouter>,
  )

  const logo = anchors(html).find((candidate) =>
    candidate.content.includes(`aria-label="${SITE_NAME}"`),
  )

  assert.ok(logo, `expected the logo link in:\n${html}`)
  assert.equal(attribute(logo.attributes, 'href'), '/')
  assert.match(logo.content, /fill-mandat-red/, 'the logo mark must be kept')

  // React escapes apostrophes as &#x27;, so compare against decoded markup.
  const decodedNavigationHtml = decodeHtml(html)
  for (const label of renderedNavLabels()) {
    assert.ok(decodedNavigationHtml.includes(label), `expected navigation item ${label}`)
  }

  const searchLink = anchors(html).find(
    (candidate) => attribute(candidate.attributes, 'aria-label') === 'Пошук новин',
  )

  assert.ok(searchLink, `expected the search link in:\n${html}`)
  assert.equal(attribute(searchLink.attributes, 'href'), '/search')
  assert.match(searchLink.content, /lucide-search/, 'the search icon must be kept')
})

test('Article route keeps the site chrome and starts in a loading state', async () => {
  const { default: ArticlePage } = await loadArticlePage()
  assert.equal(typeof ArticlePage, 'function', 'Article.tsx must default-export the page')

  const originalFetch = globalThis.fetch
  let fetchCalls = 0
  globalThis.fetch = (async () => {
    fetchCalls += 1
    throw new Error('fetch must not run during SSR')
  }) as typeof fetch

  let html = ''
  try {
    html = renderToStaticMarkup(
      <MemoryRouter initialEntries={['/news/test-slug']}>
        <Routes>
          <Route path="/news/:slug" element={<ArticlePage />} />
        </Routes>
      </MemoryRouter>,
    )
  } finally {
    globalThis.fetch = originalFetch
  }

  assert.equal(fetchCalls, 0, 'SSR must not run data-loading effects')
  assert.match(html, /<header\b/, 'expected the site header')
  assert.match(html, /<footer\b/, 'expected the site footer')
  assert.ok(html.includes(SITE_NAME), 'expected the header logo text')
  const decodedNavigationHtml = decodeHtml(html)
  for (const label of renderedNavLabels()) {
    assert.ok(decodedNavigationHtml.includes(label), `expected navigation item ${label}`)
  }
  assert.ok(html.includes('Усі права захищено'), 'expected the footer content')

  const loadingStatus = /role="status"|aria-live="polite"|Завантаж/
  assert.ok(loadingStatus.test(html), `expected a loading status in:\n${html}`)
  assert.ok(!html.includes('Новину не знайдено.'), 'initial SSR must not show a not-found error')
})

test('ArticleContent renders a complete article with its legacy text kept literal', async () => {
  const { ArticleContent } = await loadArticlePage()
  assert.equal(typeof ArticleContent, 'function', 'Article.tsx must export ArticleContent')

  const article = makeArticleDetail()

  const html = renderToStaticMarkup(
    <MemoryRouter>
      <ArticleContent article={article} />
    </MemoryRouter>,
  )

  const cover = Array.from(html.matchAll(/<img\b([^>]*)>/g), (match) => match[1]).find(
    (attributes) => decodeHtml(attribute(attributes, 'src') ?? '') === article.coverUrl,
  )
  assert.ok(cover, `expected the cover image ${article.coverUrl} in:\n${html}`)

  const alt = decodeHtml(attribute(cover, 'alt') ?? '')
  assert.ok(alt.length > 0, 'the cover image must have a non-empty alt')
  assert.ok(
    alt.includes(article.title),
    `expected the cover alt to describe the article, got ${JSON.stringify(alt)}`,
  )

  const text = visibleText(html)
  assert.ok(text.includes(article.title), 'expected the article title as visible text')
  assert.ok(text.includes(article.publishedAt), 'expected the publication date')
  assert.ok(
    !text.includes(article.views),
    `view counts are hidden, but found ${JSON.stringify(article.views)} in:\n${text}`,
  )

  const textBlocks = elementsWithClass(html, 'article-body')
  assert.ok(
    textBlocks.some((block) => block === article.text),
    `expected the body HTML in an .article-body element, got:\n${html}`,
  )
  assert.ok(!html.includes('whitespace-pre-line'), `expected no whitespace-pre-line in:\n${html}`)

  assert.ok(!html.includes('<strong>'), 'article HTML must not become a <strong> element')
  assert.ok(!/<script\b/i.test(html), 'article script must not become a <script> element')
  assert.ok(html.includes('&lt;strong&gt;'), 'expected escaped article HTML')
  assert.ok(html.includes('&lt;script&gt;'), 'expected escaped article script')
})

test('ArticleContent renders the pattern cover fallback when the image is missing', async () => {
  const { ArticleContent } = await loadArticlePage()
  const article = makeArticleDetail({ coverUrl: undefined })

  const html = renderToStaticMarkup(
    <MemoryRouter>
      <ArticleContent article={article} />
    </MemoryRouter>,
  )

  // The responsive cover sits above the title. Without an image it must keep
  // the site's diagonal/radial pattern instead of collapsing into an empty band.
  const titleIndex = html.search(/<h1\b/)
  assert.ok(titleIndex > 0, `expected the cover before the article title in:\n${html}`)

  const coverMarkup = html.slice(0, titleIndex)

  assert.ok(
    coverMarkup.includes('repeating-linear-gradient'),
    `expected the diagonal pattern fallback in the cover markup:\n${coverMarkup}`,
  )
  assert.ok(
    coverMarkup.includes('radial-gradient'),
    `expected the radial glow fallback in the cover markup:\n${coverMarkup}`,
  )
  assert.ok(
    !/<img\b/i.test(coverMarkup),
    `expected no cover image when coverUrl is absent, got:\n${coverMarkup}`,
  )
})
