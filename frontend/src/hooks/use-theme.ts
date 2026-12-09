import { useSyncExternalStore } from 'react'

export type Theme = 'dark' | 'light'

// Browser bar colors, same values as the theme script in index.html.
const THEME_COLORS: Record<Theme, string> = { dark: '#101114', light: '#FFFFFF' }

const listeners = new Set<() => void>()

/**
 * useTheme returns the site theme and its toggle. The theme lives in <html data-theme>:
 * index.html restores the saved one before the first paint, dark is the default.
 */
export function useTheme(): { theme: Theme; toggleTheme: () => void } {
  const theme = useSyncExternalStore(subscribe, currentTheme, () => 'dark' as const)
  return { theme, toggleTheme }
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

function currentTheme(): Theme {
  return document.documentElement.dataset.theme === 'light' ? 'light' : 'dark'
}

function toggleTheme(): void {
  const next: Theme = currentTheme() === 'light' ? 'dark' : 'light'
  document.documentElement.dataset.theme = next
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', THEME_COLORS[next])
  try {
    localStorage.setItem('theme', next)
  } catch {
    // Storage is blocked: the theme lasts until the page is reloaded.
  }
  listeners.forEach((listener) => listener())
}
