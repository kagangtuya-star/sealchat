<script setup lang="ts">
import { computed, onBeforeUnmount, onErrorCaptured, onMounted, ref, watch } from 'vue';
import { useRoute } from 'vue-router';
import { NResult, NSpin } from 'naive-ui';
import { useChatStore } from '@/stores/chat';
import { useWorldClueStore, type WorldClueDetail } from '@/stores/worldClue';
import WorldCluePresentationOverlay from '@/components/world-clue/WorldCluePresentationOverlay.vue';
import { getInternalSurfaceComponent } from './internalSurfaceRegistry';
import { subscribeParentViewport, type WebViewportState } from '@/features/web-presentation/viewportHost';

const route = useRoute();
const chat = useChatStore();
const worldClue = useWorldClueStore();

const contextReady = ref(false);
const resourceReady = ref(false);
const errorTitle = ref('');
const errorDescription = ref('');
const clueResource = ref<WorldClueDetail | null>(null);
let taskEpoch = 0;
let contextQueue: Promise<void> = Promise.resolve();

const inheritedThemeVariables = [
  '--sc-bg-page',
  '--sc-bg-surface',
  '--sc-bg-elevated',
  '--sc-bg-input',
  '--sc-bg-header',
  '--sc-bg-hover',
  '--sc-bg-active',
  '--sc-text-primary',
  '--sc-text-secondary',
  '--sc-border-mute',
  '--sc-border-strong',
  '--sc-color-error',
  '--sc-accent',
  '--primary-color',
  '--primary-color-hover',
  '--sc-font-family',
  '--n-font-family',
] as const;
let parentThemeObserver: MutationObserver | null = null;
let parentThemeFrame: number | null = null;

const syncInheritedTheme = () => {
  if (typeof window === 'undefined' || window.parent === window) return;
  try {
    const parentWindow = window.parent;
    const parentRoot = parentWindow.document.documentElement;
    const sourceElement = window.frameElement?.closest('[data-sc-ui="workbench"]') || parentRoot;
    const sourceStyle = parentWindow.getComputedStyle(sourceElement);
    const targetRoot = document.documentElement;
    for (const variable of inheritedThemeVariables) {
      const value = sourceStyle.getPropertyValue(variable).trim();
      if (value) targetRoot.style.setProperty(variable, value);
      else targetRoot.style.removeProperty(variable);
    }
    const colorScheme = sourceStyle.colorScheme.trim();
    if (colorScheme) targetRoot.style.setProperty('color-scheme', colorScheme);
    else targetRoot.style.removeProperty('color-scheme');
    const customTheme = parentRoot.dataset.customTheme;
    if (customTheme) targetRoot.dataset.customTheme = customTheme;
    else delete targetRoot.dataset.customTheme;
    const palette = parentRoot.dataset.displayPalette;
    if (palette) targetRoot.dataset.displayPalette = palette;
    else delete targetRoot.dataset.displayPalette;
  } catch {
    // 独立窗口或跨源父页面保持自身主题，不放宽同源边界。
  }
};

const scheduleInheritedThemeSync = () => {
  if (parentThemeFrame !== null) return;
  parentThemeFrame = window.requestAnimationFrame(() => {
    parentThemeFrame = null;
    syncInheritedTheme();
  });
};

const startInheritedThemeSync = () => {
  if (typeof window === 'undefined' || window.parent === window) return;
  try {
    const parentWindow = window.parent;
    const parentDocument = parentWindow.document;
    const parentRoot = parentDocument.documentElement;
    const sourceElement = window.frameElement?.closest('[data-sc-ui="workbench"]') || parentRoot;
    syncInheritedTheme();
    const observer = new MutationObserver(scheduleInheritedThemeSync);
    parentThemeObserver = observer;
    observer.observe(parentRoot, {
      attributes: true,
      attributeFilter: ['style', 'class', 'data-custom-theme', 'data-display-palette'],
    });
    if (sourceElement !== parentRoot) {
      observer.observe(sourceElement, { attributes: true, attributeFilter: ['style', 'class'] });
    }
    observer.observe(parentDocument.head, { childList: true, subtree: true, characterData: true });
  } catch {
    // 跨源嵌入不读取父页面主题。
  }
};

const normalizeRouteValue = (value: unknown) => (
  typeof value === 'string' ? value.trim() : ''
);

const type = computed(() => normalizeRouteValue(route.params.type));
const id = computed(() => normalizeRouteValue(route.params.id));
const worldId = computed(() => normalizeRouteValue(route.query.world));
const channelId = computed(() => normalizeRouteValue(route.query.channel));
const surfaceComponent = computed(() => getInternalSurfaceComponent(type.value));
const isClueSurface = computed(() => type.value === 'clue');
const isClueBoardSurface = computed(() => type.value === 'clue-board');
const isDialogueOnly = computed(() => type.value === 'theater' && route.query.dialogueOnly === '1');
// 宿主窗口的呈现变化通过视口消息送达，不改 URL，因此切换背景不会重新加载资源。
const hostViewport = ref<WebViewportState | null>(null);
let stopHostViewport: (() => void) | null = null;
const isHostTransparent = computed(() => type.value !== 'theater' && (route.query.transparent === '1' || !!hostViewport.value?.transparent));
const isTransparentSurface = computed(() => isDialogueOnly.value || isHostTransparent.value || (type.value === 'theater' && route.query.transparent === '1'));
// 只有 IForm 会把越界区交给内层网页；提示信息始终排在逻辑窗口内。
const safeAreaStyle = computed(() => {
  const insets = hostViewport.value?.insets;
  if (!insets || !hostViewport.value?.bleed) return undefined;
  const percent = (value: number) => `${value * 100}%`;
  return { inset: `${percent(insets.top)} ${percent(insets.right)} ${percent(insets.bottom)} ${percent(insets.left)}` };
});
const surfaceKey = computed(() => `${type.value}:${id.value}:${worldId.value}:${channelId.value}`);

watch(isTransparentSurface, transparent => {
  document.documentElement.classList.toggle('sc-transparent-internal-surface', transparent);
}, { immediate: true });

const setError = (title: string, description: string) => {
  errorTitle.value = title;
  errorDescription.value = description;
  resourceReady.value = false;
};

const initializeContext = async (epoch: number) => {
  if (!surfaceComponent.value && !isClueSurface.value) {
    setError('不支持的内部窗口类型', type.value || '未提供 type');
    return;
  }
  if (!id.value || !worldId.value || !channelId.value) {
    setError('缺少运行上下文', 'URL 必须包含资源 id、world 和 channel');
    return;
  }

  const targetWorldId = worldId.value;
  const targetChannelId = channelId.value;
  const usesChannelContext = !isClueSurface.value;
  if (usesChannelContext) {
    chat.setInitialChannelPreference({ worldId: targetWorldId, channelId: targetChannelId });
  }
  try {
    if (isClueSurface.value) {
      const clue = await worldClue.fetchDetail(targetWorldId, id.value, false);
      if (
        epoch !== taskEpoch
        || type.value !== 'clue'
        || id.value !== clue.id
        || worldId.value !== targetWorldId
        || channelId.value !== targetChannelId
      ) return;
      clueResource.value = clue;
      contextReady.value = true;
      resourceReady.value = true;
      return;
    }
    await chat.ensureWorldReady();
    if (epoch !== taskEpoch) return;
    // 即使世界 ID 已从本地恢复，也要先加载频道树；连接就绪时的自动选频道沿用上面的目标偏好。
    await chat.switchWorld(targetWorldId, { force: true, autoSwitch: false });
    if (epoch !== taskEpoch) return;
    if (isClueBoardSurface.value) {
      if (String(chat.currentWorldId || '') !== targetWorldId) {
        throw new Error('世界上下文初始化失败');
      }
      contextReady.value = true;
      return;
    }
    if (String(chat.curChannel?.id || '') !== targetChannelId) {
      const switched = await chat.channelSwitchTo(targetChannelId);
      if (epoch !== taskEpoch) return;
      if (!switched) throw new Error('无法访问指定频道');
    }
    if (
      String(chat.currentWorldId || '') !== targetWorldId
      || String(chat.curChannel?.id || '') !== targetChannelId
    ) {
      throw new Error('世界或频道上下文初始化失败');
    }
    contextReady.value = true;
    resourceReady.value = isClueSurface.value;
  } catch (error: any) {
    if (epoch !== taskEpoch) return;
    setError(
      isClueSurface.value ? '资源不可用' : '无法建立运行上下文',
      error?.response?.data?.error || error?.message || (isClueSurface.value ? '线索不可用' : '世界或频道不可用'),
    );
  } finally {
    if (usesChannelContext) chat.setInitialChannelPreference(null);
  }
};

const queueContextInitialization = () => {
  const epoch = ++taskEpoch;
  contextReady.value = false;
  resourceReady.value = false;
  clueResource.value = null;
  errorTitle.value = '';
  errorDescription.value = '';
  contextQueue = contextQueue
    .catch(() => undefined)
    .then(() => initializeContext(epoch));
};

watch(() => route.fullPath, queueContextInitialization, { immediate: true });

onMounted(() => {
  startInheritedThemeSync();
  stopHostViewport = subscribeParentViewport((state) => { hostViewport.value = state; });
});

onBeforeUnmount(() => {
  taskEpoch += 1;
  document.documentElement.classList.remove('sc-transparent-internal-surface');
  stopHostViewport?.();
  stopHostViewport = null;
  parentThemeObserver?.disconnect();
  parentThemeObserver = null;
  if (parentThemeFrame !== null) window.cancelAnimationFrame(parentThemeFrame);
  parentThemeFrame = null;
});

onErrorCaptured((error) => {
  setError('内部窗口加载失败', error instanceof Error ? error.message : String(error));
  return false;
});
</script>

<template>
  <main
    class="internal-surface"
    :class="{ 'internal-surface--clue': isClueSurface, 'internal-surface--transparent': isTransparentSurface, 'internal-surface--host-transparent': isHostTransparent }"
    :data-rich-message-world-id="worldId"
    :data-rich-message-channel-id="channelId"
  >
    <div v-if="errorTitle" class="internal-surface__error" :style="safeAreaStyle">
      <n-result status="error" :title="errorTitle" :description="errorDescription" />
    </div>
    <template v-else>
      <component
        v-if="contextReady && surfaceComponent"
        :is="surfaceComponent"
        :key="surfaceKey"
        :resource-id="id"
        :world-id="worldId"
        :channel-id="channelId"
        v-bind="type === 'iform' ? { hostViewport } : {}"
        @ready="resourceReady = true"
        @unavailable="setError('资源不可用', $event)"
        @error="setError('资源加载失败', $event)"
      />
      <WorldCluePresentationOverlay
        v-else-if="contextReady && isClueSurface && clueResource"
        :clue="clueResource"
        mode="surface"
      />
      <div v-if="!isDialogueOnly && (!contextReady || !resourceReady)" class="internal-surface__loading">
        <n-spin size="large" />
      </div>
    </template>
  </main>
</template>

<style scoped>
.internal-surface {
  position: relative;
  width: 100vw;
  height: 100vh;
  overflow: hidden;
  background: var(--sc-bg-surface, #fff);
}

.internal-surface--clue, .internal-surface--transparent {
  background: transparent;
}

.internal-surface__error {
  position: absolute;
  inset: 0;
}

/* 透明窗口仍要能看清加载失败与权限提示。 */
.internal-surface--host-transparent .internal-surface__error {
  border-radius: 8px;
  background: var(--sc-bg-surface, #fff);
}

.internal-surface :deep(.n-result) {
  height: 100%;
  display: flex;
  flex-direction: column;
  justify-content: center;
}

.internal-surface__loading {
  position: absolute;
  inset: 0;
  z-index: 10;
  display: grid;
  place-items: center;
  background: var(--sc-bg-surface, #fff);
}
.internal-surface--transparent .internal-surface__loading { background: transparent; }
</style>

<style>
html:root.sc-transparent-internal-surface,
html:root.sc-transparent-internal-surface body,
html:root.sc-transparent-internal-surface #app,
html:root.sc-transparent-internal-surface .n-config-provider {
  background: transparent !important;
}
:root.sc-transparent-internal-surface .sc-global-glass-background { display: none; }
</style>
