import { THEMES, type ColorId, type Theme } from '@quickdrawjs/core'

/**
 * Screen annotations sit on top of whatever each participant's page looks
 * like, so their colours must not follow anyone's theme. One fixed palette is
 * used by every client. It is Quickdraw's light palette, except that `grey`
 * renders as near-white ink so marks stay readable on dark pages.
 */
export const SCREEN_DRAWING_PALETTE: Theme = (() => {
  const light = THEMES.light
  return {
    ...light,
    background: 'transparent',
    colors: {
      ...light.colors,
      grey: { stroke: '#f5f5f4', fill: '#fafaf9', note: '#f5f5f4' },
    },
  }
})()

export interface ScreenDrawingSwatch {
  id: ColorId
  label: string
}

/** Quick colours shown in the toolbar, in display order. */
export const SCREEN_DRAWING_SWATCHES: ScreenDrawingSwatch[] = [
  { id: 'red', label: '红色' },
  { id: 'orange', label: '橙色' },
  { id: 'yellow', label: '黄色' },
  { id: 'green', label: '绿色' },
  { id: 'blue', label: '蓝色' },
  { id: 'violet', label: '紫色' },
  { id: 'black', label: '黑色' },
  { id: 'grey', label: '白色' },
]

export const swatchColor = (id: ColorId): string => SCREEN_DRAWING_PALETTE.colors[id]?.stroke || '#e03131'
