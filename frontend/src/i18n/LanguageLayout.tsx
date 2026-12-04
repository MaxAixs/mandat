import { useEffect } from 'react'
import { Outlet } from 'react-router'

import { LanguageContext } from './language-context'
import type { Lang } from './langs'

/** LanguageLayout provides lang to its child routes and sets <html lang>. */
export default function LanguageLayout({ lang }: { lang: Lang }) {
  useEffect(() => {
    document.documentElement.lang = lang
  }, [lang])

  return (
    <LanguageContext.Provider value={lang}>
      <Outlet />
    </LanguageContext.Provider>
  )
}
