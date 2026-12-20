import { defineStore } from 'pinia';
import { markRaw, watch, type EffectScope } from 'vue';
import { api } from './_config';
import { chatEvent, useChatStore } from './chat';
import { useUserStore } from './user';
import type { ChannelIForm, ChannelIFormEventPayload, ChannelIFormStatePayload } from '@/types/iform';
import { ensureDetachedEffectScope } from './storeEffectScope';
import { isPrivateIFormChannel, resolveIFormVisibleChannelId } from './iformScope';

interface PanelState {
  windowId: string;
  formId: string;
  height: number;
  collapsed: boolean;
  forcing: boolean;
  fromPush: boolean;
  autoPlayHint: boolean;
  autoUnmuteHint: boolean;
}

interface FloatingState extends PanelState {
  width: number;
  x: number;
  y: number;
  minimized: boolean;
  zIndex: number;
  floating: true;
}

type IFormSurface = 'panel' | 'floating' | 'drawer';

interface CapabilitySnapshot {
  manage: boolean;
  broadcast: boolean;
}

interface EmbedHostEntry {
  formId: string;
  panel?: HTMLElement | null;
  floating?: HTMLElement | null;
  drawer?: HTMLElement | null;
}

interface IFormStoreState {
  currentChannelId: string | null;
  lastNonPrivateChannelId: string | null;
  pendingSharedWindowCarryFromChannelId: string | null;
  drawerVisible: boolean;
  loading: boolean;
  saving: boolean;
  migrating: boolean;
  bootstrapped: boolean;
  zCounter: number;
  windowCounter: number;
  selectedFormIds: string[];
  formsByChannel: Record<string, ChannelIForm[]>;
  panelsByChannel: Record<string, Record<string, PanelState>>;
  floatingByChannel: Record<string, Record<string, FloatingState>>;
  attentionChannels: Record<string, boolean>;
  capabilities: Record<string, CapabilitySnapshot>;
  embedHostsByChannel: Record<string, Record<string, EmbedHostEntry>>;
}

let gatewayBound = false;
let gatewayHandler: ((event: any) => void) | null = null;
let bootstrapScope: EffectScope | null = null;

export const useIFormStore = defineStore('iform', {
  state: (): IFormStoreState => ({
    currentChannelId: null,
    lastNonPrivateChannelId: null,
    pendingSharedWindowCarryFromChannelId: null,
    drawerVisible: false,
    loading: false,
    saving: false,
    migrating: false,
    bootstrapped: false,
    zCounter: 32,
    windowCounter: 0,
    selectedFormIds: [],
    formsByChannel: Object.create(null),
    panelsByChannel: Object.create(null),
    floatingByChannel: Object.create(null),
    attentionChannels: Object.create(null),
    capabilities: Object.create(null),
    embedHostsByChannel: Object.create(null),
  }),
  getters: {
    visibleChannelId(state): string | null {
      const chat = useChatStore();
      return resolveStoreVisibleChannelId(chat, state.currentChannelId, state.lastNonPrivateChannelId);
    },
    currentForms(state): ChannelIForm[] {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        return [];
      }
      return state.formsByChannel[channelId] || [];
    },
    currentPanels(state): PanelState[] {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        return [];
      }
      const map = state.panelsByChannel[channelId];
      return map ? Object.values(map) : [];
    },
    currentFloatingWindows(state): FloatingState[] {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        return [];
      }
      const map = state.floatingByChannel[channelId];
      return map ? Object.values(map).sort((a, b) => a.zIndex - b.zIndex) : [];
    },
    hasInlinePanels(): boolean {
      return this.currentPanels.length > 0;
    },
    hasFloatingWindows(): boolean {
      return this.currentFloatingWindows.length > 0;
    },
    canManage(state): boolean {
      const channelId = this.visibleChannelId;
      if (!channelId) return false;
      return !!state.capabilities[channelId]?.manage;
    },
    canBroadcast(state): boolean {
      const channelId = this.visibleChannelId;
      if (!channelId) return false;
      return !!state.capabilities[channelId]?.broadcast;
    },
    canManageWorldShared(): boolean {
      const user = useUserStore();
      if (user.checkPerm?.('mod_admin')) {
        return true;
      }
      const chat = useChatStore();
      const worldId = chat.currentWorldId;
      if (!worldId) {
        return false;
      }
      const worldDetail = chat.worldDetailMap?.[worldId];
      const memberRole = worldDetail?.memberRole;
      const ownerId = worldDetail?.world?.ownerId || chat.worldMap?.[worldId]?.ownerId;
      return memberRole === 'owner' || memberRole === 'admin' || ownerId === user.info.id;
    },
    selectedWorldShareEligibleForms(): ChannelIForm[] {
      if (!this.selectedFormIds.length) {
        return [];
      }
      // App instances become world-wide through a world instance, never the legacy share binding.
      return this.currentForms.filter((form) => this.selectedFormIds.includes(form.id) && !(form.readonly || form.sharedRef || form.app));
    },
    selectedWorldShareAllShared(): boolean {
      return this.selectedWorldShareEligibleForms.length > 0
        && this.selectedWorldShareEligibleForms.every((form) => !!form.worldShared);
    },
    hasAttention(state): boolean {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        return false;
      }
      return !!state.attentionChannels[channelId];
    },
    activeEmbedWindowIds(state): string[] {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        return [];
      }
      const hosts = state.embedHostsByChannel[channelId];
      if (!hosts) {
        return [];
      }
      return Object.keys(hosts).filter((windowId) => {
        const registry = hosts[windowId];
        return !!(registry?.floating || registry?.panel || registry?.drawer);
      });
    },
  },
  actions: {
    hasLoadedForms(channelId: string) {
      return Object.prototype.hasOwnProperty.call(this.formsByChannel, channelId);
    },
    isWorldSharedForm(form: ChannelIForm | null | undefined) {
      return !!(form?.worldShared || form?.sharedRef);
    },
    bootstrap() {
      if (this.bootstrapped && bootstrapScope?.active) {
        return;
      }
      const chat = useChatStore();
      const user = useUserStore();
      bootstrapScope = ensureDetachedEffectScope(bootstrapScope, () => {
        watch(
          () => chat.curChannel?.id,
          (channelId) => {
            this.setActiveChannel(channelId || null);
            if (channelId) {
              this.ensureForms(channelId);
              this.refreshCapabilities(channelId);
            }
          },
          { immediate: true },
        );
        watch(
          () => user.info.id,
          () => {
            if (this.currentChannelId) {
              this.refreshCapabilities(this.currentChannelId, true);
            }
          },
        );
      });
      this.bootstrapped = true;
      if (!gatewayBound) {
        const store = this;
        gatewayHandler = (event: any) => store.handleGatewayEvent(event);
        chatEvent.on('channel-iform-updated' as any, gatewayHandler);
        chatEvent.on('channel-iform-pushed' as any, gatewayHandler);
        gatewayBound = true;
      }
    },
    async ensureForms(channelId: string, force = false) {
      if (!channelId) {
        return;
      }
      if (!force && this.formsByChannel[channelId]) {
        return;
      }
      this.loading = true;
      try {
        const chat = useChatStore();
        const observerSlug = chat.observerMode ? String(chat.observerSlug || '').trim() : '';
        const endpoint = observerSlug
          ? `api/v1/public/ob/channels/${channelId}/iforms`
          : `api/v1/channels/${channelId}/iforms`;
        const { data } = await api.get<{ items: ChannelIForm[] }>(endpoint, {
          params: observerSlug ? { ob_slug: observerSlug } : undefined,
        });
        this.formsByChannel = {
          ...this.formsByChannel,
          [channelId]: data?.items || [],
        };
        this.cleanRuntimeState(channelId);
        this.consumePendingSharedWindowCarry(channelId);
      } finally {
        this.loading = false;
      }
    },
    async refreshCapabilities(channelId: string, force = false) {
      if (!channelId) {
        return;
      }
      if (!force && this.capabilities[channelId]) {
        return;
      }
      const chat = useChatStore();
      const user = useUserStore();
      const userId = user.info.id;
      if (!userId) {
        this.capabilities[channelId] = { manage: false, broadcast: false };
        return;
      }
      const [manageBase, broadcastBase] = await Promise.all([
        chat.hasChannelPermission(channelId, 'func_channel_iform_manage'),
        chat.hasChannelPermission(channelId, 'func_channel_iform_broadcast'),
      ]);
      const ownerId = chat.getChannelOwnerId(channelId);
      const isOwner = !!ownerId && ownerId === userId;
      const isAdmin = chat.isChannelAdmin(channelId, userId);
      const manage = manageBase || isOwner || isAdmin;
      const broadcast = broadcastBase || isOwner || isAdmin;
      this.capabilities = {
        ...this.capabilities,
        [channelId]: { manage, broadcast },
      };
    },
    setActiveChannel(channelId: string | null) {
      if (this.currentChannelId === channelId) {
        return;
      }
      const chat = useChatStore();
      const previousChannelId = this.currentChannelId;
      const previousVisibleChannelId = resolveStoreVisibleChannelId(chat, previousChannelId, this.lastNonPrivateChannelId);
      const nextChannel = channelId ? chat.findChannelById(channelId) : null;
      const nextIsPrivate = channelId ? isPrivateIFormChannel(nextChannel) : false;
      this.currentChannelId = channelId;
      if (!nextIsPrivate) {
        this.lastNonPrivateChannelId = channelId;
        this.drawerVisible = false;
      }
      this.selectedFormIds = [];
      this.pendingSharedWindowCarryFromChannelId = null;
      const nextVisibleChannelId = resolveStoreVisibleChannelId(chat, this.currentChannelId, this.lastNonPrivateChannelId);
      if (nextVisibleChannelId && previousVisibleChannelId && previousVisibleChannelId !== nextVisibleChannelId) {
        if (this.hasLoadedForms(nextVisibleChannelId)) {
          this.carrySharedRuntimeState(previousVisibleChannelId, nextVisibleChannelId);
        } else {
          this.pendingSharedWindowCarryFromChannelId = previousVisibleChannelId;
        }
      }
      if (nextVisibleChannelId) {
        this.markAttention(nextVisibleChannelId, false);
      }
    },
    carrySharedRuntimeState(fromChannelId: string, toChannelId: string) {
      if (!fromChannelId || !toChannelId || fromChannelId === toChannelId) {
        return;
      }
      const sourceForms = this.formsByChannel[fromChannelId] || [];
      const targetForms = this.formsByChannel[toChannelId] || [];
      if (!sourceForms.length || !targetForms.length) {
        return;
      }
      const sharedFormIds = new Set(
        sourceForms
          .filter((form) => this.isWorldSharedForm(form))
          .map((form) => form.id),
      );
      if (!sharedFormIds.size) {
        return;
      }
      const targetFormIds = new Set(
        targetForms
          .filter((form) => sharedFormIds.has(form.id))
          .map((form) => form.id),
      );
      if (!targetFormIds.size) {
        return;
      }

      const sourcePanels = this.panelsByChannel[fromChannelId] || {};
      const nextPanels = { ...(this.panelsByChannel[toChannelId] || {}) };
      let panelsChanged = false;
      Object.entries(sourcePanels).forEach(([windowId, state]) => {
        if (!targetFormIds.has(state.formId) || nextPanels[windowId]) {
          return;
        }
        nextPanels[windowId] = { ...state };
        panelsChanged = true;
      });
      if (panelsChanged) {
        this.panelsByChannel = {
          ...this.panelsByChannel,
          [toChannelId]: nextPanels,
        };
      }

      const sourceFloating = this.floatingByChannel[fromChannelId] || {};
      const nextFloating = { ...(this.floatingByChannel[toChannelId] || {}) };
      let floatingChanged = false;
      Object.entries(sourceFloating).forEach(([windowId, state]) => {
        if (!targetFormIds.has(state.formId) || nextFloating[windowId]) {
          return;
        }
        nextFloating[windowId] = { ...state };
        this.zCounter = Math.max(this.zCounter, state.zIndex);
        floatingChanged = true;
      });
      if (floatingChanged) {
        this.floatingByChannel = {
          ...this.floatingByChannel,
          [toChannelId]: nextFloating,
        };
      }
    },
    consumePendingSharedWindowCarry(channelId: string) {
      if (!channelId || this.currentChannelId !== channelId) {
        return;
      }
      const fromChannelId = this.pendingSharedWindowCarryFromChannelId;
      if (!fromChannelId || fromChannelId === channelId) {
        return;
      }
      this.carrySharedRuntimeState(fromChannelId, channelId);
      this.pendingSharedWindowCarryFromChannelId = null;
    },
    openDrawer() {
      this.drawerVisible = true;
      if (this.visibleChannelId) {
        this.markAttention(this.visibleChannelId, false);
      }
    },
    closeDrawer() {
      this.drawerVisible = false;
    },
    toggleDrawer(force?: boolean) {
      if (typeof force === 'boolean') {
        this.drawerVisible = force;
      } else {
        this.drawerVisible = !this.drawerVisible;
      }
      if (this.drawerVisible && this.visibleChannelId) {
        this.markAttention(this.visibleChannelId, false);
      }
    },
    markAttention(channelId: string, flag: boolean) {
      if (!channelId) {
        return;
      }
      if (!flag && !this.attentionChannels[channelId]) {
        return;
      }
      this.attentionChannels = {
        ...this.attentionChannels,
        [channelId]: flag,
      };
    },
    setSelected(formIds: string[]) {
      this.selectedFormIds = [...new Set(formIds)];
    },
    toggleSelection(formId: string) {
      if (!formId) {
        return;
      }
      if (this.selectedFormIds.includes(formId)) {
        this.selectedFormIds = this.selectedFormIds.filter((id) => id !== formId);
      } else {
        this.selectedFormIds = [...this.selectedFormIds, formId];
      }
    },
    isReadonlyForm(form: ChannelIForm) {
      return !!form?.readonly;
    },
    getForm(channelId: string | null, formId: string) {
      if (!channelId) {
        return undefined;
      }
      return (this.formsByChannel[channelId] || []).find((item) => item.id === formId);
    },
    resolveWindowId(formId: string, windowId?: string) {
      if (windowId) {
        return windowId;
      }
      return resolveDefaultWindowId(formId);
    },
    createWindowId(formId: string) {
      this.windowCounter += 1;
      return `${formId}::${this.windowCounter}`;
    },
    getWindowFormId(windowId: string, channelId?: string | null) {
      const targetChannel = channelId ?? this.visibleChannelId;
      if (!targetChannel) {
        return undefined;
      }
      const panel = this.panelsByChannel[targetChannel]?.[windowId];
      if (panel) {
        return panel.formId;
      }
      const floating = this.floatingByChannel[targetChannel]?.[windowId];
      if (floating) {
        return floating.formId;
      }
      const host = this.embedHostsByChannel[targetChannel]?.[windowId];
      return host?.formId;
    },
    ensurePanelMap(channelId: string) {
      if (!this.panelsByChannel[channelId]) {
        this.panelsByChannel = {
          ...this.panelsByChannel,
          [channelId]: {},
        };
      }
      if (!this.floatingByChannel[channelId]) {
        this.floatingByChannel = {
          ...this.floatingByChannel,
          [channelId]: {},
        };
      }
    },
    openPanel(formId: string, options?: Partial<PanelState>, channelIdOverride?: string | null) {
      const channelId = channelIdOverride ?? this.visibleChannelId;
      if (!channelId || !formId) {
        return;
      }
      this.ensurePanelMap(channelId);
      const windowId = this.resolveWindowId(formId, options?.windowId);
      const form = this.getForm(channelId, formId);
      const baseHeight = options?.height ?? form?.defaultHeight ?? 360;
      const collapsed = options?.collapsed ?? form?.defaultCollapsed ?? false;
      const panel: PanelState = {
        windowId,
        formId,
        height: Math.max(1, Math.round(baseHeight)),
        collapsed,
        forcing: !!options?.forcing,
        fromPush: !!options?.fromPush,
        autoPlayHint: !!options?.autoPlayHint,
        autoUnmuteHint: !!options?.autoUnmuteHint,
      };
      this.panelsByChannel[channelId] = {
        ...this.panelsByChannel[channelId],
        [windowId]: panel,
      };
    },
    closePanel(windowId: string) {
      const channelId = this.visibleChannelId;
      if (!channelId || !this.panelsByChannel[channelId]) {
        return;
      }
      const next = { ...this.panelsByChannel[channelId] };
      delete next[windowId];
      this.panelsByChannel = {
        ...this.panelsByChannel,
        [channelId]: next,
      };
    },
    togglePanelCollapse(windowId: string) {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        return;
      }
      const current = this.panelsByChannel[channelId]?.[windowId];
      if (!current) {
        return;
      }
      current.collapsed = !current.collapsed;
    },
    resizePanel(windowId: string, height: number) {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        return;
      }
      const current = this.panelsByChannel[channelId]?.[windowId];
      if (!current) {
        return;
      }
      current.height = Math.max(1, Math.round(height));
    },
    openFloating(formId: string, options?: Partial<FloatingState>, channelIdOverride?: string | null) {
      const channelId = channelIdOverride ?? this.visibleChannelId;
      if (!channelId || !formId) {
        return;
      }
      this.ensurePanelMap(channelId);
      const windowId = this.resolveWindowId(formId, options?.windowId);
      const form = this.getForm(channelId, formId);
      const desiredWidth = Math.max(1, Math.round(options?.width ?? form?.defaultWidth ?? 640));
      const desiredHeight = Math.max(1, Math.round(options?.height ?? form?.defaultHeight ?? 360));
      const maxSize = resolveMaxFloatingSize();
      const viewport = resolveViewport();
      const isMobileViewport = viewport.width < MOBILE_VIEWPORT_WIDTH;
      const baseWidth = isMobileViewport ? maxSize.width : desiredWidth;
      const baseHeight = isMobileViewport ? maxSize.height : desiredHeight;
      const size = clampSize(baseWidth, baseHeight);
      const position = resolveDefaultPosition(size.width, size.height, options);
      const clamped = clampPosition(position.x, position.y, size.width, size.height);
      const state: FloatingState = {
        windowId,
        formId,
        width: size.width,
        height: size.height,
        x: clamped.x,
        y: clamped.y,
        minimized: !!options?.minimized,
        zIndex: ++this.zCounter,
        collapsed: !!options?.collapsed,
        forcing: !!options?.forcing,
        fromPush: !!options?.fromPush,
        autoPlayHint: !!options?.autoPlayHint,
        autoUnmuteHint: !!options?.autoUnmuteHint,
        floating: true,
      };
      this.floatingByChannel[channelId] = {
        ...this.floatingByChannel[channelId],
        [windowId]: state,
      };
    },
    closeFloating(windowId: string) {
      const channelId = this.visibleChannelId;
      if (!channelId || !this.floatingByChannel[channelId]) {
        return;
      }
      const next = { ...this.floatingByChannel[channelId] };
      delete next[windowId];
      this.floatingByChannel = {
        ...this.floatingByChannel,
        [channelId]: next,
      };
    },
    closeInstancesByFormId(formId: string, channelId?: string | null) {
      const targetChannel = channelId ?? this.visibleChannelId;
      if (!targetChannel || !formId) {
        return;
      }
      const panels = this.panelsByChannel[targetChannel];
      if (panels) {
        const nextPanels: Record<string, PanelState> = {};
        Object.entries(panels).forEach(([windowId, state]) => {
          if (state.formId !== formId) {
            nextPanels[windowId] = state;
          }
        });
        this.panelsByChannel = {
          ...this.panelsByChannel,
          [targetChannel]: nextPanels,
        };
      }
      const floating = this.floatingByChannel[targetChannel];
      if (floating) {
        const nextFloating: Record<string, FloatingState> = {};
        Object.entries(floating).forEach(([windowId, state]) => {
          if (state.formId !== formId) {
            nextFloating[windowId] = state;
          }
        });
        this.floatingByChannel = {
          ...this.floatingByChannel,
          [targetChannel]: nextFloating,
        };
      }
      const hostRegistry = this.embedHostsByChannel[targetChannel];
      if (hostRegistry) {
        const nextHosts: Record<string, EmbedHostEntry> = {};
        Object.entries(hostRegistry).forEach(([windowId, registry]) => {
          if (registry.formId !== formId) {
            nextHosts[windowId] = registry;
          }
        });
        this.embedHostsByChannel = {
          ...this.embedHostsByChannel,
          [targetChannel]: nextHosts,
        };
      }
    },
    toggleFloatingMinimize(windowId: string) {
      const state = this.getFloatingState(windowId);
      if (!state) {
        return;
      }
      state.minimized = !state.minimized;
      if (!state.minimized) {
        this.updateFloatingPosition(windowId, state.x, state.y);
      }
      this.bringFloatingToFront(windowId);
    },
    updateFloatingPosition(windowId: string, x: number, y: number, minimizedSize?: { width: number; height: number }) {
      const state = this.getFloatingState(windowId);
      if (!state) {
        return;
      }
      const clampWidth = state.minimized ? minimizedSize?.width || FLOATING_BADGE_SIZE : state.width;
      const clampHeight = state.minimized ? minimizedSize?.height || FLOATING_BADGE_SIZE : state.height;
      const clamped = clampPosition(x, y, clampWidth, clampHeight);
      state.x = clamped.x;
      state.y = clamped.y;
    },
    updateFloatingSize(windowId: string, width: number, height: number) {
      const state = this.getFloatingState(windowId);
      if (!state) {
        return;
      }
      const size = clampSize(width, height);
      state.width = size.width;
      state.height = size.height;
      const clamped = clampPosition(state.x, state.y, state.width, state.height);
      state.x = clamped.x;
      state.y = clamped.y;
    },
    updateFloatingRect(windowId: string, rect: { x: number; y: number; width: number; height: number }) {
      const state = this.getFloatingState(windowId);
      if (!state) {
        return;
      }
      const size = clampSize(rect.width, rect.height);
      const clamped = clampPosition(rect.x, rect.y, size.width, size.height);
      state.width = size.width;
      state.height = size.height;
      state.x = clamped.x;
      state.y = clamped.y;
    },
    fitFloatingToViewport(windowId: string) {
      const state = this.getFloatingState(windowId);
      if (!state) {
        return;
      }
      const maxSize = resolveMaxFloatingSize();
      const clamped = clampPosition(FLOATING_PADDING_X, FLOATING_MIN_Y, maxSize.width, maxSize.height);
      state.width = maxSize.width;
      state.height = maxSize.height;
      state.x = clamped.x;
      state.y = clamped.y;
      state.minimized = false;
      this.bringFloatingToFront(windowId);
    },
    bringFloatingToFront(windowId: string) {
      const state = this.getFloatingState(windowId);
      if (!state) {
        return;
      }
      state.zIndex = ++this.zCounter;
    },
    getFloatingState(windowId: string): FloatingState | undefined {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        return undefined;
      }
      return this.floatingByChannel[channelId]?.[windowId];
    },
    async createForm(payload: Partial<ChannelIForm> & { name: string }): Promise<ChannelIForm | undefined> {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        throw new Error('未选择频道');
      }
      this.saving = true;
      try {
        const { data } = await api.post<{ item?: ChannelIForm }>(`api/v1/channels/${channelId}/iforms`, payload);
        await this.ensureForms(channelId, true);
        return data?.item;
      } finally {
        this.saving = false;
      }
    },
    async updateForm(formId: string, payload: Record<string, unknown>) {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        throw new Error('未选择频道');
      }
      this.saving = true;
      try {
        await api.patch(`api/v1/channels/${channelId}/iforms/${formId}`, payload);
        await this.ensureForms(channelId, true);
      } finally {
        this.saving = false;
      }
    },
    async deleteForm(formId: string) {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        throw new Error('未选择频道');
      }
      await api.delete(`api/v1/channels/${channelId}/iforms/${formId}`);
      await this.ensureForms(channelId, true);
      this.closeInstancesByFormId(formId, channelId);
    },
    async pushStates(states: ChannelIFormStatePayload[], options?: { targetUserIds?: string[]; force?: boolean }) {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        throw new Error('未选择频道');
      }
      if (!states.length) {
        throw new Error('至少选择一个控件');
      }
      await api.post(`api/v1/channels/${channelId}/iforms/push`, {
        states,
        force: options?.force,
        targetUserIds: options?.targetUserIds,
      });
    },
    async toggleWorldShare(formIds: string[], enabled: boolean) {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        throw new Error('未选择频道');
      }
      if (!this.canManageWorldShared) {
        throw new Error('没有权限管理世界共享 iForm');
      }
      const normalizedFormIds = [...new Set(
        formIds
          .map((item) => String(item || '').trim())
          .filter((item) => !!item),
      )];
      if (!normalizedFormIds.length) {
        throw new Error('至少选择一个可共享控件');
      }
      await api.post(`api/v1/channels/${channelId}/iforms/world-share`, {
        formIds: normalizedFormIds,
        enabled,
      });
      await this.ensureForms(channelId, true);
    },
    async migrateForms(targetIds: string[], formIds: string[], mode: 'copy' | 'move') {
      const channelId = this.visibleChannelId;
      if (!channelId) {
        throw new Error('未选择频道');
      }
      if (!targetIds.length) {
        throw new Error('请选择目标频道');
      }
      this.migrating = true;
      try {
        await api.post(`api/v1/channels/${channelId}/iforms/migrate`, {
          targetChannelIds: targetIds,
          formIds,
          mode,
        });
        await this.ensureForms(channelId, true);
      } finally {
        this.migrating = false;
      }
    },
    applySnapshot(channelId: string, payload?: ChannelIFormEventPayload) {
      const forms = payload?.forms || [];
      this.formsByChannel = {
        ...this.formsByChannel,
        [channelId]: forms,
      };
      if (channelId === this.visibleChannelId) {
        this.markAttention(channelId, false);
      }
      this.cleanRuntimeState(channelId);
      if (this.visibleChannelId === channelId) {
        this.selectedFormIds = this.selectedFormIds.filter((id) => forms.some((form) => form.id === id));
      }
    },
    applyPush(channelId: string, payload?: ChannelIFormEventPayload) {
      const states = payload?.states || (payload?.state ? [payload.state] : []);
      if (!states.length) {
        return;
      }
      this.mergeForms(channelId, payload?.forms);
      if (this.visibleChannelId !== channelId) {
        this.markAttention(channelId, true);
      }
      states.forEach((state) => {
        const windowId = this.resolveWindowId(state.formId, state.windowId);
        if (state.floating) {
          this.openFloating(state.formId, {
            windowId,
            width: state.width,
            height: state.height,
            x: state.x,
            y: state.y,
            minimized: state.minimized,
            forcing: !!state.force,
            fromPush: true,
            autoPlayHint: !!state.autoPlay,
            autoUnmuteHint: !!state.autoUnmute,
          }, channelId);
        } else {
          this.openPanel(state.formId, {
            windowId,
            height: state.height,
            collapsed: !!state.collapsed,
            forcing: !!state.force,
            fromPush: true,
            autoPlayHint: !!state.autoPlay,
            autoUnmuteHint: !!state.autoUnmute,
          }, channelId);
        }
      });
    },
    mergeForms(channelId: string, forms?: ChannelIForm[]) {
      if (!forms?.length) {
        return;
      }
      const existing = this.formsByChannel[channelId] || [];
      const map = new Map(existing.map((item) => [item.id, item]));
      forms.forEach((item) => {
        if (!item) {
          return;
        }
        const prev = map.get(item.id) || {};
        map.set(item.id, { ...prev, ...item });
      });
      this.formsByChannel = {
        ...this.formsByChannel,
        [channelId]: Array.from(map.values()),
      };
    },
    handleGatewayEvent(event: { type?: string; channel?: { id?: string }; iform?: ChannelIFormEventPayload }) {
      const channelId = event?.channel?.id;
      if (!channelId) {
        return;
      }
      if (event.type === 'channel-iform-updated') {
        this.applySnapshot(channelId, event.iform);
        return;
      }
      if (event.type === 'channel-iform-pushed') {
        this.applyPush(channelId, event.iform);
      }
    },
    cleanRuntimeState(channelId: string) {
      const forms = this.formsByChannel[channelId] || [];
      const validIds = new Set(forms.map((item) => item.id));
      const panels = this.panelsByChannel[channelId];
      if (panels) {
        const nextPanels: Record<string, PanelState> = {};
        Object.entries(panels).forEach(([windowId, state]) => {
          if (validIds.has(state.formId)) {
            nextPanels[windowId] = state;
          }
        });
        this.panelsByChannel = {
          ...this.panelsByChannel,
          [channelId]: nextPanels,
        };
      }
      const floating = this.floatingByChannel[channelId];
      if (floating) {
        const nextFloating: Record<string, FloatingState> = {};
        Object.entries(floating).forEach(([windowId, state]) => {
          if (validIds.has(state.formId)) {
            nextFloating[windowId] = state;
          }
        });
        this.floatingByChannel = {
          ...this.floatingByChannel,
          [channelId]: nextFloating,
        };
      }
      const hostRegistry = this.embedHostsByChannel[channelId];
      if (hostRegistry) {
        const nextHosts: Record<string, EmbedHostEntry> = {};
        Object.entries(hostRegistry).forEach(([windowId, registry]) => {
          if (validIds.has(registry.formId)) {
            nextHosts[windowId] = registry;
          }
        });
        this.embedHostsByChannel = {
          ...this.embedHostsByChannel,
          [channelId]: nextHosts,
        };
      }
    },
    registerEmbedHost(windowId: string, formId: string, el: HTMLElement, surface: IFormSurface, channelId?: string | null) {
      const targetChannel = channelId ?? this.visibleChannelId;
      if (!targetChannel || !windowId || !formId || !el) {
        return;
      }
      const host = markRaw(el);
      this.ensureHostRegistry(targetChannel, windowId, formId);
      const registry = this.embedHostsByChannel[targetChannel];
      const current = registry[windowId];
      if (current && current.formId === formId && current[surface] === host) {
        return;
      }
      const nextSurface: EmbedHostEntry = {
        ...(current || { formId }),
        formId,
        [surface]: host,
      };
      this.embedHostsByChannel = {
        ...this.embedHostsByChannel,
        [targetChannel]: {
          ...registry,
          [windowId]: nextSurface,
        },
      };
    },
    unregisterEmbedHost(windowId: string, surface: IFormSurface, el?: HTMLElement | null, channelId?: string | null) {
      const targetChannel = channelId ?? this.visibleChannelId;
      if (!targetChannel) {
        return;
      }
      const registry = this.embedHostsByChannel[targetChannel];
      if (!registry?.[windowId]) {
        return;
      }
      const current = registry[windowId];
      if (!current[surface]) {
        return;
      }
      if (el && current[surface] && current[surface] !== el) {
        return;
      }
      const nextSurface: EmbedHostEntry = {
        ...current,
        [surface]: null,
      };
      const hasAny = nextSurface.floating || nextSurface.panel || nextSurface.drawer;
      const nextRegistry = { ...registry };
      if (hasAny) {
        nextRegistry[windowId] = nextSurface;
      } else {
        delete nextRegistry[windowId];
      }
      this.embedHostsByChannel = {
        ...this.embedHostsByChannel,
        [targetChannel]: nextRegistry,
      };
    },
    resolveEmbedHost(windowId: string, channelId?: string | null): HTMLElement | null {
      const targetChannel = channelId ?? this.visibleChannelId;
      if (!targetChannel) {
        return null;
      }
      const registry = this.embedHostsByChannel[targetChannel]?.[windowId];
      if (!registry) {
        return null;
      }
      const hasFloating = !!this.floatingByChannel[targetChannel]?.[windowId];
      const hasPanel = !!this.panelsByChannel[targetChannel]?.[windowId];
      if (hasFloating) {
        return registry.floating || registry.panel || registry.drawer || null;
      }
      if (hasPanel) {
        return registry.panel || registry.floating || registry.drawer || null;
      }
      return registry.floating || registry.panel || registry.drawer || null;
    },
    ensureHostRegistry(channelId: string, windowId: string, formId: string) {
      if (!this.embedHostsByChannel[channelId]) {
        this.embedHostsByChannel = {
          ...this.embedHostsByChannel,
          [channelId]: {},
        };
      }
      if (!this.embedHostsByChannel[channelId][windowId]) {
        this.embedHostsByChannel = {
          ...this.embedHostsByChannel,
          [channelId]: {
            ...this.embedHostsByChannel[channelId],
            [windowId]: { formId },
          },
        };
      } else if (formId && this.embedHostsByChannel[channelId][windowId].formId !== formId) {
        this.embedHostsByChannel[channelId][windowId].formId = formId;
      }
    },
  },
});

const FLOATING_MIN_WIDTH = 240;
const FLOATING_MIN_HEIGHT = 200;
const FLOATING_PADDING_X = 16;
const FLOATING_PADDING_Y = 16;
const FLOATING_MIN_Y = 48;
const FLOATING_BADGE_SIZE = 48;
const MOBILE_VIEWPORT_WIDTH = 768;
const DEFAULT_WINDOW_SUFFIX = 'default';

function resolveViewport() {
  if (typeof window === 'undefined') {
    return { width: 1280, height: 720 };
  }
  return { width: window.innerWidth || 1280, height: window.innerHeight || 720 };
}

function resolveDefaultWindowId(formId: string) {
  return `${formId}::${DEFAULT_WINDOW_SUFFIX}`;
}

function resolveStoreVisibleChannelId(
  chat: ReturnType<typeof useChatStore>,
  currentChannelId: string | null,
  lastNonPrivateChannelId: string | null,
) {
  const currentChannel = currentChannelId ? chat.findChannelById(currentChannelId) : null;
  return resolveIFormVisibleChannelId({
    currentChannelId,
    currentChannelIsPrivate: currentChannelId ? isPrivateIFormChannel(currentChannel) : null,
    lastNonPrivateChannelId,
  });
}

function resolveMaxFloatingSize() {
  const viewport = resolveViewport();
  return {
    width: Math.max(FLOATING_MIN_WIDTH, viewport.width - FLOATING_PADDING_X * 2),
    height: Math.max(FLOATING_MIN_HEIGHT, viewport.height - FLOATING_MIN_Y - FLOATING_PADDING_Y),
  };
}

function clampSize(width: number, height: number) {
  const maxSize = resolveMaxFloatingSize();
  return {
    width: Math.min(Math.max(FLOATING_MIN_WIDTH, Math.round(width)), maxSize.width),
    height: Math.min(Math.max(FLOATING_MIN_HEIGHT, Math.round(height)), maxSize.height),
  };
}

function resolveDefaultPosition(width: number, height: number, options?: Partial<FloatingState>) {
  if (typeof window === 'undefined') {
    return { x: options?.x ?? 120, y: options?.y ?? 120 };
  }
  const viewportWidth = window.innerWidth || 1280;
  const viewportHeight = window.innerHeight || 720;
  const defaultX = Math.max(FLOATING_PADDING_X, (viewportWidth - width) / 2);
  const defaultY = Math.max(FLOATING_MIN_Y, (viewportHeight - height) / 3);
  return {
    x: options?.x ?? defaultX,
    y: options?.y ?? defaultY,
  };
}

function clampPosition(x: number, y: number, width: number, height: number) {
  if (typeof window === 'undefined') {
    return { x, y };
  }
  const maxX = Math.max(FLOATING_PADDING_X, window.innerWidth - width - FLOATING_PADDING_X);
  const maxY = Math.max(FLOATING_MIN_Y, window.innerHeight - height - FLOATING_PADDING_Y);
  return {
    x: Math.min(Math.max(x, FLOATING_PADDING_X), maxX),
    y: Math.min(Math.max(y, FLOATING_MIN_Y), maxY),
  };
}
