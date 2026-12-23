import { useEffect } from 'react'
import { Link } from 'react-router'

import Footer from '@/sections/Footer'
import Header from '@/sections/Header'

interface NotFoundProps {
  /** Hides the public header and footer; used for unknown localized admin paths. */
  bare?: boolean
}

export default function NotFound({ bare = false }: NotFoundProps) {
  useEffect(() => {
    document.title = 'Сторінку не знайдено — МАНДАТ'
  }, [])

  const content = (
    <main className="mx-auto flex min-h-[50vh] w-[90%] max-w-[972px] flex-col items-start justify-center px-6 py-24">
      <p className="text-[13px] font-semibold uppercase tracking-[0.12em] text-mandat-red-bright">404</p>
      <h1 className="mt-3 text-[32px] font-bold leading-tight text-mandat-strong md:text-[44px]">
        Сторінку не знайдено
      </h1>
      <p className="mt-4 max-w-[560px] text-[17px] leading-relaxed text-mandat-muted">
        Такої сторінки немає або її було видалено.
      </p>
      <Link
        to="/"
        className="mt-8 inline-flex items-center rounded-md bg-mandat-red px-5 py-3 text-[15px] font-semibold text-white transition-opacity hover:opacity-90"
      >
        Повернутися на головну
      </Link>
    </main>
  )

  if (bare) {
    return <div className="min-h-screen bg-mandat-bg text-mandat-text">{content}</div>
  }

  return (
    <div className="min-h-screen bg-mandat-bg text-mandat-text">
      <Header />
      {content}
      <Footer />
    </div>
  )
}
