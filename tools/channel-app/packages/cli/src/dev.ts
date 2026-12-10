// `channel-app dev`: Dev Runtime + Dev Host for one project. By default the
// app runs from Vite (HMR); `--static` serves a fresh `build` output the same
// way SealChat's managed shell does.
import fs from 'node:fs'
import path from 'node:path'
import { createDevServer, type DevServer } from '../../dev-runtime/src/index'
import { startDevHttpServer, type DevHttpServer } from '../../dev-runtime/src/http'
import { loadScenario, readScenario, type ScenarioFile } from '../../dev-runtime/src/scenario'
// @ts-ignore -- plain ESM helper shared with the node scripts
import { dependencyPackageDir, importToolDependency, toolRoot } from '../../../scripts/deps.mjs'
import { buildApp, bundleWorker, findWorkerSource } from './build'
import { readProjectManifest, sealchatChannelApp } from './vitePlugin'
import type { BackendLimits } from '../../dev-runtime/src/backend'

export async function buildDevHost(outDir = path.join(toolRoot, 'dist/dev-host')) {
  const vite = await importToolDependency('vite')
  const vue = (await importToolDependency('@vitejs/plugin-vue')).default
  const root = path.join(toolRoot, 'packages/dev-host')
  await vite.build({
    root,
    base: '/__host/',
    configFile: false,
    logLevel: 'warn',
    plugins: [vue()],
    resolve: { alias: [{ find: /^vue$/, replacement: path.join(dependencyPackageDir('vue'), 'dist/vue.runtime.esm-bundler.js') }] },
    define: { __VUE_OPTIONS_API__: 'true', __VUE_PROD_DEVTOOLS__: 'false', __VUE_PROD_HYDRATION_MISMATCH_DETAILS__: 'false' },
    build: { outDir, emptyOutDir: true },
  })
  return outDir
}

export const defaultScenario = (manifestPath: string): ScenarioFile => ({
  users: { alice: 'Alice', bob: 'Bob', carol: 'Carol' },
  worlds: [{
    id: 'W', name: 'Dev World',
    channels: [{ id: 'C1', name: 'C1' }, { id: 'C2', name: 'C2' }],
    roles: { alice: 'owner', bob: 'member', carol: 'spectator' },
    apps: [{ manifest: manifestPath, approve: 'all', instances: [{ id: 'app', scope: 'world' }] }],
  }],
  clients: [
    { id: 'alice', userId: 'alice', worldId: 'W', channelId: 'C1' },
    { id: 'bob', userId: 'bob', worldId: 'W', channelId: 'C1' },
    { id: 'carol', userId: 'carol', worldId: 'W', channelId: 'C2' },
  ],
})

export interface DevSession {
  runtime: DevServer
  http: DevHttpServer
  close(): Promise<void>
}

export async function startDev(projectDir: string, options: { port?: number; static?: boolean; appDir?: string; scenario?: string; hostDir?: string; seed?: number; limits?: Partial<BackendLimits> } = {}): Promise<DevSession> {
  projectDir = path.resolve(projectDir)
  const manifest = readProjectManifest(projectDir)
  const runtime = createDevServer({ clock: 'real', seed: options.seed ?? 1, backendLimits: options.limits })
  const scenarioFile = options.scenario || path.join(projectDir, 'dev/scenario.json')
  loadScenario(runtime, fs.existsSync(scenarioFile) ? readScenario(scenarioFile) : defaultScenario('manifest.json'), projectDir)
  const backend = await watchBackend(projectDir, manifest.id, runtime)
  const hostDir = options.hostDir || await buildDevHost()
  let appDir = options.appDir
  let vite: any = null
  let appUrl: string | undefined
  if (!appDir && options.static) appDir = path.join((await buildApp(projectDir, { limits: runtime.backendLimits })).outDir, 'frontend')
  if (!appDir) {
    const { createServer } = await importToolDependency('vite')
    const vue = (await importToolDependency('@vitejs/plugin-vue')).default
    vite = await createServer({
      root: projectDir, configFile: false, logLevel: 'warn',
      cacheDir: path.join(toolRoot, 'dist/.vite', manifest.id),
      plugins: [sealchatChannelApp({ projectDir }), vue()],
      // The app iframe has an opaque origin; module requests need public CORS.
      server: { host: '127.0.0.1', port: 0, cors: { origin: '*' } },
    })
    await vite.listen()
    appUrl = vite.resolvedUrls.local[0]
  }
  const http = await startDevHttpServer({ server: runtime, hostDir, appDir, appUrl, manifest, threeDir: path.join(dependencyPackageDir('three'), 'build'), port: options.port, reverseToken: process.env.SEALCHAT_DEV_BACKEND_TOKEN })
  return {
    runtime, http,
    async close() {
      backend?.close()
      await http.close()
      await vite?.close()
      runtime.close()
    },
  }
}

// watchBackend bundles backend/worker.(ts|js) into the Dev Runtime and
// reloads it on change (backend HMR): each successful rebuild starts a new
// generation, so running executions end with CONTEXT_CHANGED like an update.
async function watchBackend(projectDir: string, appId: string, runtime: DevServer) {
  const source = findWorkerSource(projectDir)
  if (!source) return null
  const target = path.join(toolRoot, 'dist/.backend', appId, 'worker.js')
  const apps = () => [...runtime.worlds.values()].flatMap((world) => [...world.apps.values()]).filter((app) => app.appId === appId && app.manifest.backend)
  const load = async () => {
    try {
      const code = await bundleWorker(source, target, runtime.backendLimits)
      apps().forEach((app) => app.setBackend(code))
      runtime.record({ dir: 'backend', message: 'backend/worker.js loaded' })
    } catch (error: any) {
      console.error(`backend reload failed: ${error.message || error}`)
      runtime.record({ dir: 'backend', error: 'INVALID_PARAMS', message: String(error.message || error).slice(0, 500) })
    }
  }
  await load()
  let timer: ReturnType<typeof setTimeout> | null = null
  const watcher = fs.watch(path.join(projectDir, 'backend'), { recursive: true }, () => {
    if (timer) clearTimeout(timer)
    timer = setTimeout(() => { timer = null; void load() }, 150)
  })
  return { close() { if (timer) clearTimeout(timer); watcher.close() } }
}
