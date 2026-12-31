package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"gorm.io/gorm"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/utils"
)

type theaterMutationAuthorization int

const (
	theaterMutationAuthorizationDirect theaterMutationAuthorization = iota
	theaterMutationAuthorizationAction
)

func ApplyTheaterMutation(ctx context.Context, actorID string, command TheaterMutationCommand, meta TheaterRequestMeta) (*TheaterMutationResult, error) {
	return applyTheaterMutation(ctx, actorID, command, meta, theaterMutationAuthorizationDirect)
}

func applyTheaterActionMutation(ctx context.Context, actorID string, command TheaterMutationCommand, meta TheaterRequestMeta) (*TheaterMutationResult, error) {
	return applyTheaterMutation(ctx, actorID, command, meta, theaterMutationAuthorizationAction)
}

func applyTheaterMutation(ctx context.Context, actorID string, command TheaterMutationCommand, meta TheaterRequestMeta, authorization theaterMutationAuthorization) (*TheaterMutationResult, error) {
	startedAt := time.Now()
	defer func() {
		RecordTheaterMetric("theater_mutation_latency_ms", map[string]string{"type": command.Type}, float64(time.Since(startedAt).Milliseconds()))
	}()
	command.MutationID = strings.TrimSpace(command.MutationID)
	command.Type = strings.TrimSpace(command.Type)
	if command.MutationID == "" || len(command.MutationID) > 128 {
		return nil, theaterPayloadError("mutationId 无效")
	}
	permission := theaterPermissionForMutation(command.Type)
	if authorization == theaterMutationAuthorizationAction {
		if command.Type != TheaterMutationSceneApply && command.Type != TheaterMutationObjectToggle && command.Type != TheaterMutationObjectBatchUpdate {
			return nil, newTheaterError(TheaterErrorMutationTypeUnsupported, "动作不支持此 mutation type", 400, map[string]any{"type": command.Type})
		}
		permission = TheaterPermissionActionTrigger
	}
	if permission == "" {
		return nil, newTheaterError(TheaterErrorMutationTypeUnsupported, "不支持 mutation type", 400, map[string]any{"type": command.Type})
	}
	decoded, normalizedPayload, err := decodeTheaterPayload(command.Type, command.Payload)
	if err != nil {
		return nil, err
	}
	_, channel, err := requireTheaterPermission(actorID, command.WorldID, command.ChannelID, permission)
	memberSwitch := command.Type == TheaterMutationSceneApply && command.ChannelID == "" && meta.Source == "http" &&
		worldRoleEquals(command.WorldID, actorID, model.WorldRoleMember) && !CanSwitchTheaterScene(actorID, command.WorldID, "")
	publishedOnly := memberSwitch && authorization == theaterMutationAuthorizationDirect
	if publishedOnly {
		_, channel, err = requireTheaterPermission(actorID, command.WorldID, "", TheaterPermissionActionTrigger)
	}
	delegatedObjectEdit := false
	if err != nil && authorization == theaterMutationAuthorizationDirect && (command.Type == TheaterMutationObjectUpdate || command.Type == TheaterMutationObjectBatchUpdate) {
		if _, delegatedChannel, delegatedErr := requireTheaterPermission(actorID, command.WorldID, command.ChannelID, TheaterPermissionObjectEditDelegated); delegatedErr == nil {
			channel = delegatedChannel
			delegatedObjectEdit = true
			err = nil
		}
	}
	if err != nil {
		RecordTheaterMetric("theater_permission_denied_total", map[string]string{"permission": permission}, 1)
		return nil, err
	}
	if channel != nil && channel.Status != "" && channel.Status != model.ChannelStatusActive {
		return nil, newTheaterError(TheaterErrorPermissionDenied, "归档频道不可写 Theater", 403, nil)
	}
	if plan, ok := decoded.(*TheaterDesignPlan); ok {
		if command.ExpectedRevision < 0 {
			return nil, theaterPayloadError("expectedRevision 无效")
		}
		if err := prepareTheaterDesign(ctx, actorID, command.WorldID, command.ChannelID, plan); err != nil {
			return nil, err
		}
	}
	if command.Type == TheaterMutationRoomDialoguePatch || command.Type == TheaterMutationRoomDialoguePositionSet {
		if command.ChannelID != "" {
			return nil, theaterPayloadError("对话框控制器仅支持世界房间")
		}
		if command.Type == TheaterMutationRoomDialoguePatch && !IsWorldAdmin(command.WorldID, actorID) {
			return nil, newTheaterError(TheaterErrorPermissionDenied, "只有世界管理员可以设置对话框控制器", 403, nil)
		}
		if command.Type == TheaterMutationRoomDialoguePositionSet && !canMoveDialoguePortrait(command.WorldID, actorID) {
			return nil, newTheaterError(TheaterErrorPermissionDenied, "没有立绘位置调整权限", 403, nil)
		}
		// Resolve permission scope before entering the write transaction. The
		// existing channel resolver uses the shared pool (SQLite may have one connection).
		allowed, scopeErr := ChannelIdListByWorld(actorID, command.WorldID, false)
		if scopeErr != nil {
			return nil, scopeErr
		}
		switch payload := decoded.(type) {
		case *theaterDialoguePatch:
			payload.allowedChannels = allowed
		case *theaterDialoguePositionSet:
			payload.allowedChannels = allowed
		}
	}
	if payload, ok := decoded.(*theaterCharacterBindPayload); ok {
		// Shared permission resolvers must run before the write transaction:
		// SQLite deployments may have only one connection in their pool.
		payload.ownerAuthorized = payload.OwnerUserID == actorID || IsWorldAdmin(command.WorldID, actorID) || pm.CanWithSystemRole(actorID, pm.PermModAdmin)
		if !payload.ownerAuthorized {
			return nil, newTheaterError(TheaterErrorPermissionDenied, "不能绑定他人角色", 403, nil)
		}
		if payload.InputChannelID != "" && !CanReadChannelByUserId(actorID, payload.InputChannelID) {
			return nil, newTheaterError(TheaterErrorPermissionDenied, "无法访问角色频道", 403, nil)
		}
	}
	payloadHash := theaterJSONHash(normalizedPayload)
	var room *model.TheaterRoomModel
	if command.Type == TheaterMutationDesignApply {
		room, err = model.TheaterRoomFindByScope(command.WorldID, command.ChannelID)
	} else {
		room, err = model.TheaterRoomCreateIfMissing(command.WorldID, command.ChannelID, actorID)
	}
	if err != nil {
		return nil, err
	}
	missingRoom := room == nil
	if missingRoom {
		room = emptyTheaterDesignRoom(actorID, command.WorldID, command.ChannelID)
	}
	if plan, ok := decoded.(*TheaterDesignPlan); ok {
		var existing *model.TheaterMutationModel
		if !missingRoom {
			existing, err = model.TheaterMutationFindByID(room.ID, command.MutationID)
			if err != nil {
				return nil, err
			}
		}
		if existing != nil {
			if existing.ActorUserID != actorID || existing.Type != command.Type || existing.PayloadHash != payloadHash || (meta.Source == "mcp" && (existing.RequestSource != "mcp" || existing.SessionID != meta.SessionID)) {
				return nil, newTheaterError(TheaterErrorMutationIDReused, "mutationId 已用于不同请求", 409, nil)
			}
		} else if err := validateTheaterDesignInputs(plan, command.WorldID, command.ChannelID); err != nil {
			return nil, err
		}
	}
	if command.Type == TheaterMutationRoomConstructionSet && !IsWorldAdmin(command.WorldID, actorID) {
		return nil, newTheaterError(TheaterErrorPermissionDenied, "只有世界管理员可以设置施工模式", 403, nil)
	}
	if command.Type == TheaterMutationSceneApply && room.ConstructionSceneID != "" && !IsWorldAdmin(command.WorldID, actorID) {
		return nil, newTheaterError(TheaterErrorPermissionDenied, "施工模式期间只有世界管理员可以切换场景", 403, nil)
	}

	var result *TheaterMutationResult
	var musicScene TheaterSceneSnapshot
	var outcomeErr error
	createdMutation := false
	err = model.GetDB().Transaction(func(tx *gorm.DB) error {
		// A concurrent first apply may have created the scope after preflight.
		// Resolve its room before the idempotency lookup, including initial plans.
		if missingRoom {
			var discovered model.TheaterRoomModel
			if err := tx.Where("world_id = ? AND channel_id = ?", command.WorldID, command.ChannelID).Limit(1).Find(&discovered).Error; err != nil {
				return err
			}
			if discovered.ID != "" {
				room = &discovered
				missingRoom = false
			}
		}
		var existing model.TheaterMutationModel
		findErr := tx.Where("room_id = ? AND mutation_id = ?", room.ID, command.MutationID).Limit(1).Find(&existing).Error
		if findErr != nil {
			return findErr
		}
		if existing.ID != "" {
			if existing.ActorUserID != actorID || existing.Type != command.Type || existing.PayloadHash != payloadHash || (meta.Source == "mcp" && (existing.RequestSource != "mcp" || existing.SessionID != meta.SessionID)) {
				outcomeErr = newTheaterError(TheaterErrorMutationIDReused, "mutationId 已用于不同请求", 409, nil)
				return nil
			}
			if existing.Status == "rejected" {
				outcomeErr = theaterErrorFromRejectedMutation(existing)
				return nil
			}
			if err := json.Unmarshal([]byte(existing.ResultJSON), &result); err != nil {
				return err
			}
			result.Idempotent = true
			return nil
		}

		var current model.TheaterRoomModel
		if missingRoom {
			if err := tx.Where("world_id = ? AND channel_id = ?", command.WorldID, command.ChannelID).Limit(1).Find(&current).Error; err != nil {
				return err
			}
			if current.ID == "" {
				current = *room
			}
		} else {
			if err := tx.Where("id = ?", room.ID).First(&current).Error; err != nil {
				return err
			}
		}
		if publishedOnly {
			payload := decoded.(*theaterSceneApplyPayload)
			scene, loadErr := loadTheaterScene(tx, current.ID, payload.SceneID)
			if loadErr != nil || !scene.Published || payload.Transition != nil || current.ConstructionSceneID != "" {
				return newTheaterError(TheaterErrorPermissionDenied, "成员只能切换已发布场景", 403, nil)
			}
		}
		if current.Revision != command.ExpectedRevision {
			if command.Type == TheaterMutationDesignApply {
				return theaterDesignRevisionConflict(command.ExpectedRevision, current.Revision)
			}
			outcomeErr = newTheaterError(TheaterErrorRevisionConflict, "Theater revision 冲突", 409, map[string]any{"expectedRevision": command.ExpectedRevision, "currentRevision": current.Revision})
			if err := persistRejectedTheaterMutation(tx, &current, actorID, command, normalizedPayload, payloadHash, meta, outcomeErr.(*TheaterError)); err != nil {
				return err
			}
			createdMutation = true
			return nil
		}
		var planned *theaterDesignPlanned
		if plan, ok := decoded.(*TheaterDesignPlan); ok {
			planned, err = planTheaterDesign(tx, &current, plan)
			if err != nil {
				return err
			}
		}
		if current.ID == "" {
			if err := tx.Create(&current).Error; err != nil {
				return err
			}
		}
		room = &current
		if delegatedObjectEdit {
			switch payload := decoded.(type) {
			case *theaterObjectUpdatePayload:
				if err := validateDelegatedTheaterObjectUpdate(tx, current.ID, payload); err != nil {
					return err
				}
			case *theaterObjectBatchUpdatePayload:
				for index := range payload.Updates {
					if err := validateDelegatedTheaterObjectUpdate(tx, current.ID, &payload.Updates[index]); err != nil {
						return err
					}
				}
			}
		}
		nextRevision := current.Revision + 1
		cas := tx.Model(&model.TheaterRoomModel{}).Where("id = ? AND revision = ?", current.ID, current.Revision).
			Updates(map[string]any{"revision": nextRevision, "updated_by": actorID, "updated_at": time.Now()})
		if cas.Error != nil {
			return cas.Error
		}
		if cas.RowsAffected != 1 {
			return errTheaterConcurrentCAS
		}
		current.Revision = nextRevision
		current.UpdatedBy = actorID
		actionVisibilityBatch := authorization == theaterMutationAuthorizationAction && command.Type == TheaterMutationObjectBatchUpdate
		resultPayload := normalizedPayload
		if planned != nil {
			for _, step := range planned.commands {
				if err := applyDecodedTheaterMutation(tx, &current, actorID, step.kind, step.decoded); err != nil {
					return theaterDesignStepError(step.stepIndex, step.stepKind, err)
				}
			}
			planned.summary.Revision = nextRevision
			resultPayload, err = json.Marshal(planned.summary)
			if err != nil {
				return err
			}
		} else {
			if err := applyDecodedTheaterMutationWithDelegatedObjectEdit(tx, &current, actorID, command.Type, decoded, delegatedObjectEdit, actionVisibilityBatch); err != nil {
				return err
			}
		}
		if command.Type == TheaterMutationObjectToggle {
			normalizedPayload, err = json.Marshal(decoded)
			if err != nil {
				return err
			}
			resultPayload = normalizedPayload
		}
		switch payload := decoded.(type) {
		case *theaterSceneDuplicatePayload:
			resultPayload, err = json.Marshal(payload.result)
		case *theaterObjectDuplicatePayload:
			resultPayload, err = json.Marshal(payload.result)
		}
		if err != nil {
			return err
		}
		if err := recalculateTheaterResourceReferences(tx, current.ID); err != nil {
			return err
		}
		snapshot, checksum, err := buildTheaterSnapshot(tx, &current, true)
		if err != nil {
			return err
		}
		result = &TheaterMutationResult{MutationID: command.MutationID, RevisionBefore: command.ExpectedRevision, Revision: nextRevision, Type: command.Type, Payload: resultPayload, Checksum: checksum}
		if memberSwitch {
			musicScene = snapshot.Scenes[current.ActiveSceneID]
		}
		resultJSON, err := json.Marshal(result)
		if err != nil {
			return err
		}
		revisionAfter := nextRevision
		mutation := model.TheaterMutationModel{
			RoomID: current.ID, WorldID: command.WorldID, ChannelID: command.ChannelID, MutationID: command.MutationID,
			ActorUserID: actorID, ExpectedRevision: command.ExpectedRevision, RevisionBefore: command.ExpectedRevision, RevisionAfter: &revisionAfter,
			Type: command.Type, PayloadJSON: string(normalizedPayload), PayloadHash: payloadHash, ResultJSON: string(resultJSON), Status: "applied",
			RequestSource: normalizedRequestSource(meta.Source), RequestID: meta.RequestID, SessionID: meta.SessionID,
		}
		if err := tx.Create(&mutation).Error; err != nil {
			return err
		}
		createdMutation = true
		if err := createTheaterAudit(tx, &current, actorID, meta, command.MutationID, command.Type, "applied", "", "", command.ExpectedRevision, &revisionAfter, normalizedPayload); err != nil {
			return err
		}
		if err := tx.Model(&model.TheaterRoomModel{}).Where("id = ?", current.ID).Updates(map[string]any{"state_hash": checksum}).Error; err != nil {
			return err
		}
		if nextRevision%100 == 0 {
			snapshotJSON, err := json.Marshal(snapshot)
			if err == nil {
				item := &model.TheaterSnapshotModel{RoomID: current.ID, Revision: nextRevision, SchemaVersion: current.SchemaVersion, SnapshotJSON: string(snapshotJSON), SnapshotHash: checksum, SnapshotBytes: int64(len(snapshotJSON)), Kind: "automatic", CreatedBy: actorID}
				if err := tx.Create(item).Error; err != nil {
					return err
				}
				if err := createTheaterResourceHolds(tx, item, nil); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil && command.Type == TheaterMutationDesignApply {
		// A losing CAS/unique-key transaction has already rolled back. Return a
		// concurrently committed matching request without replaying or rebasing.
		fresh, findErr := model.TheaterRoomFindByScope(command.WorldID, command.ChannelID)
		if findErr == nil && fresh != nil {
			existing, findErr := model.TheaterMutationFindByID(fresh.ID, command.MutationID)
			if findErr == nil && existing != nil && existing.Status == "applied" {
				if existing.ActorUserID != actorID || existing.Type != command.Type || existing.PayloadHash != payloadHash || (meta.Source == "mcp" && (existing.RequestSource != "mcp" || existing.SessionID != meta.SessionID)) {
					return nil, newTheaterError(TheaterErrorMutationIDReused, "mutationId 已用于不同请求", 409, nil)
				}
				var committed TheaterMutationResult
				if json.Unmarshal([]byte(existing.ResultJSON), &committed) == nil {
					committed.Idempotent = true
					return &committed, nil
				}
			}
		}
	}
	if errors.Is(err, errTheaterConcurrentCAS) {
		fresh, findErr := model.TheaterRoomFindByScope(command.WorldID, command.ChannelID)
		if findErr != nil {
			return nil, findErr
		}
		currentRevision := int64(0)
		if fresh != nil {
			currentRevision = fresh.Revision
		}
		conflict := newTheaterError(TheaterErrorRevisionConflict, "Theater revision 冲突", 409, map[string]any{"expectedRevision": command.ExpectedRevision, "currentRevision": currentRevision})
		if command.Type == TheaterMutationDesignApply {
			return nil, conflict
		}
		RecordTheaterMetric("theater_revision_conflict_total", nil, 1)
		RecordTheaterMetric("theater_mutation_total", map[string]string{"type": command.Type, "outcome": "rejected"}, 1)
		persistErr := model.GetDB().Transaction(func(tx *gorm.DB) error {
			return persistRejectedTheaterMutation(tx, fresh, actorID, command, normalizedPayload, payloadHash, meta, conflict)
		})
		if persistErr == nil && fresh != nil {
			createdMutation = true
			_ = PublishTheaterMutationNow(ctx, fresh.ID, command.MutationID)
		}
		return nil, conflict
	}
	if err != nil {
		if theaterErr, ok := err.(*TheaterError); ok {
			return nil, theaterErr
		}
		return nil, err
	}
	if createdMutation {
		if outcomeErr != nil {
			_ = PublishTheaterMutationNow(ctx, room.ID, command.MutationID)
		} else {
			EnqueueTheaterMutationForRoom(room.WorldID, room.ChannelID, command.MutationID)
		}
	}
	if outcomeErr != nil {
		RecordTheaterMetric("theater_mutation_total", map[string]string{"type": command.Type, "outcome": "rejected"}, 1)
		return nil, outcomeErr
	}
	if createdMutation {
		RecordTheaterMetric("theater_mutation_total", map[string]string{"type": command.Type, "outcome": "applied"}, 1)
		if memberSwitch {
			result.SceneMusic, err = applyMemberSceneMusic(actorID, command, musicScene, result.Revision)
			if err != nil {
				result.SceneMusicError = "场景已切换，无法应用场景音乐，请检查频道访问权限和播放状态"
			}
		}
	}
	return result, nil
}

// Members may move a screen-fixed editable object (viewportX/Y) but not toggle coordinateSpace.
// Keep in sync with delegatedObjectFields in ui/src/views/theater/sync/TheaterSyncClient.ts.
var delegatedTheaterObjectFields = map[string]bool{
	"name": true, "x": true, "y": true, "viewportX": true, "viewportY": true, "width": true, "height": true,
	"rotation": true, "scale": true, "scaleX": true, "scaleY": true, "z": true, "orderKey": true,
	"locked": true, "aspectRatioLocked": true, "content": true, "metadata": true,
}

func validateDelegatedTheaterObjectUpdate(tx *gorm.DB, roomID string, payload *theaterObjectUpdatePayload) error {
	object, err := loadTheaterObject(tx, roomID, payload.ObjectID)
	if err != nil {
		return err
	}
	if !object.Editable {
		return newTheaterError(TheaterErrorPermissionDenied, "对象未开放成员编辑", 403, map[string]any{"permission": TheaterPermissionObjectEditDelegated})
	}
	for field := range payload.Fields {
		if !delegatedTheaterObjectFields[field] {
			return newTheaterError(TheaterErrorPermissionDenied, "成员不能修改对象管理字段", 403, map[string]any{"field": field})
		}
		if (field == "locked" || field == "aspectRatioLocked") && object.Kind != "image" {
			return newTheaterError(TheaterErrorPermissionDenied, "成员只能修改图片组件锁定项", 403, map[string]any{"field": field})
		}
		if object.Locked && delegatedTheaterObjectTransformFields[field] {
			return newTheaterError(TheaterErrorPermissionDenied, "对象位置已锁定", 403, map[string]any{"field": field})
		}
	}
	if content, ok := payload.Fields["content"]; ok {
		if object.Kind == "image" {
			if err := validateDelegatedTheaterObjectJSONField(object, object.ContentJSON, content, map[string]bool{"image": true, "annotation": true}, "content"); err != nil {
				return err
			}
		}
	}
	if metadata, ok := payload.Fields["metadata"]; ok {
		if err := validateDelegatedTheaterObjectJSONField(object, object.MetadataJSON, metadata, map[string]bool{"entrance": true}, "metadata"); err != nil {
			return err
		}
	}
	return nil
}

var delegatedTheaterObjectTransformFields = map[string]bool{
	"x": true, "y": true, "viewportX": true, "viewportY": true, "width": true, "height": true, "rotation": true,
	"scale": true, "scaleX": true, "scaleY": true,
}

func validateDelegatedTheaterObjectJSONField(object *model.TheaterObjectModel, raw string, value any, allowedKeys map[string]bool, field string) error {
	if object.Kind != "image" {
		return newTheaterError(TheaterErrorPermissionDenied, "成员只能修改图片组件"+field, 403, map[string]any{"field": field})
	}
	before := map[string]any{}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &before); err != nil {
			return err
		}
	}
	after, ok := value.(map[string]any)
	if !ok {
		return theaterPayloadError("object " + field + " 无效")
	}
	beforeRest := make(map[string]any, len(before))
	beforeAllowed := make(map[string]any, len(allowedKeys))
	for key, item := range before {
		if allowedKeys[key] {
			beforeAllowed[key] = item
		} else {
			beforeRest[key] = item
		}
	}
	afterRest := make(map[string]any, len(after))
	afterAllowed := make(map[string]any, len(allowedKeys))
	for key, item := range after {
		if allowedKeys[key] {
			afterAllowed[key] = item
		} else {
			afterRest[key] = item
		}
	}
	if !reflect.DeepEqual(beforeRest, afterRest) {
		return newTheaterError(TheaterErrorPermissionDenied, "成员不能修改图片组件"+field+"的其他字段", 403, map[string]any{"field": field})
	}
	if reflect.DeepEqual(beforeAllowed, afterAllowed) {
		return newTheaterError(TheaterErrorPermissionDenied, "成员未修改允许字段", 403, map[string]any{"field": field})
	}
	return nil
}

var errTheaterConcurrentCAS = errors.New("theater revision CAS conflict")

func normalizedRequestSource(value string) string {
	switch value {
	case "http", "websocket", "bridge", "admin", "mcp":
		return value
	default:
		return "http"
	}
}

func theaterErrorFromRejectedMutation(mutation model.TheaterMutationModel) *TheaterError {
	status := 400
	if mutation.RejectCode == TheaterErrorRevisionConflict || mutation.RejectCode == TheaterErrorMutationIDReused {
		status = 409
	}
	return newTheaterError(mutation.RejectCode, mutation.RejectReason, status, map[string]any{"currentRevision": mutation.RevisionBefore})
}

func persistRejectedTheaterMutation(tx *gorm.DB, room *model.TheaterRoomModel, actorID string, command TheaterMutationCommand, payload json.RawMessage, payloadHash string, meta TheaterRequestMeta, theaterErr *TheaterError) error {
	if room == nil {
		return nil
	}
	resultJSON, _ := json.Marshal(map[string]any{"ok": false, "error": theaterErr})
	mutation := model.TheaterMutationModel{
		RoomID: room.ID, WorldID: command.WorldID, ChannelID: command.ChannelID, MutationID: command.MutationID,
		ActorUserID: actorID, ExpectedRevision: command.ExpectedRevision, RevisionBefore: room.Revision, Type: command.Type,
		PayloadJSON: string(payload), PayloadHash: payloadHash, ResultJSON: string(resultJSON), Status: "rejected", RejectCode: theaterErr.Code, RejectReason: theaterErr.Message,
		RequestSource: normalizedRequestSource(meta.Source), RequestID: meta.RequestID, SessionID: meta.SessionID,
	}
	if err := tx.Create(&mutation).Error; err != nil {
		return err
	}
	return createTheaterAudit(tx, room, actorID, meta, command.MutationID, command.Type, "rejected", theaterErr.Code, theaterErr.Message, room.Revision, nil, payload)
}

func createTheaterAudit(tx *gorm.DB, room *model.TheaterRoomModel, actorID string, meta TheaterRequestMeta, mutationID, mutationType, outcome, reasonCode, reasonMessage string, revisionBefore int64, revisionAfter *int64, payload json.RawMessage) error {
	remoteHash := sha256.Sum256([]byte(meta.RemoteIP))
	userAgentHash := sha256.Sum256([]byte(meta.UserAgent))
	summary := map[string]any{"payloadBytes": len(payload), "payloadHash": theaterJSONHash(payload)}
	summaryJSON, _ := json.Marshal(summary)
	return tx.Create(&model.TheaterAuditLogModel{
		RoomID: room.ID, WorldID: room.WorldID, ChannelID: room.ChannelID, ActorUserID: actorID, ActorNameSnapshot: meta.ActorName,
		MutationID: mutationID, RevisionBefore: revisionBefore, RevisionAfter: revisionAfter, MutationType: mutationType, Outcome: outcome,
		ReasonCode: reasonCode, ReasonMessage: reasonMessage, RequestSource: normalizedRequestSource(meta.Source), RequestID: meta.RequestID, SessionID: meta.SessionID,
		RemoteIPHash: hex.EncodeToString(remoteHash[:]), UserAgentHash: hex.EncodeToString(userAgentHash[:]), SummaryJSON: string(summaryJSON),
	}).Error
}

func applyDecodedTheaterMutation(tx *gorm.DB, room *model.TheaterRoomModel, actorID, mutationType string, decoded any) error {
	return applyDecodedTheaterMutationWithDelegatedObjectEdit(tx, room, actorID, mutationType, decoded, false, false)
}

func applyDecodedTheaterMutationWithDelegatedObjectEdit(tx *gorm.DB, room *model.TheaterRoomModel, actorID, mutationType string, decoded any, delegatedObjectEdit, actionVisibilityBatch bool) error {
	switch payload := decoded.(type) {
	case *theaterSceneDuplicatePayload:
		return applyTheaterSceneDuplicate(tx, room, actorID, payload)
	case *theaterObjectDuplicatePayload:
		return applyTheaterObjectDuplicate(tx, room, actorID, payload)
	case *theaterDialoguePatch:
		return applyDialoguePatch(tx, room, actorID, payload)
	case *theaterDialoguePositionSet:
		return applyDialoguePosition(tx, room, actorID, payload)
	case *theaterSceneCreatePayload:
		return applyTheaterSceneCreate(tx, room, actorID, payload)
	case *theaterSceneUpdatePayload:
		return applyTheaterSceneUpdate(tx, room, actorID, payload)
	case *theaterSceneReorderPayload:
		return applyTheaterSceneReorder(tx, room, actorID, payload)
	case *theaterSceneDeletePayload:
		return applyTheaterSceneDelete(tx, room, payload)
	case *theaterSceneApplyPayload:
		return applyTheaterSceneApply(tx, room, payload)
	case *theaterSceneFoldersUpdatePayload:
		return applyTheaterSceneFoldersUpdate(tx, room, actorID, payload)
	case *theaterRoomConstructionSetPayload:
		return applyTheaterRoomConstructionSet(tx, room, payload)
	case *theaterObjectCreatePayload:
		return applyTheaterObjectCreate(tx, room, actorID, payload)
	case *theaterObjectUpdatePayload:
		if err := validateTheaterDBReparentTransitions(tx, room.ID, []theaterObjectUpdatePayload{*payload}); err != nil {
			return err
		}
		if err := applyTheaterObjectUpdateWithDelegatedObjectEdit(tx, room, actorID, payload, delegatedObjectEdit); err != nil {
			return err
		}
		if theaterObjectFieldsChangeCoordinateTree(payload.Fields) {
			if err := normalizeTheaterObjectTreeCoordinateSpaces(tx, room.ID, payload.ObjectID); err != nil {
				return err
			}
		}
		if _, scopeChanged := payload.Fields["sceneId"]; scopeChanged {
			return nil
		}
		return validateTheaterObjectHierarchy(tx, room.ID)
	case *theaterObjectBatchUpdatePayload:
		if err := validateTheaterDBReparentTransitions(tx, room.ID, payload.Updates); err != nil {
			return err
		}
		scopeChanged := false
		coordinateTreeObjectIDs := []string{}
		for i := range payload.Updates {
			if _, ok := payload.Updates[i].Fields["sceneId"]; ok {
				scopeChanged = true
			}
			if err := applyTheaterObjectUpdateWithDelegatedObjectEdit(tx, room, actorID, &payload.Updates[i], delegatedObjectEdit || actionVisibilityBatch); err != nil {
				return err
			}
			if theaterObjectFieldsChangeCoordinateTree(payload.Updates[i].Fields) {
				coordinateTreeObjectIDs = append(coordinateTreeObjectIDs, payload.Updates[i].ObjectID)
			}
		}
		if len(coordinateTreeObjectIDs) > 0 {
			if err := normalizeTheaterObjectTreeCoordinateSpaces(tx, room.ID, coordinateTreeObjectIDs...); err != nil {
				return err
			}
		}
		if scopeChanged {
			return nil
		}
		return validateTheaterObjectHierarchy(tx, room.ID)
	case *theaterObjectDeletePayload:
		if err := applyTheaterObjectDelete(tx, room, payload); err != nil {
			return err
		}
		return validateTheaterObjectHierarchy(tx, room.ID)
	case *theaterObjectTogglePayload:
		return applyTheaterObjectToggle(tx, room, payload)
	case *theaterCharacterBindPayload:
		if err := applyTheaterCharacterBind(tx, room, actorID, payload); err != nil {
			return err
		}
		return normalizeTheaterObjectTreeCoordinateSpaces(tx, room.ID, payload.Object.ID)
	case *theaterResourceReferencePayload:
		return applyTheaterResourceReference(tx, room, mutationType == TheaterMutationResourceAttach, payload)
	default:
		return newTheaterError(TheaterErrorMutationTypeUnsupported, "mutation 未实现", 400, nil)
	}
}

func applyTheaterSceneCreate(tx *gorm.DB, room *model.TheaterRoomModel, actorID string, payload *theaterSceneCreatePayload) error {
	if err := validateTheaterSceneFolderReference(room, payload.FolderID); err != nil {
		return err
	}
	var count int64
	if err := tx.Model(&model.TheaterSceneModel{}).Where("room_id = ?", room.ID).Count(&count).Error; err != nil {
		return err
	}
	if count >= theaterMaxScenes {
		return newTheaterError(TheaterErrorLimitExceeded, "场景数量超限", 409, map[string]any{"limit": theaterMaxScenes})
	}
	var existing int64
	if err := tx.Model(&model.TheaterSceneModel{}).Where("id = ?", payload.SceneID).Count(&existing).Error; err != nil {
		return err
	}
	if existing > 0 {
		return theaterPayloadError("sceneId 已存在")
	}
	state, _ := json.Marshal(payload.State)
	scene := model.TheaterSceneModel{StringPKBaseModel: model.StringPKBaseModel{ID: payload.SceneID}, RoomID: room.ID, Name: strings.TrimSpace(payload.Name), SwitchText: payload.SwitchText, SortOrder: payload.Order, FolderID: strings.TrimSpace(payload.FolderID), StateJSON: string(state), SchemaVersion: model.TheaterSchemaVersion, CreatedBy: actorID, UpdatedBy: actorID}
	if err := tx.Create(&scene).Error; err != nil {
		return err
	}
	if room.ActiveSceneID == "" {
		room.ActiveSceneID = scene.ID
		return tx.Model(&model.TheaterRoomModel{}).Where("id = ?", room.ID).Update("active_scene_id", scene.ID).Error
	}
	return nil
}

func loadTheaterScene(tx *gorm.DB, roomID, sceneID string) (*model.TheaterSceneModel, error) {
	var scene model.TheaterSceneModel
	if err := tx.Where("room_id = ? AND id = ?", roomID, sceneID).Limit(1).Find(&scene).Error; err != nil {
		return nil, err
	}
	if scene.ID == "" {
		return nil, newTheaterError(TheaterErrorNotFound, "场景不存在", 404, nil)
	}
	return &scene, nil
}

func applyTheaterSceneUpdate(tx *gorm.DB, room *model.TheaterRoomModel, actorID string, payload *theaterSceneUpdatePayload) error {
	scene, err := loadTheaterScene(tx, room.ID, payload.SceneID)
	if err != nil {
		return err
	}
	if folderID, present := payload.Fields["folderId"]; present {
		if err := validateTheaterSceneFolderReference(room, fmt.Sprint(folderID)); err != nil {
			return err
		}
	}
	if scene.Locked && !pm.CanWithSystemRole(actorID, pm.PermModAdmin) && !IsWorldAdmin(room.WorldID, actorID) {
		for key := range payload.Fields {
			if key != "folderId" {
				return newTheaterError(TheaterErrorPermissionDenied, "场景已锁定", 403, nil)
			}
		}
	}
	updates := map[string]any{"updated_by": actorID, "updated_at": time.Now()}
	for key, value := range payload.Fields {
		switch key {
		case "name":
			updates["name"] = strings.TrimSpace(fmt.Sprint(value))
		case "switchText":
			updates["switch_text"] = fmt.Sprint(value)
		case "order":
			updates["sort_order"] = jsonNumberInt64(value)
		case "locked":
			updates["locked"] = value
		case "published":
			updates["published"] = value
		case "folderId":
			updates["folder_id"] = strings.TrimSpace(fmt.Sprint(value))
		case "state":
			raw, _ := json.Marshal(value)
			updates["state_json"] = string(raw)
		}
	}
	return tx.Model(scene).Updates(updates).Error
}

func validateTheaterSceneFolderReference(room *model.TheaterRoomModel, folderID string) error {
	folderID = strings.TrimSpace(folderID)
	if folderID == "" {
		return nil
	}
	for _, folder := range sceneFoldersFromStateJSON(room.StateJSON) {
		if folder.ID == folderID {
			return nil
		}
	}
	return theaterPayloadError("folderId 不存在")
}

func applyTheaterSceneFoldersUpdate(tx *gorm.DB, room *model.TheaterRoomModel, actorID string, payload *theaterSceneFoldersUpdatePayload) error {
	var state map[string]any
	if err := json.Unmarshal([]byte(room.StateJSON), &state); err != nil || state == nil {
		state = map[string]any{}
	}
	folders := make([]map[string]string, 0, len(payload.Folders))
	valid := make(map[string]struct{}, len(payload.Folders))
	for _, folder := range payload.Folders {
		id := strings.TrimSpace(folder.ID)
		name := strings.TrimSpace(folder.Name)
		folders = append(folders, map[string]string{"id": id, "name": name})
		valid[id] = struct{}{}
	}
	state["sceneFolders"] = folders
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	room.StateJSON = string(raw)
	if err := tx.Model(&model.TheaterRoomModel{}).Where("id = ?", room.ID).Updates(map[string]any{"state_json": string(raw), "updated_by": actorID, "updated_at": time.Now()}).Error; err != nil {
		return err
	}
	// Removed folders release their scene references atomically.
	if len(valid) == 0 {
		return tx.Model(&model.TheaterSceneModel{}).Where("room_id = ?", room.ID).Update("folder_id", "").Error
	}
	return tx.Model(&model.TheaterSceneModel{}).Where("room_id = ? AND folder_id <> '' AND folder_id NOT IN ?", room.ID, keysOfStringSet(valid)).Update("folder_id", "").Error
}

func keysOfStringSet(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	return result
}

func applyTheaterSceneReorder(tx *gorm.DB, room *model.TheaterRoomModel, actorID string, payload *theaterSceneReorderPayload) error {
	var scenes []model.TheaterSceneModel
	if err := tx.Where("room_id = ?", room.ID).Find(&scenes).Error; err != nil {
		return err
	}
	if len(scenes) != len(payload.SceneIDs) {
		return theaterPayloadError("sceneIds 必须包含当前全部场景")
	}
	byID := make(map[string]*model.TheaterSceneModel, len(scenes))
	for index := range scenes {
		byID[scenes[index].ID] = &scenes[index]
	}
	for _, sceneID := range payload.SceneIDs {
		scene := byID[sceneID]
		if scene == nil {
			return theaterPayloadError("sceneIds 包含未知场景")
		}
		if scene.Locked && !pm.CanWithSystemRole(actorID, pm.PermModAdmin) && !IsWorldAdmin(room.WorldID, actorID) {
			return newTheaterError(TheaterErrorPermissionDenied, "场景已锁定", 403, nil)
		}
	}
	for order, sceneID := range payload.SceneIDs {
		if err := tx.Model(byID[sceneID]).Updates(map[string]any{
			"sort_order": order,
			"updated_by": actorID,
			"updated_at": time.Now(),
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

func applyTheaterSceneDelete(tx *gorm.DB, room *model.TheaterRoomModel, payload *theaterSceneDeletePayload) error {
	if _, err := loadTheaterScene(tx, room.ID, payload.SceneID); err != nil {
		return err
	}
	var count int64
	if err := tx.Model(&model.TheaterSceneModel{}).Where("room_id = ?", room.ID).Count(&count).Error; err != nil {
		return err
	}
	if count <= 1 {
		return theaterPayloadError("至少保留一个场景")
	}
	if room.ActiveSceneID == payload.SceneID {
		if payload.FallbackSceneID == "" || payload.FallbackSceneID == payload.SceneID {
			return theaterPayloadError("删除当前场景必须指定 fallbackSceneId")
		}
		if _, err := loadTheaterScene(tx, room.ID, payload.FallbackSceneID); err != nil {
			return err
		}
		room.ActiveSceneID = payload.FallbackSceneID
		if err := tx.Model(&model.TheaterRoomModel{}).Where("id = ?", room.ID).Update("active_scene_id", payload.FallbackSceneID).Error; err != nil {
			return err
		}
	}
	if room.ConstructionSceneID == payload.SceneID {
		room.ConstructionSceneID = ""
		if err := tx.Model(&model.TheaterRoomModel{}).Where("id = ?", room.ID).Update("construction_scene_id", "").Error; err != nil {
			return err
		}
	}
	objectIDs := tx.Model(&model.TheaterObjectModel{}).Select("id").Where("room_id = ? AND scene_id = ?", room.ID, payload.SceneID)
	if err := tx.Unscoped().Where("room_id = ? AND domain = ? AND target_id IN (?)", room.ID, TheaterPanelDomainEffect, objectIDs).Delete(&model.TheaterPanelItemModel{}).Error; err != nil {
		return err
	}
	if err := tx.Unscoped().Where("room_id = ? AND scene_id = ?", room.ID, payload.SceneID).Delete(&model.TheaterObjectModel{}).Error; err != nil {
		return err
	}
	return tx.Unscoped().Where("room_id = ? AND id = ?", room.ID, payload.SceneID).Delete(&model.TheaterSceneModel{}).Error
}

func applyTheaterSceneApply(tx *gorm.DB, room *model.TheaterRoomModel, payload *theaterSceneApplyPayload) error {
	if _, err := loadTheaterScene(tx, room.ID, payload.SceneID); err != nil {
		return err
	}
	room.ActiveSceneID = payload.SceneID
	return tx.Model(&model.TheaterRoomModel{}).Where("id = ?", room.ID).Update("active_scene_id", payload.SceneID).Error
}

func applyTheaterRoomConstructionSet(tx *gorm.DB, room *model.TheaterRoomModel, payload *theaterRoomConstructionSetPayload) error {
	sceneID := ""
	if payload.SceneID != nil {
		sceneID = strings.TrimSpace(*payload.SceneID)
	}
	if sceneID != "" {
		if _, err := loadTheaterScene(tx, room.ID, sceneID); err != nil {
			return err
		}
	}
	room.ConstructionSceneID = sceneID
	return tx.Model(&model.TheaterRoomModel{}).Where("id = ?", room.ID).Update("construction_scene_id", sceneID).Error
}

func theaterObjectFieldsChangeCoordinateTree(fields map[string]any) bool {
	_, parentChanged := fields["parentId"]
	_, spaceChanged := fields["coordinateSpace"]
	return parentChanged || spaceChanged
}

func applyTheaterObjectCreate(tx *gorm.DB, room *model.TheaterRoomModel, actorID string, payload *theaterObjectCreatePayload) error {
	if err := createTheaterObject(tx, room, actorID, payload.SceneID, &payload.Object); err != nil {
		return err
	}
	return normalizeTheaterObjectTreeCoordinateSpaces(tx, room.ID, payload.Object.ID)
}

func checkStageTextResources(tx *gorm.DB, room *model.TheaterRoomModel, raw json.RawMessage) error {
	if theaterEffectContentKind(raw) != "text" {
		return nil
	}
	var obj struct {
		Effect struct{ Text json.RawMessage }
	}
	if json.Unmarshal(raw, &obj) != nil {
		return theaterPayloadError("effect.text 无效")
	}
	images, valid := parseTextEffectImages(obj.Effect.Text, true)
	if !valid {
		return theaterPayloadError("effect.text 无效")
	}
	ids := map[string]struct{}{}
	for _, image := range images {
		base := "/api/v1/worlds/" + room.WorldID
		if room.ChannelID != "" {
			base += "/channels/" + room.ChannelID
		}
		if image.URL != base+"/theater/resources/"+image.ResourceID+"/content" {
			return theaterPayloadError("文字图片不属于当前房间")
		}
		ids[image.ResourceID] = struct{}{}
	}
	if len(ids) == 0 {
		return nil
	}
	var count int64
	if err := tx.Model(&model.TheaterResourceModel{}).Where("room_id = ? AND id IN ? AND mime_type LIKE ?", room.ID, keysOfStringSet(ids), "image/%").
		Where("status = ? OR (status = ? AND cleanup_reason = ?)", "ready", "deleting", theaterResourceCleanupOrphan).Count(&count).Error; err != nil {
		return err
	}
	if count != int64(len(ids)) {
		return theaterPayloadError("文字图片不存在或尚未就绪")
	}
	return nil
}

func createTheaterObject(tx *gorm.DB, room *model.TheaterRoomModel, actorID string, sceneID *string, input *theaterObjectInput) error {
	if input.Kind == "effect" {
		if err := checkStageTextResources(tx, room, input.Content); err != nil {
			return err
		}
	}
	var total int64
	if err := tx.Model(&model.TheaterObjectModel{}).Where("room_id = ?", room.ID).Count(&total).Error; err != nil {
		return err
	}
	if total >= theaterMaxObjects {
		return newTheaterError(TheaterErrorLimitExceeded, "对象数量超限", 409, map[string]any{"limit": theaterMaxObjects})
	}
	sceneValue := ""
	if sceneID != nil && strings.TrimSpace(*sceneID) != "" {
		sceneValue = strings.TrimSpace(*sceneID)
		if _, err := loadTheaterScene(tx, room.ID, sceneValue); err != nil {
			return err
		}
		var sceneCount int64
		if err := tx.Model(&model.TheaterObjectModel{}).Where("room_id = ? AND scene_id = ?", room.ID, sceneValue).Count(&sceneCount).Error; err != nil {
			return err
		}
		if sceneCount >= theaterMaxSceneObjects {
			return newTheaterError(TheaterErrorLimitExceeded, "场景对象数量超限", 409, map[string]any{"limit": theaterMaxSceneObjects})
		}
	}
	if input.ParentID != nil && *input.ParentID != "" {
		parent, err := loadTheaterObject(tx, room.ID, *input.ParentID)
		if err != nil {
			return err
		}
		if parent.SceneID != sceneValue {
			return theaterPayloadError("parent 必须与对象处于同一范围")
		}
		if parent.Kind != "group" {
			return theaterPayloadError("parent 必须是组")
		}
		input.CoordinateSpace = normalizedTheaterObjectCoordinateSpace(parent.CoordinateSpace)
	}
	if err := validateTheaterObjectCoordinateSpace(input.Kind, input.CoordinateSpace, input.CoordinateSpace != ""); err != nil {
		return err
	}
	object := theaterObjectModelFromInput(room, actorID, sceneValue, input)
	// Preserve valid zero values before GORM replaces them with column defaults on Create.
	zeroValues := map[string]any{}
	if !object.Visible {
		zeroValues["visible"] = false
	}
	if !object.AspectRatioLocked {
		zeroValues["aspect_ratio_locked"] = false
	}
	if object.ViewportX == 0 {
		zeroValues["viewport_x"] = 0
	}
	if object.ViewportY == 0 {
		zeroValues["viewport_y"] = 0
	}
	if err := tx.Select("*").Create(&object).Error; err != nil {
		return err
	}
	if len(zeroValues) > 0 {
		return tx.Model(&model.TheaterObjectModel{}).Where("room_id = ? AND id = ?", room.ID, object.ID).UpdateColumns(zeroValues).Error
	}
	return nil
}

func theaterObjectModelFromInput(room *model.TheaterRoomModel, actorID, sceneValue string, input *theaterObjectInput) model.TheaterObjectModel {
	if input.Kind == "group" {
		input.Interactive = false
		input.Editable = false
		input.Actions = json.RawMessage(`[]`)
	}
	visible := true
	if input.Visible != nil {
		visible = *input.Visible
	}
	scale := 1.0
	if input.Scale != nil {
		scale = *input.Scale
	}
	scaleX := scale
	if input.ScaleX != nil {
		scaleX = *input.ScaleX
	}
	scaleY := scale
	if input.ScaleY != nil {
		scaleY = *input.ScaleY
	}
	aspectRatioLocked := true
	if input.AspectRatioLocked != nil {
		aspectRatioLocked = *input.AspectRatioLocked
	}
	viewportX, viewportY := 0.5, 0.5
	if input.ViewportX != nil {
		viewportX = *input.ViewportX
	}
	if input.ViewportY != nil {
		viewportY = *input.ViewportY
	}
	object := model.TheaterObjectModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: input.ID}, RoomID: room.ID, SceneID: sceneValue, ParentID: derefString(input.ParentID), Kind: input.Kind, Name: input.Name,
		X: input.X, Y: input.Y, Width: input.Width, Height: input.Height, Rotation: input.Rotation, Scale: scaleX, ScaleX: scaleX, ScaleY: scaleY, Z: input.Z, OrderKey: input.OrderKey,
		CoordinateSpace: normalizedTheaterObjectCoordinateSpace(input.CoordinateSpace), ViewportX: viewportX, ViewportY: viewportY,
		Visible: visible, Locked: input.Locked, AspectRatioLocked: aspectRatioLocked, Interactive: input.Interactive, Editable: input.Editable,
		OwnerUserID: derefString(input.OwnerUserID), CharacterIdentityID: derefString(input.CharacterIdentityID), ContentJSON: defaultJSON(input.Content, `{}`), ActionsJSON: defaultJSON(input.Actions, `[]`), MetadataJSON: defaultJSON(input.Metadata, `{}`),
		SchemaVersion: model.TheaterSchemaVersion, CreatedBy: actorID, UpdatedBy: actorID,
	}
	return object
}

func loadTheaterObject(tx *gorm.DB, roomID, objectID string) (*model.TheaterObjectModel, error) {
	var object model.TheaterObjectModel
	if err := tx.Where("room_id = ? AND id = ?", roomID, objectID).Limit(1).Find(&object).Error; err != nil {
		return nil, err
	}
	if object.ID == "" {
		return nil, newTheaterError(TheaterErrorNotFound, "对象不存在", 404, nil)
	}
	return &object, nil
}

func applyTheaterObjectUpdate(tx *gorm.DB, room *model.TheaterRoomModel, actorID string, payload *theaterObjectUpdatePayload) error {
	return applyTheaterObjectUpdateWithDelegatedObjectEdit(tx, room, actorID, payload, false)
}

func applyTheaterObjectUpdateWithDelegatedObjectEdit(tx *gorm.DB, room *model.TheaterRoomModel, actorID string, payload *theaterObjectUpdatePayload, delegatedObjectEdit bool) error {
	object, err := loadTheaterObject(tx, room.ID, payload.ObjectID)
	if err != nil {
		return err
	}
	if object.Locked && !delegatedObjectEdit && !IsWorldAdmin(room.WorldID, actorID) && !pm.CanWithSystemRole(actorID, pm.PermModAdmin) {
		return newTheaterError(TheaterErrorPermissionDenied, "对象已锁定", 403, nil)
	}
	if object.Kind == "group" {
		if interactive, ok := payload.Fields["interactive"].(bool); ok && interactive {
			return theaterPayloadError("组不能设置为可交互")
		}
		if editable, ok := payload.Fields["editable"].(bool); ok && editable {
			return theaterPayloadError("组不能开放成员编辑")
		}
		if actions, ok := payload.Fields["actions"].([]any); ok && len(actions) > 0 {
			return theaterPayloadError("组不能设置点击动作")
		}
	}
	if space, ok := payload.Fields["coordinateSpace"].(string); ok {
		if err := validateTheaterObjectCoordinateSpace(object.Kind, space, true); err != nil {
			return err
		}
	}
	desiredSceneID := object.SceneID
	if value, scopeChanged := payload.Fields["sceneId"]; scopeChanged {
		if object.Kind != "group" && object.Kind != "effect" {
			return theaterPayloadError("只有组或特效可以调整跨场景属性")
		}
		desiredSceneID = strings.TrimSpace(fmt.Sprint(value))
		if desiredSceneID != "" {
			if _, err := loadTheaterScene(tx, room.ID, desiredSceneID); err != nil {
				return err
			}
		}
		if object.Kind == "effect" && object.ParentID != "" {
			if _, parentUpdated := payload.Fields["parentId"]; !parentUpdated {
				return theaterPayloadError("特效调整跨场景属性时必须同时更新 parentId")
			}
		}
	}
	updates := map[string]any{"updated_by": actorID, "updated_at": time.Now()}
	columnMap := map[string]string{"parentId": "parent_id", "name": "name", "x": "x", "y": "y", "width": "width", "height": "height", "rotation": "rotation", "z": "z", "orderKey": "order_key", "coordinateSpace": "coordinate_space", "viewportX": "viewport_x", "viewportY": "viewport_y", "visible": "visible", "locked": "locked", "aspectRatioLocked": "aspect_ratio_locked", "interactive": "interactive", "editable": "editable"}
	// Explicit axes override the uniform scale, as in object.create. Map iteration
	// order must not decide the transform produced by a design update.
	if value, ok := payload.Fields["scale"]; ok {
		updates["scale"], updates["scale_x"], updates["scale_y"] = value, value, value
	}
	for key, value := range payload.Fields {
		if key == "sceneId" {
			updates["scene_id"] = desiredSceneID
			continue
		}
		if key == "scale" {
			continue
		}
		if key == "scaleX" {
			updates["scale"] = value
			updates["scale_x"] = value
			continue
		}
		if key == "scaleY" {
			updates["scale_y"] = value
			continue
		}
		if key == "parentId" {
			parentID := strings.TrimSpace(fmt.Sprint(value))
			if parentID == object.ID {
				return theaterPayloadError("parent 循环")
			}
			if parentID != "" {
				parent, err := loadTheaterObject(tx, room.ID, parentID)
				if err != nil {
					return err
				}
				if parent.SceneID != desiredSceneID || theaterObjectHasAncestor(tx, room.ID, parentID, object.ID) {
					return theaterPayloadError("parent 范围或循环无效")
				}
				if parent.Kind != "group" {
					return theaterPayloadError("parent 必须是组")
				}
			}
			if parentID != object.ParentID && parentID == "" {
				// validateTheaterDBReparentTransitions normalized the source tree before this
				// update, so the descendant's stored value is its pre-reparent effective space.
				updates["coordinate_space"] = normalizedTheaterObjectCoordinateSpace(object.CoordinateSpace)
			}
			updates["parent_id"] = parentID
			continue
		}
		if column, ok := columnMap[key]; ok {
			updates[column] = value
			continue
		}
		switch key {
		case "content":
			raw, _ := json.Marshal(value)
			if object.Kind != "effect" && theaterEffectContentHasWebConfig(raw) {
				return theaterPayloadError("web effect content 只能用于特效对象")
			}
			if object.Kind == "effect" {
				if err := validateTheaterEffectContent(raw); err != nil {
					return err
				}
				if err := checkStageTextResources(tx, room, raw); err != nil {
					return err
				}
			}
			if object.Kind == "image" {
				if err := validateTheaterImageAnnotationContent(raw); err != nil {
					return err
				}
			}
			updates["content_json"] = string(raw)
		case "actions":
			raw, _ := json.Marshal(value)
			updates["actions_json"] = string(raw)
		case "metadata":
			raw, _ := json.Marshal(value)
			updates["metadata_json"] = string(raw)
		}
	}
	_, actionsChanged := updates["actions_json"]
	_, metadataChanged := updates["metadata_json"]
	if actionsChanged || metadataChanged {
		actionsJSON, metadataJSON := object.ActionsJSON, object.MetadataJSON
		if actionsChanged {
			actionsJSON = updates["actions_json"].(string)
		}
		if metadataChanged {
			metadataJSON = updates["metadata_json"].(string)
		}
		if err := validateTheaterEmbedEventBindings(object.Kind, []byte(metadataJSON), []byte(actionsJSON)); err != nil {
			return err
		}
	}
	return tx.Model(object).Updates(updates).Error
}

func theaterObjectHasAncestor(tx *gorm.DB, roomID, startID, targetID string) bool {
	seen := map[string]bool{}
	current := startID
	for current != "" && !seen[current] {
		if current == targetID {
			return true
		}
		seen[current] = true
		var object model.TheaterObjectModel
		if err := tx.Select("id", "parent_id").Where("room_id = ? AND id = ?", roomID, current).Limit(1).Find(&object).Error; err != nil || object.ID == "" {
			return false
		}
		current = object.ParentID
	}
	return false
}

func validateTheaterObjectHierarchy(tx *gorm.DB, roomID string) error {
	var objects []model.TheaterObjectModel
	if err := tx.Select("id", "parent_id", "kind", "scene_id").Where("room_id = ?", roomID).Find(&objects).Error; err != nil {
		return err
	}
	byID := make(map[string]model.TheaterObjectModel, len(objects))
	for _, object := range objects {
		byID[object.ID] = object
	}
	for _, object := range objects {
		if object.ParentID == "" {
			continue
		}
		parent, ok := byID[object.ParentID]
		if !ok || parent.Kind != "group" || parent.SceneID != object.SceneID {
			return theaterPayloadError("组成员必须处于同一场景范围")
		}
	}
	return nil
}

func applyTheaterObjectDelete(tx *gorm.DB, room *model.TheaterRoomModel, payload *theaterObjectDeletePayload) error {
	if _, err := loadTheaterObject(tx, room.ID, payload.ObjectID); err != nil {
		return err
	}
	var children []model.TheaterObjectModel
	if err := tx.Where("room_id = ? AND parent_id = ?", room.ID, payload.ObjectID).Find(&children).Error; err != nil {
		return err
	}
	if len(children) > 0 && !payload.Cascade {
		return theaterPayloadError("对象存在子对象，必须显式 cascade")
	}
	ids := []string{payload.ObjectID}
	if payload.Cascade {
		for index := 0; index < len(ids); index++ {
			var childIDs []string
			if err := tx.Model(&model.TheaterObjectModel{}).Where("room_id = ? AND parent_id = ?", room.ID, ids[index]).Pluck("id", &childIDs).Error; err != nil {
				return err
			}
			ids = append(ids, childIDs...)
		}
	}
	if err := tx.Unscoped().Where("room_id = ? AND object_id IN ?", room.ID, ids).Delete(&model.TheaterGroupEditorStateModel{}).Error; err != nil {
		return err
	}
	if err := tx.Unscoped().Where("room_id = ? AND domain = ? AND target_id IN ?", room.ID, TheaterPanelDomainEffect, ids).Delete(&model.TheaterPanelItemModel{}).Error; err != nil {
		return err
	}
	return tx.Unscoped().Where("room_id = ? AND id IN ?", room.ID, ids).Delete(&model.TheaterObjectModel{}).Error
}

func applyTheaterObjectToggle(tx *gorm.DB, room *model.TheaterRoomModel, payload *theaterObjectTogglePayload) error {
	object, err := loadTheaterObject(tx, room.ID, payload.ObjectID)
	if err != nil {
		return err
	}
	visible := !object.Visible
	if payload.Visible != nil {
		visible = *payload.Visible
	}
	payload.Visible = &visible
	return tx.Model(object).Update("visible", visible).Error
}

func applyTheaterCharacterBind(tx *gorm.DB, room *model.TheaterRoomModel, actorID string, payload *theaterCharacterBindPayload) error {
	if err := validateTheaterCharacterBindReference(tx, room, payload); err != nil {
		return err
	}
	return createTheaterObject(tx, room, actorID, payload.SceneID, &payload.Object)
}

func validateTheaterCharacterBindReference(tx *gorm.DB, room *model.TheaterRoomModel, payload *theaterCharacterBindPayload) error {
	if !payload.ownerAuthorized {
		return newTheaterError(TheaterErrorPermissionDenied, "不能绑定他人角色", 403, nil)
	}
	identityChannelID := room.ChannelID
	if payload.InputChannelID != "" {
		if room.ChannelID != "" && payload.InputChannelID != room.ChannelID {
			return theaterPayloadError("inputChannelId 必须匹配频道 Theater")
		}
		var channel model.ChannelModel
		if err := tx.Where("id = ? AND world_id = ?", payload.InputChannelID, room.WorldID).First(&channel).Error; err != nil {
			return theaterPayloadError("inputChannelId 不属于当前世界")
		}
		identityChannelID = channel.ID
	}
	var identity model.ChannelIdentityModel
	if err := tx.Where("id = ? AND channel_id = ? AND user_id = ?", payload.IdentityID, identityChannelID, payload.OwnerUserID).Limit(1).Find(&identity).Error; err != nil {
		return err
	}
	if identity.ID == "" {
		return theaterPayloadError("identity 不属于当前频道或用户")
	}
	payload.Object.Kind = "character"
	payload.Object.CharacterIdentityID = &payload.IdentityID
	payload.Object.OwnerUserID = &payload.OwnerUserID
	return nil
}

func applyTheaterResourceReference(tx *gorm.DB, room *model.TheaterRoomModel, attach bool, payload *theaterResourceReferencePayload) error {
	var resource model.TheaterResourceModel
	if err := tx.Where("room_id = ? AND id = ?", room.ID, payload.ResourceID).Limit(1).Find(&resource).Error; err != nil {
		return err
	}
	if resource.ID == "" {
		return newTheaterError(TheaterErrorResourceNotFound, "资源不存在", 404, nil)
	}
	if attach && resource.Status != "ready" {
		return newTheaterError(TheaterErrorResourceNotReady, "资源尚未 ready", 409, nil)
	}
	ref := map[string]any{"resourceId": resource.ID, "variant": "display"}
	if len(payload.Config) > 0 {
		var config any
		_ = json.Unmarshal(payload.Config, &config)
		ref["config"] = config
	}
	switch payload.TargetType {
	case "room":
		updated, err := updateTheaterResourceSlot(room.StateJSON, payload.Slot, attach, ref, resource.ID)
		if err != nil {
			return err
		}
		room.StateJSON = updated
		return tx.Model(&model.TheaterRoomModel{}).Where("id = ?", room.ID).Update("state_json", updated).Error
	case "scene":
		scene, err := loadTheaterScene(tx, room.ID, payload.TargetID)
		if err != nil {
			return err
		}
		updated, err := updateTheaterResourceSlot(scene.StateJSON, payload.Slot, attach, ref, resource.ID)
		if err != nil {
			return err
		}
		return tx.Model(scene).Update("state_json", updated).Error
	case "object":
		object, err := loadTheaterObject(tx, room.ID, payload.TargetID)
		if err != nil {
			return err
		}
		updated, err := updateTheaterResourceSlot(object.ContentJSON, payload.Slot, attach, ref, resource.ID)
		if err != nil {
			return err
		}
		return tx.Model(object).Update("content_json", updated).Error
	}
	return theaterPayloadError("targetType 无效")
}

func updateTheaterResourceSlot(raw, slot string, attach bool, ref map[string]any, resourceID string) (string, error) {
	value := map[string]any{}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			return "", theaterPayloadError("目标 JSON 无效")
		}
	}
	resources, _ := value["resources"].(map[string]any)
	if resources == nil {
		resources = map[string]any{}
	}
	if attach {
		resources[slot] = ref
	} else {
		existing, ok := resources[slot].(map[string]any)
		if !ok || fmt.Sprint(existing["resourceId"]) != resourceID {
			return "", theaterPayloadError("资源引用不存在")
		}
		delete(resources, slot)
	}
	value["resources"] = resources
	normalized, _ := json.Marshal(value)
	return string(normalized), nil
}

func recalculateTheaterResourceReferences(tx *gorm.DB, roomID string) error {
	var room model.TheaterRoomModel
	if err := tx.Where("id = ?", roomID).First(&room).Error; err != nil {
		return err
	}
	var previouslyReferencedIDs []string
	if err := tx.Model(&model.TheaterResourceModel{}).
		Where("room_id = ? AND reference_count > 0", roomID).
		Pluck("id", &previouslyReferencedIDs).Error; err != nil {
		return err
	}
	counts := map[string]int64{}
	countResourceIDsInJSON(room.StateJSON, counts)
	if room.ChannelID == "" {
		var world model.WorldModel
		if err := tx.Select("world_presentation_json").Where("id = ?", room.WorldID).First(&world).Error; err != nil {
			return err
		}
		countResourceIDsInJSON(world.WorldPresentationJSON, counts)
	}
	var scenes []model.TheaterSceneModel
	if err := tx.Where("room_id = ?", roomID).Find(&scenes).Error; err != nil {
		return err
	}
	for _, scene := range scenes {
		countResourceIDsInJSON(scene.StateJSON, counts)
	}
	var objects []model.TheaterObjectModel
	if err := tx.Where("room_id = ?", roomID).Find(&objects).Error; err != nil {
		return err
	}
	for _, object := range objects {
		countResourceIDsInJSON(object.ContentJSON, counts)
	}
	var imageAssets []model.TheaterImageAssetModel
	if err := tx.Where("room_id = ?", roomID).Find(&imageAssets).Error; err != nil {
		return err
	}
	for _, asset := range imageAssets {
		counts[asset.ResourceID]++
	}
	var overlayPresets []model.TheaterSceneOverlayPresetModel
	if err := tx.Where("room_id = ?", roomID).Find(&overlayPresets).Error; err != nil {
		return err
	}
	for _, preset := range overlayPresets {
		countResourceIDsInJSON(preset.OverlaysJSON, counts)
	}
	if err := tx.Model(&model.TheaterResourceModel{}).Where("room_id = ?", roomID).Update("reference_count", 0).Error; err != nil {
		return err
	}
	for resourceID, count := range counts {
		if err := tx.Model(&model.TheaterResourceModel{}).Where("room_id = ? AND id = ?", roomID, resourceID).Update("reference_count", count).Error; err != nil {
			return err
		}
	}
	now := time.Now()
	if len(previouslyReferencedIDs) > 0 {
		if err := tx.Model(&model.TheaterResourceModel{}).
			Where("room_id = ? AND id IN ? AND reference_count = 0 AND status = ?", roomID, previouslyReferencedIDs, "ready").
			Updates(map[string]any{
				"status":             "deleting",
				"deleted_at":         &now,
				"cleanup_reason":     theaterResourceCleanupOrphan,
				"cleanup_after":      now.Add(theaterResourceDeleteGrace),
				"cleanup_attempts":   0,
				"cleanup_last_error": "",
			}).Error; err != nil {
			return err
		}
	}
	if err := tx.Model(&model.TheaterResourceModel{}).
		Where("room_id = ? AND reference_count > 0 AND status = ? AND cleanup_reason = ?", roomID, "deleting", theaterResourceCleanupOrphan).
		Updates(map[string]any{
			"status":             "ready",
			"deleted_at":         nil,
			"cleanup_reason":     "",
			"cleanup_after":      nil,
			"cleanup_attempts":   0,
			"cleanup_last_error": "",
		}).Error; err != nil {
		return err
	}
	var purgingReferences int64
	if err := tx.Model(&model.TheaterResourceModel{}).
		Where("room_id = ? AND reference_count > 0 AND status = ?", roomID, "purging").
		Count(&purgingReferences).Error; err != nil {
		return err
	}
	if purgingReferences > 0 {
		return newTheaterError(TheaterErrorResourceNotReady, "资源正在清理，无法重新引用", 409, nil)
	}
	return nil
}

func countResourceIDsInJSON(raw string, counts map[string]int64) {
	var value any
	if json.Unmarshal([]byte(raw), &value) != nil {
		return
	}
	var walk func(any)
	walk = func(current any) {
		switch item := current.(type) {
		case map[string]any:
			if resourceID, ok := item["resourceId"].(string); ok && resourceID != "" {
				counts[resourceID]++
			}
			for _, child := range item {
				walk(child)
			}
		case []any:
			for _, child := range item {
				walk(child)
			}
		}
	}
	walk(value)
}

func jsonNumberInt64(value any) int64 {
	switch current := value.(type) {
	case json.Number:
		result, _ := current.Int64()
		return result
	case float64:
		return int64(current)
	case int64:
		return current
	default:
		return 0
	}
}

func defaultJSON(raw json.RawMessage, fallback string) string {
	if len(raw) == 0 {
		return fallback
	}
	return string(raw)
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

func newTheaterInternalMutationID(prefix string) string {
	return prefix + "-" + utils.NewID()
}
