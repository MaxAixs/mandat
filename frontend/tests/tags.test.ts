import { before, test } from 'node:test'
import assert from 'node:assert/strict'

// src/lib/tags.ts does not exist in the RED state. The path stays a plain
// string so this suite compiles and fails behaviorally (missing module)
// instead of failing with TS2307.
const TAGS_SPECIFIER = '../src/lib/tags'

interface AddTagsResult {
  tags: string[]
  error?: string | null
}

type AddTags = (tags: string[], raw: string) => AddTagsResult

let addTags: AddTags | undefined
let maxTags: unknown
let maxTagLength: unknown

before(async () => {
  let loaded: Record<string, unknown>
  try {
    loaded = (await import(TAGS_SPECIFIER)) as Record<string, unknown>
  } catch (error) {
    assert.fail(
      `expected ${TAGS_SPECIFIER} to exist and export addTags, but importing it failed: ${String(error)}`,
    )
    return
  }

  const candidate = loaded.addTags ?? loaded.default
  assert.equal(
    typeof candidate,
    'function',
    'src/lib/tags must export addTags(tags, raw) (named or default)',
  )
  addTags = candidate as AddTags
  maxTags = loaded.MAX_TAGS
  maxTagLength = loaded.MAX_TAG_LENGTH
})

function requireAddTags(): AddTags {
  assert.ok(addTags, 'addTags must be loaded from src/lib/tags')
  return addTags
}

function hasError(result: AddTagsResult): boolean {
  return Boolean(result.error)
}

test('tag limits match the specified contract', () => {
  assert.equal(maxTags, 10, 'MAX_TAGS must be exported from src/lib/tags and equal 10')
  assert.equal(maxTagLength, 40, 'MAX_TAG_LENGTH must be exported from src/lib/tags and equal 40')
})

test('addTags splits on commas, trims and appends the new tags', () => {
  const result = requireAddTags()(['Космос'], '  Технології ,  NASA,, ')

  assert.deepEqual(result.tags, ['Космос', 'Технології', 'NASA'])
  assert.equal(hasError(result), false, `unexpected error: ${String(result.error)}`)
})

test('addTags drops duplicates case-insensitively and keeps the first spelling', () => {
  const result = requireAddTags()(['Технології', 'NASA'], 'технології, nasa, Космос')

  assert.deepEqual(result.tags, ['Технології', 'NASA', 'Космос'])
  assert.equal(hasError(result), false, `unexpected error: ${String(result.error)}`)
})

test('addTags leaves the list untouched for empty and whitespace-only input', () => {
  const result = requireAddTags()(['Космос'], '   ,  , ')

  assert.deepEqual(result.tags, ['Космос'])
  assert.equal(hasError(result), false, `unexpected error: ${String(result.error)}`)
})

test('addTags rejects a tag containing #', () => {
  const result = requireAddTags()(['Космос'], 'Космос#2026')

  assert.deepEqual(result.tags, ['Космос'], 'a rejected tag must not change the list')
  assert.equal(hasError(result), true, 'a tag with # must report an error')
})

test('addTags rejects a tag longer than 40 characters', () => {
  const tooLong = 'а'.repeat(41)
  const result = requireAddTags()(['Космос'], tooLong)

  assert.deepEqual(result.tags, ['Космос'])
  assert.equal(hasError(result), true, 'an overlong tag must report an error')
})

test('addTags accepts exactly ten tags but rejects an eleventh', () => {
  const nine = Array.from({ length: 9 }, (_, index) => `Тег ${index + 1}`)
  const add = requireAddTags()

  const atLimit = add(nine, 'Десятий')
  assert.deepEqual(atLimit.tags, [...nine, 'Десятий'])
  assert.equal(hasError(atLimit), false, `unexpected error: ${String(atLimit.error)}`)

  const overLimit = add(nine, 'Десятий, Одинадцятий')
  assert.deepEqual(overLimit.tags, nine, 'a batch that breaks the limit must not add tags')
  assert.equal(hasError(overLimit), true, 'more than ten tags must report an error')
})
