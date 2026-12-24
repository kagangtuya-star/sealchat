import { newId, type Editor } from '@quickdrawjs/core'
import { uploadImageAttachment } from '@/views/chat/composables/useAttachmentUploader'
import { fetchImage } from './api'
import { readViewerAsset, type Viewer } from '@/features/presentation/world-presentation-api'

export function screenImages(world: string, board: string, render: () => void, warn: (msg: string) => void, viewer?: Viewer,
  loadImage?: (id: string, signal: AbortSignal) => Promise<Blob>) {
  const images = new Map<string, ImageBitmap | null>()
  let abort = new AbortController()
  function resolve(src: string) {
    if (images.has(src)) return images.get(src) ?? undefined
    if (!/^id:[a-zA-Z0-9_-]+$/.test(src) || abort.signal.aborted) return
    images.set(src, null)
    const { signal } = abort
    const request = loadImage ? loadImage(src.slice(3), signal)
      : viewer ? readViewerAsset(viewer, 'board', src.slice(3), signal) : fetchImage(world, board, src.slice(3), signal)
    void request.then(blob => createImageBitmap(blob)).then(image => {
      if (signal.aborted) return image.close()
      images.set(src, image)
      render()
    }).catch(() => {
      if (!signal.aborted) warn('图片加载失败，请重试')
    })
  }
  async function insert(editor: Editor, file: File, valid: () => boolean, at?: { x: number; y: number }) {
    if (!/^image\/(png|jpeg|gif|webp)$/.test(file.type)) throw new Error('支持 PNG、JPEG、GIF 和 WebP 图片')
    const image = await createImageBitmap(file)
    try {
      if (!valid()) return
      const { width: w, height: h } = image
      const { attachmentId: src } = await uploadImageAttachment(file, { channelId: null, rootId: world, rootIdType: 'screen_board' })
      if (!valid() || abort.signal.aborted) return
      const vp = editor.viewportPageBounds()
      const scale = Math.min(1, vp.w * .65 / w, vp.h * .65 / h)
      const assetId = newId('asset')
      const id = newId()
      editor.store.transact(() => {
        editor.store.put({ id: assetId, typeName: 'asset', src, w, h })
        editor.store.put({ id, typeName: 'shape', type: 'image', rot: 0, z: editor.store.maxZ() + 1,
          x: (at?.x ?? vp.x + vp.w / 2) - w * scale / 2, y: (at?.y ?? vp.y + vp.h / 2) - h * scale / 2,
          props: { assetId, w: w * scale, h: h * scale } })
      })
      editor.setTool('select')
      editor.setSelection([id])
    } finally { image.close() }
  }
  function clear() {
    abort.abort()
    abort = new AbortController()
    for (const bitmap of images.values()) bitmap?.close()
    images.clear()
  }
  return { resolve, insert, clear, dispose() { clear(); abort.abort() } }
}
