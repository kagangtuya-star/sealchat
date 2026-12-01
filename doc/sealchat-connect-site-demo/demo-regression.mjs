// 零依赖回归：真实 HTTP 发起/回调 + 页面消息来源校验，不连接真实 SealChat。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import { webcrypto } from 'node:crypto'
import { fileURLToPath } from 'node:url'

const html = readFileSync(new URL('./demo.html', import.meta.url), 'utf8')
const script = html.match(/<script>([\s\S]*?)<\/script>/)[1]
const secret = 'scs_demo_regression_only'
const identity = { sub: 'user-123', username: 'alice', nickname: 'Alice', avatar: '', intent: 'login', clientId: 'scc_demo', authTime: 123 }
const requestId = 'ab'.repeat(16)

async function listen(server) {
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  return server.address().port
}

test('最小页与后端端口、授权回调', async t => {
  const exchanges = []
  const sealchat = createServer(async (req, res) => {
    let body = ''
    for await (const chunk of req) body += chunk
    exchanges.push({ method: req.method, path: req.url, body: JSON.parse(body) })
    res.writeHead(200, { 'Content-Type': 'application/json' })
    res.end(JSON.stringify(identity))
  })
  const sealchatPort = await listen(sealchat)
  t.after(() => { sealchat.closeAllConnections(); sealchat.close() })
  const reservation = createServer()
  const port = await listen(reservation)
  await new Promise(resolve => reservation.close(resolve))
  const base = `http://localhost:${port}`
  const child = spawn(process.execPath, [fileURLToPath(new URL('./server.mjs', import.meta.url))], {
    env: { ...process.env, PORT: String(port), HOST: '127.0.0.1', PUBLIC_URL: '', SEALCHAT_URL: `http://127.0.0.1:${sealchatPort}`, CLIENT_ID: 'scc_demo', CLIENT_SECRET: secret },
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  const exited = once(child, 'exit')
  t.after(async () => { if (child.exitCode === null) child.kill(); await exited })
  await Promise.race([
    once(child.stdout, 'data'),
    exited.then(() => { throw new Error('示例服务未能启动') }),
  ])
  // 请求走 127.0.0.1；PUBLIC_URL 默认仍为 localhost，验证 PORT 单独设置有效。
  const get = path => fetch(`http://127.0.0.1:${port}${path}`, { redirect: 'manual' })
  const start = async (origin = 'https://embed.example') => {
    const response = await get('/auth/sealchat/start?' + new URLSearchParams({ demo: '1', popup: '1', demo_request: requestId, opener_origin: origin }))
    assert.equal(response.status, 302)
    const authorize = new URL(response.headers.get('location'))
    assert.equal(authorize.pathname, '/api/v1/connect/authorize')
    assert.equal(authorize.searchParams.get('redirect_uri'), `${base}/auth/sealchat/callback`)
    return { state: authorize.searchParams.get('state'), cookie: response.headers.get('set-cookie').split(';')[0] }
  }
  const callback = (flow, extra = {}) => fetch(`http://127.0.0.1:${port}/auth/sealchat/callback?` + new URLSearchParams({ state: flow.state, code: 'one-time-code', ...extra }), { headers: { Cookie: flow.cookie }, redirect: 'manual' })
  const messageFrom = page => {
    const calls = []
    runInNewContext(page.match(/<script>([\s\S]*?)<\/script>/)[1], { window: { opener: { postMessage: (...args) => calls.push(args) }, close() {} } })
    assert.equal(calls.length, 1)
    return JSON.parse(JSON.stringify(calls[0])) // VM 对象转为当前 realm，按 JSON 协议比较。
  }

  await t.test('服务页包含实际端口且不泄露密钥', async () => {
    for (const path of ['/demo', '/demo.html']) {
      const response = await get(path)
      assert.equal(response.status, 200)
      const page = await response.text()
      assert.ok(page.includes(`value="${base}"`))
      assert.ok(!page.includes(secret))
    }
  })
  await t.test('HTML 嵌入回传身份，密钥仅在后端兑换', async () => {
    const flow = await start()
    const response = await callback(flow)
    const page = await response.text()
    const [message, origin] = messageFrom(page)
    assert.equal(origin, 'https://embed.example')
    assert.equal(message.requestId, requestId)
    assert.equal(message.type, 'sealchat-connect-demo.result')
    assert.equal(message.ok, true)
    assert.deepEqual(message.identity, identity)
    assert.ok(!page.includes(secret))
    assert.deepEqual(exchanges.at(-1), { method: 'POST', path: '/api/v1/connect/token', body: { client_id: 'scc_demo', client_secret: secret, code: 'one-time-code', redirect_uri: `${base}/auth/sealchat/callback` } })
    const before = exchanges.length
    assert.equal((await callback(flow)).status, 302)
    assert.equal(exchanges.length, before)
  })
  await t.test('opaque origin 可以接收本次认证结果', async () => {
    const [message, origin] = messageFrom(await (await callback(await start('null'))).text())
    assert.equal(origin, '*')
    assert.equal(message.requestId, requestId)
    assert.equal(message.ok, true)
  })
  await t.test('Cookie 不匹配、重放和未知 state 均不兑换身份', async () => {
    const flow = await start()
    const before = exchanges.length
    const [message] = messageFrom(await (await callback({ ...flow, cookie: 'sc_state=wrong' })).text())
    assert.equal(message.ok, false)
    assert.equal(message.identity, null)
    assert.equal((await callback(flow)).status, 302)
    assert.equal((await callback({ ...flow, state: 'unknown' })).status, 302)
    assert.equal(exchanges.length, before)
  })
  await t.test('取消授权能回传错误', async () => {
    const before = exchanges.length
    const [message] = messageFrom(await (await callback(await start(), { error: 'access_denied' })).text())
    assert.equal(message.ok, false)
    assert.equal(message.message, '已取消')
    assert.equal(exchanges.length, before)
  })
  await t.test('拒绝无效 demo 参数', async () => {
    for (const override of [{ popup: '0' }, { intent: 'bind' }, { demo_request: 'bad' }, { opener_origin: 'https://embed.example/path' }, { opener_origin: 'javascript:alert(1)' }]) {
      const response = await get('/auth/sealchat/start?' + new URLSearchParams({ demo: '1', popup: '1', demo_request: requestId, opener_origin: 'https://embed.example', ...override }))
      assert.equal(response.status, 400)
    }
  })
})

test('页面只接受指定服务、弹窗和本次请求的消息', () => {
  const elements = new Map()
  for (const id of ['connect-form', 'server', 'login', 'status', 'result', 'clear']) {
    elements.set(`#${id}`, { value: 'http://localhost:5173', dataset: {}, addEventListener(name, fn) { this[name] = fn } })
  }
  const listeners = new Map()
  const popup = { closed: false, close() { this.closed = true } }
  let opened
  const window = {
    open(url) { opened = new URL(url); return popup },
    addEventListener: (name, fn) => listeners.set(name, fn),
    removeEventListener: name => listeners.delete(name),
  }
  runInNewContext(script, {
    document: { querySelector: selector => elements.get(selector) }, window,
    location: { origin: 'null' }, crypto: webcrypto, URL, URLSearchParams, Uint8Array,
    setInterval: () => 1, setTimeout: () => 2, clearInterval() {}, clearTimeout() {},
  })
  elements.get('#connect-form').submit({ preventDefault() {} })
  assert.equal(opened.searchParams.get('opener_origin'), 'null')
  const message = { origin: 'http://localhost:5173', source: popup, data: { type: 'sealchat-connect-demo.result', requestId: opened.searchParams.get('demo_request'), ok: true, identity } }
  for (const spoof of [{ ...message, origin: 'https://attacker.example' }, { ...message, source: {} }, { ...message, data: { ...message.data, requestId: 'wrong' } }]) {
    listeners.get('message')(spoof)
    assert.equal(elements.get('#result').textContent, '')
    assert.equal(popup.closed, false)
  }
  listeners.get('message')(message)
  assert.deepEqual(JSON.parse(elements.get('#result').textContent), identity)
  assert.equal(elements.get('#status').textContent, '认证成功')
  assert.equal(elements.get('#login').disabled, false)
  assert.equal(popup.closed, true)
  assert.equal(listeners.has('message'), false)
  elements.get('#clear').click()
  assert.equal(elements.get('#status').textContent, '尚未认证')
})
