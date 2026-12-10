<template>
  <div class="world-channel-apps">
    <header class="world-channel-apps__head">
      <div>
        <h3 class="world-channel-apps__title">频道应用</h3>
        <p class="world-channel-apps__desc">
          导入多文件前端应用包（ZIP），批准能力并启用后安装为世界实例或由频道管理员安装到频道。应用运行在独立的不透明源 iframe 中；后台脚本在服务端运行，外部系统可凭世界应用 token 调用已注册的 REST/WebSocket 入口。
        </p>
      </div>
      <n-space size="small">
        <n-button size="small" :loading="busy" @click="pickZip()">导入应用包</n-button>
        <n-button size="small" secondary :disabled="!templates.length" @click="templateModal = true">从平台模板导入</n-button>
      </n-space>
    </header>
    <input ref="fileInput" type="file" accept=".zip,application/zip" class="world-channel-apps__file" @change="onFileChosen" />

    <n-spin :show="loading">
      <n-empty v-if="!apps.length" size="small" description="暂无频道应用" />
      <n-collapse v-else>
        <n-collapse-item v-for="app in apps" :key="app.id" :name="app.id">
          <template #header>
            <span class="world-channel-apps__name">{{ app.name || app.appId }}</span>
            <n-tag size="small" :bordered="false" class="world-channel-apps__tag">{{ app.version || '未标版本' }}</n-tag>
            <n-tag size="small" :type="app.enabled ? 'success' : 'default'" :bordered="false" class="world-channel-apps__tag">{{ app.enabled ? '已启用' : '未启用' }}</n-tag>
            <n-tag v-if="!app.available" size="small" type="error" :bordered="false" class="world-channel-apps__tag">来源不可用</n-tag>
          </template>
          <div class="world-channel-apps__body">
            <p class="world-channel-apps__meta">
              id：{{ app.appId }} · 来源：{{ app.source === 'template' ? `平台模板 ${app.templateRef}` : '上传包' }} · 实例：{{ app.instanceCount }} ·
              资源：{{ app.cdnReady ? 'CDN 直读' : 'SealChat 网关' }}<template v-if="!app.cdnReady && app.cdnReason">（{{ app.cdnReason }}）</template>
            </p>
            <p v-if="app.hasBackend" class="world-channel-apps__meta">
              后台：{{ app.backendStatus === 'config-required' ? '缺少必填配置，填写后才会运行' : '服务端运行（批准的能力生效；无用户的后台任务不能代发消息）' }}
            </p>

            <n-form-item label="启用" label-placement="left" :show-feedback="false">
              <n-switch :value="app.enabled" :disabled="!app.canManage || !app.available" @update:value="(value: boolean) => patchApp(app, { enabled: value })" />
            </n-form-item>

            <div class="world-channel-apps__section">
              <div class="world-channel-apps__label">能力批准（新增能力不会自动批准）</div>
              <n-checkbox-group :value="draftCaps[app.id] || app.approvedCapabilities" @update:value="(value: (string | number)[]) => (draftCaps[app.id] = value.map(String))">
                <n-space vertical size="small">
                  <n-checkbox v-for="cap in requestedCaps(app)" :key="cap" :value="cap" :disabled="!app.canManage">
                    {{ capabilityLabel(cap) }} <code>{{ cap }}</code>
                  </n-checkbox>
                </n-space>
              </n-checkbox-group>
              <n-button v-if="draftCaps[app.id]" size="tiny" type="primary" class="world-channel-apps__save" @click="saveCaps(app)">保存能力</n-button>
              <p v-if="app.missingCapabilities.length" class="world-channel-apps__warn">未批准：{{ app.missingCapabilities.join('、') }}</p>
            </div>

            <div v-if="app.configSchema && Object.keys(app.configSchema).length" class="world-channel-apps__section">
              <div class="world-channel-apps__label">世界配置</div>
              <div v-for="(field, key) in app.configSchema" :key="key" class="world-channel-apps__config">
                <span class="world-channel-apps__config-key">{{ key }}<template v-if="field.required"> *</template></span>
                <template v-if="field.secret">
                  <n-input v-model:value="secretDraft[`${app.id}:${key}`]" type="password" size="small" :placeholder="app.secretsConfigured?.[key] ? '已设置（留空不修改）' : '未设置'" />
                  <n-button size="tiny" @click="saveSecret(app, String(key))">保存</n-button>
                  <n-button v-if="app.secretsConfigured?.[key]" size="tiny" quaternary @click="clearSecret(app, String(key))">清除</n-button>
                </template>
                <template v-else-if="field.type === 'boolean'">
                  <n-switch :value="!!app.config?.[key]" @update:value="(value: boolean) => patchApp(app, { config: { [key]: value } })" />
                </template>
                <template v-else>
                  <n-input :value="configText(app, String(key))" size="small" @change="(value: string) => saveConfig(app, String(key), field.type, value)" />
                </template>
              </div>
              <p v-if="app.configMissing?.length" class="world-channel-apps__warn">缺少必填配置：{{ app.configMissing.join('、') }}</p>
            </div>

            <div v-if="usesExternal(app) && app.canManage" class="world-channel-apps__section">
              <div class="world-channel-apps__label">外部接入 token</div>
              <p class="world-channel-apps__meta">
                {{ app.externalTokenConfigured ? `已生成（第 ${app.tokenRevision} 版）` : '未生成，外部请求全部拒绝' }}。
                整个世界应用共用一个 token，只能调用本应用实例已注册的外部入口，不代表任何用户。服务端用 <code>Authorization: Bearer</code>，浏览器 WebSocket 在连接后首帧发送 <code>{"type":"auth","token":"…"}</code>；不要放进 URL。
              </p>
              <div v-if="issuedToken[app.id]" class="world-channel-apps__token">
                <n-input :value="issuedToken[app.id]" readonly size="small" type="password" show-password-on="click" />
                <n-button size="tiny" type="primary" @click="copyToken(app)">复制</n-button>
                <span class="world-channel-apps__warn">只显示这一次，离开页面后无法再查看。</span>
              </div>
              <n-popconfirm @positive-click="resetToken(app)">
                <template #trigger>
                  <n-button size="tiny" class="world-channel-apps__save">
                    {{ app.externalTokenConfigured ? '重置 token' : '生成 token' }}
                  </n-button>
                </template>
                {{ app.externalTokenConfigured ? '旧 token 立即失效，已连接的外部 WebSocket 会被断开。' : '生成后只显示一次，请立即保存。' }}
              </n-popconfirm>
            </div>

            <div class="world-channel-apps__section">
              <div class="world-channel-apps__label">实例</div>
              <n-space vertical size="small">
                <div v-for="instance in instances[app.id] || []" :key="instance.id" class="world-channel-apps__instance">
                  <span>{{ instance.name }}</span>
                  <n-tag size="small" :bordered="false">{{ instance.scope === 'world' ? '世界实例（所有频道可见，共享存储）' : `频道实例 ${instance.ownerChannelId}` }}</n-tag>
                  <n-button size="tiny" quaternary type="error" @click="deleteInstance(app, instance)">删除</n-button>
                  <code v-if="usesExternal(app) && app.canManage" class="world-channel-apps__url" :title="externalURL(app, instance)">{{ externalURL(app, instance) }}/…</code>
                </div>
              </n-space>
              <n-space size="small" class="world-channel-apps__save">
                <n-button size="tiny" :disabled="!app.enabled" @click="createWorldInstance(app)">安装为世界实例</n-button>
                <n-button size="tiny" quaternary @click="loadInstances(app)">刷新实例</n-button>
              </n-space>
            </div>

            <n-space size="small">
              <n-button size="small" secondary @click="pickZip(app)">更新应用包</n-button>
              <n-button size="small" secondary @click="exportApp(app)">导出</n-button>
              <n-popconfirm @positive-click="removeApp(app)">
                <template #trigger><n-button size="small" type="error" secondary>卸载</n-button></template>
                卸载会删除全部实例及其应用存储，无法恢复。
              </n-popconfirm>
            </n-space>
          </div>
        </n-collapse-item>
      </n-collapse>
    </n-spin>

    <n-modal v-model:show="templateModal" preset="card" title="从平台模板导入" style="max-width: 480px">
      <n-space vertical>
        <div v-for="item in templates" :key="item.ref" class="world-channel-apps__instance">
          <span>{{ item.name }} <code>{{ item.appId }}</code></span>
          <n-button size="tiny" type="primary" @click="importTemplate(item.ref)">导入</n-button>
        </div>
      </n-space>
    </n-modal>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref, watch } from 'vue';
import { useMessage } from 'naive-ui';
import { api } from '@/stores/_config';
import type { ChannelIFormTemplateCatalogItem } from '@/types/iform';
import { copyTextWithFallback } from '@/utils/clipboard';
import {
  CHANNEL_APP_CAPABILITY_LABELS,
  channelAppApi,
  channelAppErrorMessage,
  channelAppExternalBaseURL,
  type ChannelAppInstance,
  type WorldChannelApp,
  type WorldChannelAppPatch,
} from './channelAppApi';

const props = defineProps<{ worldId: string }>();
const message = useMessage();
const apps = ref<WorldChannelApp[]>([]);
const instances = reactive<Record<string, ChannelAppInstance[]>>({});
const draftCaps = reactive<Record<string, string[] | undefined>>({});
const secretDraft = reactive<Record<string, string>>({});
// Plaintext tokens live only in this component until the page is left.
const issuedToken = reactive<Record<string, string>>({});
const templates = ref<ChannelIFormTemplateCatalogItem[]>([]);
const templateModal = ref(false);
const loading = ref(false);
const busy = ref(false);
const fileInput = ref<HTMLInputElement | null>(null);
let updateTarget: WorldChannelApp | null = null;
let loadGeneration = 0;

const capabilityLabel = (cap: string) => CHANNEL_APP_CAPABILITY_LABELS[cap] || cap;
const requestedCaps = (app: WorldChannelApp) => [...new Set([...app.requestedFrontendCapabilities, ...app.requestedBackendCapabilities])];
const usesExternal = (app: WorldChannelApp) => app.requestedBackendCapabilities.some((cap) => cap === 'external.rest' || cap === 'external.ws');
const externalURL = (app: WorldChannelApp, instance: ChannelAppInstance) => channelAppExternalBaseURL(app.id, instance.id);
const configText = (app: WorldChannelApp, key: string) => {
  const value = app.config?.[key];
  return value === undefined || value === null ? '' : String(value);
};

const replaceApp = (item: WorldChannelApp) => {
  const index = apps.value.findIndex((app) => app.id === item.id);
  if (index >= 0) apps.value.splice(index, 1, item);
  else apps.value.unshift(item);
};

const load = async () => {
  const generation = ++loadGeneration;
  const worldId = props.worldId;
  Object.keys(issuedToken).forEach((key) => delete issuedToken[key]);
  apps.value = [];
  if (!worldId) return;
  loading.value = true;
  try {
    const items = await channelAppApi.list(worldId);
    if (generation !== loadGeneration) return;
    apps.value = items;
    await Promise.all(apps.value.map((app) => loadInstances(app)));
  } catch (error) {
    message.error(channelAppErrorMessage(error, '加载频道应用失败'));
  } finally {
    if (generation === loadGeneration) loading.value = false;
  }
  try {
    const resp = await api.get<{ items: ChannelIFormTemplateCatalogItem[] }>('api/v1/channel-embed-tools/catalog', { params: { origin: 'platform', pageSize: 100 } });
    templates.value = (resp.data.items || []).filter((item) => item.appPackage && item.enabled && !item.archived);
  } catch {
    templates.value = [];
  }
};

const loadInstances = async (app: WorldChannelApp) => {
  try {
    instances[app.id] = await channelAppApi.listInstances(props.worldId, app.id);
  } catch {
    instances[app.id] = [];
  }
};

const run = async (action: () => Promise<void>, fallback: string) => {
  busy.value = true;
  try {
    await action();
  } catch (error) {
    message.error(channelAppErrorMessage(error, fallback));
  } finally {
    busy.value = false;
  }
};

const pickZip = (app?: WorldChannelApp) => {
  updateTarget = app || null;
  if (fileInput.value) {
    fileInput.value.value = '';
    fileInput.value.click();
  }
};

const onFileChosen = (event: Event) => {
  const file = (event.target as HTMLInputElement).files?.[0];
  if (!file) return;
  const target = updateTarget;
  void run(async () => {
    const item = target ? await channelAppApi.updateSource(props.worldId, target.id, file) : await channelAppApi.importZip(props.worldId, file);
    replaceApp(item);
    message.success(target ? '应用包已更新；新增能力需要重新批准' : '已导入，批准能力并启用后即可安装');
  }, '导入应用包失败');
};

const importTemplate = (templateRef: string) => run(async () => {
  replaceApp(await channelAppApi.importTemplate(props.worldId, templateRef));
  templateModal.value = false;
  message.success('已从平台模板导入');
}, '导入模板失败');

const patchApp = (app: WorldChannelApp, patch: WorldChannelAppPatch) => run(async () => {
  replaceApp(await channelAppApi.patch(props.worldId, app.id, patch));
}, '保存失败');

const saveCaps = async (app: WorldChannelApp) => {
  await patchApp(app, { approvedCapabilities: draftCaps[app.id] || [] });
  draftCaps[app.id] = undefined;
};

const saveConfig = (app: WorldChannelApp, key: string, type: string, raw: string) => {
  const value: unknown = raw === '' ? null : type === 'number' ? Number(raw) : raw;
  if (type === 'number' && value !== null && !Number.isFinite(value as number)) {
    message.error('请输入数字');
    return;
  }
  void patchApp(app, { config: { [key]: value } });
};

const saveSecret = async (app: WorldChannelApp, key: string) => {
  const value = secretDraft[`${app.id}:${key}`];
  if (!value) return;
  await patchApp(app, { secrets: { [key]: value } });
  secretDraft[`${app.id}:${key}`] = '';
};

const clearSecret = (app: WorldChannelApp, key: string) => patchApp(app, { secrets: { [key]: null } });

const resetToken = (app: WorldChannelApp) => run(async () => {
  const generation = loadGeneration;
  const result = await channelAppApi.resetToken(props.worldId, app.id);
  if (generation !== loadGeneration || (apps.value.find(item => item.id === app.id)?.tokenRevision ?? 0) > result.tokenRevision) return;
  issuedToken[app.id] = result.token;
  replaceApp(result.item);
  message.success('token 已生成，只显示这一次');
}, '生成 token 失败');

const copyToken = async (app: WorldChannelApp) => {
  if (await copyTextWithFallback(issuedToken[app.id] || '')) message.success('已复制');
  else message.error('复制失败，请手动选择');
};

const createWorldInstance = (app: WorldChannelApp) => run(async () => {
  await channelAppApi.createInstance(props.worldId, app.id, { scope: 'world' });
  await loadInstances(app);
  replaceApp({ ...app, instanceCount: (instances[app.id] || []).length });
  message.success('已安装为世界实例');
}, '安装失败');

const deleteInstance = (app: WorldChannelApp, instance: ChannelAppInstance) => run(async () => {
  await channelAppApi.deleteInstance(props.worldId, app.id, instance.id);
  await loadInstances(app);
  replaceApp({ ...app, instanceCount: (instances[app.id] || []).length });
}, '删除实例失败');

const exportApp = (app: WorldChannelApp) => run(async () => {
  const blob = await channelAppApi.exportZip(props.worldId, app.id);
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = `${app.appId}${app.version ? `-${app.version}` : ''}.zip`;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}, '导出失败');

const removeApp = (app: WorldChannelApp) => run(async () => {
  await channelAppApi.remove(props.worldId, app.id);
  apps.value = apps.value.filter((item) => item.id !== app.id);
  delete issuedToken[app.id];
  message.success('已卸载');
}, '卸载失败');

onMounted(load);
watch(() => props.worldId, load);
</script>

<style scoped>
.world-channel-apps {
  display: flex;
  flex-direction: column;
  gap: 12px;
  margin-top: 16px;
}
.world-channel-apps__head {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 12px;
}
.world-channel-apps__title {
  margin: 0;
  font-size: 15px;
}
.world-channel-apps__desc,
.world-channel-apps__meta {
  margin: 4px 0 0;
  font-size: 12px;
  opacity: 0.75;
}
.world-channel-apps__file {
  display: none;
}
.world-channel-apps__name {
  font-weight: 600;
}
.world-channel-apps__tag {
  margin-left: 6px;
}
.world-channel-apps__body {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.world-channel-apps__section {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.world-channel-apps__label {
  font-size: 13px;
  font-weight: 600;
}
.world-channel-apps__save {
  align-self: flex-start;
  margin-top: 4px;
}
.world-channel-apps__warn {
  margin: 0;
  font-size: 12px;
  color: var(--sc-text-warning, #d97706);
}
.world-channel-apps__config,
.world-channel-apps__instance {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.world-channel-apps__config-key {
  min-width: 120px;
  font-family: monospace;
  font-size: 12px;
}
.world-channel-apps__token {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.world-channel-apps__token :deep(.n-input) {
  flex: 1 1 220px;
  max-width: 420px;
}
.world-channel-apps__url {
  flex-basis: 100%;
  overflow-wrap: anywhere;
  font-size: 11px;
  opacity: 0.75;
}
.world-channel-apps__config :deep(.n-input) {
  flex: 1 1 180px;
  max-width: 320px;
}
</style>
