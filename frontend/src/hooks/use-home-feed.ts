import { useCallback } from 'react'

import { getHomeFeedNews } from '@/api'
import usePagedNews from '@/hooks/use-paged-news'
import { useLang } from '@/i18n/hooks'

const DEFAULT_PAGE_LIMIT = 20

// useHomeFeed pages through the home-page cards (no hero article, lead main event first).
// The language comes from the page; switching it reloads the current page.
export default function useHomeFeed(limit = DEFAULT_PAGE_LIMIT) {
  const lang = useLang()
  const load = useCallback((page: number, pageLimit: number) => getHomeFeedNews(page, pageLimit, lang), [lang])

  return usePagedNews(load, limit, 'home')
}
