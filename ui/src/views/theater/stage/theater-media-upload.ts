import { compressImage } from '@/composables/useImageCompressor'
import { isAnimatedPNG } from '@/utils/animatedImage'
import { normalizedTheaterMediaType, supportedTheaterMedia } from './stage-media'

export const prepareTheaterMediaUpload = async (file: File) => {
  const mimeType = normalizedTheaterMediaType(file)
  if (!supportedTheaterMedia.has(mimeType)) throw new Error('仅支持 PNG、APNG、JPEG、WebP、GIF、WebM')
  if ((mimeType === 'image/png' || mimeType === 'image/apng') && await isAnimatedPNG(file)) return file
  if (mimeType !== 'image/jpeg' && mimeType !== 'image/png') return file
  return compressImage(file, { mimeType: 'image/webp' })
}
