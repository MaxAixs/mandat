import { useEffect, useState } from 'react'

import { checkNewsSeo } from '@/api/news'

// The server is asked this long after the editor stops typing.
const CHECK_DELAY_MS = 400

interface SeoUniqueness {
  /** null until the server answers for the current texts. */
  titleTaken: boolean | null
  metaDescriptionTaken: boolean | null
  slugTaken: boolean | null
  failed: boolean
}

interface Answer extends SeoUniqueness {
  key: string
}

const UNANSWERED: SeoUniqueness = { titleTaken: null, metaDescriptionTaken: null, slugTaken: null, failed: false }

// useSeoUniqueness asks the server whether another article already has this title, SEO
// description or link newSlug, 400 ms after they stop changing; slug is the edited article,
// empty for a new one, and an empty newSlug is not checked.
export default function useSeoUniqueness(
  title: string,
  metaDescription: string,
  slug: string,
  newSlug: string,
): SeoUniqueness {
  const trimmedTitle = title.trim()
  const trimmedMeta = metaDescription.trim()
  const key = `${slug}\n${newSlug}\n${trimmedTitle}\n${trimmedMeta}`
  const [answer, setAnswer] = useState<Answer | null>(null)

  useEffect(() => {
    if (!trimmedTitle && !trimmedMeta && !newSlug) return

    const controller = new AbortController()
    const timer = setTimeout(() => {
      checkNewsSeo(
        { title: trimmedTitle, meta_description: trimmedMeta, slug, new_slug: newSlug },
        controller.signal,
      ).then(
        (result) =>
          setAnswer({
            key,
            titleTaken: result.title_taken,
            metaDescriptionTaken: result.meta_description_taken,
            slugTaken: newSlug ? Boolean(result.slug_taken) : false,
            failed: false,
          }),
        () => {
          if (!controller.signal.aborted) setAnswer({ ...UNANSWERED, key, failed: true })
        },
      )
    }, CHECK_DELAY_MS)

    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [key, trimmedTitle, trimmedMeta, slug, newSlug])

  if (answer?.key !== key) return UNANSWERED

  return {
    titleTaken: answer.titleTaken,
    metaDescriptionTaken: answer.metaDescriptionTaken,
    slugTaken: answer.slugTaken,
    failed: answer.failed,
  }
}
