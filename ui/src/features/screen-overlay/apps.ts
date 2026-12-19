// Built-in screen overlay apps. Registration is static and cheap: each app's
// UI is a lazily loaded chunk, and its controller only listens for events.
import { registerScreenOverlayApp } from './registry'
import { installScreenDrawingController } from '@/features/screen-drawing/controller'
import { SCREEN_DRAWING_APP_ID } from '@/features/screen-drawing/types'

registerScreenOverlayApp({
  id: 'scene-overlay',
  title: '场景叠加',
  layer: 1,
  closeOnWorldChange: false,
  load: () => import('@/features/scene-overlay/SceneOverlayLayer.vue'),
})

registerScreenOverlayApp({
  id: SCREEN_DRAWING_APP_ID,
  title: '屏幕画板',
  layer: 10,
  load: () => import('@/features/screen-drawing/ScreenDrawingSession.vue'),
  closeOnWorldChange: true,
  install: installScreenDrawingController,
})
