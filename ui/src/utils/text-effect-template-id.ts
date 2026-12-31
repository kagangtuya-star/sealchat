/** References in rich text and presentation configs are plain IDs, never code. */
export const normalizeTextEffectTemplateId = (value: unknown): string | null => (
  typeof value === 'string' && /^[A-Za-z0-9_-]{1,64}$/.test(value) ? value : null
)
