import { useEffect, useRef, useState } from 'react'

import { addArchiveImage, getNewsErrorMessage } from '@/api/news'
import { validateImageFile, validateImageLink } from '@/lib/news-validation'

export interface ArchiveUploadItem {
  id: string
  /** The chosen file or the pasted link. */
  source: File | string
  /** Object URL of the file, or the link, for the thumbnail. */
  preview: string
  caption: string
  author: string
  /** A file the server would refuse: it is never sent. */
  invalid: boolean
  error: string | null
  /** Uploaded share of the file, 0..1; null while it is not being sent. */
  progress: number | null
  /** The thumbnail did not load. */
  broken?: boolean
}

/** What one press of the upload button has stored. */
export interface ArchiveUploadResult {
  added: number
  /** At least one photo waits on the server for the cloud storage. */
  onServer: boolean
}

// useArchiveUploads keeps the files and links chosen for the image archive and sends them one after
// another. A stored file leaves the list; a failed one stays and can be sent again. onDone runs
// after an upload that stored at least one photo.
export default function useArchiveUploads(onDone: () => void) {
  const [items, setItems] = useState<ArchiveUploadItem[]>([])
  const [uploading, setUploading] = useState(false)
  const [result, setResult] = useState<ArchiveUploadResult | null>(null)
  const counter = useRef(0)
  const controller = useRef<AbortController | null>(null)
  const previews = useRef(new Map<string, string>())

  useEffect(() => {
    const objectUrls = previews.current

    return () => {
      controller.current?.abort()
      // Tells the aborted upload that nobody waits for its result.
      controller.current = null
      objectUrls.forEach((url) => URL.revokeObjectURL(url))
    }
  }, [])

  const patch = (id: string, change: Partial<ArchiveUploadItem>) =>
    setItems((current) => current.map((item) => (item.id === id ? { ...item, ...change } : item)))

  const drop = (id: string) => {
    URL.revokeObjectURL(previews.current.get(id) ?? '')
    previews.current.delete(id)
    setItems((current) => current.filter((item) => item.id !== id))
  }

  const add = (files: File[]) => {
    const added = files.map((file): ArchiveUploadItem => {
      const id = `file-${++counter.current}`
      const preview = URL.createObjectURL(file)
      previews.current.set(id, preview)
      const error = validateImageFile(file)

      return { id, source: file, preview, caption: '', author: '', invalid: error !== null, error, progress: null }
    })
    setItems((current) => [...current, ...added])
  }

  // addLink takes a web link to a photo; it returns false for anything else.
  const addLink = (link: string) => {
    if (validateImageLink(link) !== null) return false
    const id = `file-${++counter.current}`
    const item: ArchiveUploadItem = {
      id,
      source: link,
      preview: link,
      caption: '',
      author: '',
      invalid: false,
      error: null,
      progress: null,
    }
    setItems((current) => [...current, item])

    return true
  }

  const upload = async () => {
    const current = new AbortController()
    controller.current = current
    setUploading(true)
    setResult(null)
    const stored: ArchiveUploadResult = { added: 0, onServer: false }
    for (const { id, source, caption, author, invalid } of items) {
      if (invalid) continue
      patch(id, { progress: 0, error: null })
      try {
        const image = await addArchiveImage(
          source,
          { caption: caption.trim(), author: author.trim() },
          (progress) => patch(id, { progress }),
          current.signal,
        )
        stored.added++
        stored.onServer ||= image.stored_on === 'server'
        drop(id)
      } catch (error) {
        if (current.signal.aborted) break
        patch(id, { progress: null, error: getNewsErrorMessage(error) })
      }
    }
    if (controller.current !== current) return
    controller.current = null
    setUploading(false)
    if (stored.added === 0) return
    setResult(stored)
    onDone()
  }

  // clear empties the list and stops a running upload.
  const clear = () => {
    controller.current?.abort()
    items.forEach((item) => drop(item.id))
  }

  return {
    items,
    uploading,
    /** The last finished upload; null when it stored nothing. */
    result,
    canUpload: !uploading && items.some((item) => !item.invalid),
    add,
    addLink,
    previewFailed: (id: string) => patch(id, { broken: true }),
    describe: (id: string, change: Partial<Pick<ArchiveUploadItem, 'caption' | 'author'>>) => patch(id, change),
    remove: drop,
    upload: () => void upload(),
    clear,
  }
}
