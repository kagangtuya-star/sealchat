package service

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/blake2s"
	"gorm.io/gorm"

	"sealchat/model"
	"sealchat/utils"
)

var foregroundWorkers = make(chan struct{}, 2)
var ErrForegroundBusy = errors.New("foreground processors busy")
var ErrForegroundProcessor = errors.New("foreground video processor unavailable")

// Inspect the bytes before accepting a foreground reference. No theater room,
// identity, or theater attachment lifetime is involved.
func UploadGlassForeground(ctx context.Context, userID, channelID string, src io.Reader, limit int64) (*model.ForegroundMedia, error) {
	return uploadOverlayMedia(ctx, userID, channelID, nil, src, limit)
}

func UploadParticleMedia(ctx context.Context, userID, worldID string, src io.Reader, limit int64) (*model.ForegroundMedia, error) {
	if userID == "" {
		return nil, ErrWorldGlassDenied
	}
	if worldID != "" {
		if _, err := WorldGlassAccess(worldID, userID, true); err != nil {
			return nil, err
		}
	}
	return uploadOverlayMedia(ctx, userID, "", &worldID, src, limit)
}

func uploadOverlayMedia(ctx context.Context, userID, channelID string, particleWorld *string, src io.Reader, limit int64) (*model.ForegroundMedia, error) {
	select {
	case foregroundWorkers <- struct{}{}:
		defer func() { <-foregroundWorkers }()
	default:
		return nil, ErrForegroundBusy
	}
	f, err := os.CreateTemp("", "sealchat-foreground-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	hash, _ := blake2s.New256(nil)
	size, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(src, limit+1))
	var head [4096]byte
	n, _ := f.ReadAt(head[:], 0)
	closeErr := f.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	mime, kind := detectTheaterMediaType(head[:n])
	if size > limit || kind == "" || mime == "video/mp4" {
		return nil, ErrWorldGlassInvalid
	}
	proc := NewVisualMediaProcessor(theaterMedia.config, theaterMedia.toolchain, theaterMedia.runner)
	var result *VisualMediaProcessResult
	if mime == "video/webm" || particleWorld != nil {
		if mime == "video/webm" {
			kind = "animated_image"
		}
		result, err = proc.ProcessAppearance(ctx, f.Name(), kind, mime)
	} else {
		var meta theaterMediaMetadata
		meta, err = proc.Probe(ctx, f.Name(), kind, mime)
		result = &VisualMediaProcessResult{Metadata: meta, Outputs: []VisualMediaOutput{visualSourceOutput(VisualMediaOutputDisplay, f.Name(), mime, meta)}}
	}
	if err != nil {
		if classifyTheaterAppearanceError(err) == TheaterAppearanceErrorProcessorUnavailable {
			return nil, ErrForegroundProcessor
		}
		return nil, ErrWorldGlassInvalid
	}
	defer result.Cleanup()
	media := &model.ForegroundMedia{MimeType: mime}
	files := make([]model.AttachmentModel, 0, len(result.Outputs))
	var assets []model.ParticleAsset
	defer func() {
		for _, a := range assets {
			_ = GetStorageManager().Delete(context.Background(), convertModelToBackend(a.StorageType), a.ObjectKey)
		}
	}()
	for _, out := range result.Outputs {
		digest, length := hash.Sum(nil), size
		if !out.IsSource {
			file, err := os.Open(out.Path)
			if err != nil {
				return nil, err
			}
			h, _ := blake2s.New256(nil)
			length, err = io.Copy(h, file)
			file.Close()
			if err != nil {
				return nil, err
			}
			digest = h.Sum(nil)
		}
		var loc *AttachmentLocation
		if particleWorld != nil {
			if length <= 0 || length > limit {
				return nil, ErrWorldGlassInvalid
			}
			loc, err = PersistAttachmentFileForceNew(digest, length, out.Path, out.MimeType, "scene")
		} else {
			loc, err = PersistAttachmentFile(digest, length, out.Path, out.MimeType)
		}
		if err != nil {
			return nil, err
		}
		id := utils.NewID()
		if out.Name == VisualMediaOutputFallback {
			media.FallbackAttachmentID = id
		} else {
			media.AttachmentID = id
			media.MimeType = out.MimeType
		}
		if particleWorld != nil {
			assets = append(assets, model.ParticleAsset{StringPKBaseModel: model.StringPKBaseModel{ID: id}, WorldID: *particleWorld, UserID: userID, Size: length, MimeType: out.MimeType, StorageType: loc.StorageType, ObjectKey: loc.ObjectKey})
			continue
		}
		files = append(files, model.AttachmentModel{
			StringPKBaseModel: model.StringPKBaseModel{ID: id}, UserID: userID, ChannelID: channelID,
			Filename: "foreground." + strings.SplitN(out.MimeType, "/", 2)[1], Hash: digest, Size: length, MimeType: out.MimeType,
			IsAnimated:  out.Name == VisualMediaOutputDisplay && result.Metadata.Kind == "animated_image",
			StorageType: loc.StorageType, ObjectKey: loc.ObjectKey, ExternalURL: loc.ExternalURL,
		})
	}
	if particleWorld != nil {
		expiry := time.Now().Add(particleAssetGrace)
		for i := range assets {
			if *particleWorld != "" {
				assets[i].ExpiresAt = &expiry
			}
			assets[i].IsFallback = assets[i].ID == media.FallbackAttachmentID
			if assets[i].ID == media.AttachmentID {
				assets[i].FallbackID = media.FallbackAttachmentID
			}
		}
		if err := model.GetDB().Create(&assets).Error; err != nil {
			return nil, err
		}
		assets = nil
		return media, nil
	}
	err = model.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&files).Error; err != nil {
			return err
		}
		return tx.Create(media).Error
	})
	return media, err
}
