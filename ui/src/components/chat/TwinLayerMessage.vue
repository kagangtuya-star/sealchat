<script setup lang="ts">
import { computed, inject, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue';
import DOMPurify from 'dompurify';
import { tiptapJsonToHtml } from '@/utils/tiptap-render';
import { hasPerformanceContent, parsePerformanceInstructions } from '@/utils/tiptap-performance-parser';
import { isAnimatedPerformanceEnterMode, resolvePerformanceEnterClassNames } from '@/utils/tiptap-performance-mark';
import { textEffectTemplates, textEffectWorldKey } from '@/features/text-effect-template';
import { createTextEffectChars, createTextEffectRoot, markTextEffect, prefersReducedMotion, prepareInlineTextEffects } from '@/features/text-effect-template/dom';
import { createTwinLayerPlayback } from './twinLayerPlayback';
import type { TwinLayerPlaybackChar } from './twinLayerPlayback';
import '@/assets/performance-keyframes.css';

const props = withDefaults(defineProps<{
  content: string
  autoplay?: boolean
  debugPlayback?: boolean
  charactersPerSecond?: number
  baseUrl?: string
  imageClass?: string
  linkClass?: string
  attachmentResolver?: (src: string) => string
}>(), {
  content: '',
  autoplay: false,
  debugPlayback: false,
  baseUrl: '',
  imageClass: 'inline-image',
  linkClass: 'text-blue-500',
});

const emit = defineEmits<{
  (event: 'state-change', value: { waiting: boolean; playing: boolean; completed: boolean }): void
  (event: 'completed'): void
}>();

const hostRef = ref<HTMLElement | null>(null);
const baseRef = ref<HTMLElement | null>(null);
// Playback callbacks compare the original engine by identity; deep refs proxy it and drop every state update.
const playback = shallowRef<ReturnType<typeof createTwinLayerPlayback> | null>(null);
const visibleText = ref('');
const waiting = ref(false);
const playing = ref(false);
const completed = ref(false);
// 逻辑完成仍按引擎通知父级；仅切层样式等待实际进入动画收尾。
let visualCompleted = false;
let skipEnterAnimations = false;
const overlayTextRef = ref<HTMLElement | null>(null);
const mounted = ref(false);
let trackingSegmentIndex = 0;

// 自定义模板：底层文本是稳定实例，叠加层只在逐字播放期间承接已出现完的片段。
type TemplateHandle = ReturnType<typeof textEffectTemplates.attach>;
type TemplateRun = { id: string; last: number; count: number; final: boolean };
const templateWorld = inject(textEffectWorldKey, null);
let baseTemplates: Array<{ root: HTMLElement; handle: TemplateHandle }> = [];
let overlayTemplates: TemplateHandle[] = [];
let overlayRun: { run: TemplateRun; text: HTMLElement; chars: HTMLElement[]; handle: TemplateHandle } | null = null;
let reducedMotion = false;

const debug = (event: string, detail?: Record<string, unknown>) => {
  if (!props.debugPlayback) return;
  console.info(`[theater-dialogue] player.${event}`, detail || {});
};

const parsedDoc = computed(() => {
  if (!props.content) {
    return null;
  }
  try {
    const doc = JSON.parse(props.content);
    return hasPerformanceContent(doc) ? doc : null;
  } catch {
    return null;
  }
});

const instructions = computed(() => {
  const doc = parsedDoc.value;
  if (!doc) {
    return [];
  }
  return parsePerformanceInstructions(doc);
});

const templateRuns = computed(() => {
  const runs = new Map<number, TemplateRun>();
  let current: TemplateRun | null = null;
  instructions.value.forEach((entry) => {
    if (current) current.final = false;
    if (entry.type === 'command') return;
    const id = entry.type === 'char' ? entry.effects.customEffectId : undefined;
    if (entry.type !== 'char' || !id) {
      current = null;
      return;
    }
    if (current?.id !== id) current = { id, last: entry.index, count: 0, final: true };
    current.last = entry.index;
    current.final = true;
    if (entry.char.trim()) current.count += 1;
    runs.set(entry.index, current);
  });
  return runs;
});

const hasBlurBackdrop = computed(() => instructions.value.some((entry) => (
  entry.type === 'char' && entry.effects.enterMode === 'blur'
)));

// 除朦胧显现外的逐字进入效果都从空白开始，播放期间隐藏底层静态文本。
const hasHiddenBackdrop = computed(() => instructions.value.some((entry) => (
  entry.type === 'char'
  && entry.effects.enterMode !== 'blur'
  && isAnimatedPerformanceEnterMode(entry.effects.enterMode)
)));

const baseHtml = computed(() => {
  if (!props.content) {
    return '';
  }
  return DOMPurify.sanitize(tiptapJsonToHtml(props.content, {
    baseUrl: props.baseUrl,
    imageClass: props.imageClass,
    linkClass: props.linkClass,
    attachmentResolver: props.attachmentResolver,
  }));
});

const syncDom = () => {
  const root = hostRef.value;
  if (!root) return;
  root.classList.toggle('is-waiting', waiting.value);
  root.classList.toggle('is-playing', playing.value);
  root.classList.toggle('is-completed', visualCompleted);
  root.classList.toggle('has-blur-backdrop', hasBlurBackdrop.value);
  root.classList.toggle('has-hidden-backdrop', hasHiddenBackdrop.value);
  if (visualCompleted) stopOverlayTemplates();
  baseTemplates.forEach(({ handle }) => handle.play(visualCompleted && !reducedMotion));
};

const stopOverlayTemplates = () => {
  overlayTemplates.forEach((handle) => handle.stop());
  overlayTemplates = [];
};

const clearOverlayDom = () => {
  visibleText.value = '';
  trackingSegmentIndex = 0;
  stopOverlayTemplates();
  overlayRun = null;
  if (overlayTextRef.value) {
    overlayTextRef.value.textContent = '';
  }
};

const prepareBasePerformanceDom = () => {
  const root = baseRef.value;
  if (!root) return;
  root.querySelectorAll<HTMLElement>('.tiptap-performance').forEach((performance) => {
    if (performance.dataset.performanceCharsPrepared === 'true') return;
    performance.dataset.performanceCharsPrepared = 'true';
    const walker = document.createTreeWalker(performance, NodeFilter.SHOW_TEXT);
    const textNodes: Text[] = [];
    let current = walker.nextNode();
    while (current) {
      const parent = current.parentElement;
      if (parent && !parent.closest('rt') && parent.closest('.tiptap-performance') === performance) {
        textNodes.push(current as Text);
      }
      current = walker.nextNode();
    }
    let charIndex = 0;
    const renderedChars: HTMLElement[] = [];
    textNodes.forEach((node) => {
      const fragment = document.createDocumentFragment();
      const segments = node.data.match(/[A-Za-z0-9]+(?:['’-][A-Za-z0-9]+)*|\s+|./gu) || [];
      segments.forEach((segment) => {
        if (/^\s+$/u.test(segment)) {
          fragment.append(segment);
          return;
        }
        const span = document.createElement('span');
        span.className = 'twin-layer-message__base-char';
        span.style.setProperty('--performance-char-index', String(charIndex));
        span.textContent = segment;
        renderedChars.push(span);
        charIndex += 1;
        fragment.appendChild(span);
      });
      node.replaceWith(fragment);
    });
    renderedChars[renderedChars.length - 1]?.classList.add('twin-layer-message__base-char--tail');
  });
  // v-html 只在内容变化时重建节点，旧实例随之失效。
  baseTemplates = baseTemplates.filter(({ root: element, handle }) => {
    if (element.isConnected) return true;
    handle.stop();
    return false;
  });
  prepareInlineTextEffects(root).forEach((instance) => {
    baseTemplates.push({
      root: instance.root,
      handle: textEffectTemplates.attach({ ...instance, worldId: templateWorld?.value, still: true }),
    });
  });
};

/** 片段首字出现时建立实例，末字出现后才交给脚本；若播放随即结束则由底层实例接手。 */
const beginTemplateRun = (host: HTMLElement, run: TemplateRun) => {
  if (overlayRun?.run === run) return overlayRun;
  const { root, text } = createTextEffectRoot();
  const instance = markTextEffect({ kind: 'inline', id: run.id }, root, text, run.count);
  const handle = textEffectTemplates.attach({ ...instance, worldId: templateWorld?.value, still: true });
  overlayTemplates.push(handle);
  host.appendChild(root);
  overlayRun = { run, text, chars: instance.chars, handle };
  return overlayRun;
};

const appendTextDecoration = (span: HTMLElement, value: string) => {
  const current = span.style.textDecoration;
  span.style.textDecoration = current ? `${current} ${value}` : value;
};

const applyTextStyleAttrs = (span: HTMLElement, attrs: Record<string, any>) => {
  const fontSize = String(attrs.fontSize || '').trim();
  const color = String(attrs.color || '').trim();
  const fontFamily = String(attrs.fontFamily || attrs.platformFontFamily || '').trim();
  const fontAssetId = String(attrs.fontAssetId || '').trim();
  const platformFontFamily = String(attrs.platformFontFamily || '').trim();
  if (fontSize) {
    span.style.fontSize = fontSize;
  }
  if (color) {
    span.style.color = color;
  }
  if (fontFamily) {
    span.style.fontFamily = fontFamily;
  }
  if (fontAssetId) {
    span.dataset.platformFontId = fontAssetId;
  }
  if (platformFontFamily) {
    span.dataset.platformFontFamily = platformFontFamily;
  }
  const toneIntensity = Number(attrs.toneIntensity);
  if (Number.isFinite(toneIntensity)) {
    span.style.setProperty('--performance-tone-intensity', String(toneIntensity));
  }
};

const applyVisualMarks = (span: HTMLElement, marks: TwinLayerPlaybackChar['marks'] = []) => {
  marks.forEach((mark) => {
    const attrs = mark.attrs || {};
    switch (mark.type) {
      case 'bold':
        span.style.fontWeight = '700';
        break;
      case 'italic':
        span.style.fontStyle = 'italic';
        break;
      case 'underline':
        appendTextDecoration(span, 'underline');
        break;
      case 'strike':
        appendTextDecoration(span, 'line-through');
        break;
      case 'code':
        span.classList.add('twin-layer-message__char--code');
        break;
      case 'highlight': {
        const color = String(attrs.color || '').trim();
        if (color) {
          span.style.backgroundColor = color;
        }
        break;
      }
      case 'spoiler':
        span.classList.add('tiptap-spoiler');
        break;
      case 'ruby':
        span.classList.add('tiptap-ruby');
        if (attrs.rubyText) {
          span.dataset.rubyText = String(attrs.rubyText);
        }
        if (attrs.rubyBaseFontFamily || attrs.rubyFontFamily) {
          span.style.setProperty('--ruby-base-font-family', String(attrs.rubyBaseFontFamily || attrs.rubyFontFamily));
        }
        if (attrs.rubyRtFontFamily || attrs.rubyFontFamily) {
          span.style.setProperty('--ruby-rt-font-family', String(attrs.rubyRtFontFamily || attrs.rubyFontFamily));
        }
        if (attrs.rubyBaseFontSize || attrs.rubyFontSize) {
          span.style.setProperty('--ruby-base-font-size', String(attrs.rubyBaseFontSize || attrs.rubyFontSize));
        }
        if (attrs.rubyRtFontSize || attrs.rubyFontSize) {
          span.style.setProperty('--ruby-rt-font-size', String(attrs.rubyRtFontSize || attrs.rubyFontSize));
        }
        if (attrs.rubyColor) {
          span.style.setProperty('--ruby-color', String(attrs.rubyColor));
        }
        if (attrs.rubyFontWeight) {
          span.style.setProperty('--ruby-font-weight', String(attrs.rubyFontWeight));
        }
        if (attrs.rubyFontStyle) {
          span.style.setProperty('--ruby-font-style', String(attrs.rubyFontStyle));
        }
        if (attrs.rubyTextDecoration) {
          span.style.setProperty('--ruby-text-decoration', String(attrs.rubyTextDecoration));
        }
        if (attrs.rubyBackgroundColor) {
          span.style.setProperty('--ruby-background-color', String(attrs.rubyBackgroundColor));
        }
        if (attrs.rubySpoiler === 'true') {
          span.dataset.rubySpoiler = 'true';
        }
        break;
      case 'textStyle':
        applyTextStyleAttrs(span, attrs);
        break;
      case 'performance':
        span.classList.add('tiptap-performance', ...resolvePerformanceEnterClassNames(attrs.enterMode));
        if (Number.isFinite(Number(attrs.enterSpeed))) {
          span.style.setProperty('--performance-enter-speed', String(Number(attrs.enterSpeed)));
        }
        if (Number.isFinite(Number(attrs.toneIntensity))) {
          span.style.setProperty('--performance-tone-intensity', String(Number(attrs.toneIntensity)));
        }
        break;
    }
  });
};

const appendChar = (entry: TwinLayerPlaybackChar) => {
  visibleText.value += entry.char;
  const overlay = overlayTextRef.value;
  if (!overlay) {
    return;
  }
  const run = playback.value ? templateRuns.value.get(entry.index) : undefined;
  const template = run && beginTemplateRun(overlay, run);
  const host = template?.text ?? overlay;
  const span = document.createElement('span');
  span.className = 'twin-layer-message__char';
  applyVisualMarks(span, entry.marks);
  span.style.setProperty('--performance-char-index', String(entry.index));
  const glyph = document.createElement('span');
  glyph.className = 'twin-layer-message__char-glyph';
  if (entry.effects.effect) {
    glyph.classList.add(`fx-${entry.effects.effect}`);
  }
  span.classList.add(...resolvePerformanceEnterClassNames(entry.effects.enterMode));
  if (entry.effects.enterMode === 'tracking') {
    const trackingOffset = Math.min(0.2 + trackingSegmentIndex * 0.06, 1.2);
    span.style.setProperty('--performance-tracking-offset', `${trackingOffset.toFixed(2)}em`);
    trackingSegmentIndex += 1;
  } else {
    trackingSegmentIndex = 0;
  }
  if (entry.effects.scale) {
    span.classList.add(`scale-${entry.effects.scale}`);
  }
  if (Number.isFinite(Number(entry.effects.toneIntensity))) {
    span.style.setProperty('--performance-tone-intensity', String(Number(entry.effects.toneIntensity)));
  }
  if (template) {
    glyph.appendChild(createTextEffectChars(entry.char, [{ kind: 'inline', id: template.run.id }]));
    const char = glyph.firstElementChild;
    if (char instanceof HTMLElement) {
      char.style.setProperty('--i', String(template.chars.length));
      char.style.textDecoration = span.style.textDecoration;
      template.chars.push(char);
    }
  } else {
    glyph.textContent = entry.char;
  }
  span.appendChild(glyph);
  host.appendChild(span);
  if (template && entry.index === template.run.last && !template.run.final && !reducedMotion) {
    template.handle.play(true);
  }
};

const appendBreak = () => {
  visibleText.value += '\n';
  trackingSegmentIndex = 0;
  const host = overlayTextRef.value;
  if (!host) {
    return;
  }
  host.appendChild(document.createElement('br'));
};

const renderFinalOverlay = () => {
  clearOverlayDom();
  instructions.value.forEach((entry) => {
    if (entry.type === 'char') {
      appendChar(entry);
      return;
    }
    if (entry.type === 'break') {
      appendBreak();
    }
  });
  waiting.value = false;
  playing.value = false;
  completed.value = true;
  visualCompleted = true;
  syncDom();
};

const finishOverlay = async (engine: ReturnType<typeof createTwinLayerPlayback>) => {
  if (!skipEnterAnimations) {
    const animations = overlayTextRef.value?.getAnimations?.({ subtree: true }).filter((animation) => (
      typeof CSSAnimation !== 'undefined'
      && animation instanceof CSSAnimation
      && animation.animationName.startsWith('sc-performance-enter-')
      && animation.playState === 'running'
      && Number.isFinite(animation.effect?.getComputedTiming().endTime)
    )) || [];
    // 只等待实际运行中的进入动画；暂停、取消或不支持 CSSAnimation 的环境直接回退切层。
    await Promise.allSettled(animations.map((animation) => animation.finished));
  }
  if (engine !== playback.value) return;
  visualCompleted = true;
  syncDom();
};

const refreshState = (engine = playback.value) => {
  if (!engine || engine !== playback.value) return;
  waiting.value = engine.isWaiting();
  playing.value = engine.getState() === 'playing';
  completed.value = engine.getState() === 'completed';
  visibleText.value = engine.getVisibleText();
  syncDom();
  emit('state-change', {
    waiting: waiting.value,
    playing: playing.value,
    completed: completed.value,
  });
  debug('state', {
    state: engine.getState(),
    waiting: waiting.value,
    playing: playing.value,
    completed: completed.value,
    visibleLength: Array.from(visibleText.value).length,
  });
};

const startPlayback = async () => {
  if (!parsedDoc.value) {
    visibleText.value = '';
    syncDom();
    return;
  }
  let engine!: ReturnType<typeof createTwinLayerPlayback>;
  engine = createTwinLayerPlayback(instructions.value, {
    charactersPerSecond: props.charactersPerSecond,
    onChar: (entry) => {
      appendChar(entry);
    },
    onBreak: appendBreak,
    onStateChange: () => refreshState(engine),
  });
  playback.value = engine;
  debug('start', { instructionCount: instructions.value.length });
  await engine.play();
  if (engine === playback.value && engine.getState() === 'completed') {
    void finishOverlay(engine);
    debug('completed');
    emit('completed');
  }
  refreshState(engine);
};

const disposePlayback = () => {
  const engine = playback.value;
  playback.value = null;
  engine?.dispose();
};

const replay = async () => {
  disposePlayback();
  clearOverlayDom();
  visualCompleted = false;
  skipEnterAnimations = false;
  syncDom();
  await startPlayback();
};

const skip = () => {
  debug('skip');
  skipEnterAnimations = true;
  if (playback.value?.getState() === 'completed') {
    visualCompleted = true;
    syncDom();
    return;
  }
  playback.value?.skip();
  refreshState();
};

const handleOverlayClick = () => {
  if (waiting.value) {
    playback.value?.continuePlayback();
  }
};

defineExpose({
  skip,
  replay,
  continuePlayback: handleOverlayClick,
  getPlaybackProgress: () => playback.value?.getProgress(),
});

const renderCurrentContent = () => {
  prepareBasePerformanceDom();
  if (!props.autoplay) {
    disposePlayback();
    renderFinalOverlay();
    return;
  }
  void replay();
};

watch(() => [props.content, props.autoplay] as const, ([content, autoplay], [previousContent]) => {
  if (!mounted.value) {
    return;
  }
  // 剧场模式收到逻辑完成后会关闭 autoplay，保留本轮 overlay 的视觉收尾。
  if (content === previousContent && !autoplay && playback.value?.getState() === 'completed') {
    return;
  }
  void nextTick(renderCurrentContent);
});

watch(() => props.charactersPerSecond, (charactersPerSecond) => {
  playback.value?.setCharactersPerSecond(charactersPerSecond);
});

onMounted(() => {
  mounted.value = true;
  reducedMotion = prefersReducedMotion();
  hostRef.value?.classList.toggle('sc-fx-still', reducedMotion);
  void nextTick(renderCurrentContent);
});

onBeforeUnmount(() => {
  disposePlayback();
  stopOverlayTemplates();
  baseTemplates.forEach(({ handle }) => handle.stop());
  baseTemplates = [];
});
</script>

<template>
  <div ref="hostRef" class="twin-layer-message">
    <div ref="baseRef" class="twin-layer-message__base" v-html="baseHtml"></div>
    <div class="twin-layer-message__overlay" aria-hidden="true" @click.stop="handleOverlayClick">
      <span ref="overlayTextRef" class="twin-layer-message__overlay-text"></span>
    </div>
  </div>
</template>

<style>
.twin-layer-message {
  position: relative;
}

.twin-layer-message__base {
  opacity: 0.25;
  filter: blur(0.6px);
  user-select: none;
  pointer-events: none;
  transition: opacity 180ms ease, filter 180ms ease;
}

.twin-layer-message.has-blur-backdrop:not(.is-completed) .twin-layer-message__base {
  opacity: 0.16;
  filter: blur(3px);
}

.twin-layer-message.has-hidden-backdrop:not(.is-completed) .twin-layer-message__base {
  opacity: 0;
  filter: none;
}

.twin-layer-message.has-hidden-backdrop:not(.is-completed) .twin-layer-message__base .tiptap-performance {
  opacity: 0;
}

.twin-layer-message.is-completed .twin-layer-message__base {
  opacity: 1;
  filter: none;
  pointer-events: auto;
  user-select: auto;
}

.twin-layer-message__overlay {
  position: absolute;
  inset: 0;
  pointer-events: auto;
  transition: opacity 180ms ease;
}

.twin-layer-message.is-completed .twin-layer-message__overlay {
  opacity: 0;
  pointer-events: none;
}

.twin-layer-message.is-waiting .twin-layer-message__overlay {
  background:
    radial-gradient(circle at center, color-mix(in srgb, var(--primary-color, #60a5fa) 18%, transparent), transparent 68%),
    linear-gradient(90deg, transparent, color-mix(in srgb, var(--primary-color, #60a5fa) 8%, transparent), transparent);
  box-shadow:
    inset 0 0 0 1px color-mix(in srgb, var(--primary-color, #60a5fa) 28%, transparent),
    inset 0 0 2.4rem color-mix(in srgb, var(--primary-color, #60a5fa) 10%, transparent);
}

.twin-layer-message__overlay-text {
  white-space: pre-wrap;
}

/* 演出结构属于功能样式：主题可以改字体/颜色，但不应破坏逐字动画节点。 */
:root[data-sc-surface] .tiptap-performance,
.twin-layer-message__overlay-text .tiptap-performance,
.twin-layer-message__base .tiptap-performance {
  display: inline-block !important;
  transform-origin: center !important;
  --performance-scale: scale(1);
  --performance-tone-intensity: 0;
  --performance-char-index: 0;
  --performance-tone-weight: clamp(320, calc(500 + var(--performance-tone-intensity) * 110), 920);
  --performance-tone-spacing: clamp(-0.03em, calc(var(--performance-tone-intensity) * 0.012em), 0.08em);
  --performance-tone-skew: calc(var(--performance-tone-intensity) * 0.7deg);
  --performance-tone-brightness: clamp(0.82, calc(1 + var(--performance-tone-intensity) * 0.04), 1.18);
  font-weight: var(--performance-tone-weight);
  letter-spacing: var(--performance-tone-spacing);
  filter: brightness(var(--performance-tone-brightness));
}

:root[data-sc-surface] .twin-layer-message__char {
  display: inline-block !important;
  transform-origin: center !important;
}

:root[data-sc-surface] .twin-layer-message__char-glyph {
  display: inline-block !important;
  transform-origin: center !important;
}

:root[data-sc-surface] .twin-layer-message__base .twin-layer-message__base-char {
  display: inline-block !important;
  transform-origin: center !important;
}

.twin-layer-message__char--code {
  border-radius: 0.25em;
  padding: 0.02em 0.22em;
  background: var(--chat-inline-code-bg, rgba(148, 163, 184, 0.18));
  color: var(--chat-inline-code-fg, inherit);
  font-family: var(--sc-code-font, ui-monospace, SFMono-Regular, Consolas, monospace);
}

:root[data-sc-surface] .twin-layer-message__base .tiptap-performance.fx-wave .twin-layer-message__base-char,
:root[data-sc-surface] .tiptap-performance.fx-wave,
:root[data-sc-surface] .twin-layer-message .fx-wave {
  animation: sc-performance-wave 2.6s cubic-bezier(.45,.05,.2,1) infinite !important;
  animation-delay: calc(var(--performance-char-index) * -150ms) !important;
}

:root[data-sc-surface] .twin-layer-message__base .tiptap-performance.fx-shake .twin-layer-message__base-char,
:root[data-sc-surface] .tiptap-performance.fx-shake,
:root[data-sc-surface] .twin-layer-message .fx-shake {
  animation: sc-performance-shake 0.24s linear infinite !important;
}

:root[data-sc-surface] .twin-layer-message__base .tiptap-performance.fx-rainbow .twin-layer-message__base-char,
:root[data-sc-surface] .tiptap-performance.fx-rainbow,
:root[data-sc-surface] .twin-layer-message .fx-rainbow {
  animation: sc-performance-rainbow 1.8s linear infinite !important;
}

:root[data-sc-surface] .twin-layer-message__base .tiptap-performance.fx-glitch .twin-layer-message__base-char,
:root[data-sc-surface] .tiptap-performance.fx-glitch,
:root[data-sc-surface] .twin-layer-message .fx-glitch {
  animation: sc-performance-glitch 0.65s steps(2, end) infinite !important;
}

:root[data-sc-surface] .twin-layer-message__base .tiptap-performance.fx-blink .twin-layer-message__base-char,
:root[data-sc-surface] .tiptap-performance.fx-blink,
:root[data-sc-surface] .twin-layer-message .fx-blink {
  animation: sc-performance-blink 1.6s ease-in-out infinite !important;
}

:root[data-sc-surface] .twin-layer-message__base .tiptap-performance.fx-glow .twin-layer-message__base-char,
:root[data-sc-surface] .tiptap-performance.fx-glow,
:root[data-sc-surface] .twin-layer-message .fx-glow {
  animation: sc-performance-glow 2.8s ease-in-out infinite !important;
}

:root[data-sc-surface] .twin-layer-message__base .tiptap-performance.fx-pulse .twin-layer-message__base-char,
:root[data-sc-surface] .tiptap-performance.fx-pulse,
:root[data-sc-surface] .twin-layer-message .fx-pulse {
  animation: sc-performance-pulse 1.8s ease-in-out infinite !important;
}

:root[data-sc-surface] .twin-layer-message__base .tiptap-performance.fx-float .twin-layer-message__base-char,
:root[data-sc-surface] .tiptap-performance.fx-float,
:root[data-sc-surface] .twin-layer-message .fx-float {
  animation: sc-performance-float 3.2s ease-in-out infinite !important;
  animation-delay: calc(var(--performance-char-index) * -110ms) !important;
}

/* 摇摆以字符底部为支点；选择器需压过 base 层 .tiptap-performance 的 transform-origin，且只作用于 sway。 */
:root[data-sc-surface] .twin-layer-message__char-glyph.fx-sway,
:root[data-sc-surface] .twin-layer-message__base .tiptap-performance.fx-sway .twin-layer-message__base-char,
:root[data-sc-surface] .tiptap-performance.fx-sway {
  transform-origin: center bottom !important;
}

:root[data-sc-surface] .twin-layer-message__base .tiptap-performance.fx-sway .twin-layer-message__base-char,
:root[data-sc-surface] .tiptap-performance.fx-sway,
:root[data-sc-surface] .twin-layer-message .fx-sway {
  animation: sc-performance-sway 2.6s ease-in-out infinite !important;
  animation-delay: calc(var(--performance-char-index) * -90ms) !important;
}

/* 心跳整段同步，不做逐字错相，避免变成波浪式缩放。 */
:root[data-sc-surface] .twin-layer-message__base .tiptap-performance.fx-heartbeat .twin-layer-message__base-char,
:root[data-sc-surface] .tiptap-performance.fx-heartbeat,
:root[data-sc-surface] .twin-layer-message .fx-heartbeat {
  animation: sc-performance-heartbeat 1.8s ease-out infinite !important;
}

:root[data-sc-surface] .twin-layer-message__base .tiptap-performance.fx-wobble .twin-layer-message__base-char,
:root[data-sc-surface] .tiptap-performance.fx-wobble,
:root[data-sc-surface] .twin-layer-message .fx-wobble {
  animation: sc-performance-wobble 1.8s ease-in-out infinite !important;
  animation-delay: calc(var(--performance-char-index) * -70ms) !important;
}

/* 段尾字形只保留轻微位移/旋转，避免非等比缩放让标点或复杂汉字显得变形。 */
:root[data-sc-surface] .twin-layer-message__base .tiptap-performance.fx-wobble .twin-layer-message__base-char--tail {
  animation-name: sc-performance-wobble-tail !important;
}

:root[data-sc-surface] .tiptap-performance.enter-blur,
:root[data-sc-surface] .twin-layer-message .enter-blur {
  animation: sc-performance-enter-blur 0.42s ease-out both !important;
}

:root[data-sc-surface] .tiptap-performance.enter-typewriter,
:root[data-sc-surface] .twin-layer-message .enter-typewriter {
  animation: sc-performance-enter-typewriter calc(140ms + (10 - var(--performance-enter-speed, 5)) * 26ms) cubic-bezier(.17,.84,.44,1) both !important;
}

/* 进入动画挂在字符外层 span，持续效果挂在内层 glyph，两者 transform 逐层叠加。 */
:root[data-sc-surface] .tiptap-performance.enter-fade,
:root[data-sc-surface] .twin-layer-message .enter-fade {
  animation: sc-performance-enter-fade calc(220ms + (10 - var(--performance-enter-speed, 5)) * 34ms) ease-out both !important;
}

:root[data-sc-surface] .tiptap-performance.enter-rise,
:root[data-sc-surface] .twin-layer-message .enter-rise {
  animation: sc-performance-enter-rise calc(240ms + (10 - var(--performance-enter-speed, 5)) * 34ms) cubic-bezier(.17,.84,.44,1) both !important;
}

:root[data-sc-surface] .tiptap-performance.enter-drop,
:root[data-sc-surface] .twin-layer-message .enter-drop {
  animation: sc-performance-enter-drop calc(260ms + (10 - var(--performance-enter-speed, 5)) * 34ms) cubic-bezier(.3,.7,.4,1) both !important;
}

:root[data-sc-surface] .tiptap-performance.enter-zoom,
:root[data-sc-surface] .twin-layer-message .enter-zoom {
  animation: sc-performance-enter-zoom calc(240ms + (10 - var(--performance-enter-speed, 5)) * 30ms) cubic-bezier(.2,.8,.3,1) both !important;
}

:root[data-sc-surface] .tiptap-performance.enter-tracking,
:root[data-sc-surface] .twin-layer-message .enter-tracking {
  animation: sc-performance-enter-tracking calc(280ms + (10 - var(--performance-enter-speed, 5)) * 36ms) cubic-bezier(.17,.84,.44,1) both !important;
}

:root[data-sc-surface] .tiptap-performance.enter-flash,
:root[data-sc-surface] .twin-layer-message .enter-flash {
  animation: sc-performance-enter-flash calc(260ms + (10 - var(--performance-enter-speed, 5)) * 30ms) linear both !important;
}

:root[data-sc-surface] .tiptap-performance.enter-glitch,
:root[data-sc-surface] .twin-layer-message .enter-glitch {
  animation: sc-performance-enter-glitch calc(280ms + (10 - var(--performance-enter-speed, 5)) * 30ms) steps(1, end) both !important;
}

:root[data-sc-surface] .tiptap-performance.enter-slam,
:root[data-sc-surface] .twin-layer-message .enter-slam {
  animation: sc-performance-enter-slam calc(180ms + (10 - var(--performance-enter-speed, 5)) * 22ms) both !important;
}

:root[data-sc-surface] .twin-layer-message__base .tiptap-performance {
  display: inline !important;
  animation: none !important;
  transform: none !important;
}
</style>
