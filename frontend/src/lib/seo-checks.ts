/** ok passes; warning is advice; error blocks publishing; pending waits for the server. */
export type SeoCheckState = 'ok' | 'warning' | 'error' | 'pending'

export interface SeoCheck {
  id: 'title-unique' | 'meta-unique'
  label: string
  state: SeoCheckState
}

export interface SeoCheckInput {
  title: string
  metaDescription: string
  /** Server answers; null while the check runs or when it failed. */
  titleTaken: boolean | null
  metaDescriptionTaken: boolean | null
  /** The uniqueness request failed: shown as a warning, the server still checks on save. */
  failed?: boolean
}

// seoChecks lists the editor's SEO checks: the title and the SEO description must not repeat
// another article. A taken one blocks publishing (see hasBlockingSeoProblem). Lengths are shown
// by the field counters; validateNewsPayload enforces the SEO description's.
export function seoChecks(input: SeoCheckInput): SeoCheck[] {
  const title = input.title.trim()
  const meta = input.metaDescription.trim()

  return [
    {
      id: 'title-unique',
      label: input.titleTaken ? 'Такий заголовок уже є в іншій новині' : 'Заголовок унікальний',
      state: uniqueness(title, input.titleTaken, input.failed),
    },
    {
      id: 'meta-unique',
      label: input.metaDescriptionTaken ? 'Такий SEO-опис уже є в іншій новині' : 'SEO-опис унікальний',
      state: uniqueness(meta, input.metaDescriptionTaken, input.failed),
    },
  ]
}

// hasBlockingSeoProblem reports a failed check that must be fixed before publishing.
export function hasBlockingSeoProblem(checks: SeoCheck[]): boolean {
  return checks.some((check) => check.state === 'error')
}

function uniqueness(value: string, taken: boolean | null, failed: boolean | undefined): SeoCheckState {
  if (!value) return 'ok'
  if (taken) return 'error'
  if (taken === false) return 'ok'

  return failed ? 'warning' : 'pending'
}
