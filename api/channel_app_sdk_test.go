package api

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/service"
	"sealchat/utils"

	"github.com/gofiber/fiber/v2"
)

func scopedSDKFixture(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	model.DBInit(&utils.AppConfig{DSN: "file:scoped-" + utils.NewID() + "?mode=memory&cache=shared"})
	if _, err := service.InitStorageManager(utils.StorageConfig{Mode: utils.StorageModeLocal, Local: utils.LocalStorageConfig{
		UploadDir: filepath.Join(root, "uploads"), TempDir: filepath.Join(root, "temp"),
	}}); err != nil {
		t.Fatal(err)
	}
	oldConfig, oldChannels, oldUsers := appConfig, channelUsersMapGlobal, userId2ConnInfoGlobal
	appConfig = &utils.AppConfig{}
	channelUsersMapGlobal = &utils.SyncMap[string, *utils.SyncSet[string]]{}
	userId2ConnInfoGlobal = &utils.SyncMap[string, *utils.SyncMap[*WsSyncConn, *ConnInfo]]{}
	t.Cleanup(func() { appConfig, channelUsersMapGlobal, userId2ConnInfoGlobal = oldConfig, oldChannels, oldUsers })
	create := func(row any) {
		t.Helper()
		if err := model.GetDB().Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	pk := func(id string) model.StringPKBaseModel { return model.StringPKBaseModel{ID: id} }
	create(&model.WorldModel{StringPKBaseModel: pk("W"), Name: "W", Status: "active", InviteSlug: "sdk", OwnerID: "O"})
	for id, role := range map[string]string{"O": model.WorldRoleOwner, "M": model.WorldRoleMember} {
		create(&model.UserModel{StringPKBaseModel: pk(id), Username: id, Nickname: id})
		create(&model.WorldMemberModel{WorldID: "W", UserID: id, Role: role})
	}
	for _, id := range []string{"C1", "C2"} {
		create(&model.ChannelModel{StringPKBaseModel: pk(id), WorldID: "W", Name: id, PermType: "public", Status: "active"})
		role := "sdk-" + id
		create(&model.ChannelRoleModel{StringPKBaseModel: pk(role), ChannelID: id})
		create(&model.RolePermissionModel{RoleID: role, PermissionID: pm.PermFuncChannelTextSend.ID()})
		for _, uid := range []string{"O", "M"} {
			create(&model.UserRoleMappingModel{RoleType: "channel", UserID: uid, RoleID: role})
		}
	}
	pm.Init()
	if err := service.StartChannelAppRuntimes(context.Background(), service.ChannelAppRuntimeConfig{}); err != nil {
		t.Fatal(err)
	}
	service.SetChannelAppForegroundActionPort(channelAppForegroundPort{})
	service.SetChannelAppNotifier(channelAppNotifier{})
}

func scopedSDKZip(t *testing.T, manifest []byte, worker string) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "scoped-*.zip")
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(f)
	for name, body := range map[string]string{"frontend/index.html": "<!doctype html>", "manifest.json": string(manifest), "backend/worker.js": worker} {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return f.Name()
}

func TestChannelAppInteropRequestedApprovals(t *testing.T) {
	app := &service.WorldChannelAppDTO{RequestedInteropCapabilities: []string{"import:target/rpc/get"}}
	if got := mcpChannelAppUnapproved(app); len(got) != 1 || got[0] != app.RequestedInteropCapabilities[0] {
		t.Fatalf("missing interop request: %v", got)
	}
}

func TestChannelAppInteropCLI(t *testing.T) {
	bin := os.Getenv("SEALCHAT_INTEROP_TEST_CLI")
	if bin == "" {
		t.Skip("set SEALCHAT_INTEROP_TEST_CLI to the absolute path of dist/cli/bin.mjs")
	}
	scopedSDKFixture(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	appConfig.Domain, appConfig.WebUrl = "http://"+listener.Addr().String(), "/sub"
	appConfig.MCP = utils.NormalizeMCPConfig(utils.MCPConfig{Enabled: true, ChannelApp: "write"})
	scopes := []string{"channel_app:invoke:read", "channel_app:invoke:write", "channel_app:storage:read"}
	_, token, err := service.CreatePersonalAPIKey("M", service.PersonalKeyInput{Name: "interop-cli", Scopes: scopes}, appConfig.MCP)
	if err != nil {
		t.Fatal(err)
	}
	manifest := []byte(`{"schemaVersion":1,"kind":"sealchat-channel-app","id":"demo.character","name":"Character",
		"frontend":{"entry":"frontend/index.html","capabilities":["context.read"]},
		"backend":{"entry":"backend/worker.js","capabilities":["storage.read","storage.write"]},
		"interop":{"apiVersion":"1.0.0","exports":{"rpc":{"damage":{"access":"write"}},
		"storage":[{"prefix":"public/","access":"read"}]}}}`)
	worker := `sealchat.rpc.handle('damage', async (ctx, input) => {
		const prev = await sealchat.storage.get('public/hp')
		const hp = (prev ? prev.value : 10) - input.amount
		await sealchat.storage.set('public/hp', hp)
		return { hp, user: ctx.executionUser.id, caller: ctx.caller.type }
	})`
	app, err := service.ImportWorldChannelApp(t.Context(), "O", "W", service.ChannelAppImportSource{ZipPath: scopedSDKZip(t, manifest, worker)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.StopChannelAppWorldApp(app.ID) })
	enabled, approved := true, mcpChannelAppRequested(app)
	if _, err := service.PatchWorldChannelApp("O", "W", app.ID, service.WorldChannelAppPatch{Enabled: &enabled, ApprovedCapabilities: &approved}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateChannelAppInstance("O", "W", app.ID, service.ChannelAppInstanceRequest{Scope: "world"}); err != nil {
		t.Fatal(err)
	}
	server := fiber.New(fiber.Config{DisableStartupMessage: true})
	bindMCPRoutes(server, "/sub")
	done := make(chan error, 1)
	go func() { done <- server.Listener(listener) }()
	defer func() {
		_ = server.Shutdown()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	dir := t.TempDir()
	run := func(args ...string) map[string]any {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		argv := append([]string{bin, "app"}, args...)
		cmd := exec.CommandContext(ctx, "node", append(argv, "--world", "W", "--url", appConfig.Domain+"/sub", "--json")...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "SEALCHAT_TOKEN="+token)
		data, err := cmd.CombinedOutput()
		var out map[string]any
		if err != nil || json.Unmarshal(data, &out) != nil {
			t.Fatalf("CLI %s: %v %s", args[0], err, strings.ReplaceAll(string(data), token, "[redacted]"))
		}
		return out
	}
	for range 2 {
		got := run("call", "demo.character", "damage", "--params", `{"amount":3}`, "--request-id", "cli-hit", "--yes")
		result, _ := got["result"].(map[string]any)
		if result["hp"] != float64(7) || result["user"] != "M" || result["caller"] != "mcp" {
			t.Fatalf("CLI write: %v", got)
		}
	}
	if got := run("storage", "get", "demo.character", "public/hp"); got["value"] != float64(7) {
		t.Fatalf("CLI read: %v", got)
	}
}

func TestChannelAppScopedSDK(t *testing.T) {
	scopedSDKFixture(t)
	worker := `
sealchat.rpc.handle('who', async ctx => ({
  user: ctx.executionUser, frozen: Object.isFrozen(ctx.executionUser),
  current: await sealchat.permissions.getCurrent(), caps: await sealchat.capabilities.list(),
  online: await sealchat.members.listOnline()
}))
sealchat.rpc.handle('id', ctx => ctx.executionUser)
let count = 0
sealchat.rpc.handle('count', () => ++count)
sealchat.rpc.handle('one', () => sealchat.events.publishTo('M', 'play', {n: 1}))
sealchat.rpc.handle('empty', () => sealchat.events.publishTo('', 'play', {}))
sealchat.rpc.handle('here', () => sealchat.events.publishChannel('play', {n: 2}))
sealchat.rpc.handle('all', () => sealchat.events.publish('play', {n: 3}))
sealchat.realtime.handle('cursor', async (ctx, p) => {
  await sealchat.realtime.broadcast('cursor', p)
  await sealchat.realtime.broadcast('cursor', p, {audience:'managers'})
})
sealchat.rpc.handle('save', async () => {
  await sealchat.state.patch('board', {x: 42}, {ifRevision: 0})
  return sealchat.state.flush('board')
})
`
	approved := []string{"backend.call", "events.subscribe", "events.publish", "permissions.read", "members.read", "realtime", "state", "storage.read", "storage.write"}
	manifest, _ := json.Marshal(map[string]any{
		"schemaVersion": 1, "kind": "sealchat-channel-app", "id": "scoped", "name": "Scoped", "version": "1.0.0",
		"frontend": map[string]any{"entry": "frontend/index.html", "capabilities": approved[:2]},
		"backend":  map[string]any{"entry": "backend/worker.js", "capabilities": approved[2:]},
	})
	app, err := service.ImportWorldChannelApp(t.Context(), "O", "W", service.ChannelAppImportSource{ZipPath: scopedSDKZip(t, manifest, worker)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.StopChannelAppWorldApp(app.ID) })
	enable := true
	approve := func(caps []string) {
		t.Helper()
		if _, err := service.PatchWorldChannelApp("O", "W", app.ID, service.WorldChannelAppPatch{Enabled: &enable, ApprovedCapabilities: &caps}); err != nil {
			t.Fatal(err)
		}
	}
	approve(approved)
	instance, err := service.CreateChannelAppInstance("O", "W", app.ID, service.ChannelAppInstanceRequest{Scope: "world"})
	if err != nil {
		t.Fatal(err)
	}
	client := func(id, channel string) *ChatContext {
		user := &model.UserModel{StringPKBaseModel: model.StringPKBaseModel{ID: id}, Nickname: id}
		conn := &WsSyncConn{outbound: make(chan wsOutboundMessage, 16), done: make(chan struct{}),
			coalesced: make(map[string]wsCoalescedEntry), coalescedWake: make(chan struct{}, 1)}
		t.Cleanup(func() { channelAppCloseConnection(conn) })
		return &ChatContext{Conn: conn, User: user, Echo: "sdk", ConnInfo: &ConnInfo{User: user, ChannelId: channel},
			ChannelUsersMap: channelUsersMapGlobal, UserId2ConnInfo: userId2ConnInfoGlobal}
	}
	open := func(c *ChatContext) func(string, ...string) string {
		t.Helper()
		result, err := apiChannelAppSessionOpen(c, &channelAppSessionOpenRequest{ChannelID: c.ConnInfo.ChannelId, InstanceID: instance.ID})
		if err != nil {
			t.Fatal(err)
		}
		session := result.(map[string]any)["sessionId"].(string)
		return func(method string, input ...string) string {
			t.Helper()
			params := `{"canManageWorld":true}`
			if len(input) > 0 {
				params = input[0]
			}
			msg, _ := json.Marshal(map[string]any{"data": channelAppCallRequest{SessionID: session, Method: method, Params: json.RawMessage(params)}})
			apiChannelAppBackendCall(c, msg)
			select {
			case message := <-c.Conn.outbound:
				var response channelAppCallResponse
				if err := json.Unmarshal(message.payload, &response); err != nil || response.Echo != c.Echo {
					t.Fatalf("%s: unexpected response %s", method, message.payload)
				}
				if response.Err != "" {
					return "err:" + strings.SplitN(response.Err, ":", 2)[0]
				}
				data, _ := json.Marshal(response.Data)
				return string(data)
			case <-time.After(20 * time.Second):
				t.Fatalf("%s: missing response", method)
				return ""
			}
		}
	}
	caller := client("O", "C1")
	t.Run("sustained calls", func(t *testing.T) {
		checkChannelAppCallWindow(t, caller, instance.ID)
	})
	invoke := open(caller)
	current, other, owner := client("M", "C1"), client("M", "C2"), client("O", "C1")
	for _, c := range []*ChatContext{current, other, owner} {
		connections, ok := userId2ConnInfoGlobal.Load(c.User.ID)
		if !ok {
			connections = &utils.SyncMap[*WsSyncConn, *ConnInfo]{}
			userId2ConnInfoGlobal.Store(c.User.ID, connections)
		}
		connections.Store(c.Conn, c.ConnInfo)
		for _, topic := range []string{"play", "sc.rt.cursor", "sc.gm.cursor"} {
			markExtensionSubscription(c, c.ConnInfo.ChannelId, service.ChannelExtensionScope{Type: "app", ID: instance.ID}, topic)
		}
	}
	const frames = `[{"topic":"cursor","payload":1},{"topic":"cursor","payload":2}]`
	if got := invoke("$realtime", frames); strings.HasPrefix(got, "err:") {
		t.Fatal(got)
	}
	for c, count := range map[*ChatContext]int{current: 1, other: 0, owner: 2} {
		if len(c.Conn.coalesced) != count || len(c.Conn.outbound) != 0 {
			t.Fatalf("unexpected stream queues for %s/%s: %v", c.User.ID, c.ConnInfo.ChannelId, c.Conn.coalesced)
		}
		for _, item := range c.Conn.coalesced {
			if !strings.Contains(string(item.message.payload), `"payload":2`) {
				t.Fatalf("stale frame %s", item.message.payload)
			}
		}
	}
	const board = `{"key":"board"}`
	if got := invoke("save"); got != `{"revision":1,"value":{"x":42}}` {
		t.Fatal(got)
	}
	if got := invoke("save"); got != "err:REVISION_CONFLICT" {
		t.Fatal(got)
	}
	if got := open(other)("$state.get", board); got != `{"revision":0,"value":{}}` {
		t.Fatal(got)
	}
	if got := invoke("$state.get", board); got != `{"revision":1,"value":{"x":42}}` {
		t.Fatal(got)
	}
	got := invoke("who")
	for _, want := range []string{`"frozen":true`, `"canManageWorld":true`, `"worldRole":"owner"`, `"displayName":"M"`, `"truncated":false`, `"permissions.read"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	member := open(current)
	if got := member("id"); !strings.Contains(got, `"canManageWorld":false`) {
		t.Fatal(got)
	}
	if err := model.GetDB().Model(&model.WorldMemberModel{}).Where("world_id = ? AND user_id = ?", "W", "M").Update("role", model.WorldRoleAdmin).Error; err != nil {
		t.Fatal(err)
	}
	if got := member("id"); !strings.Contains(got, `"canManageWorld":true`) {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		method string
		counts [3]int
	}{
		{"empty", [3]int{}}, {"one", [3]int{1, 0, 0}}, {"here", [3]int{2, 0, 1}}, {"all", [3]int{3, 1, 2}},
	} {
		result := invoke(tc.method)
		if tc.method == "empty" && result != "err:INVALID_PARAMS" {
			t.Fatal(result)
		}
		if counts := [3]int{len(current.Conn.outbound), len(other.Conn.outbound), len(owner.Conn.outbound)}; counts != tc.counts {
			t.Fatalf("%s: counts %v, result %s", tc.method, counts, result)
		}
	}
	approve(approved[:3])
	invoke = open(caller)
	for method, input := range map[string]string{"$state.get": board, "$realtime": frames} {
		if got := invoke(method, input); got != "err:CAPABILITY_DENIED" {
			t.Fatalf("%s after revocation: %s", method, got)
		}
	}
	if got := invoke("id"); got != `{"id":"O"}` {
		t.Fatal(got)
	}
	if got := invoke("who"); got != "err:CAPABILITY_DENIED" {
		t.Fatal(got)
	}
}

func checkChannelAppCallWindow(t *testing.T, c *ChatContext, instanceID string) {
	opened, err := apiChannelAppSessionOpen(c, &channelAppSessionOpenRequest{ChannelID: c.ConnInfo.ChannelId, InstanceID: instanceID})
	if err != nil {
		t.Fatal(err)
	}
	id := opened.(map[string]any)["sessionId"].(string)
	defer apiChannelAppSessionClose(c, &channelAppSessionCloseRequest{SessionID: id})
	call := func(requestID string, want int, wantErr string) {
		t.Helper()
		msg, _ := json.Marshal(map[string]any{"data": channelAppCallRequest{
			SessionID: id, RequestID: requestID, Method: "count", Params: json.RawMessage(`{}`),
		}})
		apiChannelAppBackendCall(c, msg)
		select {
		case message := <-c.Conn.outbound:
			var response channelAppCallResponse
			if err := json.Unmarshal(message.payload, &response); err != nil || response.Err != wantErr || (wantErr == "" && response.Data != float64(want)) {
				t.Fatalf("request %q: want %d or error %q, got %s", requestID, want, wantErr, message.payload)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("request %q timed out", requestID)
		}
	}
	// The bridge assigns a fresh ID even to short, sequential cursor updates.
	const total = 3 * channelAppResultCacheMax
	for i := 1; i <= total; i++ {
		call(fmt.Sprint(i), i, "")
	}
	call(fmt.Sprint(total-channelAppResultCacheMax+1), total-channelAppResultCacheMax+1, "")
	call("", total+1, "")
	limit := service.ChannelAppRuntimeLimits().MaxPending
	channelAppSessions.Lock()
	session := channelAppSessions.byID[id]
	if len(session.calls) != 0 || len(session.results) != channelAppResultCacheMax || session.results["1"] != nil {
		channelAppSessions.Unlock()
		t.Fatalf("unexpected window: %d pending, %d cached", len(session.calls), len(session.results))
	}
	// Saturating normal calls must not block the realtime lane.
	for i := 0; i < limit; i++ {
		session.calls[fmt.Sprint(i)] = &channelAppCall{cancel: func() {}}
	}
	channelAppSessions.Unlock()
	call(fmt.Sprint(total), total, "")
	call("busy", 0, "RUNTIME_BUSY: too many backend calls in this session")
	frame := func(want string) {
		t.Helper()
		msg, _ := json.Marshal(map[string]any{"data": channelAppCallRequest{
			SessionID: id, RequestID: "frame", Method: "$realtime", Params: json.RawMessage(`[{"topic":"cursor","payload":0}]`),
		}})
		apiChannelAppBackendCall(c, msg)
		select {
		case message := <-c.Conn.outbound:
			var response channelAppCallResponse
			if err := json.Unmarshal(message.payload, &response); err != nil || response.Err != "" || !strings.Contains(string(message.payload), want) {
				t.Fatalf("unexpected realtime response: %s", message.payload)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("realtime frame timed out")
		}
	}
	frame(`"data":null`)
	channelAppSessions.Lock()
	session.nextFrame = time.Now().Add(time.Minute)
	_, cached := session.results["frame"]
	channelAppSessions.Unlock()
	if cached {
		t.Fatal("realtime frame entered the RPC replay cache")
	}
	frame(`"dropped":true`)
	channelAppSessions.Lock()
	clear(session.calls)
	session.streamLease = "active"
	session.calls["active"] = &channelAppCall{cancel: func() {}}
	for i := 0; i < limit-1; i++ {
		session.calls[fmt.Sprint(i)] = &channelAppCall{cancel: func() {}}
	}
	channelAppSessions.Unlock()
	call("busy", total+2, "")
}

func TestChannelAppResultExpiryPreservesPending(t *testing.T) {
	now := time.Now()
	session := channelAppSession{
		results: map[string]*channelAppCallResult{
			"pending": {},
			"expired": {finished: now.Add(-channelAppResultCacheTTL)},
			"recent":  {finished: now},
		},
		completed: []string{"expired", "recent"},
	}
	session.trimResults(now)
	if len(session.completed) != 1 || session.completed[0] != "recent" || len(session.results) != 2 ||
		session.results["pending"] == nil || session.results["recent"] == nil {
		t.Fatalf("unexpected cache after trim: %v", session.results)
	}
}
