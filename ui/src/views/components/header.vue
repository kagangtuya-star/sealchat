<script setup lang="tsx">
import { chatEvent, useChatStore } from '@/stores/chat';
import { useUserStore } from '@/stores/user';
import { api } from '@/stores/_config';
import { ArrowLeft, LayoutSidebarLeftCollapse, LayoutSidebarLeftExpand, Plus, Users, Palette, Photo, Send } from '@vicons/tabler';
import { AppsOutline, MusicalNotesOutline, SearchOutline, BrowsersOutline, NotificationsOutline, DocumentTextOutline, ChatbubblesOutline } from '@vicons/ionicons5';
import { NIcon, useDialog, useMessage } from 'naive-ui';
import { computed, ref, shallowRef, type Component, h, defineAsyncComponent, onBeforeUnmount, onMounted, watch, withDefaults } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import Notif from '../notif.vue'
import UserProfile from './user-profile.vue'
import Avatar from '@/components/avatar.vue';
// import AdminSettings from './admin-settings.vue'
import { useI18n } from 'vue-i18n'
import { setLocale, setLocaleByNavigator } from '@/lang';
import { canCreateChannelSession } from '@/utils/channelCreateGuard';
import UserPresencePopover from '../chat/components/UserPresencePopover.vue';
import { useChannelSearchStore } from '@/stores/channelSearch';
import { useChannelImagesStore } from '@/stores/channelImages';
import AudioDrawer from '@/components/audio/AudioDrawer.vue';
import SoundboardWindow from '@/features/soundboard/SoundboardWindow.vue';
import { useAudioStudioStore } from '@/stores/audioStudio';
import { useIFormStore } from '@/stores/iform';
import { sortObserverRoleOptions } from '@/utils/observerRoleOptions';
import { useDisplayStore } from '@/stores/display';
import { resolveOtherChannelUnreadAggregate } from './channelAggregateBadge';
import ObserverFilterModal from './ObserverFilterModal.vue';
import { connectApi, connectLaunchUrl, type ConnectLaunchSite } from '@/api/connect';
import { useChannelDiscussionStore } from '@/features/channel-discussion/store';

const AdminSettings = defineAsyncComponent(() => import('../admin/admin-settings.vue'));

const { t } = useI18n()

const props = withDefaults(defineProps<{ sidebarCollapsed?: boolean; workbenchActive?: boolean }>(), {
  sidebarCollapsed: false,
  workbenchActive: false,
})

const sidebarCollapsed = computed(() => props.sidebarCollapsed)

const emit = defineEmits<{
  (e: 'toggle-sidebar'): void
}>()

const notifShow = ref(false)
const userProfileShow = ref(false)
const userProfileOpenAISettings = ref(false)
const adminShow = ref(false)
const adminInitialTab = ref<'basic' | 'update'>('basic')
const inputStatsShow = ref(false)
const inputStatsLoading = ref(false)
const inputStatsComponent: import('vue').ShallowRef<Component | null> = shallowRef(null)
const appNotificationSettingsShow = ref(false)
const appNotificationSettingsLoading = ref(false)
const appNotificationSettingsSaving = ref(false)
const serverChanTesting = ref(false)
const barkTesting = ref(false)
const meowTesting = ref(false)
const manualAuthorizationCodeLoading = ref(false)
const manualAuthorizationCode = ref('')
const manualAuthorizationCodeExpiresAt = ref('')
const appNotificationSettings = ref({
  world_whitelist_enabled: false,
  world_whitelist_ids: [] as string[],
  server_chan_enabled: false,
  server_chan_send_key: '',
  server_chan_configured: false,
  bark_enabled: false,
  bark_device_key: '',
  bark_server_url: '',
  bark_configured: false,
  meow_enabled: false,
  meow_nickname: '',
  meow_configured: false,
})
const chat = useChatStore();
const user = useUserStore();
const router = useRouter();
const route = useRoute();
const channelSearch = useChannelSearchStore();
const channelImages = useChannelImagesStore();
const audioStudio = useAudioStudioStore();
const iFormStore = useIFormStore();
const display = useDisplayStore();
iFormStore.bootstrap();

const timelineItems = ref<any[]>([]);
const timelineLoading = ref(false);
const notifTimer = ref<number | null>(null);
const isAdmin = computed(() => !!user.checkPerm('mod_admin'));
const canCreateChannel = computed(() => canCreateChannelSession({
  token: user.token,
  isObserver: chat.isObserver,
  observerMode: chat.observerMode,
  observerWorldId: chat.observerWorldId,
}));
const hasUnreadUpdate = computed(() => timelineItems.value.some((item) => item?.type === 'system.update' && !item?.isRead));
const showNotifBell = computed(() => isAdmin.value && (hasUnreadUpdate.value || notifShow.value));

const channelTitle = computed(() => {
  const raw = chat.curChannel?.name;
  const name = typeof raw === 'string' ? raw.trim() : '';
  return name ? `# ${name}` : t('headText');
});
const isMobileUa = typeof navigator !== 'undefined'
  && /Android|webOS|iPhone|iPad|iPod|BlackBerry|IEMobile|Opera Mini/i.test(navigator.userAgent);
const channelTitleExpanded = ref(false);
const channelTitleButton = ref<HTMLElement | null>(null);
const dismissChannelTitle = (event: PointerEvent) => {
  if (!channelTitleButton.value?.contains(event.target as Node)) channelTitleExpanded.value = false;
};
watch(() => chat.curChannel?.id, () => { channelTitleExpanded.value = false; });

const channelAggregateBadge = computed(() => {
  if (!display.settings.channelAggregateBadgeEnabled) {
    return { visible: false, count: 0, label: '' };
  }
  return resolveOtherChannelUnreadAggregate({
    currentChannelId: chat.curChannel?.id || '',
    unreadCountMap: chat.unreadCountMap,
    channelTree: chat.currentWorldChannels,
  });
});

const currentWorldName = computed(() => chat.currentWorld?.name || '未选择世界');
const isObserver = computed(() => chat.isObserver);

const openBattleSummaryFromHeader = () => {
  chatEvent.emit('open-battle-summary');
};

const openWorldLobby = () => {
  router.push({ name: 'world-lobby' });
};

const openWorldDetail = () => {
  if (!chat.currentWorldId) {
    openWorldLobby();
    return;
  }
  router.push({ name: 'world-detail', params: { worldId: chat.currentWorldId } });
};

const goLogin = () => {
  router.push({ name: 'user-signin', query: { redirect: route.fullPath } });
};

const openDisplaySettings = () => {
  chatEvent.emit('open-display-settings');
};

const refreshTimeline = async () => {
  if (!isAdmin.value) {
    timelineItems.value = [];
    return;
  }
  timelineLoading.value = true;
  try {
    const resp = await user.timelineList();
    timelineItems.value = resp.data.items || [];
  } catch (err) {
    console.error(err);
  } finally {
    timelineLoading.value = false;
  }
};

const markUpdateRead = async () => {
  const unreadIds = timelineItems.value
    .filter((item) => item?.type === 'system.update' && !item?.isRead)
    .map((item) => item.id)
    .filter((id) => !!id);
  if (!unreadIds.length) return;
  try {
    await user.timelineMarkRead(unreadIds);
    timelineItems.value = timelineItems.value.map((item) => {
      if (unreadIds.includes(item.id)) {
        return { ...item, isRead: true };
      }
      return item;
    });
  } catch (err) {
    console.error(err);
  }
};

const toggleNotifPanel = () => {
  userProfileShow.value = false;
  adminShow.value = false;
  notifShow.value = !notifShow.value;
};

const openAdminUpdateSettings = () => {
  notifShow.value = false;
  userProfileShow.value = false;
  inputStatsShow.value = false;
  adminInitialTab.value = 'update';
  adminShow.value = true;
};

const iFormButtonActive = computed(() => iFormStore.drawerVisible || iFormStore.hasInlinePanels || iFormStore.hasFloatingWindows);
const iFormHasAttention = computed(() => iFormStore.hasAttention);

// 平台认可的外部网站入口；打开后由网站发起 SealChat Connect 登录并自动完成认证。
const connectSites = ref<ConnectLaunchSite[]>([]);
let connectSitesRequest = 0;
const refreshConnectSites = async () => {
  const request = ++connectSitesRequest;
  const userId = user.info.id;
  if (!userId) return;
  try {
    const items = (await connectApi.sites()).data.items;
    if (request === connectSitesRequest && user.info.id === userId) connectSites.value = items;
  } catch {
    // 入口列表只是便捷功能，读取失败时不打扰用户。
  }
};
watch(() => user.info.id, () => {
  connectSites.value = [];
  void refreshConnectSites();
}, { immediate: true });
const onUserMenuShow = (show: boolean) => {
  if (show) void refreshConnectSites();
};

const options = computed(() => [
  {
    label: t('headerMenu.profile'),
    key: 'profile',
  },
  {
    label: t('headerMenu.inputStats'),
    key: 'inputStats',
  },
  {
    label: t('headerMenu.display'),
    key: 'display',
  },
  {
    label: t('headerMenu.appNotification'),
    key: 'appNotification',
  },
  connectSites.value.length ? {
    label: t('headerMenu.connectSites'),
    key: 'connect',
    children: connectSites.value.map(site => ({ label: site.name, key: `connect:${site.id}` })),
  } : null,
  user.checkPerm('mod_admin') ? {
    label: t('headerMenu.admin'),
    key: 'admin',
    // icon: renderIcon(UserIcon)
  } : null,
  {
    label: t('headerMenu.lang'),
    key: 'lang',
    children: [
      {
        label: t('headerMenu.langAuto'),
        key: 'lang:auto'
      },
      {
        label: '简体中文',
        key: 'lang:zh-cn'
      },
      {
        label: 'English',
        key: 'lang:en'
      },
      {
        label: '日本語',
        key: 'lang:ja'
      }
    ]
    // icon: renderIcon(UserIcon)
  },
  // {
  //   label: t('headerMenu.notice'),
  //   key: 'notice',
  //   // icon: renderIcon(UserIcon)
  // },
  {
    label: t('headerMenu.logout'),
    key: 'logout',
    // icon: renderIcon(LogoutIcon)
  }
].filter(i => i != null))

const ensureInputStatsLoaded = async () => {
  if (inputStatsComponent.value || inputStatsLoading.value) {
    return
  }
  inputStatsLoading.value = true
  try {
    inputStatsComponent.value = (await import('./InputStats.vue')).default
  } catch (err) {
    console.error('load input stats component failed', err)
    inputStatsShow.value = false
  } finally {
    inputStatsLoading.value = false
  }
}

const toggleInputStats = async () => {
  notifShow.value = false
  adminShow.value = false
  userProfileShow.value = false

  if (inputStatsShow.value) {
    inputStatsShow.value = false
    return
  }

  inputStatsShow.value = true
  await ensureInputStatsLoaded()
}

const loadAppNotificationSettings = async () => {
  appNotificationSettingsLoading.value = true
  try {
    const response = await api.get('/api/v1/app-notification/settings')
    const data = response.data || {}
    appNotificationSettings.value = {
      world_whitelist_enabled: data.world_whitelist_enabled === true,
      world_whitelist_ids: Array.isArray(data.world_whitelist_ids)
        ? data.world_whitelist_ids.map((id: unknown) => String(id || '').trim()).filter(Boolean)
        : [],
      server_chan_enabled: data.server_chan_enabled === true,
      server_chan_send_key: '',
      server_chan_configured: data.server_chan_configured === true,
      bark_enabled: data.bark_enabled === true,
      bark_device_key: '',
      bark_server_url: typeof data.bark_server_url === 'string' ? data.bark_server_url : '',
      bark_configured: data.bark_configured === true,
      meow_enabled: data.meow_enabled === true,
      meow_nickname: '',
      meow_configured: data.meow_configured === true,
    }
  } catch (error) {
    console.error('load app notification settings failed', error)
    message.error(t('appNotificationSettings.loadFailed'))
  } finally {
    appNotificationSettingsLoading.value = false
  }
}

const openAppNotificationSettings = () => {
  notifShow.value = false
  adminShow.value = false
  userProfileShow.value = false
  inputStatsShow.value = false
  appNotificationSettingsShow.value = true
  void loadAppNotificationSettings()
}

const generateManualAuthorizationCode = async () => {
  manualAuthorizationCodeLoading.value = true
  try {
    const response = await api.post('/api/v1/app-notification/manual-code')
    manualAuthorizationCode.value = String(response.data?.code || '')
    manualAuthorizationCodeExpiresAt.value = String(response.data?.expires_at || '')
  } catch (err: any) {
    message.error(err?.response?.data?.message || '生成授权码失败')
  } finally {
    manualAuthorizationCodeLoading.value = false
  }
}

const saveAppNotificationSettings = async () => {
  if (appNotificationSettings.value.world_whitelist_enabled && !appNotificationSettings.value.world_whitelist_ids.length) {
    message.warning(t('appNotificationSettings.selectWorld'))
    return
  }
  if (appNotificationSettings.value.server_chan_enabled && !appNotificationSettings.value.world_whitelist_enabled) {
    message.warning(t('appNotificationSettings.serverChanWhitelistRequired'))
    return
  }
  if (appNotificationSettings.value.server_chan_enabled && !appNotificationSettings.value.server_chan_configured && !appNotificationSettings.value.server_chan_send_key.trim()) {
    message.warning(t('appNotificationSettings.serverChanSendKeyRequired'))
    return
  }
  if (appNotificationSettings.value.bark_enabled && !appNotificationSettings.value.world_whitelist_enabled) {
    message.warning(t('appNotificationSettings.barkWhitelistRequired'))
    return
  }
  if (appNotificationSettings.value.bark_enabled && !appNotificationSettings.value.bark_configured && !appNotificationSettings.value.bark_device_key.trim()) {
    message.warning(t('appNotificationSettings.barkDeviceKeyRequired'))
    return
  }
  if (appNotificationSettings.value.bark_enabled && !appNotificationSettings.value.bark_server_url.trim()) {
    message.warning(t('appNotificationSettings.barkServerURLRequired'))
    return
  }
  if (appNotificationSettings.value.meow_enabled && !appNotificationSettings.value.world_whitelist_enabled) {
    message.warning(t('appNotificationSettings.meowWhitelistRequired'))
    return
  }
  if (appNotificationSettings.value.meow_enabled && !appNotificationSettings.value.meow_configured && !appNotificationSettings.value.meow_nickname.trim()) {
    message.warning(t('appNotificationSettings.meowNicknameRequired'))
    return
  }
  appNotificationSettingsSaving.value = true
  try {
    const response = await api.put('/api/v1/app-notification/settings', appNotificationSettings.value)
    const data = response.data || {}
    appNotificationSettings.value = {
      world_whitelist_enabled: data.world_whitelist_enabled === true,
      world_whitelist_ids: Array.isArray(data.world_whitelist_ids)
        ? data.world_whitelist_ids.map((id: unknown) => String(id || '').trim()).filter(Boolean)
        : [],
      server_chan_enabled: data.server_chan_enabled === true,
      server_chan_send_key: '',
      server_chan_configured: data.server_chan_configured === true,
      bark_enabled: data.bark_enabled === true,
      bark_device_key: '',
      bark_server_url: typeof data.bark_server_url === 'string' ? data.bark_server_url : '',
      bark_configured: data.bark_configured === true,
      meow_enabled: data.meow_enabled === true,
      meow_nickname: '',
      meow_configured: data.meow_configured === true,
    }
    message.success(t('appNotificationSettings.saved'))
    appNotificationSettingsShow.value = false
  } catch (error) {
    console.error('save app notification settings failed', error)
    message.error(t('appNotificationSettings.saveFailed'))
  } finally {
    appNotificationSettingsSaving.value = false
  }
}

watch(() => appNotificationSettings.value.world_whitelist_enabled, (enabled) => {
  if (!enabled) {
    appNotificationSettings.value.server_chan_enabled = false
    appNotificationSettings.value.bark_enabled = false
    appNotificationSettings.value.meow_enabled = false
  }
})

const sendServerChanTest = async () => {
  serverChanTesting.value = true
  try {
    const response = await api.post('/api/v1/app-notification/server-chan/test')
    message.success(response.data?.message || t('appNotificationSettings.serverChanTestSent'))
  } catch (error: any) {
    console.error('send ServerChan test failed', error)
    message.error(error?.response?.data?.message || t('appNotificationSettings.serverChanTestFailed'))
  } finally {
    serverChanTesting.value = false
  }
}

const sendMeowTest = async () => {
  meowTesting.value = true
  try {
    const response = await api.post('/api/v1/app-notification/meow/test')
    message.success(response.data?.message || t('appNotificationSettings.meowTestSent'))
  } catch (error: any) {
    console.error('send MeoW test failed', error)
    message.error(error?.response?.data?.message || t('appNotificationSettings.meowTestFailed'))
  } finally {
    meowTesting.value = false
  }
}

const sendBarkTest = async () => {
  barkTesting.value = true
  try {
    const response = await api.post('/api/v1/app-notification/bark/test')
    message.success(response.data?.message || t('appNotificationSettings.barkTestSent'))
  } catch (error: any) {
    console.error('send Bark test failed', error)
    message.error(error?.response?.data?.message || t('appNotificationSettings.barkTestFailed'))
  } finally {
    barkTesting.value = false
  }
}


const handleSelect = async (key: string | number) => {
  switch (key) {
    case 'notice':
      userProfileShow.value = false;
      adminShow.value = false;
      notifShow.value = !notifShow.value;
      break;

    case 'profile':
      notifShow.value = false;
      adminShow.value = false;
      inputStatsShow.value = false;
      userProfileShow.value = !userProfileShow.value;
      break;

    case 'inputStats':
      await toggleInputStats();
      break;

    case 'display':
      notifShow.value = false;
      userProfileShow.value = false;
      adminShow.value = false;
      inputStatsShow.value = false;
      openDisplaySettings();
      break;

    case 'appNotification':
      openAppNotificationSettings();
      break;

    case 'admin':
      notifShow.value = false;
      userProfileShow.value = false;
      inputStatsShow.value = false;
      adminInitialTab.value = 'basic';
      adminShow.value = !adminShow.value;
      break;

    case 'logout':
      dialog.warning({
        title: t('dialogLogOut.title'),
        content: t('dialogLogOut.content'),
        positiveText: t('dialogLogOut.positiveText'),
        negativeText: t('dialogLogOut.negativeText'),
        onPositiveClick: () => {
          user.logout();
          chat.subject?.unsubscribe();
          router.replace({ name: 'user-signin' });
        },
        onNegativeClick: () => {
        }
      })
      break;

    default:
      if (typeof key == "string" && key.startsWith('connect:')) {
        const site = connectSites.value.find(item => `connect:${item.id}` === key);
        if (site) window.open(connectLaunchUrl(site.id), '_blank', 'noopener');
        break;
      }
      if (typeof key == "string" && key.startsWith('lang:')) {
        if (key == 'lang:auto') {
          setLocaleByNavigator();
        } else {
          setLocale(key.replace('lang:', ''));
        }
      }
      break;
  }
}

const renderIcon = (icon: Component) => {
  return () => {
    return h(NIcon, null, {
      default: () => h(icon)
    })
  }
}

const chOptions = computed(() => {
  const lst = chat.channelTree.map(i => {
    return {
      label: (i.type === 3 || (i as any).isPrivate) ? i.name : `${i.name} (${(i as any).membersCount})`,
      key: i.id,
      icon: undefined as any,
      props: undefined as any,
    }
  })
  lst.push({
    label: t('channelListNew'),
    key: 'new',
    icon: renderIcon(Plus),
    props: { style: { 'font-weight': 'bold' }, disabled: !canCreateChannel.value },
  })
  return lst;
})

const channelSelect = async (key: string) => {
  if (key === 'new') {
    if (!canCreateChannel.value) {
      message.warning('当前会话为只读，不能创建频道');
      return;
    }
    showModal.value = true;
    // chat.channelCreate('测试频道');
    // message.info('暂不支持新建频道');
  } else {
    await chat.channelSwitchTo(key);
  }
}

const message = useMessage()
const usernameOverlap = ref(false);
const dialog = useDialog()

const userDisplayName = computed(() => user.info.nick || user.info.username || '个人中心')

const showModal = ref(false);
const newChannelName = ref('');
const newChannel = async () => {
  if (!newChannelName.value.trim()) {
    message.error(t('dialoChannelgNew.channelNameHint'));
    return;
  }
  await chat.channelCreate(newChannelName.value);
  await chat.channelList();
}

const presencePopoverVisible = ref(false);
const observerCount = ref(0);
const actionRibbonActive = ref(false);
const onlineMembersCount = computed(() => chat.curChannelUsers.length);
const connectionRecoveryPulseKey = ref(0);
const onlineBadgeAnimationKey = ref(0);
const PRESENCE_POPOVER_REFRESH_INTERVAL_MS = 5000;
let presencePopoverRefreshTimer: number | null = null;
let presencePopoverRefreshInFlight: Promise<void> | null = null;

const stopPresencePopoverRefreshLoop = () => {
  if (presencePopoverRefreshTimer) {
    window.clearInterval(presencePopoverRefreshTimer);
    presencePopoverRefreshTimer = null;
  }
};

const startPresencePopoverRefreshLoop = () => {
  if (presencePopoverRefreshTimer) {
    return;
  }
  presencePopoverRefreshTimer = window.setInterval(() => {
    void handlePresenceRefresh({ silent: true });
  }, PRESENCE_POPOVER_REFRESH_INTERVAL_MS);
};

const connectionStatus = computed(() => {
  switch (chat.connectState) {
    case 'connected':
      return {
        state: 'connected' as const,
        label: t('connectState.connected'),
        spinning: false,
      };
    case 'connecting':
      return {
        state: 'connecting' as const,
        label: t('connectState.connecting'),
        spinning: true,
      };
    case 'reconnecting':
      return {
        state: 'reconnecting' as const,
        label: t('connectState.reconnecting', [chat.iReconnectAfterTime]),
        spinning: true,
      };
    case 'disconnected':
      return {
        state: 'disconnected' as const,
        label: t('connectState.disconnected'),
        spinning: false,
      };
    default:
      return {
        state: 'connecting' as const,
        label: t('connectState.connecting'),
        spinning: true,
      };
  }
});

const connectionLatencyMs = computed(() => {
  const latency = Number(chat.lastLatencyMs);
  return Number.isFinite(latency) && latency > 0 ? Math.round(latency) : undefined;
});

const presenceTooltipLabel = computed(() => {
  if (connectionStatus.value.state === 'disconnected') {
    return connectionStatus.value.label;
  }
  return `${connectionStatus.value.label} · ${onlineMembersCount.value} 人在线`;
});

watch(
  () => chat.connectState,
  (state, previousState) => {
    if (state === 'connected' && previousState && previousState !== 'connected') {
      connectionRecoveryPulseKey.value += 1;
    }
  },
);

watch(onlineMembersCount, (count, previousCount) => {
  if (typeof previousCount === 'number' && count !== previousCount) {
    onlineBadgeAnimationKey.value += 1;
  }
});

const handlePresenceRefresh = async (options?: { silent?: boolean }) => {
  if (presencePopoverRefreshInFlight) {
    return presencePopoverRefreshInFlight;
  }

  const task = (async () => {
    const silent = !!options?.silent;
    const selfId = user.info?.id || '';
    try {
      const channelId = chat.curChannel?.id ? String(chat.curChannel.id) : '';
      if (!channelId) {
        observerCount.value = 0;
        chat.curChannelUsers = [];
        chat.clearPresenceMap();
        if (!silent) {
          message.warning('当前无可用频道');
        }
        return;
      }

      const onlineResp = await chat.sendAPI<any>('channel.member.list.online', { channel_id: channelId } as any);
      if (String(chat.curChannel?.id || '') !== channelId) {
        return;
      }
      const onlineItems = Array.isArray(onlineResp?.data?.data) ? onlineResp.data.data : [];
      chat.curChannelUsers = onlineItems;

      const data = await chat.getChannelPresence(channelId);
      if (String(chat.curChannel?.id || '') !== channelId) {
        return;
      }
      const rawObserverCount = Number(data?.observer_count);
      observerCount.value = Number.isFinite(rawObserverCount) && rawObserverCount > 0
        ? Math.floor(rawObserverCount)
        : 0;
      const updatedAt = typeof data?.updated_at === 'number' ? data.updated_at : undefined;
      if (typeof updatedAt === 'number') {
        chat.syncServerTime(updatedAt);
      }
      if (Array.isArray(data?.data)) {
        data.data.forEach((item: any) => {
          const userId = item?.user?.id || item?.user_id;
          if (!userId) {
            return;
          }
          const isSelf = selfId && userId === selfId;
          const lastSeenServer = item?.lastSeen ?? item?.last_seen;
          chat.updatePresence(userId, {
            lastPing: isSelf
              ? Date.now()
              : (typeof lastSeenServer === 'number' ? chat.serverTsToLocal(lastSeenServer) : Date.now()),
            latencyMs: isSelf ? chat.lastLatencyMs : (item?.latency ?? item?.latency_ms ?? 0),
            isFocused: isSelf ? chat.isAppFocused : (item?.focused ?? item?.is_focused ?? false),
          });
        });
      }
      // 立即触发一次新的延迟探测以刷新本端值，避免旧值累加
      chat.measureLatency();
      if (!silent) {
        message.success('状态已刷新');
      }
    } catch (error) {
      if (!silent) {
        message.error('刷新失败');
      } else {
        console.error('自动刷新在线状态失败', error);
      }
    }
  })();

  presencePopoverRefreshInFlight = task.finally(() => {
    presencePopoverRefreshInFlight = null;
  });
  return presencePopoverRefreshInFlight;
};

const searchPanelActive = computed(() => channelSearch.panelVisible);
const toggleChannelSearch = () => {
  channelSearch.togglePanel();
};

// 讨论区列表入口：普通群聊频道显示本频道讨论区，私聊等场景直接显示“我关注的”。
const channelDiscussion = useChannelDiscussionStore();
const discussionListActive = computed(() => channelDiscussion.panelOpen && channelDiscussion.panelView === 'list');
const toggleDiscussionList = () => {
  if (discussionListActive.value) {
    channelDiscussion.closePanel();
    return;
  }
  const channelId = String(chat.curChannel?.id || '');
  const groupChannel = channelId.length > 0 && channelId.length < 30 && !(chat.curChannel as any)?.isPrivate;
  channelDiscussion.openList(groupChannel ? channelId : '', chat.currentWorldId, groupChannel ? 'active' : 'followed');
};

const channelImagesPanelActive = computed(() => channelImages.panelVisible);
const openChannelImagesPanel = () => {
  const channelId = chat.curChannel?.id;
  if (!channelId) {
    message.warning('请先选择一个频道');
    return;
  }
  channelImages.openPanel(channelId);
};

const ROLELESS_FILTER_ID = '__roleless__';
const observerRoleOptions = ref<Array<{ label: string; value: string }>>([]);
let observerRoleRequestSeq = 0;

const observerFilterModalVisible = ref(false);
const observerIcFilterLabel = computed(() => {
  switch (chat.filterState.icFilter) {
    case 'ic':
      return '只看场内';
    case 'ooc':
      return '只看场外';
    default:
      return '全部消息';
  }
});

const cycleObserverIcFilter = () => {
  const order: Array<'all' | 'ic' | 'ooc'> = ['all', 'ic', 'ooc'];
  const idx = order.indexOf(chat.filterState.icFilter);
  const next = order[(idx + 1) % order.length];
  chat.setFilterState({ icFilter: next });
};

const observerRoleFilterValue = computed({
  get: () => Array.isArray(chat.filterState.roleIds) ? chat.filterState.roleIds : [],
  set: (value: string[]) => {
    const normalized = (Array.isArray(value) ? value : [])
      .map((item) => String(item ?? '').trim())
      .filter((item) => item.length > 0);
    chat.setFilterState({ roleIds: normalized });
  },
});

const applyObserverFilters = (filters: {
  icFilter: 'all' | 'ic' | 'ooc';
  showArchived: boolean;
  roleIds: string[];
  whisperOnly: boolean;
  fromTime: number | null;
  toTime: number | null;
}) => {
  chat.setFilterState(filters);
};

const loadObserverRoleOptions = async (channelId?: string | null) => {
  const normalizedChannelId = typeof channelId === 'string' ? channelId.trim() : '';
  if (!isObserver.value || !normalizedChannelId) {
    observerRoleOptions.value = [];
    return;
  }
  const seq = ++observerRoleRequestSeq;
  const observerMode = isObserver.value;
  const identityScopeKey = chat.resolveChannelIdentityScopeKey(normalizedChannelId);
  try {
    const [payload, roleConfig] = await Promise.all([
      chat.channelSpeakerOptions(normalizedChannelId),
      observerMode
        ? Promise.resolve(null)
        : (identityScopeKey && chat.channelIdentityLoadedAt[identityScopeKey]
          ? Promise.resolve(chat.getChannelIcOocRoleConfig(normalizedChannelId))
          : chat.loadChannelIdentities(normalizedChannelId, false)
            .then(() => chat.getChannelIcOocRoleConfig(normalizedChannelId))
            .catch(() => chat.getChannelIcOocRoleConfig(normalizedChannelId))),
    ]);
    if (seq !== observerRoleRequestSeq) {
      return;
    }
    const mapped = (Array.isArray(payload?.items) ? payload.items : [])
      .map((item: any) => ({
        label: item?.label || '未命名角色',
        value: String(item?.id || '').trim(),
      }))
      .filter((item) => item.value.length > 0);
    if (!mapped.some((item) => item.value === ROLELESS_FILTER_ID)) {
      mapped.push({ label: '其他', value: ROLELESS_FILTER_ID });
    }
    observerRoleOptions.value = sortObserverRoleOptions(mapped, roleConfig, ROLELESS_FILTER_ID);
  } catch {
    if (seq === observerRoleRequestSeq) {
      observerRoleOptions.value = [];
    }
  }
};

const openAudioStudio = () => {
  audioStudio.toggleDrawer(true);
};

const handleIFormButtonClick = () => {
  if (!chat.curChannel?.id) {
    return;
  }
  iFormStore.ensureForms(chat.curChannel.id);
  iFormStore.openDrawer();
};

watch(
  [() => chat.currentWorldId, () => chat.curChannel?.id, () => chat.curChannel?.worldId],
  ([worldId, channelId, channelWorldId]) => {
    if (route.path === '/embed') return;
    // 刷新时世界和频道可能同时恢复，切换世界会清空旧频道。
    if (audioStudio.currentWorldId !== (worldId || null)) audioStudio.setCurrentWorld(worldId || null);
    void audioStudio.setActiveChannel(channelWorldId && channelWorldId !== worldId ? null : channelId || null);
  },
  { immediate: true },
);

watch(
  () => chat.curChannel?.id,
  (channelId) => {
    if (isObserver.value) {
      void loadObserverRoleOptions(channelId || '');
    }
  },
  { immediate: true },
);

watch(
  () => isObserver.value,
  (observer) => {
    if (!observer) {
      observerRoleOptions.value = [];
      return;
    }
    void loadObserverRoleOptions(chat.curChannel?.id || '');
  },
  { immediate: true },
);

watch(presencePopoverVisible, (visible, oldVisible) => {
  if (visible && !oldVisible) {
    void handlePresenceRefresh({ silent: true });
    startPresencePopoverRefreshLoop();
    return;
  }
  if (!visible && oldVisible) {
    stopPresencePopoverRefreshLoop();
  }
});

watch(
  () => chat.curChannel?.id,
  (channelId, prevChannelId) => {
    if (channelId === prevChannelId) {
      return;
    }
    observerCount.value = 0;
    if (!channelId) {
      return;
    }
    chat.clearPresenceMap();
    if (presencePopoverVisible.value) {
      void handlePresenceRefresh({ silent: true });
    }
  }
);

const emitOverlayState = (source: string, visible: boolean, prevVisible?: boolean) => {
  if (visible) {
    chatEvent.emit('global-overlay-toggle', { source, open: true } as any);
  } else if (prevVisible) {
    chatEvent.emit('global-overlay-toggle', { source, open: false } as any);
  }
};

watch(adminShow, (visible, prevVisible) => emitOverlayState('admin-settings', visible, prevVisible));
watch(userProfileShow, (visible, prevVisible) => emitOverlayState('user-profile', visible, prevVisible));
watch(notifShow, (visible, prevVisible) => emitOverlayState('notif-panel', visible, prevVisible));
watch(inputStatsShow, (visible, prevVisible) => emitOverlayState('input-stats', visible, prevVisible));
watch(appNotificationSettingsShow, (visible, prevVisible) => emitOverlayState('app-notification-settings', visible, prevVisible));
watch(notifShow, async (visible) => {
  if (!visible || !isAdmin.value) {
    return;
  }
  await refreshTimeline();
  await markUpdateRead();
});

const toggleActionRibbon = () => {
  chatEvent.emit('action-ribbon-toggle');
};

const handleRibbonStateUpdate = (state: boolean) => {
  actionRibbonActive.value = !!state;
};

const handleOpenUserProfile = (payload?: { openAISettings?: boolean }) => {
  notifShow.value = false;
  adminShow.value = false;
  userProfileOpenAISettings.value = payload?.openAISettings === true;
  userProfileShow.value = true;
};

const handleOpenInputStats = () => {
  void toggleInputStats();
};

const handleOpenAppNotificationSettings = () => {
  openAppNotificationSettings();
};

onMounted(() => {
  if (isMobileUa) document.addEventListener('pointerdown', dismissChannelTitle);
  window.addEventListener('focus', refreshConnectSites);
  chatEvent.on('action-ribbon-state', handleRibbonStateUpdate);
  chatEvent.on('open-user-profile', handleOpenUserProfile);
  chatEvent.on('open-input-stats', handleOpenInputStats);
  chatEvent.on('open-app-notification-settings', handleOpenAppNotificationSettings);
  chatEvent.emit('action-ribbon-state-request');
});

onBeforeUnmount(() => {
  if (isMobileUa) document.removeEventListener('pointerdown', dismissChannelTitle);
  ++connectSitesRequest;
  window.removeEventListener('focus', refreshConnectSites);
  stopPresencePopoverRefreshLoop();
  chatEvent.off('action-ribbon-state', handleRibbonStateUpdate);
  chatEvent.off('open-user-profile', handleOpenUserProfile);
  chatEvent.off('open-input-stats', handleOpenInputStats);
  chatEvent.off('open-app-notification-settings', handleOpenAppNotificationSettings);
  if (notifTimer.value) {
    window.clearInterval(notifTimer.value);
    notifTimer.value = null;
  }
});

watch(isAdmin, (value) => {
  if (notifTimer.value) {
    window.clearInterval(notifTimer.value);
    notifTimer.value = null;
  }
  if (!value) {
    timelineItems.value = [];
    return;
  }
  refreshTimeline();
  notifTimer.value = window.setInterval(refreshTimeline, 60_000);
}, { immediate: true });

const sidebarToggleIcon = computed(() => sidebarCollapsed.value ? LayoutSidebarLeftExpand : LayoutSidebarLeftCollapse)
</script>

<template>
  <div
    class="sc-header flex justify-between items-center w-full px-2"
    data-sc-ui="header"
    :class="{ 'sc-header--observer': isObserver && !channelTitleExpanded, 'sc-header--title-expanded': channelTitleExpanded, 'sc-header--workbench': props.workbenchActive }"
    style="height: 3.5rem;"
  >
    <div class="sc-channel-heading">
      <div class="sc-channel-heading__row flex items-center">
        <button
          type="button"
          class="sc-icon-button sc-sidebar-toggle-button mr-2"
          :class="{ 'is-collapsed': sidebarCollapsed }"
          aria-label="切换频道栏"
          @click="emit('toggle-sidebar')"
        >
          <n-icon class="sc-sidebar-icon" :component="sidebarToggleIcon" size="20" />
          <n-icon v-if="props.workbenchActive" class="sc-back-icon" :component="ArrowLeft" size="20" />
        </button>
        <div class="sc-channel-title-group">
          <button v-if="isMobileUa" ref="channelTitleButton" type="button" class="sc-channel-title sc-channel-title--button text-sm font-bold sm:text-xl"
            :aria-expanded="channelTitleExpanded" @click="channelTitleExpanded = !channelTitleExpanded">{{ channelTitle }}</button>
          <span v-else class="sc-channel-title text-sm font-bold sm:text-xl">{{ channelTitle }}</span>
          <span
            v-if="channelAggregateBadge.visible"
            class="sc-channel-aggregate-badge"
            :aria-label="`其他频道有 ${channelAggregateBadge.label} 条未读消息`"
            :title="`其他频道未读 ${channelAggregateBadge.label}`"
          >
            {{ channelAggregateBadge.label }}
          </span>
        </div>
        <span
          v-if="props.workbenchActive && !isObserver"
          id="sc-workbench-header-status"
          class="sc-workbench-header-status"
        />
      </div>

      <!-- <n-button>登录</n-button>
      <n-button>切换房间</n-button> -->
      <span class="ml-4 hidden">
        <n-dropdown trigger="click" :options="chOptions" @select="channelSelect">
          <!-- <n-button>{{ chat.curChannel?.name || '加载中 ...' }}</n-button> -->
          <n-button text v-if="(chat.curChannel?.type === 3 || (chat.curChannel as any)?.isPrivate)">{{
            chat.curChannel?.name ? `${chat.curChannel?.name}` : '加载中 ...' }} ▼</n-button>
          <n-button text v-else>{{
            chat.curChannel?.name ? `${chat.curChannel?.name} (${(chat.curChannel as
              any).membersCount})`
              : '加载中 ...' }} ▼</n-button>
        </n-dropdown>
      </span>
    </div>

    <div v-if="!isObserver" class="sc-actions flex items-center">
      <div class="sc-action-strip">
      <div
        v-if="props.workbenchActive"
        id="sc-workbench-header-actions"
        class="sc-workbench-header-actions"
        data-sc-ui="workbench-toolbar"
      />
      <n-popover trigger="click" placement="bottom-end" :show="presencePopoverVisible"
        @update:show="presencePopoverVisible = $event">
        <template #trigger>
          <n-tooltip placement="bottom" trigger="hover">
            <template #trigger>
              <button
                type="button"
                class="sc-icon-button sc-online-button"
                :class="{ 'sc-online-button--busy': connectionStatus.spinning }"
                :aria-label="presenceTooltipLabel"
              >
                <n-icon
                  :component="Users"
                  size="16"
                  class="sc-online-button__members-icon"
                />
                <span
                  :key="`online-${onlineBadgeAnimationKey}`"
                  class="online-badge"
                  :class="{ 'online-badge--changed': onlineBadgeAnimationKey > 0 }"
                >
                  {{ onlineMembersCount }}
                </span>
                <span
                  :key="`status-${connectionRecoveryPulseKey}`"
                  class="sc-online-button__status-dot"
                  :class="{
                    'is-connected': connectionStatus.state === 'connected',
                    'is-connecting': connectionStatus.state === 'connecting',
                    'is-reconnecting': connectionStatus.state === 'reconnecting',
                    'is-disconnected': connectionStatus.state === 'disconnected',
                    'is-busy': connectionStatus.spinning,
                    'is-recovering': connectionStatus.state === 'connected' && connectionRecoveryPulseKey > 0,
                  }"
                  aria-hidden="true"
                >
                  <span
                    v-if="connectionStatus.spinning"
                    class="sc-online-button__status-ring"
                    aria-hidden="true"
                  ></span>
                </span>
              </button>
            </template>
            <span>{{ presenceTooltipLabel }}</span>
          </n-tooltip>
        </template>
        <UserPresencePopover
          :members="chat.curChannelUsers"
          :presence-map="chat.presenceMap"
          :observer-count="observerCount"
          :connect-state="connectionStatus.state"
          :connection-label="connectionStatus.label"
          :latency-ms="connectionLatencyMs"
          @request-refresh="handlePresenceRefresh"
        />
      </n-popover>

      <n-tooltip placement="bottom" trigger="hover">
        <template #trigger>
          <button
            type="button"
            class="sc-icon-button sc-search-button"
            :class="{ 'is-active': audioStudio.drawerVisible }"
            aria-label="音频工作台"
            @click="openAudioStudio"
          >
            <n-icon :component="MusicalNotesOutline" size="16" />
          </button>
        </template>
        <span>音频工作台</span>
      </n-tooltip>

      <n-tooltip placement="bottom" trigger="hover">
        <template #trigger>
          <button
            type="button"
            class="sc-icon-button sc-search-button sc-search-button--channel"
            :class="{ 'is-active': searchPanelActive }"
            aria-label="搜索频道消息"
            @click="toggleChannelSearch"
          >
            <n-icon :component="SearchOutline" size="16" />
          </button>
        </template>
        <span>搜索频道消息</span>
      </n-tooltip>

      <n-tooltip v-if="chat.currentWorldId && channelDiscussion.hostMode === 'self' && !chat.isObserver" placement="bottom" trigger="hover">
        <template #trigger>
          <button
            type="button"
            class="sc-icon-button sc-search-button"
            :class="{ 'is-active': discussionListActive }"
            aria-label="讨论区"
            @click="toggleDiscussionList"
          >
            <span v-if="channelDiscussion.followedUnreadTotal > 0" class="sc-icon-button__badge"></span>
            <n-icon :component="ChatbubblesOutline" size="16" />
          </button>
        </template>
        <span>讨论区</span>
      </n-tooltip>

      <n-tooltip placement="bottom" trigger="hover">
        <template #trigger>
          <button
            type="button"
            class="sc-icon-button sc-search-button"
            :class="{ 'is-active': iFormButtonActive }"
            aria-label="频道应用"
            :disabled="!chat.curChannel?.id"
            @click="handleIFormButtonClick"
          >
            <span v-if="iFormHasAttention" class="sc-icon-button__badge"></span>
            <n-icon :component="BrowsersOutline" size="16" />
          </button>
        </template>
        <span>频道应用</span>
      </n-tooltip>

      <n-tooltip placement="bottom" trigger="hover">
        <template #trigger>
          <button type="button" class="sc-icon-button action-toggle-button" :class="{ 'is-active': actionRibbonActive }"
            @click="toggleActionRibbon" :aria-pressed="actionRibbonActive" aria-label="更多跑团功能">
            <n-icon :component="AppsOutline" size="18" />
          </button>
        </template>
        <span>更多跑团功能</span>
      </n-tooltip>

      <n-tooltip v-if="showNotifBell" placement="bottom" trigger="hover">
        <template #trigger>
          <button
            type="button"
            class="sc-icon-button"
            :class="{ 'is-active': notifShow }"
            aria-label="查看更新通知"
            @click="toggleNotifPanel"
          >
            <span v-if="hasUnreadUpdate" class="sc-icon-button__badge"></span>
            <n-icon :component="NotificationsOutline" size="16" />
          </button>
        </template>
        <span>更新通知</span>
      </n-tooltip>

      </div>
      <n-dropdown :overlap="usernameOverlap" placement="bottom-end" trigger="click" :options="options"
        @select="handleSelect" @update:show="onUserMenuShow">
        <n-tooltip trigger="hover">
          <template #trigger>
            <button
              type="button"
              class="sc-icon-button sc-user-button"
              :aria-label="`打开 ${userDisplayName} 的菜单`"
            >
              <Avatar
                class="sc-user-avatar"
                :src="user.info.avatar"
                :size="22"
                :border="false"
              />
            </button>
          </template>
          <span>{{ userDisplayName }}</span>
        </n-tooltip>
      </n-dropdown>
    </div>
    <div v-else class="sc-actions sc-actions--observer flex items-center">
      <div class="sc-ob-filters">
        <n-button
          size="small"
          class="sc-ob-filter-button"
          :type="chat.filterState.icFilter !== 'all' ? 'primary' : 'default'"
          :tertiary="chat.filterState.icFilter === 'all'"
          @click="cycleObserverIcFilter"
        >
          {{ observerIcFilterLabel }}
        </n-button>
        <n-button
          size="small"
          class="sc-ob-more-filter-button"
          @click="observerFilterModalVisible = true"
        >
          更多筛选
        </n-button>
        <n-select
          v-model:value="observerRoleFilterValue"
          class="sc-ob-role-select"
          :options="observerRoleOptions"
          placeholder="角色筛选"
          size="small"
          multiple
          clearable
          max-tag-count="responsive"
          :consistent-menu-width="false"
        />
      </div>
      <n-tooltip placement="bottom" trigger="hover">
        <template #trigger>
          <button
            type="button"
            class="sc-icon-button sc-search-button sc-search-button--channel"
            :class="{ 'is-active': searchPanelActive }"
            aria-label="搜索频道消息"
            @click="toggleChannelSearch"
          >
            <n-icon :component="SearchOutline" size="16" />
          </button>
        </template>
        <span>搜索频道消息</span>
      </n-tooltip>
      <n-tooltip placement="bottom" trigger="hover">
        <template #trigger>
          <button
            type="button"
            class="sc-icon-button sc-search-button"
            :class="{ 'is-active': channelImagesPanelActive }"
            aria-label="图片浏览"
            @click="openChannelImagesPanel"
          >
            <n-icon :component="Photo" size="16" />
          </button>
        </template>
        <span>图片浏览</span>
      </n-tooltip>
      <n-tooltip placement="bottom" trigger="hover">
        <template #trigger>
          <button
            type="button"
            class="sc-icon-button"
            aria-label="常规设置"
            @click="openDisplaySettings"
          >
            <n-icon :component="Palette" size="16" />
          </button>
        </template>
        <span>常规设置</span>
      </n-tooltip>
      <n-button
        size="small"
        secondary
        class="sc-ob-battle-report-button"
        aria-label="查看战报"
        @click="openBattleSummaryFromHeader"
      >
        <template #icon>
          <n-icon :component="DocumentTextOutline" size="16" />
        </template>
        <span class="sc-ob-battle-report-label">查看战报</span>
      </n-button>
      <n-button size="small" type="primary" @click="goLogin">登录</n-button>
    </div>
  </div>

  <ObserverFilterModal
    v-if="isObserver"
    v-model:show="observerFilterModalVisible"
    :filters="chat.filterState"
    :roles="observerRoleOptions"
    @apply="applyObserverFilters"
  />

  <div v-if="userProfileShow" class="sc-profile-overlay sc-overlay-layer">
    <user-profile :openAISettingsOnMount="userProfileOpenAISettings" @close="() => { userProfileShow = false; userProfileOpenAISettings = false; }" />
  </div>
  <div
    v-if="adminShow"
    style="background-color: var(--n-color, var(--sc-bg-surface, #fff)); margin-left: -1.5rem;"
    class="absolute flex justify-center items-center w-full h-full sc-overlay-layer"
  >
    <AdminSettings :initial-tab="adminInitialTab" @close="adminShow = false" @connect-sites-changed="refreshConnectSites" />
  </div>
  <div
    v-if="inputStatsShow"
    style="background-color: var(--n-color, var(--sc-bg-surface, #fff)); margin-left: -1.5rem; padding-top: 2rem;"
    class="absolute flex justify-center items-start w-full h-full sc-overlay-layer"
  >
    <component
      :is="inputStatsComponent"
      v-if="inputStatsComponent"
      :current-world-id="chat.currentWorldId"
      @close="inputStatsShow = false"
    />
    <div v-else class="input-stats-loading">输入统计加载中...</div>
  </div>
  <n-modal
    v-model:show="appNotificationSettingsShow"
    preset="card"
    class="app-notification-modal"
    :title="t('appNotificationSettings.title')"
    :mask-closable="!appNotificationSettingsSaving"
    :closable="!appNotificationSettingsSaving"
    style="width: min(32rem, calc(100vw - 1.25rem));"
  >
    <n-spin :show="appNotificationSettingsLoading">
      <n-space class="app-notification-settings" vertical :size="10">
        <n-alert class="app-notification-hint" type="info" :bordered="false">
          {{ t('appNotificationSettings.hint') }}
        </n-alert>
        <n-divider class="app-notification-divider">移动端设备绑定</n-divider>
        <div class="manual-authorization-row">
          <div>
            <div class="manual-authorization-label">一次性授权码</div>
            <div v-if="manualAuthorizationCode" class="manual-authorization-code">{{ manualAuthorizationCode }}</div>
            <div v-if="manualAuthorizationCodeExpiresAt" class="manual-authorization-expiry">
              5 分钟内有效，仅可使用一次
            </div>
          </div>
          <n-button
            size="small"
            secondary
            :loading="manualAuthorizationCodeLoading"
            @click="generateManualAuthorizationCode"
          >
            {{ manualAuthorizationCode ? '重新生成' : '生成授权码' }}
          </n-button>
        </div>
        <n-form-item class="app-notification-form-item" :show-feedback="false" :label="t('appNotificationSettings.whitelist')">
          <n-switch v-model:value="appNotificationSettings.world_whitelist_enabled" size="small" />
        </n-form-item>
        <n-form-item
          v-if="appNotificationSettings.world_whitelist_enabled"
          class="app-notification-form-item"
          :show-feedback="false"
          :label="t('appNotificationSettings.worlds')"
        >
          <n-select
            v-model:value="appNotificationSettings.world_whitelist_ids"
            :options="chat.joinedWorldOptions"
            multiple
            filterable
            clearable
            size="small"
            :placeholder="t('appNotificationSettings.worldsPlaceholder')"
          />
        </n-form-item>
        <n-divider class="app-notification-divider">{{ t('appNotificationSettings.serverChanTitle') }}</n-divider>
        <n-form-item class="app-notification-form-item" :show-feedback="false" :label="t('appNotificationSettings.serverChanEnabled')">
          <n-switch
            v-model:value="appNotificationSettings.server_chan_enabled"
            :disabled="!appNotificationSettings.world_whitelist_enabled"
            size="small"
          />
        </n-form-item>
        <n-form-item
          v-if="appNotificationSettings.server_chan_enabled"
          class="app-notification-form-item"
          :show-feedback="false"
          :label="t('appNotificationSettings.serverChanSendKey')"
        >
          <div class="server-chan-input-row">
            <n-input
              v-model:value="appNotificationSettings.server_chan_send_key"
              type="password"
              show-password-on="click"
              size="small"
              :placeholder="appNotificationSettings.server_chan_configured
                ? t('appNotificationSettings.serverChanConfiguredPlaceholder')
                : t('appNotificationSettings.serverChanPlaceholder')"
            />
            <n-button
              size="small"
              secondary
              :loading="serverChanTesting"
              :disabled="!appNotificationSettings.server_chan_configured || appNotificationSettingsSaving"
              @click="sendServerChanTest"
            >
              <template #icon><n-icon :component="Send" /></template>
              {{ t('appNotificationSettings.serverChanTest') }}
            </n-button>
          </div>
        </n-form-item>
        <n-divider class="app-notification-divider">{{ t('appNotificationSettings.barkTitle') }}</n-divider>
        <n-form-item class="app-notification-form-item" :show-feedback="false" :label="t('appNotificationSettings.barkEnabled')">
          <n-switch
            v-model:value="appNotificationSettings.bark_enabled"
            :disabled="!appNotificationSettings.world_whitelist_enabled"
            size="small"
          />
        </n-form-item>
        <n-form-item
          v-if="appNotificationSettings.bark_enabled"
          class="app-notification-form-item"
          :show-feedback="false"
          :label="t('appNotificationSettings.barkServerURL')"
        >
          <n-input
            v-model:value="appNotificationSettings.bark_server_url"
            size="small"
            :placeholder="t('appNotificationSettings.barkServerURLPlaceholder')"
          />
        </n-form-item>
        <n-form-item
          v-if="appNotificationSettings.bark_enabled"
          class="app-notification-form-item"
          :show-feedback="false"
          :label="t('appNotificationSettings.barkDeviceKey')"
        >
          <div class="server-chan-input-row">
            <n-input
              v-model:value="appNotificationSettings.bark_device_key"
              type="password"
              show-password-on="click"
              size="small"
              :placeholder="appNotificationSettings.bark_configured
                ? t('appNotificationSettings.barkConfiguredPlaceholder')
                : t('appNotificationSettings.barkPlaceholder')"
            />
            <n-button
              size="small"
              secondary
              :loading="barkTesting"
              :disabled="!appNotificationSettings.bark_configured || !appNotificationSettings.bark_server_url.trim() || appNotificationSettingsSaving"
              @click="sendBarkTest"
            >
              <template #icon><n-icon :component="Send" /></template>
              {{ t('appNotificationSettings.barkTest') }}
            </n-button>
          </div>
        </n-form-item>
        <n-divider class="app-notification-divider">{{ t('appNotificationSettings.meowTitle') }}</n-divider>
        <n-form-item class="app-notification-form-item" :show-feedback="false" :label="t('appNotificationSettings.meowEnabled')">
          <n-switch
            v-model:value="appNotificationSettings.meow_enabled"
            :disabled="!appNotificationSettings.world_whitelist_enabled"
            size="small"
          />
        </n-form-item>
        <n-form-item
          v-if="appNotificationSettings.meow_enabled"
          class="app-notification-form-item"
          :show-feedback="false"
          :label="t('appNotificationSettings.meowNickname')"
        >
          <div class="server-chan-input-row">
            <n-input
              v-model:value="appNotificationSettings.meow_nickname"
              type="password"
              show-password-on="click"
              size="small"
              :placeholder="appNotificationSettings.meow_configured
                ? t('appNotificationSettings.meowConfiguredPlaceholder')
                : t('appNotificationSettings.meowPlaceholder')"
            />
            <n-button
              size="small"
              secondary
              :loading="meowTesting"
              :disabled="!appNotificationSettings.meow_configured || appNotificationSettingsSaving"
              @click="sendMeowTest"
            >
              <template #icon><n-icon :component="Send" /></template>
              {{ t('appNotificationSettings.meowTest') }}
            </n-button>
          </div>
        </n-form-item>
      </n-space>
    </n-spin>
    <template #footer>
      <div class="flex justify-end gap-2">
        <n-button size="small" :disabled="appNotificationSettingsSaving" @click="appNotificationSettingsShow = false">
          {{ t('appNotificationSettings.cancel') }}
        </n-button>
        <n-button size="small" type="primary" :loading="appNotificationSettingsSaving" @click="saveAppNotificationSettings">
          {{ t('appNotificationSettings.save') }}
        </n-button>
      </div>
    </template>
  </n-modal>
  <Notif
    v-show="notifShow"
    :items="timelineItems"
    :visible="notifShow"
    @close="notifShow = false"
    @open-update-settings="openAdminUpdateSettings"
  />
  <AudioDrawer />
  <SoundboardWindow />
</template>

<style scoped lang="scss">
.app-notification-settings {
  width: 100%;
}

.manual-authorization-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.manual-authorization-label,
.manual-authorization-expiry {
  color: var(--n-text-color-3);
  font-size: 12px;
}

.manual-authorization-code {
  margin-top: 4px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 28px;
  font-weight: 700;
  letter-spacing: 0;
}

.server-chan-input-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 8px;
  width: 100%;
}

:deep(.app-notification-modal .n-card-header) {
  padding: 14px 18px 10px;
}

:deep(.app-notification-modal .n-card__content) {
  padding: 8px 18px 12px;
  max-height: min(70vh, 34rem);
  overflow-y: auto;
}

:deep(.app-notification-modal .n-card__footer) {
  padding: 10px 18px 14px;
}

:deep(.app-notification-hint .n-alert-body) {
  padding: 9px 12px;
}

:deep(.app-notification-hint .n-alert-body__content) {
  font-size: 13px;
  line-height: 1.55;
}

:deep(.app-notification-form-item .n-form-item-label) {
  min-height: 24px;
  padding: 0 0 4px;
  font-size: 13px;
}

:deep(.app-notification-divider) {
  margin: 4px 0 0;
  font-size: 13px;
}

:deep(.app-notification-settings .n-base-selection-tags) {
  gap: 3px;
  padding-block: 2px;
}

@media (max-width: 520px) {
  :deep(.app-notification-modal .n-card-header) {
    padding-inline: 14px;
  }

  :deep(.app-notification-modal .n-card__content),
  :deep(.app-notification-modal .n-card__footer) {
    padding-inline: 14px;
  }
}

.sc-header {
  background-color: var(--sc-bg-header);
  color: var(--sc-text-primary);
  border-bottom: 1px solid var(--sc-border-mute);
  transition: background-color 0.25s ease, color 0.25s ease;
}

.sc-actions {
  gap: 0.45rem;
}

.sc-action-strip {
  display: contents;
}

.sc-sidebar-toggle-button .sc-back-icon {
  display: none;
}

.sc-workbench-header-status {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  margin-left: 0.5rem;
  flex: 0 0 auto;
}

.sc-workbench-header-status:empty {
  display: none;
}

.sc-workbench-header-actions {
  display: inline-flex;
  align-items: center;
  gap: 0.2rem;
  padding-right: 0.45rem;
  margin-right: 0.1rem;
  border-right: 1px solid var(--sc-border-mute);
}

.sc-workbench-header-actions:empty {
  display: none;
}

.sc-channel-heading {
  min-width: 0;
  flex: 0 1 auto;
  overflow: hidden;
}

.sc-channel-heading__row {
  min-width: 0;
}

.sc-channel-title-group {
  min-width: 0;
  max-width: 100%;
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
}

.sc-channel-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sc-channel-title--button {
  padding: 0;
  border: 0;
  background: none;
  color: inherit;
  text-align: left;
  cursor: pointer;
}

.sc-header--title-expanded .sc-channel-heading {
  flex: 1 1 auto;
}

.sc-header--title-expanded .sc-channel-title {
  overflow-x: auto;
  text-overflow: clip;
  scrollbar-width: none;
}

.sc-header--title-expanded .sc-channel-title::-webkit-scrollbar {
  display: none;
}

.sc-header--title-expanded .sc-actions {
  display: none;
}

.sc-channel-aggregate-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 1.125rem;
  height: 1.125rem;
  padding: 0 0.38rem;
  border-radius: 9999px;
  background: #2563eb;
  color: #f8fbff;
  font-size: 0.68rem;
  font-weight: 700;
  line-height: 1;
  letter-spacing: 0.01em;
  box-shadow: 0 0 0 1px rgba(15, 23, 42, 0.18), 0 4px 14px rgba(37, 99, 235, 0.24);
  white-space: nowrap;
  flex: 0 0 auto;
}

.sc-actions--observer {
  min-width: 0;
  flex-wrap: nowrap;
  justify-content: flex-end;
}

.sc-ob-filters {
  display: inline-flex;
  flex: 1 1 auto;
  align-items: center;
  gap: 0.5rem;
  margin-right: 0.2rem;
  min-width: 0;
  overflow: hidden;
  justify-content: flex-end;
}

.sc-ob-filter-button,
.sc-ob-more-filter-button {
  white-space: nowrap;
}

.sc-ob-role-select {
  flex: 1 1 12rem;
  width: auto;
  min-width: 7rem;
  max-width: min(24rem, 100%);
}

.sc-ob-role-select :deep(.n-base-selection),
.sc-ob-role-select :deep(.n-base-selection-label),
.sc-ob-role-select :deep(.n-base-selection-tags) {
  min-width: 0;
}

.sc-ob-role-select :deep(.n-base-selection-tags) {
  flex-wrap: nowrap;
  overflow: hidden;
}

.sc-ob-role-select :deep(.n-tag) {
  max-width: 100%;
}

.sc-ob-role-select :deep(.n-tag__content) {
  display: block;
  max-width: 8rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.input-stats-loading {
  width: min(1100px, calc(100vw - 3rem));
  min-height: 16rem;
  margin-top: 1rem;
  border-radius: 1rem;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--sc-text-secondary);
  background-color: var(--sc-bg-elevated, var(--n-color));
}

.sc-user-button {
  overflow: hidden;
}

.sc-user-button :deep(.avatar-shell) {
  border-radius: 9999px;
}

.sc-icon-button {
  width: 1.95rem;
  height: 1.95rem;
  border-radius: 9999px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: none;
  background-color: transparent;
  padding: 0;
  cursor: pointer;
  position: relative;
  color: var(--sc-text-secondary);
  transition: color 0.2s ease, transform 0.2s ease, background-color 0.2s ease;
}

.sc-search-button--channel {
  border: 1px solid transparent;
}

.sc-icon-button:hover,
.sc-icon-button:focus-visible {
  color: #0ea5e9;
  transform: translateY(-0.5px);
}

.sc-overlay-layer {
  pointer-events: auto;
  z-index: 1500; /* keep below Naive UI overlay base (>=2000) so nested popups/modal remain visible */
}

.sc-profile-overlay {
  position: fixed;
  inset: 0;
  display: flex;
  justify-content: center;
  align-items: center;
  padding: 16px;
  background-color: rgba(15, 23, 42, 0.42);
  backdrop-filter: blur(2px) saturate(108%);
}

@media (max-width: 640px) {
  .sc-profile-overlay {
    padding: 0;
    align-items: stretch;
    background-color: var(--sc-bg-surface, var(--n-color, #fff));
    backdrop-filter: none;
  }
}

.sc-online-button--busy .sc-online-button__members-icon {
  opacity: 0.68;
}

.sc-online-button__members-icon {
  transition: opacity 0.2s ease;
}

.sc-online-button__status-dot {
  position: absolute;
  right: 0.08rem;
  bottom: 0.08rem;
  width: 0.48rem;
  height: 0.48rem;
  display: block;
  z-index: 2;
  border: 1px solid var(--sc-bg-header, #fff);
  border-radius: 9999px;
  box-shadow: 0 0 0 1px rgba(15, 23, 42, 0.16);
  color: #22c55e;
  background-color: currentColor;
  transition: background-color 0.2s ease, color 0.2s ease;
}

.sc-online-button__status-dot.is-connecting {
  color: #0ea5e9;
}

.sc-online-button__status-dot.is-reconnecting {
  color: #f97316;
}

.sc-online-button__status-dot.is-disconnected {
  color: #ef4444;
}

.sc-online-button__status-ring {
  position: absolute;
  inset: -0.22rem;
  display: block;
  pointer-events: none;
  transform-origin: center;
  border: 2px solid currentColor;
  border-right-color: transparent;
  border-radius: 9999px;
  opacity: 0.9;
  animation: sc-online-status-spin 0.9s linear infinite;
}

.sc-online-button__status-dot.is-busy {
  animation: sc-online-status-breathe 1.2s ease-in-out infinite;
}

.sc-online-button__status-dot.is-recovering {
  animation: sc-online-status-pulse 0.5s ease-out;
}

@keyframes sc-online-status-spin {
  from {
    transform: rotate(0deg);
  }

  to {
    transform: rotate(360deg);
  }
}

@keyframes sc-online-status-breathe {
  0%,
  100% {
    opacity: 0.72;
  }

  50% {
    opacity: 1;
  }
}

@keyframes sc-online-status-pulse {
  0% {
    box-shadow: 0 0 0 1px rgba(15, 23, 42, 0.16), 0 0 0 0 currentColor;
  }

  55% {
    box-shadow: 0 0 0 1px rgba(15, 23, 42, 0.16), 0 0 0 0.28rem transparent;
  }

  100% {
    box-shadow: 0 0 0 1px rgba(15, 23, 42, 0.16), 0 0 0 0 currentColor;
  }
}

.action-toggle-button {
  color: var(--sc-text-primary);
}

.action-toggle-button.is-active {
  color: #0369a1;
  background-color: rgba(14, 165, 233, 0.28);
  box-shadow: 0 10px 30px rgba(14, 165, 233, 0.35);
}

.sc-search-button.is-active {
  color: #0369a1;
  background-color: rgba(14, 165, 233, 0.2);
  box-shadow: inset 0 0 0 1px rgba(14, 165, 233, 0.35);
}

.sc-icon-button__badge {
  position: absolute;
  top: 0.15rem;
  right: 0.15rem;
  width: 0.4rem;
  height: 0.4rem;
  border-radius: 9999px;
  background-color: #f97316;
  box-shadow: 0 0 0 2px rgba(15, 23, 42, 0.9);
}


.online-badge {
  position: absolute;
  top: -0.1rem;
  right: -0.05rem;
  min-width: 1.1rem;
  height: 1.1rem;
  border-radius: 9999px;
  background-color: var(--sc-badge-bg);
  color: var(--sc-badge-text);
  font-size: 0.65rem;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 1px solid var(--sc-border-strong);
  line-height: 1;
}

.online-badge--changed {
  animation: sc-online-badge-pop 0.2s ease-out;
}

@keyframes sc-online-badge-pop {
  0% {
    transform: scale(0.9);
  }

  65% {
    transform: scale(1.06);
  }

  100% {
    transform: scale(1);
  }
}

@media (prefers-reduced-motion: reduce) {
  .sc-online-button__status-dot.is-recovering,
  .sc-online-button__status-dot.is-busy,
  .online-badge--changed {
    animation: none;
  }
}

@media (max-width: 640px) {
  .sc-actions {
    gap: 0.32rem;
  }

  .sc-workbench-header-status {
    margin-left: 0.3rem;
  }

  .sc-workbench-header-actions {
    gap: 0.12rem;
    padding-right: 0.3rem;
    margin-right: 0.05rem;
  }

  .sc-header--observer {
    height: auto !important;
    min-height: 3.5rem;
    flex-wrap: wrap;
    align-content: center;
    row-gap: 0.35rem;
    padding-block: 0.35rem;
  }

  .sc-header--observer .sc-channel-heading {
    flex: 1 1 100%;
    width: 100%;
  }

  .sc-actions--observer {
    flex: 1 1 100%;
    min-width: 0;
    flex-wrap: wrap;
    justify-content: flex-start;
    overflow: visible;
    row-gap: 0.32rem;
  }

  .sc-actions--observer > * {
    flex: 0 0 auto;
  }

  .sc-ob-filters {
    width: auto;
    flex: 0 0 auto;
    margin-right: 0;
    justify-content: flex-end;
    flex-wrap: nowrap;
    overflow: visible;
  }

  .sc-ob-role-select {
    display: none;
  }

  .sc-ob-battle-report-button {
    width: 1.95rem;
    min-width: 1.95rem;
    height: 1.95rem;
    padding: 0;
    border-radius: 9999px;
  }

  .sc-ob-battle-report-label {
    display: none;
  }

  .sc-user-button {
    width: 1.58rem;
    height: 1.58rem;
  }

  .sc-user-button :deep(.avatar-shell) {
    width: 16px !important;
    height: 16px !important;
    min-width: 16px !important;
    min-height: 16px !important;
  }
}
@media (max-width: 699px) {
  .sc-header--workbench:not(.sc-header--observer) {
    .sc-channel-heading {
      flex: 0 0 auto;
      max-width: 40%;
    }

    .sc-sidebar-toggle-button {
      flex: none;
      margin-right: 0;
    }

    .sc-sidebar-icon { display: none; }
    .sc-sidebar-toggle-button .sc-back-icon { display: inline-flex; }

    &:not(.sc-header--title-expanded) {
      .sc-channel-title-group { max-width: 4rem; }
      .sc-channel-heading { overflow: visible; }
      .sc-channel-heading__row { max-width: 100%; }
    }

    &.sc-header--title-expanded .sc-channel-heading { max-width: 100%; }

    .sc-actions {
      min-width: 0;
      flex: 1 1 0;
      gap: 0;
    }

    .sc-action-strip {
      display: flex;
      align-items: center;
      justify-content: safe flex-end;
      flex: 1 1 0;
      min-width: 0;
      height: 3.25rem;
      padding-inline: 8px;
      overflow-x: auto;
      overscroll-behavior-x: contain;
      scrollbar-width: none;
      mask-image: linear-gradient(to right, transparent, black 8px, black calc(100% - 8px), transparent);
    }

    .sc-action-strip::-webkit-scrollbar { display: none; }
    .sc-action-strip > * { flex: none; }
    .sc-icon-button {
      min-width: 40px;
      min-height: 40px;
      flex: none;
    }

    .sc-user-button :deep(.avatar-shell) {
      width: 24px !important;
      height: 24px !important;
    }
  }
}
</style>
