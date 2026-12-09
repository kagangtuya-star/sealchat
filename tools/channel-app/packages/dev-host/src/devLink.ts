// Control link between the Dev Host page and the Dev Runtime. The token is
// written into this page only; app iframes never receive it.
import { reactive } from 'vue'

declare global {
  interface Window { __DEV_HOST__?: { token: string; appEntryUrl: string; wsPath: string } }
}

export interface RuntimeState {
  now: number
  worlds: Array<{
    id: string; name: string
    channels: Array<{ id: string; name: string }>
    roles: Record<string, string>
    apps: Array<{ id: string; appId: string; name: string; enabled: boolean; approved: string[]; capabilities: string[]; backendStatus: string; backendLoaded?: boolean; generation?: string }>
    instances: Array<{ id: string; appId: string; scope: 'world' | 'channel'; channelId?: string; name: string }>
  }>
  clients: Array<{
    id: string; userId: string; displayName: string; worldId: string; channelId: string; role: string | null; canSend: boolean; connected: boolean
    faults: { latencyMs: number; jitterMs: number; dropNotifications: number; duplicateNotifications: number; responseDelayMs: Record<string, number> }
    sessions: Array<{ id: string; instanceId: string; contextVersion: number; storageSeq: number; topics: string[] }>
  }>
  messages: Array<{ id: string; channelId: string; userId: string; text: string; icMode: string; viaInstanceId?: string; at: number }>
  storage: Array<{ id: string; seq: number; documents: Array<{ key: string; value: unknown; revision: number }> }>
}

export interface InspectorRecord { id: number; at: number; dir: string; clientId?: string; sessionId?: string; instanceId?: string; requestId?: string; method?: string; topic?: string; contextVersion?: number; seq?: number; revision?: number; error?: string; durationMs?: number }

const config = window.__DEV_HOST__
export const appEntryUrl = config?.appEntryUrl || ''

export const link = reactive({
  connected: false,
  state: null as RuntimeState | null,
  records: [] as InspectorRecord[],
})

const ports = new Map<string, MessagePort>()
const pending = new Map<number, (value: any) => void>()
let socket: WebSocket | null = null
let counter = 0

export function connectLink() {
  if (!config) throw new Error('Dev Host config missing')
  const url = new URL(config.wsPath, location.href)
  url.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
  url.searchParams.set('token', config.token)
  socket = new WebSocket(url)
  socket.onopen = () => { link.connected = true; send({ op: 'hello' }) }
  socket.onclose = () => { link.connected = false }
  socket.onmessage = (event) => {
    const message = JSON.parse(String(event.data))
    if (message.replyTo !== undefined) { pending.get(message.replyTo)?.(message); pending.delete(message.replyTo) }
    switch (message.op) {
      case 'state': link.state = message.state; break
      case 'records': link.records = message.records; break
      case 'record':
        link.records.push(message.record)
        if (link.records.length > 1000) link.records.splice(0, link.records.length - 1000)
        break
      case 'post': ports.get(message.sessionId)?.postMessage(message.message); break
    }
  }
}

export function send(message: Record<string, unknown>) {
  socket?.send(JSON.stringify(message))
}

export function call(message: Record<string, unknown>): Promise<any> {
  const id = ++counter
  return new Promise((resolve, reject) => {
    pending.set(id, (reply) => (reply.op === 'error' ? reject(new Error(reply.error)) : resolve(reply)))
    send({ ...message, id })
  })
}

// bindSession forwards one app MessagePort to the runtime session.
export function bindSession(sessionId: string, port: MessagePort) {
  ports.set(sessionId, port)
  port.onmessage = (event) => send({ op: 'request', sessionId, message: event.data })
  return () => {
    ports.delete(sessionId)
    port.close()
    send({ op: 'detach', sessionId })
  }
}
