package model

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestSQLiteMaintenanceIndexStats(t *testing.T) {
	conn := statsTestDB(t)
	addStatsIndexes(t, conn)
	if err := conn.Exec("PRAGMA analysis_limit=77").Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := optimizeSQLiteIndexes(conn); err != nil {
			t.Fatal(err)
		}
		var limit, count int
		if err := conn.Raw("PRAGMA analysis_limit").Row().Scan(&limit); err != nil || limit != 77 {
			t.Fatalf("analysis limit: %d, %v", limit, err)
		}
		if err := conn.Raw(`SELECT COUNT(*) FROM sqlite_stat1 WHERE tbl='messages'
			AND idx IN ('idx_msg_deleted','idx_messages_channel_created_at')`).Row().Scan(&count); err != nil || count != 2 {
			t.Fatalf("index statistics: %d, %v", count, err)
		}
	}
}

func TestSQLiteMaintenancePoolTimeout(t *testing.T) {
	conn := statsTestDB(t)
	pool, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	held, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := CountMessageStatusStats(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("pool wait: %v", err)
	}
}

func TestSQLiteMessageSearchInterruptsScan(t *testing.T) {
	conn := statsTestDB(t)
	for _, op := range []string{"count", "page"} {
		t.Run(op, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			q := conn.WithContext(ctx).Table("messages").Where(`id IN (
				WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<10000000)
				SELECT max(i) FROM n)`)
			start := time.Now()
			var total int64
			var err error
			if op == "count" {
				err = CountMessageSearchResults(q, &total)
			} else {
				var items []*MessageModel
				err = FindMessageSearchPage(q.Limit(10), &items)
			}
			if err == nil || ctx.Err() != context.DeadlineExceeded || time.Since(start) > 2*time.Second {
				t.Fatalf("expected interrupted scan, elapsed=%s err=%v ctx=%v", time.Since(start), err, ctx.Err())
			}
			if err := CountMessageSearchResults(conn.Table("messages"), &total); err != nil || total != 6 {
				t.Fatalf("reuse connection after cancellation: total=%d err=%v", total, err)
			}
		})
	}
}

func TestSQLiteMessageSearchDoesNotTakeWriter(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "search.db") + "?_txlock=immediate&_pragma=busy_timeout(100)"
	conn, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	pool.SetMaxOpenConns(2)
	for _, stmt := range []string{"PRAGMA journal_mode=WAL", "CREATE TABLE messages (id TEXT PRIMARY KEY)", "INSERT INTO messages VALUES ('a')"} {
		if err := conn.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := withSQLiteSearchResult(conn.Table("messages").Select("id"), func(*gorm.DB) error {
		return conn.Exec("INSERT INTO messages VALUES ('b')").Error
	}); err != nil {
		t.Fatal(err)
	}
	var total int64
	if err := CountMessageSearchResults(conn.Table("messages"), &total); err != nil || total != 2 {
		t.Fatalf("concurrent write: total=%d err=%v", total, err)
	}
}

func TestSQLiteMaintenanceWAL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "checkpoint.db")
	conn, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	prev := db
	db = conn
	defer func() { db = prev }()
	for _, sql := range []string{"PRAGMA journal_mode=WAL", "CREATE TABLE data (n INTEGER)", "INSERT INTO data VALUES (1)"} {
		if err := conn.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	reader := conn.Begin()
	defer reader.Rollback()
	var value int
	if err := reader.Raw("SELECT n FROM data").Row().Scan(&value); err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec("UPDATE data SET n=2").Error; err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	CheckpointSQLite(t.Context())
	if time.Since(start) > 2*time.Second {
		t.Fatal("passive checkpoint waited for an active reader")
	}
	var busy, frames, written int
	if err := conn.Raw("PRAGMA wal_checkpoint(PASSIVE)").Row().Scan(&busy, &frames, &written); err != nil || frames <= written {
		t.Fatalf("expected outstanding WAL frames: busy=%d log=%d written=%d: %v", busy, frames, written, err)
	}
	if err := reader.Rollback().Error; err != nil {
		t.Fatal(err)
	}
	CheckpointSQLite(t.Context())
	if info, err := os.Stat(path + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("periodic checkpoint should not truncate WAL: %v", err)
	}
	FlushWAL()
	if info, err := os.Stat(path + "-wal"); err != nil || info.Size() != 0 {
		t.Fatalf("backup checkpoint should truncate WAL: %v", err)
	}
}
