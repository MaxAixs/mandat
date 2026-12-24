import { useCallback, useState, type FormEvent } from 'react'
import { CalendarDays, Crown, Image, Images, LoaderCircle } from 'lucide-react'

import ImageArchiveDialog from '@/components/admin/ImageArchiveDialog'
import NewsImagesField from '@/components/admin/NewsImagesField'
import NewsScheduleField from '@/components/admin/NewsScheduleField'
import NewsTagsField from '@/components/admin/NewsTagsField'
import SeoChecklist from '@/components/admin/SeoChecklist'
import NewsTranslationPanel from '@/components/admin/NewsTranslationPanel'
import NewsVideoField from '@/components/admin/NewsVideoField'
import RichTextEditor from '@/components/admin/RichTextEditor'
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
import useSeoUniqueness from '@/hooks/use-seo-uniqueness'
import useVideoUpload from '@/hooks/use-video-upload'
import { LANG_LABELS, LANGS, type Lang } from '@/i18n/langs'
import {
  MAX_AUTHOR_LENGTH,
  MAX_CAPTION_LENGTH,
  MAX_META_DESCRIPTION_LENGTH,
  MAX_PUBLISHED_META_DESCRIPTION_LENGTH,
  MAX_TAB_TITLE_INPUT_LENGTH,
  validateNewsPayload,
  type NewsValidationErrors,
} from '@/lib/news-validation'
import { htmlToText, renumberPhotos } from '@/lib/rich-text'
import { hasBlockingSeoProblem, seoChecks } from '@/lib/seo-checks'
import { fileNameFromUrl, normalizeFileName, validateFileName } from '@/lib/file-name'
import { defaultSlug, slugHasKeyword, validateSlug } from '@/lib/slug'
import { cn } from '@/lib/utils'
import type { AdminNews, ArchiveImage, Category, NewsFormValues, NewsStatus } from '@/types'

const emptyNews: NewsFormValues = {
  slug: '',
  category: 'Міжнародні новини',
  title: '',
  tab_title: '',
  description: '',
  text: '',
  meta_description: '',
  tags: [],
  language: 'ua',
  status: 'draft',
  main_event: false,
  hero: false,
  cover_url: '',
  cover_caption: '',
  cover_author: '',
  source: '',
  source_url: '',
  author: '',
  video_key: '',
  video_url: '',
  video_caption: '',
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
          slug: article.slug,
          category: article.category,
          title: article.title,
          tab_title: article.tab_title ?? '',
          description: article.description,
          text: article.text,
          meta_description: article.meta_description ?? '',
          tags: article.tags ?? [],
          language: article.language,
          status: article.status,
          main_event: article.main_event,
          hero: article.hero ?? false,
          cover_url: article.cover_url,
          cover_caption: article.cover_caption ?? '',
          cover_author: article.cover_author ?? '',
          source: article.source ?? '',
          source_url: article.source_url ?? '',
          author: article.author ?? '',
          video_key: '',
          video_url: article.video?.url ?? '',
          video_caption: article.video_caption ?? '',
          publish_at: article.status === 'draft' ? (article.publish_at ?? null) : null,
        }
      : emptyNews,
  )

  // The cover's stored file name: shown for editing, sent only when it is new.
  const storedCoverName = fileNameFromUrl(article?.cover_url ?? '')
  const [coverFileName, setCoverFileName] = useState(storedCoverName)
  const coverName = normalizeFileName(coverFileName)
  const coverNameError = validateFileName(coverFileName)
  const coverRenamed =
    coverName !== '' && !(values.cover_url === (article?.cover_url ?? '') && coverName === storedCoverName)

  const publishAt = values.publish_at ?? null
  const scheduled = values.status === 'draft' && publishAt !== null
  const canSchedule = article?.status !== 'published' && values.status === 'draft'
  const metaLength = values.meta_description?.trim().length ?? 0
  const currentSlug = article?.slug ?? ''
  const typedSlug = values.slug?.trim() ?? ''
  const derivedSlug = defaultSlug(values.title)
  // An unchanged link is kept as is, so old links with digits stay valid.
  const slugChanged = typedSlug !== '' && typedSlug !== currentSlug
  // The link the article gets on save: the typed one, else the title's for a new article.
  const shownSlug = typedSlug || (article ? currentSlug : derivedSlug)
  const checkedSlug = slugChanged || (!article && !typedSlug) ? shownSlug : ''
  const uniqueness = useSeoUniqueness(
    values.title,
    values.meta_description ?? '',
    currentSlug,
    checkedSlug && validateSlug(checkedSlug) === null ? checkedSlug : '',
  )
  const slugTaken = uniqueness.slugTaken === true
  const keywordMissing = !slugHasKeyword(shownSlug, `${values.title} ${values.description} ${htmlToText(values.text)}`)
  const checks = seoChecks({
    title: values.title,
    metaDescription: values.meta_description ?? '',
    titleTaken: uniqueness.titleTaken,
    metaDescriptionTaken: uniqueness.metaDescriptionTaken,
    failed: uniqueness.failed,
  })
  // Drafts may keep duplicate SEO texts; publishing or scheduling is what blocks.
  const publishing = values.status === 'published' || scheduled
  const seoBlocked = publishing && hasBlockingSeoProblem(checks)
  const [errors, setErrors] = useState<NewsValidationErrors>({})
  // Where a photo picked from the image archive goes; null keeps the archive closed.
  const [archiveTarget, setArchiveTarget] = useState<'cover' | 'images' | null>(null)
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

  const changeStatus = (status: NewsStatus) => {
    setValues((current) => ({
      ...current,
      status,
      publish_at: status === 'published' ? null : (current.publish_at ?? null),
    }))
    setErrors((current) => {
      const next = { ...current }
      delete next.publish_at
      return next
    })
  }

  // changeCover sets another cover; the old cover's file name is not carried over to it.
  const changeCover = (url: string) => {
    update('cover_url', url)
    if (storedCoverName && normalizeFileName(coverFileName) === storedCoverName) setCoverFileName('')
  }

  // pickFromArchive puts a stored photo where the editor asked for it. A cover keeps the
  // caption and author already typed and fills only the empty ones.
  const pickFromArchive = (image: ArchiveImage) => {
    if (archiveTarget === 'cover') {
      changeCover(image.url)
      setValues((current) => ({
        ...current,
        cover_caption: current.cover_caption?.trim() ? current.cover_caption : image.caption,
        cover_author: current.cover_author?.trim() ? current.cover_author : image.author,
      }))
    } else {
      imageUploads.addLink(image.url, { caption: image.caption, author: image.author })
    }
    setArchiveTarget(null)
  }

  // The photo markers in the text follow the photos when the list changes.
  const movePhoto = (id: string, direction: 'up' | 'down') => {
    const from = imageUploads.items.findIndex((item) => item.id === id) + 1
    const to = direction === 'up' ? from - 1 : from + 1
    imageUploads.move(id, direction)
    if (to < 1 || to > imageUploads.items.length) return
    update('text', renumberPhotos(values.text, (photo) => (photo === from ? to : photo === to ? from : photo)))
  }

  const removePhoto = (id: string) => {
    const removed = imageUploads.items.findIndex((item) => item.id === id) + 1
    imageUploads.remove(id)
    update('text', renumberPhotos(values.text, (photo) => (photo === removed ? null : photo > removed ? photo - 1 : photo)))
  }

  const removeVideo = () => {
    videoUpload.cancel()
    setVideo('', '')
    update('video_caption', '')
  }

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (uploading || seoBlocked || slugTaken) return
    // A photo whose upload failed is not saved, so its marker goes and the later ones move up.
    const savedPhotos = imageUploads.items.filter((item) => item.status === 'ready')
    const payload: NewsFormValues = {
      ...values,
      text: renumberPhotos(values.text, (photo) => savedPhotos.indexOf(imageUploads.items[photo - 1]) + 1 || null),
      slug: typedSlug,
      status: values.status,
      publish_at: scheduled ? publishAt : null,
      video_caption: values.video_key || values.video_url ? (values.video_caption ?? '') : '',
    }
    const nextErrors = validateNewsPayload(payload)
    if (slugChanged) {
      const slugError = validateSlug(typedSlug)
      if (slugError) nextErrors.slug = slugError
    } else if (!article && !typedSlug && !derivedSlug) {
      nextErrors.slug = 'Із заголовка не вийшло посилання: вкажіть його'
    }
    if (coverNameError) nextErrors.cover_file_name = coverNameError
    const photoNameError = imageUploads.items.map((item) => validateFileName(item.fileName)).find(Boolean)
    if (photoNameError) nextErrors.images = photoNameError
    if (Object.keys(nextErrors).length > 0) {
      setErrors(nextErrors)
      return
    }

    onSave({ ...payload, ...(coverRenamed && { cover_file_name: coverName }), images: imageUploads.values })
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent
        showCloseButton={false}
        // Escape in the editor's link form closes only that form.
        onEscapeKeyDown={(event) => {
          if (event.target instanceof Element && event.target.closest('[data-editor-panel]')) event.preventDefault()
        }}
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
            {scheduled
              ? "Новина з'явиться на сайті у вказаний час."
              : values.status === 'draft'
                ? 'Новина збережеться як чернетка й не буде опублікована.'
                : 'Після збереження новина буде опублікована.'}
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

              <div className="space-y-2 md:col-span-2">
                <Label htmlFor="news-tab-title" className="text-xs tracking-wide text-mandat-muted">
                  ЗАГОЛОВОК ВКЛАДКИ
                </Label>
                <Input
                  id="news-tab-title"
                  value={values.tab_title ?? ''}
                  onChange={(event) => update('tab_title', event.target.value)}
                  placeholder="Порожньо — заголовок новини з назвою сайту"
                  maxLength={MAX_TAB_TITLE_INPUT_LENGTH}
                  aria-invalid={Boolean(errors.tab_title)}
                  className={inputClassName}
                />
                {errors.tab_title && <p className="text-xs text-mandat-red-bright">{errors.tab_title}</p>}
              </div>

              <div className="space-y-2 md:col-span-2">
                <Label htmlFor="news-slug" className="text-xs tracking-wide text-mandat-muted">
                  ПОСИЛАННЯ (SLUG)
                </Label>
                <div className="flex">
                  <span className="flex items-center border border-r-0 border-mandat-line px-3 text-sm text-mandat-muted">
                    /news/
                  </span>
                  <Input
                    id="news-slug"
                    value={values.slug ?? ''}
                    onChange={(event) => update('slug', event.target.value)}
                    placeholder={(article ? currentSlug : derivedSlug) || 'novyi-biudzhet-ukrainy'}
                    spellCheck={false}
                    autoCapitalize="none"
                    autoComplete="off"
                    aria-invalid={Boolean(errors.slug) || slugTaken}
                    className={inputClassName}
                  />
                </div>
                <p className="text-xs text-mandat-muted">
                  Латинські слова через дефіс, без цифр і символів. Порожнє поле —{' '}
                  {article ? 'поточне посилання' : 'посилання із заголовка'}.
                  {article && slugChanged && ' Старе посилання вестиме на нове.'}
                </p>
                {errors.slug && <p className="text-xs text-mandat-red-bright">{errors.slug}</p>}
                {!errors.slug && slugTaken && (
                  <p className="text-xs text-mandat-red-bright">Таке посилання вже є в іншій новині</p>
                )}
                {keywordMissing && (
                  <p className="text-xs text-mandat-text">
                    У посиланні немає ключового слова з перших 100 слів новини (заголовок, опис, текст).
                  </p>
                )}
              </div>

              <div className="space-y-2 md:col-span-2">
                <div className="flex items-center justify-between gap-4">
                  <Label htmlFor="news-meta-description" className="text-xs tracking-wide text-mandat-muted">
                    SEO-ОПИС
                  </Label>
                  <span
                    className={cn(
                      'text-xs text-mandat-muted',
                      metaLength > MAX_PUBLISHED_META_DESCRIPTION_LENGTH && 'text-mandat-red-bright',
                    )}
                  >
                    {metaLength} / {MAX_PUBLISHED_META_DESCRIPTION_LENGTH}
                  </span>
                </div>
                <Textarea
                  id="news-meta-description"
                  value={values.meta_description ?? ''}
                  onChange={(event) => update('meta_description', event.target.value)}
                  maxLength={MAX_META_DESCRIPTION_LENGTH}
                  placeholder="Опис для пошукових систем (meta description)"
                  aria-invalid={Boolean(errors.meta_description)}
                  className={`${inputClassName} min-h-16 resize-none`}
                />
                <p className="text-xs text-mandat-muted">
                  Обов'язковий для публікації: до {MAX_PUBLISHED_META_DESCRIPTION_LENGTH} символів, без повторів з іншими
                  новинами.
                </p>
                {errors.meta_description && (
                  <p className="text-xs text-mandat-red-bright">{errors.meta_description}</p>
                )}
              </div>

              <div className="md:col-span-2">
                <SeoChecklist checks={checks} blocking={seoBlocked} />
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

              <div className="space-y-2">
                <Label htmlFor="news-status" className="text-xs tracking-wide text-mandat-muted">
                  СТАТУС
                </Label>
                <Select value={values.status} onValueChange={(value) => changeStatus(value as NewsStatus)}>
                  <SelectTrigger id="news-status" className={`${inputClassName} w-full`}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent className="rounded-none border-mandat-line bg-mandat-surface text-mandat-text">
                    <SelectItem value="draft">Чернетка</SelectItem>
                    <SelectItem value="published">Опубліковано</SelectItem>
                  </SelectContent>
                </Select>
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
                <div id="news-text-label" className="text-xs font-medium tracking-wide text-mandat-muted">
                  ТЕКСТ НОВИНИ
                </div>
                <RichTextEditor
                  id="news-text"
                  labelledBy="news-text-label"
                  value={values.text}
                  onChange={(text) => update('text', text)}
                  placeholder="Основний текст матеріалу..."
                  invalid={Boolean(errors.text)}
                  photos={imageUploads.items}
                />
                {errors.text && <p className="text-xs text-mandat-red-bright">{errors.text}</p>}
              </div>

              <div className="space-y-2 md:col-span-2">
                <Label htmlFor="news-image" className="text-xs tracking-wide text-mandat-muted">
                  ПОСИЛАННЯ НА ОБКЛАДИНКУ
                </Label>
                <div className="flex flex-col gap-2 sm:flex-row">
                  <div className="relative flex-1">
                    <Image className="absolute left-3 top-3.5 size-4 text-mandat-muted" />
                    <Input
                      id="news-image"
                      value={values.cover_url}
                      onChange={(event) => changeCover(event.target.value)}
                      placeholder="https://..."
                      aria-invalid={Boolean(errors.cover_url)}
                      className={`${inputClassName} pl-10`}
                    />
                  </div>
                  <Button
                    type="button"
                    variant="ghost"
                    aria-label="Вибрати обкладинку з архіву"
                    onClick={() => setArchiveTarget('cover')}
                    className="h-11 rounded-none border border-mandat-line text-mandat-text hover:bg-mandat-surface-2"
                  >
                    <Images className="size-4" />
                    З архіву
                  </Button>
                </div>
                {errors.cover_url && <p className="text-xs text-mandat-red-bright">{errors.cover_url}</p>}
              </div>

              <div className="space-y-2">
                <Label htmlFor="news-image-caption" className="text-xs tracking-wide text-mandat-muted">
                  ПІДПИС ДО ОБКЛАДИНКИ
                </Label>
                <Input
                  id="news-image-caption"
                  value={values.cover_caption ?? ''}
                  onChange={(event) => update('cover_caption', event.target.value)}
                  maxLength={MAX_CAPTION_LENGTH}
                  placeholder="Необов'язково"
                  aria-invalid={Boolean(errors.cover_caption)}
                  className={inputClassName}
                />
                {errors.cover_caption && <p className="text-xs text-mandat-red-bright">{errors.cover_caption}</p>}
              </div>

              <div className="space-y-2">
                <Label htmlFor="news-image-author" className="text-xs tracking-wide text-mandat-muted">
                  АВТОР ФОТО
                </Label>
                <Input
                  id="news-image-author"
                  value={values.cover_author ?? ''}
                  onChange={(event) => update('cover_author', event.target.value)}
                  maxLength={MAX_AUTHOR_LENGTH}
                  placeholder="Необов'язково"
                  aria-invalid={Boolean(errors.cover_author)}
                  className={inputClassName}
                />
                {errors.cover_author && <p className="text-xs text-mandat-red-bright">{errors.cover_author}</p>}
              </div>

              <div className="space-y-2 md:col-span-2">
                <Label htmlFor="news-cover-file-name" className="text-xs tracking-wide text-mandat-muted">
                  НАЗВА ФАЙЛУ ОБКЛАДИНКИ
                </Label>
                <Input
                  id="news-cover-file-name"
                  value={coverFileName}
                  onChange={(event) => {
                    setCoverFileName(event.target.value)
                    setErrors((current) => {
                      const next = { ...current }
                      delete next.cover_file_name
                      return next
                    })
                  }}
                  placeholder="Автоматично"
                  aria-invalid={Boolean(errors.cover_file_name ?? coverNameError)}
                  className={inputClassName}
                />
                {errors.cover_file_name || coverNameError ? (
                  <p className="text-xs text-mandat-red-bright">{errors.cover_file_name ?? coverNameError}</p>
                ) : (
                  <p className="break-all text-xs text-mandat-muted">
                    {coverRenamed
                      ? `Збережеться як covers/${coverName}.webp; якщо назва зайнята, додамо -2.`
                      : 'Можна писати кирилицею й з пробілами. Порожньо: назва за посиланням новини.'}
                  </p>
                )}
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
                  videoCaption={values.video_caption ?? ''}
                  captionError={errors.video_caption}
                  onCaptionChange={(caption) => update('video_caption', caption)}
                />
              </div>

              <div className="space-y-2 md:col-span-2">
                <div className="text-xs tracking-wide text-mandat-muted">ФОТО</div>
                <NewsImagesField
                  items={imageUploads.items}
                  error={imageUploads.notice ?? errors.images}
                  onAddFiles={imageUploads.addFiles}
                  onAddLink={imageUploads.addLink}
                  onPickFromArchive={() => setArchiveTarget('images')}
                  onMove={movePhoto}
                  onRemove={removePhoto}
                  onDescribe={imageUploads.describe}
                />
              </div>

              <div className="space-y-2 md:col-span-2">
                <Label htmlFor="news-tags" className="text-xs tracking-wide text-mandat-muted">
                  ТЕГИ
                </Label>
                <NewsTagsField
                  value={values.tags ?? []}
                  error={errors.tags}
                  onChange={(tags) => update('tags', tags)}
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
                  placeholder="Назва видання"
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

              <div className="space-y-2">
                <Label htmlFor="news-author" className="text-xs tracking-wide text-mandat-muted">
                  АВТОР
                </Label>
                <Input
                  id="news-author"
                  value={values.author ?? ''}
                  onChange={(event) => update('author', event.target.value)}
                  placeholder="Ім'я автора (необов'язково)"
                  aria-invalid={Boolean(errors.author)}
                  className={inputClassName}
                />
                {errors.author && <p className="text-xs text-mandat-red-bright">{errors.author}</p>}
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

              {canSchedule && (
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
                disabled={busy || uploading || seoBlocked}
                className="rounded-none bg-mandat-red px-6 text-white hover:bg-mandat-red-bright"
              >
                {busy && <LoaderCircle className="size-4 animate-spin" />}
                {busy ? 'Збереження...' : scheduled ? 'Запланувати' : article ? 'Зберегти зміни' : 'Створити новину'}
              </Button>
            </DialogFooter>
          </form>
        )}
        <ImageArchiveDialog
          open={archiveTarget !== null}
          title={archiveTarget === 'cover' ? 'Обкладинка з архіву' : 'Фото з архіву'}
          onClose={() => setArchiveTarget(null)}
          onPick={pickFromArchive}
        />
      </DialogContent>
    </Dialog>
  )
}
