import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { File } from 'node:buffer'

import { act, useState } from 'react'
import type { ComponentType } from 'react'

import { LANG_LABELS } from '../src/i18n/langs'
import type { AdminNews, NewsFormValues } from '../src/types'
import {
  buttonByText,
  byId,
  caretAfter,
  caretAtEnd,
  caretBefore,
  caretIn,
  changeInput,
  click,
  pressKey,
  render,
  selectText,
  setEditorHtml,
  settle,
  setupDom,
  submitForm,
  teardownDom,
  type,
  unmount,
} from './testdata/editor-dom'

interface EditorProps {
  id: string
  labelledBy: string
  value: string
  onChange: (html: string) => void
  placeholder?: string
  invalid?: boolean
  photos?: { preview: string; caption: string }[]
}

interface DialogProps {
  article?: AdminNews
  onClose: () => void
  onSave: (values: NewsFormValues) => void
}

interface PanelProps {
  article: AdminNews
  lang: 'ru' | 'en'
  onArticleChange: (article: AdminNews) => void
}

// RichTextEditor does not exist yet; the variable path keeps RED a runtime failure.
async function loadEditor(): Promise<ComponentType<EditorProps>> {
  const modulePath: string = '../src/components/admin/RichTextEditor'
  return ((await import(modulePath)) as { default: ComponentType<EditorProps> }).default
}

async function loadDialog(): Promise<ComponentType<DialogProps>> {
  return (await import('../src/components/admin/NewsEditorDialog')).default
}

async function loadPanel(): Promise<ComponentType<PanelProps>> {
  return (await import('../src/components/admin/NewsTranslationPanel')).default
}

const originalFetch = globalThis.fetch

before(async () => {
  await setupDom()
  globalThis.fetch = async () => new Response('{}', { status: 200 })
})
afterEach(async () => {
  await unmount()
  globalThis.fetch = async () => new Response('{}', { status: 200 })
})
after(async () => {
  globalThis.fetch = originalFetch
  await teardownDom()
})

const EXTERNAL = 'target="_blank" rel="noopener noreferrer"'
const LABELS = ['Жирний', 'Курсив', 'Посилання', 'Заголовок 2', 'Заголовок 3', 'Цитата', 'Тире']

interface Mounted {
  editor: HTMLElement
  changes: string[]
  last: () => string
}

// mountEditor renders the editor controlled, the way both forms use it.
async function mountEditor(initial = '', extra: Partial<EditorProps> = {}): Promise<Mounted> {
  const Editor = await loadEditor()
  const changes: string[] = []

  function Harness() {
    const [value, setValue] = useState(initial)
    return (
      <>
        <span id="body-label">ТЕКСТ</span>
        <Editor
          {...extra}
          id="body"
          labelledBy="body-label"
          value={value}
          onChange={(html) => {
            changes.push(html)
            setValue(html)
          }}
        />
      </>
    )
  }

  render(<Harness />)

  return { editor: byId('body'), changes, last: () => changes.at(-1) ?? assert.fail('onChange was never called') }
}

function tool(label: string): HTMLButtonElement {
  const button = document.querySelector<HTMLButtonElement>(`[role="toolbar"] button[aria-label="${label}"]`)
  assert.ok(button, `expected the «${label}» toolbar button in:\n${document.body.innerHTML}`)
  return button
}

const press = (label: string) => click(tool(label))
const pressed = (label: string) => tool(label).getAttribute('aria-pressed')

function urlInput(): HTMLInputElement | null {
  const direct = document.querySelector<HTMLInputElement>('input[aria-label="Адреса посилання"]')
  if (direct) return direct
  const label = Array.from(document.querySelectorAll('label')).find((l) => l.textContent?.trim() === 'Адреса посилання')
  return (label?.control as HTMLInputElement | null | undefined) ?? null
}

// openLink opens the link form and then drops the document selection, as a real
// browser does when focus moves into the URL input.
function openLink(): HTMLInputElement {
  press('Посилання')
  const input = urlInput()
  assert.ok(input, `expected the «Адреса посилання» input in:\n${document.body.innerHTML}`)
  act(() => {
    input.focus()
    window.getSelection()!.removeAllRanges()
    document.dispatchEvent(new window.Event('selectionchange'))
  })
  return urlInput()!
}

function applyLink(url: string): void {
  changeInput(openLink(), url)
  click(buttonByText('Застосувати'))
}

function paste(editor: HTMLElement, plain: string, html: string): Event {
  const event = new window.Event('paste', { bubbles: true, cancelable: true })
  const data: Record<string, string> = { 'text/plain': plain, 'text/html': html }
  Object.defineProperty(event, 'clipboardData', {
    value: { getData: (kind: string) => data[kind] ?? '', types: Object.keys(data) },
  })
  act(() => {
    editor.dispatchEvent(event)
  })
  return event
}

test('RichTextEditor renders an accessible textbox and toolbar', async () => {
  const { editor } = await mountEditor('<p>a</p>', { invalid: true })

  assert.equal(editor.getAttribute('contenteditable'), 'true')
  assert.equal(editor.getAttribute('role'), 'textbox')
  assert.equal(editor.getAttribute('aria-multiline'), 'true')
  assert.equal(editor.getAttribute('aria-labelledby'), 'body-label')
  assert.equal(editor.getAttribute('aria-invalid'), 'true')
  for (const label of LABELS) {
    const button = tool(label)
    assert.equal(button.type, 'button', `«${label}» must not submit the form`)
    assert.equal(button.hasAttribute('aria-pressed'), label !== 'Тире', `aria-pressed of «${label}»`)
  }
})

test('RichTextEditor writes outside values into the DOM and keeps its own DOM after onChange', async () => {
  const Editor = await loadEditor()
  render(<Editor id="body" labelledBy="l" value="<p>перший</p>" onChange={() => {}} />)
  assert.equal(byId('body').innerHTML, '<p>перший</p>')
  render(<Editor id="body" labelledBy="l" value="<h2>другий</h2>" onChange={() => {}} />)
  assert.equal(byId('body').innerHTML, '<h2>другий</h2>')
  await unmount()

  const { editor, last } = await mountEditor('<p>слово</p>')
  caretAtEnd(editor)
  const node = editor.querySelector('p')!.firstChild
  type(' ще')
  assert.equal(last(), '<p>слово ще</p>')
  assert.equal(editor.querySelector('p')!.firstChild, node, 'the DOM must not be rewritten after own input')
})

test('RichTextEditor emits sanitized HTML for typed markup', async () => {
  const { editor, last } = await mountEditor()
  setEditorHtml(editor, '<div style="x"><span><b>a</b></span></div><p><br></p>')

  assert.equal(last(), '<p><strong>a</strong></p>')
})

for (const [label, tag] of [['Жирний', 'strong'], ['Курсив', 'em']] as const) {
  test(`«${label}» toggles the selection and shows its state`, async () => {
    const { editor, last } = await mountEditor('<p>one two three</p>')
    selectText(editor, 'two')
    assert.equal(pressed(label), 'false')

    press(label)
    assert.equal(last(), `<p>one <${tag}>two</${tag}> three</p>`)
    selectText(editor, 'two')
    assert.equal(pressed(label), 'true')

    press(label)
    assert.equal(last(), '<p>one two three</p>')
    assert.equal(pressed(label), 'false')
  })

  test(`«${label}» at the caret formats the next typed text`, async () => {
    const { editor, last } = await mountEditor('<p>a </p>')
    caretAtEnd(editor)
    press(label)
    assert.equal(pressed(label), 'true')
    type('b')

    assert.equal(last(), `<p>a <${tag}>b</${tag}></p>`)
  })
}

for (const [label, tag] of [['Заголовок 2', 'h2'], ['Заголовок 3', 'h3']] as const) {
  test(`«${label}» turns the block into <${tag}> and back into a paragraph`, async () => {
    const { editor, last } = await mountEditor('<p>Розділ</p><p>Далі</p>')
    caretAfter(editor, 'Розд')

    press(label)
    assert.equal(last(), `<${tag}>Розділ</${tag}><p>Далі</p>`)
    caretAfter(editor, 'Розд')
    assert.equal(pressed(label), 'true')

    press(label)
    assert.equal(last(), '<p>Розділ</p><p>Далі</p>')
    assert.equal(pressed(label), 'false')
  })
}

test('one heading level replaces the other', async () => {
  const { editor, last } = await mountEditor('<h2>Розділ</h2>')
  caretAfter(editor, 'Розд')
  press('Заголовок 3')

  assert.equal(last(), '<h3>Розділ</h3>')
})

test('bold is disabled in a heading and italic inside a quote', async () => {
  const { editor } = await mountEditor('<h2>Тема</h2><h3>Мала</h3><p>до <q>«цитата»</q> після</p>')

  for (const word of ['Тема', 'Мала']) {
    selectText(editor, word)
    assert.equal(tool('Жирний').disabled, true, `bold in «${word}»`)
    assert.equal(tool('Курсив').disabled, false, `italic in «${word}»`)
  }
  selectText(editor, 'цитата')
  assert.equal(tool('Курсив').disabled, true)
  assert.equal(tool('Жирний').disabled, false)
  assert.equal(pressed('Цитата'), 'true')
  selectText(editor, 'після')
  assert.equal(tool('Курсив').disabled, false)
  assert.equal(pressed('Цитата'), 'false')
})

for (const [name, selected] of [
  ['plain text', 'мир'],
  ['straight quotes', '"мир"'],
  ['curly quotes', '“мир”'],
  ['guillemets', '«мир»'],
] as const) {
  test(`«Цитата» wraps ${name} as <q>«…»</q> once`, async () => {
    const { editor, last } = await mountEditor(`<p>за ${selected} тут</p>`)
    selectText(editor, selected)
    press('Цитата')

    assert.equal(last(), '<p>за <q>«мир»</q> тут</p>')
  })
}

test('«Цитата» without a selection puts the caret between the guillemets', async () => {
  const { editor, last } = await mountEditor('<p>ab</p>')
  caretAtEnd(editor)
  press('Цитата')
  assert.equal(last(), '<p>ab<q>«»</q></p>')

  type('x')
  assert.equal(last(), '<p>ab<q>«x»</q></p>')
})

test('«Цитата» inside a quote removes the quote and its guillemets', async () => {
  const { editor, last } = await mountEditor('<p>за <q>«мир»</q> тут</p>')
  caretAfter(editor, '«ми')
  press('Цитата')

  assert.equal(last(), '<p>за мир тут</p>')
})

test('«Цитата» keeps a word selected inside <strong> bold', async () => {
  const { editor, last } = await mountEditor('<p><strong>one two</strong></p>')
  selectText(editor, 'two')
  press('Цитата')

  assert.match(last(), /<q>«<strong>two<\/strong>»<\/q>/)
})

test('removing a quote keeps the bold text it holds', async () => {
  const { editor, last } = await mountEditor('<p>за <q>«<strong>мир</strong>»</q> тут</p>')
  caretAfter(editor, 'ми')
  press('Цитата')

  assert.equal(last(), '<p>за <strong>мир</strong> тут</p>')
})

test('«Тире» inserts an em dash at the caret and replaces a selection', async () => {
  const { editor, last } = await mountEditor('<p>a - b</p>')
  selectText(editor, '-')
  press('Тире')
  assert.equal(last(), '<p>a — b</p>')

  caretAtEnd(editor)
  press('Тире')
  assert.equal(last(), '<p>a — b—</p>')
})

for (const [name, insert, inserted] of [
  ['«Тире»', () => press('Тире'), '—'],
  ['a one-line paste', (editor: HTMLElement) => void paste(editor, 'далі', ''), 'далі'],
] as const) {
  for (const [place, tail] of [['at the end of the paragraph', ''], ['before more text', ' тут']] as const) {
    test(`${name} right after a closing » lands behind the quote ${place}`, async () => {
      const { editor, last } = await mountEditor(`<p>за <q>«мир»</q>${tail}</p>`)
      caretAfter(editor, '»')
      insert(editor)

      assert.equal(last(), `<p>за <q>«мир»</q>${inserted}${tail}</p>`)
    })
  }
}

for (const [name, caret] of [['first', '«ра'], ['middle', 'дв'], ['last', 'тр']] as const) {
  test(`«Цитата» in the ${name} paragraph of a spanning quote removes the whole quote`, async () => {
    const { editor, last } = await mountEditor('<p><q>«раз</q></p><p><q>два</q></p><p><q>три»</q></p>')
    caretAfter(editor, caret)
    press('Цитата')

    assert.equal(last(), '<p>раз</p><p>два</p><p>три</p>')
  })
}

for (const [name, caret, expected] of [
  ['first', '«a', '<p>a</p><p><q>«b»</q></p>'],
  ['second', '«b', '<p><q>«a»</q></p><p>b</p>'],
] as const) {
  test(`«Цитата» in the ${name} of two neighbouring quotes leaves the other alone`, async () => {
    const { editor, last } = await mountEditor('<p><q>«a»</q></p><p><q>«b»</q></p>')
    caretAfter(editor, caret)
    press('Цитата')

    assert.equal(last(), expected)
  })
}

test('«Цитата» keeps the inner quotes of a selection that starts and ends with them', async () => {
  const { editor, last } = await mountEditor('<p>"a" and "b"</p>')
  selectText(editor, '"a" and "b"')
  press('Цитата')

  assert.equal(last(), '<p><q>«"a" and "b"»</q></p>')
})

test('paste inserts only the plain text', async () => {
  const { editor, last } = await mountEditor('<p>a </p>')
  caretAtEnd(editor)
  const event = paste(editor, '<i>x</i> & y', '<h1 style="color:red">RICH</h1>')

  assert.equal(event.defaultPrevented, true, 'the native rich paste must be prevented')
  assert.equal(last(), '<p>a &lt;i&gt;x&lt;/i&gt; &amp; y</p>')
})

test('paste keeps the line breaks of multi-line text', async () => {
  const { editor, last } = await mountEditor()
  act(() => editor.focus())
  caretAtEnd(editor)
  paste(editor, 'Перший\nДругий\n\nТретій', '<p>RICH</p>')

  const gap = '(?:<br>|</p><p>)+'
  assert.match(last(), new RegExp(`^<p>Перший${gap}Другий${gap}Третій</p>$`))
})

test('the link form is not a nested form and has its two buttons', async () => {
  const { editor } = await mountEditor('<p>наш сайт</p>')
  selectText(editor, 'сайт')
  const input = openLink()

  assert.equal(input.closest('form'), null)
  assert.equal(buttonByText('Застосувати').type, 'button')
  assert.equal(buttonByText('Скасувати').type, 'button')
})

test('the link form turns the selection into a link', async () => {
  const { editor, last } = await mountEditor('<p>наш сайт тут</p>')
  selectText(editor, 'сайт')
  applyLink('example.com')

  assert.equal(last(), `<p>наш <a href="https://example.com" ${EXTERNAL}>сайт</a> тут</p>`)
  assert.equal(urlInput(), null, 'the form closes after applying')
})

test('without a selection the URL becomes the link text', async () => {
  const { editor, last } = await mountEditor('<p>a </p>')
  caretAtEnd(editor)
  applyLink('example.com')

  assert.equal(last(), `<p>a <a href="https://example.com" ${EXTERNAL}>https://example.com</a></p>`)
})

test('with the caret in a link the form edits it', async () => {
  const { editor, last } = await mountEditor(`<p><a href="https://old.example" ${EXTERNAL}>тут</a></p>`)
  caretAfter(editor, 'ту')
  assert.equal(pressed('Посилання'), 'true')
  const input = openLink()
  assert.equal(input.value, 'https://old.example')

  changeInput(input, '/news/nova')
  click(buttonByText('Застосувати'))
  assert.equal(last(), '<p><a href="/news/nova">тут</a></p>')
})

test('an empty URL removes the link and keeps its text', async () => {
  const { editor, last } = await mountEditor('<p>a <a href="/x">тут</a></p>')
  caretAfter(editor, 'ту')
  applyLink('')

  assert.equal(last(), '<p>a тут</p>')
})

test('an invalid URL shows an alert and creates no link', async () => {
  const { editor, changes } = await mountEditor('<p>сайт</p>')
  selectText(editor, 'сайт')
  applyLink('javascript:alert(1)')

  assert.ok(document.querySelector('[role="alert"]'), `expected an alert in:\n${document.body.innerHTML}`)
  assert.ok(urlInput(), 'the form stays open')
  assert.equal(editor.querySelector('a'), null)
  assert.ok(changes.every((html) => !html.includes('<a')))
})

for (const [name, cancel] of [
  ['«Скасувати»', () => click(buttonByText('Скасувати'))],
  ['Escape', () => void pressKey(urlInput()!, 'Escape')],
] as const) {
  test(`${name} closes the link form without changes`, async () => {
    const { editor, changes } = await mountEditor('<p>сайт</p>')
    selectText(editor, 'сайт')
    changeInput(openLink(), 'example.com')
    cancel()

    assert.equal(urlInput(), null)
    assert.equal(editor.innerHTML, '<p>сайт</p>')
    assert.deepEqual(changes, [])
  })
}

test('Enter applies the link and does not submit the surrounding form', async () => {
  const Editor = await loadEditor()
  const changes: string[] = []
  let submitted = 0
  render(
    <form
      onSubmit={(event) => {
        event.preventDefault()
        submitted += 1
      }}
    >
      <Editor id="body" labelledBy="l" value="<p>сайт</p>" onChange={(html) => changes.push(html)} />
    </form>,
  )
  selectText(byId('body'), 'сайт')
  const input = openLink()
  changeInput(input, '/a')
  const event = pressKey(input, 'Enter')

  assert.equal(event.defaultPrevented, true, 'Enter must not trigger implicit submission')
  assert.equal(submitted, 0)
  assert.equal(changes.at(-1), '<p><a href="/a">сайт</a></p>')
})

// --- Integration ---

function makeArticle(overrides: Partial<AdminNews> = {}): AdminNews {
  return {
    id: 'news-1',
    slug: 'news-1',
    category: 'Міжнародні новини',
    title: 'Тестова новина',
    description: 'Короткий опис',
    text: '<p>Повний текст</p>',
    meta_description: 'SEO опис',
    language: 'ua',
    status: 'published',
    main_event: false,
    cover_url: '',
    video: null,
    views: 1,
    published_at: null,
    created_at: '2026-10-24T09:00:00Z',
    updated_at: '2026-10-25T11:35:00Z',
    ...overrides,
  }
}

test('NewsEditorDialog edits the body in the rich-text editor and saves HTML', async () => {
  const Dialog = await loadDialog()
  const saved: NewsFormValues[] = []
  render(<Dialog article={makeArticle()} onClose={() => {}} onSave={(values) => saved.push(values)} />)

  const editor = byId('news-text')
  assert.equal(editor.getAttribute('contenteditable'), 'true')
  assert.equal(editor.innerHTML, '<p>Повний текст</p>')
  const labelledBy = editor.getAttribute('aria-labelledby') ?? ''
  assert.equal(byId(labelledBy).textContent?.trim(), 'ТЕКСТ НОВИНИ')
  for (const label of LABELS) tool(label)

  selectText(editor, 'текст')
  press('Жирний')
  submitForm()

  assert.equal(saved.length, 1, `expected a save:\n${document.body.innerHTML}`)
  assert.equal(saved[0].text, '<p>Повний <strong>текст</strong></p>')
})

test('NewsEditorDialog does not publish empty markup', async () => {
  const Dialog = await loadDialog()
  const saved: NewsFormValues[] = []
  render(<Dialog article={makeArticle()} onClose={() => {}} onSave={(values) => saved.push(values)} />)

  setEditorHtml(byId('news-text'), '<p><br></p><p>&nbsp;</p>')
  submitForm()

  assert.equal(saved.length, 0)
  assert.match(document.body.textContent ?? '', /Додайте текст перед публікацією/)
  assert.equal(byId('news-text').getAttribute('aria-invalid'), 'true')
})

test('Escape in the link form keeps NewsEditorDialog open', async () => {
  const Dialog = await loadDialog()
  let closed = 0
  render(<Dialog article={makeArticle()} onClose={() => (closed += 1)} onSave={() => {}} />)
  await settle()

  selectText(byId('news-text'), 'текст')
  pressKey(openLink(), 'Escape')

  assert.equal(urlInput(), null, 'Escape closes the link form')
  assert.equal(closed, 0, 'Escape in the link form must not close the dialog')
})

test('NewsTranslationPanel uses the same editor and saves HTML', async () => {
  const Panel = await loadPanel()
  const article = makeArticle({
    translations: {
      ru: {
        title: 'Заголовок',
        tab_title: '',
        description: '',
        text: '<p>Полный текст</p>',
        meta_description: '',
        tags: [],
        cover_caption: '',
        image_captions: [],
        video_caption: '',
        status: 'done',
        manual: false,
        error: '',
        updated_at: '2026-10-25T11:35:00Z',
      },
    },
  })
  let body: { text?: string } | undefined
  globalThis.fetch = async (_input, init) => {
    body = JSON.parse(String(init?.body)) as { text?: string }
    return new Response(JSON.stringify(article), { status: 200 })
  }
  render(<Panel article={article} lang="ru" onArticleChange={() => {}} />)

  const editor = byId('translation-ru-text')
  assert.equal(editor.getAttribute('contenteditable'), 'true')
  assert.equal(editor.innerHTML, '<p>Полный текст</p>')
  assert.equal(byId(editor.getAttribute('aria-labelledby') ?? '').textContent?.trim(), 'ТЕКСТ')
  for (const label of LABELS) tool(label)

  selectText(editor, 'текст')
  press('Курсив')
  click(buttonByText('Зберегти переклад'))
  await settle()

  assert.equal(body?.text, '<p>Полный <em>текст</em></p>')
})

// --- Undo history ---

function keydown(editor: HTMLElement, init: KeyboardEventInit): KeyboardEvent {
  const event = new window.KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init })
  act(() => {
    editor.dispatchEvent(event)
  })
  return event
}

const UNDO: KeyboardEventInit = { key: 'z', code: 'KeyZ', ctrlKey: true }
const REDO: KeyboardEventInit = { key: 'Z', code: 'KeyZ', ctrlKey: true, shiftKey: true }
const undo = (editor: HTMLElement) => keydown(editor, UNDO)
const redo = (editor: HTMLElement) => keydown(editor, REDO)

function inputEvent(editor: HTMLElement, type: 'beforeinput' | 'input', inputType: string, data?: string): Event {
  const { InputEvent } = window as unknown as typeof globalThis
  const event = new InputEvent(type, { bubbles: true, cancelable: type === 'beforeinput', inputType, data })
  act(() => {
    editor.dispatchEvent(event)
  })
  return event
}

// typeNatively types one chunk the way a browser does: beforeinput, the DOM edit at the caret,
// then input with its inputType. The fake execCommand fires an input event without one.
function typeNatively(editor: HTMLElement, text: string): void {
  if (inputEvent(editor, 'beforeinput', 'insertText', text).defaultPrevented) return
  act(() => {
    const selection = window.getSelection()!
    const range = selection.getRangeAt(0)
    assert.ok(editor.contains(range.startContainer), 'the caret must be inside the editor to type')
    range.deleteContents()
    const node = document.createTextNode(text)
    range.insertNode(node)
    // Chrome drops the placeholder <br> of an empty line once it gets text.
    const line = node.parentElement!
    if (line.childNodes.length === 2 && line.firstChild === node && line.lastChild!.nodeName === 'BR') line.lastChild!.remove()
    range.setStart(node, text.length)
    range.collapse(true)
    selection.removeAllRanges()
    selection.addRange(range)
  })
  inputEvent(editor, 'input', 'insertText', text)
}

for (const [name, init] of [
  ['Ctrl+Z', UNDO],
  ['Cmd+Z', { key: 'z', code: 'KeyZ', metaKey: true }],
  ['Ctrl+Z in the Ukrainian layout', { key: 'я', code: 'KeyZ', ctrlKey: true }],
] as const) {
  test(`${name} undoes and prevents the native undo`, async () => {
    const { editor, last } = await mountEditor('<p>a</p>')
    caretAtEnd(editor)
    press('Тире')
    assert.equal(last(), '<p>a—</p>')

    const event = keydown(editor, init)

    assert.equal(event.defaultPrevented, true, 'the native undo must never run')
    assert.equal(last(), '<p>a</p>')
    assert.equal(editor.innerHTML, '<p>a</p>')
  })
}

for (const [name, init] of [
  ['Ctrl+Shift+Z', REDO],
  ['Cmd+Shift+Z', { key: 'Z', code: 'KeyZ', metaKey: true, shiftKey: true }],
  ['Ctrl+Y', { key: 'y', code: 'KeyY', ctrlKey: true }],
] as const) {
  test(`${name} redoes and prevents the native redo`, async () => {
    const { editor, last } = await mountEditor('<p>a</p>')
    caretAtEnd(editor)
    press('Тире')
    undo(editor)
    assert.equal(last(), '<p>a</p>')

    const event = keydown(editor, init)

    assert.equal(event.defaultPrevented, true, 'the native redo must never run')
    assert.equal(last(), '<p>a—</p>')
    assert.equal(editor.innerHTML, '<p>a—</p>')
  })
}

test('a plain «z» is not intercepted', async () => {
  const { editor, changes } = await mountEditor('<p>a</p>')
  caretAtEnd(editor)
  press('Тире')
  const count = changes.length

  const event = keydown(editor, { key: 'z', code: 'KeyZ' })

  assert.equal(event.defaultPrevented, false)
  assert.equal(changes.length, count)
  assert.equal(editor.innerHTML, '<p>a—</p>')
})

test('the browser menu undo and redo (beforeinput history*) use the editor history', async () => {
  const { editor, last } = await mountEditor('<p>a</p>')
  caretAtEnd(editor)
  press('Тире')

  const undone = inputEvent(editor, 'beforeinput', 'historyUndo')
  assert.equal(undone.defaultPrevented, true, 'the native undo must never run')
  assert.equal(last(), '<p>a</p>')

  const redone = inputEvent(editor, 'beforeinput', 'historyRedo')
  assert.equal(redone.defaultPrevented, true, 'the native redo must never run')
  assert.equal(last(), '<p>a—</p>')
})

test('quote and unquote are undone and redone one by one', async () => {
  const original = '<p>за мир тут</p>'
  const quoted = '<p>за <q>«мир»</q> тут</p>'
  const { editor, last } = await mountEditor(original)
  selectText(editor, 'мир')
  press('Цитата')
  assert.equal(last(), quoted)
  caretAfter(editor, '«ми')
  press('Цитата')
  assert.equal(last(), original)

  undo(editor)
  assert.equal(last(), quoted)
  undo(editor)
  assert.equal(last(), original)
  assert.equal(editor.innerHTML, original)

  redo(editor)
  assert.equal(last(), quoted)
  redo(editor)
  assert.equal(last(), original)
})

for (const [name, initial, edit, edited] of [
  ['bold', '<p>one two</p>', (editor: HTMLElement) => { selectText(editor, 'two'); press('Жирний') }, '<p>one <strong>two</strong></p>'],
  ['a heading change', '<p>Розділ</p>', (editor: HTMLElement) => { caretAfter(editor, 'Розд'); press('Заголовок 2') }, '<h2>Розділ</h2>'],
  ['a link', '<p>сайт</p>', (editor: HTMLElement) => { selectText(editor, 'сайт'); applyLink('/a') }, '<p><a href="/a">сайт</a></p>'],
  ['a dash', '<p>a b</p>', (editor: HTMLElement) => { caretAfter(editor, 'a'); press('Тире') }, '<p>a— b</p>'],
] as const) {
  test(`undo after ${name} restores the previous HTML, and nothing more`, async () => {
    const { editor, changes, last } = await mountEditor(initial)
    edit(editor)
    assert.equal(last(), edited)

    undo(editor)
    assert.equal(last(), initial)
    assert.equal(editor.innerHTML, initial)

    const count = changes.length
    const event = undo(editor)
    assert.equal(event.defaultPrevented, true, 'an empty history must not fall back to the native undo')
    assert.equal(changes.length, count, 'nothing left to undo must not call onChange')
    assert.equal(editor.innerHTML, initial)

    redo(editor)
    assert.equal(last(), edited)
  })
}

test('consecutive typing is undone as one step, apart from the command before it', async () => {
  const { editor, last } = await mountEditor('<p>a</p>')
  caretAtEnd(editor)
  press('Заголовок 2')
  assert.equal(last(), '<h2>a</h2>')
  caretAtEnd(editor)
  for (const letter of ['b', 'c', 'd']) typeNatively(editor, letter)
  assert.equal(last(), '<h2>abcd</h2>')

  undo(editor)
  assert.equal(last(), '<h2>a</h2>')
  undo(editor)
  assert.equal(last(), '<p>a</p>')
  redo(editor)
  redo(editor)
  assert.equal(last(), '<h2>abcd</h2>')
})

test('a new edit after an undo clears the redo steps', async () => {
  const { editor, changes, last } = await mountEditor('<p>a</p>')
  caretAtEnd(editor)
  press('Тире')
  undo(editor)
  assert.equal(last(), '<p>a</p>')
  caretAtEnd(editor)
  typeNatively(editor, 'b')
  assert.equal(last(), '<p>ab</p>')

  const count = changes.length
  const event = redo(editor)
  assert.equal(event.defaultPrevented, true)
  assert.equal(changes.length, count, 'the dash must not come back')
  assert.equal(editor.innerHTML, '<p>ab</p>')

  undo(editor)
  assert.equal(last(), '<p>a</p>')
})

test('a value set from outside starts a new history', async () => {
  const Editor = await loadEditor()
  const changes: string[] = []
  function Harness() {
    const [value, setValue] = useState('<p>стара</p>')
    return (
      <>
        <button type="button" onClick={() => setValue('<p>нова</p>')}>
          Інша новина
        </button>
        <Editor
          id="body"
          labelledBy="l"
          value={value}
          onChange={(html) => {
            changes.push(html)
            setValue(html)
          }}
        />
      </>
    )
  }
  render(<Harness />)
  const editor = byId('body')
  caretAtEnd(editor)
  press('Тире')
  press('Тире')
  undo(editor)
  assert.equal(changes.at(-1), '<p>стара—</p>', 'one step to undo and one to redo before the switch')

  click(buttonByText('Інша новина'))
  const count = changes.length
  undo(editor)
  redo(editor)
  assert.equal(editor.innerHTML, '<p>нова</p>')
  assert.equal(changes.length, count, 'the old article must not come back')

  caretAtEnd(editor)
  press('Тире')
  undo(editor)
  undo(editor)
  assert.equal(changes.at(-1), '<p>нова</p>')
  assert.equal(editor.innerHTML, '<p>нова</p>')
})

test('after undo the caret is back where it was before the undone command', async () => {
  const { editor, last } = await mountEditor('<p>one two</p>')
  caretAfter(editor, 'one')
  press('Тире')
  assert.equal(last(), '<p>one— two</p>')
  caretAtEnd(editor)

  undo(editor)
  assert.ok(editor.contains(window.getSelection()!.anchorNode), 'the caret must be inside the editor')
  type('X')

  assert.equal(last(), '<p>oneX two</p>')
})

// selectionMoved reports the current selection again, as a browser does after every caret change.
const selectionMoved = () => act(() => void document.dispatchEvent(new window.Event('selectionchange')))

test('continuous typing stays one step when the browser reports each caret move', async () => {
  const { editor, last } = await mountEditor('<p>a</p>')
  caretAtEnd(editor)
  for (const letter of ['b', 'c', 'd']) {
    typeNatively(editor, letter)
    selectionMoved()
  }
  assert.equal(last(), '<p>abcd</p>')

  undo(editor)
  assert.equal(last(), '<p>a</p>')
})

for (const [name, move, edited] of [
  ['over a selection', (editor: HTMLElement) => selectText(editor, 'start'), '<p>x bcd</p>'],
  ['after the caret was moved elsewhere', (editor: HTMLElement) => caretAfter(editor, 'sta'), '<p>staxrt bcd</p>'],
] as const) {
  test(`typing ${name} shortly after typing is its own undo step`, async () => {
    const { editor, last } = await mountEditor('<p>start </p>')
    caretAtEnd(editor)
    for (const letter of ['b', 'c', 'd']) typeNatively(editor, letter)
    assert.equal(last(), '<p>start bcd</p>')

    move(editor)
    typeNatively(editor, 'x')
    assert.equal(last(), edited)

    undo(editor)
    assert.equal(last(), '<p>start bcd</p>', 'the text typed just before must come back')
    undo(editor)
    assert.equal(last(), '<p>start </p>')
    redo(editor)
    redo(editor)
    assert.equal(last(), edited)
  })
}

for (const [name, initial, caret, expected] of [
  ['closing', '<p><q>«a</q></p><p><q>«b»</q></p>', '«a', '<p>a</p><p><q>«b»</q></p>'],
  ['opening', '<p><q>«a»</q></p><p><q>b»</q></p>', 'b', '<p><q>«a»</q></p><p>b</p>'],
] as const) {
  test(`«Цитата» in a quote that lost its ${name} mark leaves the neighbouring quote alone`, async () => {
    const { editor, last } = await mountEditor(initial)
    caretAfter(editor, caret)
    press('Цитата')

    assert.equal(last(), expected)
  })
}

for (const [place, tail] of [['at the end of the paragraph', ''], ['before more text', ' тут']] as const) {
  test(`a paste of several lines right after a closing » stays out of the quote ${place}`, async () => {
    const { editor, last } = await mountEditor(`<p>за <q>«мир»</q>${tail}</p>`)
    caretAfter(editor, '»')
    paste(editor, 'Перший\nДругий', '')

    assert.match(last(), /Перший[\s\S]*Другий/, 'the pasted lines must be there')
    const quotes = Array.from(editor.querySelectorAll('q'), (quote) => quote.textContent)
    assert.deepEqual(quotes, ['«мир»'])
  })
}

// --- Photo markers ---

const marker = (photo: number) => `<figure data-photo="${photo}"></figure>`

const PHOTOS = [
  { preview: 'https://cdn.example.com/images/one.webp', caption: 'Площа зранку' },
  { preview: 'https://cdn.example.com/images/two.webp', caption: 'Міський голова' },
]

const photoPanel = () => document.querySelector<HTMLElement>('[role="group"][aria-label="Фото в тексті"]')

function openPhotos(): HTMLElement {
  if (!photoPanel()) press('Фото')
  const panel = photoPanel()
  assert.ok(panel, `expected the «Фото в тексті» panel in:\n${document.body.innerHTML}`)
  return panel
}

function findPhotoButton(label: string): HTMLButtonElement | null {
  return openPhotos().querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)
}

function photoButton(label: string): HTMLButtonElement {
  const button = findPhotoButton(label)
  assert.ok(button, `expected the «${label}» button in:\n${photoPanel()?.outerHTML}`)
  return button
}

const pressPhoto = (label: string) => click(photoButton(label))

test('RichTextEditor without photos has no «Фото» button', async () => {
  await mountEditor('<p>a</p>')
  assert.equal(document.querySelector('[role="toolbar"] button[aria-label="Фото"]'), null)
  await unmount()

  await mountEditor('<p>a</p>', { photos: PHOTOS })
  assert.equal(tool('Фото').type, 'button', '«Фото» must not submit the form')
})

test('«Фото» opens and closes the panel and tells so', async () => {
  await mountEditor('<p>a</p>', { photos: PHOTOS })
  assert.equal(tool('Фото').getAttribute('aria-expanded'), 'false')
  assert.equal(photoPanel(), null)

  press('Фото')
  assert.equal(tool('Фото').getAttribute('aria-expanded'), 'true')
  assert.ok(photoPanel(), 'the panel is open')

  press('Фото')
  assert.equal(tool('Фото').getAttribute('aria-expanded'), 'false')
  assert.equal(photoPanel(), null)
})

test('the panel lists every photo with its number, caption and place', async () => {
  await mountEditor(`<p>a</p>${marker(2)}<p>b</p>`, { photos: PHOTOS })
  const items = Array.from(openPhotos().querySelectorAll('li'), (item) => item.textContent ?? '')

  assert.equal(items.length, 2)
  for (const [index, place] of ['автоматично', 'у тексті'].entries()) {
    for (const part of [`Фото ${index + 1}`, PHOTOS[index].caption, place]) {
      assert.ok(items[index].includes(part), `expected «${part}» in the item «${items[index]}»`)
    }
  }
  photoButton('Поставити тут: фото 1')
  photoButton('Поставити тут: фото 2')
  for (const action of ['Вище', 'Нижче', 'Прибрати з тексту']) {
    assert.equal(findPhotoButton(`${action}: фото 1`), null, `«${action}» is only for a photo in the text`)
    photoButton(`${action}: фото 2`)
  }
})

test('the panel without photos asks to add one first', async () => {
  await mountEditor('<p>a</p>', { photos: [] })
  const panel = openPhotos()

  assert.match(panel.textContent ?? '', /Спочатку додайте фото/)
  assert.equal(panel.querySelectorAll('li').length, 0)
})

test('a marker shows its photo and number and is not editable', async () => {
  const { editor } = await mountEditor(`<p>a</p>${marker(2)}<p>b</p>`, { photos: PHOTOS })
  const figure = editor.querySelector('figure[data-photo="2"]')

  assert.ok(figure, `expected the marker in ${editor.innerHTML}`)
  assert.equal(figure.getAttribute('contenteditable'), 'false')
  assert.equal(figure.getAttribute('draggable'), 'true')
  assert.equal(figure.querySelector('img')?.getAttribute('src'), PHOTOS[1].preview)
  assert.match(figure.textContent ?? '', /Фото 2/)
})

test('typing in a text with markers adds no blocks to the emitted HTML', async () => {
  const { editor, last } = await mountEditor(`${marker(1)}<p>a</p>${marker(2)}`, { photos: PHOTOS })
  caretAfter(editor, 'a')
  type('b')

  assert.equal(last(), `${marker(1)}<p>ab</p>${marker(2)}`)
})

const A_B = '<p>one two</p><p>three</p>'

for (const [name, initial, caret, expected] of [
  ['after the paragraph with the caret', A_B, (e: HTMLElement) => caretAfter(e, 'one'), `<p>one two</p>${marker(1)}<p>three</p>`],
  ['after the last paragraph', A_B, (e: HTMLElement) => caretAfter(e, 'three'), `${A_B}${marker(1)}`],
  ['before the paragraph when the caret is at its start', A_B, (e: HTMLElement) => caretBefore(e, 'one'), `${marker(1)}${A_B}`],
  [
    'before a paragraph that starts with bold text',
    '<p>a</p><p><strong>bold</strong> x</p>',
    (e: HTMLElement) => caretBefore(e, 'bold'),
    `<p>a</p>${marker(1)}<p><strong>bold</strong> x</p>`,
  ],
  ['after the clicked line', '<p>a<br>b<br>c</p>', (e: HTMLElement) => caretAfter(e, 'b'), `<p>a<br>b</p>${marker(1)}<p>c</p>`],
  [
    'before the line when the caret is at its start',
    '<p>a<br>b<br>c</p>',
    (e: HTMLElement) => caretBefore(e, 'b'),
    `<p>a</p>${marker(1)}<p>b<br>c</p>`,
  ],
] as const) {
  test(`«Поставити тут» puts the marker ${name}, as one undo step`, async () => {
    const { editor, last } = await mountEditor(initial, { photos: PHOTOS })
    caret(editor)
    pressPhoto('Поставити тут: фото 1')

    assert.equal(last(), expected)
    assert.ok(editor.querySelector('figure[data-photo="1"] img'), `expected the marker in ${editor.innerHTML}`)

    undo(editor)
    assert.equal(last(), initial)
  })
}

test('«Поставити тут» uses the last caret after the focus left the editor', async () => {
  const { editor, last } = await mountEditor(A_B, { photos: PHOTOS })
  caretAfter(editor, 'one')
  openPhotos()
  act(() => {
    window.getSelection()!.removeAllRanges()
    document.dispatchEvent(new window.Event('selectionchange'))
  })
  pressPhoto('Поставити тут: фото 2')

  assert.equal(last(), `<p>one two</p>${marker(2)}<p>three</p>`)
})

test('«Поставити тут» moves the marker of a photo already in the text', async () => {
  const initial = `${marker(1)}<p>a</p><p>b</p>`
  const { editor, last } = await mountEditor(initial, { photos: PHOTOS })
  caretAfter(editor, 'b')
  pressPhoto('Поставити тут: фото 1')

  assert.equal(last(), `<p>a</p><p>b</p>${marker(1)}`)
  assert.equal(editor.querySelectorAll('figure[data-photo="1"]').length, 1)

  undo(editor)
  assert.equal(last(), initial)
})

test('«Поставити тут» replaces an empty paragraph', async () => {
  const { editor, last } = await mountEditor('<p>a</p>', { photos: PHOTOS })
  setEditorHtml(editor, '<p>a</p><p><br></p><p>b</p>')
  caretIn(editor.children[1])
  pressPhoto('Поставити тут: фото 1')

  assert.equal(last(), `<p>a</p>${marker(1)}<p>b</p>`)
  assert.deepEqual(
    Array.from(editor.children, (child) => child.tagName),
    ['P', 'FIGURE', 'P'],
  )
})

for (const [action, expected] of [
  ['Вище', `${marker(1)}<p>a</p><p>b</p>`],
  ['Нижче', `<p>a</p><p>b</p>${marker(1)}`],
  ['Прибрати з тексту', '<p>a</p><p>b</p>'],
] as const) {
  test(`«${action}» changes the place of the marker as one undo step`, async () => {
    const initial = `<p>a</p>${marker(1)}<p>b</p>`
    const { editor, last } = await mountEditor(initial, { photos: PHOTOS })
    pressPhoto(`${action}: фото 1`)
    assert.equal(last(), expected)

    undo(editor)
    assert.equal(last(), initial)
  })
}

test('«Вище» and «Нижче» are disabled at the edges of the text', async () => {
  await mountEditor(`${marker(1)}<p>a</p>${marker(2)}`, { photos: PHOTOS })

  assert.equal(photoButton('Вище: фото 1').disabled, true)
  assert.equal(photoButton('Нижче: фото 1').disabled, false)
  assert.equal(photoButton('Вище: фото 2').disabled, false)
  assert.equal(photoButton('Нижче: фото 2').disabled, true)
})

test('«Прибрати з тексту» leaves the photo to be placed automatically', async () => {
  await mountEditor(`<p>a</p>${marker(1)}`, { photos: PHOTOS })
  pressPhoto('Прибрати з тексту: фото 1')

  assert.match(openPhotos().querySelector('li')?.textContent ?? '', /автоматично/)
  assert.equal(findPhotoButton('Прибрати з тексту: фото 1'), null)
})

test('Escape inside the photo panel closes it without changes', async () => {
  const { changes } = await mountEditor('<p>a</p>', { photos: PHOTOS })
  pressKey(photoButton('Поставити тут: фото 1'), 'Escape')

  assert.equal(photoPanel(), null)
  assert.equal(tool('Фото').getAttribute('aria-expanded'), 'false')
  assert.deepEqual(changes, [])
})

function selectAcross(editor: HTMLElement, from: Node, to: Node): void {
  act(() => {
    const range = document.createRange()
    range.setStart(from, 0)
    range.setEnd(to, to.textContent?.length ?? 0)
    const selection = window.getSelection()!
    selection.removeAllRanges()
    selection.addRange(range)
    document.dispatchEvent(new window.Event('selectionchange'))
    editor.dispatchEvent(new window.MouseEvent('mouseup', { bubbles: true }))
  })
}

test('«Цитата» around a marker keeps it between the two quote parts and removes the whole quote', async () => {
  const initial = `<p>a</p>${marker(1)}<p>b</p>`
  const { editor, last } = await mountEditor(initial, { photos: PHOTOS })
  const [first, second] = Array.from(editor.querySelectorAll('p'), (p) => p.firstChild!)
  selectAcross(editor, first, second)
  press('Цитата')

  assert.equal(last(), `<p><q>«a</q></p>${marker(1)}<p><q>b»</q></p>`)

  caretAfter(editor, '«a')
  press('Цитата')

  assert.equal(last(), initial)
})

test('a changed caption updates the marker label without onChange and keeps the undo history', async () => {
  const Editor = await loadEditor()
  const initial = `<p>a</p>${marker(1)}<p>b</p>`
  const changes: string[] = []

  function Harness({ photos }: { photos: typeof PHOTOS }) {
    const [value, setValue] = useState(initial)
    return (
      <Editor
        id="body"
        labelledBy="body-label"
        photos={photos}
        value={value}
        onChange={(html) => {
          changes.push(html)
          setValue(html)
        }}
      />
    )
  }

  render(<Harness photos={PHOTOS} />)
  const editor = byId('body')
  const label = () => editor.querySelector('figure[data-photo="1"] figcaption')?.textContent
  caretAtEnd(editor)
  press('Тире')
  const count = changes.length

  render(<Harness photos={[{ ...PHOTOS[0], caption: 'Новий підпис' }, PHOTOS[1]]} />)

  assert.equal(label(), 'Фото 1 · Новий підпис')
  assert.equal(changes.length, count, 'a new label is not an edit of the text')

  undo(editor)
  assert.equal(changes.at(-1), initial)
  assert.equal(label(), 'Фото 1 · Новий підпис')
})

/** dragEvent fires a drag event; jsdom has no DragEvent, so dataTransfer is a stub. */
function dragEvent(target: Element, type: 'dragstart' | 'dragover' | 'drop', clientY = 0): Event {
  const event = new window.MouseEvent(type, { bubbles: true, cancelable: true, clientY })
  Object.defineProperty(event, 'dataTransfer', {
    value: { setData: () => {}, getData: () => '', effectAllowed: 'none', dropEffect: 'none', types: [] },
  })
  act(() => {
    target.dispatchEvent(event)
  })
  return event
}

function stubRect(element: Element, top: number, height: number): void {
  Object.defineProperty(element, 'getBoundingClientRect', {
    configurable: true,
    value: () => ({ top, bottom: top + height, height, left: 0, right: 100, width: 100, x: 0, y: top }),
  })
}

// The blocks take 0–100, 100–130 (the marker), 130–330 and 330–370.
for (const [clientY, expected] of [
  [10, `${marker(1)}<p>a</p><p>b</p><p>c</p>`],
  [300, `<p>a</p><p>b</p>${marker(1)}<p>c</p>`],
  [500, `<p>a</p><p>b</p><p>c</p>${marker(1)}`],
] as const) {
  test(`dragging a marker to the height ${clientY} drops it between the nearest blocks, as one undo step`, async () => {
    const initial = `<p>a</p>${marker(1)}<p>b</p><p>c</p>`
    const { editor, changes, last } = await mountEditor(initial, { photos: PHOTOS })
    stubRect(editor, 0, 400)
    let top = 0
    for (const [index, height] of [100, 30, 200, 40].entries()) {
      stubRect(editor.children[index], top, height)
      top += height
    }

    dragEvent(editor.querySelector('figure[data-photo="1"]')!, 'dragstart')
    const over = dragEvent(editor, 'dragover', clientY)
    assert.equal(over.defaultPrevented, true, 'the editor must accept the drop')
    assert.equal(changes.length, 0, 'nothing moves before the drop')
    const drop = dragEvent(editor, 'drop', clientY)

    assert.equal(drop.defaultPrevented, true)
    assert.equal(last(), expected)
    assert.equal(changes.length, 1)

    undo(editor)
    assert.equal(last(), initial)
  })
}

test('a drop that did not start on a marker is left to the browser', async () => {
  const { editor, changes } = await mountEditor(`<p>a</p>${marker(1)}<p>b</p>`, { photos: PHOTOS })

  assert.equal(dragEvent(editor, 'dragover').defaultPrevented, false)
  assert.equal(dragEvent(editor, 'drop').defaultPrevented, false)

  dragEvent(editor.querySelector('p')!, 'dragstart')
  assert.equal(dragEvent(editor, 'drop').defaultPrevented, false, 'a drag of text is not a marker drag')
  assert.deepEqual(changes, [])
})

// --- Photo markers in NewsEditorDialog ---

const URL_A = 'https://cdn.example.com/images/a-11111111.webp'
const URL_B = 'https://cdn.example.com/images/b-22222222.webp'
const URL_C = 'https://cdn.example.com/images/c-33333333.webp'

async function mountPhotoDialog(article: AdminNews): Promise<NewsFormValues[]> {
  const Dialog = await loadDialog()
  const saved: NewsFormValues[] = []
  render(<Dialog article={article} onClose={() => {}} onSave={(values) => saved.push(values)} />)
  await settle()
  return saved
}

function ariaButtons(label: string): HTMLButtonElement[] {
  return Array.from(document.querySelectorAll<HTMLButtonElement>(`button[aria-label="${label}"]`))
}

const savedUrls = (values: NewsFormValues) => values.images?.map((photo) => photo.url)

test('moving a photo down in NewsEditorDialog swaps the markers in the text', async () => {
  const saved = await mountPhotoDialog(
    makeArticle({
      text: `<p>a</p>${marker(1)}<p>b</p>${marker(2)}<p>c</p>`,
      images: [{ url: URL_A, caption: '', author: '' }, { url: URL_B, caption: '', author: '' }],
    }),
  )
  click(ariaButtons('Перемістити вниз')[0])
  submitForm()

  assert.deepEqual(savedUrls(saved[0]), [URL_B, URL_A])
  assert.equal(saved[0].text, `<p>a</p>${marker(2)}<p>b</p>${marker(1)}<p>c</p>`)
})

test('removing a photo in NewsEditorDialog drops its marker and lowers the later ones', async () => {
  const saved = await mountPhotoDialog(
    makeArticle({
      text: `<p>a</p>${marker(1)}<p>b</p>${marker(2)}<p>c</p>${marker(3)}`,
      images: [{ url: URL_A, caption: '', author: '' }, { url: URL_B, caption: '', author: '' }, { url: URL_C, caption: '', author: '' }],
    }),
  )
  click(ariaButtons('Видалити фото')[0])
  submitForm()

  assert.deepEqual(savedUrls(saved[0]), [URL_B, URL_C])
  assert.equal(saved[0].text, `<p>a</p><p>b</p>${marker(1)}<p>c</p>${marker(2)}`)
})

test('NewsEditorDialog saves no marker for a photo whose upload failed', async () => {
  const saved = await mountPhotoDialog(makeArticle({ images: [{ url: URL_A, caption: '', author: '' }] }))
  globalThis.fetch = async () => new Response('{"error":"boom"}', { status: 500 })

  const picker = byId<HTMLInputElement>('news-images-file')
  Object.defineProperty(picker, 'files', {
    configurable: true,
    value: [new File(['x'], 'broken.jpg', { type: 'image/jpeg' })],
  })
  act(() => {
    picker.dispatchEvent(new window.Event('change', { bubbles: true }))
  })
  await settle()
  assert.ok(document.querySelector('li [role="alert"]'), 'the upload must have failed')
  changeInput(byId<HTMLInputElement>('news-image-url'), URL_C)
  click(buttonByText('Додати'))

  setEditorHtml(byId('news-text'), `<p>a</p>${marker(2)}<p>b</p>${marker(3)}<p>c</p>${marker(1)}`)
  submitForm()

  assert.deepEqual(savedUrls(saved[0]), [URL_A, URL_C])
  assert.equal(saved[0].text, `<p>a</p><p>b</p>${marker(2)}<p>c</p>${marker(1)}`)
})

test('NewsEditorDialog offers «Фото» for the article text only, not for a translation', async () => {
  await mountPhotoDialog(makeArticle({ images: [{ url: URL_A, caption: 'Площа зранку', author: '' }] }))
  assert.match(openPhotos().textContent ?? '', /Площа зранку/)

  const tab = Array.from(document.querySelectorAll('[role="tab"]')).find((t) => t.textContent?.trim() === LANG_LABELS.ru)
  assert.ok(tab, `expected the ${LANG_LABELS.ru} tab in:\n${document.body.innerHTML}`)
  click(tab)
  await settle()

  byId('translation-ru-text')
  assert.equal(document.querySelector('[role="toolbar"] button[aria-label="Фото"]'), null)
})

test('Escape in the photo panel keeps NewsEditorDialog open', async () => {
  const Dialog = await loadDialog()
  let closed = 0
  render(
    <Dialog article={makeArticle({ images: [{ url: URL_A, caption: '', author: '' }] })} onClose={() => (closed += 1)} onSave={() => {}} />,
  )
  await settle()

  pressKey(photoButton('Поставити тут: фото 1'), 'Escape')

  assert.equal(photoPanel(), null, 'Escape closes the photo panel')
  assert.equal(closed, 0, 'Escape in the panel must not close the dialog')
})

// --- Undo after the photo list changed ---

const AB_PHOTOS = [
  { url: URL_A, caption: '', author: '' },
  { url: URL_B, caption: '', author: '' },
]

/** mountAbDialog renders NewsEditorDialog with photos A and B and returns its text editor. */
async function mountAbDialog(text: string): Promise<{ editor: HTMLElement; save: () => NewsFormValues }> {
  const saved = await mountPhotoDialog(makeArticle({ text, images: AB_PHOTOS }))

  return {
    editor: byId('news-text'),
    save: () => {
      submitForm()
      return saved.at(-1) ?? assert.fail('the dialog did not save')
    },
  }
}

const moveFirstPhotoDown = () => click(ariaButtons('Перемістити вниз')[0])
const removeFirstPhoto = () => click(ariaButtons('Видалити фото')[0])

test('undo after a reorder brings back the marker of the same photo under its new number', async () => {
  const { editor, save } = await mountAbDialog('<p>a</p><p>b</p>')
  caretAfter(editor, 'a')
  pressPhoto('Поставити тут: фото 1')
  pressPhoto('Прибрати з тексту: фото 1')
  moveFirstPhotoDown()

  undo(editor)

  assert.equal(editor.querySelector('figure[data-photo="2"] img')?.getAttribute('src'), URL_A, editor.innerHTML)
  assert.equal(editor.querySelector('figure[data-photo="1"]'), null)
  const values = save()
  assert.deepEqual(savedUrls(values), [URL_B, URL_A])
  assert.equal(values.text, `<p>a</p>${marker(2)}<p>b</p>`)
})

test('undo after removing a photo never brings back a marker for another one', async () => {
  const { editor, save } = await mountAbDialog('<p>a</p><p>b</p>')
  caretAfter(editor, 'a')
  pressPhoto('Поставити тут: фото 1')
  pressPhoto('Прибрати з тексту: фото 1')
  removeFirstPhoto()

  for (let step = 0; step < 3; step += 1) {
    undo(editor)
    assert.equal(editor.querySelector('figure[data-photo]'), null, editor.innerHTML)
  }
  assert.equal(save().text, '<p>a</p><p>b</p>')
})

test('typing before a reorder can be undone and redone after it, with the markers renumbered', async () => {
  const { editor, save } = await mountAbDialog(`<p>a</p>${marker(1)}<p>b</p>`)
  caretAfter(editor, 'b')
  typeNatively(editor, 'X')
  moveFirstPhotoDown()

  undo(editor)
  assert.equal(save().text, `<p>a</p>${marker(2)}<p>b</p>`)

  redo(editor)
  assert.equal(save().text, `<p>a</p>${marker(2)}<p>bX</p>`)
})

test('typing undone before a reorder can be redone after it, with the markers renumbered', async () => {
  const { editor, save } = await mountAbDialog(`<p>a</p>${marker(1)}<p>b</p>`)
  caretAfter(editor, 'b')
  typeNatively(editor, 'X')
  undo(editor)
  moveFirstPhotoDown()

  redo(editor)

  assert.equal(save().text, `<p>a</p>${marker(2)}<p>bX</p>`)
})

test('a reorder keeps the caret where it was', async () => {
  const { editor, save } = await mountAbDialog(`<p>a</p>${marker(1)}<p>bc</p>`)
  caretAfter(editor, 'b')
  moveFirstPhotoDown()

  press('Тире')

  assert.equal(save().text, `<p>a</p>${marker(2)}<p>b—c</p>`)
})

// --- Backspace and Delete next to a marker ---

const blockTags = (editor: HTMLElement) => Array.from(editor.children, (child) => child.tagName)

for (const [key, html] of [
  ['Backspace', `<p>a</p>${marker(1)}<p><br></p><p>b</p>`],
  ['Delete', `<p>a</p><p><br></p>${marker(1)}<p>b</p>`],
] as const) {
  test(`${key} in an empty paragraph next to a marker removes the paragraph, not the marker`, async () => {
    const { editor, changes } = await mountEditor(`<p>a</p>${marker(1)}<p>b</p>`, { photos: PHOTOS })
    setEditorHtml(editor, html)
    caretIn(Array.from(editor.querySelectorAll('p')).find((p) => !p.textContent) ?? assert.fail(editor.innerHTML))

    const event = pressKey(editor, key)

    assert.equal(event.defaultPrevented, true, 'the browser would take the marker with the line')
    assert.deepEqual(blockTags(editor), ['P', 'FIGURE', 'P'], editor.innerHTML)
    assert.deepEqual(Array.from(editor.querySelectorAll('p'), (p) => p.textContent), ['a', 'b'])
    assert.deepEqual(changes, [], 'the saved text is the same')
  })
}

test('Backspace after an empty line inside a paragraph is left to the browser', async () => {
  const { editor } = await mountEditor(`<p>a</p>${marker(1)}<p>text</p>`, { photos: PHOTOS })
  setEditorHtml(editor, `<p>a</p>${marker(1)}<p><br>text</p>`)
  caretBefore(editor, 'text')

  const event = pressKey(editor, 'Backspace')

  assert.equal(event.defaultPrevented, false)
  assert.ok(editor.querySelector('figure[data-photo="1"]'), editor.innerHTML)
})

test('Backspace at the start of a paragraph after a marker removes only the marker, as one undo step', async () => {
  const initial = `<p>a</p>${marker(1)}<p>b</p>`
  const { editor, changes, last } = await mountEditor(initial, { photos: PHOTOS })
  caretBefore(editor, 'b')

  const event = pressKey(editor, 'Backspace')

  assert.equal(event.defaultPrevented, true)
  assert.equal(last(), '<p>a</p><p>b</p>')
  assert.equal(changes.length, 1)
  undo(editor)
  assert.equal(last(), initial)
})

test('Backspace in the empty paragraph after a final marker removes the marker', async () => {
  const { editor, last } = await mountEditor(`<p>a</p>${marker(1)}`, { photos: PHOTOS })
  caretIn(editor.lastElementChild!)

  const event = pressKey(editor, 'Backspace')

  assert.equal(event.defaultPrevented, true)
  assert.equal(last(), '<p>a</p>')
})

// --- A paragraph split for a photo ---

const THREE_LINES = '<p>one<br>two<br>three</p>'
const SPLIT_AFTER_ONE = `<p>one</p>${marker(1)}<p>two<br>three</p>`
const SPLIT_AFTER_TWO = `<p>one<br>two</p>${marker(1)}<p>three</p>`

/** mountPlaced mounts the text and places each photo after the given word. */
async function mountPlaced(initial: string, ...places: [photo: number, word: string][]): Promise<Mounted> {
  const mounted = await mountEditor(initial, { photos: PHOTOS })
  for (const [photo, word] of places) {
    caretAfter(mounted.editor, word)
    pressPhoto(`Поставити тут: фото ${photo}`)
  }
  return mounted
}

/** assertHistory undoes through the earlier states, newest last in the list, and redoes them all. */
function assertHistory({ editor, last }: Mounted, states: string[]): void {
  for (let index = states.length - 2; index >= 0; index -= 1) {
    undo(editor)
    assert.equal(last(), states[index], `undo to state ${index}`)
  }
  for (let index = 1; index < states.length; index += 1) {
    redo(editor)
    assert.equal(last(), states[index], `redo to state ${index}`)
  }
}

test('placing the photo again rejoins the paragraph split at its former place', async () => {
  const mounted = await mountPlaced(THREE_LINES, [1, 'one'])
  assert.equal(mounted.last(), SPLIT_AFTER_ONE)

  caretAfter(mounted.editor, 'two')
  pressPhoto('Поставити тут: фото 1')

  assert.equal(mounted.last(), SPLIT_AFTER_TWO)
  assertHistory(mounted, [THREE_LINES, SPLIT_AFTER_ONE, SPLIT_AFTER_TWO])
})

test('«Прибрати з тексту» rejoins the paragraph split for the photo', async () => {
  const mounted = await mountPlaced(THREE_LINES, [1, 'one'])

  pressPhoto('Прибрати з тексту: фото 1')

  assert.equal(mounted.last(), THREE_LINES)
  assertHistory(mounted, [THREE_LINES, SPLIT_AFTER_ONE, THREE_LINES])
})

test('removing a photo placed twice leaves the original paragraph', async () => {
  const mounted = await mountPlaced(THREE_LINES, [1, 'one'], [1, 'two'])

  pressPhoto('Прибрати з тексту: фото 1')

  assert.equal(mounted.last(), THREE_LINES)
  assertHistory(mounted, [THREE_LINES, SPLIT_AFTER_ONE, SPLIT_AFTER_TWO, THREE_LINES])
})

test('Backspace at the start of the second part removes the marker and rejoins the paragraph', async () => {
  const mounted = await mountPlaced(THREE_LINES, [1, 'one'])
  caretBefore(mounted.editor, 'two')

  const event = pressKey(mounted.editor, 'Backspace')

  assert.equal(event.defaultPrevented, true)
  assert.equal(mounted.last(), THREE_LINES)
  assertHistory(mounted, [THREE_LINES, SPLIT_AFTER_ONE, THREE_LINES])
})

test('dragging the photo away rejoins the paragraph split for it', async () => {
  const mounted = await mountPlaced(THREE_LINES, [1, 'one'])
  const { editor, last } = mounted
  stubRect(editor, 0, 400)
  let top = 0
  for (const [index, height] of [100, 30, 200].entries()) {
    stubRect(editor.children[index], top, height)
    top += height
  }

  dragEvent(editor.querySelector('figure[data-photo="1"]')!, 'dragstart')
  dragEvent(editor, 'drop', 500)

  assert.equal(last(), `${THREE_LINES}${marker(1)}`)
  assertHistory(mounted, [THREE_LINES, SPLIT_AFTER_ONE, `${THREE_LINES}${marker(1)}`])
})

test('a paragraph split at a double line break gets both breaks back', async () => {
  const initial = '<p>one<br><br>two</p>'
  const mounted = await mountPlaced(initial, [1, 'one'])
  assert.equal(mounted.last(), `<p>one</p>${marker(1)}<p>two</p>`)

  pressPhoto('Прибрати з тексту: фото 1')

  assert.equal(mounted.last(), initial)
  assertHistory(mounted, [initial, `<p>one</p>${marker(1)}<p>two</p>`, initial])
})

test('a paragraph with two photos at its split rejoins only when the second one leaves', async () => {
  const initial = '<p>one<br>two</p>'
  const single = `<p>one</p>${marker(1)}<p>two</p>`
  const both = `<p>one</p>${marker(2)}${marker(1)}<p>two</p>`
  const second = `<p>one</p>${marker(2)}<p>two</p>`
  const mounted = await mountPlaced(initial, [1, 'one'], [2, 'one'])
  assert.equal(mounted.last(), both)

  pressPhoto('Прибрати з тексту: фото 1')
  assert.equal(mounted.last(), second)
  pressPhoto('Прибрати з тексту: фото 2')
  assert.equal(mounted.last(), initial)

  assertHistory(mounted, [initial, single, both, second, initial])
})

test('paragraphs that were separate from the start are never joined', async () => {
  const separate = '<p>one</p><p>two</p>'
  const between = `<p>one</p>${marker(1)}<p>two</p>`
  const loaded = await mountEditor(between, { photos: PHOTOS })
  pressPhoto('Прибрати з тексту: фото 1')
  assert.equal(loaded.last(), separate)
  await unmount()

  const placed = await mountPlaced(separate, [1, 'one'])
  assert.equal(placed.last(), between)
  pressPhoto('Прибрати з тексту: фото 1')
  assert.equal(placed.last(), separate)
})

// --- Enter and paste around a split paragraph ---

// pressEnter splits the paragraph at the caret the way Chrome does: the new one is a shallow clone,
// so it gets every attribute the old one has once beforeinput was handled.
function pressEnter(editor: HTMLElement): void {
  if (inputEvent(editor, 'beforeinput', 'insertParagraph').defaultPrevented) return
  act(() => {
    const selection = window.getSelection()!
    const range = selection.getRangeAt(0)
    let block = range.startContainer as Element
    while (block.parentElement !== editor) block = block.parentNode as Element
    const tail = document.createRange()
    tail.selectNodeContents(block)
    tail.setStart(range.startContainer, range.startOffset)
    const next = block.cloneNode(false) as Element
    next.append(tail.extractContents())
    block.after(next)
    for (const part of [block, next]) {
      if (!part.textContent && !part.querySelector('br')) part.replaceChildren(document.createElement('br'))
    }
    range.setStart(next, 0)
    range.collapse(true)
    selection.removeAllRanges()
    selection.addRange(range)
  })
  inputEvent(editor, 'input', 'insertParagraph')
}

const TWO_LINES = '<p>one<br>two</p>'

test('a paragraph the author started below a split one stays apart when the photo moves and leaves', async () => {
  const { editor, last } = await mountPlaced(TWO_LINES, [1, 'one'])
  caretAfter(editor, 'two')
  pressEnter(editor)
  typeNatively(editor, 'new')
  assert.equal(last(), `<p>one</p>${marker(1)}<p>two</p><p>new</p>`)

  caretBefore(editor, 'new')
  pressPhoto('Поставити тут: фото 1')
  assert.equal(last(), `<p>one</p><p>two</p>${marker(1)}<p>new</p>`)
  pressPhoto('Прибрати з тексту: фото 1')

  assert.equal(last(), '<p>one</p><p>two</p><p>new</p>')
})

test('a paragraph the author started above the photo stays apart when the photo leaves', async () => {
  const { editor, last } = await mountPlaced(TWO_LINES, [1, 'one'])
  caretAfter(editor, 'one')
  pressEnter(editor)
  typeNatively(editor, 'new')
  assert.equal(last(), `<p>one</p><p>new</p>${marker(1)}<p>two</p>`)

  pressPhoto('Прибрати з тексту: фото 1')

  assert.equal(last(), '<p>one</p><p>new</p><p>two</p>')
})

test('lines pasted into a split paragraph are not joined when the photo leaves', async () => {
  const { editor, last } = await mountPlaced(TWO_LINES, [1, 'one'])
  caretAfter(editor, 'two')
  paste(editor, 'A\nB', '')
  assert.equal(last(), `<p>one</p>${marker(1)}<p>two</p><p>A</p><p>B</p>`)

  pressPhoto('Прибрати з тексту: фото 1')

  assert.equal(last(), '<p>one</p><p>two</p><p>A</p><p>B</p>')
})

test('after Enter is undone the photo leaves the original paragraph', async () => {
  const { editor, last } = await mountPlaced(TWO_LINES, [1, 'one'])
  caretAfter(editor, 'two')
  pressEnter(editor)
  undo(editor)
  assert.equal(last(), `<p>one</p>${marker(1)}<p>two</p>`)

  pressPhoto('Прибрати з тексту: фото 1')

  assert.equal(last(), TWO_LINES)
})

// --- Headings and a triple click ---

/** selectRange selects between two boundary points, the way the mouse does. */
function selectRange(editor: HTMLElement, start: Node, startOffset: number, end: Node, endOffset: number): void {
  act(() => {
    const range = document.createRange()
    range.setStart(start, startOffset)
    range.setEnd(end, endOffset)
    const selection = window.getSelection()!
    selection.removeAllRanges()
    selection.addRange(range)
    document.dispatchEvent(new window.Event('selectionchange'))
    editor.dispatchEvent(new window.MouseEvent('mouseup', { bubbles: true }))
  })
}

for (const [name, initial, expected] of [
  ['makes a heading of', '<p>one</p><p>two</p>', '<h2>one</h2><p>two</p>'],
  ['takes the heading off', '<h2>one</h2><p>two</p>', '<p>one</p><p>two</p>'],
] as const) {
  test(`H2 after a triple click ${name} the first paragraph only`, async () => {
    const { editor, last } = await mountEditor(initial)
    selectRange(editor, editor.children[0].firstChild!, 0, editor.children[1], 0)

    press('Заголовок 2')

    assert.equal(last(), expected)
  })
}

test('H2 on a selection over the text of two paragraphs changes both, separately', async () => {
  const { editor, last } = await mountEditor('<p>one</p><p>two</p>')
  selectRange(editor, editor.children[0].firstChild!, 1, editor.children[1].firstChild!, 1)

  press('Заголовок 2')

  assert.equal(last(), '<h2>one</h2><h2>two</h2>')
})

// --- Where the caret is left next to a marker ---

test('a second Backspace in the line under a photo removes only the marker', async () => {
  const { editor, last } = await mountEditor(`<p>one</p>${marker(1)}<p>two</p>`, { photos: PHOTOS })
  setEditorHtml(editor, `<p>one</p>${marker(1)}<p><br></p><p>two</p>`)
  caretIn(editor.querySelectorAll('p')[1])

  const first = pressKey(editor, 'Backspace')

  assert.equal(first.defaultPrevented, true)
  assert.deepEqual(blockTags(editor), ['P', 'FIGURE', 'P'], editor.innerHTML)

  const second = pressKey(editor, 'Backspace')

  assert.equal(second.defaultPrevented, true, 'the browser would take the photo and join the words')
  assert.equal(last(), '<p>one</p><p>two</p>')
})

test('after a clicked photo is deleted the caret is in the text of the next paragraph', async () => {
  const { editor, last } = await mountEditor(`<p>one</p>${marker(1)}<p>two</p>`, { photos: PHOTOS })
  click(editor.querySelector('figure[data-photo="1"]')!)

  pressKey(editor, 'Delete')

  assert.equal(last(), '<p>one</p><p>two</p>')
  const range = window.getSelection()!.getRangeAt(0)
  const next = editor.children[1]
  assert.equal(range.collapsed, true)
  assert.ok(next.contains(range.startContainer), `the caret is not in «two»: ${range.startContainer.nodeName}`)
  const before = document.createRange()
  before.setStart(next, 0)
  before.setEnd(range.startContainer, range.startOffset)
  assert.equal(before.toString(), '')
})

for (const [key, offset] of [
  ['Backspace', 2],
  ['Delete', 1],
] as const) {
  test(`${key} with the caret on the editor itself next to a marker removes only the marker`, async () => {
    const { editor, last } = await mountEditor(`<p>one</p>${marker(1)}<p>two</p>`, { photos: PHOTOS })
    selectRange(editor, editor, offset, editor, offset)

    const event = pressKey(editor, key)

    assert.equal(event.defaultPrevented, true)
    assert.equal(last(), '<p>one</p><p>two</p>')
  })
}

test('Delete at the end of a paragraph with a placeholder <br> removes the marker after it', async () => {
  const { editor, last } = await mountEditor(`<p>a</p>${marker(1)}<p>b</p>`, { photos: PHOTOS })
  setEditorHtml(editor, `<p>a<br></p>${marker(1)}<p>b</p>`)
  caretAfter(editor, 'a')

  const event = pressKey(editor, 'Delete')

  assert.equal(event.defaultPrevented, true)
  assert.equal(last(), '<p>a</p><p>b</p>')
})

for (const [name, between, photos] of [
  ['', '', undefined],
  [', keeping the photo between them', marker(1), PHOTOS],
] as const) {
  test(`«Цитата» after a triple click quotes the first paragraph only${name}`, async () => {
    const { editor, last } = await mountEditor(`<p>one</p>${between}<p>two</p>`, { photos: photos && [...photos] })
    selectRange(editor, editor.firstElementChild!.firstChild!, 0, editor.lastElementChild!, 0)

    press('Цитата')

    assert.equal(last(), `<p><q>«one»</q></p>${between}<p>two</p>`)
  })
}

function clickWithDetail(element: Element, detail: number): void {
  act(() => {
    element.dispatchEvent(new window.MouseEvent('click', { bubbles: true, cancelable: true, detail }))
  })
}

for (const [name, detail, selected] of [
  ['a triple click with a collapsed selection selects the whole paragraph', 3, 'one two'],
  ['a single click leaves the collapsed selection alone', 1, ''],
] as const) {
  test(name, async () => {
    const { editor, changes } = await mountEditor(`<p>one two</p>${marker(1)}<p>three</p>`, { photos: PHOTOS })
    caretAfter(editor, 'one')
    const paragraph = editor.querySelector('p')!

    clickWithDetail(paragraph, detail)

    const selection = window.getSelection()!
    assert.equal(selection.toString(), selected)
    assert.equal(selection.isCollapsed, selected === '')
    const range = selection.getRangeAt(0)
    assert.ok(paragraph.contains(range.startContainer) && paragraph.contains(range.endContainer))
    if (!selected) assert.equal(range.startOffset, 'one'.length, 'the caret must not move')
    assert.deepEqual(changes, [])
  })
}

test('a triple click keeps a selection that is not collapsed', async () => {
  const { editor } = await mountEditor('<p>one two</p>')
  selectText(editor, 'two')

  clickWithDetail(editor.querySelector('p')!, 3)

  assert.equal(window.getSelection()!.toString(), 'two')
})

// --- Telegram posts ---

const POST = 'mandat_ua/1969'
const POST_LINK = `https://t.me/${POST}`
const tg = (post: string) => `<figure data-telegram="${post}"></figure>`

const telegramPanel = () => document.querySelector<HTMLElement>('[role="group"][aria-label="Допис Telegram"]')

function telegramInput(): HTMLInputElement {
  if (!telegramPanel()) press('Telegram')
  const input = telegramPanel()?.querySelector<HTMLInputElement>('input[aria-label="Посилання на допис Telegram"]')
  assert.ok(input, `expected the post link input in:\n${document.body.innerHTML}`)
  return input
}

// typePostLink fills the input and drops the document selection, as a browser does on focus moving there.
function typePostLink(link: string): HTMLInputElement {
  const input = telegramInput()
  act(() => {
    input.focus()
    window.getSelection()!.removeAllRanges()
    document.dispatchEvent(new window.Event('selectionchange'))
  })
  changeInput(input, link)
  return input
}

function insertPost(link: string): void {
  typePostLink(link)
  click(buttonByText('Вставити'))
}

function postButton(label: string): HTMLButtonElement {
  if (!telegramPanel()) press('Telegram')
  const button = document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)
  assert.ok(button, `expected the «${label}» button in:\n${telegramPanel()?.outerHTML}`)
  return button
}

function postFigure(editor: HTMLElement, post = POST): HTMLElement {
  const figure = editor.querySelector<HTMLElement>(`figure[data-telegram="${post}"]`)
  assert.ok(figure, `expected the marker of ${post} in ${editor.innerHTML}`)
  return figure
}

test('RichTextEditor without photos has no «Telegram» button', async () => {
  await mountEditor('<p>a</p>')
  assert.equal(document.querySelector('[role="toolbar"] button[aria-label="Telegram"]'), null)
  await unmount()

  await mountEditor('<p>a</p>', { photos: [] })
  assert.equal(tool('Telegram').type, 'button')
})

test('«Telegram» opens and closes the panel and tells so, and Escape closes it', async () => {
  const { changes } = await mountEditor('<p>a</p>', { photos: PHOTOS })
  assert.equal(tool('Telegram').getAttribute('aria-expanded'), 'false')
  assert.equal(telegramPanel(), null)

  press('Telegram')
  assert.equal(tool('Telegram').getAttribute('aria-expanded'), 'true')
  assert.ok(telegramPanel(), 'the panel is open')

  press('Telegram')
  assert.equal(tool('Telegram').getAttribute('aria-expanded'), 'false')
  assert.equal(telegramPanel(), null)

  pressKey(telegramInput(), 'Escape')
  assert.equal(telegramPanel(), null)
  assert.deepEqual(changes, [])
})

for (const [name, initial, caret, expected] of [
  ['after the block with the caret', '<p>a</p><p>b</p>', 'a', `<p>a</p>${tg(POST)}<p>b</p>`],
  ['after the line with the caret', '<p>one<br>two</p>', 'one', `<p>one</p>${tg(POST)}<p>two</p>`],
] as const) {
  for (const way of ['«Вставити»', 'Enter'] as const) {
    test(`${way} puts the post ${name}, empties the input and keeps the panel open`, async () => {
      const { editor, last, changes } = await mountEditor(initial, { photos: PHOTOS })
      caretAfter(editor, caret)

      if (way === 'Enter') {
        const event = pressKey(typePostLink(POST_LINK), 'Enter')
        assert.equal(event.defaultPrevented, true, 'Enter must not submit the form')
      } else {
        insertPost(POST_LINK)
      }

      assert.equal(last(), expected)
      assert.equal(changes.length, 1)
      postFigure(editor)
      assert.equal(telegramInput().value, '')
      assert.equal(telegramPanel()?.querySelector('[role="alert"]') ?? null, null)
    })
  }
}

test('removing a post put between two lines joins their paragraph again', async () => {
  const { editor, last } = await mountEditor('<p>one<br>two</p>', { photos: PHOTOS })
  caretAfter(editor, 'one')
  insertPost(`t.me/Mandat_UA/1969`)
  assert.equal(last(), `<p>one</p>${tg(POST)}<p>two</p>`)

  click(postButton(`Прибрати з тексту: допис ${POST}`))

  assert.equal(last(), '<p>one<br>two</p>')
})

test('a wrong link shows an alert and changes nothing', async () => {
  const { editor, changes } = await mountEditor('<p>a</p>', { photos: PHOTOS })
  const before = editor.innerHTML

  insertPost('https://t.me/mandat_ua')

  assert.ok(telegramPanel()?.querySelector('[role="alert"]'), `expected an alert in:\n${document.body.innerHTML}`)
  assert.equal(editor.innerHTML, before)
  assert.deepEqual(changes, [])
})

test('inserting a post that is already in the text moves it, as one undo step', async () => {
  const initial = `${tg(POST)}<p>a</p><p>b</p>`
  const { editor, last } = await mountEditor(initial, { photos: PHOTOS })
  caretAfter(editor, 'b')

  insertPost(`t.me/s/${POST}`)

  assert.equal(last(), `<p>a</p><p>b</p>${tg(POST)}`)
  assert.equal(editor.querySelectorAll('figure[data-telegram]').length, 1)
  undo(editor)
  assert.equal(last(), initial)
})

test('an insertion is undone and redone', async () => {
  const { editor, last } = await mountEditor('<p>a</p><p>b</p>', { photos: PHOTOS })
  caretAfter(editor, 'a')
  insertPost(POST_LINK)

  undo(editor)
  assert.equal(last(), '<p>a</p><p>b</p>')
  assert.equal(editor.querySelector('figure'), null)

  redo(editor)
  assert.equal(last(), `<p>a</p>${tg(POST)}<p>b</p>`)
  assert.equal(postFigure(editor).querySelector('figcaption')?.textContent, `Telegram · t.me/${POST}`)
})

test('a Telegram marker is a labelled block that is not editable', async () => {
  const { editor } = await mountEditor(`<p>a</p>${tg(POST)}<p>b</p>`, { photos: PHOTOS })
  const figure = postFigure(editor)

  assert.equal(figure.getAttribute('contenteditable'), 'false')
  assert.equal(figure.getAttribute('draggable'), 'true')
  assert.equal(figure.querySelector('figcaption')?.textContent, `Telegram · t.me/${POST}`)
})

for (const [action, expected] of [
  ['Вище', `${tg(POST)}<p>a</p><p>b</p>`],
  ['Нижче', `<p>a</p><p>b</p>${tg(POST)}`],
  ['Прибрати з тексту', '<p>a</p><p>b</p>'],
] as const) {
  test(`«${action}» changes the place of the post as one undo step`, async () => {
    const initial = `<p>a</p>${tg(POST)}<p>b</p>`
    const { editor, last } = await mountEditor(initial, { photos: PHOTOS })

    click(postButton(`${action}: допис ${POST}`))

    assert.equal(last(), expected)
    undo(editor)
    assert.equal(last(), initial)
  })
}

test('dragging a post drops it between the nearest blocks, as one undo step', async () => {
  const initial = `<p>a</p>${tg(POST)}<p>b</p><p>c</p>`
  const { editor, changes, last } = await mountEditor(initial, { photos: PHOTOS })
  const figure = postFigure(editor)
  stubRect(editor, 0, 400)
  let top = 0
  for (const [index, height] of [100, 30, 200, 40].entries()) {
    stubRect(editor.children[index], top, height)
    top += height
  }

  dragEvent(figure, 'dragstart')
  assert.equal(dragEvent(editor, 'dragover', 500).defaultPrevented, true, 'the editor must accept the drop')
  dragEvent(editor, 'drop', 500)

  assert.equal(last(), `<p>a</p><p>b</p><p>c</p>${tg(POST)}`)
  assert.equal(changes.length, 1)
  undo(editor)
  assert.equal(last(), initial)
})

for (const [name, remove] of [
  ['Backspace at the start of the next paragraph', (editor: HTMLElement) => {
    caretBefore(editor, 'two')
    pressKey(editor, 'Backspace')
  }],
  ['Delete at the end of the previous paragraph', (editor: HTMLElement) => {
    caretAfter(editor, 'one')
    pressKey(editor, 'Delete')
  }],
  ['Delete after a click on the post', (editor: HTMLElement) => {
    click(postFigure(editor))
    pressKey(editor, 'Delete')
  }],
] as const) {
  test(`${name} removes only the post, as one undo step`, async () => {
    const initial = `<p>one</p>${tg(POST)}<p>two</p>`
    const { editor, last } = await mountEditor(initial, { photos: PHOTOS })
    postFigure(editor)

    remove(editor)

    assert.equal(last(), '<p>one</p><p>two</p>')
    undo(editor)
    assert.equal(last(), initial)
  })
}

test('a photo and a post side by side are moved and removed each on its own', async () => {
  const { editor, last } = await mountEditor(`<p>a</p>${marker(1)}${tg(POST)}<p>b</p>`, { photos: PHOTOS })
  assert.match(editor.querySelector('figure[data-photo="1"] figcaption')?.textContent ?? '', /^Фото 1/)
  assert.equal(postFigure(editor).querySelector('figcaption')?.textContent, `Telegram · t.me/${POST}`)
  assert.equal(postFigure(editor).querySelector('img'), null)

  pressPhoto('Нижче: фото 1')
  assert.equal(last(), `<p>a</p>${tg(POST)}${marker(1)}<p>b</p>`)

  click(postButton(`Нижче: допис ${POST}`))
  assert.equal(last(), `<p>a</p>${marker(1)}${tg(POST)}<p>b</p>`)

  click(postButton(`Прибрати з тексту: допис ${POST}`))
  assert.equal(last(), `<p>a</p>${marker(1)}<p>b</p>`)
})

test('«Цитата» around a post keeps it between the two quote parts', async () => {
  const { editor, last } = await mountEditor(`<p>a</p>${tg(POST)}<p>b</p>`, { photos: PHOTOS })
  const [first, second] = Array.from(editor.querySelectorAll('p'), (p) => p.firstChild!)
  selectAcross(editor, first, second)
  press('Цитата')

  assert.equal(last(), `<p><q>«a</q></p>${tg(POST)}<p><q>b»</q></p>`)
})

test('NewsEditorDialog inserts a post without saving or closing, and not into a translation', async () => {
  const Dialog = await loadDialog()
  const saved: NewsFormValues[] = []
  let closed = 0
  render(
    <Dialog
      article={makeArticle({ text: '<p>a</p>' })}
      onClose={() => (closed += 1)}
      onSave={(values) => saved.push(values)}
    />,
  )
  await settle()
  caretAfter(byId('news-text'), 'a')

  const input = typePostLink(POST_LINK)
  assert.equal(pressKey(input, 'Enter').defaultPrevented, true)
  assert.equal(saved.length, 0)
  pressKey(telegramInput(), 'Escape')
  assert.equal(telegramPanel(), null)
  assert.equal(closed, 0, 'Escape in the panel must not close the dialog')

  submitForm()
  assert.equal(saved[0].text, `<p>a</p>${tg(POST)}`)

  const tab = Array.from(document.querySelectorAll('[role="tab"]')).find((t) => t.textContent?.trim() === LANG_LABELS.ru)
  assert.ok(tab, `expected the ${LANG_LABELS.ru} tab in:\n${document.body.innerHTML}`)
  click(tab)
  await settle()
  byId('translation-ru-text')
  assert.equal(document.querySelector('[role="toolbar"] button[aria-label="Telegram"]'), null)
})
