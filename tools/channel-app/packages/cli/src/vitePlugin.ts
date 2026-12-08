// Vite integration for Channel App projects. Builds use a relative base so
// one immutable tree works from the SealChat gateway, a CDN or the Dev Host;
// `@sealchat/channel-app-sdk` resolves to the canonical SDK source; and with
// `builtins.three` the bare `three` / `sealchat:three` imports stay external
// for the managed shell's import map (dev mode serves the same locked copy).
import fs from 'node:fs'
import path from 'node:path'
import type { ChannelAppManifestV1 } from '../../sdk/src/types'
import { CHANNEL_APP_THREE_VERSION, validateManifest } from '../../sdk/src/manifest'
// @ts-ignore -- plain ESM helper shared with the node scripts
import { dependencyPackageDir, toolRoot } from '../../../scripts/deps.mjs'

export const SDK_IMPORT = '@sealchat/channel-app-sdk'
const THREE_IMPORTS = ['three', 'sealchat:three']

export const readProjectManifest = (projectDir: string): ChannelAppManifestV1 => {
  const file = path.join(projectDir, 'manifest.json')
  if (!fs.existsSync(file)) throw new Error(`${file} not found`)
  return validateManifest(JSON.parse(fs.readFileSync(file, 'utf8')))
}

const threeModulePath = () => {
  const dir = dependencyPackageDir('three')
  const version = JSON.parse(fs.readFileSync(path.join(dir, 'package.json'), 'utf8')).version
  if (version !== CHANNEL_APP_THREE_VERSION) throw new Error(`ui/ has three ${version}; Channel Apps pin ${CHANNEL_APP_THREE_VERSION}`)
  return path.join(dir, 'build/three.module.js')
}

export function sealchatChannelApp(options: { projectDir: string }): any {
  const manifest = readProjectManifest(options.projectDir)
  const builtinThree = manifest.builtins?.three === CHANNEL_APP_THREE_VERSION
  let command: 'build' | 'serve' = 'build'
  return {
    name: 'sealchat-channel-app',
    enforce: 'pre',
    config(_config: unknown, env: { command: 'build' | 'serve' }) {
      command = env.command
      return {
        base: './',
        resolve: {
          alias: [
            { find: SDK_IMPORT, replacement: path.join(toolRoot, 'packages/sdk/src/index.ts') },
            { find: /^vue$/, replacement: path.join(dependencyPackageDir('vue'), 'dist/vue.runtime.esm-bundler.js') },
          ],
        },
        build: {
          modulePreload: { polyfill: false },
          rollupOptions: builtinThree ? { external: THREE_IMPORTS } : {},
        },
        server: { fs: { allow: [options.projectDir, path.join(toolRoot, 'packages/sdk')] } },
        define: { __VUE_OPTIONS_API__: 'true', __VUE_PROD_DEVTOOLS__: 'false', __VUE_PROD_HYDRATION_MISMATCH_DETAILS__: 'false' },
      }
    },
    resolveId(source: string) {
      if (!THREE_IMPORTS.includes(source)) return null
      if (!builtinThree) {
        if (source === 'sealchat:three') this.error('import "sealchat:three" needs builtins.three in manifest.json')
        return null
      }
      // Build: leave it to the runtime import map. Dev: serve the locked copy.
      return command === 'build' ? { id: source, external: true } : threeModulePath()
    },
    load(id: string) {
      if (/^node:/.test(id)) this.error(`Channel App frontend cannot import ${id}`)
      return null
    },
    generateBundle(_options: unknown, bundle: Record<string, any>) {
      for (const [name, chunk] of Object.entries(bundle)) {
        if (chunk.type !== 'chunk') continue
        for (const imported of chunk.imports as string[]) {
          if (imported.startsWith('node:')) this.error(`${name} imports ${imported}; Node modules are not available to Channel Apps`)
        }
      }
    },
  }
}
