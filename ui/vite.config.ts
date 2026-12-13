import { fileURLToPath, URL } from 'node:url'
import { resolve } from 'node:path'

import { defineConfig, loadEnv, searchForWorkspaceRoot } from 'vite'
import vue from '@vitejs/plugin-vue'
import vueJsx from '@vitejs/plugin-vue-jsx'

import AutoImport from 'unplugin-auto-import/vite'
import Components from 'unplugin-vue-components/vite'
import { NaiveUiResolver } from 'unplugin-vue-components/resolvers'
import { channelAppLibraries } from './build/channelAppLibraries'

// https://vitejs.dev/config/
export default defineConfig(({ mode, command }) => {
  const env = loadEnv(mode, process.cwd(), '')
  const devBackend = env.SEALCHAT_DEV_BACKEND?.trim() || 'http://127.0.0.1:13212'
  const sdk = command === 'serve' && env.SEALCHAT_CLI_PATH
    ? resolve(env.SEALCHAT_CLI_PATH, 'packages/sdk/src')
    : fileURLToPath(new URL('./channel-sdk/src', import.meta.url))

  return {
    base: './',
    build: {
      assetsInlineLimit: 0,
      rollupOptions: {
        input: {
          main: fileURLToPath(new URL('./index.html', import.meta.url)),
          // 后台 PDF Render Surface：服务端在回环 Render Session 中提供，不经过 SPA。
          'log-pdf-render': fileURLToPath(new URL('./log-pdf-render.html', import.meta.url)),
        },
      },
    },
    worker: {
      format: 'es',
    },
    css: {
      preprocessorOptions: {
        scss: {
          api: 'modern-compiler',
        },
      },
    },
    plugins: [
      vue(),
      vueJsx(),
      AutoImport({
        imports: [
          'vue',
          {
            'naive-ui': [
              'useDialog',
              'useMessage',
              'useNotification',
              'useLoadingBar'
            ]
          }
        ]
      }),
      Components({
        resolvers: [NaiveUiResolver()]
      }),
      channelAppLibraries(fileURLToPath(new URL('.', import.meta.url))),
    ],
    resolve: {
      alias: {
        '@channel-sdk': sdk,
        '@': fileURLToPath(new URL('./src', import.meta.url))
      }
    },
    server: {
      port: 13211,
      strictPort: true,
      fs: {
        allow: [searchForWorkspaceRoot(process.cwd()), sdk],
      },
      proxy: {
        '/mcp': {
          target: devBackend,
          changeOrigin: true,
        },
        '/api': {
          target: devBackend,
          changeOrigin: true,
        },
        '/ws': {
          target: devBackend,
          changeOrigin: true,
          ws: true,
        },
        '/onebot': {
          target: devBackend,
          changeOrigin: true,
          ws: true,
        },
      },
    },
  }
})
