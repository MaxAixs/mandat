import { useEffect, useState } from 'react'
import { LoaderCircle } from 'lucide-react'
import { useSearchParams } from 'react-router'

import { searchNews } from '@/api'
import NewsCard from '@/components/NewsCard'
import { useLang, useT } from '@/i18n/hooks'
import Footer from '@/sections/Footer'
import Header from '@/sections/Header'
import type { Article } from '@/types'

const DEBOUNCE_MS = 250
// Mirrors the backend cap on a search query.
const MAX_QUERY_LENGTH = 40

// The results belong to the query and language they were loaded for, so a stale answer is never shown.
interface SearchState {
  key: string
  articles: Article[]
  failed: boolean
}

export default function Search() {
  const [searchParams, setSearchParams] = useSearchParams()
  const value = searchParams.get('q') ?? ''
  const query = value.trim()
  const lang = useLang()
  const t = useT()
  const key = `${lang}|${query}`
  const [result, setResult] = useState<SearchState | null>(null)

  useEffect(() => {
    window.scrollTo({ top: 0, behavior: 'instant' })
  }, [])

  useEffect(() => {
    document.title = t.search.title
  }, [t])

  useEffect(() => {
    if (query === '') return

    const controller = new AbortController()
    const timer = setTimeout(() => {
      searchNews(query, { signal: controller.signal, lang }).then(
        (articles) => setResult({ key, articles, failed: false }),
        () => {
          if (!controller.signal.aborted) setResult({ key, articles: [], failed: true })
        },
      )
    }, DEBOUNCE_MS)

    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [query, lang, key])

  const current = query !== '' && result?.key === key ? result : null
  const loading = query !== '' && current === null

  return (
    <div className="flex min-h-screen flex-col bg-mandat-bg text-mandat-text">
      <Header />
      <main className="mx-auto w-[90%] max-w-[1116px] flex-1 px-6 pb-20 pt-12 md:pt-20">
        <div className="mx-auto max-w-[680px]">
          <input
            type="search"
            aria-label={t.search.label}
            placeholder={t.search.placeholder}
            maxLength={MAX_QUERY_LENGTH}
            autoFocus
            value={value}
            onChange={(event) => {
              const next = event.target.value
              setSearchParams(next === '' ? {} : { q: next }, { replace: true })
            }}
            className="h-14 w-full border border-mandat-line bg-mandat-surface px-5 text-[18px] text-mandat-text outline-none transition-colors focus:border-mandat-red-bright md:h-16 md:text-[20px]"
          />
        </div>

        <div className="mt-10 md:mt-14" aria-live="polite">
          {loading ? (
            <div role="status" className="flex justify-center text-mandat-muted">
              <LoaderCircle className="size-6 animate-spin" aria-label={t.search.searching} />
            </div>
          ) : current?.failed ? (
            <p role="alert" className="text-center text-mandat-muted">{t.search.failed}</p>
          ) : current && current.articles.length === 0 ? (
            <p className="text-center text-mandat-muted">{t.search.nothingFound}</p>
          ) : current ? (
            <div className="grid gap-[18px] sm:grid-cols-2 lg:grid-cols-3">
              {current.articles.map((article) => (
                <NewsCard key={article.id} article={article} showCategory />
              ))}
            </div>
          ) : null}
        </div>
      </main>
      <Footer />
    </div>
  )
}
