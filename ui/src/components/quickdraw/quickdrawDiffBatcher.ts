import { composeDiff, isDiffEmpty, type Diff } from '@quickdrawjs/core'

/**
 * Coalesces high-frequency user diffs (one per pointer move) into one diff per
 * window. `take()` lets a sync layer drain the batch synchronously, for
 * example before it rebases remote changes onto local work.
 */
export class QuickdrawDiffBatcher {
  private pendingDiff: Diff | null = null
  private timer: ReturnType<typeof setTimeout> | null = null

  constructor(private readonly emit: (diff: Diff) => void, private readonly delay = 50) {}

  get hasPending(): boolean {
    return this.pendingDiff !== null
  }

  push(diff: Diff): void {
    this.pendingDiff = this.pendingDiff ? composeDiff(this.pendingDiff, diff) : diff
    if (!this.timer) this.timer = setTimeout(() => this.flush(), this.delay)
  }

  take(): Diff | null {
    if (this.timer) clearTimeout(this.timer)
    this.timer = null
    const diff = this.pendingDiff
    this.pendingDiff = null
    return diff && !isDiffEmpty(diff) ? diff : null
  }

  flush(): void {
    const diff = this.take()
    if (diff) this.emit(diff)
  }

  /** Drop without emitting; used when the owning surface is torn down. */
  cancel(): void {
    if (this.timer) clearTimeout(this.timer)
    this.timer = null
    this.pendingDiff = null
  }
}
