package service

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"sealchat/model"
	"sealchat/protocol"
	"sealchat/utils"
)

func screenFixedReviewObject(id, kind, parent, space string) map[string]any {
	object := map[string]any{"id": id, "kind": kind, "name": id, "parentId": parent,
		"coordinateSpace": space, "viewportX": 0.2, "viewportY": 0.8,
		"x": 2, "y": 3, "width": 10, "height": 10, "rotation": 0, "z": 0,
		"orderKey": id, "visible": true, "content": map[string]any{}, "actions": []any{}, "metadata": map[string]any{}}
	if kind == "effect" {
		object["content"] = map[string]any{"effect": map[string]any{
			"version": 1, "kind": "builtin", "keywords": []any{}, "durationMs": 3000, "cooldownMs": 0,
			"builtin": map[string]any{"theme": "brush", "format": "popout", "text": "test", "subText": "",
				"accentColor": "#fff", "mainTextColor": "#fff", "subTextColor": "#fff", "dimIntensity": 0, "shakeIntensity": 0,
				"mediaTransform": map[string]any{"x": 0, "y": 0, "scale": 1, "rotation": 0, "mirror": false}},
		}}
	}
	return object
}

func TestTheaterCoordinateSpaceTreeMutationRestoreAndDesign(t *testing.T) {
	actor, world, _ := initWorldTheaterServiceTest(t)
	revision := int64(0)
	apply := func(kind string, payload any, wantError bool) {
		t.Helper()
		_, err := ApplyTheaterMutation(t.Context(), actor, TheaterMutationCommand{
			MutationID: utils.NewID(), WorldID: world, ExpectedRevision: revision, Type: kind,
			Payload: worldTheaterPayload(t, payload),
		}, TheaterRequestMeta{})
		if wantError {
			if !IsTheaterErrorCode(err, TheaterErrorPayloadInvalid) {
				t.Fatalf("expected payload error, got %v", err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		revision++
	}
	apply(TheaterMutationSceneCreate, map[string]any{"sceneId": "scene", "name": "Scene", "order": 1, "state": map[string]any{}}, false)
	create := func(id, kind, parent, space string, wantError bool) {
		t.Helper()
		apply(TheaterMutationObjectCreate, map[string]any{"sceneId": "scene", "object": screenFixedReviewObject(id, kind, parent, space)}, wantError)
	}
	create("z-root", "group", "", "viewport", false)
	create("a-child", "group", "z-root", "world", false)
	create("grandchild", "image", "a-child", "world", false)
	create("world-root", "group", "", "world", false)
	room, err := model.TheaterRoomCreateIfMissing(world, "", actor)
	if err != nil {
		t.Fatal(err)
	}
	assertSpace := func(space string, ids ...string) {
		t.Helper()
		for _, id := range ids {
			row, err := loadTheaterObject(model.GetDB(), room.ID, id)
			if err != nil || row.CoordinateSpace != space {
				t.Fatalf("%s expected %s: row=%#v err=%v", id, space, row, err)
			}
		}
	}
	assertSpace("viewport", "z-root", "a-child", "grandchild")
	update := func(id string, fields map[string]any) {
		t.Helper()
		apply(TheaterMutationObjectUpdate, map[string]any{"objectId": id, "fields": fields}, false)
	}
	update("a-child", map[string]any{"coordinateSpace": "world"})
	assertSpace("viewport", "a-child", "grandchild")
	apply(TheaterMutationObjectUpdate, map[string]any{"objectId": "a-child", "fields": map[string]any{"parentId": "world-root"}}, true)
	assertSpace("viewport", "a-child", "grandchild") // Cross-space reparent is rejected.
	apply(TheaterMutationObjectBatchUpdate, map[string]any{"updates": []any{
		map[string]any{"objectId": "a-child", "fields": map[string]any{
			"parentId": "world-root", "x": 4.0, "y": 5.0, "rotation": 10.0, "scaleX": 1.1, "scaleY": 0.9,
		}},
		map[string]any{"objectId": "world-root", "fields": map[string]any{"coordinateSpace": "viewport"}},
	}}, false)
	assertSpace("viewport", "world-root", "a-child", "grandchild")
	apply(TheaterMutationObjectUpdate, map[string]any{"objectId": "a-child", "fields": map[string]any{"parentId": ""}}, true)
	update("a-child", map[string]any{
		"parentId": "", "viewportX": 0.33, "viewportY": 0.66, "rotation": 12.0, "scaleX": 1.2, "scaleY": 0.8,
	})
	assertSpace("viewport", "a-child", "grandchild")
	detached, err := loadTheaterObject(model.GetDB(), room.ID, "a-child")
	if err != nil || detached.ParentID != "" || detached.ViewportX != 0.33 || detached.ViewportY != 0.66 {
		t.Fatalf("detached viewport root lost target pose: row=%#v err=%v", detached, err)
	}
	apply(TheaterMutationObjectBatchUpdate, map[string]any{"updates": []any{
		map[string]any{"objectId": "a-child", "fields": map[string]any{
			"parentId": "world-root", "x": 4.0, "y": 5.0, "rotation": 10.0, "scaleX": 1.1, "scaleY": 0.9,
		}},
		map[string]any{"objectId": "world-root", "fields": map[string]any{"coordinateSpace": "world"}},
	}}, true)
	assertSpace("viewport", "world-root", "a-child", "grandchild")
	detachedAfterRejectedBatch, err := loadTheaterObject(model.GetDB(), room.ID, "a-child")
	if err != nil || detachedAfterRejectedBatch.ParentID != "" {
		t.Fatalf("cross-space batch was not fully rolled back: row=%#v err=%v", detachedAfterRejectedBatch, err)
	}
	create("effect", "effect", "world-root", "world", true)
	create("effect", "effect", "", "world", false)
	for _, fields := range []map[string]any{{"coordinateSpace": "viewport"}, {"parentId": "world-root"}} {
		apply(TheaterMutationObjectUpdate, map[string]any{"objectId": "effect", "fields": fields}, true)
	}
	assertSpace("world", "effect")
	apply(TheaterMutationObjectBatchUpdate, map[string]any{"updates": []any{
		map[string]any{"objectId": "world-root", "fields": map[string]any{"coordinateSpace": "world"}},
		map[string]any{"objectId": "a-child", "fields": map[string]any{"parentId": "a-child"}},
	}}, true)
	assertSpace("viewport", "world-root") // Entire failed batch rolled back.

	update("a-child", map[string]any{
		"parentId": "z-root", "x": 6.0, "y": 7.0, "rotation": 14.0, "scaleX": 1.0, "scaleY": 1.0,
	})
	snapshot, err := GetTheaterSnapshot(t.Context(), actor, world, "", TheaterSnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	scene := snapshot.Snapshot.Scenes["scene"]
	child := scene.Objects["a-child"]
	child.CoordinateSpace, child.ViewportX, child.ViewportY = "world", nil, nil
	scene.Objects[child.ID] = child // Simulate an older mixed canonical snapshot.
	_, err = ReplaceTheaterSnapshot(t.Context(), actor, TheaterReplaceCommand{
		MutationID: utils.NewID(), WorldID: world, ExpectedRevision: revision,
		SchemaVersion: model.TheaterSchemaVersion, Snapshot: snapshot.Snapshot, Reason: "coordinate-space regression",
	}, TheaterRequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	revision++
	assertSpace("viewport", "z-root", "a-child", "grandchild")
	update("world-root", map[string]any{"coordinateSpace": "world"})
	coordinateSnapshot, err := GetTheaterSnapshot(t.Context(), actor, world, "", TheaterSnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	beforeCoordinateObjects := theaterDesignAllObjects(coordinateSnapshot.Snapshot)
	afterCoordinateObjects := cloneTheaterObjectCoordinateMap(beforeCoordinateObjects)
	coordinateChild := afterCoordinateObjects["a-child"]
	coordinateChild.ParentID = optionalString("world-root")
	afterCoordinateObjects["a-child"] = coordinateChild
	coordinateUpdate := theaterObjectUpdatePayload{ObjectID: "a-child", Fields: map[string]any{
		"parentId": "world-root", "x": 8.0, "y": 9.0, "rotation": 16.0, "scaleX": 1.0, "scaleY": 1.0,
	}}
	if err := validateTheaterObjectReparentTransitions(beforeCoordinateObjects, afterCoordinateObjects, []theaterObjectUpdatePayload{coordinateUpdate}); !IsTheaterErrorCode(err, TheaterErrorPayloadInvalid) {
		t.Fatalf("pure coordinate validator accepted cross-space reparent: %v", err)
	}
	crossSpacePlan := map[string]any{"steps": []any{
		map[string]any{"kind": "object.update", "objectId": "a-child", "fields": map[string]any{
			"parentId": "world-root", "x": 8.0, "y": 9.0, "rotation": 16.0, "scaleX": 1.0, "scaleY": 1.0,
		}},
	}}
	if _, err := ValidateTheaterDesignPlan(t.Context(), actor, world, "", revision, worldTheaterPayload(t, crossSpacePlan)); !IsTheaterErrorCode(err, TheaterErrorPayloadInvalid) {
		t.Fatalf("design accepted cross-space reparent: %v", err)
	}
	update("z-root", map[string]any{"coordinateSpace": "world"})
	assertSpace("world", "z-root", "a-child", "grandchild")
	plan := map[string]any{"steps": []any{
		map[string]any{"kind": "object.update", "objectId": "a-child", "fields": map[string]any{
			"parentId": "world-root", "x": 8.0, "y": 9.0, "rotation": 16.0, "scaleX": 1.0, "scaleY": 1.0,
		}},
	}}
	if _, err := ValidateTheaterDesignPlan(t.Context(), actor, world, "", revision, worldTheaterPayload(t, plan)); err != nil {
		t.Fatal(err)
	}
	rowBeforeDesign, err := loadTheaterObject(model.GetDB(), room.ID, "a-child")
	if err != nil || rowBeforeDesign.ParentID != "z-root" {
		t.Fatalf("design validation mutated canonical rows: row=%#v err=%v", rowBeforeDesign, err)
	}
	apply(TheaterMutationDesignApply, plan, false)
	assertSpace("world", "world-root", "a-child", "grandchild")
}

func TestTheaterCoordinateSpaceNormalizationIsTreeScoped(t *testing.T) {
	actor, world, _ := initWorldTheaterServiceTest(t)
	revision := int64(0)
	apply := func(kind string, payload any) {
		t.Helper()
		_, err := ApplyTheaterMutation(t.Context(), actor, TheaterMutationCommand{
			MutationID: utils.NewID(), WorldID: world, ExpectedRevision: revision, Type: kind,
			Payload: worldTheaterPayload(t, payload),
		}, TheaterRequestMeta{})
		if err != nil {
			t.Fatal(err)
		}
		revision++
	}
	apply(TheaterMutationSceneCreate, map[string]any{"sceneId": "scene", "name": "Scene", "order": 1, "state": map[string]any{}})
	apply(TheaterMutationObjectCreate, map[string]any{"sceneId": "scene", "object": screenFixedReviewObject("viewport-root", "group", "", "viewport")})
	apply(TheaterMutationObjectCreate, map[string]any{"sceneId": "scene", "object": screenFixedReviewObject("stale-child", "image", "viewport-root", "world")})
	apply(TheaterMutationObjectCreate, map[string]any{"sceneId": "scene", "object": screenFixedReviewObject("unrelated", "group", "", "world")})

	room, err := model.TheaterRoomCreateIfMissing(world, "", actor)
	if err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Model(&model.TheaterObjectModel{}).
		Where("room_id = ? AND id = ?", room.ID, "stale-child").
		Update("coordinate_space", "world").Error; err != nil {
		t.Fatal(err)
	}

	apply(TheaterMutationObjectUpdate, map[string]any{"objectId": "unrelated", "fields": map[string]any{"name": "Unrelated rename"}})
	stale, err := loadTheaterObject(model.GetDB(), room.ID, "stale-child")
	if err != nil || stale.CoordinateSpace != "world" {
		t.Fatalf("ordinary edit unexpectedly normalized another tree: row=%#v err=%v", stale, err)
	}

	apply(TheaterMutationObjectUpdate, map[string]any{"objectId": "viewport-root", "fields": map[string]any{"coordinateSpace": "viewport"}})
	stale, err = loadTheaterObject(model.GetDB(), room.ID, "stale-child")
	if err != nil || stale.CoordinateSpace != "viewport" {
		t.Fatalf("structural edit did not normalize its own tree: row=%#v err=%v", stale, err)
	}
}

func TestTheaterPackageCoordinateSpaceVersionsAndImport(t *testing.T) {
	for _, version := range []int{1, 2, 3, 4, 5} {
		t.Run(fmt.Sprintf("v%d", version), func(t *testing.T) {
			actor, world, _ := initWorldTheaterServiceTest(t)
			theaterPackageWorkerState.Lock()
			previous := theaterPackageWorkerState.config.StorageDir
			theaterPackageWorkerState.config.StorageDir = t.TempDir()
			theaterPackageWorkerState.Unlock()
			t.Cleanup(func() {
				theaterPackageWorkerState.Lock()
				theaterPackageWorkerState.config.StorageDir = previous
				theaterPackageWorkerState.Unlock()
			})
			previousStorage := objectStorage.Load()
			t.Cleanup(func() { objectStorage.Store(previousStorage) })
			if _, err := InitStorageManager(utils.StorageConfig{Mode: utils.StorageModeLocal, Local: utils.LocalStorageConfig{UploadDir: t.TempDir(), TempDir: t.TempDir()}}); err != nil {
				t.Fatal(err)
			}
			space := "world"
			if version == 5 {
				space = "viewport"
			}
			for index, payload := range []map[string]any{
				{"sceneId": "scene", "name": "Scene", "order": 1, "state": map[string]any{}},
				{"sceneId": "scene", "object": screenFixedReviewObject("z-root", "group", "", space)},
				{"sceneId": "scene", "object": screenFixedReviewObject("a-child", "image", "z-root", "world")},
			} {
				kind := TheaterMutationObjectCreate
				if index == 0 {
					kind = TheaterMutationSceneCreate
				}
				if _, err := ApplyTheaterMutation(t.Context(), actor, TheaterMutationCommand{MutationID: utils.NewID(), WorldID: world, ExpectedRevision: int64(index), Type: kind, Payload: worldTheaterPayload(t, payload)}, TheaterRequestMeta{}); err != nil {
					t.Fatal(err)
				}
			}
			job := &model.TheaterPackageJobModel{StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()}, ActorUserID: actor, SourceWorldID: world, Type: model.TheaterPackageJobTypeExport}
			if err := model.GetDB().Create(job).Error; err != nil {
				t.Fatal(err)
			}
			if _, err := exportTheaterPackage(t.Context(), job); err != nil {
				t.Fatal(err)
			}
			if err := model.GetDB().First(job, "id = ?", job.ID).Error; err != nil {
				t.Fatal(err)
			}
			extracted := t.TempDir()
			if err := extractTheaterPackageZIP(job.OutputFilePath, extracted); err != nil {
				t.Fatal(err)
			}
			manifest, err := loadAndValidateTheaterPackage(extracted)
			if err != nil {
				t.Fatal(err)
			}
			wantExportVersion := 4
			if version == 5 {
				wantExportVersion = 5
			}
			if manifest.PackageVersion != wantExportVersion || manifest.SchemaVersion != model.TheaterSchemaVersion {
				t.Fatalf("export manifest = %#v", manifest)
			}
			var document TheaterSharedSnapshot
			documentPath := theaterPackageAbsolutePath(extracted, manifest.Document.Path)
			if err := decodeStrictJSONFile(documentPath, &document); err != nil {
				t.Fatal(err)
			}
			if err := validateTheaterPackageDocumentVersion(version, document); err != nil {
				t.Fatal(err)
			}
			if version == 5 {
				if err := validateTheaterPackageDocumentVersion(4, document); !IsTheaterErrorCode(err, TheaterErrorSchemaUnsupported) {
					t.Fatalf("v4 accepted viewport document: %v", err)
				}
				// Import normalizes old mixed children instead of persisting their stale world field.
				scene := document.Scenes["scene"]
				child := scene.Objects["a-child"]
				child.CoordinateSpace, child.ViewportX, child.ViewportY = "", nil, nil
				scene.Objects[child.ID] = child
				file, err := writeJSONFile(documentPath, document)
				if err != nil {
					t.Fatal(err)
				}
				file.Path = manifest.Document.Path
				manifest.Document = file
			} else {
				raw, err := os.ReadFile(documentPath)
				if err != nil || strings.Contains(string(raw), "coordinateSpace") || strings.Contains(string(raw), "viewportX") || strings.Contains(string(raw), "viewportY") {
					t.Fatalf("world package leaked coordinate fields: %s err=%v", raw, err)
				}
			}
			manifest.PackageVersion = version
			if version == 1 {
				manifest.PackageKind = "" // Original v1 omitted packageKind.
			}
			if _, err := writeJSONFile(filepath.Join(extracted, "manifest.json"), manifest); err != nil {
				t.Fatal(err)
			}
			archive := filepath.Join(t.TempDir(), "import.zip")
			if err := zipDirectory(extracted, archive); err != nil {
				t.Fatal(err)
			}
			importJob := &model.TheaterPackageJobModel{StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()}, ActorUserID: actor, TargetWorldID: world, InputFilePath: archive, Type: model.TheaterPackageJobTypeImport}
			summary, err := importTheaterPackage(t.Context(), importJob)
			if err != nil || len(summary.ImportedSceneIDs) != 1 {
				t.Fatalf("import v%d: summary=%#v err=%v", version, summary, err)
			}
			var objects []model.TheaterObjectModel
			if err := model.GetDB().Where("scene_id = ?", summary.ImportedSceneIDs[0]).Find(&objects).Error; err != nil || len(objects) != 2 {
				t.Fatalf("imported objects=%#v err=%v", objects, err)
			}
			for _, object := range objects {
				if object.CoordinateSpace != space {
					t.Fatalf("imported mixed tree: %#v", object)
				}
			}
		})
	}
}

func TestCanonicalizeTheaterSceneStateKeepsSceneOverlays(t *testing.T) {
	raw := []byte(`{"sceneOverlays":[{"version":1,"id":"rain-1","effectId":"weather.rain.light","name":"小雨","enabled":true,"opacity":0.65,"blendMode":"screen","layer":"aboveCharacters","media":{"resourceId":"resource-overlay","variant":"playback","mimeType":"video/webm","animated":true},"params":{"intensity":1.2,"color":"#b9dcff"}}],"unknownTopLevel":{"discard":true}}`)
	canonical, removed, changed, err := canonicalizeTheaterSceneStateJSON(raw)
	if err != nil {
		t.Fatalf("canonicalize state: %v", err)
	}
	if !changed || len(removed) != 1 || removed[0] != "unknownTopLevel" {
		t.Fatalf("unexpected canonicalization metadata: changed=%v removed=%v", changed, removed)
	}
	var state map[string]any
	if err := json.Unmarshal(canonical, &state); err != nil {
		t.Fatalf("decode canonical state: %v", err)
	}
	if _, ok := state["unknownTopLevel"]; ok {
		t.Fatal("unknown top-level key survived canonicalization")
	}
	overlays, ok := state["sceneOverlays"].([]any)
	if !ok || len(overlays) != 1 {
		t.Fatalf("sceneOverlays lost: %#v", state["sceneOverlays"])
	}
	binding, ok := overlays[0].(map[string]any)
	if !ok || binding["effectId"] != "weather.rain.light" || binding["blendMode"] != "screen" {
		t.Fatalf("sceneOverlays content changed: %#v", overlays[0])
	}
	params, ok := binding["params"].(map[string]any)
	if !ok || params["intensity"] != 1.2 || params["color"] != "#b9dcff" {
		t.Fatalf("sceneOverlays params changed: %#v", binding["params"])
	}
	media, ok := binding["media"].(map[string]any)
	if !ok || media["resourceId"] != "resource-overlay" || media["variant"] != "playback" {
		t.Fatalf("sceneOverlays media changed: %#v", binding["media"])
	}
}

func TestSceneOverlayMediaResourceCollectionAndPackageRemap(t *testing.T) {
	document := map[string]any{
		"scenes": map[string]any{
			"scene-old": map[string]any{
				"state": map[string]any{
					"sceneOverlays": []any{map[string]any{
						"version": 1, "id": "overlay-old", "effectId": "custom.media", "name": "雨幕",
						"enabled": true, "opacity": 1, "blendMode": "normal", "layer": "aboveCharacters",
						"media":  map[string]any{"resourceId": "resource-old", "variant": "playback", "mimeType": "video/webm"},
						"params": map[string]any{"fit": "cover"},
					}},
				},
			},
		},
	}
	references := collectJSONFieldStrings(document, "resourceId")
	if _, ok := references["resource-old"]; !ok {
		t.Fatalf("scene overlay media resource not collected: %#v", references)
	}

	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	remapped, changed, err := remapTheaterPackageJSON(raw, theaterPackageRemap{
		scenes: map[string]string{}, objects: map[string]string{}, resources: map[string]string{"resource-old": "resource-new"},
		audio: map[string]string{}, appearance: map[string]string{}, attachments: map[string]string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected scene overlay media resource remap")
	}
	var result map[string]any
	if err := json.Unmarshal(remapped, &result); err != nil {
		t.Fatal(err)
	}
	scenes := result["scenes"].(map[string]any)
	scene := scenes["scene-old"].(map[string]any)
	state := scene["state"].(map[string]any)
	overlay := state["sceneOverlays"].([]any)[0].(map[string]any)
	if overlay["effectId"] != "custom.media" {
		t.Fatalf("scene overlay effectId changed: %#v", overlay["effectId"])
	}
	media := overlay["media"].(map[string]any)
	if media["resourceId"] != "resource-new" {
		t.Fatalf("scene overlay resourceId not remapped: %#v", media["resourceId"])
	}
}

func TestRemapTheaterPackageJSONPreservesWebEffectHTML(t *testing.T) {
	html := `<script>const refs = "resource-old audio-old world-old channel-old"</script>`
	raw, err := json.Marshal(map[string]any{
		"effect": map[string]any{
			"kind":  "web",
			"web":   map[string]any{"html": html},
			"media": map[string]any{"resourceId": "resource-old"},
			"audio": map[string]any{"assetId": "audio-old"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	remapped, changed, err := remapTheaterPackageJSON(raw, theaterPackageRemap{
		resources: map[string]string{"resource-old": "resource-new"},
		audio:     map[string]string{"audio-old": "audio-new"}, appearance: map[string]string{}, attachments: map[string]string{},
		sourceWorldID: "world-old", worldID: "world-new", sourceChannelID: "channel-old", channelID: "channel-new",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected non-HTML effect references to be remapped")
	}
	var result map[string]any
	if err := json.Unmarshal(remapped, &result); err != nil {
		t.Fatal(err)
	}
	effect := result["effect"].(map[string]any)
	if got := effect["web"].(map[string]any)["html"]; got != html {
		t.Fatalf("web effect HTML changed during package remap: %q", got)
	}
	if got := effect["media"].(map[string]any)["resourceId"]; got != "resource-new" {
		t.Fatalf("media resourceId = %#v, want resource-new", got)
	}
	if got := effect["audio"].(map[string]any)["assetId"]; got != "audio-new" {
		t.Fatalf("audio assetId = %#v, want audio-new", got)
	}
}

func TestLoadTheaterEffectPackageDocumentBypassesFullSnapshotLimit(t *testing.T) {
	ownerID, worldID, _ := initWorldTheaterServiceTest(t)
	room, err := model.TheaterRoomCreateIfMissing(worldID, "", ownerID)
	if err != nil {
		t.Fatal(err)
	}
	scene := model.TheaterSceneModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: "scene-export"}, RoomID: room.ID, Name: "Export Scene",
		StateJSON: "{}", SchemaVersion: model.TheaterSchemaVersion, CreatedBy: ownerID, UpdatedBy: ownerID,
	}
	if err := model.GetDB().Create(&scene).Error; err != nil {
		t.Fatal(err)
	}
	largeContent := `{"text":"` + strings.Repeat("x", theaterMaxSnapshotBytes) + `"}`
	effectContent := worldTheaterPayload(t, map[string]any{"effect": map[string]any{
		"version": 1, "kind": "web", "keywords": []string{}, "targetActorName": "", "durationMs": 3000, "cooldownMs": 0,
		"media": nil, "audio": nil, "builtin": nil, "web": map[string]any{"html": "<p>portable</p>"},
	}})
	objects := []model.TheaterObjectModel{
		{
			StringPKBaseModel: model.StringPKBaseModel{ID: "large-non-effect"}, RoomID: room.ID, SceneID: scene.ID, Kind: "text", Name: "Large",
			Width: 10, Height: 10, Scale: 1, ScaleX: 1, ScaleY: 1, OrderKey: "a", Visible: true, AspectRatioLocked: true,
			ContentJSON: largeContent, ActionsJSON: "[]", MetadataJSON: "{}", SchemaVersion: model.TheaterSchemaVersion, CreatedBy: ownerID, UpdatedBy: ownerID,
		},
		{
			StringPKBaseModel: model.StringPKBaseModel{ID: "portable-effect"}, RoomID: room.ID, SceneID: scene.ID, Kind: "effect", Name: "Portable Effect",
			Width: 1600, Height: 900, Scale: 1, ScaleX: 1, ScaleY: 1, OrderKey: "b", Visible: true, AspectRatioLocked: true,
			ContentJSON: string(effectContent), ActionsJSON: "[]", MetadataJSON: "{}", SchemaVersion: model.TheaterSchemaVersion, CreatedBy: ownerID, UpdatedBy: ownerID,
		},
	}
	if err := model.GetDB().Create(&objects).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := buildTheaterSnapshot(model.GetDB(), room, true); err == nil {
		t.Fatal("expected full theater snapshot to exceed its size limit")
	}
	document, err := loadTheaterEffectPackageDocument(room.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Effects) != 1 || document.Effects[0].Object.ID != "portable-effect" {
		t.Fatalf("unexpected exported effects: %#v", document.Effects)
	}
	if document.Effects[0].SourceSceneID != scene.ID || document.Effects[0].SourceSceneName != scene.Name {
		t.Fatalf("scene metadata lost: %#v", document.Effects[0])
	}
}

func TestExtractTheaterPackageZIPRejectsTraversalAndSymlink(t *testing.T) {
	tests := []struct {
		name string
		path string
		mode os.FileMode
	}{
		{name: "traversal", path: "../escape.txt"},
		{name: "absolute", path: "/escape.txt"},
		{name: "symlink", path: "link", mode: os.ModeSymlink | 0o777},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			archivePath := filepath.Join(t.TempDir(), "package.zip")
			file, err := os.Create(archivePath)
			if err != nil {
				t.Fatal(err)
			}
			writer := zip.NewWriter(file)
			header := &zip.FileHeader{Name: test.path, Method: zip.Store}
			if test.mode != 0 {
				header.SetMode(test.mode)
			}
			entry, err := writer.CreateHeader(header)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write([]byte("data")); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			if err := extractTheaterPackageZIP(archivePath, t.TempDir()); err == nil {
				t.Fatal("expected unsafe ZIP to be rejected")
			}
		})
	}
}

func TestLoadAndValidateTheaterPackageChecksHash(t *testing.T) {
	root := t.TempDir()
	documentPath := filepath.Join(root, "stage", "document.json")
	if err := os.MkdirAll(filepath.Dir(documentPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(documentPath, []byte(`{"activeSceneId":null,"liveState":{},"scenes":{},"persistentObjects":{},"characters":{},"resources":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	document, err := theaterPackageFile(documentPath, "application/json", "document.json")
	if err != nil {
		t.Fatal(err)
	}
	document.Path = "stage/document.json"
	manifest := TheaterPackageManifest{PackageVersion: theaterPackageVersion, SchemaVersion: 1, PackageID: "package-test", Document: document, Resources: []TheaterPackageResource{}, Audio: []TheaterPackageAudio{}}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "manifest.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadAndValidateTheaterPackage(root); err != nil {
		t.Fatalf("valid package rejected: %v", err)
	}
	if err := os.WriteFile(documentPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadAndValidateTheaterPackage(root); err == nil {
		t.Fatal("expected hash mismatch")
	}
}

func TestRemapTheaterPackageSnapshotCreatesIndependentReferences(t *testing.T) {
	owner := "user-old"
	identity := "identity-old"
	parent := "object-parent"
	active := "scene-old"
	snapshot := TheaterSharedSnapshot{
		ActiveSceneID: &active,
		LiveState:     json.RawMessage(`{"worldId":"world-old","channelId":"channel-old","assetId":"audio-old"}`),
		Scenes: map[string]TheaterSceneSnapshot{
			"scene-old": {
				ID: "scene-old", Name: "Scene", SwitchText: "Scene dialogue", State: json.RawMessage(`{"resourceId":"resource-old"}`),
				Objects: map[string]TheaterObjectSnapshot{
					"object-parent": {ID: "object-parent", Kind: "group", Width: 10, Height: 10, Visible: true, Content: json.RawMessage(`{}`), Actions: json.RawMessage(`[]`), Metadata: json.RawMessage(`{}`)},
					"object-child": {
						ID: "object-child", ParentID: &parent, Kind: "image", Width: 10, Height: 10, Visible: true,
						OwnerUserID: &owner, CharacterIdentityID: &identity,
						Content: json.RawMessage(`{"resourceId":"resource-old","url":"/api/v1/worlds/world-old/channels/channel-old/theater/resources/resource-old/variants/display/content","fallback":{"resourceId":"resource-old","url":"https://old-s3.example.test/attachments/image.webp"}}`),
						Actions: json.RawMessage(`[{"sceneId":"scene-old","objectId":"object-parent","assetId":"audio-old","resourceAttachmentId":"attachment-old","identityId":"identity-old"}]`), Metadata: json.RawMessage(`{}`),
					},
				},
			},
		},
		PersistentObjects: map[string]TheaterObjectSnapshot{}, Characters: map[string]TheaterObjectSnapshot{}, Resources: map[string]TheaterResourcePublic{},
	}
	remap := theaterPackageRemap{
		scenes:    map[string]string{"scene-old": "scene-new"},
		objects:   map[string]string{"object-parent": "parent-new", "object-child": "child-new"},
		resources: map[string]string{"resource-old": "resource-new"},
		audio:     map[string]string{"audio-old": "audio-new"}, appearance: map[string]string{}, attachments: map[string]string{"attachment-old": "attachment-new"},
		sourceWorldID: "world-old", sourceChannelID: "channel-old", worldID: "world-new", channelID: "channel-new", resourceChannelID: "channel-new",
	}
	result, warnings, err := remapTheaterPackageSnapshot(snapshot, remap)
	if err != nil {
		t.Fatal(err)
	}
	if result.ActiveSceneID == nil || *result.ActiveSceneID != "scene-new" {
		t.Fatalf("active scene not remapped: %#v", result.ActiveSceneID)
	}
	child := result.Scenes["scene-new"].Objects["child-new"]
	if child.ParentID == nil || *child.ParentID != "parent-new" {
		t.Fatalf("parent not remapped: %#v", child.ParentID)
	}
	if child.OwnerUserID != nil || child.CharacterIdentityID != nil {
		t.Fatal("identity ownership should be cleared")
	}
	combined := string(child.Content) + string(child.Actions) + string(result.LiveState)
	for _, expected := range []string{"resource-new", "audio-new", "attachment-new", "scene-new", "parent-new", "world-new", "channel-new"} {
		if !strings.Contains(combined, expected) {
			t.Fatalf("missing remapped reference %q in %s", expected, combined)
		}
	}
	if result.Scenes["scene-new"].SwitchText != "Scene dialogue" {
		t.Fatalf("switch text not preserved: %q", result.Scenes["scene-new"].SwitchText)
	}
	if len(warnings) == 0 {
		t.Fatal("expected identity remap warning")
	}
	if !strings.Contains(string(child.Content), `/api/v1/worlds/world-new/channels/channel-new/theater/resources/resource-new/variants/display/content`) {
		t.Fatalf("resource URL not canonicalized: %s", child.Content)
	}
	if !strings.Contains(string(child.Content), `/api/v1/worlds/world-new/channels/channel-new/theater/resources/resource-new/content`) {
		t.Fatalf("S3 resource URL not canonicalized: %s", child.Content)
	}
}

func TestSanitizeImportedTheaterActions(t *testing.T) {
	t.Run("cross world removes non-portable and stale actions", func(t *testing.T) {
		raw := json.RawMessage(`[
			{"id":"clue-top","type":"clue.execute","payload":{"version":1,"entries":[{"id":"entry-top","clueId":"clue-top-id","targets":[],"present":false,"confirm":false}]}},
			{"id":"scene-stale","type":"scene.apply","payload":{"sceneId":null}},
			{"id":"object-stale","type":"object.toggle","payload":{"objectId":null}},
			{"id":"effect-stale","type":"effect.play","payload":{"effectId":null}},
			{"id":"sequence","type":"action.sequence","payload":{"version":1,"name":"Sequence","steps":[
				{"id":"bad-step","sceneId":null,"timing":{"mode":"after"},"action":{"type":"effect.play","payload":{"effectId":null}}},
				{"id":"good-step","sceneId":null,"timing":{"mode":"after"},"action":{"type":"chat.insert","payload":{"text":"ok"}}}
			]}},
			{"id":"empty-sequence","type":"action.sequence","payload":{"version":1,"name":"Empty","steps":[{"id":"only-bad","sceneId":null,"timing":{"mode":"after"},"action":{"type":"object.toggle","payload":{"objectId":null}}}]}}
		]`)
		sanitized, changed, err := sanitizeImportedTheaterActions(raw, theaterPackageRemap{sourceWorldID: "world-old", worldID: "world-new"})
		if err != nil {
			t.Fatal(err)
		}
		if !changed {
			t.Fatal("expected stale imported actions to be removed")
		}
		text := string(sanitized)
		for _, removed := range []string{"clue-top", "scene-stale", "object-stale", "effect-stale", "bad-step", "empty-sequence"} {
			if strings.Contains(text, removed) {
				t.Fatalf("stale action %q survived: %s", removed, text)
			}
		}
		for _, kept := range []string{"sequence", "good-step"} {
			if !strings.Contains(text, kept) {
				t.Fatalf("valid action %q was removed: %s", kept, text)
			}
		}
		if err := validateTheaterActions(sanitized); err != nil {
			t.Fatalf("sanitized actions should remain schema-valid: %v\n%s", err, sanitized)
		}
	})

	t.Run("same world keeps clue entry but drops cleared targets", func(t *testing.T) {
		raw := json.RawMessage(`[{"id":"clue-top","type":"clue.execute","payload":{"version":1,"entries":[{"id":"entry-top","clueId":"clue-top-id","targets":[{"userId":null,"access":"view"}],"present":false,"confirm":false}]}}]`)
		sanitized, changed, err := sanitizeImportedTheaterActions(raw, theaterPackageRemap{sourceWorldID: "world-same", worldID: "world-same"})
		if err != nil {
			t.Fatal(err)
		}
		if !changed || !strings.Contains(string(sanitized), `"clueId":"clue-top-id"`) || strings.Contains(string(sanitized), `"userId":null`) {
			t.Fatalf("same-world clue cleanup mismatch: %s", sanitized)
		}
		if err := validateTheaterActions(sanitized); err != nil {
			t.Fatalf("same-world clue action should remain schema-valid: %v\n%s", err, sanitized)
		}
	})
}

func TestTheaterStoragePreviewFindsAllReferencedMediaAndImageMigrationExcludesIt(t *testing.T) {
	actorID, worldID, channelID := initWorldTheaterServiceTest(t)
	previousStorage := objectStorage.Load()
	objectStorage.Store(nil)
	t.Cleanup(func() { objectStorage.Store(previousStorage) })
	room, err := model.TheaterRoomCreateIfMissing(worldID, "", actorID)
	if err != nil {
		t.Fatal(err)
	}
	resourceAttachment := model.AttachmentModel{Filename: "scene.png", Size: 10, MimeType: "image/png", UserID: actorID, ChannelID: channelID, StorageType: model.StorageLocal, ObjectKey: "attachments/scene.png"}
	if err := model.GetDB().Create(&resourceAttachment).Error; err != nil {
		t.Fatal(err)
	}
	readyAt := time.Now()
	if err := model.GetDB().Create(&model.TheaterResourceModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()}, RoomID: room.ID,
		AttachmentID: resourceAttachment.ID, Kind: "static_image", ContentHash: "hash", SizeBytes: 10,
		MimeType: "image/png", OriginalFilename: "scene.png", Status: "ready", ProcessingProgress: 1,
		VariantsJSON: "[]", CreatedBy: actorID, ReadyAt: &readyAt,
	}).Error; err != nil {
		t.Fatal(err)
	}
	legacyTheaterAttachment := model.AttachmentModel{Filename: "effect.webm", Size: 20, MimeType: "video/webm", UserID: actorID, ChannelID: channelID, StorageType: model.StorageLocal, ObjectKey: "attachments/effect.webm", RootID: utils.NewID(), RootIDType: "theater-appearance"}
	if err := model.GetDB().Create(&legacyTheaterAttachment).Error; err != nil {
		t.Fatal(err)
	}
	unrelated := model.AttachmentModel{Filename: "message.png", Size: 30, MimeType: "image/png", UserID: actorID, ChannelID: channelID, StorageType: model.StorageLocal, ObjectKey: "attachments/message.png"}
	if err := model.GetDB().Create(&unrelated).Error; err != nil {
		t.Fatal(err)
	}
	theaterStats, err := GetStorageMigrationPreview(S3MigrationKindTheater, StorageMigrationTargetS3)
	if err != nil {
		t.Fatal(err)
	}
	if theaterStats.Pending != 2 {
		t.Fatalf("unexpected theater migration count: %d", theaterStats.Pending)
	}
	imageStats, err := GetMigrationPreview()
	if err != nil {
		t.Fatal(err)
	}
	if imageStats.Pending != 1 {
		t.Fatalf("theater image must be excluded from compression migration, pending=%d", imageStats.Pending)
	}
	s3ImageStats, err := GetS3MigrationPreview(S3MigrationKindImages)
	if err != nil {
		t.Fatal(err)
	}
	if s3ImageStats.Pending != 1 {
		t.Fatalf("theater image must use theater storage migration, pending=%d", s3ImageStats.Pending)
	}
}

func TestTheaterPackageImportAppendsAndIsJobIdempotent(t *testing.T) {
	actorID, sourceWorldID, sourceChannelID := initWorldTheaterServiceTest(t)
	storageDir := t.TempDir()
	theaterPackageWorkerState.Lock()
	theaterPackageWorkerState.config.StorageDir = storageDir
	theaterPackageWorkerState.Unlock()
	previousStorage := objectStorage.Load()
	t.Cleanup(func() { objectStorage.Store(previousStorage) })
	if _, err := InitStorageManager(utils.StorageConfig{Mode: utils.StorageModeLocal, Local: utils.LocalStorageConfig{UploadDir: t.TempDir(), TempDir: t.TempDir()}}); err != nil {
		t.Fatal(err)
	}

	sourceRoom, err := model.TheaterRoomCreateIfMissing(sourceWorldID, "", actorID)
	if err != nil {
		t.Fatal(err)
	}
	sourceSceneID := "source-scene-" + utils.NewIDWithLength(6)
	if err := model.GetDB().Create(&model.TheaterSceneModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: sourceSceneID}, RoomID: sourceRoom.ID,
		Name: "Imported Scene", SwitchText: "Imported dialogue", SortOrder: 1, StateJSON: theaterPackageSurfaceMediaFxState, SchemaVersion: model.TheaterSchemaVersion,
		CreatedBy: actorID, UpdatedBy: actorID,
	}).Error; err != nil {
		t.Fatal(err)
	}
	sourceObjectID := "source-object-" + utils.NewIDWithLength(6)
	if err := model.GetDB().Create(&model.TheaterObjectModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: sourceObjectID},
		RoomID:            sourceRoom.ID, SceneID: sourceSceneID, Kind: "image", Name: "Imported Object",
		Width: 320, Height: 90, Scale: 1.25, ScaleX: 1.25, ScaleY: 0.75, Visible: true,
		AspectRatioLocked: false, OrderKey: "a", ContentJSON: `{}`, ActionsJSON: `[]`, MetadataJSON: `{}`,
		SchemaVersion: model.TheaterSchemaVersion, CreatedBy: actorID, UpdatedBy: actorID,
	}).Error; err != nil {
		t.Fatal(err)
	}
	// Seed an explicit false without GORM's default:true replacing the fixture value.
	if err := model.GetDB().Model(&model.TheaterObjectModel{}).
		Where("room_id = ? AND id = ?", sourceRoom.ID, sourceObjectID).
		Updates(map[string]any{"aspect_ratio_locked": false}).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Model(&model.TheaterRoomModel{}).Where("id = ?", sourceRoom.ID).Updates(map[string]any{"active_scene_id": sourceSceneID, "state_json": `{}`}).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Model(&model.WorldModel{}).Where("id = ?", sourceWorldID).Update("theater_presentation_template_json", theaterPackageWorldPresentationJSON).Error; err != nil {
		t.Fatal(err)
	}
	resourceBytes := []byte("theater-package-resource")
	resourceHash := sha256.Sum256(resourceBytes)
	resourceTemp := filepath.Join(t.TempDir(), "resource.bin")
	if err := os.WriteFile(resourceTemp, resourceBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	location, err := PersistAttachmentFile(resourceHash[:], int64(len(resourceBytes)), resourceTemp, "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}
	attachment := model.AttachmentModel{
		Hash: model.ByteArray(resourceHash[:]), Filename: "resource.bin", Size: int64(len(resourceBytes)),
		MimeType: "application/octet-stream", UserID: actorID, ChannelID: sourceChannelID,
		StorageType: location.StorageType, ObjectKey: location.ObjectKey, ExternalURL: location.ExternalURL,
	}
	if err := model.GetDB().Create(&attachment).Error; err != nil {
		t.Fatal(err)
	}
	readyAt := time.Now()
	if err := model.GetDB().Create(&model.TheaterResourceModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: "source-resource-" + utils.NewIDWithLength(6)},
		RoomID:            sourceRoom.ID, AttachmentID: attachment.ID, Kind: "file", ContentHash: hex.EncodeToString(resourceHash[:]),
		SizeBytes: int64(len(resourceBytes)), MimeType: "application/octet-stream", OriginalFilename: "resource.bin",
		Status: "ready", ProcessingProgress: 1, VariantsJSON: `[]`, CreatedBy: actorID, ReadyAt: &readyAt,
	}).Error; err != nil {
		t.Fatal(err)
	}

	exportJob := &model.TheaterPackageJobModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()}, Type: model.TheaterPackageJobTypeExport,
		Status: model.TheaterPackageJobStatusRunning, ActorUserID: actorID, SourceWorldID: sourceWorldID, InputChannelID: sourceChannelID,
	}
	if err := model.GetDB().Create(exportJob).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := exportTheaterPackage(t.Context(), exportJob); err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Where("id = ?", exportJob.ID).First(exportJob).Error; err != nil {
		t.Fatal(err)
	}
	if exportJob.OutputFilePath == "" {
		t.Fatal("export path missing")
	}
	extracted := t.TempDir()
	if err := extractTheaterPackageZIP(exportJob.OutputFilePath, extracted); err != nil {
		t.Fatal(err)
	}
	var document TheaterSharedSnapshot
	if err := decodeStrictJSONFile(filepath.Join(extracted, "stage", "document.json"), &document); err != nil {
		t.Fatal(err)
	}
	exportedObject, ok := document.Scenes[sourceSceneID].Objects[sourceObjectID]
	if !ok || exportedObject.AspectRatioLocked == nil || *exportedObject.AspectRatioLocked {
		t.Fatalf("exported object lost explicit aspectRatioLocked=false: %#v", exportedObject)
	}
	if exportedObject.Width != 320 || exportedObject.Height != 90 || exportedObject.ScaleX != 1.25 || exportedObject.ScaleY != 0.75 {
		t.Fatalf("export changed object dimensions or scales: %#v", exportedObject)
	}

	targetWorldID := "target-world-" + utils.NewIDWithLength(6)
	targetChannelID := "target-channel-" + utils.NewIDWithLength(6)
	if err := model.GetDB().Create(&model.WorldModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: targetWorldID}, Name: "Target", OwnerID: actorID,
		InviteSlug: utils.NewIDWithLength(12), Status: "active",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Create(&model.WorldMemberModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()}, WorldID: targetWorldID,
		UserID: actorID, Role: model.WorldRoleOwner, JoinedAt: time.Now(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Create(&model.ChannelModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: targetChannelID}, WorldID: targetWorldID,
		Name: "Target Stage", Status: model.ChannelStatusActive,
	}).Error; err != nil {
		t.Fatal(err)
	}
	targetRoom, err := model.TheaterRoomCreateIfMissing(targetWorldID, "", actorID)
	if err != nil {
		t.Fatal(err)
	}
	existingSceneID := "existing-scene-" + utils.NewIDWithLength(6)
	if err := model.GetDB().Create(&model.TheaterSceneModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: existingSceneID}, RoomID: targetRoom.ID,
		Name: "Existing", SortOrder: 1, StateJSON: `{}`, SchemaVersion: model.TheaterSchemaVersion,
		CreatedBy: actorID, UpdatedBy: actorID,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Model(&model.TheaterRoomModel{}).Where("id = ?", targetRoom.ID).Update("active_scene_id", existingSceneID).Error; err != nil {
		t.Fatal(err)
	}

	importJob := &model.TheaterPackageJobModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()}, Type: model.TheaterPackageJobTypeImport,
		Status: model.TheaterPackageJobStatusRunning, ActorUserID: actorID, TargetWorldID: targetWorldID,
		InputChannelID: targetChannelID, InputFilePath: exportJob.OutputFilePath,
	}
	if err := model.GetDB().Create(importJob).Error; err != nil {
		t.Fatal(err)
	}
	summary, err := importTheaterPackage(t.Context(), importJob)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Scenes != 1 || len(summary.ImportedSceneIDs) != 1 || summary.ImportedSceneIDs[0] == sourceSceneID {
		t.Fatalf("unexpected import summary: %#v", summary)
	}
	assertTheaterPackageTarget(t, targetRoom.ID, existingSceneID, 2, 1, 1)
	var importedObject model.TheaterObjectModel
	if err := model.GetDB().Where("room_id = ? AND scene_id = ? AND name = ?", targetRoom.ID, summary.ImportedSceneIDs[0], "Imported Object").First(&importedObject).Error; err != nil {
		t.Fatal(err)
	}
	if importedObject.AspectRatioLocked || !importedObject.Visible || importedObject.Width != 320 || importedObject.Height != 90 || importedObject.ScaleX != 1.25 || importedObject.ScaleY != 0.75 {
		t.Fatalf("package round-trip changed object aspect ratio lock, visibility, dimensions or scales: %#v", importedObject)
	}
	var importedScene model.TheaterSceneModel
	if err := model.GetDB().Where("room_id = ? AND name = ?", targetRoom.ID, "Imported Scene").First(&importedScene).Error; err != nil {
		t.Fatal(err)
	}
	if importedScene.SwitchText != "Imported dialogue" {
		t.Fatalf("imported switch text = %q", importedScene.SwitchText)
	}
	var importedState struct {
		SurfaceStyles struct {
			Background struct {
				MediaFx *protocol.MediaFxSpec `json:"mediaFx"`
			} `json:"background"`
			Foreground map[string]any `json:"foreground"`
		} `json:"surfaceStyles"`
	}
	if err := json.Unmarshal([]byte(importedScene.StateJSON), &importedState); err != nil {
		t.Fatal(err)
	}
	if fx := importedState.SurfaceStyles.Background.MediaFx; fx == nil || fx.Motion.Preset != protocol.MediaFxMotionDrift || fx.Filter.Brightness != 0.6 {
		t.Fatalf("surface mediaFx not preserved: %s", importedScene.StateJSON)
	}
	if _, ok := importedState.SurfaceStyles.Foreground["mediaFx"]; ok {
		t.Fatalf("foreground gained mediaFx: %s", importedScene.StateJSON)
	}
	var targetWorld model.WorldModel
	if err := model.GetDB().Where("id = ?", targetWorldID).First(&targetWorld).Error; err != nil {
		t.Fatal(err)
	}
	if portrait := targetWorld.GetTheaterPresentationTemplate().Portrait; portrait == nil || portrait.MediaFx == nil || portrait.MediaFx.Motion.Preset != protocol.MediaFxMotionBreathe {
		t.Fatalf("world presentation mediaFx not imported: %s", targetWorld.TheaterPresentationTemplateJSON)
	}
	if _, err := importTheaterPackage(t.Context(), importJob); err != nil {
		t.Fatal(err)
	}
	assertTheaterPackageTarget(t, targetRoom.ID, existingSceneID, 2, 1, 1)

	secondJob := *importJob
	secondJob.ID = utils.NewID()
	secondJob.CreatedAt = time.Time{}
	secondJob.UpdatedAt = time.Time{}
	if err := model.GetDB().Create(&secondJob).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := importTheaterPackage(t.Context(), &secondJob); err != nil {
		t.Fatal(err)
	}
	assertTheaterPackageTarget(t, targetRoom.ID, existingSceneID, 3, 2, 2)

	var importedResource model.TheaterResourceModel
	if err := model.GetDB().Where("room_id = ?", targetRoom.ID).Order("created_at ASC").First(&importedResource).Error; err != nil {
		t.Fatal(err)
	}
	var importedAttachment model.AttachmentModel
	if err := model.GetDB().Where("id = ?", importedResource.AttachmentID).First(&importedAttachment).Error; err != nil {
		t.Fatal(err)
	}
	materialized, err := MaterializeAttachmentToTempFile(&importedAttachment)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(materialized)
	actualResourceBytes, err := os.ReadFile(materialized)
	if err != nil {
		t.Fatal(err)
	}
	if string(actualResourceBytes) != string(resourceBytes) {
		t.Fatalf("resource content mismatch: %q", actualResourceBytes)
	}
}

const theaterPackageSurfaceMediaFxState = `{"surfaceStyles":{` +
	`"background":{"brightness":0,"blurPx":40,"opacity":0.9,"zoom":1.2,"fit":"cover","overlay":{"enabled":true,"color":"#000000","opacity":0.4},` +
	`"mediaFx":{"version":1,"motion":{"preset":"drift","intensity":0.5,"durationMs":12000,"loop":true},` +
	`"filter":{"brightness":0.6,"contrast":1.08,"saturation":0.5,"grayscale":0,"sepia":0,"hueRotate":10,"blurPx":0}}},` +
	`"foreground":{"brightness":1,"blurPx":0,"opacity":1,"zoom":1,"fit":"cover","overlay":{"enabled":false,"color":"#000000","opacity":0.4}}}}`

const theaterPackageWorldPresentationJSON = `{"portrait":{"enabled":true,` +
	`"transform":{"x":0,"y":0,"width":1,"height":1,"rotation":0,"opacity":1,"zIndex":0},` +
	`"fit":"cover","playbackRate":1,"blendMode":"normal","fadeDurationMs":0,` +
	`"mediaFx":{"version":1,"motion":{"preset":"breathe","intensity":0.5,"durationMs":4000,"loop":true},` +
	`"filter":{"brightness":1,"contrast":1,"saturation":1,"grayscale":0,"sepia":0,"hueRotate":0,"blurPx":0}}}}`

func TestTheaterPackageWorldPresentationValidation(t *testing.T) {
	normalized, err := normalizeTheaterPackageWorldPresentation([]byte(theaterPackageWorldPresentationJSON))
	if err != nil {
		t.Fatalf("valid world presentation rejected: %v", err)
	}
	var template protocol.WorldTheaterPresentationTemplate
	if err := json.Unmarshal(normalized, &template); err != nil || template.Portrait == nil || template.Portrait.MediaFx == nil {
		t.Fatalf("normalized world presentation lost mediaFx: %s (%v)", normalized, err)
	}
	for name, raw := range map[string]string{
		"mediaFx v2 bare": strings.Replace(theaterPackageWorldPresentationJSON, `"version":1`, `"version":2`, 1),
		"mediaFx v3 bare": strings.Replace(theaterPackageWorldPresentationJSON, `"version":1`, `"version":3`, 1),
		"mediaFx v4 bare": strings.Replace(theaterPackageWorldPresentationJSON, `"version":1`, `"version":4`, 1),
		"mediaFx v5 bare": strings.Replace(theaterPackageWorldPresentationJSON, `"version":1`, `"version":5`, 1),
		"mediaFx version": strings.Replace(theaterPackageWorldPresentationJSON, `"version":1`, `"version":6`, 1),
		"mediaFx preset":  strings.Replace(theaterPackageWorldPresentationJSON, `"breathe"`, `"spin"`, 1),
		"mediaFx range":   strings.Replace(theaterPackageWorldPresentationJSON, `"blurPx":0}`, `"blurPx":99}`, 1),
		"unknown field":   strings.Replace(theaterPackageWorldPresentationJSON, `{"portrait"`, `{"script":"x","portrait"`, 1),
		"trailing value":  theaterPackageWorldPresentationJSON + `{}`,
	} {
		if raw == theaterPackageWorldPresentationJSON {
			t.Fatalf("%s: fixture replacement did not apply", name)
		}
		if _, err := normalizeTheaterPackageWorldPresentation([]byte(raw)); err == nil {
			t.Fatalf("%s: invalid world presentation accepted", name)
		}
	}

	v2Raw := strings.Replace(strings.Replace(theaterPackageWorldPresentationJSON, `"version":1`, `"version":2`, 1),
		`"blurPx":0}}`, `"blurPx":0},"advanced":{"pixelate":0.5,"rgbSplit":0,"scanline":0.2}}`, 1)
	if v2Raw == theaterPackageWorldPresentationJSON {
		t.Fatal("v2 fixture replacement did not apply")
	}
	if v2Normalized, err := normalizeTheaterPackageWorldPresentation([]byte(v2Raw)); err != nil || !strings.Contains(string(v2Normalized), `"advanced":{"pixelate":0.5`) {
		t.Fatalf("valid v2 world presentation rejected or lost advanced: %s (%v)", v2Normalized, err)
	}
	if _, err := normalizeTheaterPackageWorldPresentation([]byte(strings.Replace(v2Raw, `"scanline":0.2`, `"scanline":0.2,"shader":"x"`, 1))); err == nil || !strings.Contains(err.Error(), `unknown field "shader"`) {
		t.Fatalf("unknown advanced field must be rejected, got %v", err)
	}
	if _, err := normalizeTheaterPackageWorldPresentation([]byte(strings.Replace(v2Raw, `"scanline":0.2`, `"scanline":0.2,"grain":0`, 1))); err == nil {
		t.Fatal("v2 mediaFx carrying a v3-only effect must be rejected")
	}
	if _, err := normalizeTheaterPackageWorldPresentation([]byte(strings.Replace(v2Raw, `"scanline":0.2`, `"scanline":0.2,"grain":null`, 1))); err == nil {
		t.Fatal("v2 mediaFx carrying a null v3-only effect must be rejected")
	}
	v3Raw := strings.Replace(strings.Replace(v2Raw, `"version":2`, `"version":3`, 1),
		`"scanline":0.2`, `"scanline":0.2,"vignette":0.4,"grain":0,"posterize":0,"negative":0,"sharpen":0,"edge":0.3`, 1)
	if v3Normalized, err := normalizeTheaterPackageWorldPresentation([]byte(v3Raw)); err != nil || !strings.Contains(string(v3Normalized), `"grain":0,`) || !strings.Contains(string(v3Normalized), `"edge":0.3`) {
		t.Fatalf("valid v3 world presentation rejected or lost advanced: %s (%v)", v3Normalized, err)
	}
	if _, err := normalizeTheaterPackageWorldPresentation([]byte(strings.Replace(v3Raw, `"edge":0.3`, `"edge":0.3,"halo":1`, 1))); err == nil || !strings.Contains(err.Error(), `unknown field "halo"`) {
		t.Fatalf("unknown v3 advanced field must be rejected, got %v", err)
	}
	if _, err := normalizeTheaterPackageWorldPresentation([]byte(strings.Replace(v3Raw, `"edge":0.3`, `"edge":0.3,"bloom":1`, 1))); err == nil || !strings.Contains(err.Error(), `advanced.bloom is not allowed in version 3`) {
		t.Fatalf("v3 mediaFx carrying bloom must be rejected, got %v", err)
	}
	const temporal = `"temporal":{"grain":0.4,"flicker":0,"glitch":0.2,"scanlineRoll":0,"speed":1.5}`
	if _, err := normalizeTheaterPackageWorldPresentation([]byte(strings.Replace(v3Raw, `"edge":0.3}`, `"edge":0.3},`+temporal, 1))); err == nil {
		t.Fatal("v3 mediaFx carrying temporal must be rejected")
	}
	if _, err := normalizeTheaterPackageWorldPresentation([]byte(strings.Replace(v3Raw, `"edge":0.3}`, `"edge":0.3},"temporal":null`, 1))); err == nil {
		t.Fatal("v3 mediaFx carrying temporal:null must be rejected")
	}
	v4Raw := strings.Replace(strings.Replace(v3Raw, `"version":3`, `"version":4`, 1), `"edge":0.3}`, `"edge":0.3},`+temporal, 1)
	if v4Normalized, err := normalizeTheaterPackageWorldPresentation([]byte(v4Raw)); err != nil || !strings.Contains(string(v4Normalized), temporal) {
		t.Fatalf("valid v4 world presentation rejected or lost temporal: %s (%v)", v4Normalized, err)
	}
	if _, err := normalizeTheaterPackageWorldPresentation([]byte(strings.Replace(v4Raw, `"speed":1.5`, `"speed":1.5,"seed":3`, 1))); err == nil || !strings.Contains(err.Error(), `unknown field "seed"`) {
		t.Fatalf("unknown v4 temporal field must be rejected, got %v", err)
	}
	if _, err := normalizeTheaterPackageWorldPresentation([]byte(strings.Replace(v4Raw, `,"speed":1.5`, ``, 1))); err == nil {
		t.Fatal("v4 mediaFx missing a temporal field must be rejected")
	}
	if _, err := normalizeTheaterPackageWorldPresentation([]byte(strings.Replace(v4Raw, temporal, `"temporal":null`, 1))); err == nil {
		t.Fatal("v4 mediaFx carrying temporal:null must be rejected")
	}
	if _, err := normalizeTheaterPackageWorldPresentation([]byte(strings.Replace(v4Raw, `"edge":0.3`, `"edge":0.3,"glow":0`, 1))); err == nil || !strings.Contains(err.Error(), `advanced.glow is not allowed in version 4`) {
		t.Fatalf("v4 mediaFx carrying glow must be rejected, got %v", err)
	}
	v5Raw := strings.Replace(strings.Replace(v4Raw, `"version":4`, `"version":5`, 1), `"edge":0.3`, `"edge":0.3,"bloom":0.6,"glow":0`, 1)
	if v5Normalized, err := normalizeTheaterPackageWorldPresentation([]byte(v5Raw)); err != nil || !strings.Contains(string(v5Normalized), `"bloom":0.6,"glow":0}`) || !strings.Contains(string(v5Normalized), temporal) {
		t.Fatalf("valid v5 world presentation rejected or lost bloom / glow: %s (%v)", v5Normalized, err)
	}
	if _, err := normalizeTheaterPackageWorldPresentation([]byte(strings.Replace(v5Raw, `,"glow":0`, ``, 1))); err == nil || !strings.Contains(err.Error(), `advanced.glow is required in version 5`) {
		t.Fatalf("v5 mediaFx missing glow must be rejected, got %v", err)
	}
	if _, err := normalizeTheaterPackageWorldPresentation([]byte(strings.Replace(v5Raw, `"bloom":0.6`, `"bloom":1.6`, 1))); err == nil {
		t.Fatal("v5 mediaFx with bloom out of range must be rejected")
	}

	dialogue := protocol.DefaultTheaterDialogueStyle()
	template.Dialogue = &protocol.TheaterDialogueBoxTemplate{
		Transform: dialogue.Transform, Padding: dialogue.Padding, NameGap: dialogue.NameGap,
		TextAlign: dialogue.TextAlign, ContentColor: dialogue.ContentColor,
		CharactersPerSecond: dialogue.CharactersPerSecond,
		Frame: &protocol.TheaterVisualLayer{
			ID: "frame", Enabled: true, Space: protocol.TheaterLayerSpaceDialogue,
			Media: protocol.TheaterMediaRef{
				AssetID: "frame-asset", ResourceAttachmentID: "frame-attachment",
				MIMEType: "image/png", Kind: protocol.TheaterMediaKindStaticImage, Width: 100, Height: 100,
			},
			Transform: protocol.DefaultTheaterTransform(), Fit: protocol.TheaterObjectFitCover,
			PlaybackRate: 1, BlendMode: protocol.TheaterBlendModeNormal, MediaFx: template.Portrait.MediaFx,
		},
	}
	validRaw, err := json.Marshal(template)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := normalizeTheaterPackageWorldPresentation(validRaw); err != nil {
		t.Fatalf("valid dialogue frame rejected: %v", err)
	}
	for _, path := range [][]string{
		{"portrait", "unexpectedField"},
		{"portrait", "transform", "unexpectedField"},
		{"dialogue", "unexpectedField"},
		{"dialogue", "frame", "unexpectedField"},
		{"dialogue", "frame", "media", "unexpectedField"},
		{"dialogue", "frame", "transform", "unexpectedField"},
		{"portrait", "mediaFx", "unknown"},
		{"portrait", "mediaFx", "motion", "unknown"},
		{"portrait", "mediaFx", "filter", "shader"},
		{"dialogue", "frame", "mediaFx", "unknown"},
		{"dialogue", "frame", "mediaFx", "motion", "unknown"},
		{"dialogue", "frame", "mediaFx", "filter", "shader"},
	} {
		t.Run(strings.Join(path, "."), func(t *testing.T) {
			var document map[string]any
			if err := json.Unmarshal(validRaw, &document); err != nil {
				t.Fatal(err)
			}
			object := document
			for _, key := range path[:len(path)-1] {
				object = object[key].(map[string]any)
			}
			field := path[len(path)-1]
			object[field] = true
			raw, err := json.Marshal(document)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := normalizeTheaterPackageWorldPresentation(raw); err == nil || !strings.Contains(err.Error(), `unknown field "`+field+`"`) {
				t.Fatalf("expected unknown-field rejection, got %v", err)
			}
		})
	}

	// Import-only structural checking must not replace protocol defaults.
	var document map[string]any
	if err := json.Unmarshal(validRaw, &document); err != nil {
		t.Fatal(err)
	}
	delete(document["portrait"].(map[string]any), "fadeDurationMs")
	delete(document["dialogue"].(map[string]any)["frame"].(map[string]any), "fadeDurationMs")
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	normalized, err = normalizeTheaterPackageWorldPresentation(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(normalized, &template); err != nil {
		t.Fatal(err)
	}
	if template.Portrait.FadeDurationMS != protocol.DefaultTheaterPortraitFadeDurationMS || template.Dialogue.Frame.FadeDurationMS != protocol.DefaultTheaterPortraitFadeDurationMS {
		t.Fatal("import lost historical fade duration defaults")
	}
}

func TestConvertCCFOLIAClickActions(t *testing.T) {
	const targetSceneName = "第二幕 - next "
	backup := ccfoliaBackup{
		Meta: ccfoliaMeta{Version: ccfoliaBackupVersion},
		Entities: ccfoliaEntities{
			Room: ccfoliaRoom{
				FieldWidth: 100, FieldHeight: 100, GridSize: 10,
				Markers: map[string]ccfoliaMarker{
					"shared-marker": {Width: 10, Height: 10, ImageURL: "marker.png", ClickAction: &ccfoliaClickAction{Type: "message", Text: "/scene " + targetSceneName}},
				},
			},
			Scenes: map[string]ccfoliaScene{
				"source": {
					Name: "第一幕", Order: 1, FieldWidth: 100, FieldHeight: 100, GridSize: 10,
					Markers: map[string]ccfoliaMarker{
						"shared-marker":  {Width: 10, Height: 10, ImageURL: "marker.png", ClickAction: &ccfoliaClickAction{Type: "message", Text: "/scene " + targetSceneName}},
						"send-marker":    {Width: 10, Height: 10, ImageURL: "marker.png", ClickAction: &ccfoliaClickAction{Type: "message", Text: "/send 发送内容"}},
						"missing-marker": {Width: 10, Height: 10, ImageURL: "marker.png", ClickAction: &ccfoliaClickAction{Type: "message", Text: "/scene 不存在"}},
					},
				},
				"target": {Name: targetSceneName, Text: "目标场景台词\n第二行", Order: 2, FieldWidth: 100, FieldHeight: 100, GridSize: 10},
			},
			Items: map[string]ccfoliaItem{},
			Characters: map[string]ccfoliaCharacter{
				"character": {Name: "调查员棋子", X: -615, Y: -59, Width: 13, Height: 13, Active: true},
			},
		},
	}
	conversion, err := convertCCFOLIABackup(backup, "world", map[string]ccfoliaAssetTarget{
		"marker.png": {ResourceID: "resource", MimeType: "image/png"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := validateTheaterSharedSnapshot(conversion.Snapshot); err != nil {
		t.Fatal(err)
	}

	current := ccfoliaSnapshotSceneByName(t, conversion.Snapshot, "CCFOLIA 当前房间")
	if len(current.Objects) != 2 {
		t.Fatalf("current room object count = %d, want 2", len(current.Objects))
	}
	var currentMarkerID string
	var character TheaterObjectSnapshot
	for _, object := range current.Objects {
		if string(object.Actions) != "[]" {
			t.Fatalf("current room object actions = %s, want []", object.Actions)
		}
		if object.Name == "调查员棋子" {
			character = object
		} else {
			currentMarkerID = object.ID
		}
	}
	if character.ID == "" || character.Kind != "image" || !character.Visible {
		t.Fatalf("character not converted: %#v", character)
	}
	if metadata := ccfoliaTestCCFOLIAMetadata(t, character); metadata["sourceCharacterId"] != "character" {
		t.Fatalf("character metadata = %#v", metadata)
	}
	if width, height := ccfoliaTestSceneSize(t, current); width <= 1 || height <= 1 {
		t.Fatalf("room auto canvas size = %gx%g", width, height)
	}

	source := ccfoliaSnapshotSceneByName(t, conversion.Snapshot, "第一幕")
	target := ccfoliaSnapshotSceneByName(t, conversion.Snapshot, "第二幕 - next")
	if target.SwitchText != "目标场景台词\n第二行" {
		t.Fatalf("target switch text = %q", target.SwitchText)
	}
	if source.SwitchText != "" || current.SwitchText != "" {
		t.Fatal("scenes without CCFOLIA text must stay silent")
	}
	if len(source.Objects) != 3 {
		t.Fatalf("source marker count = %d, want 3", len(source.Objects))
	}

	var sceneSwitch, sendAction, unresolved TheaterObjectSnapshot
	for _, object := range source.Objects {
		actions := ccfoliaTestActions(t, object.Actions)
		switch {
		case len(actions) == 1 && actions[0].Type == TheaterMutationSceneApply:
			sceneSwitch = object
			var payload theaterSceneApplyPayload
			if err := json.Unmarshal(actions[0].Payload, &payload); err != nil {
				t.Fatal(err)
			}
			if payload.SceneID != target.ID {
				t.Fatalf("scene target = %q, want %q", payload.SceneID, target.ID)
			}
		case len(actions) == 1 && actions[0].Type == "chat.send":
			sendAction = object
			var payload theaterChatSendPayload
			if err := json.Unmarshal(actions[0].Payload, &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Content != "发送内容" {
				t.Fatalf("send content = %q", payload.Content)
			}
		case len(actions) == 0:
			unresolved = object
		}
	}
	if sceneSwitch.ID == "" || sendAction.ID == "" || unresolved.ID == "" {
		t.Fatal("missing converted scene, send, or unresolved click action")
	}
	if sceneSwitch.ID == currentMarkerID {
		t.Fatal("same source marker in room and scene must remain independent")
	}
	if metadata := ccfoliaTestClickActionMetadata(t, sceneSwitch); metadata["targetSceneName"] != targetSceneName || metadata["targetSceneId"] != target.ID || metadata["resolved"] != true {
		t.Fatalf("scene metadata = %#v", metadata)
	} else if source, ok := metadata["source"].(map[string]any); !ok || source["text"] != "/scene "+targetSceneName {
		t.Fatalf("scene source metadata = %#v", metadata["source"])
	}
	if metadata := ccfoliaTestClickActionMetadata(t, sendAction); metadata["type"] != "chat-send" || metadata["resolved"] != true {
		t.Fatalf("send metadata = %#v", metadata)
	}
	if metadata := ccfoliaTestClickActionMetadata(t, unresolved); metadata["targetSceneName"] != "不存在" || metadata["resolved"] != false || metadata["reason"] != "target-scene-not-found" {
		t.Fatalf("unresolved metadata = %#v", metadata)
	}
}

func TestRecoverCCFOLIAAssetReferences(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"角色立绘 final.PNG", "item-id.webp"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	background := "角色立绘 final.PNG"
	backup := ccfoliaBackup{
		Resources: map[string]ccfoliaResourceDescriptor{},
		Entities: ccfoliaEntities{
			Room: ccfoliaRoom{BackgroundURL: &background},
			Items: map[string]ccfoliaItem{
				"item-id": {ImageURL: ""},
			},
		},
	}
	warnings, err := recoverCCFOLIAAssetReferences(root, &backup)
	if err != nil {
		t.Fatal(err)
	}
	if backup.Resources[background].Type != "image/png" {
		t.Fatalf("explicit JSON resource not recovered: %#v", backup.Resources[background])
	}
	if backup.Resources["item-id.webp"].Type != "image/webp" {
		t.Fatalf("item resource not recovered: %#v", backup.Resources["item-id.webp"])
	}
	if item := backup.Entities.Items["item-id"]; item.ImageURL != "item-id.webp" {
		t.Fatalf("item image URL = %q, want item-id.webp", item.ImageURL)
	}
	if len(warnings) == 0 {
		t.Fatal("recovered resources must produce compatibility warnings")
	}
}

func TestCCFOLIAItemsSkipMissingImage(t *testing.T) {
	items := map[string]ccfoliaItem{
		"missing": {Order: 1},
		"valid":   {ImageURL: "valid.png", Width: 1, Height: 1, Visible: true, Order: 2},
	}
	targets := map[string]ccfoliaAssetTarget{
		"valid.png": {ResourceID: "resource-valid", MimeType: "image/png"},
	}
	objects, warnings, err := ccfoliaItems(items, "world", targets, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(objects) != 1 {
		t.Fatalf("objects = %d, want 1", len(objects))
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "missing") {
		t.Fatalf("warnings = %#v", warnings)
	}
}

func TestCCFOLIAActionsPlainMessage(t *testing.T) {
	conversion, warnings := ccfoliaActions(&ccfoliaClickAction{Type: "message", Text: "ET"}, nil)
	if len(warnings) != 0 {
		t.Fatalf("plain message warnings = %#v", warnings)
	}
	actions := ccfoliaTestActions(t, conversion.Actions)
	if len(actions) != 1 || actions[0].Type != "chat.send" {
		t.Fatalf("plain message actions = %#v", actions)
	}
	var payload theaterChatSendPayload
	if err := json.Unmarshal(actions[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Content != "ET" {
		t.Fatalf("plain message content = %q, want ET", payload.Content)
	}
	if conversion.Metadata["type"] != "chat-send" || conversion.Metadata["resolved"] != true {
		t.Fatalf("plain message metadata = %#v", conversion.Metadata)
	}
}

func TestParseCCFOLIARandomTable(t *testing.T) {
	tests := []struct {
		name        string
		source      string
		wantEntries []theaterRandomTableEntry
	}{
		{
			name:        "single points",
			source:      "/roll-table\n场景表：朽名村\n1D6\n1:结果一\n2:结果二\n3:结果三\n4:结果四\n5:结果五\n6:结果六",
			wantEntries: []theaterRandomTableEntry{{Min: 1, Max: 1, Text: "结果一"}, {Min: 2, Max: 2, Text: "结果二"}, {Min: 3, Max: 3, Text: "结果三"}, {Min: 4, Max: 4, Text: "结果四"}, {Min: 5, Max: 5, Text: "结果五"}, {Min: 6, Max: 6, Text: "结果六"}},
		},
		{
			name:        "ranges",
			source:      "/roll-table\n遭遇表\n1D6\n1-3:平静\n4-6:危险",
			wantEntries: []theaterRandomTableEntry{{Min: 1, Max: 3, Text: "平静"}, {Min: 4, Max: 6, Text: "危险"}},
		},
		{
			name:        "multiline result",
			source:      "/roll-table\n描述表\n1D1\n1:第一行\n第二行\n\n第四行",
			wantEntries: []theaterRandomTableEntry{{Min: 1, Max: 1, Text: "第一行\n第二行\n\n第四行"}},
		},
		{
			name:        "crlf",
			source:      "/roll-table\r\n天气表\r\n1D2\r\n\r\n1:晴\r\n2:雨\r\n",
			wantEntries: []theaterRandomTableEntry{{Min: 1, Max: 1, Text: "晴"}, {Min: 2, Max: 2, Text: "雨"}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			payload, err := parseCCFOLIARandomTable(test.source)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(payload.Entries, test.wantEntries) {
				t.Fatalf("entries = %#v, want %#v", payload.Entries, test.wantEntries)
			}
		})
	}
}

func TestParseCCFOLIARandomTableRejectsInvalidPayload(t *testing.T) {
	tests := []struct {
		name   string
		source string
	}{
		{name: "overlap", source: "/roll-table\n重叠表\n1D6\n1-3:一\n3-6:二"},
		{name: "invalid formula", source: "/roll-table\n复杂骰式\n1D6*2\n1-6:结果"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseCCFOLIARandomTable(test.source); err == nil {
				t.Fatal("expected random table parse error")
			}
		})
	}
}

func TestCCFOLIAActionsRandomTable(t *testing.T) {
	source := "/roll-table\n场景表：朽名村\n1D6\n1-6:结果"
	conversion, warnings := ccfoliaActions(&ccfoliaClickAction{Type: "message", Text: source}, nil)
	if len(warnings) != 0 {
		t.Fatalf("random table warnings = %#v", warnings)
	}
	actions := ccfoliaTestActions(t, conversion.Actions)
	if len(actions) != 1 || actions[0].Type != theaterActionChatRandomTable {
		t.Fatalf("random table actions = %#v", actions)
	}
	var payload theaterRandomTablePayload
	if err := json.Unmarshal(actions[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Name != "场景表：朽名村" || payload.Formula != "1D6" || len(payload.Entries) != 1 {
		t.Fatalf("random table payload = %#v", payload)
	}
	if conversion.Metadata["type"] != "random-table" || conversion.Metadata["resolved"] != true {
		t.Fatalf("random table metadata = %#v", conversion.Metadata)
	}
	metadataSource, ok := conversion.Metadata["source"].(map[string]any)
	if !ok || metadataSource["type"] != "message" || metadataSource["text"] != source {
		t.Fatalf("random table source metadata = %#v", conversion.Metadata["source"])
	}
}

func TestCCFOLIAActionsRandomTableFallback(t *testing.T) {
	source := "/roll-table\n坏表\n2D6*2\n1-6:结果"
	conversion, warnings := ccfoliaActions(&ccfoliaClickAction{Type: "message", Text: source}, nil)
	if len(warnings) != 1 || warnings[0] != "随机表解析失败，已按普通消息导入" {
		t.Fatalf("fallback warnings = %#v", warnings)
	}
	actions := ccfoliaTestActions(t, conversion.Actions)
	if len(actions) != 1 || actions[0].Type != "chat.send" {
		t.Fatalf("fallback actions = %#v", actions)
	}
	var payload theaterChatSendPayload
	if err := json.Unmarshal(actions[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Content != source {
		t.Fatalf("fallback content = %q, want %q", payload.Content, source)
	}
	if conversion.Metadata["reason"] != "random-table-parse-failed" || conversion.Metadata["failureReason"] == "" || conversion.Metadata["resolved"] != false {
		t.Fatalf("fallback metadata = %#v", conversion.Metadata)
	}
}

func TestConvertCCFOLIASavedataSnapshot(t *testing.T) {
	background := "background.png"
	itemImage := "item.png"
	characterImage := "character.png"
	faceImage := "face.png"
	noteImage := "note.png"
	thumbnail := "thumbnail.png"
	backup := ccfoliaBackup{
		Meta: ccfoliaMeta{Version: ccfoliaBackupVersion},
		Entities: ccfoliaEntities{
			Room:       ccfoliaRoom{FieldWidth: 100, FieldHeight: 100, GridSize: 1},
			Items:      map[string]ccfoliaItem{},
			Characters: map[string]ccfoliaCharacter{},
			Scenes:     map[string]ccfoliaScene{},
			Savedatas: map[string]ccfoliaSavedata{
				"save": {Name: "存档场景", Thumbnail: &thumbnail, SnapshotVersion: "2", SnapshotID: "snapshot", Order: 1},
			},
			Snapshots: map[string]ccfoliaSnapshot{
				"snapshot": {
					Room: ccfoliaRoom{BackgroundURL: &background, FieldWidth: 100, FieldHeight: 100, GridSize: 1},
					Items: map[string]ccfoliaItem{
						"item": {ImageURL: itemImage, Width: 10, Height: 10, Visible: true},
					},
					Characters: map[string]ccfoliaCharacter{
						"character": {Name: "角色", IconURL: &characterImage, Width: 10, Height: 10, Active: true, Faces: []ccfoliaFace{{Label: "差分", IconURL: &faceImage}}},
					},
					Notes: map[string]ccfoliaNote{
						"note": {Name: "笔记", Text: "内容", IconURL: &noteImage, Order: 1},
					},
				},
			},
		},
	}
	targets := map[string]ccfoliaAssetTarget{}
	for _, ref := range []string{background, itemImage, characterImage, faceImage, noteImage, thumbnail} {
		targets[ref] = ccfoliaAssetTarget{ResourceID: "resource-" + ref, MimeType: "image/png"}
	}
	conversion, err := convertCCFOLIABackup(backup, "world", targets)
	if err != nil {
		t.Fatal(err)
	}
	scene := ccfoliaSnapshotSceneByName(t, conversion.Snapshot, "存档场景")
	if len(scene.Objects) != 2 {
		t.Fatalf("savedata object count = %d, want 2", len(scene.Objects))
	}
	var state map[string]any
	if err := json.Unmarshal(scene.State, &state); err != nil {
		t.Fatal(err)
	}
	metadata, _ := state["ccfolia"].(map[string]any)
	if metadata["sourceType"] != "savedata" || metadata["sourceSnapshotId"] != "snapshot" {
		t.Fatalf("savedata metadata = %#v", metadata)
	}
	if notes, ok := metadata["notes"].([]any); !ok || len(notes) != 1 {
		t.Fatalf("savedata notes = %#v", metadata["notes"])
	}
}

func TestCCFOLIAAssetExtensionAllowsSafeJSONFileNames(t *testing.T) {
	accepted := map[string]string{
		"Yp7OwBWGsiPu6E75vc4L.png": "png",
		"角色立绘 final.PNG":           "png",
		"asset.v2.jpeg":            "jpeg",
	}
	for name, expected := range accepted {
		if extension, ok := ccfoliaAssetExtension(name); !ok || extension != expected {
			t.Errorf("ccfoliaAssetExtension(%q) = %q, %v; want %q, true", name, extension, ok, expected)
		}
	}
	for _, name := range []string{"../escape.png", "nested/image.png", `nested\\image.png`, "image.txt", " image.png"} {
		if extension, ok := ccfoliaAssetExtension(name); ok {
			t.Errorf("ccfoliaAssetExtension(%q) = %q, true; want rejected", name, extension)
		}
	}
}

func TestConvertCCFOLIADemoAutoCanvasAndCharacters(t *testing.T) {
	iconURL := "character.png"
	backup := ccfoliaBackup{
		Meta:      ccfoliaMeta{Version: ccfoliaBackupVersion},
		Resources: map[string]ccfoliaResourceDescriptor{"character.png": {Type: "image/png"}},
		Entities: ccfoliaEntities{
			Room: ccfoliaRoom{FieldWidth: 0, FieldHeight: 0, GridSize: 10},
			Scenes: map[string]ccfoliaScene{
				"scene": {Name: "Auto canvas", FieldWidth: 0, FieldHeight: 0, GridSize: 10},
			},
			Characters: map[string]ccfoliaCharacter{
				"zuEOpg8nnxygzlVEXe6k": {Name: "调查员棋子", X: -615, Y: -59, Width: 13, Height: 13, Active: true, IconURL: &iconURL},
			},
		},
	}
	targets := make(map[string]ccfoliaAssetTarget, len(backup.Resources))
	for ref := range backup.Resources {
		targets[ref] = ccfoliaAssetTarget{ResourceID: utils.NewID(), MimeType: "image/png"}
	}
	conversion, err := convertCCFOLIABackup(backup, "world", targets)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateTheaterSharedSnapshot(conversion.Snapshot); err != nil {
		t.Fatal(err)
	}
	warnings := strings.Join(conversion.Summary.Warnings, "\n")
	if strings.Contains(warnings, "characters") || strings.Contains(warnings, "零或负画布") {
		t.Fatalf("unexpected compatibility warning: %s", warnings)
	}
	current := ccfoliaSnapshotSceneByName(t, conversion.Snapshot, "CCFOLIA 当前房间")
	if width, height := ccfoliaTestSceneSize(t, current); width <= 1 || height <= 1 {
		t.Fatalf("current auto canvas size = %gx%g", width, height)
	}
	for _, scene := range conversion.Snapshot.Scenes {
		if width, height := ccfoliaTestSceneSize(t, scene); width <= 1 || height <= 1 {
			t.Fatalf("scene %q canvas size = %gx%g", scene.Name, width, height)
		}
	}
	characterFound := false
	for _, object := range current.Objects {
		if ccfoliaTestCCFOLIAMetadata(t, object)["sourceCharacterId"] == "zuEOpg8nnxygzlVEXe6k" {
			characterFound = true
			if object.Kind != "image" || object.Name != "调查员棋子" {
				t.Fatalf("character object = %#v", object)
			}
		}
	}
	if !characterFound {
		t.Fatal("demo character was not imported")
	}
}

func ccfoliaSnapshotSceneByName(t *testing.T, snapshot TheaterSharedSnapshot, name string) TheaterSceneSnapshot {
	t.Helper()
	for _, scene := range snapshot.Scenes {
		if scene.Name == name {
			return scene
		}
	}
	t.Fatalf("scene %q not found", name)
	return TheaterSceneSnapshot{}
}

func ccfoliaTestActions(t *testing.T, raw json.RawMessage) []theaterStoredAction {
	t.Helper()
	var actions []theaterStoredAction
	if err := json.Unmarshal(raw, &actions); err != nil {
		t.Fatal(err)
	}
	return actions
}

func ccfoliaTestClickActionMetadata(t *testing.T, object TheaterObjectSnapshot) map[string]any {
	t.Helper()
	value, ok := ccfoliaTestCCFOLIAMetadata(t, object)["clickAction"].(map[string]any)
	if !ok {
		t.Fatalf("clickAction metadata missing: %s", object.Metadata)
	}
	return value
}

func ccfoliaTestCCFOLIAMetadata(t *testing.T, object TheaterObjectSnapshot) map[string]any {
	t.Helper()
	var raw map[string]map[string]any
	if err := json.Unmarshal(object.Metadata, &raw); err != nil {
		t.Fatal(err)
	}
	return raw["ccfolia"]
}

func ccfoliaTestSceneSize(t *testing.T, scene TheaterSceneSnapshot) (float64, float64) {
	t.Helper()
	var state struct {
		FieldWidth  float64 `json:"fieldWidth"`
		FieldHeight float64 `json:"fieldHeight"`
	}
	if err := json.Unmarshal(scene.State, &state); err != nil {
		t.Fatal(err)
	}
	return state.FieldWidth, state.FieldHeight
}

func assertTheaterPackageTarget(t *testing.T, roomID, activeSceneID string, scenes, objects, resources int64) {
	t.Helper()
	var room model.TheaterRoomModel
	if err := model.GetDB().Where("id = ?", roomID).First(&room).Error; err != nil {
		t.Fatal(err)
	}
	if room.ActiveSceneID != activeSceneID {
		t.Fatalf("active scene changed: got %s want %s", room.ActiveSceneID, activeSceneID)
	}
	var sceneCount, objectCount, resourceCount int64
	if err := model.GetDB().Model(&model.TheaterSceneModel{}).Where("room_id = ?", roomID).Count(&sceneCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Model(&model.TheaterObjectModel{}).Where("room_id = ?", roomID).Count(&objectCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Model(&model.TheaterResourceModel{}).Where("room_id = ?", roomID).Count(&resourceCount).Error; err != nil {
		t.Fatal(err)
	}
	if sceneCount != scenes || objectCount != objects || resourceCount != resources {
		t.Fatalf("unexpected target counts: scenes=%d objects=%d resources=%d", sceneCount, objectCount, resourceCount)
	}
}
