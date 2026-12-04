import { createContext } from 'react'

import { DEFAULT_LANG, type Lang } from './langs'

/** The language of the current page; outside a localized route it is Ukrainian. */
export const LanguageContext = createContext<Lang>(DEFAULT_LANG)
