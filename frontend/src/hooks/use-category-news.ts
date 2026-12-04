import { useCallback } from 'react'

import { getFeedNews } from '@/api'
import usePagedNews from '@/hooks/use-paged-news'
import type { Category } from '@/types'

const DEFAULT_PAGE_LIMIT = 20

// useCategoryNews pages through the public feed, optionally filtered by rubric.
export default function useCategoryNews(category: Category | null, limit = DEFAULT_PAGE_LIMIT) {
  const load = useCallback((page: number, pageLimit: number) => getFeedNews(category, page, pageLimit), [category])

  return usePagedNews(load, limit, category)
}
