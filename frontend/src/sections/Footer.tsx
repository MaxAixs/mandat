import MandatLogo from '@/components/MandatLogo'
import SocialIcon from '@/components/SocialIcon'
import { NAV_LINKS, SOCIAL_LINKS } from '@/constants'
import { useLocalizedPath, useT } from '@/i18n/hooks'
import { cn } from '@/lib/utils'

/** Footer: logo, copyright, social links and the localized «About» and «Sections» columns. */
export default function Footer() {
  const t = useT()
  const localize = useLocalizedPath()
  const columns = [
    {
      title: t.footer.aboutTitle,
      wide: false,
      links: [
        { label: t.footer.rules, href: '/rules' },
        { label: t.footer.editorialPolicy, href: '/editorial-policy' },
        { label: t.footer.advertising, href: '/advertising' },
        { label: t.footer.about, href: '/about' },
        { label: t.footer.contacts, href: '/contacts' },
      ],
    },
    {
      title: t.footer.sectionsTitle,
      wide: true,
      links: NAV_LINKS.map((link) => {
        const translated = t.nav.links[link.href]
        return { label: translated?.shortLabel ?? translated?.label ?? link.label, href: link.href }
      }),
    },
  ]

  return (
    <footer className="border-t border-[color:var(--mandat-divider)] bg-[var(--mandat-footer-bg)] pt-10 pb-8">
      <div className="mx-auto w-[90%] max-w-[1116px] px-6">
        <div className="flex flex-col items-center text-center">
          <a href={localize('/')} className="no-underline">
            <MandatLogo className="h-10 sm:h-[50px]" />
          </a>

          <p className="mt-5 text-[12px] font-medium uppercase tracking-[0.04em] text-mandat-strong/85 [[data-theme=light]_&]:text-mandat-muted">
            {t.footer.copyright(new Date().getFullYear())}
          </p>

          <div className="mt-5 flex flex-wrap items-center justify-center gap-2.5">
            {SOCIAL_LINKS.filter((social) => social.id !== 'instagram').map((social) => (
              <a
                key={social.id}
                href={social.href}
                aria-label={social.label}
                target="_blank"
                rel="noopener noreferrer"
                className="grid size-9 place-items-center rounded-full border-2 border-mandat-strong/80 text-mandat-strong/90 no-underline [[data-theme=light]_&]:text-mandat-text [[data-theme=light]_&]:hover:text-mandat-red-bright transition-colors hover:border-mandat-red-bright hover:text-mandat-red-bright"
              >
                <SocialIcon id={social.id} className="size-4" />
              </a>
            ))}
          </div>
        </div>

        <div className="mt-3 grid grid-cols-2 gap-6 border-t border-[color:var(--mandat-divider)] pt-3 sm:grid-cols-3 sm:gap-x-[1.5cm] sm:gap-y-7">
          {columns.map(({ title, wide, links }) => {
            return (
              <div key={title} className={cn(wide && 'sm:col-span-2')}>
                <h4 className="font-display text-[12px] tracking-[2px] uppercase mb-1.5">{title}</h4>
                <ul className={cn('grid gap-2 list-none p-0', wide && 'sm:grid-flow-col sm:grid-rows-4 sm:justify-start sm:gap-x-4')}>
                  {links.map((link) => (
                    <li key={link.href}>
                      <a
                        href={localize(link.href)}
                        className="text-mandat-muted text-[12px] hover:text-mandat-red-bright transition-colors no-underline"
                      >
                        {link.label}
                      </a>
                    </li>
                  ))}
                </ul>
              </div>
            )
          })}
        </div>
      </div>
    </footer>
  )
}
