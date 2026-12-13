package channelapp

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

const interopWorker = `
sealchat.rpc.handle('whoami', async (ctx) => ({
  kind: ctx.kind, user: ctx.executionUser && ctx.executionUser.id, caller: ctx.caller || null,
  readOnly: ctx.readOnly === true, requestId: ctx.requestId || null, worldId: ctx.worldId || null,
}))
sealchat.rpc.handle('tryWrite', async () => {
  const out = {}
  for (const [name, fn] of Object.entries({
    set: () => sealchat.storage.set('k', 1),
    cancel: () => clearTimeout(1),
    del: () => sealchat.storage.delete('k'),
    publish: () => sealchat.events.publish('t', {}),
    send: () => sealchat.messages.send({ text: 'x' }),
    fetch: () => sealchat.net.fetch('https://example.com'),
    state: () => sealchat.state.patch('k', () => 1),
  })) {
    try { await fn(); out[name] = 'ok' } catch (e) { out[name] = e.code }
  }
  try { setTimeout(() => {}, 10); out.timer = 'ok' } catch (e) { out.timer = e.code }
  try { await sealchat.storage.get('k'); out.read = 'ok' } catch (e) { out.read = e.code }
  return out
})
sealchat.rpc.handle('nested', async () => {
  try { await sealchat.apps.call('other.app', 'x', {}); return 'ok' } catch (e) { return e.code }
})
sealchat.rpc.handle('callOther', async (ctx, input) => {
  const app = await sealchat.apps.resolve(input.target)
  return { handle: { appId: app.appId, instanceId: app.instanceId, frozen: Object.isFrozen(app) }, result: await app.call('m', { n: 1 }) }
})
sealchat.rpc.handle('hold', async () => { await new Promise(resolve => { globalThis.release = resolve }); return sealchat.currentContext().executionUser.id })
sealchat.rpc.handle('free', async () => { globalThis.release(); return 'freed' })
sealchat.interop.on('demo.character', 'character.changed', async (ctx, payload) => {
  await sealchat.storage.set('seen', { user: ctx.executionUser, kind: ctx.kind, payload })
})
`

func delegated(user, lease, method, input string, readOnly bool) Invocation {
	return Invocation{Kind: ExecutionDelegated, UserID: user, Lease: lease, ChannelID: "c1", ReadOnly: readOnly, RequestID: "req-1",
		Caller:      &Caller{Type: "app", AppID: "demo.battle", InstanceID: "src1", ChannelID: "c1"},
		Permissions: &UserPermissions{WorldRole: "member", CanSendMessage: true},
		Target:      Target{Type: TargetRPC, Name: method}, Input: json.RawMessage(input)}
}

func TestChannelAppInteropDelegatedContext(t *testing.T) {
	rt, _ := newTestRuntime(t, interopWorker, Limits{})
	result, err := rt.Invoke(context.Background(), delegated("U", "dlg_1", "whoami", `{}`, true))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(result, &got)
	caller, _ := got["caller"].(map[string]any)
	if got["kind"] != "delegated" || got["user"] != "U" || got["readOnly"] != true || got["requestId"] != "req-1" || got["worldId"] != "w1" ||
		caller["type"] != "app" || caller["appId"] != "demo.battle" || caller["instanceId"] != "src1" {
		t.Fatalf("delegated context: %s", result)
	}
	// Foreground contexts keep their existing shape.
	result, err = rt.Invoke(context.Background(), foreground("U", "L", "whoami", `{}`))
	if err != nil || !strings.Contains(string(result), `"caller":null`) || !strings.Contains(string(result), `"kind":"foreground"`) {
		t.Fatalf("foreground context: %s %v", result, err)
	}
}

func TestChannelAppInteropDelegatedInvokeValidation(t *testing.T) {
	rt, _ := newTestRuntime(t, interopWorker, Limits{})
	ctx := context.Background()
	inv := delegated("", "dlg", "whoami", `{}`, false)
	if _, err := rt.Invoke(ctx, inv); errorCode(err) != CodeUserContextRequired {
		t.Fatalf("missing user: %v", err)
	}
	inv = delegated("U", "dlg", "whoami", `{}`, false)
	inv.Caller = nil
	if _, err := rt.Invoke(ctx, inv); errorCode(err) != CodeInvalidParams {
		t.Fatalf("missing caller: %v", err)
	}
	inv = delegated("U", "dlg", "whoami", `{}`, false)
	inv.Target = Target{Type: TargetStateRead}
	if _, err := rt.Invoke(ctx, inv); errorCode(err) != CodeInvalidParams {
		t.Fatalf("non-rpc target: %v", err)
	}
	fg := foreground("U", "L", "whoami", `{}`)
	fg.Caller = &Caller{Type: "app"}
	if _, err := rt.Invoke(ctx, fg); errorCode(err) != CodeInvalidParams {
		t.Fatalf("foreground with caller: %v", err)
	}
	bg := Invocation{Kind: ExecutionBackground, ReadOnly: true, Target: Target{Type: TargetRPC, Name: "whoami"}}
	if _, err := rt.Invoke(ctx, bg); errorCode(err) != CodeInvalidParams {
		t.Fatalf("background read-only flag: %v", err)
	}
}

func TestChannelAppInteropReadOnlyBlocksSideEffects(t *testing.T) {
	rt, host := newTestRuntime(t, interopWorker, Limits{})
	result, err := rt.Invoke(context.Background(), delegated("U", "dlg", "tryWrite", `{}`, true))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	_ = json.Unmarshal(result, &got)
	if got["state"] == "ok" {
		t.Fatalf("state mutation in read-only execution: %s", result)
	}
	for _, name := range []string{"set", "del", "publish", "fetch", "timer", "cancel"} {
		if got[name] != CodeReadOnly {
			t.Fatalf("%s in read-only execution: %s", name, result)
		}
	}
	if got["send"] != CodeUserContextRequired || got["read"] != "ok" {
		t.Fatalf("read-only results: %s", result)
	}
	if len(host.MessagesSnapshot()) != 0 {
		t.Fatal("read-only execution sent a message")
	}
	// A write delegation may change its own storage but still cannot borrow
	// the user to send messages.
	result, err = rt.Invoke(context.Background(), delegated("U", "dlg", "tryWrite", `{}`, false))
	if err != nil || !strings.Contains(string(result), `"set":"ok"`) || !strings.Contains(string(result), `"send":"USER_CONTEXT_REQUIRED"`) {
		t.Fatalf("write delegation: %s %v", result, err)
	}
}

func TestChannelAppInteropDepthAndHostForwarding(t *testing.T) {
	rt, host := newTestRuntime(t, interopWorker, Limits{})
	var mu sync.Mutex
	var seen []string
	host.Interop = func(ctx context.Context, exec *Execution, op string, args json.RawMessage) (json.RawMessage, error) {
		mu.Lock()
		seen = append(seen, op+" "+string(exec.Info().Kind)+" "+exec.Info().UserID+" "+string(args))
		mu.Unlock()
		switch op {
		case OpAppsResolve:
			return json.RawMessage(`{"appId":"demo.character","instanceId":"ins2","name":"B","scope":"world"}`), nil
		case OpAppsCall:
			return json.RawMessage(`{"ok":true}`), nil
		}
		return nil, NewError(CodeNotSupported, "x")
	}
	if result, err := rt.Invoke(context.Background(), delegated("U", "dlg", "nested", `{}`, false)); err != nil || string(result) != `"CALL_DEPTH_EXCEEDED"` {
		t.Fatalf("nested delegation: %s %v", result, err)
	}
	result, err := rt.Invoke(context.Background(), foreground("U", "L", "callOther", `{"target":{"appId":"demo.character","instanceId":"ins2","extra":"dropped"}}`))
	if err != nil || !strings.Contains(string(result), `"frozen":true`) || !strings.Contains(string(result), `"result":{"ok":true}`) {
		t.Fatalf("forwarded call: %s %v", result, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || strings.Contains(seen[0], "dropped") || !strings.Contains(seen[1], `"target":{"appId":"demo.character","instanceId":"ins2"}`) || !strings.Contains(seen[1], "foreground U") {
		t.Fatalf("host saw: %v", seen)
	}
}

func TestChannelAppInteropDelegatedEndsWithCaller(t *testing.T) {
	rt, _ := newTestRuntime(t, interopWorker, Limits{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := rt.Invoke(ctx, delegated("A", "dlg", "hold", `{}`, false))
		done <- err
	}()
	waitFor(t, func() bool { return rt.pendingCount.Load() == 1 })
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled delegation succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("delegation did not end with its caller")
	}
	waitFor(t, func() bool { return rt.pendingCount.Load() == 0 })
	// The continuation registered by A cannot run as A once B resolves it.
	if result, err := rt.Invoke(context.Background(), delegated("B", "dlg2", "free", `{}`, false)); err != nil || string(result) != `"freed"` {
		t.Fatalf("free: %s %v", result, err)
	}
}

func TestChannelAppInteropEventHandlerRunsWithoutUser(t *testing.T) {
	rt, host := newTestRuntime(t, interopWorker, Limits{})
	if !rt.Registrations().HasEvent(InteropEventTopic("demo.character", "character.changed")) {
		t.Fatalf("interop event not registered: %+v", rt.Registrations())
	}
	_, err := rt.Invoke(context.Background(), Invocation{Kind: ExecutionBackground, Target: Target{Type: TargetEvent, Name: InteropEventTopic("demo.character", "character.changed")}, Input: json.RawMessage(`{"id":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	_ = host
	result, err := rt.Invoke(context.Background(), foreground("U", "L", "whoami", `{}`))
	if err != nil || result == nil {
		t.Fatal(err)
	}
}

func TestChannelAppInteropOnValidation(t *testing.T) {
	limits := Limits{}
	for _, source := range []string{
		`sealchat.interop.on('bad app', 'x', () => {})`,
		`sealchat.interop.on('demo.app', '', () => {})`,
		`sealchat.interop.on('demo.app', 'x', 1)`,
		`sealchat.rpc.handle('late', async () => { sealchat.interop.on('demo.app', 'x', () => {}) })`,
	} {
		program, err := Compile("worker.js", []byte(source), limits)
		if err != nil {
			t.Fatal(err)
		}
		rt, err := New(program, NewMemoryHost(), InstanceInfo{InstanceID: "i", AppID: "a", Scope: "world", WorldID: "w", Generation: "g"}, limits)
		if strings.Contains(source, "late") {
			if err != nil {
				t.Fatal(err)
			}
			_, callErr := rt.Invoke(context.Background(), foreground("U", "L", "late", `{}`))
			if errorCode(callErr) != CodeNotSupported {
				t.Fatalf("late interop.on: %v", callErr)
			}
			rt.Close(nil)
			continue
		}
		if err == nil {
			rt.Close(nil)
			t.Fatalf("accepted %s", source)
		}
	}
}
