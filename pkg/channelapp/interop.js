// Runs inside the worker realm in both Goja and the Node adapter.
// App Interop handles are plain target references: they hold no credential,
// and every operation is resolved and authorized again by the host.
(function (native, requireInit) {
  const fail = (code, message) => { throw Object.assign(new Error(message || code), { code }) }
  const TARGET_KEYS = ['appId', 'instanceId', 'channelId', 'scope', 'binding']
  function target(value) {
    if (typeof value === 'string') return { appId: value }
    if (!value || typeof value !== 'object') fail('INVALID_PARAMS', 'target must be an appId or { appId, instanceId?, channelId?, binding? }')
    const out = {}
    for (const key of TARGET_KEYS) if (value[key] !== undefined && value[key] !== null) out[key] = value[key]
    return out
  }
  const opt = (options, key) => (options && typeof options === 'object' && options[key] !== undefined ? options[key] : undefined)
  function strip(args) {
    const out = {}
    for (const key of Object.keys(args)) if (args[key] !== undefined) out[key] = args[key]
    return out
  }
  function handle(info, channelId) {
    if (!info || typeof info !== 'object' || !info.instanceId) fail('INTERNAL_ERROR', 'invalid resolve result')
    const ref = Object.freeze(strip({ appId: info.appId, instanceId: info.instanceId, channelId }))
    const storage = Object.freeze({
      get: (key) => native.storageGet({ target: ref, key }),
      list: (options) => native.storageList(strip({ target: ref, prefix: opt(options, 'prefix'), cursor: opt(options, 'cursor'), limit: opt(options, 'limit') })),
      set: (key, value, options) => native.storageSet(strip({ target: ref, key, value, ifRevision: opt(options, 'ifRevision'), requestId: opt(options, 'requestId') })),
      delete: (key, options) => native.storageDelete(strip({ target: ref, key, ifRevision: opt(options, 'ifRevision'), requestId: opt(options, 'requestId') })),
    })
    return Object.freeze({
      appId: info.appId,
      instanceId: info.instanceId,
      name: info.name,
      scope: info.scope,
      channelId: info.channelId == null ? null : info.channelId,
      apiVersion: info.apiVersion == null ? null : info.apiVersion,
      describe: () => native.describe({ target: ref }),
      call: (method, params, options) => native.call(strip({ target: ref, method, params, requestId: opt(options, 'requestId') })),
      storage,
    })
  }
  const apps = Object.freeze({
    list: (filter) => native.list(strip({ appId: typeof filter === 'string' ? filter : opt(filter, 'appId') })),
    resolve: async (value) => {
      const ref = target(value)
      return handle(await native.resolve({ target: ref }), ref.channelId)
    },
    describe: (value) => native.describe({ target: target(value) }),
    call: (value, method, params, options) => native.call(strip({ target: target(value), method, params, requestId: opt(options, 'requestId') })),
    bind: (alias, value, options) => native.bindingSet(strip({ alias, target: target(value), level: opt(options, 'level') })),
    bound: async (alias) => handle(await native.resolve({ target: { binding: alias } })),
    unbind: (alias, options) => native.bindingDelete(strip({ alias, level: opt(options, 'level') })),
    bindings: () => native.bindingList({}),
  })
  const interop = Object.freeze({
    // Registers a background handler for an event exported by appId. The
    // handler runs without a user, like every other background event.
    on(appId, topic, handler) {
      requireInit()
      native.on(appId, topic, handler)
    },
    publish: (topic, payload) => native.publish(strip({ topic, payload })),
  })
  return Object.freeze({ apps, interop })
})
