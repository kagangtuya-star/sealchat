import type { SceneOverlayRenderContext, SceneOverlayRendererHandle } from '../scene-overlay-types'
import { clamp } from './canvas-math'
import { resetContext } from './canvas-population'
import { frameScheduler, type FrameTask } from './canvas-scheduler'
import type { CanvasProgramConfig, CanvasProgramEnv, CanvasProgramInstance, CanvasSurface } from './canvas-types'
import { getCanvasProgram } from './programs'

const REFERENCE_AREA = 1280 * 720

const normalizeConfig = (input: unknown): CanvasProgramConfig | null => {
  if (!input || typeof input !== 'object' || Array.isArray(input)) return null
  const value = input as Record<string, unknown>
  return typeof value.program === 'string' ? value as CanvasProgramConfig : null
}

const systemPrefersReducedMotion = () => {
  try {
    return window.matchMedia?.('(prefers-reduced-motion: reduce)').matches === true
  } catch {
    return false
  }
}

/**
 * Mount a canvas program into an overlay host. Handles sizing (ResizeObserver),
 * DPR/resolution caps, the shared frame loop, live config updates without
 * respawning, reduced motion (single still frame) and full teardown.
 */
export const mountCanvasProgram = (
  host: HTMLElement,
  initialConfig: unknown,
  context: SceneOverlayRenderContext,
): SceneOverlayRendererHandle => {
  const canvas = document.createElement('canvas')
  canvas.className = 'scene-overlay-canvas'
  Object.assign(canvas.style, {
    position: 'absolute',
    inset: '0',
    width: '100%',
    height: '100%',
    display: 'block',
    pointerEvents: 'none',
    opacity: '0',
    transition: context.reducedMotion ? 'none' : 'opacity 900ms ease-out',
  })
  host.append(canvas)
  const ctx = canvas.getContext('2d')
  if (!ctx) {
    canvas.remove()
    return { destroy() {} }
  }

  const env: CanvasProgramEnv = {
    reducedMotion: context.reducedMotion,
    systemReducedMotion: systemPrefersReducedMotion(),
    constrained: frameScheduler.constrained,
    quality: () => frameScheduler.quality() * (context.canvasBudget?.quality ?? 1),
  }

  let programId = ''
  let instance: CanvasProgramInstance | null = null
  let surface: CanvasSurface | null = null
  let time = 0
  let destroyed = false
  let scheduled = false

  const task: FrameTask = {
    fps: 0,
    capped: !!context.canvasBudget,
    run(dt) {
      if (!instance || !surface || surface.width < 2 || surface.height < 2) return
      time += dt
      resetContext(ctx)
      instance.frame(ctx, dt, time)
    },
  }

  const drawStill = () => {
    if (!instance || !surface || surface.width < 2 || surface.height < 2) return
    resetContext(ctx)
    instance.frame(ctx, 0, time)
  }

  const measure = () => {
    if (!instance || destroyed) return
    const cssWidth = host.clientWidth
    const cssHeight = host.clientHeight
    const dprCap = env.constrained ? 1 : 1.5
    const dpr = clamp(window.devicePixelRatio || 1, 0.5, dprCap)
    const budget = context.canvasBudget
    const pixelRatio = Math.min(dpr * instance.resolution,
      budget ? Math.sqrt(budget.pixels / Math.max(1, cssWidth * cssHeight)) : Infinity)
    const width = Math.max(1, Math.round(cssWidth * pixelRatio))
    const height = Math.max(1, Math.round(cssHeight * pixelRatio))
    if (surface && surface.width === width && surface.height === height && surface.cssWidth === cssWidth) return
    canvas.width = width
    canvas.height = height
    const stageScale = clamp(Math.sqrt((cssWidth * cssHeight) / REFERENCE_AREA), 0.45, 2.2)
    surface = { width, height, cssWidth, cssHeight, pixelRatio, unit: pixelRatio * stageScale }
    instance.resize(surface)
    if (!scheduled) drawStill()
  }

  const schedule = () => {
    task.fps = Math.min(instance?.fps ?? 0, context.canvasBudget?.fps ?? Infinity)
    const wantsLoop = task.fps > 0 && !env.reducedMotion
    if (wantsLoop && !scheduled) {
      frameScheduler.add(task)
      scheduled = true
    } else if (!wantsLoop && scheduled) {
      frameScheduler.remove(task)
      scheduled = false
    }
    if (!scheduled) drawStill()
  }

  const apply = (input: unknown) => {
    if (destroyed) return
    const config = normalizeConfig(input)
    const program = config ? getCanvasProgram(config.program) : undefined
    if (!config || !program) {
      instance?.destroy?.()
      instance = null
      programId = ''
      ctx.clearRect(0, 0, canvas.width, canvas.height)
      schedule()
      return
    }
    if (instance && programId === config.program) {
      const previousResolution = instance.resolution
      instance.update(config)
      if (instance.resolution !== previousResolution) surface = null
      measure()
    } else {
      instance?.destroy?.()
      programId = config.program
      instance = program.create(config, env)
      surface = null
      measure()
    }
    schedule()
  }

  apply(initialConfig)
  const observer = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(() => measure()) : null
  observer?.observe(host)
  const handleWindowResize = () => measure()
  if (!observer) window.addEventListener('resize', handleWindowResize)
  requestAnimationFrame(() => {
    if (!destroyed) canvas.style.opacity = '1'
  })

  return {
    update: apply,
    destroy() {
      destroyed = true
      if (scheduled) frameScheduler.remove(task)
      scheduled = false
      observer?.disconnect()
      if (!observer) window.removeEventListener('resize', handleWindowResize)
      instance?.destroy?.()
      instance = null
      // Release the backing store eagerly; some browsers keep it until GC otherwise.
      canvas.width = 0
      canvas.height = 0
      canvas.remove()
    },
  }
}

export const canvasOverlayStats = () => frameScheduler.stats()
