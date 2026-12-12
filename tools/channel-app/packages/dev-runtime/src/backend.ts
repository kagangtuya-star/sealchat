// Node adapter for Channel App backends (backend/worker.js). It runs the same
// built worker.js as SealChat's Goja executor (pkg/channelapp) with the same
// registration API, Host operations, execution records, error codes and
// limits, so a backend tested here behaves like production.
//
// node:vm is a development isolation tool, not a security sandbox: it runs
// the developer's own local source. What it does guarantee is parity:
//   - one serial JS "slice" at a time, each bounded by a vm timeout; a slice
//     that overruns faults the runtime, like Goja's Interrupt;
//   - the context has its own microtask queue (microtaskMode afterEvaluate),
//     so promise jobs run inside the slice that queued them;
//   - AsyncLocalStorage carries the execution record into promise reactions
//     registered under it, like Goja's AsyncContextTracker: a continuation
//     keeps the identity it was registered with, never the resolver's;
//   - script code only ever sees in-context objects and wrapper functions;
//     require, process, module, import() and Node globals are absent.
import vm from 'node:vm'
import { AsyncLocalStorage } from 'node:async_hooks'
import { randomBytes } from 'node:crypto'
import { types } from 'node:util'
import { DevRuntimeError } from './storage'
import type { ChannelAppUserPermissions } from '../../sdk/src/backend'
import { collaboration } from './collaboration'

export type ExecutionKind = 'foreground' | 'background' | 'external'
export type RuntimeState = 'starting' | 'running' | 'faulted' | 'stopped'

export const BACKEND_PUBLIC_ERROR_CODES = [
  'INVALID_PARAMS', 'CAPABILITY_DENIED', 'PERMISSION_DENIED', 'USER_CONTEXT_REQUIRED',
  'CHANNEL_CONTEXT_REQUIRED', 'CONTEXT_CHANGED', 'SESSION_EXPIRED', 'REVISION_CONFLICT',
  'RUNTIME_BUSY', 'TIMEOUT', 'NOT_SUPPORTED', 'NOT_FOUND', 'PAYLOAD_TOO_LARGE',
  'QUOTA_EXCEEDED', 'RATE_LIMITED', 'CONFIG_REQUIRED', 'APP_ERROR', 'INTERNAL_ERROR',
] as const
const isPublicCode = (code: string) => (BACKEND_PUBLIC_ERROR_CODES as readonly string[]).includes(code)

// BackendError is the only error shape crossing the runtime boundary.
export class BackendError extends Error {
  readonly code: string
  readonly details?: unknown
  constructor(code: string, message = '', details?: unknown) {
    super(message)
    this.name = 'BackendError'
    this.code = code
    if (details !== undefined) this.details = details
  }
  toJSON() { return { code: this.code, message: this.message, ...(this.details !== undefined ? { details: this.details } : {}) } }
}

// asBackendError maps host errors like channelapp.AsError: public codes
// survive, everything else becomes INTERNAL_ERROR without its text.
export const asBackendError = (error: unknown): BackendError => {
  if (error instanceof BackendError) return error
  const code = error instanceof DevRuntimeError ? error.code : ''
  const message = error instanceof Error ? error.message : String(error)
  if (code && isPublicCode(code)) return new BackendError(code, message.startsWith(`${code}: `) ? message.slice(code.length + 2) : message === code ? '' : message)
  for (const item of BACKEND_PUBLIC_ERROR_CODES) {
    if (message === item) return new BackendError(item)
    if (message.startsWith(`${item}:`)) return new BackendError(item, message.slice(item.length + 1).trim())
  }
  return new BackendError('INTERNAL_ERROR', 'internal error')
}

export interface BackendLimits {
  sliceBudgetMs: number
  initBudgetMs: number
  callTimeoutMs: number
  queueSize: number
  maxPending: number
  maxHostIO: number
  maxTimers: number
  maxSockets: number
  socketQueue: number
  maxSourceBytes: number
  maxPayloadBytes: number
  // Goja stack frames; V8's native stack cannot be configured per vm context.
  // Use check-backend for this limit; keep it in the shared deployment policy.
  maxCallStackSize: number
  maxLogBytes: number
}

// Same defaults as channelapp.DefaultLimits.
export const defaultBackendLimits = (): BackendLimits => ({
  sliceBudgetMs: 800, initBudgetMs: 2000, callTimeoutMs: 30_000, queueSize: 512, maxPending: 16, maxHostIO: 16,
  maxTimers: 32, maxSockets: 8, socketQueue: 128, maxSourceBytes: 5 << 20, maxPayloadBytes: 128 * 1024, maxCallStackSize: 2048, maxLogBytes: 4096,
})

export const normalizeBackendLimits = (input: Partial<BackendLimits> = {}): BackendLimits => {
  const limits = defaultBackendLimits()
  for (const key of Object.keys(limits) as Array<keyof BackendLimits>) {
    const value = input[key]
    const max = key.endsWith('Ms') ? 0x7fffffff - 60_000 : 0x7fffffff - 4096
    if (typeof value === 'number' && Number.isSafeInteger(value) && value > 0 && value <= max) limits[key] = value
  }
  return limits
}

export interface BackendTarget {
  type: 'rpc' | 'event' | 'external.rest' | 'external.ws' | 'realtime' | 'state'
  name?: string
  method?: string
  path?: string
}

// BackendInvocation mirrors channelapp.Invocation. userId and lease are only
// accepted for foreground executions and must come from the transport.
export interface BackendInvocation {
  permissions?: ChannelAppUserPermissions
  kind: ExecutionKind
  target: BackendTarget
  userId?: string
  channelId?: string
  lease?: string
  input?: unknown
}

export interface BackendInstanceInfo {
  id: string
  appId: string
  scope: 'world' | 'channel'
  worldId: string
  ownerChannelId?: string
  generation: string
}

export interface BackendExecutionInfo {
  permissions?: ChannelAppUserPermissions
  id: string
  kind: ExecutionKind
  source: string
  userId?: string
  channelId?: string
  lease?: string
  deadline: number
}

// BackendExecution is the unforgeable record behind one invocation, timer
// tick, event delivery or socket callback.
export class BackendExecution {
  readonly info: BackendExecutionInfo
  private readonly controller = new AbortController()
  private ended = false
  private actions = 0
  private readonly deadlineTimer: ReturnType<typeof setTimeout>

  constructor(info: BackendExecutionInfo, onDeadline: () => void) {
    this.info = Object.freeze({ ...info })
    this.deadlineTimer = setTimeout(() => { this.controller.abort(new BackendError('TIMEOUT', 'execution deadline exceeded')); onDeadline() }, Math.max(0, info.deadline - Date.now()))
    this.deadlineTimer.unref?.()
  }

  get signal() { return this.controller.signal }
  alive() { return !this.ended && !this.controller.signal.aborted && Date.now() < this.info.deadline }
  nextActionSeq() { return ++this.actions }
  end(cause: BackendError) {
    if (this.ended) return
    this.ended = true
    clearTimeout(this.deadlineTimer)
    this.controller.abort(cause)
  }
}

export interface BackendSocketEvent { type: 'message' | 'close'; data?: string; code?: number; reason?: string }
export interface BackendSocket { send(data: string): Promise<void>; close(code: number, reason: string): void }

// BackendHost mirrors channelapp.Host. call receives and returns JSON data
// and must re-check that exec is alive and authorized for op.
export interface BackendHost {
  call(exec: BackendExecution, op: string, args: unknown): Promise<unknown> | unknown
  connect?(exec: BackendExecution, args: unknown, deliver: (event: BackendSocketEvent) => void): Promise<BackendSocket>
  log(exec: BackendExecution | null, level: string, message: string): void
}

export interface BackendRegistrations {
  rpc: string[]
  events: string[]
  externalRest: Array<{ method: string; path: string }>
  externalWs: string[]
  onStart: boolean
}

const RPC_NAME = /^[A-Za-z][A-Za-z0-9_.:-]{0,63}$/
const TOPIC = /^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,63}$/
const ROUTE_PATH = /^\/([A-Za-z0-9._~-]+(\/[A-Za-z0-9._~-]+)*)?$/
const REST_METHODS = new Set(['GET', 'POST', 'PUT', 'PATCH', 'DELETE'])

export const validRoutePath = (path: string) => path.length <= 128 && ROUTE_PATH.test(path) && !path.split('/').some((segment) => segment === '.' || segment === '..')

const byteLength = (text: string) => Buffer.byteLength(text, 'utf8')

// truncateBytes cuts at a UTF-8 boundary like channelapp's truncate.
const truncateBytes = (text: string, max: number) => {
  const buffer = Buffer.from(text, 'utf8')
  if (buffer.length <= max) return text
  let cut = max
  while (cut > 0 && (buffer[cut] & 0xc0) === 0x80) cut--
  return buffer.subarray(0, cut).toString('utf8')
}

const newExecutionId = () => `x${randomBytes(12).toString('hex')}`

const SLICE_BUDGET = () => new BackendError('TIMEOUT', 'script exceeded its execution budget')

// Bootstrap runs before worker.js and captures pristine builtins. Every
// function handed to the script is an in-context wrapper around a host
// closure, so script code never holds a host-realm function or object.
const BOOTSTRAP = `(function (native) {
  'use strict'
  const parse = JSON.parse, stringify = JSON.stringify, freeze = Object.freeze
  const PromiseCtor = Promise, promiseAll = Promise.all, then = Promise.prototype.then
  const ErrorCtor = Error, apply = Reflect.apply, StringCtor = String
  const wrap = (fn) => function () { return apply(fn, undefined, [...arguments]) }
  const describe = (value) => {
    if (value === undefined || value === null) return { kind: 'empty' }
    if (typeof value !== 'object' && typeof value !== 'function') return { kind: 'primitive', message: StringCtor(value) }
    try {
      const code = value.code === undefined ? '' : StringCtor(value.code)
      const message = value.message === undefined ? StringCtor(value) : StringCtor(value.message)
      let details
      if (value.details !== undefined && value.details !== null) { try { details = stringify(value.details) } catch (_) { details = undefined } }
      return { kind: 'object', code, message, details }
    } catch (_) { return { kind: 'object', code: '', message: 'error' } }
  }
  const helpers = {
    parse: (text) => parse(text),
    stringify: (value) => stringify(value),
    freeze: (value) => freeze(value),
    describe,
    text: (value) => { try { return StringCtor(value) } catch (_) { return '[unprintable]' } },
    deferred() { let resolve, reject; const promise = new PromiseCtor((a, b) => { resolve = a; reject = b }); return { promise, resolve, reject } },
    settle(promise, ok, fail) { apply(then, promise, [(value) => ok(value), (reason) => fail(reason)]) },
    // Every handler of a topic starts within one call; promise jobs run
    // after all of them, as in pkg/channelapp's dispatcher.
    dispatch(handlers, args) {
      const results = []
      for (let i = 0; i < handlers.length; i++) results[i] = apply(handlers[i], undefined, args)
      return apply(promiseAll, PromiseCtor, [results])
    },
    call: (fn, args) => apply(fn, undefined, args),
    error(code, message, details) {
      const error = new ErrorCtor(message)
      error.name = 'SealChatError'
      error.code = code
      if (details !== undefined) error.details = parse(details)
      return error
    },
    context(json, connection) {
      const value = parse(json)
      if (value.executionUser) freeze(value.executionUser)
      freeze(value.instance)
      if (connection !== undefined) value.connection = connection
      return freeze(value)
    },
    handle: (fields, fns) => { const value = parse(fields); for (const key of Object.keys(fns)) value[key] = wrap(fns[key]); return freeze(value) },
    get: (object, key) => (object !== null && typeof object === 'object' ? object[key] : undefined),
    promisePrototype: PromiseCtor.prototype,
  }
  const api = (fns) => { const value = {}; for (const key of Object.keys(fns)) value[key] = wrap(fns[key]); return freeze(value) }
  const root = {
    rpc: api({ handle: native.rpcHandle }),
    events: api({ on: native.eventsOn, publish: native.eventsPublish, publishChannel: native.eventsPublishChannel, publishTo: native.eventsPublishTo }),
    permissions: api({ getCurrent: native.permissionsGet }),
    members: api({ listOnline: native.membersOnline }),
    capabilities: api({ list: native.capabilitiesList }),
    storage: api({ get: native.storageGet, set: native.storageSet, delete: native.storageDelete, list: native.storageList, snapshot: native.storageSnapshot }),
    config: api({ get: native.configGet }),
    secrets: api({ get: native.secretsGet }),
    messages: api({ send: native.messagesSend }),
    net: api({ fetch: native.netFetch, connectWebSocket: native.connectWebSocket }),
    channel: api({ get: native.channelGet }),
    external: api({ rest: native.externalRest, ws: native.externalWs }),
    onStart: wrap(native.onStart),
    currentContext: wrap(native.currentContext),
  }
  const shared = (${collaboration})(root, wrap(native.requireInit))
  helpers.realtime = shared.dispatch
  helpers.stateRead = shared.read
  globalThis.sealchat = freeze({ ...root, realtime: shared.realtime, state: shared.state })
  globalThis.setTimeout = wrap(native.setTimeout)
  globalThis.setInterval = wrap(native.setInterval)
  globalThis.clearTimeout = wrap(native.clearTimer)
  globalThis.clearInterval = wrap(native.clearTimer)
  globalThis.console = api({ log: native.log, info: native.info, warn: native.warn, error: native.error, debug: native.debug })
  delete globalThis.WebAssembly
  return helpers
})`

type Helpers = {
  realtime: Handler
  stateRead: Handler
  parse(text: string): unknown
  stringify(value: unknown): string | undefined
  freeze<T>(value: T): T
  describe(value: unknown): { kind: 'empty' | 'primitive' | 'object'; code?: string; message?: string; details?: string }
  text(value: unknown): string
  deferred(): { promise: unknown; resolve(value: unknown): void; reject(reason: unknown): void }
  settle(promise: unknown, ok: (value: unknown) => void, fail: (reason: unknown) => void): void
  dispatch(handlers: unknown[], args: unknown[]): unknown
  call(fn: unknown, args: unknown[]): unknown
  error(code: string, message: string, details?: string): unknown
  context(json: string, connection?: unknown): unknown
  handle(fields: string, fns: Record<string, (...args: any[]) => unknown>): unknown
  get(object: unknown, key: string): unknown
  promisePrototype: object
}

// Goja ignores unhandled promise rejections; Node would crash the whole dev
// process. One process listener swallows (and logs) rejections of promises
// from adapter contexts and keeps Node's default for everything else.
const ownedPromiseRealms = new WeakMap<object, NodeBackendRuntime>()
let rejectionGuardInstalled = false
const owningRuntime = (promise: unknown) => {
  try {
    for (let proto = promise ? Object.getPrototypeOf(promise) : null; proto; proto = Object.getPrototypeOf(proto)) {
      const runtime = ownedPromiseRealms.get(proto)
      if (runtime) return runtime
    }
  } catch { /* exotic object: not ours */ }
  return null
}
const installRejectionGuard = () => {
  if (rejectionGuardInstalled) return
  rejectionGuardInstalled = true
  process.on('unhandledRejection', (reason, promise) => {
    const runtime = owningRuntime(promise)
    if (runtime) { runtime.unhandledRejection(); return }
    if (process.listenerCount('unhandledRejection') > 1) return
    throw reason
  })
}

type Handler = unknown
interface WsHandlers { open?: Handler; message: Handler; close?: Handler }
interface Respond { resolve(value: unknown): void; reject(error: BackendError): void }
interface Pending { exec: BackendExecution; respond?: Respond; onSettle?: (error?: BackendError) => void; detach?: () => void }
interface JsTimer { id: number; fn: Handler; args: unknown[]; interval: number; timer: ReturnType<typeof setTimeout> | null; running: boolean; again: boolean }
interface JsSocket { id: number; socket: BackendSocket | null; onMessage?: Handler; onClose?: Handler; backlog: BackendSocketEvent[]; closed: boolean; queued: number }

export interface BackendRuntimeOptions {
  limits?: Partial<BackendLimits>
  // skipStart instantiates without running onStart (validation).
  skipStart?: boolean
  filename?: string
}

// NodeBackendRuntime is one logical instance's context plus its serial
// scheduler, the Node counterpart of channelapp.Runtime.
export class NodeBackendRuntime {
  readonly instance: BackendInstanceInfo
  readonly limits: BackendLimits
  registrations!: BackendRegistrations
  state: RuntimeState = 'starting'
  closeError: BackendError | null = null

  private readonly host: BackendHost
  private readonly als = new AsyncLocalStorage<BackendExecution>()
  private readonly context: vm.Context
  private readonly trampoline = new vm.Script('globalThis[Symbol.for("sealchat.slice")]()', { filename: 'sealchat:slice' })
  private helpers!: Helpers
  private slot: (() => void) | null = null
  private inSlice = false
  private initializing = false
  private faultErr: BackendError | null = null
  private readonly handlers = { rpc: new Map<string, Handler>(), events: new Map<string, Handler[]>(), rest: new Map<string, Handler>(), ws: new Map<string, WsHandlers>(), start: null as Handler | null }
  private readonly pending = new Map<BackendExecution, Pending>()
  private readonly timers = new Map<number, JsTimer>()
  private readonly sockets = new Map<number, JsSocket>()
  private nextTimer = 0
  private nextSocket = 0
  private hostIO = 0
  private queued = 0
  private readonly closeListeners = new Set<(error: BackendError) => void>()

  constructor(source: string, host: BackendHost, instance: BackendInstanceInfo, options: BackendRuntimeOptions = {}) {
    this.host = host
    this.instance = Object.freeze({ ...instance })
    this.limits = normalizeBackendLimits(options.limits)
    if (!source) throw new BackendError('INVALID_PARAMS', 'backend script is empty')
    if (byteLength(source) > this.limits.maxSourceBytes) throw new BackendError('PAYLOAD_TOO_LARGE', `backend script exceeds ${this.limits.maxSourceBytes} bytes`)
    let script: vm.Script
    try {
      // No importModuleDynamically: import() is rejected like in Goja.
      script = new vm.Script(source, { filename: options.filename || 'backend/worker.js' })
    } catch (error) {
      throw new BackendError('INVALID_PARAMS', `backend script syntax error: ${truncateBytes(String((error as Error)?.message || error), 300)}`)
    }
    this.context = vm.createContext({}, { name: `channel-app:${instance.id}`, microtaskMode: 'afterEvaluate', codeGeneration: { strings: true, wasm: false } })
    Object.defineProperty(this.context, Symbol.for('sealchat.slice'), { value: () => { const run = this.slot; this.slot = null; run?.() } })
    const install = vm.runInContext(BOOTSTRAP, this.context, { filename: 'sealchat:bootstrap' }) as (native: unknown) => Helpers
    this.helpers = install(this.natives())
    installRejectionGuard()
    ownedPromiseRealms.set(this.helpers.promisePrototype, this)
    this.initializing = true
    try {
      this.als.exit(() => script.runInContext(this.context, { timeout: this.limits.initBudgetMs }))
    } catch (error) {
      this.initializing = false
      this.state = 'faulted'
      if ((error as any)?.code === 'ERR_SCRIPT_EXECUTION_TIMEOUT') throw (this.closeError = new BackendError('TIMEOUT', 'module initialization exceeded its budget'))
      throw (this.closeError = new BackendError('INVALID_PARAMS', `module initialization failed: ${this.errorFromValue(error).message}`))
    }
    this.initializing = false
    this.freezeRegistrations()
    this.state = 'running'
    if (!options.skipStart) setImmediate(() => this.runStart())
  }

  // ---- public API ----

  // invoke queues one execution and resolves with its JSON result. The
  // deadline starts at enqueue; a full queue or too many suspended
  // executions yields RUNTIME_BUSY.
  invoke(invocation: BackendInvocation, options: { signal?: AbortSignal } = {}): Promise<unknown> {
    try {
      if (invocation.kind === 'foreground') {
        if (!invocation.userId || !invocation.lease) throw new BackendError('USER_CONTEXT_REQUIRED', 'foreground execution requires a session lease')
      } else if (invocation.kind === 'background' || invocation.kind === 'external') {
        if (invocation.userId || invocation.lease) throw new BackendError('INVALID_PARAMS', 'only foreground executions carry a user')
      } else throw new BackendError('INVALID_PARAMS', 'unknown execution kind')
      let input: string | undefined
      if (invocation.input !== undefined) {
        try { input = JSON.stringify(invocation.input) } catch { throw new BackendError('INVALID_PARAMS', 'input must be JSON') }
        if (input !== undefined && byteLength(input) > this.limits.maxPayloadBytes) throw new BackendError('PAYLOAD_TOO_LARGE', `input exceeds ${this.limits.maxPayloadBytes} bytes`)
      }
      if (this.state !== 'running') throw this.closedError()
      if (this.queued >= this.limits.queueSize) throw new BackendError('RUNTIME_BUSY', 'runtime queue is full')
      const deadline = Date.now() + (invocation.target.type === 'realtime' ? Math.min(2000, this.limits.callTimeoutMs) : this.limits.callTimeoutMs)
      this.queued++
      return new Promise((resolve, reject) => {
        setImmediate(() => {
          this.queued--
          if (this.state !== 'running') { reject(this.closedError()); return }
          if (options.signal?.aborted || Date.now() >= deadline) { reject(new BackendError('TIMEOUT', 'execution expired before it started')); return }
          this.startInvocation(invocation, input, deadline, { resolve, reject }, options.signal)
          this.afterTurn()
        })
      })
    } catch (error) {
      return Promise.reject(asBackendError(error))
    }
  }

  close(cause?: BackendError) {
    this.shutdown(cause || new BackendError('CONTEXT_CHANGED', 'runtime stopped'), 'stopped')
  }

  onClose(listener: (error: BackendError) => void) { this.closeListeners.add(listener); return () => this.closeListeners.delete(listener) }

  busy() { return this.pending.size > 0 || this.timers.size > 0 || this.sockets.size > 0 || this.queued > 0 }

  unhandledRejection() { this.host.log(null, 'warn', 'unhandled promise rejection') }

  // ---- slices ----

  // slice runs fn as one continuous JS execution under budget with exec as
  // the current execution. Promise jobs queued by fn run before it returns,
  // each under the execution they were registered with.
  private slice(exec: BackendExecution | null, budget: number, fn: () => void) {
    if (this.inSlice) {
      if (exec) this.als.run(exec, fn)
      else this.als.exit(fn)
      return
    }
    this.inSlice = true
    this.slot = fn
    const remaining = exec ? Math.max(1, exec.info.deadline - Date.now()) : budget
    const run = () => this.trampoline.runInContext(this.context, { timeout: Math.min(budget, remaining) })
    try {
      if (exec) this.als.run(exec, run)
      else this.als.exit(run)
    } catch (error) {
      if ((error as any)?.code === 'ERR_SCRIPT_EXECUTION_TIMEOUT') this.faultErr ||= SLICE_BUDGET()
      else if (!this.faultErr) {
        this.host.log(exec, 'error', 'channel app runtime fault')
        this.faultErr = new BackendError('INTERNAL_ERROR', 'runtime fault')
      }
    } finally {
      this.slot = null
      this.inSlice = false
    }
  }

  // afterTurn plays the role of the Goja loop's post-slice check.
  private afterTurn() {
    if (this.faultErr && this.state === 'running') this.shutdown(this.faultErr, 'faulted')
  }

  private current() { return this.als.getStore() || null }

  private throwError(error: BackendError): never {
    throw this.helpers.error(error.code, error.message, error.details === undefined ? undefined : JSON.stringify(error.details))
  }

  private rejected(error: BackendError) {
    const deferred = this.helpers.deferred()
    deferred.reject(this.helpers.error(error.code, error.message, error.details === undefined ? undefined : JSON.stringify(error.details)))
    return deferred.promise
  }

  private requireInit() {
    if (!this.initializing) this.throwError(new BackendError('NOT_SUPPORTED', 'handlers can only be registered during module initialization'))
  }

  private requireFunction(value: unknown) {
    if (typeof value !== 'function') this.throwError(new BackendError('INVALID_PARAMS', 'handler must be a function'))
    return value
  }

  // ---- value conversion ----

  private toJSON(value: unknown): { raw?: string; error?: BackendError } {
    if (value === undefined) return { raw: 'null' }
    let text: string | undefined
    try {
      text = this.helpers.stringify(value)
    } catch (error) {
      if (this.isFatal(error)) return { error: this.faultErr! }
      return { error: new BackendError('INVALID_PARAMS', 'value is not JSON serializable') }
    }
    if (text === undefined) return { raw: 'null' }
    if (byteLength(text) > this.limits.maxPayloadBytes) return { error: new BackendError('PAYLOAD_TOO_LARGE', `value exceeds ${this.limits.maxPayloadBytes} bytes`) }
    return { raw: text }
  }

  private fromJSON(raw: string | undefined) { return raw === undefined ? undefined : this.helpers.parse(raw) }

  // A RangeError stack overflow faults the runtime like Goja's
  // StackOverflowError, even when a caller turns it into a result.
  private isFatal(error: unknown) {
    if (error && typeof error === 'object' && (error as any).constructor?.name === 'RangeError' && /call stack/i.test(String((error as any).message))) {
      this.faultErr ||= new BackendError('APP_ERROR', 'maximum call stack size exceeded')
      return true
    }
    return false
  }

  // errorFromValue keeps a script error's public code and turns everything
  // else into APP_ERROR with its message, like channelapp.errorFromValue.
  private errorFromValue(value: unknown): BackendError {
    if (value instanceof BackendError) return value
    if (this.isFatal(value)) return this.faultErr!
    const info = this.helpers.describe(value)
    if (info.kind === 'empty') return new BackendError('APP_ERROR', 'script rejected without a reason')
    const message = truncateBytes(info.message || '', 512)
    if (info.kind === 'primitive' || !info.code || !isPublicCode(info.code)) return new BackendError('APP_ERROR', message)
    let details: unknown
    if (info.details !== undefined && byteLength(info.details) <= 4096) details = JSON.parse(info.details)
    return new BackendError(info.code, message, details)
  }

  // ---- context ----

  private makeContext(exec: BackendExecution | null, connection?: unknown) {
    if (!exec) return null
    const info = exec.info
    const instance = this.instance
    return this.helpers.context(JSON.stringify({
      executionId: info.id,
      kind: info.kind,
      source: info.source,
      channelId: info.channelId || null,
      executionUser: info.kind === 'foreground' && info.userId ? { ...info.permissions, id: info.userId } : null,
      instance: { id: instance.id, appId: instance.appId, scope: instance.scope, worldId: instance.worldId, ownerChannelId: instance.ownerChannelId || null, generation: instance.generation },
      deadline: info.deadline,
    }), connection)
  }

  private backgroundChannel() { return this.instance.scope === 'channel' ? this.instance.ownerChannelId || '' : '' }

  private newExecution(kind: ExecutionKind, source: string, userId: string, channelId: string, lease: string, deadline: number, permissions?: ChannelAppUserPermissions): BackendExecution {
    const exec: BackendExecution = new BackendExecution({ id: newExecutionId(), kind, source, userId: userId || undefined, channelId: channelId || undefined, lease: lease || undefined, deadline, permissions }, () => {
      const item = this.pending.get(exec)
      if (item) this.finish(exec, undefined, new BackendError('TIMEOUT', 'execution deadline exceeded'), item)
    })
    return exec
  }

  // ---- executions ----

  // runHandler starts one execution. A promise result suspends it until the
  // promise settles, the deadline passes or the caller goes away.
  private runHandler(exec: BackendExecution, fn: Handler, makeArgs: () => unknown[], item: Omit<Pending, 'exec'>, signal?: AbortSignal) {
    let promise: unknown = null
    let raw: string | undefined
    let failure: BackendError | undefined
    this.slice(exec, this.limits.sliceBudgetMs, () => {
      let value: unknown
      try {
        value = this.helpers.call(fn, makeArgs())
      } catch (error) {
        failure = this.errorFromValue(error)
        return
      }
      if (types.isPromise(value)) { promise = value; return }
      const json = this.toJSON(value)
      raw = json.raw
      failure = json.error
    })
    if (this.faultErr) failure = this.faultErr
    const pending: Pending = { exec, ...item }
    if (promise && !failure) {
      this.pending.set(exec, pending)
      if (signal) {
        const abort = () => { if (this.pending.get(exec) === pending) this.finish(exec, undefined, new BackendError('SESSION_EXPIRED', 'execution cancelled'), pending) }
        signal.addEventListener('abort', abort, { once: true })
        pending.detach = () => signal.removeEventListener('abort', abort)
      }
      // Settle callbacks are registered under exec and run inside whatever
      // slice drains the promise job.
      this.slice(exec, this.limits.sliceBudgetMs, () => this.helpers.settle(promise, (value) => {
        if (this.pending.get(exec) !== pending) return
        const json = this.toJSON(value)
        this.finish(exec, json.raw, this.faultErr || json.error, pending)
      }, (reason) => {
        if (this.pending.get(exec) !== pending) return
        this.finish(exec, undefined, this.faultErr || this.errorFromValue(reason), pending)
      }))
      return
    }
    this.finish(exec, raw, failure, pending)
  }

  private finish(exec: BackendExecution, raw: string | undefined, failure: BackendError | undefined, item: Pending) {
    if (!failure && Date.now() >= exec.info.deadline) failure = new BackendError('TIMEOUT', 'execution deadline exceeded')
    this.pending.delete(exec)
    item.detach?.()
    exec.end(new BackendError('SESSION_EXPIRED', 'execution has ended'))
    if (item.respond) {
      if (failure) item.respond.reject(failure)
      else item.respond.resolve(raw === undefined ? null : JSON.parse(raw))
    } else if (failure && failure.code !== 'CONTEXT_CHANGED') {
      this.host.log(exec, 'error', `${exec.info.source} handler failed: ${failure.code}${failure.message ? `: ${failure.message}` : ''}`)
    }
    item.onSettle?.(failure)
  }

  private runStart() {
    if (!this.handlers.start || this.state !== 'running') return
    const exec = this.newExecution('background', 'start', '', this.backgroundChannel(), '', Date.now() + this.limits.callTimeoutMs)
    this.runHandler(exec, this.handlers.start, () => [this.makeContext(exec)], {})
    this.afterTurn()
  }

  private pendingFull(realtime = false) {
    let count = 0
    for (const exec of this.pending.keys()) if ((exec.info.source === 'realtime') === realtime) count++
    return count >= (realtime ? Math.min(12, this.limits.maxPending) : this.limits.maxPending)
  }

  private startInvocation(inv: BackendInvocation, input: string | undefined, deadline: number, respond: Respond, signal?: AbortSignal) {
    if (this.pendingFull(inv.target.type === 'realtime')) { respond.reject(new BackendError('RUNTIME_BUSY', 'too many suspended executions')); return }
    const target = inv.target || ({} as BackendTarget)
    let fn: Handler | undefined
    switch (target.type) {
      case 'realtime': fn = this.helpers.realtime; break
      case 'state': fn = this.helpers.stateRead; break
      case 'rpc': fn = this.handlers.rpc.get(target.name || ''); break
      case 'event': {
        const handlers = this.handlers.events.get(target.name || '')
        if (handlers?.length) fn = this.eventDispatcher(handlers)
        break
      }
      case 'external.rest': fn = this.handlers.rest.get(`${String(target.method || '').toUpperCase()} ${target.path}`); break
      case 'external.ws': {
        const handlers = this.handlers.ws.get(target.path || '')
        if (handlers) fn = target.name === 'open' ? handlers.open : target.name === 'message' ? handlers.message : target.name === 'close' ? handlers.close : undefined
        break
      }
    }
    if (!fn) { respond.reject(new BackendError('NOT_FOUND', `no handler registered for ${target.type}`)); return }
    if ((target.type === 'external.rest' || target.type === 'external.ws') && inv.kind !== 'external') {
      respond.reject(new BackendError('INVALID_PARAMS', 'external handlers only run external executions'))
      return
    }
    let channelId = inv.channelId || ''
    if (inv.kind !== 'foreground' && !channelId) channelId = this.backgroundChannel()
    const exec = this.newExecution(inv.kind, target.type, inv.userId || '', channelId, inv.lease || '', deadline, inv.permissions)
    this.runHandler(exec, fn, () => {
      const value = this.fromJSON(input)
      const connection = target.type === 'external.ws' ? this.externalConnection(value) : undefined
      return [this.makeContext(exec, connection), value]
    }, { respond }, signal)
  }

  // eventDispatcher runs every handler of a topic within one execution.
  private eventDispatcher(handlers: Handler[]): Handler {
    if (handlers.length === 1) return handlers[0]
    return (...args: unknown[]) => this.helpers.dispatch(handlers, args)
  }

  // ---- host operations ----

  private hostOp(op: string, args: () => Record<string, unknown>) {
    const exec = this.current()
    if (this.initializing) return this.rejected(new BackendError('NOT_SUPPORTED', 'host APIs are unavailable during module initialization'))
    if (!exec) return this.rejected(new BackendError('CONTEXT_CHANGED', 'no active execution'))
    if (!exec.alive()) return this.rejected(new BackendError('SESSION_EXPIRED', 'execution has ended'))
    if (op === 'messages.send' && exec.info.kind !== 'foreground') return this.rejected(new BackendError('USER_CONTEXT_REQUIRED', 'messages.send requires a foreground execution'))
    const json = this.toJSON(args())
    if (json.error) return this.rejected(json.error)
    if (this.hostIO >= this.limits.maxHostIO) return this.rejected(new BackendError('RUNTIME_BUSY', 'too many host operations'))
    const deferred = this.helpers.deferred()
    const input = JSON.parse(json.raw!)
    this.hostIO++
    Promise.resolve().then(() => this.host.call(exec, op, input)).then((result) => {
      const text = result === undefined ? 'null' : JSON.stringify(result)
      if (text === undefined) throw new BackendError('INTERNAL_ERROR', 'host returned invalid JSON')
      return text
    }).then(
      (text) => this.complete(exec, deferred, () => deferred.resolve(this.fromJSON(text))),
      (error) => this.complete(exec, deferred, () => deferred.reject(this.jsError(asBackendError(error)))),
    ).finally(() => { this.hostIO-- })
    return deferred.promise
  }

  // complete settles a host promise in a fresh slice with no current
  // execution; reactions resume with the execution they were registered in.
  // A completion for an ended execution always rejects.
  private complete(exec: BackendExecution, deferred: ReturnType<Helpers['deferred']>, settle: () => void) {
    if (this.state !== 'running') return
    this.slice(null, this.limits.sliceBudgetMs, () => {
      if (!exec.alive()) deferred.reject(this.jsError(new BackendError('SESSION_EXPIRED', 'execution has ended')))
      else settle()
    })
    this.afterTurn()
  }

  private jsError(error: BackendError) {
    return this.helpers.error(error.code, error.message, error.details === undefined ? undefined : JSON.stringify(error.details))
  }

  private fields(source: unknown, names: string[], into: Record<string, unknown> = {}) {
    for (const name of names) {
      const value = this.helpers.get(source, name)
      if (value !== undefined) into[name] = value
    }
    return into
  }

  private natives() {
    const named = (op: string, names: string[]) => (...args: unknown[]) => this.hostOp(op, () => {
      const value: Record<string, unknown> = {}
      names.forEach((name, index) => { if (args[index] !== undefined) value[name] = args[index] })
      return value
    })
    const log = (level: string) => (...args: unknown[]) => {
      this.host.log(this.current(), level, truncateBytes(args.map((arg) => this.helpers.text(arg)).join(' '), this.limits.maxLogBytes))
    }
    return {
      requireInit: () => this.requireInit(),
      rpcHandle: (name: unknown, fn: unknown) => {
        this.requireInit()
        const handler = this.requireFunction(fn)
        const key = String(name)
        if (!RPC_NAME.test(key)) this.throwError(new BackendError('INVALID_PARAMS', 'invalid rpc method name'))
        if (this.handlers.rpc.has(key)) this.throwError(new BackendError('INVALID_PARAMS', `rpc method ${key} is already registered`))
        if (this.handlers.rpc.size >= 128) this.throwError(new BackendError('QUOTA_EXCEEDED', 'too many rpc methods'))
        this.handlers.rpc.set(key, handler)
      },
      eventsOn: (topic: unknown, fn: unknown) => {
        this.requireInit()
        const handler = this.requireFunction(fn)
        const key = String(topic)
        if (!TOPIC.test(key)) this.throwError(new BackendError('INVALID_PARAMS', 'invalid event topic'))
        const list = this.handlers.events.get(key) || []
        if (!this.handlers.events.has(key) && this.handlers.events.size >= 64) this.throwError(new BackendError('QUOTA_EXCEEDED', 'too many event topics'))
        if (list.length >= 8) this.throwError(new BackendError('QUOTA_EXCEEDED', `too many handlers for ${key}`))
        list.push(handler)
        this.handlers.events.set(key, list)
      },
      eventsPublish: named('events.publish', ['topic', 'payload']),
      eventsPublishChannel: named('events.publishChannel', ['topic', 'payload']),
      eventsPublishTo: named('events.publishTo', ['userId', 'topic', 'payload']),
      permissionsGet: named('permissions.getCurrent', []),
      membersOnline: named('members.listOnline', []),
      capabilitiesList: named('capabilities.list', []),
      storageGet: named('storage.get', ['key']),
      storageSet: (key: unknown, value: unknown, options: unknown) => this.hostOp('storage.set', () => this.fields(options, ['ifRevision', 'expiresAt'], { key, value })),
      storageDelete: (key: unknown, options: unknown) => this.hostOp('storage.delete', () => this.fields(options, ['ifRevision'], { key })),
      storageList: (options: unknown) => this.hostOp('storage.list', () => this.fields(options, ['prefix', 'cursor', 'limit'])),
      storageSnapshot: named('storage.snapshot', []),
      configGet: named('config.get', ['key']),
      secretsGet: named('secrets.get', ['key']),
      messagesSend: (input: unknown) => this.hostOp('messages.send', () => this.fields(input, ['text', 'replyTo', 'identityId', 'identityVariantId', 'icMode'])),
      netFetch: (url: unknown, options: unknown) => this.hostOp('net.fetch', () => this.fields(options, ['method', 'headers', 'body', 'json', 'timeoutMs'], { url })),
      connectWebSocket: (url: unknown, options: unknown) => this.connectSocket(url, options),
      channelGet: named('channel.get', []),
      externalRest: (method: unknown, path: unknown, fn: unknown) => {
        this.requireInit()
        const verb = String(method).toUpperCase()
        const route = String(path)
        const handler = this.requireFunction(fn)
        if (!REST_METHODS.has(verb) || !validRoutePath(route)) this.throwError(new BackendError('INVALID_PARAMS', 'invalid external route'))
        const key = `${verb} ${route}`
        if (this.handlers.rest.has(key)) this.throwError(new BackendError('INVALID_PARAMS', `external route ${verb} ${route} is already registered`))
        if (this.handlers.rest.size >= 64) this.throwError(new BackendError('QUOTA_EXCEEDED', 'too many external routes'))
        this.handlers.rest.set(key, handler)
      },
      externalWs: (path: unknown, options: unknown) => {
        this.requireInit()
        const route = String(path)
        if (options === null || typeof options !== 'object' || !validRoutePath(route)) this.throwError(new BackendError('INVALID_PARAMS', 'invalid external websocket route'))
        if (this.handlers.ws.has(route)) this.throwError(new BackendError('INVALID_PARAMS', `external websocket ${route} is already registered`))
        if (this.handlers.ws.size >= 16) this.throwError(new BackendError('QUOTA_EXCEEDED', 'too many external websocket routes'))
        const pick = (name: string) => { const value = this.helpers.get(options, name); return typeof value === 'function' ? value : undefined }
        const handlers: WsHandlers = { open: pick('onOpen'), message: pick('onMessage'), close: pick('onClose') }
        if (!handlers.message) this.throwError(new BackendError('INVALID_PARAMS', 'external websocket requires onMessage'))
        this.handlers.ws.set(route, handlers)
      },
      onStart: (fn: unknown) => {
        this.requireInit()
        if (this.handlers.start) this.throwError(new BackendError('INVALID_PARAMS', 'onStart is already registered'))
        this.handlers.start = this.requireFunction(fn)
      },
      currentContext: () => this.makeContext(this.current()),
      setTimeout: (fn: unknown, delay: unknown, ...args: unknown[]) => this.setTimer(fn, delay, args, false),
      setInterval: (fn: unknown, delay: unknown, ...args: unknown[]) => this.setTimer(fn, delay, args, true),
      clearTimer: (id: unknown) => this.clearTimer(id),
      log: log('log'), info: log('info'), warn: log('warn'), error: log('error'), debug: log('debug'),
    }
  }

  private freezeRegistrations() {
    const rest = [...this.handlers.rest.keys()].map((key) => { const [method, path] = key.split(' '); return { method, path } })
    rest.sort((a, b) => (a.path !== b.path ? (a.path < b.path ? -1 : 1) : a.method < b.method ? -1 : a.method > b.method ? 1 : 0))
    this.registrations = Object.freeze({
      rpc: [...this.handlers.rpc.keys()].sort(),
      events: [...this.handlers.events.keys()].sort(),
      externalRest: rest,
      externalWs: [...this.handlers.ws.keys()].sort(),
      onStart: !!this.handlers.start,
    })
  }

  // ---- timers ----

  private toInteger(value: unknown) {
    const number = Math.trunc(Number(value))
    return Number.isFinite(number) ? number : 0
  }

  private setTimer(fn: unknown, delay: unknown, args: unknown[], repeat: boolean) {
    if (this.initializing) this.throwError(new BackendError('NOT_SUPPORTED', 'timers cannot start during module initialization'))
    if (typeof fn !== 'function') this.throwError(new BackendError('INVALID_PARAMS', 'timer callback must be a function'))
    if (this.timers.size >= this.limits.maxTimers) this.throwError(new BackendError('RUNTIME_BUSY', 'too many timers'))
    const ms = Math.min(24 * 3600 * 1000, Math.max(repeat ? 10 : 1, this.toInteger(delay)))
    const id = ++this.nextTimer
    const item: JsTimer = { id, fn, args, interval: repeat ? ms : 0, timer: null, running: false, again: false }
    item.timer = setTimeout(() => this.fireTimer(id), ms)
    this.timers.set(id, item)
    return id
  }

  private clearTimer(value: unknown) {
    const id = this.toInteger(value)
    const item = this.timers.get(id)
    if (item) {
      if (item.timer) clearTimeout(item.timer)
      this.timers.delete(id)
    }
  }

  // fireTimer runs a callback as a new background execution. It never
  // inherits the identity of the execution that created the timer; an
  // interval whose previous tick is pending coalesces into one rerun.
  private fireTimer(id: number) {
    const item = this.timers.get(id)
    if (!item || this.state !== 'running') return
    if (item.interval > 0) {
      item.timer = setTimeout(() => this.fireTimer(id), item.interval)
      if (item.running) { item.again = true; return }
    } else this.timers.delete(id)
    if (this.pendingFull()) {
      if (item.interval > 0) item.again = true
      else {
        this.timers.set(id, item)
        item.timer = setTimeout(() => this.fireTimer(id), 10)
      }
      return
    }
    item.running = true
    const exec = this.newExecution('background', 'timer', '', this.backgroundChannel(), '', Date.now() + this.limits.callTimeoutMs)
    this.runHandler(exec, item.fn, () => item.args, {
      onSettle: () => {
        item.running = false
        if (item.again) {
          item.again = false
          if (this.timers.has(id)) setImmediate(() => this.fireTimer(id))
        }
      },
    })
    this.afterTurn()
  }

  // ---- outbound sockets ----

  private connectSocket(url: unknown, options: unknown) {
    const exec = this.current()
    if (this.initializing) return this.rejected(new BackendError('NOT_SUPPORTED', 'network is unavailable during module initialization'))
    if (!exec) return this.rejected(new BackendError('CONTEXT_CHANGED', 'no active execution'))
    if (!exec.alive()) return this.rejected(new BackendError('SESSION_EXPIRED', 'execution has ended'))
    if (this.sockets.size >= this.limits.maxSockets) return this.rejected(new BackendError('RUNTIME_BUSY', 'too many sockets'))
    const onMessage = this.helpers.get(options, 'onMessage')
    const onClose = this.helpers.get(options, 'onClose')
    const json = this.toJSON(this.fields(options, ['protocols', 'headers'], { url }))
    if (json.error) return this.rejected(json.error)
    if (this.hostIO >= this.limits.maxHostIO) return this.rejected(new BackendError('RUNTIME_BUSY', 'too many host operations'))
    const id = ++this.nextSocket
    const item: JsSocket = { id, socket: null, onMessage: typeof onMessage === 'function' ? onMessage : undefined, onClose: typeof onClose === 'function' ? onClose : undefined, backlog: [], closed: false, queued: 0 }
    this.sockets.set(id, item)
    const deferred = this.helpers.deferred()
    const deliver = (event: BackendSocketEvent) => this.deliverSocket(id, event)
    this.hostIO++
    const connect = this.host.connect
      ? Promise.resolve().then(() => this.host.connect!(exec, JSON.parse(json.raw!), deliver))
      : Promise.reject(new BackendError('NOT_SUPPORTED', 'net.connectWebSocket is not available'))
    connect.then((socket) => {
      if (!this.sockets.has(id) || this.state !== 'running') { socket.close(1001, 'runtime stopped'); return }
      item.socket = socket
      this.slice(null, this.limits.sliceBudgetMs, () => {
        if (!exec.alive()) {
          item.closed = true
          socket.close(1000, 'execution ended')
          this.sockets.delete(id)
          deferred.reject(this.jsError(new BackendError('SESSION_EXPIRED', 'execution has ended')))
          return
        }
        deferred.resolve(this.socketHandle(item))
      })
      const backlog = item.backlog
      item.backlog = []
      backlog.forEach((event) => this.socketEvent(item, event))
      this.afterTurn()
    }, (error) => {
      this.sockets.delete(id)
      if (this.state !== 'running') return
      this.slice(null, this.limits.sliceBudgetMs, () => deferred.reject(this.jsError(asBackendError(error))))
      this.afterTurn()
    }).finally(() => { this.hostIO-- })
    return deferred.promise
  }

  private deliverSocket(id: number, event: BackendSocketEvent) {
    const item = this.sockets.get(id)
    if (!item || this.state !== 'running') return
    if (event.type === 'message' && item.queued >= this.limits.socketQueue) {
      if (!item.closed && item.socket) {
        item.closed = true
        item.socket.close(1008, 'receive queue overflow')
      }
      return
    }
    item.queued++
    setImmediate(() => {
      item.queued--
      if (!item.socket) { item.backlog.push(event); return }
      this.socketEvent(item, event)
      this.afterTurn()
    })
  }

  private socketHandle(item: JsSocket) {
    return this.helpers.handle(JSON.stringify({ id: item.id }), {
      send: (data: unknown) => {
        const exec = this.current()
        if (item.closed || !item.socket || !exec || !exec.alive()) return this.rejected(new BackendError('SESSION_EXPIRED', 'socket or execution is closed'))
        const text = this.helpers.text(data)
        if (byteLength(text) > this.limits.maxPayloadBytes) return this.rejected(new BackendError('PAYLOAD_TOO_LARGE', `frame exceeds ${this.limits.maxPayloadBytes} bytes`))
        if (this.hostIO >= this.limits.maxHostIO) return this.rejected(new BackendError('RUNTIME_BUSY', 'too many host operations'))
        const deferred = this.helpers.deferred()
        this.hostIO++
        const socket = item.socket
        Promise.resolve().then(() => socket.send(text)).then(
          () => this.complete(exec, deferred, () => deferred.resolve(null)),
          (error) => this.complete(exec, deferred, () => deferred.reject(this.jsError(asBackendError(error)))),
        ).finally(() => { this.hostIO-- })
        return deferred.promise
      },
      close: (code: unknown, reason: unknown) => {
        if (!item.closed && item.socket) {
          item.closed = true
          item.socket.close(this.toInteger(code) || 1000, reason === undefined ? '' : truncateBytes(this.helpers.text(reason), 120))
        }
      },
    })
  }

  // socketEvent turns each inbound frame into a new background execution.
  private socketEvent(item: JsSocket, event: BackendSocketEvent) {
    if (!this.sockets.has(item.id) || this.state !== 'running') return
    let fn: Handler | undefined
    let arg: () => unknown
    if (event.type === 'message') {
      if (item.closed) return
      fn = item.onMessage
      arg = () => event.data ?? ''
    } else if (event.type === 'close') {
      this.sockets.delete(item.id)
      item.closed = true
      fn = item.onClose
      arg = () => this.helpers.parse(JSON.stringify({ code: event.code || 0, reason: event.reason || '' }))
    } else return
    if (!fn) return
    if (this.pendingFull()) { this.host.log(null, 'warn', 'socket event dropped: runtime busy'); return }
    const exec = this.newExecution('background', 'socket', '', this.backgroundChannel(), '', Date.now() + this.limits.callTimeoutMs)
    this.runHandler(exec, fn, () => [this.makeContext(exec), arg()], {})
  }

  // externalConnection exposes send/close for one gateway WebSocket.
  private externalConnection(input: unknown) {
    const raw = this.helpers.get(input, 'connectionId')
    const connectionId = raw === undefined ? '' : this.helpers.text(raw)
    return this.helpers.handle(JSON.stringify({ id: connectionId }), {
      send: (data: unknown) => this.hostOp('external.ws.send', () => ({ connectionId, data })),
      close: (code: unknown, reason: unknown) => this.hostOp('external.ws.close', () => ({ connectionId, code, reason })),
    })
  }

  // ---- shutdown ----

  private closedError() { return this.closeError || new BackendError('CONTEXT_CHANGED', 'runtime stopped') }

  private shutdown(cause: BackendError, state: RuntimeState) {
    if (this.state === 'stopped' || this.state === 'faulted') return
    this.state = state
    this.closeError = cause
    for (const [exec, item] of [...this.pending]) this.finish(exec, undefined, cause, item)
    for (const item of this.timers.values()) if (item.timer) clearTimeout(item.timer)
    this.timers.clear()
    for (const item of this.sockets.values()) item.socket?.close(1001, 'runtime stopped')
    this.sockets.clear()
    this.closeListeners.forEach((listener) => listener(cause))
  }
}

// validateBackend instantiates source against a host that rejects every
// call and returns its registrations, like channelapp.Validate.
export const validateBackend = (source: string, limits?: Partial<BackendLimits>): BackendRegistrations => {
  const runtime = new NodeBackendRuntime(source, {
    call: () => { throw new BackendError('NOT_SUPPORTED', 'validation host') },
    log: () => undefined,
  }, { id: 'validate', appId: '', scope: 'channel', worldId: '', generation: '' }, { limits, skipStart: true })
  const registrations = runtime.registrations
  runtime.close()
  return registrations
}

// ---- in-memory host ----

export interface MemoryBackendMessage { executionId: string; userId: string; channelId: string; text: string; identityId?: string; icMode?: string; clientId: string }

const MEMORY_OP_CAPABILITY: Record<string, string> = {
  'events.publishChannel': 'events.publish', 'events.publishTo': 'events.publish',
  'permissions.getCurrent': 'permissions.read', 'members.listOnline': 'members.read',
  'storage.get': 'storage.read', 'storage.list': 'storage.read', 'storage.snapshot': 'storage.read',
  'storage.set': 'storage.write', 'storage.delete': 'storage.write',
  'events.publish': 'events.publish', 'secrets.get': 'secrets.read', 'messages.send': 'messages.send', 'net.fetch': 'net.fetch',
  'external.ws.send': 'external.ws', 'external.ws.close': 'external.ws',
}

// MemoryBackendFrame records external.ws.send / external.ws.close; close is
// set for a close (mirrors channelapp.MemoryFrame).
export type MemoryBackendFrame = { connectionId: string; data?: string; close?: number }
export const EXTERNAL_FRAME_BYTES = 64 * 1024

// MemoryBackendHost mirrors channelapp.MemoryHost: storage CAS, capability
// checks, foreground-only messages and revocable leases. It backs the
// Node/Goja parity fixtures and unit tests.
export class MemoryBackendHost implements BackendHost {
  readonly docs = new Map<string, { value: string; revision: number }>()
  readonly revoked = new Set<string>()
  config: Record<string, unknown> = {}
  secrets: Record<string, string> = {}
  capabilities: Set<string> | null = null
  readonly messages: MemoryBackendMessage[] = []
  readonly events: Array<{ topic: string; payload: unknown; channelId?: string; userId?: string }> = []
  readonly frames: MemoryBackendFrame[] = []
  readonly logs: string[] = []
  calls = 0

  revokeLease(lease: string) { this.revoked.add(lease) }

  log(_exec: BackendExecution | null, level: string, message: string) {
    if (this.logs.length < 1000) this.logs.push(`${level}: ${message}`)
  }

  call(exec: BackendExecution, op: string, args: unknown): unknown {
    if (!exec.alive()) throw new BackendError('SESSION_EXPIRED', 'execution has ended')
    this.calls++
    const info = exec.info
    if (op === 'messages.send' && info.kind !== 'foreground') throw new BackendError('USER_CONTEXT_REQUIRED', 'messages.send requires a foreground execution')
    const capability = MEMORY_OP_CAPABILITY[op]
    if (capability && this.capabilities && !this.capabilities.has(capability)) throw new BackendError('CAPABILITY_DENIED', `${capability} is not approved`)
    if (args !== undefined && (args === null || typeof args !== 'object' || Array.isArray(args))) throw new BackendError('INVALID_PARAMS', 'arguments must be an object')
    const input = (args || {}) as Record<string, unknown>
    const text = (name: string) => (typeof input[name] === 'string' ? input[name] as string : '')
    const revision = (name: string) => {
      const value = input[name]
      if (value === undefined || value === null) return undefined
      if (typeof value !== 'number' || !Number.isInteger(value) || value < 0) throw new BackendError('INVALID_PARAMS', `${name} must be a non-negative integer`)
      return value
    }
    const conflict = (current: number) => new BackendError('REVISION_CONFLICT', `currentRevision=${current}`, { currentRevision: current })
    const item = (key: string) => { const doc = this.docs.get(key)!; return { key, value: JSON.parse(doc.value), revision: doc.revision } }
    switch (op) {
      case 'storage.get': return this.docs.has(text('key')) ? item(text('key')) : null
      case 'storage.set': {
        const key = text('key')
        if (!key || key.length > 128) throw new BackendError('INVALID_PARAMS', 'key must be 1-128 characters')
        if (!('value' in input)) throw new BackendError('INVALID_PARAMS', 'value is required')
        const expected = revision('ifRevision')
        const current = this.docs.get(key)?.revision || 0
        if (expected !== undefined && expected !== current) throw conflict(current)
        this.docs.set(key, { value: JSON.stringify(input.value), revision: current + 1 })
        return item(key)
      }
      case 'storage.delete': {
        const key = text('key')
        const expected = revision('ifRevision')
        const current = this.docs.get(key)?.revision || 0
        if (expected !== undefined && expected !== current) throw conflict(current)
        const deleted = this.docs.delete(key)
        return { key, deleted }
      }
      case 'storage.list':
      case 'storage.snapshot': {
        const prefix = text('prefix')
        const items = [...this.docs.keys()].filter((key) => key.startsWith(prefix)).sort().map(item)
        return op === 'storage.snapshot' ? { documents: items } : { items }
      }
      case 'capabilities.list': return [...(this.capabilities || [])].sort()
      case 'permissions.getCurrent':
      case 'members.listOnline':
        if (info.kind !== 'foreground' || !info.userId) throw new BackendError('USER_CONTEXT_REQUIRED')
        if (this.revoked.has(info.lease || '')) throw new BackendError('SESSION_EXPIRED')
        if (op === 'members.listOnline') return { items: [], truncated: false }
        return info.permissions || { worldRole: '', canManageWorld: false, canManageChannel: false, canSendMessage: false }
      case 'events.publishChannel':
      case 'events.publishTo':
      case 'events.publish': {
        const topic = text('topic')
        if (!TOPIC.test(topic)) throw new BackendError('INVALID_PARAMS', 'invalid topic')
        if (op !== 'events.publish') {
          if (!info.channelId) throw new BackendError('CHANNEL_CONTEXT_REQUIRED')
          const userId = op === 'events.publishTo' ? text('userId') : undefined
          if (userId !== undefined && (!userId || byteLength(userId) > 100)) throw new BackendError('INVALID_PARAMS')
          this.events.push({ topic, payload: input.payload ?? null, channelId: info.channelId, userId })
          return { eventId: `event-${this.events.length}` }
        }
        this.events.push({ topic, payload: input.payload ?? null })
        return { published: true }
      }
      case 'config.get': {
        const key = text('key')
        if (!key) return this.config
        return key in this.config ? this.config[key] : null
      }
      case 'secrets.get': return text('key') in this.secrets ? this.secrets[text('key')] : null
      case 'channel.get':
        if (!info.channelId) throw new BackendError('CHANNEL_CONTEXT_REQUIRED', 'this execution has no channel')
        return { id: info.channelId }
      case 'messages.send': {
        if (!info.userId || !info.lease || this.revoked.has(info.lease)) throw new BackendError('SESSION_EXPIRED', 'foreground session is no longer valid')
        const message = text('text')
        if (!message.trim()) throw new BackendError('INVALID_PARAMS', 'text is required')
        const icMode = text('icMode')
        if (icMode && icMode !== 'ic' && icMode !== 'ooc') throw new BackendError('INVALID_PARAMS', 'icMode must be ic or ooc')
        const record: MemoryBackendMessage = {
          executionId: info.id, userId: info.userId, channelId: info.channelId || '', text: message,
          ...(text('identityId') ? { identityId: text('identityId') } : {}), ...(icMode ? { icMode } : {}),
          clientId: `channel_app:test:${info.id}:${exec.nextActionSeq()}`,
        }
        this.messages.push(record)
        return { userId: record.userId, channelId: record.channelId, text: record.text }
      }
      case 'external.ws.send':
      case 'external.ws.close': {
        const connectionId = text('connectionId')
        if (!connectionId) throw new BackendError('NOT_FOUND', 'external connection is closed')
        if (op === 'external.ws.close') {
          const code = input.code ?? 1000
          if (typeof code !== 'number' || !Number.isInteger(code) || (code !== 1000 && (code < 4000 || code > 4999))) throw new BackendError('INVALID_PARAMS', 'close code must be 1000 or 4000-4999')
          this.frames.push({ connectionId, close: code })
          return null
        }
        if (typeof input.data !== 'string') throw new BackendError('INVALID_PARAMS', 'send data must be a string')
        if (Buffer.byteLength(input.data) > EXTERNAL_FRAME_BYTES) throw new BackendError('PAYLOAD_TOO_LARGE', `frame exceeds ${EXTERNAL_FRAME_BYTES} bytes`)
        this.frames.push({ connectionId, data: input.data })
        return null
      }
    }
    throw new BackendError('NOT_SUPPORTED', `${op} is not available in the memory host`)
  }
}
