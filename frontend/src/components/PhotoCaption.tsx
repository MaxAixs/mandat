import { useT } from '@/i18n/hooks'
import { cn } from '@/lib/utils'

interface PhotoCaptionProps {
  caption?: string
  author?: string
  className?: string
}

// PhotoCaption is the <figcaption> of an article photo: the caption, and below it the
// credit «Фото: <author>» on its own line. Nothing is rendered when both are empty.
export default function PhotoCaption({ caption, author, className }: PhotoCaptionProps) {
  const t = useT()
  if (!caption && !author) return null

  return (
    <figcaption className={cn('mt-2 text-[13px] leading-5 text-mandat-muted', className)}>
      {caption && <span className="block">{caption}</span>}
      {author && <span className="mt-0.5 block text-xs opacity-80">{`${t.article.photoBy} ${author}`}</span>}
    </figcaption>
  )
}
