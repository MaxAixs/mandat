import { after, before, describe, test } from 'node:test'
import assert from 'node:assert/strict'

import { setupDom, teardownDom } from './testdata/editor-dom'

interface RichText {
  htmlToText: (html: string) => string
  hasVisibleText: (html: string) => boolean
  normalizeLinkUrl: (raw: string) => string | null
  sanitizeEditorHtml: (html: string) => string
}

// src/lib/rich-text.ts does not exist yet; the variable path keeps RED a runtime failure.
async function load(): Promise<RichText> {
  const modulePath: string = '../src/lib/rich-text'
  return (await import(modulePath)) as RichText
}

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
  ]

  for (const { name, input, expected } of cases) {
    test(name, async () => {
      const { sanitizeEditorHtml } = await load()

      assert.equal(sanitizeEditorHtml(input), expected)
    })
  }
})
