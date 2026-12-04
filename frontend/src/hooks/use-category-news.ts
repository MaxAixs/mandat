import { useCallback } from 'react'

import { getFeedNews } from '@/api'
import usePagedNews from '@/hooks/use-paged-news'
import { useLang } from '@/i18n/hooks'
import type { Category } from '@/types'

const DEFAULT_PAGE_LIMIT = 20

// useCategoryNews pages through the public feed, optionally filtered by rubric.
// The language comes from the page; switching it reloads the current page.
export default function useCategoryNews(category: Category | null, limit = DEFAULT_PAGE_LIMIT) {
  const lang = useLang()
  const load = useCallback(
    (page: number, pageLimit: number) => getFeedNews(category, page, pageLimit, lang),
    [category, lang],
  )

  return usePagedNews(load, limit, category)
}
