import { LANG_LABELS, LANGS } from '@/i18n/langs'
import { cn } from '@/lib/utils'
import type { AdminNews, NewsTranslation } from '@/types'

/** TranslationBadges shows one small badge per translation of an article: «РОС», «ENG». */
export default function TranslationBadges({ translations }: { translations: AdminNews['translations'] }) {
  const items = LANGS.flatMap((lang) => {
    const translation = translations?.[lang]
    return translation ? [{ lang, translation }] : []
  })
  if (items.length === 0) return null

  return (
    <div className="mt-1.5 flex flex-wrap gap-1.5">
      {items.map(({ lang, translation }) => {
        const status = statusLabel(translation)
        return (
          <span
            key={lang}
            role="img"
            aria-label={`${LANG_LABELS[lang]}: ${status}`}
            title={translation.status === 'failed' && translation.error ? `${status}: ${translation.error}` : status}
            className={cn(
              'border px-1.5 py-px text-[10px] font-semibold tracking-[0.1em]',
              translation.status === 'done' && 'border-mandat-line text-mandat-muted',
              translation.status === 'pending' && 'border-dashed border-mandat-line text-mandat-muted/70',
              translation.status === 'failed' && 'border-mandat-red-bright/60 text-mandat-red-bright',
            )}
          >
            {LANG_LABELS[lang]}
            {translation.manual && translation.status === 'done' ? ' ✎' : ''}
          </span>
        )
      })}
    </div>
  )
}

function statusLabel(translation: NewsTranslation): string {
  if (translation.status === 'pending') return 'Перекладається…'
  if (translation.status === 'failed') return 'Помилка'

  return translation.manual ? 'Відредаговано вручну' : 'Готово'
}
