package model

import (
	"errors"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"
)

// 只在当前数据库已完整安装触发器时启用派生数据；旧库初始化失败仍可直接查询。
var sqliteStatsDB *gorm.DB

func initSQLiteMessageStats(conn *gorm.DB) error {
	sqliteStatsDB = nil
	if !conn.Migrator().HasIndex(&MessageModel{}, "idx_messages_channel_created_at") {
		return errors.New("缺少讨论区频道索引")
	}
	err := conn.Transaction(func(tx *gorm.DB) error {
		for _, sql := range []string{
			`CREATE TABLE IF NOT EXISTS message_status_stats (
				id INTEGER PRIMARY KEY CHECK (id = 1), calibrated_at INTEGER NOT NULL DEFAULT 0,
				revision INTEGER NOT NULL DEFAULT 0, total_messages INTEGER NOT NULL DEFAULT 0,
				total_chars INTEGER NOT NULL DEFAULT 0, ooc_messages INTEGER NOT NULL DEFAULT 0,
				ooc_chars INTEGER NOT NULL DEFAULT 0)`,
			`INSERT OR IGNORE INTO message_status_stats(id) VALUES (1)`,
			`CREATE TABLE IF NOT EXISTS discussion_message_stats (
				channel_id TEXT PRIMARY KEY, total INTEGER NOT NULL, last_id TEXT NOT NULL)`,
		} {
			if err := tx.Exec(sql).Error; err != nil {
				return err
			}
		}
		// SQLite 重建 messages 可能丢失触发器。缺失期间的变化未知，不沿用旧快照。
		var installed int
		if err := tx.Raw(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND tbl_name='messages'
			AND name IN ('msg_stats_insert_v1','msg_stats_delete_v1','msg_stats_update_v1')`).Row().Scan(&installed); err != nil {
			return err
		}
		if installed == 3 {
			return nil
		}
		for _, sql := range []string{
			`UPDATE message_status_stats SET calibrated_at = 0, revision = revision + 1`,
			`DELETE FROM discussion_message_stats`,
			`CREATE TRIGGER IF NOT EXISTS msg_stats_insert_v1 AFTER INSERT ON messages BEGIN
				` + statusDelta("NEW", "+") + `
				UPDATE discussion_message_stats SET total = total + 1,
					last_id = (SELECT id FROM messages WHERE id IN (last_id, NEW.id) ORDER BY created_at DESC, id DESC LIMIT 1)
				WHERE channel_id = NEW.channel_id AND NEW.is_deleted = 0 AND NEW.is_whisper = 0
					AND COALESCE(NEW.is_revoked, 0) = 0;
			END`,
			`CREATE TRIGGER IF NOT EXISTS msg_stats_delete_v1 AFTER DELETE ON messages BEGIN
				` + statusDelta("OLD", "-") + `
				DELETE FROM discussion_message_stats WHERE channel_id = OLD.channel_id;
			END`,
			`CREATE TRIGGER IF NOT EXISTS msg_stats_update_v1 AFTER UPDATE OF
				id, channel_id, created_at, is_deleted, is_whisper, is_revoked, ic_mode, visible_char_count ON messages
			WHEN OLD.ic_mode IS NOT NEW.ic_mode OR OLD.visible_char_count IS NOT NEW.visible_char_count OR ` + discussionChanged + `
			BEGIN
				` + statusDelta("OLD", "-") + statusDelta("NEW", "+") + `
				DELETE FROM discussion_message_stats WHERE channel_id IN (OLD.channel_id, NEW.channel_id)
					AND (` + discussionChanged + `);
			END`,
		} {
			if err := tx.Exec(sql).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		sqliteStatsDB = conn
	}
	return err
}

const discussionChanged = `OLD.id IS NOT NEW.id OR OLD.channel_id IS NOT NEW.channel_id OR OLD.created_at IS NOT NEW.created_at
	OR OLD.is_deleted IS NOT NEW.is_deleted OR OLD.is_whisper IS NOT NEW.is_whisper OR OLD.is_revoked IS NOT NEW.is_revoked`

// 与全站查询口径相同：仅排除已删除，撤回、归档、悄悄话仍计入。
func statusDelta(ref, sign string) string {
	live := ref + ".is_deleted = 0"
	ooc := live + " AND LOWER(" + ref + ".ic_mode) = 'ooc'"
	length := visibleCharCountExpr(ref + ".visible_char_count")
	change := func(col, cond, value string) string {
		return col + " = " + col + sign + " CASE WHEN " + cond + " THEN " + value + " ELSE 0 END"
	}
	return "UPDATE message_status_stats SET revision = revision + 1, " +
		change("total_messages", live, "1") + ", " + change("total_chars", live, length) + ", " +
		change("ooc_messages", ooc, "1") + ", " + change("ooc_chars", ooc, length) + " WHERE id = 1;"
}

func readSQLiteStatus(conn *gorm.DB, result *MessageStatusStats, now time.Time) error {
	var current struct {
		MessageStatusStats
		CalibratedAt int64
	}
	if err := conn.Table("message_status_stats").Where("id = 1").Take(&current).Error; err != nil {
		return err
	}
	age := now.Sub(time.UnixMilli(current.CalibratedAt))
	if current.CalibratedAt != 0 && age >= 0 && age < 24*time.Hour {
		*result = current.MessageStatusStats
		return nil
	}

	// 同一条 SELECT 读取真实值与计数差额，不在 IMMEDIATE 事务里扫描历史消息。
	var delta struct {
		MessageStatusStats
		DeltaMessages, DeltaChars, DeltaOOCMessages, DeltaOOCChars, CalibratedAt int64
	}
	err := conn.Table("(?) AS actual", messageStatusQuery(conn)).
		Select(`actual.*, s.calibrated_at,
			actual.total_messages - s.total_messages AS delta_messages,
			actual.total_chars - s.total_chars AS delta_chars,
			actual.ooc_messages - s.ooc_messages AS delta_ooc_messages,
			actual.ooc_chars - s.ooc_chars AS delta_ooc_chars`).
		Joins("JOIN message_status_stats s ON s.id = 1").Scan(&delta).Error
	if err != nil {
		return err
	}
	*result = delta.MessageStatusStats
	// 只补差，不覆盖 SELECT 之后已提交的消息；其他进程已校准时不用重复补。
	update := conn.Exec(`UPDATE message_status_stats SET total_messages = total_messages + ?, total_chars = total_chars + ?,
		ooc_messages = ooc_messages + ?, ooc_chars = ooc_chars + ?, calibrated_at = ?
		WHERE id = 1 AND calibrated_at = ?`, delta.DeltaMessages, delta.DeltaChars, delta.DeltaOOCMessages,
		delta.DeltaOOCChars, now.UnixMilli(), delta.CalibratedAt)
	if update.Error != nil {
		log.Printf("SQLite 消息统计校准写入失败: %v", update.Error)
	}
	return nil
}

// COALESCE 短路：只为未命中频道执行索引子查询，混合列表仍在同一个快照中读取。
func sqliteDiscussionQuery(conn *gorm.DB, ids []string) *gorm.DB {
	const public = ` FROM messages INDEXED BY idx_messages_channel_created_at
		WHERE channel_id = r.channel_id AND is_deleted = 0 AND COALESCE(is_revoked, 0) = 0 AND is_whisper = 0`
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	values := strings.TrimSuffix(strings.Repeat("(?),", len(ids)), ",")
	return conn.Raw(`WITH requested(channel_id) AS (VALUES `+values+`)
		SELECT r.channel_id, COALESCE(s.total, (SELECT COUNT(*)`+public+`)) AS total,
			CASE WHEN s.last_id IS NULL THEN (SELECT revision FROM message_status_stats WHERE id=1) ELSE 0 END AS revision,
			m.id AS last_id, m.created_at, m.sender_identity_name, m.sender_member_name, u.nickname, u.username
		FROM requested r LEFT JOIN discussion_message_stats s ON s.channel_id = r.channel_id
		JOIN messages m ON m.id = COALESCE(s.last_id, (SELECT id`+public+` ORDER BY created_at DESC, id DESC LIMIT 1))
			AND m.channel_id = r.channel_id AND COALESCE(m.is_deleted, 1) = 0 AND COALESCE(m.is_revoked, 0) = 0 AND m.is_whisper = 0
		LEFT JOIN users u ON u.id = m.user_id AND u.deleted_at IS NULL`, args...)
}

func readSQLiteDiscussions(conn *gorm.DB, ids []string) ([]DiscussionMessageStats, error) {
	var rows []DiscussionMessageStats
	if err := sqliteDiscussionQuery(conn, ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	var cold []DiscussionMessageStats
	for _, row := range rows {
		if row.Revision != 0 {
			cold = append(cold, row)
		}
	}
	// 不在写事务中聚合。期间消息发生变化则放弃填充，下次读取按频道重算。
	for len(cold) > 0 {
		batch := cold[:min(len(cold), 200)]
		cold = cold[len(batch):]
		args := make([]any, 0, len(batch)*3+1)
		for _, row := range batch {
			args = append(args, row.ChannelID, row.Total, row.LastID)
		}
		args = append(args, batch[0].Revision)
		values := strings.TrimSuffix(strings.Repeat("(?,?,?),", len(batch)), ",")
		if err := conn.Exec(`WITH pending(channel_id,total,last_id) AS (VALUES `+values+`)
			INSERT OR IGNORE INTO discussion_message_stats SELECT * FROM pending
			WHERE (SELECT revision FROM message_status_stats WHERE id = 1) = ?`, args...).Error; err != nil {
			log.Printf("SQLite 讨论区统计填充失败: %v", err)
		}
	}
	return rows, nil
}
