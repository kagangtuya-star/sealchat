import type { TheaterImageObjectPreset } from './theater-image-folder-preset'

export const THEATER_IMAGE_ASSET_DRAG_TYPE = 'application/x-sealchat-theater-image-asset'
export const THEATER_IMAGE_ASSET_IDS_DRAG_TYPE = 'application/x-sealchat-theater-image-asset-ids'
export const THEATER_IMAGE_ASSET_SCOPE_DRAG_TYPE = 'application/x-sealchat-theater-image-asset-scope'

export interface TheaterImageAssetResource {
  id: string
  kind?: string
  status: string
  mimeType: string
  playbackVariant?: string
  playbackMimeType?: string
  animated?: boolean
  loopCount?: number | null
  width?: number
  height?: number
}

export interface TheaterImageAsset {
  id: string
  name: string
  resourceId: string
  preset?: TheaterImageObjectPreset
  createdAt: string
  updatedAt: string
  resource: TheaterImageAssetResource
  url: string
}
