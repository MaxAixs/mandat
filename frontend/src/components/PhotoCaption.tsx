import { useT } from '@/i18n/hooks'
import { cn } from '@/lib/utils'

interface PhotoCaptionProps {
  caption?: string
  author?: string
  className?: string
}

// PhotoCaption is the <figcaption> of an article photo: the caption, then «Фото: <author>».
// Nothing is rendered when both are empty.
export default function PhotoCaption({ caption, author, className }: PhotoCaptionProps) {
  const t = useT()
  if (!caption && !author) return null

  return (
    <figcaption className={cn('mt-2 text-[13px] leading-5 text-mandat-muted', className)}>
      {caption}
      {caption && author && ' · '}
      {author && `${t.article.photoBy} ${author}`}
    </figcaption>
  )
}
