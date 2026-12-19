/**
 * Internal contracts of the Canvas 2D scene overlay engine.
 *
 * Effect definitions only produce plain JSON configs (`{ program, ...params }`).
 * The engine is lazy-loaded by the `canvas` renderer and maps `program` to one of the
 * programs below. A program owns its simulation state and draws into one canvas.
 */

export type CanvasProgramConfig = Record<string, unknown> & { program: string }

export interface CanvasSurface {
  /** Backing-store size in device pixels. */
  width: number
  height: number
  /** Layout size in CSS pixels. */
  cssWidth: number
  cssHeight: number
  /** Backing pixels per CSS pixel (already includes DPR cap and program resolution). */
  pixelRatio: number
  /**
   * Backing pixels per reference unit. Programs author sizes and speeds against a
   * 1280x720 reference stage; multiplying by `unit` keeps the look resolution independent.
   */
  unit: number
}

export interface CanvasProgramEnv {
  /** Theater-level effective reduced-motion decision. */
  reducedMotion: boolean
  /** System `prefers-reduced-motion`; used to soften flashes even when motion is forced on. */
  systemReducedMotion: boolean
  /** True on coarse-pointer / small devices. */
  constrained: boolean
  /** Adaptive quality in [0.35, 1]; scales particle budgets. */
  quality(): number
}

export interface CanvasProgramInstance {
  /** Backing resolution relative to the DPR-capped CSS size (lighting/fog render at low res). */
  readonly resolution: number
  /** Target frames per second. 0 means static: only drawn after resize/update. */
  readonly fps: number
  resize(surface: CanvasSurface): void
  update(config: CanvasProgramConfig): void
  /** Advance the simulation by `dt` seconds and render the current state. */
  frame(ctx: CanvasRenderingContext2D, dt: number, time: number): void
  destroy?(): void
}

export interface CanvasProgram {
  create(config: CanvasProgramConfig, env: CanvasProgramEnv): CanvasProgramInstance
}
