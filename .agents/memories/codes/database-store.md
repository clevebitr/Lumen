# database-store 踩坑记录

记录 `shared/database` 的平台差异、存储分工与内存生命周期约束。

## mmap 与文件尺寸的平台差异

现象：把 `InitialMmapSize` 调大以预留空间后，Windows 上库文件一打开就是数十 MB。

根因：`go doc go.etcd.io/bbolt.Options` 明确说明，Windows 因平台限制会在打开时立刻把文件
resize 到 `InitialMmapSize`（按页对齐），非 Windows 平台则按实际写入增长。另一侧的限制来自
32 位 Android：armv7 地址空间有限，mmap 过大会出现 `cannot allocate memory`。

证据：`shared/database/store.go` 的 `Open` 传 `InitialMmapSize` 为 `DefaultMmap`（4 MiB）、
`MaxSize` 为 `DefaultMaxSize`（64 MiB）；社区有 armv7 设备上 bbolt 打开失败的公开报告。

处置：`InitialMmapSize` 固定 4 MiB，不用于预留；`MaxSize` 作为地址空间保险丝，超限时写入返回
错误，由上层先收缩再重试。

遗留：超限错误目前是 bbolt 原始文本，未映射为专用错误值，上层只能按文本或预先统计判断。

## 配置与缓存分开存储的理由

现象：宿主在启动早期读不到站点配置。

根因：bbolt 库文件只有内核可读，宿主取配置必须跨 JNI，而宿主启动往往早于内核；同时配置量小、
写频率低，与缓存的高频写入和淘汰策略并不同构。

证据：`shared/database/snapshot.go` 的 `SaveJSON` 与 `LoadJSON` 写入 `db/*.json`；
`shared/database/store.go` 的库文件为 `db/kernel.db`。

处置：配置走 JSON 快照加原子替换，缓存走 bbolt。两者同处 `db/` 目录，便于整体备份与清理。

遗留：配置与缓存之间没有事务一致性，配置变更后由内核负责让相关缓存失效。

## 平台锁语义差异与进程内互斥

现象：同一库文件在 Android 上可被两次打开而不报错，Linux 与 Windows 上会等待至超时。

根因：bbolt 的加锁实现分平台。`bolt_android.go` 使用 `fcntl` 的 `F_SETLK`，属 POSIX 记录锁，
作用域是进程，同进程二次加锁成功；`bolt_unix` 使用 `flock`，作用域是打开文件描述； 
`bolt_windows.go` 使用 `LockFileEx`，作用域是句柄。因此 Android 无法拦截同进程重复打开，
而两个 `DB` 指向同一文件会损坏数据。

证据：模块缓存 `go.etcd.io/bbolt@v1.5.0` 下 `bolt_android.go` 的 `flock` 调用
`syscall.FcntlFlock`，`bolt_windows.go` 调用 `windows.LockFileEx`。

处置：`Store` 维护 `openedPaths` 进程内占位，`Open` 先 `reserve`、`Close` 时 `release`，
使三个平台行为一致。测试 `TestSecondOpenInSameProcessRejected` 与
`TestReopenAfterCloseAllowed` 固定预期。

遗留：跨进程并发（`tvmux` 与宿主同时运行）仍由 bbolt 自带锁负责，Android 上依赖进程级锁，
错误提示未统一包装。

## 值切片须在事务内复制

现象：读出的值偶发乱码，或被后续写入覆盖。

根因：bbolt 返回的切片指向 mmap 内存，仅在事务期间有效；事务结束或触发 remap 后即为悬垂
引用。直接返回等于把内部缓冲区交给调用方。

证据：`shared/database/store.go` 的 `Get` 与 `shared/database/tx.go` 的 `Get` 均以
`append([]byte(nil), ...)` 复制后返回。

处置：所有返回值统一复制；测试 `TestGetReturnsCopy` 验证修改返回值不影响存储。

遗留：`Update` 闭包内若把值切片保存到外部变量，仍需调用方自行复制，包内不做追踪。
