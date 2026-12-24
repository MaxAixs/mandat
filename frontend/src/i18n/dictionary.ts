import type { Category } from '@/types'

/** Interface strings of the public site; every language provides every key. */
export interface Dictionary {
  nav: {
    home: string
    rubricsLabel: string
    /** Full and short header labels keyed by the route path. */
    links: Record<string, { label: string; shortLabel?: string }>
  }
  categories: Record<Category, string>
  footer: {
    aboutTitle: string
    sectionsTitle: string
    rules: string
    editorialPolicy: string
    advertising: string
    about: string
    contacts: string
    copyright: (year: number) => string
  }
  languageSwitcher: string
  /** Labels of the theme button: the theme it switches to. */
  theme: { toLight: string; toDark: string }
  search: {
    label: string
    placeholder: string
    title: string
    searching: string
    nothingFound: string
    failed: string
  }
  news: {
    mainNews: string
    latestNews: string
    allNews: string
    allNewsLink: string
    important: string
    filterLabel: string
    loading: string
    empty: string
    retry: string
    previous: string
    next: string
    page: (page: number) => string
    readArticle: (title: string) => string
  }
  article: {
    source: string
    /** Label before the article author. */
    author: string
    loading: string
    notFound: string
    openPhoto: string
    /** Label before the photo author: «Фото: …». */
    photoBy: string
    /** Accessible name of the tag list at the end of an article. */
    tags: string
    close: string
    video: (title: string) => string
    /** Accessible name of an embedded Telegram post. */
    telegramPost: string
    /** Link shown until the post loads. */
    telegramOpen: string
    /** The line below the post: «Підписуйтеся на» and the link to our channel. */
    telegramSubscribe: string
    telegramChannel: string
  }
  home: {
    currencies: string
    fuel: string
    currencyNames: Record<'EUR' | 'USD' | 'GBP' | 'PLN', string>
    fuelNames: Record<'A95' | 'A92' | 'A98' | 'DIESEL' | 'LPG', string>
    perLitre: string
    hryvnias: string
  }
}
