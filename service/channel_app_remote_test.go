package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sealchat/model"
)

func buildTestAppZipBytes(t *testing.T, id, version string, extraCaps []string) ([]byte, string) {
	t.Helper()
	entries := basicAppEntries(id)
	entries[0].Body = channelAppTestManifest(id, func(m map[string]any) {
		m["version"] = version
		if len(extraCaps) > 0 {
			fe := m["frontend"].(map[string]any)
			caps := append([]string{}, fe["capabilities"].([]string)...)
			caps = append(caps, extraCaps...)
			fe["capabilities"] = caps
		}
	})
	zipPath := writeEmbedZip(t, entries)
	data, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

func TestChannelAppVersionAndCompatibility(t *testing.T) {
	for host, max := range map[string]string{"1.2.1": "1.2.0", "20260418-abc": "20260417"} {
		if ok, _ := CheckSealChatCompatibility(&ChannelAppReleaseCompatibility{MaxSealChatVersion: max}, host); ok {
			t.Fatalf("host %s exceeds maximum %s", host, max)
		}
	}
	cases := []struct {
		a, b string
		cmp  int
		ok   bool
	}{
		{"1.0.0", "1.0.1", -1, true},
		{"v1.2.0", "1.2.0", 0, true},
		{"2.0.0", "1.9.9", 1, true},
		{"1.0.0-beta.1", "1.0.0", -1, true},
		{"1.0.0-beta.2", "1.0.0-beta.10", -1, true},
		{"1.0.0-alpha", "1.0.0-beta", -1, true},
		{"custom-1", "custom-2", 0, false},
	}
	for _, tc := range cases {
		cmp, ok := CompareAppVersions(tc.a, tc.b)
		if ok != tc.ok || cmp != tc.cmp {
			t.Fatalf("CompareAppVersions(%q, %q) = (%d, %v), want (%d, %v)", tc.a, tc.b, cmp, ok, tc.cmp, tc.ok)
		}
	}

	if !IsAppUpdateAvailable("1.0.0", "1.1.0", "", "") {
		t.Fatal("expected 1.1.0 > 1.0.0")
	}
	if IsAppUpdateAvailable("1.1.0", "1.0.0", "", "") {
		t.Fatal("did not expect downgrade to be an update")
	}
	if IsAppUpdateAvailable("1.0.0", "v1.0.0", "", "") {
		t.Fatal("same version should not be an update")
	}
	if IsAppUpdateAvailable("build-a", "build-b", "abc", "abc") {
		t.Fatal("non-semver with same sha256 must not loop updates")
	}
	if !IsAppUpdateAvailable("build-a", "build-b", "abc", "def") {
		t.Fatal("non-semver with different sha256 should report update")
	}

	if ok, _ := CheckSealChatCompatibility(&ChannelAppReleaseCompatibility{ManifestSchemaVersion: 2}, "20260418-abc"); ok {
		t.Fatal("unsupported schemaVersion must fail")
	}
	if ok, _ := CheckSealChatCompatibility(&ChannelAppReleaseCompatibility{MinSealChatVersion: "20260501"}, "20260418-abc"); ok {
		t.Fatal("older build date must fail minSealChatVersion")
	}
	if ok, reason := CheckSealChatCompatibility(&ChannelAppReleaseCompatibility{MinSealChatVersion: "20260401"}, "20260418-abc"); !ok {
		t.Fatalf("newer build date should pass, got: %s", reason)
	}
}

func TestNormalizeRemoteAppInputURL(t *testing.T) {
	cases := []struct {
		input    string
		wantURL  string
		wantZip  bool
		wantRepo bool
	}{
		{
			input:    "https://github.com/org/my-app",
			wantURL:  "https://github.com/org/my-app/releases/latest/download/sealchat-app.json",
			wantRepo: true,
		},
		{
			input:    "https://github.com/org/my-app/releases",
			wantURL:  "https://github.com/org/my-app/releases/latest/download/sealchat-app.json",
			wantRepo: true,
		},
		{
			input:    "https://github.com/org/my-app/releases/latest",
			wantURL:  "https://github.com/org/my-app/releases/latest/download/sealchat-app.json",
			wantRepo: true,
		},
		{
			input:    "https://github.com/org/my-app/releases/tag/v1.2.3",
			wantURL:  "https://github.com/org/my-app/releases/download/v1.2.3/sealchat-app.json",
			wantRepo: true,
		},
		{
			input:   "https://example.com/releases/app-1.0.0.zip",
			wantURL: "https://example.com/releases/app-1.0.0.zip",
			wantZip: true,
		},
		{
			input:   "https://example.com/custom-manifest.json",
			wantURL: "https://example.com/custom-manifest.json",
		},
	}
	for _, tc := range cases {
		gotURL, gotZip, gotRepo, err := normalizeRemoteAppInputURL(tc.input)
		if err != nil {
			t.Fatalf("normalize(%q) err: %v", tc.input, err)
		}
		if gotURL != tc.wantURL || gotZip != tc.wantZip || gotRepo != tc.wantRepo {
			t.Fatalf("normalize(%q) = (%q, %v, %v), want (%q, %v, %v)", tc.input, gotURL, gotZip, gotRepo, tc.wantURL, tc.wantZip, tc.wantRepo)
		}
	}

	if _, _, _, err := normalizeRemoteAppInputURL("http://example.com/sealchat-app.json"); err == nil {
		t.Fatal("HTTP URL must be rejected in production mode")
	}
	if _, _, _, err := normalizeRemoteAppInputURL("https://user:pass@example.com/sealchat-app.json"); err == nil {
		t.Fatal("URL with userinfo must be rejected")
	}
}

func TestChannelAppRemoteMirrorFallbackAndSSRF(t *testing.T) {
	// Verify SSRF protection rejects loopback with default transport.
	if _, err := fetchRemoteSmallPayload(t.Context(), "https://127.0.0.1/sealchat-app.json", false, "", ""); err == nil {
		t.Fatal("expected loopback fetch to be blocked by SSRF transport")
	}

	// Verify mirror acceleration and fallback to direct on mirror 502.
	var mirrorHits, directHits atomic.Int32
	var failMirror atomic.Bool
	prevTransport := channelAppRemoteTestTransport
	prevAllowHTTP := channelAppRemoteAllowHTTPForTest
	t.Cleanup(func() {
		channelAppRemoteTestTransport = prevTransport
		channelAppRemoteAllowHTTPForTest = prevAllowHTTP
	})

	channelAppRemoteTestTransport = channelAppTestRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "sealchat-update.aivu.top" {
			mirrorHits.Add(1)
			if failMirror.Load() {
				return &http.Response{
					StatusCode: http.StatusBadGateway,
					Body:       http.NoBody,
					Header:     make(http.Header),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       ioNopCloser(`{"ok":true}`),
				Header:     http.Header{"Content-Type": []string{"application/json"}},
			}, nil
		}
		if req.URL.Host == "github.com" {
			directHits.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       ioNopCloser(`{"ok":true}`),
				Header:     http.Header{"Content-Type": []string{"application/json"}},
			}, nil
		}
		return nil, fmt.Errorf("unexpected host %s", req.URL.Host)
	})

	target := "https://github.com/org/app/releases/latest/download/sealchat-app.json"
	if _, ok := buildChannelAppMirrorURL("http://mirror.example", target); ok {
		t.Fatal("HTTP mirror must not be used")
	}
	res, err := fetchRemoteSmallPayload(t.Context(), target, true, "", "")
	if err != nil {
		t.Fatalf("mirror fetch failed: %v", err)
	}
	if !res.UsedMirror || mirrorHits.Load() != 1 || directHits.Load() != 0 {
		t.Fatalf("expected mirror hit only: usedMirror=%v mirror=%d direct=%d", res.UsedMirror, mirrorHits.Load(), directHits.Load())
	}

	failMirror.Store(true)
	res, err = fetchRemoteSmallPayload(t.Context(), target, true, "", "")
	if err != nil {
		t.Fatalf("fallback fetch failed: %v", err)
	}
	if res.UsedMirror || mirrorHits.Load() != 2 || directHits.Load() != 1 {
		t.Fatalf("expected direct fallback: usedMirror=%v mirror=%d direct=%d", res.UsedMirror, mirrorHits.Load(), directHits.Load())
	}
	channelAppRemoteTestTransport = channelAppTestRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "github.com" {
			return nil, context.DeadlineExceeded
		}
		return &http.Response{StatusCode: http.StatusBadGateway, Body: http.NoBody}, nil
	})
	_, err = fetchRemoteSmallPayload(t.Context(), target+"?token=private", true, "", "")
	if err == nil || !strings.Contains(err.Error(), "镜像返回 HTTP 502") || !strings.Contains(err.Error(), "源站请求失败：请求超时") || strings.Contains(err.Error(), "private") {
		t.Fatalf("unexpected mirror and origin error: %v", err)
	}
}

type channelAppTestRoundTripFunc func(*http.Request) (*http.Response, error)

func (f channelAppTestRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func ioNopCloser(s string) *nopCloser { return &nopCloser{Reader: strings.NewReader(s)} }

type nopCloser struct{ *strings.Reader }

func (*nopCloser) Close() error { return nil }

func TestChannelAppRemoteLifecycleWorldAndPlatform(t *testing.T) {
	channelAppFixture(t)

	prevTransport := channelAppRemoteTestTransport
	prevAllowHTTP := channelAppRemoteAllowHTTPForTest
	t.Cleanup(func() {
		channelAppRemoteTestTransport = prevTransport
		channelAppRemoteAllowHTTPForTest = prevAllowHTTP
	})

	zipV1, shaV1 := buildTestAppZipBytes(t, "remote-board", "1.0.0", nil)
	zipV2, shaV2 := buildTestAppZipBytes(t, "remote-board", "1.1.0", []string{"messages.send"})
	zipOther, shaOther := buildTestAppZipBytes(t, "other-app", "1.0.0", nil)

	var currentVersion atomic.Value
	currentVersion.Store("1.0.0")
	var currentETag atomic.Value
	currentETag.Store(`"etag-v1"`)
	var badSHA atomic.Bool
	var manifestRequests atomic.Int32

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sealchat-app.json":
			manifestRequests.Add(1)
			etag := currentETag.Load().(string)
			if r.Header.Get("If-None-Match") == etag {
				w.Header().Set("ETag", etag)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			ver := currentVersion.Load().(string)
			dl := server.URL + "/v1.zip"
			sha := shaV1
			size := int64(len(zipV1))
			if ver == "1.1.0" {
				dl = server.URL + "/v2.zip"
				sha = shaV2
				size = int64(len(zipV2))
			}
			if badSHA.Load() {
				sha = strings.Repeat("0", 64)
			}
			m := ChannelAppReleaseManifest{
				SchemaVersion: 1,
				Kind:          ChannelAppReleaseManifestKind,
				ID:            "remote-board",
				Name:          "Remote Board",
				Version:       ver,
				Summary:       "Remote test board app",
				ManifestURL:   server.URL + "/sealchat-app.json",
				DownloadURL:   dl,
				SHA256:        sha,
				Size:          size,
				ReleaseURL:    server.URL + "/releases/" + ver,
				Changelog:     "Release notes for " + ver,
				PublishedAt:   "2026-04-18T12:00:00Z",
				Runtime: &ChannelAppReleaseRuntime{
					HasBackend:           false,
					FrontendCapabilities: []string{"context.read", "storage.read"},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", etag)
			_ = json.NewEncoder(w).Encode(m)
		case "/other-app.json":
			m := ChannelAppReleaseManifest{
				SchemaVersion: 1,
				Kind:          ChannelAppReleaseManifestKind,
				ID:            "other-app",
				Name:          "Other App",
				Version:       "1.0.0",
				DownloadURL:   server.URL + "/other.zip",
				SHA256:        shaOther,
				Size:          int64(len(zipOther)),
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(m)
		case "/v1.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipV1)
		case "/v2.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipV2)
		case "/other.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipOther)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	channelAppRemoteTestTransport = server.Client().Transport
	channelAppRemoteAllowHTTPForTest = true
	manifestURL := server.URL + "/sealchat-app.json"
	useMirror := false
	expireCheck := func() {
		t.Helper()
		if err := model.GetDB().Model(&model.ChannelAppUpdateStateModel{}).Where("manifest_url = ?", manifestURL).Update("last_checked_at", 0).Error; err != nil {
			t.Fatal(err)
		}
	}

	// 1. Preview before install.
	preview, err := PreviewWorldChannelAppRemote(t.Context(), "O", "W", manifestURL, &useMirror)
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if preview.ResolvedKind != "manifest" || preview.ID != "remote-board" || preview.Version != "1.0.0" || !preview.Compatible {
		t.Fatalf("unexpected preview: %+v", preview)
	}

	// 2. SHA-256 mismatch must be rejected.
	badSHA.Store(true)
	if _, err := ImportWorldChannelApp(t.Context(), "O", "W", ChannelAppImportSource{RemoteURL: manifestURL, UseMirror: &useMirror}); !errors.Is(err, ErrChannelAppInvalid) {
		t.Fatalf("expected SHA mismatch error, got %v", err)
	}
	badSHA.Store(false)

	source := ChannelAppImportSource{RemoteURL: preview.InputURL, UseMirror: &useMirror, Expected: &ChannelAppExpectedRelease{
		ID: preview.ID, Version: preview.Version, SHA256: preview.SHA256,
	}}
	currentVersion.Store("1.1.0")
	if _, err := ImportWorldChannelApp(t.Context(), "O", "W", source); !errors.Is(err, ErrChannelAppInvalid) {
		t.Fatalf("expected changed preview rejection, got %v", err)
	}
	if cachedRemotePreview(remotePreviewKey{manifestURL, useMirror}, source.Expected) != nil {
		t.Fatal("changed release must invalidate the old preview")
	}
	currentVersion.Store("1.0.1") // The ZIP still contains 1.0.0.
	if _, err := ImportWorldChannelApp(t.Context(), "O", "W", ChannelAppImportSource{RemoteURL: manifestURL}); !errors.Is(err, ErrChannelAppInvalid) {
		t.Fatalf("expected ZIP version mismatch, got %v", err)
	}
	currentVersion.Store("1.0.0")

	// 3. Import from remote URL.
	app, err := ImportWorldChannelApp(t.Context(), "O", "W", source)
	if err != nil {
		t.Fatalf("remote import failed: %v", err)
	}
	if app.Enabled || app.SourceType != model.ChannelAppSourceURL || app.ManifestURL != manifestURL || !app.AutoCheck || app.Version != "1.0.0" {
		t.Fatalf("unexpected imported app: %+v", app)
	}

	member, err := GetWorldChannelApp("M2", "W", app.ID)
	if err != nil || member.ManifestURL != "" || member.ReleaseURL != "" || member.Update != nil {
		t.Fatalf("unexpected remote details for member: %+v, err=%v", member, err)
	}

	// Enable and approve all v1 requested capabilities.
	enabled := true
	approved := append([]string{}, app.RequestedFrontendCapabilities...)
	app, err = PatchWorldChannelApp("O", "W", app.ID, WorldChannelAppPatch{Enabled: &enabled, ApprovedCapabilities: &approved})
	if err != nil {
		t.Fatalf("patch failed: %v", err)
	}
	if app.Readiness != ChannelAppReadinessReady {
		t.Fatalf("expected ready, got %s", app.Readiness)
	}

	// 4. Reject update from mismatched appId.
	if _, err := UpdateWorldChannelAppSource(t.Context(), "O", "W", app.ID, ChannelAppImportSource{RemoteURL: server.URL + "/other-app.json", UseMirror: &useMirror}); !errors.Is(err, ErrChannelAppInvalid) {
		t.Fatalf("expected mismatched appId error, got %v", err)
	}

	// 5. ETag 304 check when nothing changed.
	if _, err := CheckChannelAppManifestUpdate(t.Context(), manifestURL, true, &useMirror); err != nil {
		t.Fatalf("304 check failed: %v", err)
	}

	// 6. Publish v1.1.0 with an extra capability, then check updates.
	currentVersion.Store("1.1.0")
	currentETag.Store(`"etag-v2"`)
	before := manifestRequests.Load()
	if _, _, _, err := CheckWorldChannelAppUpdates(t.Context(), "O", "W", app.ID, &useMirror); err != nil || manifestRequests.Load() != before {
		t.Fatalf("expected cached check, err=%v", err)
	}
	expireCheck()
	items, checked, failed, err := CheckWorldChannelAppUpdates(t.Context(), "O", "W", app.ID, &useMirror)
	if err != nil || checked != 1 || failed != 0 {
		t.Fatalf("check updates failed: checked=%d failed=%d err=%v", checked, failed, err)
	}
	if len(items) != 1 || items[0].Update == nil || !items[0].Update.HasUpdate || items[0].Update.LatestVersion != "1.1.0" {
		t.Fatalf("expected update to 1.1.0, got: %+v", items[0].Update)
	}

	// 7. One-click update (empty RemoteURL uses tracked ManifestURL).
	updated, err := UpdateWorldChannelAppSource(t.Context(), "O", "W", app.ID, ChannelAppImportSource{UseMirror: &useMirror})
	if err != nil {
		t.Fatalf("one-click update failed: %v", err)
	}
	if updated.Version != "1.1.0" || !updated.CanRollback || updated.PreviousVersion != "1.0.0" {
		t.Fatalf("unexpected updated app: %+v", updated)
	}
	// New capability "messages.send" must NOT be auto-approved -> readiness becomes limited.
	if updated.Readiness != ChannelAppReadinessLimited || !stringSetContains(updated.MissingCapabilities, "messages.send") {
		t.Fatalf("new capability must require explicit approval: readiness=%s missing=%v", updated.Readiness, updated.MissingCapabilities)
	}
	if updated.Update != nil && updated.Update.HasUpdate {
		t.Fatalf("after updating to 1.1.0, hasUpdate should be false: %+v", updated.Update)
	}

	// 8. Rollback to v1.0.0.
	now := time.Now()
	for _, at := range []time.Time{now, now.Add(embedPackageGrace + time.Hour)} {
		if err := sweepEmbedPackages(t.Context(), at); err != nil {
			t.Fatal(err)
		}
	}
	rolled, err := RollbackWorldChannelApp("O", "W", app.ID)
	if err != nil {
		t.Fatalf("rollback failed: %v", err)
	}
	if rolled.Version != "1.0.0" || rolled.Readiness != ChannelAppReadinessReady {
		t.Fatalf("unexpected rolled-back app: %+v", rolled)
	}
	if rolled.Update == nil || !rolled.Update.HasUpdate {
		t.Fatalf("after rolling back to 1.0.0, 1.1.0 update should show again: %+v", rolled.Update)
	}
	if !rolled.Update.BatchEligible {
		t.Fatal("compatible stable release should be eligible after rollback")
	}
	batch := ChannelAppImportSource{UseMirror: &useMirror, BatchUpdate: true, Expected: &ChannelAppExpectedRelease{
		ID: app.AppID, Version: "1.2.0", SHA256: rolled.Update.LatestZipSHA256,
	}}
	if _, err := UpdateWorldChannelAppSource(t.Context(), "O", "W", app.ID, batch); !errors.Is(err, ErrChannelAppInvalid) {
		t.Fatalf("stale batch version accepted: %v", err)
	}
	batch.Expected.Version = rolled.Update.LatestVersion
	if next, err := UpdateWorldChannelAppSource(t.Context(), "O", "W", app.ID, batch); err != nil || next.Version != "1.1.0" || next.Readiness != ChannelAppReadinessLimited {
		t.Fatalf("world batch update: %+v, err=%v", next, err)
	}
	if _, err := UpdateWorldChannelAppSource(t.Context(), "O", "W", app.ID, batch); !errors.Is(err, ErrChannelAppInvalid) {
		t.Fatalf("duplicate batch update accepted: %v", err)
	}

	// 9. Platform template remote create -> update -> rollback.
	currentVersion.Store("1.0.0")
	currentETag.Store(`"etag-v1b"`)
	tplPreview, err := PreviewPlatformTemplateRemote(t.Context(), manifestURL, &useMirror)
	if err != nil || tplPreview.ID != "remote-board" {
		t.Fatalf("platform preview failed: %+v, err=%v", tplPreview, err)
	}
	wrong := *source.Expected
	wrong.SHA256 = strings.Repeat("0", 64)
	if cachedRemotePreview(remotePreviewKey{manifestURL, useMirror}, &wrong) != nil {
		t.Fatal("must not reuse preview with a different digest")
	}
	transport := channelAppRemoteTestTransport
	var attempts atomic.Int32
	channelAppRemoteTestTransport = channelAppTestRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() == manifestURL {
			attempts.Add(1)
			return nil, context.DeadlineExceeded
		}
		return transport.RoundTrip(req)
	})
	tpl, tplPkg, err := CreateChannelIFormTemplateFromURL(t.Context(), "O", source)
	channelAppRemoteTestTransport = transport
	if attempts.Load() != 2 {
		t.Fatalf("expected one manifest retry, got %d attempts", attempts.Load())
	}
	if err != nil || tplPkg.Version != "1.0.0" || tpl.ManifestURL != manifestURL {
		t.Fatalf("create platform template from URL failed: tpl=%+v pkg=%+v err=%v", tpl, tplPkg, err)
	}

	currentVersion.Store("1.1.0")
	currentETag.Store(`"etag-v2b"`)
	expireCheck()
	tplChecked, tplFailed, err := CheckPlatformTemplateAppUpdates(t.Context(), tpl.ID, &useMirror)
	if err != nil || tplChecked != 1 || tplFailed != 0 {
		t.Fatalf("platform check updates failed: checked=%d failed=%d err=%v", tplChecked, tplFailed, err)
	}
	ver, srcType, autoCheck, canRollback, upd := GetPlatformTemplateUpdateInfo(tpl, nil)
	if ver != "1.0.0" || srcType != model.ChannelAppSourceURL || !autoCheck || canRollback || upd == nil || !upd.HasUpdate {
		t.Fatalf("unexpected template update info: ver=%s src=%s auto=%v rollback=%v upd=%+v", ver, srcType, autoCheck, canRollback, upd)
	}

	// One-click update platform template (empty rawURL).
	tplPkg2, err := SetChannelIFormTemplatePackageFromURL(t.Context(), "O", tpl.ID, ChannelAppImportSource{UseMirror: &useMirror})
	if err != nil || tplPkg2.Version != "1.1.0" {
		t.Fatalf("platform template one-click update failed: pkg=%+v err=%v", tplPkg2, err)
	}
	var refreshedTpl model.ChannelIFormTemplateModel
	_ = model.GetDB().Where("id = ?", tpl.ID).First(&refreshedTpl).Error
	_, _, _, canRollback, _ = GetPlatformTemplateUpdateInfo(&refreshedTpl, nil)
	if !canRollback {
		t.Fatal("expected platform template to support rollback after update")
	}

	rolledPkg, err := RollbackPlatformTemplatePackage("O", tpl.ID)
	if err != nil || rolledPkg.Version != "1.0.0" {
		t.Fatalf("platform template rollback failed: pkg=%+v err=%v", rolledPkg, err)
	}
	batch.Expected.SHA256 = upd.LatestZipSHA256
	if next, err := SetChannelIFormTemplatePackageFromURL(t.Context(), "O", tpl.ID, batch); err != nil || next.Version != "1.1.0" {
		t.Fatalf("platform batch update: %+v, err=%v", next, err)
	}
}
