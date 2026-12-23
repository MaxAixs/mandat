import { useEffect, useState } from 'react'
import { LoaderCircle, RefreshCw } from 'lucide-react'

import { getAdminNews, getNewsErrorMessage, retranslateNews, saveNewsTranslation } from '@/api/news'
import NewsTagsField from '@/components/admin/NewsTagsField'
import RichTextEditor from '@/components/admin/RichTextEditor'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import {
  MAX_CAPTION_LENGTH,
  MAX_META_DESCRIPTION_LENGTH,
  MAX_TAB_TITLE_INPUT_LENGTH,
} from '@/lib/news-validation'
import type { Lang } from '@/i18n/langs'
import type { AdminNews, NewsTranslation, TranslationFormValues } from '@/types'

// A pending translation is re-read this often until the worker finishes it.
const POLL_INTERVAL_MS = 5000

const inputClassName =
  'h-11 rounded-none border-mandat-line bg-mandat-bg text-mandat-text placeholder:text-mandat-muted focus-visible:ring-mandat-red-bright/30'
const labelClassName = 'text-xs font-medium tracking-wide text-mandat-muted'

interface NewsTranslationPanelProps {
  article: AdminNews
  lang: Lang
  /** Receives the article returned by a save, a retranslate or a status poll. */
  onArticleChange: (article: AdminNews) => void
}

/**
 * NewsTranslationPanel edits one translation of a saved article: its status, the title,
 * description, text, SEO description, tags and photo captions, «Зберегти переклад» and
 * «Перекласти знову». While the translation is pending it re-fetches the article every 5 seconds.
 */
export default function NewsTranslationPanel({ article, lang, onArticleChange }: NewsTranslationPanelProps) {
  const translation = article.translations?.[lang]
  const images = article.images ?? []
  const [values, setValues] = useState<TranslationFormValues>(() => formValues(translation, images.length))
  // The fields follow the stored translation until the editor changes them.
  const [source, setSource] = useState(translation)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const pending = translation?.status === 'pending'
  const slug = article.slug

  if (source !== translation) {
    setSource(translation)
    setValues(formValues(translation, images.length))
  }

  useEffect(() => {
    if (!pending) return

    const timer = setInterval(() => {
      getAdminNews(slug).then(onArticleChange, () => undefined)
    }, POLL_INTERVAL_MS)

    return () => clearInterval(timer)
  }, [pending, slug, onArticleChange])

  const run = (action: () => Promise<AdminNews>) => {
    setBusy(true)
    setError(null)
    action().then(
      (updated) => {
        setBusy(false)
        onArticleChange(updated)
      },
      (actionError: unknown) => {
        setBusy(false)
        setError(getNewsErrorMessage(actionError))
      },
    )
  }

  const save = () => {
    if (values.title.trim() === '') {
      setError('Введіть заголовок перекладу.')
      return
    }
    run(() => saveNewsTranslation(slug, lang, values))
  }

  const fieldId = (name: string) => `translation-${lang}-${name}`

  return (
    <div className="grid gap-5">
      <p role="status" className="text-sm text-mandat-muted">
        {statusText(translation)}
      </p>

      <div className="space-y-2">
        <label htmlFor={fieldId('title')} className={labelClassName}>ЗАГОЛОВОК</label>
        <Input
          id={fieldId('title')}
          value={values.title}
          onChange={(event) => setValues((current) => ({ ...current, title: event.target.value }))}
          className={inputClassName}
        />
      </div>

      <div className="space-y-2">
        <label htmlFor={fieldId('tab-title')} className={labelClassName}>ЗАГОЛОВОК ВКЛАДКИ</label>
        <Input
          id={fieldId('tab-title')}
          value={values.tab_title}
          maxLength={MAX_TAB_TITLE_INPUT_LENGTH}
          onChange={(event) => setValues((current) => ({ ...current, tab_title: event.target.value }))}
          className={inputClassName}
        />
      </div>

      <div className="space-y-2">
        <label htmlFor={fieldId('description')} className={labelClassName}>ОПИС</label>
        <Textarea
          id={fieldId('description')}
          value={values.description}
          onChange={(event) => setValues((current) => ({ ...current, description: event.target.value }))}
          className="min-h-20 rounded-none border-mandat-line bg-mandat-bg text-mandat-text"
        />
      </div>

      <div className="space-y-2">
        <div id={fieldId('text-label')} className={labelClassName}>ТЕКСТ</div>
        <RichTextEditor
          id={fieldId('text')}
          labelledBy={fieldId('text-label')}
          value={values.text}
          onChange={(text) => setValues((current) => ({ ...current, text }))}
        />
      </div>

      <div className="space-y-2">
        <label htmlFor={fieldId('meta-description')} className={labelClassName}>SEO-ОПИС</label>
        <Textarea
          id={fieldId('meta-description')}
          value={values.meta_description}
          maxLength={MAX_META_DESCRIPTION_LENGTH}
          onChange={(event) => setValues((current) => ({ ...current, meta_description: event.target.value }))}
          className="min-h-16 rounded-none border-mandat-line bg-mandat-bg text-mandat-text"
        />
      </div>

      <div className="space-y-2">
        <label htmlFor={fieldId('tags')} className={labelClassName}>ТЕГИ</label>
        <NewsTagsField
          id={fieldId('tags')}
          value={values.tags}
          onChange={(tags) => setValues((current) => ({ ...current, tags }))}
        />
      </div>

      {article.cover_url && (
        <div className="space-y-2">
          <label htmlFor={fieldId('image-caption')} className={labelClassName}>ПІДПИС ДО ОБКЛАДИНКИ</label>
          <Input
            id={fieldId('image-caption')}
            value={values.cover_caption}
            maxLength={MAX_CAPTION_LENGTH}
            onChange={(event) => setValues((current) => ({ ...current, cover_caption: event.target.value }))}
            className={inputClassName}
          />
        </div>
      )}

      {article.video && (
        <div className="space-y-2">
          <label htmlFor={fieldId('video-caption')} className={labelClassName}>ПІДПИС ДО ВІДЕО</label>
          <Input
            id={fieldId('video-caption')}
            value={values.video_caption}
            maxLength={MAX_CAPTION_LENGTH}
            onChange={(event) => setValues((current) => ({ ...current, video_caption: event.target.value }))}
            className={inputClassName}
          />
        </div>
      )}

      {images.map((image, index) => (
        <div key={`${image.url}-${index}`} className="flex gap-3">
          <img src={image.url} alt="" className="size-11 shrink-0 object-cover" />
          <div className="min-w-0 flex-1 space-y-2">
            <label htmlFor={fieldId(`image-caption-${index}`)} className={labelClassName}>
              ПІДПИС ДО ФОТО {index + 1}
            </label>
            <Input
              id={fieldId(`image-caption-${index}`)}
              value={values.image_captions[index] ?? ''}
              maxLength={MAX_CAPTION_LENGTH}
              onChange={(event) =>
                setValues((current) => ({
                  ...current,
                  image_captions: current.image_captions.map((caption, position) =>
                    position === index ? event.target.value : caption,
                  ),
                }))
              }
              className={inputClassName}
            />
          </div>
        </div>
      ))}

      {error && <p role="alert" className="text-sm text-mandat-red-bright">{error}</p>}

      <div className="flex flex-wrap justify-end gap-3">
        <Button
          type="button"
          variant="outline"
          disabled={busy}
          onClick={() => run(() => retranslateNews(slug, lang))}
          className="rounded-none border-mandat-line bg-mandat-bg text-mandat-text hover:bg-mandat-surface-2"
        >
          <RefreshCw className="size-4" aria-hidden="true" />
          Перекласти знову
        </Button>
        <Button
          type="button"
          disabled={busy}
          onClick={save}
          className="rounded-none bg-mandat-red px-6 text-white hover:bg-mandat-red-bright"
        >
          {busy && <LoaderCircle className="size-4 animate-spin" aria-hidden="true" />}
          Зберегти переклад
        </Button>
      </div>
    </div>
  )
}

// formValues fills the form from a stored translation with one caption per current image:
// captions of images added later start empty, those of removed images are dropped.
function formValues(translation: NewsTranslation | undefined, imageCount: number): TranslationFormValues {
  const captions = translation?.image_captions ?? []

  return {
    title: translation?.title ?? '',
    tab_title: translation?.tab_title ?? '',
    description: translation?.description ?? '',
    text: translation?.text ?? '',
    meta_description: translation?.meta_description ?? '',
    tags: translation?.tags ?? [],
    cover_caption: translation?.cover_caption ?? '',
    image_captions: Array.from({ length: imageCount }, (_, index) => captions[index] ?? ''),
    video_caption: translation?.video_caption ?? '',
  }
}

function statusText(translation: NewsTranslation | undefined): string {
  if (!translation || translation.status === 'pending') return 'Перекладається…'
  if (translation.status === 'failed') return `Помилка: ${translation.error || 'невідома'}`

  return translation.manual ? 'Відредаговано вручну' : 'Готово'
}
