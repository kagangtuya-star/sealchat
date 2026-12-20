package storage

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"sealchat/utils"
)

type localBackend struct {
	attachmentRoot string
	audioRoot      string
	fontRoot       string
}

// Embed public trees and private app packages live beside the upload root and
// are never below an attachment static route.
func (l *localBackend) embedAssetRoot() string {
	return filepath.Join(filepath.Dir(l.attachmentRoot), "embed-assets")
}

func (l *localBackend) embedPackageRoot() string {
	return filepath.Join(filepath.Dir(l.attachmentRoot), "embed-packages")
}

func newLocalBackend(uploadDir, audioDir, fontDir string) (*localBackend, error) {
	if strings.TrimSpace(uploadDir) == "" {
		uploadDir = "./data/upload"
	}
	if strings.TrimSpace(audioDir) == "" {
		audioDir = "./static/audio"
	}
	if strings.TrimSpace(fontDir) == "" {
		fontDir = "./data/fonts"
	}
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建附件目录失败: %w", err)
	}
	if err := os.MkdirAll(audioDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建音频目录失败: %w", err)
	}
	if err := os.MkdirAll(fontDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建字体目录失败: %w", err)
	}
	return &localBackend{
		attachmentRoot: uploadDir,
		audioRoot:      audioDir,
		fontRoot:       fontDir,
	}, nil
}

func (l *localBackend) resolvePath(objectKey string) (string, error) {
	clean := filepath.Clean(objectKey)
	slashClean := filepath.ToSlash(clean)
	if strings.HasPrefix(slashClean, "..") {
		return "", fmt.Errorf("非法 object key")
	}
	switch {
	case strings.HasPrefix(slashClean, "tts-private/"):
		// A sibling of the upload root, never below an attachment static route.
		return filepath.Join(filepath.Dir(l.attachmentRoot), ".sealchat-tts-private", filepath.FromSlash(strings.TrimPrefix(slashClean, "tts-private/"))), nil
	case strings.HasPrefix(slashClean, "embed-assets/"):
		return filepath.Join(l.embedAssetRoot(), filepath.FromSlash(strings.TrimPrefix(slashClean, "embed-assets/"))), nil
	case strings.HasPrefix(slashClean, "attachments/"):
		return l.mediaPath(clean, l.attachmentRoot, strings.TrimPrefix(slashClean, "attachments/")), nil
	case strings.HasPrefix(slashClean, "audio/"):
		return l.mediaPath(clean, l.audioRoot, strings.TrimPrefix(slashClean, "audio/")), nil
	case strings.HasPrefix(slashClean, "fonts/"):
		return l.mediaPath(clean, l.fontRoot, strings.TrimPrefix(slashClean, "fonts/")), nil
	default:
		return filepath.Join(l.attachmentRoot, clean), nil
	}
}

func (l *localBackend) mediaPath(clean, root, relative string) string {
	standard := filepath.Join(root, filepath.FromSlash(relative))
	if filepath.Separator != '\\' {
		return standard
	}
	// Windows historically stored the full key under upload. Keep files
	// written by the short-lived prefix-stripping version accessible too.
	original := filepath.Join(l.attachmentRoot, clean)
	if _, err := os.Stat(original); os.IsNotExist(err) {
		if info, err := os.Lstat(standard); err == nil && info.Mode().IsRegular() {
			return standard
		}
	}
	return original
}

func (l *localBackend) upload(input UploadInput) (*UploadResult, error) {
	target, err := l.resolvePath(input.ObjectKey)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return nil, err
	}
	if _, err := os.Stat(target); err == nil {
		_ = os.Remove(input.LocalPath)
		info, _ := os.Stat(target)
		size := int64(0)
		if info != nil {
			size = info.Size()
		}
		return &UploadResult{
			Backend:   BackendLocal,
			ObjectKey: input.ObjectKey,
			Size:      size,
		}, nil
	}
	if err := utils.MoveFile(input.LocalPath, target); err != nil {
		return nil, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	return &UploadResult{
		Backend:   BackendLocal,
		ObjectKey: input.ObjectKey,
		Size:      info.Size(),
	}, nil
}

func (l *localBackend) exists(objectKey string) (bool, error) {
	target, err := l.resolvePath(objectKey)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (l *localBackend) delete(objectKey string) error {
	target, err := l.resolvePath(objectKey)
	if err != nil {
		return err
	}
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (l *localBackend) deletePrefix(objectKey string) error {
	target, err := l.resolvePath(objectKey)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(target); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (l *localBackend) downloadToPath(objectKey string, targetPath string) error {
	source, err := l.resolvePath(objectKey)
	if err != nil {
		return err
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()

	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return err
	}
	output, err := os.Create(targetPath)
	if err != nil {
		return err
	}
	defer output.Close()

	if _, err := io.Copy(output, input); err != nil {
		return err
	}
	return nil
}

func (l *localBackend) resolveLegacyAttachmentPath(fileName string) (string, error) {
	fileName = strings.TrimSpace(filepath.Base(fileName))
	if fileName == "" || fileName == "." {
		return "", fmt.Errorf("非法旧附件文件名")
	}
	return filepath.Join(l.attachmentRoot, fileName), nil
}
