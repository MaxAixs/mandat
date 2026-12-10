import { useState } from 'react'
import { CornerDownLeft, X } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { addTags, MAX_TAGS } from '@/lib/tags'

interface NewsTagsFieldProps {
  id?: string
  value: string[]
  error?: string
  onChange: (tags: string[]) => void
}

const inputClassName =
  'h-11 rounded-none border-mandat-line bg-mandat-bg text-mandat-text placeholder:text-mandat-muted focus-visible:ring-mandat-red-bright/30'

/** Tag chips with an input: Enter, a comma, the «Додати» button or leaving the field adds the typed tags. */
export default function NewsTagsField({ id = 'news-tags', value: tags, error, onChange }: NewsTagsFieldProps) {
  const [draft, setDraft] = useState('')
  const [problem, setProblem] = useState<string | null>(null)

  const commit = (raw: string) => {
    if (!raw.trim()) return
    const result = addTags(tags, raw)
    setProblem(result.error)
    setDraft('')
    if (result.tags.length !== tags.length) onChange(result.tags)
  }

  const shownError = problem ?? error

  return (
    <div className="space-y-2">
      {tags.length > 0 && (
        <ul className="flex flex-wrap gap-2">
          {tags.map((tag) => (
            <li
              key={tag}
              className="inline-flex items-center gap-1 rounded-full border border-mandat-line py-1 pl-3 pr-1 text-xs uppercase tracking-wide"
            >
              {tag}
              <button
                type="button"
                aria-label={`Видалити тег ${tag}`}
                onClick={() => {
                  setProblem(null)
                  onChange(tags.filter((item) => item !== tag))
                }}
                className="rounded-full p-1 text-mandat-muted transition-colors hover:text-mandat-text"
              >
                <X className="size-3" />
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="flex gap-2">
        <Input
          id={id}
          value={draft}
          onChange={(event) => {
            const value = event.target.value
            if (value.includes(',')) commit(value)
            else setDraft(value)
          }}
          onKeyDown={(event) => {
            if (event.key === 'Enter' || event.key === ',') {
              event.preventDefault()
              commit(draft)
            }
          }}
          onBlur={() => commit(draft)}
          disabled={tags.length >= MAX_TAGS}
          placeholder={tags.length >= MAX_TAGS ? `Досягнуто ліміт ${MAX_TAGS} тегів` : 'Введіть тег і натисніть Enter'}
          aria-invalid={Boolean(shownError)}
          className={`${inputClassName} flex-1`}
        />
        <Button
          type="button"
          variant="ghost"
          disabled={tags.length >= MAX_TAGS}
          // Keep the focus in the input, so its blur does not add the tag before the click does.
          onMouseDown={(event) => event.preventDefault()}
          onClick={() => commit(draft)}
          className="h-11 rounded-none border border-mandat-line text-mandat-text hover:bg-mandat-surface-2"
        >
          <CornerDownLeft className="size-4" aria-hidden="true" />
          Додати
        </Button>
      </div>
      <div className="flex justify-between gap-4 text-xs text-mandat-muted">
        <span>Кожен тег веде на пошук за цим словом.</span>
        <span>
          {tags.length} / {MAX_TAGS}
        </span>
      </div>
      {shownError && <p className="text-xs text-mandat-red-bright">{shownError}</p>}
    </div>
  )
}
