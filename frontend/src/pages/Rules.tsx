import { useEffect } from 'react'

import ContactsLinkText from '@/components/ContactsLinkText'
import HeadingMarker from '@/components/HeadingMarker'
import MandatLogo from '@/components/MandatLogo'
import { RULES_SECTIONS, RULES_TITLE } from '@/constants/rules'
import { cn } from '@/lib/utils'
import Footer from '@/sections/Footer'
import Header from '@/sections/Header'

export default function Rules() {
  useEffect(() => {
    window.scrollTo({ top: 0, behavior: 'instant' })
    document.title = RULES_TITLE
  }, [])

  return (
    <div className="min-h-screen bg-mandat-bg text-mandat-text">
      <Header />

      <section data-theme="dark" className="bg-mandat-red">
        <div className="mx-auto w-[90%] max-w-[972px] px-6 py-12 md:py-16">
          <MandatLogo className="h-7 opacity-60 md:h-8" barClassName="fill-white" />
          <h1 className="mt-8 max-w-[760px] text-[34px] font-bold leading-[1.1] text-white md:text-[54px]">
            {RULES_TITLE}
          </h1>
        </div>
      </section>

      <main className="mx-auto w-[90%] max-w-[972px] px-6 pb-24 pt-6">
        <div className="max-w-[780px]">
          {RULES_SECTIONS.map((section, index) => (
            <section key={section.title}>
              <h2
                className={cn(
                  'text-[26px] font-bold leading-tight tracking-[0.3px] text-mandat-strong md:text-[32px]',
                  index > 0 && 'mt-7',
                )}
              >
                <HeadingMarker />
                {section.title}
              </h2>
              {section.clauses.map((clause) => (
                <div key={clause.number} className="mt-4">
                  <p className="text-[17px] leading-[1.75]">
                    <strong className="mr-1.5 font-semibold text-mandat-red-bright">{clause.number}</strong>
                    <ContactsLinkText text={clause.text} />
                  </p>
                  {clause.bullets && (
                    <ul className="m-0 mt-3 grid list-none gap-2 p-0">
                      {clause.bullets.map((item) => (
                        <li key={item} className="relative pl-6 text-[17px] leading-[1.75]">
                          <span className="absolute left-0 top-[0.78em] h-[2px] w-3 bg-mandat-red-bright" />
                          {item}
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              ))}
            </section>
          ))}
        </div>
      </main>

      <Footer />
    </div>
  )
}
