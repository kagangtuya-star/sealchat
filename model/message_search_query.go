package model

import (
	"context"
	"database/sql"

	"gorm.io/gorm"
)

// go-sqlite v1.21.2 在 QueryContext 返回后就停止监听取消，耗时的扫描却在
// Rows.Next 中执行。用 ExecContext 运行扫描，只暂存一行计数或一页 ID。
func withSQLiteSearchResult(selection *gorm.DB, read func(*gorm.DB) error) error {
	ctx := selection.Statement.Context
	return selection.Session(&gorm.Session{NewDB: true}).Connection(func(conn *gorm.DB) error {
		// ReadOnly 避免 _txlock=immediate 抢主库写锁。连接获取和查询都受 ctx
		// 约束，事务由本函数同步回滚，确保连接归还前临时表已清理。
		tx := conn.WithContext(context.WithoutCancel(ctx)).Begin(&sql.TxOptions{ReadOnly: true})
		if tx.Error != nil {
			return tx.Error
		}
		defer tx.Rollback()
		db := tx.WithContext(ctx)
		if err := db.Exec("CREATE TEMP TABLE sealchat_search_result AS ?", selection).Error; err != nil {
			return err
		}
		return read(db)
	})
}

func CountMessageSearchResults(query *gorm.DB, total *int64) error {
	q := query.Session(&gorm.Session{})
	if q.Dialector.Name() != "sqlite" {
		return q.Count(total).Error
	}
	return withSQLiteSearchResult(q.Select("COUNT(*) AS total"), func(db *gorm.DB) error {
		return db.Raw("SELECT total FROM temp.sealchat_search_result").Row().Scan(total)
	})
}

func FindMessageSearchPage(page *gorm.DB, messages *[]*MessageModel) error {
	load := func(q *gorm.DB) error {
		return q.Preload("User", func(tx *gorm.DB) *gorm.DB {
			return tx.Select("id, username, nickname, avatar, is_bot")
		}).Preload("Member", func(tx *gorm.DB) *gorm.DB {
			return tx.Select("id, nickname, channel_id, user_id")
		}).Find(messages).Error
	}
	if page.Dialector.Name() != "sqlite" {
		return load(page)
	}
	return withSQLiteSearchResult(page.Select("id AS message_id"), func(db *gorm.DB) error {
		// 同一快照内按临时表的插入顺序取回原始列，保留时间类型和分页顺序。
		return load(db.Table("temp.sealchat_search_result AS page").Select("messages.*").
			Joins("CROSS JOIN messages ON messages.id = page.message_id").Order("page.rowid"))
	})
}
