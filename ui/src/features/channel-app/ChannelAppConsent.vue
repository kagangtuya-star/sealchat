<template>
  <div class="channel-app-consent" data-sc-ui="app-consent">
    <div class="channel-app-consent__app">
      <strong>{{ app.name || app.appId }}</strong>
      <span class="channel-app-consent__muted">{{ app.appId }}<template v-if="app.version"> · v{{ app.version }}</template></span>
    </div>

    <section v-if="requested.length" class="channel-app-consent__section">
      <div class="channel-app-consent__label">此应用请求以下权限</div>
      <n-checkbox-group v-model:value="selected">
        <div class="channel-app-consent__caps">
          <n-checkbox v-for="cap in ownRequested" :key="cap" :value="cap">
            {{ channelAppCapabilityLabel(cap) }}
            <code class="channel-app-consent__code">{{ cap }}</code>
            <n-tag v-if="isNewCapability(cap)" size="tiny" type="warning" :bordered="false">新请求</n-tag>
          </n-checkbox>
        </div>
        <template v-if="interopRequested.length">
          <div class="channel-app-consent__label">跨应用互操作</div>
          <p class="channel-app-consent__muted">
            互操作只在本世界内生效，始终以当前操作用户的身份执行，并同时受双方应用的批准和该用户自身权限限制。
          </p>
          <div class="channel-app-consent__caps">
            <n-checkbox v-for="cap in interopRequested" :key="cap" :value="cap">
              {{ channelAppCapabilityLabel(cap) }}
              <code class="channel-app-consent__code">{{ cap }}</code>
              <n-tag v-if="isNewCapability(cap)" size="tiny" type="warning" :bordered="false">新请求</n-tag>
            </n-checkbox>
          </div>
        </template>
      </n-checkbox-group>
      <p v-if="removed.length" class="channel-app-consent__muted">
        新版本不再请求以下已批准的权限，保存后将移除：{{ removed.map(channelAppCapabilityLabel).join('、') }}
      </p>
      <p class="channel-app-consent__muted">未勾选的权限不会授予，相关功能不可用；之后可在世界应用库中修改。</p>
      <p v-if="app.networkOrigins?.length" class="channel-app-consent__muted">
        后台可访问的外部来源：{{ app.networkOrigins.join('、') }}
      </p>
    </section>
    <p v-else class="channel-app-consent__muted">此应用不请求任何额外权限。</p>

    <section v-if="schemaKeys.length" class="channel-app-consent__section">
      <div class="channel-app-consent__label">世界配置</div>
      <div v-for="key in schemaKeys" :key="key" class="channel-app-consent__field">
        <span class="channel-app-consent__key">{{ key }}<template v-if="schema[key].required"> *</template></span>
        <n-input
          v-if="schema[key].secret"
          v-model:value="secretDraft[key]"
          type="password"
          size="small"
          show-password-on="click"
          :placeholder="app.secretsConfigured?.[key] ? '已设置（留空不修改）' : '机密，保存后不可查看'"
        />
        <n-switch v-else-if="schema[key].type === 'boolean'" :value="!!configDraft[key]" @update:value="(value: boolean) => setConfig(key, value)" />
        <n-input-number
          v-else-if="schema[key].type === 'number'"
          :value="typeof configDraft[key] === 'number' ? (configDraft[key] as number) : null"
          size="small"
          @update:value="(value: number | null) => setConfig(key, value)"
        />
        <n-input v-else :value="configDraft[key] == null ? '' : String(configDraft[key])" size="small" @update:value="(value: string) => setConfig(key, value)" />
      </div>
    </section>

    <p v-if="missingRequired.length" class="channel-app-consent__warn">请填写必填配置：{{ missingRequired.join('、') }}</p>

    <div class="channel-app-consent__footer">
      <slot name="secondary" />
      <n-button size="small" :disabled="busy" @click="emit('cancel')">{{ cancelText }}</n-button>
      <n-button size="small" type="primary" :loading="busy" :disabled="missingRequired.length > 0" @click="submit">{{ submitText }}</n-button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue';
import {
  channelAppCapabilityLabel,
  channelAppRemovedCapabilities,
  channelAppRequestedCapabilities,
  isChannelAppInteropCapability,
  type WorldChannelApp,
  type WorldChannelAppPatch,
} from './channelAppApi';

// Reviewing permissions, filling required config and enabling are one
// decision; the result is a single world app PATCH. Needs the manager view.
const props = withDefaults(defineProps<{
  app: WorldChannelApp;
  busy?: boolean;
  submitText?: string;
  cancelText?: string;
}>(), { busy: false, submitText: '启用', cancelText: '取消' });

const emit = defineEmits<{
  (event: 'submit', patch: WorldChannelAppPatch): void;
  (event: 'cancel'): void;
}>();

const requested = computed(() => channelAppRequestedCapabilities(props.app));
const ownRequested = computed(() => requested.value.filter((cap) => !isChannelAppInteropCapability(cap)));
const interopRequested = computed(() => requested.value.filter(isChannelAppInteropCapability));
const removed = computed(() => channelAppRemovedCapabilities(props.app));
// Every requested permission is shown pre-checked so the reviewer decides
// item by item; nothing is granted without this explicit submit.
const selected = ref<(string | number)[]>(channelAppRequestedCapabilities(props.app));
const isNewCapability = (cap: string) => props.app.policyRevision > 0 && !props.app.approvedCapabilities.includes(cap);

const schema = computed(() => props.app.configSchema || {});
const schemaKeys = computed(() => Object.keys(schema.value).sort());
const configDraft = reactive<Record<string, unknown>>({ ...(props.app.config || {}) });
const touched = new Set<string>();
const secretDraft = reactive<Record<string, string>>({});

const setConfig = (key: string, value: unknown) => {
  configDraft[key] = value === '' ? null : value;
  touched.add(key);
};

const missingRequired = computed(() => schemaKeys.value.filter((key) => {
  const field = schema.value[key];
  if (!field.required) return false;
  if (field.secret) return !props.app.secretsConfigured?.[key] && !secretDraft[key];
  const value = configDraft[key];
  return value === undefined || value === null || value === '';
}));

const submit = () => {
  if (missingRequired.value.length) return;
  const patch: WorldChannelAppPatch = { enabled: true, approvedCapabilities: selected.value.map(String) };
  const config: Record<string, unknown> = {};
  touched.forEach((key) => { config[key] = configDraft[key] ?? null; });
  if (Object.keys(config).length) patch.config = config;
  const secrets: Record<string, string> = {};
  Object.entries(secretDraft).forEach(([key, value]) => { if (value) secrets[key] = value; });
  if (Object.keys(secrets).length) patch.secrets = secrets;
  emit('submit', patch);
};
</script>

<style scoped>
.channel-app-consent {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.channel-app-consent__app {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 8px;
}
.channel-app-consent__section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.channel-app-consent__label {
  font-size: 13px;
  font-weight: 600;
  color: var(--sc-text-primary);
}
.channel-app-consent__caps {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.channel-app-consent__code {
  margin-left: 4px;
  font-family: var(--sc-code-font, monospace);
  font-size: 11px;
  color: var(--sc-text-secondary);
}
.channel-app-consent__muted {
  margin: 0;
  font-size: 12px;
  color: var(--sc-text-secondary);
}
.channel-app-consent__warn {
  margin: 0;
  font-size: 12px;
  color: var(--sc-color-warning, #d97706);
}
.channel-app-consent__field {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.channel-app-consent__field :deep(.n-input),
.channel-app-consent__field :deep(.n-input-number) {
  flex: 1 1 180px;
  max-width: 320px;
}
.channel-app-consent__key {
  min-width: 120px;
  font-family: var(--sc-code-font, monospace);
  font-size: 12px;
  color: var(--sc-text-secondary);
}
.channel-app-consent__footer {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
}
</style>
