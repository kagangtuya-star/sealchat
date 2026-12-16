package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"
	"sealchat/model"
	"sealchat/pm"
	library "sealchat/service/audio_library_backend"
	"sealchat/service/storage"
	"sealchat/utils"
)

type boardPlan struct {
	Library bool
	Folder  string
	Items   []boardItem
}

type boardItem struct {
	Ref, NewRef, Key, ETag string
	Size                   int64
	Staged                 *model.AudioAsset
}

func newBoardPlan(j *model.SoundboardCopyJob, file boardFile, refs []string, sources map[string]boardSource) (boardPlan, error) {
	p := boardPlan{Library: AudioLibraryModeIsS3(j.TargetWorldID), Folder: strings.NewReplacer("/", "_", "\\", "_").Replace(file.Board.Name)}
	var cfg audioLibraryRuntimeConfig
	if p.Library {
		var err error
		cfg, _, err = audioLibraryConfig(j.TargetWorldID)
		if err != nil {
			return p, err
		}
	}
	for _, ref := range refs {
		s, ok := sources[ref]
		a := s.asset
		if !ok || a.ObjectKey == "" || a.Size <= 0 || a.TranscodeStatus == model.AudioTranscodePending || !boardSourceExists(a) {
			for _, pad := range file.Board.Pads {
				if pad.AssetID == ref {
					return p, fmt.Errorf("%w：“%s”的素材缺失、无权访问或正在转码", ErrBoardCopyInvalid, pad.Name)
				}
			}
			return p, ErrBoardCopyInvalid
		}
		if GetAudioService() == nil || a.Size > GetAudioService().maxUploadBytes() {
			return p, fmt.Errorf("%w：音频服务不可用或素材过大", ErrBoardCopyInvalid)
		}
		item := boardItem{Ref: ref, NewRef: utils.NewID(), Key: a.ObjectKey, Size: a.Size, ETag: s.etag}
		if p.Library {
			if a.Visibility == model.AudioVisibilityRestricted {
				return p, fmt.Errorf("%w：直读音频库无法保留受限素材的访问权限", ErrBoardCopyInvalid)
			}
			ext := filepath.Ext(a.ObjectKey)
			if !isLikelyAudioKey(a.ObjectKey) {
				return p, fmt.Errorf("%w：目标音频库不支持该文件格式", ErrBoardCopyInvalid)
			}
			key, err := JoinS3LibraryPrefix(cfg.S3Prefix, "音效板/"+p.Folder+"-"+j.ID+"/"+item.NewRef+ext)
			if err != nil {
				return p, ErrBoardCopyInvalid
			}
			item.NewRef, err = BuildS3AudioRef(cfg.S3SourceID, key)
			if err != nil || len(item.NewRef) > 256 {
				return p, fmt.Errorf("%w：目标音频库路径过长", ErrBoardCopyInvalid)
			}
		}
		p.Items = append(p.Items, item)
	}
	return p, nil
}

func boardSourceExists(a model.AudioAsset) bool {
	svc := GetAudioService()
	if svc == nil {
		return false
	}
	if a.StorageType == model.StorageS3 {
		// Direct library references have already been checked with Stat.
		if a.ID == "" {
			return true
		}
		manager := svc.currentObjectStore()
		if manager == nil {
			return false
		}
		ok, err := manager.Exists(context.Background(), storage.BackendS3, a.ObjectKey)
		return err == nil && ok
	}
	path, err := svc.storage.fullPath(a.ObjectKey)
	if err != nil {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() == a.Size
}

func StartSoundboardCopyWorker(ctx context.Context) {
	db := model.GetDB()
	go runPackageQueue(ctx, func() error {
		return db.Where("status IN ? AND updated_at < ?", []string{"completed", "failed"}, time.Now().Add(-7*24*time.Hour)).Delete(&model.SoundboardCopyJob{}).Error
	}, func() error { return nextBoardCopy(ctx) }, "soundboard copy")
}

func nextBoardCopy(ctx context.Context) error {
	db := model.GetDB()
	var j model.SoundboardCopyJob
	// 进度每次落库都续租；中断的任务由下一轮重新领取。
	stale := time.Now().Add(-10 * time.Minute)
	queued := db.Where("(status = ? OR (status = ? AND updated_at < ?))", "pending", "running", stale)
	if err := queued.Session(&gorm.Session{}).Order("created_at, id").Limit(1).Find(&j).Error; err != nil || j.ID == "" {
		return err
	}
	j.Lease = utils.NewID()
	claim := queued.Model(&model.SoundboardCopyJob{}).Where("id = ?", j.ID).Updates(map[string]any{"status": "running", "lease": j.Lease, "updated_at": time.Now()})
	if claim.Error != nil || claim.RowsAffected != 1 {
		return claim.Error
	}
	var p boardPlan
	err := json.Unmarshal([]byte(j.Plan), &p)
	if err == nil {
		err = processBoardCopy(ctx, &j, &p)
	}
	if ctx.Err() != nil {
		return ownedBoardJob(db, &j).Update("status", "pending").Error
	}
	if err == nil {
		return nil
	}
	failure := "声音复制失败，请检查源文件和目标存储后重试"
	var quota *AudioQuotaExceededError
	if errors.Is(err, ErrBoardCopyDenied) || errors.Is(err, ErrBoardCopyInvalid) || errors.As(err, &quota) {
		failure = err.Error()
	}
	update := ownedBoardJob(db, &j).Updates(map[string]any{"status": "failed", "failure": failure, "payload": ""})
	if update.Error != nil || update.RowsAffected != 1 {
		return update.Error
	}
	for i, item := range p.Items {
		if item.Staged != nil {
			audioCleanupPersistedAsset(item.Staged)
		}
		if p.Library && i < j.Completed {
			ref, e := ParseAudioRef(item.NewRef)
			cfg, store, configErr := audioLibraryConfig(j.TargetWorldID)
			if e == nil && configErr == nil && ref.SourceID == cfg.S3SourceID && isWithinAudioPrefix(cfg.S3Prefix, ref.ObjectKey) {
				if e = store.DeleteObjects(ctx, []string{ref.ObjectKey}); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

func ownedBoardJob(db *gorm.DB, j *model.SoundboardCopyJob) *gorm.DB {
	return db.Model(&model.SoundboardCopyJob{}).Where("id = ? AND status = ? AND lease = ?", j.ID, "running", j.Lease)
}

func checkBoardWorlds(j *model.SoundboardCopyJob, p *boardPlan) error {
	if cfg := utils.GetConfig(); cfg != nil && !cfg.Audio.AllowWorldAudioWorkbench && !pm.CanWithSystemRole(j.ActorID, pm.PermModAdmin) {
		return ErrBoardCopyDenied
	}
	if _, err := boardWorld(j.ActorID, j.SourceWorldID, true); err != nil {
		return err
	}
	if _, err := boardWorld(j.ActorID, j.TargetWorldID, false); err != nil {
		return err
	}
	if p.Library != AudioLibraryModeIsS3(j.TargetWorldID) {
		return fmt.Errorf("%w：目标音频库已变更", ErrBoardCopyInvalid)
	}
	return nil
}

func processBoardCopy(ctx context.Context, j *model.SoundboardCopyJob, p *boardPlan) error {
	if err := checkBoardWorlds(j, p); err != nil {
		return err
	}
	var file boardFile
	if err := json.Unmarshal([]byte(j.Payload), &file); err != nil {
		return err
	}
	refs, err := file.refs()
	if err != nil || len(refs) != len(p.Items) {
		return ErrBoardCopyInvalid
	}
	sources, err := boardSources(j.ActorID, j.SourceWorldID, refs)
	if err != nil {
		return err
	}
	mapping := map[string]string{}
	for i := range p.Items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		item := &p.Items[i]
		s := sources[item.Ref]
		if s.asset.ObjectKey != item.Key || s.asset.Size != item.Size || s.etag != item.ETag {
			return fmt.Errorf("%w：源素材已变更", ErrBoardCopyInvalid)
		}
		mapping[item.Ref] = item.NewRef
		if i < j.Completed {
			continue
		}
		for attempt := 0; attempt < 2; attempt++ {
			err = stageBoardAudio(ctx, j, p.Library, item, s.asset)
			if err == nil || ctx.Err() != nil {
				break
			}
		}
		if err != nil {
			return err
		}
		j.Completed = i + 1
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		res := ownedBoardJob(model.GetDB(), j).Where("completed = ?", i).Updates(map[string]any{"completed": j.Completed, "plan": string(raw)})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
	}
	for i, pad := range file.Board.Pads {
		file.Board.Pads[i].AssetID = mapping[pad.AssetID]
	}
	result, err := json.Marshal(file)
	if err != nil {
		return err
	}
	if err = checkBoardWorlds(j, p); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return publishBoardCopy(j, p, string(result))
}

func stageBoardAudio(ctx context.Context, j *model.SoundboardCopyJob, external bool, item *boardItem, a model.AudioAsset) error {
	svc := GetAudioService()
	if svc == nil {
		return ErrBoardCopyInvalid
	}
	if external {
		cfg, store, err := audioLibraryConfig(j.TargetWorldID)
		if err != nil {
			return err
		}
		ref, err := ParseAudioRef(item.NewRef)
		if err != nil || ref.SourceID != cfg.S3SourceID || !isWithinAudioPrefix(cfg.S3Prefix, ref.ObjectKey) {
			return ErrBoardCopyDenied
		}
		if a.StorageType == model.StorageS3 {
			_, err = store.Copy(ctx, a.ObjectKey, ref.ObjectKey, item.ETag)
			return err
		}
		path, err := svc.storage.fullPath(a.ObjectKey)
		if err != nil {
			return err
		}
		_, err = store.Put(ctx, library.UploadInput{ObjectKey: ref.ObjectKey, LocalPath: path, ContentType: mime.TypeByExtension(filepath.Ext(path))})
		return err
	}
	path, err := svc.storage.fullPath(a.ObjectKey)
	if err != nil {
		return err
	}
	if a.StorageType == model.StorageS3 {
		manager := svc.currentObjectStore()
		if manager == nil {
			return ErrAudioLibraryUnavailable
		}
		dir, e := os.MkdirTemp(svc.cfg.TempDir, "board-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(dir)
		path = filepath.Join(dir, "audio"+filepath.Ext(a.ObjectKey))
		if err = manager.DownloadToPath(ctx, storage.BackendS3, a.ObjectKey, path); err != nil {
			return err
		}
	}
	item.Staged, err = svc.importFromPath(path, AudioUploadOptions{reservedID: item.NewRef, Name: a.Name, Visibility: a.Visibility, Description: a.Description, Tags: a.Tags, CreatedBy: j.ActorID, Scope: model.AudioScopeWorld, WorldID: &j.TargetWorldID})
	return err
}

// 文件先暂存，素材、文件夹与待接收结果在同一事务内发布。
func publishBoardCopy(j *model.SoundboardCopyJob, p *boardPlan, result string) error {
	var assets []*model.AudioAsset
	var size int64
	for _, item := range p.Items {
		if !p.Library {
			if item.Staged == nil {
				return ErrBoardCopyInvalid
			}
			size += item.Staged.Size
			assets = append(assets, item.Staged)
		}
	}
	err := withAudioQuotaUserLock(j.ActorID, func() error {
		if size > 0 {
			q, err := GetAudioQuotaSummary(j.ActorID)
			if err != nil {
				return err
			}
			if q.Limited && q.QuotaBytes != nil && size+q.UsedBytes > *q.QuotaBytes {
				return &AudioQuotaExceededError{UsedBytes: q.UsedBytes, QuotaBytes: *q.QuotaBytes, IncomingBytes: size}
			}
		}
		return model.GetDB().Transaction(func(tx *gorm.DB) error {
			if len(assets) > 0 {
				var parent *string
				path := ""
				for _, name := range []string{"音效板", p.Folder} {
					path = buildFolderPath(path, name)
					f := model.AudioFolder{Name: name, ParentID: parent, Path: path, Scope: model.AudioScopeWorld, WorldID: &j.TargetWorldID, CreatedBy: j.ActorID, UpdatedBy: j.ActorID}
					if err := tx.Where("scope = ? AND world_id = ? AND path = ? AND deleted_at IS NULL", f.Scope, j.TargetWorldID, path).FirstOrCreate(&f).Error; err != nil {
						return err
					}
					parent = &f.ID
				}
				for _, a := range assets {
					a.FolderID = parent
				}
				if err := tx.Create(&assets).Error; err != nil {
					return err
				}
			}
			res := ownedBoardJob(tx, j).Updates(map[string]any{"status": "ready", "payload": result, "plan": ""})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return gorm.ErrRecordNotFound
			}
			return nil
		})
	})
	if err == nil {
		for _, a := range assets {
			if a.TranscodeStatus == model.AudioTranscodePending {
				GetAudioService().scheduleTranscode(a.ID, a.ObjectKey)
			}
		}
	}
	return err
}
