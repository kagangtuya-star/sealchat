import { api } from '@/stores/_config'
import type { ScreenBoardOperationRequest, ScreenBoardResponse, ScreenBoardWriteResult, ScreenDraft } from './types'

const boardPath = (worldId: string) => `api/v1/worlds/${encodeURIComponent(worldId)}/screen-board`

export const listDrafts = async (world: string) =>
  (await api.get<ScreenDraft[]>(`${boardPath(world)}/library`)).data

export const getDraft = async (world: string, id: string) =>
  (await api.get<ScreenDraft>(`${boardPath(world)}/library/${encodeURIComponent(id)}`)).data

export const writeDraft = async (world: string, draft: ScreenDraft, remove = false) =>
  (await api.post<ScreenDraft>(`${boardPath(world)}/library`, draft, { params: remove ? { remove: 1 } : {} })).data

export const fetchImage = async (world: string, board: string, id: string, signal: AbortSignal) =>
  (await api.get<Blob>(`${boardPath(world)}/images/${encodeURIComponent(id)}`, {
    params: { board }, responseType: 'blob', signal,
  })).data

/** `summary` omits the document: presentation, frame and permissions only. */
export async function fetchScreenBoard(worldId: string, summary = false): Promise<ScreenBoardResponse> {
  const response = await api.get<ScreenBoardResponse>(boardPath(worldId), summary ? { params: { summary: 1 } } : undefined)
  return response.data
}

export async function postScreenBoardOperation(worldId: string, body: ScreenBoardOperationRequest): Promise<ScreenBoardWriteResult> {
  const response = await api.post<ScreenBoardWriteResult>(`${boardPath(worldId)}/ops`, body)
  return response.data
}

export interface ScreenBoardRequestError {
  status: number
  code: string
  message: string
}

/** Normalises axios / network failures; status 0 means no HTTP response. */
export function describeScreenBoardError(error: unknown): ScreenBoardRequestError {
  const anyError = error as { response?: { status?: number; data?: { code?: string; message?: string; error?: string } }; message?: string }
  const status = Number(anyError?.response?.status || 0)
  const data = anyError?.response?.data || {}
  return {
    status,
    code: String(data.code || ''),
    message: String(data.message || data.error || anyError?.message || '请求失败'),
  }
}
