import { useEffect } from 'react'

import HeadingMarker from '@/components/HeadingMarker'
import MandatLogo from '@/components/MandatLogo'
import {
  ABOUT_CONTACT_LEAD,
  ABOUT_CONTACT_LINK_LABEL,
  ABOUT_CONTACT_TAIL,
  ABOUT_LEAD,
  ABOUT_SECTIONS,
  ABOUT_TITLE,
} from '@/constants/about'
import { CONTACTS_PATH } from '@/constants/contacts'
import { cn } from '@/lib/utils'
import Footer from '@/sections/Footer'
import Header from '@/sections/Header'

export default function About() {
  useEffect(() => {
    window.scrollTo({ top: 0, behavior: 'instant' })
    document.title = ABOUT_TITLE
  }, [])

  return (
    <div className="min-h-screen bg-mandat-bg text-mandat-text">
      <Header />

      <section data-theme="dark" className="bg-mandat-red">
        <div className="mx-auto w-[90%] max-w-[972px] px-6 py-12 md:py-16">
          <MandatLogo className="h-7 opacity-60 md:h-8" barClassName="fill-white" />
          <h1 className="mt-8 max-w-[760px] text-[34px] font-bold leading-[1.1] text-white md:text-[54px]">
            {ABOUT_TITLE}
          </h1>
          {ABOUT_LEAD.map((text) => (
            <p key={text} className="mt-6 max-w-[760px] text-[16px] leading-relaxed text-white/90 md:text-[18px]">
              {text}
            </p>
          ))}
        </div>
      </section>

      <main className="mx-auto w-[90%] max-w-[972px] px-6 pb-24 pt-6">
        <div className="max-w-[780px]">
          {ABOUT_SECTIONS.map((section, index) => (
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
              {section.paragraphs.map((paragraph) => (
                <p key={paragraph.text} className="mt-4 text-[17px] leading-[1.75]">
                  {paragraph.lead && <strong className="font-semibold text-mandat-strong">{paragraph.lead} </strong>}
                  {paragraph.text}
                </p>
              ))}
            </section>
          ))}

          <p className="mt-4 text-[17px] leading-[1.75]">
            {ABOUT_CONTACT_LEAD}{' '}
            <a href={CONTACTS_PATH} className="text-mandat-red-bright underline-offset-4 hover:underline">
              {ABOUT_CONTACT_LINK_LABEL}
            </a>
            . {ABOUT_CONTACT_TAIL}
          </p>
        </div>
      </main>

      <Footer />
    </div>
  )
}
