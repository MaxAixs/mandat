import { useCallback, useEffect, useRef, useState } from 'react'

import { getHomeNews } from '@/api'
import type { HomeNewsData } from '@/api'
import { getNewsErrorMessage } from '@/api/news'
import { useLang } from '@/i18n/hooks'

const emptyNews: HomeNewsData = {
  latestNews: [],
  tickerItems: [],
  mainEvent: null,
}

// usePublicNews loads the home-page hero and strips in the page language.
export default function usePublicNews() {
  const lang = useLang()
  const [data, setData] = useState<HomeNewsData>(emptyNews)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const requestId = useRef(0)

  const loadNews = useCallback(async () => {
    const currentRequest = ++requestId.current
    setLoading(true)
    setError(null)

    try {
      const result = await getHomeNews(lang)
      if (currentRequest === requestId.current) setData(result)
    } catch (loadError) {
      if (currentRequest === requestId.current) {
        setData(emptyNews)
        setError(getNewsErrorMessage(loadError))
      }
    } finally {
      if (currentRequest === requestId.current) setLoading(false)
    }
  }, [lang])

  useEffect(() => {
    void loadNews()
  }, [loadNews])

  return { ...data, loading, error, retry: loadNews }
}
