import type { AdminNews } from '@/types'

/** The path under which the server shows the photos it keeps while the cloud storage is unavailable. */
const SERVER_MEDIA_PATH = '/media/'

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
