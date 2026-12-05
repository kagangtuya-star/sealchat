// SealChat Connect 独立网站示例（Node.js 18+，零依赖）。
//
// 演示：独立页面的账号绑定 + 跨站 iframe 的弹窗、一次性交接和 Bearer 应用会话。
// 数据只存在内存中，重启即清空；仅用于理解接入流程，不是生产实现。
//
// 运行：
//   SEALCHAT_URL=https://chat.example.com \
//   CLIENT_ID=scc_xxx CLIENT_SECRET=scs_xxx \
//   PUBLIC_URL=http://localhost:5173 node server.mjs
//
// 在 SealChat「平台管理 → 外站登录」中登记：
//   回调地址：<PUBLIC_URL>/auth/sealchat/callback
//   入口地址：<PUBLIC_URL>/auth/sealchat/start

import { createServer } from 'node:http'
import { createHash, randomBytes, scryptSync, timingSafeEqual } from 'node:crypto'
import { readFileSync } from 'node:fs'

const SEALCHAT_URL = (process.env.SEALCHAT_URL || '').replace(/\/+$/, '') // 含 SealChat 的 webUrl 前缀
const CLIENT_ID = process.env.CLIENT_ID || ''
const CLIENT_SECRET = process.env.CLIENT_SECRET || ''
const PORT = Number(process.env.PORT || new URL(process.env.PUBLIC_URL || 'http://localhost:5174').port || 5174)
const PUBLIC_URL = (process.env.PUBLIC_URL || `http://localhost:${PORT}`).replace(/\/+$/, '')
const REDIRECT_URI = `${PUBLIC_URL}/auth/sealchat/callback`
const SECURE_COOKIE = PUBLIC_URL.startsWith('https://')
const PUBLIC_ORIGIN = new URL(PUBLIC_URL).origin
const demoHTML = readFileSync(new URL('./demo.html', import.meta.url), 'utf8')

if (!SEALCHAT_URL || !CLIENT_ID || !CLIENT_SECRET) {
  console.error('需要设置 SEALCHAT_URL、CLIENT_ID、CLIENT_SECRET 环境变量')
  process.exit(1)
}
if (!Number.isInteger(PORT) || PORT < 1 || PORT > 65535) throw new Error('PORT 必须是 1 至 65535 的整数')

// ---- 本站自有数据 ----
const users = new Map() // id -> { id, username, passwordHash, displayName, sealchatSub }
const sessions = new Map() // sid -> userId
const authStates = new Map() // state -> { intent, popup, prompt, userId, expiresAt }
const embedRequests = new Map() // prepareId -> 发起 iframe 的来源、随机请求 ID 和校验凭据哈希
const handoffs = new Map() // 交接码哈希 -> 本次请求、用户、60 秒有效期
const bearerSessions = new Map() // 应用会话令牌哈希 -> 用户、来源、15 分钟有效期
const EMBED_SESSION_SECONDS = 15 * 60
const EMBED_LIMIT = 1000

const newId = (bytes = 18) => randomBytes(bytes).toString('base64url')
const digest = value => createHash('sha256').update(value).digest('hex')
const stateCookieName = state => `sc_state_${state}`
const hashPassword = (password, salt = newId(12)) => `${salt}:${scryptSync(password, salt, 32).toString('hex')}`
const checkPassword = (password, stored) => {
  const [salt, hash] = stored.split(':')
  const actual = Buffer.from(scryptSync(password, salt, 32).toString('hex'))
  return actual.length === hash.length && timingSafeEqual(actual, Buffer.from(hash))
}
const findUser = predicate => [...users.values()].find(predicate)
const escapeHtml = value => String(value ?? '').replace(/[&<>"']/g, ch => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[ch])

// ---- HTTP 工具 ----
const parseCookies = req => Object.fromEntries((req.headers.cookie || '').split(';').map(part => part.trim().split('=')).filter(([k]) => k).map(([k, ...v]) => [k, decodeURIComponent(v.join('='))]))
const cookie = (name, value, maxAge) => `${name}=${encodeURIComponent(value)}; Path=/; HttpOnly; SameSite=Lax${SECURE_COOKIE ? '; Secure' : ''}${maxAge !== undefined ? `; Max-Age=${maxAge}` : ''}`
const readForm = req => new Promise(resolve => {
  let body = ''
  req.on('data', chunk => { body += chunk; if (body.length > 8192) req.destroy() })
  req.on('end', () => resolve(new URLSearchParams(body)))
})
const send = (res, status, html, headers = {}) => {
  res.writeHead(status, { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store', 'Referrer-Policy': 'no-referrer', ...headers })
  res.end(html)
}
const redirect = (res, location, cookies = []) => {
  res.writeHead(302, { Location: location, 'Cache-Control': 'no-store', 'Set-Cookie': cookies })
  res.end()
}
const currentUser = req => users.get(sessions.get(parseCookies(req).demo_sid)) || null
const login = user => {
  const sid = newId()
  sessions.set(sid, user.id)
  return [cookie('demo_sid', sid), cookie('sc_state', '', 0)]
}

// ---- 跨站 iframe 会话：不读取 Cookie，不签发或传递 SealChat 登录 Token ----
const validOrigin = origin => {
  if (origin === 'null') return true // sandbox srcdoc / file 的 opaque origin
  try { return ['http:', 'https:'].includes(new URL(origin).protocol) && new URL(origin).origin === origin } catch { return false }
}
const requestOrigin = req => req.headers.origin || PUBLIC_ORIGIN
const json = (res, status, body) => send(res, status, JSON.stringify(body), {
  'Content-Type': 'application/json; charset=utf-8',
  'Access-Control-Allow-Origin': '*', // 公开接入；请求必须 credentials: 'omit'，不允许凭 Cookie 认证
  'Access-Control-Allow-Methods': 'GET, POST, OPTIONS',
  'Access-Control-Allow-Headers': 'Content-Type, Authorization',
  'X-Content-Type-Options': 'nosniff',
})
const prune = map => {
  for (const [key, entry] of map) if (entry.expiresAt <= Date.now()) map.delete(key)
}
const readJSON = async req => {
  if (req.headers['content-type']?.split(';')[0].trim() !== 'application/json') throw new Error('需要 application/json')
  let body = ''
  for await (const chunk of req) {
    body += chunk
    if (Buffer.byteLength(body) > 8192) throw new Error('请求体过大')
  }
  const value = JSON.parse(body)
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error('无效 JSON 对象')
  return value
}
const publicUser = user => ({ id: user.id, username: user.username, displayName: user.displayName, sealchatSub: user.sealchatSub })

async function embedAPI(req, res, pathname) {
  if (req.method === 'OPTIONS') return json(res, 204, null)
  const origin = requestOrigin(req)
  if (!validOrigin(origin)) return json(res, 400, { error: 'invalid_origin' })
  for (const map of [embedRequests, handoffs, bearerSessions]) prune(map)
  if (req.method === 'POST' && pathname === '/api/embed/prepare') {
    const { requestId, verifier } = await readJSON(req)
    if (typeof requestId !== 'string' || !/^[a-f0-9]{32}$/.test(requestId) || typeof verifier !== 'string' || !/^[a-f0-9]{64}$/.test(verifier)) return json(res, 400, { error: 'invalid_request' })
    if (embedRequests.size >= EMBED_LIMIT) return json(res, 429, { error: 'too_many_requests' })
    const prepareId = newId(32)
    embedRequests.set(prepareId, { requestId, origin, verifierHash: digest(verifier), expiresAt: Date.now() + 10 * 60_000 })
    return json(res, 200, { startUrl: `${PUBLIC_URL}/auth/sealchat/start?demo=1&popup=1&flow=${prepareId}` })
  }
  if (req.method === 'POST' && pathname === '/api/embed/exchange') {
    const { handoffCode, requestId, verifier } = await readJSON(req)
    if (typeof handoffCode !== 'string' || typeof requestId !== 'string' || typeof verifier !== 'string' || !/^[a-f0-9]{64}$/.test(verifier)) return json(res, 400, { error: 'invalid_request' })
    const key = digest(handoffCode)
    const entry = handoffs.get(key)
    // 错误来源或错误凭据不消费交接码，避免他人抢先烧毁合法请求。
    if (!entry || entry.origin !== origin || entry.requestId !== requestId || !timingSafeEqual(Buffer.from(entry.verifierHash, 'hex'), Buffer.from(digest(verifier), 'hex'))) return json(res, 400, { error: 'invalid_handoff' })
    if (bearerSessions.size >= EMBED_LIMIT) return json(res, 429, { error: 'too_many_requests' })
    handoffs.delete(key) // 校验与消费之间没有 await；同进程中只允许一次兑换。
    const sessionToken = newId(32)
    bearerSessions.set(digest(sessionToken), { userId: entry.userId, origin, expiresAt: Date.now() + EMBED_SESSION_SECONDS * 1000 })
    return json(res, 200, { sessionToken, expiresIn: EMBED_SESSION_SECONDS })
  }
  if (pathname === '/api/embed/session' || pathname === '/api/embed/logout') {
    const token = /^Bearer ([A-Za-z0-9_-]{43})$/.exec(req.headers.authorization || '')?.[1]
    const key = token ? digest(token) : ''
    const session = bearerSessions.get(key)
    const user = session?.origin === origin ? users.get(session.userId) : null
    if (!user) return json(res, 401, { error: 'unauthorized' })
    if (req.method === 'GET' && pathname === '/api/embed/session') return json(res, 200, { user: publicUser(user), expiresAt: new Date(session.expiresAt).toISOString() })
    if (req.method === 'POST' && pathname === '/api/embed/logout') {
      bearerSessions.delete(key)
      return json(res, 200, { ok: true })
    }
  }
  return json(res, 404, { error: 'not_found' })
}

// ---- 页面 ----
const layout = (body, notice = '') => `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1"><title>示例网站</title>
<style>
  :root { color-scheme: light dark; font: 15px/1.6 system-ui, sans-serif; }
  body { max-width: 560px; margin: 32px auto; padding: 0 16px; }
  form { display: inline; } section { margin: 20px 0; padding: 16px; border: 1px solid #8884; border-radius: 8px; }
  input, button { font: inherit; padding: 6px 10px; margin: 4px 0; } .notice { padding: 10px; border-radius: 6px; background: #f5a62322; }
</style></head><body><h1>示例网站</h1>${notice ? `<p class="notice">${escapeHtml(notice)}</p>` : ''}${body}
<script>
  // 弹窗登录：子窗口完成后通过 postMessage 通知本页刷新会话。
  function popupLogin(intent) {
    const popup = window.open('/auth/sealchat/start?popup=1&intent=' + intent, 'sealchat-connect', 'width=520,height=680')
    if (!popup) { location.href = '/auth/sealchat/start?intent=' + intent; return }
    window.addEventListener('message', function onMessage(event) {
      if (event.origin !== location.origin || event.data?.type !== 'sealchat-connect') return
      window.removeEventListener('message', onMessage)
      location.href = '/?notice=' + encodeURIComponent(event.data.message || '')
    })
  }
</script></body></html>`

const homePage = (user, notice) => user
  ? layout(`<section>
      <p>已登录本站账号：<strong>${escapeHtml(user.displayName)}</strong>（${escapeHtml(user.username)}）</p>
      <p>SealChat 绑定：${user.sealchatSub ? `已绑定（${escapeHtml(user.sealchatName)}）` : '未绑定'}</p>
      ${user.sealchatSub
        ? '<form method="post" action="/unbind"><button>解除绑定</button></form>'
        : '<button onclick="popupLogin(\'bind\')">绑定 SealChat 账号</button>'}
      <form method="post" action="/logout"><button>退出本站</button></form>
    </section>`, notice)
  : layout(`<section>
      <h2>使用 SealChat 登录</h2>
      <p><a href="/auth/sealchat/start"><button>跳转登录</button></a>
      <button onclick="popupLogin('login')">弹窗登录</button></p>
      <small>首次使用 SealChat 登录会创建新的本站账号。已有本站账号请先用密码登录，再绑定 SealChat。</small>
    </section>
    <section>
      <h2>本站账号</h2>
      <form method="post" action="/local/login"><input name="username" placeholder="用户名" required>
        <input name="password" type="password" placeholder="密码" required>
        <button>登录</button> <button formaction="/local/register">注册</button></form>
    </section>`, notice)

// 弹窗模式回到 opener；跳转模式回到首页。
const finish = (res, flow, message, cookies = [], identity = null, user = null) => {
  if (flow?.demo) {
    let handoffCode
    if (identity && user) {
      message = 'SealChat 认证已完成，请兑换应用会话'
      prune(handoffs)
      if (handoffs.size >= EMBED_LIMIT) message = '服务繁忙，请重试'
      else {
        handoffCode = newId(32)
        handoffs.set(digest(handoffCode), { ...flow.embed, userId: user.id, expiresAt: Date.now() + 60_000 })
      }
    }
    // 消息只携带一次性交接码；身份和会话必须用 iframe 独有的 verifier 向后端兑换。
    const payload = JSON.stringify({ type: 'sealchat-connect-demo.result', requestId: flow.embed.requestId, ok: !!handoffCode, handoffCode, message }).replace(/</g, '\\u003c')
    const targetOrigin = JSON.stringify(flow.embed.origin === 'null' ? '*' : flow.embed.origin)
    return send(res, 200, `<!doctype html><meta charset="utf-8"><title>SealChat Connect</title><p>${escapeHtml(message)}</p>
<script>
  if (window.opener) {
    window.opener.postMessage(${payload}, ${targetOrigin})
    window.close()
  }
</script>`, { 'Set-Cookie': cookies })
  }
  if (!flow?.popup) return redirect(res, '/?notice=' + encodeURIComponent(message), cookies)
  send(res, 200, `<!doctype html><meta charset="utf-8"><p>${escapeHtml(message)}</p><p><a href="/">返回首页</a></p>
<script>
  const message = ${JSON.stringify(message).replace(/</g, '\\u003c')}
  // 弹窗被拦截时会退回整页跳转，此时没有 opener，直接回首页。
  if (window.opener) { window.opener.postMessage({ type: 'sealchat-connect', message }, location.origin); window.close() }
  else location.replace('/?notice=' + encodeURIComponent(message))
</script>`, { 'Set-Cookie': cookies })
}

// ---- SealChat Connect ----
function startAuth(req, res, url) {
  const user = currentUser(req)
  const intent = url.searchParams.get('intent') === 'bind' ? 'bind' : 'login'
  const prompt = url.searchParams.get('prompt') === 'none' ? 'none' : ''
  const popup = url.searchParams.get('popup') === '1'
  const demo = url.searchParams.get('demo') === '1'
  let embed
  if (demo) {
    const prepareId = url.searchParams.get('flow') || ''
    embed = embedRequests.get(prepareId)
    if (intent !== 'login' || !popup || !embed || embed.expiresAt <= Date.now()) return send(res, 400, '<p>请从测试页重新发起认证</p>')
    embedRequests.delete(prepareId)
  }
  if (intent === 'login' && user && !demo) return popup ? finish(res, { popup }, '已登录本站账号') : redirect(res, '/')
  if (intent === 'bind' && !user) return redirect(res, '/?notice=' + encodeURIComponent('请先登录本站账号再绑定'))
  prune(authStates)
  if (authStates.size >= EMBED_LIMIT) return send(res, 429, '<p>服务繁忙，请稍后重试</p>')
  const state = newId()
  authStates.set(state, { intent, popup, prompt, demo, embed, userId: user?.id || null, expiresAt: Date.now() + 10 * 60_000 })
  const authorize = new URL(`${SEALCHAT_URL}/api/v1/connect/authorize`)
  authorize.search = new URLSearchParams({ client_id: CLIENT_ID, redirect_uri: REDIRECT_URI, state, intent, ...(prompt ? { prompt } : {}) })
  // state 同时写入本浏览器 Cookie，回调时比对，防止登录 CSRF / 绑定劫持。
  redirect(res, authorize.href, [cookie(stateCookieName(state), state, 600)])
}

async function exchangeCode(code) {
  const response = await fetch(`${SEALCHAT_URL}/api/v1/connect/token`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ client_id: CLIENT_ID, client_secret: CLIENT_SECRET, code, redirect_uri: REDIRECT_URI }),
    signal: AbortSignal.timeout(10_000),
  })
  const data = await response.json().catch(() => ({}))
  if (!response.ok) throw new Error(data.error || `HTTP ${response.status}`)
  return data // { sub, username, nickname, avatar, intent, clientId, authTime }
}

async function callback(req, res, url) {
  const state = url.searchParams.get('state') || ''
  const flow = authStates.get(state)
  authStates.delete(state)
  const clearState = cookie(/^[A-Za-z0-9_-]{24}$/.test(state) ? stateCookieName(state) : 'sc_state', '', 0)
  if (!flow || flow.expiresAt < Date.now() || parseCookies(req)[stateCookieName(state)] !== state) {
    return finish(res, flow, '登录请求无效或已过期，请重试', [clearState])
  }
  const error = url.searchParams.get('error')
  if (error) {
    // prompt=none 的静默检测：未登录 SealChat 或需要确认时安静地留在首页。
    if (flow.prompt === 'none') return redirect(res, '/', [clearState])
    return finish(res, flow, error === 'access_denied' ? '已取消' : `SealChat 返回错误：${error}`, [clearState])
  }
  let identity
  try {
    identity = await exchangeCode(url.searchParams.get('code') || '')
  } catch (err) {
    return finish(res, flow, `兑换身份失败：${err.message}`, [clearState])
  }
  if (identity.intent !== flow.intent || identity.clientId !== CLIENT_ID || typeof identity.sub !== 'string' || !identity.sub || typeof identity.username !== 'string' || !identity.username) {
    return finish(res, flow, '身份信息与请求不匹配', [clearState])
  }
  const sealchatName = identity.nickname || identity.username
  const boundUser = findUser(u => u.sealchatSub === identity.sub)

  if (flow.intent === 'bind') {
    const user = currentUser(req)
    // 绑定必须作用于发起绑定时的同一个本站账号，且不能静默覆盖任何已有绑定。
    if (!user || user.id !== flow.userId) return finish(res, flow, '本站登录状态已变化，请重新发起绑定', [clearState])
    if (boundUser && boundUser.id !== user.id) return finish(res, flow, '该 SealChat 账号已绑定本站其他账号，请先在那个账号中解除绑定', [clearState])
    if (user.sealchatSub && user.sealchatSub !== identity.sub) return finish(res, flow, '当前账号已绑定其他 SealChat 账号，请先解除绑定', [clearState])
    Object.assign(user, { sealchatSub: identity.sub, sealchatName })
    return finish(res, flow, `已绑定 SealChat 账号 ${sealchatName}`, [clearState])
  }

  // 登录：已绑定则登录对应账号；否则创建新的本站账号（不会自动合并到同名账号）。
  let user = boundUser
  if (!user) {
    user = { id: newId(), username: `sealchat_${identity.username}`, passwordHash: '', displayName: sealchatName, sealchatSub: identity.sub, sealchatName }
    users.set(user.id, user)
  }
  return finish(res, flow, `已用 SealChat 账号 ${sealchatName} 登录`, flow.demo ? [clearState] : [...login(user), clearState], identity, user)
}

// ---- 路由 ----
createServer(async (req, res) => {
  const url = new URL(req.url, PUBLIC_URL)
  try {
    if (url.pathname.startsWith('/api/embed/')) {
      try { return await embedAPI(req, res, url.pathname) }
      catch { return json(res, 400, { error: 'invalid_request' }) }
    }
    if (req.method === 'GET' && (url.pathname === '/demo' || url.pathname === '/demo.html')) {
      return send(res, 200, demoHTML.replace('value="http://localhost:5173"', `value="${escapeHtml(PUBLIC_URL)}"`))
    }
    if (req.method === 'GET' && url.pathname === '/') {
      const user = currentUser(req)
      const cookies = parseCookies(req)
      // 首次访问且未登录时静默检测一次 SealChat 登录态（站点需开启“登录免确认”才会直接成功）。
      if (!user && !cookies.sc_silent && !url.searchParams.has('notice')) {
        return redirect(res, '/auth/sealchat/start?prompt=none', [cookie('sc_silent', '1')])
      }
      return send(res, 200, homePage(user, url.searchParams.get('notice')))
    }
    if (req.method === 'GET' && url.pathname === '/auth/sealchat/start') return startAuth(req, res, url)
    if (req.method === 'GET' && url.pathname === '/auth/sealchat/callback') return await callback(req, res, url)
    if (req.method === 'POST' && url.pathname === '/local/register') {
      const form = await readForm(req)
      const username = (form.get('username') || '').trim()
      if (!username || !form.get('password') || findUser(u => u.username === username)) return redirect(res, '/?notice=' + encodeURIComponent('用户名不可用'))
      const user = { id: newId(), username, passwordHash: hashPassword(form.get('password')), displayName: username, sealchatSub: null, sealchatName: '' }
      users.set(user.id, user)
      return redirect(res, '/', login(user))
    }
    if (req.method === 'POST' && url.pathname === '/local/login') {
      const form = await readForm(req)
      const user = findUser(u => u.username === (form.get('username') || '').trim())
      if (!user?.passwordHash || !checkPassword(form.get('password') || '', user.passwordHash)) return redirect(res, '/?notice=' + encodeURIComponent('用户名或密码错误'))
      return redirect(res, '/', login(user))
    }
    if (req.method === 'POST' && url.pathname === '/unbind') {
      const user = currentUser(req)
      if (user) Object.assign(user, { sealchatSub: null, sealchatName: '' })
      return redirect(res, '/?notice=' + encodeURIComponent('已解除绑定'))
    }
    if (req.method === 'POST' && url.pathname === '/logout') {
      sessions.delete(parseCookies(req).demo_sid)
      return redirect(res, '/?notice=' + encodeURIComponent('已退出本站'), [cookie('demo_sid', '', 0)])
    }
    send(res, 404, layout('<p>Not Found</p>'))
  } catch (err) {
    console.error(err)
    send(res, 500, layout('<p>服务器错误</p>'))
  }
}).listen(PORT, process.env.HOST, () => {
  console.log(`示例网站：${PUBLIC_URL}（回调 ${REDIRECT_URI}）`)
  console.log(`最小测试页：${PUBLIC_URL}/demo`)
})
