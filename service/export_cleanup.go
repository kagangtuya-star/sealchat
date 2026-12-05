package service

import (
	"context"
	"log"
	"os"
	"strings"
	"time"

	"sealchat/model"
)

const (
	exportCleanupInterval  = 6 * time.Hour
	exportCleanupBatchSize = 100
)

type exportCleanupStats struct {
	DeletedJobs  int64
	DeletedFiles int64
	FreedBytes   int64
	Failures     int64
}

func runMessageExportCleanup(ctx context.Context, retentionDays int) {
	if retentionDays <= 0 {
		return
	}
	ticker := time.NewTicker(exportCleanupInterval)
	defer ticker.Stop()
	cleanupExpiredMessageExportJobs(ctx, retentionDays, time.Now())
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			cleanupExpiredMessageExportJobs(ctx, retentionDays, now)
		}
	}
}

// cleanupExpiredMessageExportJobs 只清理已结束的任务；失败项保留至下一轮重试。
func cleanupExpiredMessageExportJobs(ctx context.Context, retentionDays int, now time.Time) (stats exportCleanupStats) {
	if retentionDays <= 0 || ctx.Err() != nil {
		return
	}
	defer func() {
		log.Printf("export: 历史结果清理完成: 删除任务=%d, 删除文件=%d, 释放空间=%d bytes, 失败=%d",
			stats.DeletedJobs, stats.DeletedFiles, stats.FreedBytes, stats.Failures)
	}()

	cutoff := now.AddDate(0, 0, -retentionDays)
	lastID := ""
	for ctx.Err() == nil {
		var jobs []*model.MessageExportJobModel
		q := model.GetDB().WithContext(ctx).
			Where("status IN ? AND finished_at < ?", []string{model.MessageExportStatusDone, model.MessageExportStatusFailed}, cutoff)
		if lastID != "" {
			q = q.Where("id > ?", lastID)
		}
		if err := q.Order("id ASC").Limit(exportCleanupBatchSize).Find(&jobs).Error; err != nil {
			if ctx.Err() == nil {
				stats.Failures++
				log.Printf("export: 查询过期导出任务失败: %v", err)
			}
			return
		}
		if len(jobs) == 0 {
			return
		}
		for _, job := range jobs {
			if ctx.Err() != nil {
				return
			}
			// 即使删除失败也推进游标，避免失败项阻塞后续批次。
			lastID = job.ID
			var fileSize int64
			if path := strings.TrimSpace(job.FilePath); path != "" {
				if info, err := os.Stat(path); err == nil && !info.IsDir() {
					fileSize = info.Size()
				}
			}
			fileDeleted, err := DeleteMessageExportJob(job)
			if fileDeleted {
				stats.DeletedFiles++
				stats.FreedBytes += fileSize
			}
			if err != nil {
				stats.Failures++
				log.Printf("export: 清理导出任务 %s 失败，保留记录待下轮重试: %v", job.ID, err)
				continue
			}
			stats.DeletedJobs++
		}
		if len(jobs) < exportCleanupBatchSize {
			return
		}
	}
	return
}
