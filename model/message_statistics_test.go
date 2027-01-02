package model

import (
	"context"
	"strings"
	"testing"
	"time"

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
	prevStats := sqliteStatsDB
	db = conn
	t.Cleanup(func() {
		db = prev
		sqliteStatsDB = prevStats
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

func TestMessageStatisticsAdminWorldPlan(t *testing.T) {
	initChannelLatestReadTestDB(t)
	plan := statsPlan(t, db, worldMessageStatisticsQuery(db, []string{"w", "w2"}))
	if !strings.Contains(plan, "idx_messages_channel_created_at (channel_id=?)") || strings.Contains(plan, "TEMP B-TREE") {
		t.Fatal(plan)
	}
}

func TestMessageStatisticsAdminWorldInterrupt(t *testing.T) {
	conn := statsTestDB(t)
	if err := conn.Exec(`CREATE VIEW channels AS
		WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<10000000)
		SELECT 'c' AS id, 'w' AS world_id, 0 AS is_private, 'active' AS status, max(i) AS last FROM n`).Error; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := CountWorldMessages(conn.WithContext(ctx), []string{"w"}); err != context.DeadlineExceeded || time.Since(start) > 2*time.Second {
		t.Fatalf("expected interrupted aggregate, elapsed=%s err=%v", time.Since(start), err)
	}
	if err := conn.Exec("DROP VIEW channels").Error; err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec(`CREATE VIEW channels AS SELECT 'c' AS id, 'w' AS world_id, 0 AS is_private, 'active' AS status`).Error; err != nil {
		t.Fatal(err)
	}
	rows, err := CountWorldMessages(conn, []string{"w"})
	if err != nil || len(rows) != 1 || rows[0].MessageCount != 4 || rows[0].MessageCountIC != 3 || rows[0].CharsIC != 3 || rows[0].CharsOOC != 5 {
		t.Fatalf("reuse after cancellation: rows=%+v err=%v", rows, err)
	}
}

func TestInputStatsPlansAndOverview(t *testing.T) {
	initMessageWhisperRecipientTestDB(t)
	if err := ensureInputStatsPeriodIndex(); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	f := InputStatsFilter{StartTime: &start}
	personal := buildInputStatsMessageQuery(db, "u", f, "m.id, m.created_at").
		Where("(m.created_at, m.id) > (?, ?)", start, "id").Order("m.created_at, m.id")
	period := applyInputStatsMessageRules(db.Table(inputStatsTable(db, false)).Select("m.id"), f, "m.").
		Where("m.created_at < ?", start.AddDate(0, 1, 0)).Order("m.created_at, m.id")
	world := worldStatsMessageQuery(db, "w", false).Select("m.id")
	for index, query := range map[string]*gorm.DB{
		"idx_msg_user_created_id (user_id=?":            personal,
		"idx_messages_created_at (created_at>":          period,
		"idx_messages_channel_created_at (channel_id=?": world,
	} {
		plan := statsPlan(t, db, query)
		if !strings.Contains(plan, index) || strings.Contains(plan, "idx_msg_deleted") {
			t.Fatal(index, plan)
		}
	}
	for i, d := range []time.Duration{0, 30 * time.Minute, 61 * time.Minute, 61*time.Minute + 30*time.Second} {
		if err := db.Exec(`INSERT INTO messages(id, user_id, created_at, visible_char_count, is_deleted, is_revoked)
			VALUES (?, 'u', ?, 10, 0, 0)`, i, start.Add(d)).Error; err != nil {
			t.Fatal(err)
		}
	}
	reads := 0
	if err := db.Callback().Query().Before("gorm:query").Register("test:input_read", func(*gorm.DB) { reads++ }); err != nil {
		t.Fatal(err)
	}
	got, err := UserInputStatsOverall("u", f)
	if err != nil || reads != 1 || got.TotalChars != 40 || got.TotalMessages != 4 || got.RunningMinutes != 31 || got.TypingSpeed != 40.0/30.5 {
		t.Fatalf("overview=%+v reads=%d err=%v", got, reads, err)
	}
	bundle, err := UserInputStatsSessionsWithOverview("u", f)
	if err != nil || reads != 2 || len(bundle.Messages) != 4 || *bundle.Overview != *got {
		t.Fatalf("bundle=%+v reads=%d err=%v", bundle, reads, err)
	}
	if err := db.Exec("DROP INDEX idx_msg_user_created_id").Error; err != nil {
		t.Fatal(err)
	}
	if again, err := UserInputStatsOverall("u", f); err != nil || *again != *got {
		t.Fatal(again, err)
	}
}

func TestInputStatsSharedBudget(t *testing.T) {
	conn := statsTestDB(t)
	pool, _ := conn.DB()
	pool.SetMaxOpenConns(4)
	err := runMessageStats(t.Context(), conn, false, func(*gorm.DB) error {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		if _, err := CountWorldMessageStats(conn.WithContext(ctx), "w", false); err != context.DeadlineExceeded {
			t.Fatalf("world did not queue: %v", err)
		}
		if pool.Stats().InUse != 1 || pool.Stats().OpenConnections != 1 {
			t.Fatalf("queued stats acquired a connection: %+v", pool.Stats())
		}
		return conn.Exec("SELECT 1").Error
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInputStatsDailyReuse(t *testing.T) {
	initMessageWhisperRecipientTestDB(t)
	if err := initInputStatsDays(db); err != nil {
		t.Fatal(err)
	}
	loc := time.FixedZone("viewer", 8*3600)
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	pq := InputStatsPeriodQuery{Start: start, End: start.AddDate(0, 0, 7), DayLocation: loc}
	for i := 0; i <= 7; i++ {
		pq.DayBounds = append(pq.DayBounds, start.AddDate(0, 0, i))
	}
	for i, d := range []time.Duration{23*time.Hour + 55*time.Minute, 24*time.Hour + 5*time.Minute, 24*time.Hour + 15*time.Minute, 6 * 24 * time.Hour} {
		if err := db.Exec(`INSERT INTO messages(id, user_id, created_at, visible_char_count, ic_mode, is_deleted, is_revoked)
			VALUES (?, 'u', ?, 10, 'ic', 0, 0)`, i, start.Add(d).Local()).Error; err != nil {
			t.Fatal(err)
		}
	}
	scans := 0
	if err := db.Callback().Query().After("gorm:query").Register("test:period_scan", func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "FROM messages AS m") {
			scans++
		}
	}); err != nil {
		t.Fatal(err)
	}
	check := func(q InputStatsPeriodQuery, wantScans int) InputStatsPeriodTotals {
		t.Helper()
		scans = 0
		got, err := InputStatsPeriodAggregate(q)
		if err != nil || scans != wantScans || got["u"] == nil {
			t.Fatalf("scans=%d want=%d totals=%v err=%v", scans, wantScans, got, err)
		}
		q.DayBounds = nil
		want, err := InputStatsPeriodAggregate(q)
		if err != nil || *got["u"] != *want["u"] {
			t.Fatalf("daily=%+v direct=%+v err=%v", got["u"], want["u"], err)
		}
		return *got["u"]
	}
	if got := check(pq, 1); got.ActiveDays != 3 || got.ActiveMinutes != 20 || got.TypingSpeed != 2 {
		t.Fatal(got)
	}
	check(pq, 0)
	day := pq
	day.End, day.DayBounds = pq.DayBounds[1], pq.DayBounds[:2]
	check(day, 0)
	tx := db.Begin()
	if err := tx.Exec("UPDATE messages SET is_revoked=1 WHERE id='0'").Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback().Error; err != nil {
		t.Fatal(err)
	}
	check(pq, 0)
	if err := db.Exec("UPDATE messages SET created_at=?, visible_char_count=100 WHERE id='3'", start.Add(time.Hour).Local()).Error; err != nil {
		t.Fatal(err)
	}
	if got := check(pq, 2); got.TotalChars != 130 || got.ActiveDays != 2 {
		t.Fatal(got)
	}
	for _, stmt := range []string{
		"UPDATE messages SET is_imported=1 WHERE id='2'",
		"UPDATE messages SET is_revoked=1 WHERE id='0'",
		"DELETE FROM messages WHERE id='1'",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
		check(pq, 1)
	}
	pq.ICMode = "ic"
	check(pq, 1)
}

func TestMessageStatisticsIncremental(t *testing.T) {
	conn := statsTestDB(t)
	addStatsIndexes(t, conn)
	if err := initSQLiteMessageStats(conn); err != nil {
		t.Fatal(err)
	}
	if plan := statsPlan(t, conn, sqliteDiscussionQuery(conn, []string{"c", "other"})); strings.Contains(plan, "idx_msg_deleted") ||
		strings.Contains(plan, "SCAN m\n") || strings.Count(plan, "idx_messages_channel_created_at (channel_id=?)") != 2 {
		t.Fatal(plan)
	}
	check := func() {
		t.Helper()
		var direct MessageStatusStats
		if err := messageStatusQuery(conn).Scan(&direct).Error; err != nil {
			t.Fatal(err)
		}
		direct.ICMessages = direct.TotalMessages - direct.OOCMessages
		direct.ICChars = direct.TotalChars - direct.OOCChars
		got, err := CountMessageStatusStats(t.Context())
		if err != nil || *got != direct {
			t.Fatalf("status: %+v, want %+v: %v", got, direct, err)
		}
		ids := []string{"c", "other"}
		var want []DiscussionMessageStats
		if err := discussionMessageQuery(conn, ids).Find(&want).Error; err != nil {
			t.Fatal(err)
		}
		for range 2 {
			rows, err := CountDiscussionMessages(ids)
			if err != nil || len(rows) != len(want) {
				t.Fatalf("rows: %+v, want %+v: %v", rows, want, err)
			}
			for i, row := range rows {
				w := want[i]
				if row.ChannelID != w.ChannelID || row.Total != w.Total || row.LastID != w.LastID || row.Nickname != w.Nickname {
					t.Fatalf("got %+v, want %+v", row, w)
				}
			}
		}
	}
	check()
	check()
	for _, sql := range []string{
		`INSERT INTO users(id,nickname) VALUES ('u','first')`,
		`INSERT INTO messages(id,channel_id,created_at,ic_mode,visible_char_count,user_id) VALUES
			('z','c','2026-01-01','Ooc',17,'u'), ('x','c','2025-01-01','ic',11,'u'), ('t','other','2026-01-01','ic',1,NULL)`,
		`UPDATE users SET nickname='renamed'`,
		`UPDATE messages SET is_revoked=1 WHERE id='z'`,
		`UPDATE messages SET is_revoked=NULL, is_whisper=1 WHERE id='z'`,
		`UPDATE messages SET is_whisper=0, channel_id='other', ic_mode='IC', visible_char_count=-5 WHERE id='z'`,
		`UPDATE messages SET is_deleted=1 WHERE channel_id='c'`,
		`UPDATE messages SET is_deleted=0, visible_char_count=10 WHERE channel_id='c'`,
		`UPDATE messages SET created_at='2027-01-01' WHERE id='a'`,
		`DELETE FROM messages WHERE id IN ('a','z')`,
	} {
		if err := conn.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
		check()
	}
	tx := conn.Begin()
	if err := tx.Exec("DELETE FROM messages").Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback().Error; err != nil {
		t.Fatal(err)
	}
	check()
	if err := conn.Exec("DROP TRIGGER msg_stats_delete_v1").Error; err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec("DELETE FROM messages WHERE channel_id='c'").Error; err != nil {
		t.Fatal(err)
	}
	if err := initSQLiteMessageStats(conn); err != nil {
		t.Fatal(err)
	}
	check()
	check()
}

func TestMessageStatisticsDiscardStaleDiscussion(t *testing.T) {
	conn := statsTestDB(t)
	addStatsIndexes(t, conn)
	if err := initSQLiteMessageStats(conn); err != nil {
		t.Fatal(err)
	}
	injected := false
	if err := conn.Callback().Raw().Before("gorm:raw").Register("test:revoke", func(tx *gorm.DB) {
		if !injected && strings.Contains(tx.Statement.SQL.String(), "INTO discussion_message_stats") {
			injected = true
			if err := tx.Session(&gorm.Session{NewDB: true}).Exec("UPDATE messages SET is_revoked=1 WHERE id='b'").Error; err != nil {
				t.Fatal(err)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"b", "a", "a"} {
		rows, err := CountDiscussionMessages([]string{"c"})
		if err != nil || !injected || len(rows) != 1 || rows[0].LastID != want || (rows[0].Revision == 0) != (i == 2) {
			t.Fatalf("round %d: %+v, %v", i, rows, err)
		}
	}
}

func TestMessageStatisticsCalibration(t *testing.T) {
	conn := statsTestDB(t)
	addStatsIndexes(t, conn)
	if err := initSQLiteMessageStats(conn); err != nil {
		t.Fatal(err)
	}
	// 模拟一致快照读取结束、校准短写入之前提交的消息。
	injected := false
	if err := conn.Callback().Raw().Before("gorm:raw").Register("test:interleave", func(tx *gorm.DB) {
		if !injected && strings.HasPrefix(tx.Statement.SQL.String(), "UPDATE message_status_stats SET total_messages") {
			injected = true
			if err := tx.Session(&gorm.Session{NewDB: true}).Exec(`INSERT INTO messages(id,ic_mode,visible_char_count) VALUES ('n','ooc',7)`).Error; err != nil {
				t.Fatal(err)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var result MessageStatusStats
	if err := readSQLiteStatus(conn, &result, now); err != nil || !injected || result.TotalMessages != 4 {
		t.Fatal(result, err)
	}
	for _, at := range []time.Time{now, now.Add(25 * time.Hour), now.Add(26 * time.Hour)} {
		if at.Equal(now.Add(25 * time.Hour)) {
			if err := conn.Exec("UPDATE message_status_stats SET total_messages=99").Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := readSQLiteStatus(conn, &result, at); err != nil || result.TotalMessages != 5 || result.OOCChars != 12 {
			t.Fatal(result, err)
		}
	}
}

func BenchmarkInputStatsMonth(b *testing.B) {
	conn := statsTestDB(b)
	prev := dailyStats
	b.Cleanup(func() { dailyStats = prev })
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	pq := InputStatsPeriodQuery{Start: start, End: start.AddDate(0, 0, 30), DayLocation: time.Local}
	for i := 0; i <= 30; i++ {
		pq.DayBounds = append(pq.DayBounds, start.AddDate(0, 0, i))
	}
	if err := conn.Exec("ALTER TABLE messages ADD COLUMN is_imported INTEGER DEFAULT 0").Error; err != nil {
		b.Fatal(err)
	}
	if err := conn.Exec(`WITH RECURSIVE seq(n) AS (VALUES(0) UNION ALL SELECT n+1 FROM seq WHERE n<449999)
		INSERT INTO messages(id,user_id,created_at,visible_char_count,is_revoked)
		SELECT 'm'||n, 'u'||(n%100), datetime('2026-12-01','+'||(n/15000)||' days','+'||(n%15000)||' seconds')||?, 10, 0 FROM seq`,
		start.Format("-07:00")).Error; err != nil {
		b.Fatal(err)
	}
	if err := ensureInputStatsPeriodIndex(); err != nil {
		b.Fatal(err)
	}
	if err := initInputStatsDays(conn); err != nil {
		b.Fatal(err)
	}
	load := func(b *testing.B) {
		got, err := InputStatsPeriodAggregate(pq)
		if err != nil || len(got) != 100 || got["u0"].TotalMessages != 4500 || got["u0"].ActiveDays != 30 {
			b.Fatalf("users=%d u0=%+v err=%v", len(got), got["u0"], err)
		}
	}
	load(b)
	for _, mode := range []string{"cold", "cached", "one_day_changed"} {
		b.Run(mode, func(b *testing.B) {
			for range b.N {
				switch mode {
				case "cold":
					clear(dailyStats.entries)
				case "one_day_changed":
					if err := conn.Exec("UPDATE messages SET visible_char_count=visible_char_count+1 WHERE id='m449999'").Error; err != nil {
						b.Fatal(err)
					}
				}
				load(b)
			}
		})
	}
}

func BenchmarkMessageStatisticsMillion(b *testing.B) {
	conn := statsTestDB(b)
	if err := conn.Exec(`WITH RECURSIVE data(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM data WHERE n<1000000)
		INSERT INTO messages(id,channel_id,created_at,ic_mode,visible_char_count)
		SELECT CAST(n AS TEXT), 'ch-' || (n % 1000), '2026-01-01', 'ic', 10 FROM data`).Error; err != nil {
		b.Fatal(err)
	}
	addStatsIndexes(b, conn)
	if err := initSQLiteMessageStats(conn); err != nil {
		b.Fatal(err)
	}
	b.Run("calibrate", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var result MessageStatusStats
			if err := readSQLiteStatus(conn, &result, time.Now().AddDate(0, 0, i+1)); err != nil || result.TotalMessages != 1000004 || result.TotalChars != 10000008 {
				b.Fatal(result, err)
			}
		}
	})
	if _, err := CountMessageStatusStats(b.Context()); err != nil {
		b.Fatal(err)
	}
	b.Run("incremental", func(b *testing.B) {
		for range b.N {
			if result, err := CountMessageStatusStats(b.Context()); err != nil || result.TotalMessages != 1000004 {
				b.Fatal(result, err)
			}
		}
	})
	for _, name := range []string{"cold_discussions", "warm_discussions"} {
		b.Run(name, func(b *testing.B) {
			for range b.N {
				if name == "cold_discussions" {
					if err := conn.Exec("DELETE FROM discussion_message_stats").Error; err != nil {
						b.Fatal(err)
					}
				}
				rows, err := CountDiscussionMessages([]string{"ch-1", "ch-2", "ch-3"})
				if err != nil || len(rows) != 3 || rows[0].Total != 1000 {
					b.Fatal(rows, err)
				}
			}
		})
	}
}
