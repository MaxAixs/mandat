import { useEffect, useRef, useState } from 'react'

import {
  getNewsErrorMessage,
  MAX_IMAGES,
  requestImageUpload,
  uploadFile,
  uploadImageToServer,
} from '@/api/news'
import { fileNameFromUrl, normalizeFileName } from '@/lib/file-name'
import { validateImageFile, validateImageLink } from '@/lib/news-validation'
import type { NewsImage } from '@/types'

// A direct upload without progress for this long goes through the server instead.
const DIRECT_STALL_MS = 20_000

// Shown beside a photo that reached the storage in a roundabout way.
const FALLBACK_WARNINGS = {
  server: 'Хмарне сховище недоступне. Фото збережено на сервері сайту, у хмару воно перейде автоматично.',
  cloud: 'Напряму в хмару завантажити не вдалося, тому фото завантажено через сервер сайту.',
}

export interface ImageItem {
  id: string
  /** What the form sends: a saved image URL, a pending upload key or an image link. */
  value: string
  /** Thumbnail source: the saved URL, the link, or a local preview of the file. */
  preview: string
  status: 'ready' | 'uploading' | 'error'
  /** Uploaded share of the file, 0..1. */
  progress: number
  error: string | null
  /** The photo is usable, but was not uploaded the usual way. */
  warning: string | null
  /** Optional photo caption and author, sent with the image. */
  caption: string
  author: string
  /** Stored file name the editor types; '' means automatic. */
  fileName: string
  /** The name a saved photo is stored under now; '' for a new one. */
  storedName: string
}

// useImageUploads keeps the editor's ordered image list: saved images, files uploading
// straight to storage (or through the server when that fails) and pasted links, each with its
// caption and author. Unmounting aborts running uploads.
export default function useImageUploads(initial: NewsImage[]) {
  const [items, setItems] = useState<ImageItem[]>(() =>
    initial.map((image, index) => ({
      id: `saved-${index}`,
      value: image.url,
      preview: image.url,
      status: 'ready',
      progress: 1,
      error: null,
      warning: null,
      caption: image.caption ?? '',
      author: image.author ?? '',
      fileName: fileNameFromUrl(image.url),
      storedName: fileNameFromUrl(image.url),
    })),
  )
  const [notice, setNotice] = useState<string | null>(null)
  const counter = useRef(0)
  const controllers = useRef(new Map<string, AbortController>())
  const previews = useRef(new Map<string, string>())

  useEffect(() => {
    const running = controllers.current
    const objectUrls = previews.current

    return () => {
      running.forEach((controller) => controller.abort())
      objectUrls.forEach((url) => URL.revokeObjectURL(url))
    }
  }, [])

  const patch = (id: string, change: Partial<ImageItem>) => {
    setItems((current) => current.map((item) => (item.id === id ? { ...item, ...change } : item)))
  }

  const upload = async (id: string, file: File) => {
    const controller = new AbortController()
    controllers.current.set(id, controller)
    const onProgress = (progress: number) => patch(id, { progress })

    try {
      const target = await requestImageUpload(file)
      let value = target.key
      let warning: string | null = null
      try {
        await uploadFile(target.upload_url, file, onProgress, controller.signal, DIRECT_STALL_MS)
      } catch (error) {
        if (controller.signal.aborted) throw error
        patch(id, { progress: 0 })
        const stored = await uploadImageToServer(file, onProgress, controller.signal)
        value = stored.key
        warning = FALLBACK_WARNINGS[stored.stored_on]
      }
      patch(id, { value, warning, status: 'ready', progress: 1 })
    } catch (error) {
      if (!controller.signal.aborted) patch(id, { status: 'error', error: getNewsErrorMessage(error) })
    } finally {
      controllers.current.delete(id)
    }
  }

  const addFiles = (files: File[]) => {
    const room = MAX_IMAGES - items.length
    setNotice(files.length > room ? `Можна додати не більше ${MAX_IMAGES} фото.` : null)

    const added: ImageItem[] = files.slice(0, Math.max(room, 0)).map((file) => {
      const id = `new-${++counter.current}`
      const invalid = validateImageFile(file)
      const preview = URL.createObjectURL(file)
      previews.current.set(id, preview)
      if (!invalid) void upload(id, file)

      return {
        id,
        value: '',
        preview,
        status: invalid ? 'error' : 'uploading',
        progress: 0,
        error: invalid,
        warning: null,
        caption: '',
        author: '',
        fileName: '',
        storedName: '',
      }
    })
    setItems((current) => [...current, ...added])
  }

  // addLink appends a photo by its link; a photo from the archive brings its caption and author.
  const addLink = (url: string, credits: { caption?: string; author?: string } = {}): boolean => {
    const link = url.trim()
    const problem =
      validateImageLink(link) ??
      (items.some((item) => item.value === link) ? 'Це фото вже додано.' : null) ??
      (items.length >= MAX_IMAGES ? `Можна додати не більше ${MAX_IMAGES} фото.` : null)
    setNotice(problem)
    if (problem) return false

    const id = `new-${++counter.current}`
    setItems((current) => [
      ...current,
      {
        id,
        value: link,
        preview: link,
        status: 'ready',
        progress: 1,
        error: null,
        warning: null,
        caption: credits.caption ?? '',
        author: credits.author ?? '',
        fileName: '',
        storedName: '',
      },
    ])
    return true
  }

  const move = (id: string, direction: 'up' | 'down') => {
    setItems((current) => {
      const from = current.findIndex((item) => item.id === id)
      const to = direction === 'up' ? from - 1 : from + 1
      if (from < 0 || to < 0 || to >= current.length) return current

      const next = [...current]
      ;[next[from], next[to]] = [next[to], next[from]]
      return next
    })
  }

  const remove = (id: string) => {
    controllers.current.get(id)?.abort()
    const preview = previews.current.get(id)
    if (preview) {
      URL.revokeObjectURL(preview)
      previews.current.delete(id)
    }
    setNotice(null)
    setItems((current) => current.filter((item) => item.id !== id))
  }

  const describe = (id: string, change: Partial<Pick<ImageItem, 'caption' | 'author' | 'fileName'>>) =>
    patch(id, change)

  return {
    items,
    notice,
    uploading: items.some((item) => item.status === 'uploading'),
    /** The ordered list the form sends; failed uploads are left out. */
    values: items
      .filter((item) => item.status === 'ready')
      .map((item): NewsImage => {
        const image: NewsImage = { url: item.value, caption: item.caption.trim(), author: item.author.trim() }
        // A name is sent only when it is new: the same name keeps the stored file where it is.
        const fileName = normalizeFileName(item.fileName)
        if (fileName && fileName !== item.storedName) image.file_name = fileName
        return image
      }),
    addFiles,
    describe,
    addLink,
    move,
    remove,
  }
}
