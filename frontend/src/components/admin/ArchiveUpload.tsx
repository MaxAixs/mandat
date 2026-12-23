import { useRef } from 'react'
import { ImageOff, ImagePlus, LoaderCircle, X } from 'lucide-react'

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

/** Adds photos from the computer to the image archive, each with an optional caption and author. */
export default function ArchiveUpload({ onUploaded }: ArchiveUploadProps) {
  const inputRef = useRef<HTMLInputElement>(null)
  const uploads = useArchiveUploads(onUploaded)

  return (
    <div className="space-y-3">
      <Button
        type="button"
        disabled={uploads.uploading}
        onClick={() => inputRef.current?.click()}
        className="h-11 rounded-none bg-mandat-red px-5 text-white hover:bg-mandat-red-bright"
      >
        <ImagePlus className="size-4" />
        Додати зображення
      </Button>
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
              const { name } = item.file

              return (
                <li key={item.id} className="flex gap-3">
                  {IMAGE_TYPES.includes(item.file.type) ? (
                    <img src={item.preview} alt="" className="size-20 shrink-0 bg-mandat-bg object-contain" />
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
