import type { StageSceneOverlayParams } from '../../shared/stage-types'

export const numberParam = (
  params: StageSceneOverlayParams,
  key: string,
  fallback: number,
  minimum: number,
  maximum: number,
) => {
  const value = params[key]
  return typeof value === 'number' && Number.isFinite(value)
    ? Math.min(maximum, Math.max(minimum, value))
    : fallback
}

export const colorParam = (params: StageSceneOverlayParams, key: string, fallback: string) => {
  const value = params[key]
  return typeof value === 'string' && /^#[0-9a-f]{6}$/i.test(value) ? value : fallback
}
