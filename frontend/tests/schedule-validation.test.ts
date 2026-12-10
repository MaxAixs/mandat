import { test } from 'node:test'
import assert from 'node:assert/strict'

import type { NewsFormValues } from '../src/types'

// The schedule rules are not implemented in validateNewsPayload yet. The
// module path stays a variable so the suite compiles and RED is a behavioral
// failure instead of a type error.
interface ValidationModule {
  validateNewsPayload: (values: NewsFormValues) => Partial<Record<string, string>>
}

type Errors = Partial<Record<string, string>>

async function loadNewsValidation(): Promise<ValidationModule> {
  const modulePath: string = '../src/lib/news-validation'
  const mod = (await import(modulePath)) as Partial<ValidationModule>

  assert.equal(
    typeof mod.validateNewsPayload,
    'function',
    'validateNewsPayload must be exported from src/lib/news-validation',
  )
  return mod as ValidationModule
}

// NewsFormValues does not declare publish_at yet; the optional field keeps the
// fixtures compiling before and after the scheduled-publication change.
type Payload = NewsFormValues & { publish_at?: string | null }

const base: Payload = {
  category: 'Міжнародні новини',
  title: 'Тестова новина',
  description: 'Короткий опис',
  text: 'Повний текст новини',
  language: 'ua',
  status: 'draft',
  main_event: false,
  cover_url: '',
}

const future = '2099-06-15T09:00:00.000Z'
const past = '2001-01-01T00:00:00.000Z'
const scheduleError = 'Оберіть дату й час у майбутньому.'

test('validateNewsPayload accepts a draft with no publish_at', async () => {
  const { validateNewsPayload } = await loadNewsValidation()

  for (const values of [{ ...base }, { ...base, publish_at: null }]) {
    const errors: Errors = validateNewsPayload(values)

    assert.equal(
      errors.publish_at,
      undefined,
      `expected no publish_at error without a schedule, got: ${JSON.stringify(errors)}`,
    )
  }
})

test('validateNewsPayload accepts a future publish_at', async () => {
  const { validateNewsPayload } = await loadNewsValidation()
  const values: Payload = { ...base, publish_at: future }
  const errors: Errors = validateNewsPayload(values)

  assert.equal(errors.publish_at, undefined, `expected no error for a future time, got: ${JSON.stringify(errors)}`)
})

const invalidScheduleCases = [
  { name: 'an empty time', publish_at: '' },
  { name: 'garbage', publish_at: 'not-a-date' },
  { name: 'a past time', publish_at: past },
]

for (const { name, publish_at } of invalidScheduleCases) {
  test(`validateNewsPayload rejects ${name} as publish_at`, async () => {
    const { validateNewsPayload } = await loadNewsValidation()
    const values: Payload = { ...base, publish_at }
    const errors: Errors = validateNewsPayload(values)

    assert.equal(errors.publish_at, scheduleError)
  })
}

test('validateNewsPayload requires text for a scheduled draft', async () => {
  const { validateNewsPayload } = await loadNewsValidation()
  const values: Payload = { ...base, publish_at: future, text: '   ' }
  const errors: Errors = validateNewsPayload(values)

  assert.ok(errors.text, `expected a text error for a scheduled draft, got: ${JSON.stringify(errors)}`)
})

test('validateNewsPayload allows empty text for a plain draft', async () => {
  const { validateNewsPayload } = await loadNewsValidation()
  const errors: Errors = validateNewsPayload({ ...base, text: '' })

  assert.equal(errors.text, undefined, `expected no text error for a plain draft, got: ${JSON.stringify(errors)}`)
  assert.deepEqual(errors, {}, 'expected no errors for an otherwise valid plain draft')
})
