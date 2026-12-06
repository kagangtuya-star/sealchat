import { api } from '@/stores/_config'
import {
  ReplayStaleError,
  type ReplayArchiveOverview,
  type ReplayDataSource,
  type ReplayLocateResponse,
  type ReplayPageResponse,
  type ReplayTakeSummary,
} from './replay-engine'

const worldReplayBase = (worldId: string) => `api/v1/worlds/${encodeURIComponent(worldId)}/theater-replay`

function wrapReplayError(err: unknown): never {
  const status = (err as { response?: { status?: number; data?: { code?: string; error?: string } } })?.response?.status
  const code = (err as { response?: { data?: { code?: string; error?: string } } })?.response?.data?.code
    || (err as { response?: { data?: { error?: string } } })?.response?.data?.error
  if (status === 409 || code === 'theater_replay_stale') {
    throw new ReplayStaleError()
  }
  throw err
}

export async function getTheaterReplayOverview(worldId: string): Promise<ReplayArchiveOverview> {
  const { data } = await api.get<ReplayArchiveOverview>(worldReplayBase(worldId))
  return data
}

export async function setTheaterReplayRecording(
  worldId: string,
  channelId: string,
  action: 'start' | 'stop',
): Promise<{ ok: boolean; recording: boolean; take: ReplayTakeSummary | null }> {
  const { data } = await api.post<{ ok: boolean; recording: boolean; take: ReplayTakeSummary | null }>(
    `${worldReplayBase(worldId)}/channels/${encodeURIComponent(channelId)}/record`,
    { action },
  )
  return data
}

export async function updateTheaterReplayShare(
  worldId: string,
  payload: { enabled?: boolean; resetSlug?: boolean },
): Promise<{ shareEnabled: boolean; shareSlug: string }> {
  const { data } = await api.patch<{ shareEnabled: boolean; shareSlug: string }>(
    `${worldReplayBase(worldId)}/share`,
    payload,
  )
  return data
}

export async function deleteTheaterReplayArchive(worldId: string): Promise<void> {
  await api.delete(worldReplayBase(worldId))
}

export async function fetchTheaterReplayPage(
  worldId: string,
  takeId: string,
  cursor?: string,
  limit = 100,
): Promise<ReplayPageResponse> {
  try {
    const params: Record<string, string | number> = { limit }
    if (cursor) params.cursor = cursor
    const { data } = await api.get<ReplayPageResponse>(
      `${worldReplayBase(worldId)}/takes/${encodeURIComponent(takeId)}/beats`,
      { params },
    )
    return data
  } catch (err) {
    wrapReplayError(err)
  }
}

export async function locateTheaterReplayMessage(
  worldId: string,
  takeId: string,
  messageId: string,
): Promise<ReplayLocateResponse> {
  try {
    const { data } = await api.get<ReplayLocateResponse>(
      `${worldReplayBase(worldId)}/takes/${encodeURIComponent(takeId)}/locate`,
      { params: { messageId } },
    )
    return data
  } catch (err) {
    wrapReplayError(err)
  }
}

export function createPrivateReplayDataSource(worldId: string): ReplayDataSource {
  return {
    fetchPage: (takeId, cursor, limit) => fetchTheaterReplayPage(worldId, takeId, cursor, limit),
    locateMessage: (takeId, messageId) => locateTheaterReplayMessage(worldId, takeId, messageId),
  }
}
