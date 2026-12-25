import { useState } from 'react'
import { Check, Copy, LoaderCircle, RefreshCw, Search, Trash2 } from 'lucide-react'

import { deleteArchiveImage, getNewsErrorMessage } from '@/api/news'
import ArchiveUpload from '@/components/admin/ArchiveUpload'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import useImageArchive from '@/hooks/use-image-archive'
import type { ArchiveImage } from '@/types'

interface ImageArchiveProps {
  /** Turns the archive into a picker: every photo gets «Вибрати». Without it the archive shows, copies, adds and deletes uploads. */
  onPick?: (image: ArchiveImage) => void
}

const dateFormatter = new Intl.DateTimeFormat('uk-UA', { day: '2-digit', month: 'short', year: 'numeric' })

const KIND_LABELS: Record<ArchiveImage['kind'], string> = { cover: 'Обкладинка', image: 'Фото', upload: 'Завантажено' }

const actionClassName =
  'h-8 rounded-none border border-mandat-line px-2 text-xs text-mandat-text hover:bg-mandat-surface-2'

/** The stored covers, article photos and archive uploads: add, search, preview, copy a link, delete an upload, or pick one. */
export default function ImageArchive({ onPick }: ImageArchiveProps) {
  const [query, setQuery] = useState('')
  const archive = useImageArchive(query)
  const [preview, setPreview] = useState<ArchiveImage | null>(null)
  const [copiedUrl, setCopiedUrl] = useState<string | null>(null)
  const [deletingImage, setDeletingImage] = useState<ArchiveImage | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [deleteError, setDeleteError] = useState<string | null>(null)

  // The new photos come first in the archive, once no search hides them.
  const showUploaded = () => {
    setQuery('')
    archive.startOver()
  }

  const copy = async (url: string) => {
    try {
      await copyText(url)
      setCopiedUrl(url)
    } catch {
      // The browser refused the clipboard: the link stays visible in the preview to copy by hand.
      setPreview(archive.items.find((image) => image.url === url) ?? null)
    }
  }

  const askToDelete = (image: ArchiveImage) => {
    setDeleteError(null)
    setDeletingImage(image)
  }

  const deleteImage = async () => {
    if (!deletingImage) return
    setDeleting(true)
    setDeleteError(null)

    try {
      await deleteArchiveImage(deletingImage.url)
      setDeletingImage(null)
      setPreview(null)
      archive.remove(deletingImage.url)
    } catch (error) {
      setDeleteError(getNewsErrorMessage(error))
    } finally {
      setDeleting(false)
    }
  }

  const actions = (image: ArchiveImage) => (
    <>
      <Button type="button" variant="ghost" onClick={() => void copy(image.url)} className={actionClassName}>
        {copiedUrl === image.url ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
        {copiedUrl === image.url ? 'Скопійовано' : 'Копіювати посилання'}
      </Button>
      {onPick && (
        <Button
          type="button"
          onClick={() => onPick(image)}
          className="h-8 rounded-none bg-mandat-red px-3 text-xs text-white hover:bg-mandat-red-bright"
        >
          Вибрати
        </Button>
      )}
      {!onPick && image.kind === 'upload' && (
        <Button type="button" variant="ghost" onClick={() => askToDelete(image)} className={actionClassName}>
          <Trash2 className="size-3.5" />
          Видалити
        </Button>
      )}
    </>
  )

  return (
    <div className="space-y-4">
      <ArchiveUpload onUploaded={showUploaded} />

      <div className="relative">
        <Search className="absolute left-3 top-3.5 size-4 text-mandat-muted" />
        <Input
          id="image-archive-search"
          type="search"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          maxLength={100}
          placeholder="Пошук за назвою новини, підписом або автором фото"
          className="h-11 rounded-none border-mandat-line bg-mandat-bg pl-10 text-mandat-text placeholder:text-mandat-muted"
        />
      </div>

      {archive.items.length > 0 && (
        <ul aria-label="Архів зображень" className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
          {archive.items.map((image) => (
            <li key={image.url} className="flex flex-col border border-mandat-line bg-mandat-surface">
              <button
                type="button"
                onClick={() => setPreview(image)}
                aria-label={`Переглянути: ${imageName(image)}`}
                className="block aspect-[16/10] overflow-hidden bg-mandat-bg"
              >
                <img
                  src={image.url}
                  alt={imageName(image)}
                  loading="lazy"
                  className="size-full object-cover transition-transform hover:scale-105"
                />
              </button>
              <div className="flex flex-1 flex-col gap-1 p-3 text-xs">
                <span className="font-semibold uppercase tracking-[0.15em] text-mandat-red-bright">
                  {KIND_LABELS[image.kind]}
                </span>
                {image.caption && <p className="text-sm text-mandat-text">{image.caption}</p>}
                {image.author && <p className="text-mandat-muted">Автор: {image.author}</p>}
                <p className="text-mandat-muted">
                  {[image.news_title, formatDate(image.news_created_at)].filter(Boolean).join(' · ')}
                </p>
                <div className="mt-auto flex flex-wrap gap-2 pt-2">{actions(image)}</div>
              </div>
            </li>
          ))}
        </ul>
      )}

      {archive.loading ? (
        <div role="status" className="flex items-center justify-center gap-2 py-8 text-sm text-mandat-muted">
          <LoaderCircle className="size-4 animate-spin" />
          Завантаження…
        </div>
      ) : archive.error ? (
        <div className="flex flex-col items-center gap-3 py-8 text-center text-sm">
          <p role="alert" className="text-mandat-red-bright">{archive.error}</p>
          <Button type="button" variant="ghost" onClick={archive.retry} className={actionClassName}>
            <RefreshCw className="size-3.5" />
            Спробувати ще
          </Button>
        </div>
      ) : archive.items.length === 0 ? (
        <p className="py-8 text-center text-sm text-mandat-muted">Зображень не знайдено</p>
      ) : (
        archive.hasMore && (
          <div className="flex justify-center">
            <Button type="button" variant="ghost" onClick={archive.loadMore} className={`${actionClassName} h-10 px-5`}>
              Показати ще
            </Button>
          </div>
        )
      )}

      <Dialog open={preview !== null} onOpenChange={(open) => !open && setPreview(null)}>
        <DialogContent className="rounded-none border-mandat-line bg-mandat-surface text-mandat-text sm:max-w-4xl">
          {preview && (
            <>
              <DialogHeader>
                <DialogTitle>{imageName(preview)}</DialogTitle>
                <DialogDescription className="text-mandat-muted">
                  {[preview.author && `Автор: ${preview.author}`, preview.news_title || KIND_LABELS[preview.kind]]
                    .filter(Boolean)
                    .join(' · ')}
                </DialogDescription>
              </DialogHeader>
              <img src={preview.url} alt={imageName(preview)} className="w-full bg-mandat-bg" />
              <p className="break-all text-xs text-mandat-muted">{preview.url}</p>
              <div className="flex flex-wrap gap-2">{actions(preview)}</div>
            </>
          )}
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={deletingImage !== null}
        onOpenChange={(open) => !open && !deleting && setDeletingImage(null)}
      >
        <AlertDialogContent className="rounded-none border-mandat-line bg-mandat-surface text-mandat-text">
          <AlertDialogHeader>
            <div className="mb-2 flex size-10 items-center justify-center bg-mandat-red/15 text-mandat-red-bright">
              <Trash2 className="size-5" />
            </div>
            <AlertDialogTitle className="text-xl">Видалити фото?</AlertDialogTitle>
            <AlertDialogDescription className="text-mandat-muted">
              Фото буде видалено зі сховища назавжди. У новинах, куди його вже додали, залишаться власні копії, а
              скопійовані посилання на це фото перестануть працювати.
            </AlertDialogDescription>
          </AlertDialogHeader>
          {deleteError && <p role="alert" className="bg-mandat-red/10 p-3 text-sm text-mandat-red-bright">{deleteError}</p>}
          <AlertDialogFooter>
            <AlertDialogCancel
              disabled={deleting}
              className="rounded-none border-mandat-line bg-mandat-bg text-mandat-text hover:bg-mandat-surface-2 hover:text-mandat-text"
            >
              Скасувати
            </AlertDialogCancel>
            <AlertDialogAction
              disabled={deleting}
              onClick={(event) => {
                event.preventDefault()
                void deleteImage()
              }}
              className="rounded-none bg-mandat-red text-white hover:bg-mandat-red-bright"
            >
              {deleting && <LoaderCircle className="size-4 animate-spin" />}
              {deleting ? 'Видалення...' : 'Видалити'}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

function imageName(image: ArchiveImage): string {
  return image.caption || image.news_title || 'Зображення з архіву'
}

function formatDate(value: string): string {
  const date = new Date(value)

  return Number.isNaN(date.getTime()) ? '' : dateFormatter.format(date)
}

// copyText puts text on the clipboard; without the Clipboard API (a page outside a secure
// context) it falls back to a hidden textarea.
async function copyText(text: string): Promise<void> {
  if (navigator.clipboard) {
    await navigator.clipboard.writeText(text)
    return
  }

  const area = document.createElement('textarea')
  area.value = text
  area.setAttribute('readonly', '')
  area.style.position = 'fixed'
  area.style.opacity = '0'
  document.body.appendChild(area)
  area.select()
  document.execCommand('copy')
  area.remove()
}
