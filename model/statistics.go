package model

import (
	"context"
	"errors"
	"log"
	"time"

	"gorm.io/gorm"
)

type MessageStatusStats struct {
	TotalMessages int64 `json:"totalMessages"`
	ICMessages    int64 `json:"icMessages"`
	OOCMessages   int64 `json:"oocMessages"`
	TotalChars    int64 `json:"totalChars"`
	ICChars       int64 `json:"icChars"`
	OOCChars      int64 `json:"oocChars"`
}

type AttachmentStatusStats struct {
	TotalCount int64 `json:"totalCount"`
	TotalBytes int64 `json:"totalBytes"`
	ImageCount int64 `json:"imageCount"`
	ImageBytes int64 `json:"imageBytes"`
	FontCount  int64 `json:"fontCount"`
	FontBytes  int64 `json:"fontBytes"`
}

// CountActiveUsers 返回未禁用的非 BOT 注册用户数量。
func CountActiveUsers() (int64, error) {
	var count int64
	err := db.Model(&UserModel{}).
		Where("disabled = ? AND is_bot = ?", false, false).
		Count(&count).Error
	return count, err
}

// CountWorlds 返回处于激活状态的世界数量。
func CountWorlds() (int64, error) {
	var count int64
	err := db.Model(&WorldModel{}).Where("status NOT IN ?", []string{"deleted", "archived"}).Count(&count).Error
	return count, err
}

// CountChannels 返回正常状态的公共频道数量（不含私聊）。
func CountChannels() (int64, error) {
	var count int64
	// 讨论区是消息衍生的会话，不计入频道数量。
	err := db.Model(&ChannelModel{}).Where("status NOT IN ? AND is_private = ? AND COALESCE(discussion_parent_id, '') = ''", []string{ChannelStatusDeleted, ChannelStatusArchived}, false).Count(&count).Error
	return count, err
}

// CountPrivateChannels 返回正常状态的私聊频道数量。
func CountPrivateChannels() (int64, error) {
	var count int64
	err := db.Model(&ChannelModel{}).Where("status NOT IN ? AND is_private = ?", []string{ChannelStatusDeleted, ChannelStatusArchived}, true).Count(&count).Error
	return count, err
}

// CountMessages 返回未删除的消息数量。
func CountMessages() (int64, error) {
	var count int64
	err := db.Model(&MessageModel{}).Where("is_deleted = ?", false).Count(&count).Error
	return count, err
}

var (
	messageStatsSlot = make(chan struct{}, 1)
	ErrStatsBusy     = errors.New("message statistics busy")
)

func runMessageStats(ctx context.Context, conn *gorm.DB, discussion bool, query func(*gorm.DB) error) error {
	if discussion {
		return runStats(ctx, conn, "discussion_stats", 5*time.Second, query)
	}
	return runStats(ctx, conn, "message_status", 30*time.Second, query)
}

func statsQuery[T any](conn *gorm.DB, op string, query func(*gorm.DB) (T, error)) (result T, err error) {
	err = runStats(conn.Statement.Context, conn, op, 15*time.Second, func(c *gorm.DB) error {
		var e error
		result, e = query(c)
		return e
	})
	return result, err
}

// SQLite 所有重型消息统计共享一个名额；排队不占连接，整个分页过程共用一个截止时间。
func runStats(ctx context.Context, conn *gorm.DB, op string, timeout time.Duration, query func(*gorm.DB) error) error {
	if conn.Dialector.Name() != "sqlite" {
		return query(conn.WithContext(ctx))
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	wait := time.NewTimer(2 * time.Second)
	defer wait.Stop()
	select {
	case messageStatsSlot <- struct{}{}:
		defer func() { <-messageStatsSlot }()
	case <-wait.C:
		log.Printf("SQLite op=%s queue=%s busy before pool", op, time.Since(start))
		return ErrStatsBusy
	case <-ctx.Done():
		log.Printf("SQLite op=%s queue=%s canceled before pool", op, time.Since(start))
		return ctx.Err()
	}
	var err error
	if _, inTx := conn.Statement.ConnPool.(gorm.TxCommitter); inTx {
		err = query(conn.WithContext(ctx))
	} else {
		err = withSQLiteTiming(ctx, conn, op, time.Since(start), query)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func messageStatusQuery(conn *gorm.DB) *gorm.DB {
	q := conn.Model(&MessageModel{}).Where("is_deleted = ?", false)
	if conn.Dialector.Name() == "sqlite" {
		// 部分索引的谓词必须是字面量；旧库缺索引时避免按布尔索引逐行回表。
		table := "messages NOT INDEXED"
		if conn.Migrator().HasIndex(&MessageModel{}, "idx_msg_live_stats") {
			table = "messages INDEXED BY idx_msg_live_stats"
		}
		q = conn.Table(table).Where("is_deleted = 0")
	}
	length := visibleCharCountExpr("visible_char_count")
	return q.Select(`COUNT(*) AS total_messages,
		COUNT(CASE WHEN LOWER(ic_mode) = 'ooc' THEN 1 END) AS ooc_messages,
		COALESCE(SUM(` + length + `), 0) AS total_chars,
		COALESCE(SUM(CASE WHEN LOWER(ic_mode) = 'ooc' THEN ` + length + ` ELSE 0 END), 0) AS ooc_chars`)
}

// CountMessageStatusStats 返回未删除消息的总数/总字数，以及 IC/OOC 拆分。
func CountMessageStatusStats(ctx context.Context) (*MessageStatusStats, error) {
	var result MessageStatusStats
	err := runMessageStats(ctx, db, false, func(conn *gorm.DB) error {
		if sqliteStatsDB == db {
			return readSQLiteStatus(conn, &result, time.Now())
		}
		return messageStatusQuery(conn).Scan(&result).Error
	})
	if err != nil {
		return nil, err
	}
	result.ICMessages = result.TotalMessages - result.OOCMessages
	result.ICChars = result.TotalChars - result.OOCChars
	return &result, nil
}

type DiscussionMessageStats struct {
	ChannelID                                                string
	Total                                                    int64
	LastID                                                   string
	Revision                                                 int64
	CreatedAt                                                time.Time
	SenderIdentityName, SenderMemberName, Nickname, Username string
}

func discussionMessageQuery(conn *gorm.DB, ids []string) *gorm.DB {
	table := "messages"
	if conn.Dialector.Name() == "sqlite" && conn.Migrator().HasIndex(&MessageModel{}, "idx_messages_channel_created_at") {
		table += " INDEXED BY idx_messages_channel_created_at"
	}
	visible := func() *gorm.DB {
		return conn.Table(table).Where("is_deleted = ? AND (is_revoked = ? OR is_revoked IS NULL) AND is_whisper = ?", false, false, false)
	}
	counts := visible().Select("channel_id, COUNT(*) AS total").Where("channel_id IN ?", ids).Group("channel_id")
	last := visible().Select("id").Where("channel_id = totals.channel_id").Order("created_at DESC, id DESC").Limit(1)
	return conn.Table("(?) AS totals", counts).
		Select("totals.channel_id, totals.total, m.id AS last_id, m.created_at, m.sender_identity_name, m.sender_member_name, u.nickname, u.username").
		Joins("JOIN messages m ON m.id = (?)", last).
		Joins("LEFT JOIN users u ON u.id = m.user_id AND u.deleted_at IS NULL")
}

func CountDiscussionMessages(ids []string) ([]DiscussionMessageStats, error) {
	var rows []DiscussionMessageStats
	if len(ids) == 0 {
		return rows, nil
	}
	err := runMessageStats(context.Background(), db, true, func(conn *gorm.DB) error {
		if sqliteStatsDB == db {
			var err error
			rows, err = readSQLiteDiscussions(conn, ids)
			return err
		}
		return discussionMessageQuery(conn, ids).Find(&rows).Error
	})
	return rows, err
}

// WorldMessageStatistics 是单个世界内未删除消息的数量、字数与最近发言统计。
type WorldMessageStatistics struct {
	WorldID         string `gorm:"column:world_id"`
	MessageCount    int64  `gorm:"column:message_count"`
	MessageCountIC  int64  `gorm:"column:message_count_ic"`
	MessageCountOOC int64  `gorm:"column:message_count_ooc"`
	Chars           int64  `gorm:"column:total_chars"`
	CharsIC         int64  `gorm:"column:ic_chars"`
	CharsOOC        int64  `gorm:"column:ooc_chars"`
	LastActiveAt    int64  `gorm:"column:last_active_at"`
}

// CountWorldMessages 汇总指定正常世界的非私聊消息，包含归档频道与归档消息。
func CountWorldMessages(conn *gorm.DB, worldIDs []string) ([]WorldMessageStatistics, error) {
	if len(worldIDs) == 0 {
		return nil, nil
	}
	return statsQuery(conn, "admin_world_stats", func(c *gorm.DB) ([]WorldMessageStatistics, error) {
		return countWorldMessages(c, worldIDs)
	})
}

func worldMessageStatisticsQuery(conn *gorm.DB, worldIDs []string) *gorm.DB {
	lenExpr := visibleCharCountExpr("m.visible_char_count")
	modeExpr := "LOWER(COALESCE(NULLIF(m.ic_mode, ''), 'ic'))"
	lastActiveExpr := "MAX(m.created_at) AS last_message_at"
	if conn.Dialector.Name() == "sqlite" {
		// 先转换再取最大值，避免历史消息的时区和日期字符串格式影响排序。
		lastActiveExpr = "COALESCE(CAST(ROUND((MAX(julianday(m.created_at)) - 2440587.5) * 86400000) AS BIGINT), 0) AS last_active_at"
	}

	return conn.Table("channels AS c").
		Select(
			"c.world_id AS world_id, "+
				"COUNT(*) AS message_count, "+
				"SUM(CASE WHEN "+modeExpr+" = 'ooc' THEN 0 ELSE 1 END) AS message_count_ic, "+
				"SUM(CASE WHEN "+modeExpr+" = 'ooc' THEN 1 ELSE 0 END) AS message_count_ooc, "+
				"COALESCE(SUM("+lenExpr+"), 0) AS total_chars, "+
				"COALESCE(SUM(CASE WHEN "+modeExpr+" = 'ooc' THEN 0 ELSE "+lenExpr+" END), 0) AS ic_chars, "+
				"COALESCE(SUM(CASE WHEN "+modeExpr+" = 'ooc' THEN "+lenExpr+" ELSE 0 END), 0) AS ooc_chars, "+
				lastActiveExpr,
		).
		Joins(worldStatsMessageJoin(conn)).
		Where("c.world_id IN ? AND c.is_private = ? AND c.status IN ? AND m.is_deleted = ?",
			worldIDs, false, []string{ChannelStatusActive, ChannelStatusArchived}, false).
		Group("c.world_id")
}

func countWorldMessages(conn *gorm.DB, worldIDs []string) ([]WorldMessageStatistics, error) {
	query := worldMessageStatisticsQuery(conn, worldIDs)
	if _, inTx := conn.Statement.ConnPool.(gorm.TxCommitter); !inTx && conn.Dialector.Name() == "sqlite" {
		var rows []WorldMessageStatistics
		err := withSQLiteScanResult(conn, query, func(db *gorm.DB) error {
			return db.Raw("SELECT * FROM temp.sealchat_scan_result").Scan(&rows).Error
		})
		return rows, err
	}
	var messageRows []struct {
		WorldMessageStatistics
		LastMessageAt *time.Time `gorm:"column:last_message_at"`
	}
	if err := query.Scan(&messageRows).Error; err != nil {
		return nil, err
	}
	rows := make([]WorldMessageStatistics, 0, len(messageRows))
	for _, row := range messageRows {
		// 沿用驱动解析的时区，避免 MySQL 会话时区与连接 loc 不一致时发生偏移。
		if row.LastMessageAt != nil && !row.LastMessageAt.IsZero() {
			row.LastActiveAt = row.LastMessageAt.UnixMilli()
		}
		rows = append(rows, row.WorldMessageStatistics)
	}
	return rows, nil
}

// CountAttachments 返回正式附件数量（不含临时附件）。
func CountAttachments() (int64, error) {
	var count int64
	err := db.Model(&AttachmentModel{}).Where("is_temp = ?", false).Count(&count).Error
	return count, err
}

// SumAttachmentSizes 返回正式附件总大小（不含临时附件）。
func SumAttachmentSizes() (int64, error) {
	var total int64
	err := db.Model(&AttachmentModel{}).
		Where("is_temp = ?", false).
		Select("COALESCE(SUM(size), 0)").
		Scan(&total).Error
	return total, err
}

// CountAttachmentStatusStats 返回正式图片附件与平台字体资源的数量/大小统计。
func CountAttachmentStatusStats() (*AttachmentStatusStats, error) {
	type attachmentResult struct {
		ImageCount int64 `gorm:"column:image_count"`
		ImageBytes int64 `gorm:"column:image_bytes"`
	}
	type fontResult struct {
		FontCount int64 `gorm:"column:font_count"`
		FontBytes int64 `gorm:"column:font_bytes"`
	}

	var attachment attachmentResult
	if err := db.Model(&AttachmentModel{}).
		Where("is_temp = ?", false).
		Select(
			"COALESCE(SUM(CASE WHEN LOWER(COALESCE(mime_type, '')) LIKE 'image/%' THEN 1 ELSE 0 END), 0) AS image_count, " +
				"COALESCE(SUM(CASE WHEN LOWER(COALESCE(mime_type, '')) LIKE 'image/%' THEN size ELSE 0 END), 0) AS image_bytes",
		).
		Scan(&attachment).Error; err != nil {
		return nil, err
	}

	var font fontResult
	if err := db.Model(&PlatformFontAsset{}).
		Where("status = ?", PlatformFontStatusReady).
		Select(
			"COALESCE(SUM(CASE WHEN storage_file_count > 0 THEN storage_file_count ELSE 1 END), 0) AS font_count, " +
				"COALESCE(SUM(CASE WHEN storage_total_bytes > 0 THEN storage_total_bytes ELSE source_size END), 0) AS font_bytes",
		).
		Scan(&font).Error; err != nil {
		return nil, err
	}

	return &AttachmentStatusStats{
		TotalCount: attachment.ImageCount + font.FontCount,
		TotalBytes: attachment.ImageBytes + font.FontBytes,
		ImageCount: attachment.ImageCount,
		ImageBytes: attachment.ImageBytes,
		FontCount:  font.FontCount,
		FontBytes:  font.FontBytes,
	}, nil
}
