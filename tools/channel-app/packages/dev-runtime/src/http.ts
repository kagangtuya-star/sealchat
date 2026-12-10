// Loopback HTTP/WS front of the Dev Runtime for the Dev Host UI and real
// app iframes. App documents are served like SealChat's managed shell:
// sandbox CSP without allow-same-origin, bootstrap + import map, public CORS
// for assets. The control socket needs a per-run token that is only written
// into the Dev Host page, and rejects foreign (including opaque) origins, so
// app iframes cannot drive the fixture.
import { randomBytes } from 'node:crypto'
import fs from 'node:fs'
import http from 'node:http'
import path from 'node:path'
import type { AddressInfo } from 'node:net'
import { CHANNEL_APP_THREE_VERSION } from '../../sdk/src/manifest'
import { isEmbedHandshakeRequest } from '../../sdk/src/protocol'
import type { ChannelAppManifestV1 } from '../../sdk/src/types'
import type { DevServer, WorldRole } from './server'
import type { HostSession } from './session'
import { acceptWebSocket, type DevSocket } from './ws'
import { DEV_BACKEND_PATH, DevReverseBackend } from './reverse'

export const DEV_SANDBOX_CSP = 'sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads allow-pointer-lock'

const MIME: Record<string, string> = {
  '.html': 'text/html; charset=utf-8', '.htm': 'text/html; charset=utf-8', '.js': 'text/javascript; charset=utf-8', '.mjs': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8', '.json': 'application/json', '.svg': 'image/svg+xml', '.png': 'image/png', '.jpg': 'image/jpeg', '.jpeg': 'image/jpeg',
  '.gif': 'image/gif', '.webp': 'image/webp', '.ico': 'image/x-icon', '.woff': 'font/woff', '.woff2': 'font/woff2', '.ttf': 'font/ttf', '.otf': 'font/otf',
  '.wasm': 'application/wasm', '.glb': 'model/gltf-binary', '.gltf': 'model/gltf+json', '.hdr': 'image/vnd.radiance', '.mp3': 'audio/mpeg', '.ogg': 'audio/ogg',
  '.wav': 'audio/wav', '.mp4': 'video/mp4', '.webm': 'video/webm', '.txt': 'text/plain; charset=utf-8', '.bin': 'application/octet-stream',
}

const escapeInlineJSON = (value: unknown) => JSON.stringify(value).replace(/</g, '\\u003c').replace(/>/g, '\\u003e').replace(/&/g, '\\u0026').replace(/\u2028/g, '\\u2028').replace(/\u2029/g, '\\u2029')

export interface DevHttpOptions {
  server: DevServer
  hostDir: string
  // Built frontend tree (dist/frontend) or a Vite dev URL for HMR.
  appDir?: string
  appUrl?: string
  manifest: ChannelAppManifestV1
  threeDir?: string
  port?: number
  host?: string
  reverseToken?: string
}

export interface DevHttpServer {
  url: string
  token: string
  appEntryUrl: string
  close(): Promise<void>
}

const safeJoin = (root: string, relative: string) => {
  const decoded = decodeURIComponent(relative)
  if (decoded.includes('\0') || decoded.includes('\\')) return null
  const target = path.resolve(root, '.' + path.posix.normalize('/' + decoded))
  return target === root || target.startsWith(root + path.sep) ? target : null
}

export function startDevHttpServer(options: DevHttpOptions): Promise<DevHttpServer> {
  const token = randomBytes(18).toString('base64url')
  const host = options.host || '127.0.0.1'
  const entry = options.manifest.frontend.entry.replace(/^frontend\//, '')
  const runtime = options.server
  const reverse = options.reverseToken ? new DevReverseBackend() : undefined
  if (reverse && (host !== '127.0.0.1' || Buffer.byteLength(options.reverseToken!) < 32)) throw Error('reverse backend requires loopback and a development token of at least 32 bytes')
  runtime.reverseBackend = reverse
  const sockets = new Set<DevSocket>()
  let base = ''

  const appBootstrap = () => {
    const builtins = options.manifest.builtins || {}
    let markup = ''
    if (builtins.three === CHANNEL_APP_THREE_VERSION) {
      const three = `${base}/__libs/three/${CHANNEL_APP_THREE_VERSION}/three.module.js`
      markup += `<script type="importmap">${escapeInlineJSON({ imports: { three, 'sealchat:three': three } })}</script>`
    }
    const bootstrap = { publicHash: 'dev', appId: options.manifest.id, version: options.manifest.version, resourceBase: `${base}/app/`, runtimeBase: `${base}/app/`, cdn: false, sdkUrl: '', builtins }
    return markup + `<script>window.__SEALCHAT_APP__=Object.freeze(${escapeInlineJSON(bootstrap)});</script>`
  }

  const send = (res: http.ServerResponse, status: number, body: string | Buffer, headers: Record<string, string> = {}) => {
    res.writeHead(status, { 'X-Content-Type-Options': 'nosniff', ...headers })
    res.end(body)
  }

  const serveFile = (res: http.ServerResponse, file: string | null, headers: Record<string, string>, transformHTML?: (html: string) => string) => {
    if (!file || !fs.existsSync(file) || !fs.statSync(file).isFile()) return send(res, 404, 'not found', { 'Content-Type': 'text/plain', ...headers })
    const type = MIME[path.extname(file).toLowerCase()] || 'application/octet-stream'
    let body: string | Buffer = fs.readFileSync(file)
    if (transformHTML && type.startsWith('text/html')) body = transformHTML(body.toString('utf8'))
    send(res, 200, body, { 'Content-Type': type, ...headers })
  }

  const httpServer = http.createServer((req, res) => {
    const url = new URL(req.url || '/', 'http://local')
    const publicHeaders = { 'Access-Control-Allow-Origin': '*', 'Cross-Origin-Resource-Policy': 'cross-origin', 'Cache-Control': 'no-store' }
    if (req.method !== 'GET' && req.method !== 'HEAD') return send(res, 405, 'method not allowed')
    if (url.pathname === '/' || url.pathname === '/index.html') {
      return serveFile(res, path.join(options.hostDir, 'index.html'), { 'Cache-Control': 'no-store' }, (html) => html.replace('</head>',
        `<script>window.__DEV_HOST__=${escapeInlineJSON({ token, appEntryUrl: appEntryUrl(), wsPath: '/__devhost/ws' })};</script></head>`))
    }
    if (url.pathname.startsWith('/__host/')) return serveFile(res, safeJoin(options.hostDir, url.pathname.slice('/__host/'.length)), { 'Cache-Control': 'no-store' })
    if (url.pathname.startsWith('/__libs/three/')) {
      const [version, ...rest] = url.pathname.slice('/__libs/three/'.length).split('/')
      const file = rest.join('/')
      if (version !== CHANNEL_APP_THREE_VERSION || !options.threeDir || !['three.module.js', 'three.core.js'].includes(file)) return send(res, 404, 'not found', publicHeaders)
      return serveFile(res, path.join(options.threeDir, file), publicHeaders)
    }
    if (url.pathname.startsWith('/app/') && options.appDir) {
      const relative = url.pathname.slice('/app/'.length) || entry
      // Every app document gets the opaque-origin sandbox, like production.
      return serveFile(res, safeJoin(options.appDir, relative), { ...publicHeaders, 'Content-Security-Policy': DEV_SANDBOX_CSP }, (html) => {
        const markup = appBootstrap()
        return /<head[^>]*>/i.test(html) ? html.replace(/<head[^>]*>/i, (head) => head + markup) : markup + html
      })
    }
    send(res, 404, 'not found')
  })

  const appEntryUrl = () => options.appUrl || `${base}/app/${entry}`

  httpServer.on('upgrade', (req, socket) => {
    const url = new URL(req.url || '/', 'http://local')
    const origin = req.headers.origin
    if (reverse && url.pathname === DEV_BACKEND_PATH) {
      if (origin || req.headers.authorization !== `Bearer ${options.reverseToken}`) { socket.end('HTTP/1.1 401 Unauthorized\r\n\r\n'); return }
      if (reverse.connected) { socket.end('HTTP/1.1 409 Conflict\r\n\r\n'); return }
      const ws = acceptWebSocket(req, socket)
      if (!ws) return
      reverse.attach(ws, runtime.backendLimits)
      sockets.add(ws)
      const detach = ws.onClose
      ws.onClose = () => { sockets.delete(ws); detach?.() }
      return
    }
    if (url.pathname !== '/__devhost/ws' || url.searchParams.get('token') !== token || origin !== base) {
      socket.end('HTTP/1.1 403 Forbidden\r\n\r\n')
      return
    }
    const ws = acceptWebSocket(req, socket)
    if (!ws) return
    sockets.add(ws)
    attachControlSocket(runtime, ws, () => sockets.delete(ws))
  })

  return new Promise((resolve, reject) => {
    httpServer.once('error', reject)
    httpServer.listen(options.port ?? 0, host, () => {
      const address = httpServer.address() as AddressInfo
      base = `http://${host}:${address.port}`
      resolve({
        url: base, token, appEntryUrl: appEntryUrl(),
        close: () => new Promise<void>((done) => {
          sockets.forEach((ws) => ws.close())
          httpServer.closeAllConnections?.()
          httpServer.close(() => done())
        }),
      })
    })
  })
}

// attachControlSocket bridges one Dev Host page: app iframe handshakes and
// requests travel as JSON; the page also gets state and inspector records.
function attachControlSocket(runtime: DevServer, ws: DevSocket, onClose: () => void) {
  const sessions = new Map<string, HostSession>()
  const sendJSON = (value: unknown) => ws.send(JSON.stringify(value))
  let stateQueued = false
  const pushState = () => {
    if (stateQueued) return
    stateQueued = true
    setTimeout(() => { stateQueued = false; sendJSON({ op: 'state', state: runtime.state() }) }, 16)
  }
  const offChange = runtime.onChange(pushState)
  const offRecord = runtime.onRecord((record) => sendJSON({ op: 'record', record }))
  ws.onClose = () => {
    offChange()
    offRecord()
    sessions.forEach((session) => session.close(false))
    onClose()
  }
  const findClient = (id: unknown) => [...runtime.clients].find((client) => client.id === id)
  const findChannel = (worldId: unknown, channelId: unknown) => runtime.worlds.get(String(worldId))?.channels.get(String(channelId))
  ws.onMessage = (text) => {
    let message: any
    try { message = JSON.parse(text) } catch { return }
    const reply = (value: Record<string, unknown>) => sendJSON({ ...value, replyTo: message.id })
    try {
      switch (message.op) {
        case 'hello': sendJSON({ op: 'state', state: runtime.state() }); sendJSON({ op: 'records', records: runtime.inspector.slice(-500) }); return
        case 'open': {
          const client = findClient(message.clientId)
          const world = client?.world
          const instance = world?.instances.get(String(message.instanceId))
          if (!client || !instance || !isEmbedHandshakeRequest(message.handshake)) throw new Error('NOT_FOUND')
          const session = client.openSession(instance, (out) => sendJSON({ op: 'post', sessionId: session.id, message: out }))
          sessions.set(session.id, session)
          reply({ op: 'ack', ack: session.handshake(message.handshake) })
          return
        }
        case 'request': sessions.get(String(message.sessionId))?.receive(message.message); return
        case 'detach': { const session = sessions.get(String(message.sessionId)); session?.close(false); sessions.delete(String(message.sessionId)); return }
        case 'connect': {
          const channel = findChannel(message.worldId, message.channelId)
          if (!channel) throw new Error('NOT_FOUND')
          const client = channel.connect({ userId: String(message.userId), role: message.role as WorldRole | undefined })
          reply({ op: 'ok', clientId: client.id })
          return
        }
        case 'switchChannel': {
          const client = findClient(message.clientId)
          const channel = client && findChannel(client.world.id, message.channelId)
          if (!client || !channel) throw new Error('NOT_FOUND')
          client.switchChannel(channel)
          break
        }
        case 'disconnect': findClient(message.clientId)?.disconnect(); break
        case 'reconnect': findClient(message.clientId)?.reconnect(); break
        case 'closeClient': findClient(message.clientId)?.close(); break
        case 'faults': findClient(message.clientId)?.setFaults(message.faults || {}); break
        case 'setRole': runtime.worlds.get(String(message.worldId))?.setRole(String(message.userId), message.role as WorldRole); break
        case 'setCanSend': runtime.worlds.get(String(message.worldId))?.setCanSend(String(message.userId), String(message.channelId), !!message.allowed); break
        case 'sendMessage': {
          const client = findClient(message.clientId)
          if (!client) throw new Error('NOT_FOUND')
          reply({ op: 'ok', result: runtime.sendMessage(client, { text: message.text, icMode: message.icMode }) })
          return
        }
        default: throw new Error('INVALID_PARAMS: unknown op')
      }
      reply({ op: 'ok' })
    } catch (error) {
      reply({ op: 'error', error: error instanceof Error ? error.message : String(error) })
    }
  }
}
