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
