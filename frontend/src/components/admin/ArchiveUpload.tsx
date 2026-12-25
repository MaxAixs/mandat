import { useRef, useState } from 'react'
import { ImageOff, ImagePlus, Link2, LoaderCircle, X } from 'lucide-react'

import { IMAGE_TYPES } from '@/api/news'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import useArchiveUploads from '@/hooks/use-archive-uploads'
import { KEPT_ON_SERVER } from '@/lib/server-media'

interface ArchiveUploadProps {
  /** Called once per upload when at least one photo is stored. */
  onUploaded: () => void
}

const inputClassName =
  'h-9 rounded-none border-mandat-line bg-mandat-bg text-sm text-mandat-text placeholder:text-mandat-muted'

/** Adds photos from the computer or by link to the image archive, each with an optional caption and author. */
export default function ArchiveUpload({ onUploaded }: ArchiveUploadProps) {
  const inputRef = useRef<HTMLInputElement>(null)
  const uploads = useArchiveUploads(onUploaded)
  const [link, setLink] = useState('')
  const [linkError, setLinkError] = useState<string | null>(null)

  const addLink = () => {
    const trimmed = link.trim()
    if (!trimmed || uploads.uploading) return
    if (!uploads.addLink(trimmed)) {
      setLinkError('Вкажіть посилання, що починається з http:// або https://')
      return
    }
    setLink('')
    setLinkError(null)
  }

  return (
    <div className="space-y-3">
      <div className="flex flex-col gap-2 sm:flex-row">
        <Button
          type="button"
          disabled={uploads.uploading}
          onClick={() => inputRef.current?.click()}
          className="h-11 rounded-none bg-mandat-red px-5 text-white hover:bg-mandat-red-bright"
        >
          <ImagePlus className="size-4" />
          Додати зображення
        </Button>
        <div className="relative flex-1">
          <Link2 className="absolute left-3 top-3.5 size-4 text-mandat-muted" />
          <Input
            value={link}
            disabled={uploads.uploading}
            onChange={(event) => {
              setLink(event.target.value)
              setLinkError(null)
            }}
            onKeyDown={(event) => {
              if (event.key === 'Enter') {
                event.preventDefault()
                addLink()
              }
            }}
            aria-label="Посилання на зображення"
            aria-invalid={linkError !== null}
            placeholder="https://... посилання на фото"
            className="h-11 rounded-none border-mandat-line bg-mandat-bg pl-10 text-mandat-text placeholder:text-mandat-muted"
          />
        </div>
        <Button
          type="button"
          variant="ghost"
          disabled={uploads.uploading}
          onClick={addLink}
          className="h-11 rounded-none border border-mandat-line text-mandat-text hover:bg-mandat-surface-2"
        >
          Додати за посиланням
        </Button>
      </div>
      {linkError && <p role="alert" className="text-xs text-mandat-red-bright">{linkError}</p>}
      <input
        ref={inputRef}
        type="file"
        multiple
        accept={IMAGE_TYPES.join(',')}
        aria-label="Файли зображень"
        className="hidden"
        onChange={(event) => {
          uploads.add(Array.from(event.target.files ?? []))
          // The same file can be chosen again after it was removed.
          event.target.value = ''
        }}
      />

      {uploads.items.length > 0 && (
        <div className="space-y-3 border border-mandat-line bg-mandat-surface p-3">
          <ul aria-label="Нові зображення" className="space-y-3">
            {uploads.items.map((item) => {
              const { source } = item
              const name = typeof source === 'string' ? source : source.name

              return (
                <li key={item.id} className="flex gap-3">
                  {!item.broken && (typeof source === 'string' || IMAGE_TYPES.includes(source.type)) ? (
                    <img
                      src={item.preview}
                      alt=""
                      onError={() => uploads.previewFailed(item.id)}
                      className="size-20 shrink-0 bg-mandat-bg object-contain"
                    />
                  ) : (
                    <div className="flex size-20 shrink-0 items-center justify-center bg-mandat-bg text-mandat-muted">
                      <ImageOff className="size-6" />
                    </div>
                  )}
                  <div className="min-w-0 flex-1 space-y-2">
                    <div className="flex items-start gap-2">
                      <span className="min-w-0 flex-1 break-all text-xs text-mandat-muted">{name}</span>
                      <button
                        type="button"
                        aria-label={`Прибрати: ${name}`}
                        disabled={uploads.uploading}
                        onClick={() => uploads.remove(item.id)}
                        className="text-mandat-muted transition-colors hover:text-mandat-text disabled:cursor-not-allowed disabled:opacity-40"
                      >
                        <X className="size-4" />
                      </button>
                    </div>
                    {!item.invalid && (
                      <div className="grid gap-2 sm:grid-cols-2">
                        <Input
                          aria-label={`Підпис: ${name}`}
                          placeholder="Підпис (за ним фото можна знайти)"
                          maxLength={300}
                          disabled={uploads.uploading}
                          value={item.caption}
                          onChange={(event) => uploads.describe(item.id, { caption: event.target.value })}
                          className={inputClassName}
                        />
                        <Input
                          aria-label={`Автор: ${name}`}
                          placeholder="Автор фото"
                          maxLength={100}
                          disabled={uploads.uploading}
                          value={item.author}
                          onChange={(event) => uploads.describe(item.id, { author: event.target.value })}
                          className={inputClassName}
                        />
                      </div>
                    )}
                    {item.progress !== null && (
                      <p className="text-xs text-mandat-muted">
                        {/* The server still converts and stores a photo that is fully sent. */}
                        {item.progress < 1 ? `Завантаження ${Math.round(item.progress * 100)}%` : 'Збереження…'}
                      </p>
                    )}
                    {item.error && <p role="alert" className="text-xs text-mandat-red-bright">{item.error}</p>}
                  </div>
                </li>
              )
            })}
          </ul>
          <div className="flex flex-wrap gap-2">
            <Button
              type="button"
              disabled={!uploads.canUpload}
              onClick={uploads.upload}
              className="h-9 rounded-none bg-mandat-red text-white hover:bg-mandat-red-bright"
            >
              {uploads.uploading && <LoaderCircle className="size-4 animate-spin" />}
              Завантажити в архів
            </Button>
            <Button
              type="button"
              variant="ghost"
              onClick={uploads.clear}
              className="h-9 rounded-none text-mandat-muted hover:bg-mandat-surface-2 hover:text-mandat-text"
            >
              Скасувати
            </Button>
          </div>
        </div>
      )}
      {uploads.result && (
        <p role="status" className="text-sm text-mandat-muted">
          Додано зображень: {uploads.result.added}
          {uploads.result.onServer && `. ${KEPT_ON_SERVER}`}
        </p>
      )}
    </div>
  )
}
