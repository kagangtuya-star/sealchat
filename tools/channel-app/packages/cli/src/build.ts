// `channel-app build`: Vite frontend with relative base into dist/frontend,
// optional backend/worker.(ts|js) bundled into a single classic-script
// dist/backend/worker.js (no import/export; Goja runs it as a script),
// manifest copied and checked against the produced files.
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { CHANNEL_APP_BACKEND_ENTRY } from '../../sdk/src/manifest'
import { defaultBackendLimits, normalizeBackendLimits, validateBackend, type BackendLimits } from '../../dev-runtime/src/backend'
// @ts-ignore -- plain ESM helper shared with the node scripts
import { importToolDependency, loadToolDependency, repoRoot, toolRoot } from '../../../scripts/deps.mjs'
import { readProjectManifest, sealchatChannelApp } from './vitePlugin'

export const WORKER_MAX_BYTES = defaultBackendLimits().maxSourceBytes

// Offline tools cannot discover deployment policy. --limits supplies a JSON
// object with the same numeric keys as config.yaml's channelApp section.
export const readBackendLimits = (file?: string): BackendLimits => {
  if (!file) return defaultBackendLimits()
  const value = JSON.parse(fs.readFileSync(path.resolve(file), 'utf8'))
  return normalizeBackendLimits(value?.channelApp || value || {})
}

export interface BuildResult {
  outDir: string
  manifest: ReturnType<typeof readProjectManifest>
  files: string[]
}

export const listFiles = (root: string, base = root): string[] => {
  if (!fs.existsSync(root)) return []
  return fs.readdirSync(root, { withFileTypes: true }).flatMap((entry) => {
    const full = path.join(root, entry.name)
    if (entry.isSymbolicLink()) throw new Error(`symlink in build output: ${path.relative(base, full)}`)
    return entry.isDirectory() ? listFiles(full, base) : [path.relative(base, full).split(path.sep).join('/')]
  }).sort()
}

const NODE_BUILTINS = new Set(['assert', 'buffer', 'child_process', 'cluster', 'crypto', 'dgram', 'dns', 'events', 'fs', 'http', 'http2', 'https', 'module', 'net', 'os', 'path', 'perf_hooks', 'process', 'querystring', 'readline', 'stream', 'string_decoder', 'timers', 'tls', 'tty', 'url', 'util', 'v8', 'vm', 'worker_threads', 'zlib'])

// Absolute-path references break inside the content-addressed tree.
export const checkStaticReferences = (frontendDir: string, files: string[]) => {
  const problems: string[] = []
  for (const file of files.filter((name) => /\.(html?|css)$/i.test(name))) {
    const text = fs.readFileSync(path.join(frontendDir, file), 'utf8')
    const pattern = /\b(?:src|href)\s*=\s*["'](\/(?!\/)[^"']*)["']|url\(\s*["']?(\/(?!\/)[^"')]*)["']?\s*\)/gi
    for (const match of text.matchAll(pattern)) problems.push(`${file}: absolute reference ${match[1] || match[2]} (use relative paths or assets.url())`)
  }
  return problems
}

export async function buildApp(projectDir: string, options: { outDir?: string; logLevel?: 'info' | 'warn' | 'silent'; limits?: Partial<BackendLimits> } = {}): Promise<BuildResult> {
  projectDir = path.resolve(projectDir)
  const manifest = readProjectManifest(projectDir)
  const outDir = path.resolve(options.outDir || path.join(projectDir, 'dist'))
  const frontendDir = path.join(outDir, 'frontend')
  fs.rmSync(outDir, { recursive: true, force: true })
  const vite = await importToolDependency('vite')
  const vue = (await importToolDependency('@vitejs/plugin-vue')).default
  await vite.build({
    root: projectDir,
    configFile: false,
    // Keep Vite's cache out of the author's project.
    cacheDir: path.join(toolRoot, 'dist/.vite', manifest.id),
    logLevel: options.logLevel || 'warn',
    plugins: [sealchatChannelApp({ projectDir }), vue()],
    build: { outDir: frontendDir, emptyOutDir: true, assetsDir: 'static', sourcemap: false },
  })
  const entry = manifest.frontend.entry.replace(/^frontend\//, '')
  if (!fs.existsSync(path.join(frontendDir, entry))) throw new Error(`frontend.entry ${manifest.frontend.entry} was not produced by the build`)
  const frontendFiles = listFiles(frontendDir)
  const problems = checkStaticReferences(frontendDir, frontendFiles)
  if (problems.length) throw new Error(problems.join('\n'))

  const workerSource = findWorkerSource(projectDir)
  if (manifest.backend && !workerSource) throw new Error('manifest.backend is set but backend/worker.ts|js is missing')
  if (!manifest.backend && workerSource) throw new Error('backend/worker exists but manifest.backend is not declared')
  if (workerSource) await bundleWorker(workerSource, path.join(outDir, CHANNEL_APP_BACKEND_ENTRY), options.limits)
  fs.writeFileSync(path.join(outDir, 'manifest.json'), `${JSON.stringify(manifest, null, 2)}\n`)
  return { outDir, manifest, files: listFiles(outDir) }
}

export const findWorkerSource = (projectDir: string) => ['backend/worker.ts', 'backend/worker.js'].map((file) => path.join(projectDir, file)).find((file) => fs.existsSync(file))

// bundleWorker produces the single-file worker and checks it with the Node
// adapter (registration and initialization). Goja compatibility is checked
// separately by `channel-app check-backend` and on server import.
export async function bundleWorker(workerSource: string, target: string, overrides?: Partial<BackendLimits>) {
  const limits = normalizeBackendLimits(overrides)
  const esbuild = loadToolDependency('esbuild')
  await esbuild.build({
    entryPoints: [workerSource], outfile: target, bundle: true, format: 'iife', platform: 'neutral', target: 'es2020',
    sourcemap: false, legalComments: 'none', logLevel: 'silent',
    plugins: [{
      name: 'no-node',
      setup(build: any) {
        build.onResolve({ filter: /.*/ }, (args: any) => {
          const bare = args.path.replace(/^node:/, '').split('/')[0]
          if (args.path.startsWith('node:') || NODE_BUILTINS.has(bare)) return { errors: [{ text: `backend cannot import ${args.path}` }] }
          return null
        })
      },
    }],
  })
  if (fs.statSync(target).size > limits.maxSourceBytes) throw new Error(`backend/worker.js exceeds ${limits.maxSourceBytes} bytes`)
  const source = fs.readFileSync(target, 'utf8')
  try {
    validateBackend(source, limits)
  } catch (error: any) {
    throw new Error(`backend/worker.js failed to initialize: ${error.code || ''} ${error.message || error}`.trim())
  }
  return source
}

// checkBackendWithGoja runs the locked Goja checker (tools/channel-app/checker)
// on a built worker. Without a Go toolchain the check is reported as not run;
// a worker is never called Goja compatible on the Node adapter alone.
export function checkBackendWithGoja(workerFile: string, limitsFile?: string): { ran: boolean; ok: boolean; output: string } {
  const result = spawnSync('go', ['run', './tools/channel-app/checker', ...(limitsFile ? ['-limits', path.resolve(limitsFile)] : []), path.resolve(workerFile)], {
    cwd: repoRoot, encoding: 'utf8', env: { ...process.env, GOFLAGS: '-mod=readonly' },
  })
  if ((result.error as any)?.code === 'ENOENT') return { ran: false, ok: false, output: 'go toolchain not found; Goja check not run' }
  return { ran: true, ok: result.status === 0, output: (result.stdout || '') + (result.stderr || '') }
}
