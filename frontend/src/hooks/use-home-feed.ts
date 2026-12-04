import { getHomeFeedNews } from '@/api'
import usePagedNews from '@/hooks/use-paged-news'

const DEFAULT_PAGE_LIMIT = 20

// useHomeFeed pages through the home-page cards (no hero article, lead main event first).
export default function useHomeFeed(limit = DEFAULT_PAGE_LIMIT) {
  return usePagedNews(getHomeFeedNews, limit, 'home')
}
