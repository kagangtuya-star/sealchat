// External release manifest (sealchat-app.json) types and validator.
// Mirrors ParseChannelAppReleaseManifest in service/channel_app_remote.go.

export const CHANNEL_APP_RELEASE_MANIFEST_KIND = 'sealchat-channel-app-release'
export const CHANNEL_APP_DEFAULT_RELEASE_ASSET_NAME = 'sealchat-app.json'
export const CHANNEL_APP_REGISTRY_INDEX_KIND = 'sealchat-app-registry'

const ID_PATTERN = /^[A-Za-z0-9._-]{1,100}$/
const SHA256_PATTERN = /^[0-9a-f]{64}$/
const MAX_ZIP_BYTES = 32 << 20

export interface ChannelAppReleaseAuthor {
  name: string
  url?: string
  email?: string
}

export interface ChannelAppReleaseCompatibility {
  manifestSchemaVersion?: number
  minSealChatVersion?: string
  maxSealChatVersion?: string
}

export interface ChannelAppReleaseInteropDep {
  appId: string
  required?: boolean
  apiVersion?: string
}

export interface ChannelAppReleaseInterop {
  apiVersion?: string
  dependencies?: ChannelAppReleaseInteropDep[]
}

export interface ChannelAppReleaseRuntime {
  hasBackend?: boolean
  defaultScope?: 'channel' | 'world' | ''
  frontendCapabilities?: string[]
  backendCapabilities?: string[]
  interop?: ChannelAppReleaseInterop
}

export interface ChannelAppReleaseMarketplace {
  authors?: ChannelAppReleaseAuthor[]
  homepage?: string
  repository?: string
  bugs?: string
  license?: string
  icon?: string
  screenshots?: string[]
  category?: string
  tags?: string[]
}

export interface ChannelAppReleaseManifestV1 {
  schemaVersion: 1
  kind: typeof CHANNEL_APP_RELEASE_MANIFEST_KIND
  id: string
  name: string
  version: string
  summary?: string
  description?: string
  manifestUrl?: string
  downloadUrl: string
  sha256?: string
  size?: number
  packageHash?: string
  releaseUrl?: string
  changelog?: string
  publishedAt?: string
  prerelease?: boolean
  compatibility?: ChannelAppReleaseCompatibility
  runtime?: ChannelAppReleaseRuntime
  marketplace?: ChannelAppReleaseMarketplace
}

/** Reserved federated marketplace index contract for future use. */
export interface ChannelAppRegistryEntry {
  id: string
  name: string
  summary?: string
  icon?: string
  category?: string
  tags?: string[]
  author?: string
  verified?: boolean
  latestVersion?: string
  manifestUrl: string
}

export interface ChannelAppRegistryIndexV1 {
  schemaVersion: 1
  kind: typeof CHANNEL_APP_REGISTRY_INDEX_KIND
  id: string
  name: string
  description?: string
  updatedAt?: string
  apps: ChannelAppRegistryEntry[]
}

export class ReleaseManifestError extends Error {
  constructor(message: string) {
    super(message)
    this.name = 'ReleaseManifestError'
  }
}

function fail(message: string): never {
  throw new ReleaseManifestError(message)
}

function assertHttpsUrl(raw: unknown, field: string): string {
  if (typeof raw !== 'string' || !raw.trim()) {
    fail(`${field} must be a non-empty HTTPS URL`)
  }
  const trimmed = raw.trim()
  if (trimmed.length > 1024) {
    fail(`${field} exceeds 1024 characters`)
  }
  let parsed: URL
  try {
    parsed = new URL(trimmed)
  } catch {
    fail(`${field} is not a valid URL: ${trimmed}`)
  }
  if (parsed.protocol !== 'https:' || !parsed.hostname || parsed.username || parsed.password) {
    fail(`${field} must use HTTPS without credentials: ${trimmed}`)
  }
  return trimmed
}

export function validateReleaseManifest(input: unknown): ChannelAppReleaseManifestV1 {
  if (!input || typeof input !== 'object' || Array.isArray(input)) {
    fail('release manifest must be a JSON object')
  }
  const m = input as Record<string, any>
  if (m.schemaVersion !== 1) {
    fail(`unsupported release manifest schemaVersion: ${m.schemaVersion}`)
  }
  if (m.kind !== CHANNEL_APP_RELEASE_MANIFEST_KIND) {
    fail(`release manifest kind must be "${CHANNEL_APP_RELEASE_MANIFEST_KIND}"`)
  }
  if (typeof m.id !== 'string' || !ID_PATTERN.test(m.id.trim())) {
    fail('release manifest id must be 1-100 ASCII [A-Za-z0-9._-] characters')
  }
  const name = typeof m.name === 'string' ? m.name.trim() : ''
  if (!name || [...name].length > 100) {
    fail('release manifest name must be 1-100 characters')
  }
  const version = typeof m.version === 'string' ? m.version.trim() : ''
  if (!version || version.length > 100) {
    fail('release manifest version must be a non-empty string (<= 100 chars)')
  }
  assertHttpsUrl(m.downloadUrl, 'downloadUrl')
  if (m.manifestUrl !== undefined && m.manifestUrl !== '') {
    assertHttpsUrl(m.manifestUrl, 'manifestUrl')
  }
  if (m.releaseUrl !== undefined && m.releaseUrl !== '') {
    assertHttpsUrl(m.releaseUrl, 'releaseUrl')
  }
  if (m.sha256 !== undefined && m.sha256 !== '') {
    if (typeof m.sha256 !== 'string' || !SHA256_PATTERN.test(m.sha256.trim().toLowerCase())) {
      fail('release manifest sha256 must be a 64-character lowercase hex SHA-256 digest')
    }
  }
  if (m.size !== undefined) {
    if (typeof m.size !== 'number' || !Number.isInteger(m.size) || m.size < 1 || m.size > MAX_ZIP_BYTES) {
      fail(`release manifest size must be an integer between 1 and ${MAX_ZIP_BYTES}`)
    }
  }
  if (m.compatibility !== undefined && m.compatibility !== null) {
    if (typeof m.compatibility !== 'object' || Array.isArray(m.compatibility)) {
      fail('release manifest compatibility must be an object')
    }
    if (m.compatibility.manifestSchemaVersion !== undefined && m.compatibility.manifestSchemaVersion !== 1) {
      fail('compatibility.manifestSchemaVersion must be 1')
    }
  }
  return m as ChannelAppReleaseManifestV1
}
