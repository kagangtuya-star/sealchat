<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useMessage } from 'naive-ui'
import { useChatStore } from '@/stores/chat'
import type { DiscussionConfigPatch, DiscussionView } from './api'
import { DISCUSSION_AUTO_ARCHIVE_OPTIONS, formatRelativeTime } from './presentation'
import { useChannelDiscussionStore } from './store'

const props = defineProps<{
  item: DiscussionView
}>()

const chat = useChatStore()
const discussion = useChannelDiscussionStore()
const message = useMessage()

const saving = ref<'' | 'title' | 'autoArchive' | 'dice' | 'mode'>('')
const botNames = ref<Record<string, string>>({})

const titleDraft = ref('')
const diceDraft = reactive({ follow: true, value: '' })
const modeDraft = reactive({
  follow: true,
  builtInDiceEnabled: true,
  botFeatureEnabled: false,
  primaryBotId: '',
  eventBotsFollow: true,
  eventBotIds: [] as string[],
})

const canManage = computed(() => props.item.permissions?.canManage === true)
const canConfigure = computed(() => props.item.permissions?.canConfigure === true)
const config = computed(() => props.item.config)

const resetTitle = () => {
  titleDraft.value = props.item.titleCustom ? props.item.title : ''
}
const resetDice = () => {
  const cfg = config.value
  if (!cfg) return
  diceDraft.follow = cfg.sources.defaultDiceExpr !== 'override'
  diceDraft.value = cfg.effective.defaultDiceExpr
}
const resetMode = () => {
  const cfg = config.value
  if (!cfg) return
  modeDraft.follow = cfg.sources.diceMode !== 'override'
  modeDraft.builtInDiceEnabled = cfg.effective.builtInDiceEnabled
  modeDraft.botFeatureEnabled = cfg.effective.botFeatureEnabled
  modeDraft.primaryBotId = cfg.effective.primaryBotId
  modeDraft.eventBotsFollow = !(cfg.sources.diceMode === 'override' && cfg.eventBotIdsOverridden)
  modeDraft.eventBotIds = [...cfg.effective.eventBotIds]
}
// 摘要和关注状态也会替换 item；只在对应配置变化时更新该组草稿。
watch(() => props.item.titleCustom ? props.item.title : '', resetTitle, { immediate: true })
watch([() => config.value?.sources.defaultDiceExpr, () => config.value?.effective.defaultDiceExpr], resetDice, { immediate: true })
watch([
  () => config.value?.sources.diceMode,
  () => config.value?.effective.builtInDiceEnabled,
  () => config.value?.effective.botFeatureEnabled,
  () => config.value?.effective.primaryBotId,
  () => config.value?.eventBotIdsOverridden,
  () => JSON.stringify(config.value?.effective.eventBotIds),
], resetMode, { immediate: true })

const botOptions = computed(() => (config.value?.boundBotIds || []).map((id) => ({
  label: botNames.value[id] || id,
  value: id,
})))

onMounted(async () => {
  try {
    const resp = await chat.botList()
    const map: Record<string, string> = {}
    for (const bot of resp?.items || []) {
      map[bot.id] = bot.nick || bot.username || bot.id
    }
    botNames.value = map
  } catch {
    // 机器人名称只用于展示，失败时退回 ID。
  }
})

const run = async (kind: 'title' | 'autoArchive' | 'dice' | 'mode', task: () => Promise<unknown>, success: string) => {
  if (saving.value) return
  saving.value = kind
  try {
    await task()
    const reset = { title: resetTitle, autoArchive: () => {}, dice: resetDice, mode: resetMode }
    reset[kind]()
    message.success(success)
  } catch (error) {
    message.error((error as Error)?.message || '保存失败')
  } finally {
    saving.value = ''
  }
}

const saveTitle = () => run('title', () => discussion.patchState(props.item.id, { title: titleDraft.value.trim() }), titleDraft.value.trim() ? '标题已更新' : '已恢复默认标题')

// 选择后立即保存；控件显示服务端当前值，失败时自然回到原值。
const saveAutoArchive = (minutes: number) => run('autoArchive', () => discussion.patchState(props.item.id, { autoArchiveMinutes: minutes }), '自动归档时间已更新')
const autoArchiveLabel = computed(() => DISCUSSION_AUTO_ARCHIVE_OPTIONS.find((option) => option.value === props.item.autoArchiveMinutes)?.label || '永不')

const infoText = computed(() => [
  props.item.creatorName && `${props.item.creatorName} 创建于 ${formatRelativeTime(props.item.createdAt)}`,
  props.item.parentChannelName && `来自 # ${props.item.parentChannelName}`,
].filter(Boolean).join(' · '))

const saveDice = (follow: boolean) => {
  const patch: DiscussionConfigPatch = follow
    ? { defaultDiceExpr: { follow: true } }
    : { defaultDiceExpr: { follow: false, value: diceDraft.value.trim() } }
  return run('dice', () => discussion.patchConfig(props.item.id, patch), follow ? '已恢复跟随父频道默认骰' : '默认骰已自定义')
}

const saveMode = (follow: boolean) => {
  const patch: DiscussionConfigPatch = follow
    ? { diceMode: { follow: true } }
    : {
        diceMode: {
          follow: false,
          builtInDiceEnabled: modeDraft.builtInDiceEnabled,
          botFeatureEnabled: modeDraft.botFeatureEnabled,
          primaryBotId: modeDraft.botFeatureEnabled ? modeDraft.primaryBotId : '',
          // undefined：沿用父频道的事件机器人列表；数组（可为空）：显式设置。
          eventBotIds: modeDraft.eventBotsFollow ? undefined : [...modeDraft.eventBotIds],
        },
      }
  return run('mode', () => discussion.patchConfig(props.item.id, patch), follow ? '已恢复跟随父频道掷骰模式' : '掷骰模式已自定义')
}

const parentDiceLabel = computed(() => config.value?.parent.defaultDiceExpr || 'd20')
const parentModeLabel = computed(() => {
  const parent = config.value?.parent
  if (!parent) return ''
  if (parent.botFeatureEnabled) return '机器人掷骰'
  return parent.builtInDiceEnabled ? '内置掷骰' : '已关闭掷骰'
})
</script>

<template>
  <div class="discussion-settings">
    <section v-if="canManage" class="discussion-settings__section">
      <h4>讨论区名称</h4>
      <div class="discussion-settings__row">
        <n-input v-model:value="titleDraft" size="small" maxlength="80" placeholder="留空则使用来源消息摘要" clearable />
        <n-button size="small" type="primary" :loading="saving === 'title'" @click="saveTitle">保存</n-button>
      </div>
    </section>

    <section class="discussion-settings__section">
      <h4>自动归档</h4>
      <n-select
        v-if="canManage"
        :value="item.autoArchiveMinutes"
        size="small"
        :options="DISCUSSION_AUTO_ARCHIVE_OPTIONS"
        :loading="saving === 'autoArchive'"
        :disabled="saving === 'autoArchive'"
        aria-label="自动归档时间"
        @update:value="saveAutoArchive"
      />
      <p class="discussion-settings__hint">{{ canManage ? '最后一次发言后超过该时间将自动归档；锁定期间暂停计时。' : `无人发言超过该时间后自动归档：${autoArchiveLabel}` }}</p>
    </section>

    <p v-if="infoText" class="discussion-settings__hint">{{ infoText }}</p>

    <n-collapse v-if="config">
      <n-collapse-item title="掷骰与机器人" name="dice">
      <div class="discussion-settings__group">
      <section class="discussion-settings__section">
        <h4>
          默认骰
          <n-tag size="tiny" :type="config.sources.defaultDiceExpr === 'override' ? 'warning' : 'default'" :bordered="false">
            {{ config.sources.defaultDiceExpr === 'override' ? '自定义' : '跟随父频道' }}
          </n-tag>
        </h4>
        <p class="discussion-settings__hint">父频道：{{ parentDiceLabel }}；当前生效：{{ config.effective.defaultDiceExpr || 'd20' }}</p>
        <template v-if="canConfigure">
          <n-radio-group v-model:value="diceDraft.follow" size="small">
            <n-radio :value="true">跟随父频道</n-radio>
            <n-radio :value="false">自定义</n-radio>
          </n-radio-group>
          <div v-if="!diceDraft.follow" class="discussion-settings__row">
            <n-input v-model:value="diceDraft.value" size="small" placeholder="如 d100" />
          </div>
          <div class="discussion-settings__actions">
            <n-button size="small" type="primary" :loading="saving === 'dice'" @click="saveDice(diceDraft.follow)">保存</n-button>
          </div>
        </template>
      </section>

      <section class="discussion-settings__section">
        <h4>
          掷骰模式
          <n-tag size="tiny" :type="config.sources.diceMode === 'override' ? 'warning' : 'default'" :bordered="false">
            {{ config.sources.diceMode === 'override' ? '自定义' : '跟随父频道' }}
          </n-tag>
        </h4>
        <p class="discussion-settings__hint">父频道：{{ parentModeLabel }}。机器人从父频道绑定中选择，回复进入讨论区。</p>
        <template v-if="canConfigure">
          <n-radio-group v-model:value="modeDraft.follow" size="small">
            <n-radio :value="true">跟随父频道</n-radio>
            <n-radio :value="false">自定义</n-radio>
          </n-radio-group>
          <div v-if="!modeDraft.follow" class="discussion-settings__grid">
            <label>内置掷骰</label>
            <n-switch v-model:value="modeDraft.builtInDiceEnabled" size="small" :disabled="modeDraft.botFeatureEnabled" />
            <label>机器人掷骰</label>
            <n-switch
              v-model:value="modeDraft.botFeatureEnabled"
              size="small"
              :disabled="botOptions.length === 0"
              @update:value="(v: boolean) => { if (v) modeDraft.builtInDiceEnabled = false }"
            />
            <template v-if="modeDraft.botFeatureEnabled">
              <label>主控机器人</label>
              <n-select v-model:value="modeDraft.primaryBotId" size="small" :options="botOptions" clearable placeholder="默认" />
            </template>
            <label>事件机器人</label>
            <n-radio-group v-model:value="modeDraft.eventBotsFollow" size="small">
              <n-radio :value="true">沿用父频道</n-radio>
              <n-radio :value="false">指定</n-radio>
            </n-radio-group>
            <template v-if="!modeDraft.eventBotsFollow">
              <span />
              <n-select
                v-model:value="modeDraft.eventBotIds"
                size="small"
                multiple
                :options="botOptions"
                placeholder="不选表示显式清空（全部已绑定机器人接收事件）"
              />
            </template>
          </div>
          <p v-if="botOptions.length === 0 && !modeDraft.follow" class="discussion-settings__hint">父频道尚未绑定机器人，无法启用机器人掷骰。</p>
          <div class="discussion-settings__actions">
            <n-button size="small" type="primary" :loading="saving === 'mode'" @click="saveMode(modeDraft.follow)">保存</n-button>
          </div>
        </template>
        <p v-else class="discussion-settings__hint">需要父频道的频道设置权限才能修改。</p>
      </section>
      </div>
      </n-collapse-item>
    </n-collapse>
  </div>
</template>

<style scoped lang="scss">
.discussion-settings {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 10px 12px;
  font-size: 13px;
}

.discussion-settings__group {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.discussion-settings__section h4 {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 0 0 4px;
  font-size: 13px;
  font-weight: 600;
}

.discussion-settings__hint {
  margin: 0 0 6px;
  font-size: 12px;
  opacity: 0.7;
}

.discussion-settings__row {
  display: flex;
  gap: 6px;
  margin-top: 6px;
}

.discussion-settings__grid {
  display: grid;
  grid-template-columns: auto 1fr;
  align-items: center;
  gap: 8px 10px;
  margin-top: 8px;
}

.discussion-settings__actions {
  display: flex;
  justify-content: flex-end;
  margin-top: 8px;
}
</style>
