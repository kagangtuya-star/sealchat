#!/usr/bin/env node
// Starter acceptance (DEV-01): copy each starter into a clean temporary
// directory with decoy secrets, then run dev (HTTP smoke), validate, build,
// check-backend (Goja), pack, inspect the ZIP and import it into a real
// SealChat world app through the Go test TestChannelAppStarterImportClosure
// (Local storage and an isolated fake S3 bucket). Nothing is published.
//
//   node scripts/verify-starter.mjs [--keep] [--skip-go]
//
// CHANNEL_APP_GO_TEST_FLAGS adds flags to that `go test` (for example an
// -overlay for a checkout whose unrelated tests do not compile).
import { spawn, spawnSync } from 'node:child_process'
import fs from 'node:fs'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'
import { loadToolDependency, repoRoot, toolRoot } from './deps.mjs'

const STARTERS = ['templates/basic', 'examples/external-sync']
const DECOY = 'decoy-secret-7f3a'
const keep = process.argv.includes('--keep')
const skipGo = process.argv.includes('--skip-go')
const cli = path.join(toolRoot, 'scripts/channel-app.mjs')
const work = fs.mkdtempSync(path.join(os.tmpdir(), 'channel-app-starter-'))
const report = []

const step = (name, ok, detail = '') => {
  report.push({ name, ok, detail })
  console.log(`${ok ? 'ok  ' : 'FAIL'} ${name}${detail ? ` - ${detail}` : ''}`)
  if (!ok) throw new Error(`${name} failed${detail ? `: ${detail}` : ''}`)
}

const runCli = (args) => {
  const result = spawnSync(process.execPath, [cli, ...args], { encoding: 'utf8', cwd: work, timeout: 300_000 })
  return { ok: result.status === 0, output: `${result.stdout || ''}${result.stderr || ''}`.trim() }
}

const freePort = () => new Promise((resolve, reject) => {
  const server = net.createServer()
  server.once('error', reject)
  server.listen(0, '127.0.0.1', () => { const { port } = server.address(); server.close(() => resolve(port)) })
})

// copyClean copies sources only and plants files that must never be packed.
const copyClean = (source, target) => {
  fs.cpSync(source, target, { recursive: true, filter: (file) => !/(^|[\\/])(node_modules|dist)([\\/]|$)/.test(path.relative(source, file)) })
  fs.writeFileSync(path.join(target, '.env'), `API_KEY=${DECOY}\n`)
  fs.mkdirSync(path.join(target, 'public'), { recursive: true })
  fs.writeFileSync(path.join(target, 'public/.env'), `API_KEY=${DECOY}\n`)
  fs.mkdirSync(path.join(target, 'node_modules/decoy'), { recursive: true })
  fs.writeFileSync(path.join(target, 'node_modules/decoy/index.js'), `export const key = '${DECOY}'\n`)
  fs.writeFileSync(path.join(target, 'dev/secrets.local.json'), JSON.stringify({ token: DECOY }))
}

// devSmoke starts `channel-app dev` (Vite + Dev Host), loads the host page
// and the app entry it points at, then stops the CLI.
async function devSmoke(dir) {
  const port = await freePort()
  const child = spawn(process.execPath, [cli, 'dev', dir, '--port', String(port)], { cwd: work, stdio: ['ignore', 'pipe', 'pipe'] })
  let output = ''
  child.stdout.on('data', (chunk) => { output += chunk })
  child.stderr.on('data', (chunk) => { output += chunk })
  const exited = new Promise((resolve) => child.once('exit', resolve))
  try {
    const started = Date.now()
    while (!/Dev Host: (http:\/\/\S+)/.test(output)) {
      if (child.exitCode !== null || Date.now() - started > 120_000) throw new Error(`dev did not start: ${output.slice(-500)}`)
      await new Promise((resolve) => setTimeout(resolve, 200))
    }
    const base = output.match(/Dev Host: (http:\/\/\S+?)\/?\s/)[1]
    const host = await fetch(`${base}/`)
    const html = await host.text()
    const entry = html.match(/"appEntryUrl":"([^"]+)"/)?.[1]
    if (host.status !== 200 || !entry) throw new Error(`host page ${host.status}`)
    const app = await fetch(entry)
    const appHtml = await app.text()
    if (app.status !== 200 || !/<script[^>]+type="module"/.test(appHtml)) throw new Error(`app entry ${app.status}`)
    if (/backend reload failed/.test(output)) throw new Error(output.slice(-500))
    return `${base} -> ${entry}`
  } finally {
    child.kill('SIGINT')
    await Promise.race([exited, new Promise((resolve) => setTimeout(resolve, 5000))])
    if (child.exitCode === null) child.kill('SIGKILL')
  }
}

function inspectZip(zipPath, hasBackend) {
  const { unzipSync, strFromU8 } = loadToolDependency('fflate')
  const files = unzipSync(fs.readFileSync(zipPath))
  const names = Object.keys(files).sort()
  const bad = names.filter((name) => /(^|\/)(node_modules|dev|src)\//.test(name) || /(^|\/)\.env/.test(name) || name.endsWith('.map') || name.endsWith('package.json'))
  if (bad.length) throw new Error(`unexpected entries: ${bad.join(', ')}`)
  if (!names.includes('manifest.json') || !names.some((name) => name.startsWith('frontend/'))) throw new Error('manifest or frontend missing')
  if (hasBackend !== names.includes('backend/worker.js')) throw new Error('backend/worker.js does not match manifest.backend')
  if (names.some((name) => strFromU8(files[name]).includes(DECOY))) throw new Error('a decoy secret was packed')
  return `${names.length} entries`
}

async function main() {
  const zips = []
  for (const starter of STARTERS) {
    const name = path.basename(starter)
    const dir = path.join(work, name)
    copyClean(path.join(toolRoot, starter), dir)
    const manifest = JSON.parse(fs.readFileSync(path.join(dir, 'manifest.json'), 'utf8'))
    const hasBackend = !!manifest.backend
    step(`${name}: clean copy`, !fs.existsSync(path.join(dir, 'dist')), dir)
    let dev = ''
    try { dev = await devSmoke(dir) } catch (error) { step(`${name}: dev`, false, error.message) }
    step(`${name}: dev`, true, dev)
    let result = runCli(['validate', dir])
    step(`${name}: validate`, result.ok, result.output.split('\n').pop())
    result = runCli(['build', dir])
    step(`${name}: build`, result.ok && fs.existsSync(path.join(dir, 'dist/manifest.json')), result.output.split('\n').pop())
    if (hasBackend) {
      result = runCli(['check-backend', dir, '--no-build'])
      step(`${name}: check-backend (Goja)`, result.ok, result.ok ? 'Goja checker accepted dist/backend/worker.js' : result.output.slice(-500))
    }
    const zipPath = path.join(work, `${name}.zip`)
    result = runCli(['pack', dir, '--no-build', '--out', zipPath])
    step(`${name}: pack`, result.ok && fs.existsSync(zipPath), result.output.split('\n').find((line) => line.startsWith('packed')) || result.output.slice(-300))
    step(`${name}: zip contents`, true, inspectZip(zipPath, hasBackend))
    zips.push(zipPath)
  }
  if (skipGo) {
    report.push({ name: 'import into SealChat', ok: false, detail: 'skipped (--skip-go): NOT verified' })
    console.log('SKIP import into SealChat (--skip-go): not verified')
    return
  }
  const flags = (process.env.CHANNEL_APP_GO_TEST_FLAGS || '').split(/\s+/).filter(Boolean)
  const go = spawnSync(process.execPath, [path.join(toolRoot, 'scripts/test-go.mjs'), 'service', ...flags, '-run', '^TestChannelAppStarterImportClosure$', '-count=1', '-v'], {
    cwd: repoRoot, encoding: 'utf8', timeout: 600_000,
    env: { ...process.env, GOFLAGS: process.env.GOFLAGS || '-mod=readonly', CHANNEL_APP_STARTER_ZIPS: zips.join(path.delimiter) },
  })
  const output = `${go.stdout || ''}${go.stderr || ''}`
  if (go.error?.code === 'ENOENT') step('import into SealChat', false, 'go toolchain not found')
  const passed = (output.match(/--- PASS: TestChannelAppStarterImportClosure\/\S+/g) || []).map((line) => line.replace('--- PASS: TestChannelAppStarterImportClosure/', ''))
  const ok = go.status === 0 && !/--- SKIP/.test(output) && passed.length === zips.length * 2
  step('import into SealChat (Local + fake S3)', ok, ok ? passed.join(', ') : output.split('\n').filter((line) => /FAIL|SKIP|error|_test\.go/.test(line)).slice(0, 20).join('\n'))
}

try {
  await main()
  const failed = report.filter((item) => !item.ok)
  console.log(`\nverify-starter: ${report.length - failed.length}/${report.length} steps ok${failed.length ? `, not verified: ${failed.map((item) => item.name).join(', ')}` : ''}`)
  process.exitCode = failed.length ? 1 : 0
} catch (error) {
  console.error(`verify-starter: ${error.message}`)
  process.exitCode = 1
} finally {
  if (keep) console.log(`kept ${work}`)
  else fs.rmSync(work, { recursive: true, force: true })
}
