<script setup lang="ts">
import router from '@/router';
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import type { FormInst, FormRules } from 'naive-ui';
import { useMessage } from 'naive-ui';
import { useUserStore } from '@/stores/user';
import { DEFAULT_PAGE_TITLE, useUtilsStore } from '@/stores/utils';
import type { ServerConfig } from '@/types';
import { api, urlBase } from '@/stores/_config';
import { resolveAttachmentUrl } from '@/composables/useAttachmentResolver';
import { useLoginGlass } from '@/composables/useLoginGlass';
import { useCapWidget } from '@/composables/useCapWidget';
import { normalizePageDescription } from '@/utils/pageDescription';
import { getInviteRedirect, getSignInRedirect } from '@/utils/authRedirect';
import { CONNECT_REQUEST_ID_PATTERN } from '@/api/connect';
import { detectQuickLoginRequesterEnvironment, useQuickLoginStore } from '@/stores/quickLogin';

declare global {
  interface Window {
    turnstile?: {
      render: (container: HTMLElement | string, options: Record<string, any>) => string;
      reset: (widgetId?: string) => void;
      remove: (widgetId?: string) => void;
    };
  }
}

const CAPTCHA_SCENE = 'signin';
let turnstileScriptPromise: Promise<void> | null = null;

const message = useMessage();
const formRef = ref<FormInst | null>(null);

const model = ref({
  account: '',
  password: '',
});

const captchaId = ref('');
const captchaInput = ref('');
const captchaImageSeed = ref(0);
const captchaLoading = ref(false);
const captchaError = ref('');

const turnstileContainer = ref<HTMLDivElement | null>(null);
const turnstileToken = ref('');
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

const userStore = useUserStore();
const quickLoginStore = useQuickLoginStore();
const utils = useUtilsStore();
const config = ref<ServerConfig | null>(utils.config);
const quickLoginVisible = ref(false);
const quickLoginChecking = ref(false);
const quickLoginSubmitting = ref(false);
const quickLoginPolling = ref(false);
const quickLoginWaitingVisible = ref(false);
const quickLoginRequestId = ref('');
const quickLoginRequesterToken = ref('');
const quickLoginExpiresAt = ref(0);
const quickLoginHint = ref(quickLoginStore.hint);
let quickLoginPollTimer: number | null = null;

const signInTitle = computed(() => {
  const title = (config.value?.pageTitle ?? utils.config?.pageTitle)?.trim();
  return title && title.length > 0 ? title : DEFAULT_PAGE_TITLE;
});

const signInDescription = computed(() => {
  return normalizePageDescription(config.value?.pageDescription ?? utils.config?.pageDescription);
});

// Login background
const loginBgConfig = computed(() => config.value?.loginBackground);
const loginBgUrl = computed(() => {
  const id = loginBgConfig.value?.attachmentId;
  if (!id) return '';
  return resolveAttachmentUrl(id.startsWith('id:') ? id : `id:${id}`);
});
const hasLoginBg = computed(() => !!loginBgUrl.value);
const loginBgStyle = computed(() => {
  if (!loginBgUrl.value) return {};
  const cfg = loginBgConfig.value;
  const mode = cfg?.mode || 'cover';
  let bgSize = 'cover';
  let bgRepeat = 'no-repeat';
  let bgPosition = 'center';
  switch (mode) {
    case 'contain': bgSize = 'contain'; break;
    case 'tile': bgSize = 'auto'; bgRepeat = 'repeat'; break;
    case 'center': bgSize = 'auto'; bgPosition = 'center'; break;
  }
  return {
    backgroundImage: `url(${loginBgUrl.value})`,
    backgroundSize: bgSize,
    backgroundRepeat: bgRepeat,
    backgroundPosition: bgPosition,
    opacity: (cfg?.opacity ?? 30) / 100,
    filter: `blur(${cfg?.blur ?? 0}px) brightness(${cfg?.brightness ?? 100}%)`,
  };
});
const loginOverlayStyle = computed(() => {
  const cfg = loginBgConfig.value;
  if (!cfg?.overlayColor || !cfg?.overlayOpacity) return null;
  return {
    backgroundColor: cfg.overlayColor,
    opacity: cfg.overlayOpacity / 100,
  };
});

const { glassStyle: loginGlassStyle } = useLoginGlass({
  imageUrl: loginBgUrl,
  config: loginBgConfig,
  enabled: hasLoginBg,
  radius: '12px',
});

const captchaMode = computed(() => config.value?.captcha?.signin?.mode ?? config.value?.captcha?.mode ?? 'off');
const emailAuthEnabled = computed(() => config.value?.emailAuth?.enabled ?? false);
const captchaImageUrl = computed(() => {
  if (!captchaId.value) {
    return '';
  }
  return `${urlBase}/api/v1/captcha/${captchaId.value}.png?scene=${CAPTCHA_SCENE}&ts=${captchaImageSeed.value}`;
});

const rules: FormRules = {
  account: [{ required: true, message: '请输入用户名/昵称/邮箱' }],
  password: [{ required: true, message: '请输入密码' }],
};

const clearQuickLoginPollTimer = () => {
  if (quickLoginPollTimer !== null) {
    clearTimeout(quickLoginPollTimer);
    quickLoginPollTimer = null;
  }
};

const resetQuickLoginRequestState = (closeModal = true) => {
  clearQuickLoginPollTimer();
  quickLoginSubmitting.value = false;
  quickLoginPolling.value = false;
  quickLoginRequestId.value = '';
  quickLoginRequesterToken.value = '';
  quickLoginExpiresAt.value = 0;
  if (closeModal) {
    quickLoginWaitingVisible.value = false;
  }
};

const handleQuickLoginWaitModalUpdate = (show: boolean) => {
  if (show) {
    quickLoginWaitingVisible.value = true;
    return;
  }
  resetQuickLoginRequestState(true);
};

const ensureQuickLoginPrerequisites = async () => {
  const account = model.value.account.trim();
  if (!account) {
    message.error('请输入用户名/昵称/邮箱');
    return false;
  }
  return true;
};

const inviteRedirect = computed(() => getInviteRedirect(router.currentRoute.value.query.redirect));

const returnAfterSignIn = () => {
  const request = router.currentRoute.value.query.mcpOAuthRequest;
  if (typeof request === 'string' && /^[A-Za-z0-9_-]{43}$/.test(request)) {
    return router.replace({ name: 'mcp-oauth-consent', query: { request } });
  }
  const connectRequest = router.currentRoute.value.query.connectRequest;
  if (typeof connectRequest === 'string' && CONNECT_REQUEST_ID_PATTERN.test(connectRequest)) {
    return router.replace({ name: 'connect-authorize', query: { request: connectRequest } });
  }
  const redirect = getSignInRedirect(router.currentRoute.value.query.redirect);
  if (redirect) {
    return router.replace(redirect);
  }
  return router.replace({ name: 'home' });
};

const finishQuickLogin = async (token: string) => {
  if (!token) {
    throw new Error('缺少登录令牌');
  }
  resetQuickLoginRequestState(true);
  userStore.setAccessToken(token);
  await userStore.checkUserSession({ force: true });
  message.success('快捷登录成功');
  await returnAfterSignIn();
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
      const existing = document.getElementById('cf-turnstile-script');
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

const fetchCaptcha = async () => {
  if (captchaMode.value !== 'local') {
    return;
  }
  captchaLoading.value = true;
  captchaError.value = '';
  try {
    const resp = await api.get<{ id: string }>('api/v1/captcha/new', { params: { scene: CAPTCHA_SCENE } });
    captchaId.value = resp.data.id;
    captchaInput.value = '';
    captchaImageSeed.value = Date.now();
  } catch (err) {
    console.error(err);
    captchaError.value = '验证码加载失败，请稍后重试';
  } finally {
    captchaLoading.value = false;
  }
};

const reloadCaptchaImage = async () => {
  if (captchaMode.value !== 'local') {
    return;
  }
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
    console.error(err);
    captchaError.value = '验证码刷新失败，已重新生成';
    await fetchCaptcha();
  } finally {
    captchaLoading.value = false;
  }
};

const destroyTurnstile = () => {
  if (typeof window === 'undefined') {
    return;
  }
  if (turnstileWidgetId.value && window.turnstile?.remove) {
    window.turnstile.remove(turnstileWidgetId.value);
  }
  turnstileWidgetId.value = null;
  turnstileToken.value = '';
  turnstileError.value = '';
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
    const siteKey = config.value?.captcha?.signin?.turnstile?.siteKey?.trim() || config.value?.captcha?.turnstile?.siteKey?.trim();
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
    console.error(err);
    turnstileError.value = '无法加载 Turnstile，请稍后再试';
  } finally {
    turnstileLoading.value = false;
  }
};

watch(
  () => captchaMode.value,
  (mode) => {
    if (mode === 'local') {
      destroyCapWidget();
      destroyTurnstile();
      fetchCaptcha();
    } else if (mode === 'turnstile') {
      destroyCapWidget();
      captchaId.value = '';
      captchaInput.value = '';
      renderTurnstileWidget();
    } else if (mode === 'cap') {
      destroyTurnstile();
      captchaId.value = '';
      captchaInput.value = '';
      renderCapWidget();
    } else {
      destroyCapWidget();
      destroyTurnstile();
      captchaId.value = '';
      captchaInput.value = '';
    }
  },
  { immediate: true },
);

watch(
  () => model.value.account,
  (value, previous) => {
    if (value === previous || quickLoginWaitingVisible.value) {
      return;
    }
    quickLoginVisible.value = false;
    quickLoginHint.value = quickLoginStore.hint;
  },
);

const scheduleQuickLoginPoll = () => {
  clearQuickLoginPollTimer();
  if (!quickLoginRequestId.value || !quickLoginRequesterToken.value || !quickLoginWaitingVisible.value) {
    return;
  }
  quickLoginPollTimer = window.setTimeout(async () => {
    if (!quickLoginRequestId.value || !quickLoginRequesterToken.value || !quickLoginWaitingVisible.value) {
      return;
    }
    if (quickLoginExpiresAt.value && Date.now() >= quickLoginExpiresAt.value) {
      resetQuickLoginRequestState(true);
      message.warning('快捷登录已超时，请改用密码登录');
      return;
    }

    let shouldContinue = false;
    quickLoginPolling.value = true;
    try {
      const resp = await quickLoginStore.poll({
        requestId: quickLoginRequestId.value,
        requesterToken: quickLoginRequesterToken.value,
      });
      switch (resp.status) {
        case 'pending':
        case 'approved':
          shouldContinue = true;
          break;
        case 'consumed':
          if (resp.token) {
            await finishQuickLogin(resp.token);
            return;
          }
          resetQuickLoginRequestState(true);
          message.error('快捷登录返回异常，请改用密码登录');
          return;
        case 'denied':
          resetQuickLoginRequestState(true);
          message.warning('快捷登录未通过，请改用密码登录');
          return;
        default:
          resetQuickLoginRequestState(true);
          message.warning('快捷登录已失效，请改用密码登录');
          return;
      }
    } catch (err) {
      resetQuickLoginRequestState(true);
      message.error((err as any)?.response?.data?.message || '快捷登录已失效，请改用密码登录');
      return;
    } finally {
      quickLoginPolling.value = false;
      if (shouldContinue) {
        scheduleQuickLoginPoll();
      }
    }
  }, 1500);
};

const handleQuickLoginClick = async () => {
  if (quickLoginSubmitting.value || quickLoginPolling.value) {
    return;
  }
  if (!(await ensureQuickLoginPrerequisites())) {
    return;
  }

  quickLoginSubmitting.value = true;
  try {
    const env = detectQuickLoginRequesterEnvironment();
    const resp = await quickLoginStore.request({
      account: model.value.account.trim(),
      requesterBrowser: env.browser,
      requesterDevice: env.device,
    });
    quickLoginRequestId.value = resp.requestId;
    quickLoginRequesterToken.value = resp.requesterToken;
    quickLoginExpiresAt.value = Number(resp.expiresAt || 0);
    quickLoginWaitingVisible.value = true;
    scheduleQuickLoginPoll();
  } catch (err) {
    message.error((err as any)?.response?.data?.message || '快捷登录暂不可用，请改用密码登录');
  } finally {
    quickLoginSubmitting.value = false;
  }
};

const handleAccountBlur = async () => {
  const account = model.value.account.trim();
  if (!account) {
    quickLoginVisible.value = false;
    quickLoginHint.value = quickLoginStore.hint;
    return;
  }
  quickLoginChecking.value = true;
  try {
    const resp = await quickLoginStore.check(account);
    if (model.value.account.trim() !== account) {
      return;
    }
    quickLoginVisible.value = resp.showQuickLoginButton === true;
    quickLoginHint.value = resp.hint || quickLoginStore.hint;
  } catch {
    if (model.value.account.trim() === account) {
      quickLoginVisible.value = false;
      quickLoginHint.value = quickLoginStore.hint;
    }
  } finally {
    quickLoginChecking.value = false;
  }
};

const handleValidateButtonClick = async (e: MouseEvent) => {
  e.preventDefault();
  formRef.value?.validate(async (errors) => {
    if (errors) {
      message.error('验证失败');
      return;
    }

    const account = model.value.account.trim();
    if (!account) {
      message.error('请输入用户名/昵称/邮箱');
      return;
    }

    if (captchaMode.value === 'local') {
      if (!captchaId.value) {
        await fetchCaptcha();
        message.error('验证码加载中，请稍后再试');
        return;
      }
      if (!captchaInput.value.trim()) {
        message.error('请输入验证码');
        return;
      }
    } else if (captchaMode.value === 'turnstile' && !turnstileToken.value) {
      message.error('请完成人机验证');
      return;
    } else if (captchaMode.value === 'cap' && !capToken.value) {
      message.error('请先完成验证码验证');
      return;
    }

    try {
      const resp = await userStore.signIn({
        username: account,
        password: model.value.password || '',
        captchaId: captchaId.value,
        captchaValue: captchaInput.value.trim(),
        turnstileToken: turnstileToken.value,
        capToken: capToken.value,
      });
      const ret = resp.data;
      if (captchaMode.value === 'local') {
        fetchCaptcha();
      } else if (captchaMode.value === 'turnstile' && turnstileWidgetId.value && window.turnstile?.reset) {
        window.turnstile.reset(turnstileWidgetId.value);
        turnstileToken.value = '';
      } else if (captchaMode.value === 'cap') {
        resetCapWidget();
      }
      message.success('验证成功');
      if (ret.token) {
        await returnAfterSignIn();
      }
    } catch (err) {
      message.error('登录失败: ' + ((err as any)?.response?.data?.message || '账号或密码错误/连接服务器失败'));
      if (captchaMode.value === 'local') {
        fetchCaptcha();
      } else if (captchaMode.value === 'turnstile' && turnstileWidgetId.value && window.turnstile?.reset) {
        window.turnstile.reset(turnstileWidgetId.value);
        turnstileToken.value = '';
      } else if (captchaMode.value === 'cap') {
        resetCapWidget();
      }
    }
  });
};

onMounted(async () => {
  try {
    const resp = await utils.configGet();
    config.value = resp.data;
  } catch (err) {
    console.error('Failed to load config:', err);
  }
});

onBeforeUnmount(() => {
  clearQuickLoginPollTimer();
  destroyTurnstile();
  destroyCapWidget();
});
</script>

<template>
  <div class="sign-in-root">
    <!-- Background layers -->
    <div v-if="hasLoginBg" class="login-bg-layer" :style="loginBgStyle"></div>
    <div v-if="hasLoginBg && loginOverlayStyle" class="login-overlay-layer" :style="loginOverlayStyle"></div>

    <div
      class="sign-in-content sc-form-scroll"
      :class="{ 'sc-glass-panel': hasLoginBg }"
      :style="hasLoginBg ? loginGlassStyle : undefined"
    >
      <div class="sign-in-header">
        <h2 class="font-bold text-xl sign-in-title">{{ signInTitle }}</h2>
        <p v-if="signInDescription" class="sign-in-description">{{ signInDescription }}</p>
      </div>

      <n-form ref="formRef" :model="model" :rules="rules" class="w-full px-8 max-w-md">
      <n-form-item path="account" label="用户名/昵称/邮箱">
        <n-input v-model:value="model.account" placeholder="用户名/昵称/邮箱" @keydown.enter.prevent @blur="handleAccountBlur" />
      </n-form-item>

        <n-form-item path="password" label="密码">
          <n-input v-model:value="model.password" type="password" @keydown.enter.prevent />
        </n-form-item>

        <n-form-item v-if="captchaMode === 'local'" label="验证码">
          <div class="flex w-full flex-col gap-2">
            <n-input v-model:value="captchaInput" placeholder="请输入验证码" />
            <div class="flex items-center gap-3">
              <div class="sc-captcha-box rounded bg-gray-100 dark:bg-gray-700 flex items-center justify-center cursor-pointer"
                title="点击刷新" @click.prevent="reloadCaptchaImage">
                <img v-if="captchaImageUrl" :src="captchaImageUrl" alt="captcha" class="sc-captcha-img" />
                <span v-else class="text-xs text-gray-500">加载中</span>
              </div>
              <n-button text size="tiny" :loading="captchaLoading" @click.prevent="reloadCaptchaImage">刷新</n-button>
            </div>
          </div>
          <div v-if="captchaError" class="text-xs text-red-500 mt-1">{{ captchaError }}</div>
        </n-form-item>

        <n-form-item v-else-if="captchaMode === 'turnstile'" label="人机验证">
          <div class="w-full rounded border border-gray-200 dark:border-gray-600 py-2 flex items-center justify-center min-h-[90px]">
            <div ref="turnstileContainer" class="w-full flex items-center justify-center"></div>
          </div>
          <div class="flex justify-end mt-1">
            <n-button text size="tiny" :loading="turnstileLoading" @click.prevent="renderTurnstileWidget">刷新</n-button>
          </div>
          <div v-if="turnstileError" class="text-xs text-red-500 mt-1">{{ turnstileError }}</div>
        </n-form-item>

        <n-form-item v-else-if="captchaMode === 'cap'" label="验证码验证">
          <div class="w-full">
            <div ref="capContainer" class="w-full"></div>
          </div>
          <div class="flex justify-end mt-1">
            <n-button text size="tiny" :loading="capLoading" @click.prevent="resetCapWidget">刷新</n-button>
          </div>
          <div v-if="capError" class="text-xs text-red-500 mt-1">{{ capError }}</div>
        </n-form-item>

        <n-row :gutter="[0, 24]">
          <n-col :span="24">
            <div class=" flex justify-between">
              <div class="flex items-center gap-2">
                <router-link :to="{ name: 'user-signup', query: { redirect: inviteRedirect } }">
                  <n-button text v-if="config?.registerOpen">注册</n-button>
                </router-link>
                <n-button v-if="emailAuthEnabled" text @click="router.push({ name: 'password-recovery' })">忘记密码</n-button>
              </div>

              <div class="sign-in-actions">
                <n-tooltip v-if="quickLoginVisible" trigger="hover">
                  <template #trigger>
                    <n-button
                      round
                      secondary
                      :loading="quickLoginSubmitting"
                      :disabled="quickLoginChecking || model.account.trim() === ''"
                      @click="handleQuickLoginClick"
                    >
                      快捷登录
                    </n-button>
                  </template>
                  {{ quickLoginHint }}
                </n-tooltip>

                <n-button :disabled="model.account === ''" round type="primary" @click="handleValidateButtonClick">
                  登录
                </n-button>
              </div>
            </div>
          </n-col>
        </n-row>
      </n-form>

    </div>

    <n-modal
      :show="quickLoginWaitingVisible"
      preset="card"
      title="等待快捷登录确认"
      style="width: min(440px, 92vw)"
      @update:show="handleQuickLoginWaitModalUpdate"
    >
      <n-space vertical size="large">
        <n-alert type="info" :show-icon="false">
          已向其他在线端发送确认请求，请在任一在线端确认登录。
        </n-alert>

        <n-descriptions label-placement="left" :column="1" bordered size="small">
          <n-descriptions-item label="账号输入">
            {{ model.account.trim() || '-' }}
          </n-descriptions-item>
          <n-descriptions-item label="请求有效期至">
            {{ quickLoginExpiresAt ? new Date(quickLoginExpiresAt).toLocaleString() : '-' }}
          </n-descriptions-item>
          <n-descriptions-item label="当前状态">
            {{ quickLoginPolling ? '等待确认中' : '请求已发出' }}
          </n-descriptions-item>
        </n-descriptions>

        <n-button block @click="handleQuickLoginWaitModalUpdate(false)">
          关闭
        </n-button>
      </n-space>
    </n-modal>
  </div>
</template>
  
<style scoped>
.sign-in-root {
  position: relative;
  display: flex;
  height: 100%;
  width: 100%;
  justify-content: center;
  align-items: center;
  overflow: hidden;
  padding: 1rem;
  box-sizing: border-box;
}

.login-bg-layer {
  position: fixed;
  inset: 0;
  z-index: 0;
  pointer-events: none;
}

.login-overlay-layer {
  position: fixed;
  inset: 0;
  z-index: 1;
  pointer-events: none;
}

.sign-in-content {
  position: relative;
  z-index: 2;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: flex-start;
  width: 50%;
  min-width: 20rem;
  max-height: 100%;
  padding: 2rem;
  transition: all 0.3s;
}

.sign-in-content.sc-glass-panel {
  border-radius: 12px;
}

.sign-in-header {
  margin-bottom: 2rem;
  text-align: center;
}

.sign-in-title {
  margin: 0;
}

.sign-in-description {
  max-width: 28rem;
  margin: 0.35rem 0 0;
  font-size: 0.875rem;
  line-height: 1.4;
  opacity: 0.68;
}

.sign-in-actions {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  flex-wrap: wrap;
  justify-content: flex-end;
}
</style>
