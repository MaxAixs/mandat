import { CircleAlert, CircleCheck, CircleX, LoaderCircle } from 'lucide-react'

import type { SeoCheck, SeoCheckState } from '@/lib/seo-checks'
import { cn } from '@/lib/utils'

const STATE_LABELS: Record<SeoCheckState, string> = {
  ok: 'виконано',
  warning: 'попередження',
  error: 'помилка',
  pending: 'перевіряється',
}

/** The «SEO-перевірка» block of the editor: one line per check with its state. */
export default function SeoChecklist({ checks, blocking }: { checks: SeoCheck[]; blocking: boolean }) {
  return (
    <section aria-label="SEO-перевірка" className="space-y-2 border border-mandat-line bg-mandat-bg p-4">
      <div className="text-xs font-medium tracking-wide text-mandat-muted">SEO-ПЕРЕВІРКА</div>
      <ul className="space-y-1.5">
        {checks.map((check) => (
          <li key={check.id} data-state={check.state} className={cn('flex items-center gap-2 text-sm', stateClassName(check.state))}>
            {stateIcon(check.state)}
            <span>{check.label}</span>
            <span className="sr-only">({STATE_LABELS[check.state]})</span>
          </li>
        ))}
      </ul>
      {blocking && (
        <p role="alert" className="text-xs text-mandat-red-bright">
          Публікацію заблоковано, доки помилки не виправлено.
        </p>
      )}
    </section>
  )
}

function stateClassName(state: SeoCheckState): string {
  switch (state) {
    case 'ok':
      return 'text-mandat-muted'
    case 'warning':
      return 'text-mandat-text'
    case 'error':
      return 'text-mandat-red-bright'
    case 'pending':
      return 'text-mandat-muted'
  }
}

function stateIcon(state: SeoCheckState) {
  const className = 'size-4 shrink-0'
  switch (state) {
    case 'ok':
      return <CircleCheck aria-hidden="true" className={className} />
    case 'warning':
      return <CircleAlert aria-hidden="true" className={className} />
    case 'error':
      return <CircleX aria-hidden="true" className={className} />
    case 'pending':
      return <LoaderCircle aria-hidden="true" className={cn(className, 'animate-spin')} />
  }
}
