// Stored file names of covers and article photos. The rules mirror normalizeFileName in
// backend/internal/service/news.go: the name is kept as typed (Cyrillic, spaces), a typed
// image extension is dropped, and the server numbers a taken name (-2, -3, …).

export const MAX_FILE_NAME_LENGTH = 100

const IMAGE_EXTENSIONS = new Set(['jpg', 'jpeg', 'png', 'webp', 'gif'])

// eslint-disable-next-line no-control-regex
const FORBIDDEN = /[/\\?#%"<>|*\u0000-\u001f\u007f-\u009f]/

// A stored cover or photo URL: https://<storage>/covers/<name>.<ext> or …/images/<name>.<ext>;
// a pending upload key (pending/images/…) is not a URL and has no name yet.
const STORED_FILE = /^https?:\/\/[^/]+\/(?:.+\/)?(?:covers|images)\/([^/]+)\.[a-z0-9]+$/i

/** The name the server stores: trimmed, without a typed image extension; '' means automatic. */
export function normalizeFileName(raw: string): string {
  const name = raw.trim()
  const dot = name.lastIndexOf('.')
  if (dot > 0 && IMAGE_EXTENSIONS.has(name.slice(dot + 1).toLowerCase())) {
    return name.slice(0, dot).trim()
  }

  return name
}

/** Checks a typed file name; null means it is fine (an empty one is automatic). */
export function validateFileName(raw: string): string | null {
  const trimmed = raw.trim()
  if (!trimmed) return null
  if (trimmed.startsWith('.')) return 'Назва файлу не може починатися з крапки.'

  const name = normalizeFileName(trimmed)
  if (Array.from(name).length > MAX_FILE_NAME_LENGTH) {
    return `Назва файлу має бути не довшою за ${MAX_FILE_NAME_LENGTH} символів.`
  }
  if (name.includes('..') || FORBIDDEN.test(name)) {
    return 'Назва файлу не може містити / \\ ? # % " < > | * або дві крапки поспіль.'
  }

  return null
}

/** The stored name of a cover or photo URL; '' for anything else. */
export function fileNameFromUrl(url: string): string {
  const match = STORED_FILE.exec(url)
  if (!match) return ''

  try {
    return decodeURIComponent(match[1])
  } catch {
    return ''
  }
}
