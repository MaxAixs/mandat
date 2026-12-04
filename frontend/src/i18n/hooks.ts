import { useContext } from 'react'

import type { Dictionary } from './dictionary'
import { DICTIONARIES } from './dictionaries'
import { LanguageContext } from './language-context'
import { localizePath, type Lang } from './langs'

/** useLang returns the language of the current page. */
export function useLang(): Lang {
  return useContext(LanguageContext)
}

/** useT returns the interface strings of the current page language. */
export function useT(): Dictionary {
  return DICTIONARIES[useLang()]
}

/** useLocalizedPath returns a function that prefixes site paths for the current language. */
export function useLocalizedPath(): (path: string) => string {
  const lang = useLang()
  return (path) => localizePath(path, lang)
}
