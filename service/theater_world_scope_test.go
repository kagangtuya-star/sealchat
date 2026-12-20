package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/protocol"
	"sealchat/utils"
)

func initWorldTheaterServiceTest(t *testing.T) (string, string, string) {
	t.Helper()
	model.DBInit(&utils.AppConfig{
		DSN: fmt.Sprintf("file:service-world-theater-%s?mode=memory&cache=shared", utils.NewID()),
		SQLite: utils.SQLiteConfig{
			EnableWAL:       false,
			TxLockImmediate: true,
			ReadConnections: 1,
			OptimizeOnInit:  false,
		},
	})
	pm.Init()
	actorID := "owner-" + utils.NewIDWithLength(8)
	worldID := "world-" + utils.NewIDWithLength(8)
	channelID := "channel-" + utils.NewIDWithLength(8)
	if err := model.GetDB().Create(&model.WorldModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: worldID},
		Name:              "World Theater", OwnerID: actorID, InviteSlug: utils.NewIDWithLength(12), Status: "active",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Create(&model.WorldMemberModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()},
		WorldID:           worldID, UserID: actorID, Role: model.WorldRoleOwner, JoinedAt: time.Now(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Create(&model.ChannelModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: channelID},
		WorldID:           worldID, Name: "Stage", PermType: "public", Status: model.ChannelStatusActive,
	}).Error; err != nil {
		t.Fatal(err)
	}
	return actorID, worldID, channelID
}

func TestTheaterObjectCreatePreservesZeroValues(t *testing.T) {
	actorID, worldID, _ := initWorldTheaterServiceTest(t)
	room, err := model.TheaterRoomCreateIfMissing(worldID, "", actorID)
	if err != nil {
		t.Fatal(err)
	}
	falseValue, zero := false, 0.0
	for _, tc := range []struct {
		name         string
		input        theaterObjectInput
		wantBool     bool
		wantViewport float64
	}{
		{"explicit zero values", theaterObjectInput{Visible: &falseValue, AspectRatioLocked: &falseValue, ViewportX: &zero, ViewportY: &zero}, false, 0},
		{"defaults", theaterObjectInput{}, true, 0.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := tc.input
			input.ID, input.Kind, input.OrderKey = utils.NewID(), "image", "a"
			input.Width, input.Height = 320, 90
			if err := createTheaterObject(model.GetDB(), room, actorID, nil, &input); err != nil {
				t.Fatal(err)
			}
			var object model.TheaterObjectModel
			if err := model.GetDB().Where("room_id = ? AND id = ?", room.ID, input.ID).First(&object).Error; err != nil {
				t.Fatal(err)
			}
			if object.Visible != tc.wantBool || object.AspectRatioLocked != tc.wantBool || object.ViewportX != tc.wantViewport || object.ViewportY != tc.wantViewport {
				t.Fatalf("created object lost zero values or defaults: %#v", object)
			}
		})
	}
}

func TestWorldTheaterObjectToggleResolvesVisibilityInMutation(t *testing.T) {
	ownerID, worldID, _ := initWorldTheaterServiceTest(t)
	if _, err := ApplyTheaterMutation(nil, ownerID, TheaterMutationCommand{
		MutationID: "visibility-scene", WorldID: worldID, Type: TheaterMutationSceneCreate,
		Payload: worldTheaterPayload(t, map[string]any{"sceneId": "scene", "name": "Scene", "order": 1, "state": map[string]any{}}),
	}, TheaterRequestMeta{}); err != nil {
		t.Fatal(err)
	}
	for index, object := range []map[string]any{
		{
			"id": "target", "kind": "text", "name": "Target", "x": 0, "y": 0, "width": 10, "height": 10,
			"rotation": 0, "z": 0, "orderKey": "a", "visible": true, "content": map[string]any{}, "metadata": map[string]any{},
		},
		{
			"id": "button", "kind": "button", "name": "Toggle", "x": 0, "y": 0, "width": 10, "height": 10,
			"rotation": 0, "z": 1, "orderKey": "b", "visible": true, "interactive": true,
			"content": map[string]any{}, "metadata": map[string]any{}, "actions": []map[string]any{{
				"id": "toggle", "type": TheaterMutationObjectToggle, "payload": map[string]any{"objectId": "target"},
			}},
		},
	} {
		if _, err := ApplyTheaterMutation(nil, ownerID, TheaterMutationCommand{
			MutationID: fmt.Sprintf("visibility-object-%d", index), WorldID: worldID, ExpectedRevision: int64(index + 1), Type: TheaterMutationObjectCreate,
			Payload: worldTheaterPayload(t, map[string]any{"sceneId": "scene", "object": object}),
		}, TheaterRequestMeta{}); err != nil {
			t.Fatal(err)
		}
	}
	result, err := TriggerTheaterAction(context.Background(), ownerID, TheaterActionCommand{
		ActionRequestID: "visibility-toggle", WorldID: worldID, ObjectID: "button", ActionID: "toggle", ExpectedRevision: 3,
	}, TheaterRequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Mutation == nil {
		t.Fatalf("missing mutation result: %#v", result)
	}
	var payload theaterObjectTogglePayload
	if err := json.Unmarshal(result.Mutation.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Visible == nil || *payload.Visible {
		t.Fatalf("resolved visibility missing: %s", result.Mutation.Payload)
	}
}

func worldTheaterPayload(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestTheaterIframeObjectSchemaAndUnsafeURLs(t *testing.T) {
	object := func(url string) map[string]any {
		return map[string]any{
			"id": "iframe-test", "kind": "iframe", "name": "Web",
			"width": 16, "height": 9, "orderKey": "1",
			"content": map[string]any{"iframe": map[string]any{"url": url}},
			"actions": []any{}, "metadata": map[string]any{},
		}
	}

	if _, _, err := decodeTheaterPayload(
		TheaterMutationObjectCreate,
		worldTheaterPayload(t, map[string]any{"object": object("https://example.com/stage")}),
	); err != nil {
		t.Fatalf("valid iframe object rejected: %v", err)
	}

	for _, url := range []string{"javascript:alert(1)", "data:text/html,test", "file:///tmp/test", "blob:https://example.com/id"} {
		t.Run(url[:strings.IndexByte(url, ':')], func(t *testing.T) {
			if _, _, err := decodeTheaterPayload(
				TheaterMutationObjectCreate,
				worldTheaterPayload(t, map[string]any{"object": object(url)}),
			); !IsTheaterErrorCode(err, TheaterErrorPayloadInvalid) {
				t.Fatalf("unsafe iframe URL error = %v", err)
			}
		})
	}

	if _, _, err := decodeTheaterPayload(
		TheaterMutationObjectUpdate,
		worldTheaterPayload(t, map[string]any{
			"objectId": "iframe-test",
			"fields":   map[string]any{"content": map[string]any{"iframe": map[string]any{"url": "javascript:alert(1)"}}},
		}),
	); !IsTheaterErrorCode(err, TheaterErrorPayloadInvalid) {
		t.Fatalf("unsafe iframe update URL error = %v", err)
	}
}

func validTheaterEffectContent(t *testing.T) json.RawMessage {
	t.Helper()
	return worldTheaterPayload(t, map[string]any{
		"effect": map[string]any{
			"version": 1, "kind": "builtin", "keywords": []string{"爆击"}, "targetActorName": "法师",
			"durationMs": 3500, "cooldownMs": 0, "media": nil,
			"audio": map[string]any{"assetId": "audio-1", "name": "世界-特性音频-爆击", "volume": 0.8},
			"builtin": map[string]any{
				"theme": "brush", "format": "popout", "text": "CRITICAL HIT", "subText": "",
				"accentColor": "#e61c34", "mainTextColor": "#ffffff", "subTextColor": "#000000",
				"dimIntensity": 70, "shakeIntensity": 0,
				"mediaTransform": map[string]any{"x": 0, "y": 0, "scale": 1, "rotation": 0, "mirror": false},
			},
		},
	})
}

func TestValidateTheaterEffectContent(t *testing.T) {
	if err := validateTheaterEffectContent(validTheaterEffectContent(t)); err != nil {
		t.Fatalf("valid effect rejected: %v", err)
	}
	var value map[string]any
	if err := json.Unmarshal(validTheaterEffectContent(t), &value); err != nil {
		t.Fatal(err)
	}
	effect := value["effect"].(map[string]any)
	effect["builtin"].(map[string]any)["theme"] = "missing-assets"
	if err := validateTheaterEffectContent(worldTheaterPayload(t, value)); err == nil {
		t.Fatal("unknown effect theme accepted")
	}
	effect["builtin"].(map[string]any)["theme"] = "brush"
	effect["audio"].(map[string]any)["volume"] = 2
	if err := validateTheaterEffectContent(worldTheaterPayload(t, value)); err == nil {
		t.Fatal("invalid effect audio volume accepted")
	}
	effect["audio"].(map[string]any)["volume"] = 0.8
	effect["kind"] = "web"
	if err := validateTheaterEffectContent(worldTheaterPayload(t, value)); err == nil {
		t.Fatal("web effect without web config accepted")
	}
	effect["web"] = map[string]any{"html": "<!doctype html><canvas></canvas><script>requestAnimationFrame(() => {})</script>"}
	if err := validateTheaterEffectContent(worldTheaterPayload(t, value)); err != nil {
		t.Fatalf("valid web effect rejected: %v", err)
	}
	effect["web"] = map[string]any{"html": strings.Repeat("a", theaterEffectWebHTMLMaxBytes)}
	if err := validateTheaterEffectContent(worldTheaterPayload(t, value)); err != nil {
		t.Fatalf("web effect at size limit rejected: %v", err)
	}
	effect["web"] = map[string]any{"html": strings.Repeat("a", theaterEffectWebHTMLMaxBytes+1)}
	if err := validateTheaterEffectContent(worldTheaterPayload(t, value)); err == nil {
		t.Fatal("oversized web effect accepted")
	}
	effect["web"] = map[string]any{"html": "", "url": "https://example.com"}
	if err := validateTheaterEffectContent(worldTheaterPayload(t, value)); err == nil {
		t.Fatal("web effect with extra fields accepted")
	}
	effect["kind"] = "builtin"
	effect["web"] = map[string]any{"html": "<p>kept while switching kinds</p>"}
	if err := validateTheaterEffectContent(worldTheaterPayload(t, value)); err != nil {
		t.Fatalf("builtin effect with retained web code rejected: %v", err)
	}
}

func TestDecodeTheaterWebEffectPayloadAllowsLargeCodeUpdate(t *testing.T) {
	var content map[string]any
	if err := json.Unmarshal(validTheaterEffectContent(t), &content); err != nil {
		t.Fatal(err)
	}
	effect := content["effect"].(map[string]any)
	effect["kind"] = "web"
	// Control characters exercise the worst JSON escaping overhead while keeping authored content at exactly 128 KiB.
	effect["web"] = map[string]any{"html": strings.Repeat("\x01", theaterEffectWebHTMLMaxBytes)}

	raw := worldTheaterPayload(t, map[string]any{
		"objectId": "effect-web",
		"fields":   map[string]any{"content": content},
	})
	if len(raw) <= theaterMaxPayloadBytes || len(raw) > theaterMaxWebEffectPayloadBytes {
		t.Fatalf("unexpected web effect payload size: %d", len(raw))
	}
	if _, _, err := decodeTheaterPayload(TheaterMutationObjectUpdate, raw); err != nil {
		t.Fatalf("large web effect update rejected: %v", err)
	}

	// Switching away from web keeps web.html by design; that retained code must keep the same capacity allowance.
	effect["kind"] = "builtin"
	raw = worldTheaterPayload(t, map[string]any{
		"objectId": "effect-web",
		"fields":   map[string]any{"content": content},
	})
	if _, _, err := decodeTheaterPayload(TheaterMutationObjectUpdate, raw); err != nil {
		t.Fatalf("builtin effect with retained large web code rejected: %v", err)
	}

	raw = worldTheaterPayload(t, map[string]any{
		"objectId": "effect-web",
		"fields":   map[string]any{"content": content, "name": "combined update"},
	})
	if _, _, err := decodeTheaterPayload(TheaterMutationObjectUpdate, raw); !IsTheaterErrorCode(err, TheaterErrorPayloadInvalid) {
		t.Fatalf("oversized mixed object update error = %v", err)
	}
}

func TestTheaterWebEffectContentRejectedForNonEffectObject(t *testing.T) {
	actorID, worldID, channelID := initWorldTheaterServiceTest(t)
	room, err := model.TheaterRoomCreateIfMissing(worldID, channelID, actorID)
	if err != nil {
		t.Fatal(err)
	}
	objectID := "text-" + utils.NewIDWithLength(8)
	if err := model.GetDB().Create(&model.TheaterObjectModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: objectID},
		RoomID:            room.ID, Kind: "text", Name: "Text", Scale: 1, ScaleX: 1, ScaleY: 1, Visible: true,
		ContentJSON: `{}`, ActionsJSON: `[]`, MetadataJSON: `{}`, SchemaVersion: model.TheaterSchemaVersion,
	}).Error; err != nil {
		t.Fatal(err)
	}

	err = applyTheaterObjectUpdate(model.GetDB(), room, actorID, &theaterObjectUpdatePayload{
		ObjectID: objectID,
		Fields: map[string]any{"content": map[string]any{
			"effect": map[string]any{"kind": "builtin", "web": map[string]any{"html": strings.Repeat("a", theaterMaxPayloadBytes)}},
		}},
	})
	if !IsTheaterErrorCode(err, TheaterErrorPayloadInvalid) {
		t.Fatalf("web effect content on non-effect object error = %v", err)
	}
	var object model.TheaterObjectModel
	if err := model.GetDB().Where("id = ?", objectID).First(&object).Error; err != nil {
		t.Fatal(err)
	}
	if object.ContentJSON != `{}` {
		t.Fatalf("non-effect content changed: %s", object.ContentJSON)
	}
}

func TestTheaterAudioAssetName(t *testing.T) {
	if got := theaterAudioAssetName("迷雾世界", "", "thunder.mp3"); got != "thunder-迷雾世界" {
		t.Fatalf("unexpected theater audio name: %q", got)
	}
	if got := theaterChannelAudioTag(" channel-1 "); got != "theater-channel:channel-1" {
		t.Fatalf("unexpected theater channel tag: %q", got)
	}
}

func worldTheaterRoom(t *testing.T, worldID, channelID string) *model.TheaterRoomModel {
	t.Helper()
	room, err := model.TheaterRoomFindByScope(worldID, channelID)
	if err != nil || room == nil {
		t.Fatalf("theater room: %#v, %v", room, err)
	}
	return room
}

func TestTheaterGroupEditorStatePersistsPerUser(t *testing.T) {
	actorID, worldID, channelID := initWorldTheaterServiceTest(t)
	room, err := model.TheaterRoomCreateIfMissing(worldID, channelID, actorID)
	if err != nil {
		t.Fatal(err)
	}
	groupID := "group-" + utils.NewIDWithLength(8)
	if err := model.GetDB().Create(&model.TheaterObjectModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: groupID},
		RoomID:            room.ID, Kind: "group", Name: "Group", Scale: 1, ScaleX: 1, ScaleY: 1,
		Visible: true, AspectRatioLocked: true, ContentJSON: `{}`, ActionsJSON: `[]`, MetadataJSON: `{}`,
		SchemaVersion: model.TheaterSchemaVersion,
	}).Error; err != nil {
		t.Fatal(err)
	}

	if err := SetTheaterGroupEditorState(context.Background(), actorID, worldID, channelID, groupID, true); err != nil {
		t.Fatal(err)
	}
	state, err := GetTheaterGroupEditorState(context.Background(), actorID, worldID, channelID)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.CollapsedGroupIDs) != 1 || state.CollapsedGroupIDs[0] != groupID {
		t.Fatalf("unexpected collapsed groups: %#v", state.CollapsedGroupIDs)
	}
	otherIDs, err := model.TheaterGroupEditorCollapsedIDs(room.ID, "other-user")
	if err != nil {
		t.Fatal(err)
	}
	if len(otherIDs) != 0 {
		t.Fatalf("editor state leaked between users: %#v", otherIDs)
	}
	if err := SetTheaterGroupEditorState(context.Background(), actorID, worldID, channelID, groupID, false); err != nil {
		t.Fatal(err)
	}
	state, err = GetTheaterGroupEditorState(context.Background(), actorID, worldID, channelID)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.CollapsedGroupIDs) != 0 {
		t.Fatalf("expanded group remained persisted: %#v", state.CollapsedGroupIDs)
	}
}

func TestCreateTheaterGroupClearsComponentCapabilities(t *testing.T) {
	actorID, worldID, channelID := initWorldTheaterServiceTest(t)
	room, err := model.TheaterRoomCreateIfMissing(worldID, channelID, actorID)
	if err != nil {
		t.Fatal(err)
	}
	scale := 1.0
	input := theaterObjectInput{
		ID: "group-" + utils.NewIDWithLength(8), Kind: "group", Name: "Group",
		Width: 12, Height: 8, ScaleX: &scale, ScaleY: &scale, OrderKey: "1",
		Interactive: true, Editable: true, Content: json.RawMessage(`{}`),
		Actions:  json.RawMessage(`[{"id":"action-1","type":"chat.send","payload":{"content":"x"}}]`),
		Metadata: json.RawMessage(`{}`),
	}
	if err := createTheaterObject(model.GetDB(), room, actorID, nil, &input); err != nil {
		t.Fatal(err)
	}
	var stored model.TheaterObjectModel
	if err := model.GetDB().Where("room_id = ? AND id = ?", room.ID, input.ID).First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Interactive || stored.Editable || stored.ActionsJSON != "[]" {
		t.Fatalf("group capabilities not cleared: interactive=%v editable=%v actions=%s", stored.Interactive, stored.Editable, stored.ActionsJSON)
	}
	if err := applyTheaterObjectUpdate(model.GetDB(), room, actorID, &theaterObjectUpdatePayload{
		ObjectID: input.ID,
		Fields:   map[string]any{"editable": true},
	}); err == nil {
		t.Fatal("group accepted delegated editing")
	}
}

func TestTheaterGroupSceneScopeAdaptsWithoutChangingMembers(t *testing.T) {
	actorID, worldID, channelID := initWorldTheaterServiceTest(t)
	room, err := model.TheaterRoomCreateIfMissing(worldID, channelID, actorID)
	if err != nil {
		t.Fatal(err)
	}
	sceneID := "scene-" + utils.NewIDWithLength(8)
	if err := model.GetDB().Create(&model.TheaterSceneModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: sceneID}, RoomID: room.ID,
		Name: "Scene", StateJSON: `{}`, SchemaVersion: model.TheaterSchemaVersion,
		CreatedBy: actorID, UpdatedBy: actorID,
	}).Error; err != nil {
		t.Fatal(err)
	}
	groupID := "group-" + utils.NewIDWithLength(8)
	memberID := "member-" + utils.NewIDWithLength(8)
	objects := []model.TheaterObjectModel{
		{
			StringPKBaseModel: model.StringPKBaseModel{ID: groupID}, RoomID: room.ID, SceneID: sceneID,
			Kind: "group", Name: "Group", Scale: 1, ScaleX: 1, ScaleY: 1, Visible: true,
			AspectRatioLocked: true, ContentJSON: `{}`, ActionsJSON: `[]`, MetadataJSON: `{}`,
			SchemaVersion: model.TheaterSchemaVersion,
		},
		{
			StringPKBaseModel: model.StringPKBaseModel{ID: memberID}, RoomID: room.ID,
			Kind: "image", Name: "Fixed", Scale: 1, ScaleX: 1, ScaleY: 1, Visible: true,
			AspectRatioLocked: true, ContentJSON: `{}`, ActionsJSON: `[]`, MetadataJSON: `{}`,
			SchemaVersion: model.TheaterSchemaVersion,
		},
	}
	if err := model.GetDB().Create(&objects).Error; err != nil {
		t.Fatal(err)
	}
	if err := applyTheaterObjectUpdate(model.GetDB(), room, actorID, &theaterObjectUpdatePayload{
		ObjectID: groupID, Fields: map[string]any{"sceneId": ""},
	}); err != nil {
		t.Fatal(err)
	}
	if err := applyTheaterObjectUpdate(model.GetDB(), room, actorID, &theaterObjectUpdatePayload{
		ObjectID: memberID, Fields: map[string]any{"parentId": groupID},
	}); err != nil {
		t.Fatal(err)
	}
	if err := validateTheaterObjectHierarchy(model.GetDB(), room.ID); err != nil {
		t.Fatal(err)
	}
	var storedGroup, storedMember model.TheaterObjectModel
	if err := model.GetDB().Where("id = ?", groupID).First(&storedGroup).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Where("id = ?", memberID).First(&storedMember).Error; err != nil {
		t.Fatal(err)
	}
	if storedGroup.SceneID != "" || storedMember.SceneID != "" || storedMember.ParentID != groupID {
		t.Fatalf("adaptive group scope mismatch: group=%q member=%q parent=%q", storedGroup.SceneID, storedMember.SceneID, storedMember.ParentID)
	}
	if err := applyDecodedTheaterMutation(model.GetDB(), room, actorID, TheaterMutationObjectBatchUpdate, &theaterObjectBatchUpdatePayload{
		Updates: []theaterObjectUpdatePayload{
			{ObjectID: memberID, Fields: map[string]any{"parentId": "", "x": 0, "y": 0, "rotation": 0, "scale": 1}},
			{ObjectID: groupID, Fields: map[string]any{"sceneId": sceneID}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Where("id = ?", groupID).First(&storedGroup).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Where("id = ?", memberID).First(&storedMember).Error; err != nil {
		t.Fatal(err)
	}
	if storedGroup.SceneID != sceneID || storedMember.SceneID != "" || storedMember.ParentID != "" {
		t.Fatalf("detached group scope mismatch: group=%q member=%q parent=%q", storedGroup.SceneID, storedMember.SceneID, storedMember.ParentID)
	}
	if err := applyTheaterObjectUpdate(model.GetDB(), room, actorID, &theaterObjectUpdatePayload{
		ObjectID: memberID, Fields: map[string]any{"sceneId": sceneID},
	}); err == nil {
		t.Fatal("component scene scope was changed by group adaptation")
	}
}

type worldTheaterChatSenderFunc func(context.Context, TheaterChatSendRequest) (*TheaterChatSendResult, error)

func (function worldTheaterChatSenderFunc) SendTheaterChat(ctx context.Context, request TheaterChatSendRequest) (*TheaterChatSendResult, error) {
	return function(ctx, request)
}

func TestWorldTheaterDrawingActionChatSendUsesInputChannel(t *testing.T) {
	testWorldTheaterActionChatSendUsesInputChannel(t, "drawing")
}

func TestWorldTheaterTextActionChatSendUsesInputChannel(t *testing.T) {
	testWorldTheaterActionChatSendUsesInputChannel(t, "text")
}

func testWorldTheaterActionChatSendUsesInputChannel(t *testing.T, kind string) {
	t.Helper()
	actorID, worldID, inputChannelID := initWorldTheaterServiceTest(t)
	if _, err := ApplyTheaterMutation(nil, actorID, TheaterMutationCommand{
		MutationID: "world-scene", WorldID: worldID, Type: TheaterMutationSceneCreate,
		Payload: worldTheaterPayload(t, map[string]any{"sceneId": "world-scene", "name": "World", "order": 1, "state": map[string]any{}}),
	}, TheaterRequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyTheaterMutation(nil, actorID, TheaterMutationCommand{
		MutationID: "world-object", WorldID: worldID, ExpectedRevision: 1, Type: TheaterMutationObjectCreate,
		Payload: worldTheaterPayload(t, map[string]any{"sceneId": "world-scene", "object": map[string]any{
			"id": "world-" + kind, "kind": kind, "name": "Send", "x": 0, "y": 0, "width": 10, "height": 10,
			"rotation": 0, "z": 0, "orderKey": "a", "visible": true, "interactive": true,
			"content": map[string]any{}, "metadata": map[string]any{},
			"actions": []map[string]any{{"id": "send", "type": "chat.send", "payload": map[string]any{"content": "World hello"}}},
		}}),
	}, TheaterRequestMeta{}); err != nil {
		t.Fatal(err)
	}
	var received TheaterChatSendRequest
	SetTheaterChatSender(worldTheaterChatSenderFunc(func(_ context.Context, request TheaterChatSendRequest) (*TheaterChatSendResult, error) {
		received = request
		return &TheaterChatSendResult{MessageID: "message"}, nil
	}))
	t.Cleanup(func() { SetTheaterChatSender(nil) })
	if _, err := TriggerTheaterAction(context.Background(), actorID, TheaterActionCommand{
		ActionRequestID: "world-action", WorldID: worldID, InputChannelID: inputChannelID,
		IdentityID: "selected-role", IdentityVariantID: "selected-portrait",
		ObjectID: "world-" + kind, ActionID: "send", ExpectedRevision: 2,
	}, TheaterRequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if received.ChannelID != inputChannelID {
		t.Fatalf("chat channel = %q", received.ChannelID)
	}
	if received.IdentityID != "selected-role" || received.IdentityVariantID != "selected-portrait" {
		t.Fatalf("unexpected identity %q / %q", received.IdentityID, received.IdentityVariantID)
	}
}

func TestWorldTheaterRandomTableActionMatchesRoll(t *testing.T) {
	actorID, worldID, inputChannelID := initWorldTheaterServiceTest(t)
	if _, err := ApplyTheaterMutation(nil, actorID, TheaterMutationCommand{
		MutationID: "random-table-scene", WorldID: worldID, Type: TheaterMutationSceneCreate,
		Payload: worldTheaterPayload(t, map[string]any{"sceneId": "random-table-scene", "name": "Random table", "order": 1, "state": map[string]any{}}),
	}, TheaterRequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyTheaterMutation(nil, actorID, TheaterMutationCommand{
		MutationID: "random-table-object", WorldID: worldID, ExpectedRevision: 1, Type: TheaterMutationObjectCreate,
		Payload: worldTheaterPayload(t, map[string]any{"sceneId": "random-table-scene", "object": map[string]any{
			"id": "random-table", "kind": "button", "name": "Roll", "x": 0, "y": 0, "width": 10, "height": 10,
			"rotation": 0, "z": 0, "orderKey": "a", "visible": true, "interactive": true,
			"content": map[string]any{}, "metadata": map[string]any{},
			"actions": []map[string]any{{"id": "roll", "type": theaterActionChatRandomTable, "payload": map[string]any{
				"name": "场景表：朽名村", "formula": "1D1", "entries": []map[string]any{{"min": 1, "max": 1, "text": "结果一"}},
			}}},
		}}),
	}, TheaterRequestMeta{}); err != nil {
		t.Fatal(err)
	}
	var received TheaterChatSendRequest
	SetTheaterChatSender(worldTheaterChatSenderFunc(func(_ context.Context, request TheaterChatSendRequest) (*TheaterChatSendResult, error) {
		received = request
		return &TheaterChatSendResult{MessageID: "random-table-message"}, nil
	}))
	t.Cleanup(func() { SetTheaterChatSender(nil) })
	result, err := TriggerTheaterAction(context.Background(), actorID, TheaterActionCommand{
		ActionRequestID: "random-table-action", WorldID: worldID, InputChannelID: inputChannelID,
		ObjectID: "random-table", ActionID: "roll", ExpectedRevision: 2,
	}, TheaterRequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Chat == nil || result.Chat.MessageID != "random-table-message" {
		t.Fatalf("random table result = %#v", result)
	}
	if received.ChannelID != inputChannelID || received.Content != "场景表：朽名村\n1D1 = 1\n结果一" {
		t.Fatalf("random table message = %#v", received)
	}
}

func TestWorldTheaterMemberActionUsesComponentGrant(t *testing.T) {
	ownerID, worldID, _ := initWorldTheaterServiceTest(t)
	memberID := "member-" + utils.NewIDWithLength(8)
	if err := model.GetDB().Create(&model.WorldMemberModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()},
		WorldID:           worldID, UserID: memberID, Role: model.WorldRoleMember, JoinedAt: time.Now(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	for index, sceneID := range []string{"scene-one", "scene-two"} {
		if _, err := ApplyTheaterMutation(nil, ownerID, TheaterMutationCommand{
			MutationID: fmt.Sprintf("scene-%d", index), WorldID: worldID, ExpectedRevision: int64(index), Type: TheaterMutationSceneCreate,
			Payload: worldTheaterPayload(t, map[string]any{"sceneId": sceneID, "name": sceneID, "order": index, "state": map[string]any{}}),
		}, TheaterRequestMeta{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ApplyTheaterMutation(nil, ownerID, TheaterMutationCommand{
		MutationID: "create-switch", WorldID: worldID, ExpectedRevision: 2, Type: TheaterMutationObjectCreate,
		Payload: worldTheaterPayload(t, map[string]any{
			"sceneId": "scene-one",
			"object": map[string]any{
				"id": "scene-switch", "kind": "button", "name": "Switch",
				"x": 0, "y": 0, "width": 10, "height": 10, "rotation": 0,
				"z": 0, "orderKey": "a", "visible": true, "interactive": true,
				"content": map[string]any{}, "metadata": map[string]any{},
				"actions": []map[string]any{{
					"id": "switch", "type": TheaterMutationSceneApply,
					"payload": map[string]any{"sceneId": "scene-two"},
				}},
			},
		}),
	}, TheaterRequestMeta{}); err != nil {
		t.Fatal(err)
	}

	if _, err := ApplyTheaterMutation(nil, memberID, TheaterMutationCommand{
		MutationID: "direct-switch", WorldID: worldID, ExpectedRevision: 3, Type: TheaterMutationSceneApply,
		Payload: worldTheaterPayload(t, map[string]any{"sceneId": "scene-two"}),
	}, TheaterRequestMeta{}); !IsTheaterErrorCode(err, TheaterErrorPermissionDenied) {
		t.Fatalf("direct scene switch error = %v", err)
	}
	if _, err := ApplyTheaterMutation(nil, memberID, TheaterMutationCommand{
		MutationID: "direct-toggle", WorldID: worldID, ExpectedRevision: 3, Type: TheaterMutationObjectToggle,
		Payload: worldTheaterPayload(t, map[string]any{"objectId": "scene-switch"}),
	}, TheaterRequestMeta{}); !IsTheaterErrorCode(err, TheaterErrorMutationTypeUnsupported) {
		t.Fatalf("direct object toggle error = %v", err)
	}

	result, err := TriggerTheaterAction(context.Background(), memberID, TheaterActionCommand{
		ActionRequestID: "member-switch", WorldID: worldID, ObjectID: "scene-switch", ActionID: "switch", ExpectedRevision: 3,
	}, TheaterRequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Mutation == nil || result.Mutation.Revision != 4 {
		t.Fatalf("unexpected action result: %#v", result)
	}
	room := worldTheaterRoom(t, worldID, "")
	if room.ActiveSceneID != "scene-two" {
		t.Fatalf("active scene = %q", room.ActiveSceneID)
	}

	if _, err := ApplyTheaterMutation(nil, ownerID, TheaterMutationCommand{
		MutationID: "disable-switch", WorldID: worldID, ExpectedRevision: 4, Type: TheaterMutationObjectUpdate,
		Payload: worldTheaterPayload(t, map[string]any{"objectId": "scene-switch", "fields": map[string]any{"interactive": false}}),
	}, TheaterRequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if _, err := TriggerTheaterAction(context.Background(), memberID, TheaterActionCommand{
		ActionRequestID: "member-switch-disabled", WorldID: worldID, ObjectID: "scene-switch", ActionID: "switch", ExpectedRevision: 5,
	}, TheaterRequestMeta{}); !IsTheaterErrorCode(err, TheaterErrorPermissionDenied) {
		t.Fatalf("disabled component action error = %v", err)
	}
}

func memberMusicScene(t *testing.T) string {
	t.Helper()
	tracks := []map[string]any{}
	for _, kind := range []string{"music", "ambience", "sfx"} {
		track := map[string]any{"type": kind, "asset": nil, "volume": 0.8, "fadeIn": 100, "fadeOut": 200, "loopEnabled": true, "playbackRate": 1, "playlistMode": nil, "playlist": []any{}, "playlistIndex": 0}
		if kind == "music" {
			track["asset"] = map[string]string{"assetId": "intro", "name": "Intro"}
			track["playlist"] = []any{track["asset"]}
		}
		tracks = append(tracks, track)
	}
	return string(worldTheaterPayload(t, map[string]any{"sceneId": "b", "name": "B", "state": map[string]any{"musicSnapshot": map[string]any{"version": 1, "tracks": tracks}}}))
}

func TestWorldTheaterMemberPublishedScene(t *testing.T) {
	owner, world, channel := initWorldTheaterServiceTest(t)
	member := utils.NewID()
	if err := model.GetDB().Create(&model.WorldMemberModel{StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()}, WorldID: world, UserID: member, Role: model.WorldRoleMember, JoinedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := model.MemberGetByUserIDAndChannelID(member, channel, "member"); err != nil {
		t.Fatal(err)
	}
	meta := TheaterRequestMeta{Source: "http"}
	apply := func(actor string, rev int64, kind, raw string, want string) {
		t.Helper()
		_, err := ApplyTheaterMutation(nil, actor, TheaterMutationCommand{WorldID: world, InputChannelID: channel, MutationID: utils.NewID(), ExpectedRevision: rev, Type: kind, Payload: json.RawMessage(raw)}, meta)
		if want == "" && err != nil || want != "" && !IsTheaterErrorCode(err, want) {
			t.Fatalf("%s expected %q, got %v", kind, want, err)
		}
	}
	apply(owner, 0, TheaterMutationSceneCreate, `{"sceneId":"a","name":"A","state":{}}`, "")
	apply(owner, 1, TheaterMutationSceneCreate, memberMusicScene(t), "")
	apply(member, 2, TheaterMutationSceneApply, `{"sceneId":"b"}`, TheaterErrorPermissionDenied)
	apply(owner, 2, TheaterMutationSceneUpdate, `{"sceneId":"b","fields":{"published":true}}`, "")
	spectator := utils.NewID()
	if err := model.GetDB().Create(&model.WorldMemberModel{StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()}, WorldID: world, UserID: spectator, Role: model.WorldRoleSpectator, JoinedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	apply(spectator, 3, TheaterMutationSceneApply, `{"sceneId":"b"}`, TheaterErrorPermissionDenied)
	apply(member, 3, TheaterMutationSceneApply, `{"sceneId":"b"}`, "")
	check := func(actor, scene string) {
		t.Helper()
		result, err := GetTheaterSnapshot(nil, actor, world, "", TheaterSnapshotOptions{})
		if err != nil || derefString(result.Snapshot.ActiveSceneID) != scene {
			t.Fatalf("expected scene %s: %v, %v", scene, result, err)
		}
	}
	check(owner, "b")
	check(member, "b")
	checkMemberSceneMusic(t, channel)
	if CanReceiveFullTheaterState(member, world, "") {
		t.Fatal("switching a published scene must not grant full access")
	}
	apply(owner, 4, TheaterMutationSceneApply, `{"sceneId":"a"}`, "")
	check(member, "a")
	apply(owner, 5, TheaterMutationRoomConstructionSet, `{"sceneId":"a"}`, "")
	apply(member, 6, TheaterMutationSceneApply, `{"sceneId":"b"}`, TheaterErrorPermissionDenied)
	apply(owner, 6, TheaterMutationRoomConstructionSet, `{"sceneId":null}`, "")
	other := utils.NewID()
	if err := model.GetDB().Create(&model.ChannelModel{StringPKBaseModel: model.StringPKBaseModel{ID: other}, WorldID: world, Name: "Other", Status: model.ChannelStatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	result, err := ApplyTheaterMutation(nil, member, TheaterMutationCommand{
		WorldID: world, InputChannelID: other, MutationID: utils.NewID(), ExpectedRevision: 7,
		Type: TheaterMutationSceneApply, Payload: json.RawMessage(`{"sceneId":"b"}`),
	}, meta)
	if err != nil || result.SceneMusicError == "" || result.SceneMusic != nil {
		t.Fatalf("unexpected music result for non-member channel: %+v, %v", result, err)
	}
	check(owner, "b")
	checkMemberSceneMusic(t, channel)
	if _, err := AudioUpsertPlaybackState(AudioPlaybackUpdateInput{ActorID: owner, ChannelID: channel, WorldPlaybackEnabled: false}); err != nil {
		t.Fatal(err)
	}
	apply(owner, 8, TheaterMutationSceneApply, `{"sceneId":"a"}`, "")
	apply(member, 9, TheaterMutationSceneApply, `{"sceneId":"b"}`, "")
	state, err := AudioGetPlaybackState(channel)
	if err != nil || state == nil || state.WorldPlaybackEnabled || state.ScopeID != channel || !state.IsPlaying || state.UpdatedBy != member {
		t.Fatalf("channel playback scope was not preserved: %+v, %v", state, err)
	}
}

func TestWorldTheaterMemberSequenceSceneGrant(t *testing.T) {
	owner, world, channel := initWorldTheaterServiceTest(t)
	member := utils.NewID()
	if err := model.GetDB().Create(&model.WorldMemberModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()}, WorldID: world, UserID: member, Role: model.WorldRoleMember, JoinedAt: time.Now(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	mutate := func(revision int64, kind, raw string) {
		t.Helper()
		if _, err := ApplyTheaterMutation(nil, owner, TheaterMutationCommand{
			WorldID: world, MutationID: utils.NewID(), Type: kind, ExpectedRevision: revision, Payload: json.RawMessage(raw),
		}, TheaterRequestMeta{}); err != nil {
			t.Fatal(err)
		}
	}
	mutate(0, TheaterMutationSceneCreate, `{"sceneId":"a","name":"A","state":{}}`)
	mutate(1, TheaterMutationSceneCreate, memberMusicScene(t))
	mutate(2, TheaterMutationObjectCreate, `{"sceneId":"a","object":{"id":"button","kind":"button","name":"Go","width":10,"height":10,"orderKey":"a","visible":true,"interactive":true,"content":{},"actions":[],"metadata":{}}}`)
	mutate(3, TheaterMutationSceneUpdate, `{"sceneId":"a","fields":{"state":{"theaterSequences":[{
		"version":1,"id":"route","enabled":true,"loopCount":1,
		"triggers":[{"id":"click","type":"component.click","objectId":"button"},{"id":"message","type":"message"}],
		"steps":[{"id":"go","action":{"type":"scene.apply","payload":{"sceneId":"b"}}},
		         {"id":"back","action":{"type":"scene.apply","payload":{"sceneId":"a"}}}]
	}]}}}`)
	if _, err := model.MemberGetByUserIDAndChannelID(member, channel, "member"); err != nil {
		t.Fatal(err)
	}
	cmd := TheaterActionCommand{WorldID: world, InputChannelID: channel, ActionRequestID: "run", ExpectedRevision: 4, StepID: "go",
		SceneSequence: &TheaterSceneSequenceTrigger{SceneID: "a", SequenceID: "route", TriggerID: "message"}}
	trigger := func(want string) *TheaterActionResult {
		t.Helper()
		result, err := TriggerTheaterAction(context.Background(), member, cmd, TheaterRequestMeta{Source: "http"})
		if want == "" && err != nil || want != "" && !IsTheaterErrorCode(err, want) {
			t.Fatalf("expected %q, got %v", want, err)
		}
		return result
	}
	trigger(TheaterErrorPermissionDenied)
	cmd.SceneSequence.TriggerID = "click"
	cmd.StepID = "back"
	trigger(TheaterErrorPermissionDenied)
	cmd.StepID = "go"
	cmd.ExpectedRevision = 3
	trigger(TheaterErrorRevisionConflict)
	cmd.ExpectedRevision = 4
	trigger("")
	if !trigger("").Mutation.Idempotent || worldTheaterRoom(t, world, "").ActiveSceneID != "b" {
		t.Fatal("retry must not repeat the scene switch")
	}
	checkMemberSceneMusic(t, channel)
	cmd.ExpectedRevision, cmd.StepID, cmd.ActionRequestID = 5, "back", "another-run"
	trigger(TheaterErrorPermissionDenied)
	cmd.ActionRequestID = "run"
	trigger("")
	if room := worldTheaterRoom(t, world, ""); room.ActiveSceneID != "a" || room.Revision != 6 {
		t.Fatalf("wrong final scene/revision: %s/%d", room.ActiveSceneID, room.Revision)
	}
}

func checkMemberSceneMusic(t *testing.T, channel string) {
	t.Helper()
	state, err := AudioGetPlaybackState(channel)
	if err != nil || state == nil || state.Revision != 1 || !state.IsPlaying || !state.WorldPlaybackEnabled || len(state.Tracks) != 3 ||
		derefString(state.Tracks[0].AssetID) != "intro" || !state.Tracks[0].IsPlaying || state.Tracks[1].IsPlaying ||
		len(state.Tracks[0].PlaylistAssetIDs) != 1 || state.Tracks[0].PlaylistAssetIDs[0] != "intro" {
		t.Fatalf("expected one shared scene music application: %+v, %v", state, err)
	}
}

func TestWorldTheaterPortraitBinding(t *testing.T) {
	owner, _, channel := initWorldTheaterServiceTest(t)
	p := protocol.DefaultTheaterPresentation()
	p.Portrait = &protocol.TheaterVisualLayer{ID: "portrait", Enabled: true, Space: protocol.TheaterLayerSpaceViewport,
		Media:     protocol.TheaterMediaRef{Kind: "static_image", AssetID: "asset", ResourceAttachmentID: "file", MIMEType: "image/png", Width: 20, Height: 40},
		Transform: protocol.DefaultTheaterTransform(), Fit: protocol.TheaterObjectFitCover, PlaybackRate: 1, BlendMode: protocol.TheaterBlendModeNormal}
	identity := &model.ChannelIdentityModel{StringPKBaseModel: model.StringPKBaseModel{ID: "hero"}, ChannelID: channel, UserID: owner, TheaterPresentation: &p}
	if err := model.GetDB().Create(identity).Error; err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"version":1,"identityId":"hero"}`)
	if _, err := model.ChannelIFormStorageSet(channel, "form", "key", raw, nil, owner); err != nil {
		t.Fatal(err)
	}
	item, err := model.ChannelIFormStorageGet(channel, "form", "key")
	if err != nil || item == nil || item.UpdatedBy != owner {
		t.Fatalf("missing writer: %v", err)
	}
	view, err := ResolveTheaterPortrait(channel, item.UpdatedBy, item.Value, false)
	if err != nil || view == nil || view.Portrait == nil || view.Portrait.ID != "portrait" {
		t.Fatalf("missing portrait: %+v %v", view, err)
	}
	layer := *p.Portrait
	layer.ID = "alternate"
	patch := worldTheaterPayload(t, map[string]any{"theaterPresentation": map[string]any{"portrait": layer}})
	if err := model.GetDB().Create(&model.ChannelIdentityVariantModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: "variant"}, ChannelID: channel, UserID: owner, IdentityID: "hero", Enabled: true, AppearanceJSON: string(patch),
	}).Error; err != nil {
		t.Fatal(err)
	}
	withVariant := json.RawMessage(`{"version":1,"identityId":"hero","variantId":"variant"}`)
	if _, err := ResolveTheaterPortrait(channel, owner, withVariant, true); err != nil {
		t.Fatal(err)
	}
	view, err = ResolveTheaterPortrait(channel, owner, withVariant, false)
	if err != nil || view == nil || view.Portrait == nil || view.Portrait.ID != "alternate" {
		t.Fatalf("missing variant: %+v %v", view, err)
	}
	for _, scope := range [][2]string{{channel, "other"}, {"other", owner}} {
		if view, err := ResolveTheaterPortrait(scope[0], scope[1], raw, false); err != nil || view != nil {
			t.Fatal("untrusted binding resolved")
		}
		if _, err := ResolveTheaterPortrait(scope[0], scope[1], raw, true); err == nil {
			t.Fatal("untrusted binding accepted")
		}
	}
	if _, err := ResolveTheaterPortrait(channel, owner, json.RawMessage(`{"version":1,"identityId":"hero","variantId":"missing"}`), true); err == nil {
		t.Fatal("missing variant accepted")
	}
}

func TestWorldTheaterSceneReorderIsAtomic(t *testing.T) {
	actorID, worldID, _ := initWorldTheaterServiceTest(t)
	for index, sceneID := range []string{"scene-one", "scene-two", "scene-three"} {
		if _, err := ApplyTheaterMutation(nil, actorID, TheaterMutationCommand{
			MutationID: fmt.Sprintf("scene-%d", index), WorldID: worldID, ExpectedRevision: int64(index), Type: TheaterMutationSceneCreate,
			Payload: worldTheaterPayload(t, map[string]any{"sceneId": sceneID, "name": sceneID, "order": index, "state": map[string]any{}}),
		}, TheaterRequestMeta{}); err != nil {
			t.Fatal(err)
		}
	}

	result, err := ApplyTheaterMutation(nil, actorID, TheaterMutationCommand{
		MutationID: "reorder-scenes", WorldID: worldID, ExpectedRevision: 3, Type: TheaterMutationSceneReorder,
		Payload: worldTheaterPayload(t, map[string]any{"sceneIds": []string{"scene-three", "scene-one", "scene-two"}}),
	}, TheaterRequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Revision != 4 {
		t.Fatalf("revision = %d", result.Revision)
	}

	var room model.TheaterRoomModel
	if err := model.GetDB().Where("world_id = ? AND channel_id = ?", worldID, "").First(&room).Error; err != nil {
		t.Fatal(err)
	}
	var scenes []model.TheaterSceneModel
	if err := model.GetDB().Where("room_id = ?", room.ID).Order("sort_order asc").Find(&scenes).Error; err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(scenes))
	for index, scene := range scenes {
		got[index] = scene.ID
	}
	want := []string{"scene-three", "scene-one", "scene-two"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("scene order = %v, want %v", got, want)
	}
}

func TestMergeTheaterRoomsToWorld(t *testing.T) {
	actorID, worldID, firstChannelID := initWorldTheaterServiceTest(t)
	secondChannelID := "channel-" + utils.NewIDWithLength(8)
	if err := model.GetDB().Create(&model.ChannelModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: secondChannelID},
		WorldID:           worldID,
		Name:              "Second Stage",
		Status:            model.ChannelStatusActive,
	}).Error; err != nil {
		t.Fatal(err)
	}

	createStage := func(channelID, sceneID, objectID string) *model.TheaterRoomModel {
		t.Helper()
		if _, err := ApplyTheaterMutation(nil, actorID, TheaterMutationCommand{
			MutationID: "scene-" + sceneID, WorldID: worldID, ChannelID: channelID,
			Type: TheaterMutationSceneCreate,
			Payload: worldTheaterPayload(t, map[string]any{
				"sceneId": sceneID, "name": sceneID, "order": 20, "state": map[string]any{},
			}),
		}, TheaterRequestMeta{}); err != nil {
			t.Fatal(err)
		}
		if _, err := ApplyTheaterMutation(nil, actorID, TheaterMutationCommand{
			MutationID: "object-" + objectID, WorldID: worldID, ChannelID: channelID,
			ExpectedRevision: 1, Type: TheaterMutationObjectCreate,
			Payload: worldTheaterPayload(t, map[string]any{
				"sceneId": sceneID,
				"object": map[string]any{
					"id": objectID, "kind": "button", "name": objectID,
					"x": 0, "y": 0, "width": 10, "height": 10, "rotation": 0,
					"z": 0, "orderKey": objectID, "visible": true, "interactive": true,
					"content": map[string]any{}, "metadata": map[string]any{},
					"actions": []map[string]any{{
						"id": "apply", "type": TheaterMutationSceneApply,
						"payload": map[string]any{"sceneId": sceneID},
					}},
				},
			}),
		}, TheaterRequestMeta{}); err != nil {
			t.Fatal(err)
		}
		return worldTheaterRoom(t, worldID, channelID)
	}

	firstRoom := createStage(firstChannelID, "scene-first", "object-first")
	secondRoom := createStage(secondChannelID, "scene-second", "object-second")
	attachment := model.AttachmentModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: "attachment-" + utils.NewIDWithLength(8)},
		Filename:          "stage.png",
		MimeType:          "image/png",
		RootID:            firstRoom.ID,
		RootIDType:        "theater_resource",
	}
	if err := model.GetDB().Create(&attachment).Error; err != nil {
		t.Fatal(err)
	}
	readyResource := model.TheaterResourceModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: "resource-ready-" + utils.NewIDWithLength(8)},
		RoomID:            firstRoom.ID, AttachmentID: attachment.ID, Kind: "static_image",
		MimeType: "image/png", Status: "ready", CreatedBy: actorID,
	}
	pendingResource := model.TheaterResourceModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: "resource-pending-" + utils.NewIDWithLength(8)},
		RoomID:            secondRoom.ID, AttachmentID: attachment.ID, Kind: "static_image",
		MimeType: "image/png", Status: "pending", CreatedBy: actorID,
	}
	if err := model.GetDB().Create(&readyResource).Error; err != nil {
		t.Fatal(err)
	}
	if err := model.GetDB().Create(&pendingResource).Error; err != nil {
		t.Fatal(err)
	}

	if err := MergeTheaterRoomsToWorld(worldID); err != nil {
		t.Fatal(err)
	}
	worldRoom, err := model.TheaterRoomFindByWorld(worldID)
	if err != nil || worldRoom == nil {
		t.Fatalf("world room: %#v, %v", worldRoom, err)
	}
	if worldRoom.ScopeType != model.TheaterScopeWorld || worldRoom.ChannelID != "" || worldRoom.Revision != 0 {
		t.Fatalf("world room = %#v", worldRoom)
	}
	snapshot, err := GetTheaterSnapshot(nil, actorID, worldID, "", TheaterSnapshotOptions{IncludeResources: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Snapshot.Scenes) != 2 || len(snapshot.Snapshot.Resources) != 2 {
		t.Fatalf("merged snapshot = %#v", snapshot.Snapshot)
	}
	if snapshot.Snapshot.Scenes["scene-first"].Order == snapshot.Snapshot.Scenes["scene-second"].Order {
		t.Fatal("merged scene order must be unique")
	}
	for _, resourceID := range []string{readyResource.ID, pendingResource.ID} {
		var resource model.TheaterResourceModel
		if err := model.GetDB().Where("id = ?", resourceID).First(&resource).Error; err != nil {
			t.Fatal(err)
		}
		if resource.RoomID != worldRoom.ID {
			t.Fatalf("resource %s room = %s", resourceID, resource.RoomID)
		}
	}
	var movedAttachment model.AttachmentModel
	if err := model.GetDB().Where("id = ?", attachment.ID).First(&movedAttachment).Error; err != nil {
		t.Fatal(err)
	}
	if movedAttachment.RootID != worldRoom.ID {
		t.Fatalf("attachment root = %s", movedAttachment.RootID)
	}
	oldRooms, err := model.TheaterRoomListByWorld(worldID)
	if err != nil || len(oldRooms) != 0 {
		t.Fatalf("old rooms = %#v, %v", oldRooms, err)
	}

	if err := MergeTheaterRoomsToWorld(worldID); err != nil {
		t.Fatal(err)
	}
	again, err := model.TheaterRoomFindByWorld(worldID)
	if err != nil || again == nil || again.ID != worldRoom.ID {
		t.Fatalf("idempotent room = %#v, %v", again, err)
	}
}

func TestProjectTheaterSnapshotForMemberHidesSpoilers(t *testing.T) {
	activeSceneID := "scene-active"
	hiddenSceneID := "scene-hidden"
	publishedSceneID := "scene-published"
	activeFolderID := "folder-active"
	hiddenFolderID := "folder-hidden"
	publishedFolderID := "folder-published"
	visible := TheaterObjectSnapshot{
		ID: "visible", Kind: "button", Name: "幕后线索按钮", Visible: true, Interactive: true,
		Content: json.RawMessage(`{"image":{"resourceId":"resource-visible"}}`),
		Actions: json.RawMessage(`[
			{"id":"send","type":"chat.send","payload":{"content":"隐藏台词"}},
			{"id":"jump","type":"scene.apply","payload":{"sceneId":"scene-hidden"}}
		]`),
		Metadata: json.RawMessage(`{}`),
	}
	hidden := TheaterObjectSnapshot{
		ID: "hidden", Kind: "button", Name: "尚未公开的线索", Visible: false,
		Content: json.RawMessage(`{}`), Actions: json.RawMessage(`[]`), Metadata: json.RawMessage(`{}`),
	}
	delegated := TheaterObjectSnapshot{
		ID: "delegated", Kind: "text", Name: "授权编辑组件", Visible: false, Editable: true,
		Content: json.RawMessage(`{"text":"可编辑"}`), Actions: json.RawMessage(`[]`), Metadata: json.RawMessage(`{}`),
	}
	publishedVisible := TheaterObjectSnapshot{
		ID: "published-visible", Kind: "image", Name: "已发布图片", Visible: true,
		Content: json.RawMessage(`{"image":{"resourceId":"resource-published"}}`), Actions: json.RawMessage(`[]`), Metadata: json.RawMessage(`{}`),
	}
	snapshot := TheaterSharedSnapshot{
		ActiveSceneID: &activeSceneID,
		LiveState:     json.RawMessage(`{}`),
		SceneFolders: []TheaterSceneFolder{
			{ID: publishedFolderID, Name: "已发布剧情"},
			{ID: hiddenFolderID, Name: "隐藏剧情"},
			{ID: activeFolderID, Name: "当前剧情"},
		},
		Scenes: map[string]TheaterSceneSnapshot{
			activeSceneID: {
				ID: activeSceneID, Name: "当前场景", SwitchText: "切换台词", FolderID: activeFolderID, State: json.RawMessage(`{}`),
				Objects: map[string]TheaterObjectSnapshot{visible.ID: visible, hidden.ID: hidden, delegated.ID: delegated},
			},
			publishedSceneID: {
				ID: publishedSceneID, Name: "已发布场景", SwitchText: "未触发台词", FolderID: publishedFolderID, Published: true, State: json.RawMessage(`{}`),
				Objects: map[string]TheaterObjectSnapshot{publishedVisible.ID: publishedVisible},
			},
			hiddenSceneID: {
				ID: hiddenSceneID, Name: "最终真相", FolderID: hiddenFolderID, State: json.RawMessage(`{"resourceId":"resource-hidden"}`), Objects: map[string]TheaterObjectSnapshot{},
			},
		},
		PersistentObjects: map[string]TheaterObjectSnapshot{},
		Characters:        map[string]TheaterObjectSnapshot{"character-secret": hidden},
		Resources: map[string]TheaterResourcePublic{
			"resource-visible":   {},
			"resource-published": {},
			"resource-hidden":    {},
		},
	}

	projected, checksum := projectTheaterSnapshotForMember(snapshot)
	if checksum == "" {
		t.Fatal("projected snapshot checksum must not be empty")
	}
	if len(projected.Scenes) != 2 {
		t.Fatalf("member must receive active and published scenes, got %d", len(projected.Scenes))
	}
	if _, ok := projected.Scenes[hiddenSceneID]; ok {
		t.Fatal("unpublished scene leaked")
	}
	if len(projected.SceneFolders) != 2 || projected.SceneFolders[0].ID != publishedFolderID || projected.SceneFolders[1].ID != activeFolderID {
		t.Fatalf("member scene folders = %#v", projected.SceneFolders)
	}
	scene := projected.Scenes[activeSceneID]
	if scene.SwitchText != "" {
		t.Fatal("member snapshot must hide scene switch text")
	}
	if projected.Scenes[publishedSceneID].SwitchText != "" {
		t.Fatal("published scene switch text leaked")
	}
	if _, ok := scene.Objects[hidden.ID]; ok {
		t.Fatal("hidden uneditable object leaked")
	}
	if scene.Objects[visible.ID].Name != "组件" {
		t.Fatalf("visible uneditable object name leaked: %q", scene.Objects[visible.ID].Name)
	}
	if scene.Objects[delegated.ID].Name != delegated.Name {
		t.Fatal("delegated editable object name must remain available")
	}
	if len(projected.Characters) != 0 {
		t.Fatal("character management snapshot leaked")
	}
	if _, ok := projected.Resources["resource-visible"]; !ok {
		t.Fatal("referenced resource missing")
	}
	if _, ok := projected.Resources["resource-published"]; !ok {
		t.Fatal("published scene resource missing")
	}
	if _, ok := projected.Resources["resource-hidden"]; ok {
		t.Fatal("unreferenced resource leaked")
	}

	var actions []map[string]any
	if err := json.Unmarshal(scene.Objects[visible.ID].Actions, &actions); err != nil {
		t.Fatal(err)
	}
	if actions[0]["payload"].(map[string]any)["content"] != "redacted" {
		t.Fatal("chat action content leaked")
	}
	if actions[1]["payload"].(map[string]any)["sceneId"] != "redacted" {
		t.Fatal("scene action target leaked")
	}
	publishedScene := snapshot.Scenes[publishedSceneID]
	publishedScene.Published = false
	snapshot.Scenes[publishedSceneID] = publishedScene
	fallback, _ := projectTheaterSnapshotForMember(snapshot)
	if len(fallback.Scenes) != 1 || fallback.Scenes[activeSceneID].ID != activeSceneID {
		t.Fatalf("member without published scenes must retain active scene: %#v", fallback.Scenes)
	}
}

func TestTheaterScenePublishedUpdateAndSnapshotRoundTrip(t *testing.T) {
	actorID, worldID, _ := initWorldTheaterServiceTest(t)
	if _, err := ApplyTheaterMutation(nil, actorID, TheaterMutationCommand{
		MutationID: "published-create", WorldID: worldID, Type: TheaterMutationSceneCreate,
		Payload: worldTheaterPayload(t, map[string]any{"sceneId": "scene-published", "name": "Scene", "order": 1, "state": map[string]any{}}),
	}, TheaterRequestMeta{}); err != nil {
		t.Fatalf("create scene: %v", err)
	}
	if !model.GetDB().Migrator().HasColumn(&model.TheaterSceneModel{}, "published") {
		t.Fatal("theater_scenes missing published column")
	}
	var created model.TheaterSceneModel
	if err := model.GetDB().First(&created, "id = ?", "scene-published").Error; err != nil {
		t.Fatalf("read created scene: %v", err)
	}
	if created.Published {
		t.Fatal("new scene unexpectedly published")
	}
	if err := validateSceneFields(map[string]any{"published": "true"}); err == nil {
		t.Fatal("non-boolean published accepted")
	}
	if _, err := ApplyTheaterMutation(nil, actorID, TheaterMutationCommand{
		MutationID: "published-update", WorldID: worldID, ExpectedRevision: 1, Type: TheaterMutationSceneUpdate,
		Payload: worldTheaterPayload(t, map[string]any{"sceneId": "scene-published", "fields": map[string]any{"published": true}}),
	}, TheaterRequestMeta{}); err != nil {
		t.Fatalf("publish scene: %v", err)
	}
	room, err := model.TheaterRoomFindByWorld(worldID)
	if err != nil || room == nil {
		t.Fatalf("find room: %#v, %v", room, err)
	}
	snapshot, _, err := buildTheaterSnapshot(model.GetDB(), room, true)
	if err != nil {
		t.Fatalf("build snapshot: %v", err)
	}
	if !snapshot.Scenes["scene-published"].Published {
		t.Fatal("published missing from snapshot")
	}
	if err := replaceTheaterRows(model.GetDB(), room, actorID, snapshot); err != nil {
		t.Fatalf("replace snapshot rows: %v", err)
	}
	var restored model.TheaterSceneModel
	if err := model.GetDB().First(&restored, "id = ?", "scene-published").Error; err != nil {
		t.Fatalf("read restored scene: %v", err)
	}
	if !restored.Published {
		t.Fatal("published lost during snapshot replace")
	}
	if _, err := ApplyTheaterMutation(nil, actorID, TheaterMutationCommand{
		MutationID: "published-clear", WorldID: worldID, ExpectedRevision: 2, Type: TheaterMutationSceneUpdate,
		Payload: worldTheaterPayload(t, map[string]any{"sceneId": "scene-published", "fields": map[string]any{"published": false}}),
	}, TheaterRequestMeta{}); err != nil {
		t.Fatalf("unpublish scene: %v", err)
	}
	if err := model.GetDB().First(&restored, "id = ?", "scene-published").Error; err != nil {
		t.Fatalf("read unpublished scene: %v", err)
	}
	if restored.Published {
		t.Fatal("scene remained published after false update")
	}
}

func TestApplyEffectiveCharacterSnapshotTemplatesTheaterOverlayPriority(t *testing.T) {
	cardOverlay := `{"version":1,"preferredColumns":2,"items":[{"id":"card","name":"Card","current":{"value":1}}]}`
	personalOverlay := `{"version":1,"preferredColumns":2,"items":[{"id":"personal","name":"Personal","current":{"value":1}}]}`
	channelOverlay := `{"version":1,"preferredColumns":2,"items":[{"id":"channel","name":"Channel","current":{"value":1}}]}`
	platformTemplate := &model.PlatformCharacterCardTemplateModel{
		StringPKBaseModel:          model.StringPKBaseModel{ID: "platform-1"},
		Name:                       "Platform",
		Content:                    "platform-content",
		BadgeTemplateOverride:      "platform-badge",
		TheaterOverlayTemplateJSON: cardOverlay,
	}
	platformTemplateCache := map[string]*model.PlatformCharacterCardTemplateModel{
		platformTemplate.ID: platformTemplate,
	}

	newSettings := func(id, mode, overlay string, badge ...string) *model.ChannelCharacterSnapshotSettingsModel {
		badgeTemplate := "channel-badge"
		if len(badge) > 0 {
			badgeTemplate = badge[0]
		}
		return &model.ChannelCharacterSnapshotSettingsModel{
			StringPKBaseModel:          model.StringPKBaseModel{ID: id},
			BadgeTemplate:              badgeTemplate,
			TheaterOverlayTemplateMode: mode,
			TheaterOverlayTemplateJSON: overlay,
		}
	}
	newPreference := func(theaterMode, theaterJSON string) *model.ChannelCharacterSnapshotPreferenceModel {
		return &model.ChannelCharacterSnapshotPreferenceModel{
			BadgeTemplateMode:          "custom",
			BadgeTemplate:              "personal-badge",
			TheaterOverlayTemplateMode: theaterMode,
			TheaterOverlayTemplateJSON: theaterJSON,
		}
	}
	newItem := func(sheetType string, managed bool) *protocol.CharacterSnapshotItem {
		platformRef := ""
		if managed {
			platformRef = "platform:" + platformTemplate.ID
		}
		return &protocol.CharacterSnapshotItem{
			Data: protocol.CharacterSnapshotData{
				Card: &protocol.CharacterSnapshotCard{
					TemplateText:        "original-content",
					PlatformTemplateRef: platformRef,
					SheetType:           sheetType,
				},
			},
		}
	}

	tests := []struct {
		name              string
		sheetType         string
		managed           bool
		settings          *model.ChannelCharacterSnapshotSettingsModel
		preference        *model.ChannelCharacterSnapshotPreferenceModel
		wantOverlay       string
		wantBadge         string
		wantBadgeDisabled bool
	}{
		{
			name: "coc rule preset fallback", sheetType: "coc7",
			settings:    newSettings("", "inherit", defaultCharacterOverlayTemplate, ""),
			wantOverlay: cocCharacterOverlayTemplate, wantBadge: cocCharacterBadgeTemplate,
		},
		{
			name: "shinobigami rule preset fallback", sheetType: "忍神",
			settings:    newSettings("", "inherit", defaultCharacterOverlayTemplate, ""),
			wantOverlay: shinobigamiCharacterOverlayTemplate, wantBadge: shinobigamiCharacterBadgeTemplate,
		},
		{
			name: "managed card overrides personal custom", sheetType: "coc7", managed: true,
			settings:    newSettings("settings-1", "custom", channelOverlay),
			preference:  newPreference("custom", personalOverlay),
			wantOverlay: cardOverlay, wantBadge: platformTemplate.BadgeTemplateOverride,
		},
		{
			name: "personal custom fallback", sheetType: "coc7",
			settings:    newSettings("", "inherit", defaultCharacterOverlayTemplate),
			preference:  newPreference("custom", personalOverlay),
			wantOverlay: personalOverlay, wantBadge: "personal-badge",
		},
		{
			name: "channel custom fallback", sheetType: "coc7",
			settings:    newSettings("settings-2", "custom", channelOverlay),
			wantOverlay: channelOverlay, wantBadge: "channel-badge",
		},
		{
			name: "channel off fallback", sheetType: "coc7",
			settings:    newSettings("settings-3", "off", channelOverlay),
			wantOverlay: "", wantBadge: "channel-badge",
		},
		{
			name: "personal off overrides managed card", sheetType: "coc7", managed: true,
			settings:    newSettings("", "inherit", defaultCharacterOverlayTemplate),
			preference:  &model.ChannelCharacterSnapshotPreferenceModel{BadgeTemplateMode: "off", TheaterOverlayTemplateMode: "off"},
			wantOverlay: "", wantBadge: "", wantBadgeDisabled: true,
		},
		{
			name: "legacy non-default overlay is custom", sheetType: "coc7",
			settings:    newSettings("settings-4", "", channelOverlay),
			wantOverlay: channelOverlay, wantBadge: "channel-badge",
		},
		{
			name: "legacy default overlay inherits rule preset", sheetType: "coc7",
			settings:    newSettings("settings-5", "", defaultCharacterOverlayTemplate),
			wantOverlay: cocCharacterOverlayTemplate, wantBadge: "channel-badge",
		},
		{
			name: "badge-only settings do not block card overlay", sheetType: "coc7", managed: true,
			settings:    newSettings("settings-6", "inherit", defaultCharacterOverlayTemplate),
			wantOverlay: cardOverlay, wantBadge: platformTemplate.BadgeTemplateOverride,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			item := newItem(tt.sheetType, tt.managed)
			applyEffectiveCharacterSnapshotTemplates(item, tt.settings, tt.preference, platformTemplateCache)
			if item.TheaterOverlayTemplateJSON != tt.wantOverlay {
				t.Fatalf("overlay = %q, want %q", item.TheaterOverlayTemplateJSON, tt.wantOverlay)
			}
			wantContent := "original-content"
			if tt.managed {
				wantContent = platformTemplate.Content
			}
			if item.Data.Card.TemplateText != wantContent {
				t.Fatalf("content = %q, want %q", item.Data.Card.TemplateText, wantContent)
			}
			if item.BadgeTemplate != tt.wantBadge {
				t.Fatalf("badge = %q, want %q", item.BadgeTemplate, tt.wantBadge)
			}
			if item.BadgeTemplateDisabled != tt.wantBadgeDisabled {
				t.Fatalf("badge disabled = %v, want %v", item.BadgeTemplateDisabled, tt.wantBadgeDisabled)
			}
		})
	}
}
