// Tag limits mirror the backend.
export const MAX_TAGS = 10
export const MAX_TAG_LENGTH = 40

export interface AddTagsResult {
  tags: string[]
  /** Why some input was not added; null when everything fit. */
  error: string | null
}

// addTags adds the comma-separated tags in raw to tags: each is trimmed, empty ones and
// repeats that differ only in case are skipped, and the first problem is reported. A batch
// that would go past MAX_TAGS adds nothing, so the editor can shorten it and retry.
export function addTags(tags: string[], raw: string): AddTagsResult {
  const added: string[] = []
  const seen = new Set(tags.map((tag) => tag.toLowerCase()))
  let error: string | null = null

  for (const part of raw.split(',')) {
    const tag = part.trim()
    if (!tag || seen.has(tag.toLowerCase())) continue

    if (tag.includes('#')) {
      error ??= 'Тег не може містити «#».'
    } else if (tag.length > MAX_TAG_LENGTH) {
      error ??= `Тег має бути не довшим за ${MAX_TAG_LENGTH} символів.`
    } else {
      added.push(tag)
      seen.add(tag.toLowerCase())
    }
  }

  if (tags.length + added.length > MAX_TAGS) {
    return { tags: [...tags], error: `Можна додати не більше ${MAX_TAGS} тегів.` }
  }

  return { tags: [...tags, ...added], error }
}
