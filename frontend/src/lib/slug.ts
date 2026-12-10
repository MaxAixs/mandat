// Article links, kept in step with backend/internal/service/slug.go: the editor's placeholder
// shows exactly the link the server derives from the title.

/** MAX_SLUG_LENGTH caps the article link. */
export const MAX_SLUG_LENGTH = 100

// Only the first words of the page are searched for the link keyword.
const KEYWORD_WORDS = 100
// Shorter words (prepositions, conjunctions) are not keywords.
const MIN_KEYWORD_LENGTH = 3
// Two words sharing at least this many leading letters are forms of one word (бюджет, бюджету).
const MIN_STEM_LENGTH = 4

const SLUG_PATTERN = /^[a-z]+(-[a-z]+)*$/

const UK_TO_LATIN: Record<string, string> = {
  а: 'a', б: 'b', в: 'v', г: 'h', ґ: 'g', д: 'd',
  е: 'e', є: 'ie', ж: 'zh', з: 'z', и: 'y', і: 'i',
  ї: 'i', й: 'i', к: 'k', л: 'l', м: 'm', н: 'n',
  о: 'o', п: 'p', р: 'r', с: 's', т: 't', у: 'u',
  ф: 'f', х: 'kh', ц: 'ts', ч: 'ch', ш: 'sh', щ: 'shch',
  ь: '', ю: 'iu', я: 'ia',
  ы: 'y', э: 'e', ё: 'e', ъ: '',
  // Apostrophes join a word in Ukrainian, so they vanish instead of splitting it.
  "'": '', ʼ: '', '’': '',
}

// slugify converts a title into a link: letters are transliterated; digits and
// everything else become a single dash.
export function slugify(title: string): string {
  let slug = ''
  for (const char of title.toLowerCase()) {
    const mapped = UK_TO_LATIN[char]
    if (mapped !== undefined) slug += mapped
    else if (char >= 'a' && char <= 'z') slug += char
    else slug += '-'
  }

  return slug.replace(/-+/g, '-').replace(/^-|-$/g, '')
}

// defaultSlug is the link the server gives an article whose field is left empty: the
// transliterated title, cut to MAX_SLUG_LENGTH at the last whole word.
export function defaultSlug(title: string): string {
  const slug = slugify(title)
  if (slug.length <= MAX_SLUG_LENGTH) return slug

  const cut = slug.slice(0, MAX_SLUG_LENGTH)
  if (slug[MAX_SLUG_LENGTH] === '-') return cut
  const dash = cut.lastIndexOf('-')

  return dash > 0 ? cut.slice(0, dash) : cut
}

// validateSlug explains why a link is rejected, or returns null for a valid one.
export function validateSlug(slug: string): string | null {
  if (!slug) return 'Вкажіть посилання'
  if (slug.length > MAX_SLUG_LENGTH) return `Посилання має бути не довше ${MAX_SLUG_LENGTH} символів`
  if (!SLUG_PATTERN.test(slug)) {
    return 'Лише малі латинські літери a-z і один дефіс між словами: без цифр, пробілів і символів на кшталт ? чи ='
  }

  return null
}

// slugHasKeyword reports whether a word of the link is also among the first 100 words of
// the page (title, description, text). Another form of the same word counts too.
export function slugHasKeyword(slug: string, pageText: string): boolean {
  if (!slug) return true
  const slugWords = slug.split('-').filter((word) => word.length >= MIN_KEYWORD_LENGTH)
  if (slugWords.length === 0) return false

  const pageWords = new Set(
    pageText
      .split(/\s+/)
      .filter(Boolean)
      .slice(0, KEYWORD_WORDS)
      .flatMap((word) => slugify(word).split('-'))
      .filter((word) => word.length >= MIN_KEYWORD_LENGTH),
  )

  return slugWords.some((word) => [...pageWords].some((pageWord) => sameWord(word, pageWord)))
}

function sameWord(a: string, b: string): boolean {
  if (a === b) return true
  const shorter = a.length <= b.length ? a : b
  const longer = shorter === a ? b : a

  return shorter.length >= MIN_STEM_LENGTH && longer.startsWith(shorter)
}
