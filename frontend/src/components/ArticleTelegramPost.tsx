import { useEffect, useRef, useState } from 'react'

import { TELEGRAM_CHANNEL } from '@/constants'
import { useTheme } from '@/hooks/use-theme'
import { useT } from '@/i18n/hooks'
import { cn } from '@/lib/utils'

const TELEGRAM_ORIGIN = 'https://t.me'

/** ArticleTelegramPost shows a post, named channel/id, and below it the way to our channel. */
export default function ArticleTelegramPost({ post }: { post: string }) {
  const t = useT()
  const { theme } = useTheme()
  const frameRef = useRef<HTMLIFrameElement>(null)
  // The height Telegram reported, with the frame address it is for.
  const [reported, setReported] = useState({ src: '', height: 0 })
  const url = `${TELEGRAM_ORIGIN}/${post}`
  const src = `${url}?embed=1&userpic=true${theme === 'dark' ? '&dark=1' : ''}`
  // 0 until the post is loaded, also after a theme switch.
  const height = reported.src === src ? reported.height : 0

  useEffect(() => {
    const onMessage = (event: MessageEvent) => {
      if (event.origin !== TELEGRAM_ORIGIN || !event.source || event.source !== frameRef.current?.contentWindow) return
      const next = resizeHeight(event.data)
      if (next) setReported({ src, height: next })
    }
    window.addEventListener('message', onMessage)

    return () => window.removeEventListener('message', onMessage)
  }, [src])

  return (
    <figure>
      <div className="relative mx-auto max-w-[520px]">
        {!height && (
          <a
            href={url}
            target="_blank"
            rel="noopener noreferrer"
            className="flex min-h-40 items-center justify-center border border-mandat-line bg-mandat-surface p-4 text-center text-mandat-text underline"
          >
            {t.article.telegramOpen}
          </a>
        )}
        {/* The key replaces the frame with the theme: a new src would add a step to the browser history. */}
        {/* The color scheme is the one Telegram's page uses: with another one browsers paint a backdrop behind it. */}
        <iframe
          key={src}
          ref={frameRef}
          src={src}
          title={t.article.telegramPost}
          loading="lazy"
          tabIndex={height ? undefined : -1}
          aria-hidden={height ? undefined : true}
          allowFullScreen
          referrerPolicy="strict-origin-when-cross-origin"
          style={height ? { height } : undefined}
          className={cn('w-full [color-scheme:light_dark]', height ? 'block' : 'pointer-events-none absolute inset-0 h-full opacity-0')}
        />
      </div>
      <figcaption className="mt-3 text-center text-[15px] leading-6 text-mandat-muted">
        {t.article.telegramSubscribe}{' '}
        <a
          href={TELEGRAM_CHANNEL.url}
          target="_blank"
          rel="noopener noreferrer"
          className="text-mandat-red-bright no-underline hover:underline"
        >
          {t.article.telegramChannel}
        </a>
      </figcaption>
    </figure>
  )
}

// resizeHeight reads the height from a message of the Telegram widget; 0 for any other message.
function resizeHeight(data: unknown): number {
  if (typeof data !== 'string') return 0
  try {
    const message = JSON.parse(data) as { event?: unknown; height?: unknown } | null
    const height = message?.event === 'resize' ? message.height : 0

    return typeof height === 'number' && Number.isFinite(height) && height > 0 ? height : 0
  } catch {
    return 0
  }
}
