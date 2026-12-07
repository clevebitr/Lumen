# 爬虫内核架构

## 综述

本项目为跨端影视客户端提供内容源能力。参考 CatVod/FongMi 的 Spider 抽象，但不再沿用
JVM 内部的插件加载方式，改为「Go 内核 + TypeScript 站点规则 + JVM 宿主」三段式。

三条设计约束决定了取舍：

1. 站点规则需要能独立分发与热更新，且作者侧要有完整的补全与查错能力；
2. 内核需要覆盖 Android（arm64/armv7）、桌面（Windows/Linux），构建过程要能在手机与 PC 之间迁移；
3. 宿主侧已有 Compose 与 ExoPlayer 资产，内核替换不得要求重写界面与播放链路。

结论：内核使用纯 Go 实现，站点规则使用 TypeScript 编写并由 esbuild 预打包，二者通过单入口
JSON 调用桥接，宿主侧以 JNI 加载内核动态库。

## 目录

- 分层与依赖方向
- 仓库结构
- 测试分层
- 调用契约
- 规则层
- 网络
- 持久化
- 宿主接入
- 构建矩阵
- 与既有性能待办的对应
- 待定项与风险

## 分层与依赖方向

```
app（宿主外壳层，KMP）
  └─ bind（c-shared 导出层，JNI 薄壳，仅此处启用 cgo）
       ├─ core（Go 内核：站点分派、会话、解析、缓存）
       │    ├─ rules（TypeScript 站点脚本）
       │    └─ net（TLS 指纹、Cookie、代理、条件请求）
       └─ shared（跨层基建：database、filesystem、log、crash）
```

依赖单向向下。宿主不得直接依赖规则实现，规则不得直接持有网络栈，内核不得依赖任何 UI 概念。

`shared` 位于依赖图最底层，判定标准是「只被引用、不引用他人」：它只提供持久化、文件、
日志与崩溃兜底，不得出现站点、线路、剧集等内核业务概念，也不得反向依赖 `core`。
`core` 与 `bind` 可同时引用 `shared`，二者之间仍保持单向。

CatVod 的多运行时（dex / Python / QuickJS / Node 并存）不继承：本项目只保留脚本一种运行时，
需要原生性能的站点以内核内置站点实现补充，而不是引入第二种插件格式。

## 仓库结构

```
app/                宿主外壳层（KMP）
cmd/tvmux/          CLI 调试器，规则与内核的唯一日常验证入口
core/site/          站点配置模型、分派表、ext 解析
core/spider/        方法表定义与载荷结构体
core/engine/js/     Sobek 运行时池、宿主 API 注入、脚本缓存
core/net/           TLS 指纹客户端、Cookie 会话、条件请求缓存、代理与 DoH
core/parse/         HTML、JSON、加解密工具
core/proxy/         本地反代：回环监听、请求头注入、跨域应答
core/filemanager/   命名空间化的文件管理：命名映射、配额与过期清理
core/challenge/     人机验证编排：任务表、超时、Cookie 回填
rules/              TypeScript 站点脚本与 .d.ts 类型声明
bind/               c-shared 导出层，仅此处启用 cgo
shared/database/    bbolt 缓存存储与 JSON 配置快照
shared/filesystem/  规则缓存与临时文件的路径约定与读写
shared/log/         分级日志，内核与导出层共用
shared/crash/       panic 捕获与错误降级
```

## 测试分层

测试不置于业务目录，统一放在 `tests/` 下，按被测包同构划分，包名一律为外部测试包
（`filesystem_test`、`log_test`），仅引用被测包的导出符号。

该约束的代价与配套做法：

- Go 不允许跨包访问未导出标识符，内部实现细节不得进入断言；确需覆盖时改为经导出 API
  间接验证，不为此新增导出符号；
- 覆盖率必须显式指定 `-coverpkg`，且只将 `tests/` 作为测试目标，否则无测试文件的包会把
  已有计数覆盖为零：`go test -coverpkg=./shared/... -coverprofile=cover.out ./tests/...`；
- 测试仍属同一 Go 模块，不引入 `go.work` 或 `replace`，CI 保持单条命令；
- 平台分支文件（如 `sync_windows.go`）由构建标签决定，交叉编译验证在业务目录进行，
  不因测试位置而改变。

## 调用契约

内核对外只暴露三个 C 函数，参数与返回值均为 UTF-8 字符串：

| 函数 | 用途 |
| --- | --- |
| `LumenCall(method, payload)` | 同步调用，返回结果 JSON |
| `LumenCancel(token)` | 取消指定调用，用于页面离开与快速切换 |
| `LumenVersion()` | 返回内核版本与 ABI 版本，供宿主做兼容判定 |

`method` 命名与宿主既有接口逐一对应，避免两端各自演化：

| method | 载荷要点 |
| --- | --- |
| `init` | 站点配置、ext、宿主能力位 |
| `home` | 页码；返回视频列表与分类 |
| `category` | 分类标识、页码、筛选值 |
| `detail` | 站点内标识；返回详情与前若干集 |
| `search` | 关键词、页码、快速标志 |
| `play` | 线路标志、剧集标识；返回可播放地址与请求头 |
| `proxy` | 代理路径与方法，供规则侧改写媒体地址 |
| `destroy` | 释放运行时 |

调用是阻塞的，宿主在 IO 线程发起。取消以 token 传递，内核将其映射为 `context` 取消，
使网络请求与脚本执行同时中断。

## 规则层

规则使用 TypeScript 编写，通过 esbuild 打包为单文件 CommonJS，target 固定为 es2019。
脚本运行在 Sobek 上（纯 Go 的 goja 分支），因此有三条限制必须写进作者文档：

- 不支持 ES 模块，导入必须在打包期解析完毕；
- 不支持 async 迭代器，异步只使用 Promise 与 async/await；
- 不提供 Node 内置模块，网络与本地存储经内核注入的全局对象访问。

宿主注入的 API 与 CatVod 的 `req`、`pdfh`、`pdfa`、`local` 保持同名同义，便于复用存量站点脚本。
类型声明维护在 `rules/api.d.ts`，是作者侧 LSP 补全的唯一来源；新增注入 API 时必须同步该文件。

## 网络层

- 请求统一走 `tls-client`（基于 utls 的纯 Go 实现），按站点声明选择浏览器指纹；
  TLS 指纹被限制的站点不再需要 WebView 兜底，这是相对现有实现的主要收益；
- Cookie 按站点作用域隔离，请求前后自动注入与吸收；
- 启用磁盘缓存与 `ETag` / `Last-Modified` 条件请求，二次进入页面接近零网络；
- 同一 key 的并发请求在内核侧合并，失败结果做短时负缓存；
- 代理、DoH 与超时策略由宿主通过 `init` 传入，规则侧只声明意图。

## 持久化

持久化按数据性质分成两条通道，不合并为单一存储：

| 通道 | 内容 | 载体 | 读取方 |
| --- | --- | --- | --- |
| 配置 | 站点表、ext、设置 | `db/*.json`，经原子替换写入 | 内核与宿主 |
| 缓存 | detail、play、category、条件请求元数据 | `db/kernel.db`（bbolt） | 仅内核 |

配置不以 bbolt 存放，因为宿主启动往往早于内核，跨 JNI 取配置会引入启动顺序依赖；
缓存需要 TTL 与按容量收缩，bbolt 的单写多读与事务语义契合。两者同处 `db/` 便于整体备份。

bbolt 的默认参数以「小 mmap、硬上限」为原则：`InitialMmapSize` 固定 4 MiB（Windows 会在打开时
立即将文件扩到这个尺寸），`MaxSize` 设 64 MiB，作为 32 位 Android 地址空间的保险丝；超限时
写入报错，由上层先收缩再重试。过期与访问时间以 UTC 毫秒编码在值头，访问时间回写节流为
每键五分钟一次。

平台锁语义不一致：bbolt 在 Android 上以 `fcntl` 记录锁实现，作用域为进程，同进程重复打开
不会被拦。因此 `database` 内置进程内占位，使三个平台行为一致；跨进程并发仍由 bbolt 自带锁负责。

## 宿主接入

Android 与桌面均为 JVM，共用一份 `bridge` 实现：

- 爬虫接入：默认不跟随仓库分发。使用私有仓库或自行实现爬虫通过catvod类似物（json）接入加载。
- Android：so库，JNI 调用；现有 `ISpider` 接口保留为宿主侧门面，
  实现类改为转发到内核，接口版本以 `LumenVersion` 判定；
- 桌面：同一动态库，经 JNI 或 JDK 22 的 FFM API 调用，二者择一，接口层不变。

播放能力留在宿主：内核只负责产出播放地址、请求头与代理路径，不参与解码。

## 构建矩阵

| 目标 | 产物 | 构建位置 |
| --- | --- | --- |
| linux/amd64、windows/amd64 | `tvmux` 可执行文件 | PC 或 Termux 均可 |
| android/arm64、android/armv7 | `liblumen.so` | PC + NDK，或 CI |
| 规则脚本 | `*.js` 单文件 | 任意，esbuild |

cgo 仅在 `bind/` 打开，`core/` 全部保持 cgo-free，因此交叉编译在 PC 上不需要额外工具链。
Termux 仅承担临时验证：`go test ./...` 与 `go run ./cmd/tvmux`，不参与 Android 产物构建，
因为 NDK 不提供 aarch64 宿主 toolchain。

依赖拉取需显式指定代理，默认代理在部分网络下会超时：
`go env -w GOPROXY=https://goproxy.cn,direct`。当前外部依赖仅 bbolt 与其依赖 `golang.org/x/sys`。

## 与既有性能待办的对应

现有工程记录了若干结构性瓶颈，本架构在设计上直接消解：

| 既有问题 | 内核侧处置 |
| --- | --- |
| 选集地址逐集换取，最坏数十秒 | `detail` 只取前若干集，`play` 按需换取 |
| 请求不可取消、无去重 | token 取消 + 内核侧同 key 合并 |
| 无 HTTP 缓存与条件请求 | 默认启用磁盘缓存与 304 复用 |
| 图片链路 WebView 重试 | TLS 指纹直连替代 |
| 线程池按调用创建 | Go 调度器统一承载，无池管理 |

## 待定项与风险

- 桌面播放器：Media3 不支持 JVM 桌面，需在 libmpv 与系统解码之间选定，此项影响桌面端工作量；
- WebView 兜底的替代范围：TLS 指纹可覆盖多数场景，但执行页面脚本类风控仍可能要嵌入 WebEngine；
- 脚本性能：复杂站点在解释型运行时内的耗时需实测，超出阈值时以内核内置站点实现兜底；
- 内核崩溃影响面：动态库与宿主同进程，需在 `bind/` 层捕获 panic 并降级为错误返回。
