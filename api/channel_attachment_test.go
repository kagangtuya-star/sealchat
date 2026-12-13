package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"net/textproto"
	"testing"

	"github.com/gofiber/fiber/v2"
	"sealchat/api"
	"sealchat/model"
	"sealchat/pm"
	"sealchat/service"
	"sealchat/utils"
)

func TestChannelAttachmentHTTP(t *testing.T) {
	model.DBInit(&utils.AppConfig{DSN: "file:assets-http-" + utils.NewID() + "?mode=memory&cache=shared", SQLite: utils.SQLiteConfig{ReadConnections: 1}})
	old := service.GetStorageManager()
	t.Cleanup(func() { service.ActivateStorageManager(old) })
	if _, err := service.InitStorageManager(utils.StorageConfig{Mode: utils.StorageModeLocal, Local: utils.LocalStorageConfig{UploadDir: t.TempDir(), TempDir: t.TempDir()}}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.WorldModel{StringPKBaseModel: model.StringPKBaseModel{ID: "W"}, Name: "W", Status: "active", InviteSlug: "asset-test"},
		&model.WorldMemberModel{WorldID: "W", UserID: "U", Role: model.WorldRoleOwner},
		&model.ChannelModel{StringPKBaseModel: model.StringPKBaseModel{ID: "C"}, WorldID: "W", PermType: "public", Status: "active"},
		&model.ChannelRoleModel{StringPKBaseModel: model.StringPKBaseModel{ID: "ch-C-assets"}, ChannelID: "C"},
		&model.UserRoleMappingModel{RoleType: "channel", UserID: "U", RoleID: "ch-C-assets"},
		&model.ChannelIFormModel{StringPKBaseModel: model.StringPKBaseModel{ID: "F"}, ChannelID: "C", BridgePolicy: model.ChannelIFormBridgePolicy{Enabled: true, Capabilities: []string{"attachments.upload", "attachments.replace", "attachments.delete"}}},
	} {
		if err := model.GetDB().Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	pm.Init()
	app := fiber.New()
	app.Post("/assets/:action", func(c *fiber.Ctx) error {
		c.Locals("user", &model.UserModel{StringPKBaseModel: model.StringPKBaseModel{ID: "U"}})
		return api.ChannelAttachmentAction(c)
	})
	app.Get("/attachment/:id", api.AttachmentGet)
	call := func(action, id, content string, revision, status int) service.ChannelAssetInfo {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		meta := fiber.Map{"channelId": "C", "scope": fiber.Map{"type": "iform", "id": "F"}, "attachmentId": id}
		if revision > 0 {
			meta["ifRevision"] = revision
		}
		raw, _ := json.Marshal(meta)
		if err := form.WriteField("request", string(raw)); err != nil {
			t.Fatal(err)
		}
		if content != "" {
			part, err := form.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="file"; filename="a.txt"`}, "Content-Type": {"text/plain"}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = io.WriteString(part, content); err != nil {
				t.Fatal(err)
			}
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/assets/"+action, &body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Authorization", "fixture")
		res, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("%s: %d %s %v", action, res.StatusCode, data, err)
		}
		var info service.ChannelAssetInfo
		if err = json.Unmarshal(data, &info); err != nil {
			t.Fatal(err)
		}
		return info
	}
	call("uploadImage", "", "bad", 0, 400)
	created := call("uploadFile", "", "old", 0, 200)
	id := created.AttachmentID
	if id == "" || created.Revision != 1 {
		t.Fatal(created)
	}
	call("get", id, "", 0, 403)
	call("replace", id, "new", 1, 200)
	call("delete", id, "", 1, 409)
	res, err := app.Test(httptest.NewRequest("GET", "/attachment/"+id, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil || string(data) != "new" || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatal(string(data), err)
	}
	call("delete", id, "", 2, 200)
	call("delete", id, "", 2, 404)
}
