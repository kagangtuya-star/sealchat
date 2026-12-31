<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, useTemplateRef, watch } from 'vue'
import { useDebounceFn } from '@vueuse/core'
import { NButton, NInput, NModal, NTab, NTabs, NTag, useDialog, useMessage } from 'naive-ui'
import { requestUICustomizationRefresh } from '@/services/ui-customization/runtime'
import type { UICustomizationManageScope } from '@/services/ui-customization/api'
import type { UICustomizationPolicy } from '@/services/ui-customization/types'
import { createTextEffectTemplate, updateTextEffectTemplate } from './api'
import { scopeTextEffectCss } from './css-scope'
import { mayRunTextEffectScript, textEffectErrorText } from './manage'
import TextEffectTemplatePrompt from './TextEffectTemplatePrompt.vue'
import TextEffectTemplatePreview, { type TextEffectStageContext } from './TextEffectTemplatePreview.vue'
import type { TextEffectTemplate, TextEffectTemplateKind } from './types'

const props = defineProps<{
  show: boolean
  scope: UICustomizationManageScope
  policy: UICustomizationPolicy
  /** Used for a new template; an existing one keeps its kind. */
  kind: TextEffectTemplateKind
  template: TextEffectTemplate | null
  stage?: TextEffectStageContext
}>()
const emit = defineEmits<{ 'update:show': [show: boolean], saved: [template: TextEffectTemplate] }>()
const dialog = useDialog()
const message = useMessage()

const starter = `.char {
  animation: rise 1.8s ease-in-out infinite;
  animation-delay: calc(var(--i) * 80ms);
}
@keyframes rise {
  50% { transform: translateY(-0.18em); }
}
`
const name = ref('')
const css = ref('')
const js = ref('')
const sampleText = ref('')
const tab = ref<'css' | 'js'>('css')
const baseline = ref('')
const saving = ref(false)
const preview = useTemplateRef<InstanceType<typeof TextEffectTemplatePreview>>('preview')

const kind = computed(() => props.template?.kind ?? props.kind)
const isWorld = computed(() => props.scope.type === 'world')
const scriptLocked = computed(() => isWorld.value && !props.policy.allowWorldJs)
const savedJs = computed(() => props.template?.js ?? '')
const snapshot = computed(() => JSON.stringify([name.value, css.value, js.value]))
const dirty = computed(() => snapshot.value !== baseline.value)

const promptShow = ref(false)

// What the preview runs. Styles follow the input; a script only changes on request.
const applied = shallowRef({ css: '', js: '', jsHash: '' })
let runs = 0
const draft = computed(() => ({ kind: kind.value, name: name.value || '预览', ...applied.value }))
const scriptPending = computed(() => js.value !== applied.value.js)
const apply = () => {
  applied.value = { css: css.value, js: scriptLocked.value ? '' : js.value, jsHash: js.value.trim() && !scriptLocked.value ? `run-${++runs}` : '' }
  preview.value?.replay()
}
const followCss = useDebounceFn(() => { applied.value = { ...applied.value, css: css.value } }, 350)
watch(css, followCss)

watch(() => props.show, (show) => {
  promptShow.value = false
  if (!show) return
  const { template } = props
  name.value = template?.name ?? ''
  css.value = template ? template.css : starter
  js.value = template?.js ?? ''
  tab.value = template && !template.css && template.js ? 'js' : 'css'
  sampleText.value = ''
  baseline.value = snapshot.value
  const runnable = template && mayRunTextEffectScript(template, props.scope, props.policy)
  applied.value = { css: css.value, js: runnable ? js.value : '', jsHash: runnable ? template.jsHash : '' }
}, { immediate: true })

const compiled = computed(() => {
  try {
    return { ignored: scopeTextEffectCss(css.value, 'preview').ignored, error: '' }
  } catch (cause) {
    return { ignored: [], error: textEffectErrorText(cause, 'CSS 无法解析') }
  }
})
const size = computed(() => new TextEncoder().encode(css.value + js.value).length)
const problem = computed(() => {
  if (!name.value.trim()) return '请填写模板名称'
  if (!css.value.trim() && !js.value.trim()) return 'CSS 与 JavaScript 至少填写一项'
  if (size.value > props.policy.maxCodeSizeKB * 1024) return `代码超过 ${props.policy.maxCodeSizeKB} KiB`
  if (scriptLocked.value && js.value && js.value !== savedJs.value) return '平台未开放世界脚本'
  return compiled.value.error
})
const note = computed(() => {
  if (compiled.value.error) return { error: true, text: compiled.value.error }
  if (preview.value?.error) return { error: true, text: `运行失败：${preview.value.error}` }
  if (compiled.value.ignored.length) return { error: true, text: `以下 CSS 不受支持，已忽略：${[...new Set(compiled.value.ignored)].join('、')}` }
  if (scriptLocked.value && js.value) return { error: false, text: '平台未开放世界脚本，脚本会保留但不会运行' }
  if (scriptPending.value) return { error: false, text: '脚本尚未在预览中运行，点击「应用预览」查看' }
  return null
})

const close = () => emit('update:show', false)
const requestClose = () => {
  if (saving.value) return
  if (!dirty.value) { close(); return }
  dialog.warning({
    title: '放弃未保存的修改？', content: '已保存的模板不会受到影响。', positiveText: '放弃修改', negativeText: '继续编辑', onPositiveClick: close,
  })
}
const save = async () => {
  if (problem.value || saving.value) return
  saving.value = true
  try {
    const input = { name: name.value.trim(), css: css.value }
    // A closed world policy must never see a script write that nobody made.
    const script = !props.template || js.value !== savedJs.value ? { js: js.value } : {}
    const saved = props.template
      ? await updateTextEffectTemplate(props.scope, props.template.id, { ...input, ...script })
      : await createTextEffectTemplate(props.scope, { kind: kind.value, ...input, ...script })
    if (disposed) return
    requestUICustomizationRefresh()
    message.success('已保存')
    emit('saved', saved)
    close()
  } catch (cause) {
    message.error(textEffectErrorText(cause, '保存失败'))
  } finally {
    saving.value = false
  }
}
let disposed = false
onBeforeUnmount(() => { disposed = true })

const codeProps = { spellcheck: false, autocapitalize: 'off', autocomplete: 'off' }
const jsPlaceholder = `function mount({ root, chars, duration, signal }) {
  const animations = chars.map((char, i) => char.animate(
    [{ opacity: 1 }, { opacity: 0.4 }, { opacity: 1 }],
    { duration: 1600, delay: i * 80, iterations: Infinity },
  ));
  return () => animations.forEach((animation) => animation.cancel());
}`
</script>

<template>
  <NModal :show="show" preset="card" class="sc-fluid-modal sc-fluid-modal--wide" size="small" :mask-closable="false" :close-on-esc="!dirty && !promptShow" :trap-focus="!promptShow"
    :title="template ? '编辑文字特效' : '新建文字特效'" @update:show="(value: boolean) => { if (!value) requestClose() }">
    <template #header-extra>
      <TextEffectTemplatePrompt v-model:show="promptShow" :kind="kind" :script-locked="scriptLocked" />
      <NTag size="small" :bordered="false">{{ kind === 'inline' ? '富文本文字' : '演出特效文字' }}</NTag>
    </template>
    <div class="fxt-editor">
      <NInput v-model:value="name" class="fxt-editor__name" :maxlength="100" placeholder="模板名称" aria-label="模板名称" />
      <section class="fxt-editor__preview" aria-label="效果预览">
        <TextEffectTemplatePreview v-if="show" ref="preview" class="fxt-editor__canvas" :class="`is-${kind}`" :template="draft" :text="sampleText.trim()" :stage="kind === 'stage' ? stage : undefined" />
        <NInput v-if="kind === 'inline' || !stage" v-model:value="sampleText" size="small" :maxlength="60" placeholder="预览文字：文字演出" aria-label="预览文字" />
        <div class="fxt-editor__actions">
          <NButton size="small" secondary type="primary" @click="apply">应用预览</NButton>
          <NButton size="small" quaternary @click="preview?.replay()">重新播放</NButton>
        </div>
        <p v-if="note" class="fxt-editor__note" :class="{ 'is-error': note.error }" role="status">{{ note.text }}</p>
      </section>
      <section class="fxt-editor__code" aria-label="模板代码">
        <NTabs v-model:value="tab" type="segment" size="small"><NTab name="css">CSS</NTab><NTab name="js">JavaScript</NTab></NTabs>
        <NInput v-if="tab === 'css'" v-model:value="css" type="textarea" class="fxt-editor__input" :resizable="false" :input-props="codeProps" :placeholder="starter" aria-label="CSS 代码" />
        <NInput v-else v-model:value="js" type="textarea" class="fxt-editor__input" :resizable="false" :input-props="codeProps" :readonly="scriptLocked" :placeholder="scriptLocked ? '平台未开放世界脚本' : jsPlaceholder" aria-label="JavaScript 代码" />
        <p v-if="tab === 'js'" class="fxt-editor__note">
          脚本会以观看者的登录身份在页面中运行，并非安全沙箱，只保存你信任的代码。{{ isWorld ? '世界成员需要各自确认信任后才会运行。' : '' }}
          <NButton v-if="scriptLocked && js" text size="tiny" type="error" @click="js = ''">清空脚本</NButton>
        </p>
      </section>
    </div>
    <template #footer>
      <div class="fxt-editor__footer">
        <span v-if="dirty && problem && problem !== compiled.error">{{ problem }}</span>
        <NButton size="small" :disabled="saving" @click="requestClose">取消</NButton>
        <NButton size="small" type="primary" :loading="saving" :disabled="Boolean(problem) || (Boolean(template) && !dirty)" @click="save">保存</NButton>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.fxt-editor { display: grid; grid-template-columns: minmax(0, 5fr) minmax(0, 7fr); grid-template-rows: auto minmax(0, 1fr); gap: 12px 16px; }
.fxt-editor__name { grid-column: 1 / -1; }
.fxt-editor__preview, .fxt-editor__code { display: flex; flex-direction: column; gap: 8px; min-width: 0; }
.fxt-editor__canvas { flex: none; box-sizing: border-box; width: 100%; border: 1px solid var(--sc-border-mute, #8883); border-radius: 8px; }
.fxt-editor__canvas.is-stage { aspect-ratio: 16 / 9; }
.fxt-editor__canvas.is-inline { height: 132px; padding: 0 16px; background: var(--sc-bg-elevated, transparent); font-size: 26px; }
.fxt-editor__canvas.is-inline :deep(.performance-effect-preview__message) { font-size: inherit; line-height: 1.6; }
.fxt-editor__actions { display: flex; gap: 8px; }
.fxt-editor__note { margin: 0; color: var(--sc-text-secondary, #64748b); font-size: 12px; line-height: 1.6; overflow-wrap: anywhere; }
.fxt-editor__note.is-error { color: #dc2626; }
.fxt-editor__input { height: min(46vh, 420px); }
.fxt-editor__input :deep(textarea) { font-family: var(--sc-font-mono, ui-monospace, SFMono-Regular, Menlo, Consolas, monospace); font-size: 12.5px; line-height: 1.55; tab-size: 2; }
.fxt-editor__footer { display: flex; align-items: center; justify-content: flex-end; gap: 8px; }
.fxt-editor__footer > span { margin-right: auto; color: #dc2626; font-size: 12px; }
@media (max-width: 720px) {
  .fxt-editor { grid-template-columns: minmax(0, 1fr); grid-template-rows: none; }
  .fxt-editor__canvas.is-inline { height: 88px; }
  .fxt-editor__input { height: 38vh; }
}
</style>
