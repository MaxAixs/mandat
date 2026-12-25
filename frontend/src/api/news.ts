import type { Lang } from '@/i18n/langs'
import type {
  AddedArchiveImage,
  AdminNews,
  ArchiveImagesPage,
  Category,
  NewsFormValues,
  NewsImage,
  NewsStatus,
  NewsVideo,
  TranslationFormValues,
} from '@/types'

const NEWS_API_URL = '/api/admin/news'
const PUBLIC_NEWS_API_URL = '/api/news'
const ARCHIVE_API_URL = '/api/admin/images'

// DEFAULT_SEARCH_LIMIT is the suggestion count used by the header search box.
export const DEFAULT_SEARCH_LIMIT = 7

// MAX_VIDEO_BYTES mirrors the backend cap on one uploaded video (500 MB).
export const MAX_VIDEO_BYTES = 500 * 1024 * 1024
// VIDEO_TYPES are the accepted video file types.
export const VIDEO_TYPES = ['video/mp4', 'video/webm']

// MAX_IMAGES mirrors the backend cap on extra images per article.
export const MAX_IMAGES = 10
// MAX_IMAGE_BYTES mirrors the backend cap on one image (10 MB).
export const MAX_IMAGE_BYTES = 10 * 1024 * 1024
// IMAGE_TYPES are the accepted image file types.
export const IMAGE_TYPES = ['image/jpeg', 'image/png', 'image/webp', 'image/gif']

const UPLOAD_CANCELLED = 'Завантаження скасовано.'
const UPLOAD_NETWORK_ERROR = 'Не вдалося завантажити файл: помилка мережі.'

/** A photo sent through the server; stored_on is 'server' while the cloud storage is unavailable. */
export interface ServerImageUpload {
  key: string
  stored_on: 'cloud' | 'server'
}

export interface NewsListResponse {
  items: AdminNews[]
  page: number
  limit: number
}

export interface PublicNews {
  slug: string
  category: Category
  title: string
  description: string
  cover_url: string
  main_event: boolean
  hero?: boolean
  views: number
  published_at: string | null
  /** Language of the texts: the requested one, or the original as a fallback. */
  lang?: Lang
}

export interface PublicNewsDetail extends PublicNews {
  text: string
  /** Optional browser tab title; empty falls back to the article title and site name. */
  tab_title?: string
  /** SEO description; empty when the editor left it out. */
  meta_description?: string
  tags?: string[]
  cover_caption?: string
  cover_author?: string
  source?: string
  source_url?: string
  author?: string
  video: NewsVideo | null
  images: NewsImage[]
}

/** A presigned direct upload: PUT the file to upload_url, then send key with the article. */
export interface VideoUpload {
  key: string
  upload_url: string
  expires_at: string
}

export interface PublicNewsListResponse {
  items: PublicNews[]
  page: number
  limit: number
}

interface ApiErrorPayload {
  error?: {
    message?: string
  }
}

async function request<T>(baseUrl: string, path: string, init?: RequestInit): Promise<T> {
  let response: Response

  try {
    response = await fetch(`${baseUrl}${path}`, {
      credentials: 'include',
      ...init,
    })
  } catch {
    throw new Error('Не вдалося з’єднатися з сервером. Перевірте, чи запущено backend.')
  }

  if (!response.ok) {
    const adminRequest = baseUrl === NEWS_API_URL || baseUrl === ARCHIVE_API_URL
    if (response.status === 401 && adminRequest && typeof window !== 'undefined') {
      window.dispatchEvent(new Event('mandat:unauthorized'))
    }

    const errorPayload = (await response.json().catch(() => null)) as ApiErrorPayload | null
    const message = errorPayload?.error?.message ?? `Помилка сервера (${response.status}).`
    throw Object.assign(new Error(message), { status: response.status })
  }

  const text = await response.text()
  return (text ? JSON.parse(text) : undefined) as T
}

function jsonRequest(method: 'POST' | 'PUT', payload: NewsFormValues): RequestInit {
  return {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  }
}

export function listNews(
  page = 1,
  limit = 20,
  status?: NewsStatus,
  category?: Category,
): Promise<NewsListResponse> {
  const query = new URLSearchParams({
    page: page.toString(),
    limit: limit.toString(),
  })
  if (status) query.set('status', status)
  if (category) query.set('category', category)

  return request<NewsListResponse>(NEWS_API_URL, `?${query.toString()}`)
}

// Public reads send lang= for ru and en; Ukrainian is the API default and is not sent.
export function listPublicNews(
  page = 1,
  limit = 20,
  category?: Category,
  lang: Lang = 'ua',
): Promise<PublicNewsListResponse> {
  const query = new URLSearchParams({
    page: page.toString(),
    limit: limit.toString(),
  })
  if (category) query.set('category', category)
  setLang(query, lang)

  return request<PublicNewsListResponse>(PUBLIC_NEWS_API_URL, `?${query.toString()}`)
}

// listHomeNews loads a page of the home-page cards (without the hero article).
export function listHomeNews(page = 1, limit = 20, lang: Lang = 'ua'): Promise<PublicNewsListResponse> {
  const query = new URLSearchParams({
    page: page.toString(),
    limit: limit.toString(),
  })
  setLang(query, lang)

  return request<PublicNewsListResponse>(PUBLIC_NEWS_API_URL, `/home?${query.toString()}`)
}

// getPublicHero loads the home-page hero article; item is null when there is none.
export function getPublicHero(lang: Lang = 'ua'): Promise<{ item: PublicNews | null }> {
  return request<{ item: PublicNews | null }>(PUBLIC_NEWS_API_URL, `/hero${langQuery(lang)}`)
}

export function getPublicNews(slug: string, lang: Lang = 'ua'): Promise<PublicNewsDetail> {
  return request<PublicNewsDetail>(PUBLIC_NEWS_API_URL, `/${encodeURIComponent(slug)}${langQuery(lang)}`)
}

export function searchPublicNews(
  query: string,
  limit = DEFAULT_SEARCH_LIMIT,
  opts?: { signal?: AbortSignal; lang?: Lang },
): Promise<PublicNewsListResponse> {
  const params = new URLSearchParams({
    q: query,
    limit: limit.toString(),
  })
  setLang(params, opts?.lang ?? 'ua')

  return request<PublicNewsListResponse>(PUBLIC_NEWS_API_URL, `/search?${params.toString()}`, {
    signal: opts?.signal,
  })
}

export async function recordPublicNewsView(slug: string): Promise<number> {
  const response = await request<{ views: number }>(
    PUBLIC_NEWS_API_URL,
    `/${encodeURIComponent(slug)}/view`,
    { method: 'POST' },
  )

  return response.views
}

export function createNews(payload: NewsFormValues): Promise<AdminNews> {
  return request<AdminNews>(NEWS_API_URL, '', jsonRequest('POST', payload))
}

export function updateNews(slug: string, payload: NewsFormValues): Promise<AdminNews> {
  return request<AdminNews>(NEWS_API_URL, `/${encodeURIComponent(slug)}`, jsonRequest('PUT', payload))
}

// requestVideoUpload asks the backend for a presigned URL to upload file directly to storage.
export function requestVideoUpload(file: { type: string; size: number }): Promise<VideoUpload> {
  return request<VideoUpload>(NEWS_API_URL, '/video-uploads', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ content_type: file.type, size: file.size }),
  })
}

// requestImageUpload asks the backend for a presigned URL to upload a image directly to storage.
export function requestImageUpload(file: { type: string; size: number }): Promise<VideoUpload> {
  return request<VideoUpload>(NEWS_API_URL, '/image-uploads', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ content_type: file.type, size: file.size }),
  })
}

// uploadFile PUTs file to a presigned URL, reporting progress as a 0..1 fraction. With stallMs
// an upload that makes no progress for that long is aborted as a network error.
export async function uploadFile(
  uploadUrl: string,
  file: Blob,
  onProgress?: (fraction: number) => void,
  signal?: AbortSignal,
  stallMs?: number,
): Promise<void> {
  const xhr = await sendUpload(
    'PUT',
    uploadUrl,
    file,
    (request) => request.setRequestHeader('Content-Type', file.type),
    { onProgress, signal, stallMs },
  )
  if (!isSuccess(xhr)) throw new Error(`Не вдалося завантажити файл (${xhr.status}).`)
}

// uploadImageToServer sends a photo through the site's server, for when the browser cannot
// reach the storage itself; stored_on tells where the server put it.
export function uploadImageToServer(
  file: Blob,
  onProgress?: (fraction: number) => void,
  signal?: AbortSignal,
): Promise<ServerImageUpload> {
  const form = new FormData()
  form.append('file', file)

  return postPhoto<ServerImageUpload>(`${NEWS_API_URL}/image-uploads/file`, form, onProgress, signal)
}

// addArchiveImage adds a photo, a file or a link, to the image archive itself; the server puts it
// into the storage.
export function addArchiveImage(
  source: File | string,
  credits: { caption: string; author: string },
  onProgress?: (fraction: number) => void,
  signal?: AbortSignal,
): Promise<AddedArchiveImage> {
  const form = new FormData()
  form.append('caption', credits.caption)
  form.append('author', credits.author)
  form.append(typeof source === 'string' ? 'url' : 'file', source)

  return postPhoto<AddedArchiveImage>(ARCHIVE_API_URL, form, onProgress, signal)
}

// postPhoto sends a form with a photo to the site's server and returns its answer.
async function postPhoto<T>(
  url: string,
  form: FormData,
  onProgress?: (fraction: number) => void,
  signal?: AbortSignal,
): Promise<T> {
  const xhr = await sendUpload(
    'POST',
    url,
    form,
    (request) => {
      request.withCredentials = true
    },
    { onProgress, signal },
  )
  if (isSuccess(xhr)) return JSON.parse(xhr.responseText) as T

  if (xhr.status === 401) window.dispatchEvent(new Event('mandat:unauthorized'))
  let message: string | undefined
  try {
    message = (JSON.parse(xhr.responseText) as ApiErrorPayload | null)?.error?.message
  } catch {
    // A proxy's error page is not JSON.
  }
  throw new Error(message ?? `Не вдалося завантажити файл (${xhr.status}).`)
}

// getAdminNews loads one article with its translations for the editor.
export function getAdminNews(slug: string): Promise<AdminNews> {
  return request<AdminNews>(NEWS_API_URL, `/${encodeURIComponent(slug)}`)
}

// listArchiveImages loads a page of the photos kept in the storage, newest first;
// q searches the article title, the caption and the photographer.
export function listArchiveImages(
  params: { page: number; limit?: number; q?: string },
  signal?: AbortSignal,
): Promise<ArchiveImagesPage> {
  const query = new URLSearchParams({ page: String(params.page) })
  if (params.limit) query.set('limit', String(params.limit))
  if (params.q) query.set('q', params.q)

  return request<ArchiveImagesPage>(ARCHIVE_API_URL, `?${query}`, { signal })
}

// deleteArchiveImage removes a photo added to the archive itself, with its stored file; one
// already removed elsewhere counts as removed.
export async function deleteArchiveImage(url: string): Promise<void> {
  try {
    await request<void>(ARCHIVE_API_URL, `?${new URLSearchParams({ url })}`, { method: 'DELETE' })
  } catch (error) {
    if ((error as { status?: number }).status !== 404) throw error
  }
}

/** Which SEO texts and link another article already uses. */
export interface SeoCheckResult {
  title_taken: boolean
  meta_description_taken: boolean
  slug_taken: boolean
}

// checkNewsSeo asks whether another article already has this title, SEO description or link
// new_slug (empty skips the link); slug is the edited article (empty for a new one), which is
// not compared with itself.
export function checkNewsSeo(
  values: { title: string; meta_description: string; slug: string; new_slug: string },
  signal?: AbortSignal,
): Promise<SeoCheckResult> {
  return request<SeoCheckResult>(NEWS_API_URL, '/seo-check', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(values),
    signal,
  })
}

// saveNewsTranslation stores a hand-edited translation and returns the updated article.
export function saveNewsTranslation(slug: string, lang: Lang, values: TranslationFormValues): Promise<AdminNews> {
  return request<AdminNews>(NEWS_API_URL, `/${encodeURIComponent(slug)}/translations/${lang}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(values),
  })
}

// retranslateNews queues the automatic translation again and returns the updated article.
export function retranslateNews(slug: string, lang: Lang): Promise<AdminNews> {
  return request<AdminNews>(NEWS_API_URL, `/${encodeURIComponent(slug)}/translations/${lang}/retranslate`, {
    method: 'POST',
  })
}

export function deleteNews(slug: string): Promise<void> {
  return request<void>(NEWS_API_URL, `/${encodeURIComponent(slug)}`, { method: 'DELETE' })
}

export function getNewsErrorMessage(error: unknown): string {
  return error instanceof Error ? error.message : 'Сталася невідома помилка. Спробуйте ще раз.'
}

// sendUpload sends body and resolves with the finished request, whatever its status; a network
// failure, a stall and a cancelled signal reject. XHR is used because fetch cannot report
// upload progress.
function sendUpload(
  method: 'PUT' | 'POST',
  url: string,
  body: Blob | FormData,
  prepare: (xhr: XMLHttpRequest) => void,
  { onProgress, signal, stallMs }: {
    onProgress?: (fraction: number) => void
    signal?: AbortSignal
    stallMs?: number
  },
): Promise<XMLHttpRequest> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) {
      reject(new Error(UPLOAD_CANCELLED))
      return
    }

    const xhr = new XMLHttpRequest()
    let stalled = false
    let stallTimer: ReturnType<typeof setTimeout> | undefined
    const onAbort = () => xhr.abort()
    const restartStallTimer = () => {
      clearTimeout(stallTimer)
      if (!stallMs) return
      stallTimer = setTimeout(() => {
        stalled = true
        xhr.abort()
      }, stallMs)
    }
    const finish = () => {
      clearTimeout(stallTimer)
      signal?.removeEventListener('abort', onAbort)
    }

    xhr.open(method, url)
    prepare(xhr)
    xhr.upload.addEventListener('progress', (event) => {
      restartStallTimer()
      if (event.lengthComputable && event.total > 0) onProgress?.(event.loaded / event.total)
    })
    xhr.addEventListener('load', () => {
      finish()
      resolve(xhr)
    })
    xhr.addEventListener('error', () => {
      finish()
      reject(new Error(UPLOAD_NETWORK_ERROR))
    })
    xhr.addEventListener('abort', () => {
      finish()
      reject(new Error(stalled ? UPLOAD_NETWORK_ERROR : UPLOAD_CANCELLED))
    })
    signal?.addEventListener('abort', onAbort)
    restartStallTimer()
    xhr.send(body)
  })
}

function isSuccess(xhr: XMLHttpRequest): boolean {
  return xhr.status >= 200 && xhr.status < 300
}

// setLang adds lang= for ru and en; Ukrainian is the API default.
function setLang(query: URLSearchParams, lang: Lang): void {
  if (lang !== 'ua') query.set('lang', lang)
}

// langQuery is the ?lang= suffix of a path without other parameters.
function langQuery(lang: Lang): string {
  return lang === 'ua' ? '' : `?lang=${lang}`
}
