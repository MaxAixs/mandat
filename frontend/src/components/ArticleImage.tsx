import { useEffect, useState } from 'react'
import { X } from 'lucide-react'

import PhotoCaption from '@/components/PhotoCaption'
import { useT } from '@/i18n/hooks'

interface ArticleImageProps {
  src: string
  /** Used when the photo has no caption. */
  alt: string
  caption?: string
  author?: string
}

// ArticleImage shows a whole article photo, portrait or landscape, with its caption and author;
// a click opens it full screen.
export default function ArticleImage({ src, alt, caption, author }: ArticleImageProps) {
  const [open, setOpen] = useState(false)
  const t = useT()

  useEffect(() => {
    if (!open) return

    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false)
    }
    // The page behind the viewer must not scroll while it is open.
    const previousOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    window.addEventListener('keydown', closeOnEscape)

    return () => {
      window.removeEventListener('keydown', closeOnEscape)
      document.body.style.overflow = previousOverflow
    }
  }, [open])

  const description = caption || alt

  return (
    <figure className="mx-auto w-fit max-w-full">
      <button
        type="button"
        aria-label={t.article.openPhoto}
        onClick={() => setOpen(true)}
        className="block max-w-full cursor-zoom-in border border-mandat-line bg-mandat-surface-2"
      >
        <img src={src} alt={description} loading="lazy" className="block max-h-[min(80vh,720px)] max-w-full" />
      </button>
      {/* As wide as the photo: a long caption must not widen the figure. */}
      <PhotoCaption caption={caption} author={author} className="w-0 min-w-full" />

      {open && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label={description}
          onClick={(event) => event.target === event.currentTarget && setOpen(false)}
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/90 p-4 md:p-10"
        >
          <figure className="flex max-h-full max-w-full flex-col items-center">
            <img src={src} alt={description} className="min-h-0 max-w-full flex-1 object-contain" />
            <PhotoCaption caption={caption} author={author} className="text-center text-white/80" />
          </figure>
          <button
            type="button"
            aria-label={t.article.close}
            autoFocus
            onClick={() => setOpen(false)}
            className="absolute right-4 top-4 p-2 text-white/80 transition-colors hover:text-white"
          >
            <X className="size-7" />
          </button>
        </div>
      )}
    </figure>
  )
}
