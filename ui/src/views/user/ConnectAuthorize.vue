<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { isAxiosError } from 'axios'
import { NAlert, NButton, NCard, NSpace, NSpin } from 'naive-ui'
import { CONNECT_REQUEST_ID_PATTERN, connectApi, type ConnectRequestView } from '@/api/connect'
import { useUserStore } from '@/stores/user'

const route = useRoute()
const router = useRouter()
const user = useUserStore()
const view = ref<ConnectRequestView | null>(null)
const loading = ref(false)
const submitting = ref(false)
const error = ref('')
const requestId = computed(() => typeof route.query.request === 'string' ? route.query.request : '')
const isBind = computed(() => view.value?.intent === 'bind')
const accountName = computed(() => view.value?.user.nickname || view.value?.user.username)

const errorMessages: Record<string, string> = {
  invalid_client: '该网站未被 SealChat 认可或已被停用，请联系平台管理员。',
  invalid_redirect_uri: '网站提供的回调地址未在 SealChat 登记，已拒绝跳转。',
  invalid_request: '网站发起的登录请求格式无效。',
  temporarily_unavailable: 'SealChat 暂时繁忙，请稍后回到网站重试。',
}

function signIn(id: string) {
  return router.replace({ name: 'user-signin', query: { connectRequest: id } })
}

async function decide(decision: 'allow' | 'deny', automatic = false) {
  const id = requestId.value
  if (submitting.value || !view.value) return
  const expectedUserId = view.value.user.id
  submitting.value = true
  error.value = ''
  try {
    const response = await connectApi.decide(id, { expectedUserId, decision, automatic })
    if (id !== requestId.value) return
    window.location.assign(response.data.redirectUrl)
  } catch (e: unknown) {
    if (id !== requestId.value) return
    if (isAxiosError(e) && e.response?.status === 401) { await signIn(id); return }
    if (isAxiosError(e) && e.response?.status === 409 && ['account_changed', 'interaction_required'].includes(e.response.data?.error)) {
      view.value = null
      try {
        const response = await connectApi.request(id)
        if (id !== requestId.value) return
        view.value = response.data
        error.value = e.response.data.message
        // 账号或策略变化后始终留在确认页，由用户核对后手动提交。
      } catch (reloadError: unknown) {
        if (id !== requestId.value) return
        if (isAxiosError(reloadError) && reloadError.response?.status === 401) { await signIn(id); return }
        error.value = '登录请求已过期或无法读取，请回到网站重新发起。'
      }
      return
    }
    view.value = null
    error.value = (isAxiosError(e) && e.response?.data?.message) || '登录未完成，请求可能已过期，请回到网站重新发起。'
  } finally {
    submitting.value = false
  }
}

async function switchAccount() {
  const id = requestId.value
  user.logout()
  await signIn(id)
}

watch(() => [route.query.request, route.query.error], async (_, __, onCleanup) => {
  let active = true
  onCleanup(() => { active = false })
  view.value = null
  error.value = ''
  loading.value = false
  const id = requestId.value
  if (typeof route.query.error === 'string') {
    error.value = errorMessages[route.query.error] || '网站登录请求无法处理。'
    return
  }
  if (!CONNECT_REQUEST_ID_PATTERN.test(id)) {
    error.value = '登录请求无效，请回到网站重新发起。'
    return
  }
  if (!user.token) { await signIn(id); return }
  loading.value = true
  try {
    const response = await connectApi.request(id)
    if (!active) return
    view.value = response.data
    // 认可网站的登录请求无需再次确认；绑定请求始终由用户显式确认。
    if (response.data.autoApprove && response.data.intent === 'login') await decide('allow', true)
  } catch (e: unknown) {
    if (!active) return
    if (isAxiosError(e) && e.response?.status === 401) { await signIn(id); return }
    error.value = '登录请求已过期或无法读取，请回到网站重新发起。'
  } finally {
    if (active) loading.value = false
  }
}, { immediate: true })
</script>

<template>
  <main class="connect-authorize">
    <NCard :title="view ? (isBind ? `绑定 ${view.siteName} 账号` : `登录 ${view.siteName}`) : 'SealChat 网站登录'">
      <NSpin :show="loading || submitting">
        <NSpace vertical :size="16">
          <NAlert v-if="error" type="error">{{ error }}</NAlert>
          <template v-if="view">
            <p class="connect-site">网站地址：<code>{{ view.redirectOrigin }}</code></p>
            <p>当前 SealChat 账号：<strong>{{ accountName }}</strong>（{{ view.user.username }}）</p>
            <p v-if="isBind">
              该网站请求把你的 SealChat 账号绑定到你在该网站<strong>当前已登录的账号</strong>。绑定后可以用 SealChat 直接登录该网站账号。若该网站账号已绑定其他 SealChat 账号，网站应拒绝本次绑定。
            </p>
            <p v-else>该网站请求使用你的 SealChat 账号登录。</p>
            <p class="connect-scope">网站将获得：用户 ID、用户名、昵称和头像。不会获得你的密码、SealChat 登录凭证，也不会获得任何世界、频道或消息数据。</p>
            <NSpace>
              <NButton type="primary" :loading="submitting" @click="decide('allow')">{{ isBind ? '确认绑定' : '继续登录' }}</NButton>
              <NButton :disabled="submitting" @click="decide('deny')">取消</NButton>
              <NButton quaternary :disabled="submitting" @click="switchAccount">切换 SealChat 账号</NButton>
            </NSpace>
          </template>
        </NSpace>
      </NSpin>
    </NCard>
  </main>
</template>

<style scoped>
.connect-authorize {
  width: 100%;
  min-height: 100dvh;
  max-width: 560px;
  margin: 0 auto;
  padding: 24px 16px;
  box-sizing: border-box;
}
p { margin: 0 0 8px; }
.connect-site code { overflow-wrap: anywhere; }
.connect-scope { color: var(--sc-text-secondary); font-size: 13px; }
</style>
