import { useEffect, useRef } from 'react'
import { Search } from 'lucide-react'
import { Link, NavLink, useLocation } from 'react-router'

import LanguageSwitcher from '@/components/LanguageSwitcher'
import MandatLogo from '@/components/MandatLogo'
import { cn } from '@/lib/utils'
import { NAV_LINKS } from '@/constants'
import { SEARCH_PATH } from '@/constants/search'
import { useLocalizedPath, useT } from '@/i18n/hooks'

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
  // Desktop: sticky with a translucent blurred background.
  return (
    <header className="relative top-0 z-50 border-b border-mandat-line bg-mandat-bg lg:sticky lg:bg-[color-mix(in_srgb,var(--mandat-bg)_92%,transparent)] lg:backdrop-blur-[12px]">
      <div className="w-full px-4 sm:px-6 lg:px-8">
        <div className="grid grid-cols-1 lg:grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-4 lg:gap-x-6 h-[60px] lg:h-[95px]">
          <Link to={localize('/')} className="flex min-w-0 items-center gap-4 no-underline text-mandat-text justify-self-center lg:justify-self-start">
            <MandatLogo className="h-7 shrink-0 lg:h-9" />
          </Link>

          <nav className="hidden lg:flex min-w-0 gap-2 xl:gap-4 min-[1440px]:gap-5 min-[1680px]:gap-7 justify-self-center">
            {NAV_LINKS.map((link) => (
              <Link
                key={link.href}
                to={localize(link.href)}
                className="relative font-header text-[16px] min-[1440px]:text-[18px] min-[1680px]:text-[20px] font-medium tracking-[0.5px] min-[1680px]:tracking-[1px] whitespace-nowrap py-2.5 group text-mandat-text"
              >
                {navLabel(link.href)}
                <span className="absolute left-0 bottom-0 h-[2px] w-0 bg-mandat-red-bright transition-all duration-250 group-hover:w-full" />
              </Link>
            ))}
          </nav>
          {/* Mobile: the switcher left and the magnifier right of the centred logo. Desktop: both in the last grid column. */}
          <div className="max-lg:contents lg:flex lg:items-center lg:gap-3 lg:justify-self-end">
            <LanguageSwitcher className="max-lg:absolute max-lg:left-2 max-lg:top-2.5 max-lg:h-10 sm:max-lg:left-4" />
            <Link
              to={localize(SEARCH_PATH)}
              aria-label={t.search.label}
              className="max-lg:absolute max-lg:right-4 max-lg:top-2.5 sm:max-lg:right-6 grid size-10 place-items-center border border-mandat-line text-mandat-muted no-underline transition-colors hover:border-mandat-red-bright hover:text-mandat-text"
            >
              <Search size={18} aria-hidden="true" />
            </Link>
          </div>
        </div>
        <nav
          ref={mobileNavRef}
          aria-label={t.nav.rubricsLabel}
          className="lg:hidden -mx-4 flex h-[46px] items-center gap-5 overflow-x-auto overscroll-x-contain border-t border-mandat-line px-4 sm:-mx-6 sm:gap-6 sm:px-6 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
        >
          {NAV_LINKS.map((link) => (
            <NavLink
              key={link.href}
              to={localize(link.href)}
              end
              className={({ isActive }) =>
                cn(
                  'relative shrink-0 whitespace-nowrap py-3 font-header text-[13px] font-medium tracking-[0.5px] no-underline transition-colors',
                  isActive
                    ? 'text-white after:absolute after:inset-x-0 after:bottom-0 after:h-[2px] after:bg-mandat-red-bright'
                    : 'text-mandat-muted hover:text-mandat-text',
                )
              }
            >
              {navLabel(link.href)}
            </NavLink>
          ))}
        </nav>
      </div>
    </header>
  )
}
