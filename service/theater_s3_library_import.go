package service

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"

	"sealchat/model"
	audiolibrarybackend "sealchat/service/audio_library_backend"
)

func theaterS3LibraryImportSource(actorID, worldID, channelID, relative string, allowVideo bool) (*TheaterS3LibraryObject, error) {
	object, err := ResolveTheaterS3LibraryObject(actorID, worldID, channelID, relative)
	if err != nil {
		return nil, err
	}
	if object.Kind == "other" || (!allowVideo && object.Kind == "video" && !strings.EqualFold(path.Ext(object.Name), ".webm")) {
		return nil, newTheaterError(TheaterMediaErrorUnsupported, "该文件格式不能用于此处", http.StatusUnsupportedMediaType, nil)
	}
	media := normalizeTheaterMediaConfig(theaterMedia.config)
	maxBytes := media.VideoMaxSizeMB << 20
	if image := media.ImageMaxSizeMB << 20; image > maxBytes {
		maxBytes = image
	}
	if object.Kind == "image" {
		maxBytes = media.ImageMaxSizeMB << 20
	}
	if object.Size <= 0 || object.Size > maxBytes {
		return nil, newTheaterError(TheaterErrorResourceLimitExceeded, "资源文件大小超限", http.StatusRequestEntityTooLarge, map[string]any{"limitBytes": maxBytes})
	}
	return object, nil
}

// ImportTheaterS3LibraryResource streams an object into the normal theater
// resource upload: detection, limits, quota, SHA-256 dedupe and processing are
// unchanged. The created resource has no link back to S3.
func ImportTheaterS3LibraryResource(ctx context.Context, actorID, worldID, channelID string, input TheaterS3LibraryImportInput) (*TheaterResourceUploadResult, error) {
	object, err := theaterS3LibraryImportSource(actorID, worldID, channelID, input.Path, true)
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	readCtx, cancel := context.WithTimeout(ctx, theaterS3LibraryImportTimeout)
	defer cancel()
	reader, err := object.Open(readCtx)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	result, err := CreateTheaterResourceUpload(readCtx, actorID, worldID, channelID, TheaterResourceUploadInput{
		Reader: reader, Size: object.Size, Filename: object.Name, ClientResourceID: input.ClientResourceID,
		MediaKind: input.MediaKind, ProcessingProfile: input.ProcessingProfile, TargetObjectID: input.TargetObjectID,
	})
	if err != nil {
		return nil, theaterS3LibraryImportError(err)
	}
	return result, nil
}

// ImportTheaterS3LibraryAppearanceAsset uses the appearance upload entry, so
// actor, identity and variant ownership checks stay authoritative.
func ImportTheaterS3LibraryAppearanceAsset(ctx context.Context, operatorUserID, channelID string, input TheaterS3LibraryAppearanceImportInput) (*TheaterAppearanceAssetPublic, error) {
	channel, err := model.ChannelGet(strings.TrimSpace(channelID))
	if err != nil || channel == nil || channel.ID == "" || channel.WorldID == "" {
		return nil, newTheaterError(TheaterErrorChannelNotFound, "频道不存在", http.StatusNotFound, nil)
	}
	if _, err := ResolveTheaterAppearanceActor(channel.ID, operatorUserID, input.TargetUserID, input.IdentityID, input.VariantID, input.Purpose); err != nil {
		return nil, err
	}
	object, err := theaterS3LibraryImportSource(operatorUserID, channel.WorldID, channel.ID, input.Path, false)
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	readCtx, cancel := context.WithTimeout(ctx, theaterS3LibraryImportTimeout)
	defer cancel()
	reader, err := object.Open(readCtx)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	asset, err := CreateTheaterAppearanceAssetUpload(readCtx, operatorUserID, channel.ID, TheaterAppearanceAssetUploadInput{
		Reader: reader, Filename: object.Name, Size: object.Size, Purpose: input.Purpose,
		IdentityID: input.IdentityID, VariantID: input.VariantID, TargetUserID: input.TargetUserID,
	})
	if err != nil {
		return nil, theaterS3LibraryImportError(err)
	}
	return asset, nil
}

func theaterS3LibraryImportError(err error) error {
	var theaterErr *TheaterError
	if errors.As(err, &theaterErr) {
		return theaterErr
	}
	if errors.Is(err, audiolibrarybackend.ErrNotFound) || errors.Is(err, audiolibrarybackend.ErrPermission) ||
		errors.Is(err, audiolibrarybackend.ErrUnavailable) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return theaterS3LibraryStoreError(err)
	}
	return err
}
