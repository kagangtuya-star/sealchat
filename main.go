package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jessevdk/go-flags"
	"github.com/samber/lo"

	"sealchat/api"
	"sealchat/model"
	"sealchat/pm"
	"sealchat/service"
	"sealchat/service/metrics"
	"sealchat/service/perfprofiler"
	"sealchat/utils"
)

//go:embed ui/dist
var embedDirStatic embed.FS

//go:generate go run ./pm/generator/

func main() {
	var opts struct {
		Install                  bool     `short:"i" long:"install" description:"安装为系统服务"`
		Uninstall                bool     `long:"uninstall" description:"删除系统服务"`
		Download                 bool     `short:"d" long:"download" description:"从github下载最新的压缩包"`
		ConfigList               bool     `long:"config-list" description:"列出配置历史版本"`
		ConfigShow               int64    `long:"config-show" description:"显示指定版本配置详情"`
		ConfigRollback           int64    `long:"config-rollback" description:"回滚到指定配置版本"`
		ConfigExport             int64    `long:"config-export" description:"导出指定版本配置到文件"`
		SQLiteVacuum             bool     `long:"sqlite-vacuum" description:"手动执行 SQLite 数据库空间整理（VACUUM）"`
		SQLiteFTSRebuild         bool     `long:"sqlite-fts-rebuild" description:"手动全量重建 SQLite FTS 索引"`
		CleanupWebhookBotFriends bool     `long:"cleanup-webhook-bot-friends" description:"清理无 active 引用的系统 BOT（webhook/digest）及其历史遗留数据（好友/私聊/成员/token 等，物理删除）"`
		UserSecret               string   `long:"user-secret" description:"用户秘密工具：list 列出平台管理员，reset 按用户名重置密码为123456" choice:"list" choice:"reset"`
		Username                 []string `long:"username" description:"目标用户名，可重复指定"`
		AdminOnly                bool     `long:"admin-only" description:"仅允许重置平台管理员"`
		Yes                      bool     `long:"yes" description:"执行重置时跳过交互确认"`
		Output                   string   `long:"output" description:"导出配置的输出文件路径"`
	}
	_, err := flags.ParseArgs(&opts, os.Args)
	if err != nil {
		return
	}

	if opts.Install {
		serviceInstall(true)
		return
	}

	if opts.Uninstall {
		serviceInstall(false)
		return
	}

	if opts.Download {
		err = downloadLatestRelease()
		if err != nil {
			fmt.Println(err.Error())
		}
		return
	}

	if opts.UserSecret != "" && (opts.ConfigList || opts.ConfigShow > 0 || opts.ConfigRollback > 0 || opts.ConfigExport > 0 || opts.SQLiteVacuum || opts.SQLiteFTSRebuild || opts.CleanupWebhookBotFriends) {
		log.Fatal("--user-secret 不能与配置版本管理/数据库维护参数同时使用")
	}
	if opts.SQLiteFTSRebuild && (opts.ConfigList || opts.ConfigShow > 0 || opts.ConfigRollback > 0 || opts.ConfigExport > 0 || opts.SQLiteVacuum || opts.CleanupWebhookBotFriends) {
		log.Fatal("--sqlite-fts-rebuild 不能与配置版本管理/数据库维护参数同时使用")
	}

	// 配置管理命令需要先初始化数据库
	if opts.ConfigList || opts.ConfigShow > 0 || opts.ConfigRollback > 0 || opts.ConfigExport > 0 || opts.SQLiteVacuum || opts.CleanupWebhookBotFriends || opts.UserSecret != "" {
		lo.Must0(os.MkdirAll("./data", 0755))
		// 优先从配置文件读取 DSN，否则使用默认值
		dsn := utils.GetDSNForCLI()
		if err := model.DBInitMinimal(dsn); err != nil {
			log.Fatalf("初始化数据库失败: %v", err)
		}

		if opts.ConfigList {
			handleConfigList()
			return
		}
		if opts.ConfigShow > 0 {
			handleConfigShow(opts.ConfigShow)
			return
		}
		if opts.ConfigRollback > 0 {
			handleConfigRollback(opts.ConfigRollback)
			return
		}
		if opts.ConfigExport > 0 {
			handleConfigExport(opts.ConfigExport, opts.Output)
			return
		}
		if opts.SQLiteVacuum {
			if err := handleSQLiteVacuum(); err != nil {
				log.Fatalf("SQLite 空间整理失败: %v", err)
			}
			return
		}
		if opts.CleanupWebhookBotFriends {
			if err := handleCleanupWebhookBotFriends(); err != nil {
				log.Fatalf("系统 BOT 历史好友数据清理失败: %v", err)
			}
			return
		}
		if opts.UserSecret != "" {
			if err := handleUserSecret(opts.UserSecret, opts.Username, opts.AdminOnly, opts.Yes); err != nil {
				log.Fatalf("用户秘密命令执行失败: %v", err)
			}
			return
		}
	}

	if opts.SQLiteFTSRebuild {
		lo.Must0(os.MkdirAll("./data", 0755))
		configInit := initConfigWithDB()
		config := configInit.Config
		model.DBInit(config)
		if configInit.ShouldSync {
			syncConfigToDB(config, configInit.SyncSource)
		}
		if err := model.ForceRebuildSQLiteFTS(); err != nil {
			log.Fatalf("SQLite FTS 全量重建失败: %v", err)
		}
		log.Println("SQLite FTS 全量重建完成")
		return
	}

	startupLock, err := utils.AcquireBinaryDirStartupLock(utils.BuildVersion)
	if err != nil {
		if errors.Is(err, utils.ErrStartupLockExists) {
			log.Fatalf("SealChat 已在运行或上次异常退出: %v。若确认没有运行实例，请删除二进制目录下的 sealchat.lock 后重试", err)
		}
		log.Fatalf("创建启动锁失败: %v", err)
	}
	var releaseStartupLockOnce sync.Once
	releaseStartupLock := func() {
		releaseStartupLockOnce.Do(func() {
			if err := startupLock.Release(); err != nil {
				log.Printf("删除启动锁失败: %v", err)
			}
		})
	}
	defer releaseStartupLock()
	fatalWithStartupLock := func(format string, args ...any) {
		releaseStartupLock()
		log.Fatalf(format, args...)
	}

	lo.Must0(os.MkdirAll("./data", 0755))
	configInit := initConfigWithDB()
	config := configInit.Config
	utils.EnsureDataDirs(config)

	if err := utils.VerifyBundledWebPToolsWithLog(log.Printf); err != nil {
		fatalWithStartupLock("启动自检失败：WebP 编码工具不可用（请检查 bin/ 目录是否完整、与当前平台匹配且可执行）"+
			"：%v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var exportWorkerDone <-chan struct{}
	var exportWorkerMu sync.Mutex

	model.DBInit(config)
	if err := model.RunSchemaMigration(model.GetDB(), "theater_state_json_repair_v1", func() error {
		summary, err := service.RepairTheaterStateJSON()
		if err != nil {
			return err
		}
		if summary.Rooms > 0 || summary.Scenes > 0 || summary.Snapshots > 0 || summary.InvalidJSON > 0 {
			log.Printf("Theater 状态 JSON 修复结果: rooms=%d scenes=%d snapshots=%d fieldsRemoved=%d invalidJSON=%d", summary.Rooms, summary.Scenes, summary.Snapshots, summary.FieldsRemoved, summary.InvalidJSON)
		}
		if summary.InvalidJSON > 0 {
			return fmt.Errorf("仍有 %d 条 Theater 状态 JSON 无法解析，迁移未标记完成", summary.InvalidJSON)
		}
		return nil
	}); err != nil {
		log.Printf("修复 Theater 状态 JSON 失败: %v", err)
	}
	service.StartChannelIFormStorageGCWorker(ctx)
	if err := model.RunSchemaMigration(model.GetDB(), "theater_world_scope_merge_v1", service.MergeAllTheaterRoomsToWorld); err != nil {
		log.Printf("合并世界级 Theater 数据失败: %v", err)
	}
	if configInit.ShouldSync {
		syncConfigToDB(config, configInit.SyncSource)
	}
	cleanUp := func() {
		if db := model.GetDB(); db != nil {
			if sqlDB, err := db.DB(); err == nil {
				_ = sqlDB.Close()
			}
		}
	}
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	var shutdownOnce sync.Once
	shutdown := func() {
		shutdownOnce.Do(func() {
			cancel()
			exportWorkerMu.Lock()
			workerDone := exportWorkerDone
			exportWorkerMu.Unlock()
			if workerDone != nil {
				select {
				case <-workerDone:
				case <-time.After(10 * time.Second):
					log.Print("export: 等待导出 worker 退出超时")
				}
			}
			api.StopRuntimeCertificateManager()
			// Channel app runtimes write through the database; stop them first.
			service.ShutdownChannelAppRuntimes(5 * time.Second)
			cleanUp()
			releaseStartupLock()
			os.Exit(0)
		})
	}
	service.SetUpdateShutdownFunc(shutdown)
	go func() {
		_ = <-c
		shutdown()
	}()

	collector := metrics.Init(metrics.Config{
		Interval:  2 * time.Minute,
		Retention: 7 * 24 * time.Hour,
		OnlineTTL: 2 * time.Minute,
	})
	profiler := perfprofiler.Init(perfprofiler.ConfigFromApp(config.PerformanceProfiler))
	if profiler != nil {
		profiler.Start(ctx)
	}

	pm.Init()
	if err := model.RunSchemaMigration(model.GetDB(), "default_world_channel_repair_v1", service.RepairDefaultWorldChannel); err != nil {
		log.Printf("修复系统默认世界频道失败: %v", err)
	}

	storageManager, err := service.InitStorageManager(config.Storage)
	if err != nil {
		fatalWithStartupLock("初始化存储系统失败: %v", err)
	}

	if err := service.InitAudioService(config.Audio, storageManager); err != nil {
		fatalWithStartupLock("初始化音频子系统失败: %v", err)
	}
	service.InitTheaterMediaService(config.TheaterMedia, service.ResolveMediaToolchain(&config.Audio))

	// 输出 FFmpeg 检测结果
	if svc := service.GetAudioService(); svc != nil {
		info := svc.PlatformInfo()
		if svc.FFmpegAvailable() {
			log.Printf("[音频] FFmpeg 已检测到: %s", info["ffmpeg"])
			if info["ffprobe"] != "" {
				log.Printf("[音频] FFprobe 已检测到: %s", info["ffprobe"])
			}
		} else {
			log.Printf("[音频] 警告: FFmpeg 未检测到，音频工作台的转码功能将不可用")
			log.Printf("[音频] 如需启用音频转码，请下载 FFmpeg: https://github.com/BtbN/FFmpeg-Builds/releases")
		}
	}

	service.InitExportLimiter(service.ExportLimiterConfig{
		BandwidthKBps: config.Export.DownloadBandwidthKBps,
		BurstKB:       config.Export.DownloadBurstKB,
	})
	// 后台 LOG PDF：外置 Chromium 运行时（推荐 chrome-headless-shell），未安装时安全降级。
	service.SetLogPDFSurfaceFS(embedDirStatic)
	service.InitLogPDFRuntime(config.Export.PDF, config.Export.StorageDir)
	exportWorkerMu.Lock()
	exportWorkerDone = service.StartMessageExportWorker(ctx, service.MessageExportWorkerConfig{
		StorageDir:          config.Export.StorageDir,
		RetentionDays:       config.Export.RetentionDays,
		HTMLPageSizeDefault: config.Export.HTMLPageSizeDefault,
		HTMLPageSizeMax:     config.Export.HTMLPageSizeMax,
		HTMLMaxConcurrency:  config.Export.HTMLMaxConcurrency,
	})
	exportWorkerMu.Unlock()
	service.StartTheaterPackageWorker(ctx, config.Export.StorageDir)
	service.StartSoundboardCopyWorker(ctx)
	service.StartTTSWorker(ctx)
	if err := service.RegisterBuiltinLogStyles(); err != nil {
		log.Fatalf("LOG builtin styles: %v", err)
	}
	if err := service.RegisterBuiltinUICustomizations(); err != nil {
		log.Fatalf("UI builtin customizations: %v", err)
	}
	service.StartLogWorker(ctx, api.BroadcastMessageMutation)
	service.StartChannelDiscussionAutoArchiveWorker(ctx, api.BroadcastChannelDiscussionState)
	go service.TTSPrimeMPSCatalogs()

	// 未读提醒取代旧未读邮件提醒主链路；旧代码保留但不再默认启动。
	service.StartDigestPushWorker()
	service.StartDatabaseCleanupWorker()
	service.StartSharedChannelIdentitySyncRetryWorker()

	// 启动更新检测 Worker
	if config.UpdateCheck.Enabled {
		service.StartUpdateCheckWorker(service.UpdateCheckWorkerConfig{
			IntervalSec:    config.UpdateCheck.IntervalSec,
			GithubRepo:     config.UpdateCheck.GithubRepo,
			GithubToken:    config.UpdateCheck.GithubToken,
			CurrentVersion: utils.BuildVersion,
		})
	}
	service.StartChannelAppUpdateCheckWorker(config.ChannelApp)

	// 启动 SQLite 备份 Worker
	if config.Backup.Enabled {
		service.StartBackupWorker(config)
	}

	autoSave := func() {
		walTimer := time.NewTimer(3 * time.Minute)
		vacuumTicker := time.NewTicker(15 * time.Minute)
		defer walTimer.Stop()
		defer vacuumTicker.Stop()

		idleSince := time.Now()
		lastVacuumAt := time.Time{}
		const minIdleDuration = 30 * time.Minute
		const writeActivityWindow = 10 * time.Minute

		for {
			select {
			case <-ctx.Done():
				return
			case <-walTimer.C:
				model.CheckpointSQLite(ctx)
				walTimer.Reset(3 * time.Minute)
			case <-vacuumTicker.C:
				if !model.IsSQLite() {
					continue
				}
				cfg := utils.GetConfig()
				if cfg == nil || !cfg.SQLite.AutoVacuumEnabled {
					continue
				}
				if collector != nil && collector.CurrentConnectionCount() > 0 {
					idleSince = time.Now()
					continue
				}
				if model.HasRecentSQLiteWriteActivity(writeActivityWindow) {
					log.Printf("SQLite 空闲维护: 检测到近期写入活动，跳过 VACUUM")
					continue
				}
				intervalHours := cfg.SQLite.AutoVacuumIntervalHours
				if intervalHours <= 0 {
					intervalHours = 168
				}
				minVacuumInterval := time.Duration(intervalHours) * time.Hour
				now := time.Now()
				if now.Sub(idleSince) < minIdleDuration {
					continue
				}
				if !lastVacuumAt.IsZero() && now.Sub(lastVacuumAt) < minVacuumInterval {
					continue
				}
				if err := model.VacuumSQLite(); err != nil {
					log.Printf("SQLite 空闲 VACUUM 失败: %v", err)
					continue
				}
				lastVacuumAt = now
				log.Printf("SQLite 空闲维护: VACUUM 执行完成")
			}
		}
	}
	go autoSave()
	service.SetTheaterEventPublisher(api.LocalTheaterEventPublisher{})
	service.SetTheaterChatSender(api.LocalTheaterChatSender{})
	if err := service.StartChannelAppRuntimes(ctx, service.ChannelAppRuntimeConfig{
		MaxActiveRuntimes:   config.ChannelApp.MaxActiveRuntimes,
		MaxRuntimesPerWorld: config.ChannelApp.MaxRuntimesPerWorld,
		NetworkAllow:        config.ChannelApp.NetworkAllow,
		PlatformBackends:    config.ChannelApp.PlatformBackends,
		Limits:              config.ChannelApp.RuntimeLimits(),
	}); err != nil {
		log.Printf("频道应用后端运行时启动失败: %v", err)
	}
	service.StartTheaterOutboxWorker(ctx)
	service.InitTheaterReplayRecorder()

	service.SyncUpdateCurrentVersion(utils.BuildVersion)
	api.SetAgentCrawlGuide(embeddedAgentCrawlGuide)
	collector.Start(ctx)
	if err := api.Init(config, embedDirStatic); err != nil {
		fatalWithStartupLock("启动 HTTP 服务失败: %v", err)
	}
}
