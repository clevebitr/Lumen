# 爬虫契约设计

## 综述

规则以 TypeScript 编写，导出固定入口；内核按方法表分派；宿主经 `LumenCall` 调用。
形状对齐 CatVod/FongMi，目的是让存量 JS 爬虫迁移时只需改导入与网络调用，不必重写数据组装。

与 CatVod 的三点差异是刻意的：

- 只保留脚本一种运行时，不支持 jar、Python、dex 并存；
- 网络行为由站点配置声明，规则代码不能选择代理、DoH 或指纹；
- 播放链路的本地反代支持逐请求回调规则，用于分片需要重新签名的站点。

## 目录

- 方法表
- 载荷与返回
- 站点配置
- ext 与能力位
- 网络策略优先级
- 播放链路与逐请求钩子
- 错误与取消
- 待定项

## 细节

### 方法表

| method | 载荷 | 返回 | 对应 CatVod |
| --- | --- | --- | --- |
| `init` | `{siteKey, ext, network, capability}` | `null` | `init(ctx, extend)` |
| `home` | `{filter}` | `{class, filters, list?}` | `homeContent(filter)` |
| `homeVideo` | `{}` | `{list}` | `homeVideoContent()` |
| `category` | `{typeId, page, filter, extend}` | `{page, pagecount, limit, total, list}` | `categoryContent(...)` |
| `detail` | `{ids}` | `{list}` | `detailContent(ids)` |
| `search` | `{keyword, quick, page}` | `{list}` | `searchContent(...)` |
| `play` | `{flag, id, vipFlags}` | `{parse, jx, url, header, subtitle?}` | `playerContent(...)` |
| `proxy` | `{params}` | `{url, header}` 或 `{body, contentType, status}` | `proxy(params)` |
| `live` | `{url}` | `{content}` | `liveContent(url)` |
| `destroy` | `{}` | `null` | — |

`home` 与 `homeVideo` 分开，是为了让宿主首页先渲染分类、再补推荐位，避免一次调用阻塞首屏。

`live` 的出参是单个 `content` 字符串：CatVod 的 `liveContent` 返回的就是文本，可能是分组 JSON、
TXT 或 M3U 原文，由宿主的直播解析器判断格式。内核不解释内容，只做透传。

### 载荷与返回

列表项沿用 CatVod 字段：`vod_id`、`vod_name`、`vod_pic`、`vod_remarks`，详情补充
`vod_year`、`vod_area`、`vod_actor`、`vod_director`、`vod_content`、`vod_play_from`、
`vod_play_url`。分类用 `type_id` 与 `type_name`，筛选用 `{key, name, value:[{n, v}]}`。

`vod_play_from` 以 `$$$` 分隔线路名，`vod_play_url` 以 `$$$` 分隔线路、线路内以 `#` 分隔剧集、
剧集内以 `$` 分隔名称与标识，与 CatVod 保持一致，宿主侧解析逻辑可原样复用。

列表项只允许上述字段，未知字段由内核丢弃，避免规则塞入大对象后经 cgo 边界传输。

### 站点配置

```json
{
  "key": "demo",
  "name": "Demo",
  "type": 3,
  "api": "./demo.js",
  "searchable": 1,
  "timeout": 30,
  "ext": {},
  "network": {
    "profile": "chrome_150",
    "proxy": "socks5://127.0.0.1:7890",
    "doh": "https://dns.alidns.com/dns-query",
    "forceHTTP1": false,
    "followRedirect": true,
    "retries": 1,
    "concurrency": 2,
    "qps": 5,
    "headers": {"Referer": "https://site.example/"}
  }
}
```

`type` 保留字段但只有 `3`（脚本）有效，其他值在装载时报错而非静默忽略——静默忽略会让用户
以为 jar 站点能跑。

### ext 与能力位

`ext` 按原样透传给规则，既有站点里它可能是对象，也可能是远程 JSON 的 URL 字符串；后者由
内核按需拉取并缓存，缓存经 `filemanager` 落盘。

`capability` 由内核在 `init` 时下发，字段含 `challenge`（是否有人机验证弹窗能力）、`files`
（是否有文件存储）、`proxy`（是否有本地反代）、`hostVersion`、`abi`。规则据此决定降级路径，
例如无 `challenge` 时跳过需要验证的站点。

### 网络策略优先级

三层覆盖，方向固定：

| 层 | 可决定 | 不得决定 |
| --- | --- | --- |
| 宿主全局 | 指纹、代理、DoH、超时、重试、限速 | — |
| 站点配置 | 覆盖上层的任意项 | — |
| 规则单次请求 | 请求头、单次超时 | 代理、DoH、指纹、重定向、限速 |

规则尝试设置被禁字段时内核忽略并记 Warn，不返回错误。理由：这类字段若可被第三方规则改写，
就等于让规则决定流量走向，既破坏指纹一致性，也让排障无从下手。

### 播放链路与逐请求钩子

`play` 返回 `url` 与 `header`，内核把「地址 + 固定头」登记到 `core/proxy` 并返回 `/v/<id>`。

站点若声明需要动态签名，`play` 可返回钩子标记：内核登记钩子而非静态地址，反代每收到一个
分片请求就回调规则的 `proxy` 方法，载荷含 `path`、`query`、`header`、`range` 与站内参数，
返回真实地址与头，或直接返回响应体。

约束：

- 同一会话的脚本运行时串行，钩子回调不得并发进入；
- 单次钩子回调超时 5 秒，超时按上游失败处理；
- 钩子抛错返回 502，不重试——重试会让需要一次性令牌的分片重复消费；
- `Range`、CORS、逐跳头由反代统一处理，钩子不重复实现。

### 错误与取消

统一错误结构 `{code, message, retryable}`，`code` 取值：

- `rule`：规则自身抛错；
- `network`：出站失败；
- `challenge`：命中人机验证且未通过；
- `timeout`：超时；
- `unsupported`：当前环境缺少所需能力；
- `runtime`：脚本运行时异常，含 panic 与栈。

`LumenCancel(token)` 映射到 `context`，取消需同时打断网络请求与脚本执行。脚本侧能否被中断
取决于运行时是否支持中断正在执行的语句，此项需在运行时层验证。

## 待定项

- 直播的返回形态：`live` 目前原样透传文本（分组 JSON、TXT 或 M3U），是否需要额外的结构化出参；
- 规则热更新：脚本版本、灰度与回滚的归属；
- `ext` 为远程地址时的失效策略：缓存 TTL 与手动刷新入口；
- 列表字段裁剪：是否需要白名单配置，避免站点特有的扩展字段被内核丢弃后无法取用。
