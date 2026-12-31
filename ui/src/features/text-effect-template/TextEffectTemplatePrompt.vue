<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NIcon, NInput, NModal, useMessage } from 'naive-ui'
import { Copy, Stars } from '@vicons/tabler'
import guide from '../../../../doc/text-effect-guide.md?raw'
import { copyTextWithFallback } from '@/utils/clipboard'
import type { TextEffectTemplateKind } from './types'

const props = defineProps<{ kind?: TextEffectTemplateKind, scriptLocked: boolean }>()
const show = defineModel<boolean>('show', { default: false })
const message = useMessage()
const effectRequest = ref('')
const prompt = computed(() => [
  guide.trim(),
  '## 本次需求',
  '请按上述《SealChat 文字特效模板 AI 开发指南》制作一个模板。只输出可直接导入的严格 JSON，不要代码围栏或解释。',
  props.kind === 'inline' ? '类型：富文本文字（inline）。'
    : props.kind === 'stage' ? '类型：演出特效文字（stage）。'
      : '请根据效果描述选择富文本文字（inline）或演出特效文字（stage）。',
  props.scriptLocked ? '当前世界不允许脚本，仅使用 CSS，js 必须为空字符串。' : '优先使用 CSS，必要时再使用 JavaScript。',
  `我想要的效果：${effectRequest.value.trim()}`,
].join('\n\n'))

const copyPrompt = async () => {
  if (!await copyTextWithFallback(prompt.value)) {
    message.warning('复制失败，请手动选中提示词复制')
    return
  }
  message.success('已复制 AI 提示词和完整开发指南')
  show.value = false
}
</script>

<template>
  <NButton size="small" quaternary aria-label="AI 提示词" title="AI 提示词" @click="show = true">
    <template #icon><NIcon :component="Stars" /></template>AI<span class="fxt-prompt__label"> 提示词</span>
  </NButton>
  <NModal v-model:show="show" preset="card" class="sc-fluid-modal" style="--sc-modal-width: 520px" size="small" title="AI 提示词">
    <NInput v-model:value="effectRequest" aria-label="期望效果" placeholder="描述想要的效果（可选）" />
    <NInput :value="prompt" type="textarea" readonly :resizable="false" aria-label="完整提示词和开发指南" class="fxt-prompt__text" />
    <template #footer>
      <div class="fxt-prompt__footer">
        <NButton size="small" type="primary" @click="copyPrompt">
          <template #icon><NIcon :component="Copy" /></template>复制提示词与指南
        </NButton>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.fxt-prompt__text { margin-top: 10px; height: min(36vh, 260px); }
.fxt-prompt__footer { display: flex; justify-content: flex-end; }
@media (max-width: 420px) {
  .fxt-prompt__label { display: none; }
}
</style>
