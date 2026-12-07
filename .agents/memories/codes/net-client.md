# net-client 踩坑记录

记录 `core/net` 出站客户端的取舍与依赖行为。

## H2 指纹与体积的取舍

现象：只替换 TLS 握手后，部分站点仍识别出非浏览器客户端。

根因：满足 JA3 只解决 TLS 层。HTTP/2 的 `SETTINGS` 帧顺序、初始窗口与优先级树同样参与指纹，
纯 `utls` 加 `http.Transport` 时这一层仍是 Go 默认值。

证据：`core/net/client.go` 的 `NewClient` 使用 `tls_client.NewHttpClient`；实测二进制体积
纯标准库 1.31 MB、`utls` 直连 5.57 MB、`tls-client` 8.13 MB，差额来自 H2 对齐与 `quic-go-utls`。

处置：选 `tls-client`，以约 2.6 MB 体积换取 H2 指纹一致。若日后体积成为硬约束，可退化为
`utls` 直连，但需接受 H2 层暴露。

遗留：`tls-client` 的 HTTP/3 依赖始终参与链接，`WithDisableHttp3` 只关功能不减体积。

## Cookie 容器需显式启用

现象：客户端收到的 `Set-Cookie` 不生效，第二次请求不带 Cookie。

根因：`tls-client` 的默认选项并不总带有可用 Cookie 容器，需显式传入。
不传时 `Do` 正常返回，只是 Cookie 被丢弃，问题表现为「登录态丢失」而非报错。

证据：`core/net/client.go` 的 `NewClient` 传入 `tls_client.WithCookieJar(tls_client.NewCookieJar())`；
测试 `TestCookiesPersistInClientJar` 覆盖两次请求的 Cookie 回传。

处置：构造时固定传入 Cookie 容器，一个 `Client` 一份，站点间天然隔离。

遗留：Cookie 目前只存在于内存，进程重启即失效。持久化需要经 `database` 落到 `cookie` 桶，
由站点层在 `init` 时恢复。

## fhttp 与标准库的类型隔离

现象：直接把 `net/http` 的请求交给客户端编译失败。

根因：`tls-client` 基于 `bogdanfinn/fhttp`，是 `net/http` 的独立分支，`Request`、`Response`、
`Cookie`、`CookieJar` 均为不同类型，不可互相赋值。

证据：`core/net/client.go` 定义了 `Request` 与 `Response` 两个自有结构；`Do` 内部构造
`fhttp.Request` 并把 `fhttp.Response` 收敛为自有类型；Cookie 转换在 `Cookies` 与 `SetCookies` 中完成。

处置：fhttp 只出现在 `core/net` 内部，其余模块（含 `core/proxy`）只见自有类型与 `net/http`。
避免 fhttp 类型扩散到内核与 `bind` 层。

遗留：新增客户端能力（上传、WebSocket、HTTP/3）时，仍需在 `core/net` 内做一次类型收敛。

## Cookie 持久化的作用域与时机

现象：进程重启后站点登录态丢失；若把带端口的域名原样写回，恢复阶段 Cookie 会被容器静默拒绝。

根因：其一，`tls-client` 的容器只在内存，进程退出即清空；其二，host-only Cookie 的归属主机
不带端口，而请求地址的 Host 含端口，直接回填 `Domain` 会让标准库容器判为非法域并丢弃。

证据：`core/net/cookie.go` 的 `snapshotLocked` 以 `hostOnlyHost` 去掉端口并记录 `HostOnly`
标记，`loadLocked` 仅在非 host-only 时回填 `Domain`；测试 `TestCookiePersistsAcrossClients`
与 `TestCookieScopeIsolation` 固定行为。

处置：按 `Options.Scope` 分作用域存储，一个作用域一条 JSON 记录，落在 `database` 的 `cookie` 桶；
只在 `SetCookies` 时快照落库，读取不写库。未提供 `Scope` 或 `Store` 时退回纯内存容器。
落盘前过滤已过期项，读取时再次过滤，另有 `Delete` 按作用域清除、`List` 返回作用域与数量。

遗留：过期项在下一次写入该作用域时才真正从库中消失，长期无写入的作用域会留下陈旧记录；
跨设备导入与加密存储均未实现。
