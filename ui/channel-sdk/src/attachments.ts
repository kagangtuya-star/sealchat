export function attachmentCapability(method: string) {
  switch (method) {
    case 'attachments.uploadImage':
    case 'attachments.uploadFile': return 'attachments.upload'
    case 'attachments.list':
    case 'attachments.get': return 'attachments.read'
    case 'attachments.replace':
    case 'attachments.delete': return method
    default: return ''
  }
}

export const attachmentHasFile = (method: string) =>
  attachmentCapability(method) === 'attachments.upload' || method === 'attachments.replace'

export function validateAttachmentParams(method: string, p: Record<string, unknown>) {
  const allowed = method === 'attachments.list' ? ['limit', 'cursor']
    : attachmentCapability(method) === 'attachments.upload' ? ['file', 'filename']
    : method === 'attachments.replace' ? ['file', 'filename', 'attachmentId', 'ifRevision']
    : method === 'attachments.delete' ? ['attachmentId', 'ifRevision'] : ['attachmentId']
  const validId = (id: unknown) => typeof id === 'string' && /^[a-zA-Z0-9_-]{1,100}$/.test(id)
  const positive = (n: unknown): n is number => typeof n === 'number' && Number.isSafeInteger(n) && n > 0
  if (!attachmentCapability(method) || Object.keys(p).some(k => !allowed.includes(k))
    || (allowed.includes('attachmentId') && !validId(p.attachmentId))
    || (p.cursor !== undefined && p.cursor !== '' && !validId(p.cursor))
    || (p.limit !== undefined && (!positive(p.limit) || p.limit > 100))
    || (p.ifRevision !== undefined && !positive(p.ifRevision))
    || (attachmentHasFile(method) && (!(p.file instanceof Blob) || !p.file.size))
    || (p.filename !== undefined && (typeof p.filename !== 'string' || !p.filename.trim() || p.filename.length > 255 || /[\\/\x00-\x1f]/.test(p.filename)))) {
    throw new Error('INVALID_PARAMS')
  }
}
