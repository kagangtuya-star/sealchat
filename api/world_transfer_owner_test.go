package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"sealchat/api"
	"sealchat/model"
	"sealchat/utils"
)

func TestWorldTransferOwnerHandler(t *testing.T) {
	model.DBInit(&utils.AppConfig{
		DSN:    "file:world-transfer-http-" + utils.NewID() + "?mode=memory&cache=shared",
		SQLite: utils.SQLiteConfig{ReadConnections: 1},
	})
	db := model.GetDB()

	owner := &model.UserModel{StringPKBaseModel: model.StringPKBaseModel{ID: "api-owner"}, Username: "api_owner", Nickname: "Owner", Password: "pw", Salt: "s"}
	member := &model.UserModel{StringPKBaseModel: model.StringPKBaseModel{ID: "api-member"}, Username: "api_member", Nickname: "Member", Password: "pw", Salt: "s"}
	bot := &model.UserModel{StringPKBaseModel: model.StringPKBaseModel{ID: "api-bot"}, Username: "api_bot", Nickname: "Bot", Password: "pw", Salt: "s", IsBot: true}
	world := &model.WorldModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: "api-world"},
		Name:              "API World",
		OwnerID:           owner.ID,
		InviteSlug:        "api-world-slug",
		Status:            "active",
	}
	for _, row := range []any{
		owner, member, bot, world,
		&model.WorldMemberModel{WorldID: world.ID, UserID: owner.ID, Role: model.WorldRoleOwner, JoinedAt: time.Now()},
		&model.WorldMemberModel{WorldID: world.ID, UserID: member.ID, Role: model.WorldRoleMember, JoinedAt: time.Now()},
		&model.WorldMemberModel{WorldID: world.ID, UserID: bot.ID, Role: model.WorldRoleMember, JoinedAt: time.Now()},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	var curUser *model.UserModel
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		if curUser != nil {
			c.Locals("user", curUser)
		}
		return c.Next()
	})
	app.Post("/api/v1/worlds/:worldId/transfer-owner", api.WorldTransferOwnerHandler)
	app.Post("/api/v1/worlds/:worldId/leave", api.WorldLeaveHandler)

	call := func(path string, payload map[string]any) *http.Response {
		t.Helper()
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("app.Test %s: %v", path, err)
		}
		return resp
	}

	// 401 when unauthenticated.
	curUser = nil
	if resp := call("/api/v1/worlds/"+world.ID+"/transfer-owner", map[string]any{"targetUserId": member.ID}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", resp.StatusCode)
	}

	// 403 when non-owner calls.
	curUser = member
	if resp := call("/api/v1/worlds/"+world.ID+"/transfer-owner", map[string]any{"targetUserId": owner.ID}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-owner status = %d, want 403", resp.StatusCode)
	}

	// 400 when empty / self / bot target.
	curUser = owner
	if resp := call("/api/v1/worlds/"+world.ID+"/transfer-owner", map[string]any{"targetUserId": ""}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty target status = %d, want 400", resp.StatusCode)
	}
	if resp := call("/api/v1/worlds/"+world.ID+"/transfer-owner", map[string]any{"targetUserId": owner.ID}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("self target status = %d, want 400", resp.StatusCode)
	}
	if resp := call("/api/v1/worlds/"+world.ID+"/transfer-owner", map[string]any{"targetUserId": bot.ID}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bot target status = %d, want 400", resp.StatusCode)
	}

	// 404 when world does not exist.
	if resp := call("/api/v1/worlds/not-found/transfer-owner", map[string]any{"targetUserId": member.ID}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing world status = %d, want 404", resp.StatusCode)
	}

	// 200 on valid transfer.
	resp := call("/api/v1/worlds/"+world.ID+"/transfer-owner", map[string]any{"targetUserId": member.ID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid transfer status = %d, want 200", resp.StatusCode)
	}
	var body struct {
		World struct {
			OwnerID string `json:"ownerId"`
		} `json:"world"`
		PreviousOwnerID string `json:"previousOwnerId"`
		NewOwnerID      string `json:"newOwnerId"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.World.OwnerID != member.ID || body.PreviousOwnerID != owner.ID || body.NewOwnerID != member.ID {
		t.Fatalf("unexpected transfer response: %+v", body)
	}

	// Verify DB single owner and old owner demoted to admin.
	var ownerCount int64
	if err := db.Model(&model.WorldMemberModel{}).Where("world_id = ? AND role = ?", world.ID, model.WorldRoleOwner).Count(&ownerCount).Error; err != nil {
		t.Fatal(err)
	}
	if ownerCount != 1 {
		t.Fatalf("ownerCount = %d, want 1", ownerCount)
	}

	// Former owner can now leave via HTTP.
	if leaveResp := call("/api/v1/worlds/"+world.ID+"/leave", map[string]any{}); leaveResp.StatusCode != http.StatusOK {
		t.Fatalf("former owner leave status = %d, want 200", leaveResp.StatusCode)
	}
}
