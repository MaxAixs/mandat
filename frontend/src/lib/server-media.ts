import type { AdminNews } from '@/types'

/** The path under which the server shows the photos it keeps while the cloud storage is unavailable. */
const SERVER_MEDIA_PATH = '/media/'

/** Tells the editor that a photo waits on the server for the cloud storage. */
export const KEPT_ON_SERVER =
  'Хмарне сховище недоступне. Фото збережено на сервері сайту, у хмару воно перейде автоматично.'

// savedOnServer reports that the save left a new cover or photo on the site's server.
export function savedOnServer(before: AdminNews | null, after: AdminNews): boolean {
  const known = before ? mediaUrls(before) : []
  return mediaUrls(after).some((url) => !known.includes(url) && isServerMedia(url))
}

function mediaUrls(article: AdminNews): string[] {
  return [article.cover_url, ...(article.images ?? []).map((image) => image.url)]
}

function isServerMedia(url: string): boolean {
  try {
    return new URL(url).pathname.startsWith(SERVER_MEDIA_PATH)
  } catch {
    return false
  }
}
