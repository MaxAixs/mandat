import ImageArchive from '@/components/admin/ImageArchive'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import type { ArchiveImage } from '@/types'

interface ImageArchiveDialogProps {
  open: boolean
  title: string
  onClose: () => void
  onPick: (image: ArchiveImage) => void
}

/** The image archive as a picker over the article editor. */
export default function ImageArchiveDialog({ open, title, onClose, onPick }: ImageArchiveDialogProps) {
  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent className="flex max-h-[90vh] flex-col overflow-hidden rounded-none border-mandat-line bg-mandat-surface p-0 text-mandat-text sm:max-w-6xl">
        <DialogHeader className="border-b border-mandat-line px-6 py-4 text-left">
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription className="text-mandat-muted">
            Фото збережеться в новині як окрема копія разом із підписом і автором.
          </DialogDescription>
        </DialogHeader>
        <div className="min-h-0 flex-1 overflow-y-auto px-6 py-5">{open && <ImageArchive onPick={onPick} />}</div>
      </DialogContent>
    </Dialog>
  )
}
