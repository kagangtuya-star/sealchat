<template>
  <div
    ref="frameRoot"
    class="iform-frame"
    :class="{
      'has-embed': hasEmbed,
      'has-inline-embed': isSingleIframeEmbed,
      'has-srcdoc-embed': isSrcDocEmbed,
      'has-url': !hasEmbed && !!form?.url,
      'has-app': !!form?.app,
      'is-transparent': hasFrame && (look.background === 'transparent' || inheritedViewport?.transparent),
      'is-bleeding': hasFrame && (inheritedViewport ? inheritedViewport.bleed > 0 : look.bleedPercent > 0),
    }"
  >
    <WebPresentationViewport :presentation="look" :disabled="!hasFrame" :inherited="inheritedViewport">
      <!-- Managed Channel App: opaque origin, never allow-same-origin. -->
      <iframe
        v-if="form?.app && appEntryUrl"
        :key="form.app.generation || form.app.instanceId"
        class="iform-frame__iframe"
        :src="appEntryUrl"
        allow="autoplay; fullscreen; clipboard-write"
        sandbox="allow-scripts allow-forms allow-pointer-lock allow-popups allow-modals allow-downloads"
        referrerpolicy="no-referrer"
        loading="lazy"
      ></iframe>
      <div v-else-if="form?.app" class="iform-frame__empty">
        <n-empty :description="appUnavailableText" size="small" />
      </div>
      <div v-else-if="isSingleIframeEmbed" class="iform-frame__html" v-html="sanitizedIframeEmbed"></div>
      <iframe
        v-else-if="hasEmbed"
        class="iform-frame__iframe iform-frame__iframe--embed"
        :srcdoc="embedSrcDoc"
        allow="autoplay; fullscreen; microphone; camera; clipboard-read; clipboard-write"
        sandbox="allow-scripts allow-forms allow-pointer-lock allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads"
        referrerpolicy="no-referrer"
        loading="lazy"
      ></iframe>
      <iframe
        v-else-if="form?.url"
        class="iform-frame__iframe"
        :src="form.url"
        allow="autoplay; fullscreen; microphone; camera; clipboard-read; clipboard-write"
        sandbox="allow-same-origin allow-scripts allow-forms allow-pointer-lock allow-popups allow-popups-to-escape-sandbox"
        referrerpolicy="no-referrer"
        loading="lazy"
      ></iframe>
      <div v-else class="iform-frame__empty">
        <n-empty description="未配置 URL 或嵌入代码" size="small" />
      </div>
    </WebPresentationViewport>
    <ChannelAppInstancePicker v-if="form?.app" ref="instancePicker" :source-name="form.app.name" />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import DOMPurify from 'dompurify';
import type { ChannelIForm } from '@/types/iform';
import ChannelAppInstancePicker from '@/features/channel-app/ChannelAppInstancePicker.vue';
import { chatEvent, useChatStore } from '@/stores/chat';
import { useUserStore } from '@/stores/user';
import { useCharacterCardStore } from '@/stores/characterCard';
import { useChannelCharacterSnapshotStore } from '@/stores/channelCharacterSnapshot';
import { urlBase } from '@/stores/_config';
import { createChannelEmbedTheaterDialogue } from '@/bridge/channelEmbedTheaterDialogue';
import { resolveAttachmentUrl } from '@/composables/useAttachmentResolver';
import { createChannelEmbedHost, type ChannelEmbedTheaterCharacterSource, type ChannelEmbedTheaterEventSink, type ChannelEmbedTheaterContext } from '@/bridge/channelEmbedHost';
import { channelEmbedPolicySignature } from '@/bridge/channelExtensionContext';
import WebPresentationViewport from '@/features/web-presentation/WebPresentationViewport.vue';
import { DEFAULT_WEB_PRESENTATION, type ResolvedWebPresentation } from '@/features/web-presentation/webPresentation';
import { srcdocViewportBootstrap, type WebViewportState } from '@/features/web-presentation/viewportHost';

const props = defineProps<{ form?: ChannelIForm | null; enableChannelEmbed?: boolean; channelId?: string | null; theaterCharacterSource?: ChannelEmbedTheaterCharacterSource; theaterEventSink?: ChannelEmbedTheaterEventSink; theaterContext?: ChannelEmbedTheaterContext; presentation?: ResolvedWebPresentation; inheritedViewport?: WebViewportState | null }>();
const frameRoot = ref<HTMLElement | null>(null);
const chat = useChatStore();
const user = useUserStore();
const characterCard = useCharacterCardStore();
const characterSnapshot = useChannelCharacterSnapshotStore();
let embedHost: ReturnType<typeof createChannelEmbedHost> | null = null;
const instancePicker = ref<InstanceType<typeof ChannelAppInstancePicker> | null>(null);
let embedSetupEpoch = 0;

const embedCode = computed(() => (props.form?.app ? '' : props.form?.embedCode?.trim() || ''));

const appEntryUrl = computed(() => {
  const app = props.form?.app;
  if (!app?.enabled || !app.available || !app.entryUrl?.startsWith('/api/v1/embed-runtime/')) return '';
  try {
    const base = new URL(urlBase || '/', window.location.href);
    return `${base.origin}${base.pathname.replace(/\/+$/, '')}${app.entryUrl}`;
  } catch {
    return app.entryUrl;
  }
});

const appUnavailableText = computed(() => {
  const app = props.form?.app;
  if (!app?.available) return '应用代码来源不可用，请联系世界管理员';
  if (!app.enabled) return '世界应用尚未启用';
  return '应用暂不可用';
});
const hasEmbed = computed(() => embedCode.value.length > 0);
const look = computed(() => props.presentation ?? DEFAULT_WEB_PRESENTATION);
// 空状态与不可用提示不套用透明、穿透和越界，始终清晰可读。
const hasFrame = computed(() => (props.form?.app ? !!appEntryUrl.value : hasEmbed.value || !!props.form?.url));

const getEmbedConfig = () => {
  if (typeof window === 'undefined' || !props.enableChannelEmbed || !props.form?.bridgePolicy?.enabled) return '';
  let sdkUrl = `${window.location.origin}/api/v1/channel-embed-sdk.js`;
  try {
    const base = new URL(urlBase || '/', window.location.href);
    const path = base.pathname.replace(/\/+$/, '');
    sdkUrl = `${base.origin}${path}/api/v1/channel-embed-sdk.js`;
  } catch {
    // Keep same-origin default when deployment base cannot be resolved.
  }
  return {
    hostOrigin: window.location.origin,
    sdkUrl,
  };
};

const embedBootstrap = () => {
  const config = getEmbedConfig();
  if (!config) return '';
  const serialized = JSON.stringify(config).replace(/</g, '\\u003c');
  return `<script>window.__SEALCHAT_EMBED_CONFIG__=${serialized};<\/script>`;
};

const injectIframeConfig = (raw: string) => {
  const config = getEmbedConfig();
  if (!config || typeof DOMParser === 'undefined') return raw;
  try {
    const document = new DOMParser().parseFromString(raw, 'text/html');
    const iframe = document.body.querySelector('iframe');
    const source = iframe?.getAttribute('src');
    if (!iframe || !source) return raw;
    const url = new URL(source, window.location.href);
    if (!['http:', 'https:'].includes(url.protocol)) return raw;
    if (!url.searchParams.has('hostOrigin')) url.searchParams.set('hostOrigin', config.hostOrigin);
    if (!url.searchParams.has('sdkUrl')) url.searchParams.set('sdkUrl', config.sdkUrl);
    iframe.setAttribute('src', url.toString());
    return document.body.innerHTML;
  } catch {
    return raw;
  }
};

const injectEmbedBootstrap = (raw: string) => {
  const bootstrap = embedBootstrap();
  if (!bootstrap) return raw;
  if (/<head\b/i.test(raw)) return raw.replace(/(<head\b[^>]*>)/i, `$1${bootstrap}`);
  if (/<body\b/i.test(raw)) return raw.replace(/(<body\b[^>]*>)/i, `$1${bootstrap}`);
  return `${bootstrap}${raw}`;
};

const injectViewportBootstrap = (raw: string) => {
  const bootstrap = srcdocViewportBootstrap(raw);
  if (!bootstrap) return raw;
  if (/<head\b/i.test(raw)) return raw.replace(/(<head\b[^>]*>)/i, (match) => match + bootstrap);
  // 不放在 doctype 之前，避免页面落入怪异模式。
  return raw.replace(/^\s*(?:<!doctype[^>]*>\s*)?(?:<html\b[^>]*>)?/i, (match) => match + bootstrap);
};

const isSingleIframeEmbed = computed(() => {
  if (!hasEmbed.value) {
    return false;
  }
  const normalized = embedCode.value.replace(/<!--[\s\S]*?-->/g, '').trim();
  return /^<iframe\b[\s\S]*<\/iframe>$/i.test(normalized);
});

const sanitizedIframeEmbed = computed(() => {
  if (!isSingleIframeEmbed.value) {
    return '';
  }
  const sanitized = DOMPurify.sanitize(embedCode.value, {
    ADD_ATTR: ['allow', 'allowfullscreen', 'frameborder', 'referrerpolicy', 'loading', 'sandbox'],
    ADD_TAGS: ['iframe'],
  });
  return injectIframeConfig(sanitized);
});

const isSrcDocEmbed = computed(() => hasEmbed.value && !isSingleIframeEmbed.value);

const embedSrcDoc = computed(() => {
  if (!hasEmbed.value) {
    return '';
  }
  if (isSingleIframeEmbed.value) {
    return '';
  }
  const raw = injectEmbedBootstrap(injectViewportBootstrap(embedCode.value));
  const hasHtmlShell = /<(?:!doctype|html|head|body)\b/i.test(raw);
  if (hasHtmlShell) {
    return raw;
  }
  return [
    '<!doctype html>',
    '<html><head><meta charset="utf-8">',
    '<meta name="viewport" content="width=device-width, initial-scale=1">',
    '<style>',
    'html,body{margin:0;padding:0;width:100%;height:100%;overflow:auto;background:transparent;border:0;outline:0;scrollbar-width:thin;scrollbar-color:rgba(148,163,184,.42) transparent;}',
    '*{box-sizing:border-box;}',
    '*::-webkit-scrollbar{width:6px;height:6px;}',
    '*::-webkit-scrollbar-track{background:transparent;}',
    '*::-webkit-scrollbar-thumb{background:rgba(148,163,184,.4);border-radius:999px;}',
    '*::-webkit-scrollbar-thumb:hover{background:rgba(148,163,184,.62);}',
    '</style>',
    '</head><body>',
    raw,
    '</body></html>',
  ].join('');
});

const setupChannelEmbed = async () => {
  const epoch = ++embedSetupEpoch;
  instancePicker.value?.cancel();
  embedHost?.stop();
  embedHost = null;
  if (!props.enableChannelEmbed || !props.form?.id || !props.form.bridgePolicy?.enabled || !props.channelId) return;
  await nextTick();
  if (epoch !== embedSetupEpoch) return;
  if (!user.info?.id || !props.enableChannelEmbed || !props.form?.id || !props.form.bridgePolicy?.enabled || !props.channelId) return;
  const iframe = frameRoot.value?.querySelector('iframe');
  if (!(iframe instanceof HTMLIFrameElement)) return;
  embedHost = createChannelEmbedHost({
    chat,
    user,
    characterCard,
    characterSnapshot,
    form: props.form,
    iframe,
    worldId: String(chat.currentWorldId || ''),
    channelId: props.channelId,
    theaterCharacterSource: props.theaterCharacterSource,
    theaterDialogueSource: createChannelEmbedTheaterDialogue(chatEvent, resolveAttachmentUrl),
    theaterEventSink: props.theaterEventSink,
    theaterContext: props.theaterContext,
    interopPicker: (request) => instancePicker.value?.pick(request) ?? Promise.resolve(null),
  });
};

onMounted(() => { void setupChannelEmbed(); });
watch([
  () => props.enableChannelEmbed,
  () => props.form?.id,
  () => props.form?.url,
  () => props.form?.embedCode,
  () => channelEmbedPolicySignature(props.form?.bridgePolicy),
  () => props.form?.app?.generation,
  () => props.channelId,
  () => props.theaterCharacterSource,
  () => props.theaterEventSink,
  () => JSON.stringify(props.theaterContext),
], () => { void setupChannelEmbed(); });
watch(() => user.info.id, (userId, previousUserId) => {
  if (!userId) {
    embedHost?.stop();
    embedHost = null;
  } else if (previousUserId && previousUserId !== userId) {
    embedHost?.stop();
    embedHost = null;
    void setupChannelEmbed();
  } else if (!embedHost) {
    void setupChannelEmbed();
  }
});
onBeforeUnmount(() => { embedSetupEpoch++; embedHost?.stop(); embedHost = null; });
</script>

<style scoped>
.iform-frame {
  position: relative;
  width: 100%;
  height: 100%;
  background-color: var(--sc-bg-panel, rgba(15, 23, 42, 0.03));
  border-radius: 12px;
  overflow: hidden;
  border: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.06));
  display: flex;
  align-items: stretch;
  justify-content: stretch;
}

.iform-frame__iframe {
  width: 100%;
  height: 100%;
  border: none;
  display: block;
  background: transparent;
}

.iform-frame__html {
  width: 100%;
  height: 100%;
}

.iform-frame__html :deep(iframe) {
  display: block;
  border: none;
}

.iform-frame__empty {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 100%;
}

.iform-frame.has-embed {
  overflow: hidden;
}

.iform-frame.has-srcdoc-embed {
  border: none;
  background: transparent;
}

.iform-frame.has-inline-embed {
  align-items: flex-start;
  justify-content: flex-start;
  overflow: visible;
}

.iform-frame.has-inline-embed .iform-frame__html {
  width: auto;
  height: auto;
  overflow: visible;
}

.iform-frame.is-transparent {
  border-color: transparent;
  background: transparent;
}

.iform-frame.is-bleeding {
  overflow: visible;
  border-radius: 0;
}

/* 越界需要确定的渲染尺寸，粘贴的 iframe 改为填满渲染区。 */
.iform-frame.is-bleeding .iform-frame__html,
.iform-frame.is-bleeding .iform-frame__html :deep(iframe) {
  width: 100% !important;
  height: 100% !important;
}
</style>
