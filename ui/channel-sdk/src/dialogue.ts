// Validate before replacing a session's subscription. An empty list means stop.
export function dialogueIdentities(params: Record<string, unknown>, many: boolean): string[] {
  const key = many ? 'identityIds' : 'identityId'
  const ids = many ? params.identityIds : [params.identityId]
  if (Object.keys(params).some(k => k !== key) || !Array.isArray(ids) || ids.length > 256) throw new Error('INVALID_PARAMS')
  const result = new Set<string>()
  for (const id of ids) {
    if (typeof id !== 'string' || id.length > 100 || !id.trim()) throw new Error('INVALID_PARAMS')
    result.add(id.trim())
  }
  return [...result]
}
