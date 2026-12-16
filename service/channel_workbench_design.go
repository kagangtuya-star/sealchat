package service

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
	"sealchat/model"
	"sealchat/utils"
)

type WorkbenchDesignSummary struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	UserSelectable bool   `json:"userSelectable"`
	SortOrder      int    `json:"-"`
}

type WorkbenchDesignInput struct {
	Name           *string `json:"name"`
	CopyFrom       string  `json:"copyFrom"`
	UserSelectable *bool   `json:"userSelectable"`
	Move           string  `json:"move"`
}

type WorkbenchDesignResult struct {
	DesignID       string `json:"designId"`
	SwitchRevision uint64 `json:"switchRevision"`
}

func designTarget(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return strings.TrimSpace(ids[0])
}

func workbenchDesignList(tx *gorm.DB, channelID string) *gorm.DB {
	return tx.Model(&model.ChannelWorkbenchDesign{}).Select("id", "name", "user_selectable", "sort_order").Where("channel_id = ?", channelID).Order("sort_order, id")
}

func loadWorkbenchDesign(view *ChannelWorkbenchView, requested string) (*model.ChannelWorkbenchDesign, error) {
	var record *model.ChannelWorkbenchDesign
	err := model.GetDB().Transaction(func(tx *gorm.DB) error {
		var state model.ChannelWorkbenchModel
		if err := tx.Select("active_design_id", "switch_revision").Where("channel_id = ?", view.ChannelID).Limit(1).Find(&state).Error; err != nil {
			return err
		}
		view.ActiveDesignID = state.ActiveDesignID
		view.SwitchRevision = state.SwitchRevision
		if state.ActiveDesignID == "" {
			if requested != "" && requested != view.ChannelID {
				return ErrChannelWorkbenchNotFound
			}
			view.ActiveDesignID = view.ChannelID
			view.DesignID = view.ChannelID
			view.Designs = []WorkbenchDesignSummary{{ID: view.ChannelID, Name: "默认"}}
			return nil
		}
		q := workbenchDesignList(tx, view.ChannelID)
		if !view.CanManage {
			q = q.Where("(id = ? OR user_selectable = ?)", state.ActiveDesignID, true)
		}
		if err := q.Find(&view.Designs).Error; err != nil {
			return err
		}
		if requested == "" {
			requested = state.ActiveDesignID
		}
		for _, item := range view.Designs {
			if item.ID != requested {
				continue
			}
			view.DesignID = item.ID
			var err error
			record, err = model.ChannelWorkbenchGet(tx, view.ChannelID, item.ID)
			if err != nil {
				return err
			}
			if record == nil || (!view.CanManage && record.ID != state.ActiveDesignID && !record.UserSelectable) {
				return ErrChannelWorkbenchNotFound
			}
			return nil
		}
		return ErrChannelWorkbenchNotFound
	})
	return record, err
}

func ChangeWorkbenchDesign(channelID, userID, action, id string, input WorkbenchDesignInput) (WorkbenchDesignResult, error) {
	var result WorkbenchDesignResult
	channel, _, err := resolveChannelWorkbenchAccess(channelID, userID, true)
	if err != nil {
		return result, err
	}
	id = strings.TrimSpace(id)
	if action == "create" && input.Name == nil {
		return result, workbenchInvalid("请输入设计名称")
	}
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" || utf8.RuneCountInString(name) > 24 {
			return result, workbenchInvalid("设计名称应为 1 至 24 个字符")
		}
		input.Name = &name
	}
	err = model.GetDB().Transaction(func(tx *gorm.DB) error {
		state, err := model.LockWorkbench(tx, channel.ID, channel.WorldID, userID)
		if err != nil {
			return err
		}
		var list []WorkbenchDesignSummary
		if err := workbenchDesignList(tx, channel.ID).Find(&list).Error; err != nil {
			return err
		}
		index := -1
		for i, item := range list {
			if item.ID == id {
				index = i
			}
			if input.Name != nil && item.ID != id && strings.EqualFold(item.Name, *input.Name) {
				return workbenchInvalid("设计名称已存在")
			}
		}
		if action != "create" && index < 0 {
			return ErrChannelWorkbenchNotFound
		}
		result = WorkbenchDesignResult{DesignID: id, SwitchRevision: state.SwitchRevision}
		target := tx.Model(&model.ChannelWorkbenchDesign{}).Where("channel_id = ? AND id = ?", channel.ID, id)
		switch action {
		case "create":
			if len(list) >= 64 {
				return workbenchInvalid("每个频道最多 64 个设计")
			}
			d := model.ChannelWorkbenchDesign{ID: utils.NewID(), ChannelID: channel.ID, Name: *input.Name, UpdatedBy: userID, SchemaVersion: ChannelWorkbenchLayoutVersion}
			if len(list) > 0 {
				d.SortOrder = list[len(list)-1].SortOrder + 1
			}
			if input.UserSelectable != nil {
				d.UserSelectable = *input.UserSelectable
			}
			if input.CopyFrom != "" {
				source, err := model.ChannelWorkbenchGet(tx, channel.ID, input.CopyFrom)
				if err != nil {
					return err
				}
				if source == nil {
					return ErrChannelWorkbenchNotFound
				}
				d.LayoutJSON, d.SchemaVersion = source.LayoutJSON, source.SchemaVersion
				if d.LayoutJSON != "" {
					d.LayoutRevision = 1
				}
			}
			result.DesignID = d.ID
			return tx.Create(&d).Error
		case "update":
			changes := map[string]any{"updated_by": userID}
			if input.Name != nil {
				changes["name"] = *input.Name
			}
			if input.UserSelectable != nil {
				changes["user_selectable"] = *input.UserSelectable
			}
			if input.Move != "" {
				to := index - 1
				if input.Move == "down" {
					to = index + 1
				} else if input.Move != "up" {
					return workbenchInvalid("排序方向无效")
				}
				if to < 0 || to >= len(list) {
					return workbenchInvalid("无法继续移动")
				}
				if err := tx.Model(&model.ChannelWorkbenchDesign{}).Where("channel_id = ? AND id = ?", channel.ID, list[to].ID).Update("sort_order", list[index].SortOrder).Error; err != nil {
					return err
				}
				changes["sort_order"] = list[to].SortOrder
			}
			if len(changes) == 1 {
				return workbenchInvalid("缺少设计修改项")
			}
			return target.Updates(changes).Error
		case "delete":
			if id == state.ActiveDesignID || len(list) == 1 {
				return workbenchInvalid("不能删除正在使用的设计")
			}
			return target.Delete(&model.ChannelWorkbenchDesign{}).Error
		case "switch":
			if id != state.ActiveDesignID {
				d, err := model.ChannelWorkbenchGet(tx, channel.ID, id)
				if err != nil {
					return err
				}
				if d == nil {
					return ErrChannelWorkbenchNotFound
				}
				p := decodeStoredChannelWorkbenchPresentation(d.PresentationJSON)
				if p.Spotlight != nil {
					p.Spotlight = nil
					raw, err := json.Marshal(p)
					if err != nil {
						return err
					}
					r := target.Where("presentation_revision = ?", d.PresentationRevision).Updates(map[string]any{"presentation_json": string(raw), "presentation_revision": d.PresentationRevision + 1})
					if r.Error != nil {
						return r.Error
					}
					if r.RowsAffected != 1 {
						return ErrChannelWorkbenchConflict
					}
				}
			}
			result.SwitchRevision++
			return tx.Model(state).Updates(map[string]any{"active_design_id": id, "switch_revision": result.SwitchRevision, "updated_by": userID}).Error
		default:
			return ErrChannelWorkbenchInvalid
		}
	})
	return result, err
}
