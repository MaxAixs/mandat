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
      <div className="mx-auto max-w-[1240px] px-4 sm:px-6">
        <div className="flex items-baseline justify-between mb-3">
          <h2 className="text-[20px] sm:text-[30px] leading-tight tracking-[1px] font-semibold">
            <span className="inline-block w-2 h-[1cap] bg-mandat-red-bright mr-3.5 align-baseline" />
            {t.news.latestNews}
          </h2>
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
              className="group block px-6 py-4 no-underline transition-colors hover:bg-mandat-surface-2"
            >
              <div className="text-[12px] tracking-[1px] text-mandat-muted uppercase">
                <span>{item.time}</span>
                {item.source && <span> — {t.categories[item.source as keyof typeof t.categories] ?? item.source}</span>}
              </div>
              <div className="mt-1.5 text-[15px] font-semibold leading-snug text-mandat-text group-hover:text-mandat-red-bright transition-colors">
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
                <span lang={item.lang && item.lang !== pageLang ? LANG_HTML[item.lang] : undefined}>{item.title}</span>
              </div>
            </Link>
          ))}
        </div>
      </div>
    </section>
  )
}
