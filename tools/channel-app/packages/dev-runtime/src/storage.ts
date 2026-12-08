// Shared app storage of the Dev Runtime. One instance holds every namespace;
// virtual clients never get a private copy. Semantics follow
// model/channel_iform_embed.go: per-key revision CAS (ifRevision 0 = create),
// namespace seq bumped by every set/delete/TTL expiry, 64 KiB values,
// 256 documents and 2 MiB per namespace.
import type { Clock } from './scheduler'

export const STORAGE_KEY_MAX = 128
export const STORAGE_VALUE_MAX = 64 * 1024
export const STORAGE_NAMESPACE_MAX = 2 * 1024 * 1024
export const STORAGE_DOCUMENTS_MAX = 256

export class DevRuntimeError extends Error {
  readonly code: string
  constructor(code: string, detail?: string) {
    super(detail ? `${code}: ${detail}` : code)
    this.code = code
  }
}

// StorageOwner mirrors the server-resolved owner: world instances are keyed by
// world, channel instances by their owner channel. It is never client input.
export interface StorageOwner {
  kind: 'app-world' | 'app-channel'
  worldId: string
  channelId?: string
  namespaceKey: string
}

export const storageOwnerKey = (owner: StorageOwner) => owner.kind === 'app-world'
  ? `world:${owner.worldId}:${owner.namespaceKey}`
  : `channel:${owner.channelId}:${owner.namespaceKey}`

export interface StorageItem {
  key: string
  value: unknown
  revision: number
  seq: number
  updatedBy?: string
  expiresAt?: number
}

export interface StorageMutation {
  owner: StorageOwner
  op: 'set' | 'delete'
  seq: number
  item: StorageItem
  // false when a delete hit a missing key: nothing changed, no broadcast.
  changed: boolean
}

interface StoredDocument {
  json: string
  revision: number
  updatedBy: string
  expiresAt: number | null
}

interface Namespace {
  owner: StorageOwner
  seq: number
  bytes: number
  docs: Map<string, StoredDocument>
}

const normalizeKey = (key: unknown) => {
  const value = typeof key === 'string' ? key.trim() : ''
  if (!value || value.length > STORAGE_KEY_MAX) throw new DevRuntimeError('INVALID_PARAMS', `key must be 1-${STORAGE_KEY_MAX} characters`)
  return value
}

export class DevStorage {
  private readonly namespaces = new Map<string, Namespace>()
  private readonly clock: Clock

  constructor(clock: Clock) {
    this.clock = clock
  }

  private namespace(owner: StorageOwner, create: boolean): Namespace | undefined {
    const id = storageOwnerKey(owner)
    let ns = this.namespaces.get(id)
    if (!ns && create) {
      ns = { owner, seq: 0, bytes: 0, docs: new Map() }
      this.namespaces.set(id, ns)
    }
    return ns
  }

  private live(doc: StoredDocument | undefined) {
    return doc && (doc.expiresAt === null || doc.expiresAt > this.clock.now()) ? doc : undefined
  }

  private item(key: string, doc: StoredDocument, seq: number): StorageItem {
    return { key, value: JSON.parse(doc.json), revision: doc.revision, seq, updatedBy: doc.updatedBy, ...(doc.expiresAt !== null ? { expiresAt: doc.expiresAt } : {}) }
  }

  seq(owner: StorageOwner) {
    return this.namespace(owner, false)?.seq ?? 0
  }

  get(owner: StorageOwner, key: unknown): StorageItem | null {
    const name = normalizeKey(key)
    const ns = this.namespace(owner, false)
    const doc = this.live(ns?.docs.get(name))
    return ns && doc ? this.item(name, doc, ns.seq) : null
  }

  set(owner: StorageOwner, key: unknown, value: unknown, ifRevision: number | undefined, updatedBy: string, ttlMs?: number): StorageMutation {
    const name = normalizeKey(key)
    if (value === undefined) throw new DevRuntimeError('INVALID_PARAMS', 'value is required')
    if (ifRevision !== undefined && (!Number.isInteger(ifRevision) || ifRevision < 0)) throw new DevRuntimeError('INVALID_PARAMS', 'ifRevision')
    const json = JSON.stringify(value)
    if (json === undefined || json.length === 0 || json.length > STORAGE_VALUE_MAX) throw new DevRuntimeError('PAYLOAD_TOO_LARGE', 'value exceeds 64 KiB')
    const ns = this.namespace(owner, true)!
    const existing = ns.docs.get(name)
    const current = this.live(existing)
    let revision: number
    if (!current) {
      if (ifRevision !== undefined && ifRevision !== 0) throw new DevRuntimeError('REVISION_CONFLICT', 'currentRevision=0')
      if (!existing && ns.docs.size >= STORAGE_DOCUMENTS_MAX) throw new DevRuntimeError('QUOTA_EXCEEDED', 'document limit reached')
      revision = 1
    } else {
      if (ifRevision !== undefined && current.revision !== ifRevision) throw new DevRuntimeError('REVISION_CONFLICT', `currentRevision=${current.revision}`)
      revision = current.revision + 1
    }
    const bytes = ns.bytes - (existing ? existing.json.length : 0) + json.length
    if (bytes > STORAGE_NAMESPACE_MAX) throw new DevRuntimeError('QUOTA_EXCEEDED', 'namespace exceeds 2 MiB')
    const doc: StoredDocument = { json, revision, updatedBy, expiresAt: ttlMs && ttlMs > 0 ? this.clock.now() + ttlMs : null }
    ns.docs.set(name, doc)
    ns.bytes = bytes
    ns.seq++
    return { owner, op: 'set', seq: ns.seq, item: this.item(name, doc, ns.seq), changed: true }
  }

  delete(owner: StorageOwner, key: unknown, ifRevision: number | undefined, updatedBy: string): StorageMutation {
    const name = normalizeKey(key)
    if (ifRevision !== undefined && (!Number.isInteger(ifRevision) || ifRevision < 0)) throw new DevRuntimeError('INVALID_PARAMS', 'ifRevision')
    const ns = this.namespace(owner, true)!
    const existing = ns.docs.get(name)
    const current = this.live(existing)
    if (!current) {
      if (ifRevision !== undefined && ifRevision !== 0) throw new DevRuntimeError('REVISION_CONFLICT', 'currentRevision=0')
      return { owner, op: 'delete', seq: ns.seq, item: { key: name, value: null, revision: 0, seq: ns.seq }, changed: false }
    }
    if (ifRevision !== undefined && current.revision !== ifRevision) throw new DevRuntimeError('REVISION_CONFLICT', `currentRevision=${current.revision}`)
    ns.docs.delete(name)
    ns.bytes = Math.max(0, ns.bytes - current.json.length)
    ns.seq++
    return { owner, op: 'delete', seq: ns.seq, item: { key: name, value: null, revision: current.revision, seq: ns.seq, updatedBy }, changed: true }
  }

  list(owner: StorageOwner, prefix = '', cursor = '', limit = 256) {
    if (!Number.isInteger(limit) || limit < 1 || limit > 256) throw new DevRuntimeError('INVALID_PARAMS', 'limit')
    const ns = this.namespace(owner, false)
    const items = ns ? [...ns.docs.keys()].sort()
      .filter((key) => key.startsWith(prefix) && (!cursor || key > cursor) && this.live(ns.docs.get(key)))
      .slice(0, limit).map((key) => this.item(key, ns.docs.get(key)!, ns.seq)) : []
    const next = items.length === limit ? items[items.length - 1].key : ''
    return { seq: ns?.seq ?? 0, items, cursor: next, next }
  }

  snapshot(owner: StorageOwner) {
    const ns = this.namespace(owner, false)
    if (!ns) return { seq: 0, documents: [] as StorageItem[] }
    const documents = [...ns.docs.keys()].sort().filter((key) => this.live(ns.docs.get(key))).map((key) => this.item(key, ns.docs.get(key)!, ns.seq))
    return { seq: ns.seq, documents }
  }

  // expire deletes documents whose TTL passed, one seq per document, like the
  // server GC worker does.
  expire(): StorageMutation[] {
    const now = this.clock.now()
    const mutations: StorageMutation[] = []
    for (const ns of this.namespaces.values()) {
      for (const [key, doc] of [...ns.docs.entries()].sort(([a], [b]) => a.localeCompare(b))) {
        if (doc.expiresAt === null || doc.expiresAt > now) continue
        ns.docs.delete(key)
        ns.bytes = Math.max(0, ns.bytes - doc.json.length)
        ns.seq++
        mutations.push({ owner: ns.owner, op: 'delete', seq: ns.seq, item: { key, value: null, revision: doc.revision, seq: ns.seq }, changed: true })
      }
    }
    return mutations
  }

  dropOwner(owner: StorageOwner) {
    this.namespaces.delete(storageOwnerKey(owner))
  }

  // dump is for the inspector and scenario files: plain JSON, no credentials.
  dump() {
    return [...this.namespaces.entries()].map(([id, ns]) => ({ id, owner: ns.owner, ...this.snapshot(ns.owner) }))
  }
}
