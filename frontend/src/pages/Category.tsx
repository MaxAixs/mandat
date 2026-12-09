import { useEffect, useState } from 'react'
import { ChevronLeft, ChevronRight, LoaderCircle, RefreshCw } from 'lucide-react'

import { getCategoryLatestNews } from '@/api'
import NewsCard from '@/components/NewsCard'
import { Button } from '@/components/ui/button'
import useCategoryNews from '@/hooks/use-category-news'
import Footer from '@/sections/Footer'
import Header from '@/sections/Header'
import LatestNews from '@/sections/LatestNews'
import { useLang, useT } from '@/i18n/hooks'
import type { Category, LatestNewsItem } from '@/types'

// A rubric shows six cards: one prominent plus five regular ones.
// The «Всі новини» feed keeps the default page of twenty.
const CATEGORY_PAGE_LIMIT = 6

export default function CategoryPage({ category }: { category: Category }) {
  const {
    articles,
    loading,
    error,
    page,
    hasNextPage,
    retry,
    nextPage,
    previousPage,
  } = useCategoryNews(category, CATEGORY_PAGE_LIMIT)
  const t = useT()
  const lang = useLang()
  const [latest, setLatest] = useState<{ category: Category; lang: string; items: LatestNewsItem[] } | null>(null)

  useEffect(() => {
    let cancelled = false

    getCategoryLatestNews(category, lang).then(
      (items) => {
        if (!cancelled) setLatest({ category, lang, items })
      },
      () => {
        // The strip stays hidden when the feed is unavailable.
      },
    )

    return () => {
      cancelled = true
    }
  }, [category, lang])

  const main = articles.find((article) => article.mainEvent)
  const rest = main ? articles.filter((article) => article.id !== main.id) : articles

  return (
    <div className="min-h-screen bg-mandat-bg text-mandat-text">
      <Header />
      <main className="mx-auto min-h-[60vh] max-w-[1240px] px-4 sm:px-6 pt-4 pb-9">
        <div className="mb-3">
          <h1 className="text-[30px] font-bold leading-tight tracking-[1px] md:text-[42px]">
            <span className="inline-block w-2 h-[1cap] bg-mandat-red-bright mr-3.5 align-baseline" />
            {t.categories[category]}
          </h1>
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
          <div className="grid grid-cols-1 gap-6 md:grid-cols-2 lg:grid-cols-3">
            {main && <NewsCard article={main} large showCategory={false} />}
            {rest.map((article) => (
              <NewsCard key={article.id} article={article} large={false} showCategory={false} />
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
      <LatestNews items={latest !== null && latest.category === category && latest.lang === lang ? latest.items : []} />
      <Footer />
    </div>
  )
}
