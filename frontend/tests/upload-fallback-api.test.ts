import { after, afterEach, beforeEach, test } from 'node:test'
import assert from 'node:assert/strict'
import { File } from 'node:buffer'

import * as newsApi from '../src/api/news'
import { fakeTimers, installFakeXhr, only } from './testdata/upload-fakes'
import type { FakeClock } from './testdata/upload-fakes'

type UploadFile = (
  uploadUrl: string,
  file: Blob,
  onProgress?: (fraction: number) => void,
  signal?: AbortSignal,
  stallMs?: number,
) => Promise<void>

type UploadToServer = (
  file: Blob,
  onProgress?: (fraction: number) => void,
  signal?: AbortSignal,
) => Promise<{ key: string; stored_on: 'cloud' | 'server' }>

const uploadFile = newsApi.uploadFile as UploadFile

function uploadImageToServer(...args: Parameters<UploadToServer>): ReturnType<UploadToServer> {
  const upload = (newsApi as unknown as { uploadImageToServer?: UploadToServer }).uploadImageToServer
  assert.equal(typeof upload, 'function', 'uploadImageToServer must be exported from src/api/news')
  return upload!(...args)
}

const NETWORK_ERROR = 'Не вдалося завантажити файл: помилка мережі.'
const globals = globalThis as unknown as Record<string, unknown>
const originalXhr = globals.XMLHttpRequest
const originalWindow = globals.window

let clock: FakeClock | undefined
let unauthorized = 0

beforeEach(() => {
  installFakeXhr()
  unauthorized = 0
  const target = new EventTarget()
  target.addEventListener('mandat:unauthorized', () => {
    unauthorized += 1
  })
  globals.window = target
})

afterEach(() => {
  clock?.restore()
  clock = undefined
})

after(() => {
  globals.XMLHttpRequest = originalXhr
  globals.window = originalWindow
})

// track records how a promise ended, so a test never hangs on one that stays pending.
function track(promise: Promise<unknown>) {
  const result: { state: 'pending' | 'resolved' | 'rejected'; value?: unknown; error?: Error } = { state: 'pending' }
  promise.then(
    (value) => Object.assign(result, { state: 'resolved', value }),
    (error: Error) => Object.assign(result, { state: 'rejected', error }),
  )
  return result
}

const flush = () => new Promise<void>((resolve) => setImmediate(resolve))
const photo = () => new File(['photo-bytes'], 'photo.jpg', { type: 'image/jpeg' }) as unknown as Blob

test('uploadFile_StallWithoutAnyProgress_AbortsWithTheNetworkError', async () => {
  clock = fakeTimers()
  const result = track(uploadFile('https://r2.example.com/put', photo(), undefined, undefined, 20_000))
  const xhr = only('PUT')

  clock.tick(19_999)
  await flush()
  assert.equal(result.state, 'pending')
  assert.equal(xhr.aborted, false)

  clock.tick(1)
  await flush()
  assert.equal(result.state, 'rejected', 'a stalled upload must reject')
  assert.equal(result.error?.message, NETWORK_ERROR)
  assert.equal(xhr.aborted, true)
})

test('uploadFile_Progress_ResetsTheStallTimeout', async () => {
  clock = fakeTimers()
  const fractions: number[] = []
  const result = track(
    uploadFile('https://r2.example.com/put', photo(), (value) => fractions.push(value), undefined, 20_000),
  )
  const xhr = only('PUT')

  clock.tick(15_000)
  xhr.progress(1, 4)
  clock.tick(15_000)
  xhr.progress(2, 4)
  clock.tick(19_999)
  await flush()
  assert.equal(result.state, 'pending', 'progress must restart the countdown')
  assert.equal(xhr.aborted, false)
  assert.deepEqual(fractions, [0.25, 0.5])

  clock.tick(1)
  await flush()
  assert.equal(result.state, 'rejected')
  assert.equal(result.error?.message, NETWORK_ERROR)
})

test('uploadFile_WithoutStallMs_NeverTimesOut', async () => {
  clock = fakeTimers()
  const result = track(uploadFile('https://r2.example.com/put', photo()))
  const xhr = only('PUT')

  clock.tick(60 * 60 * 1000)
  await flush()
  assert.equal(result.state, 'pending')
  assert.equal(xhr.aborted, false)

  xhr.respond(200)
  await flush()
  assert.equal(result.state, 'resolved')
})

test('uploadFile_FinishedRequest_LeavesNoStallTimerBehind', async () => {
  const cases = [
    { name: 'success', finish: (xhr: ReturnType<typeof only>) => xhr.respond(200), state: 'resolved' },
    { name: 'http failure', finish: (xhr: ReturnType<typeof only>) => xhr.respond(500), state: 'rejected' },
    { name: 'network failure', finish: (xhr: ReturnType<typeof only>) => xhr.failNetwork(), state: 'rejected' },
  ]

  for (const { name, finish, state } of cases) {
    installFakeXhr()
    clock?.restore()
    clock = fakeTimers()
    const result = track(uploadFile('https://r2.example.com/put', photo(), undefined, undefined, 20_000))
    const xhr = only('PUT')
    xhr.progress(1, 2)
    finish(xhr)
    let lateAborts = 0
    xhr.abort = () => {
      lateAborts += 1
    }

    clock.tick(60_000)
    await flush()

    assert.equal(result.state, state, name)
    assert.equal(lateAborts, 0, `${name}: the stall timer must be cleared`)
  }
})

test('uploadImageToServer_Success_PostsTheFileWithCredentials', async () => {
  const cases = ['cloud', 'server'] as const

  for (const storedOn of cases) {
    installFakeXhr()
    const fractions: number[] = []
    const result = track(uploadImageToServer(photo(), (value) => fractions.push(value)))
    const xhr = only('POST')

    assert.equal(xhr.url, '/api/admin/news/image-uploads/file')
    assert.equal(xhr.withCredentials, true)
    assert.equal(xhr.headers['content-type'], undefined, 'the browser must set the multipart boundary itself')
    assert.ok(xhr.body instanceof FormData, 'the body must be FormData')
    const sent = (xhr.body as FormData).get('file')
    assert.ok(sent && typeof sent !== 'string', 'the «file» field must hold the file')
    assert.equal((sent as unknown as { name: string }).name, 'photo.jpg')

    xhr.progress(1, 4)
    xhr.progress(4, 4)
    xhr.respond(201, { key: 'pending/images/a.jpg', stored_on: storedOn })
    await flush()

    assert.deepEqual(fractions, [0.25, 1])
    assert.equal(result.state, 'resolved')
    assert.deepEqual(result.value, { key: 'pending/images/a.jpg', stored_on: storedOn })
    assert.equal(unauthorized, 0)
  }
})

test('uploadImageToServer_Failure_RejectsWithTheServerMessage', async () => {
  const cases = [
    { status: 400, body: { error: { message: 'Непідтримуваний тип фото.' } }, message: 'Непідтримуваний тип фото.', events: 0 },
    { status: 503, body: { error: { message: 'Сховище недоступне.' } }, message: 'Сховище недоступне.', events: 0 },
    { status: 401, body: { error: { message: 'Увійдіть знову.' } }, message: 'Увійдіть знову.', events: 1 },
    { status: 502, body: '<html>bad gateway</html>', message: undefined, events: 0 },
  ]

  for (const { status, body, message, events } of cases) {
    installFakeXhr()
    unauthorized = 0
    const result = track(uploadImageToServer(photo()))

    only('POST').respond(status, body)
    await flush()

    assert.equal(result.state, 'rejected', `status ${status}`)
    assert.ok(result.error?.message, `status ${status} needs a message`)
    if (message) assert.equal(result.error.message, message)
    else assert.match(result.error.message, /502|Не вдалося/)
    assert.equal(unauthorized, events, `mandat:unauthorized events for ${status}`)
  }
})

test('uploadImageToServer_NetworkFailure_Rejects', async () => {
  const result = track(uploadImageToServer(photo()))

  only('POST').failNetwork()
  await flush()

  assert.equal(result.state, 'rejected')
  assert.ok(result.error?.message)
})

test('uploadImageToServer_Cancel_AbortsTheRequest', async () => {
  const controller = new AbortController()
  const result = track(uploadImageToServer(photo(), undefined, controller.signal))
  const xhr = only('POST')

  controller.abort()
  await flush()

  assert.equal(xhr.aborted, true)
  assert.equal(result.state, 'rejected')
  assert.equal(result.error?.message, 'Завантаження скасовано.')
})

test('uploadImageToServer_AlreadyCancelled_SendsNothing', async () => {
  const controller = new AbortController()
  controller.abort()
  const result = track(uploadImageToServer(photo(), undefined, controller.signal))
  await flush()

  assert.equal(result.state, 'rejected')
  assert.equal(result.error?.message, 'Завантаження скасовано.')
})
