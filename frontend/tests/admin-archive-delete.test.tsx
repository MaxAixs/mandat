// Deleting archive uploads: the API call, the confirmation in ImageArchive and the paging afterwards.
import { after, afterEach, before, beforeEach, test } from 'node:test'
import assert from 'node:assert/strict'
import { File } from 'node:buffer'

import { act } from 'react'
import type { ComponentType } from 'react'

import type { ArchiveImage } from '../src/types'
import { byId, changeInput, click, render, settle, setupDom, teardownDom, unmount } from './testdata/editor-dom'
import { installFakeXhr, only } from './testdata/upload-fakes'

const CDN = 'https://cdn.example.com'
const SERVER_ERROR = 'Не вдалося видалити фото.'

function archived(name: string, overrides: Partial<ArchiveImage> = {}): ArchiveImage {
  return {
    url: `${CDN}/archive/${name}.webp`,
    kind: 'upload',
    caption: name,
    author: '',
    news_slug: '',
    news_title: '',
    news_created_at: '2026-12-23T09:30:00Z',
    ...overrides,
  }
}

const COVER = archived('cover', { url: `${CDN}/covers/pro-psa.webp`, kind: 'cover', news_title: 'Новина про пса' })
const PHOTO = archived('photo', { url: `${CDN}/images/pro-kota.webp`, kind: 'image', news_title: 'Новина про кота' })
const UPLOAD = archived('upload')
const [A, B, C, D, E] = ['a', 'b', 'c', 'd', 'e'].map((name) => archived(name))

let ImageArchive: ComponentType<{ onPick?: (image: ArchiveImage) => void }>
const originalFetch = globalThis.fetch
const globals = globalThis as unknown as Record<string, unknown>
const originalXhr = globals.XMLHttpRequest

// The fake server: what the archive holds, how much a page takes, and how DELETE answers.
let stored: ArchiveImage[] = []
let pageSize = 24
let answerDelete: () => Response | Promise<Response>
let listRequests: URL[] = []
// While set, list requests are answered only after it resolves.
let listGate: Promise<void> | null = null
let deleteRequests: { url: URL; init?: RequestInit }[] = []

before(async () => {
  await setupDom()
  ImageArchive = (await import('../src/components/admin/ImageArchive')).default
})

beforeEach(() => {
  stored = [COVER, PHOTO, UPLOAD]
  pageSize = 24
  answerDelete = () => new Response(null, { status: 200 })
  listRequests = []
  listGate = null
  deleteRequests = []
  installFakeXhr()
  globalThis.fetch = async (input, init) => {
    const url = new URL(String(input), 'http://localhost')
    assert.equal(url.pathname, '/api/admin/images', `unexpected request ${url}`)

    if (init?.method === 'DELETE') {
      deleteRequests.push({ url, init })
      const response = await answerDelete()
      if (response.ok) stored = stored.filter((image) => image.url !== url.searchParams.get('url'))
      return response
    }

    listRequests.push(url)
    await listGate
    const page = Number(url.searchParams.get('page'))
    const query = url.searchParams.get('q') ?? ''
    const found = stored.filter((image) => image.caption.includes(query))

    return new Response(
      JSON.stringify({
        items: found.slice((page - 1) * pageSize, page * pageSize),
        page,
        limit: pageSize,
        has_more: page * pageSize < found.length,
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

async function mount(onPick?: (image: ArchiveImage) => void): Promise<void> {
  render(<ImageArchive onPick={onPick} />)
  await settle()
}

async function press(element: Element): Promise<void> {
  click(element)
  await settle()
}

const cards = () => Array.from(document.querySelectorAll('ul[aria-label="Архів зображень"] > li'))

const shown = () => cards().map((card) => card.querySelector('img')?.getAttribute('src'))

function card(image: ArchiveImage): Element {
  const found = cards().find((item) => item.querySelector('img')?.getAttribute('src') === image.url)
  assert.ok(found, `expected a card of ${image.url} in:\n${document.body.innerHTML}`)
  return found
}

const confirmation = () => document.querySelector('[role="alertdialog"]')
const previewDialog = () => document.querySelector('[role="dialog"]')

const buttons = (label: string, scope: ParentNode) =>
  Array.from(scope.querySelectorAll('button')).filter((button) =>
    `${button.getAttribute('aria-label') ?? ''} ${button.textContent ?? ''}`.includes(label),
  )

function button(label: string, scope: ParentNode | null): HTMLButtonElement {
  assert.ok(scope, `expected a place with a «${label}» button in:\n${document.body.innerHTML}`)
  const [found] = buttons(label, scope)
  assert.ok(found, `expected a «${label}» button in:\n${document.body.innerHTML}`)
  return found
}

async function openPreview(image: ArchiveImage): Promise<Element> {
  await press(button('Переглянути', card(image)))
  const dialog = previewDialog()
  assert.ok(dialog, `expected a preview dialog in:\n${document.body.innerHTML}`)
  return dialog
}

async function remove(image: ArchiveImage): Promise<void> {
  await press(button('Видалити', card(image)))
  await press(button('Видалити', confirmation()))
}

// The variable path keeps RED a runtime failure instead of a type error.
async function loadDeleteArchiveImage(): Promise<(url: string) => Promise<void>> {
  const modulePath: string = '../src/api/news'
  const found = ((await import(modulePath)) as { deleteArchiveImage?: (url: string) => Promise<void> })
    .deleteArchiveImage
  assert.equal(typeof found, 'function', 'deleteArchiveImage must be exported from src/api/news')
  return found!
}

test('deleteArchiveImage_Success_SendsTheEncodedLinkWithCredentials', async () => {
  const deleteArchiveImage = await loadDeleteArchiveImage()
  const link = `${CDN}/archive/%D0%BA кіт?a=1&b=2#3.webp`

  assert.equal(await deleteArchiveImage(link), undefined)

  assert.equal(deleteRequests.length, 1)
  assert.equal(deleteRequests[0].init?.credentials, 'include')
  assert.deepEqual([...deleteRequests[0].url.searchParams], [['url', link]])
})

test('deleteArchiveImage_Failure_RejectsWithTheServerMessage', async () => {
  const deleteArchiveImage = await loadDeleteArchiveImage()
  answerDelete = () => new Response(JSON.stringify({ error: { message: SERVER_ERROR } }), { status: 500 })

  await assert.rejects(deleteArchiveImage(UPLOAD.url), { message: SERVER_ERROR })
})

test('ImageArchive_DeleteButton_IsOnlyOnUploadsInTheSection', async () => {
  await mount()

  for (const [image, want] of [[COVER, 0], [PHOTO, 0], [UPLOAD, 1]] as const) {
    assert.equal(buttons('Видалити', card(image)).length, want, `card of a ${image.kind}`)

    const dialog = await openPreview(image)
    assert.equal(buttons('Видалити', dialog).length, want, `preview of a ${image.kind}`)

    await unmount()
    await mount()
  }
})

test('ImageArchive_DeleteButton_IsAbsentInPickerMode', async () => {
  await mount(() => {})

  assert.equal(buttons('Видалити', document).length, 0)
  const dialog = await openPreview(UPLOAD)
  assert.equal(buttons('Видалити', dialog).length, 0)
})

test('ImageArchive_Delete_AsksFirstAndCancelKeepsThePhoto', async () => {
  await mount()

  await press(button('Видалити', card(UPLOAD)))

  const dialog = confirmation()
  assert.ok(dialog, `expected a confirmation in:\n${document.body.innerHTML}`)
  const text = dialog.textContent ?? ''
  for (const part of [/Видалити фото\?/, /сховищ/, /новин/, /[Пп]осиланн/]) assert.match(text, part)
  button('Видалити', dialog)

  await press(button('Скасувати', dialog))

  assert.ok(!confirmation(), 'the confirmation closes')
  assert.equal(deleteRequests.length, 0)
  assert.deepEqual(shown(), [COVER.url, PHOTO.url, UPLOAD.url])
})

test('ImageArchive_Delete_DisablesConfirmThenDropsThePhoto', async () => {
  let respond: (response: Response) => void = () => {}
  answerDelete = () => new Promise((resolve) => (respond = resolve))
  await mount()
  await press(button('Видалити', card(UPLOAD)))
  const confirm = button('Видалити', confirmation())

  await press(confirm)

  assert.equal(confirm.disabled, true, 'disabled while the photo is being deleted')
  assert.ok(confirmation(), 'the confirmation waits for the server')
  assert.equal(deleteRequests.length, 1)
  assert.equal(deleteRequests[0].url.searchParams.get('url'), UPLOAD.url)

  await act(async () => respond(new Response(null, { status: 200 })))
  await settle()

  assert.ok(!confirmation(), 'the confirmation closes')
  assert.deepEqual(shown(), [COVER.url, PHOTO.url])
})

test('ImageArchive_DeleteFromThePreview_ClosesBothDialogs', async () => {
  await mount()
  const dialog = await openPreview(UPLOAD)

  await press(button('Видалити', dialog))
  await press(button('Видалити', confirmation()))

  assert.ok(!confirmation(), 'the confirmation closes')
  assert.ok(!previewDialog(), 'the preview closes')
  assert.deepEqual(shown(), [COVER.url, PHOTO.url])
})

test('ImageArchive_DeleteFailure_KeepsTheDialogWithTheServerMessage', async () => {
  answerDelete = () => new Response(JSON.stringify({ error: { message: SERVER_ERROR } }), { status: 500 })
  await mount()

  await remove(UPLOAD)

  const dialog = confirmation()
  assert.ok(dialog, 'the confirmation stays open')
  assert.ok(
    Array.from(document.querySelectorAll('[role="alert"]')).some((node) => node.textContent?.includes(SERVER_ERROR)),
    `expected the server message as an alert in:\n${document.body.innerHTML}`,
  )
  assert.equal(button('Видалити', dialog).disabled, false, 'it can be tried again')
  assert.deepEqual(shown(), [COVER.url, PHOTO.url, UPLOAD.url])

  await press(button('Скасувати', dialog))
  await press(button('Видалити', card(UPLOAD)))
  assert.ok(!confirmation()?.textContent?.includes(SERVER_ERROR), 'a new confirmation starts without the error')
})

test('ImageArchive_DeleteOnTheFirstPage_SkipsNoPhotoLater', async () => {
  stored = [A, B, C, D, E]
  pageSize = 2
  await mount()

  await remove(A)

  assert.deepEqual(shown(), [B.url, C.url], 'the photo that moved up is appended once')
  assert.equal(listRequests.length, 2)
  assert.equal(listRequests[1].searchParams.get('page'), '1')

  await press(button('Показати ще', document))

  assert.deepEqual(shown(), [B.url, C.url, D.url, E.url])
})

test('ImageArchive_DeleteAfterMorePages_ReloadsTheLastOne', async () => {
  stored = [A, B, C, D, E]
  pageSize = 2
  await mount()
  await press(button('Показати ще', document))

  await remove(B)

  assert.equal(listRequests.length, 3)
  assert.equal(listRequests[2].searchParams.get('page'), '2')
  assert.deepEqual(shown(), [A.url, C.url, D.url, E.url])
  assert.equal(buttons('Показати ще', document).length, 0, 'nothing is left to load')
})

test('ImageArchive_DeleteDuringASearch_ReloadsWithTheSameSearch', async () => {
  const [first, second, third] = ['кіт 1', 'кіт 2', 'кіт 3'].map((name) => archived(name))
  stored = [first, A, second, third]
  pageSize = 2
  await mount()
  changeInput(byId<HTMLInputElement>('image-archive-search'), 'кіт')
  await act(() => new Promise<void>((resolve) => setTimeout(resolve, 450)))
  await settle()

  await remove(first)

  assert.equal(listRequests.at(-1)?.searchParams.get('q'), 'кіт')
  assert.equal(listRequests.at(-1)?.searchParams.get('page'), '1')
  assert.deepEqual(shown(), [second.url, third.url])
})

// startUpload chooses one photo and leaves its upload running.
async function startUpload(): Promise<void> {
  const chooser = document.querySelector<HTMLInputElement>('input[aria-label="Файли зображень"]')
  assert.ok(chooser, 'expected the file chooser')
  const file = new File(['bytes'], 'new.jpg', { type: 'image/jpeg' })
  Object.defineProperty(chooser, 'files', { configurable: true, value: [file] })
  act(() => {
    chooser.dispatchEvent(new window.Event('change', { bubbles: true }))
  })
  await settle()
  await press(button('Завантажити в архів', document))
}

// An upload reloads the list from its first page while the DELETE is still pending.
for (const { name, search, inFlight } of [
  { name: 'the new list has loaded', search: '', inFlight: false },
  { name: 'the new list is still loading', search: '', inFlight: true },
  { name: 'the upload cleared a search', search: 'кіт', inFlight: false },
  { name: 'the upload cleared a search, still loading', search: 'кіт', inFlight: true },
]) {
  test(`ImageArchive_UploadFinishingDuringADelete_ReloadsTheLatestList: ${name}`, async () => {
    const old = [1, 2, 3, 4, 5, 6, 7].map((number) => archived(`кіт ${number}`))
    const added = archived('нове')
    const [first, second, ...rest] = old
    stored = old
    pageSize = 2
    let respond: () => void = () => {}
    answerDelete = () => new Promise((resolve) => (respond = () => resolve(new Response(null, { status: 200 }))))
    await mount()
    if (search) {
      changeInput(byId<HTMLInputElement>('image-archive-search'), search)
      await act(() => new Promise<void>((resolve) => setTimeout(resolve, 450)))
      await settle()
    }
    await press(button('Показати ще', document))
    await press(button('Показати ще', document))
    assert.equal(cards().length, 6, `${name}: three pages are loaded`)

    await startUpload()
    await remove(second)
    let release: () => void = () => {}
    if (inFlight) listGate = new Promise((resolve) => (release = resolve))
    stored = [added, ...stored]
    await act(async () => only('POST').respond(201, { ...added, stored_on: 'cloud' }))
    await settle()

    await act(async () => respond())
    await settle()
    release()
    listGate = null
    await settle()

    assert.equal(listRequests.at(-1)?.searchParams.get('page'), '1', name)
    assert.equal(listRequests.at(-1)?.searchParams.get('q'), null, name)
    assert.deepEqual(shown(), [added.url, first.url], name)

    for (let turn = 0; turn < 10 && buttons('Показати ще', document).length > 0; turn += 1) {
      await press(button('Показати ще', document))
    }
    assert.deepEqual(shown(), [added, first, ...rest].map((image) => image.url), `${name}: no photo is skipped`)
  })
}

test('ImageArchive_DeleteOfAPhotoAlreadyGone_CountsAsSuccess', async () => {
  answerDelete = () => {
    // Someone else has deleted it in the meantime.
    stored = stored.filter((image) => image.url !== UPLOAD.url)
    return new Response(JSON.stringify({ error: { message: 'Фото не знайдено.' } }), { status: 404 })
  }
  await mount()
  const dialog = await openPreview(UPLOAD)

  await press(button('Видалити', dialog))
  await press(button('Видалити', confirmation()))

  assert.ok(!confirmation(), 'the confirmation closes')
  assert.ok(!previewDialog(), 'the preview closes')
  assert.deepEqual(shown(), [COVER.url, PHOTO.url])
  assert.ok(!document.querySelector('[role="alert"]'), 'no error is shown')
})
