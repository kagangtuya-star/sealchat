<template>
  <n-drawer
    :show="iform.drawerVisible"
    :trap-focus="!updatesVisible"
    placement="right"
    :width="drawerWidth"
    :mask-closable="true"
    :close-on-esc="true"
    @update:show="iform.toggleDrawer"
    class="iform-drawer"
  >
    <n-drawer-content v-if="developing">
      <template #header>
        <div class="iform-drawer__title">
          <n-button size="small" quaternary @click="developing = false">
            <template #icon><n-icon :component="ChevronBackOutline" /></template>返回
          </n-button>
          <span>自己开发应用</span>
        </div>
      </template>
      <ChannelAppDeveloperGuide />
    </n-drawer-content>
    <n-drawer-content v-else>
      <template #header>
        <div class="iform-drawer__title">
          <n-button v-if="isMobileLayout" size="tiny" quaternary @click="iform.closeDrawer()">
            返回
          </n-button>
          <span>频道应用</span>
        </div>
      </template>
      <div class="iform-drawer__header" data-sc-ui="app-drawer">
        <div>
          <p class="iform-drawer__subtitle">频道里的应用与网页控件，可打开并同步给频道成员</p>
          <div class="iform-drawer__badges">
            <n-tag size="small" type="info">{{ forms.length }} 项</n-tag>
            <n-tag size="small" v-if="!iform.canManage" type="warning">只读模式</n-tag>
          </div>
        </div>
        <n-button quaternary size="small" @click="refresh">刷新</n-button>
      </div>

      <n-space vertical size="medium">
        <div class="iform-toolbar">
          <n-button type="primary" size="small" :disabled="!canAddApps" @click="addDialogVisible = true">
            添加应用
          </n-button>
          <ChannelAppUpdates ref="updates" compact :targets="remoteApps" :world-id="chat.currentWorldId || ''"
            :channel-id="iform.visibleChannelId || ''" @visibility="updatesVisible = $event" @refresh="refreshApps" />
          <n-button size="small" :disabled="!iform.canManage" @click="openFormModal()">新增控件</n-button>
          <n-button size="small" :disabled="!iform.canBroadcast || !iform.selectedFormIds.length" @click="pushSelected">
            推送选中
          </n-button>
          <n-button
            size="small"
            tertiary
            :disabled="!iform.canManageWorldShared || !iform.selectedWorldShareEligibleForms.length"
            @click="toggleWorldShareSelected"
          >
            {{ iform.selectedWorldShareAllShared ? '取消共享' : '共享到世界' }}
          </n-button>
          <n-button size="small" tertiary :disabled="!iform.canManage || !widgetForms.length" @click="migrationModalVisible = true">迁移/复制</n-button>
          <n-button size="small" tertiary :disabled="!widgetForms.length" @click="exportForms">导出</n-button>
          <n-button size="small" tertiary :disabled="!iform.canManage" @click="openImport">导入</n-button>
          <n-button size="small" type="primary" ghost @click="developing = true">
            <template #icon><n-icon :component="CodeSlashOutline" /></template>自己开发应用
          </n-button>
          <input ref="importInput" type="file" accept="application/json,.json" hidden @change="handleImportFile" />
        </div>

        <n-alert v-if="!iform.canManage" type="info" closable>
          你当前没有管理权限，仅可查看与打开应用和控件。
        </n-alert>

        <section v-if="iform.currentFloatingWindows.length" class="iform-section" aria-label="已打开的浮窗">
          <div class="iform-section__title">
            <span>已打开的浮窗</span>
            <span class="iform-section__hint">无框或仅展示的浮窗也可在此编辑和关闭</span>
          </div>
          <div v-for="item in iform.currentFloatingWindows" :key="item.windowId" class="iform-floating-row">
            <span class="iform-floating-row__name">{{ floatingTitle(item.formId) }}</span>
            <n-button size="tiny" secondary @click="editFloating(item.windowId)">编辑</n-button>
            <n-button size="tiny" quaternary @click="floating.restoreStandard(item.windowId)">恢复标准</n-button>
            <n-button size="tiny" quaternary @click="floating.resetPosition(item.windowId)">重置位置</n-button>
            <n-button size="tiny" quaternary @click="floating.close(item.windowId)">关闭</n-button>
          </div>
        </section>

        <n-spin :show="iform.loading">
          <template v-if="forms.length">
            <section v-for="section in formSections" :key="section.key" class="iform-section">
              <div class="iform-section__title">
                <button
                  v-if="section.collapsible"
                  type="button"
                  class="iform-section__toggle"
                  :aria-expanded="!collapsedSections[section.key]"
                  @click="collapsedSections[section.key] = !collapsedSections[section.key]"
                >
                  <n-icon :component="ChevronDownOutline" :class="{ 'iform-section__chevron--collapsed': collapsedSections[section.key] }" />
                  {{ section.title }}
                </button>
                <span v-else>{{ section.title }}</span>
                <span v-if="section.hint" class="iform-section__hint">{{ section.hint }}</span>
              </div>
              <div v-show="!collapsedSections[section.key]" class="iform-card" v-for="form in section.forms" :key="form.id" data-sc-ui="app-card">
                <div class="iform-card__header">
                  <div class="iform-card__title">
                    <n-checkbox
                      :disabled="!iform.canBroadcast"
                      :checked="iform.selectedFormIds.includes(form.id)"
                      @update:checked="iform.toggleSelection(form.id)"
                    />
                    <div>
                      <strong>{{ form.name || (form.app ? '未命名应用' : '未命名控件') }}</strong>
                      <div class="iform-card__meta-row">
                        <p class="iform-card__meta">
                          {{ form.defaultWidth }} × {{ form.defaultHeight }} · 打开时{{ (form.defaultFloating ?? true) ? '浮窗' : '面板' }}{{ form.defaultCollapsed ? '（折叠）' : '' }}
                        </p>
                        <div class="iform-card__tags">
                          <template v-if="form.app">
                            <n-tag v-if="form.app.version" size="small" :bordered="false">v{{ form.app.version }}</n-tag>
                            <n-button v-if="updateById.get(form.app.worldAppId)?.lastError" size="tiny" secondary type="warning"
                              :title="updateById.get(form.app.worldAppId)?.lastError" :loading="retrying === form.app.worldAppId"
                              @click.stop="retryCheck(form.app.worldAppId)">检查失败，重试</n-button>
                            <n-tag v-else-if="updateById.get(form.app.worldAppId)?.hasUpdate && !updateById.get(form.app.worldAppId)?.compatible"
                              size="small" type="warning" :title="updateById.get(form.app.worldAppId)?.compatibilityReason">新版本不兼容</n-tag>
                            <n-button v-else-if="updateById.get(form.app.worldAppId)?.hasUpdate" size="tiny" type="warning" secondary
                              @click.stop="updates?.open(form.app.worldAppId)">
                              {{ releaseLabel(updateById.get(form.app.worldAppId)) }}
                            </n-button>
                            <n-tag
                              v-if="appStatus(form).label"
                              size="small"
                              :type="appStatus(form).type"
                              :bordered="false"
                              :title="appStatus(form).hint"
                            >
                              {{ appStatus(form).label }}
                            </n-tag>
                          </template>
                          <template v-else>
                            <n-tag v-if="form.templateMissing" size="small" type="error">模板不可用</n-tag>
                            <n-tag v-else-if="form.templateArchived" size="small" type="warning">模板已归档</n-tag>
                            <n-tag v-else-if="form.templateOrigin === 'builtin'" size="small" type="info">内置工具</n-tag>
                            <n-tag v-else-if="form.templateOrigin === 'platform'" size="small" type="info">平台模板</n-tag>
                            <n-tag v-else size="small">{{ form.url ? '网页' : 'HTML' }}</n-tag>
                            <n-tag v-if="form.worldShared && !form.sharedRef" size="small" type="success">已共享到世界</n-tag>
                            <n-tag v-if="form.sharedRef" size="small" type="warning">来自其他频道</n-tag>
                          </template>
                        </div>
                      </div>
                    </div>
                  </div>
                  <div class="iform-card__actions">
                    <n-button quaternary size="tiny" @click="iform.openPanel(form.id)">面板</n-button>
                    <n-button quaternary size="tiny" @click="openFloating(form.id)">浮窗</n-button>
                    <n-button quaternary size="tiny" :disabled="!iform.canBroadcast" @click="pushSingle(form)">推送</n-button>
                  </div>
                </div>
                <div class="iform-card__actions iform-card__actions--secondary">
                  <n-tooltip v-for="action in cardActions(form)" :key="action.key" trigger="hover">
                    <template #trigger>
                      <span class="iform-card__action-trigger">
                        <n-button
                          quaternary
                          size="tiny"
                          :type="action.key === 'delete' ? 'error' : 'default'"
                          :disabled="action.disabled"
                          :aria-label="action.label"
                          @click="handleCardAction(form, action.key)"
                        >
                          <template v-if="action.icon" #icon><n-icon :component="action.icon" /></template>
                          <template v-if="!action.icon">{{ action.text || action.label }}</template>
                        </n-button>
                      </span>
                    </template>
                    {{ action.label }}
                  </n-tooltip>
                </div>
                <div class="iform-card__body">
                  <div v-if="form.app && appStatus(form).hint" class="iform-card__field">{{ appStatus(form).hint }}</div>
                  <div v-else-if="!form.app && (form.mediaOptions?.autoPlay || form.mediaOptions?.autoUnmute)" class="iform-card__field">
                    <n-tag v-if="form.mediaOptions?.autoPlay" size="small" type="success">自动播放</n-tag>
                    <n-tag v-if="form.mediaOptions?.autoUnmute" size="small" type="success">自动解除静音</n-tag>
                  </div>
                </div>
              </div>
            </section>
          </template>
          <n-empty v-else description="当前频道还没有应用">
            <template v-if="canAddApps" #extra>
              <n-button size="small" type="primary" @click="addDialogVisible = true">添加应用</n-button>
            </template>
          </n-empty>
        </n-spin>
      </n-space>

      <n-modal v-model:show="formModalVisible" preset="dialog" :title="formModalTitle" :positive-text="editingForm ? '保存' : '创建'" negative-text="取消" @positive-click="handleSubmit" @negative-click="handleCancel">
        <n-form label-placement="left" label-width="96">
          <n-form-item label="名称" required>
            <n-input v-model:value="formModel.name" placeholder="示例：战斗地图" :maxlength="editingApp ? 100 : 64" />
          </n-form-item>
          <template v-if="!editingApp">
            <n-form-item label="URL">
              <n-input v-model:value="formModel.url" placeholder="https://example.com" :disabled="!!editingForm?.templateRef" />
            </n-form-item>
            <n-form-item label="嵌入代码">
              <n-space vertical size="small" style="width: 100%;">
                <input
                  ref="htmlFileInput"
                  type="file"
                  accept=".html,.htm,text/html"
                  hidden
                  @change="handleHtmlUpload"
                />
                <n-button size="small" secondary :disabled="!!editingForm?.templateRef" @click="triggerHtmlUpload">上传HTML文件</n-button>
                <n-input type="textarea" v-model:value="formModel.embedCode" placeholder="支持粘贴 HTML / iframe 代码（可含 script）" :rows="3" :disabled="!!editingForm?.templateRef" />
              </n-space>
            </n-form-item>
          </template>
          <n-form-item label="默认尺寸">
            <div class="iform-form__size">
              <n-input-number v-model:value="formModel.defaultWidth" :min="240" :max="1920" placeholder="宽" />
              <span>×</span>
              <n-input-number v-model:value="formModel.defaultHeight" :min="160" :max="1200" placeholder="高" />
            </div>
          </n-form-item>
          <n-form-item label="打开方式">
            <n-switch v-model:value="formModel.defaultFloating">
              <template #checked>浮窗</template>
              <template #unchecked>面板</template>
            </n-switch>
          </n-form-item>
          <n-form-item label="默认状态">
            <n-switch v-model:value="formModel.defaultCollapsed">
              <template #checked>折叠</template>
              <template #unchecked>展开</template>
            </n-switch>
          </n-form-item>
          <n-form-item label="浏览器弹出">
            <n-switch v-model:value="formModel.allowPopout">
              <template #checked>允许</template>
              <template #unchecked>禁止</template>
            </n-switch>
          </n-form-item>
          <template v-if="!editingApp">
          <n-form-item label="媒体优化">
            <n-switch v-model:value="formModel.mediaOptions.autoPlay">
              <template #checked>自动播放</template>
              <template #unchecked>手动播放</template>
            </n-switch>
            <n-switch v-model:value="formModel.mediaOptions.autoUnmute">
              <template #checked>自动解除静音</template>
              <template #unchecked>保持静音</template>
            </n-switch>
            <n-switch v-model:value="formModel.mediaOptions.allowAudio">
              <template #checked>允许音频</template>
              <template #unchecked>禁用音频</template>
            </n-switch>
            <n-switch v-model:value="formModel.mediaOptions.allowVideo">
              <template #checked>允许视频</template>
              <template #unchecked>禁用视频</template>
            </n-switch>
          </n-form-item>
          <n-form-item label="Embed API">
            <n-space vertical size="small">
              <n-switch v-model:value="formModel.bridgePolicy.enabled">
                <template #checked>启用</template>
                <template #unchecked>关闭</template>
              </n-switch>
              <n-input v-model:value="formModel.bridgePolicy.allowedOrigins" placeholder="允许来源，逗号分隔（可选）" :disabled="!formModel.bridgePolicy.enabled" />
              <n-input v-model:value="formModel.bridgePolicy.capabilities" placeholder="能力，逗号分隔（storage.read 等）" :disabled="!formModel.bridgePolicy.enabled" />
              <n-checkbox
                :checked="hasBridgeCapability('attachments.upload')"
                :disabled="!formModel.bridgePolicy.enabled"
                @update:checked="setImageUploadCapability"
              >
                上传图片附件（attachments.upload）
              </n-checkbox>
            </n-space>
          </n-form-item>
          </template>
          <div class="iform-form__presentation">
            <WebPresentationFields
              :model-value="formModel.presentation"
              :inherited="recommendedPresentation"
              scope-hint="频道成员共用"
              @update:model-value="updateSharedPresentation"
            />
            <n-checkbox :checked="!!formModel.presentation.panel" @update:checked="togglePanelPresentation">单独覆盖固定面板设置</n-checkbox>
            <WebPresentationFields
              v-if="formModel.presentation.panel"
              :model-value="formModel.presentation.panel"
              :inherited="panelPresentation"
              :fields="['background', 'bleedPercent', 'interaction']"
              :preset="false"
              scope-hint="固定面板"
              bleed-hint="越界画面在面板边缘处裁剪。"
              @update:model-value="formModel.presentation.panel = $event"
            />
          </div>
          <n-button v-if="editingForm?.templateRef" size="small" tertiary @click="resetTemplateOverrides">恢复模板默认</n-button>
        </n-form>
      </n-modal>

      <ChannelAppAddDialog
        v-model:show="addDialogVisible"
        :world-id="String(chat.currentWorldId || '')"
        :channel-id="iform.visibleChannelId || ''"
        :can-manage-channel="iform.canManage"
        :can-manage-world="!!chat.currentWorldId && iform.canManageWorldShared"
        @custom-widget="openFormModal()"
        @import-json="openImport"
      />

      <n-modal v-model:show="migrationModalVisible" preset="dialog" title="迁移/复制网页控件" positive-text="执行" negative-text="取消" @positive-click="handleMigration" @negative-click="() => (migrationModalVisible = false)">
        <n-form label-placement="left" label-width="72">
          <n-form-item label="目标频道" required>
            <n-select v-model:value="migrationTargets" multiple filterable :options="channelOptions" placeholder="选择一个或多个频道" />
          </n-form-item>
          <n-form-item label="模式" required>
            <n-radio-group v-model:value="migrationMode">
              <n-radio value="copy">复制</n-radio>
              <n-radio value="move">迁移</n-radio>
            </n-radio-group>
          </n-form-item>
          <n-form-item label="控件">
            <n-checkbox-group v-model:value="migrationFormIds">
              <n-space vertical>
                <n-checkbox value="@all">全部</n-checkbox>
                <n-checkbox v-for="form in widgetForms" :key="form.id" :value="form.id">{{ form.name || form.id }}</n-checkbox>
              </n-space>
            </n-checkbox-group>
          </n-form-item>
          <p class="iform-drawer__subtitle">应用不能复制或迁移，请在目标频道通过「添加应用」重新添加。</p>
        </n-form>
      </n-modal>
    </n-drawer-content>
  </n-drawer>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import { useWindowSize } from '@vueuse/core';
import { useIFormStore } from '@/stores/iform';
import { useChatStore } from '@/stores/chat';
import { useUtilsStore } from '@/stores/utils';
import { useMessage, useDialog } from 'naive-ui';
import { ChevronBackOutline, ChevronDownOutline, CodeSlashOutline, LinkOutline, OpenOutline } from '@vicons/ionicons5';
import type { ChannelIForm } from '@/types/iform';
import { copyTextWithFallback } from '@/utils/clipboard';
import { generateIFormEmbedLink } from '@/utils/iformEmbedLink';
import { resolvePublicLinkBase } from '@/utils/publicLinkBase';
import {
  generateInternalSurfaceLink,
  openInternalSurfaceLink,
  resolveInternalSurfaceLinkBase,
} from '@/utils/internalSurfaceLink';
import { readHtmlFile } from '@/utils/htmlFile';
import WebPresentationFields from '@/features/web-presentation/WebPresentationFields.vue';
import {
  editableIFormPresentation,
  normalizeChannelIFormPresentation,
  resolveWebPresentation,
  type ChannelIFormPresentation,
  type WebPresentation,
} from '@/features/web-presentation/webPresentation';
import { useFloatingWindowManagement } from './useFloatingWindowManagement';
import ChannelAppAddDialog from '@/features/channel-app/ChannelAppAddDialog.vue';
import ChannelAppUpdates from '@/features/channel-app/ChannelAppUpdates.vue';
import { managedRemoteApps, releaseLabel } from '@/features/channel-app/appUpdates';
import ChannelAppDeveloperGuide from '@/features/channel-app/ChannelAppDeveloperGuide.vue';
import {
  type WorldChannelApp,
  channelAppApi,
  channelAppErrorMessage,
  channelAppInstanceReadiness,
  channelAppReadinessMeta,
  CHANNEL_APP_SCOPE_HINT,
} from '@/features/channel-app/channelAppApi';

const iform = useIFormStore();
const chat = useChatStore();
const utils = useUtilsStore();
iform.bootstrap();
const developing = ref(false);
watch(() => [iform.drawerVisible, chat.currentWorldId, iform.visibleChannelId], () => {
  developing.value = false;
}, { flush: 'sync' });

const message = useMessage();
const dialog = useDialog();

const forms = computed(() => [...iform.currentForms]);
const floating = useFloatingWindowManagement();
const floatingTitle = (formId: string) => forms.value.find((form) => form.id === formId)?.name || '嵌入窗口';
const editFloating = (windowId: string) => {
  // 抽屉带有遮罩，先收起才能操作浮窗。
  iform.closeDrawer();
  floating.edit(windowId);
};
const updates = ref<InstanceType<typeof ChannelAppUpdates>>();
const updatesVisible = ref(false);
const remoteApps = ref<WorldChannelApp[]>([]);
const updateById = computed(() => new Map(remoteApps.value.map(app => [app.id, app.update])));
const retrying = ref('');
const retryCheck = async (id: string) => {
  const world = chat.currentWorldId;
  if (!world || retrying.value) return;
  retrying.value = id;
  try {
    const result = await channelAppApi.checkUpdates(world, { worldAppId: id });
    if (world !== chat.currentWorldId || !iform.drawerVisible || !appIds.value.has(id)) return;
    const info = result.items.find(item => item.id === id)?.update;
    if (result.failed) message.warning(info?.lastError || '检查失败，请稍后重试');
    else message.info(releaseLabel(info) || '当前已是最新版本');
    reloadUpdates.value++;
  } catch (error) {
    if (world === chat.currentWorldId && iform.drawerVisible) message.error(channelAppErrorMessage(error, '检查更新失败'));
  } finally {
    retrying.value = '';
  }
};
const appIds = computed(() => new Set(forms.value.flatMap(({ app }) =>
  app && app.worldId === chat.currentWorldId ? [app.worldAppId] : [])));
const reloadUpdates = ref(0);
watch(() => [iform.drawerVisible, iform.canManageWorldShared, chat.currentWorldId, iform.visibleChannelId,
  JSON.stringify([...appIds.value].sort()), reloadUpdates.value] as const, async ([visible, manage, worldId], _, onCleanup) => {
  remoteApps.value = [];
  if (!visible || !manage || !worldId || !appIds.value.size) return;
  let stale = false;
  onCleanup(() => { stale = true; });
  const select = (apps: WorldChannelApp[]) => managedRemoteApps(apps).filter(app => appIds.value.has(app.id));
  try {
    const apps = await channelAppApi.list(worldId);
    if (stale) return;
    remoteApps.value = select(apps);
    const checked = new Set<string>();
    for (const app of remoteApps.value) {
      if (stale) return;
      if (!app.autoCheckDue || !app.manifestUrl || checked.has(app.manifestUrl)) continue;
      checked.add(app.manifestUrl);
      try {
        const result = await channelAppApi.checkUpdates(worldId, { worldAppId: app.id });
        if (!stale) remoteApps.value = select(result.items);
      } catch {
        // A failed check must not prevent checks of other sources.
      }
    }
  } catch {
    // Background checks must not block opening or using the drawer.
  }
}, { immediate: true });

const refreshApps = async () => {
  reloadUpdates.value++;
  if (iform.currentChannelId) await iform.ensureForms(iform.currentChannelId, true);
};
const widgetForms = computed(() => forms.value.filter((form) => !form.app));
const collapsedSections = reactive<Record<string, boolean>>({});

// App instances and legacy widgets live side by side but follow different
// rules, so the list is grouped by what each item is.
const formSections = computed(() => [
  { key: 'channel-apps', title: '本频道应用', collapsible: false, hint: CHANNEL_APP_SCOPE_HINT.channel, forms: forms.value.filter((form) => form.app?.scope === 'channel') },
  { key: 'world-apps', title: '世界应用', collapsible: true, hint: '', forms: forms.value.filter((form) => form.app?.scope === 'world') },
  { key: 'widgets', title: '网页控件', collapsible: true, hint: '', forms: widgetForms.value },
].filter((section) => section.forms.length));

const canAddApps = computed(() => iform.canManage || (!!chat.currentWorldId && iform.canManageWorldShared));
const addDialogVisible = ref(false);

const appStatus = (form: ChannelIForm) => {
  if (!form.app) return { label: '', type: 'default' as const, hint: '' };
  const readiness = channelAppInstanceReadiness(form.app);
  const meta = channelAppReadinessMeta(readiness);
  if (readiness === 'ready') return { label: '', type: meta.type, hint: '' };
  if (readiness === 'pending') return { label: '已停用', type: meta.type, hint: '世界管理员已停用此应用，启用前无法打开。' };
  return { label: meta.label, type: meta.type, hint: meta.hint };
};

const cardActions = (form: ChannelIForm) => {
  const worldInstance = form.app?.scope === 'world';
  return [
    { key: 'edit', label: form.app ? '实例设置' : '编辑', icon: null, disabled: !canEditForm(form) },
    { key: 'copy-link', label: '复制外部链接', icon: LinkOutline, disabled: false },
    { key: 'popout', label: '在浏览器中弹出', icon: OpenOutline, disabled: form.allowPopout === false },
    { key: 'copy-embed', label: '复制嵌入链接', text: '嵌入', icon: null, disabled: false },
    {
      key: 'delete',
      label: worldInstance ? '移除（请在世界应用库操作）' : form.app ? '移除应用' : '删除控件',
      text: form.app ? '移除' : '删除',
      icon: null,
      disabled: worldInstance || !iform.canManage || !canDeleteForm(form),
    },
  ];
};

const handleCardAction = (form: ChannelIForm, key: string) => {
  switch (key) {
    case 'edit': openFormModal(form); break;
    case 'copy-link': void copyInternalLink(form); break;
    case 'popout': popoutInternalLink(form); break;
    case 'copy-embed': void copyEmbedLink(form); break;
    case 'delete': confirmDelete(form); break;
  }
};

const { width: viewportWidth } = useWindowSize();
const drawerWidth = computed(() => {
  if (!viewportWidth.value) return 420;
  return Math.min(480, viewportWidth.value < 640 ? viewportWidth.value : 420);
});
const isMobileLayout = computed(() => viewportWidth.value > 0 && viewportWidth.value < 640);

const formModalVisible = ref(false);
const editingForm = ref<ChannelIForm | null>(null);
const formModel = reactive({
  name: '',
  url: '',
  embedCode: '',
  defaultWidth: 640,
  defaultHeight: 360,
  defaultCollapsed: false,
  defaultFloating: true,
  allowPopout: true,
  presentation: {} as ChannelIFormPresentation,
  mediaOptions: {
    autoPlay: false,
    autoUnmute: false,
    autoExpand: false,
    allowAudio: true,
    allowVideo: true,
  },
  bridgePolicy: {
    enabled: false,
    allowedOrigins: '',
    capabilities: 'context.read,user.read,members.read,world.admins.read,characters.read,permissions.read,storage.read,storage.write,events.subscribe,events.publish,messages.send,characterCard.read,characterCard.write,attachments.upload',
  },
});

const migrationModalVisible = ref(false);
const migrationTargets = ref<string[]>([]);
const migrationMode = ref<'copy' | 'move'>('copy');
const migrationFormIds = ref<string[]>([]);
const importInput = ref<HTMLInputElement | null>(null);
const htmlFileInput = ref<HTMLInputElement | null>(null);

const hasBridgeCapability = (capability: string) => formModel.bridgePolicy.capabilities
  .split(',').map((item) => item.trim()).filter(Boolean).includes(capability);

const toggleBridgeCapability = (capability: string, enabled: boolean) => {
  const capabilities = new Set(formModel.bridgePolicy.capabilities.split(',').map((item) => item.trim()).filter(Boolean));
  if (enabled) capabilities.add(capability);
  else capabilities.delete(capability);
  formModel.bridgePolicy.capabilities = [...capabilities].join(',');
};

const setImageUploadCapability = (enabled: boolean) => toggleBridgeCapability('attachments.upload', enabled);

const channelOptions = computed(() => flattenChannels(chat.channelTree || [], chat.curChannel?.id));

function flattenChannels(tree: any[], excludeId?: string, depth = 0): Array<{ label: string; value: string }> {
  const result: Array<{ label: string; value: string }> = [];
  tree.forEach((node) => {
    if (!node?.id || node.id === excludeId) {
      return;
    }
    const indent = depth ? `${'· '.repeat(depth)}` : '';
    result.push({ label: `${indent}${node.name || node.id}`, value: node.id });
    if (node.children?.length) {
      result.push(...flattenChannels(node.children, excludeId, depth + 1));
    }
  });
  return result;
}

const resetFormModel = () => {
  editingForm.value = null;
  Object.assign(formModel, {
    name: '',
    url: '',
    embedCode: '',
    defaultWidth: 640,
    defaultHeight: 360,
    defaultCollapsed: false,
    defaultFloating: true,
    allowPopout: true,
    presentation: {},
    mediaOptions: {
      autoPlay: false,
      autoUnmute: false,
      autoExpand: false,
      allowAudio: true,
      allowVideo: true,
    },
    bridgePolicy: {
      enabled: false,
      allowedOrigins: '',
      capabilities: 'context.read,user.read,members.read,world.admins.read,characters.read,permissions.read,storage.read,storage.write,events.subscribe,events.publish,messages.send,characterCard.read,characterCard.write,attachments.upload',
    },
  });
};

const openFormModal = (form?: ChannelIForm) => {
  if (form ? !canEditForm(form) : !iform.canManage) {
    return;
  }
  if (form) {
    editingForm.value = form;
    Object.assign(formModel, {
      name: form.name,
      url: form.url || '',
      embedCode: form.embedCode || '',
      defaultWidth: form.defaultWidth || 640,
      defaultHeight: form.defaultHeight || 360,
      defaultCollapsed: !!form.defaultCollapsed,
      defaultFloating: form.defaultFloating ?? true,
      allowPopout: form.allowPopout !== false,
      presentation: editableIFormPresentation(form),
      mediaOptions: {
        autoPlay: !!form.mediaOptions?.autoPlay,
        autoUnmute: !!form.mediaOptions?.autoUnmute,
        autoExpand: !!form.mediaOptions?.autoExpand,
        allowAudio: form.mediaOptions?.allowAudio !== false,
        allowVideo: form.mediaOptions?.allowVideo !== false,
      },
      bridgePolicy: {
        enabled: !!form.bridgePolicy?.enabled,
        allowedOrigins: (form.bridgePolicy?.allowedOrigins || []).join(','),
        capabilities: (form.bridgePolicy?.capabilities || []).join(','),
      },
    });
  } else {
    resetFormModel();
  }
  formModalVisible.value = true;
};

const recommendedPresentation = computed(() => resolveWebPresentation(
  editingForm.value?.app?.presentation, editingForm.value?.templatePresentation,
));
const panelPresentation = computed(() => resolveWebPresentation(
  recommendedPresentation.value, formModel.presentation, editingForm.value?.templatePresentation?.panel,
));
const updateSharedPresentation = (value: WebPresentation) => {
  const panel = formModel.presentation.panel;
  formModel.presentation = panel ? { ...value, panel } : value;
};
const togglePanelPresentation = (enabled: boolean) => {
  const { panel: _panel, ...shared } = formModel.presentation;
  formModel.presentation = enabled ? { ...shared, panel: {} } : shared;
};

/** 只在有改动时提交；整体替换，空对象表示恢复默认。 */
const presentationPayload = (original?: ChannelIForm) => {
  const next = normalizeChannelIFormPresentation(formModel.presentation);
  return JSON.stringify(next) === JSON.stringify(editableIFormPresentation(original)) ? {} : { presentation: next };
};

const triggerHtmlUpload = () => {
  if (!htmlFileInput.value) return;
  htmlFileInput.value.value = '';
  htmlFileInput.value.click();
};

const handleHtmlUpload = async (event: Event) => {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = '';
  if (!file) return;
  try {
    formModel.embedCode = await readHtmlFile(file);
    message.success('HTML 文件已读取');
  } catch (error: any) {
    message.error(error?.message || '读取 HTML 文件失败');
  }
};

const editingApp = computed(() => editingForm.value?.app || null);
const formModalTitle = computed(() => {
  if (editingApp.value) return '应用实例设置';
  return editingForm.value ? '编辑控件' : '新增网页控件';
});

// App instances only carry display fields; their code and permissions come
// from the world app, so they never need a URL or HTML here.
const appInstancePayload = (original: ChannelIForm) => {
  const payload: Record<string, unknown> = {};
  if (formModel.name.trim() !== (original.name || '')) payload.name = formModel.name.trim();
  if (formModel.defaultWidth !== original.defaultWidth) payload.defaultWidth = formModel.defaultWidth;
  if (formModel.defaultHeight !== original.defaultHeight) payload.defaultHeight = formModel.defaultHeight;
  if (formModel.defaultCollapsed !== !!original.defaultCollapsed) payload.defaultCollapsed = formModel.defaultCollapsed;
  if (formModel.defaultFloating !== (original.defaultFloating ?? true)) payload.defaultFloating = formModel.defaultFloating;
  if (formModel.allowPopout !== (original.allowPopout !== false)) payload.allowPopout = formModel.allowPopout;
  return { ...payload, ...presentationPayload(original) };
};

const handleSubmit = async () => {
  if (!formModel.name.trim()) {
    message.warning('名称不能为空');
    return false;
  }
  if (!editingApp.value && !editingForm.value?.templateRef && !formModel.url.trim() && !formModel.embedCode.trim()) {
    message.warning('请至少填写 URL 或嵌入代码');
    return false;
  }
  try {
    if (editingForm.value && editingApp.value) {
      const payload = appInstancePayload(editingForm.value);
      if (Object.keys(payload).length) await iform.updateForm(editingForm.value.id, payload);
      message.success('实例设置已保存');
    } else if (editingForm.value) {
      const payload: Record<string, unknown> = {};
      if (editingForm.value.templateRef) {
        const original = editingForm.value;
        const mediaOptions = { ...formModel.mediaOptions };
        const originalMediaOptions = {
          autoPlay: !!original.mediaOptions?.autoPlay,
          autoUnmute: !!original.mediaOptions?.autoUnmute,
          autoExpand: !!original.mediaOptions?.autoExpand,
          allowAudio: original.mediaOptions?.allowAudio !== false,
          allowVideo: original.mediaOptions?.allowVideo !== false,
        };
        const bridgePolicy = normalizeBridgePolicyForm();
        const originalBridgePolicy = {
          enabled: !!original.bridgePolicy?.enabled,
          allowedOrigins: original.bridgePolicy?.allowedOrigins || [],
          capabilities: original.bridgePolicy?.capabilities || [],
        };
        if (formModel.name.trim() !== (original.name || '')) payload.name = formModel.name.trim();
        if (formModel.defaultWidth !== original.defaultWidth) payload.defaultWidth = formModel.defaultWidth;
        if (formModel.defaultHeight !== original.defaultHeight) payload.defaultHeight = formModel.defaultHeight;
        if (formModel.defaultCollapsed !== !!original.defaultCollapsed) payload.defaultCollapsed = formModel.defaultCollapsed;
        if (formModel.defaultFloating !== (original.defaultFloating ?? true)) payload.defaultFloating = formModel.defaultFloating;
        if (formModel.allowPopout !== original.allowPopout) payload.allowPopout = formModel.allowPopout;
        if (JSON.stringify(mediaOptions) !== JSON.stringify(originalMediaOptions)) payload.mediaOptions = mediaOptions;
        if (JSON.stringify(bridgePolicy) !== JSON.stringify(originalBridgePolicy)) payload.bridgePolicy = bridgePolicy;
      } else {
        payload.name = formModel.name.trim();
        payload.defaultWidth = formModel.defaultWidth;
        payload.defaultHeight = formModel.defaultHeight;
        payload.defaultCollapsed = formModel.defaultCollapsed;
        payload.defaultFloating = formModel.defaultFloating;
        payload.allowPopout = formModel.allowPopout;
        payload.mediaOptions = formModel.mediaOptions;
        payload.bridgePolicy = normalizeBridgePolicyForm();
        payload.url = formModel.url.trim();
        payload.embedCode = formModel.embedCode.trim();
      }
      Object.assign(payload, presentationPayload(editingForm.value));
      await iform.updateForm(editingForm.value.id, payload);
      message.success('控件已更新');
    } else {
      await iform.createForm({
        name: formModel.name.trim(),
        url: formModel.url.trim(),
        embedCode: formModel.embedCode.trim(),
        defaultWidth: formModel.defaultWidth,
        defaultHeight: formModel.defaultHeight,
        defaultCollapsed: formModel.defaultCollapsed,
        defaultFloating: formModel.defaultFloating,
        allowPopout: formModel.allowPopout,
        mediaOptions: formModel.mediaOptions,
        bridgePolicy: normalizeBridgePolicyForm(),
        ...presentationPayload(),
      });
      message.success('控件已创建');
    }
    formModalVisible.value = false;
    resetFormModel();
    return true;
  } catch (error: any) {
    message.error(error?.response?.data?.message || error?.message || '保存失败');
    return false;
  }
};

const normalizeBridgePolicyForm = () => ({
  enabled: !!formModel.bridgePolicy.enabled,
  allowedOrigins: formModel.bridgePolicy.allowedOrigins.split(',').map((item) => item.trim()).filter(Boolean),
  capabilities: formModel.bridgePolicy.capabilities.split(',').map((item) => item.trim()).filter(Boolean),
});

const handleCancel = () => {
  resetFormModel();
  return true;
};

const confirmDelete = (form: ChannelIForm) => {
  if (!iform.canManage || !canDeleteForm(form)) {
    return;
  }
  const app = form.app;
  if (app) {
    // Goes through the app API so the running backend instance stops too.
    dialog.warning({
      title: '移除应用',
      content: `将从本频道移除「${form.name || app.name || app.appId}」，并永久删除它在本频道保存的全部应用数据，无法恢复。世界应用本身与其他频道不受影响，之后可重新添加。`,
      positiveText: '移除并删除数据',
      negativeText: '取消',
      async onPositiveClick() {
        try {
          await channelAppApi.deleteInstance(app.worldId, app.worldAppId, app.instanceId);
          await iform.ensureForms(iform.visibleChannelId || '', true);
          iform.closeInstancesByFormId(form.id, iform.visibleChannelId || '');
          message.success('已移除');
        } catch (error) {
          message.error(channelAppErrorMessage(error, '移除失败'));
        }
      },
    });
    return;
  }
  dialog.warning({
    title: '删除控件',
    content: `确认删除「${form.name || form.id}」？该操作不可撤销。`,
    positiveText: '删除',
    negativeText: '取消',
    async onPositiveClick() {
      try {
        await iform.deleteForm(form.id);
        message.success('已删除');
      } catch (error: any) {
        message.error(error?.response?.data?.message || '删除失败');
      }
    },
  });
};

const openFloating = (formId: string) => {
  if (!formId) {
    return;
  }
  const windowId = iform.createWindowId(formId);
  iform.openFloating(formId, { windowId });
};

const copyEmbedLink = async (form: ChannelIForm) => {
  const worldId = chat.currentWorldId;
  const channelId = chat.curChannel?.id;
  if (!worldId || !channelId || !form?.id) {
    message.warning('无法生成嵌入链接');
    return;
  }
  const link = generateIFormEmbedLink(
    {
      worldId,
      channelId: form.sourceChannelId || form.channelId || channelId,
      formId: form.id,
      width: form.defaultWidth,
      height: form.defaultHeight,
    },
    { base: resolvePublicLinkBase(utils.config) },
  );
  const copied = await copyTextWithFallback(link);
  if (copied) {
    message.success('嵌入链接已复制');
  } else {
    message.error('复制失败');
  }
};

const getInternalLink = (form: ChannelIForm) => {
  const worldId = String(chat.currentWorldId || '').trim();
  const channelId = String(iform.visibleChannelId || chat.curChannel?.id || '').trim();
  if (!worldId || !channelId || !form?.id) {
    message.warning('无法生成外部链接');
    return null;
  }
  return generateInternalSurfaceLink({
    type: 'iform',
    id: form.id,
    worldId,
    channelId,
  }, { base: resolveInternalSurfaceLinkBase(utils.config) });
};

const popoutInternalLink = (form: ChannelIForm) => {
  const link = getInternalLink(form);
  if (!link) return;
  const opened = openInternalSurfaceLink(link, {
    width: form.defaultWidth,
    height: form.defaultHeight,
  });
  if (!opened) {
    message.error('弹出失败，请允许浏览器弹窗');
  }
};

const copyInternalLink = async (form: ChannelIForm) => {
  const link = getInternalLink(form);
  if (!link) return;
  const copied = await copyTextWithFallback(link);
  copied ? message.success('外部链接已复制') : message.error('复制失败');
};

const pushSingle = async (form: ChannelIForm) => {
  if (!iform.canBroadcast) {
    return;
  }
  try {
    await iform.pushStates([
      {
        formId: form.id,
        width: form.defaultWidth,
        height: form.defaultHeight,
        collapsed: !!form.defaultCollapsed,
        floating: form.defaultFloating ?? true,
      },
    ], { force: true });
    message.success('已推送到频道');
  } catch (error: any) {
    message.error(error?.response?.data?.message || '推送失败');
  }
};

const pushSelected = async () => {
  if (!iform.canBroadcast || !iform.selectedFormIds.length) {
    return;
  }
  const states = forms.value
    .filter((form) => iform.selectedFormIds.includes(form.id))
    .map((form) => ({
      formId: form.id,
      width: form.defaultWidth,
      height: form.defaultHeight,
      collapsed: !!form.defaultCollapsed,
      floating: form.defaultFloating ?? true,
    }));
  if (!states.length) {
    message.warning('未选择有效控件');
    return;
  }
  try {
    await iform.pushStates(states, { force: true });
    message.success('已推送选中控件');
  } catch (error: any) {
    message.error(error?.response?.data?.message || '推送失败');
  }
};

const canEditForm = (form: ChannelIForm) => form.app?.scope === 'world'
  ? iform.canManageWorldShared
  : iform.canManage && !iform.isReadonlyForm(form);

const canDeleteForm = (form: ChannelIForm) => !form.sharedRef && !iform.isReadonlyForm(form);

const toggleWorldShareSelected = async () => {
  if (!iform.canManageWorldShared) {
    return;
  }
  const formIds = iform.selectedWorldShareEligibleForms.map((form) => form.id);
  if (!formIds.length) {
    message.warning('未选择可共享控件');
    return;
  }
  const enabled = !iform.selectedWorldShareAllShared;
  try {
    await iform.toggleWorldShare(formIds, enabled);
    message.success(enabled ? '已推送到世界' : '已取消世界共享');
  } catch (error: any) {
    message.error(error?.response?.data?.message || error?.message || '世界共享切换失败');
  }
};

const refresh = async () => {
  reloadUpdates.value++;
  if (!iform.currentChannelId) {
    return;
  }
  await iform.ensureForms(iform.currentChannelId, true);
  message.success('已刷新控件列表');
};

const resetTemplateOverrides = async () => {
  if (!editingForm.value?.templateRef) return;
  try {
    await iform.updateForm(editingForm.value.id, { templateOverrides: null });
    message.success('已恢复模板默认');
    formModalVisible.value = false;
    resetFormModel();
  } catch (error: any) {
    message.error(error?.response?.data?.message || '恢复失败');
  }
};

const exportForms = () => {
  // App instances are reinstalled from the world app, never exported as iForms.
  const skippedApps = forms.value.length - widgetForms.value.length;
  const items = widgetForms.value.map((form) => form.templateRef
    ? { mode: 'reference', templateRef: form.templateRef, overrides: form.templateOverrides || {}, local: { orderIndex: form.orderIndex } }
    : { mode: 'standalone', config: {
      name: form.name, url: form.url || '', embedCode: form.embedCode || '', defaultWidth: form.defaultWidth,
      defaultHeight: form.defaultHeight, defaultCollapsed: form.defaultCollapsed, defaultFloating: form.defaultFloating,
      allowPopout: form.allowPopout, mediaOptions: form.mediaOptions, bridgePolicy: form.bridgePolicy,
      ...(form.presentation ? { presentation: form.presentation } : {}),
    } });
  const blob = new Blob([JSON.stringify({ schemaVersion: 1, type: 'sealchat-channel-iforms', items }, null, 2)], { type: 'application/json' });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = 'sealchat-channel-iforms.json';
  anchor.click();
  URL.revokeObjectURL(url);
  message.info(skippedApps
    ? `已导出 ${items.length} 个网页控件；${skippedApps} 个应用未包含（应用需重新添加，数据不随 JSON 导出）`
    : `已导出 ${items.length} 个网页控件`);
};

const openImport = () => importInput.value?.click();

const handleImportFile = async (event: Event) => {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = '';
  if (!file) return;
  try {
    const bundle = JSON.parse(await file.text());
    if (bundle?.schemaVersion !== 1 || bundle?.type !== 'sealchat-channel-iforms' || !Array.isArray(bundle.items)) {
      throw new Error('导入文件格式无效');
    }
    let success = 0;
    const failures: string[] = [];
    for (const [index, item] of bundle.items.entries()) {
      try {
        if (item?.mode === 'reference' && typeof item.templateRef === 'string') {
          await iform.createForm({ templateRef: item.templateRef, templateOverrides: item.overrides || {}, orderIndex: item.local?.orderIndex || 0, name: '' });
        } else if (item?.mode === 'standalone' && item.config) {
          await iform.createForm(item.config);
        } else {
          throw new Error('项目模式无效');
        }
        success += 1;
      } catch (error: any) {
        failures.push(`${index + 1}: ${error?.response?.data?.message || error?.message || '失败'}`);
      }
    }
    await iform.ensureForms(iform.visibleChannelId || '', true);
    message.info(`导入完成：成功 ${success}，失败 ${failures.length}${failures.length ? `（${failures.join('；')}）` : ''}`);
  } catch (error: any) {
    message.error(error?.message || '导入失败');
  }
};

const handleMigration = async () => {
  try {
    const targets = migrationTargets.value.slice();
    // "全部" must not reach app instances, which the backend refuses to copy.
    const selected = migrationFormIds.value.includes('@all')
      ? widgetForms.value.filter((form) => !form.sharedRef).map((form) => form.id)
      : migrationFormIds.value;
    if (!selected.length) {
      message.warning('没有可迁移的网页控件');
      return false;
    }
    await iform.migrateForms(targets, selected, migrationMode.value);
    message.success('迁移任务已提交');
    migrationModalVisible.value = false;
    migrationTargets.value = [];
    migrationFormIds.value = [];
  } catch (error: any) {
    message.error(error?.response?.data?.message || '迁移失败');
    return false;
  }
  return true;
};
</script>

<style scoped>
.iform-drawer :deep(.n-drawer-body) {
  background: var(--sc-bg-elevated, #0f172a);
  color: var(--sc-text-primary, #e2e8f0);
}

.iform-drawer__title {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.iform-drawer__header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  margin-bottom: 1rem;
}

.iform-drawer__subtitle {
  margin: 0;
  font-size: 0.9rem;
  color: var(--sc-text-secondary, rgba(226, 232, 240, 0.8));
}

.iform-drawer__badges {
  display: flex;
  gap: 0.35rem;
  margin-top: 0.35rem;
}

.iform-toolbar {
  display: flex;
  gap: 0.5rem;
  flex-wrap: wrap;
}

.iform-card {
  padding: 0.75rem 0;
  color: var(--iform-card-text, var(--sc-text-primary, #0f172a));
}

.iform-card strong {
  color: inherit;
  overflow-wrap: anywhere;
}

.iform-card__header {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 0.75rem;
  align-items: start;
}

.iform-card__title {
  display: flex;
  align-items: flex-start;
  gap: 0.75rem;
  min-width: 0;
}

.iform-card__title > div {
  min-width: 0;
}

.iform-card__title :deep(.n-checkbox) {
  flex-shrink: 0;
  margin-top: 0.15rem;
}

.iform-card__meta {
  margin: 0;
  font-size: 0.8rem;
  color: var(--sc-text-secondary, rgba(100, 116, 139, 0.9));
}

.iform-card__meta-row {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.35rem;
  margin-top: 0.15rem;
}

.iform-card__tags {
  display: flex;
  gap: 0.35rem;
  flex-wrap: wrap;
}

.iform-card__actions {
  display: flex;
  gap: 0.35rem;
  flex-wrap: nowrap;
  align-items: center;
}

.iform-card__actions--secondary {
  justify-content: flex-end;
  margin-top: 0.5rem;
}

.iform-card__action-trigger {
  display: inline-flex;
}

.iform-card__body {
  margin-top: 0.75rem;
  font-size: 0.85rem;
  color: var(--sc-text-secondary, rgba(100, 116, 139, 0.95));
}

.iform-card__field {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 0.35rem;
}

.iform-form__size {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
  align-items: center;
  gap: 0.35rem;
  width: 100%;
}

.iform-form__size > .n-input-number {
  min-width: 0;
}

.iform-form__presentation {
  display: flex;
  flex-direction: column;
  gap: 12px;
  margin-bottom: 16px;
}

.iform-floating-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;
  padding: 4px 0;
}

.iform-floating-row__name {
  flex: 1 1 8rem;
  min-width: 0;
  overflow: hidden;
  font-size: 0.85rem;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.iform-section + .iform-section {
  margin-top: 1rem;
}

.iform-section__title {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0.5rem;
  margin-bottom: 0.5rem;
  font-size: 0.85rem;
  font-weight: 600;
  color: var(--sc-text-primary, #0f172a);
}

.iform-section__hint {
  font-size: 0.75rem;
  font-weight: 400;
  color: var(--sc-text-secondary, rgba(100, 116, 139, 0.9));
}

.iform-section__toggle {
  display: flex;
  align-items: center;
  gap: 0.35rem;
  padding: 0;
  border: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  cursor: pointer;
}

.iform-section__toggle:focus-visible {
  outline: 2px solid currentColor;
  outline-offset: 3px;
}

.iform-section__chevron--collapsed {
  transform: rotate(-90deg);
}
</style>
