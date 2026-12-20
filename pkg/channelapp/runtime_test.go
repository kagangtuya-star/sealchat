package channelapp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
)

func newTestRuntime(t *testing.T, source string, limits Limits) (*Runtime, *MemoryHost) {
	t.Helper()
	program, err := Compile("worker.js", []byte(source), limits)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	host := NewMemoryHost()
	rt, err := New(program, host, InstanceInfo{InstanceID: "inst1", AppID: "test.app", Scope: "channel", WorldID: "w1", OwnerChannelID: "c1", Generation: "g1"}, limits)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	t.Cleanup(func() {
		rt.Close(nil)
		<-rt.Done()
	})
	return rt, host
}

func foreground(user, lease, method string, input string) Invocation {
	return Invocation{Kind: ExecutionForeground, UserID: user, Lease: lease, ChannelID: "c1", Target: Target{Type: TargetRPC, Name: method}, Input: json.RawMessage(input)}
}

func errorCode(err error) string {
	var typed *Error
	if errors.As(err, &typed) {
		return typed.Code
	}
	return ""
}

func TestChannelAppRuntimeRPCStorageCAS(t *testing.T) {
	rt, _ := newTestRuntime(t, `
sealchat.rpc.handle('put', async (ctx, input) => {
  const current = await sealchat.storage.get('round')
  return sealchat.storage.set('round', input.value, { ifRevision: current ? current.revision : 0 })
})
sealchat.rpc.handle('create', async (ctx, input) => sealchat.storage.set('fresh', input, { ifRevision: 0 }))
`, Limits{})
	ctx := context.Background()
	result, err := rt.Invoke(ctx, foreground("A", "LA", "put", `{"value":1}`))
	if err != nil || !strings.Contains(string(result), `"revision":1`) {
		t.Fatalf("first put: %s %v", result, err)
	}
	if result, err = rt.Invoke(ctx, foreground("A", "LA", "put", `{"value":2}`)); err != nil || !strings.Contains(string(result), `"revision":2`) {
		t.Fatalf("second put: %s %v", result, err)
	}
	if _, err := rt.Invoke(ctx, foreground("A", "LA", "create", `1`)); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := rt.Invoke(ctx, foreground("B", "LB", "create", `2`)); errorCode(err) != CodeRevisionConflict {
		t.Fatalf("second create should conflict, got %v", err)
	}
	registrations := rt.Registrations()
	if strings.Join(registrations.RPC, ",") != "create,put" {
		t.Fatalf("registrations: %+v", registrations)
	}
}

const identityWorker = `
let gateResolve
const gate = new Promise((resolve) => { gateResolve = resolve })
let late
let lateResult = 'pending'
sealchat.rpc.handle('hold', async (ctx) => {
  await gate
  const sent = await sealchat.messages.send({ text: 'after-gate' })
  return { me: ctx.executionUser.id, sentAs: sent.userId }
})
sealchat.rpc.handle('release', async (ctx) => {
  gateResolve(true)
  const sent = await sealchat.messages.send({ text: 'release' })
  return { sentAs: sent.userId }
})
sealchat.rpc.handle('registerLate', (ctx) => {
  let resolveLate
  late = new Promise((resolve) => { resolveLate = resolve })
  late.resolve = resolveLate
  late.then(() => sealchat.messages.send({ text: 'late' }))
    .then(() => { lateResult = 'sent' }, (error) => { lateResult = error.code })
  return 'registered'
})
sealchat.rpc.handle('fireLate', async (ctx) => {
  late.resolve(true)
  await new Promise((resolve) => setTimeout(resolve, 20))
  return lateResult
})
sealchat.rpc.handle('timerSend', (ctx) => {
  setTimeout(() => {
    sealchat.messages.send({ text: 'timer' }).then(() => { lateResult = 'timer-sent' }, (error) => { lateResult = error.code })
  }, 1)
  return 'scheduled'
})
sealchat.rpc.handle('readLate', () => lateResult)
sealchat.rpc.handle('awaitTimer', async (ctx) => {
  await new Promise((resolve) => setTimeout(resolve, 10))
  const sent = await sealchat.messages.send({ text: 'timer-resolved-foreground' })
  return sent.userId
})
sealchat.rpc.handle('whoami', (ctx) => ({ user: ctx.executionUser, kind: ctx.kind, channelId: ctx.channelId, current: sealchat.currentContext().executionId === ctx.executionId }))
sealchat.events.on('message.created', async (ctx, event) => {
  try { await sealchat.messages.send({ text: 'from-event' }); return 'sent' } catch (error) { return error.code }
})
sealchat.external.rest('POST', '/sync', async (ctx, request) => {
  try { await sealchat.messages.send({ text: 'from-external' }); return { status: 200, body: 'sent' } } catch (error) { return { status: 200, body: error.code } }
})
`

// A awaits a promise that B resolves: each continuation keeps the identity
// that was current when it was registered.
func TestChannelAppRuntimeForegroundInterleavingKeepsIdentity(t *testing.T) {
	rt, host := newTestRuntime(t, identityWorker, Limits{})
	ctx := context.Background()
	holdDone := make(chan string, 1)
	go func() {
		result, err := rt.Invoke(ctx, foreground("A", "LA", "hold", `{}`))
		if err != nil {
			holdDone <- "error:" + err.Error()
			return
		}
		holdDone <- string(result)
	}()
	waitFor(t, func() bool { return rt.pendingCount.Load() == 1 })
	released, err := rt.Invoke(ctx, foreground("B", "LB", "release", `{}`))
	if err != nil || string(released) != `{"sentAs":"B"}` {
		t.Fatalf("release: %s %v", released, err)
	}
	if held := <-holdDone; held != `{"me":"A","sentAs":"A"}` {
		t.Fatalf("hold continuation ran as wrong identity: %s", held)
	}
	for _, message := range host.MessagesSnapshot() {
		if (message.Text == "after-gate" && message.UserID != "A") || (message.Text == "release" && message.UserID != "B") {
			t.Fatalf("message attributed to wrong user: %+v", message)
		}
	}
}

// A finished; its stored continuation runs when B resolves the promise and
// must neither act as A (ended) nor inherit B.
func TestChannelAppRuntimeEndedExecutionCannotBorrowIdentity(t *testing.T) {
	rt, host := newTestRuntime(t, identityWorker, Limits{})
	ctx := context.Background()
	if _, err := rt.Invoke(ctx, foreground("A", "LA", "registerLate", `{}`)); err != nil {
		t.Fatal(err)
	}
	result, err := rt.Invoke(ctx, foreground("B", "LB", "fireLate", `{}`))
	if err != nil || string(result) != `"SESSION_EXPIRED"` {
		t.Fatalf("late continuation result: %s %v", result, err)
	}
	for _, message := range host.MessagesSnapshot() {
		if message.Text == "late" {
			t.Fatalf("ended execution sent a message: %+v", message)
		}
	}
}

func TestChannelAppRuntimeBackgroundSourcesHaveNoUser(t *testing.T) {
	rt, host := newTestRuntime(t, identityWorker, Limits{})
	ctx := context.Background()
	if _, err := rt.Invoke(ctx, foreground("A", "LA", "timerSend", `{}`)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		result, _ := rt.Invoke(ctx, foreground("A", "LA", "readLate", `{}`))
		return string(result) == `"USER_CONTEXT_REQUIRED"`
	})
	// A foreground await on a timer-resolved promise resumes as A.
	result, err := rt.Invoke(ctx, foreground("A", "LA", "awaitTimer", `{}`))
	if err != nil || string(result) != `"A"` {
		t.Fatalf("timer-resolved foreground continuation: %s %v", result, err)
	}
	result, err = rt.Invoke(ctx, Invocation{Kind: ExecutionBackground, Target: Target{Type: TargetEvent, Name: "message.created"}, Input: json.RawMessage(`{"actor":{"id":"A"}}`)})
	if err != nil || string(result) != `"USER_CONTEXT_REQUIRED"` {
		t.Fatalf("event handler: %s %v", result, err)
	}
	result, err = rt.Invoke(ctx, Invocation{Kind: ExecutionExternal, Target: Target{Type: TargetExternalREST, Method: "post", Path: "/sync"}, Input: json.RawMessage(`{"body":{"userId":"A"}}`)})
	if err != nil || string(result) != `{"status":200,"body":"USER_CONTEXT_REQUIRED"}` {
		t.Fatalf("external handler: %s %v", result, err)
	}
	if _, err := rt.Invoke(ctx, Invocation{Kind: ExecutionBackground, UserID: "A", Target: Target{Type: TargetEvent, Name: "message.created"}}); errorCode(err) != CodeInvalidParams {
		t.Fatalf("background invocation must not carry a user: %v", err)
	}
	if _, err := rt.Invoke(ctx, Invocation{Kind: ExecutionBackground, Target: Target{Type: TargetExternalREST, Method: "POST", Path: "/sync"}}); errorCode(err) != CodeInvalidParams {
		t.Fatalf("external route must require an external execution: %v", err)
	}
	for _, message := range host.MessagesSnapshot() {
		if message.Text != "timer-resolved-foreground" {
			t.Fatalf("background source sent a message: %+v", message)
		}
	}
	whoami, err := rt.Invoke(ctx, foreground("A", "LA", "whoami", `{}`))
	if err != nil || string(whoami) != `{"user":{"id":"A"},"kind":"foreground","channelId":"c1","current":true}` {
		t.Fatalf("whoami: %s %v", whoami, err)
	}
}

func TestChannelAppRuntimeRevokedLeaseCannotSend(t *testing.T) {
	rt, host := newTestRuntime(t, identityWorker, Limits{})
	ctx := context.Background()
	holdDone := make(chan error, 1)
	go func() {
		_, err := rt.Invoke(ctx, foreground("A", "LA", "hold", `{}`))
		holdDone <- err
	}()
	waitFor(t, func() bool { return rt.pendingCount.Load() == 1 })
	host.RevokeLease("LA")
	if _, err := rt.Invoke(ctx, foreground("B", "LB", "release", `{}`)); err != nil {
		t.Fatal(err)
	}
	if err := <-holdDone; errorCode(err) != CodeSessionExpired {
		t.Fatalf("revoked lease must not send, got %v", err)
	}
}

func TestChannelAppRuntimeCallerCancellationEndsExecution(t *testing.T) {
	rt, host := newTestRuntime(t, identityWorker, Limits{})
	ctx, cancel := context.WithCancel(context.Background())
	holdDone := make(chan error, 1)
	go func() {
		_, err := rt.Invoke(ctx, foreground("A", "LA", "hold", `{}`))
		holdDone <- err
	}()
	waitFor(t, func() bool { return rt.pendingCount.Load() == 1 })
	cancel()
	if err := <-holdDone; err == nil {
		t.Fatal("cancelled invocation must fail")
	}
	waitFor(t, func() bool { return rt.pendingCount.Load() == 0 })
	if _, err := rt.Invoke(context.Background(), foreground("B", "LB", "release", `{}`)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	for _, message := range host.MessagesSnapshot() {
		if message.Text == "after-gate" {
			t.Fatalf("cancelled execution continued to send: %+v", message)
		}
	}
}

func TestChannelAppRuntimeBudgetsAndLimits(t *testing.T) {
	const worker = `
sealchat.rpc.handle('spin', () => { for (;;) {} })
sealchat.rpc.handle('forever', () => new Promise(() => {}))
sealchat.rpc.handle('ok', () => 'ok')
`
	ctx := context.Background()
	busy, _ := newTestRuntime(t, worker, Limits{MaxPending: 1})
	shortCtx, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	if _, err := busy.Invoke(shortCtx, foreground("A", "LA", "forever", `{}`)); errorCode(err) != CodeTimeout {
		t.Fatalf("forever: %v", err)
	}
	waitFor(t, func() bool { return busy.pendingCount.Load() == 0 })
	go func() { _, _ = busy.Invoke(ctx, foreground("A", "LA", "forever", `{}`)) }()
	waitFor(t, func() bool { return busy.pendingCount.Load() == 1 })
	if _, err := busy.Invoke(ctx, foreground("B", "LB", "forever", `{}`)); errorCode(err) != CodeRuntimeBusy {
		t.Fatalf("expected RUNTIME_BUSY, got %v", err)
	}

	rt, _ := newTestRuntime(t, worker, Limits{SliceBudget: 50 * time.Millisecond})
	blocked := make(chan error, 1)
	go func() {
		_, err := rt.Invoke(ctx, foreground("A", "LA", "forever", `{}`))
		blocked <- err
	}()
	waitFor(t, func() bool { return rt.pendingCount.Load() == 1 })
	started := time.Now()
	if _, err := rt.Invoke(ctx, foreground("A", "LA", "spin", `{}`)); errorCode(err) != CodeTimeout {
		t.Fatalf("spin: %v", err)
	}
	if time.Since(started) > 2*time.Second {
		t.Fatalf("spin interrupt took %s", time.Since(started))
	}
	<-rt.Done()
	if rt.State() != StateFaulted {
		t.Fatalf("runtime should be faulted, state=%s", rt.State())
	}
	if err := <-blocked; errorCode(err) != CodeTimeout {
		t.Fatalf("suspended execution should fail with the fault, got %v", err)
	}
	if _, err := rt.Invoke(ctx, foreground("A", "LA", "ok", `{}`)); errorCode(err) != CodeTimeout {
		t.Fatalf("faulted runtime must reject work, got %v", err)
	}
}

func TestChannelAppRuntimeRegistrationFrozenAndInitSideEffects(t *testing.T) {
	rt, host := newTestRuntime(t, `
sealchat.storage.set('init', 1).catch(() => {})
let initTimer = 'none'
try { setTimeout(() => {}, 1) } catch (error) { initTimer = error.code }
sealchat.rpc.handle('late', () => {
  try { sealchat.rpc.handle('other', () => 1); return 'registered' } catch (error) { return error.code }
})
sealchat.rpc.handle('initTimer', () => initTimer)
sealchat.rpc.handle('env', () => ({ require: typeof require, process: typeof process, module: typeof module }))
sealchat.rpc.handle('throwCoded', () => { const error = new Error('bad input'); error.code = 'INVALID_PARAMS'; throw error })
sealchat.rpc.handle('throwPlain', async () => { throw new Error('boom') })
sealchat.rpc.handle('echo', (ctx, input) => input)
`, Limits{})
	ctx := context.Background()
	if host.Calls != 0 {
		t.Fatalf("module initialization reached the host %d times", host.Calls)
	}
	checks := map[string]string{"late": `"NOT_SUPPORTED"`, "initTimer": `"NOT_SUPPORTED"`, "env": `{"require":"undefined","process":"undefined","module":"undefined"}`}
	for method, want := range checks {
		result, err := rt.Invoke(ctx, foreground("A", "LA", method, `{}`))
		if err != nil || string(result) != want {
			t.Fatalf("%s: %s %v", method, result, err)
		}
	}
	if _, err := rt.Invoke(ctx, foreground("A", "LA", "throwCoded", `{}`)); errorCode(err) != CodeInvalidParams || !strings.Contains(err.Error(), "bad input") {
		t.Fatalf("coded error: %v", err)
	}
	if _, err := rt.Invoke(ctx, foreground("A", "LA", "throwPlain", `{}`)); errorCode(err) != CodeAppError || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("plain error: %v", err)
	}
	result, err := rt.Invoke(ctx, foreground("A", "LA", "echo", `{"a":1,"b":[1,2],"c":null}`))
	if err != nil || string(result) != `{"a":1,"b":[1,2],"c":null}` {
		t.Fatalf("echo: %s %v", result, err)
	}
	if _, err := rt.Invoke(ctx, foreground("A", "LA", "missing", `{}`)); errorCode(err) != CodeNotFound {
		t.Fatalf("missing handler: %v", err)
	}
	if _, err := rt.Invoke(ctx, Invocation{Kind: ExecutionForeground, Target: Target{Type: TargetRPC, Name: "echo"}}); errorCode(err) != CodeUserContextRequired {
		t.Fatalf("foreground without lease: %v", err)
	}
}

func TestChannelAppRuntimeIntervalCoalescesAndCloseStopsTimers(t *testing.T) {
	rt, _ := newTestRuntime(t, `
let ticks = 0
let release
sealchat.rpc.handle('start', () => {
  setInterval(() => { ticks++; return new Promise((resolve) => { release = resolve }) }, 10)
  return 'ok'
})
sealchat.rpc.handle('ticks', () => ticks)
sealchat.rpc.handle('release', () => { if (release) release(); return ticks })
`, Limits{})
	ctx := context.Background()
	if _, err := rt.Invoke(ctx, foreground("A", "LA", "start", `{}`)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(120 * time.Millisecond)
	result, _ := rt.Invoke(ctx, foreground("A", "LA", "ticks", `{}`))
	if string(result) != "1" {
		t.Fatalf("interval should not stack ticks while one is pending, ticks=%s", result)
	}
	_, _ = rt.Invoke(ctx, foreground("A", "LA", "release", `{}`))
	waitFor(t, func() bool {
		result, _ := rt.Invoke(ctx, foreground("A", "LA", "ticks", `{}`))
		return string(result) == "2"
	})
	if !rt.Busy() {
		t.Fatal("runtime with an interval must report busy")
	}
	rt.Close(&Error{Code: CodeContextChanged, Message: "generation replaced"})
	<-rt.Done()
	if rt.Busy() || rt.State() != StateStopped {
		t.Fatalf("closed runtime still busy or wrong state: %s", rt.State())
	}
	if _, err := rt.Invoke(ctx, foreground("A", "LA", "ticks", `{}`)); errorCode(err) != CodeContextChanged {
		t.Fatalf("closed runtime: %v", err)
	}
}

// A sourceMappingURL must never make the parser read a host file. A FIFO
// proves it: reading one without a writer blocks.
func TestChannelAppRuntimeSourceMapsAreNeverLoaded(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("FIFO probe requires a POSIX filesystem")
	}
	fifo := filepath.Join(t.TempDir(), "trap.map")
	if err := exec.Command("mkfifo", "-m", "600", fifo).Run(); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	comment := "\n//# sourceMappingURL=file://" + fifo + "\n"
	// The probe itself is meaningful: the default parser would block.
	blocked := make(chan struct{})
	go func() {
		_, _ = goja.Parse("probe.js", "1"+comment)
		close(blocked)
	}()
	select {
	case <-blocked:
		t.Fatal("expected default source map loading to block on the FIFO")
	case <-time.After(150 * time.Millisecond):
	}
	defer func() {
		if writer, err := os.OpenFile(fifo, os.O_WRONLY, 0); err == nil {
			_ = writer.Close()
		}
		<-blocked
	}()
	huge := "\n//# sourceMappingURL=data:application/json;base64," + strings.Repeat("A", 512*1024) + "\n"
	sources := []string{
		"sealchat.rpc.handle('x', () => 1)" + comment,
		"sealchat.rpc.handle('x', () => 1)\n//# sourceMappingURL=http://127.0.0.1:9/x.map\n",
		"sealchat.rpc.handle('x', () => 1)" + huge,
	}
	for _, source := range sources {
		done := make(chan error, 1)
		go func() {
			program, err := Compile("worker.js", []byte(source), Limits{})
			if err == nil {
				_, err = Validate(program, Limits{})
			}
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("compile: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("compilation read a source map")
		}
	}
	quoted, _ := json.Marshal(comment)
	rt, _ := newTestRuntime(t, `
sealchat.rpc.handle('dynamic', (ctx, input) => {
  const viaEval = eval('1 + 1' + input.comment)
  const viaFunction = new Function('return 3' + input.comment)()
  return viaEval + viaFunction
})`, Limits{})
	result, err := rt.Invoke(context.Background(), foreground("A", "LA", "dynamic", `{"comment":`+string(quoted)+`}`))
	if err != nil || string(result) != "5" {
		t.Fatalf("dynamic parse: %s %v", result, err)
	}
	// The runtime parser options are the ones that disable maps.
	if _, err := goja.Parse("ok.js", "1", parser.WithDisableSourceMaps); err != nil {
		t.Fatal(err)
	}
}

func TestChannelAppRuntimeInitBudgetAndValidation(t *testing.T) {
	program, err := Compile("worker.js", []byte(`for (;;) {}`), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if _, err := New(program, NewMemoryHost(), InstanceInfo{}, Limits{InitBudget: 50 * time.Millisecond}); errorCode(err) != CodeTimeout {
		t.Fatalf("init loop: %v", err)
	}
	if time.Since(started) > 2*time.Second {
		t.Fatal("init interrupt too slow")
	}
	if _, err := Compile("worker.js", []byte(`import x from 'node:fs'`), Limits{}); err == nil {
		t.Fatal("ESM import must not compile as a worker script")
	}
	program, _ = Compile("worker.js", []byte(`require('fs')`), Limits{})
	if _, err := New(program, NewMemoryHost(), InstanceInfo{}, Limits{}); errorCode(err) != CodeInvalidParams {
		t.Fatalf("require must fail at init: %v", err)
	}
	if _, err := Compile("worker.js", []byte(strings.Repeat(" ", DefaultLimits().MaxSourceBytes+1)), Limits{}); errorCode(err) != CodePayloadTooLarge {
		t.Fatalf("oversized source: %v", err)
	}
	program, _ = Compile("worker.js", []byte(`sealchat.onStart(() => {}); sealchat.external.ws('/live', { onMessage() {} }); sealchat.events.on('round.changed', () => {})`), Limits{})
	registrations, err := Validate(program, Limits{})
	if err != nil || !registrations.OnStart || len(registrations.ExternalWS) != 1 || !registrations.HasEvent("round.changed") {
		t.Fatalf("validate: %+v %v", registrations, err)
	}
}

func waitFor(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not reached")
}
