import type Konva from 'konva'
import { SceneCanvas } from 'konva/lib/Canvas'
import type { StageGroupVisualBand } from './stage-layer-order'

// The canvas itself must stay transparent to input between objects. Forward
// only events on the covering geometry to Konva's normal stage hit test.
const mountInput = (host: HTMLElement, layer: Konva.Layer) => {
  const input = document.createElement('div')
  input.className = 'theater-group-visual-input'
  input.style.cssText = 'position:absolute;inset:0;pointer-events:auto;transform-origin:0 0'
  const forward = (event: Event) => {
    const target = layer.getStage()?.getContent()
    if (!target) return
    const EventType = event.constructor as new (type: string, init: Event) => Event
    event.stopPropagation()
    if (!target.dispatchEvent(new EventType(event.type, event))) event.preventDefault()
  }
  for (const type of ['pointerdown', 'pointermove', 'pointerup', 'pointercancel', 'mousedown', 'mousemove', 'mouseup',
    'touchstart', 'touchmove', 'touchend', 'touchcancel', 'contextmenu', 'wheel']) {
    input.addEventListener(type, forward, { passive: false })
  }
  host.append(input)
  return input
}

// Keep the original hit graph, tweens, media and export path. Only the live
// scene pass is drawn elsewhere; never change Konva's shared prototype.
const mountBand = (host: HTMLElement, layer: Konva.Layer, nodes: Konva.Group[]) => {
  const canvas = new SceneCanvas({ pixelRatio: layer.getCanvas().getPixelRatio() })
  const element = canvas._canvas
  element.className = 'theater-group-visual-band'
  element.style.transformOrigin = '0 0'
  element.style.pointerEvents = 'none'
  host.append(element)
  const input = mountInput(host, layer)
  let capturedByDom = false
  const draws = nodes.map(node => node.drawScene)
  nodes.forEach((node, index) => {
    node.drawScene = function (target, top, buffer) {
      if (capturedByDom || target === layer.getCanvas()) return this
      return draws[index].call(this, target, top, buffer)
    }
  })

  const paint = () => {
    const parent = nodes[0].getParent()
    const stage = layer.getStage()
    if (capturedByDom || !stage || !parent) return
    let left = stage.width(), top = stage.height(), right = 0, bottom = 0
    for (const node of nodes) {
      if (!node.isVisible()) continue
      const rect = node.getClientRect()
      left = Math.min(left, Math.floor(rect.x) - 2)
      top = Math.min(top, Math.floor(rect.y) - 2)
      right = Math.max(right, Math.ceil(rect.x + rect.width) + 2)
      bottom = Math.max(bottom, Math.ceil(rect.y + rect.height) + 2)
    }
    left = Math.max(0, left)
    top = Math.max(0, top)
    const width = Math.min(stage.width(), right) - left
    const height = Math.min(stage.height(), bottom) - top
    if (width <= 0 || height <= 0) {
      input.hidden = element.hidden = true
      return
    }
    input.hidden = element.hidden = false
    // Draw in native stage pixels, then cancel the DOM group's inherited
    // camera and ancestor transforms. This also handles non-uniform scales.
    const matrix = parent.getAbsoluteTransform().copy().invert().translate(left, top)
    input.style.transform = element.style.transform = `matrix(${matrix.getMatrix().join(',')})`
    input.style.width = `${width}px`
    input.style.height = `${height}px`
    const paths = nodes.filter(node => node.isVisible()).map(node => {
      const transform = node.getAbsoluteTransform()
      const w = node.clipWidth() ?? node.offsetX() * 2, h = node.clipHeight() ?? node.offsetY() * 2
      const points = [{ x: 0, y: 0 }, { x: w, y: 0 }, { x: w, y: h }, { x: 0, y: h }]
        .map(point => transform.point(point))
      return `M${points.map(point => `${point.x - left} ${point.y - top}`).join('L')}Z`
    })
    input.style.clipPath = `path("${paths.join('')}")`
    if (canvas.width !== Math.floor(width * canvas.pixelRatio) || canvas.height !== Math.floor(height * canvas.pixelRatio)) {
      canvas.setSize(width, height)
    } else canvas.getContext().clear()
    const context = canvas.getContext()
    context.save()
    context.translate(-left, -top)
    nodes.forEach((node, index) => draws[index].call(node, canvas))
    context.restore()
  }
  layer.on('draw', paint)
  paint()
  layer.batchDraw()
  return {
    host, layer, nodes, element, input,
    setCaptured(value: boolean) { capturedByDom = value },
    dispose() {
      layer.off('draw', paint)
      nodes.forEach((node, index) => { node.drawScene = draws[index] })
      element.remove()
      input.remove()
      canvas.setSize(0, 0)
      if (layer.getStage()) layer.batchDraw()
    },
  }
}

export const createStageGroupVisualBands = (objectNodes: Map<string, Konva.Group>) => {
  const active = new Map<string, ReturnType<typeof mountBand>>()
  const clear = () => {
    active.forEach(band => band.dispose())
    active.clear()
  }
  const sync = (plans: StageGroupVisualBand[], root: HTMLElement | null) => {
    if (!root || !plans.length) return clear()
    // Morph ghosts under the same scene root can have identical object IDs.
    const hosts = new Map(Array.from(root.querySelectorAll<HTMLElement>('.theater-text-overlay-stack .theater-text-visual-object[data-stage-object-id]'),
      element => [element.dataset.stageObjectId, element] as const))
    const next = new Map<string, { host: HTMLElement; layer: Konva.Layer; nodes: Konva.Group[]; rank: number }>()
    for (const plan of plans) {
      const host = hosts.get(plan.parentId)
      const nodes = plan.ids.flatMap(id => objectNodes.get(id) ?? [])
      const layer = nodes[0]?.getLayer()
      if (host && layer && nodes.length) next.set(plan.ids[0], { host, layer, nodes, rank: plan.rank })
    }
    // Release every old owner before a split/merge can reassign its nodes.
    active.forEach((band, key) => {
      const target = next.get(key)
      if (target && band.host === target.host && band.layer === target.layer
        && band.nodes.length === target.nodes.length && band.nodes.every((node, i) => node === target.nodes[i])) return
      band.dispose()
      active.delete(key)
    })
    next.forEach(({ host, layer, nodes, rank }, key) => {
      const band = active.get(key) ?? mountBand(host, layer, nodes)
      band.input.style.zIndex = band.element.style.zIndex = String(rank)
      active.set(key, band)
    })
  }
  // cloneNode leaves canvas bitmaps blank. Copy those pixels exactly once:
  // exclude the same nodes from the corresponding Konva ghost/snapshot.
  const cloneVisual = (source: HTMLElement, ghost?: Konva.Group | null) => {
    const clone = source.cloneNode(true) as HTMLElement
    clone.querySelectorAll('.theater-group-visual-input').forEach(input => input.remove())
    const copies = clone.querySelectorAll<HTMLCanvasElement>('.theater-group-visual-band')
    const originals = source.querySelectorAll<HTMLCanvasElement>('.theater-group-visual-band')
    originals.forEach((original, index) => {
      if (original.width && original.height) copies[index].getContext('2d')?.drawImage(original, 0, 0)
    })
    if (ghost && copies.length) {
      const ids = new Set<string>()
      active.forEach(band => {
        if (source.contains(band.element)) band.nodes.forEach(node => ids.add(node.getAttr('stageObjectId')))
      })
      ghost.find((node: Konva.Node) => ids.has(node.getAttr('stageObjectId'))).forEach(node => node.hide())
    }
    return clone
  }
  const capture = (overlay: HTMLElement | null, snapshot: () => HTMLCanvasElement) => {
    if (!overlay || !active.size) return snapshot()
    active.forEach(band => band.setCaptured(overlay.contains(band.element)))
    try { return snapshot() } finally { active.forEach(band => band.setCaptured(false)) }
  }
  return { sync, clear, cloneVisual, capture }
}
