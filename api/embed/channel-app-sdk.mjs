/* SealChat Channel Embed SDK v1. Generated from ui/channel-sdk; do not edit. */
var __defProp = Object.defineProperty;
var __defNormalProp = (obj, key, value) => key in obj ? __defProp(obj, key, { enumerable: true, configurable: true, writable: true, value }) : obj[key] = value;
var __publicField = (obj, key, value) => __defNormalProp(obj, typeof key !== "symbol" ? key + "" : key, value);

// ui/channel-sdk/src/protocol.ts
var CHANNEL_EMBED_VERSION = 1;
var CHANNEL_EMBED_HANDSHAKE = "sealchat.embed.handshake";
var CHANNEL_EMBED_HANDSHAKE_ACK = "sealchat.embed.handshake.ack";
var CHANNEL_EMBED_REQUEST = "sealchat.embed.request";
var CHANNEL_EMBED_RESPONSE = "sealchat.embed.response";
var CHANNEL_EMBED_EVENT = "sealchat.embed.event";
var isEmbedHandshakeRequest = (value) => {
  if (!value || typeof value !== "object") return false;
  const data = value;
  return data.type === CHANNEL_EMBED_HANDSHAKE && data.version === 1 && typeof data.nonce === "string" && data.nonce.length >= 16 && data.nonce.length <= 256;
};
var isEmbedRequest = (value) => {
  if (!value || typeof value !== "object") return false;
  const data = value;
  return data.type === CHANNEL_EMBED_REQUEST && data.version === 1 && typeof data.sessionId === "string" && data.sessionId.length >= 1 && data.sessionId.length <= 256 && typeof data.requestId === "string" && data.requestId.length >= 1 && data.requestId.length <= 128 && typeof data.method === "string" && data.method.length > 0 && data.method.length <= 80 && Number.isInteger(data.contextVersion) && data.contextVersion >= 0;
};
var randomEmbedId = (prefix) => {
  const cryptoObj = typeof globalThis !== "undefined" ? globalThis.crypto : void 0;
  if (cryptoObj?.randomUUID) return `${prefix}_${cryptoObj.randomUUID()}`;
  return `${prefix}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2)}`;
};

// ui/channel-sdk/src/backend.ts
var BACKEND_CALL_TIMEOUT_MS = 0;

// ui/channel-sdk/src/hostEvents.ts
var hostTopics = {
  notes: ["created", "updated", "deleted", "pushed"],
  clues: ["created", "updated", "deleted", "published", "revealed", "unpublished"],
  notifications: ["received"],
  system: ["resync"]
};
function hostDomain(pattern) {
  if (typeof pattern === "string") {
    for (const domain of Object.keys(hostTopics)) {
      if (pattern === `${domain}.*` || hostTopics[domain].some((action) => pattern === `${domain}.${action}`)) return domain;
    }
  }
  throw new Error("INVALID_PARAMS");
}

// ui/channel-sdk/src/viewport.ts
var EMBED_VIEWPORT_SUBSCRIBE = "sealchat.embed.viewport.subscribe";
var EMBED_VIEWPORT_STATE = "sealchat.embed.viewport.state";
var DEFAULT_HOST = { insets: { left: 0, top: 0, right: 0, bottom: 0 }, bleed: 0, transparent: false, interactive: true, hosted: false };
var round = (value) => Math.round(value * 100) / 100;
var fraction = (value) => typeof value === "number" && Number.isFinite(value) ? Math.min(0.49, Math.max(0, value)) : 0;
var computeEmbedViewport = (width, height, host = {}) => {
  const { insets, bleed, transparent, interactive, hosted } = { ...DEFAULT_HOST, ...host };
  const x = round(width * insets.left);
  const y = round(height * insets.top);
  return {
    width,
    height,
    safeArea: { x, y, width: round(width - x - width * insets.right), height: round(height - y - height * insets.bottom) },
    bleed,
    transparent,
    interactive,
    hosted
  };
};
var parseEmbedViewportState = (value) => {
  if (!value || typeof value !== "object") return null;
  const data = value;
  if (data.type !== EMBED_VIEWPORT_STATE || data.version !== 1 || !data.insets || typeof data.insets !== "object") return null;
  return {
    insets: { left: fraction(data.insets.left), top: fraction(data.insets.top), right: fraction(data.insets.right), bottom: fraction(data.insets.bottom) },
    bleed: typeof data.bleed === "number" && Number.isFinite(data.bleed) ? Math.min(1, Math.max(0, data.bleed)) : 0,
    transparent: data.transparent === true,
    interactive: data.interactive !== false,
    hosted: true
  };
};
var createEmbedViewport = () => {
  const handlers = /* @__PURE__ */ new Set();
  let host = DEFAULT_HOST;
  let started = false;
  let signature = "";
  let current = null;
  const refresh = () => {
    const next = computeEmbedViewport(window.innerWidth, window.innerHeight, host);
    const nextSignature = JSON.stringify(next);
    if (nextSignature === signature) return;
    signature = nextSignature;
    current = next;
    const style = document.documentElement?.style;
    if (style) {
      style.setProperty("--sc-safe-left", `${next.safeArea.x}px`);
      style.setProperty("--sc-safe-top", `${next.safeArea.y}px`);
      style.setProperty("--sc-safe-width", `${next.safeArea.width}px`);
      style.setProperty("--sc-safe-height", `${next.safeArea.height}px`);
    }
    for (const handler of [...handlers]) handler(next);
  };
  const start = () => {
    if (started || typeof window === "undefined" || typeof document === "undefined") return;
    started = true;
    window.addEventListener("resize", refresh);
    if (window.parent !== window) {
      window.addEventListener("message", (event) => {
        if (event.source !== window.parent) return;
        const next = parseEmbedViewportState(event.data);
        if (!next) return;
        host = next;
        refresh();
      });
      const subscribe = () => window.parent.postMessage({ type: EMBED_VIEWPORT_SUBSCRIBE, version: 1 }, "*");
      subscribe();
      if (document.readyState !== "complete") window.addEventListener("load", () => {
        if (!host.hosted) subscribe();
      }, { once: true });
    }
    refresh();
  };
  return {
    /** Current viewport. Older SealChat hosts never answer: the safe area is then the whole page. */
    get() {
      start();
      return current ? { ...current, safeArea: { ...current.safeArea } } : computeEmbedViewport(0, 0);
    },
    /** Calls handler now and after every real change; returns the unsubscribe function. */
    onChanged(handler) {
      start();
      handlers.add(handler);
      handler(this.get());
      return () => {
        handlers.delete(handler);
      };
    }
  };
};
var embedViewport = createEmbedViewport();

// ui/channel-sdk/src/frontend.ts
var SealChatEmbedError = class extends Error {
  constructor(error) {
    super(error.message);
    __publicField(this, "code");
    __publicField(this, "details");
    this.name = "SealChatEmbedError";
    this.code = error.code;
    this.details = error.details;
  }
};
var readAppRuntime = () => {
  if (typeof window === "undefined") return null;
  const value = window.__SEALCHAT_APP__;
  if (!value || typeof value !== "object" || typeof value.resourceBase !== "string") return null;
  return value;
};
var resolveAppAssetURL = (relative, runtime = readAppRuntime()) => {
  const value = String(relative || "").replace(/^\.\//, "");
  if (!value || value.startsWith("/") || value.includes("\\") || /^[a-z][a-z0-9+.-]*:/i.test(value) || value.split(/[?#]/, 1)[0].split("/").some((part) => part === ".." || part === "." || part === "")) {
    throw new SealChatEmbedError({ code: "INVALID_PARAMS", message: "Asset path must be package-relative" });
  }
  if (runtime) return runtime.resourceBase + value;
  if (typeof document !== "undefined" && document.baseURI) return new URL(value, document.baseURI).toString();
  return value;
};
var ChannelEmbedClient = class {
  constructor(port, sessionId, contextVersion, capabilities = []) {
    __publicField(this, "port");
    __publicField(this, "sessionId");
    __publicField(this, "contextVersion");
    __publicField(this, "requestCounter", 0);
    __publicField(this, "pending", /* @__PURE__ */ new Map());
    __publicField(this, "handlers", /* @__PURE__ */ new Map());
    __publicField(this, "closedHandlers", /* @__PURE__ */ new Set());
    __publicField(this, "storageSeq", 0);
    __publicField(this, "storageResyncing", false);
    __publicField(this, "closed", false);
    __publicField(this, "currentCapabilities");
    __publicField(this, "context", { get: () => this.request("context.get"), onChanged: (handler) => this.on("context.changed", handler) });
    __publicField(this, "theater", {
      dialogue: {
        subscribe: (params) => this.request("theater.dialogue.subscribe", params),
        subscribeMany: (params) => this.request("theater.dialogue.subscribeMany", params),
        unsubscribe: () => this.request("theater.dialogue.unsubscribe"),
        onCreated: (handler) => this.on("theater.dialogue.created", handler),
        onUpdated: (handler) => this.on("theater.dialogue.updated", handler),
        onRemoved: (handler) => this.on("theater.dialogue.removed", handler)
      },
      character: {
        get: (params) => this.request("theater.character.get", params),
        subscribe: (params) => this.request("theater.character.subscribe", params),
        unsubscribe: () => this.request("theater.character.unsubscribe"),
        onChanged: (handler) => this.on("theater.character.changed", handler)
      }
    });
    __publicField(this, "user", { getCurrent: () => this.request("user.getCurrent") });
    __publicField(this, "member", { getCurrent: () => this.request("member.getCurrent") });
    __publicField(this, "members", { list: (params) => this.request("members.list", params), onChanged: (handler) => this.on("members.changed", handler) });
    __publicField(this, "characters", {
      list: () => this.request("characters.list"),
      listRoster: () => this.request("characters.listRoster"),
      getCurrent: () => this.request("characters.getCurrent"),
      onChanged: (handler) => this.on("characters.changed", handler)
    });
    __publicField(this, "characterCard", {
      getStatus: () => this.request("characterCard.getStatus"),
      getCurrent: () => this.request("characterCard.getCurrent"),
      listSnapshots: () => this.request("characterCard.listSnapshots"),
      getSnapshot: (params) => this.request("characterCard.getSnapshot", params),
      updateAttrs: (attrsPatch) => this.request("characterCard.updateAttrs", { attrs: attrsPatch })
    });
    __publicField(this, "permissions", { getCurrent: () => this.request("permissions.getCurrent"), onChanged: (handler) => this.on("permissions.changed", handler) });
    __publicField(this, "channel", { getState: () => this.request("channel.getState") });
    __publicField(this, "connection", { getState: () => this.request("connection.getState"), onChanged: (handler) => this.on("connection.changed", handler) });
    __publicField(this, "session", { onClosed: (handler) => this.onClosed(handler) });
    __publicField(this, "storage", {
      get: (key) => this.request("storage.get", { key }),
      set: (key, value, options) => this.request("storage.set", { key, value, ifRevision: options?.ifRevision }),
      delete: (key, options) => this.request("storage.delete", { key, ifRevision: options?.ifRevision }),
      list: (options) => this.request("storage.list", options || {}),
      snapshot: () => this.request("storage.snapshot"),
      onChanged: (handler) => this.on("storage.changed", handler)
    });
    __publicField(this, "hostEvents", {
      on: (pattern, filter, handler) => {
        const domain = hostDomain(pattern);
        const fn = typeof filter === "function" ? filter : handler;
        if (!fn) throw new SealChatEmbedError({ code: "INVALID_PARAMS", message: "Missing event handler" });
        const topic = `host:${domain}`;
        const off = this.on(topic, (event) => {
          if ((pattern === event.type || pattern === `${domain}.*`) && (typeof filter === "function" || filter.resourceId === event.resourceId)) fn(event);
        });
        const ready = this.request("hostEvents.subscribe", { pattern });
        void ready.catch(() => off());
        return Object.assign(() => {
          off();
          if (!this.handlers.get(topic)?.size) void this.request("hostEvents.unsubscribe", { pattern }).catch(() => void 0);
        }, { ready });
      }
    });
    __publicField(this, "notes", {
      list: () => this.request("notes.list"),
      get: (params) => this.request("notes.get", params),
      create: (params) => this.request("notes.create", params),
      update: (params) => this.request("notes.update", params),
      delete: (params) => this.request("notes.delete", params),
      push: (params) => this.request("notes.push", params)
    });
    __publicField(this, "clues", {
      list: () => this.request("clues.list"),
      get: (params) => this.request("clues.get", params),
      create: (params) => this.request("clues.create", params),
      update: (params) => this.request("clues.update", params),
      delete: (params) => this.request("clues.delete", params),
      publish: (params) => this.request("clues.publish", params),
      reveal: (params) => this.request("clues.reveal", params),
      unpublish: (params) => this.request("clues.unpublish", params)
    });
    __publicField(this, "notifications", {
      show: (params) => this.request("notifications.show", params),
      push: (params) => this.request("notifications.push", params)
    });
    __publicField(this, "events", {
      publish: (topic, payload) => this.request("events.publish", { topic, payload }),
      on: (topic, handler) => {
        void this.request("events.subscribe", { topic }).catch(() => void 0);
        return this.on(`event:${topic}`, handler);
      },
      off: (topic, handler) => this.off(`event:${topic}`, handler)
    });
    __publicField(this, "frames", /* @__PURE__ */ new Map());
    __publicField(this, "frameTimer");
    __publicField(this, "sending", false);
    __publicField(this, "nextFrame", 0);
    __publicField(this, "realtime", {
      send: (topic, payload, key = "") => {
        if (this.closed) return Promise.resolve(false);
        const id = `${topic}\0${key}`;
        if (typeof topic !== "string" || !/^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,47}$/.test(topic) || typeof key !== "string" || key.length > 128)
          return Promise.reject(new SealChatEmbedError({ code: "INVALID_PARAMS", message: "Invalid realtime topic or key" }));
        if (!this.frames.has(id) && this.frames.size >= 16) return Promise.resolve(false);
        return new Promise((resolve, reject) => {
          const data = structuredClone(payload);
          this.frames.get(id)?.resolve(false);
          this.frames.set(id, { topic, payload: data, resolve, reject });
          this.scheduleFrames();
        });
      },
      on: (topic, handler, options) => this.events.on(`${options?.audience === "managers" ? "sc.gm." : "sc.rt."}${topic}`, handler),
      cancel: (topic, key = "") => {
        const id = `${topic}\0${key}`;
        this.frames.get(id)?.resolve(false);
        this.frames.delete(id);
        if (!this.frames.size) this.clearFrames();
      }
    });
    __publicField(this, "state", {
      get: (key) => this.request("state.get", { key }),
      watch: (key, listener, onError) => {
        let current;
        let active = true, generation = 0, offline = false, syncing = false, dirty = false;
        const sync = async () => {
          if (!active || offline) return;
          if (syncing) {
            dirty = true;
            return;
          }
          syncing = true;
          const version = generation;
          try {
            const doc = await this.state.get(key);
            if (!active || version !== generation) return;
            current = doc;
            listener(structuredClone(doc));
          } catch (error) {
            if (active && version === generation) onError?.(error);
          } finally {
            syncing = false;
            if (dirty) {
              dirty = false;
              void sync();
            }
          }
        };
        const topic = `sc.state.${key}`;
        const off = this.on(`event:${topic}`, (delta) => {
          if (offline) return;
          if (current && delta.revision <= current.revision) return;
          if (syncing || !current || delta.revision !== current.revision + 1) {
            void sync();
            return;
          }
          current = { revision: delta.revision, value: { ...current.value, ...delta.patch } };
          listener(structuredClone(current));
        });
        const subscribe = () => {
          const version = ++generation;
          current = void 0;
          if (offline) return;
          void this.request("events.subscribe", { topic }).then(() => {
            if (version === generation) void sync();
          }, (err) => {
            if (active && version === generation) onError?.(err);
          });
        };
        const reconnect = this.connection.onChanged((status) => {
          offline = status?.state !== "connected";
          subscribe();
        });
        const context = this.context.onChanged(subscribe);
        subscribe();
        return () => {
          active = false;
          off();
          reconnect();
          context();
        };
      }
    });
    __publicField(this, "attachments", {
      uploadImage: (file, options) => this.request("attachments.uploadImage", {
        file,
        filename: options?.filename
      }, 6e4),
      uploadFile: (file, options) => this.request("attachments.uploadFile", { file, filename: options?.filename }, 6e4),
      replace: (attachmentId, file, options) => this.request("attachments.replace", { attachmentId, file, filename: options?.filename, ifRevision: options?.ifRevision }, 6e4),
      delete: (attachmentId, options) => this.request("attachments.delete", { attachmentId, ifRevision: options?.ifRevision }, 6e4),
      get: (attachmentId) => this.request("attachments.get", { attachmentId }),
      list: (options) => this.request("attachments.list", options)
    });
    __publicField(this, "messages", { send: (params) => this.request("messages.send", params) });
    // Managed Channel App helpers. `app` is null in legacy iForms.
    __publicField(this, "app", readAppRuntime());
    __publicField(this, "assets", { url: (relative) => resolveAppAssetURL(relative, this.app) });
    // The host negotiates server budgets. No independent default timer can cut a
    // raised deployment budget short; other requests retain their 10 s default.
    // Same-world App Interop (manifest interop.imports); see ChannelAppInteropClient.
    __publicField(this, "apps", new ChannelAppInteropClient(this));
    __publicField(this, "backend", {
      call: (method, params, options) => {
        const timeout = options?.timeoutMs;
        return this.request("backend.call", { method, params }, typeof timeout === "number" && Number.isFinite(timeout) && timeout > 0 ? timeout : BACKEND_CALL_TIMEOUT_MS);
      }
    });
    this.port = port;
    this.sessionId = sessionId;
    this.contextVersion = contextVersion;
    this.currentCapabilities = [...capabilities];
    port.onmessage = (message) => this.handleMessage(message.data);
    port.start?.();
  }
  get capabilities() {
    return this.currentCapabilities;
  }
  handleMessage(value) {
    if (!value || typeof value !== "object") return;
    const data = value;
    if (data.version !== 1) return;
    if (data.type === CHANNEL_EMBED_RESPONSE && data.sessionId === this.sessionId && typeof data.requestId === "string") {
      const pending = this.pending.get(data.requestId);
      if (!pending) return;
      this.pending.delete(data.requestId);
      clearTimeout(pending.timer);
      if (data.ok) pending.resolve(data.result);
      else pending.reject(new SealChatEmbedError(data.error || { code: "INTERNAL_ERROR", message: "Embed request failed" }));
      return;
    }
    if (data.type === CHANNEL_EMBED_EVENT && data.sessionId === this.sessionId && typeof data.topic === "string") {
      if (["context.changed", "connection.changed", "capabilities.changed"].includes(data.topic)) this.clearFrames();
      if (data.topic === "context.changed" && Array.isArray(data.payload?.capabilities)) this.currentCapabilities = [...data.payload.capabilities];
      if (data.topic === "capabilities.changed" && Array.isArray(data.payload)) this.currentCapabilities = [...data.payload];
      if (typeof data.contextVersion === "number") this.contextVersion = data.contextVersion;
      if (data.topic === "session.closed") {
        this.close(data);
        return;
      }
      if (data.topic === "storage.changed" && Number.isInteger(data.seq)) {
        const seq = Number(data.seq);
        const payload = data.payload;
        if (seq <= this.storageSeq) return;
        if (payload?.snapshot) {
          this.storageSeq = seq;
          this.emit("storage.changed", { kind: "resynced", seq, snapshot: payload.snapshot }, data);
          return;
        }
        if (seq > this.storageSeq + 1) {
          if (!this.storageResyncing) {
            this.storageResyncing = true;
            void this.request("storage.snapshot").then((snapshot) => {
              const snapshotSeq = Number(snapshot?.seq || seq);
              const nextSeq = Number.isFinite(snapshotSeq) ? snapshotSeq : seq;
              if (nextSeq < this.storageSeq) return;
              this.storageSeq = nextSeq;
              this.emit("storage.changed", { kind: "resynced", seq: this.storageSeq, snapshot }, data);
            }).catch(() => {
            }).finally(() => {
              this.storageResyncing = false;
            });
          }
          return;
        }
        this.storageSeq = seq;
        const kind = payload?.op === "delete" ? "delete" : "set";
        this.emit("storage.changed", { kind, seq, ...payload }, data);
        return;
      }
      if (typeof window !== "undefined" && typeof CustomEvent !== "undefined") window.dispatchEvent(new CustomEvent("sealchat:embed:event", { detail: data }));
      this.emit(data.topic, data.payload, data);
    }
  }
  emit(topic, payload, event) {
    this.handlers.get(topic)?.forEach((handler) => handler(payload, event));
    this.handlers.get("*")?.forEach((handler) => handler(payload, event));
  }
  request(method, params, timeoutMs = 1e4) {
    if (this.closed) return Promise.reject(new SealChatEmbedError({ code: "SESSION_EXPIRED", message: "Embed session closed" }));
    const requestId = randomEmbedId(`r${++this.requestCounter}`);
    return new Promise((resolve, reject) => {
      const timer = timeoutMs > 0 && timeoutMs <= 2147483647 ? setTimeout(() => {
        this.pending.delete(requestId);
        reject(new SealChatEmbedError({ code: "TIMEOUT", message: `${method} timeout` }));
      }, timeoutMs) : void 0;
      this.pending.set(requestId, { resolve, reject, timer });
      try {
        this.port.postMessage({ type: CHANNEL_EMBED_REQUEST, version: 1, sessionId: this.sessionId, requestId, method, contextVersion: this.contextVersion, params });
      } catch {
        clearTimeout(timer);
        this.pending.delete(requestId);
        reject(new SealChatEmbedError({ code: "INVALID_PARAMS", message: "Request cannot be cloned" }));
      }
    });
  }
  on(topic, handler) {
    const set = this.handlers.get(topic) || /* @__PURE__ */ new Set();
    set.add(handler);
    this.handlers.set(topic, set);
    return () => this.off(topic, handler);
  }
  off(topic, handler) {
    this.handlers.get(topic)?.delete(handler);
  }
  onClosed(handler) {
    if (this.closed) {
      queueMicrotask(() => handler());
      return () => void 0;
    }
    this.closedHandlers.add(handler);
    return () => this.closedHandlers.delete(handler);
  }
  close(event) {
    if (this.closed) return;
    if (!event) {
      try {
        this.port.postMessage({ type: CHANNEL_EMBED_REQUEST, version: 1, sessionId: this.sessionId, requestId: randomEmbedId("close"), method: "session.close", contextVersion: this.contextVersion });
      } catch {
      }
    }
    this.closed = true;
    this.clearFrames();
    this.pending.forEach((pending) => {
      clearTimeout(pending.timer);
      pending.reject(new SealChatEmbedError({ code: "SESSION_EXPIRED", message: "Embed session closed" }));
    });
    this.pending.clear();
    this.closedHandlers.forEach((handler) => {
      try {
        handler(event);
      } catch {
      }
    });
    this.closedHandlers.clear();
    this.handlers.clear();
    this.port.close();
  }
  clearFrames() {
    clearTimeout(this.frameTimer);
    this.frameTimer = void 0;
    this.frames.forEach((frame) => frame.resolve(false));
    this.frames.clear();
  }
  scheduleFrames() {
    if (this.closed || this.sending || this.frameTimer !== void 0 || !this.frames.size) return;
    this.frameTimer = setTimeout(async () => {
      this.frameTimer = void 0;
      const batch = [...this.frames.values()];
      this.frames.clear();
      this.nextFrame = Date.now() + 50;
      this.sending = true;
      try {
        const frames = batch.map(({ topic, payload }) => ({ topic, payload }));
        const result = await this.request("realtime.send", { frames }, 3500);
        batch.forEach((frame) => frame.resolve(!result?.dropped));
      } catch (err) {
        for (const frame of batch) {
          if (err.code === "RUNTIME_BUSY") frame.resolve(false);
          else frame.reject(err);
        }
      } finally {
        this.sending = false;
        this.scheduleFrames();
      }
    }, Math.max(0, this.nextFrame - Date.now()));
  }
};
var INTEROP_TARGET_KEYS = ["appId", "instanceId", "channelId", "scope", "binding"];
var interopTarget = (value) => {
  if (typeof value === "string") return { appId: value };
  if (!value || typeof value !== "object") throw new SealChatEmbedError({ code: "INVALID_PARAMS", message: "target must be an appId or { appId, instanceId?, channelId?, scope?, binding? }" });
  const out = {};
  for (const key of INTEROP_TARGET_KEYS) if (typeof value[key] === "string" && value[key]) out[key] = value[key];
  return out;
};
var defined = (value) => {
  const out = {};
  for (const [key, item] of Object.entries(value)) if (item !== void 0) out[key] = item;
  return out;
};
var ChannelAppInteropClient = class {
  constructor(client) {
    this.client = client;
    __publicField(this, "listeners", /* @__PURE__ */ new Map());
  }
  request(op, args, timeoutMs) {
    return this.client.request(op, defined(args), timeoutMs ?? BACKEND_CALL_TIMEOUT_MS);
  }
  handle(info, channelId) {
    if (!info || typeof info !== "object" || !info.instanceId) throw new SealChatEmbedError({ code: "INTERNAL_ERROR", message: "invalid resolve result" });
    const target = Object.freeze({ appId: info.appId, instanceId: info.instanceId, channelId });
    const storage = Object.freeze({
      get: (key) => this.request("apps.storage.get", { target, key }),
      list: (options) => this.request("apps.storage.list", { target, prefix: options?.prefix, cursor: options?.cursor, limit: options?.limit }),
      set: (key, value, options) => this.request("apps.storage.set", { target, key, value, ifRevision: options?.ifRevision, requestId: options?.requestId }),
      delete: (key, options) => this.request("apps.storage.delete", { target, key, ifRevision: options?.ifRevision, requestId: options?.requestId })
    });
    return Object.freeze({
      ...info,
      channelId: info.channelId ?? null,
      apiVersion: info.apiVersion ?? null,
      describe: () => this.describe(target),
      call: (method, params, options) => this.call(target, method, params, options),
      on: (topic, handler) => this.on(target, topic, handler),
      storage
    });
  }
  list(filter) {
    return this.request("apps.list", { appId: typeof filter === "string" ? filter : filter?.appId });
  }
  async resolve(target) {
    const ref = interopTarget(target);
    return this.handle(await this.request("apps.resolve", { target: ref }), ref.channelId);
  }
  describe(target) {
    return this.request("apps.describe", { target: interopTarget(target) });
  }
  call(target, method, params, options) {
    const timeout = options?.timeoutMs;
    return this.request(
      "apps.call",
      { target: interopTarget(target), method, params, requestId: options?.requestId },
      typeof timeout === "number" && Number.isFinite(timeout) && timeout > 0 ? timeout : BACKEND_CALL_TIMEOUT_MS
    );
  }
  bind(alias, target, options) {
    return this.request("apps.binding.set", { alias, target: interopTarget(target), level: options?.level });
  }
  async bound(alias) {
    return this.handle(await this.request("apps.resolve", { target: { binding: alias } }));
  }
  unbind(alias, options) {
    return this.request("apps.binding.delete", { alias, level: options?.level });
  }
  bindings() {
    return this.request("apps.binding.list", {});
  }
  // Opens the host's instance picker. Only call this from a user gesture:
  // the host shows accessible candidates and may save the choice as a
  // binding (`save`). Rejects with NOT_SUPPORTED where the host has no UI.
  async pick(appId, options) {
    const result = await this.client.request("apps.pick", defined({ appId, save: options?.save }), 0);
    return result ? this.handle(result) : null;
  }
  // Subscribes to an event the target exports. Resolves once the server
  // accepted the subscription; the returned function unsubscribes.
  async on(target, topic, handler) {
    const sub = await this.request("interop.subscribe", { target: interopTarget(target), topic });
    const key = JSON.stringify([sub.instanceId, sub.topic]);
    this.listeners.set(key, (this.listeners.get(key) ?? 0) + 1);
    let active = true;
    const off = this.client.on(`interop:${sub.appId}:${sub.topic}`, (payload) => {
      if (payload?.instanceId === sub.instanceId) handler(payload);
    });
    return () => {
      if (!active) return;
      active = false;
      off();
      const remaining = (this.listeners.get(key) ?? 1) - 1;
      if (remaining) {
        this.listeners.set(key, remaining);
        return;
      }
      this.listeners.delete(key);
      void this.request("interop.unsubscribe", { target: { appId: sub.appId, instanceId: sub.instanceId }, topic: sub.topic }).catch(() => void 0);
    };
  }
  // Publishes an event this app exports (interop.exports.events).
  publish(topic, payload) {
    return this.request("interop.publish", { topic, payload });
  }
};
var interopAmbiguousCandidates = (error) => {
  const details = error?.details;
  return error?.code === "APP_AMBIGUOUS" && Array.isArray(details?.candidates) ? details.candidates : [];
};
var SealChatEmbed = {
  /** Rendered size, safe area and transparency of this page; needs no session. */
  viewport: embedViewport,
  connect(options) {
    if (typeof window === "undefined" || window.parent === window) return Promise.reject(new SealChatEmbedError({ code: "HANDSHAKE_FAILED", message: "Embed must run inside iframe" }));
    embedViewport.get();
    const nonce = randomEmbedId("nonce");
    const targetOrigin = options?.targetOrigin || "*";
    const timeoutMs = Math.max(1, options?.timeoutMs || 1e4);
    return new Promise((resolve, reject) => {
      let settled = false;
      const cleanup = () => {
        window.removeEventListener("message", onMessage);
        clearTimeout(timer);
        clearInterval(retryTimer);
      };
      const timer = setTimeout(() => {
        if (settled) return;
        settled = true;
        cleanup();
        reject(new SealChatEmbedError({ code: "HANDSHAKE_FAILED", message: "Embed handshake timeout" }));
      }, timeoutMs);
      const retryTimer = setInterval(() => {
        if (!settled) window.parent.postMessage({ type: CHANNEL_EMBED_HANDSHAKE, version: 1, nonce }, targetOrigin);
      }, 500);
      const onMessage = (event) => {
        if (event.source !== window.parent || targetOrigin !== "*" && event.origin !== targetOrigin || !event.data || event.data.type !== CHANNEL_EMBED_HANDSHAKE_ACK || event.data.version !== 1 || event.data.nonce !== nonce) return;
        const ack = event.data;
        if (settled) return;
        settled = true;
        cleanup();
        if (!ack.ok || !event.ports[0] || !ack.sessionId) {
          reject(new SealChatEmbedError(ack.error || { code: "HANDSHAKE_FAILED", message: "Embed handshake rejected" }));
          return;
        }
        resolve(new ChannelEmbedClient(event.ports[0], ack.sessionId, ack.contextVersion || 0, ack.capabilities || []));
      };
      window.addEventListener("message", onMessage);
      window.parent.postMessage({ type: CHANNEL_EMBED_HANDSHAKE, version: 1, nonce }, targetOrigin);
    });
  }
};

// ui/channel-sdk/src/releaseManifest.ts
var CHANNEL_APP_RELEASE_MANIFEST_KIND = "sealchat-channel-app-release";
var CHANNEL_APP_DEFAULT_RELEASE_ASSET_NAME = "sealchat-app.json";
var CHANNEL_APP_REGISTRY_INDEX_KIND = "sealchat-app-registry";
var ID_PATTERN = /^[A-Za-z0-9._-]{1,100}$/;
var SHA256_PATTERN = /^[0-9a-f]{64}$/;
var MAX_ZIP_BYTES = 32 << 20;
var ReleaseManifestError = class extends Error {
  constructor(message) {
    super(message);
    this.name = "ReleaseManifestError";
  }
};
function fail(message) {
  throw new ReleaseManifestError(message);
}
function assertHttpsUrl(raw, field) {
  if (typeof raw !== "string" || !raw.trim()) {
    fail(`${field} must be a non-empty HTTPS URL`);
  }
  const trimmed = raw.trim();
  if (trimmed.length > 1024) {
    fail(`${field} exceeds 1024 characters`);
  }
  let parsed;
  try {
    parsed = new URL(trimmed);
  } catch {
    fail(`${field} is not a valid URL: ${trimmed}`);
  }
  if (parsed.protocol !== "https:" || !parsed.hostname || parsed.username || parsed.password) {
    fail(`${field} must use HTTPS without credentials: ${trimmed}`);
  }
  return trimmed;
}
function validateReleaseManifest(input) {
  if (!input || typeof input !== "object" || Array.isArray(input)) {
    fail("release manifest must be a JSON object");
  }
  const m = input;
  if (m.schemaVersion !== 1) {
    fail(`unsupported release manifest schemaVersion: ${m.schemaVersion}`);
  }
  if (m.kind !== CHANNEL_APP_RELEASE_MANIFEST_KIND) {
    fail(`release manifest kind must be "${CHANNEL_APP_RELEASE_MANIFEST_KIND}"`);
  }
  if (typeof m.id !== "string" || !ID_PATTERN.test(m.id.trim())) {
    fail("release manifest id must be 1-100 ASCII [A-Za-z0-9._-] characters");
  }
  const name = typeof m.name === "string" ? m.name.trim() : "";
  if (!name || [...name].length > 100) {
    fail("release manifest name must be 1-100 characters");
  }
  const version = typeof m.version === "string" ? m.version.trim() : "";
  if (!version || version.length > 100) {
    fail("release manifest version must be a non-empty string (<= 100 chars)");
  }
  assertHttpsUrl(m.downloadUrl, "downloadUrl");
  if (m.manifestUrl !== void 0 && m.manifestUrl !== "") {
    assertHttpsUrl(m.manifestUrl, "manifestUrl");
  }
  if (m.releaseUrl !== void 0 && m.releaseUrl !== "") {
    assertHttpsUrl(m.releaseUrl, "releaseUrl");
  }
  if (m.sha256 !== void 0 && m.sha256 !== "") {
    if (typeof m.sha256 !== "string" || !SHA256_PATTERN.test(m.sha256.trim().toLowerCase())) {
      fail("release manifest sha256 must be a 64-character lowercase hex SHA-256 digest");
    }
  }
  if (m.size !== void 0) {
    if (typeof m.size !== "number" || !Number.isInteger(m.size) || m.size < 1 || m.size > MAX_ZIP_BYTES) {
      fail(`release manifest size must be an integer between 1 and ${MAX_ZIP_BYTES}`);
    }
  }
  if (m.compatibility !== void 0 && m.compatibility !== null) {
    if (typeof m.compatibility !== "object" || Array.isArray(m.compatibility)) {
      fail("release manifest compatibility must be an object");
    }
    if (m.compatibility.manifestSchemaVersion !== void 0 && m.compatibility.manifestSchemaVersion !== 1) {
      fail("compatibility.manifestSchemaVersion must be 1");
    }
  }
  return m;
}
export {
  CHANNEL_APP_DEFAULT_RELEASE_ASSET_NAME,
  CHANNEL_APP_REGISTRY_INDEX_KIND,
  CHANNEL_APP_RELEASE_MANIFEST_KIND,
  CHANNEL_EMBED_EVENT,
  CHANNEL_EMBED_HANDSHAKE,
  CHANNEL_EMBED_HANDSHAKE_ACK,
  CHANNEL_EMBED_REQUEST,
  CHANNEL_EMBED_RESPONSE,
  CHANNEL_EMBED_VERSION,
  ChannelAppInteropClient,
  ChannelEmbedClient,
  EMBED_VIEWPORT_STATE,
  EMBED_VIEWPORT_SUBSCRIBE,
  ReleaseManifestError,
  SealChatEmbed,
  SealChatEmbedError,
  computeEmbedViewport,
  embedViewport,
  interopAmbiguousCandidates,
  interopTarget,
  isEmbedHandshakeRequest,
  isEmbedRequest,
  parseEmbedViewportState,
  randomEmbedId,
  resolveAppAssetURL,
  validateReleaseManifest
};
