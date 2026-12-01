// 仅用于浏览器回归：本机模拟 SealChat，不使用真实账号、密钥或持久化数据。
// node doc/sealchat-connect-site-demo/browser-fixture.mjs
// 打开 http://localhost:19080/url 或 /html；退出时 Ctrl+C。
import { createServer } from 'node:http'
import { readFileSync } from 'node:fs'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { fileURLToPath } from 'node:url'

const demoPort = 19081
const authPort = 19082
const base = `http://127.0.0.1:${demoPort}`
const component = readFileSync(new URL('../../ui/src/components/iform/IFormEmbedFrame.vue', import.meta.url), 'utf8')
const sandbox = [...component.matchAll(/sandbox="([^"]+)"/g)].map(match => match[1])
const html = readFileSync(new URL('./demo.html', import.meta.url), 'utf8').replace('value="http://localhost:5173"', `value="${base}"`)
const attr = value => value.replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;')
const auth = createServer(async (req, res) => {
  const url = new URL(req.url, `http://127.0.0.1:${authPort}`)
  if (url.pathname.endsWith('/authorize')) {
    const callback = new URL(url.searchParams.get('redirect_uri'))
    callback.search = new URLSearchParams({ code: 'browser-fixture-code', state: url.searchParams.get('state') })
    res.writeHead(302, { Location: callback.href })
    return res.end()
  }
  if (url.pathname.endsWith('/token')) {
    for await (const chunk of req) { /* 消费测试请求，不记录凭据 */ }
    res.writeHead(200, { 'Content-Type': 'application/json' })
    return res.end(JSON.stringify({ sub: 'browser-fixture-user', username: 'fixture', nickname: 'Browser fixture', intent: 'login', clientId: 'scc_browser_fixture' }))
  }
  res.writeHead(404)
  res.end()
}).listen(authPort, '127.0.0.1')
await once(auth, 'listening')
const child = spawn(process.execPath, [fileURLToPath(new URL('./server.mjs', import.meta.url))], {
  env: { ...process.env, HOST: '127.0.0.1', PORT: String(demoPort), PUBLIC_URL: base, SEALCHAT_URL: `http://127.0.0.1:${authPort}`, CLIENT_ID: 'scc_browser_fixture', CLIENT_SECRET: 'browser-fixture-only' },
  stdio: ['ignore', 'pipe', 'inherit'],
})
await Promise.race([once(child.stdout, 'data'), once(child, 'exit').then(() => { throw new Error('测试示例服务未启动') })])
const host = createServer((req, res) => {
  const opaque = req.url === '/html'
  res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' })
  res.end(`<!doctype html><title>Cross-site session fixture</title><h1>${opaque ? 'Opaque srcdoc' : 'Cross-site URL iframe'}</h1><iframe title="demo" style="width:850px;height:700px;border:0" sandbox="${opaque ? sandbox[0] : sandbox[1]}" ${opaque ? `srcdoc="${attr(html)}"` : `src="${base}/demo"`}></iframe>`)
}).listen(19080, '127.0.0.1', () => console.log('浏览器回归：http://localhost:19080/url 和 http://localhost:19080/html'))
const stop = () => {
  child.kill()
  host.closeAllConnections()
  host.close()
  auth.closeAllConnections()
  auth.close()
}
process.once('SIGINT', stop)
process.once('SIGTERM', stop)
process.once('exit', () => child.kill())
