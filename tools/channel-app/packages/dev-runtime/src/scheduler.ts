// Delivery scheduler and virtual clock. Every message between the simulated
// gateway, host and SDK goes through here so tests can inject per-client
// latency, loss, duplication and late responses deterministically (seeded
// RNG, manual clock) and wait with flush() instead of sleeping.

export interface Clock {
  now(): number
}

export const createSeededRandom = (seed: number) => {
  let state = seed >>> 0
  return () => {
    state = (state + 0x6d2b79f5) >>> 0
    let t = state
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

// Per-client fault injection. Losses and duplicates only affect gateway
// notifications (server -> host); request/response pairs can be delayed.
export interface ClientFaults {
  latencyMs: number
  jitterMs: number
  dropNotifications: number
  duplicateNotifications: number
  responseDelayMs: Record<string, number>
}

export const defaultFaults = (): ClientFaults => ({ latencyMs: 0, jitterMs: 0, dropNotifications: 0, duplicateNotifications: 0, responseDelayMs: {} })

interface Task {
  due: number
  order: number
  run: () => void
}

export type ClockMode = 'manual' | 'real'

export class Scheduler implements Clock {
  readonly mode: ClockMode
  readonly random: () => number
  private current: number
  private order = 0
  private queue: Task[] = []
  private timer: ReturnType<typeof setTimeout> | null = null
  private readonly startedAt = Date.now()
  private idleWaiters: Array<() => void> = []
  onTick?: () => void

  constructor(options: { seed?: number; clock?: ClockMode; start?: number } = {}) {
    this.mode = options.clock || 'manual'
    this.random = createSeededRandom(options.seed ?? 1)
    this.current = options.start ?? 1_700_000_000_000
  }

  now() {
    return this.mode === 'real' ? this.current + (Date.now() - this.startedAt) : this.current
  }

  // advance moves the manual clock and runs everything due, TTL included.
  async advance(ms: number) {
    if (this.mode !== 'manual') throw new Error('advance() needs clock: manual')
    const target = this.current + ms
    await this.drain(target)
    this.current = Math.max(this.current, target)
    this.onTick?.()
    await this.drain(this.current)
  }

  schedule(delayMs: number, run: () => void) {
    this.queue.push({ due: this.now() + Math.max(0, delayMs), order: this.order++, run })
    this.queue.sort((a, b) => a.due - b.due || a.order - b.order)
    if (this.mode === 'real') this.arm()
  }

  delay(faults: ClientFaults) {
    return faults.latencyMs + (faults.jitterMs > 0 ? Math.floor(this.random() * faults.jitterMs) : 0)
  }

  pending() {
    return this.queue.length
  }

  private arm() {
    if (this.timer || !this.queue.length) return
    const wait = Math.max(0, this.queue[0].due - this.now())
    this.timer = setTimeout(() => {
      this.timer = null
      void this.drain(this.now()).then(() => this.arm())
    }, wait)
  }

  private async drain(until: number) {
    for (;;) {
      await settle()
      const task = this.queue[0]
      if (!task || task.due > until) break
      this.queue.shift()
      if (this.mode === 'manual' && task.due > this.current) this.current = task.due
      task.run()
    }
    if (!this.queue.length) this.idleWaiters.splice(0).forEach((resolve) => resolve())
  }

  // flush delivers every queued message, advancing the manual clock to each
  // message's due time, until nothing more is produced (resync requests,
  // responses and their follow-ups included).
  async flush(maxRounds = 10_000) {
    if (this.mode === 'real') {
      if (!this.queue.length) { await settle(); return }
      await new Promise<void>((resolve) => this.idleWaiters.push(resolve))
      return
    }
    for (let round = 0; round < maxRounds; round++) {
      await settle()
      if (!this.queue.length) return
      await this.drain(this.queue[this.queue.length - 1].due)
    }
    throw new Error('scheduler did not settle')
  }
}

// settle lets promise continuations (SDK handlers, awaits in tests) run.
export const settle = async () => {
  for (let i = 0; i < 8; i++) await Promise.resolve()
  await new Promise<void>((resolve) => setImmediate(resolve))
}
