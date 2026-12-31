package service

import (
	"context"
	"log"
	"sync"
	"time"

	"sealchat/model"
)

const (
	channelDiscussionAutoArchiveInterval  = 5 * time.Minute
	channelDiscussionAutoArchiveBatchSize = 100
)

var channelDiscussionAutoArchiveOnce sync.Once

// RunChannelDiscussionAutoArchive 归档已到期的讨论区，每归档一个就在提交后调用 onArchived。
// 逐个时长按索引范围查询；写入以扫描到的配置与计时起点为条件，
// 期间出现的发言、锁定、手动归档或配置修改都会使该条更新落空，因此可安全重复或并发执行。
func RunChannelDiscussionAutoArchive(ctx context.Context, now time.Time, onArchived func(discussionID string)) (int, error) {
	total := 0
	for _, minutes := range model.ChannelDiscussionAutoArchiveOptions {
		deadline := now.UnixMilli() - int64(minutes)*int64(time.Minute/time.Millisecond)
		for {
			if ctx.Err() != nil {
				return total, nil
			}
			var due []model.ChannelDiscussionModel
			if err := model.GetDB().Table("channel_discussions AS d").Select("d.id, d.activity_anchor_at").
				Joins("JOIN channels p ON p.id = d.parent_channel_id AND p.status = ?", model.ChannelStatusActive).
				Where("d.is_archived = ? AND d.is_locked = ? AND d.auto_archive_minutes = ? AND d.activity_anchor_at > 0 AND d.activity_anchor_at <= ?",
					false, false, minutes, deadline).
				Order("d.activity_anchor_at ASC").Limit(channelDiscussionAutoArchiveBatchSize).Find(&due).Error; err != nil {
				return total, err
			}
			archived := 0
			for _, item := range due {
				result := model.GetDB().Model(&model.ChannelDiscussionModel{}).
					Where("id = ? AND is_archived = ? AND is_locked = ? AND auto_archive_minutes = ? AND activity_anchor_at = ?",
						item.ID, false, false, minutes, item.ActivityAnchorAt).
					Updates(map[string]any{
						"is_archived":    true,
						"archived_at":    now,
						"archived_by":    "",
						"archive_reason": model.ChannelDiscussionArchivedAuto,
						"updated_at":     now,
					})
				if result.Error != nil {
					return total, result.Error
				}
				if result.RowsAffected == 0 {
					continue
				}
				archived++
				total++
				if onArchived != nil {
					onArchived(item.ID)
				}
			}
			if len(due) < channelDiscussionAutoArchiveBatchSize || archived == 0 {
				break
			}
		}
	}
	return total, nil
}

// StartChannelDiscussionAutoArchiveWorker 启动时补做一次，之后周期检查；计时依据持久化在库中，重启不影响到期判断。
func StartChannelDiscussionAutoArchiveWorker(ctx context.Context, onArchived func(discussionID string)) {
	channelDiscussionAutoArchiveOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(channelDiscussionAutoArchiveInterval)
			defer ticker.Stop()
			for {
				if _, err := RunChannelDiscussionAutoArchive(ctx, time.Now(), onArchived); err != nil {
					log.Printf("discussion-auto-archive: sweep failed: %v", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	})
}
