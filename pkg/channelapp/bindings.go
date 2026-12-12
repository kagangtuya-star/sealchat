package channelapp

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"

	"github.com/dop251/goja"
)

//go:embed collaboration.js
var collaborationSource string

// installGlobals exposes the Host API V1. There is no require, process,
// filesystem, module loader or reflection bridge: only explicit functions
// taking and returning JSON data.
func (r *Runtime) installGlobals() error {
	vm := r.vm
	root := vm.NewObject()

	rpc := vm.NewObject()
	_ = rpc.Set("handle", func(call goja.FunctionCall) goja.Value {
		r.requireInit()
		name := call.Argument(0).String()
		fn := r.requireFunction(call.Argument(1))
		if !rpcNamePattern.MatchString(name) {
			r.throw(NewError(CodeInvalidParams, "invalid rpc method name"))
		}
		if _, exists := r.handlers.rpc[name]; exists {
			r.throw(NewError(CodeInvalidParams, "rpc method %s is already registered", name))
		}
		if len(r.handlers.rpc) >= 128 {
			r.throw(NewError(CodeQuotaExceeded, "too many rpc methods"))
		}
		r.handlers.rpc[name] = fn
		return goja.Undefined()
	})

	events := vm.NewObject()
	_ = events.Set("on", func(call goja.FunctionCall) goja.Value {
		r.requireInit()
		topic := call.Argument(0).String()
		r.requireFunction(call.Argument(1))
		if !topicPattern.MatchString(topic) {
			r.throw(NewError(CodeInvalidParams, "invalid event topic"))
		}
		if _, exists := r.handlers.events[topic]; !exists && len(r.handlers.events) >= 64 {
			r.throw(NewError(CodeQuotaExceeded, "too many event topics"))
		}
		if len(r.handlers.events[topic]) >= 8 {
			r.throw(NewError(CodeQuotaExceeded, "too many handlers for %s", topic))
		}
		r.handlers.events[topic] = append(r.handlers.events[topic], call.Argument(1))
		return goja.Undefined()
	})
	_ = events.Set("publish", r.hostOp(OpEventsPublish, r.argsObject("topic", "payload")))
	_ = events.Set("publishChannel", r.hostOp(OpEventsPublishChannel, r.argsObject("topic", "payload")))
	_ = events.Set("publishTo", r.hostOp(OpEventsPublishTo, r.argsObject("userId", "topic", "payload")))

	permissions := vm.NewObject()
	_ = permissions.Set("getCurrent", r.hostOp(OpPermissionsGet, r.argsObject()))
	members := vm.NewObject()
	_ = members.Set("listOnline", r.hostOp(OpMembersOnline, r.argsObject()))
	capabilities := vm.NewObject()
	_ = capabilities.Set("list", r.hostOp(OpCapabilitiesList, r.argsObject()))

	storage := vm.NewObject()
	_ = storage.Set("get", r.hostOp(OpStorageGet, r.argsObject("key")))
	_ = storage.Set("set", r.hostOp(OpStorageSet, func(call goja.FunctionCall) (goja.Value, error) {
		args := vm.NewObject()
		_ = args.Set("key", call.Argument(0))
		_ = args.Set("value", call.Argument(1))
		r.copyFields(args, call.Argument(2), "ifRevision", "expiresAt")
		return args, nil
	}))
	_ = storage.Set("delete", r.hostOp(OpStorageDelete, func(call goja.FunctionCall) (goja.Value, error) {
		args := vm.NewObject()
		_ = args.Set("key", call.Argument(0))
		r.copyFields(args, call.Argument(1), "ifRevision")
		return args, nil
	}))
	_ = storage.Set("list", r.hostOp(OpStorageList, func(call goja.FunctionCall) (goja.Value, error) {
		args := vm.NewObject()
		r.copyFields(args, call.Argument(0), "prefix", "cursor", "limit")
		return args, nil
	}))
	_ = storage.Set("snapshot", r.hostOp(OpStorageSnapshot, r.argsObject()))

	config := vm.NewObject()
	_ = config.Set("get", r.hostOp(OpConfigGet, r.argsObject("key")))
	secrets := vm.NewObject()
	_ = secrets.Set("get", r.hostOp(OpSecretsGet, r.argsObject("key")))

	messages := vm.NewObject()
	_ = messages.Set("send", r.hostOp(OpMessagesSend, func(call goja.FunctionCall) (goja.Value, error) {
		args := vm.NewObject()
		r.copyFields(args, call.Argument(0), "text", "replyTo", "identityId", "identityVariantId", "icMode")
		return args, nil
	}))

	network := vm.NewObject()
	_ = network.Set("fetch", r.hostOp(OpNetFetch, func(call goja.FunctionCall) (goja.Value, error) {
		args := vm.NewObject()
		_ = args.Set("url", call.Argument(0))
		r.copyFields(args, call.Argument(1), "method", "headers", "body", "json", "timeoutMs")
		return args, nil
	}))
	_ = network.Set("connectWebSocket", r.connectSocket)

	channel := vm.NewObject()
	_ = channel.Set("get", r.hostOp(OpChannelGet, r.argsObject()))

	external := vm.NewObject()
	_ = external.Set("rest", func(call goja.FunctionCall) goja.Value {
		r.requireInit()
		method := strings.ToUpper(call.Argument(0).String())
		path := call.Argument(1).String()
		fn := r.requireFunction(call.Argument(2))
		if !restMethods[method] || !ValidRoutePath(path) {
			r.throw(NewError(CodeInvalidParams, "invalid external route"))
		}
		key := RouteKey{Method: method, Path: path}
		if _, exists := r.handlers.rest[key]; exists {
			r.throw(NewError(CodeInvalidParams, "external route %s %s is already registered", method, path))
		}
		if len(r.handlers.rest) >= 64 {
			r.throw(NewError(CodeQuotaExceeded, "too many external routes"))
		}
		r.handlers.rest[key] = fn
		return goja.Undefined()
	})
	_ = external.Set("ws", func(call goja.FunctionCall) goja.Value {
		r.requireInit()
		path := call.Argument(0).String()
		options, ok := call.Argument(1).(*goja.Object)
		if !ok || !ValidRoutePath(path) {
			r.throw(NewError(CodeInvalidParams, "invalid external websocket route"))
		}
		if _, exists := r.handlers.ws[path]; exists {
			r.throw(NewError(CodeInvalidParams, "external websocket %s is already registered", path))
		}
		if len(r.handlers.ws) >= 16 {
			r.throw(NewError(CodeQuotaExceeded, "too many external websocket routes"))
		}
		handlers := &wsHandlers{}
		handlers.open, _ = goja.AssertFunction(options.Get("onOpen"))
		handlers.message, _ = goja.AssertFunction(options.Get("onMessage"))
		handlers.close, _ = goja.AssertFunction(options.Get("onClose"))
		if handlers.message == nil {
			r.throw(NewError(CodeInvalidParams, "external websocket requires onMessage"))
		}
		r.handlers.ws[path] = handlers
		return goja.Undefined()
	})

	_ = root.Set("rpc", rpc)
	_ = root.Set("events", events)
	_ = root.Set("permissions", permissions)
	_ = root.Set("members", members)
	_ = root.Set("capabilities", capabilities)
	_ = root.Set("storage", storage)
	_ = root.Set("config", config)
	_ = root.Set("secrets", secrets)
	_ = root.Set("messages", messages)
	_ = root.Set("net", network)
	_ = root.Set("channel", channel)
	_ = root.Set("external", external)
	_ = root.Set("onStart", func(call goja.FunctionCall) goja.Value {
		r.requireInit()
		if r.handlers.start != nil {
			r.throw(NewError(CodeInvalidParams, "onStart is already registered"))
		}
		r.handlers.start = r.requireFunction(call.Argument(0))
		return goja.Undefined()
	})
	_ = root.Set("currentContext", func(goja.FunctionCall) goja.Value {
		return r.makeContext(r.current, nil)
	})
	source, err := vm.RunString(collaborationSource)
	if err != nil {
		return err
	}
	install, _ := goja.AssertFunction(source)
	module, err := install(goja.Undefined(), root, vm.ToValue(r.requireInit))
	if err != nil {
		return err
	}
	shared := module.ToObject(vm)
	_ = root.Set("realtime", shared.Get("realtime"))
	_ = root.Set("state", shared.Get("state"))
	r.handlers.realtime, _ = goja.AssertFunction(shared.Get("dispatch"))
	r.handlers.stateRead, _ = goja.AssertFunction(shared.Get("read"))
	for _, value := range []*goja.Object{rpc, events, permissions, members, capabilities, storage, config, secrets, messages, network, channel, external, root} {
		r.freezeValue(value)
	}
	if err := vm.Set("sealchat", root); err != nil {
		return err
	}

	_ = vm.Set("setTimeout", func(call goja.FunctionCall) goja.Value { return r.setTimer(call, false) })
	_ = vm.Set("setInterval", func(call goja.FunctionCall) goja.Value { return r.setTimer(call, true) })
	_ = vm.Set("clearTimeout", r.clearTimer)
	_ = vm.Set("clearInterval", r.clearTimer)
	console := vm.NewObject()
	for _, level := range []string{"log", "info", "warn", "error", "debug"} {
		level := level
		_ = console.Set(level, func(call goja.FunctionCall) goja.Value {
			parts := make([]string, 0, len(call.Arguments))
			for _, arg := range call.Arguments {
				parts = append(parts, arg.String())
			}
			r.host.Log(r.current, level, truncate(strings.Join(parts, " "), r.limits.MaxLogBytes))
			return goja.Undefined()
		})
	}
	return vm.Set("console", console)
}

func (r *Runtime) requireInit() {
	if !r.initializing {
		r.throw(NewError(CodeNotSupported, "%s", errNotInitializing.Error()))
	}
}

func (r *Runtime) requireFunction(value goja.Value) goja.Callable {
	fn, ok := goja.AssertFunction(value)
	if !ok {
		r.throw(NewError(CodeInvalidParams, "handler must be a function"))
	}
	return fn
}

// argsObject maps positional arguments onto named fields.
func (r *Runtime) argsObject(names ...string) func(goja.FunctionCall) (goja.Value, error) {
	return func(call goja.FunctionCall) (goja.Value, error) {
		args := r.vm.NewObject()
		for index, name := range names {
			if value := call.Argument(index); !goja.IsUndefined(value) {
				_ = args.Set(name, value)
			}
		}
		return args, nil
	}
}

func (r *Runtime) copyFields(target *goja.Object, source goja.Value, names ...string) {
	object, ok := source.(*goja.Object)
	if !ok {
		return
	}
	for _, name := range names {
		if value := object.Get(name); value != nil && !goja.IsUndefined(value) {
			_ = target.Set(name, value)
		}
	}
}

// hostOp returns a JS function that hands a JSON copy of its arguments to
// Host.Call on another goroutine and returns a Promise settled on the
// runtime goroutine. Calls without a live execution are rejected before
// reaching the host.
func (r *Runtime) hostOp(op string, build func(goja.FunctionCall) (goja.Value, error)) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		promise, resolve, reject := r.vm.NewPromise()
		fail := func(failure *Error) goja.Value {
			_ = reject(r.jsError(failure))
			return r.vm.ToValue(promise)
		}
		exec := r.current
		switch {
		case r.initializing:
			return fail(NewError(CodeNotSupported, "host APIs are unavailable during module initialization"))
		case exec == nil:
			return fail(NewError(CodeContextChanged, "no active execution"))
		case !exec.Alive():
			return fail(NewError(CodeSessionExpired, "execution has ended"))
		case op == OpMessagesSend && exec.info.Kind != ExecutionForeground:
			return fail(NewError(CodeUserContextRequired, "messages.send requires a foreground execution"))
		}
		value, err := build(call)
		if err != nil {
			return fail(NewError(CodeInvalidParams, "invalid arguments"))
		}
		raw, failure := r.toJSON(value)
		if failure != nil {
			return fail(failure)
		}
		select {
		case r.hostSem <- struct{}{}:
		default:
			return fail(NewError(CodeRuntimeBusy, "too many host operations"))
		}
		r.nextOp++
		id := r.nextOp
		r.ops[id] = &pendingOp{exec: exec, resolve: resolve, reject: reject}
		go func() {
			result, err := r.host.Call(exec.ctx, exec, op, raw)
			<-r.hostSem
			if err == nil && len(result) > 0 && !json.Valid(result) {
				err = NewError(CodeInternal, "host returned invalid JSON")
			}
			r.postCompletion(opCompletion{id: id, result: result, err: err})
		}()
		return r.vm.ToValue(promise)
	}
}

func sortStrings(values []string) { sort.Strings(values) }

func sortRoutes(values []RouteKey) {
	sort.Slice(values, func(i, j int) bool {
		if values[i].Path != values[j].Path {
			return values[i].Path < values[j].Path
		}
		return values[i].Method < values[j].Method
	})
}
