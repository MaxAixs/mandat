/** Site languages: Ukrainian has no URL prefix, the others live under /ru and /en. */

export type Lang = 'ua' | 'ru' | 'en'

export const LANGS: Lang[] = ['ua', 'ru', 'en']
export const DEFAULT_LANG: Lang = 'ua'

/** Switcher labels. */
export const LANG_LABELS: Record<Lang, string> = { ua: 'УКР', ru: 'РОС', en: 'ENG' }

/** Intl locales for dates and numbers. */
export const LANG_LOCALES: Record<Lang, string> = { ua: 'uk-UA', ru: 'ru-RU', en: 'en-GB' }

/** HTML lang values: the site code ua is the language code uk in BCP 47. */
export const LANG_HTML: Record<Lang, string> = { ua: 'uk', ru: 'ru', en: 'en' }

/** isLang narrows an unknown value (an API field, a URL part) to a site language. */
export function isLang(value: unknown): value is Lang {
  return value === 'ua' || value === 'ru' || value === 'en'
}

// PREFIXED_LANGS are the languages that live under a URL prefix.
const PREFIXED_LANGS: Lang[] = ['ru', 'en']

/** langFromPath reads the language from a pathname prefix: /ru/... -> ru, anything else -> ua. */
export function langFromPath(pathname: string): Lang {
  const segment = pathname.split('/')[1]
  return PREFIXED_LANGS.find((lang) => lang === segment) ?? DEFAULT_LANG
}

/** stripLangPrefix removes a /ru or /en prefix: /ru/news/x -> /news/x, /ru -> /. */
export function stripLangPrefix(pathname: string): string {
  const lang = langFromPath(pathname)
  if (lang === DEFAULT_LANG) return pathname

  const rest = pathname.slice(lang.length + 1)
  return rest === '' || rest === '/' ? '/' : rest
}

/**
 * localizePath prefixes an unprefixed site path for lang: (/news/x, ru) -> /ru/news/x,
 * (/, en) -> /en, ua keeps the path. Query and hash are kept.
 */
export function localizePath(path: string, lang: Lang): string {
  if (lang === DEFAULT_LANG) return path

  const suffixStart = path.search(/[?#]/)
  const pathname = suffixStart === -1 ? path : path.slice(0, suffixStart)
  const suffix = suffixStart === -1 ? '' : path.slice(suffixStart)
  return (pathname === '/' || pathname === '' ? `/${lang}` : `/${lang}${pathname}`) + suffix
}
