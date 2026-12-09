// Times of scheduled publication: ISO in the form values, local time in the datetime input.

// tomorrowMorning is tomorrow 07:00 local time, the default planned time.
export function tomorrowMorning(now = new Date()): string {
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, 7).toISOString()
}

// toLocalInput formats an ISO time for <input type="datetime-local">; '' when it is invalid.
export function toLocalInput(iso: string): string {
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return ''

  const pad = (part: number) => part.toString().padStart(2, '0')
  const day = `${date.getFullYear().toString().padStart(4, '0')}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`
  return `${day}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}

// fromLocalInput reads the datetime input value as local time; '' when it is empty or invalid.
export function fromLocalInput(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '' : date.toISOString()
}
