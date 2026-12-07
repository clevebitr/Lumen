# proxy-server 踩坑记录

记录 `core/proxy` 的平台限制与协议细节。

## Android 明文回环被默认拦截

现象：Android 上宿主访问 `http://127.0.0.1:<port>` 直接被拒，反代看起来没启动。

根因：Android 9 起默认禁止明文 HTTP，回环地址同样受限。内核侧监听正常，拦截发生在宿主进程。
桌面端与 Termux 无此限制，问题只在真机暴露。

证据：`core/proxy/server.go` 的 `Start` 只负责绑定 `127.0.0.1:0`，不做 TLS。

处置：由宿主在 `AndroidManifest` 的网络配置中放行 `127.0.0.1` 明文，或整体开启明文流量。
内核不做自签证书方案：证书校验会牵连 ExoPlayer 与 WebView 各自的信任配置。

遗留：若日后改为 HTTPS 回环，需要内核内置自签证书并把证书指纹交给宿主固定。

## Range 与流式转发

现象：视频拖动进度条后播放卡住，或 WebView 中取不到总时长。

根因：播放器靠 `Range` 分段请求并依赖 `Content-Range` 与 `Accept-Ranges` 判断总长；若代理
缓冲整段响应或忽略逐跳头处理，分段语义就丢了。跨域场景还需把 `Content-Range` 暴露给页面。

证据：`core/proxy/server.go` 的 `requestHeaders` 透传部分 `Range` 与条件请求头；
`copyResponseHeaders` 丢弃逐跳头；`stream` 以 32 KiB 分块写出并逐块 `Flush`。

处置：请求头按白名单透传，响应体边读边写不缓冲；CORS 的 `Expose-Headers` 显式包含
`Content-Range`、`Accept-Ranges`、`Content-Length`。

遗留：目前不处理上游 `302` 跳转后的 Cookie 与头部重放，若源站切片域名与主页域名不同，
固定头会一并带给 CDN 域名。是否按域名收窄，待站点层提供策略后再定。

## 回环无令牌的暴露面

现象：设备上任何程序都能访问 `127.0.0.1:<port>`，包括其他应用与浏览器页面。

根因：只绑定回环地址只挡住局域网，挡不住同设备进程。当前设计未加入访问令牌。

证据：`core/proxy/server.go` 的 `Register` 以 16 字节随机标识作为路径，虽然不可枚举，但它
不作为鉴权手段；`serve` 只按标识查表，不校验调用方。

处置：本期按「仅回环」实施，未加令牌。风险在于同设备恶意程序可借内核已注入的请求头访问源站。

遗留：若需要收紧，可在路径前缀加入每次启动生成的随机令牌，由宿主经 `init` 获取；改动集中在
`Server.Start` 与 `Register`，不影响播放端拼接方式。
