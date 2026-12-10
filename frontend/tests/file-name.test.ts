import { test } from 'node:test'
import assert from 'node:assert/strict'

import { MAX_FILE_NAME_LENGTH, fileNameFromUrl, normalizeFileName, validateFileName } from '../src/lib/file-name'

// The rules mirror normalizeFileName in backend/internal/service/news.go.
test('normalizeFileName keeps the name as typed, trims it and drops a typed image extension', () => {
  assert.equal(normalizeFileName('  Кіт на даху  '), 'Кіт на даху')
  assert.equal(normalizeFileName('kit.JPEG'), 'kit')
  assert.equal(normalizeFileName('kit .webp'), 'kit')
  assert.equal(normalizeFileName('v1.2 фінал'), 'v1.2 фінал')
  assert.equal(normalizeFileName('   '), '')
})

test('validateFileName accepts plain names and an empty one', () => {
  assert.equal(validateFileName(''), null)
  assert.equal(validateFileName('Кіт на даху'), null)
  assert.equal(validateFileName('kit.jpg'), null)
  assert.equal(validateFileName('я'.repeat(MAX_FILE_NAME_LENGTH)), null)
})

test('validateFileName rejects what the server rejects', () => {
  for (const name of ['a/b', 'a\\b', 'a?b', 'a#b', '50%', 'a"b', 'a<b>', 'a|b', 'a*b', 'a\tb', 'a..b', '.hidden', '.jpg']) {
    assert.ok(validateFileName(name), `«${name}» must be rejected`)
  }
  assert.match(validateFileName('я'.repeat(MAX_FILE_NAME_LENGTH + 1)) ?? '', /100/)
})

test('fileNameFromUrl reads the stored name of a cover or photo', () => {
  assert.equal(fileNameFromUrl('https://cdn.example.com/covers/slug-abcdef12.webp'), 'slug-abcdef12')
  assert.equal(
    fileNameFromUrl('https://cdn.example.com/images/%D0%9A%D1%96%D1%82%20%D0%BD%D0%B0%20%D0%B4%D0%B0%D1%85%D1%83.webp'),
    'Кіт на даху',
  )
  assert.equal(fileNameFromUrl('https://elsewhere.example/photos/cat.jpg'), '', 'only stored covers and photos have a name')
  assert.equal(fileNameFromUrl('pending/images/0123456789abcdef0123456789abcdef.jpg'), '')
  assert.equal(fileNameFromUrl(''), '')
  assert.equal(fileNameFromUrl('https://cdn.example.com/images/%E0%A4%A.webp'), '', 'a broken escape has no name')
})
