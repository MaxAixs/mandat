import { test } from 'node:test'
import assert from 'node:assert/strict'

// src/lib/schedule.ts does not exist yet. The module path stays a variable on
// purpose: a literal import would fail compilation (TS2307), while this keeps
// the suite compiling so RED is a runtime failure instead of a type error.
interface ScheduleModule {
  tomorrowMorning: (now?: Date) => string
  toLocalInput: (iso: string) => string
  fromLocalInput: (value: string) => string
}

async function loadSchedule(): Promise<ScheduleModule> {
  const modulePath: string = '../src/lib/schedule'
  const mod = (await import(modulePath)) as Partial<ScheduleModule>

  assert.equal(
    typeof mod.tomorrowMorning,
    'function',
    'tomorrowMorning must be exported from src/lib/schedule',
  )
  assert.equal(
    typeof mod.toLocalInput,
    'function',
    'toLocalInput must be exported from src/lib/schedule',
  )
  assert.equal(
    typeof mod.fromLocalInput,
    'function',
    'fromLocalInput must be exported from src/lib/schedule',
  )
  return mod as ScheduleModule
}

// All expectations are built from local Date components, so the suite gives
// the same result in every machine time zone (and on both sides of DST).
function localParts(date: Date): Record<string, number> {
  return {
    year: date.getFullYear(),
    month: date.getMonth(),
    day: date.getDate(),
    hours: date.getHours(),
    minutes: date.getMinutes(),
    seconds: date.getSeconds(),
    milliseconds: date.getMilliseconds(),
  }
}

function localInput(date: Date): string {
  const pad = (value: number) => String(value).padStart(2, '0')

  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}

const morningCases = [
  { name: 'an ordinary afternoon', now: new Date(2026, 5, 14, 16, 42, 13, 500) },
  { name: 'a month end', now: new Date(2026, 0, 31, 23, 30, 0, 0) },
  { name: 'a year end', now: new Date(2026, 11, 31, 22, 15, 0, 0) },
  { name: 'a leap day', now: new Date(2028, 1, 28, 8, 5, 0, 0) },
]

test('tomorrowMorning returns 07:00 local time of the next day', async () => {
  const { tomorrowMorning } = await loadSchedule()

  for (const { name, now } of morningCases) {
    const result = tomorrowMorning(now)
    const parsed = new Date(result)
    const expected = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, 7, 0, 0, 0)

    assert.equal(typeof result, 'string', `${name}: expected an ISO string`)
    assert.ok(!Number.isNaN(parsed.getTime()), `${name}: invalid ISO string «${result}»`)
    assert.deepEqual(
      localParts(parsed),
      localParts(expected),
      `${name}: expected tomorrow 07:00:00.000 in local time`,
    )
  }
})

const localTimes = [
  { name: 'a morning minute', date: new Date(2026, 5, 15, 9, 7, 0, 0) },
  { name: 'a late evening minute', date: new Date(2026, 11, 31, 23, 58, 0, 0) },
  { name: 'just after midnight', date: new Date(2027, 0, 1, 0, 5, 0, 0) },
]

test('toLocalInput formats an ISO time as YYYY-MM-DDTHH:mm in local time', async () => {
  const { toLocalInput } = await loadSchedule()

  for (const { name, date } of localTimes) {
    assert.equal(
      toLocalInput(date.toISOString()),
      localInput(date),
      `${name}: expected the local minute-precision input value`,
    )
  }
})

test('fromLocalInput parses a local input value back into an ISO time', async () => {
  const { fromLocalInput } = await loadSchedule()

  for (const { name, date } of localTimes) {
    const iso = fromLocalInput(localInput(date))
    const parsed = new Date(iso)

    assert.ok(!Number.isNaN(parsed.getTime()), `${name}: invalid ISO string «${iso}»`)
    assert.equal(parsed.getTime(), date.getTime(), `${name}: expected the same instant`)
  }
})

test('toLocalInput and fromLocalInput round-trip a minute-precision local time', async () => {
  const { toLocalInput, fromLocalInput } = await loadSchedule()

  for (const { name, date } of localTimes) {
    const value = localInput(date)

    assert.equal(toLocalInput(fromLocalInput(value)), value, `${name}: round trip changed the value`)
  }
})

test('toLocalInput and fromLocalInput return an empty string for empty and garbage values', async () => {
  const { toLocalInput, fromLocalInput } = await loadSchedule()

  for (const value of ['', 'garbage', '2026-99-99T99:99']) {
    assert.equal(toLocalInput(value), '', `expected '' from toLocalInput(«${value}»)`)
    assert.equal(fromLocalInput(value), '', `expected '' from fromLocalInput(«${value}»)`)
  }
})
