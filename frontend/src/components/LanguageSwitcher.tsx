import { useEffect, useId, useRef, useState } from 'react'
import { Check, ChevronDown, Globe } from 'lucide-react'
import { Link, useLocation } from 'react-router'

import { useLang, useT } from '@/i18n/hooks'
import { LANG_LABELS, LANGS, localizePath, stripLangPrefix } from '@/i18n/langs'
import { cn } from '@/lib/utils'

/**
 * LanguageSwitcher is a compact button with the current language code that opens a list of links
 * to the current page in every site language, keeping the path, query and hash.
 * Desktop codes are УКР, РОС, ENG; mobile ones are UA, RU, EN.
 * The links stay in the DOM while the list is closed, so crawlers can follow them.
 */
export default function LanguageSwitcher({ className }: { className?: string }) {
  const lang = useLang()
  const t = useT()
  const { pathname, search, hash } = useLocation()
  const path = stripLangPrefix(pathname) + search + hash

  const [open, setOpen] = useState(false)
  const listId = useId()
  const navRef = useRef<HTMLElement>(null)
  const buttonRef = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    if (!open) return

    const closeOutside = (event: Event) => {
      if (!navRef.current?.contains(event.target as Node)) setOpen(false)
    }
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      setOpen(false)
      buttonRef.current?.focus()
    }

    document.addEventListener('pointerdown', closeOutside)
    document.addEventListener('focusin', closeOutside)
    document.addEventListener('keydown', closeOnEscape)
    return () => {
      document.removeEventListener('pointerdown', closeOutside)
      document.removeEventListener('focusin', closeOutside)
      document.removeEventListener('keydown', closeOnEscape)
    }
  }, [open])

  return (
    <nav ref={navRef} aria-label={t.languageSwitcher} className={cn('relative', className)}>
      <button
        ref={buttonRef}
        type="button"
        aria-expanded={open}
        aria-controls={listId}
        onClick={() => setOpen(!open)}
        className={cn(
          'flex h-10 items-center justify-center gap-0.5 px-1 font-header text-[14px] font-medium text-mandat-text transition-colors',
          'lg:h-[41px] lg:w-[83px] lg:gap-1 lg:rounded-[8px] lg:border lg:px-0 lg:hover:border-mandat-red-bright [[data-theme=light]_&]:lg:bg-mandat-surface',
          open ? 'border-mandat-red-bright' : 'border-[color:var(--mandat-divider)]',
        )}
      >
        <Globe className="size-4 max-lg:hidden" aria-hidden="true" />
        <span className="sr-only">{t.languageSwitcher}: </span>
        <span className="max-lg:hidden">{LANG_LABELS[lang]}</span>
        <span className="lg:hidden">{lang.toUpperCase()}</span>
        <ChevronDown
          aria-hidden="true"
          className={cn('size-[17px] transition-transform lg:size-3.5', open && 'rotate-180')}
        />
      </button>
      <ul
        id={listId}
        hidden={!open}
        className="absolute right-0 top-full z-10 m-0 mt-1.5 w-24 list-none divide-y divide-mandat-line rounded-[8px] border border-mandat-line bg-mandat-surface px-3 py-0.5 shadow-lg lg:w-full lg:px-2"
      >
        {LANGS.map((target) => (
          <li key={target}>
            <Link
              to={localizePath(path, target)}
              aria-current={target === lang ? 'true' : undefined}
              onClick={() => setOpen(false)}
              className="flex h-11 items-center justify-between font-header text-[15px] font-medium text-mandat-text no-underline transition-colors hover:text-mandat-red-bright lg:h-[41px] lg:text-[14px]"
            >
              <span className="max-lg:hidden">{LANG_LABELS[target]}</span>
              <span className="lg:hidden">{target.toUpperCase()}</span>
              {target === lang && <Check className="size-4 text-mandat-red-bright" aria-hidden="true" />}
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  )
}
