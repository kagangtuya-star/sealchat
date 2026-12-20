package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
	"sealchat/model"
	"sealchat/pm"
)

var ErrBoardCopyDenied = errors.New("没有管理源世界或目标世界的权限")
var ErrBoardCopyInvalid = errors.New("无法复制音效板")

type BoardCopyTarget struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Owner bool   `json:"owner"`
}

type BoardCopyRequest struct {
	Source    string    `json:"sourceWorldId"`
	Target    string    `json:"targetWorldId"`
	RequestID string    `json:"requestId"`
	Payload   boardFile `json:"payload"`
}

type boardFile struct {
	Kind    string `json:"kind"`
	Version int    `json:"version"`
	Board   struct {
		ID   string  `json:"id"`
		Name string  `json:"name"`
		Gain float64 `json:"gain"`
		Pads []struct {
			ID        string  `json:"id"`
			Name      string  `json:"name"`
			AssetID   string  `json:"assetId"`
			AssetName string  `json:"assetName"`
			Color     string  `json:"color"`
			Duration  float64 `json:"duration"`
			Mode      string  `json:"mode"`
			Retrigger string  `json:"retrigger"`
			Group     string  `json:"group"`
			Volume    float64 `json:"volume"`
			FadeIn    float64 `json:"fadeIn"`
			FadeOut   float64 `json:"fadeOut"`
		} `json:"pads"`
		Scenes []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Entries []struct {
				PadID  string  `json:"padId"`
				Volume float64 `json:"volume"`
			} `json:"entries"`
		} `json:"scenes"`
	} `json:"board"`
}

type BoardCopyPreview struct {
	Total int   `json:"total"`
	Bytes int64 `json:"bytes"`
}

type BoardCopyStatus struct {
	ID        string          `json:"id"`
	Target    string          `json:"targetWorldId"`
	WorldName string          `json:"worldName"`
	Status    string          `json:"status"`
	Total     int             `json:"total"`
	Completed int             `json:"completed"`
	Failure   string          `json:"failure,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

func boardWorld(actor, id string, source bool) (*model.WorldModel, error) {
	w, err := GetWorldByID(id)
	if err != nil && !errors.Is(err, ErrWorldNotFound) {
		return nil, err
	}
	if w == nil || w.Status != "active" || w.DeletedAt != nil || actor == "" ||
		(w.OwnerID != actor && !IsWorldAdmin(id, actor) && !(source && pm.CanWithSystemRole(actor, pm.PermModAdmin))) {
		return nil, ErrBoardCopyDenied
	}
	return w, nil
}

func BoardCopyTargets(actor, source string) ([]BoardCopyTarget, error) {
	if _, err := boardWorld(actor, source, true); err != nil {
		return nil, err
	}
	ids, err := ListManagedWorldIDs(actor)
	if err != nil {
		return nil, err
	}
	var worlds []model.WorldModel
	if err = model.GetDB().Select("id", "name", "owner_id").Where("id IN ? AND id <> ? AND status = ? AND deleted_at IS NULL", ids, source, "active").Order("name, id").Find(&worlds).Error; err != nil {
		return nil, err
	}
	out := make([]BoardCopyTarget, 0, len(worlds))
	for _, w := range worlds {
		out = append(out, BoardCopyTarget{w.ID, w.Name, w.OwnerID == actor})
	}
	return out, nil
}

func (file *boardFile) refs() ([]string, error) {
	b := &file.Board
	b.Name = strings.TrimSpace(b.Name)
	if file.Kind != "sealchat.soundboard" || file.Version != 1 || b.Name == "" || utf8.RuneCountInString(b.Name) > 40 || len(b.Pads) > 64 || len(b.Scenes) > 16 || b.Pads == nil || b.Scenes == nil {
		return nil, ErrBoardCopyInvalid
	}
	pads, seen := map[string]bool{}, map[string]bool{}
	var refs []string
	for _, p := range b.Pads {
		if p.ID == "" || pads[p.ID] || len(p.ID) > 24 || p.AssetID == "" || len(p.AssetID) > 256 {
			return nil, ErrBoardCopyInvalid
		}
		pads[p.ID] = true
		if !seen[p.AssetID] {
			refs = append(refs, p.AssetID)
			seen[p.AssetID] = true
		}
	}
	for _, s := range b.Scenes {
		if len(s.Entries) > 64 {
			return nil, ErrBoardCopyInvalid
		}
		for _, e := range s.Entries {
			if !pads[e.PadID] {
				return nil, ErrBoardCopyInvalid
			}
		}
	}
	return refs, nil
}

type boardSource struct {
	asset model.AudioAsset
	etag  string
}

func boardSources(actor, source string, refs []string) (map[string]boardSource, error) {
	out := make(map[string]boardSource, len(refs))
	if len(refs) == 0 {
		return out, nil
	}
	if AudioLibraryModeIsS3(source) {
		items, err := ResolveAudioLibraryAssets(source, refs)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			out[item.Ref] = boardSource{model.AudioAsset{Name: item.Name, Size: item.Size, ObjectKey: item.Key, StorageType: model.StorageS3}, item.ETag}
		}
	} else {
		var assets []model.AudioAsset
		err := model.GetDB().Where("id IN ? AND deleted_at IS NULL", refs).
			Where("((scope = ? AND world_id = ?) OR scope = ?)", model.AudioScopeWorld, source, model.AudioScopeCommon).
			Where("(visibility IS NULL OR visibility <> ? OR created_by = ?)", model.AudioVisibilityRestricted, actor).Find(&assets).Error
		if err != nil {
			return nil, err
		}
		for _, a := range assets {
			out[a.ID] = boardSource{asset: a}
		}
	}
	return out, nil
}

func prepareBoardCopy(actor string, req BoardCopyRequest) (*model.SoundboardCopyJob, BoardCopyPreview, error) {
	var preview BoardCopyPreview
	if req.Source == req.Target || len(req.RequestID) > 64 || strings.TrimSpace(req.RequestID) == "" {
		return nil, preview, ErrBoardCopyInvalid
	}
	if _, err := boardWorld(actor, req.Source, true); err != nil {
		return nil, preview, err
	}
	target, err := boardWorld(actor, req.Target, false)
	if err != nil {
		return nil, preview, err
	}
	refs, err := req.Payload.refs()
	if err != nil {
		return nil, preview, err
	}
	sources, err := boardSources(actor, req.Source, refs)
	if err != nil {
		return nil, preview, err
	}
	job := &model.SoundboardCopyJob{ActorID: actor, RequestID: req.RequestID, SourceWorldID: req.Source, TargetWorldID: req.Target, TargetName: target.Name, Total: len(refs), Status: "pending"}
	job.Init()
	plan, err := newBoardPlan(job, req.Payload, refs, sources)
	if err != nil {
		return nil, preview, err
	}
	preview.Total = len(refs)
	for _, item := range plan.Items {
		preview.Bytes += item.Size
	}
	if !plan.Library {
		if _, err = EnsureAudioQuotaForIncoming(actor, preview.Bytes); err != nil {
			return nil, preview, err
		}
	}
	payload, err := json.Marshal(req.Payload)
	if err != nil {
		return nil, preview, err
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return nil, preview, err
	}
	job.Payload, job.Plan = string(payload), string(raw)
	return job, preview, nil
}

func PreviewBoardCopy(actor string, req BoardCopyRequest) (BoardCopyPreview, error) {
	_, preview, err := prepareBoardCopy(actor, req)
	return preview, err
}

func StartBoardCopy(actor string, req BoardCopyRequest) (string, error) {
	var existing model.SoundboardCopyJob
	find := func() error {
		return model.GetDB().Select("id").Where("actor_id = ? AND request_id = ?", actor, req.RequestID).Limit(1).Find(&existing).Error
	}
	if err := find(); err != nil {
		return "", err
	}
	if existing.ID != "" {
		return existing.ID, nil
	}
	job, _, err := prepareBoardCopy(actor, req)
	if err != nil {
		return "", err
	}
	if err = model.GetDB().Create(job).Error; err != nil {
		if find() == nil && existing.ID != "" {
			return existing.ID, nil
		}
		return "", err
	}
	return job.ID, nil
}

func BoardCopyInbox(actor, id string) ([]BoardCopyStatus, error) {
	var jobs []model.SoundboardCopyJob
	q := model.GetDB().Omit("plan").Where("actor_id = ?", actor)
	if id != "" {
		q = q.Where("id = ?", id)
	} else {
		q = q.Where("status IN ?", []string{"pending", "running", "ready", "failed"})
	}
	if err := q.Order("created_at, id").Limit(32).Find(&jobs).Error; err != nil {
		return nil, err
	}
	if id != "" && len(jobs) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	out := make([]BoardCopyStatus, 0, len(jobs))
	for _, j := range jobs {
		item := BoardCopyStatus{ID: j.ID, Target: j.TargetWorldID, WorldName: j.TargetName, Status: j.Status, Total: j.Total, Completed: j.Completed, Failure: j.Failure}
		if j.Status == "ready" {
			if _, err := boardWorld(actor, j.SourceWorldID, true); err != nil {
				if id != "" {
					return nil, err
				}
				continue
			}
			if _, err := boardWorld(actor, j.TargetWorldID, false); err != nil {
				if id != "" {
					return nil, err
				}
				continue
			}
			item.Payload = json.RawMessage(j.Payload)
		}
		out = append(out, item)
	}
	return out, nil
}

func AckBoardCopy(actor, id string) error {
	items, err := BoardCopyInbox(actor, id)
	if err != nil {
		return err
	}
	if items[0].Status == "completed" {
		return nil
	}
	if items[0].Status != "ready" && items[0].Status != "failed" {
		return fmt.Errorf("%w：任务尚未完成", ErrBoardCopyInvalid)
	}
	return model.GetDB().Model(&model.SoundboardCopyJob{}).Where("id = ? AND actor_id = ? AND status = ?", id, actor, items[0].Status).
		Updates(map[string]any{"status": "completed", "payload": "", "plan": ""}).Error
}
