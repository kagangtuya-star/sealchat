// Tiny Chrome DevTools Protocol driver for browser tests (Node's built-in
// WebSocket, flattened sessions so out-of-process iframes are reachable).
import { spawn, type ChildProcess } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

export const findChrome = () => {
  const candidates = [process.env.CHROME_PATH, '/usr/bin/google-chrome', '/usr/bin/google-chrome-stable', '/usr/bin/chromium', '/usr/bin/chromium-browser',
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe']
  return candidates.find((file) => file && fs.existsSync(file)) || null
}

interface Context { id: number; sessionId: string; frameId?: string }

export class Browser {
  private process: ChildProcess
  private socket!: WebSocket
  private counter = 0
  private pending = new Map<number, { resolve: (value: any) => void; reject: (error: Error) => void }>()
  private readonly profile: string
  readonly contexts = new Map<string, Context>()
  // Uncaught exceptions and console errors from every attached target.
  readonly errors: string[] = []
  pageSession = ''

  private constructor(child: ChildProcess, profile: string) {
    this.process = child
    this.profile = profile
  }

  static async launch(executable: string) {
    const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'channel-app-chrome-'))
    const child = spawn(executable, ['--headless=new', '--remote-debugging-port=0', `--user-data-dir=${profile}`, '--no-first-run', '--no-default-browser-check',
      '--disable-extensions', '--disable-background-networking', '--disable-dev-shm-usage', 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] })
    const browser = new Browser(child, profile)
    const endpoint = await new Promise<string>((resolve, reject) => {
      let output = ''
      const timer = setTimeout(() => reject(new Error(`Chrome did not start: ${output.slice(-400)}`)), 20_000)
      child.stderr!.on('data', (chunk) => {
        output += chunk
        const match = /DevTools listening on (ws:\/\/\S+)/.exec(output)
        if (match) { clearTimeout(timer); resolve(match[1]) }
      })
      child.once('exit', (code) => { clearTimeout(timer); reject(new Error(`Chrome exited ${code}: ${output.slice(-400)}`)) })
    })
    await browser.connect(endpoint)
    return browser
  }

  private connect(endpoint: string) {
    return new Promise<void>((resolve, reject) => {
      this.socket = new WebSocket(endpoint)
      this.socket.onopen = () => resolve()
      this.socket.onerror = () => reject(new Error('CDP connection failed'))
      this.socket.onmessage = (event) => this.onMessage(JSON.parse(String(event.data)))
    })
  }

  private onMessage(message: any) {
    if (message.id !== undefined) {
      const pending = this.pending.get(message.id)
      this.pending.delete(message.id)
      if (message.error) pending?.reject(new Error(`${message.error.message} ${message.error.data || ''}`))
      else pending?.resolve(message.result)
      return
    }
    const sessionId = message.sessionId || ''
    switch (message.method) {
      case 'Target.attachedToTarget': {
        const child = message.params.sessionId
        void this.send('Runtime.enable', {}, child).catch(() => undefined)
        void this.send('Target.setAutoAttach', { autoAttach: true, waitForDebuggerOnStart: false, flatten: true }, child).catch(() => undefined)
        break
      }
      case 'Target.detachedFromTarget':
        for (const [key, context] of this.contexts) if (context.sessionId === message.params.sessionId) this.contexts.delete(key)
        break
      case 'Runtime.executionContextCreated': {
        const context = message.params.context
        if (context.auxData?.isDefault) this.contexts.set(`${sessionId}:${context.id}`, { id: context.id, sessionId, frameId: context.auxData.frameId })
        break
      }
      case 'Runtime.exceptionThrown':
        this.errors.push(message.params.exceptionDetails?.exception?.description || message.params.exceptionDetails?.text)
        break
      case 'Runtime.consoleAPICalled':
        if (message.params.type === 'error' || message.params.type === 'warning') this.errors.push(message.params.args.map((arg: any) => arg.value ?? arg.description).join(' '))
        break
      case 'Runtime.executionContextDestroyed':
        this.contexts.delete(`${sessionId}:${message.params.executionContextId}`)
        break
      case 'Runtime.executionContextsCleared':
        for (const [key, context] of this.contexts) if (context.sessionId === sessionId) this.contexts.delete(key)
        break
    }
  }

  // A detached frame target may never answer; calls time out instead.
  send(method: string, params: Record<string, unknown> = {}, sessionId?: string, timeoutMs = 5000): Promise<any> {
    const id = ++this.counter
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => { this.pending.delete(id); reject(new Error(`CDP ${method} timed out`)) }, timeoutMs)
      this.pending.set(id, {
        resolve: (value) => { clearTimeout(timer); resolve(value) },
        reject: (error) => { clearTimeout(timer); reject(error) },
      })
      this.socket.send(JSON.stringify({ id, method, params, ...(sessionId ? { sessionId } : {}) }))
    })
  }

  async openPage(url: string) {
    const { targetId } = await this.send('Target.createTarget', { url: 'about:blank' })
    const { sessionId } = await this.send('Target.attachToTarget', { targetId, flatten: true })
    this.pageSession = sessionId
    await this.send('Page.enable', {}, sessionId)
    await this.send('Runtime.enable', {}, sessionId)
    await this.send('Target.setAutoAttach', { autoAttach: true, waitForDebuggerOnStart: false, flatten: true }, sessionId)
    await this.send('Page.navigate', { url }, sessionId)
  }

  async evaluate(context: Context, expression: string) {
    const result = await this.send('Runtime.evaluate', { expression, contextId: context.id, awaitPromise: true, returnByValue: true }, context.sessionId || undefined)
    if (result.exceptionDetails) throw new Error(result.exceptionDetails.exception?.description || result.exceptionDetails.text)
    return result.result.value
  }

  // evaluateInPage runs in the top-level Dev Host document.
  async evaluateInPage(expression: string) {
    const result = await this.send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true }, this.pageSession)
    if (result.exceptionDetails) throw new Error(result.exceptionDetails.exception?.description || result.exceptionDetails.text)
    return result.result.value
  }

  async close() {
    try { await this.send('Browser.close') } catch { /* already gone */ }
    this.socket?.close()
    await new Promise<void>((resolve) => {
      if (this.process.exitCode !== null) return resolve()
      const timer = setTimeout(() => { this.process.kill('SIGKILL'); resolve() }, 3000)
      this.process.once('exit', () => { clearTimeout(timer); resolve() })
    })
    fs.rmSync(this.profile, { recursive: true, force: true })
  }
}

export const waitFor = async <T>(probe: () => Promise<T | undefined | null | false>, what: string, timeoutMs = 15_000): Promise<T> => {
  const started = Date.now()
  let last: unknown
  for (;;) {
    try {
      const value = await probe()
      if (value) return value as T
      last = value
    } catch (error) {
      last = error
    }
    if (Date.now() - started > timeoutMs) throw new Error(`timed out waiting for ${what} (last: ${last instanceof Error ? last.message : JSON.stringify(last)})`)
    await new Promise((resolve) => setTimeout(resolve, 100))
  }
}
