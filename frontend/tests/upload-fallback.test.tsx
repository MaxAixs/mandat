import { after, afterEach, before, beforeEach, test } from 'node:test'
import assert from 'node:assert/strict'
import { File } from 'node:buffer'

import { act, useLayoutEffect } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'

import NewsImagesField from '../src/components/admin/NewsImagesField'
import useImageUploads from '../src/hooks/use-image-uploads'
import type { ImageItem } from '../src/hooks/use-image-uploads'
import type { AdminNews } from '../src/types'
import { render, settle, setupDom, teardownDom, unmount } from './testdata/editor-dom'
import { fakeTimers, FakeXHR, installFakeXhr, only, requests } from './testdata/upload-fakes'

type Item = ImageItem & { warning?: string | null }

const SERVER_WARNING =
  'Хмарне сховище недоступне. Фото збережено на сервері сайту, у хмару воно перейде автоматично.'
const CLOUD_WARNING = 'Напряму в хмару завантажити не вдалося, тому фото завантажено через сервер сайту.'
const SERVER_ERROR = 'Не вдалося зберегти фото.'

const globals = globalThis as unknown as Record<string, unknown>
const originalFetch = globalThis.fetch
const originalXhr = globals.XMLHttpRequest

let fetchCalls = 0
let api: ReturnType<typeof useImageUploads>

before(async () => {
  await setupDom()
})

beforeEach(() => {
  installFakeXhr()
  fetchCalls = 0
  globalThis.fetch = async () => {
    fetchCalls += 1
    return new Response(
      JSON.stringify({
        key: `pending/images/direct-${fetchCalls}.jpg`,
        upload_url: `https://r2.example.com/put-${fetchCalls}`,
        expires_at: '2026-12-23T12:00:00Z',
      }),
      { status: 201 },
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

function Harness() {
  const uploads = useImageUploads([])
  useLayoutEffect(() => {
    api = uploads
  })
  return (
    <NewsImagesField
      items={uploads.items}
      onAddFiles={uploads.addFiles}
      onAddLink={uploads.addLink}
      onMove={uploads.move}
      onRemove={uploads.remove}
      onDescribe={uploads.describe}
    />
  )
}

function photo(name = 'photo.jpg'): globalThis.File {
  return new File(['photo-bytes'], name, { type: 'image/jpeg' }) as unknown as globalThis.File
}

async function step(action: () => void): Promise<void> {
  act(action)
  await settle()
}

async function add(...files: globalThis.File[]): Promise<void> {
  render(<Harness />)
  await step(() => api.addFiles(files))
}

const items = () => api.items as Item[]
const postedName = (xhr: FakeXHR) => ((xhr.body as FormData).get('file') as unknown as { name: string }).name

function serverRequest(): FakeXHR {
  const xhr = only('POST')
  assert.equal(xhr.url, '/api/admin/news/image-uploads/file')
  return xhr
}

function statusTexts(): string[] {
  return Array.from(document.querySelectorAll('[role="status"]'), (node) => node.textContent?.trim() ?? '')
}

test('useImageUploads_DirectSuccess_HasNoWarning', async () => {
  await add(photo())

  await step(() => only('PUT').respond(200))

  assert.equal(items()[0].status, 'ready')
  assert.equal(items()[0].value, 'pending/images/direct-1.jpg')
  assert.equal(items()[0].warning, null)
  assert.equal(requests('POST').length, 0)
  assert.deepEqual(statusTexts(), [])
})

test('useImageUploads_DirectFailure_FallsBackToTheServerWithAWarning', async () => {
  const cases = [
    { name: 'network error, kept on the server', fail: (xhr: FakeXHR) => xhr.failNetwork(), storedOn: 'server', warning: SERVER_WARNING },
    { name: 'refused by storage, sent to the cloud', fail: (xhr: FakeXHR) => xhr.respond(403), storedOn: 'cloud', warning: CLOUD_WARNING },
  ]

  for (const { name, fail, storedOn, warning } of cases) {
    await unmount()
    installFakeXhr()
    await add(photo())
    await step(() => only('PUT').progress(3, 4))
    await step(() => fail(only('PUT')))

    const xhr = serverRequest()
    assert.equal(postedName(xhr), 'photo.jpg', name)
    assert.equal(items()[0].status, 'uploading', name)
    assert.equal(items()[0].progress, 0, `${name}: progress restarts`)
    assert.equal(items()[0].error, null, name)

    await step(() => xhr.progress(1, 2))
    assert.equal(items()[0].progress, 0.5, name)

    await step(() => xhr.respond(201, { key: 'pending/images/server.jpg', stored_on: storedOn }))

    assert.equal(items()[0].status, 'ready', name)
    assert.equal(items()[0].value, 'pending/images/server.jpg', name)
    assert.equal(items()[0].progress, 1, name)
    assert.equal(items()[0].error, null, name)
    assert.equal(items()[0].warning, warning, name)
    assert.equal(api.uploading, false, name)
    assert.deepEqual(api.values.map((image) => image.url), ['pending/images/server.jpg'], name)
    assert.deepEqual(statusTexts(), [warning], name)
    assert.equal(document.querySelector('[role="alert"]'), null, name)
  }
})

test('useImageUploads_DirectStall_FallsBackAfterTwentySeconds', async () => {
  const clock = fakeTimers()
  try {
    await add(photo())
    const direct = only('PUT')

    await step(() => clock.tick(19_999))
    assert.equal(direct.aborted, false)
    assert.equal(requests('POST').length, 0)

    await step(() => clock.tick(1))
    assert.equal(direct.aborted, true, 'the stalled direct upload must be aborted')
    await step(() => serverRequest().respond(201, { key: 'pending/images/s.jpg', stored_on: 'server' }))

    assert.equal(items()[0].status, 'ready')
    assert.equal(items()[0].warning, SERVER_WARNING)
  } finally {
    clock.restore()
  }
})

test('useImageUploads_BothWaysFail_ShowsTheServerError', async () => {
  await add(photo())
  await step(() => only('PUT').failNetwork())

  await step(() => serverRequest().respond(503, { error: { message: SERVER_ERROR } }))

  assert.equal(items()[0].status, 'error')
  assert.equal(items()[0].error, SERVER_ERROR)
  assert.equal(items()[0].warning, null)
  assert.deepEqual(api.values, [])
  assert.equal(document.querySelector('[role="alert"]')?.textContent, SERVER_ERROR)
})

test('useImageUploads_RequestImageUploadFails_DoesNotFallBack', async () => {
  globalThis.fetch = async () =>
    new Response(JSON.stringify({ error: { message: 'Фото завелике.' } }), { status: 400 })

  await add(photo())

  assert.equal(items()[0].status, 'error')
  assert.equal(items()[0].error, 'Фото завелике.')
  assert.equal(FakeXHR.instances.length, 0)
})

test('useImageUploads_RemovedDuringTheDirectUpload_DoesNotFallBack', async () => {
  await add(photo())
  const direct = only('PUT')

  await step(() => api.remove(items()[0].id))

  assert.equal(direct.aborted, true)
  assert.equal(requests('POST').length, 0)
  assert.equal(items().length, 0)
})

test('useImageUploads_RemovedDuringTheFallback_AbortsIt', async () => {
  await add(photo())
  await step(() => only('PUT').failNetwork())
  const fallback = serverRequest()

  await step(() => api.remove(items()[0].id))

  assert.equal(fallback.aborted, true)
  assert.equal(items().length, 0)
})

test('useImageUploads_Unmount_CancelsTheRunningUpload', async () => {
  const cases = [
    { name: 'during the direct upload', fallBack: false },
    { name: 'during the fallback', fallBack: true },
  ]

  for (const { name, fallBack } of cases) {
    await unmount()
    installFakeXhr()
    await add(photo())
    if (fallBack) await step(() => only('PUT').failNetwork())
    const running = fallBack ? serverRequest() : only('PUT')

    await unmount()
    await settle()

    assert.equal(running.aborted, true, name)
    assert.equal(requests('POST').length, fallBack ? 1 : 0, name)
  }
})

test('useImageUploads_TwoPhotos_FallBackIndependently', async () => {
  await add(photo('first.jpg'), photo('second.jpg'))
  const direct = (name: string) => {
    const xhr = requests('PUT').find((request) => (request.body as { name: string }).name === name)
    assert.ok(xhr, `expected a direct upload of ${name}`)
    return xhr
  }

  await step(() => direct('first.jpg').failNetwork())
  assert.equal(postedName(serverRequest()), 'first.jpg')
  await step(() => direct('second.jpg').respond(200))

  assert.deepEqual(items().map((item) => item.status), ['uploading', 'ready'])
  assert.equal(items()[1].warning, null)

  await step(() => serverRequest().respond(201, { key: 'pending/images/first.jpg', stored_on: 'server' }))

  assert.deepEqual(items().map((item) => item.status), ['ready', 'ready'])
  assert.deepEqual(items().map((item) => item.warning), [SERVER_WARNING, null])
  assert.equal(api.values[0].url, 'pending/images/first.jpg')
  assert.match(api.values[1].url, /^pending\/images\/direct-[12]\.jpg$/)
})

test('NewsImagesField_Warning_IsAStatusAndNotAnAlert', () => {
  const cases = [
    { name: 'warning', warning: SERVER_WARNING, statuses: 1 },
    { name: 'no warning', warning: null, statuses: 0 },
  ]

  for (const { name, warning, statuses } of cases) {
    const item: Item = {
      id: 'image-1',
      value: 'pending/images/a.jpg',
      preview: 'blob:preview',
      status: 'ready',
      progress: 1,
      error: null,
      caption: '',
      author: '',
      fileName: '',
      storedName: '',
      warning,
    }
    const host = document.createElement('div')
    host.innerHTML = renderToStaticMarkup(
      <NewsImagesField
        items={[item as ImageItem]}
        onAddFiles={() => {}}
        onAddLink={() => {}}
        onMove={() => {}}
        onRemove={() => {}}
        onDescribe={() => {}}
      />,
    )
    const found = host.querySelectorAll('[role="status"]')

    assert.equal(found.length, statuses, name)
    assert.equal(host.querySelector('[role="alert"]'), null, name)
    if (warning) {
      assert.equal(found[0].textContent?.trim(), warning)
      assert.doesNotMatch(found[0].getAttribute('class') ?? '', /mandat-red/, 'a warning is not an error')
    }
  }
})

type SavedOnServer = (before: AdminNews | null, after: AdminNews) => boolean

// The variable path keeps RED a module-not-found failure instead of a type error.
async function loadSavedOnServer(): Promise<SavedOnServer> {
  const modulePath: string = '../src/lib/server-media'
  const found = ((await import(modulePath)) as { savedOnServer?: SavedOnServer }).savedOnServer
  assert.equal(typeof found, 'function', 'savedOnServer must be exported from src/lib/server-media')
  return found!
}

const KEPT = 'https://mandat.example.com/media/images/a-1234abcd.webp'
const KEPT_COVER = 'https://mandat.example.com/media/covers/c-1234abcd.webp'
const CLOUD = 'https://cdn.example.com/images/a.webp'

function article(cover: string, ...photos: string[]): AdminNews {
  return { cover_url: cover, images: photos.map((url) => ({ url })) } as unknown as AdminNews
}

test('savedOnServer_ReportsOnlyNewFilesKeptByTheServer', async () => {
  const savedOnServer = await loadSavedOnServer()
  const cases: { name: string; before: AdminNews | null; after: AdminNews; want: boolean }[] = [
    { name: 'new cover', before: article(''), after: article(KEPT_COVER), want: true },
    { name: 'replaced cover', before: article(CLOUD), after: article(KEPT_COVER), want: true },
    { name: 'new photo', before: article('', CLOUD), after: article('', CLOUD, KEPT), want: true },
    { name: 'already there before', before: article(KEPT_COVER, KEPT), after: article(KEPT_COVER, KEPT), want: false },
    { name: 'new article', before: null, after: article('', KEPT), want: true },
    { name: 'new article in the cloud', before: null, after: article(CLOUD, CLOUD), want: false },
    {
      name: '/media/ only in the query of another host',
      before: null,
      after: article('https://other.example.com/a.jpg?from=/media/x', 'https://other.example.com/b.jpg?u=https://x/media/y'),
      want: false,
    },
    { name: 'no files', before: null, after: article(''), want: false },
    { name: 'images omitted', before: null, after: { cover_url: '' } as unknown as AdminNews, want: false },
  ]

  for (const { name, before, after: saved, want } of cases) {
    assert.equal(savedOnServer(before, saved), want, name)
  }
})
