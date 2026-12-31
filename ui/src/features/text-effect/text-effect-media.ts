import { urlBase } from '@/stores/_config'
import { uploadImageAttachment } from '@/views/chat/composables/useAttachmentUploader'
import { normalizeAttachmentId, resolveAttachmentUrl } from '@/composables/useAttachmentResolver'
import { uploadWorldPresentationMedia } from '@/features/presentation/world-presentation-media'
import type { StageImageRef } from '@/views/theater/shared/stage-types'
import { theaterResourceContentPath } from '@/views/theater/stage/stage-media'
import { isTextEffectImageUrl, normalizeTextEffectConfig, replaceTextEffectImages, textEffectImageSources, textEffectResourceId, type TextEffectConfig } from './text-effect-config'

// Where text effect images come from. World effects reference world resources, which stay
// behind their own access check; personal ones use ordinary attachments of the uploader.

/** Still markup shows the uploaded file itself; the transcoded variant may be a video. */
const contentPath = (worldId: string, resourceId: string) => (
  theaterResourceContentPath({ urlBase: String(urlBase), worldId, channelId: '', scopeType: 'world' }, resourceId)
)

export const createTextImageResolver = (worldId: string, viewerMedia?: Map<string, string>) => (url: string, resourceId = '') => {
  const id = resourceId || textEffectResourceId(url)
  // Viewers only ever receive the media granted for the running playback.
  if (id && viewerMedia) return viewerMedia.get(url) ?? ''
  if (id && worldId) return `${String(urlBase).replace(/\/$/, '')}${contentPath(worldId, id)}`
  return isTextEffectImageUrl(url) ? resolveAttachmentUrl(url) : ''
}

export const uploadTextEffectImage = async (worldId: string, file: File): Promise<StageImageRef> => {
  if (!worldId) {
    const { attachmentId } = await uploadImageAttachment(file)
    return { resourceId: '', url: `/api/v1/attachment/${normalizeAttachmentId(attachmentId)}` }
  }
  const { resourceId } = await uploadWorldPresentationMedia(worldId, file)
  return { resourceId, url: contentPath(worldId, resourceId) }
}

/** Copies every private image into the world library, so nothing outside it is referenced. */
export const moveTextEffectImagesToWorld = async (
  worldId: string, config: TextEffectConfig, uploaded: Set<string>, signal: AbortSignal,
): Promise<TextEffectConfig> => {
  const resolve = createTextImageResolver('')
  const moved = new Map<string, StageImageRef>()
  const { image } = config.backdrop
  for (const source of new Set([...textEffectImageSources(config.doc), ...(image ? [image.url] : [])])) {
    const url = resolve(source)
    if (!url) throw new Error('图片地址无效，无法另存为世界特效')
    const response = await fetch(url, { credentials: 'include', signal })
    if (!response.ok) throw new Error('图片读取失败，无法另存为世界特效')
    const blob = await response.blob()
    if (!blob.type.startsWith('image/')) throw new Error('图片读取失败，无法另存为世界特效')
    const ref = await uploadTextEffectImage(worldId, new File([blob], `text-effect.${blob.type.slice(6).replace(/[^a-z0-9].*$/, '')}`, { type: blob.type }))
    uploaded.add(ref.resourceId)
    moved.set(source, ref)
  }
  return normalizeTextEffectConfig({
    ...config,
    doc: replaceTextEffectImages(config.doc, new Map([...moved].map(([source, { url }]) => [source, url]))),
    backdrop: { ...config.backdrop, image: image && moved.get(image.url) || null },
  })
}
