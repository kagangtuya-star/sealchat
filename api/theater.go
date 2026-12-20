package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"

	"sealchat/service"
	"sealchat/utils"
)

func theaterRequestID(c *fiber.Ctx) string {
	if value := strings.TrimSpace(c.Get("X-Request-ID")); value != "" && len(value) <= 128 {
		return value
	}
	return utils.NewID()
}

func theaterRequestMeta(c *fiber.Ctx, requestID string) service.TheaterRequestMeta {
	user := getCurUser(c)
	name := ""
	if user != nil {
		name = user.Nickname
	}
	return service.TheaterRequestMeta{Source: "http", RequestID: requestID, RemoteIP: c.IP(), UserAgent: c.Get(fiber.HeaderUserAgent), ActorName: name}
}

func theaterErrorResponse(c *fiber.Ctx, requestID string, err error) error {
	status := fiber.StatusInternalServerError
	code := service.TheaterErrorInternal
	message := "Theater 内部错误"
	details := map[string]any{}
	if theaterErr, ok := err.(*service.TheaterError); ok {
		status = theaterErr.HTTPStatus
		if status == 0 {
			status = fiber.StatusBadRequest
		}
		code = theaterErr.Code
		message = theaterErr.Message
		if theaterErr.Details != nil {
			details = theaterErr.Details
		}
	}
	return c.Status(status).JSON(fiber.Map{"ok": false, "error": fiber.Map{"code": code, "message": message, "details": details}, "requestId": requestID})
}

func decodeTheaterBody(c *fiber.Ctx, target any, limit int) error {
	body := c.Body()
	if len(body) == 0 || len(body) > limit {
		return service.NewTheaterPayloadErrorForAPI("请求体大小无效")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return service.NewTheaterPayloadErrorForAPI(err.Error())
	}
	return nil
}

func TheaterActivate(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body struct {
		ActivationCode string `json:"activationCode"`
	}
	if err := decodeTheaterBody(c, &body, 4<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	configuredCode := ""
	if appConfig != nil {
		configuredCode = appConfig.TheaterActivationCode
	}
	activated, err := service.ActivateWorldTheater(user.ID, c.Params("worldId"), strings.TrimSpace(body.ActivationCode), configuredCode)
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "activated": activated, "requestId": requestID})
}

func TheaterSnapshotGet(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	options := service.TheaterSnapshotOptions{IncludeResources: !strings.EqualFold(c.Query("includeResources"), "false")}
	if raw := strings.TrimSpace(c.Query("ifRevision")); raw != "" {
		if value, err := strconv.ParseInt(raw, 10, 64); err == nil {
			options.IfRevision = &value
		}
	}
	result, err := service.GetTheaterSnapshot(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"), options)
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	etag := theaterSnapshotETag(result.Revision, result.Checksum, result.Permissions)
	c.Set(fiber.HeaderETag, etag)
	c.Set(fiber.HeaderCacheControl, "private, no-cache")
	if result.Unchanged || matchETag(c.Get(fiber.HeaderIfNoneMatch), etag) {
		return c.SendStatus(fiber.StatusNotModified)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "roomId": result.RoomID, "worldId": result.WorldID, "channelId": result.ChannelID, "revision": result.Revision, "schemaVersion": result.SchemaVersion, "checksum": result.Checksum, "snapshot": result.Snapshot, "limits": result.Limits, "permissions": result.Permissions})
}

func TheaterGroupEditorStateGet(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	state, err := service.GetTheaterGroupEditorState(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"))
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "state": state})
}

func TheaterGroupEditorStatePut(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body struct {
		Collapsed bool `json:"collapsed"`
	}
	if err := decodeTheaterBody(c, &body, 4<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	if err := service.SetTheaterGroupEditorState(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"), c.Params("objectId"), body.Collapsed); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "objectId": c.Params("objectId"), "collapsed": body.Collapsed})
}

func TheaterPanelOrganizerGet(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	state, err := service.GetTheaterPanelOrganizer(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"))
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "folders": state.Folders, "items": state.Items})
}

func TheaterSceneOverlayPresetList(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	presets, err := service.ListTheaterSceneOverlayPresets(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"))
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "presets": presets})
}

func TheaterSceneOverlayPresetPost(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body service.TheaterSceneOverlayPresetInput
	if err := decodeTheaterBody(c, &body, 256<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	preset, err := service.CreateTheaterSceneOverlayPreset(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"), body)
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"ok": true, "requestId": requestID, "preset": preset})
}

func TheaterSceneOverlayPresetPatch(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body struct {
		Name        *string                                  `json:"name"`
		Description *string                                  `json:"description"`
		Tags        *[]string                                `json:"tags"`
		Overlays    *[]service.TheaterSceneOverlayPresetItem `json:"overlays"`
		Revision    int64                                    `json:"revision"`
	}
	if err := decodeTheaterBody(c, &body, 256<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	preset, err := service.UpdateTheaterSceneOverlayPreset(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"), c.Params("presetId"), service.TheaterSceneOverlayPresetPatch{
		Name: body.Name, Description: body.Description, Tags: body.Tags, Overlays: body.Overlays, Revision: body.Revision,
	})
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "preset": preset})
}

func TheaterSceneOverlayPresetDelete(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	if err := service.DeleteTheaterSceneOverlayPreset(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"), c.Params("presetId")); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.Status(fiber.StatusNoContent).Send(nil)
}

func TheaterPanelFolderPost(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body struct {
		Domain string `json:"domain"`
		Name   string `json:"name"`
	}
	if err := decodeTheaterBody(c, &body, 8<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	folder, err := service.CreateTheaterPanelFolder(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"), body.Domain, body.Name)
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"ok": true, "requestId": requestID, "folder": folder})
}

func TheaterPanelFolderPatch(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body struct {
		Name   *string         `json:"name"`
		Preset json.RawMessage `json:"preset"`
	}
	if err := decodeTheaterBody(c, &body, 16<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	folder, err := service.UpdateTheaterPanelFolder(
		c.Context(),
		user.ID,
		c.Params("worldId"),
		c.Params("channelId"),
		c.Params("folderId"),
		service.TheaterPanelFolderPatch{Name: body.Name, PresetSet: body.Preset != nil, PresetJSON: body.Preset},
	)
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "folder": folder})
}

func TheaterPanelFolderDelete(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	if err := service.DeleteTheaterPanelFolder(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"), c.Params("folderId")); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.Status(fiber.StatusNoContent).Send(nil)
}

func TheaterPanelFolderStatePut(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body struct {
		Collapsed bool `json:"collapsed"`
	}
	if err := decodeTheaterBody(c, &body, 4<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	if err := service.SetTheaterPanelFolderCollapsed(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"), c.Params("folderId"), body.Collapsed); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "collapsed": body.Collapsed})
}

func TheaterPanelFolderOrderPut(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body struct {
		Domain    string   `json:"domain"`
		FolderIDs []string `json:"folderIds"`
	}
	if err := decodeTheaterBody(c, &body, 64<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	if err := service.ReorderTheaterPanelFolders(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"), body.Domain, body.FolderIDs); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID})
}

func TheaterPanelItemOrderPut(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body struct {
		Domain    string   `json:"domain"`
		FolderID  string   `json:"folderId"`
		TargetIDs []string `json:"targetIds"`
	}
	if err := decodeTheaterBody(c, &body, 128<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	if err := service.ReorderTheaterPanelItems(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"), body.Domain, body.FolderID, body.TargetIDs); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID})
}

func theaterSnapshotETag(revision int64, checksum string, permissions []string) string {
	normalizedPermissions := append([]string(nil), permissions...)
	sort.Strings(normalizedPermissions)
	permissionHash := sha256.Sum256([]byte(strings.Join(normalizedPermissions, "\x00")))
	return `"v2-` + strconv.FormatInt(revision, 10) + `-` + checksum + `-` + hex.EncodeToString(permissionHash[:8]) + `"`
}

func TheaterMutationPost(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var command service.TheaterMutationCommand
	// Ordinary mutation payloads remain capped at 128 KiB in the service layer.
	// Extra body headroom is reserved for isolated web-effect code updates.
	if err := decodeTheaterBody(c, &command, 1<<20); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	if command.WorldID != c.Params("worldId") || command.ChannelID != c.Params("channelId") {
		return theaterErrorResponse(c, requestID, &service.TheaterError{Code: service.TheaterErrorChannelWorldMismatch, Message: "路径和 body scope 不一致", HTTPStatus: fiber.StatusBadRequest})
	}
	result, err := service.ApplyTheaterMutation(c.Context(), user.ID, command, theaterRequestMeta(c, requestID))
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	response := fiber.Map{"ok": true, "requestId": requestID, "mutationId": result.MutationID, "revisionBefore": result.RevisionBefore, "revision": result.Revision, "mutation": fiber.Map{"type": result.Type, "payload": result.Payload}, "checksum": result.Checksum, "idempotent": result.Idempotent}
	if result.SceneMusicError != "" {
		response["sceneMusicError"] = result.SceneMusicError
	}
	broadcastAudioPlaybackState(user, result.SceneMusic)
	return c.JSON(response)
}

func TheaterEventsGet(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	after, err := strconv.ParseInt(c.Query("afterRevision", "0"), 10, 64)
	if err != nil || after < 0 {
		return theaterErrorResponse(c, requestID, service.NewTheaterPayloadErrorForAPI("afterRevision 无效"))
	}
	result, err := service.ListTheaterEvents(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"), after, c.QueryInt("limit", 200))
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "fromRevision": result.FromRevision, "toRevision": result.ToRevision, "currentRevision": result.CurrentRevision, "hasMore": result.HasMore, "events": result.Events})
}

func TheaterActionTrigger(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var command service.TheaterActionCommand
	if err := decodeTheaterBody(c, &command, 256<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	command.WorldID = c.Params("worldId")
	command.ChannelID = c.Params("channelId")
	result, err := service.TriggerTheaterAction(c.Context(), user.ID, command, theaterRequestMeta(c, requestID))
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	if result.Mutation != nil {
		broadcastAudioPlaybackState(user, result.Mutation.SceneMusic)
	}
	if err := publishTheaterEffectTriggered(command.WorldID, command.ChannelID, result.Effect); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	if result.Clue != nil {
		broadcastWorldClueChanged(command.WorldID, result.Clue.ClueID, "upsert", result.Clue.Revision)
		if result.Clue.PublishSeq > 0 && len(result.Clue.RecipientIDs) > 0 {
			broadcastWorldCluePublished(command.WorldID, result.Clue.ClueID, result.Clue.PublishSeq, result.Clue.RecipientIDs)
		}
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "result": result})
}

func TheaterActionBatchTrigger(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var command service.TheaterActionBatchCommand
	if err := decodeTheaterBody(c, &command, 256<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	command.WorldID = c.Params("worldId")
	command.ChannelID = c.Params("channelId")
	result, err := service.TriggerTheaterActionBatch(c.Context(), user.ID, command, theaterRequestMeta(c, requestID))
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "result": result})
}
