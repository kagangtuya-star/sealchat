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
] as const
export const CHANNEL_APP_FRONTEND_CAPABILITIES = [...CHANNEL_EXTENSION_CAPABILITIES, 'backend.call'] as const
export const CHANNEL_APP_BACKEND_CAPABILITIES = [
  'realtime', 'state', 'permissions.read', 'members.read', 'storage.read', 'storage.write', 'events.subscribe', 'events.publish', 'messages.send',
  'secrets.read', 'net.fetch', 'net.websocket', 'external.rest', 'external.ws', 'platform.reverse',
] as const

const ID_PATTERN = /^[A-Za-z0-9._-]{1,100}$/
const CONFIG_KEY_PATTERN = /^[A-Za-z][A-Za-z0-9_.-]{0,63}$/
const TOPIC_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,63}$/
const TOP_LEVEL = ['schemaVersion', 'kind', 'id', 'name', 'version', 'frontend', 'backend', 'configSchema', 'network', 'builtins']
const FRONTEND_KEYS = ['entry', 'capabilities']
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
  return manifest as ChannelAppManifestV1
}

// Effective frontend capabilities: requested ∩ approved ∩ Channel Extension
// capabilities, plus backend.call when the package has a backend (same as
// channelAppFrontendCapabilities in service/channel_app.go).
export const effectiveFrontendCapabilities = (manifest: ChannelAppManifestV1, approved: readonly string[]) =>
  (manifest.frontend.capabilities || []).filter((capability) => approved.includes(capability)
    && (capability === 'backend.call' ? !!manifest.backend : (CHANNEL_EXTENSION_CAPABILITIES as readonly string[]).includes(capability)))
