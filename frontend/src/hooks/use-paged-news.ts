import { useCallback, useEffect, useRef, useState } from 'react'

import type { CategoryNewsData } from '@/api'
import { getNewsErrorMessage } from '@/api/news'

// usePagedNews pages through a news source. A change of resetKey returns to page 1;
// load must be stable for a given source (wrap it in useCallback).
export default function usePagedNews(
  load: (page: number, limit: number) => Promise<CategoryNewsData>,
  limit: number,
  resetKey: unknown,
) {
  const [data, setData] = useState<CategoryNewsData>({
    articles: [],
    page: 1,
    limit,
  })
  const [page, setPage] = useState(1)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const requestId = useRef(0)

  const loadNews = useCallback(async () => {
    const currentRequest = ++requestId.current
    setLoading(true)
    setError(null)

    try {
      const result = await load(page, limit)
      if (currentRequest === requestId.current) setData(result)
    } catch (loadError) {
      if (currentRequest === requestId.current) {
        setData({ articles: [], page, limit })
        setError(getNewsErrorMessage(loadError))
      }
    } finally {
      if (currentRequest === requestId.current) setLoading(false)
    }
  }, [load, page, limit])

  useEffect(() => {
    setPage(1)
  }, [resetKey])

  useEffect(() => {
    void loadNews()
  }, [loadNews])

  const hasNextPage = data.articles.length === limit
  const nextPage = useCallback(() => {
    if (hasNextPage) setPage((current) => current + 1)
  }, [hasNextPage])
  const previousPage = useCallback(() => {
    setPage((current) => Math.max(1, current - 1))
  }, [])

  return {
    ...data,
    loading,
    error,
    page,
    hasNextPage,
    retry: loadNews,
    nextPage,
    previousPage,
  }
}
