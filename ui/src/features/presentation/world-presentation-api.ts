import { api } from '@/stores/_config'
import { normalizeWorldPresentationConfig, type WorldPresentationConfig } from './world-presentation-config'
import type { Scene } from './composition'

interface WorldPresentationResponse {
  config: unknown
  revision: string
}

const settingsPath = (worldId: string) => `api/v1/worlds/${encodeURIComponent(worldId)}/presentation`

export const readScene = async (worldId: string, channelId: string, signal: AbortSignal) =>
  (await api.get<Scene>(`${settingsPath(worldId)}/live/${encodeURIComponent(channelId)}`, { signal })).data

const normalizeResponse = ({ config, revision }: WorldPresentationResponse) => ({
  config: normalizeWorldPresentationConfig(config),
  revision,
})

export const readWorldPresentation = async (worldId: string, signal: AbortSignal) => (
  normalizeResponse((await api.get<WorldPresentationResponse>(settingsPath(worldId), { signal })).data)
)

export const saveWorldPresentation = async (worldId: string, config: WorldPresentationConfig, revision: string, signal: AbortSignal) => (
  normalizeResponse((await api.put<WorldPresentationResponse>(settingsPath(worldId), { config, revision }, { signal })).data)
)
