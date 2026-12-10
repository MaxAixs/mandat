import { Link } from 'react-router'

import heroBg from '@/assets/hero-bg.jpg'
import { useLang, useLocalizedPath, useT } from '@/i18n/hooks'
import { LANG_HTML } from '@/i18n/langs'
import type { Article } from '@/types'

const headingClassName = 'text-[clamp(34px,4.8vw,68px)] font-bold leading-[1.05] tracking-[0.5px]'
const mainEventHeadingClassName = 'text-[clamp(28px,3.8vw,52px)] font-bold leading-[1.05] tracking-[0.5px] text-balance'

interface HeroProps {
  mainEvent?: Article | null
}

export default function Hero({ mainEvent }: HeroProps) {
  const backgroundImage = mainEvent?.coverUrl || heroBg
  const t = useT()
  const localize = useLocalizedPath()
  // A main event not yet translated into the page language keeps its own lang attribute.
  const pageLang = useLang()
  const textLang = mainEvent?.lang && mainEvent.lang !== pageLang ? LANG_HTML[mainEvent.lang] : undefined

  return (
    <section data-theme="dark" className="relative flex min-h-[280px] items-center overflow-hidden isolate border-b border-mandat-line text-mandat-text py-[72px] pb-14 sm:min-h-[420px] lg:min-h-[560px]">
      {/* Background photo with a dark gradient so the text stays readable */}
      <img
        src={backgroundImage}
        alt=""
        aria-hidden="true"
        className="absolute inset-0 w-full h-full object-cover object-center -z-10"
      />
      <div className="absolute inset-0 -z-10 bg-gradient-to-r from-mandat-bg via-mandat-bg/80 to-mandat-bg/40" />
      <div className="absolute inset-0 -z-10 bg-gradient-to-t from-mandat-bg via-transparent to-mandat-bg/70" />

      <div className="w-full px-8 pt-6">
        <div className="grid grid-cols-1 gap-12 items-end">
          <div>
            {mainEvent ? (
              <Link
                to={localize(`/news/${encodeURIComponent(mainEvent.id)}`)}
                className="inline-block origin-left text-inherit no-underline transition-transform duration-300 hover:scale-[1.02] focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-mandat-red-bright"
              >
                <h1 lang={textLang} className={mainEventHeadingClassName}>{mainEvent.title}</h1>
              </Link>
            ) : (
              <h1 className={headingClassName}>
                {t.home.heroTitleStart}
                <br />
                {t.home.heroTitleEnd} <span className="text-mandat-red-bright">{t.home.heroTitleAccent}</span>
              </h1>
            )}
            <p lang={mainEvent ? textLang : undefined} className="max-w-[520px] text-mandat-muted text-[17px] mt-7">
              {mainEvent?.excerpt ?? t.home.heroDescription}
            </p>
          </div>
        </div>
      </div>
    </section>
  )
}
