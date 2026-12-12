// 频道成员轮盘的纯逻辑：布局几何、环形偏移、拖动映射。
// 不依赖 Vue/DOM，便于在 Node 回归中直接验证。

export type WheelDetailTier = 'full' | 'standard' | 'compact';

export interface WheelLayoutInput {
  width: number;
  height: number;
  count: number;
  coarsePointer: boolean;
}

export interface WheelLayout {
  /** 空间不足以保证可读、可点时为 false，调用方应降级到原选择器。 */
  usable: boolean;
  width: number;
  height: number;
  centerX: number;
  centerY: number;
  radius: number;
  /** 焦点外成员的头像基准直径（焦点处再乘 focusScale）。 */
  avatarSize: number;
  focusScale: number;
  /** 相邻成员之间的圆心角（弧度）。 */
  step: number;
  /** 相邻成员沿环的间距（px），也是名称的最大宽度依据。 */
  pitch: number;
  /** 拖动一格需要的指针位移（px）。 */
  dragPitch: number;
  /** 成员均匀铺满整圈；否则为有界窗口，底部留出渐隐空档。 */
  fullRing: boolean;
  /** 渲染窗口：|offset| 超过 windowSlots + 0.5 的成员不渲染。 */
  windowSlots: number;
  labelWidth: number;
  /** 中心详情可用的圆半径。 */
  innerRadius: number;
  detailWidth: number;
  detailHeight: number;
  detailTier: WheelDetailTier;
}

export interface WheelItemVisual {
  x: number;
  y: number;
  scale: number;
  opacity: number;
  emphasis: number;
  zIndex: number;
  visible: boolean;
}

export const WHEEL_FOCUS_SCALE = 1.3;
export const WHEEL_LABEL_HEIGHT = 16;
export const WHEEL_LABEL_GAP = 5;
/** 焦点上方固定指示标记占用的高度。 */
export const WHEEL_MARKER_SPACE = 10;
const EDGE_PAD = 12;
const MIN_USABLE_RADIUS = 64;
const COMPACT_RADIUS = 96;
const COMFORT_MIN_RADIUS = 92;
const COMFORT_MAX_RADIUS = 150;
const MAX_RADIUS = 200;

/** 指针移动超过该距离即不再视为点按。 */
export const WHEEL_TAP_SLOP_PX = 8;
/** 拖动期间偏离起点至少该格数，松手才算有效拖动。 */
export const WHEEL_COMMIT_MIN_SLOTS = 0.35;

const TAU = Math.PI * 2;

const clamp = (value: number, min: number, max: number) => Math.min(max, Math.max(min, value));

const finite = (value: number, fallback = 0) => (Number.isFinite(value) ? value : fallback);

export const computeWheelLayout = (input: WheelLayoutInput): WheelLayout => {
  const width = Math.max(0, finite(input.width));
  const height = Math.max(0, finite(input.height));
  const count = Math.max(0, Math.floor(finite(input.count)));
  const baseAvatar = input.coarsePointer ? 44 : 40;
  // 少量成员时适当放大头像，紧凑但更易辨认。
  const avatarSize = count > 0 && count <= 4 ? baseAvatar + 8 : baseAvatar;
  const pitch = Math.max(avatarSize + 22, input.coarsePointer ? 72 : 66);
  const focusScale = WHEEL_FOCUS_SCALE;
  const labelWidth = pitch - 6;

  const topExtent = EDGE_PAD + WHEEL_MARKER_SPACE + (avatarSize * focusScale) / 2;
  const bottomExtent = avatarSize / 2 + WHEEL_LABEL_GAP + WHEEL_LABEL_HEIGHT + EDGE_PAD;
  const maxRadiusV = (height - topExtent - bottomExtent) / 2;
  const maxRadiusH = (width - labelWidth - EDGE_PAD * 2) / 2;
  const maxRadius = Math.floor(Math.min(maxRadiusV, maxRadiusH, MAX_RADIUS));

  const base: WheelLayout = {
    usable: false,
    width,
    height,
    centerX: width / 2,
    centerY: height / 2,
    radius: 0,
    avatarSize,
    focusScale,
    step: TAU,
    pitch,
    dragPitch: pitch,
    fullRing: true,
    windowSlots: count / 2,
    labelWidth,
    innerRadius: 0,
    detailWidth: 0,
    detailHeight: 0,
    detailTier: 'compact',
  };
  if (!(maxRadius >= MIN_USABLE_RADIUS)) {
    return base;
  }

  // 少量成员保持紧凑；其余按面板大小取舒适半径，让中心详情有足够空间。
  const comfortRadius = count <= 4
    ? COMPACT_RADIUS
    : clamp(Math.min(width, height) * 0.27, COMFORT_MIN_RADIUS, COMFORT_MAX_RADIUS);
  const minRadius = Math.min(comfortRadius, maxRadius);
  let radius: number;
  let step: number;
  let fullRing: boolean;
  if (count <= 1) {
    radius = minRadius;
    step = TAU;
    fullRing = true;
  } else {
    const evenRadius = (count * pitch) / TAU;
    if (evenRadius <= maxRadius) {
      radius = Math.max(minRadius, evenRadius);
      step = TAU / count;
      fullRing = true;
    } else {
      radius = maxRadius;
      step = pitch / radius;
      fullRing = false;
    }
  }

  // 渲染窗口：外缘成员在到达正下方之前完全淡出，首尾接缝因此永远不可见。
  const windowSlots = fullRing
    ? count / 2
    : Math.max(1, Math.floor(Math.PI / step - 0.6));

  const needed = topExtent + radius * 2 + bottomExtent;
  const slack = Math.max(0, height - needed);
  const centerY = topExtent + radius + slack / 2;
  const centerX = width / 2;

  const innerRadius = Math.max(0, radius - Math.max(avatarSize * 0.55, labelWidth / 2) - 6);
  // 详情区域：顶部焦点名称下方开始，避免与焦点头像和名称重叠。
  const focusLabelBottom = centerY - radius + (avatarSize * focusScale) / 2
    + WHEEL_LABEL_GAP + WHEEL_LABEL_HEIGHT + 4;
  const detailWidth = Math.round(Math.min(innerRadius * 1.5, 210));
  const halfChord = Math.sqrt(Math.max(0, innerRadius * innerRadius - (detailWidth / 2) ** 2));
  const maxHalfHeight = Math.min(halfChord, centerY - focusLabelBottom);
  const detailHeight = Math.round(Math.max(0, Math.min(maxHalfHeight * 2, 176)));
  const detailTier: WheelDetailTier = detailHeight >= 136
    ? 'full'
    : (detailHeight >= 96 ? 'standard' : 'compact');

  const slotDistance = radius * step;
  return {
    ...base,
    usable: true,
    centerX,
    centerY,
    radius,
    step,
    dragPitch: count <= 1 ? pitch : Math.min(slotDistance, pitch * 1.4),
    fullRing,
    windowSlots,
    innerRadius,
    detailWidth,
    detailHeight,
    detailTier,
  };
};

/** 将任意位置归一化到 [0, count)。 */
export const normalizeWheelPosition = (position: number, count: number) => {
  if (count <= 0 || !Number.isFinite(position)) {
    return 0;
  }
  return ((position % count) + count) % count;
};

/** 成员 index 相对当前位置的环形偏移，范围 [-count/2, count/2)。 */
export const wrapWheelOffset = (index: number, position: number, count: number) => {
  if (count <= 0) {
    return 0;
  }
  let offset = (index - position) % count;
  if (offset < -count / 2) {
    offset += count;
  } else if (offset >= count / 2) {
    offset -= count;
  }
  return offset;
};

/** 最接近焦点的成员 index；无成员时为 -1。 */
export const nearestWheelIndex = (position: number, count: number) => {
  if (count <= 0 || !Number.isFinite(position)) {
    return -1;
  }
  return ((Math.round(position) % count) + count) % count;
};

/**
 * 计算距离 position 最近、且对应 index 的连续位置，
 * 使动画沿最短方向旋转而不是绕整圈。
 */
export const nearestEquivalentPosition = (index: number, position: number, count: number) => {
  if (count <= 0) {
    return 0;
  }
  return position + wrapWheelOffset(index, position, count);
};

export const computeWheelItemVisual = (
  layout: WheelLayout,
  offset: number,
): WheelItemVisual => {
  const theta = offset * layout.step;
  const x = layout.centerX + layout.radius * Math.sin(theta);
  const y = layout.centerY - layout.radius * Math.cos(theta);
  const distance = Math.abs(offset);
  const emphasis = Math.exp(-(distance * distance) / 0.5);
  const depth = (1 - Math.cos(theta)) / 2;
  const windowAlpha = layout.fullRing ? 1 : clamp(layout.windowSlots + 0.5 - distance, 0, 1);
  const minScale = 0.74;
  const scale = (minScale + (layout.focusScale - minScale) * emphasis) * (1 - 0.1 * depth);
  const opacity = (0.46 + 0.54 * emphasis) * (1 - 0.3 * depth) * windowAlpha;
  return {
    x,
    y,
    scale,
    opacity,
    emphasis,
    zIndex: Math.round(emphasis * 100) + 1,
    visible: windowAlpha > 0.01,
  };
};

/**
 * 把一次指针位移映射为环的旋转格数：位移投影到指针所在位置的切线方向，
 * 焦点在正上方，向右拖动即顺时针转动，焦点移向左侧成员（position 减小）。
 * 指针靠近圆心时切线不稳定，退化为水平方向。
 */
export const projectWheelDragSlots = (
  layout: WheelLayout,
  pointerX: number,
  pointerY: number,
  dx: number,
  dy: number,
) => {
  if (!layout.usable || layout.dragPitch <= 0) {
    return 0;
  }
  const vx = pointerX - layout.centerX;
  const vy = pointerY - layout.centerY;
  const length = Math.hypot(vx, vy);
  let tx = 1;
  let ty = 0;
  if (length >= layout.radius * 0.35 && length > 0) {
    tx = -vy / length;
    ty = vx / length;
  }
  const along = dx * tx + dy * ty;
  return -along / layout.dragPitch;
};

/** 点是否落在环外的取消区域。 */
export const isOutsideWheelRing = (layout: WheelLayout, x: number, y: number) => {
  if (!layout.usable) {
    return true;
  }
  const distance = Math.hypot(x - layout.centerX, y - layout.centerY);
  const reach = layout.radius + (layout.avatarSize * layout.focusScale) / 2
    + WHEEL_LABEL_GAP + WHEEL_LABEL_HEIGHT + 8;
  return distance > reach;
};
