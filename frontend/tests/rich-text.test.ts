import { after, before, describe, test } from 'node:test'
import assert from 'node:assert/strict'

import { setupDom, teardownDom } from './testdata/editor-dom'

interface RichText {
  htmlToText: (html: string) => string
  hasVisibleText: (html: string) => boolean
  normalizeLinkUrl: (raw: string) => string | null
  sanitizeEditorHtml: (html: string) => string
  renumberPhotos: (html: string, next: (photo: number) => number | null) => string
  telegramMarker: (post: string) => string
  parseTelegramPost: (raw: string) => string | null
}

// src/lib/rich-text.ts does not exist yet; the variable path keeps RED a runtime failure.
async function load(): Promise<RichText> {
  const modulePath: string = '../src/lib/rich-text'
  return (await import(modulePath)) as RichText
}

const marker = (photo: number | string) => `<figure data-photo="${photo}"></figure>`

test('hasVisibleText is false for photo markers alone', async () => {
  const { hasVisibleText } = await load()

  assert.equal(hasVisibleText(marker(1)), false)
  assert.equal(hasVisibleText(`${marker(1)}<p><br></p>${marker(2)}`), false)
})

test('renumberPhotos rewrites the number of a marker and keeps the text around it', async () => {
  const { renumberPhotos } = await load()

  assert.equal(
    renumberPhotos(`<p>a</p>${marker(2)}<p>b</p>`, (photo) => photo + 3),
    `<p>a</p>${marker(5)}<p>b</p>`,
  )
})

test('renumberPhotos swaps two markers without mixing them up', async () => {
  const { renumberPhotos } = await load()
  const swap = (photo: number) => (photo === 1 ? 2 : photo === 2 ? 1 : photo)

  assert.equal(
    renumberPhotos(`${marker(1)}<p>a</p>${marker(2)}<p>b</p>${marker(3)}`, swap),
    `${marker(2)}<p>a</p>${marker(1)}<p>b</p>${marker(3)}`,
  )
})

test('renumberPhotos drops a marker mapped to null', async () => {
  const { renumberPhotos } = await load()
  const removeFirst = (photo: number) => (photo === 1 ? null : photo - 1)

  assert.equal(
    renumberPhotos(`<p>a</p>${marker(1)}<p>b</p>${marker(2)}${marker(3)}`, removeFirst),
    `<p>a</p><p>b</p>${marker(1)}${marker(2)}`,
  )
})

test('renumberPhotos returns text without markers unchanged', async () => {
  const { renumberPhotos } = await load()
  const html = '<h2>T</h2><p>a<br>b <a href="/x">data-photo="1"</a> &amp;</p>'

  assert.equal(renumberPhotos(html, () => null), html)
  assert.equal(renumberPhotos('', () => null), '')
})

// The first three helpers must work without a DOM: these tests run before jsdom exists.
test('htmlToText strips tags and keeps words of different blocks apart', async () => {
  const { htmlToText } = await load()

  assert.match(htmlToText('<p>Один</p><p>Два</p>'), /^Один\s+Два$/)
  assert.match(htmlToText('<h2>Тема</h2><h3>Підтема</h3><p>Далі</p>'), /^Тема\s+Підтема\s+Далі$/)
  assert.match(htmlToText('<p>Один<br>Два</p>'), /^Один\s+Два$/)
  assert.equal(htmlToText('<p>сло<strong>во</strong> <a href="/x">тут</a></p>'), 'слово тут')
  assert.equal(htmlToText('  <p> край </p>  '), 'край')
  assert.equal(htmlToText(''), '')
})

test('htmlToText decodes entities once', async () => {
  const { htmlToText } = await load()

  assert.equal(htmlToText('<p>&amp; &lt;b&gt; &quot;x&quot; &#8212; &#x2014;</p>'), '& <b> "x" — —')
  assert.match(htmlToText('<p>a&nbsp;b</p>'), /^a\sb$/)
  assert.equal(htmlToText('<p>&amp;lt;</p>'), '&lt;')
})

test('hasVisibleText ignores markup, spaces and non-breaking spaces', async () => {
  const { hasVisibleText } = await load()

  for (const empty of ['', '   ', '<p></p>', '<p><br></p>', '<p>&nbsp;</p>', '<p> &#160; </p><h2></h2>', '<p><strong> </strong></p>']) {
    assert.equal(hasVisibleText(empty), false, `expected no visible text in ${JSON.stringify(empty)}`)
  }
  for (const visible of ['a', '<p>Текст</p>', '<p>&lt;</p>', '<p><q>«»</q></p>']) {
    assert.equal(hasVisibleText(visible), true, `expected visible text in ${JSON.stringify(visible)}`)
  }
})

test('normalizeLinkUrl accepts web, mail and root-relative links', async () => {
  const { normalizeLinkUrl } = await load()

  const cases: Array<[string, string]> = [
    ['https://example.com/a?b=1#c', 'https://example.com/a?b=1#c'],
    ['http://example.com', 'http://example.com'],
    ['  https://example.com  ', 'https://example.com'],
    ['mailto:news@example.com', 'mailto:news@example.com'],
    ['/news/biudzhet', '/news/biudzhet'],
    ['example.com', 'https://example.com'],
    ['example.com/path?q=1', 'https://example.com/path?q=1'],
  ]
  for (const [raw, expected] of cases) {
    assert.equal(normalizeLinkUrl(raw), expected, `for ${JSON.stringify(raw)}`)
  }
})

test('normalizeLinkUrl rejects unsafe and malformed links', async () => {
  const { normalizeLinkUrl } = await load()

  const cases = [
    '', '   ', 'javascript:alert(1)', 'JavaScript:alert(1)', 'java\tscript:alert(1)', 'data:text/html,x',
    'ftp://example.com', 'tel:+380441234567', '//evil.example', '/\\evil.example', '\\\\evil.example',
    'https:\\\\evil.example', 'https://exa mple.com', 'https://example.com/a\nb', 'https://example.com/a\u0000b',
    'mailto:',
  ]
  for (const raw of cases) {
    assert.equal(normalizeLinkUrl(raw), null, `expected ${JSON.stringify(raw)} to be rejected`)
  }
})

describe('sanitizeEditorHtml', () => {
  before(setupDom)
  after(teardownDom)

  const external = 'target="_blank" rel="noopener noreferrer"'
  const cases: Array<{ name: string; input: string; expected: string }> = [
    { name: 'empty input', input: '', expected: '' },
    {
      name: 'keeps the allowed blocks and inline tags',
      input: '<h2>A</h2><h3>B</h3><p><strong>c</strong> <em>d</em> <q>«e»</q><br>f</p>',
      expected: '<h2>A</h2><h3>B</h3><p><strong>c</strong> <em>d</em> <q>«e»</q><br>f</p>',
    },
    {
      name: 'drops style, class and event attributes',
      input: '<p class="a" style="color:red" onclick="x()"><strong id="s">T</strong></p>',
      expected: '<p><strong>T</strong></p>',
    },
    { name: 'renames b and i', input: '<p><b>a</b> <i>b</i></p>', expected: '<p><strong>a</strong> <em>b</em></p>' },
    { name: 'turns div blocks into paragraphs', input: '<div>a</div><div>b</div>', expected: '<p>a</p><p>b</p>' },
    { name: 'unwraps spans and unknown tags', input: '<p><span style="x">a</span> <font>b</font></p>', expected: '<p>a b</p>' },
    {
      name: 'drops script and style with their contents',
      input: '<script>alert(1)</script><style>p{}</style><p>ok<script>x</script></p>',
      expected: '<p>ok</p>',
    },
    { name: 'wraps bare text', input: 'bare', expected: '<p>bare</p>' },
    { name: 'wraps a bare inline run', input: '<strong>a</strong> b<br>c', expected: '<p><strong>a</strong> b<br>c</p>' },
    { name: 'wraps text next to a block', input: 'a<p>b</p>', expected: '<p>a</p><p>b</p>' },
    { name: 'drops empty blocks', input: '<p></p><p><br></p><p>&nbsp;</p><h2> </h2><p>x</p>', expected: '<p>x</p>' },
    { name: 'keeps text escaped', input: '<p>a &lt;b&gt; &amp;</p>', expected: '<p>a &lt;b&gt; &amp;</p>' },
    {
      name: 'marks http links as external',
      input: '<p><a href="https://example.com/x" onclick="y" class="z">l</a> <a href="http://example.com">m</a></p>',
      expected: `<p><a href="https://example.com/x" ${external}>l</a> <a href="http://example.com" ${external}>m</a></p>`,
    },
    {
      name: 'keeps relative and mail links plain',
      input: '<p><a href="/news/a" target="_blank">r</a> <a href="mailto:a@example.com">m</a></p>',
      expected: '<p><a href="/news/a">r</a> <a href="mailto:a@example.com">m</a></p>',
    },
    {
      name: 'unwraps bad links',
      input: '<p><a href="javascript:alert(1)">a</a> <a href="//evil.example">b</a> <a href="data:x">c</a> <a>d</a></p>',
      expected: '<p>a b c d</p>',
    },
    {
      name: 'keeps a photo marker without the attributes of the editor',
      input: '<figure data-photo="2" contenteditable="false" draggable="true"></figure>',
      expected: marker(2),
    },
    {
      name: 'keeps a marker as a block of its own and drops what the editor shows in it',
      input: '<p>a</p><figure data-photo="2" contenteditable="false"><img src="/a.jpg" alt=""><span>Фото 2</span></figure><p>b</p>',
      expected: `<p>a</p>${marker(2)}<p>b</p>`,
    },
    {
      name: 'splits a paragraph around a nested marker',
      input: '<p>a<figure data-photo="2"></figure>b</p>',
      expected: `<p>a</p>${marker(2)}<p>b</p>`,
    },
    {
      name: 'keeps the markers 1 and 99 and drops numbers outside them',
      input: `${marker(0)}${marker(1)}<p>a</p>${marker(100)}${marker('x')}${marker(99)}`,
      expected: `${marker(1)}<p>a</p>${marker(99)}`,
    },
    {
      name: 'keeps the text of a figure that is no marker',
      input: `<figure data-photo="x">a</figure><figure>b</figure>${marker(3)}`,
      expected: `<p>a</p><p>b</p>${marker(3)}`,
    },
    {
      name: 'keeps only the first marker of a photo',
      input: `${marker(2)}<p>a</p>${marker(2)}<p>b</p>${marker(1)}${marker(2)}`,
      expected: `${marker(2)}<p>a</p><p>b</p>${marker(1)}`,
    },
  ]

  for (const { name, input, expected } of cases) {
    test(name, async () => {
      const { sanitizeEditorHtml } = await load()

      assert.equal(sanitizeEditorHtml(input), expected)
    })
  }
})

const telegram = (post: string) => `<figure data-telegram="${post}"></figure>`
const POST = 'mandat_ua/1969'

test('telegramMarker is the figure block of a post', async () => {
  const { telegramMarker } = await load()

  assert.equal(telegramMarker(POST), telegram(POST))
})

describe('parseTelegramPost', () => {
  const longest = `a${'b'.repeat(31)}`
  const accepted: Array<[string, string]> = [
    ['https://t.me/mandat_ua/1969', POST],
    ['http://t.me/mandat_ua/1969', POST],
    ['t.me/mandat_ua/1969', POST],
    ['www.t.me/mandat_ua/1969', POST],
    ['https://www.telegram.me/mandat_ua/1969', POST],
    ['telegram.me/mandat_ua/1969', POST],
    ['https://t.me/s/mandat_ua/1969', POST],
    ['https://t.me/mandat_ua/1969/', POST],
    ['https://t.me/mandat_ua/1969?single', POST],
    ['https://t.me/mandat_ua/1969#top', POST],
    ['  https://t.me/mandat_ua/1969\n', POST],
    ['t.me/Abcd/1', 'abcd/1'],
    [`t.me/${longest}/9999999999`, `${longest}/9999999999`],
  ]
  const refused = [
    '',
    'mandat_ua/1969',
    'https://t.me/mandat_ua',
    'https://t.me/s/mandat_ua',
    'https://t.me/c/1234567890/12',
    'https://t.me/mandat_ua/12/34',
    'https://t.me/+AbCdEfGh12',
    'https://t.me/joinchat/AbCdEfGh12',
    'https://example.com/mandat_ua/1969',
    'https://t.me.evil.example/mandat_ua/1969',
    'https://evil.example/t.me/mandat_ua/1969',
    'ftp://t.me/mandat_ua/1969',
    't.me/abc/1',
    `t.me/a${'b'.repeat(32)}/1`,
    't.me/1mandat/1',
    't.me/man-dat/1',
    't.me/mandat_ua/0',
    't.me/mandat_ua/0012',
    't.me/mandat_ua/12345678901',
    't.me/mandat_ua/12a',
  ]

  for (const [input, expected] of [...accepted, ...refused.map((link) => [link, null] as const)]) {
    test(`${expected ? 'accepts' : 'refuses'} ${JSON.stringify(input)}`, async () => {
      const { parseTelegramPost } = await load()

      assert.equal(parseTelegramPost(input), expected)
    })
  }
})

describe('sanitizeEditorHtml with Telegram markers', () => {
  const invalid = ['', 'mandat_ua', 'abc/1', 'mandat_ua/0', 'c/123/4', 'https://t.me/mandat_ua/1', 'mandat_ua/1?x']
  const cases = [
    {
      name: 'keeps a marker as a block and drops the attributes and label of the editor',
      input: `<p>a</p><figure data-telegram="${POST}" contenteditable="false" draggable="true"><figcaption>Telegram · t.me/${POST}</figcaption></figure><p>b</p>`,
      expected: `<p>a</p>${telegram(POST)}<p>b</p>`,
    },
    {
      name: 'splits a paragraph around a nested marker',
      input: `<p>a${telegram(POST)}b</p>`,
      expected: `<p>a</p>${telegram(POST)}<p>b</p>`,
    },
    {
      name: 'drops figures with any other value',
      input: `<p>a</p>${invalid.map(telegram).join('')}`,
      expected: '<p>a</p>',
    },
    {
      name: 'keeps only the first marker of a post',
      input: `${telegram(POST)}<p>a</p>${telegram(POST)}${telegram('durov/5')}`,
      expected: `${telegram(POST)}<p>a</p>${telegram('durov/5')}`,
    },
    {
      name: 'keeps Telegram and photo markers together',
      input: `${marker(1)}${telegram(POST)}<p>a</p>${telegram('mandat_ua/1')}${marker(2)}${telegram(POST)}${marker(1)}`,
      expected: `${marker(1)}${telegram(POST)}<p>a</p>${telegram('mandat_ua/1')}${marker(2)}`,
    },
  ]

  for (const { name, input, expected } of cases) {
    test(name, async () => {
      const { sanitizeEditorHtml } = await load()

      assert.equal(sanitizeEditorHtml(input), expected)
    })
  }
})

test('renumberPhotos leaves Telegram markers alone', async () => {
  const { renumberPhotos } = await load()

  assert.equal(
    renumberPhotos(`${telegram(POST)}${marker(1)}<p>a</p>${telegram('mandat_ua/1')}`, () => null),
    `${telegram(POST)}<p>a</p>${telegram('mandat_ua/1')}`,
  )
})
