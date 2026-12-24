import { getPublicHero, getPublicNews, listHomeNews, listPublicNews, searchPublicNews } from '@/api/news'
import type { PublicNews } from '@/api/news'
import { DEFAULT_LANG, isLang, LANG_LOCALES, LANGS, type Lang } from '@/i18n/langs'
import type { Article, ArticleDetail, Category, LatestNewsItem } from '@/types'

export interface CategoryNewsData {
  articles: Article[]
  page: number
  limit: number
}

export interface HomeNewsData {
  latestNews: LatestNewsItem[]
  tickerItems: string[]
  mainEvent: Article | null
}

// Date formatters per page language.
const publishedAtFormatters = Object.fromEntries(
  LANGS.map((lang) => [
    lang,
    new Intl.DateTimeFormat(LANG_LOCALES[lang], {
      day: '2-digit',
      month: '2-digit',
      year: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
    }),
  ]),
) as Record<Lang, Intl.DateTimeFormat>

const timeFormatters = Object.fromEntries(
  LANGS.map((lang) => [lang, new Intl.DateTimeFormat(LANG_LOCALES[lang], { hour: '2-digit', minute: '2-digit' })]),
) as Record<Lang, Intl.DateTimeFormat>

const viewsFormatter = new Intl.NumberFormat('uk-UA', {
  notation: 'compact',
  maximumFractionDigits: 1,
})

// The ticker keeps its own limit of five newest headlines.
const TICKER_LIMIT = 5

// The search page asks for the most results the backend allows.
const SEARCH_PAGE_LIMIT = 20

function formatDate(value: string | null, formatter: Intl.DateTimeFormat): string {
  if (!value) return ''

  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '' : formatter.format(date)
}

export function formatViews(views: number): string {
  return viewsFormatter.format(views)
}

function toArticle(news: PublicNews, lang: Lang): Article {
  const article: Article = {
    id: news.slug,
    category: news.category,
    title: news.title,
    excerpt: news.description,
    views: formatViews(news.views),
    publishedAt: formatDate(news.published_at, publishedAtFormatters[lang]),
    mainEvent: news.main_event,
    hero: Boolean(news.hero),
    coverUrl: news.cover_url || undefined,
  }
  if (isLang(news.lang)) article.lang = news.lang

  return article
}

function publicationTimestamp(value: string | null): number {
  if (!value) return Number.NEGATIVE_INFINITY

  const timestamp = Date.parse(value)
  return Number.isNaN(timestamp) ? Number.NEGATIVE_INFINITY : timestamp
}

function toLatestNewsItem(news: PublicNews, lang: Lang): LatestNewsItem {
  const item: LatestNewsItem = {
    id: news.slug,
    time: formatDate(news.published_at, timeFormatters[lang]),
    source: news.category,
    title: news.title,
  }
  if (isLang(news.lang)) item.lang = news.lang

  return item
}

// searchNews loads the published articles whose title matches query.
export async function searchNews(query: string, opts?: { signal?: AbortSignal; lang?: Lang }): Promise<Article[]> {
  const lang = opts?.lang ?? DEFAULT_LANG
  const response = await searchPublicNews(query, SEARCH_PAGE_LIMIT, { signal: opts?.signal, lang })
  return response.items.map((news) => toArticle(news, lang))
}

// getPublicNewsArticle loads and maps one complete public article in lang.
export async function getPublicNewsArticle(slug: string, lang: Lang = 'ua'): Promise<ArticleDetail> {
  const news = await getPublicNews(slug, lang)

  const article: ArticleDetail = { ...toArticle(news, lang), text: news.text }
  if (news.tab_title?.trim()) article.tabTitle = news.tab_title
  if (news.meta_description) article.metaDescription = news.meta_description
  if (news.tags?.length) article.tags = news.tags
  if (news.cover_caption) article.coverCaption = news.cover_caption
  if (news.cover_author) article.coverAuthor = news.cover_author
  if (news.source) article.source = news.source
  if (news.source_url) article.sourceUrl = news.source_url
  if (news.author) article.author = news.author
  if (news.video) article.video = news.video
  if (news.images?.length) article.images = news.images

  return article
}

// getCategoryNews loads one page of a single public rubric.
export async function getCategoryNews(
  category: Category,
  page = 1,
  limit = 20,
  lang: Lang = 'ua',
): Promise<CategoryNewsData> {
  return getFeedNews(category, page, limit, lang)
}

// getFeedNews loads one page of the public feed, optionally filtered by rubric.
export async function getFeedNews(
  category: Category | null,
  page = 1,
  limit = 20,
  lang: Lang = 'ua',
): Promise<CategoryNewsData> {
  const response = await listPublicNews(page, limit, category ?? undefined, lang)

  return { articles: response.items.map((news) => toArticle(news, lang)), page: response.page, limit: response.limit }
}

// getCategoryLatestNews loads the newest articles of one rubric for the
// «Останні новини» strip on the category page.
const CATEGORY_LATEST_LIMIT = 5

export async function getCategoryLatestNews(category: Category, lang: Lang = 'ua'): Promise<LatestNewsItem[]> {
  const response = await listPublicNews(1, CATEGORY_LATEST_LIMIT, category, lang)

  return response.items.map((news) => toLatestNewsItem(news, lang))
}

// getHomeNews loads the home-page hero and the chronological strips. The hero is the
// assigned «Головна подія», else the newest category main event (chosen by the API).
export async function getHomeNews(lang: Lang = 'ua'): Promise<HomeNewsData> {
  const [hero, response] = await Promise.all([getPublicHero(lang), listPublicNews(1, 20, undefined, lang)])
  const chronologicalItems = [...response.items].sort(
    (first, second) => publicationTimestamp(second.published_at) - publicationTimestamp(first.published_at),
  )

  return {
    latestNews: chronologicalItems.map((news) => toLatestNewsItem(news, lang)),
    tickerItems: chronologicalItems.slice(0, TICKER_LIMIT).map((news) => news.title),
    mainEvent: hero.item ? toArticle(hero.item, lang) : null,
  }
}

// getHomeFeedNews loads one page of the home-page cards: no hero article, the newest
// other category main event first.
export async function getHomeFeedNews(page = 1, limit = 20, lang: Lang = 'ua'): Promise<CategoryNewsData> {
  const response = await listHomeNews(page, limit, lang)

  return { articles: response.items.map((news) => toArticle(news, lang)), page: response.page, limit: response.limit }
}
