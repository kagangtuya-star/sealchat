<script lang="tsx" setup>
import { useAIStore } from '@/stores/ai';
import { useUserStore } from '@/stores/user';
import { useUtilsStore } from '@/stores/utils';
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch, withDefaults } from 'vue';
import { useMediaQuery } from '@vueuse/core';
import Avatar from '@/components/avatar.vue'
import AvatarEditor from '@/components/AvatarEditor.vue'
import PersonalAPIKeys from './PersonalAPIKeys.vue'
import { api, urlBase } from '@/stores/_config';
import { NIcon, useMessage } from 'naive-ui';
import { useI18n } from 'vue-i18n'
import router from '@/router';
import type { AIRunSource, ServerConfig, UserAIFeatureBinding, UserAIProviderProfile } from '@/types';
import { useCapWidget } from '@/composables/useCapWidget';
import { Refresh } from '@vicons/tabler';
import { isAxiosError } from 'axios';

declare global {
  interface Window {
    turnstile?: {
      render: (container: HTMLElement | string, options: Record<string, any>) => string;
      reset: (widgetId?: string) => void;
      remove: (widgetId?: string) => void;
    };
  }
}

let turnstileScriptPromise: Promise<void> | null = null;

const { t } = useI18n()

const user = useUserStore();
const utils = useUtilsStore();
const aiStore = useAIStore();
const message = useMessage()

const props = withDefaults(defineProps<{
  openAISettingsOnMount?: boolean
}>(), {
  openAISettingsOnMount: false,
})

const model = ref({
  nickname: '',
  brief: '',
})

const savedProfile = ref<{ nick: string; brief: string } | null>(null)
const profileSaving = ref(false)
const profileClosing = ref(false)
const profileSaveError = ref('')
const profileDirty = computed(() => savedProfile.value !== null && (
  model.value.nickname !== savedProfile.value.nick || model.value.brief !== savedProfile.value.brief
))
let profileSaveTimer: ReturnType<typeof setTimeout> | null = null
let profileSavePromise: Promise<boolean> | null = null
let profileUserId = ''
let profileDisposed = false

// Avatar editing state
const avatarFile = ref<File | null>(null);
const showEditor = ref(false);
const inputFileRef = ref<HTMLInputElement>()

// Email binding state
const CAPTCHA_SCENE = 'signup';
const config = ref<ServerConfig | null>(utils.config);
const emailAuthEnabled = computed(() => config.value?.emailAuth?.enabled ?? false);
const captchaMode = computed(() => config.value?.captcha?.signup?.mode ?? config.value?.captcha?.mode ?? 'off');
const showEmailBind = ref(false);
const emailBindForm = ref({ email: '', code: '' });
const emailBindSubmitting = ref(false);
const emailCodeSending = ref(false);
const emailCodeCountdown = ref(0);
let emailCodeTimer: ReturnType<typeof setInterval> | null = null;
const lastEmailForCode = ref('');
type UserProfileTab = 'profile' | 'ai' | 'mcp'

const activeTab = ref<UserProfileTab>('profile');
const bodyScrollRef = ref<HTMLElement | null>(null);
const isCompactViewport = useMediaQuery('(max-width: 640px)');
const aiSettingsLoaded = ref(false);
const aiSettingsSaving = ref(false);
const aiSettingsSource = ref<AIRunSource>('platform');
const aiProfileDrafts = ref<UserAIProviderProfile[]>([]);
const aiFeatureBindingDrafts = ref<Record<string, UserAIFeatureBinding>>({});
const aiProfileRefreshing = ref<Record<string, boolean>>({});

const AI_FEATURE_OPTIONS = [
  { key: 'polish', label: '润色' },
  { key: 'battle_summary', label: '战报总结' },
  { key: 'log_proofread', label: 'LOG 综合校对' },
];

// Captcha state
const captchaId = ref('');
const captchaInput = ref('');
const captchaImageSeed = ref(0);
const captchaLoading = ref(false);
const captchaError = ref('');
const captchaVerified = ref(false);
const turnstileToken = ref('');
const turnstileContainer = ref<HTMLDivElement | null>(null);
const turnstileWidgetId = ref<string | null>(null);
const turnstileError = ref('');
const turnstileLoading = ref(false);
const {
  container: capContainer,
  token: capToken,
  error: capError,
  loading: capLoading,
  render: renderCapWidget,
  reset: resetCapWidget,
  destroy: destroyCapWidget,
} = useCapWidget(CAPTCHA_SCENE);

const captchaImageUrl = computed(() => {
  if (!captchaId.value) return '';
  return `${urlBase}/api/v1/captcha/${captchaId.value}.png?scene=${CAPTCHA_SCENE}&ts=${captchaImageSeed.value}`;
});

const emailPattern = /^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$/;
const shouldForceCaptchaRetry = (errMsg: string) => {
  if (!errMsg) {
    return false;
  }
  return ['请完成验证码验证', '请完成人机验证', '人机验证失败', '验证码错误', '验证码验证失败'].some((keyword) => errMsg.includes(keyword));
};

onMounted(async () => {
  try {
    const info = await user.infoUpdate();
    if (profileDisposed) return;
    profileUserId = info.id;
    model.value.nickname = info.nick;
    model.value.brief = info.brief;
    savedProfile.value = { nick: info.nick, brief: info.brief };
  } catch {
    profileSaveError.value = '个人信息加载失败，请关闭后重试';
    return;
  }
  aiSettingsSource.value = aiStore.currentSource;

  try {
    const resp = await utils.configGet();
    config.value = resp.data;
  } catch (err) {
    console.error('Failed to load config:', err);
  }

  if (props.openAISettingsOnMount) {
    await openAISettings()
  }
})

watch(
  () => props.openAISettingsOnMount,
  (value) => {
    if (value) {
      void openAISettings()
    }
  },
)

watch(activeTab, (tab) => {
  if (tab === 'ai' && !aiSettingsLoaded.value) {
    void loadAISettings()
  }
  void nextTick(() => {
    if (bodyScrollRef.value) {
      bodyScrollRef.value.scrollTop = 0
    }
  })
})

const selectFile = async function () {
  let input = inputFileRef.value
  if (input) {
    input.value = ''
  }
  inputFileRef.value?.click()
}

const onFileChange = async (e: any) => {
  let files = e.target.files || e.dataTransfer.files
  if (!files.length) return
  const file = files[0]
  if (file.size > utils.fileSizeLimit) {
    const limitMB = (utils.fileSizeLimit / 1024 / 1024).toFixed(1)
    message.error(`文件大小超过限制（最大 ${limitMB} MB）`)
    return
  }
  avatarFile.value = file
  showEditor.value = true
}

const handleEditorSave = async (file: File) => {
  const userId = user.info.id
  try {
    const formData = new FormData();
    formData.append('file', file, file.name);

    const resp = await api.post('/api/v1/upload', formData, {
      headers: {
        Authorization: `${user.token}`,
        ChannelId: 'user-avatar',
      },
    });

    if (profileDisposed || user.info.id !== userId) return
    if (resp.status === 200) {
      const attachmentId = resp.data?.ids?.[0];
      if (!attachmentId) {
        message.error('上传失败，未返回附件ID');
        return;
      }
      message.success('头像修改成功!')
      user.info.avatar = `id:${attachmentId}`
    } else {
      message.error('上传失败，请重新尝试')
      console.error('上传失败！', resp);
    }
  } catch (error) {
    if (profileDisposed || user.info.id !== userId) return
    const detail = isAxiosError<{ message?: string }>(error) ? error.response?.data?.message : ''
    message.error(detail || '头像保存失败，请重试')
    console.error('上传出错！', error);
  } finally {
    showEditor.value = false
    avatarFile.value = null
  }
}

const handleEditorCancel = () => {
  showEditor.value = false
  avatarFile.value = null
}

const emit = defineEmits(['close'])

const cancelProfileSave = () => {
  if (profileSaveTimer !== null) {
    clearTimeout(profileSaveTimer)
    profileSaveTimer = null
  }
}

const persistProfile = async (): Promise<boolean> => {
  cancelProfileSave()
  // Manual saves and debounce callbacks share one in-flight request.
  while (profileSavePromise) await profileSavePromise
  if (profileDisposed || !savedProfile.value || user.info.id !== profileUserId) return false
  if (!profileDirty.value) return true

  const snapshot = { nick: model.value.nickname, brief: model.value.brief }
  if (!snapshot.nick.trim() || /\s/.test(snapshot.nick)) {
    profileSaveError.value = !snapshot.nick.trim() ? '昵称不能为空' : '昵称中间不能存在空格'
    return false
  }

  profileSaving.value = true
  profileSaveError.value = ''
  profileSavePromise = (async () => {
    try {
      const resp = await user.changeInfo(snapshot)
      // This endpoint also returns HTTP 200 for some validation failures.
      if (!resp.data?.user) throw new Error(resp.data?.message || '个人信息保存失败')
      if (profileDisposed || user.info.id !== profileUserId) return false
      savedProfile.value = snapshot
      user.info.nick = snapshot.nick
      user.info.brief = snapshot.brief
      return true
    } catch (error) {
      if (!profileDisposed && user.info.id === profileUserId) {
        const detail = isAxiosError<{ message?: string }>(error) ? error.response?.data?.message : ''
        profileSaveError.value = '保存失败：' + (detail || (error instanceof Error ? error.message : String(error)))
      }
      return false
    } finally {
      profileSaving.value = false
      profileSavePromise = null
    }
  })()
  return profileSavePromise
}

watch([() => model.value.nickname, () => model.value.brief], () => {
  cancelProfileSave()
  profileSaveError.value = ''
  // A revert must also follow an older in-flight save before it is considered clean.
  if ((!profileDirty.value && !profileSaving.value) || profileDisposed) return
  profileSaveTimer = setTimeout(() => {
    profileSaveTimer = null
    void persistProfile()
  }, 800)
})

const save = async (notify = true) => {
  if (profileClosing.value) return
  profileClosing.value = true
  try {
    if (!await persistProfile()) {
      if (profileSaveError.value) {
        activeTab.value = 'profile'
        message.error(profileSaveError.value)
      }
      return
    }
    if (profileDisposed) return
    if (notify) message.success('修改成功')
    emit('close')
  } finally {
    profileClosing.value = false
  }
}

const closeProfile = async () => {
  if (!savedProfile.value || !profileDirty.value) {
    emit('close')
    return
  }
  await save(false)
}

const passwordChange = () => {
  router.push({ name: 'user-password-reset' })
}

const createAIProfileDraft = (): UserAIProviderProfile => ({
  id: `user-ai-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`,
  name: '',
  enabled: true,
  baseUrl: 'https://api.deepseek.com/v1',
  apiKey: '',
  models: ['deepseek-v4-flash'],
  selectedModel: 'deepseek-v4-flash',
  hasApiKey: false,
})

const cloneAIProfile = (profile: UserAIProviderProfile): UserAIProviderProfile => ({
  id: String(profile.id || '').trim(),
  name: String(profile.name || '').trim(),
  enabled: profile.enabled !== false,
  baseUrl: String(profile.baseUrl || '').trim(),
  apiKey: profile.apiKey || '',
  models: Array.isArray(profile.models) ? profile.models.map((item) => String(item || '').trim()).filter(Boolean) : [],
  selectedModel: String(profile.selectedModel || '').trim(),
  hasApiKey: profile.hasApiKey === true,
})

const formatModelsInput = (profile: UserAIProviderProfile) => (Array.isArray(profile.models) ? profile.models.join(', ') : '')

const profileModelOptions = (profile: UserAIProviderProfile) => {
  const seen = new Set<string>()
  return (Array.isArray(profile.models) ? profile.models : [])
    .map((item) => String(item || '').trim())
    .filter((item) => {
      if (!item || seen.has(item)) return false
      seen.add(item)
      return true
    })
    .map((item) => ({ label: item, value: item }))
}

const aiFeatureModelOptions = computed(() => {
  const options: { label: string; value: string }[] = []
  aiProfileDrafts.value
    .filter((profile) => profile.enabled)
    .forEach((profile) => {
      const providerName = String(profile.name || profile.id || 'Provider').trim()
      const seen = new Set<string>()
      ;(Array.isArray(profile.models) ? profile.models : [])
        .map((item) => String(item || '').trim())
        .filter((item) => {
          if (!item || seen.has(item)) return false
          seen.add(item)
          return true
        })
        .forEach((modelName) => {
          options.push({
            label: `${providerName} / ${modelName}`,
            value: `${profile.id}::${modelName}`,
          })
        })
    })
  return options
})

const bindingValue = (featureKey: string) => {
  const binding = aiFeatureBindingDrafts.value[featureKey]
  if (!binding?.providerId || !binding?.model) return undefined
  return `${binding.providerId}::${binding.model}`
}

const updateFeatureBinding = (featureKey: string, value: string | null) => {
  const raw = String(value || '').trim()
  const separator = raw.indexOf('::')
  if (!raw || separator <= 0) {
    const next = { ...aiFeatureBindingDrafts.value }
    delete next[featureKey]
    aiFeatureBindingDrafts.value = next
    return
  }
  aiFeatureBindingDrafts.value = {
    ...aiFeatureBindingDrafts.value,
    [featureKey]: {
      providerId: raw.slice(0, separator),
      model: raw.slice(separator + 2),
    },
  }
}

const updateProfileModels = (profile: UserAIProviderProfile, value: string) => {
  profile.models = value
    .split(',')
    .map((item) => item.trim())
    .filter(Boolean)
  if (!String(profile.selectedModel || '').trim() && profile.models.length > 0) {
    profile.selectedModel = profile.models[0]
  }
}

const updateProfileSelectedModel = (profile: UserAIProviderProfile, value: string) => {
  profile.selectedModel = String(value || '').trim()
  if (profile.selectedModel && !profile.models.includes(profile.selectedModel)) {
    profile.models = [...profile.models, profile.selectedModel]
  }
}

const refreshAIProfileModels = async (profile: UserAIProviderProfile) => {
  const profileId = String(profile.id || '').trim()
  if (!profileId) return
  aiProfileRefreshing.value = {
    ...aiProfileRefreshing.value,
    [profileId]: true,
  }
  try {
    const models = await aiStore.discoverUserProfileModels(profile.baseUrl, profile.apiKey || '')
    profile.models = models
    if (!String(profile.selectedModel || '').trim() && models.length > 0) {
      profile.selectedModel = models[0]
    }
    message.success(`已刷新 ${models.length} 个模型`)
  } catch (error: any) {
    message.error(error?.message || '刷新模型列表失败')
  } finally {
    aiProfileRefreshing.value = {
      ...aiProfileRefreshing.value,
      [profileId]: false,
    }
  }
}

const loadAISettings = async () => {
  aiSettingsSource.value = aiStore.currentSource
  try {
    const settings = await aiStore.loadUserAISettings()
    if (profileDisposed) return
    aiProfileDrafts.value = settings.profiles.map(cloneAIProfile)
    aiFeatureBindingDrafts.value = { ...settings.featureBindings }
    aiSettingsLoaded.value = true
  } catch (error: any) {
    if (profileDisposed) return
    aiProfileDrafts.value = []
    aiFeatureBindingDrafts.value = {}
    message.error(error?.response?.data?.message || error?.message || '加载 AI 设置失败')
  }
}

const openAISettings = async () => {
  activeTab.value = 'ai'
  await loadAISettings()
}

const addAIProfile = () => {
  aiProfileDrafts.value.push(createAIProfileDraft())
}

const removeAIProfile = (profileId: string) => {
  aiProfileDrafts.value = aiProfileDrafts.value.filter((item) => item.id !== profileId)
}

const saveAISettings = async () => {
  aiSettingsSaving.value = true
  try {
    const normalized = aiProfileDrafts.value.map(cloneAIProfile)
    await aiStore.saveUserAISettings({
      profiles: normalized,
      featureBindings: aiFeatureBindingDrafts.value,
    })
    aiStore.setSource(aiSettingsSource.value)
    message.success('AI 设置已保存')
  } catch (error: any) {
    message.error(error?.response?.data?.message || error?.message || '保存 AI 设置失败')
  } finally {
    aiSettingsSaving.value = false
  }
}

// Captcha functions
const fetchCaptcha = async () => {
  if (captchaMode.value !== 'local') return;
  captchaLoading.value = true;
  captchaError.value = '';
  try {
    const resp = await api.get<{ id: string }>('api/v1/captcha/new', { params: { scene: CAPTCHA_SCENE } });
    captchaId.value = resp.data.id;
    captchaInput.value = '';
    captchaImageSeed.value = Date.now();
  } catch (err) {
    console.error('Failed to load captcha:', err);
    captchaError.value = '验证码加载失败，请稍后重试';
  } finally {
    captchaLoading.value = false;
  }
};

const reloadCaptchaImage = async () => {
  if (captchaMode.value !== 'local') return;
  if (!captchaId.value) {
    await fetchCaptcha();
    return;
  }
  captchaLoading.value = true;
  captchaError.value = '';
  try {
    await api.get(`api/v1/captcha/${captchaId.value}/reload`, { params: { scene: CAPTCHA_SCENE } });
    captchaImageSeed.value = Date.now();
    captchaInput.value = '';
  } catch (err) {
    console.error('Failed to reload captcha:', err);
    captchaError.value = '验证码刷新失败，已重新生成';
    await fetchCaptcha();
  } finally {
    captchaLoading.value = false;
  }
};

const ensureTurnstileScript = async () => {
  if (typeof window === 'undefined' || typeof document === 'undefined') {
    return;
  }
  if (window.turnstile) {
    return;
  }
  if (!turnstileScriptPromise) {
    turnstileScriptPromise = new Promise<void>((resolve, reject) => {
      const existing = document.getElementById('cf-turnstile-script') as HTMLScriptElement | null;
      if (existing) {
        existing.addEventListener('load', () => resolve(), { once: true });
        existing.addEventListener('error', () => reject(new Error('Turnstile script load failed')), { once: true });
        return;
      }
      const script = document.createElement('script');
      script.id = 'cf-turnstile-script';
      script.src = 'https://challenges.cloudflare.com/turnstile/v0/api.js';
      script.async = true;
      script.defer = true;
      script.onload = () => resolve();
      script.onerror = () => reject(new Error('Turnstile script load failed'));
      document.head.appendChild(script);
    }).catch((err) => {
      turnstileScriptPromise = null;
      throw err;
    });
  }
  await turnstileScriptPromise;
};

const destroyTurnstile = () => {
  if (typeof window !== 'undefined' && turnstileWidgetId.value && window.turnstile?.remove) {
    window.turnstile.remove(turnstileWidgetId.value);
  }
  turnstileWidgetId.value = null;
  turnstileToken.value = '';
  turnstileError.value = '';
  turnstileLoading.value = false;
  if (turnstileContainer.value) {
    turnstileContainer.value.innerHTML = '';
  }
};

const renderTurnstileWidget = async () => {
  if (typeof window === 'undefined') {
    return;
  }
  turnstileError.value = '';
  turnstileLoading.value = true;
  try {
    await ensureTurnstileScript();
    await nextTick();
    const siteKey = config.value?.captcha?.signup?.turnstile?.siteKey?.trim()
      || config.value?.captcha?.turnstile?.siteKey?.trim();
    if (!siteKey) {
      turnstileError.value = '未配置 Turnstile siteKey';
      return;
    }
    if (!turnstileContainer.value || !window.turnstile) {
      turnstileError.value = 'Turnstile 初始化失败';
      return;
    }
    if (turnstileWidgetId.value && window.turnstile.remove) {
      window.turnstile.remove(turnstileWidgetId.value);
    }
    turnstileToken.value = '';
    turnstileWidgetId.value = window.turnstile.render(turnstileContainer.value, {
      sitekey: siteKey,
      callback: (token: string) => {
        turnstileToken.value = token;
        turnstileError.value = '';
      },
      'error-callback': () => {
        turnstileToken.value = '';
        turnstileError.value = '人机验证加载失败，请重试';
      },
      'expired-callback': () => {
        turnstileToken.value = '';
      },
    });
  } catch (err) {
    console.error('Failed to load turnstile:', err);
    turnstileError.value = '无法加载 Turnstile，请稍后重试';
  } finally {
    turnstileLoading.value = false;
  }
};

const resetCaptchaState = () => {
  captchaId.value = '';
  captchaInput.value = '';
  captchaImageSeed.value = 0;
  captchaError.value = '';
  captchaLoading.value = false;
  captchaVerified.value = false;
  destroyCapWidget();
  destroyTurnstile();
};

const resetEmailBindState = () => {
  emailBindForm.value = { email: '', code: '' };
  emailBindSubmitting.value = false;
  if (emailCodeTimer) {
    clearInterval(emailCodeTimer);
    emailCodeTimer = null;
  }
  emailCodeSending.value = false;
  emailCodeCountdown.value = 0;
  lastEmailForCode.value = '';
  resetCaptchaState();
};

const openEmailBind = () => {
  resetEmailBindState();
  showEmailBind.value = true;
  if (captchaMode.value === 'local') {
    fetchCaptcha();
  } else if (captchaMode.value === 'turnstile') {
    nextTick().then(() => renderTurnstileWidget());
  } else if (captchaMode.value === 'cap') {
    nextTick().then(() => renderCapWidget());
  }
};

const sendBindEmailCode = async () => {
  if (emailCodeSending.value || emailCodeCountdown.value > 0) return;

  const email = emailBindForm.value.email.trim().toLowerCase();
  if (!email || !emailPattern.test(email)) {
    message.error('请输入有效的邮箱地址');
    return;
  }

  if (lastEmailForCode.value && lastEmailForCode.value !== email) {
    captchaVerified.value = false;
  }

  if (!captchaVerified.value && captchaMode.value === 'local') {
    if (!captchaId.value) {
      await fetchCaptcha();
      message.error('验证码加载中，请稍后再试');
      return;
    }
    if (!captchaInput.value.trim()) {
      message.error('请输入验证码');
      return;
    }
  } else if (!captchaVerified.value && captchaMode.value === 'turnstile' && !turnstileToken.value) {
    message.error('请先完成人机验证');
    return;
  } else if (!captchaVerified.value && captchaMode.value === 'cap' && !capToken.value) {
    message.error('请先完成验证码验证');
    return;
  }

  emailCodeSending.value = true;
  try {
    await user.sendBindEmailCode({
      email,
      captchaId: captchaVerified.value ? '' : captchaId.value,
      captchaValue: captchaVerified.value ? '' : captchaInput.value.trim(),
      turnstileToken: captchaVerified.value ? '' : turnstileToken.value,
      capToken: captchaVerified.value ? '' : capToken.value,
    });
    message.success('验证码已发送到您的邮箱');
    captchaVerified.value = true;
    lastEmailForCode.value = email;
    emailCodeCountdown.value = 60;
    emailCodeTimer = setInterval(() => {
      emailCodeCountdown.value--;
      if (emailCodeCountdown.value <= 0) {
        clearInterval(emailCodeTimer!);
        emailCodeTimer = null;
      }
    }, 1000);
  } catch (e: any) {
    const errMsg = e?.response?.data?.error || '发送失败';
    message.error(errMsg);

    if (shouldForceCaptchaRetry(errMsg)) {
      captchaVerified.value = false;
      if (captchaMode.value === 'local') {
        captchaInput.value = '';
        await fetchCaptcha();
      } else if (captchaMode.value === 'turnstile') {
        turnstileToken.value = '';
        await nextTick();
        await renderTurnstileWidget();
      } else if (captchaMode.value === 'cap') {
        await resetCapWidget();
      }
      return;
    }

    if (!captchaVerified.value) {
      if (captchaMode.value === 'local') {
        await fetchCaptcha();
      } else if (captchaMode.value === 'turnstile' && turnstileWidgetId.value && window.turnstile?.reset) {
        window.turnstile.reset(turnstileWidgetId.value);
        turnstileToken.value = '';
      } else if (captchaMode.value === 'cap') {
        resetCapWidget();
      }
    }
  } finally {
    emailCodeSending.value = false;
  }
};

const confirmBindEmail = async () => {
  const email = emailBindForm.value.email.trim().toLowerCase();
  if (!email) {
    message.error('请输入邮箱地址');
    return;
  }
  if (!emailPattern.test(email)) {
    message.error('请输入有效的邮箱地址');
    return;
  }

  const code = emailBindForm.value.code.trim();
  if (!code) {
    message.error('请输入验证码');
    return;
  }

  emailBindSubmitting.value = true;
  try {
    await user.confirmBindEmail({ email, code });
    message.success('邮箱绑定成功');
    await user.infoUpdate();
    showEmailBind.value = false;
    resetEmailBindState();
  } catch (e: any) {
    message.error(e?.response?.data?.error || '绑定失败');
  } finally {
    emailBindSubmitting.value = false;
  }
};

const cancelEmailBind = () => {
  showEmailBind.value = false;
  resetEmailBindState();
};

onBeforeUnmount(() => {
  profileDisposed = true;
  cancelProfileSave();
  if (emailCodeTimer) {
    clearInterval(emailCodeTimer);
    emailCodeTimer = null;
  }
  destroyCapWidget();
  destroyTurnstile();
});
</script>

<template>
  <div class="pointer-events-auto relative sc-user-profile-shell" data-sc-ui="user-profile">
    <header class="sc-user-profile__header">
      <div class="sc-user-profile__heading">
        <h2 class="sc-user-profile__title">{{ $t('userProfile.title') }}</h2>
      </div>
      <div class="sc-user-profile__actions">
        <n-button size="small" :disabled="profileClosing" @click="closeProfile">关闭</n-button>
        <n-button
          v-if="activeTab === 'profile'"
          size="small"
          type="primary"
          :loading="profileClosing"
          :disabled="!savedProfile"
          @click="save()"
        >
          {{ $t('userProfile.save') }}
        </n-button>
        <n-button
          v-else-if="activeTab === 'ai'"
          size="small"
          type="primary"
          :loading="aiSettingsSaving"
          @click="saveAISettings"
        >
          保存 AI
        </n-button>
      </div>
    </header>

    <nav class="sc-user-profile__tabs" role="tablist" aria-label="个人设置分组">
      <button
        type="button"
        role="tab"
        class="sc-user-profile__tab"
        :aria-selected="activeTab === 'profile'"
        :class="{ 'is-active': activeTab === 'profile' }"
        @click="activeTab = 'profile'"
      >
        基本资料
      </button>
      <button
        type="button"
        role="tab"
        class="sc-user-profile__tab"
        :aria-selected="activeTab === 'ai'"
        :class="{ 'is-active': activeTab === 'ai' }"
        @click="activeTab = 'ai'"
      >
        AI 设置
      </button>
      <button
        type="button"
        role="tab"
        class="sc-user-profile__tab"
        :aria-selected="activeTab === 'mcp'"
        :class="{ 'is-active': activeTab === 'mcp' }"
        @click="activeTab = 'mcp'"
      >
        API / MCP
      </button>
    </nav>

    <div ref="bodyScrollRef" class="sc-user-profile__body sc-form-scroll">
      <!-- Tab 1: Basic Profile & Account Security -->
      <div v-if="activeTab === 'profile'" class="sc-user-profile__panel">
        <n-text
          class="sc-user-profile__status"
          :type="profileSaveError ? 'error' : undefined"
          depth="3"
          aria-live="polite"
        >
          {{ profileSaveError || (!savedProfile ? '正在加载个人信息…' : profileSaving ? '正在保存…' : profileDirty ? '等待自动保存…' : '昵称与简介已保存（自动保存）') }}
        </n-text>

        <n-form
          ref="formRef"
          :model="model"
          :label-placement="isCompactViewport ? 'top' : 'left'"
          :label-width="isCompactViewport ? 'auto' : '72px'"
          require-mark-placement="right-hanging"
        >
          <n-form-item :label="$t('userProfile.nickname')" path="inputValue">
            <n-input v-model:value="model.nickname" :disabled="!savedProfile || profileClosing" placeholder="你的名字" />
          </n-form-item>
          <n-form-item :label="$t('userProfile.avatar')" path="inputValue">
            <input type="file" ref="inputFileRef" @change="onFileChange" accept="image/*" class="input-file" />
            <div v-if="!showEditor" class="avatar-upload-wrapper">
              <Avatar :src="user.info.avatar" @click="selectFile"></Avatar>
              <div class="avatar-upload-hint">点击头像上传</div>
            </div>
            <div v-else class="avatar-editor-container">
              <AvatarEditor
                :file="avatarFile"
                @save="handleEditorSave"
                @cancel="handleEditorCancel"
              />
            </div>
          </n-form-item>
          <n-form-item :label="$t('userProfile.brief')" path="textareaValue">
            <n-input
              v-model:value="model.brief"
              :disabled="!savedProfile || profileClosing"
              :placeholder="$t('userProfile.briefPlaceholder')"
              type="textarea"
              :autosize="{ minRows: 3, maxRows: 5 }"
            />
          </n-form-item>
        </n-form>

        <section class="sc-user-profile__section">
          <h3 class="sc-user-profile__section-title">账号与安全</h3>

          <div class="sc-user-profile__setting-row">
            <div class="sc-user-profile__setting-text">
              <div class="sc-user-profile__setting-label">登录密码</div>
              <div class="sc-user-profile__setting-hint">前往密码重置页面修改当前账号密码</div>
            </div>
            <n-button size="small" secondary @click="passwordChange">修改密码</n-button>
          </div>

          <div v-if="emailAuthEnabled" class="sc-user-profile__setting-row">
            <div class="sc-user-profile__setting-text">
              <div class="sc-user-profile__setting-label">绑定邮箱</div>
              <div class="sc-user-profile__setting-hint">
                {{ user.info.email ? `当前已绑定：${user.info.email}` : '绑定邮箱后可用于登录与找回密码' }}
              </div>
            </div>
            <n-button v-if="user.info.email" size="small" secondary @click="openEmailBind">更换邮箱</n-button>
            <n-button v-else-if="!showEmailBind" size="small" secondary @click="openEmailBind">绑定邮箱</n-button>
          </div>

          <!-- 邮箱绑定表单 -->
          <div v-if="showEmailBind" class="sc-user-profile__email-form">
            <n-form
              :label-placement="isCompactViewport ? 'top' : 'left'"
              :label-width="isCompactViewport ? 'auto' : '84px'"
            >
              <n-form-item label="邮箱地址">
                <n-input v-model:value="emailBindForm.email" placeholder="请输入邮箱地址" :input-props="{ type: 'email' }" />
              </n-form-item>
              <n-form-item v-if="captchaMode === 'local' && !captchaVerified" label="图形验证码">
                <div class="sc-user-profile__inline-group">
                  <n-input v-model:value="captchaInput" placeholder="请输入验证码" />
                  <div
                    class="sc-captcha-box rounded bg-gray-100 dark:bg-gray-700 flex items-center justify-center cursor-pointer"
                    title="点击刷新"
                    @click.prevent="reloadCaptchaImage"
                  >
                    <img v-if="captchaImageUrl" :src="captchaImageUrl" alt="captcha" class="sc-captcha-img" />
                    <span v-else class="text-xs text-gray-500">加载中</span>
                  </div>
                  <n-button text size="tiny" :loading="captchaLoading" @click.prevent="reloadCaptchaImage">刷新</n-button>
                </div>
                <div v-if="captchaError" class="text-xs text-red-500 dark:text-red-400 mt-1">{{ captchaError }}</div>
              </n-form-item>
              <n-form-item v-else-if="captchaMode === 'turnstile' && !captchaVerified" label="人机验证">
                <div class="w-full rounded border border-gray-200 dark:border-gray-600 py-2 flex items-center justify-center min-h-[90px]">
                  <div ref="turnstileContainer" class="w-full flex items-center justify-center"></div>
                </div>
                <div class="flex justify-end mt-1">
                  <n-button text size="tiny" :loading="turnstileLoading" @click.prevent="renderTurnstileWidget">刷新</n-button>
                </div>
                <div v-if="turnstileError" class="text-xs text-red-500 dark:text-red-400 mt-1">{{ turnstileError }}</div>
              </n-form-item>
              <n-form-item v-else-if="captchaMode === 'cap' && !captchaVerified" label="验证码验证">
                <div class="w-full">
                  <div ref="capContainer" class="w-full"></div>
                </div>
                <div class="flex justify-end mt-1">
                  <n-button text size="tiny" :loading="capLoading" @click.prevent="resetCapWidget">刷新</n-button>
                </div>
                <div v-if="capError" class="text-xs text-red-500 dark:text-red-400 mt-1">{{ capError }}</div>
              </n-form-item>
              <n-form-item label="邮箱验证码">
                <div class="sc-user-profile__inline-group">
                  <n-input v-model:value="emailBindForm.code" placeholder="请输入验证码" maxlength="6" />
                  <n-button
                    type="primary"
                    :loading="emailCodeSending"
                    :disabled="emailCodeSending || emailCodeCountdown > 0"
                    @click="sendBindEmailCode"
                  >
                    {{ emailCodeSending ? '发送中...' : (emailCodeCountdown > 0 ? `${emailCodeCountdown}s` : '发送验证码') }}
                  </n-button>
                </div>
              </n-form-item>
              <div class="sc-user-profile__email-actions">
                <n-button size="small" @click="cancelEmailBind">取消</n-button>
                <n-button size="small" type="primary" :loading="emailBindSubmitting" @click="confirmBindEmail">确认绑定</n-button>
              </div>
            </n-form>
          </div>
        </section>
      </div>

      <!-- Tab 2: AI Settings -->
      <div v-else-if="activeTab === 'ai'" class="sc-user-profile__panel">
        <n-spin :show="aiStore.profileLoading || aiSettingsSaving">
          <div class="user-profile-ai">
            <n-alert type="info" class="user-profile-ai__notice">
              选择“我的 API”后，API Key 仅保存在当前浏览器，不会上传到 SealChat 服务器。AI 请求由当前浏览器直接发送到你填写的模型接口。
            </n-alert>

            <n-form label-placement="top">
              <n-form-item label="AI 来源">
                <n-radio-group v-model:value="aiSettingsSource">
                  <n-space>
                    <n-radio-button value="platform">平台 AI</n-radio-button>
                    <n-radio-button value="user">我的 API</n-radio-button>
                  </n-space>
                </n-radio-group>
              </n-form-item>
            </n-form>

            <div class="user-profile-ai__header">
              <div class="user-profile-ai__title">自定义 Provider</div>
              <n-button size="small" @click="addAIProfile">新增</n-button>
            </div>

            <div class="user-profile-ai__profiles">
              <n-empty v-if="aiProfileDrafts.length === 0" description="暂无自定义 API 配置" />
              <div v-for="(profile, index) in aiProfileDrafts" :key="profile.id || index" class="user-profile-ai__profile">
                <div class="user-profile-ai__profile-head">
                  <span>Provider {{ index + 1 }}</span>
                  <n-space align="center" size="small">
                    <n-switch v-model:value="profile.enabled" />
                    <n-button text type="error" @click="removeAIProfile(profile.id)">删除</n-button>
                  </n-space>
                </div>
                <div class="user-profile-ai__grid">
                  <n-form-item label="名称">
                    <n-input v-model:value="profile.name" placeholder="例如：DeepSeek Personal" />
                  </n-form-item>
                  <n-form-item label="Base URL">
                    <n-input v-model:value="profile.baseUrl" placeholder="https://api.deepseek.com/v1" />
                  </n-form-item>
                  <n-form-item label="API Key">
                    <n-input
                      v-model:value="profile.apiKey"
                      type="password"
                      show-password-on="click"
                      placeholder="仅保存在当前浏览器"
                    />
                  </n-form-item>
                  <n-form-item label="当前模型">
                    <div class="user-profile-ai__model-row">
                      <n-select
                        :value="profile.selectedModel || undefined"
                        :options="profileModelOptions(profile)"
                        filterable
                        tag
                        placeholder="选择或输入模型名"
                        @update:value="updateProfileSelectedModel(profile, String($event || ''))"
                      />
                      <n-button
                        quaternary
                        circle
                        :loading="aiProfileRefreshing[profile.id]"
                        @click="refreshAIProfileModels(profile)"
                      >
                        <template #icon>
                          <n-icon :component="Refresh" />
                        </template>
                      </n-button>
                    </div>
                  </n-form-item>
                  <n-form-item label="模型列表">
                    <n-input
                      :value="formatModelsInput(profile)"
                      placeholder="多个模型用英文逗号分隔"
                      @update:value="updateProfileModels(profile, $event)"
                    />
                  </n-form-item>
                </div>
              </div>
            </div>

            <div class="user-profile-ai__header user-profile-ai__header--spaced">
              <div class="user-profile-ai__title">功能模型</div>
            </div>

            <div class="user-profile-ai__bindings">
              <n-empty v-if="aiFeatureModelOptions.length === 0" description="请先启用至少一个 Provider 并填写模型列表" />
              <template v-else>
                <n-form-item
                  v-for="feature in AI_FEATURE_OPTIONS"
                  :key="feature.key"
                  :label="feature.label"
                >
                  <n-select
                    :value="bindingValue(feature.key)"
                    :options="aiFeatureModelOptions"
                    filterable
                    clearable
                    placeholder="选择该功能使用的 Provider / Model"
                    @update:value="updateFeatureBinding(feature.key, $event as string | null)"
                  />
                </n-form-item>
              </template>
            </div>
          </div>
        </n-spin>
      </div>

      <!-- Tab 3: Personal API Keys & MCP -->
      <div v-else class="sc-user-profile__panel">
        <PersonalAPIKeys embedded @close="closeProfile" />
      </div>
    </div>
  </div>
</template>

<style lang="scss" scoped>
.sc-user-profile-shell {
  width: min(760px, calc(100vw - 32px));
  max-width: 100%;
  min-width: 0;
  max-height: min(86vh, 86dvh, 820px);
  display: flex;
  flex-direction: column;
  overflow: hidden;
  border-radius: 12px;
  border: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.14));
  background-color: var(--sc-bg-surface, var(--n-color, #fff));
  color: var(--sc-text-primary);
  box-shadow:
    0 20px 46px rgba(15, 23, 42, 0.18),
    0 2px 12px rgba(15, 23, 42, 0.1);
}

.sc-user-profile__header {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 18px 10px;
}

.sc-user-profile__heading {
  min-width: 0;
  flex: 1 1 auto;
}

.sc-user-profile__title {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
  line-height: 1.4;
  color: var(--sc-text-primary);
}

.sc-user-profile__actions {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.sc-user-profile__tabs {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 0 18px;
  border-bottom: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.12));
}

.sc-user-profile__tab {
  position: relative;
  border: 0;
  background: transparent;
  padding: 8px 12px 10px;
  font-size: 13.5px;
  font-weight: 500;
  color: var(--sc-text-secondary);
  cursor: pointer;
  white-space: nowrap;
  transition: color 0.16s ease;
}

.sc-user-profile__tab:hover {
  color: var(--sc-text-primary);
}

.sc-user-profile__tab.is-active {
  color: var(--primary-color, var(--sc-text-primary));
  font-weight: 600;
}

.sc-user-profile__tab.is-active::after {
  content: '';
  position: absolute;
  left: 8px;
  right: 8px;
  bottom: 0;
  height: 2px;
  border-radius: 2px;
  background-color: var(--primary-color, currentColor);
}

.sc-user-profile__body {
  flex: 1 1 auto;
  min-height: 0;
  min-width: 0;
  overflow-y: auto;
  overflow-x: hidden;
  overscroll-behavior: contain;
  padding: 16px 18px 20px;
}

.sc-user-profile__panel {
  min-width: 0;
}

.sc-user-profile__status {
  display: block;
  margin-bottom: 14px;
  font-size: 12px;
}

.sc-user-profile__section {
  margin-top: 8px;
  padding-top: 16px;
  border-top: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.1));
}

.sc-user-profile__section-title {
  margin: 0 0 8px;
  font-size: 14px;
  font-weight: 600;
  color: var(--sc-text-primary);
}

.sc-user-profile__setting-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 0;
}

.sc-user-profile__setting-row + .sc-user-profile__setting-row {
  border-top: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.08));
}

.sc-user-profile__setting-text {
  flex: 1 1 auto;
  min-width: 0;
}

.sc-user-profile__setting-label {
  font-size: 13.5px;
  font-weight: 500;
  color: var(--sc-text-primary);
}

.sc-user-profile__setting-hint {
  margin-top: 2px;
  font-size: 12px;
  line-height: 1.45;
  color: var(--sc-text-secondary);
  overflow-wrap: anywhere;
}

.sc-user-profile__email-form {
  margin-top: 10px;
  padding: 12px;
  border-radius: 10px;
  border: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.12));
  background-color: var(--sc-bg-elevated, transparent);
}

.sc-user-profile__inline-group {
  display: flex;
  width: 100%;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.sc-user-profile__email-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}

.input-file {
  display: none;
}

.avatar-upload-wrapper {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.35rem;
  cursor: pointer;
}

.avatar-upload-hint {
  font-size: 0.75rem;
  color: var(--sc-text-secondary, #6b7280);
}

.avatar-editor-container {
  width: 100%;
  min-width: 0;
}

.user-profile-ai {
  display: flex;
  flex-direction: column;
  gap: 1rem;
  min-width: 0;
}

.user-profile-ai__notice {
  margin-bottom: 0.25rem;
}

.user-profile-ai__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.user-profile-ai__header--spaced {
  margin-top: 0.25rem;
}

.user-profile-ai__title {
  font-size: 0.95rem;
  font-weight: 600;
}

.user-profile-ai__profiles {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

.user-profile-ai__profile {
  border: 1px solid var(--sc-border-mute, rgba(0, 0, 0, 0.12));
  border-radius: 8px;
  padding: 0.9rem;
  min-width: 0;
}

.user-profile-ai__profile-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 0.75rem;
}

.user-profile-ai__grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 0.75rem;
}

.user-profile-ai__model-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 0.5rem;
  width: 100%;
}

.user-profile-ai__bindings {
  border: 1px solid var(--sc-border-mute, rgba(0, 0, 0, 0.12));
  border-radius: 8px;
  padding: 0.9rem;
}

@media (max-width: 640px) {
  .sc-user-profile-shell {
    width: 100%;
    max-width: 100%;
    height: 100vh;
    height: 100dvh;
    max-height: 100dvh;
    border-radius: 0;
    border: none;
    box-shadow: none;
    padding-top: env(safe-area-inset-top);
    padding-bottom: env(safe-area-inset-bottom);
  }

  .sc-user-profile__header {
    padding: 12px 14px 8px;
  }

  .sc-user-profile__tabs {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    padding: 0 8px;
  }

  .sc-user-profile__tab {
    text-align: center;
    padding: 8px 6px 10px;
    font-size: 13px;
  }

  .sc-user-profile__body {
    padding: 12px 14px 18px;
  }

  .sc-user-profile__setting-row {
    flex-wrap: wrap;
  }

  .sc-user-profile__inline-group {
    flex-wrap: wrap;
  }

  .user-profile-ai__grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .user-profile-ai__profile,
  .user-profile-ai__bindings {
    padding: 0.75rem;
  }
}
</style>
