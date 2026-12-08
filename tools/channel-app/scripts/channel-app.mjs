#!/usr/bin/env node
// CLI launcher: bundles packages/cli/src with the esbuild locked in ui/ and
// runs it. No separate install step.
import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { loadToolDependency, toolRoot } from './deps.mjs'

const esbuild = loadToolDependency('esbuild')
const outfile = path.join(toolRoot, 'dist/cli/main.mjs')
await esbuild.build({
  entryPoints: [path.join(toolRoot, 'packages/cli/src/main.ts')],
  outfile,
  bundle: true,
  platform: 'node',
  format: 'esm',
  target: 'node20',
  packages: 'external',
  sourcemap: 'inline',
  logLevel: 'warning',
})
const { main } = await import(pathToFileURL(outfile).href)
try {
  await main(process.argv.slice(2))
} catch (error) {
  console.error(error instanceof Error ? error.message : error)
  process.exit(1)
}
