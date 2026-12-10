#!/usr/bin/env node
// Bundles tests/*.test.ts (and their TS imports) with the esbuild locked in
// ui/, then runs them with node:test. Usage:
//   node scripts/run-tests.mjs            # headless suites
//   node scripts/run-tests.mjs --browser  # tests/*.browser.test.ts (real Chrome)
//   node scripts/run-tests.mjs --only backend-parity  # one suite by file name
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { loadToolDependency, toolRoot } from './deps.mjs'

const esbuild = loadToolDependency('esbuild')
const browser = process.argv.includes('--browser')
const onlyIndex = process.argv.indexOf('--only')
const only = onlyIndex >= 0 ? process.argv[onlyIndex + 1] : ''
const testsDir = path.join(toolRoot, 'tests')
const outDir = path.join(toolRoot, 'dist', browser ? 'browser-tests' : 'tests')
const entries = fs.readdirSync(testsDir)
  .filter((name) => (browser ? name.endsWith('.browser.test.ts') : name.endsWith('.test.ts') && !name.endsWith('.browser.test.ts')))
  .filter((name) => !only || name.replace(/(\.browser)?\.test\.ts$/, '') === only)
  .map((name) => path.join(testsDir, name))
if (!entries.length) {
  console.error('no test files found')
  process.exit(1)
}
fs.rmSync(outDir, { recursive: true, force: true })
await esbuild.build({
  entryPoints: entries,
  outdir: outDir,
  outExtension: { '.js': '.mjs' },
  bundle: true,
  platform: 'node',
  format: 'esm',
  target: 'node20',
  sourcemap: 'inline',
  packages: 'external',
  logLevel: 'warning',
  banner: { js: "import { createRequire as __cr } from 'node:module'; const require = __cr(import.meta.url);" },
})
const files = fs.readdirSync(outDir).filter((name) => name.endsWith('.mjs')).map((name) => path.join(outDir, name))
const result = spawnSync(process.execPath, ['--test', '--test-concurrency=1', ...files], { stdio: 'inherit', cwd: toolRoot })
process.exit(result.status ?? 1)
