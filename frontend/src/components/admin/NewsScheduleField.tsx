import { useState } from 'react'
import { Clock } from 'lucide-react'

import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { fromLocalInput, toLocalInput, tomorrowMorning } from '@/lib/schedule'

const HOURS = Array.from({ length: 24 }, (_, hour) => `${hour.toString().padStart(2, '0')}:00`)

const controlClassName =
  'h-11 rounded-none border-mandat-line bg-mandat-bg text-mandat-text focus-visible:ring-mandat-red-bright/30'

interface NewsScheduleFieldProps {
  /** Planned ISO time; null publishes on save, '' means no date is picked yet. */
  value: string | null
  error?: string
  onChange: (value: string | null) => void
}

/** Switch that postpones the publication, with the planned date and hour. */
export default function NewsScheduleField({ value, error, onChange }: NewsScheduleFieldProps) {
  // '' carries no hour, so the last one is kept while the date is being retyped.
  const [lastTime, setLastTime] = useState('07:00')
  const [date, time = lastTime] = toLocalInput(value ?? '').split('T')
  // A saved time that is not a whole hour stays selectable.
  const times = HOURS.includes(time) ? HOURS : [time, ...HOURS]

  const change = (nextDate: string, nextTime: string) => {
    setLastTime(nextTime)
    onChange(fromLocalInput(`${nextDate}T${nextTime}`))
  }

  return (
    <div className="space-y-2">
      <div className="grid gap-5 md:grid-cols-2">
        <div className="flex h-11 items-center justify-between border border-mandat-line bg-mandat-bg px-4">
          <Label htmlFor="news-scheduled" className="flex cursor-pointer items-center gap-2 text-sm">
            <Clock className="size-4 text-mandat-red-bright" />
            Відкласти публікацію
          </Label>
          <Switch
            id="news-scheduled"
            checked={value !== null}
            onCheckedChange={(checked) => onChange(checked ? tomorrowMorning() : null)}
            className="data-[state=checked]:bg-mandat-red-bright data-[state=unchecked]:bg-mandat-line"
          />
        </div>
        {value !== null && (
          <div className="flex gap-2">
            <Input
              id="news-publish-date"
              type="date"
              aria-label="Дата публікації"
              max="9999-12-31"
              value={date}
              onChange={(event) => change(event.target.value, time)}
              aria-invalid={Boolean(error)}
              className={`${controlClassName} min-w-0 flex-1 [color-scheme:dark] [[data-theme=light]_&]:[color-scheme:light]`}
            />
            <Select value={time} onValueChange={(next) => change(date, next)}>
              <SelectTrigger
                id="news-publish-time"
                aria-label="Час публікації"
                aria-invalid={Boolean(error)}
                className={`${controlClassName} w-28 data-[size=default]:h-11`}
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent className="rounded-none border-mandat-line bg-mandat-surface text-mandat-text">
                {times.map((item) => (
                  <SelectItem key={item} value={item}>
                    {item}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        )}
      </div>
      {value !== null && (
        <p className="text-xs text-mandat-muted">
          Новина з'явиться на сайті автоматично. Час — за годинником вашого пристрою.
        </p>
      )}
      {error && <p className="text-xs text-mandat-red-bright">{error}</p>}
    </div>
  )
}
