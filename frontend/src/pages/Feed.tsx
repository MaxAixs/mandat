import { useEffect, useState } from 'react'
import { ChevronLeft, ChevronRight, LoaderCircle, RefreshCw } from 'lucide-react'
import { Link } from 'react-router'

import { Button } from '@/components/ui/button'
import { CATEGORIES } from '@/constants'
import useCategoryNews from '@/hooks/use-category-news'
import { useLang, useLocalizedPath, useT } from '@/i18n/hooks'
import { LANG_HTML } from '@/i18n/langs'
import { cn } from '@/lib/utils'
import Footer from '@/sections/Footer'
import Header from '@/sections/Header'
import type { Category } from '@/types'

type FeedFilter = Category | null

// Rubric filter buttons: «all news» and every rubric of CATEGORIES,
// so the next rubric appears here automatically.
const FILTERS: FeedFilter[] = [null, ...CATEGORIES]

export default function Feed() {
  const [filter, setFilter] = useState<FeedFilter>(null)
  const {
    articles,
    loading,
    error,
    page,
    hasNextPage,
    retry,
    nextPage,
    previousPage,
  } = useCategoryNews(filter)
  const t = useT()
  const localize = useLocalizedPath()
  const pageLang = useLang()
  const filterLabel = (value: FeedFilter) => (value ? t.categories[value] : t.news.allNews)

  useEffect(() => {
    window.scrollTo({ top: 0, behavior: 'instant' })
  }, [])

  return (
    <div className="min-h-screen bg-mandat-bg text-mandat-text">
      <Header />
      <main className="mx-auto min-h-[60vh] w-[90%] max-w-[1116px] px-6 py-[72px]">
        <h1 className="sr-only">{filterLabel(filter)}</h1>

        <div className="mb-3 flex flex-wrap gap-2.5" role="group" aria-label={t.news.filterLabel}>
          {FILTERS.map((option) => (
            <button
              key={option ?? 'all'}
              type="button"
              aria-pressed={filter === option}
              onClick={() => setFilter(option)}
              className={cn(
                'border px-4 py-2 font-display text-[13px] uppercase tracking-[1px] transition-colors',
                filter === option
                  ? 'border-mandat-red-bright text-mandat-text'
                  : 'border-mandat-line text-mandat-muted hover:border-mandat-red-bright hover:text-mandat-text',
              )}
            >
              {filterLabel(option)}
            </button>
          ))}
        </div>

        {loading ? (
          <div role="status" aria-live="polite" className="flex min-h-40 items-center justify-center gap-3 border border-mandat-line bg-mandat-surface text-mandat-muted">
            <LoaderCircle className="size-5 animate-spin" aria-hidden="true" />
            <span>{t.news.loading}</span>
          </div>
        ) : error ? (
          <div className="flex min-h-40 flex-col items-center justify-center gap-4 border border-mandat-line bg-mandat-surface px-6 text-center">
            <p role="alert" className="text-mandat-muted">{error}</p>
            <Button
              variant="outline"
              onClick={() => void retry()}
              className="rounded-none border-mandat-line bg-mandat-bg text-mandat-text hover:bg-mandat-surface-2"
            >
              <RefreshCw className="size-4" aria-hidden="true" />
              {t.news.retry}
            </Button>
          </div>
        ) : articles.length === 0 ? (
          <div className="flex min-h-40 items-center justify-center border border-mandat-line bg-mandat-surface px-6 text-center text-mandat-muted">
            {t.news.empty}
          </div>
        ) : (
          <div className="bg-mandat-surface border border-mandat-line divide-y divide-mandat-line">
            {articles.map((article) => (
              <Link
                key={article.id}
                to={localize(`/news/${encodeURIComponent(article.id)}`)}
                className="group block px-6 py-4 no-underline transition-colors hover:bg-mandat-surface-2"
              >
                <div className="text-[12px] tracking-[1px] text-mandat-muted uppercase">
                  <span>{article.publishedAt}</span>
                  <span> — {t.categories[article.category]}</span>
                </div>
                <div
                  lang={article.lang && article.lang !== pageLang ? LANG_HTML[article.lang] : undefined}
                  className="mt-1.5 text-[15px] font-semibold leading-snug text-mandat-text"
                >
                  <span className="relative inline-block before:absolute before:-left-3 before:top-0 before:h-full before:w-1 before:origin-top before:scale-y-0 before:bg-mandat-red-bright before:transition-transform before:duration-200 group-hover:before:scale-y-100">
                    {article.title}
                  </span>
                </div>
              </Link>
            ))}
          </div>
        )}

        <div className="mt-8 flex items-center justify-between border-t border-mandat-line pt-5 text-sm text-mandat-muted">
          <Button
            variant="outline"
            size="sm"
            disabled={page === 1 || loading}
            onClick={previousPage}
            className="rounded-none border-mandat-line bg-mandat-bg text-mandat-muted hover:bg-mandat-surface-2 hover:text-mandat-text"
          >
            <ChevronLeft className="size-4" />
            {t.news.previous}
          </Button>
          <span>{t.news.page(page)}</span>
          <Button
            variant="outline"
            size="sm"
            disabled={!hasNextPage || loading}
            onClick={nextPage}
            className="rounded-none border-mandat-line bg-mandat-bg text-mandat-muted hover:bg-mandat-surface-2 hover:text-mandat-text"
          >
            {t.news.next}
            <ChevronRight className="size-4" />
          </Button>
        </div>
      </main>
      <Footer />
    </div>
  )
}
