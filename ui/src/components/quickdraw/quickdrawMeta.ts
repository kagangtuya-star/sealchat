// Shared, business-free Quickdraw vocabulary: labels and icons used by every
// SealChat drawing surface (clue board, screen board).
import type { Component } from 'vue'
import {
  ArrowUpRight, Eraser, Flare, HandStop, Highlight, Line, Note, Pencil, Select, Shape, Typography,
} from '@vicons/tabler'
import type { ColorId, DashId, FillId, FontId, GeoId, GridId, SizeId, ToolId } from '@quickdrawjs/core'

export interface QuickdrawToolMeta {
  label: string
  title: string
  /** Quickdraw's own single-key shortcut, shown in titles. */
  key: string
  icon: Component
}

export const QUICKDRAW_TOOL_META: Record<ToolId, QuickdrawToolMeta> = {
  hand: { label: '手型', title: '平移画布（H）', key: 'H', icon: HandStop },
  select: { label: '选择', title: '选择绘图对象（V）', key: 'V', icon: Select },
  draw: { label: '画笔', title: '自由绘制（D）', key: 'D', icon: Pencil },
  highlight: { label: '荧光笔', title: '荧光笔（I）', key: 'I', icon: Highlight },
  eraser: { label: '橡皮', title: '擦除绘图对象（E）', key: 'E', icon: Eraser },
  line: { label: '直线', title: '绘制直线（L）', key: 'L', icon: Line },
  arrow: { label: '普通箭头', title: '普通箭头（A）', key: 'A', icon: ArrowUpRight },
  geo: { label: '图形', title: '绘制图形（G）', key: 'G', icon: Shape },
  text: { label: '文本', title: '添加文本（T）', key: 'T', icon: Typography },
  note: { label: '便签', title: '添加便签（N）', key: 'N', icon: Note },
  laser: { label: '激光笔', title: '临时激光笔', key: 'K', icon: Flare },
}

export const QUICKDRAW_COLOR_LABELS: Record<ColorId, string> = {
  black: '黑色', grey: '灰色', 'light-violet': '浅紫', violet: '紫色', blue: '蓝色', 'light-blue': '浅蓝',
  yellow: '黄色', orange: '橙色', green: '绿色', 'light-green': '浅绿', 'light-red': '浅红', red: '红色',
}
export const QUICKDRAW_SIZE_LABELS: Record<SizeId, string> = { s: '细', m: '中', l: '粗', xl: '特粗' }
export const QUICKDRAW_DASH_LABELS: Record<DashId, string> = { draw: '手绘', solid: '实线', dashed: '虚线', dotted: '点线' }
export const QUICKDRAW_FILL_LABELS: Record<FillId, string> = { none: '无填充', semi: '半透明', solid: '实心', pattern: '图案' }
export const QUICKDRAW_FONT_LABELS: Record<FontId, string> = { draw: '手写', sans: '无衬线', serif: '衬线', mono: '等宽' }
export const QUICKDRAW_GEO_LABELS: Record<GeoId, string> = { rectangle: '矩形', ellipse: '椭圆', triangle: '三角形', diamond: '菱形', hexagon: '六边形', star: '星形' }
export const QUICKDRAW_GRID_LABELS: Record<GridId, string> = { none: '无网格', lines: '线条网格', dots: '点阵网格' }
export const QUICKDRAW_FONT_IDS: FontId[] = ['draw', 'sans', 'serif', 'mono']
