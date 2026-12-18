import {
  Editor,
  Store,
  hitShape,
  drawShape,
  pageBounds,
  type Camera,
  type Diff,
  type DiffSource,
  type EditorOptions,
  type ShapeRecord,
  type Snapshot,
  type Theme,
} from '@quickdrawjs/core'
import {
  QuickdrawCameraAdapter,
  type FitBoundsOptions,
} from './quickdraw-camera-adapter'

export interface QuickdrawAdapterOptions {
  resolveImage?: (src: string) => CanvasImageSource | undefined
  scaledSurface?: boolean
  theme?: 'light' | 'dark'
  grid?: 'none' | 'lines' | 'dots'
  /**
   * Render no paper: the canvas is cleared instead of filled, so the host page
   * shows through. Used by screen-space surfaces.
   */
  transparent?: boolean
  /**
   * A fixed render palette. Shared annotations must look identical for every
   * participant, so a fixed palette ignores later `setTheme` calls.
   */
  palette?: Theme
  /** Limits which shapes pointer hit-testing (select, erase, edit) can reach. */
  hitFilter?: (shape: ShapeRecord) => boolean
}

/** The version accepted by the Stage 2 Board document contract. */
export const QUICKDRAW_ENGINE_VERSION = '@quickdrawjs/core@0.2.0' as const

/**
 * SealChat's Editor specialisation for paper, colour and hit testing.
 */
class SealChatQuickdrawEditor extends Editor {
  transparentPaper = false
  fixedPalette: Theme | null = null
  hitFilter: ((shape: ShapeRecord) => boolean) | null = null

  constructor(options: EditorOptions & Pick<QuickdrawAdapterOptions, 'transparent' | 'palette' | 'hitFilter'>) {
    super(options)
    this.transparentPaper = options.transparent === true
    this.hitFilter = options.hitFilter || null
    if (options.palette) {
      this.fixedPalette = options.palette
      this.theme = options.palette
    }
    this.requestRender()
  }

  override setTheme(id: Parameters<Editor['setTheme']>[0]): void {
    if (this.fixedPalette) return
    super.setTheme(id)
  }

  override hitTest(px: number, py: number): ShapeRecord | null {
    const filter = this.hitFilter
    if (!filter) return super.hitTest(px, py)
    // Same tolerance and top-most-first order as Editor#hitTest, using the
    // public hitShape helper so filtered shapes are simply skipped.
    const tolerance = 8 / this.camera.z
    const shapes = this.shapesSorted()
    for (let index = shapes.length - 1; index >= 0; index--) {
      const shape = shapes[index]
      if (filter(shape) && hitShape(shape, px, py, tolerance, this.store)) return shape
    }
    return null
  }

  override renderScene(
    ctx: CanvasRenderingContext2D,
    cam: Camera,
    w: number,
    h: number,
    opts: Parameters<Editor['renderScene']>[4] = {},
  ): void {
    super.renderScene(ctx, cam, w, h, this.transparentPaper ? { ...opts, background: false } : opts)
  }
}

// Quickdraw 0.2.0 converts viewport pixels by translation only. Keep the
// version-specific event hook isolated to transformed surfaces, including
// coalesced pen samples, double-clicks and selection handles.
class ScaledSurfaceEditor extends SealChatQuickdrawEditor {
  resolveImage?: QuickdrawAdapterOptions['resolveImage']

  // Core caches images globally by record ID and assigns src directly. Protected
  // attachments must instead use this editor's authenticated, disposable cache.
  override renderScene(ctx: CanvasRenderingContext2D, cam: Camera, w: number, h: number,
    opts: Parameters<Editor['renderScene']>[4] = {}) {
    if (!this.resolveImage) return super.renderScene(ctx, cam, w, h, opts)
    const scale = cam.z * (opts.dpr ?? 1)
    ctx.resetTransform()
    ctx.clearRect(0, 0, ctx.canvas.width, ctx.canvas.height)
    ctx.setTransform(scale, 0, 0, scale, cam.x * scale, cam.y * scale)
    const state = this as Editor & { editing?: { id: string; field: string }; session?: { type: string; hits: Set<string> } }
    for (const shape of this.shapesSorted()) {
      const b = pageBounds(shape)
      if (b.x + b.w < -cam.x - 64 || b.y + b.h < -cam.y - 64 || b.x > w / cam.z - cam.x + 64 || b.y > h / cam.z - cam.y + 64) continue
      const ghost = state.session?.type === 'erasing' && state.session.hits.has(shape.id)
      if (shape.type !== 'image') {
        const options = { theme: this.theme, store: this.store, zoom: cam.z, ghost,
          hideText: opts.hideEditing && state.editing?.id === shape.id ? state.editing.field : null }
        drawShape(ctx, shape, options)
        continue
      }
      const asset = this.store.asset(shape.props.assetId)
      const image = asset && this.resolveImage(asset.src)
      const { w: width, h: height } = shape.props
      ctx.save()
      ctx.translate(shape.x + width / 2, shape.y + height / 2)
      ctx.rotate(shape.rot)
      if (ghost) ctx.globalAlpha = 0.3
      if (image) ctx.drawImage(image, -width / 2, -height / 2, width, height)
      else {
        ctx.fillStyle = 'rgba(128,128,128,.2)'
        ctx.fillRect(-width / 2, -height / 2, width, height)
      }
      ctx.restore()
    }
    ctx.resetTransform()
  }

  _evPoint(event: MouseEvent) {
    const rect = this.container.getBoundingClientRect()
    return {
      x: (event.clientX - rect.left) * this.container.clientWidth / (rect.width || 1),
      y: (event.clientY - rect.top) * this.container.clientHeight / (rect.height || 1),
    }
  }
}

/** Owns Quickdraw's imperative objects for one mounted canvas surface. */
export class QuickdrawAdapter {
  readonly editor: Editor
  readonly store: Store
  readonly camera: QuickdrawCameraAdapter

  constructor(container: HTMLElement, options: QuickdrawAdapterOptions = {}) {
    this.store = new Store()
    const SurfaceEditor = options.scaledSurface ? ScaledSurfaceEditor : SealChatQuickdrawEditor
    this.editor = new SurfaceEditor({
      container,
      store: this.store,
      theme: options.theme || 'light',
      grid: options.grid || 'dots',
      transparent: options.transparent,
      palette: options.palette,
      hitFilter: options.hitFilter,
    })
    if (this.editor instanceof ScaledSurfaceEditor) this.editor.resolveImage = options.resolveImage
    this.camera = new QuickdrawCameraAdapter(this.editor, container)
  }

  listenChanges(listener: (diff: Diff, source: DiffSource) => void, source: DiffSource | 'all' = 'all'): () => void {
    return this.store.listen(listener, { source })
  }

  listenHistory(listener: () => void): () => void {
    return this.store.listenHistory(listener)
  }

  /** Public Store history stack lengths; no private transaction state is read. */
  historyDepth(): { undo: number; redo: number } {
    return { undo: this.store.undos.length, redo: this.store.redos.length }
  }

  getSnapshot(): Snapshot {
    return this.store.getSnapshot()
  }

  applyDiff(diff: Diff): void {
    this.store.applyDiff(diff, 'remote')
  }

  /** Load is explicitly remote so it never becomes a user undo entry. */
  loadSnapshot(snapshot: Snapshot): void {
    this.store.loadSnapshot(snapshot, 'remote')
  }

  /** Recolour local-only selection chrome (never document content). */
  setSelectionColor(color: string): void {
    const editor = this.editor as SealChatQuickdrawEditor
    const base = editor.fixedPalette || editor.theme
    const next = { ...base, selection: color, selectionFill: withAlpha(color, 0.08) }
    if (editor.fixedPalette) editor.fixedPalette = next
    editor.theme = next
    editor.requestRender()
  }

  fitContent(options?: FitBoundsOptions): boolean {
    return this.camera.fitContent(options)
  }

  destroy(): void {
    this.editor.destroy()
  }
}

function withAlpha(color: string, alpha: number): string {
  const value = color.trim()
  const rgb = /^rgba?\(\s*([\d.]+)[\s,]+([\d.]+)[\s,]+([\d.]+)/i.exec(value)
  if (rgb) return `rgba(${rgb[1]}, ${rgb[2]}, ${rgb[3]}, ${alpha})`
  const hex = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(value)
  if (!hex) return value
  const digits = hex[1].length === 3 ? hex[1].split('').map(char => char + char).join('') : hex[1]
  const r = Number.parseInt(digits.slice(0, 2), 16)
  const g = Number.parseInt(digits.slice(2, 4), 16)
  const b = Number.parseInt(digits.slice(4, 6), 16)
  return `rgba(${r}, ${g}, ${b}, ${alpha})`
}
