import { createApp, h, nextTick, reactive } from 'vue'
import Konva from 'konva'
import StageTextOverlay from '../src/views/theater/stage/StageTextOverlay.vue'
import { planStageGroupVisualBands } from '../src/views/theater/stage/stage-layer-order'
import { createStageGroupVisualBands } from '../src/views/theater/stage/stage-group-visual-bands'
import type { StageObject } from '../src/views/theater/shared/stage-types'

export async function checkGroupBands() {
  const assert = (ok: unknown, message: string) => { if (!ok) throw new Error(message) }
  const make = (id: string, type: StageObject['type'], z: number, parentId: string | null) => ({
    id, name: id, type, parentId, visible: true, interactive: true, metadata: {},
    content: { iframe: { url: `${location.origin}/page`, scale: 1 } },
    transform: { x: parentId ? 3 : 0, y: parentId ? 2 : 0, width: 6, height: 4,
      scaleX: 1, scaleY: 1, rotation: 0, z, order: z },
  } as StageObject)
  const objects = reactive({
    group: make('group', 'group', 0, null),
    frame: make('frame', 'iframe', 1, 'group'),
    image: make('image', 'image', 0, 'group'),
  })
  const root = document.createElement('div')
  root.style.cssText = 'position:fixed;top:0;left:0;width:300px;height:200px'
  document.body.append(root)
  const app = createApp({ render: () => h(StageTextOverlay, {
    objects, camera: { x: 0, y: 0, zoom: 1 }, viewportWidth: 300, viewportHeight: 200,
    stackingOrder: { group: 101 }, entrancePlaybacks: {}, hiddenObjectIds: [],
    characterSnapshot: { revision: 0, characters: [] } as never,
  }) })
  app.mount(root)
  const container = document.createElement('div')
  root.prepend(container)
  const stage = new Konva.Stage({ container, width: 300, height: 200 })
  const layer = new Konva.Layer()
  const group = new Konva.Group({ x: 150, y: 100, offsetX: 72, offsetY: 48 })
  const image = new Konva.Group({ x: 72, y: 48, offsetX: 20, offsetY: 15, stageObjectId: 'image' })
  const rect = new Konva.Rect({ width: 40, height: 30, fill: 'red' })
  stage.add(layer); layer.add(group); group.add(image); image.add(rect)
  const bands = createStageGroupVisualBands(new Map([['image', image]]))
  const sync = async () => {
    await nextTick()
    bands.sync(planStageGroupVisualBands(objects), root)
    stage.draw()
  }
  const band = () => root.querySelector<HTMLCanvasElement>('.theater-group-visual-band')
  const alpha = (canvas: HTMLCanvasElement, x: number, y: number) =>
    canvas.getContext('2d')!.getImageData(x, y, 1, 1).data[3]
  await sync()
  const frame = root.querySelector('iframe')!
  const initialWindow = frame.contentWindow
  assert(!band() && document.elementFromPoint(150, 100) === frame, 'ordinary order uses original canvas')
  objects.image.transform.z = 2
  await sync()
  const canvas = band()!
  assert(canvas && alpha(canvas, 10, 10) === 255, 'upper image painted')
  assert(alpha(layer.getNativeCanvasElement(), 150, 100) === 0, 'no double paint')
  assert(alpha(stage.toCanvas(), 150, 100) === 255 && alpha(canvas, 10, 10) === 255, 'export preserves both paths')
  image.opacity(0.5); layer.draw()
  const ghost = group.clone()
  const copy = bands.cloneVisual(root, ghost)
  const copied = copy.querySelector<HTMLCanvasElement>('.theater-group-visual-band')!
  assert(alpha(copied, 10, 10) === 128 && !copy.querySelector('.theater-group-visual-input'), 'transition pixels without input')
  assert(!ghost.getChildren()[0].visible(), 'no duplicate morph pixels')
  const ghostHost = copy.querySelector<HTMLElement>('.theater-text-visual-object')!
  root.append(ghostHost)
  await sync()
  assert(canvas.isConnected && !ghostHost.contains(canvas), 'a same-id morph ghost cannot take over the live band')
  ghostHost.remove()
  assert(alpha(bands.capture(root, () => stage.toCanvas()), 150, 100) === 0, 'no duplicate transition pixels')
  ghost.destroy()
  image.opacity(1); layer.draw()
  assert(document.elementFromPoint(95, 100) === frame, 'uncovered iframe is interactive')
  const cover = document.elementFromPoint(150, 100)!
  assert(cover !== frame, 'covered iframe is not interactive')
  let hits = 0
  rect.on('pointerdown', () => hits++)
  cover.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, clientX: 150, clientY: 100 }))
  assert(hits === 1, 'original Konva target receives pointer once')
  group.rotation(30); objects.group.transform.rotation = 30
  await sync()
  assert(canvas === band() && document.elementFromPoint(150, 100) === cover, 'group rotation reuses band')
  image.x(112); layer.draw()
  assert(document.elementFromPoint(150, 100) === frame, 'moving the image releases input')
  objects.image.transform.z = 0
  await sync()
  assert(!band() && !cover.isConnected && frame.contentWindow === initialWindow, 'reorder keeps iframe and removes band')
  assert(alpha(layer.getNativeCanvasElement(), 185, 120) === 255, 'original drawing restored')
  for (let i = 0; i < 10; i++) {
    objects.image.transform.z = i % 2 ? 0 : 2
    await sync()
    assert(root.querySelectorAll('.theater-group-visual-band').length === (i % 2 ? 0 : 1), 'no leftover bands')
  }
  assert(frame.contentWindow === initialWindow, 'repeated reorders preserve the browsing context')
  bands.clear(); stage.destroy(); app.unmount(); root.remove()
}
