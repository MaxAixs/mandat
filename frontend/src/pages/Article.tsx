import { useEffect } from 'react'
// TODO: restore Eye in this import when view counts are shown again.
import { CalendarDays, LoaderCircle, RefreshCw } from 'lucide-react'
import { useNavigate, useParams } from 'react-router'

import ArticleImage from '@/components/ArticleImage'
import ArticleTags from '@/components/ArticleTags'
import ArticleVideo from '@/components/ArticleVideo'
import PhotoCaption from '@/components/PhotoCaption'
import useDocumentMeta from '@/hooks/use-document-meta'
import usePublicArticle from '@/hooks/use-public-article'
import { useLang, useT } from '@/i18n/hooks'
import { LANG_HTML, localizePath } from '@/i18n/langs'
import { placeMedia } from '@/lib/media-placement'
import Footer from '@/sections/Footer'
import Header from '@/sections/Header'
import type { ArticleDetail } from '@/types'

const textClassName = 'whitespace-pre-line text-[17px] leading-8 text-mandat-text'

export function ArticleContent({ article }: { article: ArticleDetail }) {
  const images = article.images ?? []
  const segments = placeMedia(article.text, { hasVideo: Boolean(article.video), imageCount: images.length })
  const t = useT()
  // An article not yet translated into the page language keeps its own lang attribute.
  const pageLang = useLang()
  const textLang = article.lang && article.lang !== pageLang ? LANG_HTML[article.lang] : undefined
  useDocumentMeta(article.title, article.metaDescription || article.excerpt)

  return (
    <article className="w-full pb-8 md:pb-12">
      <div className="mx-auto w-full max-w-[900px] px-6">
        <figure className="mt-6 md:mt-8">
          <div className="relative h-[280px] w-full overflow-hidden border-y border-mandat-line bg-mandat-surface-2 sm:h-[340px] md:h-[380px]">
            {article.coverUrl ? (
              <img
                src={article.coverUrl}
                alt={article.coverCaption || article.title}
                className="h-full w-full object-cover"
              />
            ) : (
              <>
                <div
                  className="absolute inset-0"
                  style={{
                    background: `
                      linear-gradient(160deg, rgba(23,25,28,0.2), rgba(23,25,28,0.85)),
                      repeating-linear-gradient(45deg, #262a31 0 14px, #1d2025 14px 28px)
                    `,
                  }}
                />
                <div
                  className="absolute inset-0"
                  style={{ background: 'radial-gradient(circle at 80% 20%, rgba(179,35,58,0.35), transparent 55%)' }}
                />
              </>
            )}
          </div>
          {article.coverUrl && <PhotoCaption caption={article.coverCaption} author={article.coverAuthor} />}
        </figure>

        <h1 lang={textLang} className="mt-6 text-left text-[30px] font-bold leading-tight tracking-[0.01em] md:mt-8 md:text-[40px]">
          {article.title}
        </h1>

        <div className="mt-5 flex flex-wrap items-center justify-between gap-x-6 gap-y-2 border-b border-mandat-line pb-2 text-[13px] uppercase tracking-wider text-mandat-muted">
          {article.source && (
            <span>
              {t.article.source}{' '}
              {article.sourceUrl ? (
                <a
                  href={article.sourceUrl}
                  target="_blank"
                  rel="noreferrer"
                  className="text-mandat-red-bright no-underline hover:underline"
                >
                  {article.source}
                </a>
              ) : (
                article.source
              )}
            </span>
          )}
          <div className="inline-flex flex-wrap items-center gap-x-6 gap-y-2 ml-auto">
            <span className="inline-flex items-center gap-2">
              <CalendarDays className="size-4" aria-hidden="true" />
              {article.publishedAt}
            </span>
            {/* TODO: uncomment to show view counts again when the time comes.
            <span className="inline-flex items-center gap-2 text-mandat-red-bright">
              <Eye className="size-4" aria-hidden="true" />
              {article.views}
            </span>
            */}
          </div>
        </div>
        {article.video || images.length > 0 ? (
          <div lang={textLang} className="mt-8 space-y-8">
            {segments.map((segment, position) => {
              switch (segment.type) {
                case 'text':
                  return (
                    <div key={`text-${position}`} className={textClassName}>
                      {segment.text}
                    </div>
                  )
                case 'video':
                  return article.video ? (
                    <ArticleVideo key="video" video={article.video} title={article.title} poster={article.coverUrl} />
                  ) : null
                case 'image':
                  return (
                    <ArticleImage
                      key={`image-${segment.index}`}
                      src={images[segment.index].url}
                      alt={article.title}
                      caption={images[segment.index].caption}
                      author={images[segment.index].author}
                    />
                  )
              }
            })}
          </div>
        ) : (
          <div lang={textLang} className={`mt-8 ${textClassName}`}>{article.text}</div>
        )}
        {article.tags && <ArticleTags tags={article.tags} />}
      </div>
    </article>
  )
}

export default function Article() {
  const { slug } = useParams<{ slug: string }>()
  const { article, loading, error, retry } = usePublicArticle(slug)
  const t = useT()
  const navigate = useNavigate()
  const lang = useLang()
  const currentSlug = article?.id

  // An old link still opens the article; the address bar then shows its current link.
  useEffect(() => {
    if (currentSlug && slug && currentSlug !== slug) {
      navigate(localizePath(`/news/${encodeURIComponent(currentSlug)}`, lang), { replace: true })
    }
  }, [currentSlug, slug, navigate, lang])

  useEffect(() => {
    window.scrollTo({ top: 0, behavior: 'instant' })
  }, [slug])

  return (
    <div className="min-h-screen bg-mandat-bg text-mandat-text">
      <Header />
      <main className="min-h-[60vh]">
        {loading ? (
          <div role="status" aria-live="polite" className="flex min-h-[50vh] items-center justify-center gap-3 px-6 text-mandat-muted">
            <LoaderCircle className="size-5 animate-spin" aria-hidden="true" />
            <span>{t.article.loading}</span>
          </div>
        ) : error ? (
          <div className="mx-auto flex min-h-[50vh] max-w-[900px] flex-col items-center justify-center gap-5 px-6 text-center">
            <p role="alert" className="text-mandat-muted">{error}</p>
            <button
              type="button"
              disabled={loading}
              onClick={() => void retry()}
              className="inline-flex items-center gap-2 border border-mandat-line px-4 py-2 text-mandat-text transition-colors hover:border-mandat-red-bright disabled:cursor-not-allowed disabled:opacity-50"
            >
              <RefreshCw className="size-4" aria-hidden="true" />
              {t.news.retry}
            </button>
          </div>
        ) : article ? (
          <ArticleContent article={article} />
        ) : null}
      </main>
      <Footer />
    </div>
  )
}
