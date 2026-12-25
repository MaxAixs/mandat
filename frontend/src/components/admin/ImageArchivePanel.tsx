import ImageArchive from '@/components/admin/ImageArchive'

export const IMAGE_ARCHIVE_ADMIN_SECTION = 'Архів зображень'

/** Admin section with the stored covers, article photos and the photos added to the archive itself. */
export default function ImageArchivePanel() {
  return (
    <>
      <div className="mb-8">
        <div className="mb-2 text-[11px] font-semibold tracking-[0.22em] text-mandat-red-bright">МЕДІА / АРХІВ</div>
        <h1 className="text-3xl font-medium tracking-wide md:text-4xl">{IMAGE_ARCHIVE_ADMIN_SECTION}</h1>
        <p className="mt-2 text-sm text-mandat-muted">
          Обкладинки та фото новин зі сховища. Додайте власні зображення, скопіюйте посилання або виберіть фото в
          редакторі новини кнопкою «З архіву». Видалити можна лише фото, завантажені прямо в архів.
        </p>
      </div>
      <ImageArchive />
    </>
  )
}
