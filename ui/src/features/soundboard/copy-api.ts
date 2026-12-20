import { api } from '@/stores/_config'
import type { SoundboardBoard } from './soundboard-config'

export interface CopyTarget { id: string; name: string; owner: boolean }
export interface CopyPreview { total: number; bytes: number }
export interface CopyJob {
  id: string
  targetWorldId: string
  worldName: string
  status: 'pending' | 'running' | 'ready' | 'failed' | 'completed'
  total: number
  completed: number
  failure?: string
  payload?: unknown
}
interface CopyInput {
  sourceWorldId: string
  targetWorldId: string
  requestId: string
  payload: { kind: string; version: number; board: SoundboardBoard }
}
const root = '/api/v1/audio/soundboard'
export const copyApi = {
  targets: async (sourceWorldId: string) =>
    (await api.get<CopyTarget[]>(`${root}/copy-targets`, { params: { sourceWorldId } })).data,
  preview: async (body: CopyInput) => (await api.post<CopyPreview>(`${root}/copy-preview`, body)).data,
  submit: async (body: CopyInput) => (await api.post<{ id: string }>(`${root}/copy-jobs`, body)).data,
  inbox: async () => (await api.get<CopyJob[]>(`${root}/copy-jobs`)).data,
  ack: (id: string) => api.post(`${root}/copy-jobs/${encodeURIComponent(id)}/ack`),
}
