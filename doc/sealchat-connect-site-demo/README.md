# SealChat Connect 示例网站

零依赖的 Node.js 18+ 示例，演示本站注册/登录、SealChat 跳转与弹窗登录、静默检测、绑定冲突拒绝和解除绑定。完整协议见 [SealChat Connect](../sealchat-connect.md)。

## 最小测试页

[`demo.html`](demo.html) 只包含「使用 SealChat 认证」按钮和身份 JSON 结果，没有框架、构建步骤或外部资源。服务启动后直接访问 **`http://localhost:5173/demo`**。原有完整账号绑定示例仍在 `/`。

支持三种打开方式：

- **直接部署**：按下方命令启动服务，打开 `/demo`。
- **HTML / iframe 嵌入**：将下面代码粘贴到 HTML 页面或 SealChat iForm。
- **整页 HTML 嵌入**：将 `demo.html` 全部内容复制到 iForm HTML 中，或直接用浏览器打开该文件；将页面「Demo 服务地址」填写为已启动的服务地址。

```html
<iframe
  src="http://localhost:5173/demo"
  title="SealChat Connect 测试"
  style="width:100%;height:560px;border:0"
  sandbox="allow-scripts allow-same-origin allow-popups allow-popups-to-escape-sandbox"
></iframe>
```

认证通过弹窗完成，兑换结果直接回传给测试页，因此内嵌页不需要读取第三方 Cookie。页面验证消息的来源窗口、服务 origin 和本次请求随机 ID。opaque origin 的 HTML 嵌入页也可接收结果。iForm 的实际 sandbox 必须允许弹窗并允许弹窗脱离 sandbox；若被浏览器拦截，请允许弹窗后重试。

HTML 页仅负责展示，**仍需要配套 Node 服务兑换 code**；`client_secret` 只配置在服务端。这个测试工具允许从不同网页嵌入，适合接入验证，不作为生产授权组件。

## 启动服务

在 SealChat「平台管理 → 外站登录」登记：

- 回调地址：`http://localhost:5173/auth/sealchat/callback`
- 入口地址：`http://localhost:5173/demo`
- 启用「登录免确认」以体验自动登录。

从仓库根目录启动，无需安装依赖：

```bash
SEALCHAT_URL=http://chat.example.com:5230 \
CLIENT_ID=scc_xxx CLIENT_SECRET=scs_xxx \
PUBLIC_URL=http://localhost:5173 \
node doc/sealchat-connect-site-demo/server.mjs
```

PowerShell：

```powershell
$env:SEALCHAT_URL = 'http://chat.example.com:5230'
$env:CLIENT_ID = 'scc_xxx'
$env:CLIENT_SECRET = 'scs_xxx'
$env:PUBLIC_URL = 'http://localhost:5173'
node doc/sealchat-connect-site-demo/server.mjs
```

`SEALCHAT_URL` 应包含实际部署前缀。打开 `http://localhost:5173`，未登录本站时会先尝试一次静默登录；需要绑定已有账号时，先使用示例的本站账号登录，再点击「绑定 SealChat 账号」。

可用 `PORT=8080` 修改监听端口；未配置 `PUBLIC_URL` 时默认生成 `http://localhost:8080`。可用 `HOST=0.0.0.0` 指定监听地址。部署在反向代理后时，`PUBLIC_URL` 填浏览器访问的公开地址，`PORT` 填实际监听端口，并在 SealChat 登记对应的完整回调地址。SealChat 和示例网站都可直接使用 HTTP，域名、局域网 IP 和本机地址均可，无需证书或额外开关。示例在 HTTP 下不会设置 Secure Cookie。

例如局域网部署可设置 `SEALCHAT_URL=http://192.168.1.10:5230`、`PUBLIC_URL=http://192.168.1.20:8080`、`PORT=8080`、`HOST=0.0.0.0`，登记回调 `http://192.168.1.20:8080/auth/sealchat/callback`，再打开 `http://192.168.1.20:8080/demo`。HTTP 会明文传输认证信息；HTTPS 宿主嵌入 HTTP iframe 仍可能被浏览器拦截，可使用 HTTP 宿主或直接打开示例。

示例将随机 `state` 同时保存在内存和浏览器 HttpOnly Cookie 中，回调时检查两者，校验兑换结果的 `intent`、`clientId`；绑定时还会检查当前本站账号与发起时一致，并拒绝覆盖已有绑定。`client_secret` 仅由示例后端使用。

账号、会话、绑定关系和待处理请求均只保存在内存，重启即清空。该示例用于验证接入流程，不是生产账号系统。不要把真实密钥写入源码或提交到仓库。

相关回归测试：

```bash
go test ./service ./api -run TestExternalAuth -count=1
node ui/scripts/sealchat-connect-regression.cjs
node --check doc/sealchat-connect-site-demo/server.mjs
node --test doc/sealchat-connect-site-demo/demo-regression.mjs
```

最小页回归测试使用本机模拟 SealChat，无需配置真实站点或密钥；覆盖后端兑换、嵌入结果回传、opaque origin、伪造消息拒绝和回调重放拒绝。
