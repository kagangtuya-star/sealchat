// channel-app <validate|build|pack|dev> [projectDir] [options]
import fs from 'node:fs'
import path from 'node:path'
import { buildApp } from './build'
import { startDev } from './dev'
import { packApp } from './pack'
import { readProjectManifest } from './vitePlugin'

const usage = `usage:
  channel-app validate [dir]
  channel-app build [dir] [--out <dir>]
  channel-app pack [dir] [--dist <dir>] [--out <zip>] [--no-build]
  channel-app dev [dir] [--port <n>] [--static]`

const option = (args: string[], name: string) => {
  const index = args.indexOf(name)
  return index >= 0 ? args[index + 1] : undefined
}

export async function main(argv: string[]) {
  const [command, ...rest] = argv
  const positional = rest.filter((arg, index) => !arg.startsWith('--') && !(index > 0 && ['--out', '--port', '--dist'].includes(rest[index - 1])))
  const projectDir = path.resolve(positional[0] || '.')
  switch (command) {
    case 'validate': {
      const manifest = readProjectManifest(projectDir)
      console.log(`manifest ok: ${manifest.id}@${manifest.version || '-'}`)
      return
    }
    case 'build': {
      const result = await buildApp(projectDir, { outDir: option(rest, '--out'), logLevel: 'info' })
      console.log(`built ${result.manifest.id} -> ${path.relative(process.cwd(), result.outDir) || '.'} (${result.files.length} files)`)
      return
    }
    case 'pack': {
      const distDir = path.resolve(option(rest, '--dist') || path.join(projectDir, 'dist'))
      if (!rest.includes('--no-build') || !fs.existsSync(path.join(distDir, 'manifest.json'))) await buildApp(projectDir, { outDir: distDir })
      const result = await packApp(distDir, { out: option(rest, '--out') })
      console.log(`packed ${result.entries.length} files -> ${path.relative(process.cwd(), result.zipPath)} (${result.bytes} bytes, sha256 ${result.sha256})`)
      return
    }
    case 'dev': {
      const port = Number(option(rest, '--port') || 5180)
      const session = await startDev(projectDir, { port, static: rest.includes('--static') })
      console.log(`Dev Host: ${session.http.url}/  (loopback only; Ctrl+C to stop)`)
      const stop = () => {
        // Shutdown is bounded: a lingering Vite/HMR socket must not keep the CLI alive.
        setTimeout(() => process.exit(0), 2000).unref()
        void session.close().finally(() => process.exit(0))
      }
      process.on('SIGINT', stop)
      process.on('SIGTERM', stop)
      return
    }
    default:
      console.log(usage)
      if (command && command !== 'help' && command !== '--help') process.exitCode = 1
  }
}
