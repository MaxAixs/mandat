// Uploading photos into the image archive: the API call and the upload list of ImageArchive.
import { after, afterEach, before, beforeEach, test } from 'node:test'
import assert from 'node:assert/strict'
import { File } from 'node:buffer'

import { act } from 'react'
import type { ComponentType } from 'react'

import type { ArchiveImage } from '../src/types'
import { byId, changeInput, click, pressKey, render, settle, setupDom, teardownDom, unmount } from './testdata/editor-dom'
import { FakeXHR, installFakeXhr, only, requests } from './testdata/upload-fakes'

type AddArchiveImage = (
  source: globalThis.File | string,
  credits: { caption: string; author: string },
  onProgress?: (fraction: number) => void,
  signal?: AbortSignal,
) => Promise<unknown>

const SERVER_WARNING =
  'Хмарне сховище недоступне. Фото збережено на сервері сайту, у хмару воно перейде автоматично.'
const SERVER_ERROR = 'Не вдалося зберегти фото.'
const CDN = 'https://cdn.example.com'

// 'upload' goes through string so that the missing kind is not a type error.
const UPLOADED: ArchiveImage = {
  url: `${CDN}/archive/0123456789abcdef0123456789abcdef.webp`,
  kind: 'upload' as string as ArchiveImage['kind'],
  caption: '',
  author: 'Олена',
  news_slug: '',
  news_title: '',
  news_created_at: '2026-12-23T09:30:00Z',
}
const PHOTO: ArchiveImage = {
  url: `${CDN}/images/pro-kota-12345678.webp`,
  kind: 'image',
  caption: 'Кіт на даху',
  author: 'Олена',
  news_slug: 'pro-kota',
  news_title: 'Новина про кота',
  news_created_at: '2026-12-10T09:30:00Z',
}

const globals = globalThis as unknown as Record<string, unknown>
const originalFetch = globalThis.fetch
const originalXhr = globals.XMLHttpRequest

let ImageArchive: ComponentType<{ onPick?: (image: ArchiveImage) => void }>
let listRequests: URL[] = []
let pages: ArchiveImage[][] = []
// What a search finds; the list without a query answers from pages.
let matches: ArchiveImage[] | null = null

before(async () => {
  await setupDom()
  ImageArchive = (await import('../src/components/admin/ImageArchive')).default
})

beforeEach(() => {
  installFakeXhr()
  listRequests = []
  pages = [[PHOTO]]
  matches = null
  globalThis.fetch = async (input) => {
    const url = new URL(String(input), 'http://localhost')
    assert.equal(url.pathname, '/api/admin/images', `unexpected request ${url}`)
    listRequests.push(url)
    const page = Number(url.searchParams.get('page'))
    return new Response(
      JSON.stringify({
        items: (url.searchParams.has('q') && matches) || (pages[page - 1] ?? []),
        page,
        limit: 24,
        has_more: page < pages.length,
      }),
    )
  }
})

afterEach(async () => {
  await unmount()
})

after(async () => {
  globalThis.fetch = originalFetch
  globals.XMLHttpRequest = originalXhr
  await teardownDom()
})

// The variable path keeps RED a runtime failure instead of a type error.
async function loadAddArchiveImage(): Promise<AddArchiveImage> {
  const modulePath: string = '../src/api/news'
  const found = ((await import(modulePath)) as { addArchiveImage?: AddArchiveImage }).addArchiveImage
  assert.equal(typeof found, 'function', 'addArchiveImage must be exported from src/api/news')
  return found!
}

function photo(name = 'photo.jpg', type = 'image/jpeg', content: string | Uint8Array = 'bytes'): globalThis.File {
  return new File([content], name, { type }) as unknown as globalThis.File
}

const field = (xhr: FakeXHR, name: string) => String((xhr.body as FormData).get(name))
const sentName = (xhr: FakeXHR) => ((xhr.body as FormData).get('file') as unknown as { name: string }).name

async function step(action: () => void): Promise<void> {
  act(action)
  await settle()
}

async function mount(onPick?: (image: ArchiveImage) => void): Promise<void> {
  render(<ImageArchive onPick={onPick} />)
  await settle()
}

function button(label: string): HTMLButtonElement {
  const found = Array.from(document.querySelectorAll('button')).find(
    (b) => (b.getAttribute('aria-label') ?? b.textContent?.trim()) === label,
  )
  assert.ok(found, `expected a «${label}» button in:\n${document.body.innerHTML}`)
  return found
}

function input(label: string): HTMLInputElement {
  const found = document.querySelector<HTMLInputElement>(`input[aria-label="${label}"]`)
  assert.ok(found, `expected an input «${label}» in:\n${document.body.innerHTML}`)
  return found
}

async function choose(...files: globalThis.File[]): Promise<void> {
  const chooser = input('Файли зображень')
  Object.defineProperty(chooser, 'files', { configurable: true, value: files })
  await step(() => {
    chooser.dispatchEvent(new window.Event('change', { bubbles: true }))
  })
}

const rows = () => Array.from(document.querySelectorAll('ul[aria-label="Нові зображення"] > li'))

function row(name: string): Element {
  const found = rows().find((item) => item.querySelector(`[aria-label="Прибрати: ${name}"]`))
  assert.ok(found, `expected ${name} in the upload list:\n${document.body.innerHTML}`)
  return found
}

const searchBox = () => byId<HTMLInputElement>('image-archive-search')

// debounce waits until a changed search has asked the server.
async function debounce(): Promise<void> {
  await act(() => new Promise<void>((resolve) => setTimeout(resolve, 450)))
  await settle()
}

async function search(value: string): Promise<void> {
  changeInput(searchBox(), value)
  await debounce()
  assert.equal(listRequests.at(-1)?.searchParams.get('q'), value || null)
}

const shown = () =>
  Array.from(document.querySelectorAll('ul[aria-label="Архів зображень"] > li img'), (img) => img.getAttribute('src'))

const addedStatuses = () => statuses().filter((status) => status?.startsWith('Додано зображень'))

const text = () => document.body.textContent ?? ''
const statuses = () => Array.from(document.querySelectorAll('[role="status"]'), (node) => node.textContent?.trim())

async function upload(): Promise<void> {
  click(button('Завантажити в архів'))
  await settle()
}

// running returns the newest upload request, checking how many were made so far.
function running(count: number): FakeXHR {
  assert.equal(requests('POST').length, count, `expected ${count} upload requests`)
  return requests('POST')[count - 1]
}

async function store(xhr: FakeXHR, storedOn: 'cloud' | 'server' = 'cloud'): Promise<void> {
  await step(() => xhr.respond(201, { ...UPLOADED, stored_on: storedOn }))
}

test('addArchiveImage_Success_PostsTheFormAndReportsProgress', async () => {
  const addArchiveImage = await loadAddArchiveImage()
  const progress: number[] = []

  const result = addArchiveImage(photo(), { caption: 'Кіт', author: 'Олена' }, (fraction) => progress.push(fraction))
  const xhr = only('POST')
  xhr.progress(1, 4)
  xhr.respond(201, { ...UPLOADED, stored_on: 'server' })

  assert.deepEqual(await result, { ...UPLOADED, stored_on: 'server' })
  assert.equal(xhr.url, '/api/admin/images')
  assert.equal(xhr.withCredentials, true)
  assert.equal(xhr.sent, true)
  assert.equal(sentName(xhr), 'photo.jpg')
  assert.equal(field(xhr, 'caption'), 'Кіт')
  assert.equal(field(xhr, 'author'), 'Олена')
  assert.deepEqual(progress, [0.25])
})

test('addArchiveImage_Failure_RejectsWithAMessage', async () => {
  const addArchiveImage = await loadAddArchiveImage()
  const cases = [
    { name: 'server message', status: 400, body: { error: { message: SERVER_ERROR } }, message: SERVER_ERROR, unauthorized: 0 },
    { name: 'not JSON', status: 502, body: '<html>Bad gateway</html>', message: 'Не вдалося завантажити файл (502).', unauthorized: 0 },
    { name: 'session expired', status: 401, body: { error: { message: 'Увійдіть.' } }, message: 'Увійдіть.', unauthorized: 1 },
  ]
  let unauthorized = 0
  const count = () => {
    unauthorized += 1
  }
  window.addEventListener('mandat:unauthorized', count)

  try {
    for (const { name, status, body, message, unauthorized: want } of cases) {
      installFakeXhr()
      unauthorized = 0
      const result = addArchiveImage(photo(), { caption: '', author: '' })
      only('POST').respond(status, body)

      await assert.rejects(result, { message }, name)
      assert.equal(unauthorized, want, name)
    }
  } finally {
    window.removeEventListener('mandat:unauthorized', count)
  }
})

test('addArchiveImage_Aborted_CancelsTheRequest', async () => {
  const addArchiveImage = await loadAddArchiveImage()
  const controller = new AbortController()

  const result = addArchiveImage(photo(), { caption: '', author: '' }, undefined, controller.signal)
  controller.abort()

  await assert.rejects(result, { message: 'Завантаження скасовано.' })
  assert.equal(only('POST').aborted, true)
})

test('ImageArchive_AddButton_OpensTheFileChooserInSectionAndPicker', async () => {
  for (const onPick of [undefined, () => {}]) {
    await unmount()
    await mount(onPick)
    const chooser = input('Файли зображень')
    let opened = 0
    chooser.addEventListener('click', () => {
      opened += 1
    })

    click(button('Додати зображення'))

    assert.equal(opened, 1)
    assert.equal(chooser.type, 'file')
    assert.equal(chooser.multiple, true)
    assert.deepEqual(chooser.accept.split(',').sort(), ['image/gif', 'image/jpeg', 'image/png', 'image/webp'])
  }
})

test('ImageArchive_ChosenFiles_AreListedAddedToAndRemoved', async () => {
  await mount()
  await choose(photo('a.jpg'))

  assert.match(row('a.jpg').textContent ?? '', /a\.jpg/)
  assert.match(row('a.jpg').querySelector('img')?.getAttribute('src') ?? '', /^blob:/)
  changeInput(input('Підпис: a.jpg'), 'Кіт')
  input('Автор: a.jpg')

  await choose(photo('b.png', 'image/png'))
  assert.equal(rows().length, 2)
  assert.equal(input('Підпис: a.jpg').value, 'Кіт')
  assert.equal(requests('POST').length, 0, 'choosing does not upload')

  click(button('Прибрати: a.jpg'))
  await settle()
  assert.equal(rows().length, 1)
  await upload()
  assert.equal(sentName(running(1)), 'b.png')
})

test('ImageArchive_InvalidFiles_ShowTheErrorAndAreNotSent', async () => {
  await mount()
  await choose(
    photo('notes.txt', 'text/plain'),
    photo('huge.jpg', 'image/jpeg', new Uint8Array(10 * 1024 * 1024 + 1)),
    photo('good.jpg'),
  )

  assert.match(row('notes.txt').textContent ?? '', /Підтримуються лише фото JPG, PNG, WebP або GIF\./)
  assert.match(row('huge.jpg').textContent ?? '', /Фото не може бути більшим за 10 МБ\./)
  await upload()
  assert.equal(sentName(running(1)), 'good.jpg')
  await store(running(1))
  assert.equal(requests('POST').length, 1)
})

test('ImageArchive_Upload_SendsOneByOneThenReloadsFromTheFirstPage', async () => {
  pages = [[PHOTO], [{ ...PHOTO, url: `${CDN}/images/older.webp` }]]
  await mount()
  click(button('Показати ще'))
  await settle()
  await choose(photo('a.jpg'), photo('b.jpg'))
  changeInput(input('Підпис: a.jpg'), '  Кіт  ')
  changeInput(input('Автор: a.jpg'), 'Олена')
  const listed = listRequests.length

  await upload()
  const first = running(1)
  assert.equal(sentName(first), 'a.jpg')
  assert.equal(field(first, 'caption').trim(), 'Кіт')
  assert.equal(field(first, 'author'), 'Олена')

  pages = [[UPLOADED, PHOTO]]
  await store(first)
  assert.equal(rows().length, 1, 'a stored photo leaves the list')
  assert.equal(sentName(running(2)), 'b.jpg')
  await store(running(2))

  assert.equal(rows().length, 0)
  assert.equal(listRequests.length, listed + 1, 'the archive reloads once')
  assert.equal(listRequests.at(-1)?.searchParams.get('page'), '1')
  assert.equal(document.querySelectorAll('ul[aria-label="Архів зображень"] > li').length, 2)
  assert.ok(statuses().includes('Додано зображень: 2'), `statuses: ${statuses().join(' | ')}`)
  assert.ok(!text().includes(SERVER_WARNING), 'no warning for the cloud')
})

test('ImageArchive_UploadWithASearch_ClearsItWithOneRequest', async () => {
  await mount()
  await search('пес')
  await choose(photo())
  await upload()
  const listed = listRequests.length

  await store(running(1))
  await debounce()

  assert.equal(searchBox().value, '')
  assert.deepEqual(
    listRequests.slice(listed).map((url) => [url.searchParams.get('page'), url.searchParams.get('q')]),
    [['1', null]],
  )
})

test('ImageArchive_SearchTouchedDuringAnUpload_EndsOnTheUnfilteredList', async () => {
  for (const next of ['', 'кіт']) {
    await unmount()
    installFakeXhr()
    pages = [[PHOTO]]
    matches = [{ ...PHOTO, url: `${CDN}/images/found.webp` }]
    await mount()
    await search('пес')
    await choose(photo())
    await upload()
    await search(next)

    pages = [[UPLOADED, PHOTO]]
    await store(running(1))
    await debounce()

    const name = `search changed to «${next}»`
    assert.equal(searchBox().value, '', name)
    assert.equal(listRequests.at(-1)?.searchParams.get('q'), null, name)
    assert.equal(listRequests.at(-1)?.searchParams.get('page'), '1', name)
    assert.deepEqual(shown(), [UPLOADED.url, PHOTO.url], name)
  }
})

test('ImageArchive_FailedFile_StaysWithItsErrorAndIsSentAgainAlone', async () => {
  await mount()
  await choose(photo('bad.jpg'), photo('good.jpg'))
  await upload()

  await step(() => running(1).respond(500, { error: { message: SERVER_ERROR } }))
  assert.equal(sentName(running(2)), 'good.jpg', 'a failure does not stop the others')
  await store(running(2))

  assert.equal(rows().length, 1)
  assert.ok(row('bad.jpg').textContent?.includes(SERVER_ERROR))
  assert.ok(statuses().includes('Додано зображень: 1'), `statuses: ${statuses().join(' | ')}`)

  await upload()
  assert.equal(sentName(running(3)), 'bad.jpg')
  await store(running(3))
  assert.equal(rows().length, 0)
  assert.equal(requests('POST').length, 3)
})

test('ImageArchive_KeptOnTheServer_Warns', async () => {
  await mount()
  await choose(photo())
  await upload()

  await store(running(1), 'server')

  assert.ok(text().includes(SERVER_WARNING), text())
})

test('ImageArchive_CancelOrUnmount_StopsTheRunningUpload', async () => {
  for (const name of ['cancel', 'unmount']) {
    await unmount()
    installFakeXhr()
    await mount()
    await choose(photo('a.jpg'), photo('b.jpg'))
    await upload()
    const xhr = running(1)

    if (name === 'cancel') {
      click(button('Скасувати'))
      await settle()
      assert.equal(rows().length, 0, name)
    } else {
      await unmount()
      await settle()
    }

    assert.equal(xhr.aborted, true, name)
    assert.equal(requests('POST').length, 1, `${name}: the next file is not sent`)
  }
})

test('ImageArchive_UnmountAfterAStoredFile_DoesNotReload', async () => {
  await mount()
  await choose(photo('a.jpg'), photo('b.jpg'))
  await upload()
  await store(running(1))
  const second = running(2)
  const listed = listRequests.length

  await unmount()
  await settle()

  assert.equal(second.aborted, true)
  assert.equal(listRequests.length, listed)
})

test('ImageArchive_NextUpload_DropsThePreviousStatus', async () => {
  await mount()
  await choose(photo('a.jpg'))
  await upload()
  await store(running(1))
  assert.deepEqual(addedStatuses(), ['Додано зображень: 1'])

  await choose(photo('bad.jpg'))
  await upload()
  assert.deepEqual(addedStatuses(), [], 'while the next batch runs')
  await step(() => running(2).respond(500, { error: { message: SERVER_ERROR } }))

  assert.deepEqual(addedStatuses(), [], 'after the next batch failed')
})

test('ImageArchive_UploadAfterCancel_SendsOnlyTheNewFile', async () => {
  await mount()
  await choose(photo('a.jpg'), photo('b.jpg'))
  await upload()
  click(button('Скасувати'))
  await settle()

  await choose(photo('c.jpg'))
  await upload()
  assert.equal(sentName(running(2)), 'c.jpg')
  await store(running(2))

  assert.equal(requests('POST').length, 2)
  assert.equal(rows().length, 0)
  assert.equal(button('Додати зображення').disabled, false)
  assert.deepEqual(addedStatuses(), ['Додано зображень: 1'])
})

test('ImageArchive_Previews_AreRevoked', async (t) => {
  const revoke = t.mock.method(URL, 'revokeObjectURL')
  const cases: { name: string; release: () => Promise<void> }[] = [
    { name: 'remove', release: () => step(() => click(button('Прибрати: a.jpg'))) },
    {
      name: 'success',
      release: async () => {
        await upload()
        await store(running(1))
      },
    },
    { name: 'cancel', release: () => step(() => click(button('Скасувати'))) },
    { name: 'unmount', release: unmount },
  ]

  for (const { name, release } of cases) {
    await unmount()
    installFakeXhr()
    await mount()
    await choose(photo('a.jpg'))
    const preview = row('a.jpg').querySelector('img')?.getAttribute('src') ?? ''
    assert.match(preview, /^blob:/, name)
    const revoked = () => revoke.mock.calls.some((call) => call.arguments[0] === preview)
    assert.equal(revoked(), false, `${name}: still shown`)

    await release()

    assert.equal(revoked(), true, name)
  }
})

test('ImageArchive_Thumbnail_IsShownOnlyForAcceptedImageTypes', async () => {
  await mount()
  await choose(photo('notes.txt', 'text/plain'), photo('shot.heic', 'image/heic'), photo('good.jpg'))

  assert.match(row('good.jpg').querySelector('img')?.getAttribute('src') ?? '', /^blob:/)
  for (const name of ['notes.txt', 'shot.heic']) {
    assert.equal(row(name).querySelector('img') === null, true, `${name}: no broken picture`)
  }
})

test('ImageArchive_UploadedPhoto_IsLabelledAndCanBePicked', async () => {
  pages = [[UPLOADED]]
  const picked: ArchiveImage[] = []
  await mount((image) => picked.push(image))

  const card = document.querySelector('ul[aria-label="Архів зображень"] > li')
  assert.ok(card)
  const date = new Intl.DateTimeFormat('uk-UA', { day: '2-digit', month: 'short', year: 'numeric' }).format(
    new Date(UPLOADED.news_created_at),
  )
  assert.ok(card.textContent?.includes('Завантажено'), card.textContent ?? '')
  assert.ok(card.textContent?.includes(date), card.textContent ?? '')
  assert.doesNotMatch(card.textContent ?? '', /·/, 'no separator left for the missing article title')
  assert.equal(card.querySelector('img')?.getAttribute('alt'), 'Зображення з архіву')
  button('Переглянути: Зображення з архіву')

  click(button('Вибрати'))
  assert.deepEqual(picked, [UPLOADED])
})

// --- Photos added by link ---

const LINK = 'https://elsewhere.example/photos/cat.jpg?size=large&v=2'
const OTHER_LINK = 'http://elsewhere.example/dog.png'
const LINK_INPUT = 'Посилання на зображення'
const ADD_LINK = 'Додати за посиланням'

const form = (xhr: FakeXHR) => xhr.body as FormData

async function addLink(value: string): Promise<void> {
  changeInput(input(LINK_INPUT), value)
  await step(() => button(ADD_LINK).click())
}

// pressEnter acts as the browser does: an unhandled Enter submits the input's form, if any.
async function pressEnter(element: HTMLInputElement): Promise<void> {
  const event = pressKey(element, 'Enter')
  if (!event.defaultPrevented && element.form) act(() => element.form!.requestSubmit())
  await settle()
}

test('addArchiveImage_Link_PostsTheURLField', async () => {
  const addArchiveImage = await loadAddArchiveImage()

  const result = addArchiveImage(LINK, { caption: 'Кіт', author: 'Олена' })
  const xhr = only('POST')
  xhr.respond(201, { ...UPLOADED, stored_on: 'cloud' })

  assert.deepEqual(await result, { ...UPLOADED, stored_on: 'cloud' })
  assert.equal(xhr.url, '/api/admin/images')
  assert.equal(xhr.withCredentials, true)
  assert.equal(form(xhr).get('url'), LINK)
  assert.equal(form(xhr).has('file'), false)
  assert.equal(field(xhr, 'caption'), 'Кіт')
  assert.equal(field(xhr, 'author'), 'Олена')
})

test('ImageArchive_Link_JoinsTheListWithoutSending', async () => {
  const cases = [
    { name: 'section, button', onPick: undefined, add: () => addLink(LINK) },
    { name: 'picker, button', onPick: () => {}, add: () => addLink(LINK) },
    { name: 'spaces around the link', onPick: undefined, add: () => addLink(`  ${LINK}  `) },
    {
      name: 'Enter',
      onPick: () => {},
      add: async () => {
        changeInput(input(LINK_INPUT), LINK)
        await pressEnter(input(LINK_INPUT))
      },
    },
  ]

  for (const { name, onPick, add } of cases) {
    await unmount()
    installFakeXhr()
    await mount(onPick)

    await add()

    assert.equal(rows().length, 1, name)
    assert.equal(row(LINK).querySelector('img')?.getAttribute('src'), LINK, name)
    assert.ok(row(LINK).textContent?.includes(LINK), `${name}: the link is the name`)
    input(`Підпис: ${LINK}`)
    input(`Автор: ${LINK}`)
    assert.equal(input(LINK_INPUT).value, '', name)
    assert.equal(requests('POST').length, 0, `${name}: adding does not upload`)
  }
})

test('ImageArchive_NotAWebLink_ShowsTheErrorAndKeepsTheText', async () => {
  for (const value of ['cat.jpg', '/media/cat.jpg', 'ftp://elsewhere.example/cat.jpg', 'javascript:alert(1)', 'https://']) {
    await unmount()
    await mount()

    await addLink(value)

    assert.equal(rows().length, 0, value)
    assert.equal(input(LINK_INPUT).value, value)
    const alerts = Array.from(document.querySelectorAll('[role="alert"]'), (node) => node.textContent ?? '')
    assert.ok(alerts.some((alert) => alert.includes('http')), `${value}: alerts ${alerts.join(' | ')}`)
    assert.equal(requests('POST').length, 0, value)
  }
})

test('ImageArchive_EmptyLink_DoesNothing', async () => {
  await mount()

  for (const value of ['', '   ']) {
    await addLink(value)
    await pressEnter(input(LINK_INPUT))

    assert.equal(rows().length, 0)
    assert.ok(!document.querySelector('[role="alert"]'), 'nothing to complain about')
  }
})

test('ImageArchive_FilesAndLinks_UploadOneByOne', async () => {
  await mount()
  await choose(photo('a.jpg'))
  await addLink(LINK)
  changeInput(input(`Підпис: ${LINK}`), 'Кіт')
  changeInput(input(`Автор: ${LINK}`), 'Олена')
  const listed = listRequests.length

  await upload()
  assert.equal(sentName(running(1)), 'a.jpg')
  assert.equal(form(running(1)).has('url'), false)
  await store(running(1))

  const second = running(2)
  assert.equal(form(second).get('url'), LINK)
  assert.equal(form(second).has('file'), false)
  assert.equal(field(second, 'caption'), 'Кіт')
  assert.equal(field(second, 'author'), 'Олена')
  await store(second)

  assert.equal(rows().length, 0)
  assert.equal(listRequests.length, listed + 1, 'the archive reloads once')
  assert.deepEqual(addedStatuses(), ['Додано зображень: 2'])
})

test('ImageArchive_RemovedLink_IsNotSent', async () => {
  await mount()
  await addLink(LINK)
  await addLink(OTHER_LINK)
  assert.equal(rows().length, 2)

  click(button(`Прибрати: ${LINK}`))
  await settle()
  await upload()

  assert.equal(rows().length, 1)
  assert.equal(form(running(1)).get('url'), OTHER_LINK)
})

test('ImageArchive_FailedLink_StaysWithTheServerMessage', async () => {
  await mount()
  await addLink(LINK)
  await upload()

  await step(() => running(1).respond(400, { error: { message: SERVER_ERROR } }))

  assert.equal(rows().length, 1)
  assert.ok(row(LINK).textContent?.includes(SERVER_ERROR))
  await upload()
  assert.equal(form(running(2)).get('url'), LINK, 'it can be sent again')
})

test('ImageArchive_BrokenLinkThumbnail_ShowsThePlaceholderAndCanStillBeSent', async () => {
  await mount()
  await choose(photo('notes.txt', 'text/plain'))
  await addLink(LINK)
  await addLink(OTHER_LINK)
  const placeholder = (name: string) => row(name).querySelector('svg.lucide-image-off')
  assert.ok(placeholder('notes.txt'), 'an unsupported file shows the placeholder')
  const image = row(LINK).querySelector('img')
  assert.ok(image, 'a link starts with its picture')

  await step(() => {
    image.dispatchEvent(new window.Event('error'))
  })

  assert.ok(!row(LINK).querySelector('img'), 'the broken picture is gone')
  assert.ok(placeholder(LINK), 'the placeholder takes its place')
  assert.ok(row(OTHER_LINK).querySelector('img'), 'other pictures stay')
  input(`Підпис: ${LINK}`)
  await upload()
  assert.equal(form(running(1)).get('url'), LINK)
})
