# crash-guard 踩坑记录

记录 `shared/crash` 的捕获边界与平台限制。

## 仅能捕获同 goroutine 的 panic

现象：主流程已用 `Call` 包装，仍出现进程级崩溃，且无崩溃文件。

根因：`recover` 只在当前 goroutine 的 defer 链中生效。内核自建 goroutine（网络读取、
脚本执行等）内的 panic 无人接住，Go 运行时直接终止进程，来不及写盘。

证据：`shared/crash/guard.go` 中 `Recover` 依赖 `recover`；`Run` 为 goroutine 入口的包装器；
`Call` 供 `bind` 层 JNI 入口使用。

处置：约定内核自建的每个 goroutine 都以 `Run` 启动，跨 cgo 边界的入口一律走 `Call`。
跨过 cgo 边界的 panic 无法被捕获且直接终止进程，因此 `Call` 是硬性要求而非可选保险。

遗留：该约定依赖人工遵守，无静态检查。后续可加自定义 linter，或在 `cmd/tvmux` 的
`go vet` 流程中检查 `go func` 的裸用法。

## 信号级崩溃不可恢复

现象：native 段错误、或 runtime 报 `fatal error` 时，兜底逻辑不生效。

根因：`SIGSEGV`、`SIGABRT`、`SIGBUS` 由 Go runtime 接管并视为致命错误，`signal.Notify`
只能感知信号，处理函数返回后进程仍然终止；即便落盘也无法继续运行。Windows 对应的是
SEH 异常，接管需 cgo 与 vectored exception handler。

证据：本包仅依赖 `runtime/debug`，未引入 `os/signal`；`shared` 与 `core` 保持 cgo-free。

处置：本期只做 panic 恢复，不注册信号处理器。跨平台一致性优先于对致命错误的覆盖率。

遗留：若日后需要致命错误现场，须在宿主侧接入平台的崩溃上报（Android 的 tombstone、
桌面端的 minidump），内核不参与。
