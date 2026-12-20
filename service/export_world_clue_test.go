package service

import (
	"testing"
	"time"

	"sealchat/model"
	"sealchat/protocol"
	"sealchat/utils"
)

type worldClueTestUsers struct {
	worldID, owner, admin, memberA, memberB, spectator, outsider string
}

func setupWorldClueTest(t *testing.T) worldClueTestUsers {
	t.Helper()
	owner, world, _ := initWorldTheaterServiceTest(t)
	users := worldClueTestUsers{
		worldID:   world,
		owner:     owner,
		admin:     "clue-admin",
		memberA:   "clue-a",
		memberB:   "clue-b",
		spectator: "clue-spectator",
		outsider:  "clue-outsider",
	}
	db := model.GetDB()
	for _, id := range []string{users.owner, users.admin, users.memberA, users.memberB, users.spectator, users.outsider} {
		if err := db.Create(&model.UserModel{
			StringPKBaseModel: model.StringPKBaseModel{ID: id},
			Username:          id,
			Nickname:          "Nick " + id,
			Password:          "pw",
			Salt:              "salt",
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for id, role := range map[string]string{
		users.admin:     model.WorldRoleAdmin,
		users.memberA:   model.WorldRoleMember,
		users.memberB:   model.WorldRoleMember,
		users.spectator: model.WorldRoleSpectator,
	} {
		if err := db.Create(&model.WorldMemberModel{
			StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()},
			WorldID:           world,
			UserID:            id,
			Role:              role,
			JoinedAt:          time.Now(),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	return users
}

func createWorldClueForTest(t *testing.T, users worldClueTestUsers, access string) *protocol.WorldClueAdminDetail {
	t.Helper()
	clue, err := WorldClueCreate(users.worldID, users.owner, WorldClueCreateInput{
		Title: "Ancient Key", Kind: model.WorldClueKindText, ContentFormat: model.WorldClueContentPlain,
		Content: "The shared clue", DefaultAccess: access,
		ManagerNoteFormat: model.WorldClueContentPlain, ManagerNote: "manager secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	return clue
}
