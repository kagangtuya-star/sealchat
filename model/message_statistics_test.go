package model

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func statsTestDB(t testing.TB) *gorm.DB {
	t.Helper()
	conn, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	prev := db
	db = conn
	t.Cleanup(func() {
		db = prev
		pool.Close()
	})
	for _, sql := range []string{
		`CREATE TABLE messages(id TEXT PRIMARY KEY, channel_id TEXT, created_at DATETIME,
			is_deleted INTEGER DEFAULT 0, is_revoked INTEGER, is_whisper INTEGER DEFAULT 0,
			ic_mode TEXT, visible_char_count INTEGER, sender_identity_name TEXT, sender_member_name TEXT, user_id TEXT)`,
		`CREATE TABLE users(id TEXT PRIMARY KEY, nickname TEXT, username TEXT, deleted_at DATETIME)`,
		`CREATE INDEX idx_msg_deleted ON messages(is_deleted)`,
		`INSERT INTO messages(id,channel_id,created_at,is_deleted,is_revoked,is_whisper,ic_mode,visible_char_count) VALUES
			('a','c','2026-01-01',0,NULL,0,'OoC',5),('b','c','2026-01-01',0,0,0,'',-1),
			('d','c','2026-01-02',1,0,0,'ic',50),('e','c','2026-01-03',0,1,0,NULL,3),
			('f','c','2026-01-04',0,0,1,'ic',NULL),('g','c','2026-01-05',NULL,0,0,'ooc',42)`,
		`UPDATE messages SET sender_member_name=id`,
	} {
		if err := conn.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	return conn
}

func statsPlan(t testing.TB, conn, q *gorm.DB) string {
	t.Helper()
	stmt := q.Session(&gorm.Session{DryRun: true}).Find(&[]DiscussionMessageStats{}).Statement
	var rows []struct{ Detail string }
	if err := conn.Raw("EXPLAIN QUERY PLAN "+stmt.SQL.String(), stmt.Vars...).Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	var plan []string
	for _, row := range rows {
		plan = append(plan, row.Detail)
	}
	return strings.Join(plan, "\n")
}

func addStatsIndexes(t testing.TB, conn *gorm.DB) {
	t.Helper()
	for _, sql := range []string{
		"CREATE INDEX idx_messages_channel_created_at ON messages(channel_id,created_at)",
		"CREATE INDEX idx_msg_live_stats ON messages(ic_mode,visible_char_count) WHERE is_deleted = 0",
	} {
		if err := conn.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestMessageStatisticsPlans(t *testing.T) {
	conn := statsTestDB(t)
	for _, indexed := range []bool{false, true} {
		if indexed {
			addStatsIndexes(t, conn)
		}
		got, err := CountMessageStatusStats(context.Background())
		want := MessageStatusStats{TotalMessages: 4, ICMessages: 3, OOCMessages: 1, TotalChars: 8, ICChars: 3, OOCChars: 5}
		if err != nil || *got != want {
			t.Fatalf("indexed=%v: %+v, %v", indexed, got, err)
		}
		rows, err := CountDiscussionMessages([]string{"c", "empty"})
		if err != nil || len(rows) != 1 || rows[0].Total != 2 || rows[0].SenderMemberName != "b" {
			t.Fatalf("indexed=%v: %+v, %v", indexed, rows, err)
		}
	}
	if plan := statsPlan(t, conn, messageStatusQuery(conn)); !strings.Contains(plan, "idx_msg_live_stats") {
		t.Fatal(plan)
	}
	for _, ids := range [][]string{{"c"}, {"c", "other"}} {
		plan := statsPlan(t, conn, discussionMessageQuery(conn, ids))
		if strings.Count(plan, "idx_messages_channel_created_at (channel_id=?)") != 2 || strings.Contains(plan, "idx_msg_deleted") {
			t.Fatal(plan)
		}
	}
}

func TestMessageStatisticsPoolBudget(t *testing.T) {
	conn := statsTestDB(t)
	err := runMessageStats(context.Background(), conn, false, func(*gorm.DB) error {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return runMessageStats(ctx, conn, true, func(*gorm.DB) error {
			t.Fatal("queued query should not run")
			return nil
		})
	})
	if err != context.Canceled {
		t.Fatal(err)
	}
}
