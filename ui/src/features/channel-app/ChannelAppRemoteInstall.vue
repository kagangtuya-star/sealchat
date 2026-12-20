<template>
  <div class="channel-app-remote">
    <p class="channel-app-remote__hint">
      粘贴应用的发布清单链接（<code>sealchat-app.json</code>）、GitHub 仓库 / Release 链接，或直接的 ZIP 包链接。
    </p>
    <div class="channel-app-remote__input-row">
      <n-input
        v-model:value="urlInput"
        size="small"
        clearable
        :disabled="previewing || installing"
        placeholder="https://github.com/owner/repo/releases/latest/download/sealchat-app.json"
        @keyup.enter="handlePreview"
      />
      <n-button
        size="small"
        type="primary"
        secondary
        :loading="previewing"
        :disabled="installing || !urlInput.trim()"
        @click="handlePreview"
      >
        解析链接
      </n-button>
    </div>

    <div class="channel-app-remote__options">
      <n-checkbox v-model:checked="useMirror" :disabled="previewing || installing">
        使用 GitHub 镜像加速（失败自动回退直连）
      </n-checkbox>
    </div>

    <n-alert v-if="errorText" type="error" :bordered="false" class="channel-app-remote__alert">
      {{ errorText }}
    </n-alert>

    <div v-if="preview" class="channel-app-remote__card">
      <div class="channel-app-remote__head">
        <div class="channel-app-remote__title-row">
          <strong>{{ preview.name || preview.id || '远程应用包' }}</strong>
          <n-tag v-if="preview.version" size="small" :bordered="false" type="info">
            v{{ preview.version.replace(/^v/i, '') }}
          </n-tag>
          <n-tag v-if="preview.prerelease" size="small" :bordered="false" type="warning">预发布</n-tag>
          <n-tag v-if="preview.resolvedKind === 'direct-zip'" size="small" :bordered="false" type="warning">直接 ZIP</n-tag>
          <n-tag v-if="preview.usedMirror" size="small" :bordered="false" type="success">镜像加速</n-tag>
        </div>
        <div class="channel-app-remote__meta">
          <span v-if="preview.id">ID：<code>{{ preview.id }}</code></span>
          <span v-if="preview.size"> · 大小：{{ formatBytes(preview.size) }}</span>
          <span v-if="preview.runtime?.hasBackend"> · 含服务端后台</span>
          <span v-if="preview.marketplace?.authors?.length">
            · 作者：{{ preview.marketplace.authors.map((a) => a.name).join('、') }}
          </span>
        </div>
        <p v-if="preview.summary || preview.description" class="channel-app-remote__desc">
          {{ preview.summary || preview.description }}
        </p>
        <div v-if="preview.marketplace?.tags?.length" class="channel-app-remote__tags">
          <n-tag v-for="tag in preview.marketplace.tags.slice(0, 8)" :key="tag" size="tiny" :bordered="false">
            {{ tag }}
          </n-tag>
        </div>
      </div>

      <n-alert v-if="!preview.compatible" type="error" :bordered="false">
        不兼容当前 SealChat 版本：{{ preview.compatibilityReason || '请先升级 SealChat' }}
      </n-alert>

      <n-alert v-if="preview.existingId" type="info" :bordered="false">
        <template v-if="mode === 'world'">
          本世界已安装「{{ preview.existingName || preview.id }}」
          <template v-if="preview.existingVersion">（当前 v{{ preview.existingVersion.replace(/^v/i, '') }}）</template>。
          确认后将直接更新代码，保留全部实例、配置和数据；新增权限仍需手动审核。
        </template>
        <template v-else>
          平台模板中已存在同 ID 应用「{{ preview.existingName || preview.id }}」
          <template v-if="preview.existingVersion">（当前 v{{ preview.existingVersion.replace(/^v/i, '') }}）</template>。
          确认后将更新该平台模板的代码，所有跟随它的世界会自动切换到新版本。
        </template>
      </n-alert>

      <n-alert v-for="(warn, idx) in preview.warnings || []" :key="idx" type="warning" :bordered="false">
        {{ warn }}
      </n-alert>

      <div v-if="allCapabilities.length" class="channel-app-remote__section">
        <div class="channel-app-remote__label">声明的能力（预览，实际以包内 manifest.json 为准）</div>
        <div class="channel-app-remote__tags">
          <n-tag v-for="cap in allCapabilities" :key="cap" size="small" :bordered="false">
            {{ channelAppCapabilityLabel(cap) }}
          </n-tag>
        </div>
      </div>

      <div v-if="preview.changelog" class="channel-app-remote__section">
        <div class="channel-app-remote__label">
          更新日志
          <a v-if="preview.releaseUrl" :href="preview.releaseUrl" target="_blank" rel="noopener noreferrer" class="channel-app-remote__link">
            查看 Release ↗
          </a>
        </div>
        <pre class="channel-app-remote__changelog">{{ preview.changelog }}</pre>
      </div>
    </div>

    <div class="channel-app-remote__footer">
      <n-button size="small" :disabled="previewing || installing" @click="emit('cancel')">
        {{ cancelText }}
      </n-button>
      <n-button
        size="small"
        type="primary"
        :loading="installing"
        :disabled="!canSubmit"
        @click="handleSubmit"
      >
        {{ submitLabel }}
      </n-button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue';
import {
  channelAppApi,
  channelAppCapabilityLabel,
  channelAppErrorMessage,
  platformAppTemplateApi,
  type ChannelAppRemotePreview,
  type WorldChannelApp,
} from './channelAppApi';

const props = withDefaults(defineProps<{
  mode: 'world' | 'platform';
  worldId?: string;
  initialUrl?: string;
  cancelText?: string;
}>(), {
  initialUrl: '',
  cancelText: '返回',
});

const emit = defineEmits<{
  (event: 'cancel'): void;
  (event: 'installed-world', payload: { app: WorldChannelApp; updated: boolean }): void;
  (event: 'installed-platform', payload: { appId: string; version?: string; updated: boolean }): void;
}>();

const urlInput = ref(props.initialUrl || '');
const useMirror = ref(true);
const previewing = ref(false);
const installing = ref(false);
const errorText = ref('');
const preview = ref<ChannelAppRemotePreview | null>(null);

const allCapabilities = computed(() => {
  const runtime = preview.value?.runtime;
  if (!runtime) return [];
  return [...new Set([...(runtime.frontendCapabilities || []), ...(runtime.backendCapabilities || [])])];
});

const canSubmit = computed(() => {
  if (previewing.value || installing.value) return false;
  if (!preview.value) return false;
  return preview.value.compatible !== false;
});

const submitLabel = computed(() => {
  if (!preview.value) return '下载并安装';
  if (preview.value.existingId) {
    return preview.value.version ? `下载并更新到 v${preview.value.version.replace(/^v/i, '')}` : '下载并更新';
  }
  return '下载并安装';
});

const formatBytes = (bytes: number) => {
  if (!bytes || bytes <= 0) return '';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
};

const handlePreview = async () => {
  const raw = urlInput.value.trim();
  if (!raw || previewing.value || installing.value) return;
  errorText.value = '';
  preview.value = null;
  previewing.value = true;
  try {
    if (props.mode === 'world') {
      if (!props.worldId) throw new Error('缺少世界 ID');
      preview.value = await channelAppApi.previewRemote(props.worldId, raw, useMirror.value);
    } else {
      preview.value = await platformAppTemplateApi.previewRemote(raw, useMirror.value);
    }
  } catch (error) {
    errorText.value = channelAppErrorMessage(error, '解析应用链接失败');
  } finally {
    previewing.value = false;
  }
};

const handleSubmit = async () => {
  if (!preview.value || !canSubmit.value) return;
  errorText.value = '';
  installing.value = true;
  const { inputUrl, id, version, sha256, existingId } = preview.value;
  const source = {
    remoteUrl: inputUrl,
    useMirror: useMirror.value,
    expected: id && version ? { id, version, sha256 } : undefined,
  };
  try {
    if (props.mode === 'world') {
      if (!props.worldId) throw new Error('缺少世界 ID');
      const app = existingId
        ? await channelAppApi.updateFromUrl(props.worldId, existingId, source)
        : await channelAppApi.importFromUrl(props.worldId, source);
      emit('installed-world', { app, updated: !!existingId });
    } else {
      const resp = existingId
        ? await platformAppTemplateApi.updateFromUrl(existingId, source)
        : await platformAppTemplateApi.createFromUrl(source);
      emit('installed-platform', { appId: resp.appId, version: resp.version, updated: !!existingId });
    }
  } catch (error) {
    errorText.value = channelAppErrorMessage(error, '下载并安装应用失败');
  } finally {
    installing.value = false;
  }
};
</script>

<style scoped>
.channel-app-remote {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.channel-app-remote__hint {
  margin: 0;
  font-size: 12px;
  color: var(--sc-text-secondary);
}
.channel-app-remote__input-row {
  display: flex;
  gap: 8px;
  align-items: center;
}
.channel-app-remote__options {
  display: flex;
  align-items: center;
  gap: 12px;
}
.channel-app-remote__alert {
  margin: 0;
}
.channel-app-remote__card {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px;
  border: 1px solid var(--sc-border-mute);
  border-radius: 10px;
  background: var(--sc-bg-surface);
}
.channel-app-remote__head {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.channel-app-remote__title-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.channel-app-remote__meta {
  font-size: 12px;
  color: var(--sc-text-secondary);
}
.channel-app-remote__desc {
  margin: 4px 0 0;
  font-size: 13px;
}
.channel-app-remote__section {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.channel-app-remote__label {
  font-size: 12px;
  font-weight: 600;
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.channel-app-remote__link {
  font-weight: 400;
  font-size: 12px;
  text-decoration: none;
  color: var(--primary-color, #18a058);
}
.channel-app-remote__tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.channel-app-remote__changelog {
  margin: 0;
  padding: 8px 10px;
  max-height: 160px;
  overflow: auto;
  font-size: 12px;
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-word;
  border-radius: 6px;
  background: var(--sc-bg-elevated, rgba(128, 128, 128, 0.08));
}
.channel-app-remote__footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 4px;
}
</style>
