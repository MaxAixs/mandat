import { useCallback, useState, type FormEvent } from 'react'
import { CalendarDays, Crown, Image, LoaderCircle } from 'lucide-react'

import NewsImagesField from '@/components/admin/NewsImagesField'
import NewsScheduleField from '@/components/admin/NewsScheduleField'
import NewsTranslationPanel from '@/components/admin/NewsTranslationPanel'
import NewsVideoField from '@/components/admin/NewsVideoField'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { CATEGORIES } from '@/constants'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import useImageUploads from '@/hooks/use-image-uploads'
import useVideoUpload from '@/hooks/use-video-upload'
import { LANG_LABELS, LANGS, type Lang } from '@/i18n/langs'
import { validateNewsPayload, type NewsValidationErrors } from '@/lib/news-validation'
import { cn } from '@/lib/utils'
import type { AdminNews, Category, NewsFormValues } from '@/types'

const emptyNews: NewsFormValues = {
  category: 'Міжнародні новини',
  title: '',
  description: '',
  text: '',
  language: 'ua',
  status: 'published',
  main_event: false,
  hero: false,
  image_url: '',
  source: '',
  source_url: '',
  video_key: '',
  video_url: '',
  publish_at: null,
}

const inputClassName =
  'h-11 rounded-none border-mandat-line bg-mandat-bg text-mandat-text placeholder:text-mandat-muted focus-visible:ring-mandat-red-bright/30'

interface NewsEditorDialogProps {
  article?: AdminNews
  busy?: boolean
  error?: string | null
  onClose: () => void
  onSave: (values: NewsFormValues) => void
  /** Receives the article after a translation is saved, retranslated or polled. */
  onArticleChange?: (article: AdminNews) => void
}

export default function NewsEditorDialog({
  article,
  busy = false,
  error,
  onClose,
  onSave,
  onArticleChange,
}: NewsEditorDialogProps) {
  const [values, setValues] = useState<NewsFormValues>(() =>
    article
      ? {
          category: article.category,
          title: article.title,
          description: article.description,
          text: article.text,
          language: article.language,
          status: 'published',
          main_event: article.main_event,
          hero: article.hero ?? false,
          image_url: article.image_url,
          source: article.source ?? '',
          source_url: article.source_url ?? '',
          video_key: '',
          video_url: article.video?.url ?? '',
          publish_at: article.publish_at ?? null,
        }
      : emptyNews,
  )

  const publishAt = values.publish_at ?? null
  const scheduled = publishAt !== null
  const [errors, setErrors] = useState<NewsValidationErrors>({})
  // The saved article as the translation tabs last saw it; null tab is the original-language form.
  const [savedArticle, setSavedArticle] = useState(article)
  const [translationTab, setTranslationTab] = useState<Lang | null>(null)
  const shownTranslation = translationTab !== null && translationTab !== values.language ? translationTab : null

  const changeArticle = useCallback(
    (next: AdminNews) => {
      setSavedArticle(next)
      onArticleChange?.(next)
    },
    [onArticleChange],
  )

  const setVideo = useCallback((videoKey: string, videoUrl: string) => {
    setValues((current) => ({ ...current, video_key: videoKey, video_url: videoUrl }))
    setErrors((current) => {
      const next = { ...current }
      delete next.video_url
      return next
    })
  }, [])

  const onVideoUploaded = useCallback((key: string) => setVideo(key, ''), [setVideo])
  const videoUpload = useVideoUpload(onVideoUploaded)
  const imageUploads = useImageUploads(article?.images ?? [])
  const uploading = videoUpload.state.status === 'uploading' || imageUploads.uploading

  const update = <K extends keyof NewsFormValues>(key: K, value: NewsFormValues[K]) => {
    setValues((current) => ({ ...current, [key]: value }))
    setErrors((current) => {
      const next = { ...current }
      delete next[key]
      return next
    })
  }

  const removeVideo = () => {
    videoUpload.cancel()
    setVideo('', '')
  }

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (uploading) return
    const payload: NewsFormValues = { ...values, status: scheduled ? 'draft' : 'published' }
    const nextErrors = validateNewsPayload(payload)
    if (Object.keys(nextErrors).length > 0) {
      setErrors(nextErrors)
      return
    }

    onSave({ ...payload, images: imageUploads.values })
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent
        showCloseButton={false}
        className="flex max-h-[94vh] flex-col sm:max-w-5xl gap-0 overflow-hidden rounded-none border-mandat-line bg-mandat-surface p-0 text-mandat-text shadow-2xl shadow-black/50"
      >
        <DialogHeader className="border-b border-mandat-line px-6 py-5 text-left md:px-8">
          <div className="mb-1 text-[11px] font-semibold tracking-[0.2em] text-mandat-red-bright">
            {article ? 'РЕДАГУВАННЯ МАТЕРІАЛУ' : 'НОВИЙ МАТЕРІАЛ'}
          </div>
          <DialogTitle className="text-2xl font-medium tracking-wide">
            {article ? 'Редагувати новину' : 'Додати новину'}
          </DialogTitle>
          <DialogDescription className="text-mandat-muted">
            Заповніть інформацію про матеріал.{' '}
            {scheduled ? "Новина з'явиться на сайті у вказаний час." : 'Після збереження новина буде опублікована.'}
          </DialogDescription>
        </DialogHeader>

        <div className="border-b border-mandat-line px-6 md:px-8">
          <div role="tablist" aria-label="Мови матеріалу" className="flex gap-1">
            {LANGS.map((lang) => {
              const original = lang === values.language
              const selected = original ? shownTranslation === null : shownTranslation === lang
              return (
                <button
                  key={lang}
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  disabled={!original && !savedArticle}
                  onClick={() => setTranslationTab(original ? null : lang)}
                  className={cn(
                    '-mb-px border-b-2 px-4 py-3 text-[13px] font-semibold tracking-[0.1em] transition-colors disabled:cursor-not-allowed disabled:opacity-40',
                    selected
                      ? 'border-mandat-red-bright text-mandat-text'
                      : 'border-transparent text-mandat-muted hover:text-mandat-text',
                  )}
                >
                  {LANG_LABELS[lang]}
                </button>
              )
            })}
          </div>
          {!savedArticle && (
            <p className="pb-3 text-xs text-mandat-muted">Переклад з'явиться після збереження</p>
          )}
        </div>

        {shownTranslation && savedArticle ? (
          <div className="min-h-0 flex-1 overflow-y-auto px-6 py-6 md:px-8">
            <NewsTranslationPanel
              key={shownTranslation}
              article={savedArticle}
              lang={shownTranslation}
              onArticleChange={changeArticle}
            />
          </div>
        ) : (
          <form onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col">
            <div className="grid gap-5 overflow-y-auto px-6 py-6 md:grid-cols-2 md:px-8">
              <div className="space-y-2 md:col-span-2">
                <Label htmlFor="news-title" className="text-xs tracking-wide text-mandat-muted">
                  ЗАГОЛОВОК
                </Label>
                <Input
                  id="news-title"
                  value={values.title}
                  onChange={(event) => update('title', event.target.value)}
                  placeholder="Введіть заголовок новини"
                  aria-invalid={Boolean(errors.title)}
                  className={inputClassName}
                />
                {errors.title && <p className="text-xs text-mandat-red-bright">{errors.title}</p>}
              </div>

              <div className="space-y-2">
                <Label htmlFor="news-category" className="text-xs tracking-wide text-mandat-muted">КАТЕГОРІЯ</Label>
                <Select value={values.category} onValueChange={(value) => update('category', value as Category)}>
                  <SelectTrigger id="news-category" aria-invalid={Boolean(errors.category)} className={`${inputClassName} w-full`}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent className="rounded-none border-mandat-line bg-mandat-surface text-mandat-text">
                    {CATEGORIES.map((category) => (
                      <SelectItem key={category} value={category}>
                        {category}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                {errors.category && <p className="text-xs text-mandat-red-bright">{errors.category}</p>}
              </div>

              <div className="space-y-2 md:col-span-2">
                <Label htmlFor="news-description" className="text-xs tracking-wide text-mandat-muted">
                  КОРОТКИЙ ОПИС
                </Label>
                <Textarea
                  id="news-description"
                  value={values.description}
                  onChange={(event) => update('description', event.target.value)}
                  placeholder="Короткий анонс для картки новини"
                  className={`${inputClassName} min-h-20 resize-none`}
                />
              </div>

              <div className="space-y-2 md:col-span-2">
                <Label htmlFor="news-text" className="text-xs tracking-wide text-mandat-muted">
                  ТЕКСТ НОВИНИ
                </Label>
                <Textarea
                  id="news-text"
                  value={values.text}
                  onChange={(event) => update('text', event.target.value)}
                  placeholder="Основний текст матеріалу..."
                  aria-invalid={Boolean(errors.text)}
                  className={`${inputClassName} min-h-72 resize-y`}
                />
                {errors.text && <p className="text-xs text-mandat-red-bright">{errors.text}</p>}
              </div>

              <div className="space-y-2 md:col-span-2">
                <Label htmlFor="news-image" className="text-xs tracking-wide text-mandat-muted">
                  ПОСИЛАННЯ НА ОБКЛАДИНКУ
                </Label>
                <div className="relative">
                  <Image className="absolute left-3 top-3.5 size-4 text-mandat-muted" />
                  <Input
                    id="news-image"
                    value={values.image_url}
                    onChange={(event) => update('image_url', event.target.value)}
                    placeholder="https://..."
                    aria-invalid={Boolean(errors.image_url)}
                    className={`${inputClassName} pl-10`}
                  />
                </div>
                {errors.image_url && <p className="text-xs text-mandat-red-bright">{errors.image_url}</p>}
              </div>

              <div className="space-y-2 md:col-span-2">
                <div className="text-xs tracking-wide text-mandat-muted">ВІДЕО</div>
                <NewsVideoField
                  videoKey={values.video_key ?? ''}
                  videoUrl={values.video_url ?? ''}
                  currentVideo={article?.video ?? null}
                  upload={videoUpload.state}
                  error={errors.video_url}
                  onSelectFile={(file) => void videoUpload.start(file)}
                  onCancelUpload={videoUpload.cancel}
                  onLinkChange={(url) => setVideo('', url)}
                  onRemove={removeVideo}
                />
              </div>

              <div className="space-y-2 md:col-span-2">
                <div className="text-xs tracking-wide text-mandat-muted">ФОТО</div>
                <NewsImagesField
                  items={imageUploads.items}
                  error={imageUploads.notice ?? errors.images}
                  onAddFiles={imageUploads.addFiles}
                  onAddLink={imageUploads.addLink}
                  onMove={imageUploads.move}
                  onRemove={imageUploads.remove}
                />
              </div>

              <div className="space-y-2">
                <Label htmlFor="news-source" className="text-xs tracking-wide text-mandat-muted">
                  ДЖЕРЕЛО
                </Label>
                <Input
                  id="news-source"
                  value={values.source ?? ''}
                  onChange={(event) => update('source', event.target.value)}
                  placeholder="Назва видання чи автора"
                  aria-invalid={Boolean(errors.source)}
                  className={inputClassName}
                />
                {errors.source && <p className="text-xs text-mandat-red-bright">{errors.source}</p>}
              </div>

              <div className="space-y-2">
                <Label htmlFor="news-source-url" className="text-xs tracking-wide text-mandat-muted">
                  ПОСИЛАННЯ НА ДЖЕРЕЛО
                </Label>
                <Input
                  id="news-source-url"
                  value={values.source_url ?? ''}
                  onChange={(event) => update('source_url', event.target.value)}
                  placeholder="https://..."
                  aria-invalid={Boolean(errors.source_url)}
                  className={inputClassName}
                />
                {errors.source_url && <p className="text-xs text-mandat-red-bright">{errors.source_url}</p>}
              </div>

              <fieldset className="space-y-2">
                <legend className="mb-2 text-xs tracking-wide text-mandat-muted">Мова оригіналу</legend>
                <div className="flex h-11 items-center gap-6 border border-mandat-line bg-mandat-bg px-4">
                  {LANGS.map((lang) => (
                    <div key={lang} className="flex items-center gap-2">
                      <Checkbox
                        id={`news-language-${lang}`}
                        checked={values.language === lang}
                        onCheckedChange={(checked) => {
                          if (checked === true) update('language', lang)
                        }}
                        className="rounded-none border-mandat-line data-[state=checked]:border-mandat-red-bright data-[state=checked]:bg-mandat-red-bright"
                      />
                      <label htmlFor={`news-language-${lang}`} className="cursor-pointer text-sm font-medium">
                        {LANG_LABELS[lang]}
                      </label>
                    </div>
                  ))}
                </div>
                {errors.language && <p className="text-xs text-mandat-red-bright">{errors.language}</p>}
              </fieldset>

              <div className="flex h-11 items-center justify-between self-end border border-mandat-line bg-mandat-bg px-4">
                <Label htmlFor="news-main-event" className="flex cursor-pointer items-center gap-2 text-sm">
                  <CalendarDays className="size-4 text-mandat-red-bright" />
                  Головна новина категорії
                </Label>
                <Switch
                  id="news-main-event"
                  checked={values.main_event}
                  onCheckedChange={(checked) => update('main_event', checked)}
                  className="data-[state=checked]:bg-mandat-red-bright data-[state=unchecked]:bg-mandat-line"
                />
              </div>

              <div className="flex h-11 items-center justify-between self-end border border-mandat-line bg-mandat-bg px-4">
                <Label htmlFor="news-hero" className="flex cursor-pointer items-center gap-2 text-sm">
                  <Crown className="size-4 text-mandat-red-bright" />
                  Головна подія
                </Label>
                <Switch
                  id="news-hero"
                  checked={values.hero ?? false}
                  onCheckedChange={(checked) => update('hero', checked)}
                  className="data-[state=checked]:bg-mandat-red-bright data-[state=unchecked]:bg-mandat-line"
                />
              </div>

              {article?.status !== 'published' && (
                <div className="md:col-span-2">
                  <NewsScheduleField
                    value={publishAt}
                    error={errors.publish_at}
                    onChange={(value) => update('publish_at', value)}
                  />
                </div>
              )}
            </div>

            {error && (
              <div role="alert" className="border-t border-mandat-red/40 bg-mandat-red/10 px-6 py-3 text-sm text-mandat-red-bright md:px-8">
                {error}
              </div>
            )}

            <DialogFooter className="border-t border-mandat-line px-6 py-4 md:px-8">
              <Button
                type="button"
                variant="ghost"
                disabled={busy}
                onClick={onClose}
                className="rounded-none text-mandat-muted hover:bg-mandat-surface-2 hover:text-mandat-text"
              >
                Скасувати
              </Button>
              <Button
                type="submit"
                disabled={busy || uploading}
                className="rounded-none bg-mandat-red px-6 text-white hover:bg-mandat-red-bright"
              >
                {busy && <LoaderCircle className="size-4 animate-spin" />}
                {busy ? 'Збереження...' : scheduled ? 'Запланувати' : article ? 'Зберегти зміни' : 'Створити новину'}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}
