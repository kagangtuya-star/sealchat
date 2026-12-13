<template>
  <n-modal
    :show="show"
    preset="card"
    :title="title"
    class="channel-app-add"
    style="width: min(640px, 96vw);"
    :mask-closable="!busy"
    :close-on-esc="!busy"
    @update:show="(value: boolean) => !value && close()"
  >
    <div class="channel-app-add__body" data-sc-ui="app-picker">
      <template v-if="step === 'browse'">
        <div class="channel-app-add__toolbar">
          <n-input v-model:value="search" size="small" clearable placeholder="搜索应用" class="channel-app-add__search" />
          <n-button v-if="canManageWorld" size="small" secondary :disabled="busy" @click="step = 'remote'">从链接安装</n-button>
          <n-button v-if="canManageWorld" size="small" :loading="busy" @click="pickZip">上传应用包 ZIP</n-button>
          <input ref="zipInput" type="file" accept=".zip,application/zip" hidden @change="onZipChosen" />
        </div>
        <n-tabs v-model:value="tab" type="segment" size="small" animated>
          <n-tab name="world">本世界</n-tab>
          <n-tab name="catalog">平台与内置</n-tab>
          <n-tab v-if="canManageChannel && showWidgets" name="web">网页 / HTML</n-tab>
        </n-tabs>

        <n-spin :show="loading">
          <div v-if="tab === 'world'" class="channel-app-add__list">
            <div v-for="app in filteredWorldApps" :key="app.id" class="channel-app-add__card" data-sc-ui="app-card">
              <div class="channel-app-add__info">
                <div class="channel-app-add__name">
                  <strong>{{ app.name || app.appId }}</strong>
                  <span v-if="app.version" class="channel-app-add__muted">v{{ app.version }}</span>
                  <n-tag size="small" :type="readiness(app).type" :bordered="false">{{ readiness(app).label }}</n-tag>
                  <n-tag v-if="app.update?.hasUpdate && app.update?.latestVersion" size="small" type="warning" :bordered="false">
                    可更新 v{{ app.update.latestVersion.replace(/^v/i, '') }}
                  </n-tag>
                </div>
                <div class="channel-app-add__muted">
                  {{ app.source === 'template' ? '平台应用' : app.sourceType === 'url' ? '远程链接' : app.sourceType === 'market' ? '应用市场' : '世界上传' }}
                  <template v-if="installedHere(app)"> · 本频道已添加 {{ installedHere(app) }} 个</template>
                  <template v-else-if="app.instanceCount"> · 世界中已添加 {{ app.instanceCount }} 个</template>
                </div>
                <div v-if="readiness(app).hint" class="channel-app-add__muted">{{ readiness(app).hint }}</div>
              </div>
              <div class="channel-app-add__action">
                <n-button v-if="worldAppAction(app) === 'add'" size="small" type="primary" @click="startTarget(app)">添加</n-button>
                <n-button v-else-if="worldAppAction(app) === 'enable'" size="small" type="primary" @click="startConsent(app, false)">启用并添加</n-button>
                <span v-else class="channel-app-add__muted">{{ blockedReason(app) }}</span>
              </div>
            </div>
            <n-empty v-if="!filteredWorldApps.length && !loading" size="small" :description="search ? '没有匹配的应用' : '本世界还没有应用'">
              <template v-if="!search" #extra>
                <span class="channel-app-add__muted">
                  {{ canManageWorld ? '可在「平台与内置」中选择，或从链接安装 / 上传应用包 ZIP。' : '可在「平台与内置」中选择，或请世界管理员添加应用。' }}
                </span>
              </template>
            </n-empty>
          </div>

          <div v-else-if="tab === 'catalog'" class="channel-app-add__list">
            <div v-for="item in catalog" :key="item.ref" class="channel-app-add__card" data-sc-ui="app-card">
              <div class="channel-app-add__info">
                <div class="channel-app-add__name">
                  <strong>{{ item.name }}</strong>
                  <n-tag size="small" :bordered="false">{{ item.origin === 'builtin' ? '内置工具' : item.appPackage ? '平台应用' : '平台网页模板' }}</n-tag>
                  <n-tag v-if="catalogWorldApp(item)" size="small" :type="readiness(catalogWorldApp(item)!).type" :bordered="false">
                    {{ readiness(catalogWorldApp(item)!).label }}
                  </n-tag>
                </div>
                <div v-if="item.description" class="channel-app-add__muted">{{ item.description }}</div>
              </div>
              <div class="channel-app-add__action">
                <template v-if="item.appPackage">
                  <template v-if="catalogWorldApp(item)">
                    <n-button v-if="worldAppAction(catalogWorldApp(item)!) === 'add'" size="small" type="primary" @click="startTarget(catalogWorldApp(item)!)">添加</n-button>
                    <n-button v-else-if="worldAppAction(catalogWorldApp(item)!) === 'enable'" size="small" type="primary" @click="startConsent(catalogWorldApp(item)!, false)">启用并添加</n-button>
                    <span v-else class="channel-app-add__muted">{{ blockedReason(catalogWorldApp(item)!) }}</span>
                  </template>
                  <n-button v-else-if="canManageWorld" size="small" type="primary" :loading="busy" @click="importTemplate(item)">启用并添加</n-button>
                  <span v-else class="channel-app-add__muted">需世界管理员添加</span>
                </template>
                <n-button v-else-if="canManageChannel" size="small" type="primary" :disabled="!item.installable" :loading="busy" @click="installTemplate(item)">添加</n-button>
                <span v-else class="channel-app-add__muted">需频道管理权限</span>
              </div>
            </div>
            <n-empty v-if="!catalog.length && !loading" size="small" description="没有可用的模板" />
            <n-pagination
              v-if="catalogTotal > catalogPageSize"
              v-model:page="catalogPage"
              :page-size="catalogPageSize"
              :item-count="catalogTotal"
              @update:page="loadCatalog"
            />
          </div>

          <div v-else-if="tab === 'web'" class="channel-app-add__list">
            <div class="channel-app-add__card">
              <div class="channel-app-add__info">
                <strong>网页或 HTML 控件</strong>
                <div class="channel-app-add__muted">填写网址、粘贴 HTML 或读取 HTML 文件，只添加到本频道，不经过世界应用审核。</div>
              </div>
              <div class="channel-app-add__action">
                <n-button size="small" type="primary" @click="emitAndClose('custom-widget')">填写</n-button>
              </div>
            </div>
            <div class="channel-app-add__card">
              <div class="channel-app-add__info">
                <strong>导入控件 JSON</strong>
                <div class="channel-app-add__muted">导入其他频道导出的网页控件；不包含应用，应用需在此处重新添加。</div>
              </div>
              <div class="channel-app-add__action">
                <n-button size="small" @click="emitAndClose('import-json')">选择文件</n-button>
              </div>
            </div>
          </div>
        </n-spin>
      </template>

      <template v-else-if="step === 'remote'">
        <ChannelAppRemoteInstall
          mode="world"
          :world-id="worldId"
          cancel-text="返回"
          @cancel="step = 'browse'"
          @installed-world="onRemoteInstalled"
        />
      </template>

      <template v-else-if="step === 'consent' && current">
        <p class="channel-app-add__muted">启用后，世界内有权限的频道管理员都可以添加这个应用。</p>
        <ChannelAppConsent
          :key="current.id + ':' + current.policyRevision"
          :app="current"
          :busy="busy"
          submit-text="启用并继续"
          :cancel-text="freshlyImported ? '稍后启用' : '返回'"
          @submit="submitConsent"
          @cancel="leaveConsent"
        >
          <template v-if="freshlyImported" #secondary>
            <n-button size="small" quaternary type="error" :disabled="busy" @click="discardImported">放弃并移除</n-button>
          </template>
        </ChannelAppConsent>
      </template>

      <template v-else-if="step === 'target' && current">
        <div class="channel-app-add__name">
          <strong>{{ current.name || current.appId }}</strong>
          <n-tag size="small" :type="readiness(current).type" :bordered="false">{{ readiness(current).label }}</n-tag>
        </div>
        <p v-if="readiness(current).hint" class="channel-app-add__muted">{{ readiness(current).hint }}</p>
        <n-form label-placement="top" size="small" :show-feedback="false" class="channel-app-add__form">
          <n-form-item label="添加到">
            <n-radio-group v-model:value="target.scope">
              <div class="channel-app-add__scopes">
                <n-radio value="channel" :disabled="!canInstallChannel">
                  仅此频道
                  <div class="channel-app-add__muted">{{ CHANNEL_APP_SCOPE_HINT.channel }}</div>
                </n-radio>
                <n-radio value="world" :disabled="!canManageWorld">
                  整个世界
                  <div class="channel-app-add__muted">{{ canManageWorld ? CHANNEL_APP_SCOPE_HINT.world : '需世界管理员操作。' }}</div>
                </n-radio>
              </div>
            </n-radio-group>
          </n-form-item>
          <n-form-item label="名称">
            <n-input v-model:value="target.name" maxlength="100" :placeholder="current.name || current.appId" />
          </n-form-item>
          <n-form-item v-if="canOpenHere" label="添加后">
            <div class="channel-app-add__open">
              <n-checkbox v-model:checked="target.open">立即打开</n-checkbox>
              <n-radio-group v-model:value="target.mode" size="small" :disabled="!target.open">
                <n-radio-button value="panel">面板</n-radio-button>
                <n-radio-button value="floating">浮窗</n-radio-button>
              </n-radio-group>
            </div>
          </n-form-item>
        </n-form>
        <div class="channel-app-add__footer">
          <n-button size="small" :disabled="busy" @click="step = 'browse'">返回</n-button>
          <n-button size="small" type="primary" :loading="busy" @click="install">添加</n-button>
        </div>
      </template>
    </div>
  </n-modal>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue';
import { useDebounceFn } from '@vueuse/core';
import { useDialog, useMessage } from 'naive-ui';
import { api } from '@/stores/_config';
import { useIFormStore } from '@/stores/iform';
import type { ChannelIForm, ChannelIFormTemplateCatalogItem } from '@/types/iform';
import ChannelAppConsent from './ChannelAppConsent.vue';
import ChannelAppRemoteInstall from './ChannelAppRemoteInstall.vue';
import {
  CHANNEL_APP_SCOPE_HINT,
  channelAppApi,
  channelAppConflictId,
  channelAppErrorMessage,
  channelAppReadinessMeta,
  type WorldChannelApp,
  type WorldChannelAppPatch,
} from './channelAppApi';

// One entry for every way to add something to a channel: world apps,
// platform/builtin templates, uploaded ZIPs and plain web widgets. Import,
// permission review, enabling and installing are chained here instead of
// sending the user to the world settings and back.
const props = withDefaults(defineProps<{
  show: boolean;
  worldId: string;
  channelId: string;
  canManageChannel: boolean;
  canManageWorld: boolean;
  /** Open the new instance in the visible channel once installed. */
  openAfterInstall?: boolean;
  /** Offer the plain web widget / JSON entries (handled by the channel drawer). */
  showWidgets?: boolean;
}>(), { openAfterInstall: true, showWidgets: true });

const emit = defineEmits<{
  (event: 'update:show', value: boolean): void;
  (event: 'installed', payload: { formId: string; worldAppId?: string }): void;
  (event: 'custom-widget'): void;
  (event: 'import-json'): void;
}>();

const iform = useIFormStore();
const message = useMessage();
const dialog = useDialog();

type Step = 'browse' | 'remote' | 'consent' | 'target';
const step = ref<Step>('browse');
const tab = ref<'world' | 'catalog' | 'web'>('world');
const search = ref('');
const loading = ref(false);
const busy = ref(false);
const worldApps = ref<WorldChannelApp[]>([]);
const catalog = ref<ChannelIFormTemplateCatalogItem[]>([]);
const catalogPage = ref(1);
const catalogPageSize = 30;
const catalogTotal = ref(0);
const current = ref<WorldChannelApp | null>(null);
const freshlyImported = ref(false);
const zipInput = ref<HTMLInputElement | null>(null);
const target = reactive({ scope: 'channel' as 'channel' | 'world', name: '', open: true, mode: 'floating' as 'panel' | 'floating' });
let loadEpoch = 0;
let catalogEpoch = 0;
const captureContext = () => ({ epoch: loadEpoch, worldId: props.worldId, channelId: props.channelId });
type AddContext = ReturnType<typeof captureContext>;
const isCurrentContext = (context: AddContext) => props.show && context.epoch === loadEpoch
  && context.worldId === props.worldId && context.channelId === props.channelId;

const title = computed(() => {
  if (step.value === 'remote') return '从链接安装应用';
  if (step.value === 'consent') return '审核权限并启用';
  if (step.value === 'target') return '添加应用';
  return '添加应用';
});
const canInstallChannel = computed(() => props.canManageChannel || props.canManageWorld);
const canOpenHere = computed(() => props.openAfterInstall && !!props.channelId && props.channelId === iform.visibleChannelId);

const readiness = (app: WorldChannelApp) => channelAppReadinessMeta(app.readiness);
const worldAppAction = (app: WorldChannelApp): 'add' | 'enable' | 'blocked' => {
  if (app.readiness === 'pending' && app.available && props.canManageWorld) return 'enable';
  if (readiness(app).installable && canInstallChannel.value) return 'add';
  return 'blocked';
};
const blockedReason = (app: WorldChannelApp) => {
  if (app.readiness === 'unavailable') return '来源不可用';
  if (app.readiness === 'pending') return '需世界管理员启用';
  return '需频道管理权限';
};

const channelForms = computed<ChannelIForm[]>(() => iform.formsByChannel[props.channelId] || []);
const installedHere = (app: WorldChannelApp) => channelForms.value.filter((form) => form.app?.worldAppId === app.id).length;
const catalogWorldApp = (item: ChannelIFormTemplateCatalogItem) => worldApps.value.find((app) => app.templateRef === item.ref);

const filteredWorldApps = computed(() => {
  const query = search.value.trim().toLowerCase();
  if (!query) return worldApps.value;
  return worldApps.value.filter((app) => [app.name, app.appId].some((value) => (value || '').toLowerCase().includes(query)));
});

const replaceApp = (item: WorldChannelApp) => {
  const index = worldApps.value.findIndex((app) => app.id === item.id);
  if (index >= 0) worldApps.value.splice(index, 1, item);
  else worldApps.value.unshift(item);
  current.value = item;
};

const loadWorldApps = async (context: AddContext) => {
  const items = context.worldId ? await channelAppApi.list(context.worldId) : [];
  if (isCurrentContext(context)) worldApps.value = items;
};

const loadCatalog = async (page = catalogPage.value) => {
  const context = captureContext();
  const epoch = ++catalogEpoch;
  catalogPage.value = page;
  const { data } = await api.get<{ items: ChannelIFormTemplateCatalogItem[]; total?: number }>('api/v1/channel-embed-tools/catalog', {
    params: { search: search.value.trim(), page, pageSize: catalogPageSize },
  });
  if (!isCurrentContext(context) || epoch !== catalogEpoch) return;
  catalog.value = data?.items || [];
  catalogTotal.value = data?.total || 0;
};

const reload = async () => {
  ++loadEpoch;
  const context = captureContext();
  worldApps.value = [];
  catalog.value = [];
  catalogTotal.value = 0;
  loading.value = true;
  try {
    await Promise.all([loadWorldApps(context), loadCatalog(1), context.channelId ? iform.ensureForms(context.channelId) : Promise.resolve()]);
  } catch (error) {
    if (isCurrentContext(context)) message.error(channelAppErrorMessage(error, '读取应用列表失败'));
  } finally {
    if (isCurrentContext(context)) loading.value = false;
  }
};

const reloadCatalog = useDebounceFn(() => {
  if (props.show && step.value === 'browse') void loadCatalog(1).catch(() => undefined);
}, 300);
watch(search, reloadCatalog);

watch(() => [props.show, props.worldId, props.channelId] as const, ([visible]) => {
  ++loadEpoch;
  ++catalogEpoch;
  busy.value = false;
  loading.value = false;
  if (!visible) return;
  step.value = 'browse';
  current.value = null;
  freshlyImported.value = false;
  search.value = '';
  void reload();
}, { immediate: true, flush: 'sync' });
onBeforeUnmount(() => { ++loadEpoch; ++catalogEpoch; });

const close = () => {
  if (busy.value) return;
  emit('update:show', false);
};

const emitAndClose = (event: 'custom-widget' | 'import-json') => {
  emit('update:show', false);
  if (event === 'custom-widget') emit('custom-widget');
  else emit('import-json');
};

const run = async (action: (context: AddContext) => Promise<void>, fallback: string) => {
  if (busy.value || !props.show) return;
  const context = captureContext();
  busy.value = true;
  try {
    await action(context);
  } catch (error) {
    if (isCurrentContext(context)) message.error(channelAppErrorMessage(error, fallback));
  } finally {
    if (isCurrentContext(context)) busy.value = false;
  }
};

const startTarget = (app: WorldChannelApp) => {
  current.value = app;
  const preferWorld = app.defaultScope === 'world' && props.canManageWorld;
  target.scope = preferWorld || !canInstallChannel.value ? 'world' : 'channel';
  target.name = app.name || app.appId;
  target.open = true;
  target.mode = 'floating';
  step.value = 'target';
};

const startConsent = (app: WorldChannelApp, fresh: boolean) => {
  current.value = app;
  freshlyImported.value = fresh;
  step.value = 'consent';
};

// After enabling, an app that came in through this dialog goes straight on to
// installation; nothing is approved without the consent submit.
const submitConsent = (patch: WorldChannelAppPatch) => run(async (context) => {
  if (!current.value) return;
  const app = await channelAppApi.patch(context.worldId, current.value.id, patch);
  if (!isCurrentContext(context)) return;
  replaceApp(app);
  freshlyImported.value = false;
  message.success('应用已启用');
  startTarget(current.value!);
}, '启用失败');

const leaveConsent = () => {
  if (freshlyImported.value) message.info('应用已保留在世界应用库，状态为「待启用」');
  freshlyImported.value = false;
  step.value = 'browse';
  tab.value = 'world';
};

const discardImported = () => run(async (context) => {
  const app = current.value;
  if (!app) return;
  await channelAppApi.remove(context.worldId, app.id);
  if (!isCurrentContext(context)) return;
  worldApps.value = worldApps.value.filter((item) => item.id !== app.id);
  current.value = null;
  freshlyImported.value = false;
  step.value = 'browse';
  message.success('已移除');
}, '移除失败');

const importTemplate = (item: ChannelIFormTemplateCatalogItem) => run(async (context) => {
  const app = await channelAppApi.importTemplate(context.worldId, item.ref);
  if (!isCurrentContext(context)) return;
  replaceApp(app);
  startConsent(app, true);
}, '导入失败');

const onRemoteInstalled = ({ app, updated }: { app: WorldChannelApp; updated: boolean }) => {
  replaceApp(app);
  if (!updated) {
    startConsent(app, true);
    return;
  }
  if (app.readiness === 'pending') {
    startConsent(app, false);
    return;
  }
  step.value = 'browse';
  tab.value = 'world';
  message.success(app.readiness === 'limited' ? '应用已更新；新请求的权限需在世界应用库中审核' : '应用已更新');
};

const pickZip = () => {
  if (!zipInput.value) return;
  zipInput.value.value = '';
  zipInput.value.click();
};

const onZipChosen = (event: Event) => {
  const file = (event.target as HTMLInputElement).files?.[0];
  if (!file) return;
  void run(async (context) => {
    try {
      const app = await channelAppApi.importZip(context.worldId, file);
      if (!isCurrentContext(context)) return;
      replaceApp(app);
      startConsent(app, true);
    } catch (error) {
      if (!isCurrentContext(context)) return;
      const existingId = channelAppConflictId(error);
      if (!existingId) throw error;
      confirmUpdate(context, existingId, file);
    }
  }, '上传应用包失败');
};

// Re-uploading an app the world already has is an explicit source update:
// code changes, instances/config/data stay, new permissions need review.
const confirmUpdate = (context: AddContext, worldAppId: string, file: File) => {
  const existing = worldApps.value.find((app) => app.id === worldAppId);
  dialog.warning({
    title: '更新已有应用？',
    content: `世界中已有应用「${existing?.name || existing?.appId || worldAppId}」。更新会替换它的代码，保留全部实例、配置和数据；新增的权限需要重新审核。`,
    positiveText: '更新',
    negativeText: '取消',
    onPositiveClick: () => {
      if (!isCurrentContext(context)) return;
      return run(async () => {
        const app = await channelAppApi.updateSource(context.worldId, worldAppId, file);
        if (!isCurrentContext(context)) return;
        replaceApp(app);
        if (app.readiness === 'pending') {
          startConsent(app, false);
          return;
        }
        tab.value = 'world';
        message.success(app.readiness === 'limited' ? '应用已更新；新请求的权限需在世界应用库中审核' : '应用已更新');
      }, '更新应用包失败');
    },
  });
};

const openInstalled = (formId: string) => {
  if (!canOpenHere.value || !target.open) return;
  if (target.mode === 'floating') iform.openFloating(formId, { windowId: iform.createWindowId(formId) });
  else iform.openPanel(formId);
};

const install = () => run(async (context) => {
  const app = current.value;
  if (!app) return;
  const scope = target.scope;
  const instance = await channelAppApi.createInstance(context.worldId, app.id, {
    scope,
    channelId: scope === 'channel' ? context.channelId : undefined,
    name: target.name.trim() || undefined,
    defaultFloating: target.mode === 'floating',
  });
  if (!isCurrentContext(context)) return;
  if (context.channelId) await iform.ensureForms(context.channelId, true);
  if (!isCurrentContext(context)) return;
  replaceApp({ ...app, instanceCount: app.instanceCount + 1 });
  message.success(scope === 'world' ? '已添加到整个世界' : '已添加到本频道');
  openInstalled(instance.id);
  emit('installed', { formId: instance.id, worldAppId: app.id });
  emit('update:show', false);
}, '添加失败');

const installTemplate = (item: ChannelIFormTemplateCatalogItem) => run(async (context) => {
  const { data } = await api.post<{ item?: ChannelIForm }>(`api/v1/channels/${context.channelId}/iforms`, { name: '', templateRef: item.ref });
  if (!isCurrentContext(context)) return;
  await iform.ensureForms(context.channelId, true);
  if (!isCurrentContext(context)) return;
  const formId = data?.item?.id || '';
  message.success('已添加到本频道');
  if (formId) {
    target.open = true;
    target.mode = (data?.item?.defaultFloating ?? true) ? 'floating' : 'panel';
    openInstalled(formId);
    emit('installed', { formId });
  }
  emit('update:show', false);
}, '添加失败');
</script>

<style scoped>
.channel-app-add__body {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.channel-app-add__toolbar {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.channel-app-add__search {
  flex: 1 1 200px;
}
.channel-app-add__list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-height: 120px;
  max-height: min(56vh, 520px);
  overflow-y: auto;
  padding-top: 8px;
}
.channel-app-add__card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  border: 1px solid var(--sc-border-mute);
  border-radius: 10px;
  background: var(--sc-bg-surface);
  color: var(--sc-text-primary);
}
.channel-app-add__info {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}
.channel-app-add__name {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.channel-app-add__muted {
  margin: 0;
  font-size: 12px;
  color: var(--sc-text-secondary);
}
.channel-app-add__action {
  flex: none;
  text-align: right;
}
.channel-app-add__scopes {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.channel-app-add__open {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
}
.channel-app-add__form {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.channel-app-add__footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
@media (max-width: 520px) {
  .channel-app-add__card {
    flex-direction: column;
    align-items: stretch;
  }
  .channel-app-add__action {
    text-align: left;
  }
}
</style>
