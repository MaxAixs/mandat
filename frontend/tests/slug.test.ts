import { test } from 'node:test'
import assert from 'node:assert/strict'

import { MAX_SLUG_LENGTH, defaultSlug, slugHasKeyword, slugify, validateSlug } from '../src/lib/slug'

// The cases mirror backend/internal/service/slug_test.go: the placeholder must show
// exactly the link the server derives from the title.
test('slugify transliterates Ukrainian titles like the backend', () => {
  assert.equal(slugify('Уряд схвалив новий бюджет на 2026 рік'), 'uriad-skhvalyv-novyi-biudzhet-na-rik')
  assert.equal(slugify('НБУ змінив облікову ставку'), 'nbu-zminyv-oblikovu-stavku')
  assert.equal(slugify('Привіт,  світ — hello!'), 'pryvit-svit-hello')
  assert.equal(slugify('a---b'), 'a-b')
  assert.equal(slugify('--ab--'), 'ab')
  assert.equal(slugify('🔥🔥🔥'), '')
})

test('slugify turns digits into word breaks', () => {
  assert.equal(slugify('Бюджет 2026 ухвалено'), 'biudzhet-ukhvaleno')
  assert.equal(slugify('COVID19 news'), 'covid-news')
  assert.equal(slugify('5G мережа'), 'g-merezha')
  assert.equal(slugify('2026'), '')
})

test('slugify drops apostrophes inside words', () => {
  assert.equal(slugify("Інтерв'ю з мером"), 'interviu-z-merom')
  assert.equal(slugify('Пʼять питань'), 'piat-pytan')
  assert.equal(slugify('Сім’я'), 'simia')
})

test('defaultSlug cuts a long title at a whole word', () => {
  const slug = defaultSlug('бюджет '.repeat(30))

  assert.ok(slug.length <= MAX_SLUG_LENGTH, `got ${slug.length} characters`)
  assert.equal(validateSlug(slug), null)
  for (const word of slug.split('-')) assert.equal(word, 'biudzhet')
})

test('defaultSlug cuts a single long word at the limit', () => {
  assert.equal(defaultSlug('a'.repeat(MAX_SLUG_LENGTH + 20)), 'a'.repeat(MAX_SLUG_LENGTH))
})

test('validateSlug accepts latin words joined by single dashes', () => {
  for (const slug of ['a', 'biudzhet', 'novyi-biudzhet-ukrainy', 'a'.repeat(MAX_SLUG_LENGTH)]) {
    assert.equal(validateSlug(slug), null, slug)
  }
})

test('validateSlug explains every rejected link', () => {
  const invalid = [
    'biudzhet-2026',
    'Biudzhet',
    'biudzhet?a=b',
    'a--b',
    '-a',
    'a-',
    'бюджет',
    'a_b',
    'a b',
    'a/b',
    'a'.repeat(MAX_SLUG_LENGTH + 1),
  ]
  for (const slug of invalid) {
    const message = validateSlug(slug)
    assert.equal(typeof message, 'string', slug)
    assert.ok(message, slug)
  }
})

test('slugHasKeyword finds a slug word among the first 100 words of the page', () => {
  const text = 'Уряд ухвалив бюджет на наступний рік'

  assert.equal(slugHasKeyword('biudzhet-ukhvaleno', text), true)
  assert.equal(slugHasKeyword('sportyvni-novyny', text), false)
})

test('slugHasKeyword accepts another form of the same word', () => {
  assert.equal(slugHasKeyword('biudzhet', 'Зміни до бюджету'), true)
  assert.equal(slugHasKeyword('biudzhetu', 'Новий бюджет'), true)
})

test('slugHasKeyword ignores short words and words after the first 100', () => {
  assert.equal(slugHasKeyword('na-z', 'на з'), false, 'prepositions are not keywords')

  const filler = 'слово '.repeat(100)
  assert.equal(slugHasKeyword('biudzhet', `${filler} бюджет`), false)
  assert.equal(slugHasKeyword('biudzhet', `бюджет ${filler}`), true)
})

test('slugHasKeyword has nothing to check without a slug', () => {
  assert.equal(slugHasKeyword('', 'Будь-який текст'), true)
})
