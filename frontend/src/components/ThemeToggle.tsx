import { createLucideIcon, Sun } from 'lucide-react'

import { useTheme } from '@/hooks/use-theme'
import { useT } from '@/i18n/hooks'

// A thin crescent: the stock lucide moon turns into a blob when filled at this size.
const Moon = createLucideIcon('moon', [
  ['path', { d: 'M21.5 14.5A10 10 0 1 1 9.5 2.5 8.2 8.2 0 0 0 21.5 14.5z', key: 'crescent' }],
])

/**
 * ThemeToggle switches the site theme. Desktop shows the current theme (moon for dark, sun for light),
 * mobile shows the theme the button switches to.
 */
export default function ThemeToggle({ className }: { className?: string }) {
  const { theme, toggleTheme } = useTheme()
  const t = useT()

  return (
    <button
      type="button"
      onClick={toggleTheme}
      aria-label={theme === 'dark' ? t.theme.toLight : t.theme.toDark}
      className={className}
    >
      {theme === 'dark' ? (
        <>
          <Moon strokeWidth={0} className="size-[21px] fill-current max-lg:hidden" aria-hidden="true" />
          <Sun strokeWidth={1.75} className="size-5 lg:hidden" aria-hidden="true" />
        </>
      ) : (
        <>
          <Sun className="size-[21px] max-lg:hidden" aria-hidden="true" />
          <Moon strokeWidth={1.75} className="size-5 lg:hidden" aria-hidden="true" />
        </>
      )}
    </button>
  )
}
