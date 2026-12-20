package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"sealchat/model"
	"sealchat/pkg/channelapp"
	"sealchat/utils"
)

const channelAppRuntimeTestWorker = `
sealchat.rpc.handle('whoami', (ctx) => ({ user: ctx.executionUser, channelId: ctx.channelId, scope: ctx.instance.scope, generation: ctx.instance.generation }))
sealchat.rpc.handle('put', (ctx, input) => sealchat.storage.set(input.key, input.value))
sealchat.rpc.handle('get', (ctx, input) => sealchat.storage.get(input.key))
sealchat.rpc.handle('config', async () => ({ mode: await sealchat.config.get('mode'), all: await sealchat.config.get() }))
sealchat.rpc.handle('secret', async () => { try { return await sealchat.secrets.get('apiKey') } catch (error) { return error.code } })
sealchat.rpc.handle('say', (ctx, input) => sealchat.messages.send({ text: input.text }))
sealchat.rpc.handle('publish', () => sealchat.events.publish('round.changed', { n: 1 }))
sealchat.rpc.handle('publishReserved', async () => { try { await sealchat.events.publish('message.created', {}); return 'sent' } catch (error) { return error.code } })
sealchat.rpc.handle('channel', async () => { try { return await sealchat.channel.get() } catch (error) { return error.code } })
sealchat.events.on('message.created', async (ctx, event) => {
  let send = 'sent'
  try { await sealchat.messages.send({ text: 'echo' }) } catch (error) { send = error.code }
  await sealchat.storage.set('lastMessage', { id: event.message.id, user: ctx.executionUser, send, channelId: ctx.channelId })
})
sealchat.events.on('round.ping', async (ctx, payload) => { await sealchat.storage.set('ping', { payload, user: ctx.executionUser }) })
sealchat.external.rest('POST', '/sync', async (ctx, request) => {
  let send = 'sent'
  try { await sealchat.messages.send({ text: 'external' }) } catch (error) { send = error.code }
  return { status: 200, body: { user: ctx.executionUser, kind: ctx.kind, send, input: request } }
})
`

type recordingForegroundPort struct {
	mu       sync.Mutex
	requests []ChannelAppForegroundMessage
}

func (p *recordingForegroundPort) SendMessage(_ context.Context, request ChannelAppForegroundMessage) (json.RawMessage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = append(p.requests, request)
	return json.Marshal(map[string]any{"userId": request.UserID, "text": request.Text})
}

func (p *recordingForegroundPort) snapshot() []ChannelAppForegroundMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]ChannelAppForegroundMessage(nil), p.requests...)
}

type recordingNotifier struct {
	mu     sync.Mutex
	events []string
}

func (n *recordingNotifier) StorageChanged(owner model.ChannelExtensionStorageOwner, channelID string, scope ChannelExtensionScope, seq uint64, item *model.ChannelIFormStorageItem, op string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.events = append(n.events, fmt.Sprintf("storage:%s:%s:%s:%d", scope.ID, op, item.Key, seq))
}

func (n *recordingNotifier) EventPublished(owner model.ChannelExtensionStorageOwner, channelID string, scope ChannelExtensionScope, eventID, topic string, payload any) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.events = append(n.events, "event:"+scope.ID+":"+topic)
}

func (n *recordingNotifier) has(prefix string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, event := range n.events {
		if strings.HasPrefix(event, prefix) {
			return true
		}
	}
	return false
}

// startTestChannelAppRuntimes installs a fresh manager and ports.
func startTestChannelAppRuntimes(t *testing.T) (*recordingForegroundPort, *recordingNotifier) {
	t.Helper()
	previous := channelAppRuntimes
	manager := newChannelAppRuntimeManager()
	manager.started = true
	channelAppRuntimes = manager
	port, notifier := &recordingForegroundPort{}, &recordingNotifier{}
	SetChannelAppForegroundActionPort(port)
	SetChannelAppNotifier(notifier)
	t.Cleanup(func() {
		manager.shutdown(5 * time.Second)
		channelAppRuntimes = previous
		SetChannelAppForegroundActionPort(nil)
		SetChannelAppNotifier(nil)
	})
	return port, notifier
}

func channelAppBackendEntries(id, worker string, mutate func(map[string]any)) []embedZipEntry {
	entries := append(basicAppEntries(id), embedZipEntry{Name: ChannelAppBackendEntry, Body: []byte(worker)})
	entries[0].Body = channelAppTestManifest(id, func(m map[string]any) {
		m["backend"] = map[string]any{
			"entry": ChannelAppBackendEntry, "subscriptions": []string{"message.created", "round.ping"},
			"capabilities": []string{"storage.read", "storage.write", "events.subscribe", "events.publish", "messages.send", "secrets.read", "external.rest"},
		}
		m["configSchema"] = map[string]any{
			"mode":   map[string]any{"type": "string", "required": true},
			"apiKey": map[string]any{"type": "string", "secret": true},
		}
		if mutate != nil {
			mutate(m)
		}
	})
	return entries
}

func waitForChannelApp(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not reached")
}

func channelAppCode(err error) string {
	var typed *channelapp.Error
	if errors.As(err, &typed) {
		return typed.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func TestChannelAppFaultRecovery(t *testing.T) {
	now := time.Now()
	var fault channelAppFault
	for _, seconds := range []int{2, 4, 8, 16, 30, 30} {
		fault = fault.next("g1", now)
		next := now.Add(time.Duration(seconds) * time.Second)
		err := fault.recoveryError("g1", next.Add(-time.Microsecond))
		if err == nil || err.Code != channelapp.CodeRuntimeBusy || err.Details.(map[string]any)["retryAfterMs"] != int64(1) {
			t.Fatalf("missing retry delay: %+v", err)
		}
		if fault.recoveryError("g1", next) != nil || fault.recoveryError("g2", now) != nil {
			t.Fatal("cooldown blocked an expired or replaced generation")
		}
		now = next
	}
	if fault.next("g1", now.Add(time.Minute)).delay != channelAppFaultBackoff {
		t.Fatal("stable runtime did not reset the fault count")
	}
	m := newChannelAppRuntimeManager()
	defer m.cancel()
	entry := &channelAppRuntimeEntry{instanceID: "i", generation: "g1", err: errors.New("start failed")}
	m.entries["i"] = entry
	m.forget(entry)
	m.forget(entry)
	if m.faults["i"].delay != channelAppFaultBackoff || m.entries["i"] != nil {
		t.Fatal("duplicate fault notification")
	}
}

func TestChannelAppWorkerValidationAtImport(t *testing.T) {
	cases := []struct {
		name, worker, contains string
		mutate                 func(map[string]any)
	}{
		{name: "esm", worker: "export default {}", contains: "无法编译"},
		{name: "require", worker: "require('fs')", contains: "初始化失败"},
		{name: "init loop", worker: "for (;;) {}", contains: "初始化失败"},
		{name: "undeclared topic", worker: "sealchat.events.on('secret.topic', () => {})", contains: "未在 backend.subscriptions 声明"},
		{name: "external without capability", worker: "sealchat.external.rest('GET', '/x', () => 1)", contains: "external.rest",
			mutate: func(m map[string]any) {
				m["backend"].(map[string]any)["capabilities"] = []string{"storage.read"}
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expectEmbedPackageError(t, channelAppBackendEntries("bad", tc.worker, tc.mutate), tc.contains)
		})
	}
	// A sourceMappingURL naming a host file or URL compiles without reading.
	worker := "sealchat.rpc.handle('x', () => 1)\n//# sourceMappingURL=file:///etc/shadow\n"
	validated, err := ValidateEmbedPackageZip(writeEmbedZip(t, channelAppBackendEntries("maps", worker, nil)))
	if err != nil {
		t.Fatal(err)
	}
	validated.Cleanup()
}

func setupChannelAppRuntimeTest(t *testing.T) (*WorldChannelAppDTO, *ChannelAppInstanceDTO, *ChannelAppInstanceDTO) {
	t.Helper()
	channelAppFixture(t)
	entries := channelAppBackendEntries("runtime", channelAppRuntimeTestWorker, nil)
	app, err := ImportWorldChannelApp(t.Context(), "O", "W", ChannelAppImportSource{ZipPath: writeEmbedZip(t, entries)})
	if err != nil {
		t.Fatal(err)
	}
	if !app.HasBackend || app.BackendStatus != ChannelAppBackendConfigRequired {
		t.Fatalf("backend status before config: %+v", app.BackendStatus)
	}
	enabled := true
	approved := []string{"context.read", "storage.read", "storage.write", "events.publish", "events.subscribe", "backend.call", "messages.send"}
	if app, err = PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Enabled: &enabled, ApprovedCapabilities: &approved}); err != nil {
		t.Fatal(err)
	}
	if !stringSetContains(app.EffectiveFrontendCapabilities, "backend.call") {
		t.Fatalf("backend.call must be effective for an app with backend: %v", app.EffectiveFrontendCapabilities)
	}
	local, err := CreateChannelAppInstance("M1", "W", app.ID, ChannelAppInstanceRequest{Scope: model.ChannelAppScopeChannel, ChannelID: "C1", Name: "local"})
	if err != nil {
		t.Fatal(err)
	}
	world, err := CreateChannelAppInstance("O", "W", app.ID, ChannelAppInstanceRequest{Scope: model.ChannelAppScopeWorld, Name: "world"})
	if err != nil {
		t.Fatal(err)
	}
	return app, local, world
}

func foregroundCall(instanceID, user, channelID, method, input string) ChannelAppInvokeRequest {
	return ChannelAppInvokeRequest{InstanceID: instanceID, Invocation: channelapp.Invocation{
		Kind: channelapp.ExecutionForeground, UserID: user, Lease: "lease-" + user, ChannelID: channelID,
		Target: channelapp.Target{Type: channelapp.TargetRPC, Name: method}, Input: json.RawMessage(input),
	}}
}

func TestChannelAppRuntimeHostAuthorityAndLifecycle(t *testing.T) {
	port, notifier := startTestChannelAppRuntimes(t)
	app, local, world := setupChannelAppRuntimeTest(t)
	ctx := t.Context()

	if _, err := InvokeChannelApp(ctx, foregroundCall(local.ID, "M1", "C1", "whoami", `{}`)); channelAppCode(err) != channelapp.CodeConfigRequired {
		t.Fatalf("missing required config must block the backend: %v", err)
	}
	mode := "fast"
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Config: map[string]any{"mode": mode}, Secrets: map[string]*string{"apiKey": ptrString("k-123456")}}); err != nil {
		t.Fatal(err)
	}
	result, err := InvokeChannelApp(ctx, foregroundCall(local.ID, "M1", "C1", "whoami", `{}`))
	if err != nil || !strings.Contains(string(result), `"user":{"id":"M1"}`) || !strings.Contains(string(result), `"scope":"channel"`) {
		t.Fatalf("whoami: %s %v", result, err)
	}
	firstGeneration := channelAppEntryGeneration(local.ID)

	// Storage reuses the app namespace, CAS and seq of round one and
	// notifies frontends; the writer is the foreground user.
	if _, err := InvokeChannelApp(ctx, foregroundCall(local.ID, "M1", "C1", "put", `{"key":"round","value":{"n":1}}`)); err != nil {
		t.Fatal(err)
	}
	resolved, _ := ResolveChannelAppInstance(local.ID)
	item, err := model.ChannelExtensionStorageGetForOwner(resolved.StorageOwner(), "round")
	if err != nil || item == nil || string(item.Value) != `{"n":1}` {
		t.Fatalf("storage not written through the shared model: %+v %v", item, err)
	}
	if !notifier.has("storage:" + local.ID + ":set:round") {
		t.Fatal("frontend storage notification missing")
	}
	// config is readable; secrets require secrets.read approval.
	result, err = InvokeChannelApp(ctx, foregroundCall(local.ID, "M1", "C1", "config", `{}`))
	if err != nil || string(result) != `{"mode":"fast","all":{"mode":"fast"}}` {
		t.Fatalf("config: %s %v", result, err)
	}
	result, _ = InvokeChannelApp(ctx, foregroundCall(local.ID, "M1", "C1", "secret", `{}`))
	if string(result) != `"CAPABILITY_DENIED"` {
		t.Fatalf("unapproved secret read: %s", result)
	}
	result, _ = InvokeChannelApp(ctx, foregroundCall(local.ID, "M1", "C1", "publishReserved", `{}`))
	if string(result) != `"INVALID_PARAMS"` {
		t.Fatalf("reserved topic published: %s", result)
	}
	if _, err := InvokeChannelApp(ctx, foregroundCall(local.ID, "M1", "C1", "publish", `{}`)); err != nil || !notifier.has("event:"+local.ID+":round.changed") {
		t.Fatalf("app event not delivered: %v", err)
	}

	// Foreground send goes to the port with the verified user and channel.
	if _, err := InvokeChannelApp(ctx, foregroundCall(local.ID, "M1", "C1", "say", `{"text":"hello"}`)); err != nil {
		t.Fatal(err)
	}
	requests := port.snapshot()
	if len(requests) != 1 || requests[0].UserID != "M1" || requests[0].ChannelID != "C1" || requests[0].Lease != "lease-M1" || requests[0].InstanceID != local.ID {
		t.Fatalf("foreground send: %+v", requests)
	}

	// Approval change bumps the generation: the old runtime stops, the new
	// one starts, storage stays.
	approved := []string{"context.read", "storage.read", "storage.write", "events.publish", "events.subscribe", "backend.call", "messages.send", "secrets.read", "external.rest"}
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{ApprovedCapabilities: &approved}); err != nil {
		t.Fatal(err)
	}
	waitForChannelApp(t, func() bool { return channelAppEntryGeneration(local.ID) == "" })
	if _, err := InvokeChannelApp(ctx, ChannelAppInvokeRequest{InstanceID: local.ID, Generation: firstGeneration, Invocation: foregroundCall(local.ID, "M1", "C1", "whoami", `{}`).Invocation}); channelAppCode(err) != channelapp.CodeContextChanged {
		t.Fatalf("stale generation accepted: %v", err)
	}
	result, err = InvokeChannelApp(ctx, foregroundCall(local.ID, "M1", "C1", "secret", `{}`))
	if err != nil || string(result) != `"k-123456"` {
		t.Fatalf("approved secret: %s %v", result, err)
	}
	if channelAppEntryGeneration(local.ID) == firstGeneration {
		t.Fatal("generation not replaced")
	}
	result, _ = InvokeChannelApp(ctx, foregroundCall(local.ID, "M1", "C1", "get", `{"key":"round"}`))
	if !strings.Contains(string(result), `"value":{"n":1}`) {
		t.Fatalf("storage lost across generations: %s", result)
	}

	// World instance: ctx.channelId is the calling channel; storage is the
	// world namespace; background channel.get needs a channel.
	result, err = InvokeChannelApp(ctx, foregroundCall(world.ID, "M1", "C2", "whoami", `{}`))
	if err != nil || !strings.Contains(string(result), `"channelId":"C2"`) || !strings.Contains(string(result), `"scope":"world"`) {
		t.Fatalf("world whoami: %s %v", result, err)
	}

	// External: no user, no messages.send, and only with approval.
	output, err := DispatchChannelAppExternal(ctx, app.ID, world.ID, channelapp.Target{Type: channelapp.TargetExternalREST, Method: "POST", Path: "/sync"}, json.RawMessage(`{"userId":"M1","actorId":"O"}`))
	if err != nil || !strings.Contains(string(output), `"user":null`) || !strings.Contains(string(output), `"send":"USER_CONTEXT_REQUIRED"`) || !strings.Contains(string(output), `"kind":"external"`) {
		t.Fatalf("external: %s %v", output, err)
	}
	if _, err := DispatchChannelAppExternal(ctx, "other", world.ID, channelapp.Target{Type: channelapp.TargetExternalREST, Method: "POST", Path: "/sync"}, nil); channelAppCode(err) != channelapp.CodeNotFound {
		t.Fatalf("external with wrong world app: %v", err)
	}
	if len(port.snapshot()) != 1 {
		t.Fatalf("background/external reached the foreground port: %+v", port.snapshot())
	}

	// Source update keeps config, secrets, approval and storage; the old
	// generation stops.
	updated := channelAppBackendEntries("runtime", channelAppRuntimeTestWorker+"\nsealchat.rpc.handle('v2', () => 2)", nil)
	before := channelAppEntryGeneration(local.ID)
	if _, err := UpdateWorldChannelAppSource(ctx, "O", "W", app.ID, ChannelAppImportSource{ZipPath: writeEmbedZip(t, updated)}); err != nil {
		t.Fatal(err)
	}
	waitForChannelApp(t, func() bool { return channelAppEntryGeneration(local.ID) != before })
	result, err = InvokeChannelApp(ctx, foregroundCall(local.ID, "M1", "C1", "v2", `{}`))
	if err != nil || string(result) != "2" {
		t.Fatalf("updated code: %s %v", result, err)
	}
	result, _ = InvokeChannelApp(ctx, foregroundCall(local.ID, "M1", "C1", "secret", `{}`))
	if string(result) != `"k-123456"` {
		t.Fatalf("secret lost on update: %s", result)
	}

	// Disabling stops runtimes and rejects invocations without deleting data.
	disabled := false
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	waitForChannelApp(t, func() bool { return channelAppEntryGeneration(local.ID) == "" })
	if _, err := InvokeChannelApp(ctx, foregroundCall(local.ID, "M1", "C1", "whoami", `{}`)); channelAppCode(err) != channelapp.CodeContextChanged {
		t.Fatalf("disabled app invoked: %v", err)
	}
	if item, _ := model.ChannelExtensionStorageGetForOwner(resolved.StorageOwner(), "round"); item == nil {
		t.Fatal("disabling deleted storage")
	}
}

func TestChannelAppRuntimeSubscriptionsAndArchive(t *testing.T) {
	port, _ := startTestChannelAppRuntimes(t)
	app, local, world := setupChannelAppRuntimeTest(t)
	ctx := t.Context()
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Config: map[string]any{"mode": "x"}}); err != nil {
		t.Fatal(err)
	}
	clientID := "client-1"
	public := &model.MessageModel{StringPKBaseModel: model.StringPKBaseModel{ID: "MSG1"}, ChannelID: "C1", UserID: "M1", Content: "hi", ICMode: "ic", ClientID: &clientID}
	whisper := &model.MessageModel{StringPKBaseModel: model.StringPKBaseModel{ID: "MSG2"}, ChannelID: "C1", UserID: "M1", Content: "secret", IsWhisper: true, WhisperTo: "O"}
	for _, message := range []*model.MessageModel{public, whisper} {
		if err := model.GetDB().Create(message).Error; err != nil {
			t.Fatal(err)
		}
	}
	DispatchChannelAppMessageCreated("MSG2")
	DispatchChannelAppMessageCreated("MSG1")
	for _, instanceID := range []string{local.ID, world.ID} {
		resolved, _ := ResolveChannelAppInstance(instanceID)
		owner := resolved.StorageOwner()
		waitForChannelApp(t, func() bool {
			item, _ := model.ChannelExtensionStorageGetForOwner(owner, "lastMessage")
			return item != nil
		})
		item, _ := model.ChannelExtensionStorageGetForOwner(owner, "lastMessage")
		if string(item.Value) != `{"channelId":"C1","id":"MSG1","send":"USER_CONTEXT_REQUIRED","user":null}` {
			t.Fatalf("message.created handler for %s: %s", instanceID, item.Value)
		}
	}
	// Frontend app events reach only the publishing instance's backend.
	DispatchChannelAppFrontendEvent(local.ID, "C1", "round.ping", json.RawMessage(`{"n":2}`))
	DispatchChannelAppFrontendEvent(local.ID, "C1", "message.created", json.RawMessage(`{"message":{"id":"forged"}}`))
	localResolved, _ := ResolveChannelAppInstance(local.ID)
	waitForChannelApp(t, func() bool {
		item, _ := model.ChannelExtensionStorageGetForOwner(localResolved.StorageOwner(), "ping")
		return item != nil
	})
	worldResolved, _ := ResolveChannelAppInstance(world.ID)
	if item, _ := model.ChannelExtensionStorageGetForOwner(worldResolved.StorageOwner(), "ping"); item != nil {
		t.Fatal("frontend event leaked to another instance")
	}
	if item, _ := model.ChannelExtensionStorageGetForOwner(localResolved.StorageOwner(), "lastMessage"); item == nil || strings.Contains(string(item.Value), "forged") {
		t.Fatal("frontend forged a reserved chat event")
	}
	if len(port.snapshot()) != 0 {
		t.Fatalf("background handlers reached the foreground port: %+v", port.snapshot())
	}

	// World archive stops execution but keeps data.
	if _, err := InvokeChannelApp(ctx, foregroundCall(world.ID, "M1", "C1", "whoami", `{}`)); err != nil {
		t.Fatal(err)
	}
	if err := WorldDelete("W", "O"); err != nil {
		t.Fatal(err)
	}
	if channelAppEntryGeneration(world.ID) != "" || channelAppEntryGeneration(local.ID) != "" {
		t.Fatal("archived world still has running app runtimes")
	}
	if _, err := InvokeChannelApp(ctx, foregroundCall(world.ID, "M1", "C1", "whoami", `{}`)); channelAppCode(err) != channelapp.CodeContextChanged {
		t.Fatalf("archived world invoked: %v", err)
	}
	if item, _ := model.ChannelExtensionStorageGetForOwner(worldResolved.StorageOwner(), "lastMessage"); item == nil {
		t.Fatal("archive deleted app storage")
	}
}

func TestChannelAppRuntimeShutdownStopsRuntimes(t *testing.T) {
	startTestChannelAppRuntimes(t)
	app, local, _ := setupChannelAppRuntimeTest(t)
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Config: map[string]any{"mode": "x"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := InvokeChannelApp(t.Context(), foregroundCall(local.ID, "M1", "C1", "whoami", `{}`)); err != nil {
		t.Fatal(err)
	}
	channelAppRuntimes.mu.Lock()
	entry := channelAppRuntimes.entries[local.ID]
	channelAppRuntimes.mu.Unlock()
	if entry == nil || entry.runtime == nil {
		t.Fatal("runtime not active")
	}
	ShutdownChannelAppRuntimes(5 * time.Second)
	select {
	case <-entry.runtime.Done():
	default:
		t.Fatal("shutdown returned before the runtime stopped")
	}
	if _, err := InvokeChannelApp(t.Context(), foregroundCall(local.ID, "M1", "C1", "whoami", `{}`)); channelAppCode(err) != channelapp.CodeContextChanged {
		t.Fatalf("invocation after shutdown: %v", err)
	}
}

func channelAppEntryGeneration(instanceID string) string {
	channelAppRuntimes.mu.Lock()
	defer channelAppRuntimes.mu.Unlock()
	if entry := channelAppRuntimes.entries[instanceID]; entry != nil {
		return entry.generation
	}
	return ""
}

func ptrString(value string) *string { return &value }

func TestChannelAppPlatformBackend(t *testing.T) {
	key := strings.Repeat("q", 32)
	t.Setenv("TEST_PLATFORM_KEY", key)
	worlds := make(chan string, 2)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write(body)
		var env struct {
			WorldID, WorldAppID, InstanceID, TemplateRef, Audience, Nonce string
			Payload                                                       map[string]string
		}
		if err != nil || r.Method != "POST" || r.URL.Path != "/sync" ||
			r.Header.Get("X-SealChat-Signature") != hex.EncodeToString(mac.Sum(nil)) ||
			json.Unmarshal(body, &env) != nil || env.Payload["worldId"] != "spoof" ||
			env.WorldAppID != "install-"+env.WorldID || env.InstanceID != "instance-"+env.WorldID ||
			env.TemplateRef != "platform:abc" || env.Audience != "https://"+r.Host+"/sync" || len(env.Nonce) != 32 {
			t.Error("incorrect signed request")
		}
		select {
		case worlds <- env.WorldID:
		default:
			t.Error("unexpected redirect request")
		}
		http.Redirect(w, r, "/redirect", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	prev := channelAppHTTPTransport
	channelAppHTTPTransport = prev.Clone()
	channelAppHTTPTransport.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	t.Cleanup(func() { channelAppHTTPTransport.CloseIdleConnections(); channelAppHTTPTransport = prev })
	addr := server.Listener.Addr().String()
	if err := SetChannelAppEgressExceptions([]string{addr}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = SetChannelAppEgressExceptions(nil) })
	cfg := utils.ChannelAppPlatformBackend{TemplateRef: "platform:abc", Endpoint: server.URL + "/sync", KeyEnv: "TEST_PLATFORM_KEY"}
	bindings, err := loadChannelAppPlatformBackends([]utils.ChannelAppPlatformBackend{cfg})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := bindings[""]; ok {
		t.Fatal("world uploads must not have a binding")
	}
	if _, err := loadChannelAppPlatformBackends([]utils.ChannelAppPlatformBackend{cfg, cfg}); err == nil {
		t.Fatal("duplicate binding accepted")
	}
	for _, world := range []string{"a", "b"} {
		app := &ResolvedChannelApp{WorldApp: &model.WorldChannelAppModel{WorldID: world, TemplateRef: cfg.TemplateRef}, Instance: &model.ChannelIFormModel{}}
		app.WorldApp.ID, app.Instance.ID = "install-"+world, "instance-"+world
		backend := bindings[cfg.TemplateRef]
		input := json.RawMessage(`{"method":"POST","json":{"worldId":"spoof"}}`)
		if _, err := backend.call(context.Background(), app, "", input); channelAppCode(err) != channelapp.CodePermissionDenied {
			t.Fatalf("undeclared origin: %v", err)
		}
		app.Manifest.Network = &ChannelAppManifestNetwork{Origins: []string{server.URL}}
		out, err := backend.call(context.Background(), app, "", input)
		if err != nil || !strings.Contains(string(out), `"status":307`) {
			t.Fatalf("backend response: %s %v", out, err)
		}
		if got := <-worlds; got != world {
			t.Fatalf("world = %q, want %q", got, world)
		}
	}
}

func TestChannelAppNetworkEgressGuards(t *testing.T) {
	redirectTarget := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, redirectTarget, http.StatusFound)
		case "/big":
			_, _ = w.Write(make([]byte, channelAppFetchBodyMax+10))
		default:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Set-Cookie", "session=leak")
			_, _ = fmt.Fprintf(w, `{"cookie":%q}`, r.Header.Get("Cookie"))
		}
	}))
	defer server.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	origin := server.URL
	t.Cleanup(func() { _ = SetChannelAppEgressExceptions(nil) })
	fetch := func(url string, origins []string, extra string) (map[string]any, error) {
		raw, err := channelAppFetch(context.Background(), origins, json.RawMessage(`{"url":`+fmt.Sprintf("%q", url)+extra+`}`))
		if err != nil {
			return nil, err
		}
		var decoded map[string]any
		_ = json.Unmarshal(raw, &decoded)
		return decoded, nil
	}
	if _, err := fetch(origin+"/", nil, ""); channelAppCode(err) != channelapp.CodePermissionDenied {
		t.Fatalf("undeclared origin: %v", err)
	}
	if _, err := fetch(origin+"/", []string{origin}, ""); channelAppCode(err) != channelapp.CodePermissionDenied {
		t.Fatalf("loopback without exception: %v", err)
	}
	localhost := "http://localhost:" + port
	if _, err := fetch(localhost+"/", []string{localhost}, ""); channelAppCode(err) != channelapp.CodePermissionDenied {
		t.Fatalf("hostname resolving to loopback: %v", err)
	}
	if _, err := fetch(origin+"/", []string{origin}, `,"headers":{"Cookie":"a=b"}`); channelAppCode(err) != channelapp.CodeInvalidParams {
		t.Fatalf("cookie header accepted: %v", err)
	}
	if err := SetChannelAppEgressExceptions([]string{"10.0.0.0/8:" + port, "127.0.0.1:" + port}); err != nil {
		t.Fatal(err)
	}
	result, err := fetch(origin+"/", []string{origin}, "")
	if err != nil || result["status"].(float64) != 200 || result["json"] == nil {
		t.Fatalf("exception target: %v %v", result, err)
	}
	if headers := result["headers"].(map[string]any); headers["set-cookie"] != nil {
		t.Fatal("response cookies must not be returned")
	}
	if _, err := fetch(origin+"/", []string{"http://127.0.0.1:1"}, ""); channelAppCode(err) != channelapp.CodePermissionDenied {
		t.Fatalf("exception must still require a declared origin: %v", err)
	}
	if _, err := fetch(origin+"/big", []string{origin}, ""); channelAppCode(err) != channelapp.CodePayloadTooLarge {
		t.Fatalf("oversized response: %v", err)
	}
	redirectTarget = "http://169.254.169.254/latest/meta-data"
	if _, err := fetch(origin+"/redirect", []string{origin}, ""); channelAppCode(err) != channelapp.CodePermissionDenied {
		t.Fatalf("redirect to undeclared metadata origin: %v", err)
	}
	redirectTarget = "http://169.254.169.254/latest/meta-data"
	if _, err := fetch(origin+"/redirect", []string{origin, "http://169.254.169.254"}, ""); channelAppCode(err) != channelapp.CodePermissionDenied {
		t.Fatalf("redirect to declared metadata address must still be blocked: %v", err)
	}
	if _, err := ParseChannelAppEgressExceptions([]string{"10.0.0.0/8"}); err == nil {
		t.Fatal("exception without port accepted")
	}
}
