#!/usr/bin/env node
// Generates the served SDK files from the canonical TypeScript source:
//   tools/channel-app/packages/sdk/src/iife.ts  -> api/embed/channel-embed-sdk.js
//   tools/channel-app/packages/sdk/src/index.ts -> api/embed/channel-app-sdk.mjs
// `--check` fails when the committed outputs differ from a fresh build.
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { loadToolDependency, repoRoot } from './deps.mjs'

const esbuild = loadToolDependency('esbuild')
const sdkRoot = path.join(repoRoot, 'tools/channel-app/packages/sdk')
const banner = '/* SealChat Channel Embed SDK v1. Generated from tools/channel-app/packages/sdk; do not edit or vendor this file. */'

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
  for (const output of sdkOutputs) {
    const text = await buildSDK(output)
    const target = path.join(repoRoot, output.out)
    const current = fs.existsSync(target) ? fs.readFileSync(target, 'utf8') : null
    if (check) {
      if (current !== text) {
        stale++
        console.error(`stale generated SDK: ${output.out} (run: npm --prefix tools/channel-app run build:sdk)`)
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
