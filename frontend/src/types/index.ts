// Shared TypeScript types — domain model of the site.
import type { Lang } from '@/i18n/langs'
// These mirror what the Go backend will eventually serve.

/** Content rubric shown as a badge on cards. */
export type Category = 'Міжнародні новини' | 'Спорт' | 'Інтерв\'ю' | 'Економіка' | 'Політика' | 'Регіональні новини'

/** A news/analytics article card. */
export interface Article {
  id: string
  category: Category
  title: string
  excerpt: string
  /** Preformatted for display ('12.4K'); the backend will send a number later. */
  views: string
  /** 'HH:MM' for now; will become an ISO date from the backend. */
  publishedAt: string
  /** Preformatted ('32 коментарі'); optional — hidden when absent. */
  comments?: string
  /** Main event of its category; the category page renders it as a large block. */
  mainEvent?: boolean
  /** The site-wide «Головна подія» shown in the home-page hero. */
  hero?: boolean
  /** Cover image served by the backend; a pattern is used when absent. */
  imageUrl?: string
  /** Language of title and excerpt: the page language, or the original as a fallback. */
  lang?: Lang
}

/** How an article video is delivered: a stored file or a YouTube/Vimeo player. */
export type VideoKind = 'file' | 'embed'

/** The single video attached to an article. */
export interface NewsVideo {
  kind: VideoKind
  url: string
}

/** A complete news article with its plain-text body. */
export interface ArticleDetail extends Article {
  text: string
  /** Rendered in the middle of the text. */
  video?: NewsVideo
  /** Extra images spread through the text, in display order. */
  images?: string[]
  /** Source outlet name shown as «Джерело: …» at the end of the article. */
  source?: string
  /** Optional hyperlink attached to the source name. */
  sourceUrl?: string
}

/** A single entry in the "Останні новини" feed. */
export interface LatestNewsItem {
  id: string
  /** 'HH:MM' for now; will become an ISO date from the backend. */
  time: string
  /** Source/rubric line shown next to the time; hidden when absent. */
  source?: string
  /** Small outlined pill before the title ('Фото', 'Відео'); hidden when absent. */
  badge?: string
  /** Renders the red "Важливо" pill before the title. */
  important?: boolean
  title: string
  /** Language of the title: the page language, or the original as a fallback. */
  lang?: Lang
}

/** A single "Цифра дня" statistic. */
export interface StatItem {
  value: string
  unit?: string
  caption: string
}

/** A navigation link. */
export interface NavLink {
  label: string
  href: string
  /** Shorter label for the compact mobile header nav. */
  shortLabel?: string
}

/** Staff role returned by the authentication API. */
export type StaffRole = 'admin' | 'moderator'

/** Authenticated staff identity. */
export interface AuthUser {
  id: string
  login: string
  role: StaffRole
}

/** Publication state used by the Go admin API. */
export type NewsStatus = 'draft' | 'published'

/** Editable news fields, mirroring the backend request DTO. */
export interface NewsFormValues {
  category: Category
  title: string
  description: string
  text: string
  language: string
  status: NewsStatus
  main_event: boolean
  /** «Головна подія»: the article for the home-page hero. */
  hero?: boolean
  image_url: string
  source?: string
  source_url?: string
  /** Key of a finished direct upload; wins over video_url. */
  video_key?: string
  /** YouTube/Vimeo link or the current video file URL; empty removes the video. */
  video_url?: string
  /** Ordered image list: pending upload keys, current image URLs or image links. */
  images?: string[]
  /** ISO time when a draft goes live by itself; null means it is not scheduled. */
  publish_at?: string | null
}

/** News article displayed in the administration panel. */
export interface AdminNews extends NewsFormValues {
  id: string
  /** Always sent by the backend; null when the article has no video. */
  video?: NewsVideo | null
  /** Saved image URLs in display order. */
  images?: string[]
  slug: string
  views: number
  published_at: string | null
  created_at: string
  updated_at: string
  /** Translations into the two non-original languages, keyed by language. */
  translations?: Partial<Record<Lang, NewsTranslation>>
}

/** State of one article translation: queued, ready (or hand-edited) or given up. */
export type TranslationStatus = 'pending' | 'done' | 'failed'

/** An article translation shown in the admin editor. */
export interface NewsTranslation {
  title: string
  description: string
  text: string
  status: TranslationStatus
  /** Hand-edited: automatic translation never overwrites it. */
  manual: boolean
  /** Reason of the last failure; empty otherwise. */
  error: string
  updated_at: string
}

/** The hand-editable part of a translation. */
export interface TranslationFormValues {
  title: string
  description: string
  text: string
}

/** An ad format card of the advertising page, managed from the admin panel. */
export interface AdFormat {
  id: string
  title: string
  description: string
  /** Empty when the card has no image. */
  image_url: string
  position: number
}

/** A variant of an ad format, listed on that format's own page. */
export interface AdFormatItem {
  title: string
  /** Clarifies a title shared by several variants. */
  subtitle?: string
  text: string
}

/** Editable fields of an ad format card. A new `image` replaces the current one. */
export interface AdFormatFormValues {
  title: string
  description: string
  image?: File | null
  removeImage?: boolean
}

export type AdFormatMoveDirection = 'up' | 'down'

/** Kind of a contact; picks its icon, and the server validates the value and builds the link. */
export type ContactType = 'email' | 'telegram' | 'instagram' | 'threads' | 'facebook' | 'phone' | 'website'

/** A contact of the /contacts page, managed from the admin panel. */
export interface Contact {
  id: string
  type: ContactType
  /** Normalized value: the address, the bare handle, the phone or the URL. */
  value: string
  /** Optional caption shown instead of the type name; empty when unset. */
  label: string
  /** Server-built text shown on the page, e.g. `@mandat`. */
  display: string
  /** Server-built link, e.g. `https://t.me/mandat`. */
  href: string
  position: number
}

export interface ContactFormValues {
  type: ContactType
  value: string
  label: string
}

export type ContactMoveDirection = 'up' | 'down'

/** Subscriber count of the public Telegram channel, refreshed hourly by the backend. */
export interface TelegramChannelStats {
  subscribers: number
  /** RFC 3339 time of the last successful refresh. */
  updated_at: string
}
