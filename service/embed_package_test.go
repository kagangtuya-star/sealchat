package service

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"sealchat/model"
	"sealchat/utils"
)

type embedZipEntry struct {
	Name    string
	Body    []byte
	Symlink bool
	Dir     bool
}

func channelAppTestManifest(id string, mutate func(map[string]any)) []byte {
	manifest := map[string]any{
		"schemaVersion": 1,
		"kind":          "sealchat-channel-app",
		"id":            id,
		"name":          "Board " + id,
		"version":       "1.0.0",
		"frontend": map[string]any{
			"entry":        "frontend/index.html",
			"capabilities": []string{"context.read", "storage.read", "storage.write", "events.publish", "events.subscribe", "backend.call"},
		},
	}
	if mutate != nil {
		mutate(manifest)
	}
	data, _ := json.Marshal(manifest)
	return data
}

func writeEmbedZip(t *testing.T, entries []embedZipEntry) string {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.Name, Method: zip.Deflate}
		switch {
		case entry.Symlink:
			header.SetMode(os.ModeSymlink | 0o777)
		case entry.Dir:
			header.SetMode(os.ModeDir | 0o755)
		default:
			header.SetMode(0o644)
		}
		w, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(entry.Body); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "app.zip")
	if err := os.WriteFile(path, buffer.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func basicAppEntries(id string) []embedZipEntry {
	return []embedZipEntry{
		{Name: "manifest.json", Body: channelAppTestManifest(id, nil)},
		{Name: "frontend/index.html", Body: []byte(`<!doctype html><html><head><title>x</title><link rel="stylesheet" href="./style.css"></head><body><script type="module" src="main.js?v=1"></script><img src="img/a.png"><a href="other.html">x</a></body></html>`)},
		{Name: "frontend/main.js", Body: []byte(`import './chunk.js'; console.log(1)`)},
		{Name: "frontend/chunk.js", Body: []byte(`export const x = 1`)},
		{Name: "frontend/style.css", Body: []byte(`body{color:red}`)},
		{Name: "frontend/img/a.png", Body: []byte("\x89PNG fake")},
	}
}

func initEmbedTestStorage(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if _, err := InitStorageManager(utils.StorageConfig{Mode: utils.StorageModeLocal, Local: utils.LocalStorageConfig{UploadDir: filepath.Join(root, "uploads"), TempDir: filepath.Join(root, "temp")}}); err != nil {
		t.Fatal(err)
	}
	return root
}

func initEmbedTestDB(t *testing.T, name string) {
	t.Helper()
	model.DBInit(&utils.AppConfig{DSN: fmt.Sprintf("file:%s-%s?mode=memory&cache=shared", name, utils.NewID())})
}

func expectEmbedPackageError(t *testing.T, entries []embedZipEntry, contains string) {
	t.Helper()
	validated, err := ValidateEmbedPackageZip(writeEmbedZip(t, entries))
	if err == nil {
		validated.Cleanup()
		t.Fatalf("expected %q, package accepted", contains)
	}
	var pkgErr *EmbedPackageError
	if !errors.As(err, &pkgErr) {
		t.Fatalf("expected EmbedPackageError for %q, got %T %v", contains, err, err)
	}
	if !strings.Contains(err.Error(), contains) {
		t.Fatalf("expected %q, got %v", contains, err)
	}
}

func TestEmbedPackageValidationAcceptsFrontendTree(t *testing.T) {
	entries := append(basicAppEntries("board"), embedZipEntry{Name: "frontend/", Dir: true})
	validated, err := ValidateEmbedPackageZip(writeEmbedZip(t, entries))
	if err != nil {
		t.Fatal(err)
	}
	defer validated.Cleanup()
	if validated.Manifest.ID != "board" || validated.HasBackend || len(validated.FrontendFiles) != 5 {
		t.Fatalf("unexpected package: %+v", validated.Manifest)
	}
	if validated.Hash == validated.PublicHash || !model.ValidEmbedPackageHash(validated.Hash) || !model.ValidEmbedPackageHash(validated.PublicHash) {
		t.Fatalf("bad hashes %s %s", validated.Hash, validated.PublicHash)
	}
	for _, file := range validated.FrontendFiles {
		if file.Path == "frontend/main.js" && file.MIME != "text/javascript; charset=utf-8" {
			t.Fatalf("js mime %q", file.MIME)
		}
		if _, err := os.Stat(filepath.Join(validated.StagingDir, filepath.FromSlash(file.Path))); err != nil {
			t.Fatalf("staged file missing: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(validated.StagingDir, "manifest.json")); !os.IsNotExist(err) {
		t.Fatal("manifest must not stay in the public staging tree")
	}
	// Same frontend tree with a different manifest keeps the public hash.
	renamed := basicAppEntries("board")
	renamed[0].Body = channelAppTestManifest("board", func(m map[string]any) { m["name"] = "Renamed" })
	other, err := ValidateEmbedPackageZip(writeEmbedZip(t, renamed))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Cleanup()
	if other.PublicHash != validated.PublicHash || other.Hash == validated.Hash {
		t.Fatal("public hash must depend only on frontend files; package hash on manifest too")
	}
}

func TestEmbedPackageValidationRejectsUnsafeArchives(t *testing.T) {
	base := basicAppEntries("board")
	with := func(extra ...embedZipEntry) []embedZipEntry {
		return append(append([]embedZipEntry{}, base...), extra...)
	}
	for _, tc := range []struct {
		name     string
		entries  []embedZipEntry
		contains string
	}{
		{"traversal", with(embedZipEntry{Name: "frontend/../../evil.js", Body: []byte("x")}), "路径"},
		{"absolute", with(embedZipEntry{Name: "/etc/passwd", Body: []byte("x")}), "路径"},
		{"backslash", with(embedZipEntry{Name: `frontend\evil.js`, Body: []byte("x")}), "路径"},
		{"drive", with(embedZipEntry{Name: "C:/evil.js", Body: []byte("x")}), "路径"},
		{"hidden", with(embedZipEntry{Name: "frontend/.env", Body: []byte("x")}), "隐藏文件"},
		{"node_modules", with(embedZipEntry{Name: "frontend/node_modules/x.js", Body: []byte("x")}), "node_modules"},
		{"url metacharacter", with(embedZipEntry{Name: "frontend/a#b.js", Body: []byte("x")}), "不允许的字符"},
		{"symlink", with(embedZipEntry{Name: "frontend/link.js", Body: []byte("/etc/passwd"), Symlink: true}), "符号链接"},
		{"case collision", with(embedZipEntry{Name: "frontend/MAIN.js", Body: []byte("x")}), "大小写"},
		{"duplicate", with(embedZipEntry{Name: "frontend/main.js", Body: []byte("x")}), "重复"},
		{"unknown top-level", with(embedZipEntry{Name: "secrets.txt", Body: []byte("x")}), "只能包含"},
		{"unknown backend file", with(embedZipEntry{Name: "backend/other.js", Body: []byte("x")}), "只能包含"},
		{"worker without manifest backend", with(embedZipEntry{Name: "backend/worker.js", Body: []byte("x")}), "同时存在"},
		{"manifest unknown field", append([]embedZipEntry{{Name: "manifest.json", Body: channelAppTestManifest("board", func(m map[string]any) { m["secret"] = "x" })}}, base[1:]...), "schema"},
		{"manifest bad capability", append([]embedZipEntry{{Name: "manifest.json", Body: channelAppTestManifest("board", func(m map[string]any) {
			m["frontend"] = map[string]any{"entry": "frontend/index.html", "capabilities": []string{"root.shell"}}
		})}}, base[1:]...), "未知能力"},
		{"manifest bad three", append([]embedZipEntry{{Name: "manifest.json", Body: channelAppTestManifest("board", func(m map[string]any) { m["builtins"] = map[string]string{"three": "0.1.0"} })}}, base[1:]...), "three"},
		{"entry missing", append([]embedZipEntry{{Name: "manifest.json", Body: channelAppTestManifest("board", func(m map[string]any) { m["frontend"] = map[string]any{"entry": "frontend/missing.html"} })}}, base[1:]...), "不存在"},
		{"entry outside frontend", append([]embedZipEntry{{Name: "manifest.json", Body: channelAppTestManifest("board", func(m map[string]any) { m["frontend"] = map[string]any{"entry": "manifest.json"} })}}, base[1:]...), "frontend.entry"},
		{"manifest missing", base[1:], "manifest.json"},
	} {
		t.Run(tc.name, func(t *testing.T) { expectEmbedPackageError(t, tc.entries, tc.contains) })
	}
}

func TestEmbedPackageValidationBombsAndBackendPrivacy(t *testing.T) {
	// A highly compressible file above the public per-file limit is stopped
	// by actual bytes read, not by ZIP header claims.
	bomb := append(basicAppEntries("bomb"), embedZipEntry{Name: "frontend/zeros.bin", Body: make([]byte, EmbedPackagePublicFileMax+1)})
	expectEmbedPackageError(t, bomb, "过大")

	worker := append(basicAppEntries("worker"), embedZipEntry{Name: "backend/worker.js", Body: []byte("sealchat.rpc.handle('ping', () => 'pong')")})
	worker[0].Body = channelAppTestManifest("worker", func(m map[string]any) {
		m["backend"] = map[string]any{"entry": "backend/worker.js", "capabilities": []string{"storage.read", "secrets.read"}}
		m["configSchema"] = map[string]any{"token": map[string]any{"type": "string", "secret": true}}
	})
	validated, err := ValidateEmbedPackageZip(writeEmbedZip(t, worker))
	if err != nil {
		t.Fatal(err)
	}
	defer validated.Cleanup()
	if !validated.HasBackend {
		t.Fatal("backend not detected")
	}
	for _, file := range validated.FrontendFiles {
		if strings.HasPrefix(file.Path, "backend/") || file.Path == "manifest.json" {
			t.Fatalf("private file in public tree: %s", file.Path)
		}
	}
	if _, err := os.Stat(filepath.Join(validated.StagingDir, "backend", "worker.js")); !os.IsNotExist(err) {
		t.Fatal("worker.js must not be staged for publication")
	}
	bigWorker := append(basicAppEntries("worker"), embedZipEntry{Name: "backend/worker.js", Body: make([]byte, EmbedPackageWorkerMaxBytes+1)})
	bigWorker[0].Body = worker[0].Body
	expectEmbedPackageError(t, bigWorker, "过大")
}

func TestEmbedPackageStoreKeepsPrivateArchiveAndPublicIndex(t *testing.T) {
	initEmbedTestDB(t, "embed-store")
	root := initEmbedTestStorage(t)
	entries := append(basicAppEntries("store"), embedZipEntry{Name: "backend/worker.js", Body: []byte("sealchat.rpc.handle('ping', () => 'pong')")})
	entries[0].Body = channelAppTestManifest("store", func(m map[string]any) {
		m["backend"] = map[string]any{"entry": "backend/worker.js"}
	})
	zipPath := writeEmbedZip(t, entries)
	validated, err := ValidateEmbedPackageZip(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer validated.Cleanup()
	pkg, err := StoreEmbedPackage(t.Context(), validated, zipPath, "U")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(pkg.PrivateArchivePath, filepath.Join(root, "embed-packages")) {
		t.Fatalf("archive must live in the private root: %s", pkg.PrivateArchivePath)
	}
	if _, err := os.Stat(zipPath); err != nil {
		t.Fatal("caller's upload must not be moved")
	}
	index := EmbedPackagePublicFiles(pkg)
	if _, ok := index["main.js"]; !ok {
		t.Fatal("frontend file missing from public index")
	}
	for path := range index {
		if strings.Contains(path, "worker") || strings.Contains(path, "manifest") {
			t.Fatalf("private path in public index: %s", path)
		}
	}
	for _, private := range []string{"../manifest.json", "../backend/worker.js", "manifest.json", "backend/worker.js"} {
		if _, _, err := OpenEmbedPublicFile(t.Context(), pkg.PublicHash, private); !errors.Is(err, ErrEmbedAssetNotFound) {
			t.Fatalf("%s must be rejected: %v", private, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "embed-assets", "v1", pkg.PublicHash, "frontend", "main.js")); err != nil {
		t.Fatalf("local public tree missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "embed-assets", "v1", pkg.PublicHash, "backend")); !os.IsNotExist(err) {
		t.Fatal("backend leaked into public tree")
	}
	again, err := StoreEmbedPackage(t.Context(), validated, zipPath, "U")
	if err != nil || again.ID != pkg.ID {
		t.Fatalf("same hash must reuse the row: %v", err)
	}
}

// The authoring tools validate manifests with the same shared fixture.
func TestEmbedPackageSharedContractFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "ui", "channel-sdk", "fixtures", "contract-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		FrontendCapabilities []string `json:"frontendCapabilities"`
		BackendCapabilities  []string `json:"backendCapabilities"`
		ThreeVersion         string   `json:"threeVersion"`
		Manifests            struct {
			Valid   []struct {
				Name     string          `json:"name"`
				Manifest json.RawMessage `json:"manifest"`
			} `json:"valid"`
			Invalid []struct {
				Name     string          `json:"name"`
				Manifest json.RawMessage `json:"manifest"`
			} `json:"invalid"`
		} `json:"manifests"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if strings.Join(fixture.FrontendCapabilities, ",") != strings.Join(ChannelAppFrontendCapabilities, ",") ||
		strings.Join(fixture.BackendCapabilities, ",") != strings.Join(ChannelAppBackendCapabilities, ",") || fixture.ThreeVersion != ChannelAppThreeVersion {
		t.Fatal("contract fixture capabilities or three version differ from service")
	}
	for _, item := range fixture.Manifests.Valid {
		if _, _, err := parseChannelAppManifest(item.Manifest); err != nil {
			t.Fatalf("valid fixture %q rejected: %v", item.Name, err)
		}
	}
	for _, item := range fixture.Manifests.Invalid {
		if _, _, err := parseChannelAppManifest(item.Manifest); err == nil {
			t.Fatalf("invalid fixture %q accepted", item.Name)
		}
	}
}

// Closed loop for the starter: the tools CLI builds and packs
// templates/basic, and the real importer accepts and serves it.
func TestEmbedPackageImportsPackedStarterTemplate(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	repo, _ := filepath.Abs("..")
	if _, err := os.Stat(filepath.Join(repo, "ui", "node_modules", "vite")); err != nil {
		t.Skip("ui/node_modules not installed")
	}
	work := t.TempDir()
	zipPath := filepath.Join(work, "basic.zip")
	cmd := exec.Command(node, "tools/sealchat-cli/dist/cli/bin.mjs", "app", "pack", "tools/sealchat-cli/templates/channel-app/basic", "--dist", filepath.Join(work, "dist"), "--out", zipPath)
	cmd.Dir = repo
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pack starter: %v\n%s", err, output)
	}
	initEmbedTestDB(t, "embed-starter")
	initEmbedTestStorage(t)
	validated, err := ValidateEmbedPackageZip(zipPath)
	if err != nil {
		t.Fatalf("starter package rejected: %v", err)
	}
	defer validated.Cleanup()
	if validated.Manifest.ID != "sealchat.example.basic" || validated.Manifest.Builtins["three"] != ChannelAppThreeVersion {
		t.Fatalf("unexpected manifest: %+v", validated.Manifest)
	}
	pkg, err := StoreEmbedPackage(t.Context(), validated, zipPath, "U")
	if err != nil {
		t.Fatal(err)
	}
	html, err := BuildEmbedRuntimeHTML(t.Context(), pkg.PublicHash, "index.html", EmbedRuntimeOptions{RuntimeBase: "/r/", GatewayBase: "/g/", LibraryBase: "/libs/", SDKURL: "/sdk.mjs"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), `"three":"/libs/three/`+ChannelAppThreeVersion+`/three.module.js"`) || !strings.Contains(string(html), "__SEALCHAT_APP__") {
		t.Fatalf("starter runtime document lacks bootstrap/import map:\n%s", html)
	}
	for path := range EmbedPackagePublicFiles(pkg) {
		reader, _, err := OpenEmbedPublicFile(t.Context(), pkg.PublicHash, path)
		if err != nil {
			t.Fatalf("starter file %s not served: %v", path, err)
		}
		reader.Close()
	}
}
