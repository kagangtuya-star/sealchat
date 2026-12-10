// Compile the normal package sources with the Channel App acceptance tests.
// Unrelated local-only *_test.go files need not compile for this focused run.
import { execFileSync, spawnSync } from 'node:child_process'
import path from 'node:path'
import { repoRoot } from './deps.mjs'

const [pkg, ...flags] = process.argv.slice(2)
if (!['api', 'service'].includes(pkg)) throw new Error('expected api or service')
const cwd = path.join(repoRoot, pkg)
const meta = JSON.parse(execFileSync('go', ['list', '-json', '.'], { cwd, encoding: 'utf8' }))
const tests = meta.TestGoFiles.filter(name => /^(channel_app|channel_extension|embed_package|embed_assets).*_test\.go$/.test(name))
if (!tests.includes('channel_app_external_test.go')) throw new Error('missing external gateway tests')
const run = spawnSync('go', ['test', ...flags, ...meta.GoFiles, ...(meta.CgoFiles ?? []), ...tests], { cwd, stdio: 'inherit' })
process.exitCode = run.status ?? 1
