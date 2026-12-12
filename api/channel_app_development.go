package api

import (
	"sealchat/utils"

	"github.com/gofiber/fiber/v2"
)

func developmentMCPConfig(current utils.MCPConfig, preset string) (utils.MCPConfig, bool) {
	if preset != "development" && preset != "all" {
		return current, false
	}
	cfg := utils.NormalizeMCPConfig(current)
	cfg.Enabled = true
	cfg.ChannelApp, cfg.File, cfg.Workbench = "write", "write", "write"
	if preset == "all" {
		cfg.Chat, cfg.Search = "read", "read"
		cfg.BattleReport, cfg.Clue, cfg.Glossary, cfg.Identity = "write", "write", "write", "write"
		cfg.Audio, cfg.Note, cfg.Theater, cfg.Embed = "write", "write", "write", "write"
		cfg.TheaterControl, cfg.TheaterCapture, cfg.TheaterChat = true, true, true
		cfg.BattleReportGenerate, cfg.CluePublish = true, true
		cfg.ChannelAppAdmin, cfg.ChannelAppToken = true, true
	}
	return cfg, true
}

func enableChannelAppDevelopment(c *fiber.Ctx) error {
	var in struct {
		Preset string `json:"preset"`
	}
	if decodeMCPJSON(c.Body(), &in) != nil {
		return c.Status(400).JSON(fiber.Map{"message": "无效的开发配置请求"})
	}
	configMutationMu.Lock()
	defer configMutationMu.Unlock()
	if appConfig == nil {
		return c.Status(503).JSON(fiber.Map{"message": "平台配置尚未就绪"})
	}
	cfg, ok := developmentMCPConfig(appConfig.MCP, in.Preset)
	if !ok || utils.ValidateMCPConfig(cfg) != nil {
		return c.Status(400).JSON(fiber.Map{"message": "无效的 MCP 预设或限额配置"})
	}
	if cfg != appConfig.MCP {
		next := *appConfig
		next.MCP = cfg
		if err := utils.WriteConfigChecked(&next); err != nil {
			return c.Status(500).JSON(fiber.Map{"message": "配置文件写入失败，运行配置未修改"})
		}
		appConfig = &next
		SyncConfigToDB(appConfig, "api")
	}
	return c.SendStatus(fiber.StatusNoContent)
}
