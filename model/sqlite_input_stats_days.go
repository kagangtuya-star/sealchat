package model

import (
	"time"

	"gorm.io/gorm"
)

// 日摘要只在 SQLite 统计名额内读写，不保留消息、昵称或查看者权限。
var dailyStats inputDayCache

type inputDayKey struct {
	start, end time.Time
	mode       string
}

type inputDayUser struct {
	first time.Time
	speed typingSpeedAccumulator
}

type inputDayEntry struct {
	version int64
	used    time.Time
	users   map[string]*inputDayUser
}

type inputDayCache struct {
	db      *gorm.DB
	entries map[inputDayKey]*inputDayEntry
}

// 版本按 messages.created_at 存储文本的日期更新，不要求 SQLite 解析时区。
// 迁移无需回填：未变更的历史日期版本为零，进程重启时重新构建内存摘要。
func initInputStatsDays(conn *gorm.DB) error {
	dailyStats = inputDayCache{}
	const bumpNew = `INSERT INTO input_stats_day_versions(day, revision)
		VALUES (substr(NEW.created_at,1,10), 1)
		ON CONFLICT(day) DO UPDATE SET revision=revision+1;`
	const bumpOld = `INSERT INTO input_stats_day_versions(day, revision)
		VALUES (substr(OLD.created_at,1,10), 1)
		ON CONFLICT(day) DO UPDATE SET revision=revision+1;`
	err := conn.Transaction(func(tx *gorm.DB) error {
		for _, ddl := range []string{
			`CREATE TABLE IF NOT EXISTS input_stats_day_versions(day TEXT PRIMARY KEY, revision INTEGER NOT NULL)`,
			`CREATE TRIGGER IF NOT EXISTS input_day_insert_v1 AFTER INSERT ON messages
				WHEN NEW.created_at IS NOT NULL BEGIN ` + bumpNew + ` END`,
			`CREATE TRIGGER IF NOT EXISTS input_day_delete_v1 AFTER DELETE ON messages
				WHEN OLD.created_at IS NOT NULL BEGIN ` + bumpOld + ` END`,
			`CREATE TRIGGER IF NOT EXISTS input_day_update_v1 AFTER UPDATE OF
				created_at,user_id,is_deleted,is_revoked,is_imported,ic_mode,visible_char_count ON messages
				WHEN OLD.created_at IS NOT NEW.created_at OR OLD.user_id IS NOT NEW.user_id
				OR OLD.is_deleted IS NOT NEW.is_deleted OR OLD.is_revoked IS NOT NEW.is_revoked
				OR OLD.is_imported IS NOT NEW.is_imported OR OLD.ic_mode IS NOT NEW.ic_mode
				OR OLD.visible_char_count IS NOT NEW.visible_char_count
				BEGIN
					INSERT INTO input_stats_day_versions(day, revision)
					SELECT DISTINCT substr(value,1,10), 1 FROM
						(SELECT OLD.created_at AS value UNION ALL SELECT NEW.created_at)
					WHERE value IS NOT NULL ON CONFLICT(day) DO UPDATE SET revision=revision+1;
				END`,
		} {
			if err := tx.Exec(ddl).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		dailyStats = inputDayCache{db: conn, entries: make(map[inputDayKey]*inputDayEntry)}
	}
	return err
}

func (cache *inputDayCache) put(key inputDayKey, entry *inputDayEntry) {
	const maxEntries = 128
	if len(entry.users) > 2048 {
		return
	}
	if len(cache.entries) >= maxEntries {
		var oldest inputDayKey
		for k, item := range cache.entries {
			if cache.entries[oldest] == nil || item.used.Before(cache.entries[oldest].used) {
				oldest = k
			}
		}
		delete(cache.entries, oldest)
	}
	cache.entries[key] = entry
}

func (cache *inputDayCache) aggregate(conn *gorm.DB, table string, pq InputStatsPeriodQuery, totals map[string]*inputStatsPeriodAcc) error {
	storageDate := func(t time.Time) string { return t.In(time.Local).Format(time.DateOnly) }
	var versions []struct {
		Day      string
		Revision int64
	}
	// 扫描前记录版本；并发提交只会令下次查询重算，不会把旧结果发布成新版本。
	if err := conn.Table("input_stats_day_versions").Where("day BETWEEN ? AND ?", storageDate(pq.Start), storageDate(pq.End)).
		Find(&versions).Error; err != nil {
		return err
	}
	bounds := pq.DayBounds
	keys := make([]inputDayKey, len(bounds)-1)
	days := make([]*inputDayEntry, len(keys))
	for i := range keys {
		key := inputDayKey{bounds[i].UTC(), bounds[i+1].UTC(), pq.ICMode}
		keys[i] = key
		from, to := storageDate(key.start), storageDate(key.end.Add(-time.Nanosecond))
		var revision int64
		for _, v := range versions {
			if v.Day >= from && v.Day <= to {
				revision += v.Revision
			}
		}
		if cached := cache.entries[key]; cached != nil && cached.version == revision {
			cached.used = time.Now()
			days[i] = cached
		} else {
			days[i] = &inputDayEntry{version: revision}
		}
	}

	// 相邻缺失日期合并成一次分页扫描。超时时保留已完整读完的日期，重试可继续推进。
	for i := 0; i < len(days); {
		if days[i].users != nil {
			i++
			continue
		}
		end := i + 1
		for end < len(days) && days[end].users == nil {
			end++
		}
		pq.Start, pq.End = bounds[i], bounds[end]
		finish := func() {
			if days[i].users == nil {
				days[i].users = make(map[string]*inputDayUser)
			}
			days[i].used = time.Now()
			cache.put(keys[i], days[i])
			i++
		}
		err := scanInputStatsPeriod(conn, table, pq, func(row inputStatsPeriodRow) {
			for i+1 < end && !row.CreatedAt.Before(bounds[i+1]) {
				finish()
			}
			if days[i].users == nil {
				days[i].users = make(map[string]*inputDayUser)
			}
			user := days[i].users[row.UserID]
			if user == nil {
				user = &inputDayUser{first: row.CreatedAt}
				days[i].users[row.UserID] = user
			}
			user.speed.add(row.CreatedAt, row.CharCount)
		})
		if err != nil {
			return err
		}
		for i < end {
			finish()
		}
	}
	for _, day := range days {
		for id, user := range day.users {
			acc := totals[id]
			if acc == nil {
				acc = &inputStatsPeriodAcc{}
				totals[id] = acc
			}
			// 把首条消息接在前一天末条之后，跨午夜的活跃间隔也只计一次。
			acc.speed.add(user.first, user.speed.totalChars)
			acc.speed.active += user.speed.active
			acc.speed.msgCount += user.speed.msgCount - 1
			acc.speed.prevCreatedAt = user.speed.prevCreatedAt
			acc.days++
		}
	}
	return nil
}
