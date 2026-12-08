// Channel App tools reuse dependencies already locked by ui/ (esbuild, vite,
// @vitejs/plugin-vue, vue, fflate, three). They never install packages of
// their own.
import fs from 'node:fs'
import { createRequire } from 'node:module'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

// Bundled CLI/test code imports this module too, so locate the workspace by
// walking up instead of trusting the bundle's own location.
const findToolRoot = (start) => {
  let dir = start
  for (;;) {
    if (fs.existsSync(path.join(dir, 'scripts', 'deps.mjs')) && fs.existsSync(path.join(dir, 'packages', 'sdk'))) return dir
    const parent = path.dirname(dir)
    if (parent === dir) throw new Error('cannot locate tools/channel-app')
    dir = parent
  }
}

export const toolRoot = findToolRoot(path.dirname(fileURLToPath(import.meta.url)))
export const repoRoot = path.resolve(toolRoot, '../..')
export const uiRoot = path.join(repoRoot, 'ui')
const uiRequire = createRequire(path.join(uiRoot, 'package.json'))

const missing = (name, error) => new Error(`Channel App tools need "${name}" from ui/node_modules; run your package manager in ui/ first (${error.message})`)

export function loadToolDependency(name) {
  try {
    return uiRequire(name)
  } catch (error) {
    throw missing(name, error)
  }
}

export function resolveToolDependency(name) {
  try {
    return uiRequire.resolve(name)
  } catch (error) {
    throw missing(name, error)
  }
}

// importToolDependency loads the ESM build of a ui/ dependency.
export async function importToolDependency(name) {
  const pkgPath = packageJSONPath(name)
  const pkg = JSON.parse(fs.readFileSync(pkgPath, 'utf8'))
  const pick = (entry) => typeof entry === 'string' ? entry : entry?.node ? pick(entry.node) : entry?.import ? pick(entry.import) : entry?.default ? pick(entry.default) : null
  const relative = pick(pkg.exports?.['.'] ?? pkg.exports) || pkg.module || pkg.main
  return import(pathToFileURL(path.join(path.dirname(pkgPath), relative)).href)
}

// Some packages do not export ./package.json; walk up from the entry file.
function packageJSONPath(name) {
  let dir = path.dirname(resolveToolDependency(name))
  for (;;) {
    const candidate = path.join(dir, 'package.json')
    if (fs.existsSync(candidate) && JSON.parse(fs.readFileSync(candidate, 'utf8')).name === name) return candidate
    const parent = path.dirname(dir)
    if (parent === dir) throw new Error(`cannot locate package.json of ${name}`)
    dir = parent
  }
}

export const dependencyPackageDir = (name) => path.dirname(packageJSONPath(name))
