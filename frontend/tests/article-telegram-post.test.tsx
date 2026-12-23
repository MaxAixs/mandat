import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'

import { act } from 'react'
import type { ComponentType, ReactNode } from 'react'
import { MemoryRouter } from 'react-router'

import { TELEGRAM_CHANNEL } from '../src/constants'
import { DICTIONARIES } from '../src/i18n/dictionaries'
import { LanguageContext } from '../src/i18n/language-context'
import type { Lang } from '../src/i18n/langs'
import type { ArticleDetail } from '../src/types'
import { byId, click, render, setupDom, teardownDom, unmount } from './testdata/editor-dom'

const POST = 'mandat_ua/1969'
const POST_URL = `https://t.me/${POST}`
const EMBED_URL = `${POST_URL}?embed=1&userpic=true`
const STRING_KEYS = ['telegramPost', 'telegramOpen', 'telegramSubscribe', 'telegramChannel'] as const

type Strings = Partial<Record<(typeof STRING_KEYS)[number], string>>

const strings = (lang: Lang) => DICTIONARIES[lang].article as unknown as Strings

// The component does not exist yet; the variable path keeps RED a runtime failure.
async function loadPost(): Promise<ComponentType<{ post: string }>> {
  const modulePath: string = '../src/components/ArticleTelegramPost'
  return ((await import(modulePath)) as { default: ComponentType<{ post: string }> }).default
}

before(setupDom)
afterEach(async () => {
  await unmount()
  delete document.documentElement.dataset.theme
})
after(teardownDom)

const inLang = (lang: Lang, node: ReactNode) => <LanguageContext.Provider value={lang}>{node}</LanguageContext.Provider>

function frame(): HTMLIFrameElement {
  const found = document.querySelector('iframe')
  assert.ok(found, `expected an iframe in:\n${document.body.innerHTML}`)
  return found
}

const linkTo = (href: string) => document.querySelector<HTMLAnchorElement>(`a[href="${href}"]`)
const height = (iframe: HTMLIFrameElement) => iframe.style.height || iframe.getAttribute('height') || ''

async function mountPost(post = POST, lang: Lang = 'ua'): Promise<HTMLIFrameElement> {
  const Post = await loadPost()
  render(inLang(lang, <Post post={post} />))
  return frame()
}

function send(data: string, from: { origin?: string; source?: unknown } = {}): void {
  const event = new window.MessageEvent('message', { data, origin: from.origin ?? 'https://t.me' })
  // jsdom does not take every window as the source in the constructor.
  Object.defineProperty(event, 'source', { value: 'source' in from ? from.source : frame().contentWindow })
  act(() => {
    window.dispatchEvent(event)
  })
}

const resize = (value: unknown) => JSON.stringify({ event: 'resize', height: value })

for (const [theme, src] of [
  ['dark', `${EMBED_URL}&dark=1`],
  ['light', EMBED_URL],
] as const) {
  test(`ArticleTelegramPost embeds the post for the ${theme} theme`, async () => {
    document.documentElement.dataset.theme = theme
    const iframe = await mountPost()

    assert.equal(iframe.getAttribute('src'), src)
    assert.equal(iframe.getAttribute('title'), 'Допис у Telegram')
  })
}

test('ArticleTelegramPost follows a theme switch', async () => {
  const Post = await loadPost()
  const ThemeToggle = (await import('../src/components/ThemeToggle')).default
  render(
    <>
      <div id="toggle">
        <ThemeToggle />
      </div>
      <Post post={POST} />
    </>,
  )
  assert.equal(frame().getAttribute('src'), `${EMBED_URL}&dark=1`)
  assert.equal(frame().getAttribute('tabindex'), '-1', 'an invisible frame must not take the focus')
  send(resize(640))
  assert.equal(height(frame()), '640px')
  assert.equal(frame().getAttribute('tabindex'), null)

  click(byId('toggle').querySelector('button')!)

  assert.equal(frame().getAttribute('src'), EMBED_URL)
  assert.equal(height(frame()), '', 'the new frame has not reported its height yet')
  assert.ok(linkTo(POST_URL), 'the link stands in until the new frame loads')
})

test('ArticleTelegramPost leads to our channel below a post of any channel', async () => {
  await mountPost('durov/5')
  assert.match(frame().getAttribute('src') ?? '', /^https:\/\/t\.me\/durov\/5\?/)
  const link = linkTo(TELEGRAM_CHANNEL.url)
  assert.ok(link, `expected the channel link in:\n${document.body.innerHTML}`)

  assert.equal(link.textContent, 'канал «Мандат» у Telegram')
  assert.equal(link.getAttribute('target'), '_blank')
  assert.match(link.getAttribute('rel') ?? '', /\bnoopener\b/)
  assert.match(link.parentElement?.textContent ?? '', /Підписуйтеся на\s+канал «Мандат» у Telegram/)
  assert.ok(frame().compareDocumentPosition(link) & window.Node.DOCUMENT_POSITION_FOLLOWING, 'the line is below the post')
})

test('ArticleTelegramPost shows a link to the post until its height arrives', async () => {
  const iframe = await mountPost()
  const placeholder = linkTo(POST_URL)
  assert.ok(placeholder, `expected the placeholder link in:\n${document.body.innerHTML}`)
  assert.equal(placeholder.textContent?.trim(), 'Відкрити допис у Telegram')

  send(resize(512))
  assert.equal(height(iframe).replace('px', ''), '512')
  assert.equal(linkTo(POST_URL), null)

  send(resize(640))
  assert.equal(height(iframe).replace('px', ''), '640')
})

const ignored: Array<{ name: string; data: string; origin?: string; source?: () => unknown }> = [
  { name: 'from a wrong origin', data: resize(512), origin: 'https://evil.example' },
  { name: 'from a look-alike origin', data: resize(512), origin: 'https://t.me.evil.example' },
  { name: 'from our own window', data: resize(512), source: () => window },
  { name: 'from another frame', data: resize(512), source: () => document.body.appendChild(document.createElement('iframe')).contentWindow },
  { name: 'with malformed JSON', data: '{"event":"resize",' },
  { name: 'with a null body', data: 'null' },
  { name: 'of another event', data: JSON.stringify({ event: 'visible', height: 512 }) },
  { name: 'with a height that is no number', data: resize('512') },
  { name: 'with a zero height', data: resize(0) },
  { name: 'with a negative height', data: resize(-20) },
]

for (const { name, data, origin, source } of ignored) {
  test(`ArticleTelegramPost ignores a message ${name}`, async () => {
    const iframe = await mountPost()
    const before = height(iframe)

    send(data, { origin, ...(source && { source: source() }) })

    assert.equal(height(iframe), before)
    assert.ok(linkTo(POST_URL), 'the placeholder link stays')
  })
}

for (const lang of ['ru', 'en'] as const) {
  test(`ArticleTelegramPost speaks ${lang}`, async () => {
    for (const key of STRING_KEYS) {
      assert.ok(strings(lang)[key], `expected article.${key} in ${lang}`)
    }
    assert.notEqual(strings(lang).telegramOpen, strings('ua').telegramOpen)

    const iframe = await mountPost(POST, lang)

    assert.equal(iframe.getAttribute('title'), strings(lang).telegramPost)
    assert.equal(linkTo(POST_URL)?.textContent?.trim(), strings(lang).telegramOpen)
    assert.equal(linkTo(TELEGRAM_CHANNEL.url)?.textContent, strings(lang).telegramChannel)
    assert.ok(document.body.textContent?.includes(strings(lang).telegramSubscribe!))
  })
}

test('ArticleContent shows the post at its place in the text', async () => {
  const { ArticleContent } = await import('../src/pages/Article')
  const article: ArticleDetail = {
    id: 'test-slug',
    category: 'Міжнародні новини',
    title: 'Заголовок',
    excerpt: 'Опис',
    views: '1',
    publishedAt: '25.10.2026, 14:35',
    comments: '0',
    text: `<p>Перший абзац.</p><figure data-telegram="${POST}"></figure><p>Другий абзац.</p>`,
  }
  render(
    <MemoryRouter>
      <ArticleContent article={article} />
    </MemoryRouter>,
  )

  const [first, second] = Array.from(document.querySelectorAll('.article-body'))
  assert.ok(second, `expected two text segments in:\n${document.body.innerHTML}`)
  const iframe = frame()
  assert.ok(first.compareDocumentPosition(iframe) & window.Node.DOCUMENT_POSITION_FOLLOWING)
  assert.ok(iframe.compareDocumentPosition(second) & window.Node.DOCUMENT_POSITION_FOLLOWING)
})
