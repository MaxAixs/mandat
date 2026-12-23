import { useState } from 'react'
import type { KeyboardEvent, ReactNode } from 'react'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { parseTelegramPost } from '@/lib/rich-text'

interface TelegramPostPanelProps {
  /** Posts already in the text, as channel/id. */
  posts: string[]
  onInsert: (post: string) => void
  onKeyDown: (event: KeyboardEvent<HTMLDivElement>) => void
  renderActions: (post: string) => ReactNode
}

/** TelegramPostPanel puts a Telegram post into the article text by its link. */
export default function TelegramPostPanel({ posts, onInsert, onKeyDown, renderActions }: TelegramPostPanelProps) {
  const [url, setUrl] = useState('')
  const [invalid, setInvalid] = useState(false)

  const insert = () => {
    const post = parseTelegramPost(url)
    setInvalid(!post)
    if (!post) return
    setUrl('')
    onInsert(post)
  }

  return (
    <div
      role="group"
      aria-label="Допис Telegram"
      data-editor-panel=""
      onKeyDown={onKeyDown}
      className="space-y-2 border-b border-mandat-line p-2 text-xs"
    >
      <div className="flex flex-col gap-2 sm:flex-row">
        <Input
          autoFocus
          aria-label="Посилання на допис Telegram"
          aria-invalid={invalid}
          value={url}
          onChange={(event) => {
            setUrl(event.target.value)
            setInvalid(false)
          }}
          onKeyDown={(event) => {
            if (event.key !== 'Enter') return
            // Enter must not submit the article form.
            event.preventDefault()
            insert()
          }}
          placeholder="https://t.me/mandat_ua/1969"
          className="h-9 rounded-none border-mandat-line bg-mandat-bg text-mandat-text placeholder:text-mandat-muted focus-visible:ring-mandat-red-bright/30"
        />
        <Button type="button" onClick={insert} className="h-9 rounded-none bg-mandat-red text-white hover:bg-mandat-red-bright">
          Вставити
        </Button>
      </div>
      {invalid ? (
        <p role="alert" className="text-mandat-red-bright">
          Потрібне посилання на допис відкритого каналу: https://t.me/канал/номер
        </p>
      ) : (
        <p className="text-mandat-muted">
          Поставте курсор у текст, вставте посилання на допис і натисніть «Вставити». Під дописом буде посилання на наш канал.
        </p>
      )}
      {posts.length > 0 && (
        <ul className="max-h-56 space-y-1 overflow-y-auto">
          {posts.map((post) => (
            <li key={post} className="flex flex-wrap items-center gap-2 bg-mandat-surface p-1.5">
              <span className="min-w-24 flex-1 break-all text-mandat-text">t.me/{post}</span>
              {renderActions(post)}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
