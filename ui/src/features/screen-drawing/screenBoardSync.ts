// Realtime sync for the shared screen board. Framework-free (no Vue, no
// Quickdraw runtime import) so it can be exercised directly in Node tests.
//
// Model: `base` is the last server state this client knows (at `revision`).
// Local edits become operations in `pending`; the drawing engine always shows
// base + pending. Remote operations advance base in revision order and only
// the records they touch are reconciled into the engine. Gaps, dropped
// realtime payloads and rejected writes fall back to a full GET.
import {
  emptyScreenBoardDiff,
  isScreenBoardDiffEmpty,
  type ScreenBoardDiff,
  type ScreenBoardEventPayload,
  type ScreenBoardFrame,
  type ScreenBoardOperation,
  type ScreenBoardOperationRequest,
  type ScreenBoardPresentation,
  type ScreenBoardRecord,
  type ScreenBoardResponse,
  type ScreenBoardWriteResult,
} from './types'

export interface ScreenBoardSink {
  getRecord(id: string): ScreenBoardRecord | undefined
  recordIds(): string[]
  /** Apply as a non-user ("remote") change: no undo entry, no echo. */
  applyRemote(diff: ScreenBoardDiff): void
}

export interface ScreenBoardTransport {
  get(worldId: string): Promise<ScreenBoardResponse>
  post(worldId: string, body: ScreenBoardOperationRequest): Promise<ScreenBoardWriteResult>
}

export interface ScreenBoardTransportError {
  status: number
  code: string
  message: string
}

export type ScreenBoardSyncStatus = 'loading' | 'synced' | 'saving' | 'retrying' | 'error'

export interface ScreenBoardMeta {
  revision: number
  presentation: ScreenBoardPresentation
  frame: ScreenBoardFrame
  canManage?: boolean
  canContribute?: boolean
}

export interface ScreenBoardSyncOptions {
  worldId: string
  userId: string
  clientId?: string
  transport: ScreenBoardTransport
  describeError: (error: unknown) => ScreenBoardTransportError
  onMeta?: (meta: ScreenBoardMeta) => void
  onStatus?: (status: ScreenBoardSyncStatus, message?: string) => void
  /** A local write the server refused (permission, inactive, invalid). It is dropped and the board resyncs. */
  onRejected?: (error: ScreenBoardTransportError) => void
  /** Called before remote state is rebased onto local work (flush local batches here). */
  beforeRemote?: () => void
  onReset?: () => void
  /** Minimum spacing between POSTs; unsent local operations coalesce meanwhile. */
  sendInterval?: number
  gapTimeout?: number
  echoTimeout?: number
  now?: () => number
  setTimer?: (fn: () => void, ms: number) => unknown
  clearTimer?: (handle: unknown) => void
}

interface PendingOperation {
  id: string
  baseRevision?: number
  diff: ScreenBoardDiff
  state: 'queued' | 'inflight' | 'acked'
  ackRevision?: number
  ackedAt?: number
}

const cloneRecord = <T>(value: T): T => (value === undefined ? value : JSON.parse(JSON.stringify(value)))

/** Order-insensitive structural equality for JSON-like records. */
export function sameRecord(a: unknown, b: unknown): boolean {
  if (a === b) return true
  if (typeof a !== typeof b || a === null || b === null || typeof a !== 'object') {
    return typeof a === 'number' && typeof b === 'number' && Number.isNaN(a) && Number.isNaN(b)
  }
  if (Array.isArray(a) !== Array.isArray(b)) return false
  if (Array.isArray(a)) {
    const other = b as unknown[]
    if (a.length !== other.length) return false
    for (let index = 0; index < a.length; index++) if (!sameRecord(a[index], other[index])) return false
    return true
  }
  const left = a as Record<string, unknown>
  const right = b as Record<string, unknown>
  const leftKeys = Object.keys(left).filter(key => left[key] !== undefined)
  const rightKeys = Object.keys(right).filter(key => right[key] !== undefined)
  if (leftKeys.length !== rightKeys.length) return false
  for (const key of leftKeys) if (!sameRecord(left[key], right[key])) return false
  return true
}

/** Sequential composition (a then b), mirroring Quickdraw's composeDiff. */
export function composeScreenBoardDiff(a: ScreenBoardDiff, b: ScreenBoardDiff): ScreenBoardDiff {
  const out: ScreenBoardDiff = { added: { ...a.added }, updated: { ...a.updated }, removed: { ...a.removed } }
  for (const [id, record] of Object.entries(b.added)) {
    if (out.removed[id]) {
      out.updated[id] = [out.removed[id], record]
      delete out.removed[id]
    } else {
      out.added[id] = record
    }
  }
  for (const [id, [from, to]] of Object.entries(b.updated)) {
    if (out.added[id]) out.added[id] = to
    else if (out.updated[id]) out.updated[id] = [out.updated[id][0], to]
    else out.updated[id] = [from, to]
  }
  for (const [id, record] of Object.entries(b.removed)) {
    if (out.added[id]) delete out.added[id]
    else if (out.updated[id]) {
      out.removed[id] = out.updated[id][0]
      delete out.updated[id]
    } else out.removed[id] = record
  }
  return out
}

export function diffIds(diff: ScreenBoardDiff): string[] {
  return [...new Set([...Object.keys(diff.added), ...Object.keys(diff.updated), ...Object.keys(diff.removed)])]
}

/** The value of one record after a diff, given its value before. */
function stepRecord(diff: ScreenBoardDiff, id: string, current: ScreenBoardRecord | undefined): ScreenBoardRecord | undefined {
  if (diff.removed[id]) return undefined
  if (diff.added[id]) return diff.added[id]
  if (diff.updated[id]) return diff.updated[id][1]
  return current
}

export function recordsFromResponse(response: ScreenBoardResponse): Map<string, ScreenBoardRecord> {
  const store = response.document?.quickdraw?.snapshot?.document?.store || {}
  const records = new Map<string, ScreenBoardRecord>()
  for (const [id, record] of Object.entries(store)) {
    if (record && typeof record === 'object' && record.id === id) records.set(id, record)
  }
  return records
}

export class ScreenBoardSync {
  readonly worldId: string
  readonly userId: string
  readonly clientId: string
  revision = -1
  canManage = false
  canContribute = false
  presentation: ScreenBoardPresentation = { active: false, membersCanDraw: true }
  frame: ScreenBoardFrame = { width: 1600, height: 900 }

  private readonly base = new Map<string, ScreenBoardRecord>()
  private readonly owners = new Map<string, string>()
  private pending: PendingOperation[] = []
  private readonly buffered = new Map<number, ScreenBoardEventPayload>()
  private sink: ScreenBoardSink | null = null
  private sequence = 0
  private loaded = false
  private disposed = false
  private sending: Promise<void> | null = null
  private inflight: Promise<unknown> | null = null
  private resyncing: Promise<void> | null = null
  private resyncRequested = false
  private lastSendAt = 0
  private retryDelay = 0
  private rejected = 0
  private retryTimer: unknown = null
  private gapTimer: unknown = null
  private echoTimer: unknown = null
  private status: ScreenBoardSyncStatus = 'loading'
  private readonly options: ScreenBoardSyncOptions
  private readonly now: () => number
  private readonly setTimer: (fn: () => void, ms: number) => unknown
  private readonly clearTimer: (handle: unknown) => void

  constructor(options: ScreenBoardSyncOptions) {
    this.options = options
    this.worldId = options.worldId
    this.userId = options.userId
    this.clientId = options.clientId || `screen-${Math.random().toString(36).slice(2, 10)}${Date.now().toString(36)}`
    this.now = options.now || (() => Date.now())
    this.setTimer = options.setTimer || ((fn, ms) => setTimeout(fn, ms))
    this.clearTimer = options.clearTimer || (handle => clearTimeout(handle as ReturnType<typeof setTimeout>))
  }

  // ---- queries --------------------------------------------------------------
  get isLoaded(): boolean {
    return this.loaded
  }

  get hasPendingWork(): boolean {
    return this.pending.some(op => op.state !== 'acked')
  }

  get canDraw(): boolean {
    return this.presentation.active && (this.canManage || (this.canContribute && this.presentation.membersCanDraw))
  }

  ownerOf(id: string): string | undefined {
    return this.owners.get(id)
  }

  /** Whether the current user may change this record (managers may change all). */
  canEdit(id: string): boolean {
    if (this.canManage) return true
    const owner = this.owners.get(id)
    if (owner) return owner === this.userId
    // Unknown to the server: a local record not yet confirmed, so it is ours.
    return !this.base.has(id)
  }

  /** Records the current user created (for "clear my annotations"). */
  ownRecordIds(): string[] {
    const ids = new Set<string>()
    for (const [id, owner] of this.owners) if (owner === this.userId) ids.add(id)
    for (const op of this.pending) for (const id of Object.keys(op.diff.added)) ids.add(id)
    return [...ids]
  }

  // ---- lifecycle ------------------------------------------------------------
  attach(sink: ScreenBoardSink): void {
    this.sink = sink
    if (this.loaded) this.reconcile(null)
  }

  detach(): void {
    this.sink = null
  }

  dispose(): void {
    this.disposed = true
    this.sink = null
    this.clearTimer(this.retryTimer)
    this.clearTimer(this.gapTimer)
    this.clearTimer(this.echoTimer)
    this.retryTimer = this.gapTimer = this.echoTimer = null
    this.buffered.clear()
  }

  load(): Promise<void> {
    return this.resync()
  }

  /** Full GET; local unconfirmed work is kept and rebased on top. */
  resync(): Promise<void> {
    if (this.disposed) return Promise.resolve()
    if (this.resyncing) {
      this.resyncRequested = true
      return this.resyncing
    }
    this.resyncing = (async () => {
      do {
        this.resyncRequested = false
        if (!this.loaded) this.setStatus('loading')
        // A write in flight may or may not be in the snapshot; let it settle.
        if (this.inflight) await this.inflight.catch(() => undefined)
        let response: ScreenBoardResponse
        try {
          response = await this.options.transport.get(this.worldId)
        } catch (error) {
          const described = this.options.describeError(error)
          this.setStatus('error', described.message)
          throw error
        }
        if (this.disposed) return
        this.applySnapshot(response)
      } while (this.resyncRequested && !this.disposed)
    })().finally(() => {
      this.resyncing = null
      if (!this.disposed && this.loaded) {
        this.drainBuffered()
        this.kick()
      }
    })
    return this.resyncing
  }

  private applySnapshot(response: ScreenBoardResponse): void {
    const revision = Number(response.revision) || 0
    if (response.worldId !== this.worldId || revision < this.revision) return
    this.prepareRemote(response.presentation)
    this.base.clear()
    for (const [id, record] of recordsFromResponse(response)) this.base.set(id, record)
    this.owners.clear()
    for (const [id, owner] of Object.entries(response.document?.owners || {})) {
      if (owner) this.owners.set(id, owner)
    }
    this.revision = revision
    this.canManage = !!response.canManage
    this.canContribute = !!response.canContribute
    this.presentation = { ...response.presentation }
    this.frame = { ...response.frame }
    // Writes the server acknowledged at or before this snapshot are inside it.
    this.pending = this.pending.filter(op => !(op.state === 'acked' && (op.ackRevision || 0) <= revision))
    for (const key of [...this.buffered.keys()]) if (key <= revision) this.buffered.delete(key)
    this.loaded = true
    this.emitMeta()
    this.reconcile(null)
    this.refreshIdleStatus()
    this.scheduleEchoCheck()
  }

  // ---- local writes -----------------------------------------------------------
  /** Queue a local user diff (already applied to the engine). */
  pushLocal(diff: ScreenBoardDiff): void {
    if (this.disposed || isScreenBoardDiffEmpty(diff)) return
    const last = this.pending[this.pending.length - 1]
    if (last && last.state === 'queued' && last.baseRevision === undefined) last.diff = composeScreenBoardDiff(last.diff, diff)
    else this.pending.push({ id: this.nextOperationId(), diff, state: 'queued' })
    this.kick()
  }

  /** Resolves true once every local operation is acknowledged (or false on timeout/failure). */
  async flush(timeoutMs = 4000): Promise<boolean> {
    const rejected = this.rejected
    this.options.beforeRemote?.()
    const deadline = this.now() + timeoutMs
    while (!this.disposed && this.hasPendingWork) {
      if (this.now() >= deadline) return false
      if (!this.sending) {
        if (this.retryTimer) {
          this.clearTimer(this.retryTimer)
          this.retryTimer = null
        }
        this.kick(true)
      }
      const sending = this.sending as Promise<void> | null
      if (sending) {
        let timer: unknown
        try {
          const finished = await Promise.race([
            sending.then(() => true, () => false),
            new Promise<boolean>(resolve => {
              timer = this.setTimer(() => resolve(false), Math.max(0, deadline - this.now()))
            }),
          ])
          if (!finished) return false
        } finally {
          this.clearTimer(timer)
        }
      }
      else await new Promise(resolve => this.setTimer(() => resolve(undefined), 25))
      if (this.status === 'retrying' && !this.sending) return false
    }
    return !this.hasPendingWork && rejected === this.rejected
  }

  private nextOperationId(): string {
    this.sequence += 1
    return `${this.clientId}:${this.sequence}`
  }

  private kick(immediate = false): void {
    if (this.disposed || this.sending || this.retryTimer || !this.loaded || this.resyncing) return
    if (!this.pending.some(op => op.state === 'queued')) return
    this.sending = this.sendLoop(immediate).finally(() => {
      this.sending = null
      this.refreshIdleStatus()
    })
  }

  private async sendLoop(immediate: boolean): Promise<void> {
    let first = true
    while (!this.disposed && !this.resyncing) {
      const op = this.pending.find(item => item.state === 'queued')
      if (!op) return
      const interval = this.options.sendInterval ?? 80
      const wait = this.lastSendAt + interval - this.now()
      if (wait > 0 && !(immediate && first)) {
        await new Promise(resolve => this.setTimer(() => resolve(undefined), wait))
        if (this.disposed || this.resyncing) return
      }
      first = false
      // Once sent, an ID always carries exactly the same payload on retry.
      const current = op
      if (!this.pending.includes(current)) continue
      if (isScreenBoardDiffEmpty(current.diff)) {
        this.pending = this.pending.filter(item => item !== current)
        continue
      }
      current.state = 'inflight'
      current.baseRevision ??= this.revision
      this.lastSendAt = this.now()
      this.setStatus('saving')
      let result: ScreenBoardWriteResult
      const request = this.options.transport.post(this.worldId, {
        clientId: this.clientId,
        operation: { id: current.id, baseRevision: current.baseRevision, type: 'quickdraw.diff', quickdrawDiff: current.diff },
      })
      this.inflight = request
      try {
        result = await request
      } catch (error) {
        this.inflight = null
        if (this.disposed) return
        if (!this.pending.includes(current)) continue
        this.handleSendFailure(current, this.options.describeError(error))
        return
      }
      this.inflight = null
      if (this.disposed) return
      this.retryDelay = 0
      this.acknowledge(current, result)
    }
  }

  private acknowledge(op: PendingOperation, result: ScreenBoardWriteResult): void {
    if (!this.pending.includes(op)) return
    if (!result.changed || result.revision <= this.revision) {
      // No-op on the server, or our echo already advanced base past it.
      const ids = diffIds(op.diff)
      this.pending = this.pending.filter(item => item !== op)
      if (!result.changed && result.revision > this.revision) void this.resync().catch(() => undefined)
      else if (!result.changed) this.reconcile(ids)
      return
    }
    op.state = 'acked'
    op.ackRevision = result.revision
    op.ackedAt = this.now()
    this.scheduleEchoCheck()
  }

  private handleSendFailure(op: PendingOperation, error: ScreenBoardTransportError): void {
    const permanent = error.code === 'stale' || (error.status >= 400 && error.status < 500 && error.status !== 408 && error.status !== 409 && error.status !== 429)
    if (permanent) {
      // The server refused this change: drop it and restore server truth.
      this.pending = this.pending.filter(item => item !== op)
      this.rejected++
      this.options.onRejected?.(error)
      this.resync().catch(() => undefined)
      return
    }
    op.state = 'queued'
    this.retryDelay = Math.min(15000, this.retryDelay ? this.retryDelay * 2 : 1000)
    this.setStatus('retrying', error.message)
    this.retryTimer = this.setTimer(() => {
      this.retryTimer = null
      this.kick(true)
    }, this.retryDelay)
  }

  /** Retry now (for example after the realtime connection comes back). */
  retryNow(): void {
    if (this.retryTimer) {
      this.clearTimer(this.retryTimer)
      this.retryTimer = null
    }
    this.kick(true)
  }

  // ---- remote events ----------------------------------------------------------
  handleEvent(payload: ScreenBoardEventPayload): void {
    if (this.disposed || !payload || payload.worldId !== this.worldId) return
    const revision = Number(payload.revision) || 0
    if (!this.loaded || this.resyncing) {
      if (revision > this.revision) this.buffered.set(revision, payload)
      return
    }
    if (revision <= this.revision) return
    if (revision > this.revision + 1) {
      this.buffered.set(revision, payload)
      this.scheduleGapCheck()
      return
    }
    this.applyEvent(payload)
    this.drainBuffered()
  }

  private drainBuffered(): void {
    if (this.resyncing) return
    let next = this.buffered.get(this.revision + 1)
    while (next && !this.disposed) {
      this.buffered.delete(next.revision)
      this.applyEvent(next)
      if (this.resyncing) return
      next = this.buffered.get(this.revision + 1)
    }
    for (const key of [...this.buffered.keys()]) if (key <= this.revision) this.buffered.delete(key)
    if (this.buffered.size) this.scheduleGapCheck()
    else if (this.gapTimer) {
      this.clearTimer(this.gapTimer)
      this.gapTimer = null
    }
  }

  private scheduleGapCheck(): void {
    if (this.gapTimer) return
    this.gapTimer = this.setTimer(() => {
      this.gapTimer = null
      if (this.buffered.size) this.resync().catch(() => undefined)
    }, this.options.gapTimeout ?? 300)
  }

  private scheduleEchoCheck(): void {
    if (this.echoTimer || !this.pending.some(op => op.state === 'acked')) return
    this.echoTimer = this.setTimer(() => {
      this.echoTimer = null
      const oldest = this.pending.find(op => op.state === 'acked')
      if (!oldest) return
      if (this.now() - (oldest.ackedAt || 0) >= (this.options.echoTimeout ?? 4000)) this.resync().catch(() => undefined)
      else this.scheduleEchoCheck()
    }, this.options.echoTimeout ?? 4000)
  }

  private prepareRemote(next: ScreenBoardPresentation): void {
    if (this.loaded && (next.epoch ?? 0) !== (this.presentation.epoch ?? 0)) {
      this.options.onReset?.()
      this.pending = []
      this.clearTimer(this.retryTimer)
      this.retryTimer = null
      this.retryDelay = 0
    } else {
      this.options.beforeRemote?.()
    }
  }

  private applyEvent(payload: ScreenBoardEventPayload): void {
    const own = payload.clientId === this.clientId && payload.updatedBy === this.userId
    const replaced = (payload.presentation.epoch ?? 0) !== (this.presentation.epoch ?? 0)
    if (!own || payload.operation?.type !== 'quickdraw.diff') this.prepareRemote(payload.presentation)
    this.revision = payload.revision
    this.presentation = { ...payload.presentation }
    this.frame = { ...payload.frame }
    const op = payload.operation
    if (!op) {
      // A replacement has no diff. Never edit the old base while fetching it.
      if (replaced) this.loaded = false
      this.emitMeta()
      this.resync().catch(() => undefined)
      return
    }
    if (own) {
      const index = this.pending.findIndex(item => item.id === op.id)
      if (index >= 0) this.pending.splice(index, 1)
    }
    const affected = this.applyOperationToBase(op, payload.updatedBy || '')
    this.emitMeta()
    if (!own || affected === null) this.reconcile(affected)
    this.refreshIdleStatus()
  }

  /** Returns the touched record ids, or null when every record may have changed. */
  private applyOperationToBase(op: ScreenBoardOperation, actor: string): string[] | null {
    if (op.type === 'presentation.start' || op.type === 'presentation.end') return null
    if (op.type === 'board.clear') {
      this.base.clear()
      this.owners.clear()
      return null
    }
    if (op.type !== 'quickdraw.diff' || !op.quickdrawDiff) return []
    const diff = op.quickdrawDiff
    const claim = (id: string, existed: boolean) => {
      if (actor && (!existed || !this.owners.get(id))) this.owners.set(id, actor)
    }
    for (const id of Object.keys(diff.removed || {})) {
      this.base.delete(id)
      this.owners.delete(id)
    }
    for (const [id, pair] of Object.entries(diff.updated || {})) {
      const existed = this.base.has(id)
      this.base.set(id, pair[1])
      claim(id, existed)
    }
    for (const [id, record] of Object.entries(diff.added || {})) {
      const existed = this.base.has(id)
      this.base.set(id, record)
      claim(id, existed)
    }
    return diffIds({ added: diff.added || {}, updated: diff.updated || {}, removed: diff.removed || {} })
  }

  // ---- engine reconciliation ----------------------------------------------------
  /** What the engine should show for one record: base plus local pending work. */
  targetRecord(id: string): ScreenBoardRecord | undefined {
    let record = this.base.get(id)
    for (const op of this.pending) record = stepRecord(op.diff, id, record)
    return record
  }

  private reconcile(ids: string[] | null): void {
    const sink = this.sink
    if (!sink || !this.loaded) return
    let targets: string[]
    if (ids) targets = ids
    else {
      const all = new Set<string>([...sink.recordIds(), ...this.base.keys()])
      for (const op of this.pending) for (const id of diffIds(op.diff)) all.add(id)
      targets = [...all]
    }
    const correction = emptyScreenBoardDiff()
    for (const id of targets) {
      const target = this.targetRecord(id)
      const current = sink.getRecord(id)
      if (sameRecord(target, current)) continue
      if (!target && current) correction.removed[id] = current
      else if (target && !current) correction.added[id] = cloneRecord(target)
      else if (target && current) correction.updated[id] = [current, cloneRecord(target)]
    }
    if (!isScreenBoardDiffEmpty(correction)) sink.applyRemote(correction)
  }

  // ---- status -------------------------------------------------------------------
  private emitMeta(): void {
    this.options.onMeta?.({
      revision: this.revision,
      presentation: { ...this.presentation },
      frame: { ...this.frame },
      canManage: this.canManage,
      canContribute: this.canContribute,
    })
  }

  private setStatus(status: ScreenBoardSyncStatus, message?: string): void {
    if (this.status === status && !message) return
    this.status = status
    this.options.onStatus?.(status, message)
  }

  private refreshIdleStatus(): void {
    if (this.disposed || !this.loaded || this.retryTimer) return
    this.setStatus(this.sending || this.pending.some(op => op.state === 'queued') ? 'saving' : 'synced')
  }
}
