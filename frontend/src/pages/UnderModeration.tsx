import { useEffect } from 'react'

import Footer from '@/sections/Footer'
import Header from '@/sections/Header'

// Stands in for a page that is temporarily hidden from readers.
export default function UnderModeration({ title }: { title: string }) {
  useEffect(() => {
    window.scrollTo({ top: 0, behavior: 'instant' })
    document.title = title
  }, [title])

  return (
    <div className="flex min-h-screen flex-col bg-mandat-bg text-mandat-text">
      <Header />
      <main className="mx-auto w-[90%] max-w-[1116px] flex-1 px-6 pb-20 pt-12 md:pt-16">
        <h1 className="max-w-[820px] text-[34px] font-bold leading-[1.1] text-mandat-strong md:text-[54px]">{title}</h1>
        <p className="mt-6 max-w-[680px] text-[16px] leading-relaxed text-mandat-muted md:text-[18px]">
          Ця сторінка на модерації. Незабаром вона знову буде доступна.
        </p>
      </main>
      <Footer />
    </div>
  )
}
