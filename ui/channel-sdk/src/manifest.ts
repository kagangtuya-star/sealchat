// Manifest v1 checks for authoring tools (CLI build/pack and Dev Runtime).
// They mirror parseChannelAppManifest in service/embed_package.go; both sides
// run fixtures/contract-v1.json so they cannot drift silently. The server
// always validates again on import.
import type { ChannelAppManifestV1 } from './types'

export const CHANNEL_APP_MANIFEST_KIND = 'sealchat-channel-app'
export const CHANNEL_APP_BACKEND_ENTRY = 'backend/worker.js'
export const CHANNEL_APP_THREE_VERSION = '0.185.1'

export const CHANNEL_EXTENSION_CAPABILITIES = [
  'context.read', 'user.read', 'members.read', 'world.admins.read', 'characters.read', 'characterCard.read', 'characterCard.write',
  'permissions.read', 'storage.read', 'storage.write', 'events.subscribe', 'events.publish', 'messages.send', 'attachments.upload',
  'attachments.read', 'attachments.replace', 'attachments.delete', 'attachments.manage',
  'theater.dialogue.subscribe', 'theater.character.read',
  'notes.read', 'notes.write', 'notes.push', 'clues.read', 'clues.write', 'clues.publish',
  'notifications.read', 'notifications.show', 'notifications.push',
] as const
export const CHANNEL_APP_FRONTEND_CAPABILITIES = [...CHANNEL_EXTENSION_CAPABILITIES, 'backend.call'] as const
export const CHANNEL_APP_BACKEND_CAPABILITIES = [
  'realtime', 'state', 'permissions.read', 'members.read', 'storage.read', 'storage.write', 'events.subscribe', 'events.publish', 'messages.send',
  'secrets.read', 'net.fetch', 'net.websocket', 'external.rest', 'external.ws', 'platform.reverse',
] as const

const ID_PATTERN = /^[A-Za-z0-9._-]{1,100}$/
const CONFIG_KEY_PATTERN = /^[A-Za-z][A-Za-z0-9_.-]{0,63}$/
const TOPIC_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,63}$/
const TOP_LEVEL = ['schemaVersion', 'kind', 'id', 'name', 'version', 'frontend', 'backend', 'configSchema', 'network', 'builtins', 'interop']
const FRONTEND_KEYS = ['entry', 'capabilities', 'presentation']
const PRESENTATION_VALUES: Record<string, string[]> = {
  background: ['default', 'transparent'],
  chrome: ['default', 'minimal', 'frameless'],
  interaction: ['interactive', 'display'],
}
const BACKEND_KEYS = ['entry', 'defaultScope', 'activation', 'subscriptions', 'capabilities']
const CONFIG_FIELD_KEYS = ['type', 'default', 'required', 'secret']

export class ManifestError extends Error {
  constructor(message: string) {
    super(message)
    this.name = 'ManifestError'
  }
}

// A declaration (not an arrow) so `never` narrows at call sites.
function fail(message: string): never { throw new ManifestError(message) }
const isObject = (value: unknown): value is Record<string, any> => !!value && typeof value === 'object' && !Array.isArray(value)
const onlyKeys = (value: Record<string, unknown>, keys: string[], where: string) => {
  for (const key of Object.keys(value)) if (!keys.includes(key)) fail(`${where} has unknown field "${key}"`)
}
const stringList = (value: unknown, where: string) => {
  if (value === undefined || value === null) return [] as string[]
  if (!Array.isArray(value) || value.some((item) => typeof item !== 'string')) fail(`${where} must be a string array`)
  return value as string[]
}
const capabilityList = (value: unknown, known: readonly string[], side: string) => {
  const list = stringList(value, `${side}.capabilities`)
  if (list.length > 64) fail(`${side}.capabilities has too many entries`)
  const seen = new Set<string>()
  for (const capability of list) {
    if (!known.includes(capability)) fail(`${side}.capabilities has unknown capability ${capability}`)
    if (seen.has(capability)) fail(`${side}.capabilities repeats ${capability}`)
    seen.add(capability)
  }
}
const validOrigin = (origin: string) => {
  if (origin.length > 200 || !/^https?:\/\//.test(origin)) return false
  const rest = origin.slice(origin.indexOf('://') + 3)
  return rest !== '' && !/[/?#@ \\]/.test(rest)
}

export function validateManifest(input: unknown): ChannelAppManifestV1 {
  if (!isObject(input)) fail('manifest.json must be a JSON object')
  const manifest = input as Record<string, any>
  onlyKeys(manifest, TOP_LEVEL, 'manifest')
  if (manifest.schemaVersion !== 1) fail(`unsupported schemaVersion ${manifest.schemaVersion}`)
  if (manifest.kind !== CHANNEL_APP_MANIFEST_KIND) fail(`kind must be ${CHANNEL_APP_MANIFEST_KIND}`)
  if (typeof manifest.id !== 'string' || !ID_PATTERN.test(manifest.id)) fail('id must be 1-100 letters, digits, dot, underscore or hyphen')
  const name = typeof manifest.name === 'string' ? manifest.name.trim() : ''
  if (!name || [...name].length > 100) fail('name must be 1-100 characters')
  if (manifest.version !== undefined && (typeof manifest.version !== 'string' || !manifest.version.trim() || manifest.version.length > 100)) fail('version must be a non-empty display string')
  if (!isObject(manifest.frontend) || typeof manifest.frontend.entry !== 'string' || !manifest.frontend.entry.trim()) fail('frontend.entry is required')
  onlyKeys(manifest.frontend, FRONTEND_KEYS, 'frontend')
  if (!manifest.frontend.entry.startsWith('frontend/') || !/\.html?$/i.test(manifest.frontend.entry)) fail('frontend.entry must be an HTML file under frontend/')
  capabilityList(manifest.frontend.capabilities, CHANNEL_APP_FRONTEND_CAPABILITIES, 'frontend')
  if (manifest.frontend.presentation !== undefined && manifest.frontend.presentation !== null) {
    const presentation = manifest.frontend.presentation
    if (!isObject(presentation)) fail('frontend.presentation must be an object')
    onlyKeys(presentation, [...Object.keys(PRESENTATION_VALUES), 'bleedPercent'], 'frontend.presentation')
    for (const [key, allowed] of Object.entries(PRESENTATION_VALUES)) {
      if (presentation[key] !== undefined && !allowed.includes(presentation[key])) fail(`frontend.presentation.${key} must be ${allowed.join(' or ')}`)
    }
    const bleed = presentation.bleedPercent
    if (bleed !== undefined && (typeof bleed !== 'number' || !Number.isFinite(bleed) || bleed < 0 || bleed > 100)) fail('frontend.presentation.bleedPercent must be 0-100')
  }
  if (manifest.backend !== undefined && manifest.backend !== null) {
    const backend = manifest.backend
    if (!isObject(backend)) fail('backend must be an object')
    onlyKeys(backend, BACKEND_KEYS, 'backend')
    if (backend.entry !== CHANNEL_APP_BACKEND_ENTRY) fail(`backend.entry must be ${CHANNEL_APP_BACKEND_ENTRY}`)
    if (backend.defaultScope !== undefined && backend.defaultScope !== '' && backend.defaultScope !== 'world' && backend.defaultScope !== 'channel') fail('backend.defaultScope must be world or channel')
    if (backend.activation !== undefined && backend.activation !== '' && backend.activation !== 'on-demand' && backend.activation !== 'startup') fail('backend.activation must be on-demand or startup')
    const subscriptions = stringList(backend.subscriptions, 'backend.subscriptions')
    if (subscriptions.length > 64) fail('backend.subscriptions has too many entries')
    if (subscriptions.some((topic) => !TOPIC_PATTERN.test(topic))) fail('backend.subscriptions has an invalid topic')
    capabilityList(backend.capabilities, CHANNEL_APP_BACKEND_CAPABILITIES, 'backend')
    if (backend.capabilities?.includes('state') && manifest.frontend.capabilities?.some((c: string) => c === 'storage.read' || c === 'storage.write'))
      fail('backend.state cannot be combined with direct frontend storage access')
  }
  if (manifest.configSchema !== undefined && manifest.configSchema !== null) {
    if (!isObject(manifest.configSchema)) fail('configSchema must be an object')
    const entries = Object.entries(manifest.configSchema)
    if (entries.length > 64) fail('configSchema has too many fields')
    for (const [key, field] of entries) {
      if (!CONFIG_KEY_PATTERN.test(key)) fail(`configSchema key ${key} is invalid`)
      if (!isObject(field)) fail(`configSchema.${key} must be an object`)
      onlyKeys(field, CONFIG_FIELD_KEYS, `configSchema.${key}`)
      if (field.type !== 'string' && field.type !== 'number' && field.type !== 'boolean') fail(`configSchema.${key}.type must be string/number/boolean`)
      if (field.secret && (field.type !== 'string' || field.default !== undefined)) fail(`secret config ${key} must be a string without default`)
      if (field.default !== undefined && field.default !== null && typeof field.default !== field.type) fail(`configSchema.${key}.default type mismatch`)
    }
  }
  if (manifest.network !== undefined && manifest.network !== null) {
    if (!isObject(manifest.network)) fail('network must be an object')
    onlyKeys(manifest.network, ['origins'], 'network')
    const origins = stringList(manifest.network.origins, 'network.origins')
    if (origins.length > 32) fail('network.origins has too many entries')
    for (const origin of origins) if (!validOrigin(origin)) fail(`network.origins must be http(s) origins: ${origin}`)
  }
  if (manifest.builtins !== undefined && manifest.builtins !== null) {
    if (!isObject(manifest.builtins)) fail('builtins must be an object')
    for (const [key, version] of Object.entries(manifest.builtins)) {
      if (key !== 'three') fail(`unsupported builtin ${key}`)
      if (version !== CHANNEL_APP_THREE_VERSION) fail(`host only provides three ${CHANNEL_APP_THREE_VERSION}; bundle your own copy instead`)
    }
  }
  if (manifest.interop !== undefined && manifest.interop !== null) validateInterop(manifest)
  return manifest as ChannelAppManifestV1
}

// ---- App Interop (mirrors validateChannelAppInterop in
// service/channel_app_interop_manifest.go) ----

const INTEROP_METHOD_PATTERN = /^[A-Za-z][A-Za-z0-9_.:-]{0,63}$/
const INTEROP_PREFIX_PATTERN = /^(?:[A-Za-z0-9][A-Za-z0-9._-]{0,63}\/){1,4}$/
const INTEROP_VERSION_PATTERN = /^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$/
const INTEROP_RANGE_PATTERN = /^[\^~]?(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$/
const INTEROP_LIMITS = { rpc: 64, storage: 16, events: 32, imports: 16, description: 200, schemaBytes: 8 * 1024, schemaDepth: 10 }
const SCHEMA_DENIED = ['$ref', '$dynamicRef', '$id', '$anchor', '$dynamicAnchor', '$defs', 'definitions', '$recursiveRef', '$recursiveAnchor', '$vocabulary']
// Keywords the server's JSON Schema implementation (draft 2020-12) knows.
const SCHEMA_KEYWORDS = new Set(['$schema', '$comment', 'type', 'enum', 'const', 'multipleOf', 'maximum', 'exclusiveMaximum', 'minimum',
  'exclusiveMinimum', 'maxLength', 'minLength', 'pattern', 'items', 'additionalItems', 'prefixItems', 'contains', 'maxContains',
  'minContains', 'maxItems', 'minItems', 'uniqueItems', 'properties', 'patternProperties', 'additionalProperties', 'propertyNames',
  'maxProperties', 'minProperties', 'required', 'dependentRequired', 'dependentSchemas', 'dependencies', 'allOf', 'anyOf', 'oneOf', 'not',
  'if', 'then', 'else', 'unevaluatedItems', 'unevaluatedProperties', 'title', 'description', 'default', 'deprecated', 'readOnly',
  'writeOnly', 'examples', 'format', 'contentEncoding', 'contentMediaType', 'contentSchema'])
const SCHEMA_CHILD = ['items', 'additionalItems', 'contains', 'additionalProperties', 'propertyNames', 'not', 'if', 'then', 'else', 'unevaluatedItems', 'unevaluatedProperties', 'contentSchema']
const SCHEMA_CHILD_MAPS = ['properties', 'patternProperties', 'dependentSchemas']
const SCHEMA_CHILD_LISTS = ['prefixItems', 'allOf', 'anyOf', 'oneOf']

const descriptionCheck = (value: unknown, where: string) => {
  if (value === undefined) return
  if (typeof value !== 'string' || [...value].length > INTEROP_LIMITS.description) fail(`${where}.description must be at most 200 characters`)
}

function schemaTreeDepth(node: unknown, depth: number, where: string) {
  if (depth > INTEROP_LIMITS.schemaDepth) fail(`${where} nests deeper than ${INTEROP_LIMITS.schemaDepth} levels`)
  if (Array.isArray(node)) node.forEach((child) => schemaTreeDepth(child, depth + 1, where))
  else if (isObject(node)) {
    for (const [key, child] of Object.entries(node)) {
      if (SCHEMA_DENIED.includes(key)) fail(`${where} cannot use ${key} (schemas must be self-contained)`)
      schemaTreeDepth(child, depth + 1, where)
    }
  }
}

function schemaKeywords(node: unknown, where: string) {
  if (typeof node === 'boolean') return
  if (!isObject(node)) fail(`${where} must be a schema object`)
  for (const key of Object.keys(node)) if (!SCHEMA_KEYWORDS.has(key)) fail(`${where} uses unsupported keyword ${key}`)
  for (const key of SCHEMA_CHILD) if (node[key] !== undefined) schemaKeywords(node[key], where)
  for (const key of SCHEMA_CHILD_MAPS) {
    if (node[key] === undefined) continue
    if (!isObject(node[key])) fail(`${where}.${key} must be an object`)
    for (const child of Object.values(node[key])) schemaKeywords(child, where)
  }
  for (const key of SCHEMA_CHILD_LISTS) {
    if (node[key] === undefined) continue
    if (!Array.isArray(node[key])) fail(`${where}.${key} must be an array`)
    for (const child of node[key]) schemaKeywords(child, where)
  }
  if (isObject(node.dependencies)) for (const child of Object.values(node.dependencies)) if (!Array.isArray(child)) schemaKeywords(child, where)
}

function interopSchema(value: unknown, where: string) {
  if (value === undefined || value === null) return
  if (!isObject(value)) fail(`${where} must be an object`)
  if (new TextEncoder().encode(JSON.stringify(value)).length > INTEROP_LIMITS.schemaBytes) fail(`${where} exceeds ${INTEROP_LIMITS.schemaBytes} bytes`)
  schemaTreeDepth(value, 0, where)
  schemaKeywords(value, where)
}

function interopStorage(value: unknown, where: string) {
  if (value === undefined || value === null) return
  if (!Array.isArray(value)) fail(`${where} must be an array`)
  if (value.length > INTEROP_LIMITS.storage) fail(`${where} has too many entries`)
  const seen = new Set<string>()
  for (const rule of value) {
    if (!isObject(rule)) fail(`${where} entries must be objects`)
    onlyKeys(rule, ['prefix', 'access', 'description'], where)
    if (typeof rule.prefix !== 'string' || rule.prefix.length > 100 || !INTEROP_PREFIX_PATTERN.test(rule.prefix))
      fail(`${where} prefix ${JSON.stringify(rule.prefix)} must end with / and use letters, digits, dot, underscore or hyphen`)
    if (rule.access !== 'read' && rule.access !== 'readwrite') fail(`${where}.${rule.prefix}.access must be read or readwrite`)
    descriptionCheck(rule.description, `${where}.${rule.prefix}`)
    if (seen.has(rule.prefix)) fail(`${where} repeats prefix ${rule.prefix}`)
    seen.add(rule.prefix)
  }
}

function interopEvents(value: unknown, where: string) {
  const list = stringList(value, where)
  if (list.length > INTEROP_LIMITS.events) fail(`${where} has too many entries`)
  if (new Set(list).size !== list.length || list.some((topic) => !TOPIC_PATTERN.test(topic))) fail(`${where} has an invalid or repeated topic`)
}

function validateInterop(manifest: Record<string, any>) {
  const interop = manifest.interop
  if (!isObject(interop)) fail('interop must be an object')
  onlyKeys(interop, ['apiVersion', 'exports', 'imports'], 'interop')
  if (interop.apiVersion !== undefined && (typeof interop.apiVersion !== 'string' || !INTEROP_VERSION_PATTERN.test(interop.apiVersion)))
    fail('interop.apiVersion must be a numeric MAJOR.MINOR.PATCH version')
  if (interop.exports !== undefined && interop.exports !== null) {
    const exports = interop.exports
    if (!isObject(exports)) fail('interop.exports must be an object')
    onlyKeys(exports, ['rpc', 'storage', 'events'], 'interop.exports')
    if (!interop.apiVersion) fail('interop.exports requires interop.apiVersion')
    const rpc = exports.rpc ?? {}
    if (!isObject(rpc)) fail('interop.exports.rpc must be an object')
    if (Object.keys(rpc).length > INTEROP_LIMITS.rpc) fail('interop.exports.rpc has too many methods')
    for (const [name, method] of Object.entries(rpc)) {
      if (!INTEROP_METHOD_PATTERN.test(name)) fail(`interop.exports.rpc has an invalid method name ${name}`)
      if (!isObject(method)) fail(`interop.exports.rpc.${name} must be an object`)
      onlyKeys(method, ['access', 'description', 'inputSchema', 'outputSchema'], `interop.exports.rpc.${name}`)
      if (method.access !== 'read' && method.access !== 'write') fail(`interop.exports.rpc.${name}.access must be read or write`)
      descriptionCheck(method.description, `interop.exports.rpc.${name}`)
      interopSchema(method.inputSchema, `interop.exports.rpc.${name}.inputSchema`)
      interopSchema(method.outputSchema, `interop.exports.rpc.${name}.outputSchema`)
    }
    interopStorage(exports.storage, 'interop.exports.storage')
    interopEvents(exports.events, 'interop.exports.events')
    if (Object.keys(rpc).length > 0 && !manifest.backend) fail('exporting RPC methods requires a backend')
  }
  if (interop.imports !== undefined && interop.imports !== null) {
    if (!isObject(interop.imports)) fail('interop.imports must be an object')
    const imports = Object.entries(interop.imports)
    if (imports.length > INTEROP_LIMITS.imports) fail('interop.imports has too many apps')
    for (const [appId, item] of imports) {
      const where = `interop.imports.${appId}`
      if (!ID_PATTERN.test(appId)) fail(`interop.imports has an invalid app id ${appId}`)
      if (appId === manifest.id) fail('interop.imports cannot reference the app itself')
      if (!isObject(item)) fail(`${where} must be an object`)
      onlyKeys(item, ['required', 'apiVersion', 'rpc', 'storage', 'events'], where)
      if (item.required !== undefined && typeof item.required !== 'boolean') fail(`${where}.required must be a boolean`)
      if (item.apiVersion !== undefined && (typeof item.apiVersion !== 'string' || !INTEROP_RANGE_PATTERN.test(item.apiVersion)))
        fail(`${where}.apiVersion supports X.Y.Z, ^X.Y.Z or ~X.Y.Z`)
      const rpc = stringList(item.rpc, `${where}.rpc`)
      if (rpc.length > INTEROP_LIMITS.rpc) fail(`${where}.rpc has too many methods`)
      if (new Set(rpc).size !== rpc.length || rpc.some((name) => !INTEROP_METHOD_PATTERN.test(name))) fail(`${where}.rpc has an invalid or repeated method`)
      interopStorage(item.storage, `${where}.storage`)
      interopEvents(item.events, `${where}.events`)
      if (!rpc.length && !(item.storage?.length) && !(item.events?.length)) fail(`${where} must declare at least one of rpc, storage or events`)
    }
  }
}

// Capability strings the world approves for interop declarations; same
// encoding as channelAppInteropCapabilities on the server.
export const interopCapabilities = (manifest: ChannelAppManifestV1): string[] => {
  const interop = manifest.interop
  if (!interop) return []
  const result: string[] = []
  const exports = interop.exports
  if (exports) {
    for (const name of Object.keys(exports.rpc || {}).sort()) result.push(`export:rpc.${exports.rpc![name].access}/${name}`)
    for (const rule of exports.storage || []) {
      result.push(`export:storage.read/${rule.prefix}`)
      if (rule.access === 'readwrite') result.push(`export:storage.write/${rule.prefix}`)
    }
    for (const topic of exports.events || []) result.push(`export:events/${topic}`)
  }
  for (const appId of Object.keys(interop.imports || {}).sort()) {
    const item = interop.imports![appId]
    for (const name of item.rpc || []) result.push(`import:${appId}/rpc/${name}`)
    for (const rule of item.storage || []) {
      result.push(`import:${appId}/storage.read/${rule.prefix}`)
      if (rule.access === 'readwrite') result.push(`import:${appId}/storage.write/${rule.prefix}`)
    }
    for (const topic of item.events || []) result.push(`import:${appId}/events/${topic}`)
  }
  return result
}

// Same semantics as ChannelAppInteropVersionSatisfies (npm caret/tilde, no
// prerelease). An empty range accepts any version, including none.
export const interopVersionSatisfies = (range: string | undefined, version: string | undefined | null): boolean => {
  if (!range) return true
  const match = /^([\^~]?)(\d+)\.(\d+)\.(\d+)$/.exec(range)
  const parsed = version ? /^(\d+)\.(\d+)\.(\d+)$/.exec(version) : null
  if (!match || !parsed) return false
  const want = [Number(match[2]), Number(match[3]), Number(match[4])]
  const have = [Number(parsed[1]), Number(parsed[2]), Number(parsed[3])]
  const compare = have[0] - want[0] || have[1] - want[1] || have[2] - want[2]
  if (match[1] === '') return compare === 0
  if (compare < 0) return false
  if (match[1] === '~') return have[0] === want[0] && have[1] === want[1]
  if (want[0] > 0) return have[0] === want[0]
  if (want[1] > 0) return have[0] === 0 && have[1] === want[1]
  return have[0] === 0 && have[1] === 0 && have[2] === want[2]
}

// Effective frontend capabilities: requested ∩ approved ∩ Channel Extension
// capabilities, plus backend.call when the package has a backend (same as
// channelAppFrontendCapabilities in service/channel_app.go).
export const effectiveFrontendCapabilities = (manifest: ChannelAppManifestV1, approved: readonly string[]) =>
  (manifest.frontend.capabilities || []).filter((capability) => approved.includes(capability)
    && (capability === 'backend.call' ? !!manifest.backend : (CHANNEL_EXTENSION_CAPABILITIES as readonly string[]).includes(capability)))
