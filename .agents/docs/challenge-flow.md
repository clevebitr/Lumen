# 人机验证流程设计

## 综述

部分站点由 Cloudflare 等风控层保护，TLS 指纹伪装不足以通过，必须由真人完成验证（点击
「我不是机器人」、输入验证码或滑动）。内核无法自行完成，但可以编排：把验证页交给宿主渲染，
用户完成后把安全标记交回内核，规则继续执行。

三条约束决定了整体形状：

1. 现行契约是同步的 `LumenCall`，而验证需要内核在调用进行中反过来请求宿主，必须新增事件通道；
2. `cf_clearance` 一类标记与访客绑定（UA、出口 IP），验证页与后续请求必须使用同一身份；
3. 验证页及其 DOM 属不可信输入，宿主与内核都要按不可信处理。

结论：内核新增挑战编排层，宿主负责渲染并回传 Cookie，事件通过长轮询传递，验证结果默认由
内核回填到站点会话。

## 目录

- 参与方与职责
- 调用时序
- 规则侧接口
- 内核侧结构
- 宿主侧要求
- Cookie 处理
- 平台差异
- 安全约束
- 待定项

## 细节

### 参与方与职责

| 参与方 | 职责 | 不负责 |
| --- | --- | --- |
| 规则（TS） | 判断何时需要验证、声明参数、决定验证后是否继续 | 渲染、Cookie 解析 |
| `core/net` | 识别被风控的响应，返回 `ErrChallenge` | 弹窗、编排 |
| `core/challenge` | 登记、排队、超时、取消、Cookie 回填 | 渲染、UI 线程 |
| `bind` | 新增两个 method，不新增 C 函数 | 判定、解析 |
| 宿主 | 渲染 WebView、采集 Cookie、回传结果 | 解析 Cookie 属性 |

### 调用时序

```
规则  lumen.challenge.open(spec)
  │        │ 登记任务，阻塞等待
  │        ▼
宿主 UI 循环 ── lumen.challenge.next({timeout:3000}) ──▶ 返回 spec 或空
  │ 弹窗渲染 spec.url，用 spec.userAgent 覆盖 UA
  │ 用户完成验证，宿主采集 Cookie 与 HTML
  ▼
     lumen.challenge.resolve({id, cookies, html, finalUrl})
  │        │ 唤醒等待中的任务
  ▼        ▼
 拿到结果   按 cookieMode 回填并持久化
```

长轮询而非回调：`bind` 层保持单入口，不必处理 `AttachCurrentThread`、全局引用与跨线程异常；
人工验证本身有秒级延迟，3 秒轮询的开销可忽略。

### 规则侧接口

`lumen.challenge.open(spec)` 返回 Promise，内部对应内核的一次阻塞调用。

```
spec: {
  url: string                 必填，验证页地址
  userAgent?: string          缺省由内核填入当前指纹的 UA
  cookieMode?: 'auto'|'manual' 缺省 auto
  timeoutMs?: number          缺省 120000
  returnHtml?: boolean        缺省 false
}
result: { ok: boolean, cookies?: string, html?: string, finalUrl?: string, error?: string }
```

`auto`：内核解析 Cookie 并注入站点会话，同时落盘；`manual`：只回传原始字符串与 HTML，
由规则自行处理。`manual` 用于规则要自己控制注入时机或额外处理来源标记的场景。

CLI 等无 UI 环境直接返回 `error: "unsupported"`。规则必须把挑战写成可选分支，不得作为
必经路径。

### 内核侧结构

- `core/net` 在响应命中风控特征（403/503 且带 `cf-mitigated`，或正文含挑战特征串）时返回
  `ErrChallenge`，并把已读的响应摘要带上；规则 `catch` 后决定是否开窗；
- `core/challenge` 维护任务表：`id` 为随机值，登记时带站点作用域与 UA；同一会话串行，
  同时只允许一个弹窗，其余排队；
- 唤醒路径有三条：宿主 `resolve`、调用方取消（`LumenCancel`）、超时；
- `destroy` 时清空任务表并在途唤醒，避免宿主 UI 悬挂。

`bind` 新增的 method 为 `challenge.next` 与 `challenge.resolve`；二者都是普通 `LumenCall`
载荷，不改变 C ABI。

### 宿主侧要求

- **UA 必须一致**：验证页的 UA 必须等于内核当前指纹的 UA（`spec.userAgent`），否则拿到的
  `cf_clearance` 在后续请求中无效；
- **Android**：`CookieManager.getCookie` 只返回 `name=value` 串，`Secure`/`HttpOnly` 项须传
  `https://` 开头的 URL 才会返回；`flush()` 只调一次，不得放进轮询循环；
- **出口 IP 必须一致**：站点启用代理时，WebView 也要走同一出口，否则标记绑定的 IP 与内核
  请求不符；
- 弹窗关闭、用户返回、超时都要调 `resolve` 或取消，不得只关窗口不回报。

### Cookie 处理

宿主回传的是 Cookie 头格式字符串，内核负责结构化：

- 属性重建：`Domain` 取目标 host，`Path` 取 `/`，`Secure` 按地址是否为 https 推断；
- **不臆造 `Expires`**：拿不到属性时按会话 Cookie 处理，进程存活期内有效；
- 注入走已有的 `CookieStore`，作用域为站点键，因此自动持久化，不新增存储机制；
- 若站点配置了代理，标记应记录出口 IP；换代理后该标记视为失效，需重新验证。

### 平台差异

| 平台 | 验证页 | 可取信息 | 限制 |
| --- | --- | --- | --- |
| Android | 系统 WebView | Cookie 串、正文 | 无 Cookie 属性，UA 需显式设置 |
| 桌面 | JCEF | Cookie 含属性、正文 | 增加 Chromium 依赖与启动开销 |
| CLI | 无 | 无 | 直接返回 unsupported |

桌面若改用 JavaFX WebView，将没有 Cookie 读写接口，等于只能走 `manual` 且成功率低，故不采用。

### 安全约束

- 宿主侧限制导航白名单，只允许 `spec.url` 的同源跳转；禁用 JS Bridge、下载与 `intent://`；
- 内核侧对回传的 Cookie 与 HTML 设长度上限，HTML 只透传不解析；
- 任务表按会话隔离，`id` 不可枚举；`resolve` 只接受登记过的 `id`，重复 `resolve` 视作无效。

### 待定项

- 标记失效探测：`cf_clearance` 失效后表现为再次返回 `ErrChallenge`，是否需要计数并在多次失败
  后标记站点不可用；
- 站内跳转：用户可能在验证页内继续点击，`finalUrl` 与正文的取舍需与规则协商；
- 验证码图像：若站点要求识图输入，是否由宿主提供输入框与提示文案的自定义入口；
- 出口对齐：能否让 WebView 经本地反代出网，从根上保证 IP 一致，代价是验证页的 TLS 指纹
  变为 WebView 自身。
