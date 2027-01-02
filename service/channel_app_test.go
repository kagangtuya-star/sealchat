package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/utils"
)

// channelAppFixture: world W (owner O) with channels C1/C2, member M1 (text
// send in C1/C2, iForm manage in C1), reader M2 (no text send), outsider X,
// and world W2/C3 also owned by O.
func channelAppFixture(t *testing.T) {
	t.Helper()
	initEmbedTestDB(t, "channel-app")
	initEmbedTestStorage(t)
	rows := []any{
		&model.WorldModel{StringPKBaseModel: model.StringPKBaseModel{ID: "W"}, Name: "W", Status: "active", InviteSlug: "app-W", OwnerID: "O"},
		&model.WorldModel{StringPKBaseModel: model.StringPKBaseModel{ID: "W2"}, Name: "W2", Status: "active", InviteSlug: "app-W2", OwnerID: "O"},
		&model.WorldMemberModel{WorldID: "W", UserID: "O", Role: model.WorldRoleOwner},
		&model.WorldMemberModel{WorldID: "W2", UserID: "O", Role: model.WorldRoleOwner},
		&model.WorldMemberModel{WorldID: "W", UserID: "M1", Role: model.WorldRoleMember},
		&model.WorldMemberModel{WorldID: "W", UserID: "M2", Role: model.WorldRoleMember},
		&model.ChannelModel{StringPKBaseModel: model.StringPKBaseModel{ID: "C1"}, WorldID: "W", Name: "C1", PermType: "public", Status: "active"},
		&model.ChannelModel{StringPKBaseModel: model.StringPKBaseModel{ID: "C2"}, WorldID: "W", Name: "C2", PermType: "public", Status: "active"},
		&model.ChannelModel{StringPKBaseModel: model.StringPKBaseModel{ID: "C3"}, WorldID: "W2", Name: "C3", PermType: "public", Status: "active"},
	}
	for _, channel := range []string{"C1", "C2", "C3"} {
		role := "ch-" + channel + "-app"
		rows = append(rows,
			&model.ChannelRoleModel{StringPKBaseModel: model.StringPKBaseModel{ID: role}, ChannelID: channel},
			&model.RolePermissionModel{RoleID: role, PermissionID: pm.PermFuncChannelTextSend.ID()},
			&model.UserRoleMappingModel{RoleType: "channel", UserID: "O", RoleID: role},
		)
		if channel != "C3" {
			rows = append(rows, &model.UserRoleMappingModel{RoleType: "channel", UserID: "M1", RoleID: role})
		}
	}
	rows = append(rows,
		&model.ChannelRoleModel{StringPKBaseModel: model.StringPKBaseModel{ID: "ch-C1-iform"}, ChannelID: "C1"},
		&model.RolePermissionModel{RoleID: "ch-C1-iform", PermissionID: pm.PermFuncChannelIFormManage.ID()},
		&model.UserRoleMappingModel{RoleType: "channel", UserID: "M1", RoleID: "ch-C1-iform"},
	)
	for _, row := range rows {
		if err := model.GetDB().Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	pm.Init()
}

func TestChannelAppExternalEndpoints(t *testing.T) {
	channelAppFixture(t)
	source := func(worker string) ChannelAppImportSource {
		entries := channelAppBackendEntries("routes", worker, func(m map[string]any) {
			m["backend"] = map[string]any{"entry": ChannelAppBackendEntry, "capabilities": []string{"external.rest", "external.ws"}}
		})
		return ChannelAppImportSource{ZipPath: writeEmbedZip(t, entries)}
	}
	app, err := ImportWorldChannelApp(t.Context(), "O", "W", source(`
		sealchat.external.rest('POST', '/roll/check', () => 'ok')
		sealchat.external.ws('/live', {onMessage: () => {}})
	`))
	if err != nil {
		t.Fatal(err)
	}
	check := func(item *WorldChannelAppDTO) {
		t.Helper()
		e := item.ExternalEndpoints
		if e == nil || len(e.REST) != 1 || e.REST[0].Method != "POST" || e.REST[0].Path != "/roll/check" || len(e.WS) != 1 || e.WS[0] != "/live" {
			t.Fatalf("unexpected endpoints: %+v", e)
		}
	}
	check(app)
	member, err := GetWorldChannelApp("M1", "W", app.ID)
	if err != nil || member.ExternalEndpoints != nil {
		t.Fatalf("member endpoints: %+v, %v", member, err)
	}
	externalEndpointCache.Lock()
	externalEndpointCache.order = nil
	externalEndpointCache.items = make(map[string]*ChannelAppExternalEndpoints)
	externalEndpointCache.Unlock()
	items, err := ListWorldChannelApps("O", "W")
	if err != nil || len(items) != 1 {
		t.Fatalf("list: %v, %v", items, err)
	}
	check(items[0])
	updated, err := UpdateWorldChannelAppSource(t.Context(), "O", "W", app.ID, source(`// no handlers`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(updated.ExternalEndpoints)
	if string(raw) != `{"rest":[],"ws":[]}` {
		t.Fatalf("expected empty route lists, got %s", raw)
	}
	restored, err := RollbackWorldChannelApp("O", "W", app.ID)
	if err != nil {
		t.Fatal(err)
	}
	check(restored)
}

func importTestApp(t *testing.T, actor, id string, mutate func(map[string]any)) (*WorldChannelAppDTO, error) {
	t.Helper()
	entries := basicAppEntries(id)
	entries[0].Body = channelAppTestManifest(id, mutate)
	return ImportWorldChannelApp(t.Context(), actor, "W", ChannelAppImportSource{ZipPath: writeEmbedZip(t, entries)})
}

func resolveAppScope(actor, channelID, instanceID, capability string) (*ResolvedChannelExtensionScope, error) {
	return ResolveChannelExtensionScope(actor, channelID, ChannelExtensionScope{Type: model.ChannelExtensionScopeApp, ID: instanceID}, capability, false, nil)
}

func expectCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || !strings.HasPrefix(err.Error(), code) {
		t.Fatalf("expected %s, got %v", code, err)
	}
}

func findAppView(views []*ChannelIFormView, id string) *ChannelIFormView {
	for _, view := range views {
		if view.ID == id {
			return view
		}
	}
	return nil
}

func TestChannelAppImportApprovalAndInstances(t *testing.T) {
	channelAppFixture(t)
	if _, err := importTestApp(t, "M1", "board", nil); !errors.Is(err, ErrChannelAppPermission) {
		t.Fatalf("member import: %v", err)
	}
	app, err := importTestApp(t, "O", "board", nil)
	if err != nil {
		t.Fatal(err)
	}
	if app.Enabled || len(app.ApprovedCapabilities) != 0 || len(app.EffectiveFrontendCapabilities) != 0 {
		t.Fatalf("new import must be disabled and unapproved: %+v", app)
	}
	if _, err := importTestApp(t, "O", "board", nil); !errors.Is(err, ErrChannelAppConflict) {
		t.Fatalf("same app id must not silently replace: %v", err)
	}
	if _, err := CreateChannelAppInstance("O", "W", app.ID, ChannelAppInstanceRequest{Scope: "world"}); !errors.Is(err, ErrChannelAppDisabled) {
		t.Fatalf("disabled app installed: %v", err)
	}
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{ApprovedCapabilities: &[]string{"storage.read", "root.shell"}}); !errors.Is(err, ErrChannelAppInvalid) {
		t.Fatalf("undeclared capability approved: %v", err)
	}
	enabled := true
	approved := []string{"context.read", "storage.read", "storage.write", "events.publish", "backend.call"}
	app, err = PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Enabled: &enabled, ApprovedCapabilities: &approved})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(app.EffectiveFrontendCapabilities, ",") != "context.read,storage.read,storage.write,events.publish" {
		t.Fatalf("effective caps must exclude backend.call: %v", app.EffectiveFrontendCapabilities)
	}
	if strings.Join(app.MissingCapabilities, ",") != "events.subscribe" || app.PolicyRevision != 1 {
		t.Fatalf("missing/revision: %v %d", app.MissingCapabilities, app.PolicyRevision)
	}
	if _, err := PatchWorldChannelApp("M1", "W", app.ID, WorldChannelAppPatch{Enabled: &enabled}); !errors.Is(err, ErrChannelAppPermission) {
		t.Fatalf("member patched app: %v", err)
	}

	if _, err := CreateChannelAppInstance("M1", "W", app.ID, ChannelAppInstanceRequest{Scope: "world"}); !errors.Is(err, ErrChannelAppPermission) {
		t.Fatalf("member created world instance: %v", err)
	}
	world, err := CreateChannelAppInstance("O", "W", app.ID, ChannelAppInstanceRequest{Scope: "world", Name: "Shared board"})
	if err != nil {
		t.Fatal(err)
	}
	local, err := CreateChannelAppInstance("M1", "W", app.ID, ChannelAppInstanceRequest{Scope: "channel", ChannelID: "C1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateChannelAppInstance("M1", "W", app.ID, ChannelAppInstanceRequest{Scope: "channel", ChannelID: "C2"}); !errors.Is(err, ErrChannelAppPermission) {
		t.Fatalf("member without iForm permission installed: %v", err)
	}
	if _, err := CreateChannelAppInstance("O", "W", app.ID, ChannelAppInstanceRequest{Scope: "channel", ChannelID: "C3"}); !errors.Is(err, ErrChannelAppNotFound) {
		t.Fatalf("instance in another world's channel: %v", err)
	}

	c1, err := ListEffectiveChannelIForms("C1")
	if err != nil {
		t.Fatal(err)
	}
	c2, err := ListEffectiveChannelIForms("C2")
	if err != nil {
		t.Fatal(err)
	}
	worldView, localView := findAppView(c1, world.ID), findAppView(c1, local.ID)
	if worldView == nil || localView == nil || findAppView(c2, world.ID) == nil || findAppView(c2, local.ID) != nil {
		t.Fatal("world instance must appear in every channel, channel instance only in its owner")
	}
	if !worldView.Readonly || worldView.App == nil || worldView.App.Scope != "world" || worldView.ChannelIFormModel.ChannelID != "" {
		t.Fatalf("world instance view: %+v", worldView.App)
	}
	if !strings.HasPrefix(worldView.Url, "/api/v1/embed-runtime/") || worldView.EmbedCode != "" || !worldView.BridgePolicy.Enabled ||
		strings.Join(worldView.BridgePolicy.Capabilities, ",") != "context.read,storage.read,storage.write,events.publish" || len(worldView.BridgePolicy.AllowedOrigins) != 0 {
		t.Fatalf("app view must come from the world app: %+v", worldView.ChannelIFormModel)
	}
	raw, _ := model.ChannelAppInstanceGet(world.ID)
	if raw.Url != "" || raw.BridgePolicy.Enabled || raw.TemplateRef != "" {
		t.Fatalf("instance rows must not copy code or capabilities: %+v", raw)
	}
	if err := model.ChannelIFormUpdate("C1", local.ID, map[string]any{"url": "https://evil.test"}); err == nil {
		t.Fatal("app instance code is world-managed")
	}
	if err := model.ChannelIFormUpdate("C1", local.ID, map[string]any{"name": "Renamed"}); err != nil {
		t.Fatalf("display fields stay editable: %v", err)
	}
	if _, err := model.ChannelIFormCloneToChannel(raw, "C2", "O"); err == nil {
		t.Fatal("app instances must not be copied as iForms")
	}
	if err := SetWorldSharedChannelIForms("C1", "O", []string{local.ID}, true); err == nil {
		t.Fatal("app instances must not use the legacy world-share binding")
	}
}

func TestChannelAppScopeAuthorizationAndStorageOwnership(t *testing.T) {
	channelAppFixture(t)
	app, err := importTestApp(t, "O", "board", nil)
	if err != nil {
		t.Fatal(err)
	}
	enabled := true
	approved := []string{"context.read", "storage.read", "storage.write", "events.publish", "backend.call"}
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Enabled: &enabled, ApprovedCapabilities: &approved}); err != nil {
		t.Fatal(err)
	}
	world, err := CreateChannelAppInstance("O", "W", app.ID, ChannelAppInstanceRequest{Scope: "world"})
	if err != nil {
		t.Fatal(err)
	}
	local, err := CreateChannelAppInstance("O", "W", app.ID, ChannelAppInstanceRequest{Scope: "channel", ChannelID: "C1"})
	if err != nil {
		t.Fatal(err)
	}
	legacy := &model.ChannelIFormModel{ChannelID: "C1", Name: "legacy", Url: "https://legacy.test/", BridgePolicy: model.ChannelIFormBridgePolicy{Enabled: true, Capabilities: []string{"storage.read", "storage.write"}}}
	if err := model.ChannelIFormCreate(legacy); err != nil {
		t.Fatal(err)
	}

	fromC1, err := resolveAppScope("M1", "C1", world.ID, "storage.write")
	if err != nil {
		t.Fatal(err)
	}
	fromC2, err := resolveAppScope("M1", "C2", world.ID, "storage.write")
	if err != nil {
		t.Fatal(err)
	}
	if fromC1.StorageOwner != fromC2.StorageOwner || fromC1.StorageOwner.Kind != model.StorageOwnerAppWorld || fromC1.StorageOwner.ChannelID != "" {
		t.Fatalf("world instance must share one world-owned namespace: %+v %+v", fromC1.StorageOwner, fromC2.StorageOwner)
	}
	localScope, err := resolveAppScope("M1", "C1", local.ID, "storage.read")
	if err != nil {
		t.Fatal(err)
	}
	if localScope.StorageOwner.Kind != model.StorageOwnerAppChannel || localScope.StorageOwner.ChannelID != "C1" || localScope.StorageOwner == fromC1.StorageOwner {
		t.Fatalf("channel instance owner: %+v", localScope.StorageOwner)
	}
	_, err = resolveAppScope("M1", "C2", local.ID, "storage.read")
	expectCode(t, err, "NOT_FOUND")
	_, err = resolveAppScope("O", "C3", world.ID, "storage.read")
	expectCode(t, err, "NOT_FOUND")
	_, err = resolveAppScope("X", "C1", world.ID, "storage.read")
	expectCode(t, err, "PERMISSION_DENIED")
	_, err = resolveAppScope("M2", "C1", world.ID, "storage.write")
	expectCode(t, err, "PERMISSION_DENIED")
	if _, err := resolveAppScope("M2", "C1", world.ID, "storage.read"); err != nil {
		t.Fatalf("reader lost read access: %v", err)
	}
	_, err = resolveAppScope("M1", "C1", world.ID, "backend.call")
	expectCode(t, err, "CAPABILITY_DENIED")
	_, err = resolveAppScope("M1", "C1", world.ID, "events.subscribe")
	expectCode(t, err, "CAPABILITY_DENIED")
	_, err = ResolveChannelExtensionScope("M1", "C1", ChannelExtensionScope{Type: "app", ID: world.ID}, "storage.write", true, nil)
	expectCode(t, err, "PERMISSION_DENIED")
	for _, id := range []string{world.ID, local.ID} {
		_, err = ResolveChannelExtensionScope("M1", "C1", ChannelExtensionScope{Type: "iform", ID: id}, "storage.read", false, nil)
		expectCode(t, err, "NOT_FOUND")
	}
	legacyScope, err := ResolveChannelExtensionScope("M1", "C1", ChannelExtensionScope{Type: "iform", ID: legacy.ID}, "storage.write", false, nil)
	if err != nil || legacyScope.StorageOwner.Kind != model.StorageOwnerLegacyChannel || legacyScope.StorageOwner.NamespaceKey != legacy.ID {
		t.Fatalf("legacy iForm scope changed: %+v %v", legacyScope, err)
	}

	// Shared world state, CAS conflicts and isolation from other namespaces.
	first, err := model.ChannelExtensionStorageSetForOwner(fromC1.StorageOwner, "turn", json.RawMessage(`1`), nil, "M1", nil)
	if err != nil {
		t.Fatal(err)
	}
	seen, err := model.ChannelExtensionStorageGetForOwner(fromC2.StorageOwner, "turn")
	if err != nil || seen == nil || string(seen.Value) != "1" {
		t.Fatalf("C2 must see the world value: %+v %v", seen, err)
	}
	stale := uint64(0)
	_, err = model.ChannelExtensionStorageSetForOwner(fromC2.StorageOwner, "turn", json.RawMessage(`2`), &stale, "O", nil)
	expectCode(t, err, "REVISION_CONFLICT")
	current := first.Item.Revision
	second, err := model.ChannelExtensionStorageSetForOwner(fromC2.StorageOwner, "turn", json.RawMessage(`2`), &current, "O", nil)
	if err != nil || second.Namespace.Seq != first.Namespace.Seq+1 {
		t.Fatalf("CAS write: %+v %v", second, err)
	}
	if item, _ := model.ChannelExtensionStorageGetForOwner(localScope.StorageOwner, "turn"); item != nil {
		t.Fatal("channel instance must not see world namespace")
	}
	if item, _ := model.ChannelExtensionStorageGetForOwner(legacyScope.StorageOwner, "turn"); item != nil {
		t.Fatal("legacy iForm must not see app namespace")
	}
	if _, err := model.ChannelExtensionStorageSetForOwner(model.LegacyChannelStorageOwner("C1", "app_"+world.ID), "turn", json.RawMessage(`3`), nil, "X", nil); err == nil {
		t.Fatal("legacy owner must not address app namespaces")
	}

	// Disabling stops access and hides the entry URL without touching data.
	disabled := false
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	_, err = resolveAppScope("M1", "C1", world.ID, "storage.read")
	expectCode(t, err, "CAPABILITY_DENIED")
	views, _ := ListEffectiveChannelIForms("C2")
	if view := findAppView(views, world.ID); view == nil || view.Url != "" || view.BridgePolicy.Enabled || view.App.Enabled {
		t.Fatalf("disabled app view: %+v", view)
	}
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}

	// Deleting one instance removes only its namespace; uninstall removes all.
	affected, err := DeleteChannelAppInstance("M1", "W", app.ID, local.ID)
	if err != nil || strings.Join(affected, ",") != "C1" {
		t.Fatalf("delete channel instance: %v %v", affected, err)
	}
	var count int64
	model.GetDB().Model(&model.ChannelIFormStorageNamespaceModel{}).Where("form_id = ?", "app_"+local.ID).Count(&count)
	if count != 0 {
		t.Fatal("deleted instance namespace remains")
	}
	model.GetDB().Model(&model.ChannelIFormStorageNamespaceModel{}).Where("form_id = ?", "app_"+world.ID).Count(&count)
	if count != 1 {
		t.Fatal("world namespace must survive other instance deletion")
	}
	if _, err := DeleteWorldChannelApp("M1", "W", app.ID); !errors.Is(err, ErrChannelAppPermission) {
		t.Fatalf("member uninstalled: %v", err)
	}
	affected, err = DeleteWorldChannelApp("O", "W", app.ID)
	if err != nil || len(affected) != 2 {
		t.Fatalf("uninstall affected %v %v", affected, err)
	}
	model.GetDB().Model(&model.ChannelIFormStorageNamespaceModel{}).Where("form_id LIKE ?", "app_%").Count(&count)
	if count != 0 {
		t.Fatal("uninstall left app storage")
	}
	if item, _ := model.ChannelIFormGet("C1", legacy.ID); item == nil {
		t.Fatal("uninstall touched legacy iForm")
	}
}

func TestChannelAppSourceUpdateAndTemplateFollowing(t *testing.T) {
	channelAppFixture(t)
	app, err := importTestApp(t, "O", "board", nil)
	if err != nil {
		t.Fatal(err)
	}
	enabled := true
	approved := []string{"storage.read"}
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Enabled: &enabled, ApprovedCapabilities: &approved}); err != nil {
		t.Fatal(err)
	}
	instance, _ := CreateChannelAppInstance("O", "W", app.ID, ChannelAppInstanceRequest{Scope: "world"})
	before, _ := ResolveChannelAppInstance(instance.ID)

	entries := basicAppEntries("board")
	entries[0].Body = channelAppTestManifest("board", func(m map[string]any) {
		m["version"] = "2.0.0"
		m["frontend"] = map[string]any{"entry": "frontend/index.html", "capabilities": []string{"storage.read", "messages.send"}}
	})
	entries[2].Body = []byte("console.log(2)")
	updated, err := UpdateWorldChannelAppSource(t.Context(), "O", "W", app.ID, ChannelAppImportSource{ZipPath: writeEmbedZip(t, entries)})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Version != "2.0.0" || strings.Join(updated.ApprovedCapabilities, ",") != "storage.read" || strings.Join(updated.MissingCapabilities, ",") != "messages.send" || !updated.Enabled {
		t.Fatalf("update must keep approvals and not auto-approve: %+v", updated)
	}
	after, _ := ResolveChannelAppInstance(instance.ID)
	if after.Generation == before.Generation || after.Package.PublicHash == before.Package.PublicHash {
		t.Fatal("code update must change generation")
	}
	other := basicAppEntries("other")
	if _, err := UpdateWorldChannelAppSource(t.Context(), "O", "W", app.ID, ChannelAppImportSource{ZipPath: writeEmbedZip(t, other)}); !errors.Is(err, ErrChannelAppInvalid) {
		t.Fatalf("different app id accepted as update: %v", err)
	}

	// Platform template: worlds following it switch code with the template.
	template := &model.ChannelIFormTemplateModel{Name: "Dice board", Enabled: true}
	template.ID = utils.NewID()
	if err := model.GetDB().Create(template).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := SetChannelIFormTemplatePackage(t.Context(), "admin", template.ID, writeEmbedZip(t, basicAppEntries("dice"))); err != nil {
		t.Fatal(err)
	}
	resolved, err := ResolveChannelIFormTemplate("platform:" + template.ID)
	if err != nil || resolved.Installable {
		t.Fatalf("app templates must not install as plain iForms: %+v %v", resolved, err)
	}
	fromTemplate, err := ImportWorldChannelApp(t.Context(), "O", "W", ChannelAppImportSource{TemplateRef: "platform:" + template.ID})
	if err != nil || fromTemplate.Source != "template" || fromTemplate.AppID != "dice" {
		t.Fatalf("template import: %+v %v", fromTemplate, err)
	}
	firstHash := fromTemplate.PackageHash
	next := basicAppEntries("dice")
	next[2].Body = []byte("console.log('v2')")
	if _, err := SetChannelIFormTemplatePackage(t.Context(), "admin", template.ID, writeEmbedZip(t, next)); err != nil {
		t.Fatal(err)
	}
	followed, _ := GetWorldChannelApp("O", "W", fromTemplate.ID)
	if followed.PackageHash == firstHash || followed.PackageHash == "" {
		t.Fatal("template-following app must use the template's current package")
	}
	if _, err := SetChannelIFormTemplatePackage(t.Context(), "admin", template.ID, writeEmbedZip(t, basicAppEntries("not-dice"))); !errors.Is(err, ErrChannelAppInvalid) {
		t.Fatalf("template app id changed: %v", err)
	}
	if path, name, err := ExportWorldChannelApp("O", "W", fromTemplate.ID); err != nil || path == "" || !strings.HasPrefix(name, "dice") {
		t.Fatalf("export: %s %s %v", path, name, err)
	}
	if _, _, err := ExportWorldChannelApp("M1", "W", fromTemplate.ID); !errors.Is(err, ErrChannelAppPermission) {
		t.Fatalf("member exported: %v", err)
	}
	list, err := ListWorldChannelApps("M1", "W")
	if err != nil || len(list) != 2 {
		t.Fatalf("members can list world apps: %v %v", len(list), err)
	}
	for _, item := range list {
		if item.Config != nil || item.ConfigSchema != nil || item.SecretsConfigured != nil || item.CanManage {
			t.Fatal("members must not see configuration")
		}
	}
	if _, err := ListWorldChannelApps("X", "W"); !errors.Is(err, ErrChannelAppPermission) {
		t.Fatalf("outsider listed apps: %v", err)
	}
}

func TestChannelAppConfigAndSecretsStayServerSide(t *testing.T) {
	channelAppFixture(t)
	app, err := importTestApp(t, "O", "cfg", func(m map[string]any) {
		m["configSchema"] = map[string]any{
			"rounds": map[string]any{"type": "number", "default": 3},
			"token":  map[string]any{"type": "string", "secret": true, "required": true},
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(app.ConfigMissing, ",") != "token" || app.Config["rounds"] != float64(3) {
		t.Fatalf("config defaults/missing: %+v", app)
	}
	secret := "s3cr3t"
	app, err = PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Config: map[string]any{"rounds": float64(5)}, Secrets: map[string]*string{"token": &secret}})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(app)
	if strings.Contains(string(data), secret) || !app.SecretsConfigured["token"] || len(app.ConfigMissing) != 0 {
		t.Fatalf("secret leaked or not recorded: %s", data)
	}
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Config: map[string]any{"rounds": "five"}}); !errors.Is(err, ErrChannelAppInvalid) {
		t.Fatalf("type mismatch accepted: %v", err)
	}
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Config: map[string]any{"token": "plain"}}); !errors.Is(err, ErrChannelAppInvalid) {
		t.Fatalf("secret set through config: %v", err)
	}
	enabled := true
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	instance, _ := CreateChannelAppInstance("O", "W", app.ID, ChannelAppInstanceRequest{Scope: "world"})
	views, _ := ListEffectiveChannelIForms("C1")
	view := findAppView(views, instance.ID)
	data, _ = json.Marshal(view)
	if strings.Contains(string(data), secret) {
		t.Fatal("secret leaked into channel view")
	}
}

// Legacy URL, inline HTML and builtin-template forms keep their views and
// namespaces next to channel app instances.
func TestChannelAppLegacyFormsKeepTheirViews(t *testing.T) {
	channelAppFixture(t)
	app, err := importTestApp(t, "O", "board", nil)
	if err != nil {
		t.Fatal(err)
	}
	enabled := true
	if _, err := PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Enabled: &enabled, ApprovedCapabilities: &[]string{"storage.read"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateChannelAppInstance("O", "W", app.ID, ChannelAppInstanceRequest{Scope: "world"}); err != nil {
		t.Fatal(err)
	}
	policy := model.ChannelIFormBridgePolicy{Enabled: true, Capabilities: []string{"storage.read"}}
	urlForm := &model.ChannelIFormModel{ChannelID: "C1", Name: "url", Url: "https://legacy.test/page", BridgePolicy: policy}
	htmlForm := &model.ChannelIFormModel{ChannelID: "C1", Name: "html", EmbedCode: "<p>inline</p><script>SealChatEmbed.connect()</script>", BridgePolicy: policy}
	builtinForm := &model.ChannelIFormModel{ChannelID: "C1", Name: "builtin", TemplateRef: "builtin:channel-embed-api-demo"}
	for _, form := range []*model.ChannelIFormModel{urlForm, htmlForm, builtinForm} {
		if err := model.ChannelIFormCreate(form); err != nil {
			t.Fatal(err)
		}
	}
	views, err := ListEffectiveChannelIForms("C1")
	if err != nil {
		t.Fatal(err)
	}
	urlView, htmlView, builtinView := findAppView(views, urlForm.ID), findAppView(views, htmlForm.ID), findAppView(views, builtinForm.ID)
	if urlView == nil || htmlView == nil || builtinView == nil {
		t.Fatal("legacy forms missing from effective list")
	}
	if urlView.App != nil || urlView.Url != "https://legacy.test/page" || !urlView.BridgePolicy.Enabled {
		t.Fatalf("URL iframe changed: %+v", urlView.ChannelIFormModel)
	}
	if htmlView.App != nil || htmlView.EmbedCode != htmlForm.EmbedCode || htmlView.Url != "" {
		t.Fatalf("inline HTML changed: %+v", htmlView.ChannelIFormModel)
	}
	if builtinView.App != nil || !strings.HasPrefix(builtinView.Url, "/api/v1/channel-embed-tools/builtin/channel-embed-api-demo/assets/") {
		t.Fatalf("builtin template resolution changed: %+v", builtinView.ChannelIFormModel)
	}
	scope, err := ResolveChannelExtensionScope("O", "C1", ChannelExtensionScope{Type: "iform", ID: htmlForm.ID}, "storage.read", false, nil)
	if err != nil || scope.App != nil || scope.StorageOwner.Kind != model.StorageOwnerLegacyChannel || scope.StorageOwner.NamespaceKey != htmlForm.ID {
		t.Fatalf("inline HTML scope changed: %+v %v", scope, err)
	}
}
