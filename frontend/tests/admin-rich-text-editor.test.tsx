import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'

import { act, useState } from 'react'
import type { ComponentType } from 'react'

import type { AdminNews, NewsFormValues } from '../src/types'
import {
  buttonByText,
  byId,
  caretAfter,
  caretAtEnd,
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
