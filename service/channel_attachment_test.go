package service_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"sealchat/model"
	"sealchat/service"
	"sealchat/utils"
)

func TestChannelAttachmentDiskLifecycle(t *testing.T) {
	model.DBInit(&utils.AppConfig{DSN: "file:assets-" + utils.NewID() + "?mode=memory&cache=shared", SQLite: utils.SQLiteConfig{ReadConnections: 1}})
	root := t.TempDir()
	old := service.GetStorageManager()
	t.Cleanup(func() { service.ActivateStorageManager(old) })
	if _, err := service.InitStorageManager(utils.StorageConfig{Mode: utils.StorageModeLocal, Local: utils.LocalStorageConfig{UploadDir: filepath.Join(root, "uploads"), TempDir: root}}); err != nil {
		t.Fatal(err)
	}
	scope := &service.ResolvedChannelExtensionScope{StorageOwner: model.LegacyChannelStorageOwner("channel", "app")}
	alice, err := service.NewChannelAssets(scope, "alice", true)
	if err != nil {
		t.Fatal(err)
	}
	bob, _ := service.NewChannelAssets(scope, "bob", true)
	ctx := context.Background()
	save := func(id, text string, revision *uint64) service.ChannelAssetInfo {
		t.Helper()
		temp := filepath.Join(root, utils.NewID())
		if err := os.WriteFile(temp, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		info, err := alice.Mutate(ctx, id, revision, &model.AttachmentModel{Filename: "test.txt", MimeType: "text/plain", Hash: []byte(text), Size: int64(len(text))}, temp)
		if err != nil || info.CleanupPending {
			t.Fatalf("save: %+v %v", info, err)
		}
		return info
	}
	pathFor := func(id string) string {
		t.Helper()
		var row model.AttachmentModel
		if err := model.GetDB().Where("id = ?", id).Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		path, err := service.ResolveLocalAttachmentPath(row.ObjectKey)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	one := save("", "one", nil)
	two := save("", "one", nil)
	first := pathFor(one.AttachmentID)
	if first == pathFor(two.AttachmentID) {
		t.Fatal("managed files shared")
	}
	if hit, err := model.AttachmentFindByHashAndSize([]byte("one"), 3); err != nil || hit != nil {
		t.Fatal("dedup hit", err)
	}
	if n := model.AttachmentsSetDelete([]string{one.AttachmentID}); n != 0 {
		t.Fatal("ordinary delete bypassed ownership")
	}
	if _, err := bob.Mutate(ctx, one.AttachmentID, nil, nil, ""); !errors.Is(err, service.ErrAssetDenied) {
		t.Fatal(err)
	}
	updated := save(one.AttachmentID, "new", &one.Revision)
	if updated.Revision != 2 || updated.AttachmentID != one.AttachmentID {
		t.Fatal(updated)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatal("old file survived", err)
	}
	if _, err := alice.Mutate(ctx, one.AttachmentID, &one.Revision, nil, ""); !errors.Is(err, service.ErrAssetConflict) {
		t.Fatal(err)
	}
	path := pathFor(one.AttachmentID)
	if data, err := os.ReadFile(path); err != nil || string(data) != "new" {
		t.Fatal("wrong replacement", err)
	}
	if info, err := alice.Mutate(ctx, one.AttachmentID, &updated.Revision, nil, ""); err != nil || info.CleanupPending {
		t.Fatal(info, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("deleted file survived", err)
	}
	if items, _, err := alice.List("", 50); err != nil || len(items) != 1 || items[0].AttachmentID != two.AttachmentID {
		t.Fatal(items, err)
	}
}
