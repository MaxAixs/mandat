import { ChevronLeft, ChevronRight, LoaderCircle, RefreshCw } from 'lucide-react'

import NewsCard from '@/components/NewsCard'
import { Button } from '@/components/ui/button'
import useHomeFeed from '@/hooks/use-home-feed'
import { useT } from '@/i18n/hooks'

const HOME_NEWS_PAGE_LIMIT = 6

export default function News() {
  const { articles, loading, error, page, hasNextPage, retry, nextPage, previousPage } =
    useHomeFeed(HOME_NEWS_PAGE_LIMIT)
  const t = useT()

  return (
    <section id="news" className="pt-9 pb-4">
      <div className="mx-auto max-w-[1240px] px-4 sm:px-6">
        <div className="flex items-baseline justify-between mb-3">
          <h2 className="text-[22px] sm:text-[34px] leading-tight tracking-[1px] font-semibold">
            <span className="inline-block w-2 h-[1cap] bg-mandat-red-bright mr-3.5 align-baseline" />
            {t.news.mainNews}
          </h2>
        </div>

        {loading ? (
          <div className="flex items-center justify-center gap-3 min-h-40 border border-mandat-line bg-mandat-surface text-mandat-muted">
            <LoaderCircle className="size-5 animate-spin" aria-hidden="true" />
            <span>{t.news.loading}</span>
          </div>
        ) : error ? (
          <div className="flex flex-col items-center justify-center gap-4 min-h-40 border border-mandat-line bg-mandat-surface px-6 text-center">
            <p role="alert" className="text-mandat-muted">
              {error}
            </p>
            <button
              type="button"
              onClick={() => void retry()}
              className="inline-flex items-center gap-2 border border-mandat-line px-4 py-2 text-mandat-text transition-colors hover:border-mandat-red-bright"
            >
              <RefreshCw className="size-4" aria-hidden="true" />
              {t.news.retry}
            </button>
          </div>
        ) : articles.length === 0 ? (
          <div className="flex items-center justify-center min-h-40 border border-mandat-line bg-mandat-surface px-6 text-center text-mandat-muted">
            {t.news.empty}
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-6 md:grid-cols-2 lg:grid-cols-3">
            {articles.map((article, index) => (
              <NewsCard
                key={article.id}
                article={article}
                large={page === 1 && index === 0 && Boolean(article.mainEvent)}
              />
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
      </div>
    </section>
  )
}
