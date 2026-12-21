import { useEffect } from 'react'

import { SITE_NAME } from '@/constants'

// useDocumentMeta sets the tab title to a trimmed non-empty tabTitle as-is, else
// «<title> — МАНДАТ», and <meta name="description"> while the page is shown; leaving the page
// restores both. Nothing changes without a title.
export default function useDocumentMeta(title?: string, description?: string, tabTitle?: string) {
  useEffect(() => {
    if (!title) return

    const previousTitle = document.title
    const customTitle = tabTitle?.trim()
    document.title = customTitle ? customTitle : `${title} — ${SITE_NAME}`

    let meta = document.head.querySelector<HTMLMetaElement>('meta[name="description"]')
    const created = !meta
    const previousDescription = meta?.content ?? ''
    if (!meta) {
      meta = document.createElement('meta')
      meta.name = 'description'
      document.head.appendChild(meta)
    }
    meta.content = description?.trim() ?? ''

    return () => {
      document.title = previousTitle
      if (created) meta.remove()
      else meta.content = previousDescription
    }
  }, [title, description, tabTitle])
}
