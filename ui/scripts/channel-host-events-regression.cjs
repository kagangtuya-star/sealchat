const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const ts = require('typescript')

function load(file, deps = {}) {
  const source = fs.readFileSync(path.resolve(__dirname, '..', file), 'utf8')
  const exports = {}
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  })
  new Function('exports', 'require', outputText)(exports, name => deps[name])
  return exports
}
const { createHostSubscriptions } = load('src/bridge/channelHostEvents.ts', {
  '@channel-sdk/hostEvents': load('channel-sdk/src/hostEvents.ts'),
  './channelEmbedProtocol': { randomEmbedId: () => 'test' },
})
const flush = () => new Promise(resolve => setImmediate(resolve))

test('filter private invalidations, remove once on access loss, dispose in-flight reads', async () => {
  const listeners = new Map()
  const events = []
  let rows = [{ id: 'known', revision: 1 }]
  const subscriptions = createHostSubscriptions({
    channelId: 'C', worldId: 'W', allowed: cap => cap === 'clues.read',
    listen(name, fn) { listeners.set(name, fn); return () => listeners.delete(name) },
    request: async () => rows,
    emit: (_, e) => events.push(e),
  })
  await subscriptions.subscribe('clues.*')
  const change = (clueId, worldId = 'W') => listeners.get('world-clue-changed')({ worldClue: { clueId, worldId } })
  rows = []
  change('secret')
  change('known', 'other')
  await flush()
  assert.deepEqual(events, [])
  change('known')
  change('known')
  await flush()
  assert.deepEqual(events.map(e => [e.type, e.resourceId]), [['clues.deleted', 'known']])
  let release
  rows = new Promise(resolve => { release = resolve })
  change('late')
  await flush()
  subscriptions.dispose()
  release([{ id: 'late', revision: 1 }])
  await flush()
  assert.equal(events.length, 1)
  assert.equal(listeners.size, 0)
})
