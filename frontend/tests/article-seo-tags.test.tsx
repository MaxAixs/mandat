import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import Module from 'node:module'
import path from 'node:path'

import { act } from 'react'
import type { ComponentType } from 'react'
import type { Root } from 'react-dom/client'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'

import { LanguageContext } from '../src/i18n/language-context'
import type { Lang } from '../src/i18n/langs'
import type { ArticleDetail } from '../src/types'

// Compiled src modules import through the '@/...' alias; Node needs it
// resolved at runtime, exactly like the other frontend suites do.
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

interface DomWindow {
  document: Document
  navigator: Navigator
  HTMLElement: typeof HTMLElement
  Node: typeof Node
  Event: typeof Event
  MouseEvent: typeof MouseEvent
  KeyboardEvent: typeof KeyboardEvent
  MutationObserver: typeof MutationObserver
  DocumentFragment: typeof DocumentFragment
  getComputedStyle: (element: Element) => CSSStyleDeclaration
  localStorage: Storage
  scrollTo: () => void
}

// The article page uses browser APIs on mount; jsdom supplies them. Radix and
// the theme switcher need a few globals beyond window/document.
const DOM_GLOBALS = [
  'window',
  'document',
  'navigator',
  'HTMLElement',
  'Node',
  'Event',
  'MouseEvent',
  'KeyboardEvent',
  'MutationObserver',
  'DocumentFragment',
  'getComputedStyle',
  'localStorage',
] as const

const globals = globalThis as unknown as Record<string, unknown>
type SavedGlobals = Array<[string, PropertyDescriptor | undefined]>

let savedGlobals: SavedGlobals = []

function installDom(win: DomWindow): void {
  savedGlobals = DOM_GLOBALS.map((name) => [
    name,
    Object.getOwnPropertyDescriptor(globalThis, name),
  ])
  const values: Record<string, unknown> = {
    window: win,
    document: win.document,
    navigator: win.navigator,
    HTMLElement: win.HTMLElement,
    Node: win.Node,
    Event: win.Event,
    MouseEvent: win.MouseEvent,
    KeyboardEvent: win.KeyboardEvent,
    MutationObserver: win.MutationObserver,
    DocumentFragment: win.DocumentFragment,
    getComputedStyle: win.getComputedStyle.bind(win),
    localStorage: win.localStorage,
    ResizeObserver: class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  }
  for (const [name, value] of Object.entries(values)) {
    Object.defineProperty(globalThis, name, { configurable: true, writable: true, value })
  }
  Object.defineProperty(globalThis, 'IS_REACT_ACT_ENVIRONMENT', {
    configurable: true,
    writable: true,
    value: true,
  })
}

function restoreDom(): void {
  for (const [name, descriptor] of savedGlobals) {
    if (descriptor) Object.defineProperty(globalThis, name, descriptor)
    else delete globals[name]
  }
  savedGlobals = []
  delete globals.IS_REACT_ACT_ENVIRONMENT
}

// The new article fields are not on ArticleDetail in the RED state. A local
// fixture type keeps both states compiling; casting happens at the boundary.
interface ArticleImageFixture {
  url: string
  caption?: string
  author?: string
}

type SeoArticle = Omit<ArticleDetail, 'images'> & {
  images?: ArticleImageFixture[]
  metaDescription?: string
  tags?: string[]
  coverCaption?: string
  coverAuthor?: string
}

const COVER_URL = 'https://cdn.example.com/article-cover.jpg'
const IMAGE_A = 'https://cdn.example.com/images/image-a.jpg'
const IMAGE_B = 'https://cdn.example.com/images/image-b.jpg'

function makeArticle(overrides: Partial<SeoArticle> = {}): SeoArticle {
  return {
    id: 'test-slug',
    category: 'Політика',
    title: 'Повний заголовок статті',
    excerpt: 'Стислий опис статті',
    views: '0',
    publishedAt: '25.10.2026, 14:35',
    coverUrl: COVER_URL,
    text: '<p>Перший абзац.</p><p>Другий абзац.</p>',
    ...overrides,
  }
}

function attribute(attributes: string, name: string): string | undefined {
  const match = attributes.match(new RegExp(`(?:^|\\s)${name}="([^"]*)"`))

  return match?.[1]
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

function anchors(html: string): Array<{ attributes: string; content: string }> {
  return Array.from(html.matchAll(/<a\b([^>]*)>([\s\S]*?)<\/a>/g), (match) => ({
    attributes: match[1],
    content: match[2],
  }))
}

function figures(html: string): string[] {
  return Array.from(html.matchAll(/<figure\b[^>]*>([\s\S]*?)<\/figure>/gi), (match) => match[1])
}

function figureWithImage(html: string, src: string): string | undefined {
  return figures(html).find((figure) => {
    const image = figure.match(/<img\b([^>]*)>/)
    return image ? decodeHtml(attribute(image[1], 'src') ?? '') === src : false
  })
}

function figureCaption(figure: string | undefined): string {
  if (!figure) return ''
  const caption = figure.match(/<figcaption\b[^>]*>([\s\S]*?)<\/figcaption>/i)
  return caption ? decodeHtml(caption[1].replace(/<[^>]*>/g, ' ').trim()) : ''
}

function searchLinks(html: string): string[] {
  return anchors(html)
    .map((anchor) => decodeHtml(attribute(anchor.attributes, 'href') ?? ''))
    .filter((href) => href.includes('/search?') && href.includes('q='))
}

let ArticleContent: ComponentType<{ article: SeoArticle }> | undefined
let ArticlePage: ComponentType | undefined
let createRoot: (container: Element | DocumentFragment) => Root
let root: Root | undefined
let container: HTMLElement | undefined

before(async () => {
  const win: DomWindow = await (async () => {
    const jsdomSpecifier = 'jsdom'
    const jsdom = (await import(jsdomSpecifier)) as {
      JSDOM: new (html?: string, options?: { url?: string }) => { window: DomWindow }
    }
    return new jsdom.JSDOM('<!doctype html><html><head></head><body></body></html>', {
      url: 'http://localhost/',
    }).window
  })()
  win.scrollTo = () => undefined
  installDom(win)
  createRoot = (await import('react-dom/client')).createRoot

  const articleModule = await import('../src/pages/Article')
  ArticleContent = articleModule.ArticleContent as ComponentType<{ article: SeoArticle }>
  ArticlePage = articleModule.default as ComponentType
})

after(async () => {
  await new Promise<void>((resolve) => setTimeout(resolve, 0))
  if (root) act(() => root!.unmount())
  container?.remove()
  restoreDom()
  moduleInternals._resolveFilename = originalResolveFilename
})

const originalFetch = globalThis.fetch

afterEach(() => {
  if (root) act(() => root!.unmount())
  container?.remove()
  root = undefined
  container = undefined
  // Fresh head and body: the next test mounts into body and reads meta tags from head.
  document.documentElement.replaceChildren(document.createElement('head'), document.createElement('body'))
  document.title = ''
  globalThis.fetch = originalFetch
})

async function contentHtml(article: SeoArticle, lang: Lang = 'ua'): Promise<string> {
  assert.ok(ArticleContent, 'ArticleContent must be loaded from src/pages/Article')
  const Content = ArticleContent
  return renderToStaticMarkup(
    <LanguageContext.Provider value={lang}>
      <MemoryRouter>
        <Content article={article} />
      </MemoryRouter>
    </LanguageContext.Provider>,
  )
}

function detailBody(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    slug: 'test-slug',
    category: 'Політика',
    title: 'Повний заголовок статті',
    description: 'Стислий опис статті',
    meta_description: 'SEO опис статті',
    tags: ['Космос'],
    cover_url: COVER_URL,
    cover_caption: '',
    cover_author: '',
    images: [],
    main_event: false,
    views: 0,
    published_at: '2026-10-25T11:35:00Z',
    text: 'Текст статті',
    video: null,
    ...overrides,
  }
}

function mockArticleDetail(detail: Record<string, unknown>): void {
  globalThis.fetch = async (input) => {
    const url = String(input)
    if (url.includes('/view')) return new Response(JSON.stringify({ views: 1 }), { status: 200 })
    return new Response(JSON.stringify(detail), { status: 200 })
  }
}

async function mountArticlePage(): Promise<void> {
  assert.ok(ArticlePage, 'src/pages/Article must default-export the page')
  const Page = ArticlePage
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
  await act(async () => {
    root!.render(
      <MemoryRouter initialEntries={['/news/test-slug']}>
        <Routes>
          <Route path="/news/:slug" element={<Page />} />
        </Routes>
      </MemoryRouter>,
    )
    await new Promise<void>((resolve) => setImmediate(resolve))
  })
  for (let turn = 0; turn < 20 && !container.innerHTML.includes('Текст статті'); turn += 1) {
    await act(async () => {
      await new Promise<void>((resolve) => setImmediate(resolve))
    })
  }
}

test('ArticleContent renders each tag as a link to the localized search query', async () => {
  const tags = ['Космос', 'Технології & NASA', 'світ/економіка']
  const html = await contentHtml(makeArticle({ tags }))

  const links = searchLinks(html)

  assert.equal(links.length, tags.length, `expected one search link per tag in:\n${html}`)
  for (const [index, tag] of tags.entries()) {
    const url = new URL(links[index], 'http://localhost')

    assert.equal(url.pathname, '/search', `expected the unprefixed search path in:\n${html}`)
    assert.equal(url.searchParams.get('q'), tag, `expected the tag «${tag}» as the q parameter`)
  }
  assert.ok(!links[1].includes('&'), `the & in a tag must be encoded, got:\n${links[1]}`)
  for (const tag of tags) {
    // The markup escapes & as &amp;.
    assert.ok(html.includes(tag.replace(/&/g, '&amp;')), `expected the tag «${tag}» to be visible in:\n${html}`)
  }
})

test('ArticleContent localizes tag links on a Russian page', async () => {
  const html = await contentHtml(makeArticle({ tags: ['Космос', 'Нові технології'] }), 'ru')
  const links = searchLinks(html)

  assert.equal(links.length, 2, `expected two search links in:\n${html}`)
  for (const [index, tag] of ['Космос', 'Нові технології'].entries()) {
    const url = new URL(links[index], 'http://localhost')

    assert.equal(url.pathname, '/ru/search', `expected the /ru prefix in:\n${html}`)
    assert.equal(url.searchParams.get('q'), tag)
  }
})

test('ArticleContent renders no tags row when the article has no tags', async () => {
  for (const tags of [[], undefined]) {
    const html = await contentHtml(makeArticle({ tags }))

    assert.deepEqual(searchLinks(html), [], `expected no tag links in:\n${html}`)
  }
})

test('ArticleContent shows the cover caption and photographer under the cover', async () => {
  const html = await contentHtml(
    makeArticle({ coverCaption: 'Міст уночі', coverAuthor: 'Іван Іванов' }),
  )
  const caption = figureCaption(figureWithImage(html, COVER_URL))

  assert.ok(caption.includes('Міст уночі'), `expected the cover caption in:\n${caption}`)
  assert.ok(caption.includes('Фото:'), `expected the photo credit label in:\n${caption}`)
  assert.ok(caption.includes('Іван Іванов'), `expected the cover author in:\n${caption}`)
})

// Regression guard: the row under the title holds only the source and the
// date. These labels are written out instead of taken from SOCIAL_LINKS so the
// check stays meaningful if the shared constant changes.
const SOCIAL_ARIA_LABELS = ['Telegram', 'Threads', 'Facebook', 'Instagram']

function assertNoSocialLinks(html: string): void {
  for (const label of SOCIAL_ARIA_LABELS) {
    assert.ok(
      !html.includes(`aria-label="${label}"`),
      `expected no ${label} link under the article title in:\n${html}`,
    )
  }
}

test('ArticleContent keeps the source and the date under the title with no socials', async () => {
  const html = await contentHtml(
    makeArticle({ source: 'NASA Science', sourceUrl: 'https://science.nasa.gov/' }),
  )

  const source = html.indexOf('NASA Science')
  const date = html.indexOf('25.10.2026, 14:35')
  assert.ok(source >= 0 && date > source, `expected the source before the date in:\n${html}`)
  assert.ok(
    html.includes('href="https://science.nasa.gov/"'),
    `expected the source to stay a link in:\n${html}`,
  )
  assertNoSocialLinks(html)
})

test('ArticleContent keeps the date under the title with no socials when there is no source', async () => {
  const html = await contentHtml(makeArticle())

  assert.ok(
    html.includes('25.10.2026, 14:35'),
    `expected the publication date under the title in:\n${html}`,
  )
  assertNoSocialLinks(html)
})

test('ArticleContent shows the author before the source, either of them or neither', async () => {
  const labels: [Lang, string, string][] = [
    ['ua', 'Автор:', 'Джерело:'],
    ['ru', 'Автор:', 'Источник:'],
    ['en', 'Author:', 'Source:'],
  ]
  const cases = [
    { author: 'Олена Петренко', source: 'NASA Science' },
    { author: 'Олена Петренко', source: undefined },
    { author: undefined, source: 'NASA Science' },
    { author: undefined, source: undefined },
  ]

  for (const [lang, authorLabel, sourceLabel] of labels) {
    for (const { author, source } of cases) {
      const html = await contentHtml(makeArticle({ author, source }), lang)
      // The visible text of the row under the title, up to the date.
      const row = html
        .slice(html.indexOf('</h1>'), html.indexOf('25.10.2026, 14:35'))
        .replace(/<[^>]+>/g, ' ')
        .replace(/\s+/g, ' ')

      assert.equal(row.includes(`${authorLabel} Олена Петренко`), Boolean(author), `${lang}: ${row}`)
      assert.equal(row.includes(authorLabel), Boolean(author), `${lang}: ${row}`)
      assert.equal(row.includes(`${sourceLabel} NASA Science`), Boolean(source), `${lang}: ${row}`)
      if (author && source) {
        assert.ok(row.indexOf(authorLabel) < row.indexOf(sourceLabel), `${lang}: author first: ${row}`)
      }
    }
  }
})

test('ArticleContent puts the photo credit on its own line below the caption', async () => {
  const html = await contentHtml(
    makeArticle({ coverCaption: 'Міст уночі', coverAuthor: 'Іван Іванов' }),
  )
  // The raw <figcaption> markup: figureCaption() strips the tags this test is about.
  const caption = decodeHtml(figureWithImage(html, COVER_URL)?.match(/<figcaption\b[^>]*>([\s\S]*?)<\/figcaption>/)?.[1] ?? '')
  const credit = caption.match(/<(\w+)\b([^>]*)>\s*Фото: Іван Іванов\s*<\/\1>/)

  assert.ok(credit, `expected «Фото: Іван Іванов» in its own element in:\n${caption}`)
  assert.match(credit[2], /\bblock\b/, `expected the credit element to be a block in:\n${caption}`)
  assert.ok(caption.indexOf('Міст уночі') < caption.indexOf('Фото:'), `expected the credit after the caption in:\n${caption}`)
  assert.ok(!caption.includes(' · '), `expected no inline separator in:\n${caption}`)
})

test('ArticleContent shows only the credit line for a photo without a caption', async () => {
  const html = await contentHtml(makeArticle({ coverCaption: '', coverAuthor: 'Іван Іванов' }))
  const caption = figureCaption(figureWithImage(html, COVER_URL))

  assert.match(caption, /Фото: Іван Іванов/)
  assert.ok(!caption.includes(' · '), `expected no separator in:\n${caption}`)
})

test('ArticleContent shows captions for inline images and nothing when both fields are empty', async () => {
  const html = await contentHtml(
    makeArticle({
      text: '<p>P1</p><p>P2</p><p>P3</p>',
      images: [
        { url: IMAGE_A, caption: 'Перше фото', author: 'Автор А' },
        { url: IMAGE_B, caption: '', author: '' },
      ],
    }),
  )

  const captioned = figureCaption(figureWithImage(html, IMAGE_A))
  assert.ok(captioned.includes('Перше фото'), `expected the inline caption in:\n${captioned}`)
  assert.ok(captioned.includes('Фото: Автор А'), `expected the inline credit in:\n${captioned}`)

  const empty = figureCaption(figureWithImage(html, IMAGE_B))
  assert.equal(empty, '', `expected no caption for an image without caption or author in:\n${html}`)
})

test('ArticleContent shows no photo credit for a cover without caption or author', async () => {
  const html = await contentHtml(makeArticle())

  assert.ok(!html.includes('Фото:'), `expected no photo credit label in:\n${html}`)
})

test('ArticleContent leaves a gap between the cover photo credit and the title', async () => {
  const captioned = await contentHtml(
    makeArticle({ coverCaption: 'Метеори над обсерваторією', coverAuthor: 'International Gemini Observatory' }),
  )
  const h1 = captioned.match(/<h1\b([^>]*)>/)?.[1] ?? ''
  const h1Class = attribute(h1, 'class') ?? ''

  assert.match(h1Class, /\bmt-4\b/, `expected the title to keep a clear gap below the caption in:\n${h1}`)
  assert.match(h1Class, /\bmd:mt-6\b/, `expected desktop breathing room below the caption in:\n${h1}`)
  assert.doesNotMatch(h1Class, /\bmt-1\b/, `expected the title not to almost touch the caption in:\n${h1}`)

  const bare = await contentHtml(makeArticle())
  const bareH1 = bare.match(/<h1\b([^>]*)>/)?.[1] ?? ''
  assert.match(attribute(bareH1, 'class') ?? '', /\bmt-6\b/, 'expected air under a bare cover too')
})

test('ArticleContent fits source and date on one line in the mobile article column', async () => {
  const html = await contentHtml(
    makeArticle({ source: 'NASA Science', sourceUrl: 'https://science.nasa.gov/' }),
  )
  const content = html.match(/<article\b[\s\S]*?<\/article>/)?.[0] ?? ''
  const wrapper = content.match(/<article\b[^>]*>\s*<div\b([^>]*)>/)?.[1] ?? ''
  const wrapperClass = attribute(wrapper, 'class') ?? ''
  assert.match(wrapperClass, /\bpx-4\b/, `expected the mobile article to use compact gutters:\n${wrapper}`)
  assert.match(wrapperClass, /\bsm:px-6\b/, `expected wider gutters from sm up:\n${wrapper}`)

  const meta = content.slice(content.indexOf('</h1>')).match(/<div\b([^>]*)>/)?.[1] ?? ''
  const metaClass = attribute(meta, 'class') ?? ''
  assert.match(metaClass, /(?:^|\s)text-\[11px\](?:\s|$)/, `expected compact mobile meta text:\n${meta}`)
  assert.match(metaClass, /(?:^|\s)sm:text-\[13px\](?:\s|$)/, `expected the meta text size to return from sm up:\n${meta}`)
  assert.match(metaClass, /\bgap-x-3\b/, `expected mobile source/date spacing to fit one line:\n${meta}`)
  assert.match(metaClass, /\bsm:gap-x-6\b/, `expected the wider source/date gap from sm up:\n${meta}`)
})

test('the article page uses a custom tab_title without the site suffix', async () => {
  mockArticleDetail(detailBody({ tab_title: '  Вкладка статті  ' }))
  await mountArticlePage()

  assert.equal(document.title, 'Вкладка статті')
})

test('the article page falls back to the headline and site name when tab_title is blank', async () => {
  mockArticleDetail(detailBody({ tab_title: '   ' }))
  await mountArticlePage()

  assert.equal(document.title, 'Повний заголовок статті — МАНДАТ')
})

test('the article page uses the SEO description for the meta tag', async () => {
  mockArticleDetail(detailBody({ meta_description: 'Опис для пошукових систем' }))
  await mountArticlePage()

  assert.equal(document.title, 'Повний заголовок статті — МАНДАТ')
  assert.equal(
    document.head.querySelector('meta[name="description"]')?.getAttribute('content'),
    'Опис для пошукових систем',
  )
})

test('the article page falls back to the excerpt when the SEO description is empty', async () => {
  mockArticleDetail(detailBody({ meta_description: '' }))
  await mountArticlePage()

  assert.equal(document.title, 'Повний заголовок статті — МАНДАТ')
  assert.equal(
    document.head.querySelector('meta[name="description"]')?.getAttribute('content'),
    'Стислий опис статті',
  )
})

// --- Old links: an article opened by a replaced slug moves to its current URL ---

function LocationProbe() {
  const location = useLocation()

  return <output data-testid="location">{location.pathname}</output>
}

async function mountArticleAt(path: string, routes: string[], lang: Lang = 'ua'): Promise<void> {
  assert.ok(ArticlePage, 'src/pages/Article must default-export the page')
  const Page = ArticlePage
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
  await act(async () => {
    root!.render(
      <LanguageContext.Provider value={lang}>
        <MemoryRouter initialEntries={[path]}>
          <Routes>
            {routes.map((route) => (
              <Route key={route} path={route} element={<><Page /><LocationProbe /></>} />
            ))}
          </Routes>
        </MemoryRouter>
      </LanguageContext.Provider>,
    )
    await new Promise<void>((resolve) => setImmediate(resolve))
  })
  for (let turn = 0; turn < 20; turn += 1) {
    await act(async () => {
      await new Promise<void>((resolve) => setImmediate(resolve))
    })
  }
}

function shownPath(): string {
  return document.querySelector('[data-testid="location"]')?.textContent ?? ''
}

test('the article page replaces an old slug in the URL with the current one', async () => {
  const requested: string[] = []
  globalThis.fetch = async (input) => {
    const url = String(input)
    requested.push(url)
    if (url.includes('/view')) return new Response(JSON.stringify({ views: 1 }), { status: 200 })
    return new Response(JSON.stringify(detailBody({ slug: 'novyi-slug' })), { status: 200 })
  }

  await mountArticleAt('/news/staryi-slug', ['/news/:slug'])

  assert.equal(shownPath(), '/news/novyi-slug')
  assert.ok(requested.some((url) => url.includes('/news/staryi-slug')), 'the old link is asked first')
  assert.ok(document.body.textContent?.includes('Текст статті'), 'the article stays on screen')
})

test('the article page keeps the language prefix when it replaces an old slug', async () => {
  globalThis.fetch = async (input) => {
    if (String(input).includes('/view')) return new Response(JSON.stringify({ views: 1 }), { status: 200 })
    return new Response(JSON.stringify(detailBody({ slug: 'novyi-slug' })), { status: 200 })
  }

  await mountArticleAt('/ru/news/staryi-slug', ['/ru/news/:slug'], 'ru')

  assert.equal(shownPath(), '/ru/news/novyi-slug')
})

test('the article page keeps a URL that already holds the current slug', async () => {
  mockArticleDetail(detailBody({ slug: 'test-slug' }))

  await mountArticleAt('/news/test-slug', ['/news/:slug'])

  assert.equal(shownPath(), '/news/test-slug')
})
