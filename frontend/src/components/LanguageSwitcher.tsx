import { Link, useLocation } from 'react-router'

import { useLang, useT } from '@/i18n/hooks'
import { LANG_LABELS, LANGS, localizePath, stripLangPrefix } from '@/i18n/langs'
import { cn } from '@/lib/utils'

/**
 * LanguageSwitcher links to the current page in every site language (УКР · РОС · ENG),
 * keeping the path, query and hash; the current language is marked aria-current.
 */
export default function LanguageSwitcher({ className }: { className?: string }) {
  const lang = useLang()
  const t = useT()
  const { pathname, search, hash } = useLocation()
  const path = stripLangPrefix(pathname) + search + hash

  return (
    <nav aria-label={t.languageSwitcher} className={cn('flex items-center gap-1', className)}>
      {LANGS.map((target) => (
        <Link
          key={target}
          to={localizePath(path, target)}
          aria-current={target === lang ? 'true' : undefined}
          className={cn(
            'px-1.5 py-1 font-header text-[12px] font-medium tracking-[0.5px] no-underline transition-colors lg:text-[13px]',
            target === lang ? 'text-mandat-red-bright' : 'text-mandat-muted hover:text-mandat-text',
          )}
        >
          {LANG_LABELS[target]}
        </Link>
      ))}
    </nav>
  )
}
