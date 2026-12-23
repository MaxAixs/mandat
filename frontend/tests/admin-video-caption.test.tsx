import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'

import type { ComponentType } from 'react'

import type { AdminNews, NewsFormValues, NewsTranslation, NewsVideo } from '../src/types'
import {
  buttonByText,
  byId,
  changeInput,
  click,
  render,
  settle,
  setupDom,
  submitForm,
  teardownDom,
  unmount,
} from './testdata/editor-dom'

type Article = AdminNews & { video_caption?: string }
type Saved = NewsFormValues & { video_caption?: string }

interface FieldProps {
  videoKey: string
  videoUrl: string
  currentVideo: NewsVideo | null
  upload: { status: 'idle' | 'uploading' | 'done' | 'error'; progress: number; fileName: string; error: string | null }
  videoCaption: string
  onCaptionChange: (value: string) => void
  captionError?: string
  onSelectFile: (file: File) => void
  onCancelUpload: () => void
  onLinkChange: (url: string) => void
  onRemove: () => void
}

interface DialogProps {
  article?: Article
  onClose: () => void
  onSave: (values: Saved) => void
}

interface PanelProps {
  article: Article
  lang: 'ru' | 'en'
  onArticleChange: (article: AdminNews) => void
}

async function loadField(): Promise<ComponentType<FieldProps>> {
  const modulePath: string = '../src/components/admin/NewsVideoField'
  return ((await import(modulePath)) as { default: ComponentType<FieldProps> }).default
}

async function loadDialog(): Promise<ComponentType<DialogProps>> {
  return (await import('../src/components/admin/NewsEditorDialog')).default as ComponentType<DialogProps>
}

async function loadPanel(): Promise<ComponentType<PanelProps>> {
  return (await import('../src/components/admin/NewsTranslationPanel')).default
}

const FILE_URL = 'https://cdn.example.com/videos/a.mp4'
const LINK = 'https://www.youtube.com/watch?v=AbC123dEfG_'
const originalFetch = globalThis.fetch

before(async () => {
  await setupDom()
})
afterEach(unmount)
after(async () => {
  globalThis.fetch = originalFetch
  await teardownDom()
})

const captionInput = () => document.getElementById('news-video-caption') as HTMLInputElement | null

async function renderField(overrides: Partial<FieldProps>): Promise<void> {
  const Field = await loadField()
  render(
    <Field
      videoKey=""
      videoUrl=""
      currentVideo={null}
      upload={{ status: 'idle', progress: 0, fileName: '', error: null }}
      videoCaption=""
      onCaptionChange={() => {}}
      onSelectFile={() => {}}
      onCancelUpload={() => {}}
      onLinkChange={() => {}}
      onRemove={() => {}}
      {...overrides}
    />,
  )
}

for (const [name, props] of [
  ['a finished upload', { videoKey: 'pending/videos/a.mp4', upload: { status: 'done', progress: 1, fileName: 'a.mp4', error: null } }],
  ['the current file', { videoUrl: FILE_URL, currentVideo: { kind: 'file', url: FILE_URL } }],
  ['a link', { videoUrl: LINK }],
] as Array<[string, Partial<FieldProps>]>) {
  test(`NewsVideoField shows the caption input for ${name}`, async () => {
    const changes: string[] = []
    await renderField({ ...props, videoCaption: 'Підпис', onCaptionChange: (value) => changes.push(value) })
    const input = byId<HTMLInputElement>('news-video-caption')

    assert.equal(input.value, 'Підпис')
    assert.equal(input.maxLength, 300)
    assert.equal(input.labels?.[0]?.textContent?.trim(), 'ПІДПИС ДО ВІДЕО')
    changeInput(input, 'Новий')
    assert.deepEqual(changes, ['Новий'])
  })
}

test('NewsVideoField hides the caption input without a video', async () => {
  await renderField({})
  assert.equal(captionInput(), null)
  await unmount()

  await renderField({ currentVideo: { kind: 'embed', url: LINK }, videoUrl: '' })
  assert.equal(captionInput(), null, 'a removed link leaves no video')
})

test('NewsVideoField shows the caption error', async () => {
  await renderField({ videoUrl: LINK, captionError: 'Задовгий підпис.' })

  assert.ok(document.body.textContent?.includes('Задовгий підпис.'))
})

function makeArticle(overrides: Partial<Article> = {}): Article {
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
    video: { kind: 'file', url: FILE_URL },
    video_caption: 'Старий підпис',
    views: 1,
    published_at: null,
    created_at: '2026-10-24T09:00:00Z',
    updated_at: '2026-10-25T11:35:00Z',
    ...overrides,
  }
}

async function mountDialog(article: Article): Promise<Saved[]> {
  const Dialog = await loadDialog()
  const saved: Saved[] = []
  globalThis.fetch = async () => new Response('{}', { status: 200 })
  render(<Dialog article={article} onClose={() => {}} onSave={(values) => saved.push(values)} />)
  return saved
}

test('NewsEditorDialog prefills and saves the video caption', async () => {
  const saved = await mountDialog(makeArticle())
  assert.equal(byId<HTMLInputElement>('news-video-caption').value, 'Старий підпис')

  changeInput(byId<HTMLInputElement>('news-video-caption'), 'Новий підпис')
  submitForm()

  assert.equal(saved[0]?.video_caption, 'Новий підпис')
})

test('removing the video in NewsEditorDialog clears its caption', async () => {
  const saved = await mountDialog(makeArticle())
  click(buttonByText('Видалити відео'))
  assert.equal(captionInput(), null)

  submitForm()
  assert.equal(saved[0]?.video_caption, '')

  click(buttonByText('Посилання'))
  changeInput(byId<HTMLInputElement>('news-video-url'), LINK)
  assert.equal(byId<HTMLInputElement>('news-video-caption').value, '', 'the old caption must not come back')
})

test('NewsEditorDialog submits an empty caption without a video', async () => {
  const saved = await mountDialog(makeArticle({ video: null }))
  submitForm()

  assert.equal(saved[0]?.video_caption, '')
})

function makeTranslation(videoCaption: string): NewsTranslation & { video_caption: string } {
  return {
    title: 'Заголовок',
    tab_title: '',
    description: '',
    text: '<p>Текст</p>',
    meta_description: '',
    tags: [],
    cover_caption: '',
    image_captions: [],
    video_caption: videoCaption,
    status: 'done',
    manual: false,
    error: '',
    updated_at: '2026-10-25T11:35:00Z',
  }
}

async function savePanel(article: Article, edit: () => void): Promise<{ video_caption?: string }> {
  const Panel = await loadPanel()
  let body: { video_caption?: string } | undefined
  globalThis.fetch = async (_input, init) => {
    body = JSON.parse(String(init?.body)) as { video_caption?: string }
    return new Response(JSON.stringify(article), { status: 200 })
  }
  render(<Panel article={article} lang="ru" onArticleChange={() => {}} />)
  edit()
  click(buttonByText('Зберегти переклад'))
  await settle()
  assert.ok(body, 'the translation must be saved')
  return body
}

test('NewsTranslationPanel edits the translated video caption', async () => {
  const article = makeArticle({ translations: { ru: makeTranslation('Старая подпись') } })
  const body = await savePanel(article, () => {
    const input = byId<HTMLInputElement>('translation-ru-video-caption')
    assert.equal(input.value, 'Старая подпись')
    changeInput(input, 'Новая подпись')
  })

  assert.equal(body.video_caption, 'Новая подпись')
})

test('NewsTranslationPanel has no caption input without a video', async () => {
  const article = makeArticle({ video: null, video_caption: '', translations: { ru: makeTranslation('') } })
  const body = await savePanel(article, () => {
    assert.equal(document.getElementById('translation-ru-video-caption'), null)
  })

  assert.equal(body.video_caption, '')
})
