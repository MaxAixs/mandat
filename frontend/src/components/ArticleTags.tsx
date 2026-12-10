import { Link } from 'react-router'

import { useLocalizedPath, useT } from '@/i18n/hooks'

// ArticleTags lists the article tags as pills; each opens the search page for that tag.
export default function ArticleTags({ tags }: { tags: string[] }) {
  const t = useT()
  const localizedPath = useLocalizedPath()
  if (tags.length === 0) return null

  return (
    <nav aria-label={t.article.tags} className="mt-10">
      <ul className="flex flex-wrap gap-2">
        {tags.map((tag) => (
          <li key={tag}>
            <Link
              to={localizedPath(`/search?q=${encodeURIComponent(tag)}`)}
              className="inline-flex items-center rounded-full border border-mandat-muted/60 px-4 py-2 text-[13px] font-medium uppercase tracking-wide text-mandat-text no-underline transition-colors hover:border-mandat-red-bright hover:text-mandat-red-bright"
            >
              {tag}
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  )
}
