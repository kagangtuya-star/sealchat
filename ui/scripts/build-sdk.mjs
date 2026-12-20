#!/usr/bin/env node
// Only --sync reads a CLI checkout. CI verifies the committed snapshot offline.
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { createHash } from 'node:crypto'
import { spawnSync } from 'node:child_process'
import esbuild from 'esbuild'

const repoRoot = fileURLToPath(new URL('../../', import.meta.url))
const sdkRoot = path.join(repoRoot, 'ui/channel-sdk')
const banner = '/* SealChat Channel Embed SDK v1. Generated from ui/channel-sdk; do not edit. */'

function snapshot(root) {
  const files = new Map()
  const hash = createHash('sha256')
  for (const dir of ['src', 'fixtures', 'schema']) {
    for (const name of fs.readdirSync(path.join(root, dir)).sort()) {
      if (!/\.(ts|json)$/.test(name)) continue
      const key = `${dir}/${name}`
      const text = fs.readFileSync(path.join(root, key), 'utf8').replace(/\r\n/g, '\n')
      files.set(key, text)
      hash.update(key).update('\0').update(text).update('\0')
    }
  }
  return { files, sha256: hash.digest('hex') }
}

function syncSnapshot(lock) {
  const cli = path.resolve(process.env.SEALCHAT_CLI_PATH || path.join(repoRoot, 'tools/sealchat-cli'))
  const pkg = JSON.parse(fs.readFileSync(path.join(cli, 'package.json'), 'utf8'))
  if (pkg.name !== '@sealchat/cli') throw Error(`Invalid CLI: ${cli}`)
  const source = snapshot(path.join(cli, 'packages/sdk'))
  const git = (...args) => spawnSync('git', ['-C', cli, ...args], { encoding: 'utf8' }).stdout?.trim()
  const meta = { version: pkg.version, commit: git('rev-parse', 'HEAD') || null,
    dirty: Boolean(git('status', '--porcelain', '--', 'packages/sdk')), sha256: source.sha256 }
  if (fs.existsSync(lock)) {
    const old = snapshot(sdkRoot)
    if (old.sha256 !== JSON.parse(fs.readFileSync(lock, 'utf8')).sha256) throw Error('Snapshot edited locally; reconcile before syncing')
    for (const key of old.files.keys()) if (!source.files.has(key)) fs.unlinkSync(path.join(sdkRoot, key))
  }
  for (const [key, text] of source.files) {
    fs.mkdirSync(path.dirname(path.join(sdkRoot, key)), { recursive: true })
    fs.writeFileSync(path.join(sdkRoot, key), text)
  }
  fs.writeFileSync(lock, JSON.stringify(meta, null, 2) + '\n')
}

export const sdkOutputs = [
  { entry: 'src/iife.ts', format: 'iife', out: 'api/embed/channel-embed-sdk.js' },
  { entry: 'src/index.ts', format: 'esm', out: 'api/embed/channel-app-sdk.mjs' },
]

export async function buildSDK(output) {
  const result = await esbuild.build({
    entryPoints: [path.join(sdkRoot, output.entry)],
    // Path comments in the output must not depend on the caller's cwd.
    absWorkingDir: repoRoot,
    bundle: true,
    write: false,
    format: output.format,
    platform: 'browser',
    target: 'es2020',
    charset: 'utf8',
    legalComments: 'none',
    banner: { js: banner },
    logLevel: 'silent',
  })
  return result.outputFiles[0].text
}

async function main() {
  const check = process.argv.includes('--check')
  let stale = 0
  const lock = path.join(sdkRoot, 'snapshot.json')
  if (!check && process.argv.includes('--sync')) syncSnapshot(lock)
  if (snapshot(sdkRoot).sha256 !== JSON.parse(fs.readFileSync(lock, 'utf8')).sha256) throw Error('Invalid SDK snapshot; run npm run sdk:sync')
  for (const output of sdkOutputs) {
    const text = await buildSDK(output)
    const target = path.join(repoRoot, output.out)
    const current = fs.existsSync(target) ? fs.readFileSync(target, 'utf8') : null
    if (check) {
      if (current !== text) {
        stale++
        console.error(`stale generated SDK: ${output.out} (run: npm --prefix ui run sdk:build)`)
      }
      continue
    }
    if (current !== text) fs.writeFileSync(target, text)
    console.log(`${current === text ? 'unchanged' : 'wrote'} ${output.out}`)
  }
  if (stale) process.exit(1)
}

if (process.argv[1] && fileURLToPath(import.meta.url) === path.resolve(process.argv[1])) {
  main().catch((error) => { console.error(error); process.exit(1) })
}
