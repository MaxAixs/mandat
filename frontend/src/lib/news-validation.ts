// Relative imports keep this module loadable by the node:test suites without the alias.
import { MAX_IMAGE_BYTES, MAX_VIDEO_BYTES, IMAGE_TYPES, VIDEO_TYPES } from '../api/news'
import { isLang } from '../i18n/langs'
import { hasVisibleText } from './rich-text'
import type { NewsFormValues } from '@/types'

export type NewsValidationErrors = Partial<Record<keyof NewsFormValues, string>>

// Limits of the SEO description, photo credits and the article author; they mirror the backend.
// A draft may keep up to MAX_META_DESCRIPTION_LENGTH, publishing needs at most
// MAX_PUBLISHED_META_DESCRIPTION_LENGTH.
export const MAX_META_DESCRIPTION_LENGTH = 300
export const MAX_PUBLISHED_META_DESCRIPTION_LENGTH = 160
export const MAX_TAB_TITLE_LENGTH = 120
// HTML maxLength counts UTF-16 code units, so allow two units per rune (e.g. emoji).
export const MAX_TAB_TITLE_INPUT_LENGTH = MAX_TAB_TITLE_LENGTH * 2
export const MAX_CAPTION_LENGTH = 300
export const MAX_AUTHOR_LENGTH = 100

export function validateNewsPayload(values: NewsFormValues): NewsValidationErrors {
  const errors: NewsValidationErrors = {}

  if (!values.title.trim()) {
    errors.title = 'Введіть заголовок новини.'
  }
  if (Array.from(values.tab_title?.trim() ?? '').length > MAX_TAB_TITLE_LENGTH) {
    errors.tab_title = `Заголовок вкладки має бути не довшим за ${MAX_TAB_TITLE_LENGTH} символів.`
  }
  if (!values.category) {
    errors.category = 'Оберіть категорію.'
  }
  const scheduled = typeof values.publish_at === 'string'
  if ((values.status === 'published' || scheduled) && !hasVisibleText(values.text)) {
    errors.text = 'Додайте текст перед публікацією.'
  }
  // An empty or malformed time gives NaN, which is not in the future either.
  if (scheduled && !(Date.parse(values.publish_at ?? '') > Date.now())) {
    errors.publish_at = 'Оберіть дату й час у майбутньому.'
  }
  if (!isLang(values.language)) {
    errors.language = 'Оберіть мову оригіналу.'
  }
  if (values.cover_url && !isHttpUrl(values.cover_url)) {
    errors.cover_url = 'Введіть коректне посилання, яке починається з http:// або https://.'
  }
  if (values.source_url && !isHttpUrl(values.source_url)) {
    errors.source_url = 'Введіть коректне посилання, яке починається з http:// або https://.'
  }
  if (values.source_url && !values.source?.trim()) {
    errors.source = 'Вкажіть назву джерела, якщо додаєте посилання.'
  }
  if ((values.author?.trim().length ?? 0) > MAX_AUTHOR_LENGTH) {
    errors.author = `Ім'я автора має бути не довшим за ${MAX_AUTHOR_LENGTH} символів.`
  }
  if (values.video_url && !isHttpUrl(values.video_url)) {
    errors.video_url = 'Введіть коректне посилання на YouTube або Vimeo.'
  }
  if ((values.video_key || values.video_url) && (values.video_caption?.trim().length ?? 0) > MAX_CAPTION_LENGTH) {
    errors.video_caption = `Підпис має бути не довшим за ${MAX_CAPTION_LENGTH} символів.`
  }
  const metaLength = values.meta_description?.trim().length ?? 0
  const publishing = values.status === 'published' || scheduled
  if (metaLength > MAX_META_DESCRIPTION_LENGTH) {
    errors.meta_description = `SEO-опис має бути не довшим за ${MAX_META_DESCRIPTION_LENGTH} символів.`
  } else if (publishing && metaLength === 0) {
    errors.meta_description = 'Заповніть SEO-опис перед публікацією.'
  } else if (publishing && metaLength > MAX_PUBLISHED_META_DESCRIPTION_LENGTH) {
    errors.meta_description = `SEO-опис має бути не довшим за ${MAX_PUBLISHED_META_DESCRIPTION_LENGTH} символів.`
  }
  if ((values.cover_caption?.trim().length ?? 0) > MAX_CAPTION_LENGTH) {
    errors.cover_caption = `Підпис має бути не довшим за ${MAX_CAPTION_LENGTH} символів.`
  }
  if ((values.cover_author?.trim().length ?? 0) > MAX_AUTHOR_LENGTH) {
    errors.cover_author = `Ім'я автора має бути не довшим за ${MAX_AUTHOR_LENGTH} символів.`
  }

  return errors
}

// validateVideoFile checks a picked video before it is uploaded; null means ok.
export function validateVideoFile(file: { type: string; size: number }): string | null {
  if (!VIDEO_TYPES.includes(file.type)) return 'Підтримуються лише відео MP4 або WebM.'
  if (file.size <= 0) return 'Файл відео порожній.'
  if (file.size > MAX_VIDEO_BYTES) return 'Відео не може бути більшим за 500 МБ.'

  return null
}

// validateImageFile checks a picked image before it is uploaded; null means ok.
export function validateImageFile(file: { type: string; size: number }): string | null {
  if (!IMAGE_TYPES.includes(file.type)) return 'Підтримуються лише фото JPG, PNG, WebP або GIF.'
  if (file.size <= 0) return 'Файл фото порожній.'
  if (file.size > MAX_IMAGE_BYTES) return 'Фото не може бути більшим за 10 МБ.'

  return null
}

// validateImageLink checks a pasted image link; null means ok.
export function validateImageLink(url: string): string | null {
  return isHttpUrl(url.trim()) ? null : 'Введіть коректне посилання на зображення.'
}

function isHttpUrl(value: string): boolean {
  try {
    const url = new URL(value)
    return url.protocol === 'http:' || url.protocol === 'https:'
  } catch {
    return false
  }
}
