import { getPublicHero, getPublicNews, listHomeNews, listPublicNews, searchPublicNews } from '@/api/news'
import type { PublicNews } from '@/api/news'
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

const publishedAtFormatter = new Intl.DateTimeFormat('uk-UA', {
  day: '2-digit',
  month: '2-digit',
  year: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
})

const timeFormatter = new Intl.DateTimeFormat('uk-UA', {
  hour: '2-digit',
  minute: '2-digit',
})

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

function toArticle(news: PublicNews): Article {
  return {
    id: news.slug,
    category: news.category,
    title: news.title,
    excerpt: news.description,
    views: formatViews(news.views),
    publishedAt: formatDate(news.published_at, publishedAtFormatter),
    mainEvent: news.main_event,
    hero: Boolean(news.hero),
    imageUrl: news.image_url || undefined,
  }
}

function publicationTimestamp(value: string | null): number {
  if (!value) return Number.NEGATIVE_INFINITY

  const timestamp = Date.parse(value)
  return Number.isNaN(timestamp) ? Number.NEGATIVE_INFINITY : timestamp
}

function toLatestNewsItem(news: PublicNews): LatestNewsItem {
  return {
    id: news.slug,
    time: formatDate(news.published_at, timeFormatter),
    source: news.category,
    title: news.title,
  }
}

// searchNews loads the published articles whose title matches query.
export async function searchNews(query: string, opts?: { signal?: AbortSignal }): Promise<Article[]> {
  const response = await searchPublicNews(query, SEARCH_PAGE_LIMIT, opts)
  return response.items.map(toArticle)
}

// getPublicNewsArticle loads and maps one complete public article.
export async function getPublicNewsArticle(slug: string): Promise<ArticleDetail> {
  const news = await getPublicNews(slug)

  const article: ArticleDetail = { ...toArticle(news), text: news.text }
  if (news.source) article.source = news.source
  if (news.source_url) article.sourceUrl = news.source_url
  if (news.video) article.video = news.video
  if (news.images?.length) article.images = news.images

  return article
}

// getCategoryNews loads one page of a single public rubric.
export async function getCategoryNews(
  category: Category,
  page = 1,
  limit = 20,
): Promise<CategoryNewsData> {
  return getFeedNews(category, page, limit)
}

// getFeedNews loads one page of the public feed, optionally filtered by rubric.
export async function getFeedNews(
  category: Category | null,
  page = 1,
  limit = 20,
): Promise<CategoryNewsData> {
  const response = await listPublicNews(page, limit, category ?? undefined)

  return { articles: response.items.map(toArticle), page: response.page, limit: response.limit }
}

// getCategoryLatestNews loads the newest articles of one rubric for the
// «Останні новини» strip on the category page.
const CATEGORY_LATEST_LIMIT = 5

export async function getCategoryLatestNews(category: Category): Promise<LatestNewsItem[]> {
  const response = await listPublicNews(1, CATEGORY_LATEST_LIMIT, category)

  return response.items.map(toLatestNewsItem)
}

// getHomeNews loads the home-page hero and the chronological strips. The hero is the
// assigned «Головна подія», else the newest category main event (chosen by the API).
export async function getHomeNews(): Promise<HomeNewsData> {
  const [hero, response] = await Promise.all([getPublicHero(), listPublicNews()])
  const chronologicalItems = [...response.items].sort(
    (first, second) => publicationTimestamp(second.published_at) - publicationTimestamp(first.published_at),
  )

  return {
    latestNews: chronologicalItems.map(toLatestNewsItem),
    tickerItems: chronologicalItems.slice(0, TICKER_LIMIT).map((news) => news.title),
    mainEvent: hero.item ? toArticle(hero.item) : null,
  }
}

// getHomeFeedNews loads one page of the home-page cards: no hero article, the newest
// other category main event first.
export async function getHomeFeedNews(page = 1, limit = 20): Promise<CategoryNewsData> {
  const response = await listHomeNews(page, limit)

  return { articles: response.items.map(toArticle), page: response.page, limit: response.limit }
}
