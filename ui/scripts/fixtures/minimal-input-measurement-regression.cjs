// Run with node scripts/fixtures/minimal-input-measurement-regression.cjs from ui/.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawn } = require('node:child_process');
const { build } = require('vite');
const sass = require('sass');

const root = path.resolve(__dirname, '../..');
const chrome = process.env.CHROME_BIN || [
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
  'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  '/usr/bin/google-chrome', '/usr/bin/chromium',
].find(file => fs.existsSync(file));
const read = file => fs.readFileSync(path.join(root, file), 'utf8');
const style = file => read(file).match(/<style[^>]*>([\s\S]*?)<\/style>/)[1];

async function run() {
  assert.ok(chrome, 'Chrome/Chromium is required; CHROME_BIN can override the path');
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'sealchat-input-measurement-'));
  await build({
    root, configFile: false, logLevel: 'silent',
    resolve: { alias: { vue: require.resolve('vue/dist/vue.esm-bundler.js') } },
    define: { 'process.env.NODE_ENV': '"production"', __VUE_OPTIONS_API__: 'true', __VUE_PROD_DEVTOOLS__: 'false', __VUE_PROD_HYDRATION_MISMATCH_DETAILS__: 'false' },
    build: { outDir: dir, emptyOutDir: false, minify: false, lib: { entry: path.join(__dirname, 'minimal-input-measurement.js'), name: 'InputMeasurementRegression', formats: ['iife'], fileName: () => 'fixture.js' } },
  });
  const css = sass.compileString([
    style('src/views/chat/components/inputs/ChatInputHybrid.vue'),
    style('src/views/chat/components/inputs/ChatInputRich.vue'),
    style('src/views/chat/components/ChannelIdentitySwitcher.vue'),
    read('src/views/chat/styles/chat.scoped.scss'),
  ].join('\n').replace(/:deep\(([^)]*)\)/g, '$1').replace(/:global\(([^)]*)\)/g, '$1'), { silenceDeprecations: ['color-functions', 'global-builtin', 'import', 'legacy-js-api'] }).css;
  const file = path.join(dir, 'index.html');
  fs.writeFileSync(file, '<!doctype html><meta charset="utf-8"><style>*{box-sizing:border-box}html{font-size:16px}body{margin:0;font-family:Arial,sans-serif}.identity-switcher{display:flex;width:40px;height:40px}.fake-toggle{display:block;width:34px;height:34px;flex:none}.fake-button{display:block;width:36px;height:36px;flex:none}' + css + '</style><body><script src="./fixture.js"></script></body>');
  const browserProcess = spawn(chrome, ['--headless=new', '--no-first-run', '--no-default-browser-check', '--disable-gpu', '--disable-background-networking', '--disable-renderer-backgrounding', '--disable-background-timer-throttling', '--remote-debugging-port=0', '--user-data-dir=' + path.join(dir, 'profile'), 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] });
  let socket;
  const timeout = setTimeout(() => browserProcess.kill(), 90000);
  try {
    const debugUrl = await new Promise((resolve, reject) => {
      let output = '';
      browserProcess.stderr.on('data', data => { output += data; const match = output.match(/DevTools listening on (ws:\/\/[^\s]+)/); if (match) resolve(match[1]); });
      browserProcess.once('exit', code => reject(new Error('Chrome exited: ' + code)));
    });
    const origin = new URL(debugUrl).origin.replace('ws:', 'http:');
    const target = (await (await fetch(origin + '/json/list')).json()).find(target => target.type === 'page');
    socket = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise(resolve => socket.addEventListener('open', resolve, { once: true }));
    let id = 0;
    const pending = new Map(), events = new Map();
    socket.addEventListener('message', event => {
      const data = JSON.parse(event.data);
      if (data.id) { const item = pending.get(data.id); pending.delete(data.id); if (data.error) item.reject(new Error(JSON.stringify(data.error))); else item.resolve(data.result); }
      else if (events.has(data.method)) { events.get(data.method)(data.params); events.delete(data.method); }
    });
    const send = (method, params = {}) => new Promise((resolve, reject) => { const n = ++id; pending.set(n, { resolve, reject }); socket.send(JSON.stringify({ id: n, method, params })); });
    await send('Page.enable');
    const loaded = new Promise(resolve => events.set('Page.loadEventFired', resolve));
    await send('Page.navigate', { url: 'file:///' + file.replace(/\\/g, '/') }); await loaded;
    const result = await send('Runtime.evaluate', { expression: 'window.minimalInputMeasurementResult', awaitPromise: true, returnByValue: true });
    assert.ok(!result.exceptionDetails, JSON.stringify(result.exceptionDetails));
    assert.equal(result.result.value?.passed, true, JSON.stringify(result));
    console.log(JSON.stringify(result.result.value));
  } finally {
    clearTimeout(timeout);
    socket?.close();
    browserProcess.kill();
  }
}
run().catch(error => { console.error(error); process.exitCode = 1; });
