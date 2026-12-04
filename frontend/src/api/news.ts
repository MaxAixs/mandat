import type { Lang } from '@/i18n/langs'
import type { AdminNews, Category, NewsFormValues, NewsStatus, NewsVideo, TranslationFormValues } from '@/types'

const NEWS_API_URL = '/api/admin/news'
const PUBLIC_NEWS_API_URL = '/api/news'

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
  image_url: string
  main_event: boolean
  hero?: boolean
  views: number
  published_at: string | null
  /** Language of the texts: the requested one, or the original as a fallback. */
  lang?: Lang
}

export interface PublicNewsDetail extends PublicNews {
  text: string
  source?: string
  source_url?: string
  video: NewsVideo | null
  images: string[]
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
    if (response.status === 401 && baseUrl === NEWS_API_URL && typeof window !== 'undefined') {
      window.dispatchEvent(new Event('mandat:unauthorized'))
    }

    const errorPayload = (await response.json().catch(() => null)) as ApiErrorPayload | null
    throw new Error(errorPayload?.error?.message ?? `Помилка сервера (${response.status}).`)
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
  lang: Lang = 'uk',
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
export function listHomeNews(page = 1, limit = 20, lang: Lang = 'uk'): Promise<PublicNewsListResponse> {
  const query = new URLSearchParams({
    page: page.toString(),
    limit: limit.toString(),
  })
  setLang(query, lang)

  return request<PublicNewsListResponse>(PUBLIC_NEWS_API_URL, `/home?${query.toString()}`)
}

// getPublicHero loads the home-page hero article; item is null when there is none.
export function getPublicHero(lang: Lang = 'uk'): Promise<{ item: PublicNews | null }> {
  return request<{ item: PublicNews | null }>(PUBLIC_NEWS_API_URL, `/hero${langQuery(lang)}`)
}

export function getPublicNews(slug: string, lang: Lang = 'uk'): Promise<PublicNewsDetail> {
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
  setLang(params, opts?.lang ?? 'uk')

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

// uploadFile PUTs file to a presigned URL, reporting progress as a 0..1 fraction.
// XHR is used because fetch cannot report upload progress.
export function uploadFile(
  uploadUrl: string,
  file: Blob,
  onProgress?: (fraction: number) => void,
  signal?: AbortSignal,
): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) {
      reject(new Error(UPLOAD_CANCELLED))
      return
    }

    const xhr = new XMLHttpRequest()
    const onAbort = () => xhr.abort()

    xhr.open('PUT', uploadUrl)
    xhr.setRequestHeader('Content-Type', file.type)
    xhr.upload.addEventListener('progress', (event) => {
      if (event.lengthComputable && event.total > 0) onProgress?.(event.loaded / event.total)
    })
    xhr.addEventListener('load', () => {
      signal?.removeEventListener('abort', onAbort)
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve()
      } else {
        reject(new Error(`Не вдалося завантажити файл (${xhr.status}).`))
      }
    })
    xhr.addEventListener('error', () => {
      signal?.removeEventListener('abort', onAbort)
      reject(new Error('Не вдалося завантажити файл: помилка мережі.'))
    })
    xhr.addEventListener('abort', () => {
      signal?.removeEventListener('abort', onAbort)
      reject(new Error(UPLOAD_CANCELLED))
    })
    signal?.addEventListener('abort', onAbort)
    xhr.send(file)
  })
}

// getAdminNews loads one article with its translations for the editor.
export function getAdminNews(slug: string): Promise<AdminNews> {
  return request<AdminNews>(NEWS_API_URL, `/${encodeURIComponent(slug)}`)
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

// setLang adds lang= for ru and en; Ukrainian is the API default.
function setLang(query: URLSearchParams, lang: Lang): void {
  if (lang !== 'uk') query.set('lang', lang)
}

// langQuery is the ?lang= suffix of a path without other parameters.
function langQuery(lang: Lang): string {
  return lang === 'uk' ? '' : `?lang=${lang}`
}
