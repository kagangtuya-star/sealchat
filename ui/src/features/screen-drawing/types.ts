// Wire types of the shared screen board (see protocol/world_screen_board.go).

export const SCREEN_DRAWING_APP_ID = 'screen-draw'
export const SCREEN_BOARD_DOCUMENT_VERSION = 1
/** Logical frame width; height follows the presenter's aspect ratio. */
export const SCREEN_BOARD_FRAME_WIDTH = 1600
export const SCREEN_BOARD_FRAME_MIN_HEIGHT = 400
export const SCREEN_BOARD_FRAME_MAX_HEIGHT = 4000

export interface ScreenBoardFrame {
  contain?: boolean
  width: number
  height: number
}

export interface ScreenBoardPresentation {
  epoch?: number
  active: boolean
  presenterId?: string
  startedAt?: number
  membersCanDraw: boolean
}

/** One Quickdraw record as stored; only `id` is interpreted by the sync layer. */
export interface ScreenBoardRecord {
  id: string
  [key: string]: unknown
}

export interface ScreenBoardDiff {
  added: Record<string, ScreenBoardRecord>
  updated: Record<string, [ScreenBoardRecord, ScreenBoardRecord]>
  removed: Record<string, ScreenBoardRecord>
}

export interface ScreenBoardDocument {
  version: number
  frame: ScreenBoardFrame
  presentation: ScreenBoardPresentation
  quickdraw: { engineVersion: string; snapshot: { document?: { store?: Record<string, ScreenBoardRecord> } } } | null
  owners: Record<string, string>
}

export type ScreenBoardOperationType =
  | 'quickdraw.diff'
  | 'board.clear'
  | 'presentation.start'
  | 'presentation.end'
  | 'presentation.update'

export interface ScreenBoardOperation {
  sourceId?: string
  sourceRevision?: number
  id: string
  baseRevision: number
  type: ScreenBoardOperationType
  quickdrawDiff?: ScreenBoardDiff
  frame?: ScreenBoardFrame
  membersCanDraw?: boolean
}

export interface ScreenDraft {
  id: string
  name: string
  scope: 'personal' | 'shared'
  revision: number
  updatedAt: number
  document?: ScreenBoardDocument
}

export interface ScreenBoardEventPayload {
  worldId: string
  revision: number
  updatedBy?: string
  clientId?: string
  operation?: ScreenBoardOperation
  presentation: ScreenBoardPresentation
  frame: ScreenBoardFrame
}

export interface ScreenBoardResponse {
  worldId: string
  revision: number
  updatedAt: number
  document?: ScreenBoardDocument
  presentation: ScreenBoardPresentation
  frame: ScreenBoardFrame
  canManage: boolean
  canContribute: boolean
}

export interface ScreenBoardWriteResult {
  worldId: string
  revision: number
  updatedAt: number
  changed: boolean
}

export interface ScreenBoardOperationRequest {
  clientId: string
  operation: ScreenBoardOperation
}

export const emptyScreenBoardDiff = (): ScreenBoardDiff => ({ added: {}, updated: {}, removed: {} })

export const isScreenBoardDiffEmpty = (diff: ScreenBoardDiff | null | undefined): boolean =>
  !diff || (!Object.keys(diff.added).length && !Object.keys(diff.updated).length && !Object.keys(diff.removed).length)
