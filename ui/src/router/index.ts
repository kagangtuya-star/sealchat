import { createRouter, createWebHashHistory, createWebHistory } from 'vue-router'
import UserSigninVue from '@/views/user/sign-in-view.vue'
import UserSignupVue from '@/views/user/sign-up-view.vue'
import UserPasswordResetView from '@/views/user/password-reset-view.vue'
import WorldLobby from '@/views/world/WorldLobby.vue'
import WorldDetail from '@/views/world/WorldDetail.vue'
import WorldPrivateHint from '@/views/world/WorldPrivateHint.vue'
import InviteConsume from '@/views/invite/InviteConsume.vue'
import ObserverEntry from '@/views/observer/ObserverEntry.vue'


const HomeView = () => import('../views/HomeView.vue')

const router = createRouter({
  history: createWebHashHistory(import.meta.env.BASE_URL),
  routes: [
    {
      path: '/',
      name: 'home',
      component: HomeView
    },
    {
      path: '/split',
      name: 'split',
      component: () => import('@/views/split/SplitView.vue'),
    },
    {
      path: '/embed',
      name: 'embed',
      component: () => import('@/views/embed/EmbedChatView.vue'),
    },
    {
      path: '/theater',
      name: 'theater',
      component: () => import('@/views/theater/host/TheaterView.vue'),
    },
    {
      path: '/theater/replay/:worldId',
      name: 'theater-replay',
      component: () => import('@/views/theater/replay/ReplayApp.vue'),
    },
    {
      path: '/replay/:slug',
      name: 'theater-replay-public',
      component: () => import('@/views/theater/replay/ReplayApp.vue'),
      meta: { replayPublic: true },
    },
    {
      path: '/user/signin',
      name: 'user-signin',
      component: UserSigninVue
    },
    {
      path: '/oauth/mcp/authorize',
      name: 'mcp-oauth-consent',
      component: () => import('@/views/user/MCPOAuthConsent.vue'),
    },
    {
      path: '/connect/authorize',
      name: 'connect-authorize',
      component: () => import('@/views/user/ConnectAuthorize.vue'),
    },
    {
      path: '/user/signup',
      name: 'user-signup',
      component: UserSignupVue
    },
    {
      path: '/user/password-reset',
      name: 'user-password-reset',
      component: UserPasswordResetView
    },
    {
      path: '/user/password-recovery',
      name: 'password-recovery',
      component: () => import('@/views/user/password-recovery-view.vue')
    },
    {
      path: '/about',
      name: 'about',
      // route level code-splitting
      // this generates a separate chunk (About.[hash].js) for this route
      // which is lazy-loaded when the route is visited.
      component: () => import('../views/AboutView.vue')
    },
    {
      path: '/worlds',
      name: 'world-lobby',
      component: WorldLobby,
    },
    {
      path: '/worlds/:worldId',
      name: 'world-detail',
      component: WorldDetail,
    },
    {
      path: '/worlds/:worldId/private',
      name: 'world-private-hint',
      component: WorldPrivateHint,
    },
    {
      path: '/invite/:slug',
      name: 'invite-consume',
      component: InviteConsume,
    },
    {
      path: '/ob/:slug',
      name: 'observer-entry',
      component: ObserverEntry,
    },
    {
      path: '/status',
      name: 'status',
      component: () => import('@/views/status/StatusDashboard.vue'),
    },
    {
      path: '/status/perf',
      name: 'status-perf',
      component: () => import('@/views/status/StatusPerfDashboard.vue'),
    },
    {
      path: '/internal/theater-dialogue/:identityId',
      name: 'theater-dialogue-surface',
      component: () => import('@/views/theater/dialogue/TheaterDialogueInternalView.vue'),
      meta: { internalSurface: true },
    },
    {
      path: '/internal/theater-dialogue-embed',
      name: 'theater-dialogue-embed',
      component: () => import('@/views/theater/dialogue/TheaterDialogueEmbedView.vue'),
      meta: { internalSurface: true },
    },
    {
      path: '/internal/theater-character-portrait-embed',
      name: 'theater-character-portrait-embed',
      component: () => import('@/views/theater/portrait/TheaterCharacterPortraitEmbedView.vue'),
      meta: { internalSurface: true },
    },
    {
      path: '/internal/:type/:id',
      name: 'internal-surface',
      component: () => import('@/views/internal/InternalSurfaceView.vue'),
      meta: { internalSurface: true },
    },
    {
      path: '/log/layout/:slug',
      name: 'log-layout',
      component: () => import('@/views/log/LogLayoutView.vue'),
      meta: { logSurface: true },
    },
    {
      path: '/log/views/:slug',
      name: 'log-public',
      component: () => import('@/views/log/LogPublicView.vue'),
      meta: { logSurface: true, logPublic: true },
    },
    {
      path: '/:worldId/:channelId?',
      name: 'world-channel',
      component: HomeView,
    }
  ]
})

export default router
