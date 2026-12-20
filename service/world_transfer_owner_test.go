package service_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/service"
	"sealchat/utils"
)

func initTransferTestDB(t *testing.T) {
	t.Helper()
	cfg := &utils.AppConfig{
		DSN: fmt.Sprintf("file:world-transfer-test-%s?mode=memory&cache=shared", utils.NewID()),
		SQLite: utils.SQLiteConfig{
			EnableWAL:       false,
			TxLockImmediate: false,
			ReadConnections: 1,
			OptimizeOnInit:  false,
		},
	}
	model.DBInit(cfg)
	pm.Init()
}

func createTransferTestUser(t *testing.T, id, username string, isBot, disabled bool) *model.UserModel {
	t.Helper()
	u := &model.UserModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: id},
		Username:          username,
		Nickname:          username,
		Password:          "pw",
		Salt:              "salt",
		IsBot:             isBot,
		Disabled:          disabled,
	}
	if err := model.GetDB().Create(u).Error; err != nil {
		t.Fatalf("create user %s: %v", id, err)
	}
	return u
}

func assertSingleWorldOwner(t *testing.T, worldID, wantOwnerID string) {
	t.Helper()
	db := model.GetDB()
	var world model.WorldModel
	if err := db.Where("id = ?", worldID).First(&world).Error; err != nil {
		t.Fatalf("load world: %v", err)
	}
	if world.OwnerID != wantOwnerID {
		t.Fatalf("worlds.owner_id = %q, want %q", world.OwnerID, wantOwnerID)
	}
	var owners []model.WorldMemberModel
	if err := db.Where("world_id = ? AND role = ?", worldID, model.WorldRoleOwner).Find(&owners).Error; err != nil {
		t.Fatalf("query world owners: %v", err)
	}
	if len(owners) != 1 || owners[0].UserID != wantOwnerID {
		t.Fatalf("world_members owners = %+v, want exactly 1 owner %q", owners, wantOwnerID)
	}
}

func TestWorldTransferOwnerLifecycle(t *testing.T) {
	initTransferTestDB(t)
	db := model.GetDB()

	owner := createTransferTestUser(t, "u-owner", "owner", false, false)
	admin := createTransferTestUser(t, "u-admin", "admin", false, false)
	member := createTransferTestUser(t, "u-member", "member", false, false)
	spectator := createTransferTestUser(t, "u-spectator", "spectator", false, false)
	bot := createTransferTestUser(t, "u-bot", "bot", true, false)
	disabled := createTransferTestUser(t, "u-disabled", "disabled", false, true)
	outsider := createTransferTestUser(t, "u-outsider", "outsider", false, false)

	world := &model.WorldModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: "w-transfer"},
		Name:              "Transfer World",
		OwnerID:           owner.ID,
		Visibility:        model.WorldVisibilityPrivate,
		Status:            "active",
	}
	if err := db.Create(world).Error; err != nil {
		t.Fatal(err)
	}

	channels := []model.ChannelModel{
		{StringPKBaseModel: model.StringPKBaseModel{ID: "ch-pub"}, WorldID: world.ID, Name: "Public", PermType: "public", Status: model.ChannelStatusActive},
		{StringPKBaseModel: model.StringPKBaseModel{ID: "ch-nonpub"}, WorldID: world.ID, Name: "PrivatePerm", PermType: "non-public", Status: model.ChannelStatusActive},
	}
	for _, ch := range channels {
		if err := db.Create(&ch).Error; err != nil {
			t.Fatal(err)
		}
	}

	for _, item := range []struct {
		uid  string
		role string
	}{
		{owner.ID, model.WorldRoleOwner},
		{admin.ID, model.WorldRoleAdmin},
		{member.ID, model.WorldRoleMember},
		{spectator.ID, model.WorldRoleSpectator},
		{bot.ID, model.WorldRoleMember},
		{disabled.ID, model.WorldRoleMember},
	} {
		if _, err := service.WorldJoin(world.ID, item.uid, item.role); err != nil {
			t.Fatalf("join %s: %v", item.uid, err)
		}
	}

	// Non-owners cannot transfer.
	if _, err := service.WorldTransferOwner(world.ID, admin.ID, member.ID); !errors.Is(err, service.ErrWorldPermission) {
		t.Fatalf("admin transfer: got %v, want ErrWorldPermission", err)
	}
	if _, err := service.WorldTransferOwner(world.ID, outsider.ID, member.ID); !errors.Is(err, service.ErrWorldPermission) {
		t.Fatalf("outsider transfer: got %v, want ErrWorldPermission", err)
	}
	// Self / invalid target rejections.
	if _, err := service.WorldTransferOwner(world.ID, owner.ID, owner.ID); !errors.Is(err, service.ErrWorldOwnerTransferSelf) {
		t.Fatalf("self transfer: got %v, want ErrWorldOwnerTransferSelf", err)
	}
	if _, err := service.WorldTransferOwner(world.ID, owner.ID, outsider.ID); !errors.Is(err, service.ErrWorldMemberInvalid) {
		t.Fatalf("outsider target: got %v, want ErrWorldMemberInvalid", err)
	}
	if _, err := service.WorldTransferOwner(world.ID, owner.ID, bot.ID); !errors.Is(err, service.ErrWorldOwnerTransferTarget) {
		t.Fatalf("bot target: got %v, want ErrWorldOwnerTransferTarget", err)
	}
	if _, err := service.WorldTransferOwner(world.ID, owner.ID, disabled.ID); !errors.Is(err, service.ErrWorldOwnerTransferTarget) {
		t.Fatalf("disabled target: got %v, want ErrWorldOwnerTransferTarget", err)
	}
	if _, err := service.WorldTransferOwner("missing-world", owner.ID, member.ID); !errors.Is(err, service.ErrWorldNotFound) {
		t.Fatalf("missing world: got %v, want ErrWorldNotFound", err)
	}

	// Transfer to a spectator promotes them to owner, demotes old owner to admin, and syncs channel admin roles.
	updated, err := service.WorldTransferOwner(world.ID, owner.ID, spectator.ID)
	if err != nil {
		t.Fatalf("transfer to spectator failed: %v", err)
	}
	if updated.OwnerID != spectator.ID {
		t.Fatalf("returned world.OwnerID = %q, want %q", updated.OwnerID, spectator.ID)
	}
	assertSingleWorldOwner(t, world.ID, spectator.ID)

	var oldOwnerRow model.WorldMemberModel
	if err := db.Where("world_id = ? AND user_id = ?", world.ID, owner.ID).First(&oldOwnerRow).Error; err != nil {
		t.Fatalf("load old owner member row: %v", err)
	}
	if oldOwnerRow.Role != model.WorldRoleAdmin {
		t.Fatalf("old owner role = %q, want %q", oldOwnerRow.Role, model.WorldRoleAdmin)
	}

	var specRoles []string
	if err := db.Model(&model.UserRoleMappingModel{}).
		Where("user_id = ? AND role_type = ?", spectator.ID, "channel").
		Pluck("role_id", &specRoles).Error; err != nil {
		t.Fatal(err)
	}
	roleSet := map[string]bool{}
	for _, r := range specRoles {
		roleSet[r] = true
	}
	if !roleSet["ch-ch-pub-admin"] || !roleSet["ch-ch-nonpub-admin"] {
		t.Fatalf("new owner missing synced channel admin roles: %v", specRoles)
	}
	if roleSet["ch-ch-pub-spectator"] || roleSet["ch-ch-nonpub-spectator"] {
		t.Fatalf("new owner still has spectator roles: %v", specRoles)
	}

	// Former owner can no longer transfer, and can now leave the world.
	if _, err := service.WorldTransferOwner(world.ID, owner.ID, member.ID); !errors.Is(err, service.ErrWorldPermission) {
		t.Fatalf("former owner transfer: got %v, want ErrWorldPermission", err)
	}
	if err := service.WorldLeave(world.ID, owner.ID); err != nil {
		t.Fatalf("former owner leave failed: %v", err)
	}

	// New owner can transfer again to another member.
	if _, err := service.WorldTransferOwner(world.ID, spectator.ID, member.ID); err != nil {
		t.Fatalf("second transfer failed: %v", err)
	}
	assertSingleWorldOwner(t, world.ID, member.ID)
	var prevOwnerRow model.WorldMemberModel
	if err := db.Where("world_id = ? AND user_id = ?", world.ID, spectator.ID).First(&prevOwnerRow).Error; err != nil {
		t.Fatal(err)
	}
	if prevOwnerRow.Role != model.WorldRoleAdmin {
		t.Fatalf("previous owner role = %q, want %q", prevOwnerRow.Role, model.WorldRoleAdmin)
	}
}

func TestWorldTransferOwnerCleansStaleExtraOwner(t *testing.T) {
	initTransferTestDB(t)
	db := model.GetDB()

	ownerA := createTransferTestUser(t, "u-a", "owner_a", false, false)
	staleB := createTransferTestUser(t, "u-b", "stale_b", false, false)
	memberC := createTransferTestUser(t, "u-c", "member_c", false, false)

	world := &model.WorldModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: "w-stale"},
		Name:              "Stale Owner World",
		OwnerID:           ownerA.ID,
		Status:            "active",
	}
	if err := db.Create(world).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []model.WorldMemberModel{
		{WorldID: world.ID, UserID: ownerA.ID, Role: model.WorldRoleOwner, JoinedAt: time.Now()},
		{WorldID: world.ID, UserID: staleB.ID, Role: model.WorldRoleOwner, JoinedAt: time.Now()},
		{WorldID: world.ID, UserID: memberC.ID, Role: model.WorldRoleMember, JoinedAt: time.Now()},
	} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	if _, err := service.WorldTransferOwner(world.ID, ownerA.ID, memberC.ID); err != nil {
		t.Fatalf("transfer with stale owner failed: %v", err)
	}
	assertSingleWorldOwner(t, world.ID, memberC.ID)

	for _, uid := range []string{ownerA.ID, staleB.ID} {
		var m model.WorldMemberModel
		if err := db.Where("world_id = ? AND user_id = ?", world.ID, uid).First(&m).Error; err != nil {
			t.Fatal(err)
		}
		if m.Role != model.WorldRoleAdmin {
			t.Fatalf("user %s role = %q, want admin", uid, m.Role)
		}
	}
}

func TestWorldTransferOwnerConcurrentMaintainsSingleOwner(t *testing.T) {
	initTransferTestDB(t)
	db := model.GetDB()

	owner := createTransferTestUser(t, "u-c-owner", "c_owner", false, false)
	targetA := createTransferTestUser(t, "u-c-a", "c_a", false, false)
	targetB := createTransferTestUser(t, "u-c-b", "c_b", false, false)

	world := &model.WorldModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: "w-concurrent"},
		Name:              "Concurrent World",
		OwnerID:           owner.ID,
		Status:            "active",
	}
	if err := db.Create(world).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []model.WorldMemberModel{
		{WorldID: world.ID, UserID: owner.ID, Role: model.WorldRoleOwner, JoinedAt: time.Now()},
		{WorldID: world.ID, UserID: targetA.ID, Role: model.WorldRoleAdmin, JoinedAt: time.Now()},
		{WorldID: world.ID, UserID: targetB.ID, Role: model.WorldRoleMember, JoinedAt: time.Now()},
	} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	var wg sync.WaitGroup
	errs := make([]error, 2)
	targets := []string{targetA.ID, targetB.ID}
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			_, errs[idx] = service.WorldTransferOwner(world.ID, owner.ID, targets[idx])
		}(i)
	}
	close(start)
	wg.Wait()

	successIdx := -1
	successCount := 0
	for i, err := range errs {
		if err == nil {
			successCount++
			successIdx = i
		}
	}
	if successCount != 1 {
		t.Fatalf("expected exactly 1 transfer to succeed, got %d (errs=%v)", successCount, errs)
	}
	assertSingleWorldOwner(t, world.ID, targets[successIdx])

	var oldOwnerRow model.WorldMemberModel
	if err := db.Where("world_id = ? AND user_id = ?", world.ID, owner.ID).First(&oldOwnerRow).Error; err != nil {
		t.Fatal(err)
	}
	if oldOwnerRow.Role != model.WorldRoleAdmin {
		t.Fatalf("old owner role = %q, want admin", oldOwnerRow.Role)
	}
}

func TestListWorldMembersDetailIncludesBotAndDisabled(t *testing.T) {
	initTransferTestDB(t)
	db := model.GetDB()

	owner := createTransferTestUser(t, "u-m-owner", "m_owner", false, false)
	bot := createTransferTestUser(t, "u-m-bot", "m_bot", true, false)
	disabled := createTransferTestUser(t, "u-m-disabled", "m_disabled", false, true)

	world := &model.WorldModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: "w-member-flags"},
		Name:              "Flags World",
		OwnerID:           owner.ID,
		Status:            "active",
	}
	if err := db.Create(world).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []model.WorldMemberModel{
		{WorldID: world.ID, UserID: owner.ID, Role: model.WorldRoleOwner, JoinedAt: time.Now()},
		{WorldID: world.ID, UserID: bot.ID, Role: model.WorldRoleMember, JoinedAt: time.Now()},
		{WorldID: world.ID, UserID: disabled.ID, Role: model.WorldRoleMember, JoinedAt: time.Now()},
	} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	items, total, err := service.ListWorldMembersDetail(world.ID, 1, 20, "")
	if err != nil {
		t.Fatalf("ListWorldMembersDetail failed: %v", err)
	}
	if total != 3 || len(items) != 3 {
		t.Fatalf("got total=%d len=%d, want 3", total, len(items))
	}
	byID := map[string]*service.WorldMemberDetail{}
	for _, item := range items {
		byID[item.UserID] = item
	}
	if !byID[bot.ID].IsBot || byID[bot.ID].Disabled {
		t.Fatalf("bot flags = %+v, want isBot=true disabled=false", byID[bot.ID])
	}
	if byID[disabled.ID].IsBot || !byID[disabled.ID].Disabled {
		t.Fatalf("disabled flags = %+v, want isBot=false disabled=true", byID[disabled.ID])
	}
	if byID[owner.ID].IsBot || byID[owner.ID].Disabled {
		t.Fatalf("owner flags = %+v, want isBot=false disabled=false", byID[owner.ID])
	}
}
