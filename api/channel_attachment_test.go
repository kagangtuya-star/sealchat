package api_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"math/rand"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"golang.org/x/image/webp"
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
	t.Cleanup(func() { _ = app.Shutdown() })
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

func noisyPNGBytes(t *testing.T, width, height int, seed int64) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	rnd := rand.New(rand.NewSource(seed))
	for i := range img.Pix {
		img.Pix[i] = uint8(rnd.Intn(256))
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func copyBundledCWebP(t *testing.T, workDir string) bool {
	t.Helper()
	platform := ""
	name := "cwebp"
	switch runtime.GOOS {
	case "linux":
		if runtime.GOARCH == "amd64" {
			platform = "linux-x64"
		}
	case "windows":
		if runtime.GOARCH == "amd64" {
			platform = "win-x64"
			name = "cwebp.exe"
		}
	}
	if platform == "" {
		return false
	}
	data, err := os.ReadFile(filepath.Join("..", "bin", platform, name))
	if err != nil {
		return false
	}
	dst := filepath.Join(workDir, "bin", platform, name)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return true
}

func TestChannelAttachmentThumb(t *testing.T) {
	workDir := t.TempDir()
	hasEncoder := copyBundledCWebP(t, workDir)
	t.Chdir(workDir)
	model.DBInit(&utils.AppConfig{DSN: "file:assets-thumb-" + utils.NewID() + "?mode=memory&cache=shared", SQLite: utils.SQLiteConfig{ReadConnections: 1}})
	old := service.GetStorageManager()
	t.Cleanup(func() { service.ActivateStorageManager(old) })
	if _, err := service.InitStorageManager(utils.StorageConfig{Mode: utils.StorageModeLocal, Local: utils.LocalStorageConfig{UploadDir: filepath.Join(workDir, "upload"), TempDir: workDir}}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.WorldModel{StringPKBaseModel: model.StringPKBaseModel{ID: "W"}, Name: "W", Status: "active", InviteSlug: "asset-thumb-test"},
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
	t.Cleanup(func() { _ = app.Shutdown() })
	app.Post("/assets/:action", func(c *fiber.Ctx) error {
		c.Locals("user", &model.UserModel{StringPKBaseModel: model.StringPKBaseModel{ID: "U"}})
		return api.ChannelAttachmentAction(c)
	})
	app.Get("/attachment/:id", api.AttachmentGet)
	app.Get("/attachment/:id/thumb", api.AttachmentThumb)

	upload := func(action, id, filename, contentType string, payload []byte, revision int) service.ChannelAssetInfo {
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
		if payload != nil {
			part, err := form.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="file"; filename="` + filename + `"`}, "Content-Type": {contentType}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write(payload); err != nil {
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
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("%s: %d %s %v", action, res.StatusCode, data, err)
		}
		var info service.ChannelAssetInfo
		if err := json.Unmarshal(data, &info); err != nil {
			t.Fatal(err)
		}
		return info
	}

	getThumb := func(t *testing.T, id string) (int, string, string, []byte) {
		t.Helper()
		res, err := app.Test(httptest.NewRequest("GET", "/attachment/"+id+"/thumb?size=160", nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, res.Header.Get("Content-Type"), res.Header.Get("Cache-Control"), data
	}

	// 1. Non-image managed attachment falls back to AttachmentGet.
	textCreated := upload("uploadFile", "", "note.txt", "text/plain", bytes.Repeat([]byte("hello"), 8000), 0)
	status, ct, cc, body := getThumb(t, textCreated.AttachmentID)
	if status != 200 || cc != "no-store" || !bytes.HasPrefix(body, []byte("hello")) {
		t.Fatalf("text fallback failed: status=%d ct=%s cc=%s len=%d", status, ct, cc, len(body))
	}

	small := noisyPNGBytes(t, 32, 32, 1)
	smallAsset := upload("uploadImage", "", "small.png", "image/png", small, 0)
	if status, ct, cc, data := getThumb(t, smallAsset.AttachmentID); status != 200 || ct != "image/png" || cc != "no-store" || !bytes.Equal(data, small) {
		t.Fatal("small PNG was not served unchanged")
	}

	// 2. Large image generates WebP thumbnail with no-store cache policy.
	firstImg := noisyPNGBytes(t, 240, 240, 1)
	if len(firstImg) < 30*1024 {
		t.Fatalf("expected fixture >= 30KB, got %d", len(firstImg))
	}
	// Insert the animation and first frame controls immediately after IHDR.
	var apng bytes.Buffer
	apng.Write(firstImg[:33])
	chunk := func(kind string, data []byte) {
		apng.Write(binary.BigEndian.AppendUint32(nil, uint32(len(data))))
		payload := append([]byte(kind), data...)
		apng.Write(payload)
		apng.Write(binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(payload)))
	}
	chunk("acTL", []byte{0, 0, 0, 1, 0, 0, 0, 0})
	frame := make([]byte, 26)
	copy(frame[4:12], firstImg[16:24])
	chunk("fcTL", frame)
	apng.Write(firstImg[33:])
	animated := upload("uploadImage", "", "animated.png", "image/png", apng.Bytes(), 0)
	var record model.AttachmentModel
	if err := model.GetDB().First(&record, "id = ?", animated.AttachmentID).Error; err != nil || !record.IsAnimated {
		t.Fatalf("missing APNG flag: %v", err)
	}
	for _, legacy := range []bool{false, true} {
		if legacy {
			if err := model.GetDB().Model(&record).UpdateColumn("is_animated", false).Error; err != nil {
				t.Fatal(err)
			}
		}
		if status, ct, cc, data := getThumb(t, animated.AttachmentID); status != 200 || ct != "image/png" || cc != "no-store" || !bytes.Equal(data, apng.Bytes()) {
			t.Fatalf("APNG was not served unchanged (legacy=%v)", legacy)
		}
	}

	imgCreated := upload("uploadImage", "", "map.png", "image/png", firstImg, 0)
	status, ct, cc, firstThumb := getThumb(t, imgCreated.AttachmentID)
	if status != 200 || cc != "no-store" {
		t.Fatalf("image thumb failed: status=%d ct=%s cc=%s", status, ct, cc)
	}
	if hasEncoder && (ct != "image/webp" || bytes.Equal(firstThumb, firstImg) || len(firstThumb) >= len(firstImg)) {
		t.Fatalf("expected compressed webp thumbnail, got ct=%s len=%d (orig=%d)", ct, len(firstThumb), len(firstImg))
	}

	// 3. Replacing image invalidates old thumbnail via hash-keyed cache.
	secondImg := noisyPNGBytes(t, 240, 240, 99)
	upload("replace", imgCreated.AttachmentID, "map-v2.png", "image/png", secondImg, 1)
	status, ct, cc, secondThumb := getThumb(t, imgCreated.AttachmentID)
	if status != 200 || cc != "no-store" || bytes.Equal(firstThumb, secondThumb) {
		t.Fatalf("replaced thumb stale or failed: status=%d ct=%s cc=%s same=%v", status, ct, cc, bytes.Equal(firstThumb, secondThumb))
	}

	// 4. Deleting attachment makes /thumb return 404.
	upload("delete", imgCreated.AttachmentID, "", "", nil, 2)
	status, _, _, _ = getThumb(t, imgCreated.AttachmentID)
	if status != 404 {
		t.Fatalf("expected 404 after delete, got %d", status)
	}

	t.Run("S3 concurrent generation and cache hit", func(t *testing.T) {
		if !hasEncoder {
			t.Skip("bundled cwebp unavailable")
		}
		var reads atomic.Int32
		var objects sync.Map
		const key = model.ChannelAttachmentPrefix + "remote-map"
		objects.Store("/thumb-test/"+key, firstImg)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"thumb-test"`)
			switch r.Method {
			case http.MethodPut:
				data, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				objects.Store(r.URL.Path, data)
				return
			case http.MethodDelete:
				objects.Delete(r.URL.Path)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			data, ok := objects.Load(r.URL.Path)
			if !ok {
				http.NotFound(w, r)
				return
			}
			if r.Method == http.MethodGet && r.URL.Path == "/thumb-test/"+key {
				reads.Add(1)
			}
			http.ServeContent(w, r, r.URL.Path, time.Unix(1700000000, 0), bytes.NewReader(data.([]byte)))
		}))
		defer server.Close()
		if _, err := service.InitStorageManager(utils.StorageConfig{
			Mode:  utils.StorageModeS3,
			Local: utils.LocalStorageConfig{UploadDir: filepath.Join(workDir, "upload"), TempDir: workDir},
			S3:    utils.S3StorageConfig{Enabled: true, Endpoint: strings.TrimPrefix(server.URL, "http://"), Bucket: "thumb-test", Region: "test", ForcePathStyle: true},
		}); err != nil {
			t.Fatal(err)
		}
		remote := model.AttachmentModel{StringPKBaseModel: model.StringPKBaseModel{ID: "remote-map"}, StorageType: model.StorageS3,
			ObjectKey: key, Size: int64(len(firstImg)), MimeType: "image/png"}
		if err := model.GetDB().Create(&remote).Error; err != nil {
			t.Fatal(err)
		}
		check := func(t *testing.T) {
			status, ct, cc, data := getThumb(t, remote.ID)
			img, err := webp.Decode(bytes.NewReader(data))
			if status != 200 || ct != "image/webp" || cc != "no-store" || err != nil || img.Bounds().Size() != image.Pt(160, 160) {
				t.Fatalf("invalid S3 thumbnail: %d %s %s %v", status, ct, cc, err)
			}
		}
		t.Run("cold", func(t *testing.T) {
			for range 8 {
				t.Run("request", func(t *testing.T) { t.Parallel(); check(t) })
			}
		})
		check(t)
		if reads.Load() != 1 {
			t.Fatalf("expected one S3 download, got %d", reads.Load())
		}
	})
}
