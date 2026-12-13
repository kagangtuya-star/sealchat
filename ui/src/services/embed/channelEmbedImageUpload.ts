import { compressImage } from '@/composables/useImageCompressor'
import { api, urlBase } from '@/stores/_config'
import { useUserStore } from '@/stores/user'
import { useUtilsStore } from '@/stores/utils'

import type { ChannelExtensionScope } from '@/bridge/channelExtensionContext'
import type { EmbedAttachment } from '@channel-sdk/types'

const MAX_FILENAME_LENGTH = 255
const UPLOAD_TIMEOUT_MS = 60_000

const isBlob = (value: unknown): value is Blob => (
  typeof Blob !== 'undefined' && value instanceof Blob
)

const assertDecodableImage = async (file: Blob) => {
  try {
    const bitmap = await createImageBitmap(file)
    bitmap.close()
  } catch {
    throw new Error('INVALID_PARAMS: invalid image data')
  }
}

const defaultFilename = (mimeType: string) => {
  const extension = mimeType.split('/')[1]?.split(/[;+]/, 1)[0]?.trim().toLowerCase()
  return extension ? `image.${extension === 'jpeg' ? 'jpg' : extension}` : 'image'
}

const normalizeFile = (file: File | Blob, filename?: string): File => {
  if (!isBlob(file)) throw new Error('INVALID_PARAMS: file must be a Blob or File')
  const requestedName = typeof filename === 'string' ? filename.trim() : ''
  if (requestedName.length > MAX_FILENAME_LENGTH) throw new Error('INVALID_PARAMS: filename is too long')
  const isFile = typeof File !== 'undefined' && file instanceof File
  const originalName = isFile && file.name ? file.name : defaultFilename(file.type)
  const name = requestedName || originalName || 'image'
  if (isFile && file.name === name) return file
  return new File([file], name, {
    type: file.type,
    lastModified: isFile ? file.lastModified : Date.now(),
  })
}

const withURL = (row: EmbedAttachment) => {
  const base = new URL(`${String(urlBase || '').replace(/\/+$/, '')}/`, window.location.href)
  const url = new URL(`api/v1/attachment/${encodeURIComponent(row.attachmentId)}`, base)
  if (row.revision > 1) url.searchParams.set('v', String(row.revision))
  return { ...row, url: url.toString() }
}

export const channelAttachmentRequest = async (
  method: string, params: Record<string, any>, channelId: string, scope: ChannelExtensionScope, check: () => void,
) => {
  const user = useUserStore()
  if (!user.token || !user.info?.id) throw new Error('SESSION_EXPIRED: Login required')
  const { file, filename, ...metadata } = params
  const formData = new FormData()
  formData.append('request', JSON.stringify({ ...metadata, channelId, scope }))
  if (file) {
    const sizeLimit = Number(useUtilsStore().fileSizeLimit)
    let upload = normalizeFile(file, filename)
    if (method === 'attachments.uploadImage') {
      if (!upload.type.startsWith('image/')) throw new Error('INVALID_PARAMS')
      if (upload.type !== 'image/gif') upload = await compressImage(upload)
    }
    if (upload.size > 16 * 1024 * 1024 || (sizeLimit > 0 && upload.size > sizeLimit)) throw new Error('PAYLOAD_TOO_LARGE')
    if (upload.type.startsWith('image/')) await assertDecodableImage(upload)
    formData.append('file', upload, upload.name)
  }
  check()
  try {
    const { data } = await api.post(`api/v1/channel-extension/attachments/${method.slice('attachments.'.length)}`, formData, {
      headers: { Authorization: user.token }, timeout: UPLOAD_TIMEOUT_MS,
    })
    if (method === 'attachments.list') return { ...data, items: data.items.map(withURL) }
    return method === 'attachments.delete' ? data : withURL(data)
  } catch (error: any) {
    const response = error?.response
    if (response?.status === 401) throw new Error('SESSION_EXPIRED')
    if (response?.status === 413) throw new Error('PAYLOAD_TOO_LARGE')
    throw new Error(response?.data?.code || 'INTERNAL_ERROR')
  }
}
