import { useCallback, useEffect, useRef, useState } from 'react'

import { getNewsErrorMessage, listArchiveImages } from '@/api/news'
import type { ArchiveImage } from '@/types'

// The server is searched this long after the editor stops typing.
const SEARCH_DELAY_MS = 300

// useImageArchive loads the image archive page by page; a changed query starts over from
// the first page once the editor stops typing.
export default function useImageArchive(query: string) {
  const [items, setItems] = useState<ArchiveImage[]>([])
  const [page, setPage] = useState(0)
  const [hasMore, setHasMore] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [search, setSearch] = useState(query.trim())
  // Bumped to load the first page again although the search is the same.
  const [version, setVersion] = useState(0)
  const controller = useRef<AbortController | null>(null)
  // The page asked for last, so a retry repeats exactly the request that failed.
  const requested = useRef(1)

  useEffect(() => {
    const trimmed = query.trim()
    if (trimmed === search) return

    const timer = setTimeout(() => setSearch(trimmed), SEARCH_DELAY_MS)
    return () => clearTimeout(timer)
  }, [query, search])

  const load = useCallback(
    async (nextPage: number) => {
      controller.current?.abort()
      requested.current = nextPage
      const current = new AbortController()
      controller.current = current
      setLoading(true)
      setError(null)

      try {
        const result = await listArchiveImages({ page: nextPage, q: search }, current.signal)
        if (current.signal.aborted) return
        setItems((previous) => (nextPage === 1 ? result.items : [...previous, ...result.items]))
        setPage(nextPage)
        setHasMore(result.has_more)
      } catch (loadError) {
        if (!current.signal.aborted) setError(getNewsErrorMessage(loadError))
      } finally {
        if (!current.signal.aborted) setLoading(false)
      }
    },
    [search],
  )

  useEffect(() => {
    void load(1)
    return () => controller.current?.abort()
  }, [load, version])

  return {
    items,
    hasMore,
    loading,
    error,
    loadMore: () => void load(page + 1),
    retry: () => void load(requested.current),
    /** Loads the first page without a search; the caller clears its query as well. */
    startOver: () => {
      setSearch('')
      setVersion((current) => current + 1)
    },
  }
}
