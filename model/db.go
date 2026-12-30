package model

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	//"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"sealchat/utils"
)

// 注: 所有时间戳使用 time.Now().UnixMilli()

var db *gorm.DB
var dbDriver string
var sqliteFTSReady bool
var sqliteVacuumMu sync.Mutex
var lastDBWriteUnixMilli atomic.Int64
var sqliteDBFilePath atomic.Value
var sqliteHistoryIndexesDB *gorm.DB

const (
	sqliteAutoVacuumNone        = 0
	sqliteAutoVacuumFull        = 1
	sqliteAutoVacuumIncremental = 2
)

type StringPKBaseModel struct {
	ID        string     `gorm:"primary_key" json:"id"`
	CreatedAt time.Time  `json:"createdAt,omitempty"`
	UpdatedAt time.Time  `json:"updatedAt,omitempty"`
	DeletedAt *time.Time `sql:"index" json:"deletedAt,omitempty"`
}

func (m *StringPKBaseModel) Init() {
	id := utils.NewID()
	m.ID = id
	m.CreatedAt = time.Now()
	m.UpdatedAt = time.Now()
	m.DeletedAt = nil
}

func (m *StringPKBaseModel) GetID() string {
	return m.ID
}

func (m *StringPKBaseModel) BeforeCreate(tx *gorm.DB) error {
	if m.ID == "" {
		m.Init()
	}
	return nil
}

func DBInit(cfg *utils.AppConfig) {
	if cfg == nil {
		panic("配置不可为空")
	}
	dbInitStartedAt := time.Now()
	phaseStartedAt := dbInitStartedAt
	logPhase := func(name string) {
		log.Printf("[数据库] DBInit 阶段完成: %s，用时 %s", name, time.Since(phaseStartedAt))
		phaseStartedAt = time.Now()
	}
	dsn := cfg.DSN
	resetSQLiteFTSState()
	resetPostgresFTSState()
	var err error
	var dialector gorm.Dialector
	var isSQLite bool
	sqliteCfg := cfg.SQLite

	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		dbDriver = "postgres"
		sqliteDBFilePath.Store("")
		dialector = postgres.Open(dsn)
	} else if strings.HasPrefix(dsn, "mysql://") || strings.Contains(dsn, "@tcp(") {
		dbDriver = "mysql"
		sqliteDBFilePath.Store("")
		dsn = strings.TrimLeft(dsn, "mysql://")
		dialector = mysql.Open(dsn)
	} else if strings.HasSuffix(dsn, ".db") || strings.HasPrefix(dsn, "file:") || strings.HasPrefix(dsn, ":memory:") {
		sqliteDBFilePath.Store(extractSQLiteFilePath(dsn))
		dsn = ensureSQLiteDSNPath(dsn)
		if sqliteCfg.TxLockImmediate && !strings.Contains(strings.ToLower(dsn), "_txlock=") {
			if strings.Contains(dsn, "?") {
				dsn += "&_txlock=immediate"
			} else {
				dsn += "?_txlock=immediate"
			}
		}
		dbDriver = "sqlite"
		dialector = sqlite.Open(dsn)
		isSQLite = true
	} else {
		panic("无法识别的数据库类型，请检查DSN格式")
	}

	gormCfg := &gorm.Config{}
	if isSQLite {
		gormCfg.SkipDefaultTransaction = true
	}

	db, err = gorm.Open(dialector, gormCfg)
	if err != nil {
		panic("连接数据库失败")
	}
	registerDBWriteActivityCallbacks(db)

	if isSQLite {
		applySQLitePragmas(db, sqliteCfg)
		applySQLiteConnPool(db, sqliteCfg)
		ensureSQLiteAutoVacuum(db)
	}
	logPhase("连接与基础配置")

	if err := EnsureSchemaMigrationTable(db); err != nil {
		panic(fmt.Sprintf("初始化数据库迁移记录表失败: %v", err))
	}

	// Clean legacy duplicates before AutoMigrate restores the users unique index.
	if err := RunSchemaMigration(db, "users_duplicate_cleanup_v1", func() error {
		if !db.Migrator().HasTable(&UserModel{}) {
			return nil
		}
		return UsersDuplicateRemove()
	}); err != nil {
		log.Printf("清理重复用户失败: %v", err)
	}
	if err := migrateMessageQuoteConstraint(db); err != nil {
		log.Printf("清理消息 quote 外键失败: %v", err)
	}
	logPhase("迁移记录与前置修复")

	db.AutoMigrate(&ChannelModel{})
	if err := db.AutoMigrate(&ChannelPresentation{}); err != nil {
		panic(fmt.Sprintf("初始化频道演出数据表失败: %v", err))
	}
	if err := db.AutoMigrate(&ChannelDiscussionModel{}, &ChannelDiscussionFollowModel{}); err != nil {
		panic(fmt.Sprintf("初始化讨论区数据表失败: %v", err))
	}
	db.AutoMigrate(&GuildModel{})
	db.AutoMigrate(&WorldGlassPresetModel{}, &WorldGlassStateModel{}, &WorldGlassTriggerModel{})
	if err := db.AutoMigrate(&WorldForegroundPreset{}, &WorldForegroundState{}, &WorldForegroundTrigger{}, &ForegroundMedia{}); err != nil {
		panic(fmt.Sprintf("初始化玻璃前景数据表失败: %v", err))
	}
	if err := db.AutoMigrate(&WorldParticlePreset{}, &WorldParticleState{}, &WorldParticleTrigger{}, &ParticleAsset{}); err != nil {
		panic(fmt.Sprintf("初始化粒子特效数据表失败: %v", err))
	}
	db.AutoMigrate(&MessageModel{})
	if err := db.AutoMigrate(&LogProjectModel{}, &LogRouteAliasModel{}, &LogMessageExclusionModel{}, &LogBookmarkModel{}); err != nil {
		panic(fmt.Sprintf("初始化 LOG 工程数据表失败: %v", err))
	}
	if err := db.AutoMigrate(&LogStylePackageModel{}, &LogStyleVersionModel{}, &LogStyleAssetModel{}, &LogProjectStyleBindingModel{}, &LogJobModel{}, &LogReleaseModel{}, &LogReleaseNodeModel{}, &LogReleaseAssetModel{}, &LogAssetReferenceModel{}, &MessageMutationPreviewModel{}, &MessageMutationItemModel{}, &MessageMutationResultModel{}, &MessageOperationModel{}); err != nil {
		panic(fmt.Sprintf("初始化 LOG 工作流数据表失败: %v", err))
	}
	db.AutoMigrate(&MessageAttachmentModel{}, &ChannelMessageAttachmentBackfillState{})
	db.AutoMigrate(&MessageVisibleCharCountBackfillState{})
	db.AutoMigrate(&MessageWhisperRecipientModel{})
	if err := MigrateLogSourceVersions(db); err != nil {
		panic(fmt.Sprintf("初始化 LOG 消息版本失败: %v", err))
	}
	db.AutoMigrate(&MessageDiceRollModel{})
	db.AutoMigrate(&MessageEditHistoryModel{})
	db.AutoMigrate(&MessageArchiveLogModel{})
	db.AutoMigrate(&MessageReactionModel{}, &MessageReactionCountModel{})
	if err := db.AutoMigrate(&MessageFavoriteModel{}, &MessageFavoriteNoteModel{}, &MessageFavoriteTagModel{}, &MessageFavoriteTagLinkModel{}); err != nil {
		panic(fmt.Sprintf("初始化消息收藏数据表失败: %v", err))
	}
	db.AutoMigrate(&UserModel{})
	db.AutoMigrate(&AccessTokenModel{})
	if err := db.AutoMigrate(&PersonalAPIKeyModel{}); err != nil {
		panic(fmt.Sprintf("初始化个人 API Key 数据表失败: %v", err))
	}
	if err := db.AutoMigrate(&MCPOAuthGrantModel{}); err != nil {
		panic(fmt.Sprintf("初始化 MCP OAuth 数据表失败: %v", err))
	}
	if err := db.AutoMigrate(&ExternalAuthSiteModel{}); err != nil {
		panic(fmt.Sprintf("初始化外站登录数据表失败: %v", err))
	}
	db.AutoMigrate(&AppNotificationInstanceModel{}, &AppNotificationDeviceModel{}, &AppNotificationPreferenceModel{})
	db.AutoMigrate(&MemberModel{})
	db.AutoMigrate(&AttachmentModel{})
	if err := db.AutoMigrate(&ChannelAttachment{}, &ChannelAttachmentCleanup{}); err != nil {
		panic(fmt.Sprintf("初始化频道附件数据表失败: %v", err))
	}
	if err := autoMigrateTheaterModels(db); err != nil {
		panic(fmt.Sprintf("初始化 Theater 数据表失败: %v", err))
	}
	if err := RunSchemaMigration(db, "theater_legacy_fields_v1", func() error {
		return migrateTheaterLegacyFields(db)
	}); err != nil {
		panic(fmt.Sprintf("迁移 Theater 历史字段失败: %v", err))
	}
	db.AutoMigrate(&ChannelAttachmentImageLayoutModel{})
	db.AutoMigrate(&MentionModel{})
	db.AutoMigrate(&TimelineModel{})
	db.AutoMigrate(&TimelineUserLastRecordModel{})
	db.AutoMigrate(&UserEmojiModel{})
	db.AutoMigrate(&BotTokenModel{})
	db.AutoMigrate(&BotOneBotConfigModel{})
	db.AutoMigrate(&OneBotIDMappingModel{})
	db.AutoMigrate(&ChannelLatestReadModel{})
	db.AutoMigrate(&SharedChannelIdentityModel{}, &SharedChannelIdentityWorldPresentationModel{}, &SharedChannelIdentitySyncRetryModel{}, &ChannelIdentityModel{})
	db.AutoMigrate(&ChannelCharacterRemarkModel{})
	if err := RunSchemaMigration(db, "shared_channel_identity_world_scope_v1", MigrateSharedChannelIdentityWorldScope); err != nil {
		log.Printf("迁移共享角色世界作用域失败: %v", err)
	}
	db.AutoMigrate(&ChannelIdentityVariantModel{})
	if err := RunSchemaMigration(db, "theater_presentation_cleanup_v1", func() error {
		return cleanupUnsupportedTheaterPresentations(db)
	}); err != nil {
		log.Printf("cleanup unsupported theater presentations failed: %v", err)
	}
	db.AutoMigrate(&ChannelIdentityModeConfigModel{})
	if err := db.AutoMigrate(&ChannelWorkbenchModel{}, &ChannelWorkbenchDesign{}); err != nil {
		panic(fmt.Sprintf("migrate workbench tables: %v", err))
	}
	if err := RunSchemaMigration(db, "channel_workbench_designs_v1", func() error {
		return BackfillWorkbenchDesigns(db)
	}); err != nil {
		panic(fmt.Sprintf("backfill workbench designs: %v", err))
	}
	db.AutoMigrate(&CharacterCardModel{})
	db.AutoMigrate(&CharacterCardTemplateModel{})
	db.AutoMigrate(&PlatformCharacterCardTemplateModel{})
	db.AutoMigrate(&CharacterCardTemplateBindingModel{})
	db.AutoMigrate(&WorldCharacterCardTemplateBindingModel{})
	db.AutoMigrate(&CharacterCardAvatarBindingModel{})
	db.AutoMigrate(&ChannelCharacterSnapshotSettingsModel{}, &ChannelCharacterSnapshotPreferenceModel{}, &ChannelCharacterSnapshotModel{})
	db.AutoMigrate(&ChannelAvatarCardSettingsModel{}, &WorldCharacterStateModel{})
	db.AutoMigrate(&ChannelIdentityFolderModel{}, &ChannelIdentityFolderMemberModel{}, &ChannelIdentityFolderFavoriteModel{})
	db.AutoMigrate(&GalleryCollection{}, &GalleryItem{})
	db.AutoMigrate(&AudioAsset{}, &AudioFolder{}, &AudioImportJobModel{}, &AudioScene{}, &AudioPlaybackState{}, &AudioUserQuotaOverride{}, &NetworkMusicState{})
	db.AutoMigrate(&SoundboardCopyJob{})
	if err := MigrateTTS(db); err != nil {
		panic(fmt.Sprintf("初始化语音与 AI 用量数据表失败: %v", err))
	}
	db.AutoMigrate(&AIUserQuotaOverrideModel{})
	db.AutoMigrate(&PlatformFontAsset{})
	db.AutoMigrate(&DiceMacroModel{})
	logPhase("核心模型迁移")

	db.AutoMigrate(&SystemRoleModel{}, &ChannelRoleModel{}, &RolePermissionModel{}, &UserRoleMappingModel{})
	db.AutoMigrate(&FriendModel{}, &FriendRequestModel{})
	db.AutoMigrate(&MessageExportJobModel{})
	db.AutoMigrate(&BattleReportModel{}, &BattleReportDisplayChannelModel{}, &BattleReportDisplayEmbedModel{})
	db.AutoMigrate(&ChannelIFormModel{})
	db.AutoMigrate(&ChannelIFormTemplateModel{})
	db.AutoMigrate(&WorldIFormBindingModel{})
	db.AutoMigrate(&ChannelIFormStorageNamespaceModel{}, &ChannelIFormStorageDocumentModel{})
	db.AutoMigrate(&EmbedPackageModel{}, &WorldChannelAppModel{}, &ChannelAppUpdateStateModel{})
	db.AutoMigrate(&ChannelAppInteropBindingModel{})
	db.AutoMigrate(&WorldModel{}, &WorldMemberModel{}, &WorldMemberDice3DProfileModel{}, &WorldInviteModel{}, &WorldFavoriteModel{}, &WorldArchiveModel{}, &WorldKeywordModel{}, &WorldKeywordCategoryModel{})
	db.AutoMigrate(&ExternalGlossaryLibraryModel{}, &ExternalGlossaryTermModel{}, &ExternalGlossaryCategoryModel{}, &WorldExternalGlossaryBindingModel{})
	db.AutoMigrate(&AnnouncementModel{}, &AnnouncementUserStateModel{})
	db.AutoMigrate(&ServiceMetricSample{})
	db.AutoMigrate(&ChatImportJobModel{})
	db.AutoMigrate(&ChannelWebhookIntegrationModel{}, &MessageExternalRefModel{}, &WebhookEventLogModel{}, &WebhookIdentityBindingModel{})
	db.AutoMigrate(&DigestWebhookIntegrationModel{})
	db.AutoMigrate(&DigestPushRuleModel{}, &DigestWindowVisitorModel{}, &DigestWindowSpeakerModel{}, &DigestRecordModel{}, &DigestDeliveryLogModel{})
	db.AutoMigrate(&StickyNoteModel{}, &StickyNoteUserStateModel{}, &StickyNoteFolderModel{})
	db.AutoMigrate(&WorldClueModel{}, &WorldClueAccessModel{}, &WorldClueRosterMemberModel{}, &WorldClueFolderModel{}, &WorldClueUserStateModel{}, &WorldClueEditLockModel{})
	db.AutoMigrate(&WorldClueBoardModel{})
	db.AutoMigrate(&ShortcutRuleModel{})
	if err := db.AutoMigrate(&UICustomizationPackageModel{}, &WorldUICustomizationPlatformRefModel{}); err != nil {
		panic(fmt.Sprintf("migrate UI customization packages: %v", err))
	}
	if err := db.AutoMigrate(&TextEffectTemplateModel{}); err != nil {
		panic(fmt.Sprintf("migrate text effect templates: %v", err))
	}
	db.AutoMigrate(&EmailNotificationSettingsModel{}, &EmailNotificationLogModel{})
	db.AutoMigrate(&EmailVerificationCodeModel{})
	db.AutoMigrate(&CaptchaCapChallengeModel{}, &CaptchaCapTokenModel{})
	db.AutoMigrate(&UpdateCheckState{}, &UpdateJobState{})
	db.AutoMigrate(&ConfigCurrentModel{}, &ConfigHistoryModel{})
	db.AutoMigrate(&UserPreferenceModel{})
	db.AutoMigrate(&UserAIProviderProfileModel{})
	db.AutoMigrate(&ExportColorProfileModel{})
	logPhase("业务模型迁移")
	if err := ensureChatHistoryIndexes(); err != nil {
		log.Printf("初始化聊天历史索引失败: %v", err)
	}
	if err := ensureInputStatsPeriodIndex(); err != nil {
		log.Printf("初始化输入统计周期索引失败: %v", err)
	}
	if err := ensureDigestPushIndexesAndConstraints(); err != nil {
		log.Printf("初始化未读提醒索引失败: %v", err)
	}
	if err := RunSchemaMigration(db, "channel_default_dice_expr_v1", func() error {
		return db.Model(&ChannelModel{}).
			Where("default_dice_expr = '' OR default_dice_expr IS NULL").
			Update("default_dice_expr", "d20").Error
	}); err != nil {
		log.Printf("初始化频道默认骰失败: %v", err)
	}

	if err := RunSchemaMigration(db, "message_display_order_backfill_v1", BackfillMessageDisplayOrder); err != nil {
		log.Printf("补齐消息 display_order 失败: %v", err)
	}
	if err := RunSchemaMigration(db, "audio_asset_sort_order_backfill_v1", BackfillAudioAssetSortOrder); err != nil {
		log.Printf("补齐音频素材 sort_order 失败: %v", err)
	}

	if err := RunSchemaMigration(db, "channel_recent_sent_at_backfill_v1", BackfillChannelRecentSentAt); err != nil {
		log.Printf("回填频道最近发言时间失败: %v", err)
	}

	if err := RunSchemaMigration(db, "world_data_backfill_v1", BackfillWorldData); err != nil {
		log.Printf("初始化世界数据失败: %v", err)
	}
	if err := migrateRoleGrantSources(db); err != nil {
		// 未完成来源迁移时不能接受权限写入，否则可能把继承权限误当成手动授权。
		panic(fmt.Errorf("迁移角色授权来源失败: %w", err))
	}
	if err := migratePublicChannelMemberExplicitCompatibility(db); err != nil {
		panic(fmt.Errorf("迁移公开频道历史成员语义失败: %w", err))
	}
	if err := RunSchemaMigration(db, "bot_kind_backfill_v1", BackfillBotKinds); err != nil {
		log.Printf("回填 bot_kind 失败: %v", err)
	}
	logPhase("索引与历史回填")

	if IsSQLite() {
		if err := initSQLiteMessageStats(db); err != nil {
			log.Printf("初始化 SQLite 消息增量统计失败，回退到索引查询: %v", err)
		}
		if err := initInputStatsDays(db); err != nil {
			log.Printf("初始化 SQLite 榜单日版本失败，回退到周期查询: %v", err)
		}
		if sqliteCfg.OptimizeOnInit {
			if err := optimizeSQLiteIndexes(db); err != nil {
				log.Printf("SQLite 索引统计维护失败: %v", err)
			}
		}
		go func() {
			if err := ensureSQLiteFTSManager(db); err != nil {
				log.Printf("初始化消息全文索引失败: %v", err)
			}
		}()
	}
	if IsPostgres() {
		go func() {
			if err := ensurePostgresFTSManager(db); err != nil {
				log.Printf("初始化 Postgres FTS 失败: %v", err)
			}
		}()
	}
	log.Printf("[数据库] DBInit 完成，总用时 %s", time.Since(dbInitStartedAt))
}

func migrateMessageQuoteConstraint(conn *gorm.DB) error {
	return RunSchemaMigration(conn, "messages_drop_quote_fk_v1", func() error {
		migrator := conn.Migrator()
		if !migrator.HasTable(&MessageModel{}) || !migrator.HasConstraint(&MessageModel{}, "fk_messages_quote") {
			return nil
		}
		// SQLite DropConstraint rebuilds the table even when the name is absent.
		return migrator.DropConstraint(&MessageModel{}, "fk_messages_quote")
	})
}

func ensureChatHistoryIndexes() error {
	if db == nil {
		return nil
	}
	if IsSQLite() {
		statements := []string{`
	CREATE INDEX IF NOT EXISTS idx_msg_live_cursor
	ON messages(channel_id, display_order DESC, created_at DESC, id DESC)
	WHERE is_deleted = 0 AND is_archived = 0
	`, `
	CREATE INDEX IF NOT EXISTS idx_messages_channel_created_at
	ON messages(channel_id, created_at)
	`, `
	CREATE INDEX IF NOT EXISTS idx_msg_pinned_list
	ON messages(channel_id, pinned_at DESC, display_order ASC, created_at ASC)
	WHERE is_deleted = 0 AND is_pinned = 1
	`, `
	CREATE INDEX IF NOT EXISTS idx_msg_live_stats
	ON messages(
		ic_mode,
		visible_char_count
	)
	WHERE is_deleted = 0
	`}
		for _, statement := range statements {
			if err := db.Exec(statement).Error; err != nil {
				return err
			}
		}
		sqliteHistoryIndexesDB = db
	}
	return nil
}

func ensureDigestPushIndexesAndConstraints() error {
	if db == nil {
		return nil
	}
	if err := RunSchemaMigration(db, "digest_duplicate_cleanup_v1", func() error {
		if err := deduplicateDigestPushRules(); err != nil {
			return err
		}
		return deduplicateDigestRecords()
	}); err != nil {
		return err
	}
	if !db.Migrator().HasIndex(&DigestPushRuleModel{}, "udx_digest_push_rule_scope") {
		if err := db.Migrator().CreateIndex(&DigestPushRuleModel{}, "udx_digest_push_rule_scope"); err != nil {
			return err
		}
	}
	if !db.Migrator().HasIndex(&DigestRecordModel{}, "udx_digest_record_rule_window") {
		if err := db.Migrator().CreateIndex(&DigestRecordModel{}, "udx_digest_record_rule_window"); err != nil {
			return err
		}
	}
	return nil
}

func deduplicateDigestPushRules() error {
	type duplicateKey struct {
		ScopeType string
		ScopeID   string
	}
	type duplicateRow struct {
		ScopeType string
		ScopeID   string
		Count     int64
	}
	var rows []duplicateRow
	if err := db.Model(&DigestPushRuleModel{}).
		Select("scope_type, scope_id, COUNT(*) as count").
		Group("scope_type, scope_id").
		Having("COUNT(*) > 1").
		Scan(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		key := duplicateKey{ScopeType: row.ScopeType, ScopeID: row.ScopeID}
		var items []DigestPushRuleModel
		if err := db.Where("scope_type = ? AND scope_id = ?", key.ScopeType, key.ScopeID).
			Order("updated_at DESC").
			Order("created_at DESC").
			Order("id DESC").
			Find(&items).Error; err != nil {
			return err
		}
		if len(items) <= 1 {
			continue
		}
		staleIDs := make([]string, 0, len(items)-1)
		for _, item := range items[1:] {
			staleIDs = append(staleIDs, item.ID)
		}
		if len(staleIDs) == 0 {
			continue
		}
		if err := db.Where("id IN ?", staleIDs).Delete(&DigestPushRuleModel{}).Error; err != nil {
			return err
		}
	}
	return nil
}

func deduplicateDigestRecords() error {
	type duplicateKey struct {
		RuleID        string
		WindowSeconds int
		WindowStart   int64
	}
	type duplicateRow struct {
		RuleID        string
		WindowSeconds int
		WindowStart   int64
		Count         int64
	}
	var rows []duplicateRow
	if err := db.Model(&DigestRecordModel{}).
		Select("rule_id, window_seconds, window_start, COUNT(*) as count").
		Group("rule_id, window_seconds, window_start").
		Having("COUNT(*) > 1").
		Scan(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		key := duplicateKey{
			RuleID:        row.RuleID,
			WindowSeconds: row.WindowSeconds,
			WindowStart:   row.WindowStart,
		}
		var items []DigestRecordModel
		if err := db.Where("rule_id = ? AND window_seconds = ? AND window_start = ?", key.RuleID, key.WindowSeconds, key.WindowStart).
			Order("generated_at DESC").
			Order("updated_at DESC").
			Order("created_at DESC").
			Order("id DESC").
			Find(&items).Error; err != nil {
			return err
		}
		if len(items) <= 1 {
			continue
		}
		staleIDs := make([]string, 0, len(items)-1)
		for _, item := range items[1:] {
			staleIDs = append(staleIDs, item.ID)
		}
		if len(staleIDs) == 0 {
			continue
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("digest_id IN ?", staleIDs).Delete(&DigestDeliveryLogModel{}).Error; err != nil {
				return err
			}
			return tx.Where("id IN ?", staleIDs).Delete(&DigestRecordModel{}).Error
		}); err != nil {
			return err
		}
	}
	return nil
}

func GetDB() *gorm.DB {
	return db
}

// DBPoolStats returns a read-only snapshot of the underlying database/sql pool.
func DBPoolStats() (sql.DBStats, bool) {
	if db == nil {
		return sql.DBStats{}, false
	}
	sqlDB, err := db.DB()
	if err != nil || sqlDB == nil {
		return sql.DBStats{}, false
	}
	return sqlDB.Stats(), true
}

// DBInitMinimal 仅初始化数据库连接（用于配置恢复场景）
// 只执行连接和配置表迁移，不执行完整迁移
func DBInitMinimal(dsn string) error {
	if db != nil {
		return nil // 已初始化
	}

	resetSQLiteFTSState()
	resetPostgresFTSState()

	var err error
	var dialector gorm.Dialector
	var isSQLite bool

	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		dbDriver = "postgres"
		sqliteDBFilePath.Store("")
		dialector = postgres.Open(dsn)
	} else if strings.HasPrefix(dsn, "mysql://") || strings.Contains(dsn, "@tcp(") {
		dbDriver = "mysql"
		sqliteDBFilePath.Store("")
		dsn = strings.TrimLeft(dsn, "mysql://")
		dialector = mysql.Open(dsn)
	} else {
		sqliteDBFilePath.Store(extractSQLiteFilePath(dsn))
		dsn = ensureSQLiteDSNPath(dsn)
		if !strings.Contains(strings.ToLower(dsn), "_txlock=") {
			if strings.Contains(dsn, "?") {
				dsn += "&_txlock=immediate"
			} else {
				dsn += "?_txlock=immediate"
			}
		}
		dbDriver = "sqlite"
		dialector = sqlite.Open(dsn)
		isSQLite = true
	}

	gormCfg := &gorm.Config{}
	if isSQLite {
		gormCfg.SkipDefaultTransaction = true
	}

	db, err = gorm.Open(dialector, gormCfg)
	if err != nil {
		return err
	}
	registerDBWriteActivityCallbacks(db)

	if isSQLite {
		applySQLitePragmas(db, utils.SQLiteConfig{
			EnableWAL:     true,
			BusyTimeoutMS: 10000,
			CacheSizeKB:   512000,
			Synchronous:   "NORMAL",
		})
		ensureSQLiteAutoVacuum(db)
	}

	// 仅迁移配置表
	if err := db.AutoMigrate(&ConfigCurrentModel{}, &ConfigHistoryModel{}); err != nil {
		return err
	}

	return nil
}

func DBDriver() string {
	return dbDriver
}

func IsSQLite() bool {
	return strings.EqualFold(dbDriver, "sqlite")
}

func IsPostgres() bool {
	return strings.EqualFold(dbDriver, "postgres")
}

func SQLiteFTSReady() bool {
	return sqliteFTSReady
}

// VacuumSQLite 执行 SQLite VACUUM，通常用于空闲期空间整理。
func VacuumSQLite() error {
	if db == nil || !IsSQLite() {
		return nil
	}
	sqliteVacuumMu.Lock()
	defer sqliteVacuumMu.Unlock()
	return db.Exec("VACUUM").Error
}

// SQLiteFileSizeBytes 返回 SQLite 数据文件大小（字节）。
func SQLiteFileSizeBytes() (int64, error) {
	if !IsSQLite() {
		return 0, fmt.Errorf("当前数据库不是 SQLite")
	}
	path := SQLiteDBFilePath()
	if path == "" {
		return 0, fmt.Errorf("当前 SQLite DSN 非文件路径，无法探测大小")
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func SQLiteDBFilePath() string {
	value := sqliteDBFilePath.Load()
	path, _ := value.(string)
	return path
}

// HasRecentSQLiteWriteActivity 返回在给定窗口内是否检测到写入迹象。
func HasRecentSQLiteWriteActivity(window time.Duration) bool {
	if !IsSQLite() || window <= 0 {
		return false
	}
	last := lastDBWriteUnixMilli.Load()
	if last <= 0 {
		return false
	}
	return time.Since(time.UnixMilli(last)) < window
}

func applySQLitePragmas(conn *gorm.DB, cfg utils.SQLiteConfig) {
	if conn == nil {
		return
	}
	if cfg.EnableWAL {
		conn.Exec("PRAGMA journal_mode=WAL")
	}
	if cfg.BusyTimeoutMS > 0 {
		conn.Exec(fmt.Sprintf("PRAGMA busy_timeout = %d", cfg.BusyTimeoutMS))
	}
	if cfg.CacheSizeKB != 0 {
		size := cfg.CacheSizeKB
		if size < 0 {
			size = -size
		}
		conn.Exec(fmt.Sprintf("PRAGMA cache_size = -%d", size))
	}
	conn.Exec("PRAGMA temp_store = memory")
	if cfg.Synchronous != "" {
		conn.Exec(fmt.Sprintf("PRAGMA synchronous = %s", strings.ToUpper(cfg.Synchronous)))
	}
}

func applySQLiteConnPool(conn *gorm.DB, cfg utils.SQLiteConfig) {
	if conn == nil {
		return
	}
	sqlDB, err := conn.DB()
	if err != nil {
		log.Printf("获取 SQLite 底层连接池失败: %v", err)
		return
	}
	readConns := cfg.ReadConnections
	if readConns <= 0 {
		readConns = 1
	}
	sqlDB.SetMaxOpenConns(readConns)
	sqlDB.SetMaxIdleConns(readConns)
	sqlDB.SetConnMaxIdleTime(0)
	sqlDB.SetConnMaxLifetime(0)
}

func ensureSQLiteAutoVacuum(conn *gorm.DB) {
	if conn == nil {
		return
	}
	mode, err := querySQLiteAutoVacuumMode(conn)
	if err != nil {
		log.Printf("SQLite auto_vacuum 检查失败: %v", err)
		return
	}
	if mode == sqliteAutoVacuumFull {
		return
	}

	log.Printf("SQLite auto_vacuum 当前模式=%d，尝试切换为 FULL", mode)
	if err := conn.Exec("PRAGMA auto_vacuum = FULL").Error; err != nil {
		log.Printf("SQLite 启用 auto_vacuum 失败: %v", err)
		return
	}

	sqliteVacuumMu.Lock()
	vacuumErr := conn.Exec("VACUUM").Error
	sqliteVacuumMu.Unlock()
	if vacuumErr != nil {
		log.Printf("SQLite 激活 auto_vacuum 失败（VACUUM）: %v", vacuumErr)
		return
	}

	mode, err = querySQLiteAutoVacuumMode(conn)
	if err != nil {
		log.Printf("SQLite auto_vacuum 复检失败: %v", err)
		return
	}
	if mode != sqliteAutoVacuumFull {
		log.Printf("SQLite auto_vacuum 复检未生效，当前模式=%d", mode)
		return
	}
	log.Printf("SQLite auto_vacuum 已启用 (FULL)")
}

func querySQLiteAutoVacuumMode(conn *gorm.DB) (int, error) {
	var mode int
	row := conn.Raw("PRAGMA auto_vacuum").Row()
	if row == nil {
		return sqliteAutoVacuumNone, fmt.Errorf("query auto_vacuum returned nil row")
	}
	if err := row.Scan(&mode); err != nil {
		return sqliteAutoVacuumNone, err
	}
	if mode != sqliteAutoVacuumNone && mode != sqliteAutoVacuumFull && mode != sqliteAutoVacuumIncremental {
		return sqliteAutoVacuumNone, fmt.Errorf("unknown auto_vacuum mode: %d", mode)
	}
	return mode, nil
}

func registerDBWriteActivityCallbacks(conn *gorm.DB) {
	if conn == nil {
		return
	}
	register := func(name string, getFn func(string) func(*gorm.DB), registerFn func() error) {
		if getFn(name) != nil {
			return
		}
		if err := registerFn(); err != nil {
			log.Printf("注册数据库写活动回调失败(%s): %v", name, err)
		}
	}
	register("sealchat:write-activity:create", conn.Callback().Create().Get, func() error {
		return conn.Callback().Create().Before("gorm:create").Register("sealchat:write-activity:create", func(tx *gorm.DB) {
			lastDBWriteUnixMilli.Store(time.Now().UnixMilli())
		})
	})
	register("sealchat:write-activity:update", conn.Callback().Update().Get, func() error {
		return conn.Callback().Update().Before("gorm:update").Register("sealchat:write-activity:update", func(tx *gorm.DB) {
			lastDBWriteUnixMilli.Store(time.Now().UnixMilli())
		})
	})
	register("sealchat:write-activity:delete", conn.Callback().Delete().Get, func() error {
		return conn.Callback().Delete().Before("gorm:delete").Register("sealchat:write-activity:delete", func(tx *gorm.DB) {
			lastDBWriteUnixMilli.Store(time.Now().UnixMilli())
		})
	})
}

// ensureSQLiteDSNPath 确保 sqlite DSN 指向文件路径时存在目录
func ensureSQLiteDSNPath(dsn string) string {
	if strings.HasPrefix(dsn, "file:") || strings.HasPrefix(dsn, ":memory:") {
		return dsn
	}
	base := dsn
	if idx := strings.Index(dsn, "?"); idx >= 0 {
		base = dsn[:idx]
	}
	dir := filepath.Dir(base)
	if dir != "." && dir != "" {
		_ = os.MkdirAll(dir, 0755)
	}
	return dsn
}

func extractSQLiteFilePath(dsn string) string {
	raw := strings.TrimSpace(dsn)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	if lower == ":memory:" || strings.HasPrefix(lower, "file::memory:") {
		return ""
	}
	if idx := strings.Index(lower, "mode=memory"); idx >= 0 {
		return ""
	}

	if strings.HasPrefix(lower, "file:") {
		path := raw[len("file:"):]
		if idx := strings.Index(path, "?"); idx >= 0 {
			path = path[:idx]
		}
		path = strings.TrimSpace(path)
		if path == "" || strings.EqualFold(path, ":memory:") {
			return ""
		}
		if strings.HasPrefix(path, "//") {
			path = strings.TrimPrefix(path, "//")
			if path == "" {
				return ""
			}
			if !strings.HasPrefix(path, "/") {
				if slash := strings.Index(path, "/"); slash >= 0 {
					path = path[slash:]
				}
			}
		}
		if path == "" || strings.EqualFold(path, ":memory:") {
			return ""
		}
		return filepath.Clean(path)
	}

	path := raw
	if idx := strings.Index(path, "?"); idx >= 0 {
		path = path[:idx]
	}
	path = strings.TrimSpace(path)
	if path == "" || strings.EqualFold(path, ":memory:") {
		return ""
	}
	return filepath.Clean(path)
}
