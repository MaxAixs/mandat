import { Link } from 'react-router'

import { useLang, useLocalizedPath } from '@/i18n/hooks'
import { LANG_HTML } from '@/i18n/langs'
import type { Article } from '@/types'

const mainEventHeadingClassName = 'text-[clamp(25px,3.4vw,47px)] font-bold leading-[1.05] tracking-[0.5px] text-balance'

interface HeroProps {
  mainEvent?: Article | null
}

export default function Hero({ mainEvent }: HeroProps) {
  const localize = useLocalizedPath()
  // A main event not yet translated into the page language keeps its own lang attribute.
  const pageLang = useLang()

  if (!mainEvent) return null

  const textLang = mainEvent.lang && mainEvent.lang !== pageLang ? LANG_HTML[mainEvent.lang] : undefined

  return (
    <section data-theme="dark" className="relative flex min-h-[224px] items-center overflow-hidden isolate border-b border-mandat-line text-mandat-text py-[58px] pb-11 sm:min-h-[336px] lg:min-h-[448px]">
      {mainEvent.coverUrl && (
        <>
          {/* Background photo with a dark gradient so the text stays readable */}
          <img
            src={mainEvent.coverUrl}
            alt=""
            aria-hidden="true"
            className="absolute inset-0 w-full h-full object-cover object-center -z-10"
          />
          <div className="absolute inset-0 -z-10 bg-gradient-to-r from-mandat-bg via-mandat-bg/80 to-mandat-bg/40" />
          <div className="absolute inset-0 -z-10 bg-gradient-to-t from-mandat-bg via-transparent to-mandat-bg/70" />
        </>
      )}

      <div className="w-full px-8 pt-6">
        <div className="grid grid-cols-1 gap-12 items-end">
          <div>
            <Link
              to={localize(`/news/${encodeURIComponent(mainEvent.id)}`)}
              className="inline-block max-w-[800px] origin-left text-inherit no-underline transition-transform duration-300 hover:scale-[1.02] focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-mandat-red-bright"
            >
              <h1 lang={textLang} className={mainEventHeadingClassName}>{mainEvent.title}</h1>
            </Link>
            <p lang={textLang} className="max-w-[520px] text-[color:var(--mandat-hero-summary)] mt-7 text-[15px]">
              {mainEvent.excerpt}
            </p>
          </div>
        </div>
      </div>
    </section>
  )
}
