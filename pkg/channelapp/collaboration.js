// Runs inside the worker realm in both Goja and the Node adapter.
(function (api, requireInit) {
  const handlers = new Map()
  const documents = new Map()
  const fail = (code) => { throw Object.assign(new Error(code), { code }) }
  function name(value) {
    if (typeof value !== 'string' || !/^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,47}$/.test(value)) fail('INVALID_PARAMS')
    return value
  }
  const realtime = Object.freeze({
    handle(topic, handler) {
      requireInit()
      if (handlers.has(name(topic)) || typeof handler !== 'function') fail('INVALID_PARAMS')
      if (handlers.size >= 64) fail('QUOTA_EXCEEDED')
      handlers.set(topic, handler)
    },
    broadcast(topic, data, options) {
      if (options && options.audience !== 'managers' && options.audience !== 'channel') fail('INVALID_PARAMS')
      return api.events.publishChannel((options && options.audience === 'managers' ? 'sc.gm.' : 'sc.rt.') + name(topic), data)
    },
    sendTo(userId, topic, data) {
      return api.events.publishTo(userId, 'sc.rt.' + name(topic), data)
    },
  })
  async function dispatch(ctx, frames) {
    if (!Array.isArray(frames) || !frames.length || frames.length > 16) fail('INVALID_PARAMS')
    for (const frame of frames) {
      const handler = handlers.get(name(frame && frame.topic))
      if (!handler) fail('NOT_FOUND')
      await handler(ctx, frame.payload)
    }
  }

  // State is channel-public. Private data belongs in backend-only storage.
  // A single in-flight load per key prevents a late read replacing a patch.
  const clone = (data) => JSON.parse(JSON.stringify(data))
  const snapshot = (doc) => ({ revision: doc.revision, value: clone(doc.value) })
  async function load(key, write) {
    const ctx = api.currentContext()
    if (!ctx || !ctx.channelId) fail('CHANNEL_CONTEXT_REQUIRED')
    const id = 'scstate:' + ctx.channelId.length + ':' + ctx.channelId + ':' + name(key)
    const caps = await api.capabilities.list()
    if (!caps.includes('state') || !caps.includes('storage.read') ||
      (write && (!caps.includes('storage.write') || !caps.includes('events.publish')))) fail('CAPABILITY_DENIED')
    if (!documents.has(id)) {
      if (documents.size >= 128) {
        const victim = Array.from(documents).find(([, slot]) => slot.doc && !slot.doc.dirty && !slot.doc.flushing)
        if (!victim) fail('QUOTA_EXCEEDED')
        documents.delete(victim[0])
      }
      const slot = {}
      documents.set(id, slot)
      slot.ready = api.storage.get(id).then(item => {
        const saved = item && item.value
        if (saved && (!Number.isSafeInteger(saved.revision) || saved.revision < 0 || !saved.value ||
          typeof saved.value !== 'object' || Array.isArray(saved.value))) fail('INVALID_PARAMS')
        slot.doc = { id, revision: saved ? saved.revision : 0, value: saved ? saved.value : {},
          stored: item ? item.revision : 0, dirty: false, flushing: false }
        return slot.doc
      }).catch(error => { documents.delete(id); throw error })
    }
    return documents.get(id).ready
  }
  const state = Object.freeze({
    async get(key) { return snapshot(await load(key, false)) },
    async patch(key, changes, options) {
      const doc = await load(key, true)
      if (options && options.ifRevision !== undefined && options.ifRevision !== doc.revision) fail('REVISION_CONFLICT')
      if (!changes || typeof changes !== 'object' || Array.isArray(changes)) fail('INVALID_PARAMS')
      const patch = clone(changes)
      if (Object.keys(patch).some(k => k === '__proto__' || k === 'constructor' || k === 'prototype')) fail('INVALID_PARAMS')
      const next = Object.assign({}, doc.value, patch)
      if (JSON.stringify(next).replace(/[^\x00-\x7f]/g, 'xxx').length > 12000) fail('PAYLOAD_TOO_LARGE')
      doc.value = next
      doc.dirty = true
      doc.revision++
      const result = snapshot(doc)
      await api.events.publishChannel('sc.state.' + key, { revision: result.revision, patch })
      return result
    },
    async flush(key) {
      const doc = await load(key, true)
      if (doc.flushing) fail('RUNTIME_BUSY')
      const result = snapshot(doc)
      if (!doc.dirty) return result
      doc.flushing = true
      try {
        const item = await api.storage.set(doc.id, result, { ifRevision: doc.stored })
        doc.stored = item.revision
        doc.dirty = result.revision !== doc.revision
        return result
      } finally { doc.flushing = false }
    },
  })
  return { realtime, state, dispatch, read: (ctx, input) => state.get(input && input.key) }
})
