package utils

import "fmt"

// Modes expand only to the explicit scopes below; new capabilities are opt-in.
type MCPConfig struct {
	Enabled              bool   `json:"enabled" yaml:"enabled"`
	ChatGPTFixedClient   bool   `json:"chatgptFixedClient" yaml:"chatgptFixedClient"`
	Chat                 string `json:"chat" yaml:"chat"`
	Search               string `json:"search" yaml:"search"`
	BattleReport         string `json:"battleReport" yaml:"battleReport"`
	Clue                 string `json:"clue" yaml:"clue"`
	Glossary             string `json:"glossary" yaml:"glossary"`
	Identity             string `json:"identity" yaml:"identity"`
	Audio                string `json:"audio" yaml:"audio"`
	Note                 string `json:"note" yaml:"note"`
	File                 string `json:"file" yaml:"file"`
	Theater              string `json:"theater" yaml:"theater"`
	Embed                string `json:"embed" yaml:"embed"`
	ChannelApp           string `json:"channelApp" yaml:"channelApp"`
	Workbench            string `json:"workbench" yaml:"workbench"`
	TheaterControl       bool   `json:"theaterControl" yaml:"theaterControl"`
	TheaterCapture       bool   `json:"theaterCapture" yaml:"theaterCapture"`
	TheaterChat          bool   `json:"theaterChat" yaml:"theaterChat"`
	BattleReportGenerate bool   `json:"battleReportGenerate" yaml:"battleReportGenerate"`
	CluePublish          bool   `json:"cluePublish" yaml:"cluePublish"`
	ChannelAppAdmin      bool   `json:"channelAppAdmin" yaml:"channelAppAdmin"`
	ChannelAppToken      bool   `json:"channelAppToken" yaml:"channelAppToken"`
	CallsPerMinute       int    `json:"callsPerMinute" yaml:"callsPerMinute"`
	WritesPerMinute      int    `json:"writesPerMinute" yaml:"writesPerMinute"`
	UploadPendingMaxMB   int64  `json:"uploadPendingMaxMB" yaml:"uploadPendingMaxMB"`
}

type MCPScope struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Extra       bool   `json:"extra"`
}

var MCPScopeCatalog = []MCPScope{
	{"chat:read", "读取聊天记录", false}, {"search:read", "使用综合搜索", false},
	{"battle_report:read", "读取战报", false}, {"battle_report:write", "创建、编辑、删除世界共享战报", false},
	{"clue:read", "读取线索", false}, {"clue:write", "编辑线索内容", false},
	{"glossary:read", "读取世界术语", false}, {"glossary:write", "编辑世界术语", false},
	{"identity:read", "读取频道角色", false}, {"identity:write", "管理可委托的频道角色资料", false},
	{"audio:read", "读取音频工作台", false}, {"audio:write", "导入世界音频、改变共享播放状态", false},
	{"note:read", "读取频道便签", false}, {"note:write", "编辑频道便签", false},
	{"file:write", "上传、丢弃临时附件", false},
	{"theater:read", "读取小剧场可见场景和对象", false}, {"theater:write", "导入小剧场素材、编辑场景和对象（不含频道嵌入代码）", false},
	{"theater:control", "执行小剧场动作和浏览器视图控制", true}, {"theater:capture", "截取明确授权的小剧场浏览器画面", true},
	{"theater:chat", "允许小剧场动作产生聊天副作用", true},
	{"embed:read", "读取频道嵌入、模板目录和嵌入能力", false}, {"embed:write", "创建、修改、删除频道嵌入代码（独立于小剧场写入）", false},
	{"battle_report:generate", "调用原生 AI，可能计费，并创建世界共享战报", true},
	{"clue:publish", "发布、揭示或隐藏线索，影响其他用户", true},
	{"channel_app:read", "读取频道应用目录、世界应用、运行限制与实例信息", false},
	{"channel_app:write", "导入、配置、安装、更新和卸载世界及频道应用", false},
	{"channel_app:admin", "创建、更新、归档和删除平台级频道应用模板（仍需平台管理员权限）", true},
	{"channel_app:token", "签发或轮换频道应用外部网关及平台共享后端连接凭据（返回一次性明文 Token）", true},
	{"channel_app:invoke:read", "以本人身份发现、解析频道应用实例并调用其只读导出方法", false},
	{"channel_app:invoke:write", "以本人身份调用频道应用的写入导出方法、管理应用绑定", false},
	{"channel_app:storage:read", "以本人身份读取频道应用导出的共享存储前缀", false},
	{"channel_app:storage:write", "以本人身份条件写入频道应用导出的共享存储前缀", false},
	{"workbench:read", "读取频道布局模式、网格布局、导出文档与展示状态", false},
	{"workbench:write", "切换频道布局模式、编辑保存网格面板与控制 GM 展示状态", false},
}

func NormalizeMCPConfig(c MCPConfig) MCPConfig {
	for _, p := range []*string{&c.Chat, &c.Search, &c.BattleReport, &c.Clue, &c.Glossary, &c.Identity, &c.Audio, &c.Note, &c.File, &c.Theater, &c.Embed, &c.ChannelApp, &c.Workbench} {
		if *p == "" {
			*p = "off"
		}
	}
	if c.CallsPerMinute == 0 {
		c.CallsPerMinute = 120
	}
	if c.WritesPerMinute == 0 {
		c.WritesPerMinute = 30
	}
	if c.UploadPendingMaxMB == 0 {
		c.UploadPendingMaxMB = 512
	}
	return c
}

func ValidateMCPConfig(c MCPConfig) error {
	c = NormalizeMCPConfig(c)
	for _, m := range []string{c.Chat, c.Search, c.BattleReport, c.Clue, c.Glossary, c.Identity, c.Audio, c.Note, c.File, c.Theater, c.Embed, c.ChannelApp, c.Workbench} {
		if m != "off" && m != "read" && m != "write" {
			return fmt.Errorf("MCP 模块必须为 off/read/write")
		}
	}
	if c.Chat == "write" || c.Search == "write" || c.File == "read" {
		return fmt.Errorf("MCP 聊天/搜索仅支持只读，文件仅支持上传")
	}
	if c.CallsPerMinute < 1 || c.CallsPerMinute > 10000 || c.WritesPerMinute < 1 || c.WritesPerMinute > c.CallsPerMinute {
		return fmt.Errorf("MCP 限流数值无效")
	}
	if c.UploadPendingMaxMB < 1 || c.UploadPendingMaxMB > 1048576 {
		return fmt.Errorf("MCP 临时上传容量必须为 1 至 1048576 MB")
	}
	return nil
}

func (c MCPConfig) AllowedScopes() []string {
	if !c.Enabled {
		return []string{}
	}
	ret := []string{}
	for _, m := range []struct{ mode, read, write string }{
		{c.Chat, "chat:read", ""}, {c.Search, "search:read", ""}, {c.BattleReport, "battle_report:read", "battle_report:write"},
		{c.Clue, "clue:read", "clue:write"}, {c.Glossary, "glossary:read", "glossary:write"}, {c.Identity, "identity:read", "identity:write"},
		{c.Audio, "audio:read", "audio:write"}, {c.Note, "note:read", "note:write"}, {c.File, "", "file:write"},
		{c.Theater, "theater:read", "theater:write"}, {c.Embed, "embed:read", "embed:write"},
		{c.ChannelApp, "channel_app:read", "channel_app:write"}, {c.Workbench, "workbench:read", "workbench:write"},
	} {
		if (m.mode == "read" || m.mode == "write") && m.read != "" {
			ret = append(ret, m.read)
		}
		if m.mode == "write" && m.write != "" {
			ret = append(ret, m.write)
		}
	}
	if c.BattleReportGenerate && c.BattleReport == "write" {
		ret = append(ret, "battle_report:generate")
	}
	if c.CluePublish && c.Clue == "write" {
		ret = append(ret, "clue:publish")
	}
	// Runtime interop follows the channel app module mode.
	if c.ChannelApp == "read" || c.ChannelApp == "write" {
		ret = append(ret, "channel_app:invoke:read", "channel_app:storage:read")
	}
	if c.ChannelApp == "write" {
		ret = append(ret, "channel_app:invoke:write", "channel_app:storage:write")
	}
	if c.ChannelApp == "write" && c.ChannelAppAdmin {
		ret = append(ret, "channel_app:admin")
	}
	if c.ChannelApp == "write" && c.ChannelAppToken {
		ret = append(ret, "channel_app:token")
	}
	if c.Theater == "read" || c.Theater == "write" {
		if c.TheaterControl {
			ret = append(ret, "theater:control")
		}
		if c.TheaterCapture {
			ret = append(ret, "theater:capture")
		}
		if c.TheaterChat && c.TheaterControl {
			ret = append(ret, "theater:chat")
		}
	}
	return ret
}
