// Minimal RFC 6455 server side for the loopback Dev Host link (text frames,
// fragmentation, ping/pong, close). Avoids adding a WebSocket dependency.
import { createHash } from 'node:crypto'
import type { IncomingMessage } from 'node:http'
import type { Duplex } from 'node:stream'

const GUID = '258EAFA5-E914-47DA-95CA-C5AB0DC85B11'
const MAX_MESSAGE = 4 << 20

export interface DevSocket {
  send(text: string): void
  close(): void
  onMessage: ((text: string) => void) | null
  onClose: (() => void) | null
}

const frame = (opcode: number, payload: Buffer) => {
  const length = payload.length
  const header = length < 126 ? Buffer.alloc(2) : length < 65536 ? Buffer.alloc(4) : Buffer.alloc(10)
  header[0] = 0x80 | opcode
  if (length < 126) header[1] = length
  else if (length < 65536) { header[1] = 126; header.writeUInt16BE(length, 2) }
  else { header[1] = 127; header.writeBigUInt64BE(BigInt(length), 2) }
  return Buffer.concat([header, payload])
}

export function acceptWebSocket(request: IncomingMessage, socket: Duplex): DevSocket | null {
  const key = request.headers['sec-websocket-key']
  if (typeof key !== 'string' || request.headers.upgrade?.toLowerCase() !== 'websocket') {
    socket.end('HTTP/1.1 400 Bad Request\r\n\r\n')
    return null
  }
  const accept = createHash('sha1').update(key + GUID).digest('base64')
  socket.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`)
  let buffer = Buffer.alloc(0)
  let fragments: Buffer[] = []
  let closed = false
  const ws: DevSocket = {
    onMessage: null,
    onClose: null,
    send(text) { if (!closed) socket.write(frame(0x1, Buffer.from(text, 'utf8'))) },
    close() {
      if (closed) return
      closed = true
      socket.end(frame(0x8, Buffer.alloc(0)))
      ws.onClose?.()
    },
  }
  socket.on('data', (chunk: Buffer) => {
    buffer = Buffer.concat([buffer, chunk])
    for (;;) {
      if (buffer.length < 2) return
      const fin = (buffer[0] & 0x80) !== 0
      const opcode = buffer[0] & 0x0f
      const masked = (buffer[1] & 0x80) !== 0
      let length = buffer[1] & 0x7f
      let offset = 2
      if (length === 126) { if (buffer.length < 4) return; length = buffer.readUInt16BE(2); offset = 4 }
      else if (length === 127) { if (buffer.length < 10) return; length = Number(buffer.readBigUInt64BE(2)); offset = 10 }
      if (!masked || length > MAX_MESSAGE) { ws.close(); return }
      if (buffer.length < offset + 4 + length) return
      const mask = buffer.subarray(offset, offset + 4)
      const payload = Buffer.from(buffer.subarray(offset + 4, offset + 4 + length))
      for (let i = 0; i < payload.length; i++) payload[i] ^= mask[i % 4]
      buffer = buffer.subarray(offset + 4 + length)
      if (opcode === 0x8) { ws.close(); return }
      if (opcode === 0x9) { socket.write(frame(0xa, payload)); continue }
      if (opcode === 0xa) continue
      if (opcode === 0x1 || opcode === 0x0) {
        fragments.push(payload)
        if (fragments.reduce((sum, part) => sum + part.length, 0) > MAX_MESSAGE) { ws.close(); return }
        if (fin) {
          const text = Buffer.concat(fragments).toString('utf8')
          fragments = []
          ws.onMessage?.(text)
        }
        continue
      }
      ws.close()
      return
    }
  })
  socket.on('close', () => { if (!closed) { closed = true; ws.onClose?.() } })
  socket.on('error', () => socket.destroy())
  return ws
}
