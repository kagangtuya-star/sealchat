export type WheelMode = 'single' | 'multi';
export type ChannelMemberIdentityType = 'ic' | 'ooc' | 'user';

export interface ChannelMemberWheelItem {
  id: string;
  avatar: string;
  displayName: string;
  color: string;
  identityTypes: ChannelMemberIdentityType[];
  userDisplayName: string;
  icDisplayName: string;
  oocDisplayName: string;
  userColor: string;
  icColor: string;
  oocColor: string;
}

export interface WheelConfirmPayload {
  mode: WheelMode;
  ids: string[];
}

export type WheelCancelReason = 'escape' | 'mask' | 'close' | 'outside' | 'interrupted';

export interface WheelPointerInfo {
  pointerId: number;
  pointerType: string;
  clientX: number;
  clientY: number;
}

export interface ChannelMemberWheelProps {
  candidates: readonly ChannelMemberWheelItem[];
  status?: 'loading' | 'ready' | 'error';
  /** 本次打开时的选择快照，重新打开时请重新挂载组件。 */
  selectedIds: readonly string[];
  selectionMode?: 'single' | 'multiple' | 'switchable';
  labels?: Partial<ChannelMemberWheelLabels>;
  initialPress?: WheelPointerInfo;
  icMode: 'ic' | 'ooc';
  /** 轮盘覆盖的可见区域（消息滚动区或空状态区）。 */
  anchorEl: HTMLElement | null;
  /** 定位参照（聊天面板根节点，position: relative）。 */
  boundaryEl: HTMLElement | null;
}

export interface ChannelMemberWheelLabels {
  title: string;
  list: string;
  selected: string;
  apply: string;
  emptySelection: string;
}
