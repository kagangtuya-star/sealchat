# SealChat 频道应用发布与远程更新指南

SealChat 频道应用采用类似 Foundry VTT（FVTT）MOD 的**外部发布清单 + 确定性 ZIP** 分发模型：

- ZIP 包内的 `manifest.json`（Schema v1）保持最小化与强校验，决定运行时权限与入口，不因分发渠道变化而改变；
- 每次发布时在 GitHub Release（或任意 HTTPS 静态站点）同时上传两份资产：
  1. `<appId>-<version>.zip`（确定性构建产物）
  2. `sealchat-app.json`（外部发布清单，记录最新版本号、ZIP 下载地址、SHA-256、更新日志、兼容性、能力预览与市场元数据）

用户只需复制一次**永久清单链接**（例如 `https://github.com/<owner>/<repo>/releases/latest/download/sealchat-app.json`），即可在 SealChat 中一键安装，并在后续版本发布时自动检测更新、一键升级或回滚。

---

## 一、快速配置 GitHub Actions 自动发布

### 1. 新建应用时直接生成工作流

```bash
npx @sealchat/cli app create my-app --template backend --with-github-release
```

### 2. 为已有应用初始化发布工作流

在应用目录（或 Monorepo 子目录）执行：

```bash
npx @sealchat/cli app init-release .
# Monorepo 示例：自动识别相对于 Git 根目录的 APP_DIR
npx @sealchat/cli app init-release apps/my-app
```

命令会生成 `.github/workflows/sealchat-app-release.yml`。默认工作流在 GitHub Release 发布（`release: [published]`）时自动执行：

1. 将 Release 标签（例如 `v1.2.0` → `1.2.0`）同步到工作区内的 `manifest.json`（不向 `main` 回写提交）；
2. 运行 `npx @sealchat/cli app validate` 与 `npx @sealchat/cli app test --json` 验收；
3. 运行 `npx @sealchat/cli app pack --json` 生成确定性 ZIP 并计算 SHA-256；
4. 运行 `npx @sealchat/cli app release-manifest` 生成校验通过的 `sealchat-app.json`（自动读取 GitHub Release Body 作为 `changelog`）；
5. 使用 `gh release upload <tag> <zip> sealchat-app.json --clobber` 上传资产，并在 Actions Summary 中输出永久安装链接。

> **权限说明**：工作流仅使用 GitHub 内置的 `GITHUB_TOKEN`（`permissions: { contents: write }`），无需配置任何额外 Secrets。

### 3. 发布一个新版本

1. 推送代码到 GitHub；
2. 在 GitHub 仓库打开 **Releases → Draft a new release**；
3. 创建 SemVer 标签（如 `v1.0.0`、`v1.1.0`），填写更新日志并点击 **Publish release**；
4. 等待 Actions 完成（通常 30–60 秒），Release 资产列表会出现 `<appId>-1.0.0.zip` 与 `sealchat-app.json`。

用户即可使用永久链接安装与自动追踪更新：

```text
https://github.com/<owner>/<repo>/releases/latest/download/sealchat-app.json
```

> **提示**：粘贴 GitHub 仓库主页链接会安装最新版；粘贴指定标签页链接（`https://github.com/<owner>/<repo>/releases/tag/v1.0.0`）会安装该标签的版本。清单中的 `manifestUrl` 用于后续更新，不改变本次安装版本。若预览后应用 ID、版本或 SHA-256 变化，需要重新预览。

---

## 二、配置发布与市场元数据（`package.json`）

`sealchat app release-manifest` 会自动读取 `manifest.json`、`package.json` 以及可选的 `package.json -> sealchat.release` 字段来填充 `sealchat-app.json`（同时为未来的应用市场预留标准元数据）：

```json
{
  "name": "my-dice-board",
  "version": "1.2.0",
  "description": "支持多人联动的 TRPG 战斗与骰子面板",
  "license": "MIT",
  "author": "Your Name <you@example.com> (https://example.com)",
  "homepage": "https://github.com/owner/my-dice-board",
  "repository": "https://github.com/owner/my-dice-board",
  "bugs": "https://github.com/owner/my-dice-board/issues",
  "keywords": ["trpg", "dice", "combat"],
  "sealchat": {
    "release": {
      "summary": "多人同步骰子与先攻面板",
      "minSealChatVersion": "20260401",
      "category": "tabletop",
      "icon": "https://raw.githubusercontent.com/owner/my-dice-board/main/assets/icon.png",
      "screenshots": [
        "https://raw.githubusercontent.com/owner/my-dice-board/main/assets/screen-1.png"
      ]
    }
  }
}
```

---

## 三、`sealchat-app.json` 发布清单规范（Schema v1）

完整 JSON Schema 随 `@sealchat/cli` 导出为 `@sealchat/cli/release-manifest-schema`。

```json
{
  "schemaVersion": 1,
  "kind": "sealchat-channel-app-release",
  "id": "sealchat.app.dice-board",
  "name": "Dice Board",
  "version": "1.2.0",
  "summary": "多人同步骰子与先攻面板",
  "manifestUrl": "https://github.com/owner/my-dice-board/releases/latest/download/sealchat-app.json",
  "downloadUrl": "https://github.com/owner/my-dice-board/releases/download/v1.2.0/sealchat.app.dice-board-1.2.0.zip",
  "sha256": "<64位小写十六进制 ZIP SHA-256>",
  "size": 184320,
  "releaseUrl": "https://github.com/owner/my-dice-board/releases/tag/v1.2.0",
  "changelog": "新增先攻顺序拖拽排序。",
  "publishedAt": "2026-04-18T12:00:00Z",
  "prerelease": false,
  "compatibility": {
    "manifestSchemaVersion": 1,
    "minSealChatVersion": "20260401"
  },
  "runtime": {
    "hasBackend": true,
    "defaultScope": "channel",
    "frontendCapabilities": ["context.read", "backend.call", "events.subscribe"],
    "backendCapabilities": ["storage.read", "storage.write", "events.publish"]
  },
  "marketplace": {
    "authors": [{ "name": "Your Name", "url": "https://example.com" }],
    "homepage": "https://github.com/owner/my-dice-board",
    "repository": "https://github.com/owner/my-dice-board",
    "license": "MIT",
    "category": "tabletop",
    "tags": ["trpg", "dice"]
  }
}
```

### 字段要点

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `schemaVersion` | 是 | 固定为 `1` |
| `kind` | 是 | 固定为 `"sealchat-channel-app-release"` |
| `id` | 是 | 必须与 ZIP 内 `manifest.json` 的 `id` 完全一致，否则服务端拒绝安装/更新 |
| `name` | 是 | 展示名称（1–100 字符） |
| `version` | 是 | 必须与 ZIP 内 `manifest.json` 的版本一致，推荐使用 SemVer（如 `1.2.0`、`1.3.0-beta.1`） |
| `downloadUrl` | 是 | HTTPS 直链，指向对应版本的 ZIP 包（大小 ≤ 32 MiB） |
| `manifestUrl` | 推荐 | 指向最新版本清单的永久 HTTPS 地址（用于自动检查更新） |
| `sha256` | 强烈推荐 | ZIP 文件的 64 位小写 SHA-256，服务端下载后强制校验 |
| `size` | 推荐 | ZIP 字节数，下载时校验 |
| `releaseUrl` | 否 | Release 页面链接 |
| `changelog` | 否 | 纯文本或 Markdown 更新日志（上限 64 KiB） |
| `compatibility` | 否 | `manifestSchemaVersion`、`minSealChatVersion` 和 `maxSealChatVersion`（含上下限，支持 SemVer 或 `YYYYMMDD` 构建号） |
| `runtime` | 否 | 能力与后端预览摘要；**实际权限始终以 ZIP 内 `manifest.json` 校验结果为准** |
| `marketplace` | 否 | 预留的作者、主页、图标、截图、分类、标签等市场元数据 |

---

## 四、手动生成清单与自建 HTTPS 托管

如果不使用 GitHub Releases，可以把 ZIP 和 `sealchat-app.json` 托管在任意支持 HTTPS 的静态对象存储或 Web 服务器（如 Cloudflare R2、OSS、Nginx）：

```bash
# 1. 打包 ZIP
npx @sealchat/cli app pack .

# 2. 生成发布清单
npx @sealchat/cli app release-manifest . \
  --zip dist/pack/sealchat.app.demo-1.0.0.zip \
  --download-url https://apps.example.com/demo/v1.0.0/sealchat.app.demo-1.0.0.zip \
  --manifest-url https://apps.example.com/demo/sealchat-app.json \
  --changelog-file CHANGELOG.md \
  --out dist/pack/sealchat-app.json
```

将两份文件上传到对应 HTTPS 路径后，把 `https://apps.example.com/demo/sealchat-app.json` 分发给用户即可。

---

## 五、在 SealChat 中通过链接安装与更新

### 1. 所有安装入口

- **频道应用抽屉 / 工作台 → 添加应用 → 从链接安装**（世界管理员）：粘贴链接 → 解析预览（版本、作者、能力、更新日志、兼容性）→ 下载并安装 → 审核权限并启用 → 选择添加到频道或世界。
- **世界详情 → 世界应用库 → 从链接安装**（世界管理员）：集中安装、绑定/修改更新链接、手动检查更新、一键升级、版本回滚。
- **平台管理 → 频道嵌入工具 → 从链接创建应用**（平台管理员）：创建平台级应用模板，支持更新检查、一键升级与回滚；所有跟随该模板的世界会自动切换代码。

### 2. GitHub 镜像加速与自动回退

- 对于 `github.com`、`raw.githubusercontent.com`、`gist.githubusercontent.com` 的清单与 ZIP 下载，默认启用镜像加速（复用了 SealChat 的 `updateCheck.downloadProxy`，默认 `https://sealchat-update.aivu.top/`，也可在 `channelApp.downloadProxy` 单独覆盖）；
- 若镜像站超时或返回非 2xx，服务端会**自动回退直连 GitHub**；
- 管理员也可在安装面板中手动关闭「使用 GitHub 镜像加速」开关；
- 所有远程拉取均复用 SSRF 防护传输层：仅允许 HTTPS、禁止重定向至非 HTTPS、拒绝回环/内网/保留 IP 地址。

### 3. 自动检查更新、权限审核与回滚

- **去重缓存与条件请求**：多个世界和平台模板共享同一 `manifestUrl` 的检查结果。20 秒内重复检查复用缓存，之后通过 `If-None-Match` / `If-Modified-Since` 请求，收到 `304 Not Modified` 时复用已有清单。
- **后台定期检查**：默认每 6 小时检查一次开启 `autoCheck` 的远程应用；平台应用模板发现新版本时会向平台管理员发送站内通知。
- **全部更新**：频道应用栏仅列出当前频道使用的世界应用，同一应用的多个实例只更新一次；世界应用库覆盖整个世界；平台管理覆盖所有未归档的远程应用模板。世界应用更新影响该世界所有实例，平台模板更新影响所有引用它的世界。未绑定清单、检查失败、不兼容和预发布版本不参与批量更新。
- **确认与重试**：管理端读取 `update.batchEligible`，逐项调用已有更新接口，提交 `batchUpdate: true` 和 `expected: {id, version, sha256}`（摘要取自 `update.latestZipSha256`）。服务端复核已绑定的清单和确认版本；失败项可单独重试。关闭自动检查不影响手动检查和更新。
- **安全更新原则**：一键更新会保留全部实例、世界配置、密钥、外部 Token 与应用存储；**新增能力永远不会自动批准**（应用状态会变为 `部分权限`，需世界管理员显式审核）。
- **快速回滚**：每次更新都会在 `source_meta_json` 记录上一版本的 `previousPackageHash` 与 `previousVersion`；若新版本出现问题，可在世界应用库或平台模板管理中一键回滚。

### 4. 服务端配置项（`config.yaml`）

```yaml
channelApp:
  # 可选：单独指定频道应用远程下载的 GitHub 镜像代理前缀；留空时复用 updateCheck.downloadProxy
  downloadProxy: ""
  # 可选：是否启用后台定时检查远程频道应用更新（默认 true）
  updateCheckEnabled: true
  # 可选：后台检查间隔秒数（默认 21600，即 6 小时）
  updateCheckIntervalSec: 21600
```
