package model

import (
	"context"
	"fmt"
	"log"
	"time"

	"gorm.io/gorm"
)

// 仅供独立后台任务或聚合入口使用，不在调用方事务内重新申请连接。
func withSQLiteTiming(ctx context.Context, conn *gorm.DB, op string, queue time.Duration, work func(*gorm.DB) error) error {
	start := time.Now()
	var acquired time.Time
	err := conn.WithContext(ctx).Connection(func(pinned *gorm.DB) error {
		acquired = time.Now()
		return work(pinned.Session(&gorm.Session{NewDB: true}))
	})
	end := time.Now()
	if err != nil || queue+end.Sub(start) >= 200*time.Millisecond {
		if acquired.IsZero() {
			acquired = end
		}
		log.Printf("SQLite op=%s queue=%s pool_wait=%s connection_work=%s failed=%t",
			op, queue, acquired.Sub(start), end.Sub(acquired), err != nil)
	}
	return err
}

// OptimizeOnInit 开启时，在建表和索引之后补齐缺失的规划信息。
// analysis_limit 是连接级设置，不能泄漏到业务查询或覆盖已有的全量分析结果。
func optimizeSQLiteIndexes(conn *gorm.DB) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return withSQLiteTiming(ctx, conn, "optimize", 0, func(c *gorm.DB) (err error) {
		var previous int
		if err := c.Raw("PRAGMA analysis_limit").Row().Scan(&previous); err != nil {
			return err
		}
		if err := c.Exec("PRAGMA analysis_limit = 400").Error; err != nil {
			return err
		}
		defer func() {
			restore := c.WithContext(context.Background()).Exec(fmt.Sprintf("PRAGMA analysis_limit = %d", previous))
			if err == nil {
				err = restore.Error
			}
		}()
		for _, index := range []string{"idx_msg_deleted", "idx_messages_channel_created_at"} {
			if !c.Migrator().HasIndex(&MessageModel{}, index) {
				continue
			}
			if c.Migrator().HasTable("sqlite_stat1") {
				var found bool
				if err := c.Raw("SELECT EXISTS(SELECT 1 FROM sqlite_stat1 WHERE tbl='messages' AND idx=?)", index).Row().Scan(&found); err != nil {
					return err
				}
				if found {
					continue
				}
			}
			if err := c.Exec("ANALYZE " + index).Error; err != nil {
				return err
			}
		}
		return c.Exec("PRAGMA optimize").Error
	})
}

// CheckpointSQLite 定时维护只推进可回写的页，不等待活跃读者退出或强制收缩缓存。
func CheckpointSQLite(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	checkpointSQLite(ctx, false)
}

// FlushWAL 保留备份前的截断策略，不用于定时维护。
func FlushWAL() {
	checkpointSQLite(context.Background(), true)
}

func checkpointSQLite(ctx context.Context, backup bool) {
	if db == nil || db.Dialector.Name() != "sqlite" {
		return
	}
	mode := "PASSIVE"
	if backup {
		mode = "TRUNCATE"
	}
	var busy, frames, written int
	start := time.Now()
	err := withSQLiteTiming(ctx, db, "checkpoint_"+mode, 0, func(c *gorm.DB) error {
		return c.Raw("PRAGMA wal_checkpoint("+mode+")").Row().Scan(&busy, &frames, &written)
	})
	if err != nil {
		log.Printf("SQLite checkpoint mode=%s failed: %v", mode, err)
	} else if busy != 0 || frames > written || time.Since(start) >= 200*time.Millisecond {
		log.Printf("SQLite checkpoint mode=%s busy=%d frames=%d checkpointed=%d", mode, busy, frames, written)
	}
}
