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
  const api = (path, origin, body, token) => fetch(`http://127.0.0.1:${port}/api/embed/${path}`, {
    method: body ? 'POST' : 'GET',
    headers: { Origin: origin, ...(body ? { 'Content-Type': 'application/json' } : {}), ...(token ? { Authorization: `Bearer ${token}` } : {}) },
    ...(body ? { body: JSON.stringify(body) } : {}),
  })
  const start = async (origin = 'https://embed.example') => {
    const verifier = 'cd'.repeat(32)
    const prepared = await api('prepare', origin, { requestId, verifier })
    assert.equal(prepared.status, 200)
    const startUrl = new URL((await prepared.json()).startUrl)
    assert.ok(!startUrl.href.includes(verifier))
    const response = await get(startUrl.pathname + startUrl.search)
    assert.equal(response.status, 302)
    const authorize = new URL(response.headers.get('location'))
    assert.equal(authorize.pathname, '/api/v1/connect/authorize')
    assert.equal(authorize.searchParams.get('redirect_uri'), `${base}/auth/sealchat/callback`)
    assert.match(response.headers.get('set-cookie'), /HttpOnly; SameSite=Lax/)
    assert.ok(!response.headers.get('set-cookie').includes('; Secure'))
    assert.equal((await get(startUrl.pathname + startUrl.search)).status, 400)
    return { state: authorize.searchParams.get('state'), cookie: response.headers.get('set-cookie').split(';')[0], verifier, origin }
  }
  const callback = (flow, extra = {}) => fetch(`http://127.0.0.1:${port}/auth/sealchat/callback?` + new URLSearchParams({ state: flow.state, code: 'one-time-code', ...extra }), { headers: { Cookie: flow.cookie }, redirect: 'manual' })
  const messageFrom = page => {
    const calls = []
    runInNewContext(page.match(/<script>([\s\S]*?)<\/script>/)[1], { location: { origin: base }, window: { opener: { postMessage: (...args) => calls.push(args) }, close() {} } })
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
  await t.test('跨站嵌入交接码、请求头会话和注销完整链路，密钥仅在后端兑换', async () => {
    const flow = await start()
    const response = await callback(flow)
    const page = await response.text()
    const [message, origin] = messageFrom(page)
    assert.equal(origin, 'https://embed.example')
    assert.equal(message.requestId, requestId)
    assert.equal(message.type, 'sealchat-connect-demo.result')
    assert.equal(message.ok, true)
    assert.equal(typeof message.handoffCode, 'string')
    assert.equal(message.identity, undefined)
    assert.ok(!page.includes(identity.sub))
    assert.ok(!page.includes(identity.nickname))
    assert.ok(!page.includes(flow.verifier))
    assert.ok(!page.includes('demo_sid='))
    assert.ok(!page.includes(secret))
    assert.deepEqual(exchanges.at(-1), { method: 'POST', path: '/api/v1/connect/token', body: { client_id: 'scc_demo', client_secret: secret, code: 'one-time-code', redirect_uri: `${base}/auth/sealchat/callback` } })
    const exchange = { handoffCode: message.handoffCode, requestId, verifier: flow.verifier }
    for (const [origin, input] of [
      ['https://attacker.example', exchange],
      [flow.origin, { ...exchange, requestId: 'wrong' }],
      [flow.origin, { ...exchange, verifier: 'ef'.repeat(32) }],
    ]) assert.equal((await api('exchange', origin, input)).status, 400)
    const exchanged = await api('exchange', flow.origin, exchange)
    assert.equal(exchanged.status, 200)
    assert.equal(exchanged.headers.get('access-control-allow-origin'), '*')
    assert.equal(exchanged.headers.get('access-control-allow-credentials'), null)
    assert.equal(exchanged.headers.get('set-cookie'), null)
    const session = await exchanged.json()
    assert.equal(session.expiresIn, 900)
    assert.equal((await api('exchange', flow.origin, exchange)).status, 400)
    assert.equal((await api('session', flow.origin)).status, 401)
    assert.equal((await api('session', 'https://attacker.example', undefined, session.sessionToken)).status, 401)
    const protectedData = await (await api('session', flow.origin, undefined, session.sessionToken)).json()
    assert.equal(protectedData.user.sealchatSub, identity.sub)
    assert.deepEqual(Object.keys(protectedData.user).sort(), ['displayName', 'id', 'sealchatSub', 'username'])
    assert.equal((await api('logout', flow.origin, {}, session.sessionToken)).status, 200)
    assert.equal((await api('session', flow.origin, undefined, session.sessionToken)).status, 401)
    const before = exchanges.length
    assert.equal((await callback(flow)).status, 302)
    assert.equal(exchanges.length, before)
  })
  await t.test('opaque origin 可以接收本次认证结果', async () => {
    const flow = await start('null')
    const [message, origin] = messageFrom(await (await callback(flow)).text())
    assert.equal(origin, '*')
    assert.equal(message.requestId, requestId)
    assert.equal(message.ok, true)
    const exchanged = await api('exchange', 'null', { handoffCode: message.handoffCode, requestId, verifier: flow.verifier })
    assert.equal(exchanged.status, 200)
    assert.equal((await api('session', 'null', undefined, (await exchanged.json()).sessionToken)).status, 200)
  })
  await t.test('Cookie 不匹配、重放和未知 state 均不兑换身份', async () => {
    const flow = await start()
    const before = exchanges.length
    const [message] = messageFrom(await (await callback({ ...flow, cookie: 'sc_state=wrong' })).text())
    assert.equal(message.ok, false)
    assert.equal(message.handoffCode, undefined)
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
  await t.test('并发登录使用独立 state Cookie', async () => {
    const a = await start()
    const b = await start()
    assert.notEqual(a.cookie.split('=')[0], b.cookie.split('=')[0])
    for (const flow of [a, b]) {
      const [message] = messageFrom(await (await callback({ ...flow, cookie: `${a.cookie}; ${b.cookie}` })).text())
      assert.equal(message.ok, true)
    }
  })
  await t.test('CORS 预检不需要 Cookie；拒绝无效准备参数和未准备的弹窗', async () => {
    const preflight = await fetch(`http://127.0.0.1:${port}/api/embed/exchange`, { method: 'OPTIONS', headers: { Origin: 'null', 'Access-Control-Request-Method': 'POST', 'Access-Control-Request-Headers': 'content-type,authorization' } })
    assert.equal(preflight.status, 204)
    assert.equal(preflight.headers.get('access-control-allow-origin'), '*')
    assert.match(preflight.headers.get('access-control-allow-headers'), /Authorization/)
    for (const [origin, input] of [
      ['https://embed.example/path', { requestId, verifier: 'cd'.repeat(32) }],
      ['https://embed.example', { requestId: 'bad', verifier: 'cd'.repeat(32) }],
      ['null', { requestId, verifier: 'short' }],
      ['null', { requestId: [requestId], verifier: 'cd'.repeat(32) }],
      ['null', { requestId, verifier: 'cd'.repeat(32), padding: 'x'.repeat(9000) }],
    ]) assert.equal((await api('prepare', origin, input)).status, 400)
    for (const override of [{ popup: '0' }, { intent: 'bind' }, { flow: 'unknown' }]) {
      const response = await get('/auth/sealchat/start?' + new URLSearchParams({ demo: '1', popup: '1', ...override }))
      assert.equal(response.status, 400)
    }
  })
  await t.test('独立页面的 Cookie 登录继续可用', async () => {
    const response = await get('/auth/sealchat/start')
    const authorize = new URL(response.headers.get('location'))
    const result = await callback({ state: authorize.searchParams.get('state'), cookie: response.headers.get('set-cookie').split(';')[0] })
    assert.equal(result.status, 302)
    assert.match(result.headers.get('set-cookie'), /demo_sid=/)
    const sid = result.headers.get('set-cookie').match(/demo_sid=[^;,\s]+/)[0]
    assert.equal((await fetch(`http://127.0.0.1:${port}/api/embed/session`, { headers: { Origin: base, Cookie: sid } })).status, 401)
    const existingPopup = await fetch(`http://127.0.0.1:${port}/auth/sealchat/start?popup=1`, { headers: { Cookie: sid }, redirect: 'manual' })
    assert.equal(existingPopup.status, 200)
    const [message] = messageFrom(await existingPopup.text())
    assert.equal(message.type, 'sealchat-connect')
  })
})

function clientPage(fetchOverride, { origin = 'null', storage, base = 'http://localhost:5173' } = {}) {
  const elements = new Map()
  for (const id of ['connect-form', 'server', 'login', 'status', 'result', 'clear', 'session']) {
    elements.set(`#${id}`, { value: base, dataset: {}, addEventListener(name, fn) { this[name] = fn } })
  }
  const listeners = new Map()
  const popup = { closed: false, close() { this.closed = true }, location: { replace(url) { opened = new URL(url) } } }
  let opened
  const calls = []
  const window = {
    origin, sessionStorage: storage,
    open(url) { opened = new URL(url); return popup },
    addEventListener: (name, fn) => listeners.set(name, fn),
    removeEventListener: name => listeners.delete(name),
  }
  runInNewContext(script, {
    document: { querySelector: selector => elements.get(selector) }, window,
    location: { origin, protocol: origin === 'null' ? 'about:' : new URL(origin).protocol }, crypto: webcrypto, URL, URLSearchParams, Uint8Array,
    AbortController,
    fetch: async (url, options) => {
      calls.push({ url, ...options })
      if (fetchOverride) return fetchOverride(url, options)
      const data = url.endsWith('/prepare') ? { startUrl: 'http://localhost:5173/auth/sealchat/start?demo=1&popup=1&flow=prepared' }
        : url.endsWith('/exchange') ? { sessionToken: 'a'.repeat(43), expiresIn: 900 }
        : url.endsWith('/session') ? { user: { sealchatSub: identity.sub }, expiresAt: '2099-01-01T00:00:00Z' } : { ok: true }
      return { ok: true, status: 200, json: async () => data }
    },
    setInterval: () => 1, setTimeout: () => 2, clearInterval() {}, clearTimeout() {},
  })
  return { elements, listeners, popup, calls, get opened() { return opened } }
}

test('页面验证消息来源、使用随机凭据兑换令牌并以请求头访问 API', async () => {
  const p = clientPage()
  const { elements, listeners, popup, calls } = p
  await elements.get('#connect-form').submit({ preventDefault() {} })
  assert.equal(p.opened.searchParams.get('flow'), 'prepared')
  const prepared = JSON.parse(calls[0].body)
  assert.match(prepared.verifier, /^[a-f0-9]{64}$/)
  assert.ok(!p.opened.href.includes(prepared.verifier))
  const message = { origin: 'http://localhost:5173', source: popup, data: { type: 'sealchat-connect-demo.result', requestId: prepared.requestId, ok: true, handoffCode: 'one-time-handoff' } }
  for (const spoof of [{ ...message, origin: 'https://attacker.example' }, { ...message, source: {} }, { ...message, data: { ...message.data, requestId: 'wrong' } }]) {
    await listeners.get('message')(spoof)
    assert.equal(elements.get('#result').textContent, '')
    assert.equal(popup.closed, false)
  }
  assert.equal(calls.length, 1)
  await listeners.get('message')(message)
  assert.deepEqual(JSON.parse(elements.get('#result').textContent).user, { sealchatSub: identity.sub })
  assert.equal(elements.get('#status').textContent, '认证成功，应用会话有效')
  assert.equal(JSON.parse(calls[1].body).verifier, prepared.verifier)
  assert.equal(calls[2].headers.Authorization, 'Bearer ' + 'a'.repeat(43))
  assert.ok(calls.every(call => call.credentials === 'omit'))
  assert.ok(!elements.get('#result').textContent.includes('a'.repeat(43)))
  assert.equal(elements.get('#login').disabled, false)
  assert.equal(popup.closed, true)
  assert.equal(listeners.has('message'), false)
  await elements.get('#clear').click()
  assert.equal(elements.get('#status').textContent, '尚未认证')
  assert.equal(calls.at(-1).headers.Authorization, 'Bearer ' + 'a'.repeat(43))
  assert.equal(elements.get('#session').disabled, true)
})

test('刷新恢复先验证服务；隔离地址、过期、401、存储不可用和退出竞态', async () => {
  const records = new Map()
  const storage = { getItem: key => records.get(key) ?? null, setItem: (key, value) => records.set(key, value), removeItem: key => records.delete(key) }
  const env = { storage, origin: 'https://app.example' }
  const page = clientPage(undefined, env)
  await page.elements.get('#connect-form').submit({ preventDefault() {} })
  const { requestId } = JSON.parse(page.calls[0].body)
  await page.listeners.get('message')({ origin: 'http://localhost:5173', source: page.popup,
    data: { type: 'sealchat-connect-demo.result', requestId, ok: true, handoffCode: 'once' } })
  const [[key, raw]] = records
  const saved = JSON.parse(raw)
  assert.deepEqual(saved, { base: 'http://localhost:5173', token: 'a'.repeat(43), expiresAt: Date.parse('2099-01-01T00:00:00Z') })
  const flush = () => new Promise(resolve => setImmediate(resolve))
  const restored = clientPage(undefined, env)
  assert.equal(restored.elements.get('#login').disabled, true)
  await flush()
  assert.equal(restored.calls.length, 1)
  assert.equal(restored.calls[0].url, saved.base + '/api/embed/session')
  assert.equal(restored.calls[0].credentials, 'omit')
  assert.equal(restored.calls[0].redirect, 'error')
  assert.equal(JSON.parse(restored.elements.get('#result').textContent).user.sealchatSub, identity.sub)
  for (const override of [{ origin: 'null' }, { origin: 'https://another.example' }, { base: 'http://localhost:5174' },
    { storage: { getItem() { throw Error('denied') } } }]) {
    assert.equal(clientPage(undefined, { ...env, ...override }).calls.length, 0)
  }
  for (const override of [{ expiresAt: Date.now() - 1 }, { base: 'https://wrong.example' }]) {
    records.set(key, JSON.stringify({ ...saved, ...override }))
    assert.equal(clientPage(undefined, env).calls.length, 0)
    assert.equal(records.size, 0)
  }
  records.set(key, raw)
  clientPage(async () => { throw Error('offline') }, env)
  await flush()
  assert.equal(records.get(key), raw)
  clientPage(async () => ({ ok: false, status: 401, json: async () => ({ error: 'expired' }) }), env)
  await flush()
  assert.equal(records.size, 0)
  records.set(key, raw)
  let finish
  const stale = clientPage(url => url.endsWith('/session') ? new Promise(resolve => { finish = resolve })
    : Promise.resolve({ ok: true, json: async () => ({ ok: true }) }), env)
  await stale.elements.get('#clear').click()
  finish({ ok: true, json: async () => ({ user: identity, expiresAt: new Date(saved.expiresAt).toISOString() }) })
  await flush()
  assert.equal(records.size, 0)
  assert.equal(stale.elements.get('#status').textContent, '尚未认证')
})

test('取消后到达的准备响应不能重新打开登录流程', async () => {
  let resolve
  const p = clientPage(() => new Promise(done => { resolve = done }))
  const pending = p.elements.get('#connect-form').submit({ preventDefault() {} })
  assert.equal(p.opened.href, 'about:blank')
  await p.elements.get('#clear').click()
  resolve({ ok: true, json: async () => ({ startUrl: 'http://localhost:5173/auth/sealchat/start' }) })
  await pending
  assert.equal(p.opened.href, 'about:blank')
  assert.equal(p.popup.closed, true)
  assert.equal(p.listeners.has('message'), false)
})
