<script setup lang="tsx">
import { resolveAttachmentUrl } from '@/composables/useAttachmentResolver';
import { useUtilsStore } from '@/stores/utils';
import type { ServerConfig } from '@/types';
import { normalizePageDescription, PAGE_DESCRIPTION_MAX_LENGTH } from '@/utils/pageDescription';
import { uploadImageAttachment } from '@/views/chat/composables/useAttachmentUploader';
import { cloneDeep } from 'lodash-es';
import { useMessage } from 'naive-ui';
import { computed, nextTick } from 'vue';
import { onMounted, ref, watch } from 'vue';
import { api } from '@/stores/_config';

const model = ref<ServerConfig>({
  serveAt: ':3212',
  domain: '127.0.0.1:3212',
  registerOpen: true,
  registerInviteCode: '',
  // VisitorOpen: true,
  webUrl: '/',
  pageTitle: '海豹尬聊 SealChat',
  pageDescription: '',
  faviconAttachmentId: '',
  qos: { enabled: false, bandwidthMbps: 10 },
  chatHistoryPersistentDays: 0,
  messageSortBasis: 'typing_start',
  imageSizeLimit: 2 * 1024,
  imageCompress: true,
  imageCompressQuality: 85,
  builtInSealBotEnable: true,
  theaterActivationCode: '',
  emailNotification: { enabled: false },
  audio: { allowWorldAudioWorkbench: false, allowWorldAudioS3DirectRead: false, allowNonAdminCreateWorld: true, userQuotaMB: 150 },
  statusPage: { adminOnly: false },
})

const utils = useUtilsStore();
const message = useMessage()
const modified = ref(false);
const statusPagePublicAccess = computed({
  get: () => !model.value.statusPage?.adminOnly,
  set: (value: boolean) => {
    model.value.statusPage = { ...model.value.statusPage, adminOnly: !value };
  },
});
const serveAtHelp = '选择监听地址并设置端口，保存后需重启；0.0.0.0 对外开放，127.0.0.1 仅本机；IPv6 可填 :: 或 ::1，保存时自动补全中括号。';
const baseServeAtHostOptions = [
  { label: '仅本机 (127.0.0.1)', value: '127.0.0.1' },
  { label: '所有网卡 (0.0.0.0)', value: '0.0.0.0' },
  { label: '仅本机 (::1)', value: '::1' },
  { label: '所有网卡 (::)', value: '::' },
];
const serveAtHost = ref('0.0.0.0');
const serveAtPort = ref<number | null>(3212);
const serveAtSyncing = ref(false);
const serveAtHostOptions = computed(() => {
  const options = [...baseServeAtHostOptions];
  if (!options.some((item) => item.value === serveAtHost.value)) {
    options.push({
      label: `当前配置 (${serveAtHost.value})`,
      value: serveAtHost.value,
    });
  }
  return options;
});

const normalizePort = (value: number | null) => {
  if (value === null || Number.isNaN(value)) return null;
  return Math.min(65535, Math.max(1, Math.trunc(value)));
};

const stripHostBrackets = (value: string) => {
  const trimmed = value.trim();
  if (trimmed.startsWith('[')) {
    const end = trimmed.indexOf(']');
    if (end >= 0) {
      return trimmed.slice(1, end);
    }
  }
  return trimmed;
};

const normalizeHostForServeAt = (value: string) => {
  const trimmed = stripHostBrackets(value);
  if (!trimmed) return '';
  if (trimmed.includes(':')) {
    return `[${trimmed}]`;
  }
  return trimmed;
};

const parseServeAt = (value: string) => {
  const trimmed = (value || '').trim();
  let host = '0.0.0.0';
  let port = 3212;
  if (!trimmed) return { host, port };
  if (trimmed.startsWith('[')) {
    const end = trimmed.indexOf(']');
    if (end >= 0) {
      const hostPart = trimmed.slice(1, end).trim();
      if (hostPart) host = hostPart;
      const rest = trimmed.slice(end + 1).trim();
      if (rest.startsWith(':')) {
        const parsedPort = Number.parseInt(rest.slice(1), 10);
        if (!Number.isNaN(parsedPort)) {
          port = parsedPort;
        }
      }
      return { host, port };
    }
  }
  if (trimmed.startsWith(':') && trimmed.indexOf(':', 1) === -1) {
    const parsedPort = Number.parseInt(trimmed.slice(1), 10);
    if (!Number.isNaN(parsedPort)) {
      port = parsedPort;
    }
    return { host, port };
  }
  const colonCount = (trimmed.match(/:/g) || []).length;
  if (colonCount >= 2) {
    const lastColonIndex = trimmed.lastIndexOf(':');
    const hostPart = trimmed.slice(0, lastColonIndex).trim();
    const portPart = trimmed.slice(lastColonIndex + 1).trim();
    if (hostPart && !hostPart.endsWith(':') && /^\d+$/.test(portPart)) {
      const parsedPort = Number.parseInt(portPart, 10);
      if (!Number.isNaN(parsedPort)) {
        port = parsedPort;
        host = hostPart;
        return { host, port };
      }
    }
    return { host: trimmed, port };
  }
  const lastColonIndex = trimmed.lastIndexOf(':');
  if (lastColonIndex >= 0) {
    const hostPart = trimmed.slice(0, lastColonIndex).trim();
    const portPart = trimmed.slice(lastColonIndex + 1).trim();
    if (hostPart) host = hostPart;
    const parsedPort = Number.parseInt(portPart, 10);
    if (!Number.isNaN(parsedPort)) {
      port = parsedPort;
    }
    return { host, port };
  }
  return { host: trimmed, port };
};

watch(
  () => model.value.serveAt,
  (value) => {
    const parsed = parseServeAt(value);
    serveAtSyncing.value = true;
    serveAtHost.value = parsed.host;
    serveAtPort.value = parsed.port;
    nextTick(() => {
      serveAtSyncing.value = false;
    });
  },
  { immediate: true },
);

watch([serveAtHost, serveAtPort], ([host, port]) => {
  if (serveAtSyncing.value) return;
  const normalizedPort = normalizePort(port);
  if (!normalizedPort) return;
  const normalizedHost = normalizeHostForServeAt(host || '0.0.0.0');
  const next = normalizedHost ? `${normalizedHost}:${normalizedPort}` : `:${normalizedPort}`;
  if (next !== model.value.serveAt) {
    model.value.serveAt = next;
  }
});

const ensureAudioConfigDefaults = () => {
  if (!model.value.audio) {
    model.value.audio = { allowWorldAudioWorkbench: false, allowWorldAudioS3DirectRead: false, allowNonAdminCreateWorld: true, userQuotaMB: 150 };
    return;
  }
  if (model.value.audio.allowWorldAudioS3DirectRead === undefined) {
    model.value.audio.allowWorldAudioS3DirectRead = false;
  }
  if (model.value.audio.allowNonAdminCreateWorld === undefined) {
    model.value.audio.allowNonAdminCreateWorld = true;
  }
  if (!model.value.audio.userQuotaMB || model.value.audio.userQuotaMB <= 0) {
    model.value.audio.userQuotaMB = 150;
  }
};

const ensurePerformanceProfilerDefaults = () => {
  if (!model.value.performanceProfiler) {
    model.value.performanceProfiler = {
      enabled: false,
      outputDir: './data/perf',
      lightSampleIntervalSec: 15,
      snapshotIntervalSec: 300,
      cpuProfileDurationSec: 300,
      retentionDays: 3,
    };
    return;
  }
  model.value.performanceProfiler.enabled = model.value.performanceProfiler.enabled ?? false;
  model.value.performanceProfiler.outputDir = model.value.performanceProfiler.outputDir || './data/perf';
  model.value.performanceProfiler.lightSampleIntervalSec = Math.max(5, Math.trunc(model.value.performanceProfiler.lightSampleIntervalSec || 15));
  model.value.performanceProfiler.snapshotIntervalSec = Math.max(30, Math.trunc(model.value.performanceProfiler.snapshotIntervalSec || 300));
  model.value.performanceProfiler.cpuProfileDurationSec = Math.max(10, Math.trunc(model.value.performanceProfiler.cpuProfileDurationSec || 300));
  model.value.performanceProfiler.retentionDays = Math.max(1, Math.trunc(model.value.performanceProfiler.retentionDays || 3));
};

onMounted(async () => {
  const resp = await utils.configGet();
  model.value = cloneDeep(resp.data);
  model.value.qos ??= { enabled: false, bandwidthMbps: 10 };
  ensureAudioConfigDefaults();
  ensurePerformanceProfilerDefaults();
  if (model.value.messageSortBasis !== 'send_time' && model.value.messageSortBasis !== 'typing_start') {
    model.value.messageSortBasis = 'typing_start';
  }
  nextTick(() => {
    modified.value = false;
  })
})

watch(model, (v) => {
  modified.value = true;
}, { deep: true })

const applyBasicSettingsToPayload = (payload: ServerConfig) => {
  payload.serveAt = model.value.serveAt;
  payload.domain = model.value.domain;
  payload.registerOpen = model.value.registerOpen;
  payload.registerInviteCode = (model.value.registerInviteCode || '').trim();
  payload.webUrl = model.value.webUrl;
  payload.pageTitle = model.value.pageTitle;
  payload.pageDescription = normalizePageDescription(model.value.pageDescription);
  payload.faviconAttachmentId = (model.value.faviconAttachmentId || '').trim();
  payload.qos = cloneDeep(model.value.qos);
  payload.chatHistoryPersistentDays = model.value.chatHistoryPersistentDays;
  payload.messageSortBasis = model.value.messageSortBasis;
  payload.imageSizeLimit = model.value.imageSizeLimit;
  payload.imageCompress = model.value.imageCompress;
  payload.imageCompressQuality = model.value.imageCompressQuality;
  payload.builtInSealBotEnable = model.value.builtInSealBotEnable;
  payload.theaterActivationCode = (model.value.theaterActivationCode || '').trim();
  payload.keywordMaxLength = model.value.keywordMaxLength;
  payload.emailNotification = {
    ...(payload.emailNotification || {}),
    ...(model.value.emailNotification || {}),
    enabled: model.value.emailNotification?.enabled ?? false,
  };
  payload.statusPage = {
    adminOnly: !!model.value.statusPage?.adminOnly,
  };
  payload.audio = {
    ...(payload.audio || {}),
    ...(model.value.audio || {}),
    allowWorldAudioWorkbench: model.value.audio?.allowWorldAudioWorkbench ?? false,
    allowWorldAudioS3DirectRead: model.value.audio?.allowWorldAudioS3DirectRead ?? false,
    allowNonAdminCreateWorld: model.value.audio?.allowNonAdminCreateWorld ?? true,
    userQuotaMB: Math.max(1, Math.trunc(model.value.audio?.userQuotaMB ?? 150)),
  };
  payload.performanceProfiler = {
    ...(payload.performanceProfiler || {}),
    ...(model.value.performanceProfiler || {}),
    enabled: model.value.performanceProfiler?.enabled ?? false,
    outputDir: (model.value.performanceProfiler?.outputDir || './data/perf').trim() || './data/perf',
    lightSampleIntervalSec: Math.max(5, Math.trunc(model.value.performanceProfiler?.lightSampleIntervalSec ?? 15)),
    snapshotIntervalSec: Math.max(30, Math.trunc(model.value.performanceProfiler?.snapshotIntervalSec ?? 300)),
    cpuProfileDurationSec: Math.max(10, Math.trunc(model.value.performanceProfiler?.cpuProfileDurationSec ?? 300)),
    retentionDays: Math.max(1, Math.trunc(model.value.performanceProfiler?.retentionDays ?? 3)),
  };
}

const save = async () => {
  if (!model.value.qos?.bandwidthMbps) {
    message.error('请填写服务器出口带宽');
    return;
  }
  try {
    const resp = await utils.configGet();
    const payload = cloneDeep(resp.data as ServerConfig);
    applyBasicSettingsToPayload(payload);
    await utils.configSet(payload);
    model.value = cloneDeep(payload);
    if (model.value.messageSortBasis !== 'send_time' && model.value.messageSortBasis !== 'typing_start') {
      model.value.messageSortBasis = 'typing_start';
    }
    ensureAudioConfigDefaults();
    ensurePerformanceProfilerDefaults();
    modified.value = false;
    message.success('保存成功');
  } catch (error) {
    message.error('失败:' + (error as any)?.response?.data?.message || '未知原因')
  }
}

defineExpose({
  save,
  isModified: () => modified.value,
})

const publicAddressLinks = computed(() => {
  const webUrl = (model.value.webUrl || '/').trim()
  const suffix = !webUrl || webUrl === '/' ? '/' : (webUrl.startsWith('/') ? webUrl : `/${webUrl}`)
  return (model.value.domain || '')
    .split(';')
    .map((domain) => domain.trim())
    .filter(Boolean)
    .map((domain) => {
      const base = domain.replace(/\/+$/, '')
      return {
        label: `${base}${suffix}`,
        href: `${/^https?:\/\//i.test(base) ? base : `//${base}`}${suffix}`,
      }
    })
})

const link = computed(() => {
  if (!publicAddressLinks.value.length) {
    return <span class="text-sm">多个公开地址请使用 ; 分隔</span>
  }
  return <div class="text-sm font-bold flex flex-col gap-1">
    <span>地址（多个公开地址请使用 ; 分隔）</span>
    {publicAddressLinks.value.map((item) => (
      <a
        key={item.href}
        target="_blank"
        rel="noopener noreferrer"
        href={item.href}
        class="text-blue-500 dark:text-blue-400 hover:underline"
      >
        {item.label}
      </a>
    ))}
  </div>
})

const feedbackAdminShow = ref(false)
const feedbackWeburlShow = ref(false)
const faviconUploading = ref(false)
const faviconFileInputRef = ref<HTMLInputElement | null>(null)

const faviconAttachmentId = computed({
  get: () => (model.value.faviconAttachmentId || '').trim().replace(/^id:/, ''),
  set: (value: string) => {
    model.value.faviconAttachmentId = value.trim().replace(/^id:/, '')
  },
})

const faviconPreviewUrl = computed(() => {
  const id = faviconAttachmentId.value
  if (!id) {
    return '/favicon.ico?v=default'
  }
  return resolveAttachmentUrl(`id:${id}`)
})

const triggerFaviconUpload = () => {
  faviconFileInputRef.value?.click()
}

const clearFavicon = () => {
  faviconAttachmentId.value = ''
}

const handleFaviconFileChange = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input?.files?.[0]
  if (!file) return
  input.value = ''

  if (file.type && !file.type.startsWith('image/')) {
    message.error('请上传图片文件')
    return
  }

  const sizeLimit = utils.fileSizeLimit
  if (file.size > sizeLimit) {
    const limitMB = (sizeLimit / 1024 / 1024).toFixed(1)
    message.error(`文件大小超过限制（最大 ${limitMB} MB）`)
    return
  }

  faviconUploading.value = true
  try {
    const result = await uploadImageAttachment(file, {
      channelId: null,
      skipCompression: true,
    })
    faviconAttachmentId.value = (result.attachmentId || '').replace(/^id:/, '')
    message.success('网页图标上传成功')
  } catch (error: any) {
    message.error(error?.message || '上传失败')
  } finally {
    faviconUploading.value = false
  }
}

// SMTP test state
const smtpTestEmail = ref('')
const smtpTestLoading = ref(false)
const sendSmtpTestEmail = async () => {
  if (!smtpTestEmail.value || !smtpTestEmail.value.includes('@')) {
    message.error('请填写有效的邮箱地址')
    return
  }
  smtpTestLoading.value = true
  try {
    const resp = await api.post('/api/v1/admin/email-test', { email: smtpTestEmail.value })
    message.success(resp.data?.message || '测试邮件已发送')
  } catch (error: any) {
    message.error(error?.response?.data?.message || '发送失败')
  } finally {
    smtpTestLoading.value = false
  }
}

</script>

<template>
  <div class="admin-settings-scroll overflow-y-auto pr-2" style="max-height: 61vh;  margin-top: 0;">
    <n-form label-placement="left" label-width="120">
      <n-form-item label="服务地址" :feedback="serveAtHelp">
        <div class="flex gap-2 items-center w-full">
          <n-select
            v-model:value="serveAtHost"
            :options="serveAtHostOptions"
            placeholder="选择监听地址"
            style="max-width: 240px;"
          />
          <span class="text-gray-500">:</span>
          <n-input-number
            v-model:value="serveAtPort"
            :min="1"
            :max="65535"
            :precision="0"
            placeholder="端口"
            style="max-width: 140px;"
          />
        </div>
      </n-form-item>
      <n-form-item label="可访问地址">
        <template #feedback><component v-if="feedbackAdminShow" :is="() => link" /></template>
        <n-input
          v-model:value="model.domain"
          placeholder="多个公开地址请使用 ; 分隔，例如 https://a.example;https://b.example"
          @focus="feedbackAdminShow = true"
          @blur="feedbackAdminShow = false"
        />
      </n-form-item>
      <n-form-item label="开放注册">
        <div class="flex gap-3 items-center w-full">
          <n-switch v-model:value="model.registerOpen" />
          <n-input
            v-model:value="model.registerInviteCode"
            type="password"
            show-password-on="click"
            placeholder="邀请码，留空则不需要"
            style="max-width: 280px;"
          />
          <span class="text-xs text-gray-500">填写后，新用户注册前需先验证邀请码。</span>
        </div>
      </n-form-item>
      <!-- <n-form-item label="开放游客">
              <n-switch v-model:value="model.VisitorOpen" disabled />
            </n-form-item> -->
      <n-form-item label="子路径设置" :feedback="feedbackWeburlShow ? '慎重填写，重启后生效' : ''">
        <n-input v-model:value="model.webUrl" @focus="feedbackWeburlShow = true" @blur="feedbackWeburlShow = false" />
      </n-form-item>
      <n-form-item label="网页标题" feedback="留空将回退至「海豹尬聊 SealChat」">
        <n-input v-model:value="model.pageTitle" />
      </n-form-item>
      <n-form-item label="网页简介" feedback="保存后显示在登录页标题下方，最多 60 字">
        <n-input
          v-model:value="model.pageDescription"
          :maxlength="PAGE_DESCRIPTION_MAX_LENGTH"
          show-count
          placeholder="留空则不显示"
        />
      </n-form-item>
      <n-form-item label="网页图标" feedback="建议使用 64x64 或 128x128 的正方形 PNG/ICO。">
        <div class="flex items-center gap-3 flex-wrap">
          <div class="favicon-preview-grid">
            <img :src="faviconPreviewUrl" alt="favicon preview" class="favicon-preview-image" />
          </div>
          <input ref="faviconFileInputRef" type="file" accept="image/*,.ico" class="hidden" @change="handleFaviconFileChange" />
          <n-button :loading="faviconUploading" @click="triggerFaviconUpload">上传图标</n-button>
          <n-button quaternary :disabled="!faviconAttachmentId" @click="clearFavicon">恢复默认</n-button>
          <span class="text-xs text-gray-500">{{ faviconAttachmentId ? `附件ID: ${faviconAttachmentId}` : '当前使用默认图标' }}</span>
        </div>
      </n-form-item>
      <n-form-item v-if="model.qos" label="聊天优先限流" feedback="填写服务器出口带宽，系统将在高负载时优先处理聊天流量。">
        <div class="flex items-center gap-3 flex-wrap">
          <n-switch v-model:value="model.qos.enabled" aria-label="聊天优先限流" />
          <n-input-number v-model:value="model.qos.bandwidthMbps" :disabled="!model.qos.enabled"
            :min="1" :max="100000" :precision="0" :clearable="false" placeholder="出口带宽" aria-label="出口带宽">
            <template #suffix>Mbps</template>
          </n-input-number>
        </div>
      </n-form-item>
      <n-form-item label="可翻阅聊天记录">
        <n-input-number v-model:value="model.chatHistoryPersistentDays" type="number">
          <template #suffix>天</template>
        </n-input-number>
      </n-form-item>
      <n-form-item
        label="默认消息排序"
        feedback="适用于私聊和跟随平台的世界。各世界可单独设置，仅影响新消息。"
      >
        <n-radio-group v-model:value="model.messageSortBasis" name="messageSortBasis" aria-label="默认消息排序">
          <n-radio-button value="typing_start">开始输入时间</n-radio-button>
          <n-radio-button value="send_time">发送时间</n-radio-button>
        </n-radio-group>
      </n-form-item>
      <n-form-item label="图片大小上限">
        <n-input-number v-model:value="model.imageSizeLimit" type="number">
          <template #suffix>KB</template>
        </n-input-number>
      </n-form-item>
      <n-form-item label="图片上传前压缩">
        <n-switch v-model:value="model.imageCompress" />
      </n-form-item>
      <n-form-item label="压缩质量 (1-100)">
        <n-input-number v-model:value="model.imageCompressQuality" :min="1" :max="100"
          :disabled="!model.imageCompress" />
      </n-form-item>
      <n-form-item label="启用内置小海豹">
        <n-switch v-model:value="model.builtInSealBotEnable" />
      </n-form-item>
      <n-form-item label="小剧场激活码" feedback="留空不限制；填写后，每个世界首次进入小剧场需验证一次。">
        <n-input v-model:value="model.theaterActivationCode" type="password" show-password-on="click" placeholder="留空不限制" />
      </n-form-item>
      <n-form-item v-if="model.audio" label="允许世界管理员使用音频工作台" feedback="开启后世界主/管理员可上传和管理世界级音频">
        <n-switch v-model:value="model.audio.allowWorldAudioWorkbench" />
      </n-form-item>
      <n-form-item
        v-if="model.audio"
        label="允许世界管理员开启音频S3直读模式"
        feedback="仅在上项开启后生效；开启后世界管理员可在音频素材库切换 S3 模式"
      >
        <n-switch
          v-model:value="model.audio.allowWorldAudioS3DirectRead"
          :disabled="!model.audio.allowWorldAudioWorkbench"
        />
      </n-form-item>
      <n-form-item
        v-if="model.audio"
        label="默认每用户音频容量上限 (MB)"
        feedback="仅对普通用户生效；平台管理员默认无上限，除非在音频素材管理中单独设置覆盖值"
      >
        <n-input-number v-model:value="model.audio.userQuotaMB" :min="1" :precision="0" />
      </n-form-item>
      <n-form-item v-if="model.audio" label="允许非平台管理员创建新世界" feedback="关闭后仅平台管理员可创建世界">
        <n-switch v-model:value="model.audio.allowNonAdminCreateWorld" />
      </n-form-item>
      <n-form-item label="允许非平台管理员查看状态监测" feedback="关闭后仅平台管理员可查看平台状态监测">
        <n-switch v-model:value="statusPagePublicAccess" />
      </n-form-item>
      <n-form-item v-if="model.emailNotification" label="启用邮件提醒" feedback="允许用户配置未读消息邮件提醒（需配置 SMTP）">
        <n-switch v-model:value="model.emailNotification.enabled" />
      </n-form-item>
      <n-collapse class="settings-collapse" :default-expanded-names="[]">
        <n-collapse-item title="性能检测" name="performance-profiler">
          <template v-if="model.performanceProfiler">
            <n-form-item
              label="启用性能检测"
              feedback="默认关闭。开启后执行轻量采样、定期 pprof 快照，并把结果写入本地文件。"
            >
              <n-switch v-model:value="model.performanceProfiler.enabled" />
            </n-form-item>
            <n-form-item
              label="输出目录"
              feedback="性能检测文件只写本地，不进入数据库。关闭时不会预创建目录。"
            >
              <n-input v-model:value="model.performanceProfiler.outputDir" placeholder="./data/perf" />
            </n-form-item>
            <n-form-item label="轻量采样间隔" feedback="建议 15-60 秒，影响 current.json 与 samples-*.jsonl 的更新频率。">
              <n-input-number v-model:value="model.performanceProfiler.lightSampleIntervalSec" :min="5" :precision="0">
                <template #suffix>秒</template>
              </n-input-number>
            </n-form-item>
            <n-form-item label="快照间隔" feedback="建议 300 秒以上；会抓 heap、allocs、goroutine，并在未录制连续 CPU 时抓一次短 CPU 快照。">
              <n-input-number v-model:value="model.performanceProfiler.snapshotIntervalSec" :min="30" :precision="0">
                <template #suffix>秒</template>
              </n-input-number>
            </n-form-item>
            <n-form-item label="默认 CPU 录制时长" feedback="状态页点击“开始连续录制”时默认使用此时长，可临时覆盖。">
              <n-input-number v-model:value="model.performanceProfiler.cpuProfileDurationSec" :min="10" :precision="0">
                <template #suffix>秒</template>
              </n-input-number>
            </n-form-item>
            <n-form-item label="保留天数" feedback="超过保留期的样本、快照和会话文件会被自动清理。">
              <n-input-number v-model:value="model.performanceProfiler.retentionDays" :min="1" :precision="0">
                <template #suffix>天</template>
              </n-input-number>
            </n-form-item>
          </template>
        </n-collapse-item>
      </n-collapse>
      <n-form-item label="测试 SMTP" feedback="发送测试邮件以验证 SMTP 配置是否正确">
        <div class="flex gap-2 items-center w-full">
          <n-input v-model:value="smtpTestEmail" placeholder="输入测试邮箱" style="max-width: 240px;" />
          <n-button :loading="smtpTestLoading" @click="sendSmtpTestEmail">发送测试</n-button>
        </div>
      </n-form-item>
      <n-form-item label="术语最大字数" feedback="单条术语内容的最大字符数（100-10000）">
        <n-input-number v-model:value="model.keywordMaxLength" :min="100" :max="10000" />
      </n-form-item>

    </n-form>
  </div>
</template>

<style scoped>
.favicon-preview-grid {
  width: 2rem;
  height: 2rem;
  padding: 0.25rem;
  border: 1px solid rgb(212 212 216);
  border-radius: 0.375rem;
  background-color: #f8fafc;
  background-image:
    linear-gradient(45deg, #d4d4d8 25%, transparent 25%),
    linear-gradient(-45deg, #d4d4d8 25%, transparent 25%),
    linear-gradient(45deg, transparent 75%, #d4d4d8 75%),
    linear-gradient(-45deg, transparent 75%, #d4d4d8 75%);
  background-position: 0 0, 0 0.25rem, 0.25rem -0.25rem, -0.25rem 0;
  background-size: 0.5rem 0.5rem;
}

.favicon-preview-image {
  width: 100%;
  height: 100%;
  object-fit: contain;
  display: block;
}

.settings-collapse {
  margin: 0.5rem 0 0.25rem;
}

.admin-settings-scroll {
  overflow-x: hidden;
  overflow-y: scroll;
  scrollbar-gutter: stable;
}
</style>
