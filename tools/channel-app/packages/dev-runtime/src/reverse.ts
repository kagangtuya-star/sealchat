import { randomUUID } from 'node:crypto'
import { BackendError, type BackendExecution, type BackendLimits } from './backend'
import type { DevSocket } from './ws'
import type { DevInstance } from './server'

// One local platform template per Dev Host. Scenario imports are explicit;
// sharing a manifest ID never grants a world upload access to the connection.
export const DEV_TEMPLATE_REF = 'platform:dev'
export const DEV_BACKEND_PATH = '/api/v1/channel-apps/templates/dev/backend/ws'

export class DevReverseBackend {
  private peer?: DevSocket
  private pending = new Map<string, (error?: BackendError, value?: unknown) => void>()
  get connected() { return !!this.peer }
  attach(ws: DevSocket, limits: BackendLimits) {
    if (this.peer) { ws.close(); return }
    this.peer = ws
    ws.onClose = () => {
      if (this.peer !== ws) return
      this.peer = undefined
      for (const finish of this.pending.values()) finish(new BackendError('APP_ERROR', 'platform backend offline'))
    }
    ws.onMessage = text => {
      try {
        if (Buffer.byteLength(text) > limits.maxPayloadBytes + 4096) throw Error()
        const r = JSON.parse(text)
        if (r?.type !== 'response' || typeof r.requestId !== 'string' || !r.requestId || !Number.isInteger(r.status) || r.status < 200 || r.status > 599 || !('body' in r)) throw Error()
        this.pending.get(r.requestId)?.(undefined, { status: r.status, ok: r.status < 300, headers: { 'content-type': 'application/json' }, json: r.body, text: JSON.stringify(r.body) })
      } catch { ws.close() }
    }
    ws.send(JSON.stringify({ type: 'ready', version: 1 }))
  }
  call(instance: DevInstance, exec: BackendExecution, input: Record<string, unknown>, limits: BackendLimits) {
    if (instance.app.templateRef !== DEV_TEMPLATE_REF) throw new BackendError('PERMISSION_DENIED', 'platform template required')
    if (!instance.app.backendCapabilities().includes('platform.reverse')) throw new BackendError('CAPABILITY_DENIED', 'platform.reverse is not approved')
    if (String(input.method).toUpperCase() !== 'POST' || input.json === undefined || input.body != null || Object.keys(input.headers || {}).length) throw new BackendError('INVALID_PARAMS', 'expected POST with json')
    if (Buffer.byteLength(JSON.stringify(input.json)) > limits.maxPayloadBytes) throw new BackendError('PAYLOAD_TOO_LARGE', 'backend payload too large')
    const ws = this.peer
    if (!ws) throw new BackendError('APP_ERROR', 'platform backend offline')
    if (this.pending.size >= 64) throw new BackendError('RUNTIME_BUSY', 'platform backend busy')
    const id = randomUUID()
    return new Promise((resolve, reject) => {
      const abort = () => finish(new BackendError('TIMEOUT', 'platform backend call ended'))
      const timer = setTimeout(abort, Math.min(limits.callTimeoutMs, Number(input.timeoutMs) > 0 ? Number(input.timeoutMs) : limits.callTimeoutMs))
      const finish = (error?: BackendError, value?: unknown) => {
        clearTimeout(timer); exec.signal.removeEventListener('abort', abort); this.pending.delete(id)
        if (error) reject(error); else resolve(value)
      }
      this.pending.set(id, finish)
      exec.signal.addEventListener('abort', abort, { once: true })
      if (!exec.alive()) { abort(); return }
      ws.send(JSON.stringify({ type: 'request', requestId: id, templateRef: instance.app.templateRef, worldId: instance.worldId, worldAppId: instance.app.id, instanceId: instance.id, channelId: exec.info.channelId || '', payload: input.json }))
    })
  }
}
