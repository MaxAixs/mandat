import { useEffect, useRef } from 'react'
import { Search } from 'lucide-react'
import { Link, NavLink, useLocation } from 'react-router'

import LanguageSwitcher from '@/components/LanguageSwitcher'
import MandatLogo from '@/components/MandatLogo'
import ThemeToggle from '@/components/ThemeToggle'
import { cn } from '@/lib/utils'
import { NAV_LINKS } from '@/constants'
import { SEARCH_PATH } from '@/constants/search'
import { useLocalizedPath, useT } from '@/i18n/hooks'

const iconButtonClassName =
  'grid size-10 place-items-center text-mandat-text no-underline transition-colors lg:size-[41px] lg:rounded-[8px] lg:border lg:border-[color:var(--mandat-divider)] lg:hover:border-mandat-red-bright [[data-theme=light]_&]:lg:bg-mandat-surface'

export default function Header() {
  const { pathname } = useLocation()
  const t = useT()
  const localize = useLocalizedPath()
  const navLabel = (href: string) => {
    const link = t.nav.links[href]
    return link ? (link.shortLabel ?? link.label) : href
  }
  const mobileNavRef = useRef<HTMLElement>(null)

  // Keep the active rubric in view in the horizontally scrolling mobile nav.
  useEffect(() => {
    const nav = mobileNavRef.current
    const active = nav?.querySelector<HTMLElement>('[aria-current="page"]')
    if (!nav || !active) return
    nav.scrollLeft = active.offsetLeft - nav.offsetLeft - (nav.clientWidth - active.offsetWidth) / 2
  }, [pathname])

  // Mobile: the header stays at the top of the page and scrolls away with it.
  // Desktop: sticky with the same solid background as mobile.
  return (
    <header className="relative top-0 z-50 [background:var(--mandat-header-bg)] lg:sticky">
      <div className="w-full px-4 sm:px-6 lg:px-8">
        <div className="grid grid-cols-1 lg:grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-4 lg:gap-x-6 h-16 lg:h-[95px]">
          <Link to={localize('/')} className="flex min-w-0 items-center gap-4 no-underline text-mandat-text justify-self-center lg:justify-self-start">
            <MandatLogo className="h-[26px] shrink-0 max-[359px]:h-5 lg:h-9" />
          </Link>

          <nav className="hidden lg:flex min-w-0 gap-2 xl:gap-4 min-[1440px]:gap-5 min-[1680px]:gap-7 justify-self-center">
            {NAV_LINKS.map((link) => (
              <NavLink
                key={link.href}
                to={localize(link.href)}
                end
                className={({ isActive }) =>
                  cn(
                    'relative font-header text-[15px] xl:text-[16px] min-[1440px]:text-[18px] min-[1680px]:text-[20px] font-medium tracking-[0.5px] min-[1680px]:tracking-[1px] whitespace-nowrap py-2.5 group text-mandat-text',
                    isActive
                      ? 'font-semibold'
                      : '[[data-theme=light]_&]:text-mandat-muted [[data-theme=light]_&]:hover:text-mandat-red-bright',
                  )
                }
              >
                {({ isActive }) => (
                  <>
                    {navLabel(link.href)}
                    <span
                      className={cn(
                        'absolute left-0 bottom-0 h-[2px] bg-mandat-red transition-all duration-250',
                        isActive ? 'w-full' : 'w-0 group-hover:w-full',
                      )}
                    />
                  </>
                )}
              </NavLink>
            ))}
          </nav>
          {/* Mobile: the theme left, language and search right of the centred logo. Desktop: all in the last grid column. */}
          <div className="max-lg:contents lg:flex lg:items-center lg:gap-2 lg:justify-self-end">
            <div className="flex items-center max-lg:absolute max-lg:right-1 max-lg:top-3 sm:max-lg:right-3 lg:gap-2">
              <LanguageSwitcher />
              <span className="h-8 w-px bg-[var(--mandat-divider)] max-lg:hidden" aria-hidden="true" />
              <Link to={localize(SEARCH_PATH)} aria-label={t.search.label} className={iconButtonClassName}>
                <Search className="size-5 stroke-[1.75] lg:size-[21px] lg:stroke-2" aria-hidden="true" />
              </Link>
            </div>
            <ThemeToggle
              className={cn(iconButtonClassName, 'max-lg:absolute max-lg:left-1.5 max-lg:top-3 sm:max-lg:left-3.5')}
            />
          </div>
        </div>
        {/* The lines keep the page margins while the rubrics scroll from edge to edge. */}
        <div className="border-t border-mandat-line lg:hidden">
          <nav
            ref={mobileNavRef}
            aria-label={t.nav.rubricsLabel}
            className="-mx-4 flex h-[52px] items-center gap-7 overflow-x-auto overscroll-x-contain px-4 sm:-mx-6 sm:px-6 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
          >
            {NAV_LINKS.map((link) => (
              <NavLink
                key={link.href}
                to={localize(link.href)}
                end
                className={({ isActive }) =>
                  cn(
                    'relative flex h-full shrink-0 items-center whitespace-nowrap font-header text-[15px] no-underline transition-colors',
                    isActive
                      ? 'font-semibold text-mandat-strong after:absolute after:inset-x-0 after:bottom-2 after:h-[3px] after:rounded-full after:bg-mandat-red'
                      : 'text-mandat-strong/70 hover:text-mandat-strong [[data-theme=light]_&]:text-mandat-muted [[data-theme=light]_&]:hover:text-mandat-red-bright',
                  )
                }
              >
                {navLabel(link.href)}
              </NavLink>
            ))}
          </nav>
        </div>
      </div>
    </header>
  )
}
