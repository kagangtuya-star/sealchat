<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { useMessage } from 'naive-ui'
import { nanoid } from 'nanoid'
import { readWorldPresentation, saveWorldPresentation } from '@/features/presentation/world-presentation-api'
import { deleteWorldPresentationMedia } from '@/features/presentation/world-presentation-media'
import { createWorldEffect, WORLD_PRESENTATION_MAX_EFFECTS } from '@/features/presentation/world-presentation-config'
import { cloneStageData } from '@/views/theater/stage/stage-editing'
import type { StageObject } from '@/views/theater/shared/stage-types'
import { setTheaterEffectConfig, theaterEffectConfigFromObject } from '@/views/theater/effects/theater-effect-types'
import type { TextEffectControl } from './text-effect-control'
import { openTextEffectEditor } from './text-effect-editor'
import { moveTextEffectImagesToWorld } from './text-effect-media'
import {
  PERSONAL_TEXT_EFFECT_LIMIT, personalActiveIds, personalTextEffects, playPersonalTextEffect, previewPersonalTextEffect, savePersonalTextEffects, stopPersonalTextEffect,
} from './text-effect-personal'
import TextEffectList from './TextEffectList.vue'

const props = defineProps<{ control: TextEffectControl | null }>()
const message = useMessage()
const promoting = ref(false)
const lifetime = new AbortController()

const store = (effects: StageObject[]) => {
  if (savePersonalTextEffects(effects)) return true
  message.error('本机存储空间不足或不可用，没有保存')
  return false
}
let closeEditor: (() => void) | undefined
onBeforeUnmount(() => { closeEditor?.(); lifetime.abort() })
const edit = (original?: StageObject) => {
  closeEditor = openTextEffectEditor({
    object: original ?? createWorldEffect(nanoid(), 'text', personalTextEffects.value.length), isNew: !original, worldId: '', scopeLabel: '个人特效 · 仅保存在本机',
    save: async (object) => {
      const list = personalTextEffects.value
      return store(list.some((item) => item.id === object.id) ? list.map((item) => item.id === object.id ? object : item) : [...list, object])
    },
  })
}
const copy = (object: StageObject) => store([...personalTextEffects.value, { ...cloneStageData(object), id: nanoid(), name: `${object.name} 副本`.slice(0, 80) }])
const remove = (object: StageObject) => {
  stopPersonalTextEffect(object.id)
  store(personalTextEffects.value.filter((item) => item.id !== object.id))
}

/** Adds one new world effect. The personal one stays, and its images are copied, not shared. */
const promote = async (object: StageObject) => {
  const worldId = props.control?.worldId
  if (!worldId || promoting.value) return
  promoting.value = true
  const uploaded = new Set<string>()
  try {
    const next = cloneStageData(object)
    const effect = theaterEffectConfigFromObject(next)
    if (!effect.text) return
    const text = await moveTextEffectImagesToWorld(worldId, effect.text, uploaded, lifetime.signal)
    next.id = nanoid()
    setTheaterEffectConfig(next, { ...effect, text })
    const { config, revision } = await readWorldPresentation(worldId, lifetime.signal)
    if (config.effects.length >= WORLD_PRESENTATION_MAX_EFFECTS) throw new Error(`世界最多保存 ${WORLD_PRESENTATION_MAX_EFFECTS} 个特效`)
    next.transform.order = config.effects.reduce((largest, item) => Math.max(largest, item.transform.order), 0) + 1
    await saveWorldPresentation(worldId, { ...config, effects: [...config.effects, next] }, revision, lifetime.signal)
    uploaded.clear()
    message.success(`「${object.name}」已另存为世界特效`)
  } catch (cause) {
    if (lifetime.signal.aborted) return
    const response = cause as { response?: { status?: number, data?: { message?: string } }, message?: string }
    message.error(response.response?.status === 409 ? '其他管理员刚更新了配置，请重试' : response.response?.data?.message || response.message || '另存失败')
  } finally {
    for (const id of uploaded) void deleteWorldPresentationMedia(worldId, id).catch(() => undefined)
    promoting.value = false
  }
}
</script>

<template>
  <div>
    <TextEffectList :items="personalTextEffects" :busy="promoting" :full="personalTextEffects.length >= PERSONAL_TEXT_EFFECT_LIMIT" can-play :active-ids="personalActiveIds"
      :promote="!!control" play-title="在本机播放，只有自己能看到" empty="还没有个人特效文字"
      @create="edit()" @edit="edit" @copy="copy" @remove="remove" @preview="previewPersonalTextEffect" @play="playPersonalTextEffect" @stop="stopPersonalTextEffect" @promote="promote" />
    <p class="tfx-personal__note">保存在本机，只在自己的屏幕上播放。{{ personalTextEffects.length }}/{{ PERSONAL_TEXT_EFFECT_LIMIT }}</p>
  </div>
</template>

<style scoped>
.tfx-personal__note { margin: 8px 0 0; color: var(--sc-text-secondary); font-size: 12px; }
</style>
