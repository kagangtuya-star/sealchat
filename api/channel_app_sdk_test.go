package api

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/service"
	"sealchat/utils"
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

func TestChannelAppScopedSDK(t *testing.T) {
	scopedSDKFixture(t)
	worker := `
sealchat.rpc.handle('who', async ctx => ({
  user: ctx.executionUser, frozen: Object.isFrozen(ctx.executionUser),
  current: await sealchat.permissions.getCurrent(), caps: await sealchat.capabilities.list(),
  online: await sealchat.members.listOnline()
}))
sealchat.rpc.handle('id', ctx => ctx.executionUser)
sealchat.rpc.handle('one', () => sealchat.events.publishTo('M', 'play', {n: 1}))
sealchat.rpc.handle('empty', () => sealchat.events.publishTo('', 'play', {}))
sealchat.rpc.handle('here', () => sealchat.events.publishChannel('play', {n: 2}))
sealchat.rpc.handle('all', () => sealchat.events.publish('play', {n: 3}))
`
	approved := []string{"backend.call", "events.subscribe", "events.publish", "permissions.read", "members.read"}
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
		conn := &WsSyncConn{outbound: make(chan wsOutboundMessage, 16), done: make(chan struct{})}
		t.Cleanup(func() { channelAppCloseConnection(conn) })
		return &ChatContext{Conn: conn, User: user, Echo: "sdk", ConnInfo: &ConnInfo{User: user, ChannelId: channel},
			ChannelUsersMap: channelUsersMapGlobal, UserId2ConnInfo: userId2ConnInfoGlobal}
	}
	open := func(c *ChatContext) func(string) string {
		t.Helper()
		result, err := apiChannelAppSessionOpen(c, &channelAppSessionOpenRequest{ChannelID: c.ConnInfo.ChannelId, InstanceID: instance.ID})
		if err != nil {
			t.Fatal(err)
		}
		session := result.(map[string]any)["sessionId"].(string)
		return func(method string) string {
			t.Helper()
			msg, _ := json.Marshal(map[string]any{"data": channelAppCallRequest{SessionID: session, Method: method, Params: json.RawMessage(`{"canManageWorld":true}`)}})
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
	invoke := open(caller)
	current, other, owner := client("M", "C1"), client("M", "C2"), client("O", "C1")
	for _, c := range []*ChatContext{current, other, owner} {
		connections, ok := userId2ConnInfoGlobal.Load(c.User.ID)
		if !ok {
			connections = &utils.SyncMap[*WsSyncConn, *ConnInfo]{}
			userId2ConnInfoGlobal.Store(c.User.ID, connections)
		}
		connections.Store(c.Conn, c.ConnInfo)
		markExtensionSubscription(c, c.ConnInfo.ChannelId, service.ChannelExtensionScope{Type: "app", ID: instance.ID}, "play")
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
	if got := invoke("id"); got != `{"id":"O"}` {
		t.Fatal(got)
	}
	if got := invoke("who"); got != "err:CAPABILITY_DENIED" {
		t.Fatal(got)
	}
}
