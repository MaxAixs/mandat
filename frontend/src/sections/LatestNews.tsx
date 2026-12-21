import { Link } from 'react-router'

import { useLang, useLocalizedPath, useT } from '@/i18n/hooks'
import { LANG_HTML } from '@/i18n/langs'
import { cn } from '@/lib/utils'
import type { LatestNewsItem } from '@/types'

export default function LatestNews({ items }: { items: LatestNewsItem[] }) {
  const t = useT()
  const localize = useLocalizedPath()
  const pageLang = useLang()
  if (items.length === 0) return null

  return (
    <section id="latest" className="pb-[72px]">
      <div className="mx-auto w-[90%] max-w-[1116px] px-4 sm:px-6">
        <div className="flex items-baseline justify-end mb-3">
          <h2 className="sr-only">{t.news.latestNews}</h2>
          <Link
            to={localize('/news')}
            className="font-display shrink-0 whitespace-nowrap text-[11px] sm:text-[14px] tracking-[0.5px] sm:tracking-[2px] uppercase text-mandat-muted hover:text-mandat-red-bright transition-colors no-underline"
          >
            {t.news.allNewsLink}
          </Link>
        </div>

        <div className="bg-mandat-surface border border-mandat-line divide-y divide-mandat-line">
          {items.map((item) => (
            <Link
              key={item.id}
              to={localize(`/news/${encodeURIComponent(item.id)}`)}
              className="group block px-[22px] py-[14px] no-underline transition-colors hover:bg-mandat-surface-2"
            >
              <div className="text-[11px] tracking-[1px] text-mandat-muted uppercase">
                <span>{item.time}</span>
                {item.source && <span> — {t.categories[item.source as keyof typeof t.categories] ?? item.source}</span>}
              </div>
              <div className="mt-1.5 text-[14px] font-semibold leading-snug text-mandat-text">
                {item.important && (
                  <span className="inline-block align-middle mr-2 px-2 py-0.5 rounded-full bg-mandat-red-bright text-white text-[10px] font-display uppercase tracking-[1px]">
                    {t.news.important}
                  </span>
                )}
                {item.badge && (
                  <span
                    className={cn(
                      'inline-block align-middle mr-2 px-2 py-0.5 rounded-full',
                      'border border-mandat-muted text-mandat-muted',
                      "text-[10px] font-display uppercase tracking-[1px]"
                    )}
                  >
                    {item.badge}
                  </span>
                )}
                <span
                  lang={item.lang && item.lang !== pageLang ? LANG_HTML[item.lang] : undefined}
                  className="relative inline-block before:absolute before:-left-3 before:top-0 before:h-full before:w-1 before:origin-top before:scale-y-0 before:bg-mandat-red-bright before:transition-transform before:duration-200 group-hover:before:scale-y-100"
                >
                  {item.title}
                </span>
              </div>
            </Link>
          ))}
        </div>
      </div>
    </section>
  )
}
