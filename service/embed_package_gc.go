package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"sealchat/model"
	"sealchat/service/storage"
)

const embedPackageGrace = 24 * time.Hour

// Importers hold the read side through reference creation.
var embedReferenceGate sync.RWMutex

func runEmbedPackageGC(ctx context.Context, now time.Time) {
	if err := sweepEmbedPackages(ctx, now); err != nil && ctx.Err() == nil {
		log.Printf("embed-package-gc: sweep incomplete: %v", err)
	}
}

func sweepEmbedPackages(ctx context.Context, now time.Time) error {
	var first error
	var cursor string
	for {
		var hashes []string
		err := model.GetDB().WithContext(ctx).Model(&model.EmbedPackageModel{}).
			Where("hash > ? AND (gc_not_before <> 0 OR (NOT EXISTS (SELECT 1 FROM channel_iform_templates t WHERE t.package_hash = embed_packages.hash) AND NOT EXISTS (SELECT 1 FROM world_channel_apps w WHERE w.package_hash = embed_packages.hash)))", cursor).
			Order("hash").Limit(64).Pluck("hash", &hashes).Error
		if err != nil || len(hashes) == 0 {
			return errors.Join(first, err)
		}
		for _, hash := range hashes {
			if err := sweepEmbedPackage(ctx, now, hash); err != nil && first == nil {
				first = err
			}
		}
		cursor = hashes[len(hashes)-1]
	}
}

func sweepEmbedPackage(ctx context.Context, now time.Time, hash string) error {
	embedReferenceGate.Lock()
	defer embedReferenceGate.Unlock()
	p, err := model.EmbedPackageGetByHash(hash)
	if err != nil || p == nil {
		return err
	}
	lock := embedPublishLock(p.PublicHash)
	lock.Lock()
	defer lock.Unlock()
	db := model.GetDB().WithContext(ctx)
	referenced, err := model.EmbedPackageReferenced(db, hash)
	if err != nil {
		return err
	}
	// Only the immediately preceding package is retained for rollback.
	if !referenced {
		for _, table := range []any{&model.ChannelIFormTemplateModel{}, &model.WorldChannelAppModel{}} {
			var sources []string
			if err := db.Model(table).Where("source_meta_json LIKE ?", "%"+hash+"%").Pluck("source_meta_json", &sources).Error; err != nil {
				return err
			}
			for _, raw := range sources {
				if parseChannelAppSourceMeta(raw).PreviousPackageHash == hash {
					referenced = true
					break
				}
			}
			if referenced {
				break
			}
		}
	}
	channelAppRuntimes.mu.Lock()
	for _, entry := range channelAppRuntimes.entries {
		if entry.packageHash == hash {
			referenced = true
			break
		}
	}
	channelAppRuntimes.mu.Unlock()
	if !referenced {
		// Legacy URL and inline HTML forms can refer directly to a public tree.
		for _, table := range []any{&model.ChannelIFormModel{}, &model.ChannelIFormTemplateModel{}} {
			var count int64
			like := "%" + p.PublicHash + "%"
			if err := db.Model(table).Where("url LIKE ? OR embed_code LIKE ?", like, like).Count(&count).Error; err != nil {
				return err
			}
			if count != 0 {
				referenced = true
				break
			}
		}
	}
	mark := func(value int64) error { return db.Model(p).UpdateColumn("gc_not_before", value).Error }
	if referenced {
		if p.GCNotBefore > 0 {
			return mark(0)
		}
		return nil
	}
	if p.GCNotBefore == 0 {
		return mark(now.Add(embedPackageGrace).UnixMilli())
	}
	if p.GCNotBefore > now.UnixMilli() {
		return nil
	}
	mgr := GetStorageManager()
	if mgr == nil || len(hash) != 64 || !model.ValidEmbedPackageHash(hash) || len(p.PublicHash) != 64 || !model.ValidEmbedPackageHash(p.PublicHash) {
		return errors.New("invalid embed package storage")
	}
	root, err := mgr.EmbedPackagePrivateRoot()
	if err != nil {
		return err
	}
	archive := filepath.Join(root, hash+".zip")
	if archive != p.PrivateArchivePath {
		return errors.New("embed package storage root changed")
	}
	var peers int64
	if err := db.Model(&model.EmbedPackageModel{}).Where("public_hash = ? AND hash <> ?", p.PublicHash, hash).Count(&peers).Error; err != nil {
		return err
	}
	var pub EmbedPublication
	if err := json.Unmarshal([]byte(p.PublicationJSON), &pub); err != nil {
		return err
	}
	remote := peers == 0 && (pub.RemoteStore != "" || pub.RemoteFailed || pub.Backend == storage.BackendS3)
	var files []EmbedPackageFile
	if remote {
		if pub.RemoteStore == "" || pub.RemoteStore != mgr.RemoteObjectStore() {
			return errors.New("original embed package remote storage unavailable")
		}
		for _, file := range EmbedPackagePublicFiles(p) {
			if name, err := normalizeEmbedPackagePath(file.Path); err != nil || name != file.Path {
				return errors.New("invalid embed package public index")
			}
			files = append(files, file)
		}
		sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
		if len(files) == 0 || embedTreeHash("sealchat-embed-public-v1\n", files) != p.PublicHash {
			return errors.New("incomplete embed package public index")
		}
	}
	if err := mark(-1); err != nil {
		return err
	}
	if peers == 0 {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		for _, file := range files {
			key := storage.BuildEmbedAssetObjectKey(p.PublicHash, strings.TrimPrefix(file.Path, channelAppFrontendDirPrefix))
			if err := mgr.Delete(ctx, storage.BackendS3, key); err != nil {
				return errors.New("could not remove remote embed asset")
			}
		}
		if err := mgr.DeletePrefix(ctx, storage.BackendLocal, "embed-assets/v1/"+p.PublicHash); err != nil {
			return err
		}
	}
	if err := os.Remove(archive); err != nil && !os.IsNotExist(err) {
		return err
	}
	return db.Delete(p).Error
}
