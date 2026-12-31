<script setup lang="ts">
import { ref } from 'vue'
import { NSwitch, NTabPane, NTabs } from 'naive-ui'
import { textEffectControl } from './text-effect-control'
import { hiddenTextEffects } from './text-effect-layer'
import TextEffectPersonal from './TextEffectPersonal.vue'
import TextEffectWorld from './TextEffectWorld.vue'

const tab = ref(textEffectControl.value ? 'world' : 'personal')
</script>

<template>
  <div class="tfx-panel">
    <label>本机暂时隐藏特效文字<NSwitch v-model:value="hiddenTextEffects" /></label>
    <NTabs v-model:value="tab" type="segment">
      <NTabPane name="world" tab="世界特效">
        <TextEffectWorld v-if="textEffectControl" :key="textEffectControl.worldId" :control="textEffectControl" />
        <p v-else>进入世界频道后，世界管理员可以在这里管理和播放。</p>
      </NTabPane>
      <NTabPane name="personal" tab="个人特效"><TextEffectPersonal :control="textEffectControl" /></NTabPane>
    </NTabs>
  </div>
</template>

<style scoped>
.tfx-panel { display: flex; flex-direction: column; gap: 10px; min-width: 0; }
.tfx-panel > label { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.tfx-panel p { margin: 0; color: var(--sc-text-secondary); }
</style>
