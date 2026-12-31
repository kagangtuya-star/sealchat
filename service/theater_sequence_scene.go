package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"sealchat/model"
)

// Only component clicks are evaluated by a single client. Message triggers and
// manual previews never confer a scene-switch grant.
func triggerTheaterSequenceScene(ctx context.Context, actorID string, room *model.TheaterRoomModel, cmd TheaterActionCommand, meta TheaterRequestMeta) (*TheaterActionResult, error) {
	ref := cmd.SceneSequence
	denied := newTheaterError(TheaterErrorPermissionDenied, "场景序列未授权此切换", 403, nil)
	if cmd.EmbedEvent != nil || cmd.EntryID != "" || cmd.ActionID != "" || cmd.ObjectID != "" ||
		strings.TrimSpace(cmd.ActionRequestID) == "" || len(cmd.ActionRequestID) > 128 ||
		ref.SceneID == "" || ref.SequenceID == "" || ref.TriggerID == "" || cmd.StepID == "" {
		return nil, theaterPayloadError("场景序列参数无效")
	}
	scene, err := loadTheaterScene(model.GetDB(), room.ID, ref.SceneID)
	if err != nil {
		return nil, denied
	}
	var state struct {
		Sequences []struct {
			ID                 string
			Version, LoopCount int
			Enabled            bool
			Triggers           []struct{ ID, Type, ObjectID string }
			Steps              []theaterStoredSequenceStep
		} `json:"theaterSequences"`
	}
	if json.Unmarshal([]byte(scene.StateJSON), &state) != nil || len(state.Sequences) > 64 {
		return nil, denied
	}
	for _, seq := range state.Sequences {
		if seq.ID != ref.SequenceID {
			continue
		}
		if !seq.Enabled || seq.Version != 1 || seq.LoopCount > 100 || ref.Loop < 0 || ref.Loop >= seq.LoopCount || len(seq.Steps) > 32 || len(seq.Triggers) > 32 {
			return nil, denied
		}
		var source string
		for _, trigger := range seq.Triggers {
			if trigger.ID == ref.TriggerID {
				if trigger.Type == "component.click" {
					source = trigger.ObjectID
				}
				break
			}
		}
		if source == "" {
			return nil, denied
		}
		object, err := loadTheaterObject(model.GetDB(), room.ID, source)
		if err != nil || !object.Interactive || !isTheaterActionTargetKind(object.Kind) || (object.SceneID != "" && object.SceneID != scene.ID) {
			return nil, denied
		}
		// Like ordinary saved actions, the click may already have hidden its source.
		// Bind later switches to the preceding committed switch of this exact run.
		key, err := json.Marshal([]any{actorID, scene.ID, seq, ref.TriggerID, cmd.ActionRequestID})
		if err != nil {
			return nil, err
		}
		meta.SessionID = fmt.Sprintf("sequence:%x", sha256.Sum256(key))
		step, ok := sequenceSceneStep(seq.Steps, cmd, meta.SessionID)
		if !ok {
			return nil, denied
		}
		if step.previous != "" {
			prior, err := model.TheaterMutationFindByID(room.ID, step.previous)
			if err != nil {
				return nil, err
			}
			if prior == nil || prior.SessionID != meta.SessionID || prior.ActorUserID != actorID || prior.Status != "applied" {
				return nil, denied
			}
		}
		if room.ActiveSceneID != step.from || room.Revision != cmd.ExpectedRevision {
			existing, err := model.TheaterMutationFindByID(room.ID, step.id)
			if err != nil {
				return nil, err
			}
			if existing == nil || existing.SessionID != meta.SessionID {
				if room.ActiveSceneID != step.from {
					return nil, denied
				}
				return nil, newTheaterError(TheaterErrorRevisionConflict, "Theater revision 冲突", 409, nil)
			}
		}
		result, err := applyTheaterActionMutation(ctx, actorID, TheaterMutationCommand{
			MutationID: step.id, WorldID: cmd.WorldID, ChannelID: cmd.ChannelID, InputChannelID: cmd.InputChannelID,
			ExpectedRevision: cmd.ExpectedRevision, Type: TheaterMutationSceneApply, Payload: step.payload,
		}, meta)
		if err != nil {
			return nil, err
		}
		return &TheaterActionResult{Kind: "mutation", Mutation: result}, nil
	}
	return nil, denied
}

type theaterSequenceSwitch struct {
	id, previous, from string
	payload            json.RawMessage
}

func sequenceSceneStep(steps []theaterStoredSequenceStep, cmd TheaterActionCommand, run string) (theaterSequenceSwitch, bool) {
	ref := cmd.SceneSequence
	result := theaterSequenceSwitch{from: ref.SceneID}
	// At most the last switch of the previous loop and the current loop matter.
	for loop := max(0, ref.Loop-1); loop <= ref.Loop; loop++ {
		for index, step := range steps {
			if step.Disabled || step.Action.Type != TheaterMutationSceneApply {
				continue
			}
			var target theaterSceneApplyPayload
			if decodeStrictJSON(step.Action.Payload, &target) != nil || target.SceneID == "" {
				return result, false
			}
			id := fmt.Sprintf("%s:%d:%d", run, loop, index)
			if loop == ref.Loop && step.ID == cmd.StepID {
				result.id, result.payload = id, step.Action.Payload
				return result, true
			}
			result.previous, result.from = id, target.SceneID
		}
	}
	return result, false
}
