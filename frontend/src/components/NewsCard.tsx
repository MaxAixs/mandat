// TODO: restore `import { Eye } from 'lucide-react'` when view counts are shown again.
import { Link } from 'react-router'

import { useLang, useLocalizedPath, useT } from '@/i18n/hooks'
import { LANG_HTML } from '@/i18n/langs'
import type { Article } from '@/types'

export default function NewsCard({
  article,
  large,
  showCategory = true,
}: {
  article: Article
  large?: boolean
  showCategory?: boolean
}) {
  const prominent = large ?? false
  const t = useT()
  const localize = useLocalizedPath()
  // Texts not yet translated into the page language keep their own lang attribute.
  const pageLang = useLang()
  const textLang = article.lang && article.lang !== pageLang ? LANG_HTML[article.lang] : undefined

  return (
    <Link
      to={localize(`/news/${encodeURIComponent(article.id)}`)}
      aria-label={t.news.readArticle(article.title)}
      className={`flex no-underline text-mandat-text focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-mandat-red-bright ${
        prominent ? 'lg:col-span-2 lg:row-span-2' : ''
      }`}
    >
      <article className="flex w-full flex-1 flex-col border border-mandat-line bg-mandat-surface transition-all duration-200 hover:-translate-y-1 hover:border-mandat-red-bright">
        <div
          className={
            prominent
              ? 'relative aspect-[30/11] overflow-hidden lg:aspect-auto lg:min-h-[216px] lg:flex-1'
              : 'relative aspect-[70/33] overflow-hidden'
          }
        >
          {article.coverUrl ? (
            <img
              src={article.coverUrl}
              alt=""
              loading="lazy"
              className="absolute inset-0 w-full h-full object-cover"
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
          {showCategory && (
            <span className="absolute top-3.5 left-3.5 z-10 font-display text-[11px] tracking-[2px] uppercase px-3 py-1 bg-mandat-red text-white">
              {t.categories[article.category] ?? article.category}
            </span>
          )}
        </div>
        <div className={prominent ? 'p-[18px] pb-[14px] flex flex-col' : 'p-[18px] pb-[14px] flex flex-col flex-1'}>
          <h3 lang={textLang} className={`font-semibold leading-[1.15] tracking-[0.01em] ${prominent ? 'text-[18px]' : 'text-[15px]'}`}>
            {article.title}
          </h3>
          <p lang={textLang} className="text-mandat-muted mt-2.5 text-[13px]">{article.excerpt}</p>
          <div
            className={`flex gap-4 border-t border-mandat-line uppercase tracking-wider text-mandat-muted ${
              prominent ? 'mt-4 pt-[10px] text-[11px]' : 'mt-[22px] pt-[13px] text-[11px]'
            }`}
          >
            {/* TODO: uncomment to show view counts again when the time comes.
            <span className="inline-flex items-center gap-1.5 text-mandat-red-bright">
              <Eye className="size-3.5" aria-hidden="true" />
              {article.views}
            </span>
            */}
            <span>{article.publishedAt}</span>
            {article.comments && <span>{article.comments}</span>}
          </div>
        </div>
      </article>
    </Link>
  )
}
