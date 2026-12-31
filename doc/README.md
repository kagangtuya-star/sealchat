# SealChat 文档索引

这里是 SealChat 的统一文档入口。根目录 `README.md` 负责产品概览和常用入口；部署、配置、运维、开发、扩展协议、内部架构和专题资料统一在这里索引。

文档按用途分类，而不是按文件目录机械罗列。稳定接口和开发指南可作为实现参考；内部设计文档记录特定阶段的架构与决策，使用时应同时核对当前源码和 Release Notes。

## 部署、配置与运维

- [部署指南](deployment.md)：选择 Docker Compose、Docker 或二进制发行包，完成启动、反向代理、升级和生产部署。
- [配置指南](configuration.md)：配置数据库、本地与 S3 存储、邮件、音频、PDF、网络和敏感信息。
- [运维指南](administration.md)：检查服务状态、管理配置历史、重置密码、备份恢复和处理常见故障。

## SealChat 本体开发与 UI 规范

- [开发指南](development.md)：搭建开发环境，运行前后端、本地联调、构建、测试并了解发行结构。
- [大文件导航](code-index/README.md) 按任务定位源码入口、跨文件调用和相关回归测试。
- [Fluid Modal 弹窗模板](ui/fluid-modal-template.md)：后台及管理类宽弹窗的布局约定、滚动边界和验证清单。
- [功能总览与视频提纲](feature-overview.md)：按当前代码和历史整理的产品能力地图，适合快速了解模块边界；它不是稳定协议文档。

## 频道应用与布局频道

只想把一段 HTML 嵌进频道，可从 [Channel Embed API](channel-embed-api-developer-guide.md) 开始。需要打包前端项目、运行后端逻辑或维护应用版本时，使用频道应用。

- [@sealchat/cli（npm）](https://www.npmjs.com/package/@sealchat/cli)：运行 `npx @sealchat/cli init my-ws --with-app demo --template backend` 创建工作区，进入 `my-ws` 后用 `npx @sealchat/cli app dev apps/demo` 启动本地调试台。
- [频道应用调试工具](channel-app-dev-tools.md)：无需启动 SealChat，即可用三个模拟用户联调权限、定向事件、实时协作和受管附件；另有 Goja 后端运行预算与外部系统接入说明。
- [频道应用互操作](channel-app-interop.md)：声明依赖并审批权限，绑定同一世界内的应用实例，联调方法调用、共享存储和事件订阅。
- [频道应用发布与更新](channel-app-release-guide.md)：通过 GitHub Releases 或自建 HTTPS 站点分发 ZIP 和 `sealchat-app.json`，从链接安装、检查更新和回滚版本。
- [布局频道（工作台）](channel-workbench.md)：组合聊天、人物卡和应用面板，管理多套设计、全员切换与个人选择，查阅布局结构、导入导出和外部网页安全边界。

## 扩展与二次开发

- [角色卡模板开发](character-sheet-template-development.md)：人物卡 iframe 的数据流、模板 API、事件约定和调试方式；参考模板位于 [template/](template/)。
- [Channel Embed API 开发指南](channel-embed-api-developer-guide.md)：为频道 iForm 或第三方 iframe 接入宿主事件、受管附件、便签、线索箱和世界内通知。
- [SealChat Connect](sealchat-connect.md)：让平台认可的独立网站复用 SealChat 登录态登录，或绑定网站已有账号；附零依赖示例网站。
- [UI 自定义包开发指南](ui-customization-package/ui-customization-package-development-guide.md)：开发主题、世界皮肤和高级 CSS/JavaScript UI 包；同目录附带可导入的赛博朋克 Demo 和 CSS 源码。
- [文字特效模板开发指南](text-effect-guide.md)：开发富文本文字演出和演出特效文字生成可直接导入的 CSS/JavaScript 模板。
- [LOG 排版样式开发指南](log-layout-style-authoring.md)：开发 LOG 自定义样式包、模板绑定、CSS、资源与兼容规则。
- [聊天装扮（Chat Skin）](chat-skin.md)：频道角色消息外观的数据结构、继承与快照规则、资源引用、DOM 约定和各输出端接入状态。
- [SealChat Bridge API](sealchat-bridge-api.md)：从外部宿主页面嵌入完整频道页并读取当前角色与消息流。
- [Webhook 外部数据操作 API](sealchat-webhook-api.md)：通过 Change Feed 与写入接口和外部系统进行消息同步。
- [隐式 BOT Interaction](bot-interaction.md)：从前端向频道 Primary BOT 发起不落库的临时调用并等待结果。

## Agent、MCP 与自动化

- [SealChat MCP 跑团助手](skills/sealchat-mcp/SKILL.md)：连接实例、检索记录、整理剧情回顾与战报，按授权管理资料和现场演出。
- [文字特效模板技能](skills/sealchat-text-effect/SKILL.md)：制作和校验聊天正文、演出大字的可导入 JSON 模板。
- [Agent Skills 目录与安装说明](skills/README.md)：按任务选择 [LOG 排版样式](skills/log-layout-style-designer/SKILL.md)、[小剧场房间与对话框](skills/skills%20sealchat-theater-room/SKILL.md)或 [UI 主题包](skills/skills%20sealchat-ui-theme-design/SKILL.md)设计工作流。
- [CLI 随附技能](https://www.npmjs.com/package/@sealchat/cli)：`sealchat-channel-app` 用于开发、测试、部署应用并挂载到工作台；`sealchat-mcp-cli` 用于通过命令行调用 MCP 工具、上传文件和编排布局。运行 `npx @sealchat/cli docs skills` 查看清单，`init` 会将技能写入工作区的 `.agents/skills/`。
- [平台 MCP 接入](mcp.md)：平台级 MCP、Personal API Key、OAuth、scopes、鉴权和工具访问约束。
- [Theater MCP](theater-mcp.md)：通过 MCP 读取、设计和控制 World Theater，以及频道嵌入和相关自动化能力。
- [SealChat Agent 爬取协议](SEALCHAT_AGENT_CRAWL_GUIDE_COMPACT.md)：只读 Agent 访问链接的 manifest、消息、计数、游标和安全约束。
- [频道未读提醒](channel-digest-push.md)：生成频道或世界摘要，并通过主动推送或带令牌接口交付给 Bot 或外部系统。

## 架构与内部设计

- [Internal Surface 独立运行环境](Internal_surface_architecture.md)：人物卡、便签、线索和频道组件脱离聊天主界面运行时的宿主、路由和复用架构。
- [小剧场对话框与角色演出资源设计方案](theater-dialog-module-design.md)：小剧场对话、立绘、演出资源和运行时设计；文档保留阶段性实现状态，应结合当前代码阅读。

这类文档主要用于理解内部结构和历史设计决策，不承诺形成长期稳定的公开 API。

## 功能参考、兼容性与来源资料

- [网页呈现](web-presentation.md)：配置网页的透明背景、极简 / 无框、越界展示和仅展示模式，查阅优先级、安全区协议和状态条示例。
- [世界级演出](world-presentation.md)：配置世界现场与频道例外，了解分屏、只读旁观、关键词触发和断线恢复。
- [屏幕叠加层与共享屏幕画板](screen-overlay.md)：个人绘制、世界原稿库、图片附件及实时演示；附协议、同步规则和叠加层接入方式。
- [小剧场回访](theater-replay.md)：录制事件、编排回放节拍、播放与分享回访，以及回访资源的生命周期。
- [LOG 排版落点](log-message-placement.md)：消息与附属元素的移动规则、批量重定位和多频道合并时间线的来源约束。
- [TTS Provider / Model / Voice 能力目录](tts-catalog.md)：TTS Provider、模型、音色、实例路由和创建能力的工程参考。
- [TTS 模型目录与定价](tts-pricing.md)：TTS 模型能力、计费模式、价格来源与最终结算规则。
- [CCFOLIA 导入功能来源说明](CCFOLIA_IMPORT_PROVENANCE.md)：说明 CCFOLIA 房间导入的独立实现来源、测试数据和内容权利边界。

仓库中还包含与具体功能配套的脚本、模板和示例资源，例如 `log-style-validate.py`、`template/` 和 `ui-customization-package/`。这些资源应从对应开发文档进入，而不是作为独立文档逐项维护索引。

## 文档维护

新增面向开发者、部署者或集成方的正式文档时，应放在 `doc/` 或其明确子目录，并在本索引的对应分类中增加一句简介。不要新建并行的 `docs/` 文档根目录，也不要把大段部署、配置、运维或协议细节复制回项目首页。

当实现与文档冲突时，以当前代码为准，并同步修正文档。阶段性设计稿应明确状态或基线，避免被误认为稳定接口。
