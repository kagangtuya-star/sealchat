/**
 * One requestAnimationFrame loop for every canvas overlay on the page.
 *
 * - Each task declares its own frame rate (fog/lighting run slower than particles).
 * - The loop stops while the document is hidden and resumes with a clamped delta.
 * - An adaptive quality governor watches script cost and frame interval and scales
 *   particle budgets down (and back up) so stacked effects stay responsive.
 */

export interface FrameTask {
  fps: number
  capped?: boolean
  run(dt: number, now: number): void
}

interface TaskState {
  task: FrameTask
  last: number
}

const MAX_DT = 0.1
const MIN_QUALITY = 0.35
const SAMPLE_COUNT = 240

const detectConstrained = () => {
  if (typeof window === 'undefined') return false
  try {
    const coarse = window.matchMedia?.('(pointer: coarse)').matches === true
    const small = Math.min(window.screen?.width || 1920, window.screen?.height || 1080) < 600
    return coarse || small
  } catch {
    return false
  }
}

class FrameScheduler {
  readonly constrained = detectConstrained()
  private readonly tasks = new Map<FrameTask, TaskState>()
  private handle = 0
  private running = false
  private listening = false
  private previousFrame = 0
  private previousTick = 0
  private workEma = 0
  private intervalEma = 16.7
  private overBudgetSeconds = 0
  private underBudgetSeconds = 0
  private currentQuality: number
  private readonly workSamples = new Float32Array(SAMPLE_COUNT)
  private sampleIndex = 0
  private sampleTotal = 0

  constructor() {
    const cores = typeof navigator !== 'undefined' ? navigator.hardwareConcurrency || 8 : 8
    this.currentQuality = this.constrained ? 0.6 : cores <= 4 ? 0.8 : 1
  }

  quality() {
    return this.currentQuality
  }

  add(task: FrameTask) {
    this.tasks.set(task, { task, last: -1 })
    this.listen()
    this.start()
  }

  remove(task: FrameTask) {
    this.tasks.delete(task)
    if (!this.tasks.size) this.stop()
  }

  private listen() {
    if (this.listening || typeof document === 'undefined') return
    this.listening = true
    document.addEventListener('visibilitychange', () => {
      if (document.hidden) this.stop()
      else this.start()
    })
  }

  private start() {
    if (this.running || !this.tasks.size) return
    if (typeof document !== 'undefined' && document.hidden) return
    this.running = true
    this.previousFrame = 0
    this.previousTick = 0
    for (const state of this.tasks.values()) state.last = -1
    this.handle = requestAnimationFrame(this.loop)
  }

  private stop() {
    if (!this.running) return
    this.running = false
    cancelAnimationFrame(this.handle)
  }

  private readonly loop = (now: number) => {
    if (!this.running) return
    const started = performance.now()
    let ran = 0
    let capped = false
    for (const state of this.tasks.values()) {
      const fps = state.task.fps
      if (fps <= 0) continue
      if (state.task.capped) capped = true
      if (state.last < 0) {
        state.last = now
        state.task.run(0, now)
        ran += 1
        continue
      }
      const elapsed = now - state.last
      // Allow a few ms of jitter so a 30 fps task does not slip to 20 fps on a 60 Hz display.
      if (elapsed < 1000 / fps - 4) continue
      state.last = now
      state.task.run(Math.min(MAX_DT, elapsed / 1000), now)
      ran += 1
    }
    // A budgeted screen may deliberately draw only every second or third tick.
    // Count that time for hysteresis, but not as browser frame lag.
    if (ran) this.govern(performance.now() - started, now, capped && this.previousTick ? now - this.previousTick : undefined)
    this.previousTick = now
    this.handle = requestAnimationFrame(this.loop)
  }

  private govern(work: number, now: number, tickInterval?: number) {
    const interval = this.previousFrame ? now - this.previousFrame : 16.7
    this.previousFrame = now
    if (interval > 250) return
    this.workSamples[this.sampleIndex] = work
    this.sampleIndex = (this.sampleIndex + 1) % SAMPLE_COUNT
    this.sampleTotal = Math.min(SAMPLE_COUNT, this.sampleTotal + 1)
    this.workEma += (work - this.workEma) * 0.08
    this.intervalEma += ((tickInterval ?? interval) - this.intervalEma) * 0.05
    const seconds = interval / 1000
    // A slow frame interval only counts against our budget when our own script work is
    // a meaningful share of it; otherwise the page or display is the bottleneck (or the
    // browser caps rAF, e.g. power saving) and cutting particles would not help.
    const overloaded = this.workEma > 9 || (this.intervalEma > 26 && this.workEma > 3)
    const relaxed = this.workEma < 4.5 && (this.intervalEma < 19 || this.workEma < 1.5)
    if (overloaded) {
      this.overBudgetSeconds += seconds
      this.underBudgetSeconds = 0
      if (this.overBudgetSeconds > 1.2) {
        this.currentQuality = Math.max(MIN_QUALITY, this.currentQuality * 0.85)
        this.overBudgetSeconds = 0
      }
    } else if (relaxed) {
      this.underBudgetSeconds += seconds
      this.overBudgetSeconds = 0
      const ceiling = this.constrained ? 0.75 : 1
      if (this.underBudgetSeconds > 4 && this.currentQuality < ceiling) {
        this.currentQuality = Math.min(ceiling, this.currentQuality * 1.06)
        this.underBudgetSeconds = 0
      }
    } else {
      this.overBudgetSeconds = Math.max(0, this.overBudgetSeconds - seconds)
    }
  }

  /** Diagnostics for manual performance checks. */
  stats() {
    const sorted = Array.from(this.workSamples.subarray(0, this.sampleTotal)).sort((a, b) => a - b)
    const percentile = (p: number) => (sorted.length ? Number(sorted[Math.min(sorted.length - 1, Math.floor(sorted.length * p))].toFixed(3)) : 0)
    return {
      tasks: this.tasks.size,
      running: this.running,
      workMs: Number(this.workEma.toFixed(3)),
      workP50: percentile(0.5),
      workP95: percentile(0.95),
      workMax: percentile(1),
      intervalMs: Number(this.intervalEma.toFixed(2)),
      quality: Number(this.currentQuality.toFixed(3)),
      constrained: this.constrained,
    }
  }
}

export const frameScheduler = new FrameScheduler()
