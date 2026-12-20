package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsLocalStorageLayout(t *testing.T) {
	dir := t.TempDir()
	l := localBackend{filepath.Join(dir, "upload"), filepath.Join(dir, "audio"), filepath.Join(dir, "fonts")}
	for _, key := range []string{"attachments/2026/07/display.webm", "audio/song.ogg", "fonts/original/font.ttf"} {
		want := filepath.Join(l.attachmentRoot, key)
		if got, err := l.resolvePath(key); err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", key, got, err, want)
		}
	}
	key := "attachments/2026/12/image"
	for _, path := range []string{filepath.Join(l.attachmentRoot, "2026/12/image"), filepath.Join(l.attachmentRoot, key)} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("image"), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := l.resolvePath(key); err != nil || got != path {
			t.Errorf("got %q, %v; want %q", got, err, path)
		}
	}
	if got, err := l.resolvePath("tts-private/resources/test"); err != nil || got != filepath.Join(dir, ".sealchat-tts-private/resources/test") {
		t.Fatalf("private path: %q, %v", got, err)
	}
}
