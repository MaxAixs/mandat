import { useEffect } from 'react'

import ContactsLinkText from '@/components/ContactsLinkText'
import HeadingMarker from '@/components/HeadingMarker'
import MandatLogo from '@/components/MandatLogo'
import {
  EDITORIAL_POLICY_LEAD,
  EDITORIAL_POLICY_SECTIONS,
  EDITORIAL_POLICY_TITLE,
} from '@/constants/editorial-policy'
import { cn } from '@/lib/utils'
import Footer from '@/sections/Footer'
import Header from '@/sections/Header'

export default function EditorialPolicy() {
  useEffect(() => {
    window.scrollTo({ top: 0, behavior: 'instant' })
    document.title = EDITORIAL_POLICY_TITLE
  }, [])

  return (
    <div className="min-h-screen bg-mandat-bg text-mandat-text">
      <Header />

      <section data-theme="dark" className="bg-mandat-red">
        <div className="mx-auto w-[90%] max-w-[972px] px-6 py-12 md:py-16">
          <MandatLogo className="h-7 opacity-60 md:h-8" barClassName="fill-white" />
          <h1 className="mt-8 max-w-[760px] text-[34px] font-bold leading-[1.1] text-white md:text-[54px]">
            {EDITORIAL_POLICY_TITLE}
          </h1>
          {EDITORIAL_POLICY_LEAD.map((text) => (
            <p key={text} className="mt-6 max-w-[760px] text-[16px] leading-relaxed text-white/90 md:text-[18px]">
              {text}
            </p>
          ))}
        </div>
      </section>

      <main className="mx-auto w-[90%] max-w-[972px] px-6 pb-24 pt-6">
        <div className="max-w-[780px]">
          {EDITORIAL_POLICY_SECTIONS.map((section, index) => (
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
              {section.blocks.map((block, blockIndex) => (
                <div key={block.heading ?? blockIndex}>
                  {block.heading && (
                    <h3 className="mt-5 text-[20px] font-semibold text-mandat-strong md:text-[22px]">{block.heading}</h3>
                  )}
                  {block.paragraphs?.map((paragraph) => (
                    <p key={paragraph.text} className="mt-4 text-[17px] leading-[1.75]">
                      {paragraph.lead && <strong className="font-semibold text-mandat-strong">{paragraph.lead} </strong>}
                      <ContactsLinkText text={paragraph.text} />
                    </p>
                  ))}
                  {block.bullets && (
                    <ul className="m-0 mt-4 grid list-none gap-3 p-0">
                      {block.bullets.map((item) => (
                        <li key={item.text} className="relative pl-6 text-[17px] leading-[1.75]">
                          <span className="absolute left-0 top-[0.78em] h-[2px] w-3 bg-mandat-red-bright" />
                          {item.lead && <strong className="font-semibold text-mandat-strong">{item.lead} </strong>}
                          {item.text}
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
