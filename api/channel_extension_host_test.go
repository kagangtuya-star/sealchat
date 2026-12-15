package api

import (
	"encoding/json"
	"testing"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/protocol"
	"sealchat/service"
	"sealchat/utils"
)

func TestChannelExtensionHost(t *testing.T) {
	model.DBInit(&utils.AppConfig{DSN: "file:host-" + utils.NewID() + "?mode=memory&cache=shared"})
	previousChannels, previousUsers := channelUsersMapGlobal, userId2ConnInfoGlobal
	channelUsersMapGlobal = &utils.SyncMap[string, *utils.SyncSet[string]]{}
	userId2ConnInfoGlobal = &utils.SyncMap[string, *utils.SyncMap[*WsSyncConn, *ConnInfo]]{}
	t.Cleanup(func() {
		channelUsersMapGlobal, userId2ConnInfoGlobal = previousChannels, previousUsers
	})
	ctx := &ChatContext{User: &model.UserModel{StringPKBaseModel: model.StringPKBaseModel{ID: "U"}}, ConnInfo: &ConnInfo{ChannelId: "C"}}
	for _, row := range []any{
		&model.WorldModel{StringPKBaseModel: model.StringPKBaseModel{ID: "W"}, Name: "W", Status: "active", InviteSlug: "host-test"},
		&model.WorldMemberModel{WorldID: "W", UserID: "U", Role: model.WorldRoleOwner},
		&model.ChannelModel{StringPKBaseModel: model.StringPKBaseModel{ID: "C"}, WorldID: "W", PermType: "public", Status: "active"},
		&model.ChannelRoleModel{StringPKBaseModel: model.StringPKBaseModel{ID: "ch-C-host"}, ChannelID: "C"},
		&model.RolePermissionModel{RoleID: "ch-C-host", PermissionID: pm.PermFuncChannelTextSend.ID()},
		&model.UserRoleMappingModel{RoleType: "channel", UserID: "U", RoleID: "ch-C-host"},
		&model.ChannelIFormModel{StringPKBaseModel: model.StringPKBaseModel{ID: "F"}, ChannelID: "C", BridgePolicy: model.ChannelIFormBridgePolicy{Enabled: true, Capabilities: []string{"context.read"}}},
		&model.MemberModel{StringPKBaseModel: model.StringPKBaseModel{ID: "M"}, UserID: "U", ChannelID: "C"},
		&model.ChannelIFormModel{StringPKBaseModel: model.StringPKBaseModel{ID: "Host"}, ChannelID: "C", BridgePolicy: model.ChannelIFormBridgePolicy{Enabled: true, Capabilities: service.ChannelExtensionCapabilities}},
	} {
		if err := model.GetDB().Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	pm.Init()
	scope := embedScopeRequest{ChannelID: "C", Scope: service.ChannelExtensionScope{Type: "iform", ID: "Host"}}
	call := func(method string, p map[string]any, want string) any {
		t.Helper()
		raw, _ := json.Marshal(p)
		v, err := apiChannelExtensionHost(ctx, &hostRequest{embedScopeRequest: scope, Method: method, Params: raw})
		if (err == nil && want != "") || (err != nil && err.Error() != want) {
			t.Fatalf("%s: %v, want %q", method, err, want)
		}
		return v
	}
	n := call("notes.create", map[string]any{"title": "A", "channelId": "other"}, "").(mcpNoteDTO)
	if n.ChannelID != "C" || n.Visibility != "owner" {
		t.Fatal(n)
	}
	call("notes.push", map[string]any{"noteId": n.ID, "targetUserIds": []string{"stranger"}}, "PERMISSION_DENIED")
	call("notes.update", map[string]any{"noteId": n.ID, "content": "B"}, "")
	if rows := call("notes.index", map[string]any{"id": n.ID}, "").([]map[string]any); len(rows) != 1 || rows[0]["content"] != nil {
		t.Fatal(rows)
	}
	call("notes.delete", map[string]any{"noteId": n.ID}, "")
	call("notes.get", map[string]any{"noteId": n.ID}, "NOT_FOUND")
	c := call("clues.create", map[string]any{"title": "secret"}, "").(*protocol.WorldClueDetail)
	call("clues.update", map[string]any{"clueId": c.ID, "expectedRevision": 9, "title": "bad"}, "REVISION_CONFLICT")
	call("clues.reveal", map[string]any{"clueId": c.ID, "targetUserIds": []string{"U"}, "expectedPublishSeq": 0}, "")
	call("clues.publish", map[string]any{"clueId": c.ID, "expectedPublishSeq": 0}, "REVISION_CONFLICT")
	call("notifications.show", map[string]any{"title": "A", "content": "B"}, "")
	connections := &utils.SyncMap[*WsSyncConn, *ConnInfo]{}
	userId2ConnInfoGlobal.Store("U", connections)
	add := func(world string, observer bool) *WsSyncConn {
		conn := &WsSyncConn{outbound: make(chan wsOutboundMessage, 16), done: make(chan struct{})}
		connections.Store(conn, &ConnInfo{Conn: conn, User: ctx.User, WorldId: world, ChannelId: "C", IsObserver: observer})
		return conn
	}
	active, other, observer := add("W", false), add("other", false), add("W", true)
	call("notifications.push", map[string]any{"title": "A", "content": "B", "target": map[string]any{"type": "channel"}}, "")
	if len(other.outbound) != 0 || len(observer.outbound) != 0 {
		t.Fatal("notification crossed world or observer boundary")
	}
	select {
	case message := <-active.outbound:
		var event map[string]any
		if json.Unmarshal(message.payload, &event) != nil || event["type"] != "host-notification" || event["content"] != "B" {
			t.Fatalf("unexpected notification: %s", message.payload)
		}
	default:
		t.Fatal("online notification missing")
	}
	call("notifications.push", map[string]any{"title": "A", "content": "B", "target": map[string]any{"type": "users", "userIds": []string{"stranger"}}}, "PERMISSION_DENIED")
	scope.Scope.ID = "F"
	call("notes.list", map[string]any{}, "CAPABILITY_DENIED")
}
