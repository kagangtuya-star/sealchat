<template>
  <div class="world-channel-apps">
    <header class="world-channel-apps__head">
      <div>
        <h3 class="world-channel-apps__title">世界应用库</h3>
        <p class="world-channel-apps__desc">
          集中管理本世界的应用：审核权限、填写配置、启用或停用。启用后，频道管理员可在频道的「添加应用」中直接添加。应用运行在独立的不透明源 iframe 中；后台脚本在服务端运行，外部系统可凭世界应用 token 调用已注册的 REST/WebSocket 入口。
        </p>
      </div>
      <n-space size="small">
        <n-button size="small" type="primary" secondary :disabled="busy" @click="remoteModal = true">从链接安装</n-button>
        <n-button size="small" :loading="busy" @click="pickZip()">导入应用包</n-button>
        <n-button size="small" secondary @click="openTemplates">从平台模板导入</n-button>
        <n-button size="small" secondary :loading="checkingUpdates" :disabled="busy || loading" @click="checkUpdates()">检查更新</n-button>
        <ChannelAppUpdates :world-id="worldId" :targets="managedRemoteApps(apps)" :source-hint="sourceHint" :disabled="busy || checkingUpdates || loading" @updated="replaceApp" />
      </n-space>
    </header>
    <input ref="fileInput" type="file" accept=".zip,application/zip" class="world-channel-apps__file" @change="onFileChosen" />

    <n-spin :show="loading">
      <n-empty v-if="!apps.length" size="small" description="暂无频道应用" />
      <n-collapse v-else>
        <n-collapse-item v-for="app in apps" :key="app.id" :name="app.id">
          <template #header>
            <div class="world-channel-apps__summary">
            <span class="world-channel-apps__name">{{ app.name || app.appId }}</span>
            <n-tag size="small" :bordered="false" class="world-channel-apps__tag">{{ app.version || '未标版本' }}</n-tag>
            <n-tag size="small" :bordered="false" class="world-channel-apps__tag">{{ appSourceLabel(app) }}</n-tag>
            <n-tag size="small" :type="readinessMeta(app).type" :bordered="false" class="world-channel-apps__tag">{{ readinessMeta(app).label }}</n-tag>
            <n-tag v-if="releaseLabel(app.update)" size="small" type="warning" :bordered="false" class="world-channel-apps__tag">
              {{ releaseLabel(app.update) }}
            </n-tag>
            </div>
          </template>
          <div class="world-channel-apps__body">
            <p v-if="readinessMeta(app).hint" class="world-channel-apps__warn">{{ readinessMeta(app).hint }}</p>
            <p class="world-channel-apps__meta">
              id：{{ app.appId }} · <template v-if="app.templateRef">由平台统一更新（{{ app.templateRef }}） · </template>实例：{{ app.instanceCount }} ·
              资源：{{ app.cdnReady ? 'CDN 直读' : 'SealChat 网关' }}<template v-if="!app.cdnReady && app.cdnReason">（{{ app.cdnReason }}）</template>
            </p>
            <p v-if="app.hasBackend" class="world-channel-apps__meta">
              后台：{{ app.backendStatus === 'config-required' ? '缺少必填配置，填写后才会运行' : '服务端运行（批准的能力生效；无用户的后台任务不能代发消息）' }}
            </p>

            <div v-if="app.source !== 'template' && app.update?.hasUpdate && !app.update.lastError" class="world-channel-apps__update-box">
              <div class="world-channel-apps__update-head">
                <div>
                  <strong>发现新版本 v{{ (app.update.latestVersion || '').replace(/^v/i, '') }}</strong>
                  <span v-if="app.update.prerelease" class="world-channel-apps__meta">（预发布）</span>
                  <a
                    v-if="app.update.latestReleaseUrl"
                    :href="app.update.latestReleaseUrl"
                    target="_blank"
                    rel="noopener noreferrer"
                    class="world-channel-apps__link"
                  >
                    查看 Release ↗
                  </a>
                </div>
                <n-button
                  v-if="app.canManage"
                  size="tiny"
                  type="primary"
                  :loading="busy"
                  :disabled="!app.update.compatible"
                  @click="applyRemoteUpdate(app)"
                >
                  一键更新到 v{{ (app.update.latestVersion || '').replace(/^v/i, '') }}
                </n-button>
              </div>
              <p v-if="!app.update.compatible" class="world-channel-apps__warn">
                暂不兼容当前 SealChat 版本：{{ app.update.compatibilityReason }}
              </p>
              <pre v-if="app.update.latestChangelog" class="world-channel-apps__changelog">{{ app.update.latestChangelog }}</pre>
            </div>

            <div v-if="app.source !== 'template' && app.canManage" class="world-channel-apps__section">
              <div class="world-channel-apps__label">远程更新来源</div>
              <div class="world-channel-apps__remote-row">
                <n-input
                  v-model:value="manifestDraft[app.id]"
                  size="small"
                  clearable
                  placeholder="绑定 sealchat-app.json 或 GitHub 仓库链接以支持一键更新"
                />
                <n-button size="tiny" :loading="busy" @click="saveManifestUrl(app)">保存链接</n-button>
                <n-button v-if="app.manifestUrl" size="tiny" secondary :loading="checkingUpdates" @click="checkUpdates(app)">检查更新</n-button>
              </div>
              <div v-if="app.manifestUrl" class="world-channel-apps__remote-meta">
                <n-switch size="small" :value="!!app.autoCheck" :disabled="busy" @update:value="(v: boolean) => patchApp(app, { autoCheck: v })" />
                <span class="world-channel-apps__meta">自动检查更新</span>
                <span v-if="app.update?.lastCheckedAt" class="world-channel-apps__meta">
                  · 上次检查：{{ formatTime(app.update.lastCheckedAt) }}
                </span>
                <span v-if="app.update?.lastError" class="world-channel-apps__warn">
                  · 上次检查失败：{{ app.update.lastError }}
                </span>
              </div>
            </div>

            <n-form-item label="启用" label-placement="left" :show-feedback="false">
              <n-switch :value="app.enabled" :disabled="!app.canManage || !app.available" @update:value="(value: boolean) => setEnabled(app, value)" />
              <span class="world-channel-apps__meta world-channel-apps__inline">停用可随时恢复，不会删除实例和数据。</span>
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

            <div v-if="app.interop" class="world-channel-apps__section" data-sc-ui="app-interop">
              <div class="world-channel-apps__label">跨应用互操作</div>
              <p v-if="app.interop.apiVersion" class="world-channel-apps__meta">导出接口版本：v{{ app.interop.apiVersion }}</p>
              <template v-if="app.interop.exports">
                <p v-if="interopRPC(app).length" class="world-channel-apps__meta">
                  导出方法：<template v-for="(item, index) in interopRPC(app)" :key="item.name"><template v-if="index">、</template><code>{{ item.name }}</code>（{{ item.access === 'write' ? '写' : '只读' }}）</template>
                </p>
                <p v-if="app.interop.exports.storage?.length" class="world-channel-apps__meta">
                  导出数据：<template v-for="(rule, index) in app.interop.exports.storage" :key="rule.prefix"><template v-if="index">、</template><code>{{ rule.prefix }}*</code>（{{ storageAccessText(rule.access) }}）</template>
                </p>
                <p v-if="app.interop.exports.events?.length" class="world-channel-apps__meta">
                  导出事件：<template v-for="(topic, index) in app.interop.exports.events" :key="topic"><template v-if="index">、</template><code>{{ topic }}</code></template>
                </p>
              </template>
              <div v-for="dep in app.interop.dependencies" :key="dep.appId" class="world-channel-apps__instance">
                <span><code>{{ dep.appId }}</code><template v-if="dep.apiVersion"> {{ dep.apiVersion }}</template></span>
                <n-tag size="small" :bordered="false">{{ dep.required ? '必需' : '可选' }}</n-tag>
                <n-tag size="small" :type="dependencyMeta(dep.status).type" :bordered="false" :title="dependencyMeta(dep.status).hint">
                  {{ dependencyMeta(dep.status).label }}
                </n-tag>
                <span class="world-channel-apps__meta">
                  <template v-if="dep.availableApiVersion">已安装 v{{ dep.availableApiVersion }} · </template>实例 {{ dep.instanceCount }}
                </span>
              </div>
              <p v-if="app.interop.dependencies.some((dep) => dep.required && dep.status !== 'ready')" class="world-channel-apps__warn">
                有必需依赖尚不可用，调用这些依赖的功能会失败。
              </p>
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
                  <n-tag size="small" :bordered="false" :title="CHANNEL_APP_SCOPE_HINT[instance.scope]">
                    {{ instance.scope === 'world' ? '整个世界（所有频道共用数据）' : `仅频道 ${channelName(instance.ownerChannelId)}` }}
                  </n-tag>
                  <n-popconfirm :positive-button-props="{ type: 'error' }" positive-text="移除并删除数据" @positive-click="deleteInstance(app, instance)">
                    <template #trigger><n-button size="tiny" quaternary type="error">移除</n-button></template>
                    {{ instance.scope === 'world'
                      ? '将从世界的所有频道移除此实例，并永久删除它的全部应用数据，无法恢复。'
                      : '将从该频道移除此实例，并永久删除它在该频道的应用数据，无法恢复。' }}
                  </n-popconfirm>
                  <ChannelAppExternalEndpoints
                    v-if="usesExternal(app) && app.canManage"
                    :app="app"
                    :instance-id="instance.id"
                    :busy="busy"
                    @retry="retryEndpoints(app)"
                  />
                </div>
                <span v-if="!(instances[app.id] || []).length" class="world-channel-apps__meta">尚未添加到任何频道。</span>
              </n-space>
              <n-space size="small" align="center" class="world-channel-apps__save">
                <n-button size="tiny" :disabled="!app.enabled || !app.available" @click="createWorldInstance(app)">添加到整个世界</n-button>
                <n-button size="tiny" quaternary @click="loadInstances(app)">刷新实例</n-button>
                <span class="world-channel-apps__meta">{{ app.enabled ? '添加到单个频道：在频道的「添加应用」中操作。' : '启用后才能添加。' }}</span>
              </n-space>
            </div>

            <n-space size="small">
              <n-button size="small" secondary @click="pickZip(app)">上传 ZIP 更新</n-button>
              <n-popconfirm v-if="app.canRollback && app.canManage" @positive-click="rollbackApp(app)">
                <template #trigger>
                  <n-button size="small" secondary type="warning">
                    回滚{{ app.previousVersion ? `到 v${app.previousVersion.replace(/^v/i, '')}` : '上一版本' }}
                  </n-button>
                </template>
                将应用代码切回更新前的版本；实例、配置和数据均保留。
              </n-popconfirm>
              <n-button size="small" secondary title="只含代码，不含配置、密钥与数据" @click="exportApp(app)">导出代码包</n-button>
              <n-popconfirm :positive-button-props="{ type: 'error' }" positive-text="卸载" @positive-click="removeApp(app)">
                <template #trigger><n-button size="small" type="error" secondary>卸载</n-button></template>
                卸载会删除 {{ app.instanceCount }} 个实例及其全部应用数据，以及世界配置、密钥和外部 token，无法恢复。只想暂时不用请改为停用。
              </n-popconfirm>
            </n-space>
          </div>
        </n-collapse-item>
      </n-collapse>
    </n-spin>

    <n-modal :show="!!consentApp" preset="card" title="审核权限并启用" style="width: min(560px, 96vw)" :mask-closable="!busy" @update:show="(value: boolean) => !value && (consentApp = null)">
      <div>
        <ChannelAppConsent
          v-if="consentApp"
          :key="consentApp.id + ':' + consentApp.policyRevision"
          :app="consentApp"
          :busy="busy"
          :cancel-text="consentFresh ? '稍后启用' : '取消'"
          @submit="submitConsent"
          @cancel="consentApp = null"
        />
      </div>
    </n-modal>

    <n-modal v-model:show="remoteModal" preset="card" title="从链接安装应用" style="width: min(600px, 96vw)" :mask-closable="!busy">
      <ChannelAppRemoteInstall
        v-if="remoteModal"
        mode="world"
        :world-id="worldId"
        cancel-text="取消"
        @cancel="remoteModal = false"
        @installed-world="onRemoteInstalled"
      />
    </n-modal>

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
import { computed, onMounted, reactive, ref, watch } from 'vue';
import dayjs from 'dayjs';
import { useDialog, useMessage } from 'naive-ui';
import { api } from '@/stores/_config';
import { useChatStore } from '@/stores/chat';
import type { ChannelIFormTemplateCatalogItem } from '@/types/iform';
import { copyTextWithFallback } from '@/utils/clipboard';
import ChannelAppConsent from './ChannelAppConsent.vue';
import ChannelAppExternalEndpoints from './ChannelAppExternalEndpoints.vue';
import ChannelAppUpdates from './ChannelAppUpdates.vue';
import { appSourceLabel, batchHint, managedRemoteApps, releaseLabel, worldSourceHint } from './appUpdates';
import ChannelAppRemoteInstall from './ChannelAppRemoteInstall.vue';
import {
  CHANNEL_APP_INTEROP_DEPENDENCY_STATUS,
  CHANNEL_APP_SCOPE_HINT,
  channelAppApi,
  channelAppCapabilityLabel,
  channelAppConflictId,
  channelAppErrorMessage,
  channelAppReadinessMeta,
  channelAppRequestedCapabilities,
  type ChannelAppInstance,
  type ChannelAppInteropDependencyStatus,
  type WorldChannelApp,
  type WorldChannelAppPatch,
} from './channelAppApi';

const props = defineProps<{ worldId: string }>();
const message = useMessage();
const dialog = useDialog();
const chat = useChatStore();
// Enabling always goes through the consent sheet, the same one the channel
// "添加应用" flow uses, so permissions and required config are reviewed once.
const consentApp = ref<WorldChannelApp | null>(null);
const consentFresh = ref(false);
const apps = ref<WorldChannelApp[]>([]);
const instances = reactive<Record<string, ChannelAppInstance[]>>({});
const draftCaps = reactive<Record<string, string[] | undefined>>({});
const secretDraft = reactive<Record<string, string>>({});
// Plaintext tokens live only in this component until the page is left.
const issuedToken = reactive<Record<string, string>>({});
const templates = ref<ChannelIFormTemplateCatalogItem[]>([]);
const templateModal = ref(false);
const remoteModal = ref(false);
const checkingUpdates = ref(false);
const manifestDraft = reactive<Record<string, string>>({});
const loading = ref(false);
const busy = ref(false);
const fileInput = ref<HTMLInputElement | null>(null);
let updateTarget: WorldChannelApp | null = null;
let loadGeneration = 0;

const sourceHint = computed(() => worldSourceHint(apps.value));
const openTemplates = () => {
  if (templates.value.length) templateModal.value = true;
  else message.info('暂无可导入的平台应用模板');
};
const formatTime = (ms: number) => dayjs(ms).format('MM-DD HH:mm');

const capabilityLabel = channelAppCapabilityLabel;
const dependencyMeta = (status: ChannelAppInteropDependencyStatus) => CHANNEL_APP_INTEROP_DEPENDENCY_STATUS[status] || CHANNEL_APP_INTEROP_DEPENDENCY_STATUS.not_ready;
const interopRPC = (app: WorldChannelApp) => Object.entries(app.interop?.exports?.rpc || {})
  .map(([name, item]) => ({ name, access: item.access }))
  .sort((a, b) => a.name.localeCompare(b.name));
const storageAccessText = (access: string) => (access === 'readwrite' ? '读写' : access === 'write' ? '写' : '只读');
const requestedCaps = channelAppRequestedCapabilities;
const readinessMeta = (app: WorldChannelApp) => channelAppReadinessMeta(app.readiness);
const findChannelName = (nodes: any[], id: string): string => {
  for (const node of nodes || []) {
    if (node?.id === id) return node.name || id;
    const nested = findChannelName(node?.children || [], id);
    if (nested) return nested;
  }
  return '';
};
const channelName = (id?: string) => (id ? findChannelName(chat.channelTree || [], id) || id : '');
const usesExternal = (app: WorldChannelApp) => app.requestedBackendCapabilities.some((cap) => cap === 'external.rest' || cap === 'external.ws');
const configText = (app: WorldChannelApp, key: string) => {
  const value = app.config?.[key];
  return value === undefined || value === null ? '' : String(value);
};

const replaceApp = (item: WorldChannelApp) => {
  const index = apps.value.findIndex((app) => app.id === item.id);
  if (index >= 0) apps.value.splice(index, 1, item);
  else apps.value.unshift(item);
  manifestDraft[item.id] = item.manifestUrl || '';
};

const load = async () => {
  const generation = ++loadGeneration;
  checkingUpdates.value = false;
  const worldId = props.worldId;
  Object.keys(issuedToken).forEach((key) => delete issuedToken[key]);
  apps.value = [];
  if (!worldId) return;
  loading.value = true;
  try {
    const items = await channelAppApi.list(worldId);
    if (generation !== loadGeneration) return;
    apps.value = items;
    items.forEach((item) => { manifestDraft[item.id] = item.manifestUrl || ''; });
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

const openConsent = (app: WorldChannelApp, fresh: boolean) => {
  consentFresh.value = fresh;
  consentApp.value = app;
};

const updateSource = (worldAppId: string, file: File) => run(async () => {
  replaceApp(await channelAppApi.updateSource(props.worldId, worldAppId, file));
  message.success('应用包已更新；新增权限需要重新审核');
}, '更新应用包失败');

const onFileChosen = (event: Event) => {
  const file = (event.target as HTMLInputElement).files?.[0];
  if (!file) return;
  const target = updateTarget;
  if (target) {
    void updateSource(target.id, file);
    return;
  }
  void run(async () => {
    try {
      const item = await channelAppApi.importZip(props.worldId, file);
      replaceApp(item);
      void loadInstances(item);
      openConsent(item, true);
    } catch (error) {
      const existingId = channelAppConflictId(error);
      if (!existingId) throw error;
      const existing = apps.value.find((app) => app.id === existingId);
      dialog.warning({
        title: '更新已有应用？',
        content: `世界中已有应用「${existing?.name || existing?.appId || existingId}」。更新会替换它的代码，保留全部实例、配置和数据；新增的权限需要重新审核。`,
        positiveText: '更新',
        negativeText: '取消',
        onPositiveClick: () => updateSource(existingId, file),
      });
    }
  }, '导入应用包失败');
};

const importTemplate = (templateRef: string) => run(async () => {
  const item = await channelAppApi.importTemplate(props.worldId, templateRef);
  replaceApp(item);
  void loadInstances(item);
  templateModal.value = false;
  openConsent(item, true);
}, '导入模板失败');

const patchApp = (app: WorldChannelApp, patch: WorldChannelAppPatch) => run(async () => {
  replaceApp(await channelAppApi.patch(props.worldId, app.id, patch));
}, '保存失败');

const setEnabled = (app: WorldChannelApp, value: boolean) => {
  if (value) openConsent(app, false);
  else void patchApp(app, { enabled: false });
};

const submitConsent = (patch: WorldChannelAppPatch) => {
  const app = consentApp.value;
  if (!app) return;
  void run(async () => {
    replaceApp(await channelAppApi.patch(props.worldId, app.id, patch));
    draftCaps[app.id] = undefined;
    consentApp.value = null;
    message.success('已启用，频道管理员现在可以在频道中添加此应用');
  }, '启用失败');
};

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

const retryEndpoints = (app: WorldChannelApp) => run(async () => {
  const generation = loadGeneration;
  const item = await channelAppApi.get(props.worldId, app.id);
  if (generation !== loadGeneration || !apps.value.includes(app)) return;
  if (item.packageHash !== app.packageHash || !item.canManage) {
    replaceApp(item);
    return;
  }
  app.externalEndpoints = item.externalEndpoints;
  if (!item.externalEndpoints) message.error('外部 API 读取失败');
}, '外部 API 读取失败');

const copyToken = async (app: WorldChannelApp) => {
  if (await copyTextWithFallback(issuedToken[app.id] || '')) message.success('已复制');
  else message.error('复制失败，请手动选择');
};

const createWorldInstance = (app: WorldChannelApp) => run(async () => {
  await channelAppApi.createInstance(props.worldId, app.id, { scope: 'world' });
  await loadInstances(app);
  replaceApp({ ...app, instanceCount: (instances[app.id] || []).length });
  message.success('已添加到整个世界');
}, '添加失败');

const deleteInstance = (app: WorldChannelApp, instance: ChannelAppInstance) => run(async () => {
  await channelAppApi.deleteInstance(props.worldId, app.id, instance.id);
  await loadInstances(app);
  replaceApp({ ...app, instanceCount: (instances[app.id] || []).length });
  message.success('实例已移除');
}, '移除实例失败');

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
  delete manifestDraft[app.id];
  message.success('已卸载');
}, '卸载失败');

const onRemoteInstalled = ({ app, updated }: { app: WorldChannelApp; updated: boolean }) => {
  remoteModal.value = false;
  replaceApp(app);
  void loadInstances(app);
  if (!updated) {
    openConsent(app, true);
    return;
  }
  if (app.readiness === 'pending' || app.readiness === 'limited') {
    openConsent(app, false);
    message.info('应用已更新，请审核新增或未批准的权限');
    return;
  }
  message.success('应用已更新');
};

const saveManifestUrl = (app: WorldChannelApp) => run(async () => {
  const next = (manifestDraft[app.id] || '').trim();
  const updated = await channelAppApi.patch(props.worldId, app.id, { manifestUrl: next });
  replaceApp(updated);
  message.success(next ? '更新链接已保存' : '已解除远程更新链接');
}, '保存更新链接失败');

const checkUpdates = async (app?: WorldChannelApp) => {
  if (checkingUpdates.value) return;
  if (sourceHint.value) return message.info(sourceHint.value);
  const generation = loadGeneration;
  checkingUpdates.value = true;
  try {
    const res = await channelAppApi.checkUpdates(props.worldId, { worldAppId: app?.id });
    if (generation !== loadGeneration) return;
    const checked = new Map(res.items.map(item => [item.id, item]));
    for (const current of apps.value) {
      const item = checked.get(current.id);
      if (item && item.manifestUrl === current.manifestUrl && item.version === current.version) current.update = item.update;
    }
    if (app) {
      if (res.failed) message.warning(app.update?.lastError || '检查更新失败');
      else message.info(releaseLabel(app.update) || '当前已是最新版本');
      return;
    }
    const count = managedRemoteApps(apps.value).filter(a => a.update?.batchEligible).length;
    if (res.failed > 0) message.warning(`检查完成（${res.checked} 个，${res.failed} 个失败），发现 ${count} 个可更新应用`);
    else if (count) message.success(`发现 ${count} 个可批量更新的应用`);
    else message.info(batchHint(managedRemoteApps(apps.value)));
  } catch (error) {
    if (generation === loadGeneration) message.error(channelAppErrorMessage(error, '检查更新失败'));
  } finally {
    if (generation === loadGeneration) checkingUpdates.value = false;
  }
};

const applyRemoteUpdate = (app: WorldChannelApp) => run(async () => {
  const updated = await channelAppApi.updateFromUrl(props.worldId, app.id, { useMirror: true });
  replaceApp(updated);
  if (updated.readiness === 'limited' || updated.readiness === 'pending') {
    openConsent(updated, false);
    message.info(`已更新到 v${updated.version || ''}，请审核新增权限`);
  } else {
    message.success(`已更新到 v${updated.version || ''}`);
  }
}, '一键更新失败');

const rollbackApp = (app: WorldChannelApp) => run(async () => {
  const rolled = await channelAppApi.rollback(props.worldId, app.id);
  replaceApp(rolled);
  message.success(`已回滚到 v${rolled.version || ''}`);
}, '回滚失败');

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
.world-channel-apps__inline {
  margin: 0 0 0 8px;
}
.world-channel-apps__summary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  row-gap: 4px;
  min-width: 0;
  overflow-wrap: anywhere;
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
.world-channel-apps__config :deep(.n-input) {
  flex: 1 1 180px;
  max-width: 320px;
}
.world-channel-apps__update-box {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 10px 12px;
  border-radius: 8px;
  border: 1px solid var(--sc-border-warning, rgba(217, 119, 6, 0.4));
  background: rgba(217, 119, 6, 0.08);
}
.world-channel-apps__update-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.world-channel-apps__link {
  margin-left: 8px;
  font-size: 12px;
  color: var(--primary-color, #18a058);
  text-decoration: none;
}
.world-channel-apps__changelog {
  margin: 0;
  padding: 6px 8px;
  max-height: 140px;
  overflow: auto;
  font-size: 12px;
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-word;
  border-radius: 6px;
  background: var(--sc-bg-elevated, rgba(128, 128, 128, 0.08));
}
.world-channel-apps__remote-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.world-channel-apps__remote-row :deep(.n-input) {
  flex: 1 1 260px;
  max-width: 520px;
}
.world-channel-apps__remote-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
</style>
