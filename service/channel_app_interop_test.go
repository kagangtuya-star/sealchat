package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"sealchat/model"
	"sealchat/pkg/channelapp"
	"sealchat/pm"
)

const interopCharacterWorker = `
const err = (code, message, details) => Object.assign(new Error(message), { code, details })
sealchat.rpc.handle('character.get', async (ctx, input) => {
  const doc = await sealchat.storage.get('public/characters/' + input.id)
  return { character: doc ? doc.value : null, user: ctx.executionUser && ctx.executionUser.id, kind: ctx.kind,
    caller: ctx.caller || null, readOnly: ctx.readOnly === true, channelId: ctx.channelId, canSend: ctx.executionUser ? ctx.executionUser.canSendMessage : null }
})
sealchat.rpc.handle('character.tryWrite', async () => { try { await sealchat.storage.set('x', 1); return 'wrote' } catch (e) { return e.code } })
sealchat.rpc.handle('character.damage', async (ctx, input) => {
  const key = 'public/characters/' + input.id
  const doc = await sealchat.storage.get(key)
  if (!doc) throw err('NOT_FOUND', 'no such character')
  const user = ctx.executionUser
  if (doc.value.owner !== user.id && !user.canManageWorld) throw err('PERMISSION_DENIED', 'not your character', { owner: doc.value.owner })
  const next = { ...doc.value, hp: doc.value.hp - input.amount }
  await sealchat.storage.set(key, next, { ifRevision: doc.revision })
  await sealchat.interop.publish('character.changed', { id: input.id, hp: next.hp })
  return next
})
sealchat.rpc.handle('character.seed', async (ctx, input) => sealchat.storage.set(input.key, input.value))
sealchat.rpc.handle('character.slow', async () => { await new Promise(resolve => setTimeout(resolve, 3000)); return 'late' })
sealchat.rpc.handle('character.nested', async () => { try { await sealchat.apps.call('demo.battle', 'attack', {}); return 'ok' } catch (e) { return e.code } })
sealchat.rpc.handle('character.badOutput', async () => ({ hp: 'not a number' }))
`

const interopBattleWorker = `
sealchat.rpc.handle('attack', async (ctx, input) => {
  const target = input.instanceId ? { appId: 'demo.character', instanceId: input.instanceId } : (input.binding ? { binding: input.binding } : 'demo.character')
  try {
    const app = await sealchat.apps.resolve(target)
    return { ok: true, instanceId: app.instanceId, result: await app.call(input.method || 'character.damage', input.params || {}, { requestId: input.requestId }) }
  } catch (e) { return { ok: false, code: e.code, details: e.details || null } }
})
sealchat.rpc.handle('self', async () => { try { await sealchat.apps.call({ appId: 'demo.battle' }, 'attack', {}); return 'ok' } catch (e) { return e.code } })
sealchat.rpc.handle('read', async (ctx, input) => {
  try { const app = await sealchat.apps.resolve({ appId: 'demo.character', instanceId: input.instanceId }); return { ok: true, value: await app.storage.get(input.key) } }
  catch (e) { return { ok: false, code: e.code } }
})
sealchat.rpc.handle('later', async (ctx, input) => {
  setTimeout(async () => {
    let code = 'ok'
    try { await sealchat.apps.call({ appId: 'demo.character', instanceId: input.instanceId }, 'character.get', { id: 'a' }) } catch (e) { code = e.code }
    await sealchat.storage.set('timer', code)
  }, 1)
  return 'scheduled'
})
sealchat.rpc.handle('peek', async (ctx, input) => sealchat.storage.get(input.key))
sealchat.interop.on('demo.character', 'character.changed', async (ctx, event) => {
  await sealchat.storage.set('lastChanged', { payload: event.payload, appId: event.appId, user: ctx.executionUser, kind: ctx.kind })
})
`

func interopCharacterManifest(m map[string]any) {
	m["backend"] = map[string]any{"entry": ChannelAppBackendEntry, "capabilities": []string{"storage.read", "storage.write", "permissions.read"}}
	m["interop"] = map[string]any{
		"apiVersion": "1.2.0",
		"exports": map[string]any{
			"rpc": map[string]any{
				"character.get": map[string]any{"access": "read", "description": "查询角色",
					"inputSchema": map[string]any{"type": "object", "required": []string{"id"}, "properties": map[string]any{"id": map[string]any{"type": "string"}}}},
				"character.tryWrite":  map[string]any{"access": "read"},
				"character.damage":    map[string]any{"access": "write", "description": "造成伤害"},
				"character.slow":      map[string]any{"access": "write"},
				"character.nested":    map[string]any{"access": "write"},
				"character.badOutput": map[string]any{"access": "read", "outputSchema": map[string]any{"type": "object", "properties": map[string]any{"hp": map[string]any{"type": "number"}}}},
			},
			"storage": []any{map[string]any{"prefix": "public/", "access": "read"}, map[string]any{"prefix": "shared/", "access": "readwrite"}},
			"events":  []string{"character.changed"},
		},
	}
}

func interopBattleManifest(m map[string]any) {
	m["backend"] = map[string]any{"entry": ChannelAppBackendEntry, "capabilities": []string{"storage.read", "storage.write"}}
	m["interop"] = map[string]any{
		"imports": map[string]any{
			"demo.character": map[string]any{
				"required": true, "apiVersion": "^1.0.0",
				"rpc":     []string{"character.get", "character.damage", "character.tryWrite", "character.slow", "character.nested", "character.badOutput"},
				"storage": []any{map[string]any{"prefix": "public/", "access": "read"}, map[string]any{"prefix": "shared/", "access": "readwrite"}},
				"events":  []string{"character.changed"},
			},
		},
	}
}

func interopInstallApp(t *testing.T, id, worker string, mutate func(map[string]any)) *WorldChannelAppDTO {
	t.Helper()
	entries := append(basicAppEntries(id), embedZipEntry{Name: ChannelAppBackendEntry, Body: []byte(worker)})
	entries[0].Body = channelAppTestManifest(id, mutate)
	app, err := ImportWorldChannelApp(t.Context(), "O", "W", ChannelAppImportSource{ZipPath: writeEmbedZip(t, entries)})
	if err != nil {
		t.Fatal(err)
	}
	return interopApprove(t, app.ID, nil)
}

// interopApprove approves every requested capability except the ones in drop.
func interopApprove(t *testing.T, worldAppID string, drop []string) *WorldChannelAppDTO {
	t.Helper()
	app, err := GetWorldChannelApp("O", "W", worldAppID)
	if err != nil {
		t.Fatal(err)
	}
	approved := []string{}
	for _, list := range [][]string{app.RequestedFrontendCapabilities, app.RequestedBackendCapabilities, app.RequestedInteropCapabilities} {
		for _, capability := range list {
			if !stringSetContains(drop, capability) && !stringSetContains(approved, capability) {
				approved = append(approved, capability)
			}
		}
	}
	enabled := true
	app, err = PatchWorldChannelApp("O", "W", worldAppID, WorldChannelAppPatch{Enabled: &enabled, ApprovedCapabilities: &approved})
	if err != nil {
		t.Fatal(err)
	}
	return app
}

type interopFixture struct {
	character, battle               *WorldChannelAppDTO
	charWorld, charC1, battleC1     *ChannelAppInstanceDTO
	notifier                        *recordingNotifier
	characterEntries, battleEntries []embedZipEntry
}

func setupInteropTest(t *testing.T) *interopFixture {
	t.Helper()
	_, notifier := startTestChannelAppRuntimes(t)
	channelAppFixture(t)
	// C4 is private: only O can read it.
	for _, row := range []any{
		&model.ChannelModel{StringPKBaseModel: model.StringPKBaseModel{ID: "C4"}, WorldID: "W", Name: "C4", PermType: "non-public", Status: "active"},
		&model.ChannelRoleModel{StringPKBaseModel: model.StringPKBaseModel{ID: "ch-C4-read"}, ChannelID: "C4"},
		&model.RolePermissionModel{RoleID: "ch-C4-read", PermissionID: pm.PermFuncChannelRead.ID()},
		&model.RolePermissionModel{RoleID: "ch-C4-read", PermissionID: pm.PermFuncChannelTextSend.ID()},
		&model.UserRoleMappingModel{RoleType: "channel", UserID: "O", RoleID: "ch-C4-read"},
	} {
		if err := model.GetDB().Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	pm.Init()
	f := &interopFixture{notifier: notifier}
	f.character = interopInstallApp(t, "demo.character", interopCharacterWorker, interopCharacterManifest)
	f.battle = interopInstallApp(t, "demo.battle", interopBattleWorker, interopBattleManifest)
	var err error
	if f.charWorld, err = CreateChannelAppInstance("O", "W", f.character.ID, ChannelAppInstanceRequest{Scope: model.ChannelAppScopeWorld, Name: "第一小队"}); err != nil {
		t.Fatal(err)
	}
	if f.battleC1, err = CreateChannelAppInstance("M1", "W", f.battle.ID, ChannelAppInstanceRequest{Scope: model.ChannelAppScopeChannel, ChannelID: "C1", Name: "战斗"}); err != nil {
		t.Fatal(err)
	}
	f.seed(t, f.charWorld.ID, "public/characters/a", `{"owner":"M1","hp":20}`)
	f.seed(t, f.charWorld.ID, "public/characters/b", `{"owner":"O","hp":30}`)
	f.seed(t, f.charWorld.ID, "private/secret", `{"pin":1234}`)
	f.seed(t, f.charWorld.ID, "shared/note", `{"text":"hi"}`)
	return f
}

func (f *interopFixture) seed(t *testing.T, instanceID, key, value string) {
	t.Helper()
	input, _ := json.Marshal(map[string]any{"key": key, "value": json.RawMessage(value)})
	request := foregroundCall(instanceID, "O", "C1", "character.seed", string(input))
	if _, err := InvokeChannelApp(context.Background(), request); err != nil {
		t.Fatalf("seed %s: %v", key, err)
	}
}

// battleCall runs a battle RPC as user from the battle instance in C1.
func (f *interopFixture) battleCall(t *testing.T, user, method, input string) map[string]any {
	t.Helper()
	raw, err := InvokeChannelApp(context.Background(), foregroundCall(f.battleC1.ID, user, "C1", method, input))
	if err != nil {
		t.Fatalf("battle %s as %s: %v", method, user, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		var text string
		_ = json.Unmarshal(raw, &text)
		return map[string]any{"value": text}
	}
	return out
}

func (f *interopFixture) appCaller(t *testing.T, user string) *ChannelAppInteropCaller {
	t.Helper()
	source, err := ResolveChannelAppInstance(f.battleC1.ID)
	if err != nil {
		t.Fatal(err)
	}
	return &ChannelAppInteropCaller{Type: ChannelAppInteropCallerApp, Origin: "frontend", UserID: user, WorldID: "W", ChannelID: "C1", Source: source}
}

func mcpCaller(user string, scopes ChannelAppInteropScopes) *ChannelAppInteropCaller {
	return &ChannelAppInteropCaller{Type: ChannelAppInteropCallerMCP, Origin: "mcp", UserID: user, WorldID: "W", Scopes: &scopes}
}

var allInteropScopes = ChannelAppInteropScopes{InvokeRead: true, InvokeWrite: true, StorageRead: true, StorageWrite: true}

func interopCode(err error) string {
	var scopeErr *ChannelAppInteropScopeError
	if errors.As(err, &scopeErr) {
		return "SCOPE:" + scopeErr.Scope
	}
	return channelAppCode(err)
}

func TestChannelAppInteropManifestRules(t *testing.T) {
	base := func(mutate func(map[string]any)) []byte {
		return channelAppTestManifest("demo.x", func(m map[string]any) {
			m["backend"] = map[string]any{"entry": ChannelAppBackendEntry}
			mutate(m)
		})
	}
	invalid := map[string]func(map[string]any){
		"exports without apiVersion": func(m map[string]any) {
			m["interop"] = map[string]any{"exports": map[string]any{"events": []string{"a"}}}
		},
		"bad version": func(m map[string]any) { m["interop"] = map[string]any{"apiVersion": "1.0"} },
		"prerelease":  func(m map[string]any) { m["interop"] = map[string]any{"apiVersion": "1.0.0-beta"} },
		"bad access": func(m map[string]any) {
			m["interop"] = map[string]any{"apiVersion": "1.0.0", "exports": map[string]any{"rpc": map[string]any{"m": map[string]any{"access": "admin"}}}}
		},
		"empty prefix": func(m map[string]any) {
			m["interop"] = map[string]any{"apiVersion": "1.0.0", "exports": map[string]any{"storage": []any{map[string]any{"prefix": "", "access": "read"}}}}
		},
		"wildcard prefix": func(m map[string]any) {
			m["interop"] = map[string]any{"apiVersion": "1.0.0", "exports": map[string]any{"storage": []any{map[string]any{"prefix": "pub%/", "access": "read"}}}}
		},
		"prefix without slash": func(m map[string]any) {
			m["interop"] = map[string]any{"apiVersion": "1.0.0", "exports": map[string]any{"storage": []any{map[string]any{"prefix": "public", "access": "read"}}}}
		},
		"reserved prefix": func(m map[string]any) {
			m["interop"] = map[string]any{"apiVersion": "1.0.0", "exports": map[string]any{"storage": []any{map[string]any{"prefix": "scstate:/", "access": "read"}}}}
		},
		"schema ref": func(m map[string]any) {
			m["interop"] = map[string]any{"apiVersion": "1.0.0", "exports": map[string]any{"rpc": map[string]any{"m": map[string]any{"access": "read", "inputSchema": map[string]any{"$ref": "https://example.com/s.json"}}}}}
		},
		"schema unknown keyword": func(m map[string]any) {
			m["interop"] = map[string]any{"apiVersion": "1.0.0", "exports": map[string]any{"rpc": map[string]any{"m": map[string]any{"access": "read", "inputSchema": map[string]any{"type": "object", "x-magic": true}}}}}
		},
		"self import": func(m map[string]any) {
			m["interop"] = map[string]any{"imports": map[string]any{"demo.x": map[string]any{"rpc": []string{"a"}}}}
		},
		"empty import": func(m map[string]any) {
			m["interop"] = map[string]any{"imports": map[string]any{"demo.y": map[string]any{"required": true}}}
		},
		"bad range": func(m map[string]any) {
			m["interop"] = map[string]any{"imports": map[string]any{"demo.y": map[string]any{"apiVersion": ">=1.0.0", "rpc": []string{"a"}}}}
		},
		"unknown field": func(m map[string]any) {
			m["interop"] = map[string]any{"imports": map[string]any{"demo.y": map[string]any{"rpc": []string{"a"}, "admin": true}}}
		},
	}
	for name, mutate := range invalid {
		if _, _, err := parseChannelAppManifest(base(mutate)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	deep := map[string]any{"type": "object"}
	for i := 0; i < 8; i++ {
		deep = map[string]any{"type": "object", "properties": map[string]any{"x": deep}}
	}
	if _, _, err := parseChannelAppManifest(base(func(m map[string]any) {
		m["interop"] = map[string]any{"apiVersion": "1.0.0", "exports": map[string]any{"rpc": map[string]any{"m": map[string]any{"access": "read", "inputSchema": deep}}}}
	})); err == nil {
		t.Error("deep schema accepted")
	}
	manifest, _, err := parseChannelAppManifest(channelAppTestManifest("demo.character", interopCharacterManifest))
	if err != nil {
		t.Fatal(err)
	}
	caps := channelAppInteropCapabilities(manifest)
	for _, want := range []string{"export:rpc.read/character.get", "export:rpc.write/character.damage", "export:storage.read/shared/", "export:storage.write/shared/", "export:events/character.changed"} {
		if !stringSetContains(caps, want) {
			t.Fatalf("missing capability %s in %v", want, caps)
		}
	}
	if stringSetContains(caps, "export:storage.write/public/") {
		t.Fatal("read-only prefix produced a write capability")
	}
	for _, tc := range []struct {
		rng, version string
		ok           bool
	}{
		{"", "1.0.0", true}, {"", "", true}, {"1.2.0", "1.2.0", true}, {"1.2.0", "1.2.1", false},
		{"^1.0.0", "1.9.3", true}, {"^1.2.0", "1.1.9", false}, {"^1.0.0", "2.0.0", false}, {"^0.3.0", "0.3.9", true}, {"^0.3.0", "0.4.0", false},
		{"^0.0.3", "0.0.4", false}, {"~1.2.0", "1.2.7", true}, {"~1.2.0", "1.3.0", false}, {"^1.0.0", "", false},
	} {
		if got := ChannelAppInteropVersionSatisfies(tc.rng, tc.version); got != tc.ok {
			t.Errorf("%q satisfies %q = %v", tc.version, tc.rng, got)
		}
	}
}

func TestChannelAppInteropRegistrationsMustMatchManifest(t *testing.T) {
	missing := append(basicAppEntries("demo.character"), embedZipEntry{Name: ChannelAppBackendEntry, Body: []byte(`sealchat.rpc.handle('character.get', () => 1)`)})
	missing[0].Body = channelAppTestManifest("demo.character", interopCharacterManifest)
	expectEmbedPackageError(t, missing, "未注册该 RPC")
	undeclared := append(basicAppEntries("demo.y"), embedZipEntry{Name: ChannelAppBackendEntry, Body: []byte(`sealchat.interop.on('demo.z', 'x', () => {})`)})
	undeclared[0].Body = channelAppTestManifest("demo.y", func(m map[string]any) { m["backend"] = map[string]any{"entry": ChannelAppBackendEntry} })
	expectEmbedPackageError(t, undeclared, "interop.imports")
}

func TestChannelAppInteropResolveRules(t *testing.T) {
	f := setupInteropTest(t)
	ctx := context.Background()
	handle, err := ResolveChannelAppInterop(ctx, f.appCaller(t, "M1"), ChannelAppInteropTarget{AppID: "demo.character"})
	if err != nil || handle.InstanceID != f.charWorld.ID || handle.ResolvedBy != "unique" || handle.APIVersion == nil || *handle.APIVersion != "1.2.0" {
		t.Fatalf("unique resolve: %+v %v", handle, err)
	}
	// A second instance in C4 is invisible to M1 (private channel) but makes O's view ambiguous.
	charC4, err := CreateChannelAppInstance("O", "W", f.character.ID, ChannelAppInstanceRequest{Scope: model.ChannelAppScopeChannel, ChannelID: "C4", Name: "第二小队"})
	if err != nil {
		t.Fatal(err)
	}
	if handle, err = ResolveChannelAppInterop(ctx, f.appCaller(t, "M1"), ChannelAppInteropTarget{AppID: "demo.character"}); err != nil || handle.InstanceID != f.charWorld.ID {
		t.Fatalf("M1 must still see one candidate: %+v %v", handle, err)
	}
	_, err = ResolveChannelAppInterop(ctx, f.appCaller(t, "O"), ChannelAppInteropTarget{AppID: "demo.character"})
	var typed *channelapp.Error
	if !errors.As(err, &typed) || typed.Code != channelapp.CodeAppAmbiguous {
		t.Fatalf("expected ambiguity: %v", err)
	}
	if candidates := typed.Details.(map[string]any)["candidates"].([]ChannelAppInteropCandidate); len(candidates) != 2 {
		t.Fatalf("candidates: %+v", candidates)
	}
	if _, err := ResolveChannelAppInterop(ctx, f.appCaller(t, "M1"), ChannelAppInteropTarget{AppID: "demo.character", InstanceID: charC4.ID}); interopCode(err) != channelapp.CodeInstanceNotFound {
		t.Fatalf("private instance must not be addressable by M1: %v", err)
	}
	if handle, err = ResolveChannelAppInterop(ctx, f.appCaller(t, "O"), ChannelAppInteropTarget{AppID: "demo.character", InstanceID: charC4.ID}); err != nil || handle.InstanceID != charC4.ID || handle.ChannelID == nil || *handle.ChannelID != "C4" {
		t.Fatalf("explicit instance: %+v %v", handle, err)
	}
	if handle, err = ResolveChannelAppInterop(ctx, f.appCaller(t, "O"), ChannelAppInteropTarget{AppID: "demo.character", Scope: "world"}); err != nil || handle.InstanceID != f.charWorld.ID {
		t.Fatalf("scope filter: %+v %v", handle, err)
	}
	if _, err := ResolveChannelAppInterop(ctx, mcpCaller("O", allInteropScopes), ChannelAppInteropTarget{AppID: "demo.character", InstanceID: f.battleC1.ID}); interopCode(err) != channelapp.CodeInstanceMismatch {
		t.Fatalf("instance of another app: %v", err)
	}
	if _, err := ResolveChannelAppInterop(ctx, mcpCaller("O", allInteropScopes), ChannelAppInteropTarget{AppID: "demo.missing"}); interopCode(err) != channelapp.CodeAppNotFound {
		t.Fatalf("unknown app: %v", err)
	}
	// Same appId installed in another world is never reachable.
	other := &model.WorldChannelAppModel{WorldID: "W2", AppID: "demo.other"}
	other.Init()
	_ = model.GetDB().Create(other).Error
	if _, err := ResolveChannelAppInterop(ctx, mcpCaller("O", allInteropScopes), ChannelAppInteropTarget{AppID: "demo.other"}); interopCode(err) != channelapp.CodeAppNotFound {
		t.Fatalf("other world app: %v", err)
	}
	if _, err := ResolveChannelAppInterop(ctx, mcpCaller("X", allInteropScopes), ChannelAppInteropTarget{AppID: "demo.character"}); interopCode(err) != channelapp.CodePermissionDenied {
		t.Fatalf("outsider: %v", err)
	}
	// The source app only reaches apps it imports.
	if _, err := ResolveChannelAppInterop(ctx, f.appCaller(t, "M1"), ChannelAppInteropTarget{AppID: "demo.battle"}); interopCode(err) != channelapp.CodeCapabilityDenied {
		t.Fatalf("not imported: %v", err)
	}
	disabled := false
	if _, err := PatchWorldChannelApp("O", "W", f.character.ID, WorldChannelAppPatch{Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveChannelAppInterop(ctx, mcpCaller("O", allInteropScopes), ChannelAppInteropTarget{AppID: "demo.character"}); interopCode(err) != channelapp.CodeAppDisabled {
		t.Fatalf("disabled app: %v", err)
	}
	if out := f.battleCall(t, "M1", "attack", `{"method":"character.get","params":{"id":"a"}}`); out["code"] != channelapp.CodeAppDisabled {
		t.Fatalf("disabled target from runtime: %v", out)
	}
	list, err := ListChannelAppInterop(ctx, f.appCaller(t, "M1"), "")
	if err != nil || len(list) != 1 || list[0].Status != ChannelAppInteropStatusDisabled || list[0].Required == nil || !*list[0].Required {
		t.Fatalf("dependency list: %+v %v", list, err)
	}
}

func TestChannelAppInteropInvokeAuthorization(t *testing.T) {
	f := setupInteropTest(t)
	ctx := context.Background()
	out := f.battleCall(t, "M1", "attack", `{"method":"character.get","params":{"id":"a"}}`)
	result, _ := out["result"].(map[string]any)
	caller, _ := result["caller"].(map[string]any)
	if out["ok"] != true || result["user"] != "M1" || result["kind"] != "delegated" || result["readOnly"] != true || result["channelId"] != "C1" ||
		caller["appId"] != "demo.battle" || caller["instanceId"] != f.battleC1.ID || caller["type"] != "app" || result["canSend"] != true {
		t.Fatalf("delegated get: %v", out)
	}
	if out = f.battleCall(t, "M1", "attack", `{"method":"character.get","params":{}}`); out["code"] != channelapp.CodeInvalidParams {
		t.Fatalf("input schema: %v", out)
	}
	if out = f.battleCall(t, "M1", "attack", `{"method":"character.badOutput"}`); out["code"] != channelapp.CodeAppError {
		t.Fatalf("output schema: %v", out)
	}
	if out = f.battleCall(t, "M1", "attack", `{"method":"character.tryWrite"}`); out["ok"] != true || out["result"] != channelapp.CodeReadOnly {
		t.Fatalf("read-only rpc wrote: %v", out)
	}
	if out = f.battleCall(t, "M1", "attack", `{"method":"character.seed","params":{"key":"public/x","value":1}}`); out["code"] != channelapp.CodeAppMethodNotExported {
		t.Fatalf("unexported method: %v", out)
	}
	if out = f.battleCall(t, "M1", "attack", `{"method":"character.nested"}`); out["result"] != channelapp.CodeCallDepthExceeded {
		t.Fatalf("nested delegation: %v", out)
	}
	if out = f.battleCall(t, "M1", "self", `{}`); out["value"] != channelapp.CodeCapabilityDenied && out["value"] != channelapp.CodeCallCycleDetected {
		t.Fatalf("self call: %v", out)
	}
	// M1 damages their own character; the target's own business rule
	// rejects damaging O's character.
	if out = f.battleCall(t, "M1", "attack", `{"params":{"id":"a","amount":5}}`); out["ok"] != true || out["result"].(map[string]any)["hp"] != float64(15) {
		t.Fatalf("damage own: %v", out)
	}
	if !f.notifier.has("storage:" + f.charWorld.ID + ":set:public/characters/a") {
		t.Fatal("target storage notification missing")
	}
	if out = f.battleCall(t, "M1", "attack", `{"params":{"id":"b","amount":5}}`); out["code"] != channelapp.CodePermissionDenied || out["details"].(map[string]any)["owner"] != "O" {
		t.Fatalf("business permission: %v", out)
	}
	// M2 cannot send in C1: no write delegation, reads still work.
	if out = f.battleCall(t, "M2", "attack", `{"params":{"id":"a","amount":1}}`); out["code"] != channelapp.CodePermissionDenied {
		t.Fatalf("write without send permission: %v", out)
	}
	// MCP: read scope cannot run a write method; write scope can.
	readOnly := mcpCaller("O", ChannelAppInteropScopes{InvokeRead: true, StorageRead: true})
	if _, err := InvokeChannelAppInterop(ctx, readOnly, ChannelAppInteropTarget{AppID: "demo.character"}, "character.damage", json.RawMessage(`{"id":"b","amount":1}`), ""); interopCode(err) != "SCOPE:channel_app:invoke:write" {
		t.Fatalf("read-only MCP write: %v", err)
	}
	raw, err := InvokeChannelAppInterop(ctx, readOnly, ChannelAppInteropTarget{AppID: "demo.character"}, "character.get", json.RawMessage(`{"id":"b"}`), "")
	if err != nil || !strings.Contains(string(raw), `"caller":{"type":"mcp","appId":null,"instanceId":null,"channelId":null}`) || !strings.Contains(string(raw), `"user":"O"`) {
		t.Fatalf("MCP read: %s %v", raw, err)
	}
	if raw, err = InvokeChannelAppInterop(ctx, mcpCaller("O", allInteropScopes), ChannelAppInteropTarget{AppID: "demo.character"}, "character.damage", json.RawMessage(`{"id":"b","amount":2}`), ""); err != nil || !strings.Contains(string(raw), `"hp":28`) {
		t.Fatalf("MCP write: %s %v", raw, err)
	}
	// Revoking the source import or the target export stops the call.
	interopApprove(t, f.battle.ID, []string{"import:demo.character/rpc/character.get"})
	if out = f.battleCall(t, "M1", "attack", `{"method":"character.get","params":{"id":"a"}}`); out["code"] != channelapp.CodeCapabilityDenied || out["details"].(map[string]any)["side"] != "source" {
		t.Fatalf("revoked import: %v", out)
	}
	interopApprove(t, f.battle.ID, nil)
	interopApprove(t, f.character.ID, []string{"export:rpc.read/character.get"})
	if out = f.battleCall(t, "M1", "attack", `{"method":"character.get","params":{"id":"a"}}`); out["code"] != channelapp.CodeCapabilityDenied || out["details"].(map[string]any)["side"] != "target" {
		t.Fatalf("revoked export: %v", out)
	}
	interopApprove(t, f.character.ID, nil)
	// Timers have no user and cannot delegate.
	f.battleCall(t, "M1", "later", `{"instanceId":"`+f.charWorld.ID+`"}`)
	waitForChannelApp(t, func() bool {
		raw, err := InvokeChannelApp(ctx, foregroundCall(f.battleC1.ID, "M1", "C1", "peek", `{"key":"timer"}`))
		return err == nil && strings.Contains(string(raw), channelapp.CodeUserContextRequired)
	})
	// Background interop handler ran without a user.
	waitForChannelApp(t, func() bool {
		raw, err := InvokeChannelApp(ctx, foregroundCall(f.battleC1.ID, "M1", "C1", "peek", `{"key":"lastChanged"}`))
		return err == nil && strings.Contains(string(raw), `"user":null`) && strings.Contains(string(raw), `"kind":"background"`) && strings.Contains(string(raw), `"appId":"demo.character"`)
	})
}

func TestChannelAppInteropCrossChannelAndCancellation(t *testing.T) {
	f := setupInteropTest(t)
	ctx := context.Background()
	// M1 manages C1 but not C2; a channel instance in C2 gets C2 permissions.
	charC2, err := CreateChannelAppInstance("O", "W", f.character.ID, ChannelAppInstanceRequest{Scope: model.ChannelAppScopeChannel, ChannelID: "C2", Name: "C2"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := InvokeChannelApp(ctx, foregroundCall(f.battleC1.ID, "M1", "C1", "attack", `{"instanceId":"`+charC2.ID+`","method":"character.get","params":{"id":"a"}}`))
	if err != nil || !strings.Contains(string(raw), `"channelId":"C2"`) {
		t.Fatalf("cross-channel call: %s %v", raw, err)
	}
	// Caller cancellation ends the delegated execution on the target.
	callCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = InvokeChannelAppInterop(callCtx, mcpCaller("O", allInteropScopes), ChannelAppInteropTarget{InstanceID: f.charWorld.ID}, "character.slow", nil, "")
	if err == nil || time.Since(started) > 2*time.Second {
		t.Fatalf("slow call: %v after %s", err, time.Since(started))
	}
	// Two users in parallel keep their own identities.
	var wg sync.WaitGroup
	results := make([]string, 2)
	for index, user := range []string{"M1", "O"} {
		wg.Add(1)
		go func(index int, user string) {
			defer wg.Done()
			raw, err := InvokeChannelAppInterop(ctx, mcpCaller(user, allInteropScopes), ChannelAppInteropTarget{InstanceID: f.charWorld.ID}, "character.get", json.RawMessage(`{"id":"a"}`), "")
			if err == nil {
				var out map[string]any
				_ = json.Unmarshal(raw, &out)
				results[index], _ = out["user"].(string)
			}
		}(index, user)
	}
	wg.Wait()
	if results[0] != "M1" || results[1] != "O" {
		t.Fatalf("identities: %v", results)
	}
}

func TestChannelAppInteropStorage(t *testing.T) {
	f := setupInteropTest(t)
	ctx := context.Background()
	target := ChannelAppInteropTarget{AppID: "demo.character"}
	c := f.appCaller(t, "M1")
	item, err := GetChannelAppInteropStorage(ctx, c, target, "public/characters/a")
	if err != nil || item == nil || item.Revision == 0 {
		t.Fatalf("public get: %+v %v", item, err)
	}
	for _, key := range []string{"private/secret", "", "Public/characters/a", "scstate:1:C1:x", "public"} {
		if _, err := GetChannelAppInteropStorage(ctx, c, target, key); interopCode(err) != channelapp.CodeAppStorageDenied {
			t.Fatalf("key %q: %v", key, err)
		}
	}
	for _, prefix := range []string{"", "pub", "%", "public%", "private/"} {
		if _, err := ListChannelAppInteropStorage(ctx, c, target, prefix, "", 10); interopCode(err) != channelapp.CodeAppStorageDenied {
			t.Fatalf("list prefix %q: %v", prefix, err)
		}
	}
	f.seed(t, f.charWorld.ID, "public/characters/c", `{"owner":"O","hp":1}`)
	f.seed(t, f.charWorld.ID, "public/characters_x", `{"owner":"O","hp":1}`)
	page, err := ListChannelAppInteropStorage(ctx, c, target, "public/characters/", "", 2)
	if err != nil || len(page.Items) != 2 || page.Cursor == "" {
		t.Fatalf("first page: %+v %v", page, err)
	}
	next, err := ListChannelAppInteropStorage(ctx, c, target, "public/characters/", page.Cursor, 2)
	if err != nil || len(next.Items) != 1 || next.Items[0].Key != "public/characters/c" || next.Cursor != "" {
		t.Fatalf("second page: %+v %v", next, err)
	}
	if _, err := ListChannelAppInteropStorage(ctx, c, target, "public/", page.Cursor, 2); interopCode(err) != channelapp.CodeInvalidParams {
		t.Fatalf("cursor reused for another prefix: %v", err)
	}
	if _, err := ListChannelAppInteropStorage(ctx, mcpCaller("M1", allInteropScopes), target, "public/characters/", page.Cursor, 2); interopCode(err) != channelapp.CodeInvalidParams {
		t.Fatalf("cursor reused by another caller: %v", err)
	}
	if _, err := ListChannelAppInteropStorage(ctx, c, target, "public/characters/", page.Cursor+"x", 2); interopCode(err) != channelapp.CodeInvalidParams {
		t.Fatalf("tampered cursor: %v", err)
	}
	// Writes: only shared/, only conditional.
	zero := uint64(0)
	if _, err := MutateChannelAppInteropStorage(ctx, c, target, ChannelAppInteropStorageWrite{Key: "public/characters/a", Value: json.RawMessage(`1`), IfRevision: &zero}); interopCode(err) != channelapp.CodeAppStorageDenied {
		t.Fatalf("write to read prefix: %v", err)
	}
	if _, err := MutateChannelAppInteropStorage(ctx, c, target, ChannelAppInteropStorageWrite{Key: "shared/new", Value: json.RawMessage(`1`)}); interopCode(err) != channelapp.CodeInvalidParams {
		t.Fatalf("unconditional write: %v", err)
	}
	raw, err := MutateChannelAppInteropStorage(ctx, c, target, ChannelAppInteropStorageWrite{Key: "shared/new", Value: json.RawMessage(`{"v":1}`), IfRevision: &zero})
	if err != nil || !strings.Contains(string(raw), `"revision":1`) {
		t.Fatalf("create: %s %v", raw, err)
	}
	if _, err := MutateChannelAppInteropStorage(ctx, c, target, ChannelAppInteropStorageWrite{Key: "shared/new", Value: json.RawMessage(`{"v":2}`), IfRevision: &zero}); interopCode(err) != channelapp.CodeRevisionConflict {
		t.Fatalf("create conflict: %v", err)
	}
	// Concurrent CAS: exactly one writer wins.
	one := uint64(1)
	var wins, conflicts int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := MutateChannelAppInteropStorage(ctx, f.appCaller(t, "M1"), target, ChannelAppInteropStorageWrite{Key: "shared/new", Value: json.RawMessage(`{"v":3}`), IfRevision: &one})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				wins++
			} else if interopCode(err) == channelapp.CodeRevisionConflict {
				conflicts++
			}
		}(i)
	}
	wg.Wait()
	if wins != 1 || conflicts != 3 {
		t.Fatalf("CAS wins=%d conflicts=%d", wins, conflicts)
	}
	if !f.notifier.has("storage:" + f.charWorld.ID + ":set:shared/new") {
		t.Fatal("storage notification missing")
	}
	two := uint64(2)
	if raw, err = MutateChannelAppInteropStorage(ctx, c, target, ChannelAppInteropStorageWrite{Key: "shared/new", Delete: true, IfRevision: &two}); err != nil || !strings.Contains(string(raw), `"deleted":true`) {
		t.Fatalf("delete: %s %v", raw, err)
	}
	// M2 cannot write (no send permission in C1); MCP storage scopes apply.
	if _, err := MutateChannelAppInteropStorage(ctx, f.appCaller(t, "M2"), target, ChannelAppInteropStorageWrite{Key: "shared/m2", Value: json.RawMessage(`1`), IfRevision: &zero}); interopCode(err) != channelapp.CodePermissionDenied {
		t.Fatalf("M2 write: %v", err)
	}
	if _, err := MutateChannelAppInteropStorage(ctx, mcpCaller("O", ChannelAppInteropScopes{StorageRead: true}), target, ChannelAppInteropStorageWrite{Key: "shared/x", Value: json.RawMessage(`1`), IfRevision: &zero}); interopCode(err) != "SCOPE:channel_app:storage:write" {
		t.Fatalf("MCP read scope write: %v", err)
	}
	if _, err := GetChannelAppInteropStorage(ctx, mcpCaller("O", ChannelAppInteropScopes{InvokeRead: true}), target, "public/characters/a"); interopCode(err) != "SCOPE:channel_app:storage:read" {
		t.Fatalf("MCP without storage scope: %v", err)
	}
	// Backend storage access through the handle.
	if out := f.battleCall(t, "M1", "read", `{"instanceId":"`+f.charWorld.ID+`","key":"private/secret"}`); out["code"] != channelapp.CodeAppStorageDenied {
		t.Fatalf("backend private read: %v", out)
	}
}

func TestChannelAppInteropIdempotency(t *testing.T) {
	f := setupInteropTest(t)
	ctx := context.Background()
	c := mcpCaller("M1", allInteropScopes)
	target := ChannelAppInteropTarget{InstanceID: f.charWorld.ID}
	first, err := InvokeChannelAppInterop(ctx, c, target, "character.damage", json.RawMessage(`{"id":"a","amount":3}`), "req-1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := InvokeChannelAppInterop(ctx, c, target, "character.damage", json.RawMessage(`{ "id": "a", "amount": 3 }`), "req-1")
	if err != nil || string(first) != string(second) {
		t.Fatalf("replay: %s vs %s %v", first, second, err)
	}
	item, _ := GetChannelAppInteropStorage(ctx, c, ChannelAppInteropTarget{InstanceID: f.charWorld.ID}, "public/characters/a")
	if !strings.Contains(string(item.Value), `"hp":17`) {
		t.Fatalf("write executed twice: %s", item.Value)
	}
	if _, err := InvokeChannelAppInterop(ctx, c, target, "character.damage", json.RawMessage(`{"id":"a","amount":4}`), "req-1"); interopCode(err) != channelapp.CodeIdempotencyConflict {
		t.Fatalf("same requestId different params: %v", err)
	}
	// A failed business call is a definite outcome and is replayed.
	if _, err := InvokeChannelAppInterop(ctx, c, target, "character.damage", json.RawMessage(`{"id":"b","amount":1}`), "req-2"); interopCode(err) != channelapp.CodePermissionDenied {
		t.Fatalf("business failure: %v", err)
	}
	if _, err := InvokeChannelAppInterop(ctx, c, target, "character.damage", json.RawMessage(`{"id":"b","amount":1}`), "req-2"); interopCode(err) != channelapp.CodePermissionDenied {
		t.Fatalf("business failure replay: %v", err)
	}
	// A call whose outcome is unknown is never re-run.
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := InvokeChannelAppInterop(short, mcpCaller("O", allInteropScopes), target, "character.slow", nil, "req-3"); interopCode(err) != channelapp.CodeResultUnknown {
		t.Fatalf("timeout: %v", err)
	}
	if _, err := InvokeChannelAppInterop(ctx, mcpCaller("O", allInteropScopes), target, "character.slow", nil, "req-3"); interopCode(err) != channelapp.CodeResultUnknown {
		t.Fatalf("unknown replay: %v", err)
	}
	if _, err := InvokeChannelAppInterop(ctx, c, target, "character.damage", json.RawMessage(`{"id":"a","amount":1}`), "bad id with spaces"); interopCode(err) != channelapp.CodeInvalidParams {
		t.Fatalf("invalid requestId: %v", err)
	}
}

func TestInteropIsolation(t *testing.T) {
	f := setupInteropTest(t)
	c := f.appCaller(t, "M1")
	res, err := resolveChannelAppInterop(c, ChannelAppInteropTarget{InstanceID: f.charWorld.ID, ChannelID: "C1"})
	if err != nil {
		t.Fatal(err)
	}
	key := func() string { return interopIdemKey(c, res, "call", "character.damage", "req") }
	before := key()
	res.ExecChannelID = "C2"
	if key() == before {
		t.Error("idempotency result shared across execution channels")
	}
	if c.callerKey() == f.appCaller(t, "O").callerKey() {
		t.Error("storage cursor shared across users")
	}
	var first *interopIdemEntry
	_, err = interopIdempotent(t.Context(), before, "same", func() (json.RawMessage, error) {
		channelAppInteropIdem.Lock()
		first = channelAppInteropIdem.items[before]
		channelAppInteropIdem.Unlock()
		return nil, channelapp.NewError(channelapp.CodeRuntimeBusy, "busy")
	})
	if err == nil || first == nil || first.err == nil || first.err.Code != channelapp.CodeRuntimeBusy {
		t.Error("waiters did not receive the pre-dispatch error")
	}
}

func TestChannelAppInteropBindings(t *testing.T) {
	f := setupInteropTest(t)
	ctx := context.Background()
	charC1, err := CreateChannelAppInstance("O", "W", f.character.ID, ChannelAppInstanceRequest{Scope: model.ChannelAppScopeChannel, ChannelID: "C1", Name: "第二小队"})
	if err != nil {
		t.Fatal(err)
	}
	if out := f.battleCall(t, "M1", "attack", `{"method":"character.get","params":{"id":"a"}}`); out["code"] != channelapp.CodeAppAmbiguous {
		t.Fatalf("ambiguous before binding: %v", out)
	}
	// M2 (not a manager of C1) can only bind personally.
	if _, err := SetChannelAppInteropBinding(ctx, f.appCaller(t, "M2"), "character", ChannelAppInteropTarget{AppID: "demo.character", InstanceID: charC1.ID}, ChannelAppInteropBindingInstance); interopCode(err) != channelapp.CodePermissionDenied {
		t.Fatalf("M2 instance binding: %v", err)
	}
	if _, err := SetChannelAppInteropBinding(ctx, f.appCaller(t, "M1"), "character", ChannelAppInteropTarget{AppID: "demo.character", InstanceID: f.charWorld.ID}, ChannelAppInteropBindingInstance); err != nil {
		t.Fatal(err)
	}
	if _, err := SetChannelAppInteropBinding(ctx, f.appCaller(t, "M2"), "character", ChannelAppInteropTarget{AppID: "demo.character", InstanceID: charC1.ID}, ChannelAppInteropBindingPersonal); err != nil {
		t.Fatal(err)
	}
	m1, err := ResolveChannelAppInterop(ctx, f.appCaller(t, "M1"), ChannelAppInteropTarget{Binding: "character"})
	if err != nil || m1.InstanceID != f.charWorld.ID || m1.ResolvedBy != "binding:instance" {
		t.Fatalf("M1 instance binding: %+v %v", m1, err)
	}
	m2, err := ResolveChannelAppInterop(ctx, f.appCaller(t, "M2"), ChannelAppInteropTarget{Binding: "character"})
	if err != nil || m2.InstanceID != charC1.ID || m2.ResolvedBy != "binding:personal" {
		t.Fatalf("M2 personal binding wins: %+v %v", m2, err)
	}
	// An explicit instance always wins over bindings; resolve without a
	// binding stays ambiguous (no implicit choice from history).
	if h, err := ResolveChannelAppInterop(ctx, f.appCaller(t, "M2"), ChannelAppInteropTarget{Binding: "character", InstanceID: f.charWorld.ID}); err != nil || h.InstanceID != f.charWorld.ID {
		t.Fatalf("explicit instance over binding: %+v %v", h, err)
	}
	if _, err := ResolveChannelAppInterop(ctx, f.appCaller(t, "M2"), ChannelAppInteropTarget{AppID: "demo.character"}); interopCode(err) != channelapp.CodeAppAmbiguous {
		t.Fatalf("no implicit choice: %v", err)
	}
	bindings, err := ListChannelAppInteropBindings(ctx, f.appCaller(t, "M2"))
	if err != nil || len(bindings) != 2 {
		t.Fatalf("M2 sees instance + own bindings: %+v %v", bindings, err)
	}
	if list, _ := ListChannelAppInteropBindings(ctx, f.appCaller(t, "M1")); len(list) != 1 {
		t.Fatalf("M1 must not see M2's personal binding: %+v", list)
	}
	// Deleting the target makes the binding stale; a reinstall does not
	// silently re-bind.
	if _, err := DeleteChannelAppInstance("O", "W", f.character.ID, charC1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateChannelAppInstance("O", "W", f.character.ID, ChannelAppInstanceRequest{Scope: model.ChannelAppScopeChannel, ChannelID: "C1", Name: "第二小队"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveChannelAppInterop(ctx, f.appCaller(t, "M2"), ChannelAppInteropTarget{Binding: "character"}); interopCode(err) != channelapp.CodeAppBindingStale {
		t.Fatalf("stale binding: %v", err)
	}
	if out := f.battleCall(t, "M2", "attack", `{"binding":"character","method":"character.get","params":{"id":"a"}}`); out["code"] != channelapp.CodeAppBindingStale {
		t.Fatalf("stale binding via runtime: %v", out)
	}
	if deleted, err := DeleteChannelAppInteropBinding(ctx, f.appCaller(t, "M2"), "character", ChannelAppInteropBindingPersonal); err != nil || !deleted {
		t.Fatalf("delete personal binding: %v %v", deleted, err)
	}
	if h, err := ResolveChannelAppInterop(ctx, f.appCaller(t, "M2"), ChannelAppInteropTarget{Binding: "character"}); err != nil || h.InstanceID != f.charWorld.ID {
		t.Fatalf("falls back to instance binding: %+v %v", h, err)
	}
	// Deleting the source instance removes its bindings.
	if _, err := DeleteChannelAppInstance("M1", "W", f.battle.ID, f.battleC1.ID); err != nil {
		t.Fatal(err)
	}
	var count int64
	model.GetDB().Model(&model.ChannelAppInteropBindingModel{}).Where("source_instance_id = ?", f.battleC1.ID).Count(&count)
	if count != 0 {
		t.Fatalf("bindings left after source deletion: %d", count)
	}
}

type interopEventRecorder struct {
	recordingNotifier
	mu     sync.Mutex
	events []ChannelAppInteropEvent
}

func (n *interopEventRecorder) InteropEventPublished(event ChannelAppInteropEvent) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.events = append(n.events, event)
}

func TestChannelAppInteropEventsAndUpdates(t *testing.T) {
	f := setupInteropTest(t)
	ctx := context.Background()
	recorder := &interopEventRecorder{}
	SetChannelAppNotifier(recorder)
	sub, err := SubscribeChannelAppInteropEvent(ctx, f.appCaller(t, "M1"), ChannelAppInteropTarget{AppID: "demo.character"}, "character.changed")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SubscribeChannelAppInteropEvent(ctx, f.appCaller(t, "M1"), ChannelAppInteropTarget{AppID: "demo.character"}, "character.died"); interopCode(err) != channelapp.CodeAppEventDenied {
		t.Fatalf("unexported event: %v", err)
	}
	if _, err := SubscribeChannelAppInteropEvent(ctx, mcpCaller("O", allInteropScopes), ChannelAppInteropTarget{AppID: "demo.character"}, "character.changed"); interopCode(err) != channelapp.CodeNotSupported {
		t.Fatalf("MCP subscription: %v", err)
	}
	f.battleCall(t, "M1", "attack", `{"params":{"id":"a","amount":1}}`)
	recorder.mu.Lock()
	events := append([]ChannelAppInteropEvent(nil), recorder.events...)
	recorder.mu.Unlock()
	if len(events) != 1 || events[0].Topic != "character.changed" || events[0].InstanceID != f.charWorld.ID {
		t.Fatalf("published events: %+v", events)
	}
	if !ChannelAppInteropSubscriptionValid(sub, events[0]) {
		t.Fatal("valid subscription rejected")
	}
	other := events[0]
	other.InstanceID = "another"
	if ChannelAppInteropSubscriptionValid(sub, other) {
		t.Fatal("event of another instance delivered")
	}
	// Updating the target with a widened export: appId stays, the new
	// export is not approved automatically, and old subscriptions end.
	entries := append(basicAppEntries("demo.character"), embedZipEntry{Name: ChannelAppBackendEntry, Body: []byte(interopCharacterWorker + "\nsealchat.rpc.handle('character.kill', () => 'dead')")})
	entries[0].Body = channelAppTestManifest("demo.character", func(m map[string]any) {
		interopCharacterManifest(m)
		m["version"] = "1.1.0"
		m["interop"].(map[string]any)["exports"].(map[string]any)["rpc"].(map[string]any)["character.kill"] = map[string]any{"access": "write"}
		m["interop"].(map[string]any)["exports"].(map[string]any)["rpc"].(map[string]any)["character.get"] = map[string]any{"access": "write"}
	})
	updated, err := UpdateWorldChannelAppSource(t.Context(), "O", "W", f.character.ID, ChannelAppImportSource{ZipPath: writeEmbedZip(t, entries)})
	if err != nil {
		t.Fatal(err)
	}
	if updated.AppID != "demo.character" || stringSetContains(updated.ApprovedCapabilities, "export:rpc.write/character.kill") || stringSetContains(updated.ApprovedCapabilities, "export:rpc.write/character.get") {
		t.Fatalf("widened export auto-approved: %+v", updated.ApprovedCapabilities)
	}
	if out := f.battleCall(t, "M1", "attack", `{"method":"character.get","params":{"id":"a"}}`); out["code"] != channelapp.CodeCapabilityDenied {
		t.Fatalf("read→write export change must need approval: %v", out)
	}
	if ChannelAppInteropSubscriptionValid(sub, events[0]) {
		t.Fatal("subscription survived a target update")
	}
	if out := f.battleCall(t, "M1", "attack", `{"params":{"id":"a","amount":1}}`); out["ok"] != true {
		t.Fatalf("unchanged approved export keeps working: %v", out)
	}
	dto, err := GetWorldChannelApp("O", "W", f.battle.ID)
	if err != nil || dto.Interop == nil || len(dto.Interop.Dependencies) != 1 || dto.Interop.Dependencies[0].Status != ChannelAppInteropStatusUnauthorized {
		t.Fatalf("dependency status after target change: %+v %v", dto.Interop, err)
	}
}
