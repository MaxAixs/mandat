import PhotoCaption from '@/components/PhotoCaption'
import { useT } from '@/i18n/hooks'
import type { NewsVideo } from '@/types'

interface ArticleVideoProps {
  video: NewsVideo
  title: string
  /** Cover image shown before a stored file starts playing. */
  poster?: string
}

export default function ArticleVideo({ video, title, poster }: ArticleVideoProps) {
  const t = useT()

  return (
    <figure>
      {video.kind === 'embed' ? (
        <div className="relative aspect-video w-full overflow-hidden border border-mandat-line bg-black">
          <iframe
            src={video.url}
            title={t.article.video(title)}
            allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture; web-share"
            allowFullScreen
            loading="lazy"
            referrerPolicy="strict-origin-when-cross-origin"
            className="absolute inset-0 h-full w-full"
          />
        </div>
      ) : (
        <video
          src={video.url}
          poster={poster}
          controls
          preload="metadata"
          playsInline
          className="w-full border border-mandat-line bg-black"
        />
      )}
      <PhotoCaption caption={video.caption} />
    </figure>
  )
}
